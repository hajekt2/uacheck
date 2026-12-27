package facts

import (
	"context"

	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/rule"
)

var _ rule.Target = (*RoleMapEntry)(nil)

const (
	// maxRoleMapEntries bounds how many distinct non-null RoleMap entries are
	// inspected for one document.
	maxRoleMapEntries = 100_000
	// WhyRoleMapLimit is set when the RoleMap dictionary contains more distinct
	// entries than uacheck inspects.
	WhyRoleMapLimit = "role-map-limit"
)

// RoleMapLoopState describes whether following the RoleMap dictionary from an
// entry reaches a cycle (ISO 14289-1, 7.1; ISO 32000-1, 14.7.3).
type RoleMapLoopState int

const (
	RoleMapLoopUnknown RoleMapLoopState = iota
	RoleMapNoLoop
	// RoleMapInLoop means the entry's source name is itself on a cycle, including
	// a direct self-mapping.
	RoleMapInLoop
	// RoleMapTailToLoop means the entry's source name is not on the cycle, but
	// following RoleMap from it enters a cycle.
	RoleMapTailToLoop
)

// RoleMapStandardState describes whether following RoleMap from an entry's
// target reaches one of the 49 standard structure types (ISO 32000-1, 14.8.4).
type RoleMapStandardState int

const (
	RoleMapStandardUnknown RoleMapStandardState = iota
	RoleMapReachesStandard
	// RoleMapUnmappedEndpoint means the chain terminates at a non-standard type
	// that has no RoleMap entry.
	RoleMapUnmappedEndpoint
	// RoleMapCyclesCustom means the chain loops among non-standard types without
	// ever reaching a standard structure type.
	RoleMapCyclesCustom
)

// RoleMap holds the structure tree root's RoleMap dictionary (ISO 32000-1,
// 14.7.2 Table 322 and 14.7.3) and its precomputed graph analyses. It is
// computed once per document and cached on Document.
type RoleMap struct {
	// CatalogUnknown is true when the document catalog could not be read.
	CatalogUnknown bool
	// RootUnknown is true when the catalog StructTreeRoot entry could not be read
	// as a dictionary.
	RootUnknown bool
	// RootPresent is true when the document has a readable StructTreeRoot dictionary.
	RootPresent bool
	// State is the state of the RoleMap dictionary: Unknown when the catalog,
	// StructTreeRoot or RoleMap cannot be read; Absent when there is no
	// StructTreeRoot or no RoleMap (including a null or proven-undefined indirect
	// reference per ISO 32000-1, 7.3.7 and 7.3.10); Present when RoleMap is a
	// readable dictionary.
	State State
	// Why is set when State == Unknown.
	Why string

	// Truncated is true when the RoleMap dictionary held more distinct non-null
	// entries than maxRoleMapEntries. TotalEntries counts all distinct non-null
	// entries seen.
	Truncated    bool
	TotalEntries int

	// Entries lists the inspected RoleMap entries in first-seen dictionary key
	// order, excluding entries whose value is null (or a proven-undefined indirect
	// reference), which ISO 32000-1, 7.3.7 treats as absent.
	Entries []*RoleMapEntry

	bySource map[string]*RoleMapEntry
	ref      *pdf.Ref
	rootRef  *pdf.Ref
}

// RoleMapEntry is one distinct key of the RoleMap dictionary. It implements
// rule.Target.
type RoleMapEntry struct {
	// Source is the decoded PDF name key.
	Source string
	// State is Present when the entry has a valid name target within maxName, or
	// Unknown when the key is duplicated or overlong, or the value is unreadable,
	// missing, wrong-type or overlong.
	State State
	// Target is the decoded PDF name value when State == Present.
	Target string
	// Why is set when State == Unknown.
	Why string

	// Loop analysis following all RoleMap entries (including standard keys).
	// LoopHasStandard is true when any downstream entry (in the cycle or on the
	// tail chain leading into it after this entry) is a standard structure type.
	LoopState       RoleMapLoopState
	LoopEntry       string
	LoopHasStandard bool
	LoopWhy         string

	// Standard-type reachability from Target, stopping at the first ISO 32000-1,
	// 14.8.4 standard structure type. H7+ are non-standard (ISO 14289-1, 7.1 and
	// 7.4.3).
	StandardState    RoleMapStandardState
	StandardType     string
	StandardEndpoint string
	StandardWhy      string

	containerRef *pdf.Ref
	valueRef     *pdf.Ref
}

// RoleMap returns the document's RoleMap facts, computed once on first use. A
// stopped context returns an error without caching partial facts.
func (d *Document) RoleMap(ctx context.Context) (*RoleMap, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if d == nil || d.PDF == nil {
		return &RoleMap{CatalogUnknown: true, State: Unknown, Why: WhyMissing}, nil
	}
	if d.roleMap != nil {
		return d.roleMap, nil
	}
	rm, err := buildRoleMap(ctx, d.PDF)
	if err != nil {
		return nil, err
	}
	d.roleMap = rm
	return rm, nil
}

func buildRoleMap(ctx context.Context, doc *pdf.Document) (*RoleMap, error) {
	src := &source{ctx: ctx, doc: doc}
	catalog, why := src.resolve(pdf.SyntaxValue{Kind: "reference", Ref: doc.CatalogRef}, "dictionary")
	if err := src.stopped(); err != nil {
		return nil, err
	}
	// Every PDF has a catalog dictionary; a null or undefined reference does not
	// show that StructTreeRoot or RoleMap is absent.
	switch {
	case why == "" && catalog.Kind == "":
		why = WhyMissing
	case why == WhyWrongType:
		why = WhyUnreadable
	}
	if why != "" {
		return &RoleMap{CatalogUnknown: true, State: Unknown, Why: why, rootRef: cloneRef(catalog.ref)}, nil
	}

	rootVal, why := src.get(src.newDict(catalog), "StructTreeRoot", "dictionary")
	if err := src.stopped(); err != nil {
		return nil, err
	}
	if why != "" {
		return &RoleMap{RootUnknown: true, State: Unknown, Why: why, rootRef: cloneRef(rootVal.ref)}, nil
	}
	if rootVal.Kind == "" {
		return &RoleMap{State: Absent}, nil
	}

	rootRef := cloneRef(rootVal.ref)
	rmVal, why := src.get(src.newDict(rootVal), "RoleMap", "dictionary")
	if err := src.stopped(); err != nil {
		return nil, err
	}
	if why != "" {
		return &RoleMap{RootPresent: true, State: Unknown, Why: why, ref: cloneRef(rmVal.ref), rootRef: rootRef}, nil
	}
	if rmVal.Kind == "" {
		return &RoleMap{RootPresent: true, State: Absent, rootRef: rootRef}, nil
	}

	rm := &RoleMap{
		RootPresent: true,
		State:       Present,
		bySource:    make(map[string]*RoleMapEntry, min(len(rmVal.Keys), maxRoleMapEntries)),
		ref:         cloneRef(rmVal.ref),
		rootRef:     rootRef,
	}
	containerRef := rm.ref
	if containerRef == nil {
		containerRef = rm.rootRef
	}
	d := src.newDict(rmVal)
	seen := make(map[string]bool, len(rmVal.Keys))
	for _, key := range rmVal.Keys {
		if err := src.stopped(); err != nil {
			return nil, err
		}
		if seen[key] {
			continue
		}
		seen[key] = true

		if len(rm.Entries) >= maxRoleMapEntries && !standardTypes[key] {
			// Skip resolving further custom entries past the bound while still
			// inspecting all 49 standard structure types regardless of key order.
			rm.Truncated = true
			rm.TotalEntries++
			continue
		}

		var entry *RoleMapEntry
		switch {
		case d.duplicates[key]:
			entry = &RoleMapEntry{Source: key, State: Unknown, Why: WhyDuplicateKey, containerRef: containerRef}
		case len(key) > maxName:
			entry = &RoleMapEntry{Source: key, State: Unknown, Why: WhyLongName, containerRef: containerRef}
		default:
			v, reason := src.get(d, key, "name")
			if err := src.stopped(); err != nil {
				return nil, err
			}
			switch {
			case reason != "":
				entry = &RoleMapEntry{Source: key, State: Unknown, Why: reason, containerRef: containerRef, valueRef: cloneRef(v.ref)}
			case v.Kind == "":
				// ISO 32000-1, 7.3.7 and 7.3.10: a dictionary entry whose value is
				// null (or a proven-undefined indirect reference) is treated as absent.
				continue
			case len(v.Name) > maxName:
				entry = &RoleMapEntry{Source: key, State: Unknown, Why: WhyLongName, containerRef: containerRef, valueRef: cloneRef(v.ref)}
			default:
				entry = &RoleMapEntry{Source: key, State: Present, Target: v.Name, containerRef: containerRef, valueRef: cloneRef(v.ref)}
			}
		}
		rm.TotalEntries++
		rm.Entries = append(rm.Entries, entry)
		rm.bySource[key] = entry
	}
	if err := src.stopped(); err != nil {
		return nil, err
	}
	rm.analyzeLoops()
	rm.analyzeStandard()
	return rm, nil
}

const (
	roleVisitUnvisited uint8 = iota
	roleVisitActive
	roleVisitDone
)

// analyzeLoops classifies every inspected entry by whether following RoleMap
// from it reaches a cycle. Iterative traversal visits each entry once: O(N).
func (rm *RoleMap) analyzeLoops() {
	visited := make(map[string]uint8, len(rm.Entries))
	pos := map[string]int{}
	var path []*RoleMapEntry

	clearPath := func() {
		for _, e := range path {
			delete(pos, e.Source)
		}
		path = path[:0]
	}

	for _, start := range rm.Entries {
		if visited[start.Source] == roleVisitDone {
			continue
		}
		clearPath()
		cur := start
		for {
			if cur.State != Present {
				for _, e := range path {
					e.LoopState, e.LoopWhy = RoleMapLoopUnknown, cur.Why
					visited[e.Source] = roleVisitDone
				}
				cur.LoopState, cur.LoopWhy = RoleMapLoopUnknown, cur.Why
				visited[cur.Source] = roleVisitDone
				break
			}
			pos[cur.Source] = len(path)
			path = append(path, cur)
			visited[cur.Source] = roleVisitActive

			next, ok := rm.bySource[cur.Target]
			if !ok {
				if rm.Truncated {
					for _, e := range path {
						e.LoopState, e.LoopWhy = RoleMapLoopUnknown, WhyRoleMapLimit
						visited[e.Source] = roleVisitDone
					}
				} else {
					for _, e := range path {
						e.LoopState = RoleMapNoLoop
						visited[e.Source] = roleVisitDone
					}
				}
				break
			}
			switch visited[next.Source] {
			case roleVisitActive:
				cycleStart := pos[next.Source]
				hasStd := false
				for _, e := range path[cycleStart:] {
					if standardTypes[e.Source] {
						hasStd = true
						break
					}
				}
				for _, e := range path[cycleStart:] {
					e.LoopState = RoleMapInLoop
					e.LoopEntry = next.Source
					e.LoopHasStandard = hasStd
					visited[e.Source] = roleVisitDone
				}
				seenStd := hasStd
				for i := cycleStart - 1; i >= 0; i-- {
					e := path[i]
					e.LoopState = RoleMapTailToLoop
					e.LoopEntry = next.Source
					e.LoopHasStandard = seenStd
					visited[e.Source] = roleVisitDone
					seenStd = seenStd || standardTypes[e.Source]
				}
				goto nextStart
			case roleVisitDone:
				switch next.LoopState {
				case RoleMapNoLoop:
					for _, e := range path {
						e.LoopState = RoleMapNoLoop
						visited[e.Source] = roleVisitDone
					}
				case RoleMapInLoop, RoleMapTailToLoop:
					seenStd := next.LoopHasStandard || standardTypes[next.Source]
					for i := len(path) - 1; i >= 0; i-- {
						e := path[i]
						e.LoopState = RoleMapTailToLoop
						e.LoopEntry = next.LoopEntry
						e.LoopHasStandard = seenStd
						visited[e.Source] = roleVisitDone
						seenStd = seenStd || standardTypes[e.Source]
					}
				default:
					for _, e := range path {
						e.LoopState = RoleMapLoopUnknown
						e.LoopWhy = next.LoopWhy
						visited[e.Source] = roleVisitDone
					}
				}
				goto nextStart
			default:
				cur = next
			}
		}
	nextStart:
	}
}

// analyzeStandard classifies every inspected entry by whether following RoleMap
// from its Target reaches one of the 49 ISO 32000-1, 14.8.4 standard structure
// types, stopping at the first standard type reached. H7+ are non-standard.
// Iterative traversal visits each entry once: O(N).
func (rm *RoleMap) analyzeStandard() {
	visited := make(map[string]uint8, len(rm.Entries))
	var path []*RoleMapEntry

	for _, start := range rm.Entries {
		if visited[start.Source] == roleVisitDone {
			continue
		}
		path = path[:0]
		cur := start
		for {
			if cur.State != Present {
				for _, e := range path {
					e.StandardState, e.StandardWhy = RoleMapStandardUnknown, cur.Why
					visited[e.Source] = roleVisitDone
				}
				cur.StandardState, cur.StandardWhy = RoleMapStandardUnknown, cur.Why
				visited[cur.Source] = roleVisitDone
				break
			}
			path = append(path, cur)
			visited[cur.Source] = roleVisitActive

			if standardTypes[cur.Target] {
				for _, e := range path {
					e.StandardState = RoleMapReachesStandard
					e.StandardType = cur.Target
					visited[e.Source] = roleVisitDone
				}
				break
			}

			next, ok := rm.bySource[cur.Target]
			if !ok {
				if rm.Truncated {
					for _, e := range path {
						e.StandardState, e.StandardWhy = RoleMapStandardUnknown, WhyRoleMapLimit
						visited[e.Source] = roleVisitDone
					}
				} else {
					for _, e := range path {
						e.StandardState = RoleMapUnmappedEndpoint
						e.StandardEndpoint = cur.Target
						visited[e.Source] = roleVisitDone
					}
				}
				break
			}
			switch visited[next.Source] {
			case roleVisitActive:
				for _, e := range path {
					e.StandardState = RoleMapCyclesCustom
					e.StandardEndpoint = next.Source
					visited[e.Source] = roleVisitDone
				}
				goto nextStart
			case roleVisitDone:
				for _, e := range path {
					e.StandardState = next.StandardState
					e.StandardType = next.StandardType
					e.StandardEndpoint = next.StandardEndpoint
					e.StandardWhy = next.StandardWhy
					visited[e.Source] = roleVisitDone
				}
				goto nextStart
			default:
				cur = next
			}
		}
	nextStart:
	}
}

// ResolveStandard checks whether a structure element's written S name is one of
// the 49 ISO 32000-1, 14.8.4 standard types or maps to one through RoleMap.
// H7+ are non-standard (ISO 14289-1, 7.1 NOTE 3 and 7.4.3).
func (rm *RoleMap) ResolveStandard(name string) (state RoleMapStandardState, standardType, endpoint, why string) {
	if standardTypes[name] {
		return RoleMapReachesStandard, name, "", ""
	}
	if rm == nil || rm.State == Absent {
		return RoleMapUnmappedEndpoint, "", name, ""
	}
	if rm.State == Unknown {
		return RoleMapStandardUnknown, "", "", rm.Why
	}
	entry, ok := rm.bySource[name]
	if !ok {
		if rm.Truncated {
			return RoleMapStandardUnknown, "", "", WhyRoleMapLimit
		}
		return RoleMapUnmappedEndpoint, "", name, ""
	}
	return entry.StandardState, entry.StandardType, entry.StandardEndpoint, entry.StandardWhy
}

// ContainerTarget returns a document-level target for catalog, StructTreeRoot or
// RoleMap container findings.
func (rm *RoleMap) ContainerTarget() rule.Target {
	if rm.CatalogUnknown {
		return roleMapContainerTarget{ref: rm.rootRef, identity: rule.Identity{Type: string(rule.OnDocument), N: 1}}
	}
	if rm.RootUnknown {
		return roleMapContainerTarget{ref: rm.rootRef, identity: rule.Identity{Type: "struct-tree-root", Content: "StructTreeRoot", N: 1}}
	}
	ref := rm.ref
	if ref == nil {
		ref = rm.rootRef
	}
	return roleMapContainerTarget{ref: ref, identity: rule.Identity{Type: "role-map", Content: "RoleMap", N: 1}}
}

type roleMapContainerTarget struct {
	ref      *pdf.Ref
	identity rule.Identity
}

func (t roleMapContainerTarget) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	if err := ctx.Err(); err != nil {
		return rule.Location{}, rule.Identity{}, err
	}
	return rule.Location{On: rule.OnDocument, Object: optionalContentObjectName(t.ref)}, t.identity, nil
}

// Locate identifies one RoleMap entry at the document level without depending on
// object numbers or dictionary order for its finding ID.
func (e *RoleMapEntry) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	if err := ctx.Err(); err != nil {
		return rule.Location{}, rule.Identity{}, err
	}
	ref := e.containerRef
	if e.State != Present && e.valueRef != nil {
		ref = e.valueRef
	}
	return rule.Location{
			On:     rule.OnDocument,
			Object: optionalContentObjectName(ref),
		}, rule.Identity{
			Type:    "role-map-entry",
			Content: rule.EscapeName(e.Source),
			N:       1,
		}, nil
}

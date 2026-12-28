package pdf

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

type graphReader struct {
	w           walker
	facts       *StructureFacts
	cache       map[Ref]SyntaxValue
	identities  map[Ref]bool
	sources     map[int]ObjectSource
	classMap    SyntaxValue
	err         error
	nodes       int
	maxNodes    int
	copiedBytes int64
}

var errGraphNodeLimit = errors.New("graph node limit exceeded")
var errGraphByteLimit = errors.New("graph copied byte limit exceeded")

// StructureSyntax shares the read-only default snapshot across consumers of
// this unchanged input. Its first observation uses the default bounded budget.
// Limits produce a partial snapshot; cancellation returns an error even on a
// cache hit. StructureSyntaxWithLimits always performs a fresh observation.
func (d *Document) StructureSyntax(ctx context.Context) (*StructureFacts, error) {
	if err := metadataContext(ctx); err != nil {
		return nil, err
	}
	if err := d.effectiveMetadataReaderAvailable(); err != nil {
		return nil, err
	}
	if d.structureSyntax != nil {
		return d.structureSyntax, nil
	}
	// The default observation gives the graph walk eight times the loading work
	// budget, because it reads the kid, role-map and parent trees, and large structure
	// trees need more than the loading budget for that. Eight times is also the highest
	// work limit that StructureSyntaxWithLimits accepts. A walk stops when it finishes,
	// so a small document spends no more work here. The depth, node, timeout and byte
	// limits stay those of loading.
	facts, err := d.StructureSyntaxWithLimits(ctx, GraphLimits{Depth: d.reader.limits.Depth, Nodes: min(10000, d.reader.limits.Nodes), Work: 8 * d.reader.limits.Nodes})
	if err == nil {
		d.structureSyntax = facts
	}
	return facts, err
}

func (d *Document) StructureSyntaxWithLimits(ctx context.Context, limits GraphLimits) (*StructureFacts, error) {
	if err := metadataContext(ctx); err != nil {
		return nil, err
	}
	if err := d.effectiveMetadataReaderAvailable(); err != nil {
		return nil, err
	}
	// Compare against eight times the loading budget without overflowing int.
	workTooLarge := limits.Work > 0 && (limits.Work-1)/8 >= d.reader.limits.Nodes
	if limits.Depth <= 0 || limits.Depth > d.reader.limits.Depth || limits.Nodes <= 0 || limits.Nodes > d.reader.limits.Nodes || limits.Work <= 0 || workTooLarge {
		return nil, fmt.Errorf("invalid structure limits")
	}
	ctx, cancel := context.WithTimeout(ctx, d.reader.limits.Timeout)
	defer cancel()
	g := &graphReader{w: *d.reader, maxNodes: limits.Nodes, cache: map[Ref]SyntaxValue{}, identities: map[Ref]bool{}, sources: map[int]ObjectSource{}, facts: &StructureFacts{
		Catalog: GraphSlot{State: "unverified"}, Root: GraphSlot{State: "unverified"}, RoleMap: GraphSlot{State: "unverified"}, ClassMap: GraphSlot{State: "unverified"}, Outlines: GraphSlot{State: "unverified"},
		Complete: true, RootFields: map[string]GraphSlot{}, Nodes: []GraphNode{}, Edges: []GraphEdge{}, RoleEdges: []RoleMapEdge{},
		ParentTree: []NumberTreeEntry{}, ParentTreeNodes: []GraphNode{}, ParentKeys: []ParentKeyFacts{}, OutlineRoot: map[string]GraphSlot{},
		OutlineNodes: []GraphNode{}, Destinations: map[string]GraphSlot{}, Diagnostics: []GraphDiagnostic{},
	}}
	g.w.ctx, g.w.nodes = ctx, 0
	g.w.limits.Depth, g.w.limits.Nodes = limits.Depth, limits.Work
	g.readSources(d.Objects)
	g.observe(d.CatalogRef)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if g.err != nil {
		code := "source_syntax_unavailable"
		switch {
		case errors.Is(g.err, errGraphNodeLimit):
			code = "node_limit"
		case strings.Contains(g.err.Error(), "depth limit"):
			code = "depth_limit"
		case strings.Contains(g.err.Error(), "node limit"):
			code = "work_limit"
		case strings.Contains(g.err.Error(), "byte limit"):
			code = "byte_limit"
		}
		g.diagnostic(code, "$", nil)
	}
	return g.facts, nil
}

func (g *graphReader) charge(depth int) bool {
	if g.err != nil {
		return false
	}
	g.err = g.w.budget(depth)
	return g.err == nil
}

// readSources indexes where the objects are.
func (g *graphReader) readSources(objects []ObjectSource) {
	n := len(objects)
	if n > 0 && g.err == nil && g.w.ctx.Err() == nil && g.w.doc != nil && g.w.doc.decoded != nil &&
		n <= g.w.limits.Nodes-g.w.nodes &&
		(g.w.work == nil || (g.w.work.stopped == nil && g.w.work.steps.Left >= n)) {
		g.w.nodes += n
		_ = g.w.spend(n)
		g.sources = g.w.doc.decoded.getObjectSources(objects)
		return
	}
	for _, source := range objects {
		if !g.charge(0) {
			break
		}
		g.sources[source.Object] = source
	}
}

func (g *graphReader) diagnostic(code, path string, ref *Ref) {
	g.facts.Complete = false
	g.record(code, path, ref)
}

// valueDiagnostic records a problem that belongs to one slot's value instead of
// the walk. The slot carries that unknown itself (see textField), so the walk
// that reached it is still complete: an undecodable text string is not a
// truncated walk. Reading standard structure syntax, including the decoding of
// text strings, is the job of this package and not of a rule (ADR 0006).
func (g *graphReader) valueDiagnostic(code, path string, ref *Ref) {
	g.record(code, path, ref)
}

func (g *graphReader) record(code, path string, ref *Ref) {
	g.w.noteDiagnostic(path)
	g.facts.Diagnostics = append(g.facts.Diagnostics, GraphDiagnostic{Code: code, Path: path, Ref: copyPointer(ref)})
}

// Count repeated scalar copies, even when their physical source was cached.
// Work and node ceilings alone cannot bound repeated large attribute strings.
func (g *graphReader) copyBytes(data []byte) []byte {
	if !g.claimBytes(len(data)) {
		return nil
	}
	return append([]byte{}, data...)
}

// claimBytes counts a copy of n bytes and reports whether it is within the limit.
func (g *graphReader) claimBytes(n int) bool {
	if g.err != nil {
		return false
	}
	if int64(n) > g.w.limits.Bytes-g.copiedBytes {
		g.err = errGraphByteLimit
		return false
	}
	g.copiedBytes += int64(n)
	return true
}

// syntax returns the object as the file writes it. The document keeps those that it has
// read. Reading one again costs the same, and does it when a limit could end the read.
func (g *graphReader) syntax(ref Ref, path string) (SyntaxValue, bool) {
	limits := &g.w.doc.reader.limits
	shared := g.w.cpu.Encrypt == nil && g.w.limits.Depth == limits.Depth && g.w.limits.Bytes == limits.Bytes
	if shared {
		if entry, kept := g.w.doc.cachedSyntax(ref); kept && entry.verified && g.w.pay(entry.cost) {
			g.identities[ref] = true
			return entry.value, true
		}
	}
	m := g.w.measure()
	defer func() {
		if g.w.metered {
			m.cost()
		}
	}()
	ok, err := g.w.effectiveReferenceMatches(*types.NewIndirectRef(ref.Object, ref.Generation), 0)
	if err != nil {
		g.err = err
	}
	if !ok || err != nil {
		return SyntaxValue{}, false
	}
	g.identities[ref] = true
	p := objectRawProof{w: &g.w, cache: map[Ref]objectRawNode{}}
	node, known, err := p.object(ref)
	if err != nil || !known {
		g.err = err
		return SyntaxValue{}, false
	}
	proof := g.w.nodes
	v, err := syntaxValue(&g.w, node, 0)
	if err != nil {
		var syntaxError objectRawSyntaxError
		if errors.As(err, &syntaxError) {
			g.diagnostic("source_syntax_invalid", path, &ref)
			g.cache[ref] = SyntaxValue{Kind: "unverified"}
		} else {
			g.err = err
		}
		return SyntaxValue{}, false
	}
	if node.kind == 's' {
		v.Kind = "stream"
	}
	if own := g.w.nodes - proof; shared && own <= min(limits.Nodes, maxSyntaxObjectNodes) {
		if cost := m.cost(); cost.nodes-own <= limits.Nodes {
			g.w.doc.addSyntax(ref, v, cost)
		}
	}
	return v, true
}

func (g *graphReader) object(ref Ref, path string) SyntaxValue {
	if v, ok := g.cache[ref]; ok {
		return v
	}
	if !g.charge(0) {
		return SyntaxValue{Kind: "unverified"}
	}
	v, ok := g.syntax(ref, path)
	if !ok {
		return SyntaxValue{Kind: "unverified"}
	}
	// Uncompressed strings in raw syntax are ciphertext. Pair only string slots
	// with the already decrypted parser object after verifying its identity.
	// Compressed members have already been decrypted with their enclosing stream.
	if g.w.cpu.Encrypt != nil && g.sources[ref.Object].Stream == nil {
		plain, err := g.w.cpu.Dereference(*types.NewIndirectRef(ref.Object, ref.Generation))
		if err != nil {
			g.diagnostic("string_decryption_unavailable", path, &ref)
			return SyntaxValue{Kind: "unverified"}
		}
		v = g.plainStrings(v, plain, 0, path)
	}
	if v.Duplicate {
		g.diagnostic("duplicate_keys", path, &ref)
	}
	g.cache[ref] = v
	return v
}

// plainStringPairer carries the budget and the diagnostic sink of one string
// pairing. A nil sink drops the report, which only a structure observation keeps.
type plainStringPairer struct {
	charge     func(depth int) bool
	diagnostic func(code, path string, ref *Ref)
}

func (p plainStringPairer) report(code, path string) {
	if p.diagnostic != nil {
		p.diagnostic(code, path, nil)
	}
}

func (g *graphReader) plainStrings(v SyntaxValue, plain types.Object, depth int, path string) SyntaxValue {
	return pairPlainStrings(plainStringPairer{charge: g.charge, diagnostic: g.diagnostic}, v, plain, depth, path)
}

// pairPlainStrings replaces the raw bytes of every string slot with the value the
// already decrypted parser object holds. A slot the pairing cannot answer is an
// unverified value, never the stored ciphertext.
func pairPlainStrings(p plainStringPairer, v SyntaxValue, plain types.Object, depth int, path string) SyntaxValue {
	if !p.charge(depth) {
		return SyntaxValue{Kind: "unverified"}
	}
	switch v.Kind {
	case "string":
		var err error
		switch plain := plain.(type) {
		case types.StringLiteral:
			v.Bytes = appendLiteralString(nil, []byte(plain.Value()))
		case types.HexLiteral:
			v.Bytes, err = plain.Bytes()
		default:
			p.report("string_decryption_unavailable", path)
			return SyntaxValue{Kind: "unverified"}
		}
		if err != nil {
			p.report("string_decryption_unavailable", path)
			return SyntaxValue{Kind: "unverified"}
		}
	case "dictionary", "stream":
		d, _ := plain.(types.Dict)
		if stream, ok := plain.(types.StreamDict); ok {
			d = stream.Dict
		}
		for _, key := range sortedSyntaxKeys(v.Dict) {
			v.Dict[key] = pairPlainStrings(p, v.Dict[key], d[key], depth+1, fmt.Sprintf("%s/%x", path, []byte(key)))
		}
	case "array":
		a, _ := plain.(types.Array)
		for i := range v.Array {
			var member types.Object
			if i < len(a) {
				member = a[i]
			}
			v.Array[i] = pairPlainStrings(p, v.Array[i], member, depth+1, fmt.Sprintf("%s[%d]", path, i))
		}
	}
	return v
}

func sortedSyntaxKeys(d map[string]SyntaxValue) []string {
	keys := make([]string, 0, len(d))
	for key := range d {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func (g *graphReader) value(v SyntaxValue, depth int, compact ...bool) GraphValue {
	r := GraphValue{Kind: v.Kind, Ref: copyPointer(v.Ref), Duplicate: v.Duplicate}
	if !g.charge(depth) {
		return GraphValue{Kind: "unverified"}
	}
	switch v.Kind {
	case "name":
		r.Name = g.copyBytes([]byte(v.Name))
	case "string":
		r.Bytes = g.copyBytes(v.Bytes)
	case "integer":
		r.Integer = copyPointer(v.Integer)
	case "real":
		number := v.Number // a pointer into v would move all of it to the heap
		r.Real = &number
	case "boolean":
		boolean := v.Boolean
		r.Boolean = &boolean
	case "array":
		for _, item := range v.Array {
			if g.err != nil {
				break
			}
			r.Array = append(r.Array, g.value(item, depth+1, compact...))
		}
	case "dictionary", "stream":
		if len(compact) > 0 && compact[0] {
			break
		}
		for _, key := range sortedSyntaxKeys(v.Dict) {
			if g.err != nil {
				break
			}
			r.Entries = append(r.Entries, GraphEntry{Name: g.copyBytes([]byte(key)), Value: g.value(v.Dict[key], depth+1)})
		}
	}
	return r
}

func (g *graphReader) slot(v SyntaxValue, path, allowed string, depth int, compact ...bool) (GraphSlot, SyntaxValue) {
	f := GraphSlot{State: "present", Form: "direct"}
	var firstRef Ref
	var seen map[Ref]bool
	hops := 0
	for v.Kind == "reference" && v.Ref != nil && g.charge(depth) {
		f.Form = "reference"
		ref := *v.Ref
		r := GraphReference{Ref: ref}
		if source, ok := g.sources[ref.Object]; ok {
			r.Source = &source
		}
		cycle := false
		if hops == 1 {
			cycle = ref == firstRef
		} else if hops > 1 {
			cycle = seen[ref]
		}
		if cycle {
			g.diagnostic("reference_cycle", path, &ref)
			f.State = "unverified"
			break
		}
		if hops == 0 {
			firstRef = ref
		} else {
			if seen == nil {
				seen = map[Ref]bool{firstRef: true}
			}
			seen[ref] = true
		}
		hops++
		v = g.object(ref, path)
		r.Verified = g.identities[ref]
		f.References = append(f.References, r)
		if !r.Verified {
			code := "reference_identity_unverified"
			if r.Source == nil || r.Source.Free || r.Source.Generation == nil || *r.Source.Generation != ref.Generation {
				code = "dangling_reference"
			}
			g.diagnostic(code, path, &ref)
		}
		depth++
	}
	if g.err != nil || f.State == "unverified" || v.Kind == "unverified" {
		f.State = "unverified"
	} else if v.Kind == "" {
		f.State, f.Form = "absent", ""
		return f, v
	} else if v.Kind == "null" {
		f.State = "null"
	} else if allowed != "" && !strings.Contains(","+allowed+",", ","+v.Kind+",") {
		f.State = "wrong_type"
		g.diagnostic("wrong_type", path, v.Ref)
	}
	value := g.value(v, depth, compact...)
	f.Value = &value
	if g.err != nil {
		f.State = "unverified"
	}
	return f, v
}

func (g *graphReader) field(d SyntaxValue, key, path, allowed string, depth int) GraphSlot {
	compact := false
	switch key {
	case "P", "Parent", "Pg", "First", "Next", "Last", "Prev", "Stm", "Obj", "K", "ParentTree", "IDTree":
		compact = true
	}
	f, _ := g.slot(d.Dict[key], path+"/"+key, allowed, depth, compact)
	return f
}

func slotRef(f GraphSlot) *Ref {
	if len(f.References) == 0 {
		return nil
	}
	return &f.References[len(f.References)-1].Ref
}

func slotSource(f GraphSlot) *ObjectSource {
	if len(f.References) == 0 {
		return nil
	}
	return f.References[len(f.References)-1].Source
}

func (g *graphReader) textField(d SyntaxValue, key, path string, depth int) GraphSlot {
	f, v := g.slot(d.Dict[key], path+"/"+key, "string", depth)
	if f.State == "present" {
		t, err := DecodeTextString(v.Bytes)
		if err != nil {
			// The decoded text stays unknown on this slot alone: Text stays nil
			// and TextError names the failure, while every other walked slot and
			// the walk itself stay decided.
			f.TextError = err.Error()
			g.valueDiagnostic("text_string_invalid", path+"/"+key, slotRef(f))
		} else {
			f.Text = &t
		}
	}
	return f
}

func (g *graphReader) fields(d SyntaxValue, path string, depth int, schema map[string]string) map[string]GraphSlot {
	fields := make(map[string]GraphSlot, len(schema))
	var keyBuf [16]string
	keys := keyBuf[:0]
	for key := range schema {
		if _, exists := d.Dict[key]; exists {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	for _, key := range keys {
		if g.err != nil {
			break
		}
		if schema[key] == "text" {
			fields[key] = g.textField(d, key, path, depth)
		} else {
			fields[key] = g.field(d, key, path, schema[key], depth)
		}
	}
	// Absent fields are explicit, rather than inferred from missing JSON keys.
	for key := range schema {
		if _, exists := fields[key]; !exists {
			fields[key] = GraphSlot{State: "absent"}
			if g.err != nil {
				fields[key] = GraphSlot{State: "unverified"}
			}
		}
	}
	return fields
}

func (g *graphReader) observe(catalogRef *Ref) {
	if catalogRef == nil {
		g.diagnostic("catalog_identity_unavailable", "catalog", nil)
		return
	}
	catalog, cat := g.slot(SyntaxValue{Kind: "reference", Ref: catalogRef}, "catalog", "dictionary", 0, true)
	g.facts.Catalog = catalog
	if catalog.State != "present" {
		return
	}
	rootSlot, root := g.slot(cat.Dict["StructTreeRoot"], "structure", "dictionary", 0, true)
	g.facts.Root = rootSlot
	if rootSlot.State == "present" {
		g.facts.RootFields = g.fields(root, "structure", 0, map[string]string{
			"Type": "name", "K": "dictionary,array,integer", "ParentTree": "dictionary", "ParentTreeNextKey": "integer", "IDTree": "dictionary",
		})
		seen, active := map[Ref]string{}, map[Ref]bool{}
		if ref := slotRef(rootSlot); ref != nil {
			seen[*ref], active[*ref] = "structure", true
		}
		g.facts.ClassMap, g.classMap = g.slot(root.Dict["ClassMap"], "structure/ClassMap", "dictionary", 0)
		g.structureKids(root.Dict["K"], "structure/K", slotRef(rootSlot), 0, seen, active)
		g.roles(root)
		g.numberTree(root.Dict["ParentTree"], "structure/ParentTree", 0, map[Ref]string{}, map[Ref]bool{}, map[int64]bool{})
	} else {
		g.facts.RoleMap.State, g.facts.ClassMap.State = "absent", "absent"
		g.facts.RoleMapComplete = rootSlot.State == "absent"
		if rootSlot.State != "absent" && rootSlot.State != "null" {
			g.facts.RoleMap.State, g.facts.ClassMap.State = "unverified", "unverified"
		}
	}
	g.outlines(cat)
	g.facts.Destinations = g.fields(cat, "catalog", 0, map[string]string{"Dests": "dictionary", "Names": "dictionary", "OpenAction": "array,dictionary,name,string"})
	g.parentKeys()
}

func (g *graphReader) enter(f GraphSlot, path string, depth int, seen map[Ref]string, active map[Ref]bool) bool {
	if !g.charge(depth) {
		return false
	}
	if g.nodes >= g.maxNodes {
		g.err = errGraphNodeLimit
		return false
	}
	ref := slotRef(f)
	if ref != nil {
		if active[*ref] {
			g.diagnostic("cycle", path, ref)
			return false
		}
		if _, exists := seen[*ref]; exists {
			g.diagnostic("shared_node", path, ref)
			return false
		}
		seen[*ref], active[*ref] = path, true
	}
	g.nodes++
	return true
}

func (g *graphReader) parent(fields map[string]GraphSlot, expected *Ref, path string) {
	actual := fields["P"]
	if p, ok := fields["Parent"]; ok {
		actual = p
	}
	ref := slotRef(actual)
	if expected == nil || actual.State == "unverified" {
		g.diagnostic("parent_identity_unavailable", path, ref)
	} else if ref == nil || *ref != *expected || actual.State != "present" {
		g.diagnostic("parent_mismatch", path, ref)
	}
}

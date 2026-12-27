package pdf

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

type navigationReader struct {
	g           *graphReader
	d           *Document
	f           *NavigationFacts
	annotations map[Ref]int
	pages       map[Ref]int
	named       map[string][]int
	decoded     int64
}

// NavigationSyntax observes annotations and destination syntax. It does not
// request certification. Call VerifyNoRepair first when complete context is needed.
// The input structure and content must be observations of this same Document.
func (d *Document) NavigationSyntax(ctx context.Context, s *StructureFacts, c *ContentFacts) (*NavigationFacts, error) {
	if err := metadataContext(ctx); err != nil {
		return nil, err
	}
	if err := d.effectiveMetadataReaderAvailable(); err != nil {
		return nil, err
	}
	return d.NavigationSyntaxWithLimits(ctx, s, c, GraphLimits{Depth: d.reader.limits.Depth, Nodes: min(10000, d.reader.limits.Nodes), Work: d.reader.limits.Nodes})
}

func (d *Document) NavigationSyntaxWithLimits(ctx context.Context, s *StructureFacts, c *ContentFacts, limits GraphLimits) (*NavigationFacts, error) {
	if err := metadataContext(ctx); err != nil {
		return nil, err
	}
	if err := d.effectiveMetadataReaderAvailable(); err != nil {
		return nil, err
	}
	if limits.Depth <= 0 || limits.Depth > d.reader.limits.Depth || limits.Nodes <= 0 || limits.Nodes > d.reader.limits.Nodes || limits.Work <= 0 || (limits.Work-1)/8 >= d.reader.limits.Nodes {
		return nil, fmt.Errorf("invalid navigation limits")
	}
	ctx, cancel := context.WithTimeout(ctx, d.reader.limits.Timeout)
	defer cancel()
	g := &graphReader{w: *d.reader, cache: map[Ref]SyntaxValue{}, identities: map[Ref]bool{}, sources: map[int]ObjectSource{}, maxNodes: limits.Nodes, facts: &StructureFacts{Complete: true}}
	g.w.ctx, g.w.nodes = ctx, 0
	g.w.limits.Depth, g.w.limits.Nodes = limits.Depth, limits.Work
	n := &navigationReader{g: g, d: d, annotations: map[Ref]int{}, pages: map[Ref]int{}, named: map[string][]int{}, f: &NavigationFacts{Schema: "navigation-2", Complete: true, Certificate: d.Facts.Recovery.NoRepairReadVerified, Trailers: []GraphSlot{}, Context: []SourceObject{}, Annotations: []AnnotationFacts{}, OBJRs: []AnnotationJoin{}, ContentLinks: []AnnotationContentJoin{}, NameTree: []NavigationNameNode{}, Named: []NamedDestination{}, Destinations: []DestinationFacts{}, Pages: []NavigationPage{}, NameTreeRoot: GraphSlot{State: "unverified"}, CatalogDests: GraphSlot{State: "unverified"}, CatalogNames: GraphSlot{State: "unverified"}, Diagnostics: []GraphDiagnostic{}, JoinDiagnostics: []GraphDiagnostic{}, ContextDiagnostics: []GraphDiagnostic{}}}
	for _, src := range d.Objects {
		if !g.charge(0) {
			break
		}
		g.sources[src.Object] = src
	}
	// Header identity is syntax only; the document's physical proof establishes
	// revision identity separately. Do not select a Catalog Version override.
	input := g.w.checkInput
	if len(input) >= 8 && string(input[:5]) == "%PDF-" {
		n.f.HeaderVersion = string(input[5:8])
	} else {
		g.diagnostic("header_version_unavailable", "header", nil)
	}
	for i, p := range d.Pages {
		if !g.charge(0) {
			break
		}
		n.pages[p.ObjectRef] = i
	}
	n.observePages()
	cat := SyntaxValue{Kind: "unverified"}
	if d.CatalogRef != nil {
		cat = g.object(*d.CatalogRef, "catalog")
	}
	n.names(cat)
	if s != nil {
		n.objrs(s)
		n.annotationParentTreePaths(s)
	}
	if s == nil || c == nil {
		n.f.JoinDiagnostics = append(n.f.JoinDiagnostics, GraphDiagnostic{Code: "link_context_unavailable", Path: "navigation"})
	} else {
		n.links(s, c)
		if !s.Complete || !c.Complete {
			n.f.JoinDiagnostics = append(n.f.JoinDiagnostics, GraphDiagnostic{Code: "link_context_partial", Path: "navigation"})
		}
	}
	n.resolveNames()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if g.err != nil {
		g.diagnostic("navigation_resource_or_source_stop", "navigation", nil)
	}
	n.f.Diagnostics = append(n.f.Diagnostics, g.facts.Diagnostics...)
	n.f.Complete = g.err == nil && g.facts.Complete
	for _, join := range n.f.OBJRs {
		if !join.Conclusive && len(n.f.JoinDiagnostics) == 0 {
			n.f.JoinDiagnostics = append(n.f.JoinDiagnostics, GraphDiagnostic{Code: "objr_join_inconclusive", Path: join.Path})
		}
	}
	for _, join := range n.f.ContentLinks {
		if !join.Conclusive && len(n.f.JoinDiagnostics) == 0 {
			n.f.JoinDiagnostics = append(n.f.JoinDiagnostics, GraphDiagnostic{Code: "content_join_inconclusive", Path: fmt.Sprintf("content/links/%d", join.Content)})
		}
	}
	n.f.JoinsComplete = n.f.Complete && len(n.f.JoinDiagnostics) == 0
	if !n.f.JoinsComplete {
		for i := range n.f.OBJRs {
			n.f.OBJRs[i].Conclusive = false
		}
		for i := range n.f.ContentLinks {
			n.f.ContentLinks[i].Conclusive = false
		}
	}
	// Context spends the remaining shared budget, but its diagnostics cannot
	// invalidate the navigation graph that was already observed above.
	g.facts = &StructureFacts{Complete: true, Diagnostics: []GraphDiagnostic{}}
	n.context()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if g.err != nil {
		g.diagnostic("context_resource_or_source_stop", "context", nil)
	}
	n.f.ContextDiagnostics = g.facts.Diagnostics
	n.f.SourceContextComplete = g.err == nil && g.facts.Complete
	n.f.CompleteContext = n.f.JoinsComplete && n.f.SourceContextComplete && n.f.Certificate && d.Provenance.RevisionLineageKnown && s != nil && s.Complete && c != nil && c.Complete && c.Fonts != nil && c.Fonts.Complete
	return n.f, nil
}

func (n *navigationReader) node() bool {
	if !n.g.charge(0) {
		return false
	}
	n.g.nodes++
	if n.g.nodes > n.g.maxNodes {
		n.g.err = errGraphNodeLimit
		return false
	}
	return true
}

func (n *navigationReader) fields(v SyntaxValue, path string, expected map[string]string) (map[string]GraphSlot, []DictionarySlot) {
	entries := []DictionarySlot{}
	out := map[string]GraphSlot{}
	for _, key := range sortedSyntaxKeys(v.Dict) {
		if n.g.err != nil {
			break
		}
		slot, _ := n.g.slot(v.Dict[key], fmt.Sprintf("%s/%x", path, []byte(key)), expected[key], 0)
		entries = append(entries, DictionarySlot{Name: n.g.copyBytes([]byte(key)), Slot: slot})
		if utf8.ValidString(key) {
			out[key] = slot
		}
	}
	for _, key := range sortedSyntaxKeysOfTypes(expected) {
		if _, ok := out[key]; !ok {
			if n.g.err != nil {
				out[key] = GraphSlot{State: "unverified"}
			} else {
				out[key], _ = n.g.slot(v.Dict[key], path+"/"+key, expected[key], 0)
			}
		}
	}
	return out, entries
}
func sortedSyntaxKeysOfTypes(m map[string]string) []string {
	v := map[string]SyntaxValue{}
	for k := range m {
		v[k] = SyntaxValue{}
	}
	return sortedSyntaxKeys(v)
}

func (n *navigationReader) observePages() {
	g := n.g
	for _, p := range n.d.Pages {
		if !n.node() {
			break
		}
		path := fmt.Sprintf("pages/%d", p.Index)
		slot, v := g.slot(SyntaxValue{Kind: "reference", Ref: &p.ObjectRef}, path, "dictionary", 0, true)
		page := NavigationPage{Index: p.Index, Slot: slot, Geometry: []GraphNode{}}
		seen := map[Ref]bool{}
		depth := 0
		current := slot
		for current.State == "present" && g.charge(depth) {
			if ref := slotRef(current); ref != nil {
				if seen[*ref] {
					g.diagnostic("page_parent_cycle", path, ref)
					break
				}
				seen[*ref] = true
			}
			nodeSlot := current
			fields := g.fields(v, path, depth, map[string]string{"MediaBox": "array", "CropBox": "array", "Rotate": "integer", "UserUnit": "integer,real", "Parent": "dictionary"})
			page.Geometry = append(page.Geometry, GraphNode{Path: path, Ref: copyPointer(slotRef(current)), Source: slotSource(current), Slot: &nodeSlot, Kind: "page_geometry", Fields: fields, Children: []string{}})
			for _, key := range []string{"MediaBox", "CropBox"} {
				n.numberArray(v.Dict[key], path+"/"+key, depth, "page_box_malformed")
			}

			if depth == 0 {
				n.pageAnnotations(v, path)
			}
			if v.Dict["Parent"].Kind == "" || v.Dict["Parent"].Kind == "null" {
				break
			}
			path += "/Parent"
			depth++
			current, v = g.slot(v.Dict["Parent"], path, "dictionary", depth, true)
		}
		n.f.Pages = append(n.f.Pages, page)
	}
}

func (n *navigationReader) pageAnnotations(v SyntaxValue, path string) {
	f, a := n.g.slot(v.Dict["Annots"], path+"/Annots", "array", 0, true)
	if f.State != "present" {
		return
	}
	for i, raw := range a.Array {
		if !n.node() {
			return
		}
		p := fmt.Sprintf("%s/Annots[%d]", path, i)
		index := n.annotation(raw, p)
		n.f.Annotations[index].PagePaths = append(n.f.Annotations[index].PagePaths, p)
	}
}

func (n *navigationReader) annotation(raw SyntaxValue, path string) int {
	g := n.g
	if raw.Kind == "reference" && raw.Ref != nil {
		if i, ok := n.annotations[*raw.Ref]; ok {
			return i
		}
	}
	slot, v := g.slot(raw, path, "dictionary", 0)
	if ref := presentRef(slot); ref != nil {
		if i, ok := n.annotations[*ref]; ok {
			return i
		}
	}
	a := AnnotationFacts{Path: path, Slot: slot, Fields: map[string]GraphSlot{}, ActionFields: map[string]GraphSlot{}, Entries: []DictionarySlot{}, ActionEntries: []DictionarySlot{}, PagePaths: []string{}, ParentTreePaths: []string{}}
	if slot.State == "present" {
		a.Fields, a.Entries = n.fields(v, path, map[string]string{"Type": "name", "Subtype": "name", "A": "dictionary", "Dest": "name,string,array", "StructParent": "integer", "Rect": "array", "P": "dictionary"})
		if a.Fields["Subtype"].State != "present" {
			g.diagnostic("annotation_subtype_unavailable", path+"/Subtype", slotRef(slot))
		}
		as, av := g.slot(v.Dict["A"], path+"/A", "dictionary", 0)
		if as.State == "present" {
			allowedD := ""
			typeSlot, _ := g.slot(av.Dict["S"], path+"/A/S", "name", 0)
			if typeSlot.State == "present" && typeSlot.Value != nil && string(typeSlot.Value.Name) == "GoTo" {
				allowedD = "name,string,array"
			}
			a.ActionFields, a.ActionEntries = n.fields(av, path+"/A", map[string]string{"S": "name", "D": allowedD})
			if t := a.ActionFields["S"]; t.State == "present" && t.Value != nil && string(t.Value.Name) == "GoTo" {
				n.destination(av.Dict["D"], path+"/A/D", 0)
				if av.Dict["D"].Kind == "" || av.Dict["D"].Kind == "null" {
					g.diagnostic("action_destination_unavailable", path+"/A/D", slotRef(as))
				}
			}
		}
		n.destination(v.Dict["Dest"], path+"/Dest", 0)
		n.numberArray(v.Dict["Rect"], path+"/Rect", 0, "annotation_rect_malformed")
	}
	index := len(n.f.Annotations)
	n.f.Annotations = append(n.f.Annotations, a)
	if ref := presentRef(slot); ref != nil {
		n.annotations[*ref] = index
	}
	return index
}

func (n *navigationReader) objrs(s *StructureFacts) {
	nodes := map[string]GraphNode{}
	for _, v := range s.Nodes {
		if !n.g.charge(0) {
			return
		}
		nodes[v.Path] = v
	}
	for _, v := range s.Nodes {
		if !n.g.charge(0) {
			return
		}
		if v.Kind != "objr" {
			continue
		}
		if !n.node() {
			return
		}
		owner := structureAncestor(v.Path, nodes)
		join := AnnotationJoin{Path: v.Path, Object: v.Fields["Obj"], Conclusive: s.Complete}
		if owner != nil {
			join.OwnerPath = owner.Path
		} else {
			join.Conclusive = false
		}
		// Re-read the occurrence's Obj from verified syntax, including direct form.
		// v.Fields has a compact dictionary, which cannot establish its key set.
		var raw SyntaxValue
		if v.Ref != nil {
			raw = n.g.object(*v.Ref, v.Path)
		}
		if raw.Kind == "" {
			raw = n.sourceAtStructurePath(v.Path)
		}
		if raw.Kind != "dictionary" {
			join.Conclusive = false
			n.g.diagnostic("objr_source_unavailable", v.Path, v.Ref)
		} else {
			i := n.annotation(raw.Dict["Obj"], v.Path+"/Obj")
			join.Annotation = &i
			join.Object, _ = n.g.slot(raw.Dict["Obj"], v.Path+"/Obj", "dictionary", 0)
			if join.Object.State != "present" {
				join.Conclusive = false
				n.g.diagnostic("objr_annotation_unavailable", v.Path, nil)
			}
		}
		n.f.OBJRs = append(n.f.OBJRs, join)
	}
}

// Match every annotation's StructParent, independently of OBJR discovery.
// Index the observed tree once, retaining duplicate key paths in source order.
func (n *navigationReader) annotationParentTreePaths(s *StructureFacts) {
	paths := map[int64][]string{}
	for _, e := range s.ParentTree {
		if !n.g.charge(0) {
			return
		}
		if key := integerSlot(e.Key); key != nil {
			paths[*key] = append(paths[*key], e.Path)
		}
	}
	for i := range n.f.Annotations {
		if !n.g.charge(0) {
			return
		}
		a := &n.f.Annotations[i]
		if key := integerSlot(a.Fields["StructParent"]); key != nil {
			for _, path := range paths[*key] {
				if !n.g.charge(0) {
					return
				}
				a.ParentTreePaths = append(a.ParentTreePaths, path)
			}
		}
	}
}

// sourceAtStructurePath follows only the recorded K occurrence. It preserves
// direct OBJR dictionaries without treating a compact value as an empty dict.
func (n *navigationReader) sourceAtStructurePath(path string) SyntaxValue {
	if n.d.CatalogRef == nil {
		return SyntaxValue{Kind: "unverified"}
	}
	v := n.g.object(*n.d.CatalogRef, "catalog")
	_, v = n.g.slot(v.Dict["StructTreeRoot"], "structure", "dictionary", 0, true)
	rest := strings.TrimPrefix(path, "structure")
	for len(rest) > 0 && n.g.charge(0) {
		if strings.HasPrefix(rest, "/K") {
			rest = rest[2:]
			_, v = n.g.slot(v.Dict["K"], path, "", 0, true)
			continue
		}
		if rest[0] == '[' {
			var i, end int
			if _, err := fmt.Sscanf(rest, "[%d]", &i); err != nil {
				return SyntaxValue{Kind: "unverified"}
			}
			end = strings.IndexByte(rest, ']')
			if end < 0 || v.Kind != "array" || i < 0 || i >= len(v.Array) {
				return SyntaxValue{Kind: "unverified"}
			}
			rest = rest[end+1:]
			_, v = n.g.slot(v.Array[i], path, "", 0, true)
			continue
		}
		return SyntaxValue{Kind: "unverified"}
	}
	return v
}

func (n *navigationReader) links(s *StructureFacts, c *ContentFacts) {
	nodes := map[string]GraphNode{}
	byRef := map[Ref][]string{}
	for _, v := range s.Nodes {
		if !n.g.charge(0) {
			return
		}
		nodes[v.Path] = v
		if v.Ref != nil {
			byRef[*v.Ref] = append(byRef[*v.Ref], v.Path)
		}
	}
	parentTargets := map[string][]string{}
	for _, e := range s.ParentTree {
		for j, t := range e.Targets {
			if !n.g.charge(0) {
				return
			}
			if ref := presentRef(t); ref != nil {
				parentTargets[fmt.Sprintf("%s/value[%d]", e.Path, j)] = byRef[*ref]
			}
		}
	}
	byOwner := map[string][]int{}
	for i, objr := range n.f.OBJRs {
		if !n.g.charge(0) {
			return
		}
		byOwner[objr.OwnerPath] = append(byOwner[objr.OwnerPath], i)
	}
	for i, link := range c.Links {
		if !n.node() {
			return
		}
		out := AnnotationContentJoin{Content: i, OBJRPaths: []string{}, Annotations: []int{}, Conclusive: link.Conclusive && s.Complete && c.Complete}
		owners := map[string]bool{}
		addAncestors := func(path string) {
			for n.g.charge(0) {
				if _, ok := nodes[path]; ok {
					owners[path] = true
				}
				parent := structureAncestor(path, nodes)
				if parent == nil {
					break
				}
				path = parent.Path
			}
		}
		for _, path := range link.StructurePaths {
			addAncestors(path)
		}
		for _, path := range link.ParentTreePaths {
			for _, target := range parentTargets[path] {
				addAncestors(target)
			}
		}
		// Keep occurrence order, independent of map iteration and repeated routes.
		matches := map[int]bool{}
		for owner := range owners {
			for _, j := range byOwner[owner] {
				if !n.g.charge(0) {
					break
				}
				matches[j] = true
			}
		}
		indices := make([]int, 0, len(matches))
		for j := range matches {
			indices = append(indices, j)
		}
		sort.Ints(indices)
		for _, j := range indices {
			if !n.g.charge(0) {
				break
			}
			objr := n.f.OBJRs[j]
			out.OBJRPaths = append(out.OBJRPaths, objr.Path)
			if objr.Annotation != nil {
				out.Annotations = append(out.Annotations, *objr.Annotation)
			}
			out.Conclusive = out.Conclusive && objr.Conclusive
		}
		n.f.ContentLinks = append(n.f.ContentLinks, out)
	}
}

func (n *navigationReader) numberArray(raw SyntaxValue, path string, depth int, code string) {
	f, v := n.g.slot(raw, path, "array", depth)
	if f.State != "present" {
		return
	}
	if len(v.Array) != 4 {
		n.g.diagnostic(code, path, slotRef(f))
	}
	for i, x := range v.Array {
		if !n.g.charge(depth) {
			return
		}
		slot, _ := n.g.slot(x, fmt.Sprintf("%s[%d]", path, i), "integer,real", depth)
		if slot.State != "present" {
			n.g.diagnostic(code, path, slotRef(slot))
		}
	}
}

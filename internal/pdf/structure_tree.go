package pdf

import (
	"fmt"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

var structureFields = map[string]string{
	"Type": "name", "S": "name", "K": "dictionary,array,integer", "P": "dictionary", "Pg": "dictionary",
	"A": "dictionary,array", "C": "name,array", "R": "integer", "ID": "string", "Lang": "text", "Alt": "text", "ActualText": "text", "E": "text",
	"MCID": "integer", "Stm": "stream", "StmOwn": "dictionary,stream", "Obj": "dictionary,stream",
}

// structureKids preserves array order and records every edge. Only the first
// occurrence of an indirect container is expanded. Integer MCIDs are content
// references: every occurrence is retained and charged, including shared scalars.
func (g *graphReader) structureKids(raw SyntaxValue, path string, parent *Ref, depth int, seen map[Ref]string, active map[Ref]bool) []string {
	if !g.charge(depth) {
		return nil
	}
	f, v := g.slot(raw, path, "dictionary,array,integer", depth, true)
	g.facts.Edges = append(g.facts.Edges, GraphEdge{Path: path, Slot: f})
	if f.State != "present" {
		return []string{path}
	}
	if v.Kind == "array" {
		if ref := slotRef(f); ref != nil {
			if !g.enter(f, path, depth, seen, active) {
				return []string{path}
			}
			defer delete(active, *ref)
		}
		paths := []string{}
		for i, child := range v.Array {
			if g.err != nil {
				break
			}
			paths = append(paths, g.structureKids(child, fmt.Sprintf("%s[%d]", path, i), parent, depth+1, seen, active)...)
		}
		return paths
	}
	// Scalars have occurrence identity, not graph identity. Still charge each
	// occurrence to both node and work ceilings.
	identity := f
	if v.Kind == "integer" {
		identity = GraphSlot{}
	}
	if !g.enter(identity, path, depth, seen, active) {
		return []string{path}
	}
	ref := slotRef(f)
	if ref != nil {
		defer delete(active, *ref)
	}
	node := GraphNode{Path: path, Ref: copyPointer(ref), Source: slotSource(f), Kind: "element", Children: []string{}}
	if v.Kind == "integer" {
		node.Kind, node.Fields = "mcid", map[string]GraphSlot{"MCID": f}
	} else {
		node.Fields = g.fields(v, path, depth, structureFields)
		typeName := ""
		if t := node.Fields["Type"].Value; t != nil {
			typeName = string(t.Name)
		}
		switch typeName {
		case "MCR":
			node.Kind = "mcr"
		case "OBJR":
			node.Kind = "objr"
		case "", "StructElem":
		default:
			node.Kind = "dictionary"
			g.diagnostic("unexpected_child_type", path+"/Type", ref)
		}
		if node.Kind == "element" {
			g.parent(node.Fields, parent, path+"/P")
			node.Attributes = g.structureAttributes(v, path, depth)
		}
	}
	index := len(g.facts.Nodes)
	g.facts.Nodes = append(g.facts.Nodes, node)
	if node.Kind == "element" && v.Dict["K"].Kind != "" {
		children := g.structureKids(v.Dict["K"], path+"/K", ref, depth+1, seen, active)
		g.facts.Nodes[index].Children = children
	}
	return []string{path}
}

func (g *graphReader) roles(root SyntaxValue) {
	f, roles := g.slot(root.Dict["RoleMap"], "structure/RoleMap", "dictionary", 0, true)
	g.facts.RoleMap = f
	g.facts.RoleMapComplete = f.State == "absent"
	if f.State != "present" {
		return
	}
	edges := map[string]string{}
	for _, key := range sortedSyntaxKeys(roles.Dict) {
		if !g.charge(0) {
			break
		}
		path := fmt.Sprintf("structure/RoleMap/%x", []byte(key))
		mapping, v := g.slot(roles.Dict[key], path, "name", 0)
		edge := RoleMapEdge{Name: g.copyBytes([]byte(key)), Mapping: mapping}
		if mapping.State == "present" {
			edges[key] = v.Name
			edge.Target = g.copyBytes([]byte(v.Name))
			_, found := roles.Dict[v.Name]
			edge.Terminal = !found
		}
		g.facts.RoleEdges = append(g.facts.RoleEdges, edge)
	}
	// A present dictionary alone does not establish complete enumeration.
	// Capture this before optional cycle diagnostics can exhaust the budget.
	g.facts.RoleMapComplete = g.err == nil && !roles.Duplicate
	// A global color walk is linear in the mapping graph. Do not repeat a
	// complete chain walk for every key or impose a lookup depth.
	color := map[string]int{}
	for _, key := range sortedSyntaxKeys(roles.Dict) {
		chain := []string{}
		current := key
		for color[current] == 0 && g.charge(0) {
			next, exists := edges[current]
			if !exists {
				break
			}
			color[current] = 1
			chain = append(chain, current)
			current = next
		}
		if color[current] == 1 {
			g.diagnostic("role_map_cycle", fmt.Sprintf("structure/RoleMap/%x", []byte(current)), nil)
		}
		for _, member := range chain {
			color[member] = 2
		}
	}
}

func (g *graphReader) numberTree(raw SyntaxValue, path string, depth int, seen map[Ref]string, active map[Ref]bool, keys map[int64]bool) {
	if !g.charge(depth) {
		return
	}
	f, v := g.slot(raw, path, "dictionary", depth, true)
	if f.State != "present" || !g.enter(f, path, depth, seen, active) {
		return
	}
	if ref := slotRef(f); ref != nil {
		defer delete(active, *ref)
	}
	fields := g.fields(v, path, depth, map[string]string{"Nums": "array", "Kids": "array", "Limits": "array"})
	index := len(g.facts.ParentTreeNodes)
	g.facts.ParentTreeNodes = append(g.facts.ParentTreeNodes, GraphNode{Path: path, Ref: copyPointer(slotRef(f)), Source: slotSource(f), Slot: &f, Kind: "number_tree", Fields: fields, Children: []string{}})
	if rawNums, exists := v.Dict["Nums"]; exists {
		nums, values := g.slot(rawNums, path+"/Nums", "array", depth, true)
		if nums.State == "present" {
			if len(values.Array)%2 != 0 {
				g.diagnostic("number_tree_odd_nums", path+"/Nums", slotRef(f))
			}
			var previous *int64
			for i := 0; i < len(values.Array) && g.charge(depth); i += 2 {
				p := fmt.Sprintf("%s/Nums[%d]", path, i)
				key, k := g.slot(values.Array[i], p, "integer", depth)
				var rawValue SyntaxValue
				if i+1 < len(values.Array) {
					rawValue = values.Array[i+1]
				}
				value, resolved := g.slot(rawValue, p+"/value", "array,dictionary", depth, true)
				entry := NumberTreeEntry{Path: p, Key: key, Value: value, Targets: []GraphSlot{}}
				if resolved.Kind == "array" {
					for j, target := range resolved.Array {
						if g.err != nil {
							break
						}
						s, _ := g.slot(target, fmt.Sprintf("%s/value[%d]", p, j), "dictionary", depth, true)
						entry.Targets = append(entry.Targets, s)
					}
				}
				g.facts.ParentTree = append(g.facts.ParentTree, entry)
				if key.State == "present" && k.Integer != nil {
					if keys[*k.Integer] {
						g.diagnostic("number_tree_duplicate_key", p, nil)
					}
					if previous != nil && *previous >= *k.Integer {
						g.diagnostic("number_tree_key_order", p, nil)
					}
					keys[*k.Integer], previous = true, k.Integer
				}
			}
		}
	}
	if limits, exists := v.Dict["Limits"]; exists {
		f, l := g.slot(limits, path+"/Limits", "array", depth)
		if f.State == "present" && !g.treeBounds(l.Array, path+"/Limits", depth) {
			g.diagnostic("number_tree_limits_type", path+"/Limits", nil)
		}
	}
	if rawKids, exists := v.Dict["Kids"]; exists {
		f, kids := g.slot(rawKids, path+"/Kids", "array", depth, true)
		if f.State == "present" {
			for i, kid := range kids.Array {
				if g.err != nil {
					break
				}
				childPath := fmt.Sprintf("%s/Kids[%d]", path, i)
				g.facts.ParentTreeNodes[index].Children = append(g.facts.ParentTreeNodes[index].Children, childPath)
				g.numberTree(kid, childPath, depth+1, seen, active, keys)
			}
		}
	}
}

// treeBounds reports whether the Limits of a tree node can be two integers, which
// may be indirect. An unresolved one has its own diagnostic and proves nothing.
func (g *graphReader) treeBounds(limits []SyntaxValue, path string, depth int) bool {
	if len(limits) != 2 {
		return false
	}
	for i, bound := range limits {
		if bound.Kind == "reference" {
			slot, value := g.slot(bound, fmt.Sprintf("%s[%d]", path, i), "", depth, true)
			if slot.State == "unverified" {
				continue
			}
			bound = value
		}
		if bound.Kind != "integer" {
			return false
		}
	}
	return true
}

func (g *graphReader) parentKeys() {
	for _, source := range g.w.doc.Objects {
		if !g.charge(0) {
			return
		}
		if source.Free || source.Generation == nil {
			continue
		}
		ref := Ref{Object: source.Object, Generation: *source.Generation}
		// Inspect the parser dictionary only to select candidates. All exposed
		// keys and states below come from the verified physical source.
		entry, ok := g.w.cpu.FindTableEntryLight(source.Object)
		if !ok || entry == nil {
			continue
		}
		var d SyntaxValue
		if cached, ok := g.cache[ref]; ok {
			d = cached
		} else {
			plain, err := g.w.cpu.Dereference(*types.NewIndirectRef(ref.Object, ref.Generation))
			if err != nil {
				continue
			}
			switch plain.(type) {
			case types.Dict, types.StreamDict:
			default:
				continue
			}
			d = g.object(ref, fmt.Sprintf("objects/%d", source.Object))
		}
		_, one := d.Dict["StructParent"]
		_, many := d.Dict["StructParents"]
		if !one && !many {
			continue
		}
		path := fmt.Sprintf("objects/%d", source.Object)
		g.facts.ParentKeys = append(g.facts.ParentKeys, ParentKeyFacts{Ref: ref,
			StructParent: g.field(d, "StructParent", path, "integer", 0), StructParents: g.field(d, "StructParents", path, "integer", 0)})
	}
}

package pdf

import "fmt"

var outlineFields = map[string]string{
	"First": "dictionary", "Next": "dictionary", "Last": "dictionary", "Prev": "dictionary", "Parent": "dictionary", "Count": "integer",
	"Title": "text", "Dest": "name,string,array,dictionary", "A": "dictionary", "Lang": "text", "SE": "dictionary",
}

func (g *graphReader) outlines(cat SyntaxValue) {
	f, root := g.slot(cat.Dict["Outlines"], "outlines", "dictionary", 0, true)
	g.facts.Outlines = f
	if f.State != "present" {
		return
	}
	g.facts.OutlineRoot = g.fields(root, "outlines", 0, map[string]string{"First": "dictionary", "Last": "dictionary", "Count": "integer", "Type": "name"})
	seen, active := map[Ref]string{}, map[Ref]bool{}
	if ref := slotRef(f); ref != nil {
		seen[*ref], active[*ref] = "outlines", true
	}
	g.outlineList(root.Dict["First"], root.Dict["Last"], "outlines/First", slotRef(f), 0, seen, active)
}

// Iterate siblings to avoid using Go stack depth for long Next chains. Keep
// the sibling chain active until it ends, so a back edge remains a cycle.
func (g *graphReader) outlineList(first, last SyntaxValue, path string, parent *Ref, depth int, seen map[Ref]string, active map[Ref]bool) []string {
	paths := []string{}
	chain := []Ref{}
	defer func() {
		for _, ref := range chain {
			delete(active, ref)
		}
	}()
	var lastSeen *Ref
	basePath, sibling := path, 0
	raw := first
	for raw.Kind != "" && raw.Kind != "null" && g.charge(depth) {
		f, v := g.slot(raw, path, "dictionary", depth, true)
		paths = append(paths, path)
		if f.State != "present" || !g.enter(f, path, depth, seen, active) {
			return paths
		}
		ref := slotRef(f)
		if ref != nil {
			chain = append(chain, *ref)
		}
		node := GraphNode{Path: path, Ref: copyPointer(ref), Source: slotSource(f), Kind: "outline", Fields: g.fields(v, path, depth, outlineFields), Children: []string{}}
		g.parent(node.Fields, parent, path+"/Parent")
		if lastSeen != nil {
			previous := slotRef(node.Fields["Prev"])
			if previous == nil || *previous != *lastSeen {
				g.diagnostic("outline_prev_mismatch", path+"/Prev", previous)
			}
		}
		if rawDest, exists := v.Dict["Dest"]; exists {
			node.Fields["destination"] = g.destination(rawDest, path+"/Dest", depth)
		}
		if action, exists := v.Dict["A"]; exists {
			f, a := g.slot(action, path+"/A", "dictionary", depth, true)
			if f.State == "present" {
				node.Fields["action_type"] = g.field(a, "S", path+"/A", "name", depth)
				if dest, exists := a.Dict["D"]; exists {
					node.Fields["action_destination"] = g.destination(dest, path+"/A/D", depth)
				}
			}
		}
		index := len(g.facts.OutlineNodes)
		g.facts.OutlineNodes = append(g.facts.OutlineNodes, node)
		if child, exists := v.Dict["First"]; exists {
			children := g.outlineList(child, v.Dict["Last"], path+"/First", ref, depth+1, seen, active)
			g.facts.OutlineNodes[index].Children = children
		}
		lastSeen = ref
		sibling++
		raw, path = v.Dict["Next"], fmt.Sprintf("%s/Next[%d]", basePath, sibling)
	}
	if last.Kind != "" && last.Kind != "null" && g.err == nil {
		f, _ := g.slot(last, path+"/Last", "dictionary", depth, true)
		ref := slotRef(f)
		if ref == nil || lastSeen == nil || *ref != *lastSeen {
			g.diagnostic("outline_last_mismatch", path+"/Last", ref)
		}
	}
	return paths
}

// destination retains named, explicit-array and dictionary forms. It records
// syntax and verified page references without resolving named targets or
// deciding whether an action or destination is valid.
func (g *graphReader) destination(raw SyntaxValue, path string, depth int) GraphSlot {
	f, v := g.slot(raw, path, "name,string,array,dictionary", depth)
	if f.State != "present" {
		return f
	}
	if v.Kind == "array" {
		for i, item := range v.Array {
			if !g.charge(depth) {
				break
			}
			if item.Kind == "reference" {
				slot, _ := g.slot(item, fmt.Sprintf("%s[%d]", path, i), "", depth, true)
				f.References = append(f.References, slot.References...)
				if slot.State == "unverified" {
					f.State = "unverified"
				}
			}
		}
	}
	return f
}

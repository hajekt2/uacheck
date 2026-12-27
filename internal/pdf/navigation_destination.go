package pdf

import (
	"bytes"
	"fmt"
)

func (n *navigationReader) names(cat SyntaxValue) {
	g := n.g
	if cat.Kind != "dictionary" {
		g.diagnostic("catalog_unavailable", "catalog", n.d.CatalogRef)
		return
	}
	var d, names SyntaxValue
	n.f.CatalogDests, d = g.slot(cat.Dict["Dests"], "catalog/Dests", "dictionary", 0)
	n.f.CatalogNames, names = g.slot(cat.Dict["Names"], "catalog/Names", "dictionary", 0)
	if n.f.CatalogDests.State == "present" {
		for _, key := range sortedSyntaxKeys(d.Dict) {
			if !n.node() {
				break
			}
			path := fmt.Sprintf("catalog/Dests/%x", []byte(key))
			slot, _ := g.slot(SyntaxValue{Kind: "name", Name: key}, path+"/key", "name", 0)
			n.namedDestination("name", slot, d.Dict[key], path)
		}
	}
	if n.f.CatalogNames.State == "present" {
		n.f.NameTreeRoot, _ = g.slot(names.Dict["Dests"], "catalog/Names/Dests", "dictionary", 0, true)
		n.nameTree(names.Dict["Dests"], "catalog/Names/Dests", 0, map[Ref]bool{}, map[string]bool{})
	}
}

func (n *navigationReader) namedDestination(namespace string, key GraphSlot, raw SyntaxValue, path string) {
	definition, _ := n.g.slot(raw, path, "array,dictionary", 0)
	if definition.State != "present" {
		n.g.diagnostic("named_destination_value_unavailable", path, slotRef(definition))
	}
	index := n.destination(raw, path, 0)
	n.f.Named = append(n.f.Named, NamedDestination{Path: path, Namespace: namespace, Key: key, Destination: index})
	if key.State == "present" && key.Value != nil {
		data := key.Value.Bytes
		if namespace == "name" {
			data = key.Value.Name
		}
		lookup := namespace + ":" + string(data)
		if len(n.named[lookup]) > 0 {
			n.g.diagnostic("named_destination_duplicate", path, nil)
		}
		n.named[lookup] = append(n.named[lookup], index)
	}
}

func (n *navigationReader) nameTree(raw SyntaxValue, path string, depth int, seen map[Ref]bool, keys map[string]bool) {
	g := n.g
	if !n.node() || !g.charge(depth) {
		return
	}
	slot, v := g.slot(raw, path, "dictionary", depth)
	index := len(n.f.NameTree)
	n.f.NameTree = append(n.f.NameTree, NavigationNameNode{GraphNode: GraphNode{Path: path, Ref: copyPointer(slotRef(slot)), Source: slotSource(slot), Slot: &slot, Kind: "name_tree", Fields: map[string]GraphSlot{}, Children: []string{}}, Entries: []DictionarySlot{}})
	if slot.State != "present" {
		if depth > 0 {
			g.diagnostic("name_tree_node_unavailable", path, slotRef(slot))
		}
		return
	}
	if ref := slotRef(slot); ref != nil {
		if seen[*ref] {
			g.diagnostic("name_tree_repeated_node", path, ref)
			return
		}
		seen[*ref] = true
	}
	fields, dictionaryEntries := n.fields(v, path, map[string]string{"Names": "array", "Kids": "array", "Limits": "array"})
	n.f.NameTree[index].Fields = fields
	n.f.NameTree[index].Entries = dictionaryEntries
	ns, entries := g.slot(v.Dict["Names"], path+"/Names", "array", depth, true)
	ks, kids := g.slot(v.Dict["Kids"], path+"/Kids", "array", depth, true)
	if ns.State == "present" && ks.State == "present" {
		g.diagnostic("name_tree_names_and_kids", path, nil)
	}
	if ns.State != "present" && ks.State != "present" {
		g.diagnostic("name_tree_entries_missing", path, nil)
	}
	if ns.State == "present" {
		if len(entries.Array)%2 != 0 {
			g.diagnostic("name_tree_odd_names", path, nil)
		}
		var previous []byte
		for i := 0; i < len(entries.Array) && n.node(); i += 2 {
			p := fmt.Sprintf("%s/Names[%d]", path, i)
			key, k := g.slot(entries.Array[i], p, "string", depth)
			var value SyntaxValue
			if i+1 < len(entries.Array) {
				value = entries.Array[i+1]
			} else {
				g.diagnostic("name_tree_value_missing", p, nil)
			}
			if key.State == "present" {
				if keys[string(k.Bytes)] {
					g.diagnostic("name_tree_duplicate_key", p, nil)
				}
				if previous != nil && bytes.Compare(previous, k.Bytes) >= 0 {
					g.diagnostic("name_tree_key_order", p, nil)
				}
				keys[string(k.Bytes)] = true
				previous = k.Bytes
			}
			n.namedDestination("string", key, value, p+"/value")
		}
	}
	if ks.State == "present" {
		for i, kid := range kids.Array {
			if g.err != nil {
				break
			}
			p := fmt.Sprintf("%s/Kids[%d]", path, i)
			n.f.NameTree[index].Children = append(n.f.NameTree[index].Children, p)
			n.nameTree(kid, p, depth+1, seen, keys)
		}
	}
	if limits, ok := v.Dict["Limits"]; ok {
		f, l := g.slot(limits, path+"/Limits", "array", depth)
		if f.State == "present" {
			if len(l.Array) != 2 {
				g.diagnostic("name_tree_limits_malformed", path, nil)
			} else {
				for _, x := range l.Array {
					_, v := g.slot(x, path+"/Limits/item", "string", depth)
					if v.Kind != "string" {
						g.diagnostic("name_tree_limits_malformed", path, nil)
					}
				}
			}
		}
	}
}

func (n *navigationReader) destination(raw SyntaxValue, path string, depth int) int {
	g := n.g
	f, v := g.slot(raw, path, "name,string,array,dictionary", depth)
	out := DestinationFacts{Path: path, Slot: f, State: f.State, Mode: GraphSlot{State: "unverified"}, Target: GraphSlot{State: "unverified"}, Operands: []GraphSlot{}, Matches: []int{}, TargetPages: []int{}}
	index := len(n.f.Destinations)
	n.f.Destinations = append(n.f.Destinations, out)
	if !n.node() || f.State != "present" {
		return index
	}
	switch v.Kind {
	case "dictionary":
		// Named destination dictionary wrappers contain D; annotation Dest/A.D
		// dictionaries remain wrong_type in their own declared source slots.
		child := n.destination(v.Dict["D"], path+"/D", depth+1)
		n.f.Destinations[index].State = "dictionary"
		n.f.Destinations[index].Matches = append(n.f.Destinations[index].Matches, child)
		if v.Dict["D"].Kind == "" {
			g.diagnostic("destination_d_missing", path, nil)
		}
		target := n.f.Destinations[child].Slot
		if target.State != "present" || target.Value == nil || target.Value.Kind != "array" {
			n.f.Destinations[index].State = "malformed"
			g.diagnostic("destination_dictionary_d_malformed", path, nil)
		}
	case "name", "string":
		n.f.Destinations[index].State = "named"
	case "array":
		out.State = "explicit"
		if len(v.Array) < 2 {
			out.State = "malformed"
			g.diagnostic("destination_array_malformed", path, nil)
			n.f.Destinations[index] = out
			return index
		}
		out.Target, _ = g.slot(v.Array[0], path+"[0]", "dictionary", depth, true)
		out.Mode, _ = g.slot(v.Array[1], path+"[1]", "name", depth)
		if ref := presentRef(out.Target); ref != nil {
			if p, ok := n.pages[*ref]; ok {
				out.Page = &p
				out.TargetPages = append(out.TargetPages, p)
			} else {
				g.diagnostic("destination_page_unresolved", path, ref)
			}
		} else {
			g.diagnostic("destination_page_unresolved", path, nil)
		}
		for i, x := range v.Array[2:] {
			if g.err != nil {
				break
			}
			s, _ := g.slot(x, fmt.Sprintf("%s[%d]", path, i+2), "integer,real", depth)
			out.Operands = append(out.Operands, s)
		}
		mode := ""
		if out.Mode.Value != nil {
			mode = string(out.Mode.Value.Name)
		}
		arity := map[string]int{"XYZ": 3, "Fit": 0, "FitH": 1, "FitV": 1, "FitR": 4, "FitB": 0, "FitBH": 1, "FitBV": 1}
		count, known := arity[mode]
		if !known || count != len(out.Operands) || out.Mode.State != "present" {
			out.State = "malformed"
			g.diagnostic("destination_mode_or_arity", path, nil)
		}
		for _, s := range out.Operands {
			if s.State != "present" && !(s.State == "null" && mode != "FitR") {
				out.State = "malformed"
				g.diagnostic("destination_operand_malformed", path, nil)
			}
		}
		n.f.Destinations[index] = out
	}
	return index
}

func (n *navigationReader) resolveNames() {
	for i := range n.f.Destinations {
		if !n.g.charge(0) {
			return
		}
		d := &n.f.Destinations[i]
		if d.State != "named" || d.Slot.Value == nil {
			continue
		}
		v := d.Slot.Value
		data := v.Bytes
		if v.Kind == "name" {
			data = v.Name
		}
		d.Matches = append(d.Matches, n.named[v.Kind+":"+string(data)]...)
		if len(d.Matches) == 0 {
			n.g.diagnostic("named_destination_unresolved", d.Path, nil)
		}
	}

	for i := range n.f.Destinations {
		if !n.g.charge(0) {
			break
		}
		pages, complete := n.destinationPages(i, map[int]bool{}, 0)
		n.f.Destinations[i].TargetPages = pages
		if !complete {
			n.g.diagnostic("destination_chain_unresolved", n.f.Destinations[i].Path, nil)
		}
	}
}

func (n *navigationReader) destinationPages(index int, active map[int]bool, depth int) ([]int, bool) {
	if !n.g.charge(depth) {
		return []int{}, false
	}
	if active[index] {
		return []int{}, false
	}
	active[index] = true
	defer delete(active, index)
	d := n.f.Destinations[index]
	if d.State == "absent" || d.State == "null" {
		return []int{}, true
	}
	if d.Page != nil {
		return []int{*d.Page}, d.State == "explicit"
	}
	if len(d.Matches) == 0 {
		return []int{}, false
	}
	pages := []int{}
	complete := true
	for _, m := range d.Matches {
		p, ok := n.destinationPages(m, active, depth+1)
		pages = append(pages, p...)
		complete = complete && ok
		if n.g.err != nil {
			break
		}
	}
	return pages, complete
}

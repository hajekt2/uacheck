package pdf

import "fmt"

// structureSequence expands just the declared container, not nested arrays.
// Integers following dictionaries (/A) or names (/C) are revision markers.
// All other items survive as typed candidates, including orphan integers.
func (g *graphReader) structureSequence(raw SyntaxValue, path, kind string, revisions bool, depth int, visit func(string, GraphSlot, SyntaxValue, GraphSlot)) GraphSlot {
	container, value := g.slot(raw, path, kind+",array", depth)
	if container.State != "present" || value.Kind != "array" {
		if container.State != "absent" {
			revision := GraphSlot{State: "absent"}
			if revisions && container.State == "unverified" {
				revision.State = "unverified"
			}
			visit(path, container, value, revision)
		}
		return container
	}
	for i := 0; i < len(value.Array) && g.charge(depth+1); i++ {
		p := fmt.Sprintf("%s[%d]", path, i)
		item, v := g.slot(value.Array[i], p, kind, depth+1)
		revision := GraphSlot{State: "absent"}
		if revisions && item.State == "present" && i+1 < len(value.Array) {
			nextRaw := value.Array[i+1]
			if nextRaw.Kind == "integer" || nextRaw.Kind == "reference" || nextRaw.Kind == "unverified" {
				// Only potential markers need lookahead. Compact dictionaries
				// avoid copying the next attribute's payload twice.
				next, n := g.slot(nextRaw, fmt.Sprintf("%s[%d]", path, i+1), "", depth+1, true)
				if next.State == "unverified" {
					revision = next
				} else if next.State == "present" && n.Kind == "integer" {
					revision = next
					i++
				}
			}
		}
		if revisions && (item.State == "unverified" || g.err != nil) {
			revision.State = "unverified"
		}
		visit(p, item, v, revision)
	}
	return container
}

func (g *graphReader) structureAttributes(element SyntaxValue, path string, depth int) *StructureAttributes {
	facts := &StructureAttributes{Direct: []StructureAttribute{}, Classes: []StructureClass{}}
	g.structureSequence(element.Dict["A"], path+"/A", "dictionary", true, depth+1,
		func(p string, slot GraphSlot, v SyntaxValue, revision GraphSlot) {
			facts.Direct = append(facts.Direct, g.structureAttribute(p, slot, v, revision, depth+2))
		})
	g.structureSequence(element.Dict["C"], path+"/C", "name", true, depth+1,
		func(p string, slot GraphSlot, v SyntaxValue, revision GraphSlot) {
			class := StructureClass{Path: p, Name: slot, Revision: revision, Mapping: GraphSlot{State: "unverified"}, Attributes: []StructureAttribute{}}
			if slot.State == "present" {
				switch g.facts.ClassMap.State {
				case "absent":
					class.Mapping = GraphSlot{State: "absent"}
				case "present":
					mappingPath := fmt.Sprintf("structure/ClassMap/%x", []byte(v.Name))
					class.Mapping = g.structureSequence(g.classMap.Dict[v.Name], mappingPath, "dictionary", false, depth+2,
						func(p string, slot GraphSlot, v SyntaxValue, revision GraphSlot) {
							class.Attributes = append(class.Attributes, g.structureAttribute(p, slot, v, revision, depth+3))
						})
				}
			}
			facts.Classes = append(facts.Classes, class)
		})
	return facts
}

func (g *graphReader) structureAttribute(path string, slot GraphSlot, value SyntaxValue, revision GraphSlot, depth int) StructureAttribute {
	attribute := StructureAttribute{Path: path, Slot: slot, Revision: revision, Fields: map[string]GraphSlot{}, Headers: []GraphSlot{}}
	if slot.State != "present" || value.Kind != "dictionary" {
		return attribute
	}
	// Keep arbitrary owner-specific keys as syntax. Only the common standard
	// slots below have declared types; no owner/category semantics are applied.
	schema := map[string]string{"O": "name", "Headers": "array", "Scope": "name"}
	for key := range value.Dict {
		if _, exists := schema[key]; !exists {
			schema[key] = ""
		}
	}
	attribute.Fields = g.fields(value, path, depth, schema)
	if attribute.Fields["Headers"].State == "present" {
		_, headers := g.slot(value.Dict["Headers"], path+"/Headers", "array", depth)
		for i, raw := range headers.Array {
			if !g.charge(depth + 1) {
				break
			}
			header, _ := g.slot(raw, fmt.Sprintf("%s/Headers[%d]", path, i), "string", depth+1)
			attribute.Headers = append(attribute.Headers, header)
		}
	}
	return attribute
}

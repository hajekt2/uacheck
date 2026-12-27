package pdftest

import (
	"bytes"
	"fmt"
	"strings"
)

// StructureProbeObjects writes a synthetic one-page document with a structure tree and,
// on request, an outline. The keys of state replace parts of it, such as "roles" or
// "rolemap".
func StructureProbeObjects(state map[string]any, roleMap bool) []string {
	objects := []string{"", "<< /Type /Pages /Count 1 /Kids [3 0 R] >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << >> /Contents 4 0 R >>", Stream("", ""), "<< /Title (Owned heading and outline probe) >>", "", ""}
	if roleMap {
		objects[4] = "<< /Title (Owned role map probe) >>"
	}
	add := func(s string) int { objects = append(objects, s); return len(objects) }
	roles := []string{"P"}
	if value, ok := state["roles"]; ok {
		roles = nil
		for _, role := range value.([]any) {
			roles = append(roles, role.(string))
		}
	}
	parent := 7
	nested, _ := state["nested"].(bool)
	if nested {
		parent = add("")
	}
	var children []string
	for _, role := range roles {
		n := add(fmt.Sprintf("<< /Type /StructElem /S /%s /P %d 0 R /Pg 3 0 R /K [] >>", role, parent))
		children = append(children, fmt.Sprintf("%d 0 R", n))
	}
	k := strings.Join(children, " ")
	if nested {
		objects[parent-1] = "<< /Type /StructElem /S /Sect /P 7 0 R /K [" + k + "] >>"
		k = fmt.Sprintf("%d 0 R", parent)
	}
	objects[6] = "<< /Type /StructElem /S /Document /P 6 0 R /K [" + k + "] >>"
	mapEntry := ""
	if value, ok := state["rolemap"].(string); ok {
		mapEntry = " /RoleMap " + value
	}
	objects[5] = "<< /Type /StructTreeRoot /K [7 0 R]" + mapEntry + " >>"
	structureEntry := " /StructTreeRoot 6 0 R"
	if state["structure"] == "absent" {
		structureEntry = ""
	}
	lang := " /Lang (en)"
	if value, ok := state["catalog_lang"]; ok {
		lang = probeEntry("Lang", value)
	}
	outlineEntry := ""
	outline, _ := state["outline"].(string)
	switch outline {
	case "", "absent":
	case "null", "false", "42":
		outlineEntry = " /Outlines " + outline
	default:
		root := add("")
		outlineEntry = fmt.Sprintf(" /Outlines %d 0 R", root)
		r := "/Type /Outlines" + probeEntry("Lang", state["root_lang"])
		switch outline {
		case "empty":
		case "empty-count":
			r += " /Count 1"
		case "null-first":
			r += " /First null"
		case "broken":
			r += " /First 9999 0 R /Last 9999 0 R /Count 1"
		default:
			first := add("")
			r += fmt.Sprintf(" /First %d 0 R /Last %d 0 R", first, first)
			if outline != "no-count" {
				count := 1
				if outline == "zero-count" {
					count = 0
				}
				if outline == "nested" || outline == "two" {
					count = 2
				}
				r += fmt.Sprintf(" /Count %d", count)
			}
			i := fmt.Sprintf("/Title (Probe) /Parent %d 0 R", root)
			if outline != "no-dest" {
				i += " /Dest [3 0 R /Fit]"
			}
			if outline == "nested" || outline == "two" {
				second := add("")
				if outline == "nested" {
					i += fmt.Sprintf(" /First %d 0 R /Last %d 0 R /Count 1", second, second) + probeEntry("Lang", state["parent_lang"])
					objects[second-1] = fmt.Sprintf("<< /Title (Second) /Parent %d 0 R /Dest [3 0 R /Fit]%s >>", first, probeEntry("Lang", state["item_lang"]))
				} else {
					i += fmt.Sprintf(" /Next %d 0 R", second)
					r = strings.Replace(r, fmt.Sprintf("/Last %d 0 R", first), fmt.Sprintf("/Last %d 0 R", second), 1)
					objects[second-1] = fmt.Sprintf("<< /Title (Second) /Parent %d 0 R /Prev %d 0 R /Dest [3 0 R /Fit] >>", root, first)
				}
			} else {
				i += probeEntry("Lang", state["item_lang"])
			}
			objects[first-1] = "<< " + i + " >>"
		}
		objects[root-1] = "<< " + r + " >>"
	}
	objects[0] = "<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >>" + structureEntry + lang + outlineEntry + " >>"
	return objects
}

func probeEntry(key string, value any) string {
	if value == nil {
		return ""
	}
	return " /" + key + " " + value.(string)
}

func StructureProbeBytes(objects []string, roleMap bool) []byte {
	id := "(0123456789abcdefg)"
	if roleMap {
		id = "(0123456789abcdef)"
	}
	return bytes.Replace(SerializeWithInfo(objects, 5), []byte("/Root 1 0 R"), []byte("/Root 1 0 R /ID ["+id+" "+id+"]"), 1)
}

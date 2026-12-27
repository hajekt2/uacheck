package pdf

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

func attributeObjects(element, classMap string, extra ...string) []string {
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << >> >>",
		"<< /Type /StructTreeRoot /K 5 0 R " + classMap + " >>",
		"<< /Type /StructElem /P 4 0 R " + element + " >>",
	}
	return append(objects, extra...)
}

func TestStructureStoredTypeRevisionAndID(t *testing.T) {
	for _, tc := range []struct {
		name, element, state string
		id                   []byte
	}{
		{"missing", "", "absent", nil},
		{"null", "/S null /R null /ID null", "null", nil},
		{"wrong", "/S true /R (2) /ID /name", "wrong_type", nil},
		{"dangling", "/S 99 0 R /R 99 0 R /ID 99 0 R", "unverified", nil},
		{"empty", "/S /Custom /R 0 /ID ()", "present", []byte{}},
		{"bytes", "/S /Custom#FF /R -3 /ID <FEFF00FF008000>", "present", []byte{0xfe, 0xff, 0, 0xff, 0, 0x80, 0}},
		{"literal", "/S /Custom /R 9007199254740993 /ID (a\\000\\377\\(b\\))", "present", []byte{'a', 0, 0xff, '(', 'b', ')'}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := graphRead(t, attributeObjects(tc.element, "/RoleMap << /Custom /P >>"))
			n := f.Nodes[0]
			for _, key := range []string{"S", "R", "ID"} {
				if n.Fields[key].State != tc.state {
					t.Fatalf("%s: %+v", key, n.Fields[key])
				}
			}
			id := n.Fields["ID"]
			if id.Text != nil || id.TextError != "" {
				t.Fatal("ID interpreted as text", id)
			}
			if tc.state == "present" && !bytes.Equal(id.Value.Bytes, tc.id) {
				t.Fatalf("ID %x, want %x", id.Value.Bytes, tc.id)
			}
			if tc.name == "bytes" && !bytes.Equal(n.Fields["S"].Value.Name, []byte{'C', 'u', 's', 't', 'o', 'm', 0xff}) {
				t.Fatal("stored type changed", n.Fields["S"])
			}
			if tc.name == "literal" && *n.Fields["R"].Value.Integer != 9007199254740993 {
				t.Fatal("revision precision lost")
			}
			if tc.name == "empty" && string(n.Fields["S"].Value.Name) != "Custom" {
				t.Fatal("RoleMap selected an effective type")
			}
		})
	}
}

func TestStructureAttributeSourcesAndRevisions(t *testing.T) {
	objects := attributeObjects("/S /TD /R 8 /ID <00FF> /A [6 0 R 0 << /O /Layout /BBox [1 2 3 4] >> -2] /C [/Table#FF 3 /Other /Table#FF]",
		"/ClassMap << /Table#FF 7 0 R /Other [<< /O /UnknownOwner /Placement /Inline >> << /O /Table /Scope /Row >>] >>",
		"<< /O /Table /Headers [<00FF> (a\\000b)] /Scope /R#FF /RowSpan 2 >>",
		"<< /O /Table /Headers [<00FF>] /Scope /Column >>")
	f := graphRead(t, objects)
	if !f.Complete {
		t.Fatal(f.Diagnostics)
	}
	n := f.Nodes[0]
	a := n.Attributes
	if a == nil || len(a.Direct) != 2 || len(a.Classes) != 3 {
		t.Fatalf("sources: %+v", a)
	}
	if a.Direct[0].Path != "structure/K/A[0]" || a.Direct[1].Path != "structure/K/A[2]" || a.Direct[0].Slot.Form != "reference" {
		t.Fatal(a.Direct)
	}
	if *a.Direct[0].Revision.Value.Integer != 0 || *a.Direct[1].Revision.Value.Integer != -2 || *n.Fields["R"].Value.Integer != 8 {
		t.Fatal("stored revisions not separated", a)
	}
	if a.Direct[0].Slot.References[0].Ref != (Ref{Object: 6, Generation: 0}) || a.Direct[0].Slot.References[0].Source == nil {
		t.Fatal("attribute reference provenance lost")
	}
	if string(a.Direct[0].Fields["O"].Value.Name) != "Table" || string(a.Direct[1].Fields["O"].Value.Name) != "Layout" {
		t.Fatal("owner changed", a.Direct)
	}
	if len(a.Direct[1].Fields["BBox"].Value.Array) != 4 || *a.Direct[0].Fields["RowSpan"].Value.Integer != 2 {
		t.Fatal("owner-specific syntax missing")
	}
	if !bytes.Equal(a.Direct[0].Headers[0].Value.Bytes, n.Fields["ID"].Value.Bytes) || !bytes.Equal(a.Direct[0].Headers[1].Value.Bytes, []byte{'a', 0, 'b'}) {
		t.Fatal("header bytes changed")
	}
	if !bytes.Equal(a.Direct[0].Fields["Scope"].Value.Name, []byte{'R', 0xff}) || a.Direct[0].Fields["Scope"].Text != nil {
		t.Fatal("Scope decoded or categorized")
	}
	if *a.Classes[0].Revision.Value.Integer != 3 || a.Classes[1].Revision.State != "absent" || a.Classes[2].Revision.State != "absent" {
		t.Fatal("class revision inferred or lost", a.Classes)
	}
	if a.Classes[0].Mapping.Form != "reference" || a.Classes[0].Mapping.References[0].Ref.Object != 7 || len(a.Classes[1].Attributes) != 2 {
		t.Fatal("class map provenance or array order lost", a.Classes)
	}
	if string(a.Classes[1].Attributes[0].Fields["O"].Value.Name) != "UnknownOwner" || a.Classes[0].Attributes[0].Revision.State != "absent" {
		t.Fatal("owner or class/attribute revision conflated")
	}
	if !reflect.DeepEqual(a.Classes[0].Attributes, a.Classes[2].Attributes) {
		t.Fatal("repeated class occurrence was collapsed")
	}
	first, _ := json.Marshal(f)
	second, _ := json.Marshal(graphRead(t, objects))
	if !bytes.Equal(first, second) {
		t.Fatal("attribute observation is nondeterministic")
	}
}

func TestStructureAttributeMalformedAndMissing(t *testing.T) {
	for _, tc := range []struct{ token, state string }{
		{"", "absent"}, {"null", "null"}, {"true", "wrong_type"}, {"99 0 R", "unverified"}, {"<< >>", "present"},
	} {
		t.Run(tc.state, func(t *testing.T) {
			element := "/S /P"
			if tc.token != "" {
				element += " /A " + tc.token
			}
			n := graphRead(t, attributeObjects(element, "")).Nodes[0]
			if n.Fields["A"].State != tc.state {
				t.Fatal(n.Fields["A"])
			}
			if tc.state == "absent" {
				if len(n.Attributes.Direct) != 0 || len(n.Attributes.Classes) != 0 {
					t.Fatal(n.Attributes)
				}
				return
			}
			if len(n.Attributes.Direct) != 1 || n.Attributes.Direct[0].Slot.State != tc.state {
				t.Fatal(n.Attributes.Direct)
			}
			if tc.state == "present" {
				for _, key := range []string{"O", "Headers", "Scope"} {
					if n.Attributes.Direct[0].Fields[key].State != "absent" {
						t.Fatal(n.Attributes.Direct[0])
					}
				}
			}
		})
	}
	f := graphRead(t, attributeObjects("/A [4 null true [] << /O 3 /Headers [() null /Bad 99 0 R] /Scope (Row) >> 2 3] /C [4 null true [] /Missing 0]", ""))
	a := f.Nodes[0].Attributes
	if len(a.Direct) != 6 || len(a.Classes) != 5 {
		t.Fatal(a)
	}
	for i, state := range []string{"wrong_type", "null", "wrong_type", "wrong_type", "present", "wrong_type"} {
		if a.Direct[i].Slot.State != state {
			t.Fatalf("direct %d: %+v", i, a.Direct[i])
		}
	}
	last := a.Direct[4]
	if *last.Revision.Value.Integer != 2 || last.Fields["O"].State != "wrong_type" || last.Fields["Scope"].State != "wrong_type" {
		t.Fatal(last)
	}
	for i, state := range []string{"present", "null", "wrong_type", "unverified"} {
		if last.Headers[i].State != state || last.Headers[i].Text != nil {
			t.Fatal(last.Headers)
		}
	}
	if a.Classes[4].Mapping.State != "absent" || *a.Classes[4].Revision.Value.Integer != 0 {
		t.Fatal(a.Classes)
	}
}

func TestStructureClassMapStatesAndNoInheritance(t *testing.T) {
	for _, tc := range []struct{ classMap, state string }{
		{"", "absent"},
		{"/ClassMap << >>", "absent"},
		{"/ClassMap null", "unverified"},
		{"/ClassMap true", "unverified"},
		{"/ClassMap 99 0 R", "unverified"},
		{"/ClassMap << /X null >>", "null"},
		{"/ClassMap << /X true >>", "wrong_type"},
		{"/ClassMap << /X 99 0 R >>", "unverified"},
		{"/ClassMap << /X << /Scope /Column >> >>", "present"},
	} {
		t.Run(tc.classMap, func(t *testing.T) {
			f := graphRead(t, attributeObjects("/C /X /K << /S /TD /P 5 0 R >>", tc.classMap))
			c := f.Nodes[0].Attributes.Classes[0]
			if c.Mapping.State != tc.state {
				t.Fatal(c)
			}
			if child := f.Nodes[1].Attributes; len(child.Direct) != 0 || len(child.Classes) != 0 {
				t.Fatal("parent attributes inherited", child)
			}
		})
	}
	f := graphRead(t, attributeObjects("/C /X", "/ClassMap << /X [<< /O /Table >> 2 << /O /Layout >>] >>"))
	attrs := f.Nodes[0].Attributes.Classes[0].Attributes
	if len(attrs) != 3 || attrs[0].Revision.State != "absent" || attrs[1].Slot.State != "wrong_type" {
		t.Fatal("ClassMap integers treated as /A revision markers", attrs)
	}
}

func TestStructureUnknownRevisionIsNotAbsence(t *testing.T) {
	f := graphRead(t, attributeObjects("/A [<< /O /Layout >> 99 0 R] /C [/X 99 0 R]", ""))
	a := f.Nodes[0].Attributes
	if len(a.Direct) != 2 || a.Direct[0].Revision.State != "unverified" || a.Direct[1].Slot.State != "unverified" {
		t.Fatal("unresolved /A marker became absence", a.Direct)
	}
	if len(a.Classes) != 2 || a.Classes[0].Revision.State != "unverified" || a.Classes[1].Name.State != "unverified" {
		t.Fatal("unresolved /C marker became absence", a.Classes)
	}
}

func TestStructureClassExpansionSpendsCopyBudget(t *testing.T) {
	objects := attributeObjects("/C [/X /X /X]", "/ClassMap << /X 6 0 R >>",
		"<< /O /Layout /Large ("+string(bytes.Repeat([]byte{'x'}, 20<<10))+") >>")
	doc, err := Read(t.Context(), pdftest.Serialize(objects))
	if err != nil {
		t.Fatal(err)
	}
	doc.reader.limits.Bytes = 64 << 10
	f, err := doc.StructureSyntax(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	hasDiagnostic(t, f, "byte_limit")
	if f.Complete {
		t.Fatal("repeated ClassMap expansion bypassed cumulative copy budget")
	}
}

func TestStructureCommonAttributeSlotStates(t *testing.T) {
	for _, tc := range []struct{ fields, owner, headers, scope string }{
		{"", "absent", "absent", "absent"},
		{"/O null /Headers null /Scope null", "null", "null", "null"},
		{"/O (Table) /Headers /ID /Scope 0", "wrong_type", "wrong_type", "wrong_type"},
		{"/O 99 0 R /Headers 99 0 R /Scope 99 0 R", "unverified", "unverified", "unverified"},
		{"/O /Table /Headers [] /Scope /Unrecognized", "present", "present", "present"},
	} {
		t.Run(tc.fields, func(t *testing.T) {
			f := graphRead(t, attributeObjects("/A << "+tc.fields+" >>", ""))
			a := f.Nodes[0].Attributes.Direct[0]
			for key, state := range map[string]string{"O": tc.owner, "Headers": tc.headers, "Scope": tc.scope} {
				if a.Fields[key].State != state {
					t.Fatalf("%s: %+v", key, a.Fields[key])
				}
			}
			if len(a.Headers) != 0 {
				t.Fatal("Headers array invented", a.Headers)
			}
		})
	}
}

func TestStructureIndirectAttributeMembers(t *testing.T) {
	f := graphRead(t, attributeObjects("/S 6 0 R /R 7 0 R /ID 8 0 R /A 9 0 R /C 10 0 R", "/ClassMap 11 0 R",
		"/Custom", "12", "<FF00FE>", "[12 0 R 7 0 R]", "[/X 7 0 R]", "<< /X 12 0 R >>",
		"<< /O 13 0 R /Headers 14 0 R /Scope 15 0 R >>", "/Table", "[8 0 R]", "/C#FFlumn"))
	if !f.Complete {
		t.Fatal(f.Diagnostics)
	}
	n := f.Nodes[0]
	for _, key := range []string{"S", "R", "ID", "A", "C"} {
		if n.Fields[key].Form != "reference" {
			t.Fatalf("%s: %+v", key, n.Fields[key])
		}
	}
	a := n.Attributes.Direct[0]
	if a.Revision.Form != "reference" || *a.Revision.Value.Integer != 12 || n.Attributes.Classes[0].Revision.Form != "reference" {
		t.Fatal("indirect revision lost")
	}
	for _, key := range []string{"O", "Headers", "Scope"} {
		if a.Fields[key].Form != "reference" {
			t.Fatalf("%s: %+v", key, a.Fields[key])
		}
	}
	if a.Headers[0].Form != "reference" || !bytes.Equal(a.Headers[0].Value.Bytes, n.Fields["ID"].Value.Bytes) || !bytes.Equal(a.Fields["Scope"].Value.Name, []byte{'C', 0xff, 'l', 'u', 'm', 'n'}) {
		t.Fatal(a)
	}
}

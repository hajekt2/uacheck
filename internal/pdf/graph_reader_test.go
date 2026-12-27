package pdf

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"ua1.dev/uacheck/internal/pdftest"
)

func graphObjects() []string {
	return []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R /Outlines 8 0 R >>",
		"<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << >> /StructParents null >>",
		"<< /Type /StructTreeRoot /K [5 0 R 6 0 R] /RoleMap << /A /B /B /P /X#2359 /P >> /ClassMap << /C << /O /Layout /SpaceBefore 2 >> >> /ParentTree 7 0 R >>",
		"<< /Type /StructElem /S /A#23B /P 4 0 R /Pg 3 0 R /K [0 << /Type /MCR /Pg 3 0 R /MCID 2 >> << /Type /OBJR /Obj 3 0 R >>] /ID (id) /Lang (en) /Alt <FEFF0041> /ActualText () /A [<< /O /Layout >> 2] /C [/C 1] >>",
		"<< /S /P /P 4 0 R >>",
		"<< /Nums [0 [5 0 R null] 1 6 0 R] /Limits [0 1] >>",
		"<< /Type /Outlines /First 9 0 R /Last 10 0 R /Count 3 >>",
		"<< /Title <FEFF0041> /Parent 8 0 R /Next 10 0 R /First 11 0 R /Last 11 0 R /Count 1 /Dest [3 0 R /XYZ null 10 0] >>",
		"<< /Title (B) /Parent 8 0 R /Prev 9 0 R /A << /S /GoTo /D (named) >> >>",
		"<< /Title <EFBBBF43> /Parent 9 0 R /Dest /Named >>",
	}
}

func graphRead(t *testing.T, objects []string) *StructureFacts {
	t.Helper()
	doc, err := ReadStructure(t.Context(), pdftest.Serialize(objects))
	if err != nil {
		t.Fatal(err)
	}
	return doc.Structure
}

func hasDiagnostic(t *testing.T, f *StructureFacts, code string) {
	t.Helper()
	for _, d := range f.Diagnostics {
		if d.Code == code {
			return
		}
	}
	t.Fatalf("missing %s in %+v", code, f.Diagnostics)
}

func TestStructureSyntaxOrderAndFacts(t *testing.T) {
	f := graphRead(t, graphObjects())
	if !f.Complete {
		t.Fatal(f.Diagnostics)
	}
	var kinds []string
	for _, n := range f.Nodes {
		kinds = append(kinds, n.Kind)
	}
	if !reflect.DeepEqual(kinds, []string{"element", "mcid", "mcr", "objr", "element"}) {
		t.Fatal(kinds)
	}
	first := f.Nodes[0]
	if string(first.Fields["S"].Value.Name) != "A#B" || first.Source == nil || first.Source.Offset == nil {
		t.Fatal(first)
	}
	if first.Fields["Alt"].Text.Text != "A" || first.Fields["ActualText"].Text.Text != "" || first.Fields["E"].State != "absent" {
		t.Fatal(first.Fields)
	}
	if len(f.RoleEdges) != 3 || f.RoleEdges[0].Terminal || !f.RoleEdges[1].Terminal || string(f.RoleEdges[2].Name) != "X#59" {
		t.Fatal(f.RoleEdges)
	}
	if len(f.ParentTree) != 2 || len(f.ParentTree[0].Targets) != 2 || f.ParentTree[0].Targets[1].State != "null" {
		t.Fatal(f.ParentTree)
	}
	if len(f.ParentKeys) != 1 || f.ParentKeys[0].StructParents.State != "null" || f.ParentKeys[0].StructParent.State != "absent" {
		t.Fatal(f.ParentKeys)
	}
	var titles []string
	for _, n := range f.OutlineNodes {
		titles = append(titles, n.Fields["Title"].Text.Text)
	}
	if !reflect.DeepEqual(titles, []string{"A", "C", "B"}) {
		t.Fatal(titles)
	}
	if f.OutlineNodes[0].Fields["destination"].Value.Kind != "array" || f.OutlineNodes[2].Fields["action_destination"].Value.Kind != "string" {
		t.Fatal(f.OutlineNodes)
	}
	data, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := json.Marshal(graphRead(t, graphObjects()))
	if !bytes.Equal(data, again) {
		t.Fatal("nondeterministic graph")
	}
}

func TestStructureSourceStates(t *testing.T) {
	for _, tc := range []struct{ token, state, form string }{
		{"", "absent", ""}, {"/StructTreeRoot null", "null", "direct"},
		{"/StructTreeRoot 12", "wrong_type", "direct"}, {"/StructTreeRoot << /K null >>", "present", "direct"},
		{"/StructTreeRoot 4 0 R", "present", "reference"}, {"/StructTreeRoot 99 0 R", "unverified", "reference"},
		{"/StructTreeRoot 4 1 R", "unverified", "reference"},
	} {
		t.Run(tc.token, func(t *testing.T) {
			o := graphObjects()
			o[0] = "<< /Type /Catalog /Pages 2 0 R " + tc.token + " >>"
			f := graphRead(t, o)
			if f.Root.State != tc.state || f.Root.Form != tc.form {
				t.Fatal(f.Root)
			}
		})
	}
	for _, tc := range []struct{ token, state string }{{"null", "null"}, {"12 0 R", "null"}, {"true", "wrong_type"}, {"(en)", "present"}} {
		o := graphObjects()
		o[4] = "<< /S /P /P 4 0 R /Lang " + tc.token + " >>"
		o = append(o, "null")
		f := graphRead(t, o)
		if f.Nodes[0].Fields["Lang"].State != tc.state {
			t.Fatal(f.Nodes[0])
		}
	}
}

func TestStructureHostileDiagnostics(t *testing.T) {
	cases := []struct {
		name              string
		object            int
		replacement, code string
	}{
		{"cycle", 4, "<< /S /P /P 4 0 R /K 5 0 R >>", "cycle"},
		{"root-cycle", 3, "<< /K 4 0 R >>", "cycle"},
		{"shared", 3, "<< /K [5 0 R 5 0 R] >>", "shared_node"},
		{"parent", 4, "<< /S /P /P 3 0 R >>", "parent_mismatch"},
		{"dangling", 4, "<< /S /P /P 4 0 R /K 99 0 R >>", "dangling_reference"},
		{"generation", 4, "<< /S /P /P 4 0 R /K 6 1 R >>", "dangling_reference"},
		{"wrong-child", 4, "<< /S /P /P 4 0 R /K true >>", "wrong_type"},
		{"role-cycle", 3, "<< /RoleMap << /A /B /B /A >> >>", "role_map_cycle"},
		{"role-type", 3, "<< /RoleMap << /A true >> >>", "wrong_type"},
		{"outline-cycle", 9, "<< /Title (B) /Parent 8 0 R /Next 9 0 R >>", "cycle"},
		{"outline-shared", 9, "<< /Title (B) /Parent 8 0 R /Prev 9 0 R /First 11 0 R /Last 11 0 R >>", "shared_node"},
		{"outline-parent", 8, "<< /Title (A) /Parent 3 0 R /Next 10 0 R >>", "parent_mismatch"},
		{"outline-prev", 9, "<< /Title (B) /Parent 8 0 R >>", "outline_prev_mismatch"},
		{"outline-last", 7, "<< /First 9 0 R /Last 11 0 R >>", "outline_last_mismatch"},
		{"number-odd", 6, "<< /Nums [1] >>", "number_tree_odd_nums"},
		{"number-dupe", 6, "<< /Nums [1 [] 1 []] >>", "number_tree_duplicate_key"},
		{"number-order", 6, "<< /Nums [1 [] 0 []] >>", "number_tree_key_order"},
		{"number-limits", 6, "<< /Limits [1] >>", "number_tree_limits_type"},
		{"number-cycle", 6, "<< /Kids [7 0 R] >>", "cycle"},
		{"destination-dangling", 8, "<< /Title (A) /Parent 8 0 R /Next 10 0 R /Dest [99 0 R /Fit] >>", "dangling_reference"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			o := graphObjects()
			o[tc.object] = tc.replacement
			f := graphRead(t, o)
			hasDiagnostic(t, f, tc.code)
			if f.Complete {
				t.Fatal("diagnostic marked complete")
			}
		})
	}
	o := graphObjects()
	o = append(o, "12 0 R")
	o[4] = "<< /S /P /P 4 0 R /K 12 0 R >>"
	hasDiagnostic(t, graphRead(t, o), "reference_cycle")
}

// TestStructureTextStringValueUnknown pins the value-level unknown: a declared
// text field whose bytes do not decode keeps the walk complete, records the
// failure on its own slot, and leaves the rest of the walk decided.
func TestStructureTextStringValueUnknown(t *testing.T) {
	o := graphObjects()
	o[4] = "<< /Type /StructElem /S /A#23B /P 4 0 R /Pg 3 0 R /K [] /Lang (en) /Alt <FEFF00> >>"
	f := graphRead(t, o)
	hasDiagnostic(t, f, "text_string_invalid")
	if !f.Complete {
		t.Fatal("an undecodable text string cleared the walk")
	}
	var elements []GraphNode
	for _, n := range f.Nodes {
		if n.Kind == "element" {
			elements = append(elements, n)
		}
	}
	if len(elements) != 2 {
		t.Fatalf("the walk did not reach every element: %d", len(elements))
	}
	bad := elements[0].Fields["Alt"]
	if bad.State != "present" || bad.Text != nil || bad.TextError == "" {
		t.Fatalf("the slot does not carry the unknown: %+v", bad)
	}
	if lang := elements[0].Fields["Lang"]; lang.Text == nil || lang.Text.Text != "en" {
		t.Fatalf("a decodable string on the same element is not decided: %+v", lang)
	}
	if later := elements[1].Fields["S"]; later.State != "present" {
		t.Fatalf("the element after the unknown is not decided: %+v", later)
	}
}

func TestStructureBoundsAndCancellation(t *testing.T) {
	doc, err := Read(t.Context(), pdftest.Serialize(graphObjects()))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		limits GraphLimits
		code   string
	}{
		{GraphLimits{Depth: 64, Nodes: 1, Work: 100000}, "node_limit"},
		{GraphLimits{Depth: 1, Nodes: 10000, Work: 100000}, "depth_limit"},
		{GraphLimits{Depth: 64, Nodes: 10000, Work: 5}, "work_limit"},
	} {
		f, err := doc.StructureSyntaxWithLimits(t.Context(), tc.limits)
		if err != nil {
			t.Fatal(err)
		}
		hasDiagnostic(t, f, tc.code)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := doc.StructureSyntax(ctx); err == nil {
		t.Fatal("cancellation lost")
	}
	if _, err := doc.StructureSyntaxWithLimits(t.Context(), GraphLimits{}); err == nil {
		t.Fatal("invalid limits accepted")
	}
	if _, err := (&Document{}).StructureSyntax(context.Background()); err == nil {
		t.Fatal("missing reader accepted")
	}
	o := graphObjects()
	o[7] = "<< /First 12 0 R >>"
	for i := 12; i < 2012; i++ {
		o = append(o, fmt.Sprintf("<< /Title (x) /Parent 8 0 R /Next %d 0 R >>", i+1))
	}
	f := graphRead(t, o)
	if len(f.OutlineNodes) == 0 || len(f.OutlineNodes) > 2000 {
		t.Fatal("outline bounds lost")
	}
	for _, n := range f.OutlineNodes {
		if len(n.Path) > 100 {
			t.Fatal("sibling path grew without bound")
		}
	}
}

func TestStructureReferenceIdentityAndExactIntegers(t *testing.T) {
	o := graphObjects()
	o[4] = "<< /S /P /P 4 0 R /K 9007199254740993 >>"
	f := graphRead(t, o)
	if *f.Nodes[1].Fields["MCID"].Value.Integer != 9007199254740993 {
		t.Fatal("integer precision lost")
	}
	data := bytes.Replace(pdftest.Serialize(graphObjects()), []byte("5 0 obj"), []byte("9 0 obj"), 1)
	doc, err := ReadStructure(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	hasDiagnostic(t, doc.Structure, "reference_identity_unverified")
}

func TestStructurePhysicalDiagnosticStates(t *testing.T) {
	doc, err := Read(t.Context(), pdftest.Serialize(graphObjects()))
	if err != nil {
		t.Fatal(err)
	}
	doc.CatalogRef = nil
	f, err := doc.StructureSyntax(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	hasDiagnostic(t, f, "catalog_identity_unavailable")
	if f.Root.State != "unverified" {
		t.Fatal("unavailable catalog became absence")
	}
	for _, tc := range []struct{ old, replacement, code string }{
		{"/Lang (en)", "!Lang (en)", "source_syntax_invalid"},
		{"/Alt ", "/ID  ", "duplicate_keys"},
	} {
		doc, err := Read(t.Context(), pdftest.Serialize(graphObjects()))
		if err != nil {
			t.Fatal(err)
		}
		doc.reader.checkInput = bytes.Replace(doc.reader.checkInput, []byte(tc.old), []byte(tc.replacement), 1)
		f, err := doc.StructureSyntax(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		hasDiagnostic(t, f, tc.code)
	}
	doc, err = Read(t.Context(), pdftest.Serialize(graphObjects()))
	if err != nil {
		t.Fatal(err)
	}
	doc.reader.limits.Bytes = 20
	f, err = doc.StructureSyntax(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	hasDiagnostic(t, f, "byte_limit")
}

func TestStructureReferenceChainsAndDestinationForms(t *testing.T) {
	o := graphObjects()
	o[3] = "<< /K 12 0 R /RoleMap 13 0 R >>"
	o = append(o, "[5 0 R 6 0 R]", "<< /A 14 0 R >>", "/P")
	f := graphRead(t, o)
	if f.RoleEdges[0].Mapping.Form != "reference" || string(f.RoleEdges[0].Target) != "P" {
		t.Fatal(f.RoleEdges)
	}
	if f.Edges[0].Slot.Form != "reference" || f.Edges[0].Slot.References[0].Source == nil {
		t.Fatal(f.Edges)
	}
	for _, dest := range []string{"/Named", "(named)", "<< /D [3 0 R /Fit] >>", "[3 0 R /Fit]", "[3 0 R /FitB]", "[3 0 R /FitH 4]", "[3 0 R /FitV 4]", "[3 0 R /FitR 1 2 3 4]", "[3 0 R /FitBH 4]", "[3 0 R /FitBV 4]"} {
		o := graphObjects()
		o[8] = "<< /Title (A) /Parent 8 0 R /Next 10 0 R /Dest " + dest + " >>"
		f := graphRead(t, o)
		if f.OutlineNodes[0].Fields["destination"].State != "present" {
			t.Fatal(dest)
		}
	}
}

func TestStructureStandardRepresentations(t *testing.T) {
	original := pdftest.Serialize(graphObjects())
	for _, compressed := range []bool{false, true} {
		conf := model.NewStatelessConfiguration()
		conf.ValidationMode = model.ValidationStrict
		conf.WriteXRefStream, conf.WriteObjectStream = true, compressed
		cpu, err := api.ReadContext(t.Context(), bytes.NewReader(original), conf)
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := api.WriteContext(t.Context(), cpu, &out); err != nil {
			t.Fatal(err)
		}
		doc, err := ReadStructure(t.Context(), out.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		f := doc.Structure
		if doc.Facts.XRefKind != "stream" || len(f.Nodes) != 5 || len(f.OutlineNodes) != 3 || f.OutlineNodes[0].Fields["Title"].Text.Text != "A" {
			t.Fatal("stream graph changed", f.Diagnostics)
		}
		if compressed && !doc.Facts.ObjectStreamsUsed {
			t.Fatal("test did not exercise compressed objects")
		}
		if compressed && f.Nodes[0].Source.Stream == nil {
			t.Fatal("compressed physical identity missing")
		}
	}
	encrypted, err := pdftest.EncryptWithRC4Passwords(t.Context(), original, "", "owned-owner")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := ReadStructure(t.Context(), encrypted)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Structure.OutlineNodes) != 3 || doc.Structure.OutlineNodes[0].Fields["Title"].Text.Text != "A" {
		t.Fatal("encrypted title bytes were not decrypted")
	}
	// A valid same-generation incremental replacement exposes the selected role
	// and its new physical offset without changing validation admission.
	previous, _, err := classicStartXRef(original)
	if err != nil {
		t.Fatal(err)
	}
	var updated bytes.Buffer
	updated.Write(original)
	offset := updated.Len()
	updated.WriteString("6 0 obj\n<< /S /Custom /P 4 0 R >>\nendobj\n")
	xref := updated.Len()
	fmt.Fprintf(&updated, "xref\n6 1\n%010d 00000 n \ntrailer\n<< /Size 12 /Root 1 0 R /Prev %d >>\nstartxref\n%d\n%%%%EOF\n", offset, previous, xref)
	doc, err = ReadStructure(t.Context(), updated.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	last := doc.Structure.Nodes[len(doc.Structure.Nodes)-1]
	if string(last.Fields["S"].Value.Name) != "Custom" || *last.Source.Offset != int64(offset) {
		t.Fatal("incremental identity lost")
	}
}

func TestStructureDirectParentAndBinaryNames(t *testing.T) {
	o := graphObjects()
	o[3] = "<< /K << /S /#ff /P 4 0 R /K << /S /Child /P 4 0 R >> >> >>"
	f := graphRead(t, o)
	if !bytes.Equal(f.Nodes[0].Fields["S"].Value.Name, []byte{255}) {
		t.Fatal("binary name was converted to UTF-8")
	}
	hasDiagnostic(t, f, "parent_identity_unavailable")
	b, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(b, []byte(`"name_bytes":"/w=="`)) {
		t.Fatal("binary name bytes lost in JSON")
	}
}

func TestStructureUnknownTypeAndHybrid(t *testing.T) {
	o := graphObjects()
	o[4] = "<< /Type /Unknown /P 4 0 R >>"
	f := graphRead(t, o)
	hasDiagnostic(t, f, "unexpected_child_type")
	conf := model.NewStatelessConfiguration()
	conf.ValidationMode = model.ValidationStrict
	conf.WriteObjectStream, conf.WriteXRefStream = true, true
	cpu, err := api.ReadContext(t.Context(), bytes.NewReader(pdftest.Serialize(graphObjects())), conf)
	if err != nil {
		t.Fatal(err)
	}
	var stream bytes.Buffer
	if err := api.WriteContext(t.Context(), cpu, &stream); err != nil {
		t.Fatal(err)
	}
	doc, err := Read(t.Context(), stream.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	offset, token, err := classicStartXRef(stream.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	var hybrid bytes.Buffer
	hybrid.Write(stream.Bytes()[:token])
	xref := hybrid.Len()
	size := 0
	hybrid.WriteString("xref\n0 1\n0000000000 65535 f \n")
	for _, s := range doc.Objects {
		size = max(size, s.Object+1)
		if s.Free || s.Stream != nil || s.Offset == nil || s.Generation == nil {
			continue
		}
		fmt.Fprintf(&hybrid, "%d 1\n%010d %05d n \n", s.Object, *s.Offset, *s.Generation)
	}
	fmt.Fprintf(&hybrid, "trailer\n<< /Size %d /Root %d %d R /XRefStm %d >>\nstartxref\n%d\n%%%%EOF\n", size, doc.CatalogRef.Object, doc.CatalogRef.Generation, offset, xref)
	doc, err = ReadStructure(t.Context(), hybrid.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if doc.Facts.XRefKind != "hybrid" || len(doc.Structure.Nodes) != 5 || len(doc.Structure.OutlineNodes) != 3 {
		t.Fatal("hybrid graph changed")
	}
}

func TestStructureNestedNumberTreeAndVerifiedUnreadableSource(t *testing.T) {
	o := graphObjects()
	o[6] = "<< /Kids [12 0 R 13 0 R] >>"
	o = append(o, "<< /Limits [0 0] /Nums [0 [5 0 R]] >>", "<< /Limits [1 1] /Nums [1 6 0 R] >>")
	f := graphRead(t, o)
	if len(f.ParentTreeNodes) != 3 || len(f.ParentTreeNodes[0].Children) != 2 || len(f.ParentTree) != 2 || *f.ParentTree[1].Key.Value.Integer != 1 {
		t.Fatal(f.ParentTreeNodes)
	}
	doc, err := Read(t.Context(), pdftest.Serialize(graphObjects()))
	if err != nil {
		t.Fatal(err)
	}
	doc.reader.checkInput = bytes.Replace(doc.reader.checkInput, []byte("/Lang (en)"), []byte("!Lang (en)"), 1)
	f, err = doc.StructureSyntax(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	hasDiagnostic(t, f, "source_syntax_invalid")
	edge := f.Edges[1].Slot
	if edge.State != "unverified" || len(edge.References) != 1 || !edge.References[0].Verified {
		t.Fatal("unreadable syntax erased physical identity", edge)
	}
}

func TestStructureUnavailableSyntaxAndDecryptedStrings(t *testing.T) {
	doc, err := Read(t.Context(), pdftest.Serialize(graphObjects()))
	if err != nil {
		t.Fatal(err)
	}
	doc.reader.checkInput = bytes.Replace(doc.reader.checkInput, []byte("/A#23B"), []byte("/#GGAB"), 1)
	f, err := doc.StructureSyntax(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	hasDiagnostic(t, f, "source_syntax_unavailable")
	encrypted, err := pdftest.EncryptWithRC4Passwords(t.Context(), pdftest.Serialize(graphObjects()), "", "owned-owner")
	if err != nil {
		t.Fatal(err)
	}
	doc, err = Read(t.Context(), encrypted)
	if err != nil {
		t.Fatal(err)
	}
	f, err = doc.StructureSyntax(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ref := f.OutlineNodes[0].Ref
	// Simulate an unavailable decrypted string while keeping the physical source
	// intact. The observer must never decode ciphertext as a fallback.
	dict := doc.reader.cpu.Table[ref.Object].Object.(types.Dict)
	dict["Title"] = types.Boolean(true)
	// Explicit-limit reads bypass the cache after this test-only mutation.
	f, err = doc.StructureSyntaxWithLimits(t.Context(), GraphLimits{Depth: 64, Nodes: 10000, Work: 100000})
	if err != nil {
		t.Fatal(err)
	}
	hasDiagnostic(t, f, "string_decryption_unavailable")
	if f.OutlineNodes[0].Fields["Title"].State != "unverified" || f.OutlineNodes[0].Fields["Title"].Text != nil {
		t.Fatal("ciphertext supplied a title")
	}
}

func TestStructureRepeatedAttributeBytesAreBounded(t *testing.T) {
	o := graphObjects()
	o[3] = "<< /K [5 0 R 6 0 R] >>"
	o[4] = "<< /S /P /P 4 0 R /A 12 0 R >>"
	o[5] = "<< /S /P /P 4 0 R /A 12 0 R >>"
	o = append(o, "<< /Large ("+string(bytes.Repeat([]byte{'x'}, 40<<10))+") >>")
	doc, err := Read(t.Context(), pdftest.Serialize(o))
	if err != nil {
		t.Fatal(err)
	}
	// Each physical object fits. Repeated output copies exceed the cumulative
	// ceiling even though the shared attribute dictionary is parsed only once.
	doc.reader.limits.Bytes = 64 << 10
	f, err := doc.StructureSyntax(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	hasDiagnostic(t, f, "byte_limit")
	if f.Complete {
		t.Fatal("repeated attribute bytes bypassed graph budget")
	}
}

func TestStructureIndirectDepthAndRootReferenceChain(t *testing.T) {
	o := graphObjects()
	o[0] = "<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 12 0 R >>"
	o = append(o, "13 0 R", "4 0 R")
	f := graphRead(t, o)
	if len(f.Root.References) != 3 || f.Root.References[2].Ref.Object != 4 || len(f.Nodes) != 5 {
		t.Fatal("root reference chain lost", f.Root)
	}
	for _, r := range f.Root.References {
		if !r.Verified || r.Source == nil {
			t.Fatal("root hop lacks physical identity")
		}
	}
	o = graphObjects()
	o[3] = "<< /K 12 0 R >>"
	for i := 12; i < 90; i++ {
		parent := i - 1
		if i == 12 {
			parent = 4
		}
		next := fmt.Sprintf(" /K %d 0 R", i+1)
		if i == 89 {
			next = ""
		}
		o = append(o, fmt.Sprintf("<< /S /P /P %d 0 R%s >>", parent, next))
	}
	f = graphRead(t, o)
	hasDiagnostic(t, f, "depth_limit")
	if len(f.Nodes) == 0 || len(f.Nodes) > 65 {
		t.Fatal("indirect graph depth was not bounded")
	}
}

func TestStructureRepeatedMCIDOccurrences(t *testing.T) {
	for _, token := range []string{"0", "12 0 R"} {
		t.Run(token, func(t *testing.T) {
			o := graphObjects()
			o[1] = "<< /Type /Pages /Count 2 /Kids [3 0 R 13 0 R] >>"
			o[4] = "<< /S /P /P 4 0 R /Pg 3 0 R /K " + token + " >>"
			o[5] = "<< /S /P /P 4 0 R /Pg 13 0 R /K " + token + " >>"
			o = append(o, "0", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << >> >>")
			f := graphRead(t, o)
			if !f.Complete || len(f.Nodes) != 4 {
				t.Fatalf("nodes=%+v diagnostics=%+v", f.Nodes, f.Diagnostics)
			}
			for i, path := range []string{"structure/K[0]/K", "structure/K[1]/K"} {
				n := f.Nodes[2*i+1]
				if n.Kind != "mcid" || n.Path != path || *n.Fields["MCID"].Value.Integer != 0 {
					t.Fatal(n)
				}
				if token != "0" && (n.Ref == nil || n.Ref.Object != 12 || len(n.Fields["MCID"].References) != 1 || !n.Fields["MCID"].References[0].Verified) {
					t.Fatal(n)
				}
			}
		})
	}
}

func TestStructureParentTreeAliasProvenance(t *testing.T) {
	o := graphObjects()
	o[6] = "<< /Kids [12 0 R] >>"
	o = append(o, "13 0 R", "<< /Limits [0 0] /Nums [0 [5 0 R]] >>")
	f := graphRead(t, o)
	if !f.Complete || len(f.ParentTreeNodes) != 2 {
		t.Fatalf("nodes=%+v diagnostics=%+v", f.ParentTreeNodes, f.Diagnostics)
	}
	// Inspect the serialized contract, including every followed alias and source.
	data, err := json.Marshal(f.ParentTreeNodes[1])
	if err != nil {
		t.Fatal(err)
	}
	var node struct {
		Slot   GraphSlot     `json:"slot"`
		Source *ObjectSource `json:"source"`
	}
	if err := json.Unmarshal(data, &node); err != nil {
		t.Fatal(err)
	}
	if node.Source == nil || node.Source.Offset == nil || len(node.Slot.References) != 2 {
		t.Fatalf("missing ParentTree provenance: %s", data)
	}
	if node.Slot.State != "present" || node.Slot.Form != "reference" || node.Slot.Value == nil || node.Slot.Value.Kind != "dictionary" || !reflect.DeepEqual(node.Source, node.Slot.References[1].Source) {
		t.Fatalf("incorrect resolved ParentTree slot: %s", data)
	}
	for i, hop := range node.Slot.References {
		if hop.Ref != (Ref{Object: 12 + i}) || !hop.Verified || hop.Source == nil || hop.Source.Offset == nil {
			t.Fatalf("hop %d: %+v", i, hop)
		}
	}
}

func TestStructureRepeatedMCIDNodeBudget(t *testing.T) {
	o := graphObjects()
	o[3] = "<< /K [12 0 R 12 0 R 12 0 R] >>"
	o = append(o, "0")
	doc, err := Read(t.Context(), pdftest.Serialize(o))
	if err != nil {
		t.Fatal(err)
	}
	f, err := doc.StructureSyntaxWithLimits(t.Context(), GraphLimits{Depth: 64, Nodes: 2, Work: 100000})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Nodes) != 2 || f.Complete {
		t.Fatalf("nodes=%+v complete=%v", f.Nodes, f.Complete)
	}
	hasDiagnostic(t, f, "node_limit")
	for _, d := range f.Diagnostics {
		if d.Code == "shared_node" {
			t.Fatal("scalar deduplication bypassed node accounting")
		}
	}
}

func TestStructureWorkRange(t *testing.T) {
	doc, err := Read(t.Context(), pdftest.Serialize(graphObjects()))
	if err != nil {
		t.Fatal(err)
	}
	base := DefaultLimits().Nodes
	for _, work := range []int{base, 2 * base, 4 * base, 8 * base} {
		f, err := doc.StructureSyntaxWithLimits(t.Context(), GraphLimits{Depth: 64, Nodes: 10000, Work: work})
		if err != nil || !f.Complete {
			t.Fatalf("work=%d facts=%+v err=%v", work, f, err)
		}
	}
	if _, err := doc.StructureSyntaxWithLimits(t.Context(), GraphLimits{Depth: 64, Nodes: 10000, Work: 8*base + 1}); err == nil {
		t.Fatal("work above the ceiling accepted")
	}
}

// A structure tree whose kid walk needs more than the loading work budget but
// less than the default ceiling reaches the role map. At the one-times
// loading ceiling the same document stops with work_limit and an unverified
// RoleMap.
func TestStructureDefaultWorkReachesRoleMap(t *testing.T) {
	// 3,500 typed children need about 137,000 charges: above 1x, below 2x.
	doc, err := Read(t.Context(), pdftest.Serialize(pdftest.WorkCeilingStructureObjects(3500)))
	if err != nil {
		t.Fatal(err)
	}
	one, err := doc.StructureSyntaxWithLimits(t.Context(), GraphLimits{Depth: DefaultLimits().Depth, Nodes: 10000, Work: DefaultLimits().Nodes})
	if err != nil {
		t.Fatal(err)
	}
	hasDiagnostic(t, one, "work_limit")
	if one.Complete || one.RoleMap.State != "unverified" {
		t.Fatalf("one-times ceiling reached the role map: complete=%v rolemap=%s", one.Complete, one.RoleMap.State)
	}
	f, err := doc.StructureSyntax(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !f.Complete || f.RoleMap.State != "present" || !f.RoleMapComplete || len(f.RoleEdges) != 1 {
		t.Fatalf("default ceiling did not reach the role map: complete=%v rolemap=%+v edges=%+v diagnostics=%+v", f.Complete, f.RoleMap, f.RoleEdges, f.Diagnostics)
	}
	edge := f.RoleEdges[0]
	if string(edge.Name) != "Probe" || edge.Mapping.State != "present" || string(edge.Target) != "Span" || !edge.Terminal {
		t.Fatalf("role edge=%+v", edge)
	}
}

// A structure tree that needs more than the default ceiling stays limited
// there: work_limit, an unverified role map and a partial snapshot. No flat kid
// tree can reach the ceiling itself, because the 10,000-node ceiling stops it
// near four times the loading budget, so the read limits size the default
// instead: 20,000 loading nodes give 160,000 work charges, below the tree.
func TestStructureDefaultWorkStillLimitedAboveCeiling(t *testing.T) {
	// 7,000 typed children need about 273,000 charges, above the 8x default of
	// these read limits.
	doc, err := ReadWithLimits(t.Context(), pdftest.Serialize(pdftest.WorkCeilingStructureObjects(7000)), Limits{Timeout: DefaultLimits().Timeout, Bytes: DefaultLimits().Bytes, Pages: DefaultLimits().Pages, Nodes: 20000, Depth: DefaultLimits().Depth})
	if err != nil {
		t.Fatal(err)
	}
	f, err := doc.StructureSyntax(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	hasDiagnostic(t, f, "work_limit")
	if f.Complete || f.RoleMap.State != "unverified" || len(f.RoleEdges) != 0 {
		t.Fatalf("above-ceiling tree reached the role map: complete=%v rolemap=%+v edges=%d", f.Complete, f.RoleMap, len(f.RoleEdges))
	}
}

// A structure tree that needs more than twice the loading work budget but less
// than the default ceiling completes and reaches its role map.
func TestStructureDefaultWorkReachesRoleMapBeyondTwice(t *testing.T) {
	// 7,000 typed children need about 273,000 charges, above twice the
	// loading budget.
	doc, err := Read(t.Context(), pdftest.Serialize(pdftest.WorkCeilingStructureObjects(7000)))
	if err != nil {
		t.Fatal(err)
	}
	f, err := doc.StructureSyntax(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !f.Complete || f.RoleMap.State != "present" || !f.RoleMapComplete || len(f.RoleEdges) != 1 {
		t.Fatalf("above-twice tree did not reach the role map: complete=%v rolemap=%+v edges=%d diagnostics=%+v", f.Complete, f.RoleMap, len(f.RoleEdges), f.Diagnostics)
	}
}

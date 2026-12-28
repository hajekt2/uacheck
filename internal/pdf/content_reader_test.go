package pdf

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/filter"
	cpu "github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"ua1.dev/uacheck/internal/pdftest"
)

func contentObjects(content string) []string {
	return []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 5 0 R >>",
		"<< /Type /Pages /Count 1 /Kids [3 0 R] /Resources << /Properties << /P0 << /MCID 0 >> >> /XObject << /Fm 8 0 R >> >> >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /StructParents 0 /Contents 4 0 R >>",
		pdftest.Stream("", content),
		"<< /Type /StructTreeRoot /K [6 0 R] /ParentTree 7 0 R >>",
		"<< /Type /StructElem /S /P /P 5 0 R /Pg 3 0 R /K [0] >>",
		"<< /Nums [0 [6 0 R] 1 [6 0 R]] >>",
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << >> /StructParents 1", "/Span << /MCID 0 >> BDC BT (form) Tj ET EMC"),
	}
}

func readContent(t *testing.T, objects []string) *ContentFacts {
	t.Helper()
	d, err := ReadStructure(t.Context(), pdftest.Serialize(objects))
	if err != nil {
		t.Fatal(err)
	}
	return d.Content
}

func contentDiagnostic(f *ContentFacts, code string) bool {
	for _, d := range f.Diagnostics {
		if d.Code == code {
			return true
		}
	}
	return false
}

func TestContentMarkedPropertiesTextAndSources(t *testing.T) {
	text := "% BDC EMC\n/P /P0 BDC BT (EMC (nested) \\) Tj) Tj ET /Artifact << /Type /Pagination /Subtype /Header >> BDC EMC EMC BT [(a) -12 <454D43>] TJ (b) ' 1 2 (c) \" ET"
	o := contentObjects(text)
	o[6] = "<< /Nums [0 [6 0 R]] >>"
	f := readContent(t, o)
	if !f.Complete || !f.Parsed || len(f.Contexts) != 1 {
		t.Fatal(f.Diagnostics)
	}
	c := f.Contexts[0]
	if len(c.Marked) != 2 || c.Marked[0].MCID == nil || *c.Marked[0].MCID != 0 || !c.Marked[1].Artifact || c.Marked[1].Parent == nil || *c.Marked[1].Parent != 0 || c.Marked[0].End == nil {
		t.Fatalf("marked %+v", c.Marked)
	}
	if string(c.Marked[1].ArtifactType.Value.Name) != "Pagination" || string(c.Marked[1].ArtifactSubtype.Value.Name) != "Header" || c.TextInside != 1 || c.TextOutside != 3 {
		t.Fatalf("context %+v", c)
	}
	if c.Streams[0].Slot.References[0].Source.Offset == nil || c.Marked[0].Start.Stream.Object != 4 || c.Marked[0].Start.Offset != 10 {
		t.Fatal("lost physical or decoded source", c)
	}
	if len(f.Links) != 1 || len(f.Links[0].StructurePaths) != 1 || len(f.Links[0].ParentTreePaths) != 1 || !f.Links[0].Conclusive {
		t.Fatal(f.Links)
	}
	a, _ := json.Marshal(f)
	b, _ := json.Marshal(readContent(t, o))
	if !bytes.Equal(a, b) {
		t.Fatal("nondeterministic")
	}
}

func TestContentArraysCarryOperandsAndNesting(t *testing.T) {
	o := contentObjects("/Span << /MCID 0 >>")
	o[2] = strings.ReplaceAll(o[2], "4 0 R", "[4 0 R 9 0 R]")
	o = append(o, pdftest.Stream("", "BDC BT (x) Tj ET EMC"))
	o[6] = "<< /Nums [0 [6 0 R]] >>"
	f := readContent(t, o)
	if !f.Complete || len(f.Contexts[0].Streams) != 2 || len(f.Contexts[0].Marked) != 1 || f.Contexts[0].Marked[0].End.Stream.Object != 9 {
		t.Fatal(f.Diagnostics, f.Contexts)
	}
}

func TestContentPropertiesPreserveValuesAndIndirectMCID(t *testing.T) {
	o := contentObjects("/P /P0 BDC EMC /Span << /Lang (en) /ActualText <FEFF0041> >> BDC EMC")
	o[1] = strings.ReplaceAll(o[1], "/MCID 0", "/MCID 9 0 R /Lang (en)")
	o = append(o, "0")
	o[6] = "<< /Nums [0 [6 0 R]] >>"
	f := readContent(t, o)
	if !f.Complete {
		t.Fatal(f.Diagnostics)
	}
	first := f.Contexts[0].Marked[0]
	if first.MCID == nil || *first.MCID != 0 || first.MCIDSource.Form != "reference" || first.MCIDSource.References[0].Ref.Object != 9 || string(first.PropertyName) != "P0" {
		t.Fatal(first)
	}
	second := f.Contexts[0].Marked[1]
	values := map[string]GraphValue{}
	for _, entry := range second.Properties.Value.Entries {
		values[string(entry.Name)] = entry.Value
	}
	if string(values["Lang"].Bytes) != "en" || !bytes.Equal(values["ActualText"].Bytes, []byte{0xfe, 0xff, 0, 0x41}) {
		t.Fatal("property bytes lost", values)
	}
}

func TestContentFormsUseStreamIdentityAndRepeatedInvocations(t *testing.T) {
	o := contentObjects("/P /P0 BDC EMC /Fm Do /Fm Do")
	o[5] = "<< /Type /StructElem /S /P /P 5 0 R /Pg 3 0 R /K [0 << /Type /MCR /Stm 8 0 R /MCID 0 >>] >>"
	f := readContent(t, o)
	if !f.Complete || len(f.Contexts) != 3 || len(f.Links) != 3 || f.Contexts[1].Form == nil || *f.Contexts[1].Form != (Ref{Object: 8}) {
		t.Fatal(f.Diagnostics, f.Contexts, f.Links)
	}
	if f.Contexts[1].Path == f.Contexts[2].Path || f.Contexts[1].InvokedAt.Offset == f.Contexts[2].InvokedAt.Offset || contentDiagnostic(f, "duplicate_mcid") {
		t.Fatal("invocation identity lost")
	}
	// Reusing a ParentTree key for two owners is ambiguous even when their
	// numeric MCIDs are equal. The normal page/Form pair above is legitimate.
	o[7] = strings.ReplaceAll(o[7], "/StructParents 1", "/StructParents 0")
	if !contentDiagnostic(readContent(t, o), "duplicate_struct_parents_context") {
		t.Fatal("missing owner collision")
	}
}

func TestContentDiagnosticsAndFailClosedRemainder(t *testing.T) {
	cases := map[string]string{
		"EMC BT (hidden) Tj ET":          "marked_underflow",
		"/P BMC":                         "marked_unclosed",
		"/P << /MCID -1 >> BDC":          "mcid_invalid",
		"/P << /MCID 1.5 >> BDC":         "mcid_invalid",
		"/P /Missing BDC":                "marked_properties_invalid",
		"/P << /MCID 0 /MC#49D 1 >> BDC": "duplicate_property_key",
		"/P 1 BDC":                       "operator_operands_invalid",
		"BT BT":                          "text_nested", "ET": "text_underflow", "BT": "text_unclosed",
		"(hidden) Tj": "text_show_outside_object", "BT [true] TJ": "operator_operands_invalid",
		"EX": "compatibility_underflow", "BX": "compatibility_unclosed",
		"unknown": "unknown_operator", "1 2": "trailing_operands", "[)": "operand_invalid",
		"(truncated": "literal_truncated", "<zz>": "hex_invalid", "[1": "array_truncated",
		"<< /X": "operand_truncated", "<< 1 2 >>": "dictionary_key_invalid", "<<": "dictionary_truncated",
		"/P << /MCID 1 0 R >> BDC": "dictionary_key_invalid",
		"/Missing Do":              "xobject_unavailable",
	}
	for input, code := range cases {
		t.Run(code+input, func(t *testing.T) {
			f := readContent(t, contentObjects(input))
			if !contentDiagnostic(f, code) || f.Parsed {
				t.Fatal(code, f.Diagnostics)
			}
			for _, l := range f.Links {
				if l.Conclusive {
					t.Fatal("partial negative join")
				}
			}
		})
	}
	f := readContent(t, contentObjects("BX 1 /X future EX"))
	if !f.Parsed {
		t.Fatal(f.Diagnostics)
	}
}

func TestContentBidirectionalLinkDiagnostics(t *testing.T) {
	o := contentObjects("/P << /MCID 1 >> BDC EMC /P << /MCID 1 >> BDC EMC")
	f := readContent(t, o)
	for _, code := range []string{"mcid_unreferenced", "parent_tree_entry_missing", "duplicate_mcid", "structure_mcid_unobserved", "parent_tree_mcid_unobserved", "parent_tree_context_unobserved"} {
		if !contentDiagnostic(f, code) {
			t.Fatal(code, f.Diagnostics)
		}
	}
	o = contentObjects("/P /P0 BDC EMC")
	o[6] = "<< /Nums [0 [5 0 R]] >>"
	if !contentDiagnostic(readContent(t, o), "parent_tree_structure_mismatch") {
		t.Fatal("mismatch hidden")
	}
}

func TestContentLimitsCyclesAndCancellation(t *testing.T) {
	o := contentObjects("/Fm Do")
	o[7] = pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /XObject << /Self 8 0 R >> >>", "/Self Do")
	f := readContent(t, o)
	if !contentDiagnostic(f, "form_cycle") || f.Parsed {
		t.Fatal(f.Diagnostics)
	}
	for _, input := range []string{strings.Repeat("/P BMC ", 65), strings.Repeat("[", 65), strings.Repeat("(", 65)} {
		f = readContent(t, contentObjects(input))
		if f.Parsed {
			t.Fatal("deep input accepted")
		}
	}
	d, err := Read(t.Context(), pdftest.Serialize(contentObjects(strings.Repeat("q ", 1000))))
	if err != nil {
		t.Fatal(err)
	}
	for _, limit := range []ContentLimits{{64, 10000, 10, 64 << 20}, {64, 1, 100000, 64 << 20}, {64, 10000, 100000, 10}} {
		f, err = d.ContentSyntaxWithLimits(t.Context(), nil, limit)
		if err != nil || f.Complete || f.Parsed {
			t.Fatal(limit, f, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = d.ContentSyntax(ctx, nil); err != context.Canceled {
		t.Fatal(err)
	}
}

func TestContentFiltersAndPinnedDecoderDifferential(t *testing.T) {
	plain := "/P << /MCID 0 >> BDC BT (opaque) Tj ET EMC"
	for _, name := range []string{"FlateDecode", "ASCIIHexDecode", "ASCII85Decode", "RunLengthDecode", "LZWDecode"} {
		t.Run(name, func(t *testing.T) {
			f, err := filter.NewFilter(name, nil)
			if err != nil {
				t.Fatal(err)
			}
			encoded, err := f.Encode(strings.NewReader(plain))
			if err != nil {
				t.Fatal(err)
			}
			b, err := io.ReadAll(encoded)
			if err != nil {
				t.Fatal(err)
			}
			o := contentObjects(plain)
			o[3] = pdftest.Stream("/Filter /"+name, string(b))
			o[6] = "<< /Nums [0 [6 0 R]] >>"
			data := pdftest.Serialize(o)
			d, err := ReadStructure(t.Context(), data)
			if err != nil || !d.Content.Complete || len(d.Content.Contexts[0].Text) != 1 {
				t.Fatal(err, d.Content.Diagnostics)
			}
			ref, err := api.ReadContext(t.Context(), bytes.NewReader(data), readConfiguration(DefaultLimits()))
			if err != nil {
				t.Fatal(err)
			}
			if err := ref.EnsurePageCount(); err != nil {
				t.Fatal(err)
			}
			r, err := cpu.ExtractPageContent(t.Context(), ref, 1)
			if err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(r)
			if err != nil || string(got) != plain {
				t.Fatal("pinned decoder differs", err, string(got))
			}
			decoded, known, err := d.ContentStreamBytes(t.Context(), Ref{Object: 4})
			if err != nil || !known || !bytes.Equal(got, decoded) {
				t.Fatal("owned stream differs", known, err)
			}
		})
	}
}

func TestContentEmptyPasswordEncryptedAndPhysicalIdentity(t *testing.T) {
	o := contentObjects("/P /P0 BDC BT (x) Tj ET EMC")
	o[6] = "<< /Nums [0 [6 0 R]] >>"
	for _, bits := range []int{0, 128, 256} {
		conf := model.NewRC4Configuration("", "owned", 128)
		if bits > 0 {
			conf = model.NewAESConfiguration("", "owned", bits)
		}
		var encrypted bytes.Buffer
		if err := api.Encrypt(t.Context(), bytes.NewReader(pdftest.Serialize(o)), &encrypted, conf); err != nil {
			t.Fatal(err)
		}
		d, err := ReadStructure(t.Context(), encrypted.Bytes())
		if err != nil || len(d.Content.Contexts[0].Marked) != 1 || !d.Content.Parsed {
			t.Fatalf("%d %v %+v", bits, err, d.Content.Diagnostics)
		}
	}
	data := pdftest.Serialize(o)
	data = bytes.Replace(data, []byte("4 0 obj"), []byte("9 0 obj"), 1)
	d, err := ReadStructure(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	if d.Content.Parsed || !contentDiagnostic(d.Content, "contents_type_invalid") {
		t.Fatal(d.Content)
	}
}

func TestContentOperandDifferential(t *testing.T) {
	for _, token := range []string{"/A#23B", "12", "-2", "1.5", "true", "null", "[1 /P (EMC)]", "<< /MCID 2 /Type /Pagination >>", "< 4 1\r\n42\x00F >"} {
		work := 0
		l := contentLexer{data: []byte(token), charge: func(depth int) bool { work++; return work < 10000 && depth < 64 }}
		v, err := l.value(0)
		if err != nil {
			t.Fatal(err)
		}
		line := token
		other, err := model.ParseObject(t.Context(), &line, 0, 64)
		if err != nil {
			t.Fatal(err)
		}
		if v.Kind == "name" && fmt.Sprint(other) != v.Name {
			t.Fatal(v, other)
		}
		if v.Kind == "integer" && fmt.Sprint(other) != fmt.Sprint(*v.Integer) {
			t.Fatal(v, other)
		}
		if v.Kind == "array" && reflect.TypeOf(other).Kind() != reflect.Slice {
			t.Fatal(v, other)
		}
		if v.Kind == "string" {
			var decoded []byte
			switch value := other.(type) {
			case types.HexLiteral:
				decoded, err = value.Bytes()
			case types.StringLiteral:
				decoded, err = types.Unescape(value.Value())
			default:
				t.Fatalf("unexpected string type %T", other)
			}
			if err != nil || !bytes.Equal(v.Bytes, decoded) {
				t.Fatal("string decoders differ", v.Bytes, decoded, err)
			}
		}
		if v.Kind == "boolean" && other.(types.Boolean).Value() != v.Boolean {
			t.Fatal(v, other)
		}
		if v.Kind == "null" && other != nil {
			t.Fatal(v, other)
		}
		if v.Kind == "real" && float64(other.(types.Float)) != v.Number {
			t.Fatal(v, other)
		}
		if v.Kind == "dictionary" && int64(other.(types.Dict)["MCID"].(types.Integer)) != *v.Dict["MCID"].Integer {
			t.Fatal(v, other)
		}
	}
}

func TestContentHexWhitespaceOddNibbleAndLongScans(t *testing.T) {
	o := contentObjects("/P /P0 BDC BT < 4 1\r\n42\x00F > Tj ET EMC /Span << /ActualText < 4 1\r\n42 F > >> BDC EMC")
	o[6] = "<< /Nums [0 [6 0 R]] >>"
	f := readContent(t, o)
	if !f.Complete {
		t.Fatal(f.Diagnostics)
	}
	entries := f.Contexts[0].Marked[1].Properties.Value.Entries
	if len(entries) != 1 || !bytes.Equal(entries[0].Value.Bytes, []byte{0x41, 0x42, 0xf0}) {
		t.Fatal(entries)
	}
	f = readContent(t, contentObjects(strings.Repeat(" ", 1<<20)+"BT ("+strings.Repeat("x", 1<<20)+") Tj ET"))
	if !f.Parsed || f.Contexts[0].TextOutside != 1 {
		t.Fatal("long byte scans spent token budget", f.Diagnostics)
	}
}

func FuzzContentTokenizer(f *testing.F) {
	for _, s := range []string{"/P << /MCID 1 >> BDC", "[(a\\)b) <FEFF> -2] TJ", "BI /W 1 /H 1 /BPC 8 /CS /G ID x EI", "<< /K [true null] >>", "EMC", "((", "(a\rb\r\nc\\r)", "qQ", "/MCID"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 65536 {
			return
		}
		for _, ends := range [][]int{nil, {0, len(data) / 2, len(data)}} {
			work := 0
			l := contentLexer{data: data, ends: ends, charge: func(depth int) bool { work++; return work <= 10000 && depth <= 32 }}
			for l.space() && l.pos < len(data) && work <= 10000 {
				before := l.pos
				if contentOperand(data[l.pos]) {
					if _, err := l.value(0); err != nil {
						break
					}
				} else {
					l.word()
				}
				if l.pos == before {
					break
				}
				if l.pos > len(data) {
					t.Fatal("offset outside input")
				}
			}
		}
	})
}

// contentReads lists the three reads a document shares with its callers.
var contentReads = map[string]func(*Document, context.Context, *StructureFacts) (*ContentFacts, error){
	"default":        (*Document).ContentSyntax,
	"without trace":  (*Document).ContentSyntaxWithoutTrace,
	"operator names": (*Document).ContentSyntaxOperatorState,
}

func readSharedDocument(t *testing.T, content string) (*Document, *StructureFacts) {
	t.Helper()
	doc, err := Read(t.Context(), pdftest.Serialize(chargeObjects(content)))
	if err != nil {
		t.Fatal(err)
	}
	structure, err := doc.StructureSyntax(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return doc, structure
}

// A lookup that the work limit cuts off says nothing about the object.
func TestContentLimitAtALookupIsNotUnresolved(t *testing.T) {
	doc, err := Read(t.Context(), pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
		"<< /Type /Page /Parent 2 0 R /Contents 4 0 R /Resources << /XObject << /Im 5 0 R >> /Properties << /MC0 << /MCID 0 >> >> >> >>",
		pdftest.Stream("", "/P /MC0 BDC /Im Do EMC /P << /MCID 1 >> BDC EMC"),
		pdftest.Stream("/Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8", "A"),
	}))
	if err != nil {
		t.Fatal(err)
	}
	for work := 1; ; work++ {
		f, err := doc.ContentSyntaxWithLimits(t.Context(), &StructureFacts{}, ContentLimits{Depth: 64, Events: 100, Work: work, Bytes: 4 << 20})
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Diagnostics {
			if d.Unresolved {
				t.Fatalf("work %d: %s is unresolved", work, d.Code)
			}
		}
		// The empty structure leaves only what concerns the links to it.
		if !slices.ContainsFunc(f.Diagnostics, func(d ContentDiagnostic) bool { return !strings.HasPrefix(d.Code, "linkage_") }) {
			return
		}
		if work == 10000 {
			t.Fatal("never read", f.Diagnostics)
		}
	}
}

const sharedReadContent = "/P << /MCID 0 >> BDC BT (a) Tj ET EMC"

func TestContentIsReadOncePerDocument(t *testing.T) {
	for name, read := range contentReads {
		t.Run(name, func(t *testing.T) {
			doc, structure := readSharedDocument(t, sharedReadContent)
			first, err := read(doc, t.Context(), nil)
			if err != nil || !first.Complete {
				t.Fatal("first read", err)
			}
			// Nil asks for the document's own structure, so both spellings are one read.
			for _, linked := range []*StructureFacts{nil, structure} {
				if again, err := read(doc, t.Context(), linked); err != nil || again != first {
					t.Fatal("content was read again", err)
				}
			}
			// Another structure can link differently, so it never gets the shared read.
			other, err := doc.StructureSyntaxWithLimits(t.Context(), GraphLimits{Depth: 64, Nodes: 1, Work: 1000})
			if err != nil {
				t.Fatal(err)
			}
			if linked, err := read(doc, t.Context(), other); err != nil || linked == first || linked.Complete {
				t.Fatal("a truncated structure was given the shared read", err)
			}
			if again, err := read(doc, t.Context(), nil); err != nil || again != first {
				t.Fatal("a read of another structure replaced the shared one", err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if facts, err := read(doc, ctx, nil); facts != nil || err != context.Canceled {
				t.Fatal("a cancelled caller got the shared read", err)
			}
		})
	}
}

// A read that fails on its deadline leaves nothing behind, and a read under
// smaller limits is never handed to a caller that asked for the full budget.
func TestStoppedContentReadIsNotReused(t *testing.T) {
	for name, read := range contentReads {
		t.Run(name, func(t *testing.T) {
			doc, structure := readSharedDocument(t, sharedReadContent)
			timeout := doc.reader.limits.Timeout
			doc.reader.limits.Timeout = -1
			if facts, err := read(doc, t.Context(), structure); facts != nil || err != context.DeadlineExceeded {
				t.Fatal("the deadline did not stop the read", err)
			}
			doc.reader.limits.Timeout = timeout
			l := doc.reader.limits
			for _, limits := range []ContentLimits{
				{Depth: l.Depth, Events: l.Nodes, Work: l.Nodes, Bytes: 1},
				{Depth: l.Depth, Events: l.Nodes, Work: 1, Bytes: l.Bytes},
				{Depth: l.Depth, Events: 1, Work: l.Nodes, Bytes: l.Bytes},
			} {
				limited, err := doc.ContentSyntaxWithLimits(t.Context(), structure, limits)
				if err != nil || limited.Complete {
					t.Fatalf("limits %+v did not stop the read: %v", limits, err)
				}
			}
			facts, err := read(doc, t.Context(), structure)
			if err != nil || !facts.Complete || len(facts.Contexts) != 1 || len(facts.Contexts[0].Text) != 1 {
				t.Fatal("a stopped read was reused", err)
			}
		})
	}
}

// The default read stops at 10,000 events. Its partial facts must not answer the
// callers that ask for the document's full event budget.
func TestContentReadsKeepTheirOwnEventBudget(t *testing.T) {
	doc, _ := readSharedDocument(t, "/P << /MCID 0 >> BDC BT "+strings.Repeat("(a) Tj ", 10001)+"ET EMC")
	partial, err := doc.ContentSyntax(t.Context(), nil)
	if err != nil || partial.Complete {
		t.Fatal("the default event budget did not stop the read", err)
	}
	full, err := doc.ContentSyntaxWithoutTrace(t.Context(), nil)
	if err != nil || !full.Complete || len(full.Contexts[0].Text) != 10001 {
		t.Fatal("the full budget got the partial read", err)
	}
	if again, err := doc.ContentSyntax(t.Context(), nil); err != nil || again != partial {
		t.Fatal("the full read replaced the partial one", err)
	}
}

// PageContent over all pages matches ContentSyntaxWithoutTrace identically after linking,
// and VerifyNoRepair invalidates the cached pre-link snapshot.
func TestPageContentReusedByContentSyntaxWithoutTrace(t *testing.T) {
	data := pdftest.Serialize(contentObjects("/P /P0 BDC BT (a) Tj ET EMC /Fm Do"))
	cold, err := Read(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	want, err := cold.ContentSyntaxWithoutTrace(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}

	warm, err := Read(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	steps := ContentSteps{Left: defaultContentSteps}
	if _, err := warm.PageContent(t.Context(), warm.Pages, &steps); err != nil {
		t.Fatal(err)
	}
	if warm.decoded.getFullPageContent() == nil {
		t.Fatal("expected full-document PageContent snapshot to be cached")
	}
	got, err := warm.ContentSyntaxWithoutTrace(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("reused ContentSyntaxWithoutTrace differs from cold read")
	}
	if err := warm.VerifyNoRepair(t.Context()); err != nil {
		t.Fatal(err)
	}
	if warm.decoded.getFullPageContent() != nil {
		t.Fatal("VerifyNoRepair did not clear cached PageContent snapshot")
	}

	// Reverse direction: ContentSyntaxWithoutTrace first, then PageContent.
	coldPage, err := Read(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	wantSteps := ContentSteps{Left: defaultContentSteps}
	wantPage, err := coldPage.PageContent(t.Context(), coldPage.Pages, &wantSteps)
	if err != nil {
		t.Fatal(err)
	}
	warmPage, err := Read(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := warmPage.ContentSyntaxWithoutTrace(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	gotSteps := ContentSteps{Left: defaultContentSteps}
	gotPage, err := warmPage.PageContent(t.Context(), warmPage.Pages, &gotSteps)
	if err != nil {
		t.Fatal(err)
	}
	if gotSteps.Left != wantSteps.Left || !reflect.DeepEqual(gotPage, wantPage) {
		t.Fatalf("reused PageContent differs from cold read: left %d vs %d", gotSteps.Left, wantSteps.Left)
	}
}

// VerifyNoRepair replaces the parser graph. Later reads must come from the new
// graph, so whatever the first graph produced cannot reach them.
func TestNoRepairParseReadsContentAgain(t *testing.T) {
	for name, read := range contentReads {
		t.Run(name, func(t *testing.T) {
			doc, _ := readSharedDocument(t, sharedReadContent)
			first, err := read(doc, t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			// Mark the first result, so any reuse of it shows in the second.
			first.Contexts, first.Complete = nil, false
			graph := doc.reader.cpu
			if err := doc.VerifyNoRepair(t.Context()); err != nil || doc.reader.cpu == graph {
				t.Fatal("the document was not parsed again", err)
			}
			second, err := read(doc, t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			untouched, _ := readSharedDocument(t, sharedReadContent)
			want, err := read(untouched, t.Context(), nil)
			if err != nil || !reflect.DeepEqual(second, want) {
				t.Fatal("the second parse saw the first parse's content", err)
			}
		})
	}
}

// loadSlowly makes the parser spend 20 seconds when it next loads an object, and
// then calls loaded.
func loadSlowly(doc *Document, number int, loaded func()) {
	entry := doc.reader.cpu.Table[number]
	object := entry.Object
	source := &types.ObjectStreamDict{StreamDict: types.StreamDict{Content: []byte{}}}
	entry.Object = types.NewLazyObjectStreamObject(source, 0, -1, func(context.Context, string) (types.Object, error) {
		time.Sleep(20 * time.Second)
		loaded()
		return object, nil
	})
}

// A cold read loads the structure and then the content under one time budget of
// 30 seconds, so 20 seconds of each is too much although each alone would fit.
func TestColdContentReadHasOneTimeBudget(t *testing.T) {
	// The content read loads the stream's indirect length through the parser. The
	// structure read loads every object once in number order, so the last object can
	// make the length slow for the content read only.
	const length, last = 9, 10
	objects := chargeObjects(sharedReadContent)
	objects[3] = strings.Replace(objects[3], fmt.Sprintf("/Length %d", len(sharedReadContent)), "/Length 9 0 R", 1)
	objects = append(objects, fmt.Sprint(len(sharedReadContent)), "<< /Type /Last >>")
	for name, read := range contentReads {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				doc, err := Read(t.Context(), pdftest.Serialize(objects))
				if err != nil {
					t.Fatal(err)
				}
				contentLoads := 0
				loadSlowly(doc, last, func() {
					loadSlowly(doc, length, func() {
						contentLoads++
						if doc.structureSyntax == nil {
							t.Error("the structure read loaded the slow length")
						}
					})
				})
				start := time.Now()
				if facts, err := read(doc, t.Context(), nil); facts != nil || err != context.DeadlineExceeded {
					t.Fatalf("a read of %v passed a budget of %v: %v", time.Since(start), doc.reader.limits.Timeout, err)
				}
				if spent := time.Since(start); spent != 40*time.Second || contentLoads != 1 || t.Context().Err() != nil {
					t.Fatalf("the read took %v with %d content loads, caller %v; want both delays and a live caller", spent, contentLoads, t.Context().Err())
				}
				// Both objects are loaded now, and the next caller has a full budget.
				if facts, err := read(doc, t.Context(), nil); err != nil || !facts.Complete {
					t.Fatal("the expired read was kept", err)
				}
			})
		})
	}
}

// The short way for << /MCID N >> gives the same span for the same cost as the long one.
func TestInlineMCIDCostsTheSame(t *testing.T) {
	doc, err := Read(t.Context(), pdftest.Serialize(contentObjects("")))
	if err != nil {
		t.Fatal(err)
	}
	absent := GraphSlot{State: "absent"}
	span := func(read func(*contentReader, *MarkedSpan) bool) (MarkedSpan, [3]int) {
		steps := ContentSteps{Left: 1000}
		g := &graphReader{w: *doc.reader, facts: &StructureFacts{Complete: true}}
		g.w.ctx, g.w.nodes, g.w.work = t.Context(), 0, &contentWork{steps: &steps}
		m := MarkedSpan{Properties: absent, MCIDSource: absent, ArtifactType: absent, ArtifactSubtype: absent}
		if !read(&contentReader{g: g}, &m) || g.err != nil {
			t.Fatal("not read", g.err)
		}
		return m, [3]int{steps.Left, g.w.nodes, int(g.copiedBytes)}
	}
	n := int64(7)
	short, shortCost := span(func(c *contentReader, m *MarkedSpan) bool { return c.fastInlineMCID(m, n) })
	long, longCost := span(func(c *contentReader, m *MarkedSpan) bool {
		dict := SyntaxValue{Kind: "dictionary", Dict: map[string]SyntaxValue{"MCID": {Kind: "integer", Integer: &n}}}
		slot, properties := c.g.slot(dict, "content/properties", "dictionary", 0, true)
		m.Properties = slot
		return c.readProperties(m, properties)
	})
	if !reflect.DeepEqual(short, long) || shortCost != longCost {
		t.Errorf("short %+v for %v, long %+v for %v", short, shortCost, long, longCost)
	}
}

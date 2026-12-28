package pdf

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"ua1.dev/uacheck/internal/pdftest"
)

func fontObjects(content, font string) []string {
	return []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Count 1 /Kids [3 0 R] /Resources << /Font << /F1 5 0 R /F2 6 0 R >> /XObject << /Fm 8 0 R >> /ExtGState << /G0 << /Font [6 0 R 15] >> /G1 << /LW 2 >> >> >> >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Contents 4 0 R >>",
		pdftest.Stream("", content), font,
		"<< /Type /Font /Subtype /TrueType /BaseFont /Other /Encoding /WinAnsiEncoding >>",
		pdftest.Stream("", cmapBody("2 beginbfchar <41> <0041> <42> <00660069> endbfchar")),
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /Font << /F1 6 0 R >> >>", "BT (A) Tj /F1 8 Tf (B) Tj ET"),
		"<< /Type /FontDescriptor /Flags 32 /FontFile3 10 0 R >>",
		pdftest.Stream("/Subtype /Type1C /Length1 5", "owned"),
		"<< /Type /Font /Subtype /CIDFontType2 /BaseFont /Owned /CIDSystemInfo << /Registry (Owned) /Ordering (Test) /Supplement 0 >> /CIDToGIDMap /Identity /FontDescriptor 9 0 R >>",
		pdftest.Stream("", "begincmap 2 begincodespacerange <00> <7f> <8100> <81ff> endcodespacerange 1 begincidchar <41> 7 endcidchar 1 begincidrange <8100> <8101> 10 endcidrange endcmap"),
	}
}

func simpleFont() string {
	return "<< /Type /Font /Subtype /Type1 /BaseFont /Helve#74ica /Encoding << /BaseEncoding /WinAnsiEncoding /Differences [65 /A#23x /B 90 /Z] >> /FirstChar 65 /LastChar 66 /Widths [1 2] /FontDescriptor 9 0 R /ToUnicode 7 0 R >>"
}

// TestJoinTJStrings checks that strings with no number between them join, that a number
// separates them, and that an item of another type does neither.
func TestJoinTJStrings(t *testing.T) {
	var store operandStore
	text := func(s string) ContentValue {
		off := len(store.bytes)
		store.bytes = append(store.bytes, s...)
		return ContentValue{Kind: KindString, bits: packRange(off, len(s))}
	}
	number := func(n int64) ContentValue { return ContentValue{Kind: KindInt, bits: uint64(n)} }
	other := ContentValue{Kind: KindName}
	joined := func(values []ContentValue) string {
		out := ""
		new(fontReader).joinTJStrings(&store, values, func(text []byte) { out += string(text) + "|" })
		return out
	}
	for _, tc := range []struct {
		name string
		in   []ContentValue
		want string
	}{
		{"two strings join", []ContentValue{text("A"), text("B")}, "AB|"},
		{"a number ends the run", []ContentValue{text("A"), number(1), text("B")}, "A|B|"},
		{"three strings join", []ContentValue{text("A"), text("B"), text("C"), number(1), text("D"), text("E")}, "ABC|DE|"},
		{"another class neither starts nor ends a run", []ContentValue{text("A"), other, text("B")}, "AB|"},
		{"another class alone starts no run", []ContentValue{other}, ""},
		{"adjacent numbers deliver no text", []ContentValue{number(1), number(2)}, ""},
		{"an empty string keeps the run", []ContentValue{text(""), text("A")}, "A|"},
		{"a trailing empty string keeps one run", []ContentValue{text("A"), text("")}, "A|"},
		{"a number after a run starts no text", []ContentValue{text("A"), number(1)}, "A|"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := joined(tc.in); got != tc.want {
				t.Fatalf("merged %q, want %q", got, tc.want)
			}
		})
	}
}

// TestFontTJMergeJoinsAdjacentStrings checks the same in a content stream: joined strings
// give one text record.
func TestFontTJMergeJoinsAdjacentStrings(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content string
		want    []string
	}{
		{"adjacent strings join one show", "BT /F1 12 Tf [(A)(B)] TJ ET", []string{"AB"}},
		{"a number starts a new list", "BT /F1 12 Tf [(A) -20 (B)] TJ ET", []string{"A", "B"}},
		{"an empty string adds no bytes", "BT /F1 12 Tf [() (A)] TJ ET", []string{"A"}},
		{"a lone number delivers no text", "BT /F1 12 Tf [-20] TJ ET", []string{}},
		{"a number between numbers starts no list", "BT /F1 12 Tf [(A) 1 2 (B)] TJ ET", []string{"A", "B"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := readContent(t, fontObjects(tc.content, simpleFont()))
			if !f.Parsed || len(f.Contexts[0].Text) != 1 {
				t.Fatal(f.Diagnostics, f.Contexts[0].Text)
			}
			got := []string{}
			for _, codes := range f.Contexts[0].Text[0].Strings {
				bytes := []byte{}
				for _, code := range codes.Codes {
					bytes = append(bytes, code.Bytes...)
				}
				got = append(got, string(bytes))
			}
			if len(got) != len(tc.want) {
				t.Fatalf("strings %q, want %q", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("strings %q, want %q", got, tc.want)
				}
			}
		})
	}
}

func TestFontFactsAndPerOperatorCodes(t *testing.T) {
	o := fontObjects("BT /F1 12 Tf (AB) Tj [(A) -20 <42>] TJ (C) ' 1 2 (A) \" ET", simpleFont())
	f := readContent(t, o)
	if !f.Parsed || !f.Fonts.Complete || len(f.Fonts.Resources) != 2 {
		t.Fatal(f.Diagnostics, f.Fonts.Diagnostics)
	}
	r := f.Fonts.Resources[0]
	if r.Standard14 == nil || !*r.Standard14 || nameSlot(r.Fields["BaseFont"]) != "Helvetica" || r.Embedded != "present" || !r.Complete || r.ToUnicode.State != "parsed" || len(r.Encoding.Entries) != 3 || string(r.Encoding.Entries[0].Name) != "A#x" {
		t.Fatalf("font %+v", r)
	}
	if r.Fields["FirstChar"].State != "present" || r.Fields["LastChar"].State != "present" || r.Fields["Widths"].State != "present" || r.Descriptor.Flags.Value.Integer == nil || *r.Descriptor.Flags.Value.Integer != 32 || nameSlot(r.Descriptor.Programs[2].Fields["Subtype"]) != "Type1C" {
		t.Fatal("lost source facts", r)
	}
	spans := f.Contexts[0].Text
	if string(spans[0].Strings[0].Codes[0].GlyphName) != "A#x" {
		t.Fatal("Differences glyph name lost", spans[0])
	}
	if len(spans) != 4 || len(spans[1].Strings) != 2 || spans[0].Font.Resource == nil || *spans[0].Font.Size != 12 || *spans[0].Strings[0].Codes[1].Unicode != "fi" || spans[2].Strings[0].Codes[0].Mapping != "none" {
		t.Fatal("showing operands", spans)
	}
	counts := f.Fonts.Pages[0]
	if counts.Operators != 4 || counts.Codes != 6 || counts.MappedCodes != 5 || counts.UnmappedCodes != 1 || counts.UndecodedBytes != 0 || !counts.Complete || r.UnicodeComplete == nil || *r.UnicodeComplete {
		t.Fatal(counts, r)
	}
	if !reflect.DeepEqual(f.Fonts.Diagnostics, []GraphDiagnostic{{Code: "to_unicode_partial_for_used_codes", Path: r.Path}}) {
		t.Fatal(f.Fonts.Diagnostics)
	}
	a, _ := json.Marshal(f)
	b, _ := json.Marshal(readContent(t, o))
	if !bytes.Equal(a, b) {
		t.Fatal("nondeterministic snapshot")
	}
}

func TestFontSelectionAcrossGraphicsTextAndFormContexts(t *testing.T) {
	content := "BT /F1 10 Tf (A) Tj ET q BT /F2 11 Tf (B) Tj ET Q /Fm Do BT (A) Tj ET /G0 gs BT (A) Tj ET /G1 gs BT (B) Tj ET"
	f := readContent(t, fontObjects(content, simpleFont()))
	if !f.Fonts.Complete || len(f.Contexts) != 2 {
		t.Fatal(f.Fonts.Diagnostics)
	}
	page := f.Contexts[0].Text
	for i, want := range []int{0, 1, 0, 1, 1} {
		if page[i].Font.Resource == nil || *page[i].Font.Resource != want {
			t.Fatal(i, page[i].Font)
		}
	}
	form := f.Contexts[1].Text
	if *form[0].Font.Resource != 0 || *form[1].Font.Resource != 1 || *page[3].Font.Size != 15 || *page[2].Font.Size != 10 {
		t.Fatal("Form inheritance or restore failed", form, page)
	}
	// A nested legacy Form uses page resources for a new Tf, while inheriting
	// the caller's already selected font until that Tf is encountered.
	o := fontObjects("BT /F1 10 Tf ET /Fm Do", simpleFont())
	o[7] = pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100]", "BT (A) Tj /F2 8 Tf (B) Tj ET")
	f = readContent(t, o)
	if *f.Contexts[1].Text[0].Font.Resource != 0 || *f.Contexts[1].Text[1].Font.Resource != 1 {
		t.Fatal("legacy Form font selection", f.Contexts[1])
	}
}

func TestTextRenderingModeTracksDefaultsAndGraphicsState(t *testing.T) {
	content := "BT /F1 8 Tf (A) Tj 3 Tr (B) Tj q 1 Tr (C) Tj Q (D) Tj ET"
	f := readContent(t, fontObjects(content, simpleFont()))
	if !f.Parsed || len(f.Contexts[0].Text) != 4 {
		t.Fatal(f.Diagnostics, f.Contexts[0].Text)
	}
	for i, want := range []int64{0, 3, 1, 3} {
		mode := f.Contexts[0].Text[i].RenderingMode
		if mode.State != "present" || mode.Value == nil || mode.Value.Integer == nil || *mode.Value.Integer != want {
			t.Fatalf("span %d rendering mode = %+v, want %d", i, mode, want)
		}
	}
}

func TestTextRenderingModeFormInheritanceAndLocalRestore(t *testing.T) {
	o := fontObjects("BT /F1 8 Tf 3 Tr ET /Fm Do BT (D) Tj ET", simpleFont())
	o[7] = pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /Font << /F1 6 0 R >> >>", "BT (A) Tj 1 Tr (B) Tj ET")
	f := readContent(t, o)
	if len(f.Contexts) != 2 || len(f.Contexts[0].Text) != 1 || len(f.Contexts[1].Text) != 2 {
		t.Fatal(f.Contexts)
	}
	want := [][]int64{{3}, {3, 1}}
	for ci, spans := range f.Contexts {
		for si, span := range spans.Text {
			mode := span.RenderingMode
			if mode.Value == nil || mode.Value.Integer == nil || *mode.Value.Integer != want[ci][si] {
				t.Fatalf("context %d span %d rendering mode = %+v", ci, si, mode)
			}
		}
	}
}

func TestType3NestedResourcesAndFontIdentity(t *testing.T) {
	o := fontObjects("BT /F1 8 Tf (A) Tj ET", "<< /Type /Font /Subtype /Type3 /Resources << /Font << /Inner 5 0 R /Other 6 0 R >> >> >>")
	f := readContent(t, o)
	if !f.Fonts.Complete || len(f.Fonts.Resources) != 2 {
		t.Fatal(f.Fonts.Diagnostics, f.Fonts.Resources)
	}
	r := f.Fonts.Resources[0]
	if r.Type3 == nil || r.Type3.Resources.State != "present" || r.Type3.FontResources.State != "present" || len(r.Type3.Fonts) != 2 {
		t.Fatal(r.Type3)
	}
	if r.Type3.Fonts[0].Resource != 0 || r.Type3.Fonts[1].Resource != 1 {
		t.Fatal(r.Type3.Fonts)
	}
}

func TestType3ResourceStates(t *testing.T) {
	for _, tc := range []struct {
		name, raw, resources, fontResources, complete string
	}{
		{"absent", "", "absent", "absent", "true"},
		{"null", "null", "null", "absent", "true"},
		{"wrong_type", "12", "wrong_type", "unverified", "false"},
		{"unverified", "99 0 R", "unverified", "unverified", "false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := " /Resources " + tc.raw
			if tc.name == "absent" {
				raw = ""
			}
			font := "<< /Type /Font /Subtype /Type3" + raw + " >>"
			f := readContent(t, fontObjects("", font))
			r := f.Fonts.Resources[0]
			if r.Type3 == nil || r.Type3.Resources.State != tc.resources || r.Type3.FontResources.State != tc.fontResources {
				t.Fatalf("type3 resources = %+v", r.Type3)
			}
			if (f.Fonts.Complete && tc.complete == "false") || (!f.Fonts.Complete && tc.complete == "true") {
				t.Fatalf("complete=%v, want %s; diagnostics=%+v", f.Fonts.Complete, tc.complete, f.Fonts.Diagnostics)
			}
		})
	}
	// Strict loading rejects duplicate dictionary keys. Replace a valid key
	// after loading so the physical syntax reader still reports the source.
	o := fontObjects("", "<< /Type /Font /Subtype /Type3 /Resources << /Font << /A 6 0 R >> /Twin 2 >> >>")
	d, err := Read(t.Context(), pdftest.Serialize(o))
	if err != nil {
		t.Fatal(err)
	}
	d.reader.checkInput = bytes.Replace(d.reader.checkInput, []byte("/Twin 2"), []byte("/Font 2"), 1)
	f, err := d.ContentSyntax(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	r := f.Fonts.Resources[0]
	if r.Type3 == nil || r.Type3.Resources.State != "present" || r.Type3.FontResources.State != "unverified" || f.Fonts.Complete {
		t.Fatal(r.Type3, f.Fonts.Diagnostics)
	}
}

func TestType3SelfReferenceIsReservedBeforeRecursion(t *testing.T) {
	font := "<< /Type /Font /Subtype /Type3 /Resources << /Font << /Self 5 0 R >> >> >>"
	f := readContent(t, fontObjects("", font))
	if !f.Fonts.Complete || len(f.Fonts.Resources) < 1 || f.Fonts.Resources[0].Type3 == nil || len(f.Fonts.Resources[0].Type3.Fonts) != 1 || f.Fonts.Resources[0].Type3.Fonts[0].Resource != 0 {
		t.Fatal(f.Fonts.Diagnostics, f.Fonts.Resources)
	}
}

func TestType3NestedResourcesRespectFontDepth(t *testing.T) {
	o := fontObjects("", "<< /Type /Font /Subtype /Type3 /Resources << /Font << /Next 13 0 R >> >> >>")
	for object := 13; object < 90; object++ {
		next := fmt.Sprintf("%d 0 R", object+1)
		if object == 89 {
			next = ""
		}
		font := "<< /Type /Font /Subtype /Type3"
		if next != "" {
			font += " /Resources << /Font << /Next " + next + " >> >>"
		}
		o = append(o, font+" >>")
	}
	f := readContent(t, o)
	if f.Fonts.Complete || len(f.Fonts.Resources) >= 67 {
		t.Fatalf("nested fonts exceeded depth limit: complete=%v resources=%d diagnostics=%+v", f.Fonts.Complete, len(f.Fonts.Resources), f.Fonts.Diagnostics)
	}
}

func TestFontType0IdentityAndEmbeddedEncoding(t *testing.T) {
	font := "<< /Type /Font /Subtype /Type0 /BaseFont /Owned /Encoding /Identity-H /DescendantFonts [11 0 R] /ToUnicode 7 0 R >>"
	o := fontObjects("BT /F1 12 Tf <00410042> Tj ET", font)
	o[6] = pdftest.Stream("", "begincmap 1 begincodespacerange <0000> <ffff> endcodespacerange 2 beginbfchar <0041> <0041> <0042> <D83DDE00> endbfchar endcmap")
	f := readContent(t, o)
	r := f.Fonts.Resources[0]
	if !f.Fonts.Complete || r.Embedded != "present" || len(r.Descendants) != 1 || nameSlot(r.Descendants[0].Fields["CIDToGIDMap"]) != "Identity" || string(r.Descendants[0].CIDSystemInfo["Ordering"].Value.Bytes) != "Test" || r.UnicodeComplete == nil || !*r.UnicodeComplete {
		t.Fatal(r, f.Fonts.Diagnostics)
	}
	codes := f.Contexts[0].Text[0].Strings[0].Codes
	if *codes[0].CID != 65 || *codes[1].Unicode != "😀" || len(codes[1].Bytes) != 2 {
		t.Fatal(codes)
	}
	o[4] = strings.Replace(font, "/Identity-H", "12 0 R", 1)
	o[3] = pdftest.Stream("", "BT /F1 12 Tf <4181008101> Tj ET")
	o[6] = pdftest.Stream("", "begincmap 2 begincodespacerange <00> <7f> <8100> <81ff> endcodespacerange 1 beginbfchar <41> <0041> endbfchar 1 beginbfrange <8100> <8101> <0042> endbfrange endcmap")
	f = readContent(t, o)
	codes = f.Contexts[0].Text[0].Strings[0].Codes
	if !f.Fonts.Complete || len(codes) != 3 || *codes[0].CID != 7 || *codes[1].CID != 10 || *codes[2].CID != 11 || *codes[2].Unicode != "C" {
		t.Fatal(codes, f.Fonts.Diagnostics)
	}
	// Adjacent TJ strings join one show, so their bytes decode as one code.
	o[3] = pdftest.Stream("", "BT /F1 12 Tf [<81> <00>] TJ ET")
	f = readContent(t, o)
	strings := f.Contexts[0].Text[0].Strings
	if len(strings) != 1 || !strings[0].Complete || len(strings[0].Codes) != 1 || *strings[0].Codes[0].CID != 10 || *strings[0].Codes[0].Unicode != "B" || f.Fonts.Pages[0].UndecodedBytes != 0 || f.Fonts.Pages[0].Codes != 1 || f.Fonts.Resources[0].UnicodeComplete == nil || !*f.Fonts.Resources[0].UnicodeComplete {
		t.Fatal(f.Fonts.Pages, f.Contexts[0].Text)
	}
}

func TestFontTypedStatesAndUnsupportedRemainders(t *testing.T) {
	for _, tc := range []struct{ raw, state string }{{"", "absent"}, {"null", "null"}, {"12", "wrong_type"}, {"13 0 R", "unverified"}, {"/Owned-CMap", "predefined"}} {
		t.Run(tc.state, func(t *testing.T) {
			entry := ""
			if tc.raw != "" {
				entry = " /ToUnicode " + tc.raw
			}
			o := fontObjects("BT /F1 12 Tf (A) Tj ET", "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica"+entry+" >>")
			f := readContent(t, o)
			r := f.Fonts.Resources[0]
			if r.ToUnicode.State != tc.state || r.Embedded != "absent" || f.Fonts.Pages[0].UnmappedCodes != 1 || r.UnicodeComplete == nil || *r.UnicodeComplete {
				t.Fatal(r, f.Fonts.Pages)
			}
		})
	}
	for _, differences := range []string{"[/A]", "[256 /A]", "[65 1.5]", "[65 /A 65 /B]", "[255 /A /B]", "12"} {
		f := readContent(t, fontObjects("", "<< /Subtype /Type1 /Encoding << /Differences "+differences+" >> >>"))
		if f.Fonts.Resources[0].Encoding.Complete || f.Fonts.Complete {
			t.Fatal(differences)
		}
	}
	for _, encoding := range []string{"/Unknown-H", "null", "12", "<< >>"} {
		f := readContent(t, fontObjects("BT /F1 12 Tf (A) Tj ET", "<< /Subtype /Type0 /Encoding "+encoding+" /DescendantFonts [11 0 R] >>"))
		if f.Fonts.Complete || f.Fonts.Pages[0].UndecodedBytes != 1 || f.Fonts.Pages[0].Codes != 0 {
			t.Fatal(encoding, f.Fonts)
		}
	}
	for _, font := range []string{"null", "12", "<< /Subtype /Unknown >>"} {
		f := readContent(t, fontObjects("BT /F1 12 Tf (A) Tj ET", font))
		if f.Fonts.Complete || f.Fonts.Pages[0].Codes != 0 || !f.Parsed {
			t.Fatal(font, f.Fonts)
		}
	}
	for _, content := range []string{"BT (A) Tj ET", "BT /Missing 12 Tf (A) Tj ET", "Q BT (A) Tj ET", "/Missing gs BT (A) Tj ET"} {
		f := readContent(t, fontObjects(content, simpleFont()))
		if f.Fonts.Complete || f.Fonts.Pages[0].UndecodedBytes != 1 || !f.Parsed {
			t.Fatal(content, f.Fonts)
		}
	}
}

func TestFontMalformedCMapAndVerifiedSources(t *testing.T) {
	for _, body := range []string{cmapBody("2 beginbfchar <41> <0041> <42> <D800> endbfchar")} {
		o := fontObjects("BT /F1 12 Tf (AB) Tj ET", simpleFont())
		o[6] = pdftest.Stream("", body)
		f := readContent(t, o)
		if f.Fonts.Complete || f.Fonts.Resources[0].ToUnicode.State != "refused" || f.Fonts.Pages[0].MappedCodes != 0 || !f.Parsed {
			t.Fatal("part of malformed map escaped", f.Fonts)
		}
	}
	o := fontObjects("BT /F1 12 Tf (A) Tj ET", simpleFont())
	data := bytes.Replace(pdftest.Serialize(o), []byte("7 0 obj"), []byte("7 1 obj"), 1)
	d, err := ReadStructure(t.Context(), data)
	if err != nil || d.Content.Fonts.Resources[0].ToUnicode.State != "unverified" || d.Content.Fonts.Pages[0].MappedCodes != 0 {
		t.Fatal("unverified CMap used", err)
	}
	o[6] = pdftest.Stream("/UseCMap /Identity-H", cmapBody("1 beginbfchar <41> <0041> endbfchar"))
	if f := readContent(t, o); f.Fonts.Resources[0].ToUnicode.State != "unsupported" {
		t.Fatal(f.Fonts)
	}
	o[6] = pdftest.Stream("/Filter /DCTDecode", "owned")
	if f := readContent(t, o); f.Fonts.Resources[0].ToUnicode.State != "unavailable" {
		t.Fatal(f.Fonts)
	}
}

func TestFontEncryptionAndCompressedObjects(t *testing.T) {
	o := fontObjects("BT /F1 12 Tf (AB) Tj ET", strings.Replace(simpleFont(), " /FontDescriptor 9 0 R", "", 1))
	o[5] = "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"
	original := pdftest.Serialize(o)
	for _, encrypted := range []bool{false, true} {
		var transformed bytes.Buffer
		if encrypted {
			if err := api.Encrypt(t.Context(), bytes.NewReader(original), &transformed, model.NewAESConfiguration("", "owned", 128)); err != nil {
				t.Fatal(err)
			}
		} else {
			conf := model.NewStatelessConfiguration()
			conf.WriteXRefStream, conf.WriteObjectStream = true, true
			c, err := api.ReadContext(t.Context(), bytes.NewReader(original), conf)
			if err != nil {
				t.Fatal(err)
			}
			if err := api.WriteContext(t.Context(), c, &transformed); err != nil {
				t.Fatal(err)
			}
		}
		d, err := ReadStructure(t.Context(), transformed.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		if !d.Content.Fonts.Complete || d.Content.Fonts.Pages[0].MappedCodes != 2 || string(d.Content.Fonts.Resources[0].Encoding.Entries[0].Name) != "A#x" {
			t.Fatal(encrypted, d.Content.Fonts.Diagnostics)
		}
	}
}

func TestFontDescriptorProgramAndWidthStates(t *testing.T) {
	for _, key := range []string{"FontFile", "FontFile2", "FontFile3"} {
		for _, tc := range []struct{ raw, state, embedded string }{
			{"", "absent", "absent"}, {"null", "null", "absent"}, {"12", "wrong_type", "unknown"}, {"13 0 R", "unverified", "unknown"}, {"10 0 R", "present", "present"},
		} {
			t.Run(key+tc.state, func(t *testing.T) {
				o := fontObjects("", simpleFont())
				entry := ""
				if tc.raw != "" {
					entry = "/" + key + " " + tc.raw
				}
				o[8] = "<< /Flags 32 " + entry + " >>"
				font := readContent(t, o).Fonts.Resources[0]
				for _, program := range font.Descriptor.Programs {
					if program.Kind == key && program.Slot.State != tc.state {
						t.Fatal(program)
					}
				}
				if font.Embedded != tc.embedded {
					t.Fatal(font.Embedded)
				}
			})
		}
	}
	for _, tc := range []struct{ raw, state string }{{"", "absent"}, {"null", "null"}, {"/Name", "wrong_type"}, {"13 0 R", "unverified"}, {"[1]", "present"}} {
		o := fontObjects("", "<< /Subtype /Type1 /BaseFont /ABCDEF+Helvetica >>")
		if tc.raw != "" {
			o[4] = strings.Replace(o[4], " >>", " /Widths "+tc.raw+" >>", 1)
		}
		r := readContent(t, o).Fonts.Resources[0]
		if r.Fields["Widths"].State != tc.state || r.Standard14 == nil || *r.Standard14 || r.UnicodeComplete != nil {
			t.Fatal(r)
		}
	}
	for _, subtype := range []string{"Type1", "MMType1", "TrueType", "Type3"} {
		f := readContent(t, fontObjects("BT /F1 8 Tf (A) Tj ET", "<< /Subtype /"+subtype+" >>"))
		if f.Fonts.Pages[0].Codes != 1 || f.Fonts.Pages[0].MappedCodes != 0 {
			t.Fatal(subtype, f.Fonts)
		}
		if subtype == "Type3" && f.Fonts.Resources[0].Embedded != "not_applicable" {
			t.Fatal(f.Fonts)
		}
	}
}

// TestFontCodeBudgetAndSegmentState proves the text-code ceiling is the text
// walk's own bound, not the CMap's mapping-row ceiling: a show one row count past
// maxCMapMappings decodes every code, and the font facts complete.
func TestFontCodeBudgetAndSegmentState(t *testing.T) {
	o := fontObjects("BT /F1 8 Tf ("+strings.Repeat("A", maxCMapMappings+2)+") Tj (A) Tj ET", simpleFont())
	f := readContent(t, o)
	if !f.Parsed || !f.Fonts.Complete || f.Fonts.Pages[0].Codes != maxCMapMappings+3 || f.Fonts.Pages[0].UndecodedBytes != 0 || !f.Fonts.Resources[0].UsageComplete || f.Fonts.Resources[0].UnicodeComplete == nil {
		t.Fatal(f.Fonts.Pages, f.Fonts.Diagnostics)
	}
	o = fontObjects("BT /F1 8 Tf", simpleFont())
	o = append(o, pdftest.Stream("", "(A) Tj ET"))
	o[2] = strings.Replace(o[2], "4 0 R", "[4 0 R 13 0 R]", 1)
	f = readContent(t, o)
	if !f.Fonts.Complete || f.Fonts.Pages[0].MappedCodes != 1 {
		t.Fatal(f.Fonts)
	}
}

func TestFontGraphicsDepthDoesNotStopContent(t *testing.T) {
	content := "BT /F1 8 Tf ET " + strings.Repeat("q ", 66) + "BT (C) Tj ET " + strings.Repeat("Q ", 66) + "BT (B) Tj ET"
	f := readContent(t, fontObjects(content, simpleFont()))
	if !f.Parsed || !f.Complete || f.Fonts.Complete || len(f.Contexts[0].Text) != 2 || f.Contexts[0].Text[0].Strings[0].Complete || !f.Contexts[0].Text[1].Strings[0].Complete || f.Fonts.Pages[0].MappedCodes != 1 || f.Fonts.Resources[0].UnicodeComplete != nil {
		t.Fatal("font depth stop changed content or lost restoration", f.Diagnostics, f.Fonts, f.Contexts[0].Text)
	}
}

func TestFontOnlyExtGStateAndEscapedResourceNames(t *testing.T) {
	o := fontObjects("/G0 gs BT (A) Tj ET", simpleFont())
	o[1] = strings.Replace(o[1], "/Font << /F1 5 0 R /F2 6 0 R >> ", "", 1)
	f := readContent(t, o)
	if len(f.Fonts.Resources) != 1 || *f.Contexts[0].Text[0].Font.Resource != 0 || f.Fonts.Pages[0].Codes != 1 {
		t.Fatal("font reached only by ExtGState was lost", f.Fonts)
	}
	o = fontObjects("BT /F#31 8 Tf (A) Tj ET", simpleFont())
	o[1] = strings.Replace(o[1], "/F1 5", "/F#31 5", 1)
	f = readContent(t, o)
	if *f.Contexts[0].Text[0].Font.Resource != 0 || f.Fonts.Pages[0].MappedCodes != 1 {
		t.Fatal(f.Contexts[0].Text)
	}
	for _, value := range []string{"12", "[]", "[6 0 R null]", "[13 0 R 1]"} {
		o = fontObjects("/G0 gs BT (A) Tj ET", simpleFont())
		o[1] = strings.Replace(o[1], "[6 0 R 15]", value, 1)
		f = readContent(t, o)
		if f.Fonts.Complete || f.Fonts.Pages[0].UndecodedBytes != 1 || f.Fonts.Resources[0].UnicodeComplete != nil {
			t.Fatal("invalid ExtGState Font supplied codes", value, f.Fonts)
		}
	}
}

func TestFontResourceIdentityRefusalAndUnusedCompleteness(t *testing.T) {
	o := fontObjects("BT /F1 8 Tf (A) Tj ET", simpleFont())
	data := bytes.Replace(pdftest.Serialize(o), []byte("5 0 obj"), []byte("5 1 obj"), 1)
	d, err := ReadStructure(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	font := d.Content.Fonts.Resources[0]
	if font.Slot.State != "unverified" || font.ToUnicode.State != "unverified" || d.Content.Fonts.Pages[0].Codes != 0 || font.UnicodeComplete != nil {
		t.Fatal("unverified font supplied facts", font)
	}
	f := readContent(t, fontObjects("", simpleFont()))
	if !f.Fonts.Resources[0].UsageComplete || f.Fonts.Resources[0].UnicodeComplete != nil {
		t.Fatal("unused font became a complete Unicode claim", f.Fonts.Resources[0])
	}
}

// TestFontTextDecodesPastTheCMapMappingCeiling pins the text-code ceiling apart
// from the CMap row ceiling: one show of 70,000 one-byte codes decodes every code
// even though the document's CMap holds fewer than 65,536 mapping rows.
func TestFontTextDecodesPastTheCMapMappingCeiling(t *testing.T) {
	stream := "BT /F1 1 Tf (" + strings.Repeat("A", 70000) + ") Tj ET"
	d, err := ReadStructure(t.Context(), pdftest.Serialize(fontObjects(stream, simpleFont())))
	if err != nil {
		t.Fatal(err)
	}
	facts, err := d.ContentSyntax(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !facts.Complete || len(facts.Contexts) != 1 || len(facts.Contexts[0].Text) != 1 {
		t.Fatalf("content facts incomplete: %+v", facts.Diagnostics)
	}
	codes := facts.Contexts[0].Text[0].Strings
	if len(codes) != 1 || !codes[0].Complete || len(codes[0].Codes) != 70000 {
		t.Fatalf("decoded %d strings, complete=%v reason=%q codes=%d; want one complete list of 70000", len(codes), codes[0].Complete, codes[0].Reason, len(codes[0].Codes))
	}
}

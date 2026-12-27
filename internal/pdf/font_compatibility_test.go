package pdf

import (
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

func TestFontToUnicodeCodespaceCompatibility(t *testing.T) {
	// ISO 32000-1, 9.10.3 asks for one-byte codespace ranges here. The reader keeps a map
	// with a two-byte range all the same, and leaves the judgement to the rules.
	for _, subtype := range []string{"Type1", "MMType1", "TrueType", "Type3"} {
		t.Run(subtype, func(t *testing.T) {
			o := fontObjects("BT /F1 12 Tf (A) Tj ET", strings.Replace(simpleFont(), "/Subtype /Type1", "/Subtype /"+subtype, 1))
			o[6] = pdftest.Stream("", "begincmap 2 begincodespacerange <00> <7f> <8100> <81ff> endcodespacerange 1 beginbfchar <41> <0041> endbfchar endcmap")
			f := readContent(t, o)
			if !f.Fonts.Complete || f.Fonts.Resources[0].ToUnicode.State != "parsed" || f.Fonts.Pages[0].MappedCodes != 1 {
				t.Fatal("a wide declared rectangle refused a simple font's stream", f.Fonts)
			}
		})
	}
	// The same holds for a Type 0 font, whatever ranges its Encoding CMap declares.
	font := "<< /Type /Font /Subtype /Type0 /BaseFont /Owned /Encoding 12 0 R /DescendantFonts [11 0 R] /ToUnicode 7 0 R >>"
	for _, tc := range []struct {
		name, encoding, unicode string
	}{
		{"same", "<00> <7f> <8100> <81ff>", "<00> <7f> <8100> <81ff>"},
		{"subset", "<00> <7f> <8100> <81ff>", "<40> <4f>"},
		{"split_encoding", "<00> <3f> <40> <7f>", "<00> <7f>"},
		{"split_unicode", "<00> <7f>", "<00> <3f> <40> <7f>"},
		{"extra_width", "<00> <7f>", "<00> <7f> <8100> <81ff>"},
		{"gap", "<00> <3f> <41> <7f>", "<00> <7f>"},
		{"outside", "<00> <7f>", "<00> <ff>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			block := func(spaces string) string {
				return fmt.Sprintf("begincmap %d begincodespacerange %s endcodespacerange", len(strings.Fields(spaces))/2, spaces)
			}
			o := fontObjects("BT /F1 12 Tf (A) Tj ET", font)
			o[11] = pdftest.Stream("", block(tc.encoding)+" 1 begincidchar <41> 7 endcidchar endcmap")
			o[6] = pdftest.Stream("", block(tc.unicode)+" 1 beginbfchar <41> <0041> endbfchar endcmap")
			f := readContent(t, o)
			if !f.Fonts.Complete || f.Fonts.Resources[0].ToUnicode.State != "parsed" || f.Fonts.Pages[0].MappedCodes != 1 {
				t.Fatalf("%s: a parsed ToUnicode was discarded", tc.name)
			}
		})
	}
	for _, encoding := range []string{"/Identity-H", "/Identity-V"} {
		o := fontObjects("BT /F1 12 Tf <0041> Tj ET", strings.Replace(font, "12 0 R", encoding, 1))
		o[6] = pdftest.Stream("", cmapBody("1 beginbfchar <41> <0041> endbfchar"))
		f := readContent(t, o)
		if !f.Fonts.Complete || f.Fonts.Resources[0].ToUnicode.State != "parsed" || f.Fonts.Pages[0].MappedCodes != 1 {
			t.Fatalf("%s: a parsed ToUnicode was discarded", encoding)
		}
	}
}

func assertFontMapRefused(t *testing.T, f *ContentFacts) {
	t.Helper()
	r := f.Fonts.Resources[0]
	if !f.Parsed || f.Fonts.Complete || r.Complete || r.ToUnicode.State != "refused" || r.ToUnicode.Mappings != 0 || len(r.ToUnicode.CodeSpaces) != 0 || len(r.ToUnicode.Diagnostics) == 0 || f.Fonts.Pages[0].MappedCodes != 0 || r.UnicodeComplete == nil || *r.UnicodeComplete {
		t.Fatal("incompatible/malformed map exposed complete Unicode coverage", f.Fonts)
	}
	for _, code := range f.Contexts[0].Text[0].Strings[0].Codes {
		if code.Unicode != nil || code.Mapping != "none" {
			t.Fatal("refused mapping escaped", code)
		}
	}
}

func TestFontMalformedMetadataRefusesWholeMap(t *testing.T) {
	for _, metadata := range []string{
		"/CIDSystemInfo << /Registry 42 /Ordering (UCS) /Supplement 0 >> def",
		"/CIDSystemInfo 3 dict dup begin /Registry 42 def /Ordering (UCS) def /Supplement 0 def end def",
		"/WMode (invalid) def", "/CMapName 42 def", "/CIDSystemInfo null def",
	} {
		o := fontObjects("BT /F1 12 Tf (A) Tj ET", simpleFont())
		o[6] = pdftest.Stream("", cmapBody("1 beginbfchar <41> <0041> endbfchar "+metadata))
		assertFontMapRefused(t, readContent(t, o))
	}
}

func TestFontRectangularEncodingAndToUnicode(t *testing.T) {
	font := "<< /Type /Font /Subtype /Type0 /BaseFont /Owned /Encoding 12 0 R /DescendantFonts [11 0 R] /ToUnicode 7 0 R >>"
	o := fontObjects("BT /F1 12 Tf <8140814182408241> Tj ET", font)
	space := "begincmap 1 begincodespacerange <8140> <8241> endcodespacerange "
	o[11] = pdftest.Stream("", space+"1 begincidrange <8140> <8241> 7 endcidrange endcmap")
	o[6] = pdftest.Stream("", space+"4 beginbfchar <8140> <0041> <8141> <0042> <8240> <0043> <8241> <0044> endbfchar endcmap")
	f := readContent(t, o)
	if !f.Fonts.Complete || f.Fonts.Pages[0].Codes != 4 || f.Fonts.Pages[0].MappedCodes != 4 || !*f.Fonts.Resources[0].UnicodeComplete {
		t.Fatal("rectangular maps unavailable", f.Fonts)
	}
	for i, code := range f.Contexts[0].Text[0].Strings[0].Codes {
		if code.CID == nil || *code.CID != int64(7+i) || code.Unicode == nil || *code.Unicode != string(rune('A'+i)) {
			t.Fatal("wrong rectangular mapping", i, code)
		}
	}
}

func TestFontToUnicodeRangeCrossesByteBoundary(t *testing.T) {
	font := "<< /Type /Font /Subtype /Type0 /BaseFont /Owned /Encoding /Identity-H /DescendantFonts [11 0 R] /ToUnicode 7 0 R >>"
	for _, dst := range []string{"<0041>", "[<0041> <0042>]"} {
		t.Run(dst, func(t *testing.T) {
			o := fontObjects("BT /F1 12 Tf <00ff0100> Tj ET", font)
			o[6] = pdftest.Stream("", "begincmap 1 begincodespacerange <0000> <ffff> endcodespacerange 1 beginbfrange <00ff> <0100> "+dst+" endbfrange endcmap")
			f := readContent(t, o)
			if !f.Fonts.Complete || f.Fonts.Resources[0].ToUnicode.State != "parsed" || f.Fonts.Resources[0].ToUnicode.Mappings != 2 || f.Fonts.Pages[0].MappedCodes != 2 {
				t.Fatal("consecutive ToUnicode mappings unavailable", f.Fonts)
			}
			for i, code := range f.Contexts[0].Text[0].Strings[0].Codes {
				if code.CID == nil || *code.CID != int64(255+i) || code.Unicode == nil || *code.Unicode != string(rune('A'+i)) {
					t.Fatal("wrong consecutive mapping", i, code)
				}
			}
		})
	}
}

func TestFontEncodingStreamMetadata(t *testing.T) {
	font := "<< /Subtype /Type0 /Encoding 12 0 R /DescendantFonts [11 0 R] >>"
	for _, metadata := range []string{
		"/Type /Font", "/CMapName 42", "/WMode (invalid)", "/WMode 2",
		"/CIDSystemInfo null", "/CIDSystemInfo << /Registry 42 /Ordering (UCS) /Supplement 0 >>",
		"/CIDSystemInfo << /Registry 13 0 R /Ordering (UCS) /Supplement 0 >>",
	} {
		o := fontObjects("BT /F1 12 Tf (A) Tj ET", font)
		o[11] = pdftest.Stream(metadata, "begincmap 1 begincodespacerange <00> <ff> endcodespacerange 1 begincidchar <41> 7 endcidchar endcmap")
		f := readContent(t, o)
		if !f.Parsed || f.Fonts.Complete || f.Fonts.Resources[0].Encoding.CMap.State != "refused" || f.Fonts.Pages[0].Codes != 0 || f.Fonts.Pages[0].UndecodedBytes != 1 {
			t.Fatal("malformed stream metadata exposed codes", metadata)
		}
	}
	o := fontObjects("BT /F1 12 Tf (A) Tj ET", font)
	o = append(o, "(Owned)")
	o[11] = pdftest.Stream("/Type /CMap /CMapName /Owned /WMode 0 /CIDSystemInfo << /Registry 13 0 R /Ordering (UCS) /Supplement 0 >>", "begincmap 1 begincodespacerange <00> <ff> endcodespacerange 1 begincidchar <41> 7 endcidchar endcmap")
	if f := readContent(t, o); !f.Fonts.Complete || f.Fonts.Pages[0].Codes != 1 {
		t.Fatal("valid stream metadata refused", f.Fonts.Diagnostics)
	}
	// ToUnicode ignores encoding-only stream dictionary entries per 9.10.3.
	o = fontObjects("BT /F1 12 Tf (A) Tj ET", simpleFont())
	o[6] = pdftest.Stream("/WMode (irrelevant)", cmapBody("1 beginbfchar <41> <0041> endbfchar"))
	if f := readContent(t, o); !f.Fonts.Complete || f.Fonts.Pages[0].MappedCodes != 1 {
		t.Fatal("irrelevant ToUnicode stream metadata changed mapping", f.Fonts.Diagnostics)
	}
}

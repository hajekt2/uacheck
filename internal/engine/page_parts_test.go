package engine

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// partsPage is a page of partsFile. Its content is marked as MCID 0 of a Span, which is
// the only child of a P. The resources come from the caller.
type partsPage struct{ resources, content string }

// partsFile has one page of 200 by 200 for each entry. The other objects have the
// numbers from 101 on. The Private element is not in the Document element.
func partsFile(pages []partsPage, objects []string) []byte {
	const first = 6
	list := make([]string, 100)
	for i := range list {
		list[i] = "null"
	}
	var kids, elements, nums strings.Builder
	for i, p := range pages {
		n := first + 4*i
		fmt.Fprintf(&kids, "%d 0 R ", n)
		fmt.Fprintf(&elements, "%d 0 R ", n+2)
		fmt.Fprintf(&nums, "%d [%d 0 R] ", i, n+3)
		list[n-1] = fmt.Sprintf("<< /Type /Page /Parent 2 0 R /StructParents %d /Contents %d 0 R /Resources << %s >> >>", i, n+1, p.resources)
		list[n] = pdftest.Stream("", p.content)
		list[n+1] = fmt.Sprintf("<< /Type /StructElem /S /P /P 4 0 R /K %d 0 R >>", n+3)
		list[n+2] = fmt.Sprintf("<< /Type /StructElem /S /Span /P %d 0 R /Pg %d 0 R /K 0 >>", n+2, n)
	}
	list[0] = "<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /StructTreeRoot 3 0 R /Lang (en) >>"
	list[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d /MediaBox [0 0 200 200] >>", kids.String(), len(pages))
	list[2] = "<< /Type /StructTreeRoot /K [4 0 R 5 0 R] /ParentTree << /Nums [" + nums.String() + "] >> >>"
	list[3] = "<< /Type /StructElem /S /Document /P 3 0 R /K [" + elements.String() + "] >>"
	list[4] = "<< /Type /StructElem /S /Private /P 3 0 R >>"
	return pdftest.Serialize(append(list, objects...))
}

func inSpan(content string) string {
	return "/Span << /MCID 0 >> BDC " + content + " EMC\n"
}

// The first three pages use parts of the page language that few producers write, and they
// can be read. The fourth reaches the work limit for fonts, after which the contrast rule
// has no text for the fifth either. The sixth has no usable font resources, and the font
// of the last says nothing about its characters. Each rule judges what it could read, and
// is undecided about exactly the other pages.
func TestPartsOfPagesThatCannotBeRead(t *testing.T) {
	const (
		text = "BT /F 12 Tf 10 150 Td (Quay) Tj ET"
		// The font is written in the page. Its Descent has the wrong sign, and the tilde has no
		// width.
		font = "/Font << /F << /Type /Font /Subtype /TrueType /BaseFont /Quay /Encoding /WinAnsiEncoding /ToUnicode 101 0 R /FirstChar 32 /LastChar 125 /Widths 102 0 R /FontDescriptor 103 0 R >> >>"
	)
	objects := []string{
		/* 101 */ pdftest.Stream("", "begincmap 1 begincodespacerange <00> <FF> endcodespacerange 1 beginbfrange <20> <7E> <0020> endbfrange endcmap"),
		/* 102 */ "[" + strings.Repeat("500 ", 94) + "]",
		/* 103 */ "<< /Type /FontDescriptor /FontName /Quay /Flags 32 /FontBBox [0 -200 900 800] /ItalicAngle 0 /Ascent 800 /Descent 200 /CapHeight 700 /StemV 80 /MissingWidth 400 /FontFile2 104 0 R >>",
		/* 104 */ pdftest.FontProgram(),
		/* 105 */ "<< /Type /ExtGState /LW 2 >>",
		/* 106 */ pdftest.Stream("/Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8", "\x80"),
		/* 107 */ pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /StructParents 9 /Resources << >>", "0 0 10 10 re f"),
		/* 108 */ pdftest.Stream("/Type /Pattern /PatternType 1 /PaintType 1 /TilingType 1 /BBox [0 0 4 4] /XStep 4 /YStep 4 /Resources << >>", "0 0 2 2 re f"),
		// Reading this many widths uses up the work limit for the fonts of a page.
		/* 109 */ "[" + strings.Repeat("0 ", 100_001) + "]",
		/* 110 */ "<< /Type /Font /Subtype /TrueType /BaseFont /Wide /Encoding /WinAnsiEncoding /FirstChar 0 /LastChar 100000 /Widths 109 0 R /FontDescriptor 103 0 R >>",
		/* 111 */ "<< /Type /Font /Subtype /TrueType /BaseFont /Tides >>",
		/* 112 */ "<< /Type /Font /Subtype /TrueType /BaseFont /Quay /Encoding /WinAnsiEncoding /ToUnicode 101 0 R /FirstChar 32 /LastChar 125 /Widths 102 0 R /FontDescriptor 103 0 R >>",
		/* 113 */ "<< /Type /Font /Subtype /Type0 /BaseFont /Quay /Encoding /Identity-H /ToUnicode 115 0 R /DescendantFonts [114 0 R] >>",
		/* 114 */ "<< /Type /Font /Subtype /CIDFontType2 /BaseFont /Quay /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /CIDToGIDMap /Identity /DW 500 /FontDescriptor 103 0 R >>",
		/* 115 */ pdftest.Stream("", "begincmap 1 begincodespacerange <0000> <FFFF> endcodespacerange 2 beginbfchar <0001> <0051> <0002> <0000> endbfchar endcmap"),
		/* 116 */ "<< /Type /Font /Subtype /TrueType /BaseFont /Quay /Encoding /WinAnsiEncoding /ToUnicode 101 0 R /FirstChar 32 /LastChar 125 /Widths 102 0 R /FontDescriptor 103 0 R >>",
	}
	results := runOn(t, partsFile([]partsPage{
		{font + " /ExtGState << /G 105 0 R >> /XObject << /Im 106 0 R /Fm 107 0 R >>",
			inSpan("BT /F 12 Tf 10 150 Td (Quay ~) Tj ET /Span << /ActualText <FEFF00510075006100790020006D00610070> >> BDC q 30 0 0 30 100 100 cm /Im Do Q EMC") +
				"/Artifact BMC /G gs 10 10 m 20 20 30 10 v 40 20 50 10 y S /Fm Do EMC\n"},
		{font + " /ExtGState << /G 105 0 R >> /Pattern << /Pt 108 0 R >>",
			"/Artifact BMC /G gs /Pattern cs /Pt scn 10 10 50 50 re f 0 g EMC\n" + inSpan(text)},
		{"/Font << /F 113 0 R >>", inSpan("BT /F 12 Tf 10 150 Td <00010002> Tj ET")},
		{"/Font << /F 112 0 R /W 110 0 R >> /ExtGState << /G 105 0 R >>", inSpan("/G gs BT /W 9 Tf ET /G gs " + text)},
		{"/Font << /F 116 0 R >>", inSpan(text)},
		{"/Font 9", inSpan(text)},
		{"/Font << /F 111 0 R >>", "/Artifact BMC BT /F 12 Tf 10 100 Td (\x01\x02) Tj ET EMC\n" + inSpan(text)},
	}, objects))
	for id, want := range map[string]struct {
		ruleAnswer
		findings string
	}{
		"content-tagged-or-artifact":      {passes(12), ""},
		"artifact-content-not-tagged":     {passes(7), ""},
		parentTree:                        {passes(7), ""},
		"actualtext-declares-language":    {passes(1), ""},
		"private-element-placement":       {passes(1), ""},
		"fonts-embedded":                  {ruleAnswer{rule.OutcomeFail, rule.Counts{Passed: 4, Failed: 1}}, "font-descriptor-missing@7 text-font-unresolved@6"},
		textUnicode:                       {ruleAnswer{rule.OutcomeUndecided, rule.Counts{Passed: 4}}, "font-descriptor-missing@7 text-font-unresolved@6"},
		"body-text-not-artifact":          {ruleAnswer{outcome: rule.OutcomeUndecided}, "page-content-limit@4 text-undecodable@7"},
		"tagged-text-not-only-whitespace": {ruleAnswer{rule.OutcomeUndecided, rule.Counts{Passed: 4}}, "text-undecodable@4 text-undecodable@6 text-undecodable@7"},
		"text-contrast":                   {ruleAnswer{rule.OutcomeUndecided, rule.Counts{Passed: 3}}, "font-unreadable@6 font-unreadable@7 page-text-unreadable@4 page-text-unreadable@5"},
	} {
		expectAnswers(t, results, map[string]ruleAnswer{id: want.ruleAnswer})
		var found []string
		for _, f := range results[id].Findings {
			found = append(found, fmt.Sprintf("%s@%d", f.Code, f.Location.Page))
		}
		slices.Sort(found)
		if got := strings.Join(found, " "); got != want.findings {
			t.Errorf("%s: got %s, want %s", id, got, want.findings)
		}
	}
}

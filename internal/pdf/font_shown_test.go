package pdf

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

// shownWith gives the codes of the font F of each page, as code:unknown,plain,replaced with
// the first pages. Marked content with the tag Span is replaced, and with Doubt it may be.
// Object 5 is the font, 6 the form Fm, 7 the CMap, and the pages follow.
func shownWith(t *testing.T, steps int, font, form, cmap string, contents ...string) (string, *TextNotes) {
	t.Helper()
	objects := []string{"<< /Type /Catalog /Pages 2 0 R >>", "", "<< /Font << /F 5 0 R >> /XObject << /Fm 6 0 R >> >>", "null", font,
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9] /Resources 3 0 R", form), pdftest.Stream("", cmap)}
	kids := ""
	for i, content := range contents {
		kids += fmt.Sprintf("%d 0 R ", len(objects)+1)
		objects = append(objects, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /Resources 3 0 R /Contents %d 0 R >>", 9+2*i), pdftest.Stream("", content))
	}
	objects[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d /MediaBox [0 0 9 9] >>", kids, len(contents))
	doc, err := Read(t.Context(), pdftest.Serialize(objects))
	if err != nil {
		t.Fatal(err)
	}
	notes := &TextNotes{Steps: ContentSteps{Left: steps}, Replaces: func(m ContentMark) TextReplacement {
		switch m.Tag {
		case "Span":
			return Replaced
		case "Doubt":
			return ReplacementUnknown
		}
		return NotReplaced
	}}
	content, err := doc.PageFonts(t.Context(), doc.Pages, nil, &ContentSteps{Left: 1 << 26}, notes)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range content.Fonts.Resources {
		if r.Shown == nil {
			continue
		}
		got := ""
		byValue := func(a, b CharCode) int { return cmp.Or(cmp.Compare(a.Value, b.Value), cmp.Compare(a.Width, b.Width)) }
		for _, code := range slices.SortedFunc(maps.Keys(r.Shown.Codes), byValue) {
			p := r.Shown.Codes[code]
			got += fmt.Sprintf("%0*x:%d,%d,%d ", 2*int(code.Width), code.Value, p[ReplacementUnknown], p[NotReplaced], p[Replaced])
		}
		if r.Shown.Unread != (FirstPages{}) {
			got += fmt.Sprint("unread ", r.Shown.Unread)
		}
		return strings.TrimSpace(got), notes
	}
	return "", notes
}

const (
	latinFont = "<< /Type /Font /Subtype /Type1 /BaseFont /A >>"
	wideFont  = "<< /Type /Font /Subtype /Type0 /BaseFont /A /Encoding /Identity-H >>"
	cmapFont  = "<< /Type /Font /Subtype /Type0 /BaseFont /A /Encoding 7 0 R >>"
	enough    = 1 << 24
)

func TestShownCodes(t *testing.T) {
	const twoWidths = "begincmap 2 begincodespacerange <00> <7f> <8100> <81ff> endcodespacerange endcmap"
	for _, tt := range []struct {
		name, font, form, cmap string
		contents               []string
		want                   string
	}{
		{"none", latinFont, "", "", []string{"BT /F 9 Tf () Tj ET"}, ""},
		{"once each", latinFont, "", "", []string{"BT /F 9 Tf (ABA) Tj [(C) 5 (A)] TJ ET"}, "41:0,1,0 42:0,1,0 43:0,1,0"},
		{"invisible", latinFont, "", "", []string{"BT /F 9 Tf 3 Tr (A) Tj ET"}, "41:0,1,0"},
		{"first page", latinFont, "", "", []string{"", "BT /F 9 Tf (A) Tj ET", "BT /F 9 Tf (A) Tj ET"}, "41:0,2,0"},
		{"replaced", latinFont, "", "", []string{"/Span BMC BT /F 9 Tf (A) Tj ET EMC BT /F 9 Tf (B) Tj ET", "BT /F 9 Tf (A) Tj ET"}, "41:0,2,1 42:0,1,0"},
		{"replaced further out", latinFont, "", "", []string{"/Span BMC /P BMC BT /F 9 Tf (A) Tj ET EMC BT (B) Tj ET EMC BT /F 9 Tf (C) Tj ET"}, "41:0,0,1 42:0,0,1 43:0,1,0"},
		{"replaced within doubt", latinFont, "", "", []string{"/Doubt BMC BT /F 9 Tf (A) Tj ET /Span BMC BT /F 9 Tf (B) Tj ET EMC EMC"}, "41:1,0,0 42:0,0,1"},
		{"not closed", latinFont, "", "", []string{"/Span BMC BT /F 9 Tf (A) Tj ET", "BT /F 9 Tf (B) Tj ET"}, "41:1,0,0 42:0,2,0"},
		{"not opened", latinFont, "", "", []string{"EMC /Span BMC BT /F 9 Tf (A) Tj ET EMC"}, "41:1,0,0"},
		{"form", latinFont, "BT /F 9 Tf (A) Tj ET", "", []string{"/Fm Do"}, "41:0,1,0"},
		{"form inside replaced content", latinFont, "BT /F 9 Tf (A) Tj ET", "", []string{"/Span BMC /Fm Do EMC", "/Fm Do BT /F 9 Tf (B) Tj ET"}, "41:0,2,1 42:0,2,0"},
		{"marks end with the form", latinFont, "/Span BMC BT /F 9 Tf (A) Tj ET EMC", "", []string{"/Fm Do BT /F 9 Tf (B) Tj ET"}, "41:0,0,1 42:0,1,0"},
		{"two bytes", wideFont, "", "", []string{"BT /F 9 Tf <00410042> Tj ET"}, "0041:0,1,0 0042:0,1,0"},
		{"incomplete code", wideFont, "", "", []string{"BT /F 9 Tf <004100> Tj ET"}, "0041:0,1,0 unread [0 1 0]"},
		{"codes of an embedded CMap", cmapFont, "", twoWidths, []string{"BT /F 9 Tf <418102> Tj ET"}, "41:0,1,0 8102:0,1,0"},
		{"one value with two lengths", cmapFont, "", "begincmap 2 begincodespacerange <40> <7f> <0000> <00ff> endcodespacerange endcmap", []string{"BT /F 9 Tf <410041> Tj ET", "/Span BMC BT /F 9 Tf <004141> Tj ET EMC"}, "41:0,1,2 0041:0,1,2"},
		{"code outside of the CMap", cmapFont, "", twoWidths, []string{"BT /F 9 Tf <4190> Tj ET", "/Span BMC BT /F 9 Tf <42> Tj ET EMC"}, "41:0,1,0 42:0,0,2 unread [0 1 0]"},
		{"damaged CMap", cmapFont, "", "begincmap )", []string{"BT /F 9 Tf <41> Tj ET"}, "unread [0 1 0]"},
		{"CMap that is not in the file", strings.Replace(cmapFont, "7 0 R", "/GB-EUC-H", 1), "", "", []string{"BT /F 9 Tf <41> Tj ET"}, "unread [0 1 0]"},
	} {
		if got, _ := shownWith(t, enough, tt.font, tt.form, tt.cmap, tt.contents...); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// With too few steps the text is unread, and the codes before that stay.
func TestShownCodesSteps(t *testing.T) {
	const content, all = "BT /F 9 Tf (AB) Tj /Span BMC (C) Tj EMC ET", "41:0,1,0 42:0,1,0 43:0,0,1"
	_, notes := shownWith(t, enough, latinFont, "", "", content)
	used, partly := enough-notes.Steps.Left, 0
	for steps := range used {
		got, notes := shownWith(t, steps, latinFont, "", "", content)
		if !strings.Contains(got, "unread") || notes.Steps.Left < 0 {
			t.Errorf("%d steps: %q, %d left", steps, got, notes.Steps.Left)
		}
		if strings.HasPrefix(got, "41:0,1,0 ") {
			partly++
		}
	}
	if got, _ := shownWith(t, used, latinFont, "", "", content); got != all || partly == 0 {
		t.Errorf("%d steps: %q, %d times a part", used, got, partly)
	}
}

func TestShownRenderedVisibility(t *testing.T) {
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [6 0 R 8 0 R] /Count 2 /MediaBox [0 0 9 9] >>",
		"<< /Font << /F 5 0 R >> >>",
		"null",
		latinFont,
		"<< /Type /Page /Parent 2 0 R /Resources 3 0 R /Contents 7 0 R >>",
		pdftest.Stream("", "BT /F 9 Tf 3 Tr (AB) Tj 0 Tr (B) Tj ET"),
		"<< /Type /Page /Parent 2 0 R /Resources 3 0 R /Contents 9 0 R >>",
		pdftest.Stream("", "BT /F 9 Tf 0 Tr (A) Tj ET"),
	}
	doc, err := Read(t.Context(), pdftest.Serialize(objects))
	if err != nil {
		t.Fatal(err)
	}
	notes := &TextNotes{Steps: ContentSteps{Left: enough}}
	content, err := doc.PageFonts(t.Context(), doc.Pages, nil, &ContentSteps{Left: 1 << 26}, notes)
	if err != nil {
		t.Fatal(err)
	}
	var shown *ShownText
	for _, r := range content.Fonts.Resources {
		if r.Shown != nil {
			shown = r.Shown
		}
	}
	if shown == nil {
		t.Fatal("no shown codes")
	}
	// A was invisible on page 1, then visible on page 2.
	if got := shown.Rendered[CharCode{'A', 1}]; got != [2]int{2, 0} {
		t.Errorf("A rendered = %v, want [2 0]", got)
	}
	// B was invisible then visible on page 1.
	if got := shown.Rendered[CharCode{'B', 1}]; got != [2]int{1, 0} {
		t.Errorf("B rendered = %v, want [1 0]", got)
	}
}

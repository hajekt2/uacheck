package facts_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
)

// SpokenTexts finds a language for a text when the rule about texts without a language does.
func TestSpokenLanguageIsContentLanguage(t *testing.T) {
	const text = " BT /F 10 Tf 20 300 Td (Hello) Tj ET "
	for name, tt := range map[string]struct{ element, content string }{
		"none":                    {"", "/P << /MCID 0 >> BDC" + text + "EMC"},
		"tag":                     {"/Lang (en)", "/P << /MCID 0 >> BDC" + text + "EMC"},
		"empty tag":               {"/Lang ()", "/P << /MCID 0 >> BDC" + text + "EMC"},
		"Span":                    {"", "/Span << /MCID 0 /Lang (en) >> BDC" + text + "EMC"},
		"empty Span":              {"/Lang (en)", "/Span << /MCID 0 /Lang () >> BDC" + text + "EMC"},
		"another mark":            {"", "/P << /MCID 0 /Lang (en) >> BDC" + text + "EMC"},
		"another empty mark":      {"/Lang (en)", "/P << /MCID 0 /Lang () >> BDC" + text + "EMC"},
		"Span inside":             {"", "/P << /MCID 0 >> BDC /Span << /Lang (en) >> BDC" + text + "EMC EMC"},
		"another mark inside":     {"", "/P << /MCID 0 >> BDC /P << /Lang (en) >> BDC" + text + "EMC EMC"},
		"mark in a Span":          {"", "/P << /MCID 0 >> BDC /Span << /Lang (en) >> BDC /P BMC" + text + "EMC EMC EMC"},
		"Span around the tag":     {"", "/Span << /Lang (en) >> BDC /P << /MCID 0 >> BDC" + text + "EMC EMC"},
		"empty Span around it":    {"/Lang (en)", "/Span << /Lang () >> BDC /P << /MCID 0 >> BDC" + text + "EMC EMC"},
		"MCID that has no owner":  {"", "/P << /MCID 0 >> BDC /Span << /Lang (en) >> BDC /P << /MCID 7 >> BDC" + text + "EMC EMC EMC"},
		"MCID that no tag claims": {"/Lang (en)", "/P << /MCID 0 >> BDC /Span << /MCID 7 >> BDC" + text + "EMC EMC"},
	} {
		for tags, damage := range []string{"", "0 [11 0 R", "0 [12 0 R"} { // of the ParentTree, with one tag and with two
			element := pdftest.Element{Role: "P", Entries: tt.element, Content: []int{0}}
			objects := pdftest.DocumentObjects([]pdftest.Page{{Resources: "/Font << /F 8 0 R >>", Content: tt.content}}, slices.Repeat([]pdftest.Element{element}, max(tags, 1)),
				"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
			objects[0] = strings.Replace(objects[0], "/Lang (en-US)", "", 1)
			if damage != "" {
				objects[2] = strings.Replace(objects[2], damage, "0 [true", 1)
			}
			doc, err := facts.Open(t.Context(), pdftest.SerializeWithInfo(objects, 5))
			if err != nil {
				t.Fatal(err)
			}
			texts, _, err := doc.SpokenTexts(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			content, err := doc.ContentLanguage(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if len(texts) != 1 || (texts[0].Lang == "en") != (content.TextRuns.Passed == 1) {
				t.Errorf("%s, damage %q: got %d texts %+v, but %d passed", name, damage, len(texts), texts, content.TextRuns.Passed)
			}
		}
	}
}

// The languages of marked content take nothing from what other rules may read.
func TestMarkedLanguagesHaveTheirOwnLimit(t *testing.T) {
	const parts, marks = 16, 32
	fill := "a" + strings.Repeat("a", 16<<20/(parts*marks)-1)
	page := pdftest.Page{Resources: "/Font << /F 8 0 R >>"}
	for i := range parts {
		content := strings.Repeat(fmt.Sprintf("/Span << /Lang (en-US) /ActualText (%s) >> BDC EMC\n", fill), marks)
		if i == 0 {
			page.Content = content
		} else {
			page.MoreContent = append(page.MoreContent, content)
		}
	}
	doc, err := facts.Open(t.Context(), pdftest.Document([]pdftest.Page{page}, []pdftest.Element{{Role: "P", Content: []int{0}}}, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"))
	if err != nil {
		t.Fatal(err)
	}
	g, err := doc.ContentGeometry(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if n := len(g.Pages[0].Sequences); g.BudgetHit || n != parts*marks {
		t.Errorf("budget hit %v after %d of %d sequences", g.BudgetHit, n, parts*marks)
	}
}

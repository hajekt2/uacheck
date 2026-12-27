package layout

import (
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/rule"
)

var paragraphRules = map[string]ruleFunc{"Paragraph": Paragraph}

func TestParagraphParents(t *testing.T) {
	const inLine = "warn paragraph-in-line@"
	check(t, paragraphRules, "P", []sample{
		{"top", "", "warn element-at-top-level@/P"},
		{"grouped at the top", "NonStruct", "warn element-at-top-level@/NonStruct/P"},
		{"list", "L", "fail parent-not-suitable@/L/P"},
		{"grouped in a list", "L|NonStruct", "fail parent-not-suitable@/L/NonStruct/P"},
		// The conformance rule of the parent reports these.
		{"table", "Table", none},
		{"row", "Table|TR", none},
		{"head", "Table|THead", none},
		{"body", "Table|TBody", none},
		{"foot", "Table|TFoot", none},
		{"table of contents", "TOC", none},
		{"list item", "L|LI", none},
		{"ruby", "Ruby", none},
		// Nothing is known about these places.
		{"no standard type", "Mine", none},
		{"looped parent", "Loop", none},
		{"private", "Private|Sect", none},
	})
	for _, parent := range []string{
		"Document", "Part", "Art", "Sect", "Div", "BlockQuote", "Index", "Caption", "Figure",
		"Table|TR|TD", "Table|TR|TH", "L|LI|LBody", "TOC|TOCI", "Note", "Note|NonStruct",
		"Sect /A << /O /Layout /Placement /Inline >>",
	} {
		check(t, paragraphRules, "P", []sample{{parent, parent, "pass"}})
	}
	for _, tt := range []struct{ parent, path string }{
		{"Sect|P", "/Sect/P"}, {"Sect|Para", "/Sect/Para"}, {"Sect|P|NonStruct", "/Sect/P/NonStruct"},
		{"H", "/H"}, {"H1", "/H1"}, {"H6", "/H6"}, {"H12", "/H12"},
		{"Span", "/Span"}, {"Quote", "/Quote"}, {"Reference", "/Reference"}, {"BibEntry", "/BibEntry"},
		{"Code", "/Code"}, {"Link", "/Link"}, {"Annot", "/Annot"}, {"Warichu", "/Warichu"},
		{"Warichu|WT", "/Warichu/WT"}, {"Ruby|RB", "/Ruby/RB"},
	} {
		check(t, paragraphRules, "P", []sample{{tt.parent, tt.parent, inLine + tt.path + "/P"}})
	}
}

func TestParagraphParentLayout(t *testing.T) {
	const (
		warned  = "warn paragraph-in-line@/Span/P"
		unknown = "undecided parent-placement-unknown@/Span/P"
	)
	check(t, paragraphRules, "P", []sample{
		{"block", placed("Span", "Block"), "pass"},
		{"before", placed("Span", "Before"), "pass"},
		{"start", placed("Span", "Start"), "pass"},
		{"end", placed("Span", "End"), "pass"},
		{"block by class", "Span /C /Block", "pass"},
		{"floating by class", "Span /C /Before", "pass"},
		{"inline", placed("Span", "Inline"), warned},
		{"inline by class", "Span /C /Inline", warned},
		{"own inline beats the class", "Span /C /Block /A << /O /Layout /Placement /Inline >>", warned},
		{"own block beats the class", "Span /C /Inline /A << /O /Layout /Placement /Block >>", "pass"},
		{"unknown value", placed("Span", "Mine"), unknown},
		{"conflict", "Span /A [<< /O /Layout /Placement /Block >> << /O /Layout /Placement /Inline >>]", unknown},
		{"unread", "Span /A 7 0 R", unknown},
		{"not read past a wrapper", placed("Span", "Block") + "|NonStruct", "pass"},
		{"not read further out", placed("Span", "Block") + "|Span", "warn paragraph-in-line@/Span/Span/P"},
		// Paragraphs and headings hold a line whatever their Placement says.
		{"paragraph that is placed", "Sect|" + placed("P", "Block"), "warn paragraph-in-line@/Sect/P/P"},
		{"heading that is placed", placed("H1", "Before"), "warn paragraph-in-line@/H1/P"},
	})
	// The layout of the paragraph itself changes nothing.
	check(t, paragraphRules, placed("P", "Inline"), []sample{
		{"inline in a section", "Sect", "pass"},
		{"inline in a paragraph", "Sect|P", "warn paragraph-in-line@/Sect/P/P"},
	})
	check(t, paragraphRules, placed("P", "Block"), []sample{{"block in a paragraph", "Sect|P", "warn paragraph-in-line@/Sect/P/P"}})
}

func TestEachParagraphHasItsOwnFinding(t *testing.T) {
	p := element("P")
	result := run(t, Paragraph, element("Document", p, element("P", p, p), element("H1", p), element("L", p), element("Note", p, p)))
	want := "fail paragraph-in-line@/Document/P[2]/P paragraph-in-line@/Document/P[2]/P[2] paragraph-in-line@/Document/H1/P parent-not-suitable@/Document/L/P"
	if got := answer(result); got != want || result.Counts != (rule.Counts{Passed: 4, Warned: 3, Failed: 1}) {
		t.Errorf("got %q %+v", got, result.Counts)
	}
	ids := map[string]bool{}
	for _, f := range result.Findings {
		ids[f.ID] = true
	}
	if len(ids) != len(result.Findings) || ids[""] {
		t.Errorf("IDs: %v", ids)
	}
}

// A P directly in a link gets advice that keeps the text with its annotation. The
// outcome and the code are those of every other P in a line.
func TestParagraphInLinkAdvice(t *testing.T) {
	for _, tt := range []struct {
		name, kids string
		link       bool
	}{
		{"link", element("Link", element("P")), true},
		{"mapped link", element("Anchor", element("P")), true},
		{"through a wrapper", element("Link", element("NonStruct", element("P"))), true},
		{"span", element("Span", element("P")), false},
		{"annot", element("Annot", element("P")), false},
		{"further out", element("Link", element("Span", element("P"))), false},
	} {
		result := run(t, Paragraph, element("Sect", tt.kids))
		if result.Outcome != rule.OutcomeWarn || len(result.Findings) != 1 || result.Findings[0].Code != "paragraph-in-line" {
			t.Fatalf("%s: got %q", tt.name, answer(result))
		}
		message := result.Findings[0].Message
		if strings.Contains(message, "Do not move only the P out of the Link") != tt.link ||
			strings.Contains(message, "If its text is part of that line") == tt.link ||
			strings.Contains(message, "but only if any linked or annotated text in it stays together with its annotation reference under Link or Annot") == tt.link {
			t.Errorf("%s: %q", tt.name, message)
		}
	}
}

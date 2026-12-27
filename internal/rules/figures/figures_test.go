package figures

import (
	"context"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

type ruleFunc = func(context.Context, *facts.Document) (rule.Result, error)

type sample struct{ name, kids, want string }

// check runs a rule on the kids of the structure tree root. Page 1 is object 5 and
// page 2 is object 7. On both, item 0 is text, item 1 a line and item 2 an
// object that is not there. Object 9 is a text, 10 an empty one and 11 a figure.
func check(t *testing.T, run ruleFunc, samples []sample) {
	t.Helper()
	const page = "/P << /MCID 0 >> BDC BT /F 9 Tf (Sales) Tj ET EMC /P << /MCID 1 >> BDC 0 0 m 9 9 l S EMC /P << /MCID 2 >> BDC /Lost Do EMC"
	for _, tt := range samples {
		doc, err := facts.Open(t.Context(), pdftest.Tagged("/RoleMap << /Bad 7 /Bild /Figure /H7 /H6 >> /ClassMap << /Block << /O /Layout /Placement /Block /BBox [0 0 9 9] >> >> /K ["+tt.kids+"]", []string{page, page},
			"(A tree)", "()", "<< /S /Figure /Pg 5 0 R /K 1 >>"))
		if err != nil {
			t.Fatal(err)
		}
		result, err := run(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		got := string(result.Outcome)
		for _, f := range result.Findings {
			got += " " + f.Code
		}
		if got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func element(name, entries string) string { return "<< /S /" + name + " " + entries + " >> " }

// oneOf returns an element of each type with the same entries.
func oneOf(types []string, entries string) string {
	var b strings.Builder
	for _, name := range types {
		b.WriteString(element(name, entries))
	}
	return b.String()
}

func TestAlternativeText(t *testing.T) {
	const empty, missing, unreadable = "alternative-text-empty", "alternative-text-missing", "alternative-text-unreadable"
	// Bytes of no character, and half of a UTF-16 character.
	const noCharacter, broken = "<9F>", "<FEFF00>"
	for _, tt := range []struct{ name, entries, figure, formula string }{
		{"nothing", "", "fail " + missing, "fail " + missing},
		{"Alt", "/Alt (A tree)", "pass", "pass"},
		{"ActualText", "/ActualText (A)", "pass", "fail " + missing},
		{"empty Alt", "/Alt ()", "fail " + empty, "fail " + empty},
		{"empty ActualText", "/ActualText ()", "fail " + empty, "fail " + missing},
		{"Alt beside empty ActualText", "/Alt (A tree) /ActualText ()", "pass", "pass"},
		{"empty Alt beside ActualText", "/Alt () /ActualText (A)", "pass", "fail " + empty},
		{"white space", "/Alt ( \\t) /ActualText <FEFF00A0200B>", "fail " + empty, "fail " + empty},
		{"null", "/Alt null", "fail " + missing, "fail " + missing},
		{"no character", "/Alt " + noCharacter, "undecided " + unreadable, "undecided " + unreadable},
		{"broken text", "/Alt " + broken, "undecided " + unreadable, "undecided " + unreadable},
		{"invisible characters", "/Alt <FEFFFE0F034F>", "fail " + empty, "fail " + empty},
		{"emoji with a variation selector", "/Alt <FEFF2764FE0F>", "pass", "pass"},
		{"indirect", "/Alt 9 0 R", "pass", "pass"},
		{"indirect and empty", "/Alt 10 0 R", "fail " + empty, "fail " + empty},
		{"some characters", "/Alt (caf\\237)", "pass", "pass"},
		{"broken text beside ActualText", "/Alt " + broken + " /ActualText (A)", "pass", "undecided " + unreadable},
		{"not a string", "/Alt 7", "undecided " + unreadable, "undecided " + unreadable},
	} {
		check(t, AlternativeText, []sample{{tt.name, element("Figure", tt.entries), tt.figure}})
		check(t, FormulaAlternativeText, []sample{{tt.name, element("Formula", tt.entries), tt.formula}})
	}
	check(t, AlternativeText, []sample{
		{"no figure", element("P", ""), "not_applicable"},
		{"mapped", element("Bild", ""), "fail " + missing},
		{"unknown type", element("Bad", ""), "undecided wrong-type"},
		{"unknown type with Alt", element("Bad", "/Alt (A tree)"), "undecided wrong-type"},
		{"below an unknown type", element("Bad", "/K "+element("Sect", "/K "+element("Figure", ""))), "undecided wrong-type"},
		{"below an unknown type and beside it", element("Bad", "/K "+element("Figure", "")) + element("Figure", ""), "fail " + missing + " wrong-type"},
		{"private", element("Private", "/K 11 0 R"), "not_applicable"},
		{"private and outside", element("Private", "/K 11 0 R") + element("Div", "/K 11 0 R"), "undecided kid-shared"},
	})
}

func TestAlternativeTextNotPath(t *testing.T) {
	const path = "warn alternative-text-is-path"
	for alt, want := range map[string]string{
		`C:\\pictures\\a tree`: path,
		"file:///home/a tree":  path,
		`\\\\server\\a tree`:   path,
		"image1.png":           path,
		" photo.jpeg ":         path,
		"image1.png\\000":      path,
		"A tree in a.png":      "pass",
		// The space between the words does not break the line.
		`\376\377\000A\000\240\000b\000.\000p\000n\000g`: "pass",
		"A tree.":                    "pass",
		"Fig.1":                      "pass",
		"Diagram of a file: C:\\\\x": "pass",
		"":                           "not_applicable",
		"\\237":                      "undecided alternative-text-unreadable",
	} {
		check(t, AlternativeTextNotPath, []sample{{alt, element("Span", "/Alt ("+alt+")"), want}})
	}
}

func TestTextWithoutAlternative(t *testing.T) {
	const hides, content = "warn alternative-text-hides-text", " /Pg 5 0 R /K "
	check(t, TextWithoutAlternative, []sample{
		{"text", element("P", "/Alt (Sales)"+content+"0"), hides},
		{"text below", element("P", "/Alt (Sales) /K "+element("Span", content+"0")), hides},
		{"no alternative", element("P", content+"0"), "not_applicable"},
		{"empty alternative", element("P", "/Alt ()"+content+"0"), "not_applicable"},
		{"no text", element("Span", "/Alt (A line)"+content+"1"), "pass"},
		{"unread content", element("Span", "/Alt (A line)"+content+"2"), "undecided element-text-unreadable"},
		{"unread alternative", element("Span", "/Alt <9F>"+content+"0"), "undecided alternative-text-unreadable"},
		{"text and a reference that is not", element("P", "/Alt (Sales) /Pg 5 0 R /K [0 << /Type /MCR /MCID (x) >>]"), hides},
		{"reference without a number", element("P", "/Alt (Sales) /Pg 5 0 R /K << /Type /MCR /MCID (x) >>"), "undecided element-text-unreadable"},
		{"other types", oneOf([]string{"Figure", "Formula", "Link", "Form", "Annot", "TD"}, "/Alt (Sales)"+content+"0"), "not_applicable"},
	})
	for _, heading := range []string{"H", "H1", "H6", "H7", "H12"} {
		check(t, TextWithoutAlternative, []sample{{heading, element(heading, "/Alt (Sales)"+content+"0"), hides}})
	}
}

func TestBoundingBox(t *testing.T) {
	box := func(value string) string {
		return element("Figure", "/Pg 5 0 R /K 1 /A << /O /Layout /BBox "+value+" >>")
	}
	const missing, invalid = "fail bounding-box-missing", "fail bounding-box-invalid"
	check(t, BoundingBox, []sample{
		{"box", box("[0 0 9 9.5]"), "pass"},
		{"no box", element("Figure", "/Pg 5 0 R /K 1"), missing},
		{"null", box("null"), missing},
		{"other owner", element("Figure", "/Pg 5 0 R /K 1 /A << /O /Table /BBox [0 0 9 9] >>"), missing},
		{"three numbers", box("[0 0 9]"), invalid},
		{"five numbers", box("[0 0 9 9 9]"), invalid},
		{"a name", box("[0 0 9 /A]"), invalid},
		{"not an array", box("9"), invalid},
		{"replaced", element("Figure", "/ActualText (A) /Pg 5 0 R /K 1"), "not_applicable"},
		{"empty ActualText", element("Figure", "/ActualText () /Pg 5 0 R /K 1"), missing},
		{"no content", element("Figure", ""), "not_applicable"},
		{"no content and a wrong box", element("Figure", "/A << /O /Layout /BBox 9 >>"), "not_applicable"},
		{"empty child", element("Figure", "/K "+element("Span", "/Pg 5 0 R")), "not_applicable"},
		{"no content and a gap", element("Figure", "/K (x)"), "undecided figure-pages-unknown"},
		{"content in a child", element("Figure", "/K "+element("Span", "/Pg 5 0 R /K 1")), missing},
		{"two pages", element("Figure", "/K ["+element("P", "/Pg 5 0 R /K 1")+element("P", "/Pg 7 0 R /K 1")+"]"), "pass"},
		{"unknown page", element("Figure", "/K 1"), "undecided figure-pages-unknown"},
		{"unread attributes", element("Figure", "/Pg 5 0 R /K 1 /A 7"), "undecided bounding-box-unknown"},
		{"box from a class", element("Figure", "/Pg 5 0 R /K 1 /C /Block"), "pass"},
		{"unread ActualText", element("Figure", "/ActualText <FEFF00> /Pg 5 0 R /K 1"), "undecided replacement-text-unreadable"},
		{"unread ActualText and a box", element("Figure", "/ActualText <FEFF00> /Pg 5 0 R /K 1 /A << /O /Layout /BBox [0 0 9 9] >>"), "pass"},
		{"two boxes", element("Figure", "/Pg 5 0 R /K 1 /A [<< /O /Layout /BBox [0 0 9 9] >> << /O /Layout /BBox [0 0 8 8] >>]"), "undecided bounding-box-unknown"},
	})
}

func TestPlacement(t *testing.T) {
	const blocks, line = "/A << /O /Layout /Placement /Block >>", "/A << /O /Layout /Placement /Inline >>"
	in := func(parent, entries string) string { return element(parent, "/K "+element("Figure", entries)) }
	const wrong, block, unknown = "fail parent-not-suitable", "warn block-in-line", "undecided placement-unknown"
	check(t, Placement, []sample{
		{"block in a section", in("Sect", blocks), "pass"},
		{"float in a section", in("Sect", "/A << /O /Layout /Placement /End >>"), "pass"},
		{"inline in a section", in("Sect", line), "pass"},
		{"default in a section", in("Sect", ""), "pass"},
		{"inline in a paragraph", in("P", ""), "pass"},
		{"block in a paragraph", in("P", blocks), block},
		{"in a cell", in("TD", "") + in("LBody", blocks), "pass"},
		{"at the top", element("Figure", blocks), "warn element-at-top-level"},
		{"grouped at the top", in("NonStruct", blocks), "warn element-at-top-level"},
		{"grouped in a row", element("TR", "/K "+in("NonStruct", blocks)) + in("Sect", ""), "pass"},
		{"below an unknown type", in("Bad", blocks), "undecided wrong-type"},
		{"no standard parent", in("Mine", blocks), "pass"},
		{"unread attributes in a section", in("Sect", "/A 7"), "pass"},
		{"unread attributes", in("P", "/A 7"), unknown},
		{"not a name", in("P", "/A << /O /Layout /Placement 7 >>"), unknown},
		{"block from a class", in("P", "/C /Block"), block},
		{"the element wins over the class", in("P", "/C /Block "+line), "pass"},
		{"block in a deep heading", in("H7", blocks) + in("H12", blocks), block + " block-in-line"},
		{"block in the text of a cell", element("TD", "/K "+in("Span", blocks)), block},
		{"in private", element("Private", "/K "+in("TR", "")), "not_applicable"},
		{"in a paragraph and a row", element("P", "/K 11 0 R") + element("TR", "/K 11 0 R"), "undecided kid-shared"},
		{"unread attributes in a list", in("L", "/A 7"), wrong},
		// The rule for the list cannot tell what the figure is, so this is the only failure.
		{"grouped in a list", element("L", "/K "+in("NonStruct", blocks)), wrong},
		{"in a list and at the top", in("L", "") + element("Figure", ""), wrong + " element-at-top-level"},
		{"in a list item", element("L", "/K "+in("LI", blocks)), "pass"},
	})
	for _, parent := range []string{"L", "Ruby", "Warichu"} {
		check(t, Placement, []sample{{parent, in(parent, blocks), wrong}})
	}
	// The conformance rules for these have the finding.
	for _, parent := range []string{"Table", "TR", "THead", "TBody", "TFoot", "TOC"} {
		check(t, Placement, []sample{{parent, in(parent, blocks), "not_applicable"}})
	}
	check(t, FormulaPlacement, []sample{
		{"figure", in("TR", ""), "not_applicable"},
		{"formula", element("L", "/K "+element("Formula", "")), wrong},
		{"formula in a row", element("TR", "/K "+element("Formula", "")), "not_applicable"},
	})
}

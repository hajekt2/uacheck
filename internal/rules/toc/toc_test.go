package toc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

type ruleFunc = func(context.Context, *facts.Document) (rule.Result, error)

type sample struct{ name, kids, want string }

// open has the kids of the structure tree root. Object 5 is the page. On it, items 0 and 4
// are text, 1 is a space, 2 is empty and 3 is an area. Object 7 is a TOCI with a link, 8 a
// Link, 9 a P, 10 a P with a link, 11 a TOC with an entry and 12 an annotation. Object 13
// cannot be read. Object 14 is an entry that is in itself.
func open(t *testing.T, kids string) *facts.Document {
	t.Helper()
	doc, err := facts.Open(t.Context(), pdftest.Tagged("/RoleMap << /Bad 7 /Contents /TOC /Line /Entry /Entry /TOCI /Jump /Link /Loop /Pool /Pool /Loop /Quote /TOCI /Remark /Span >> /K ["+kids+"]",
		[]string{"/P << /MCID 0 >> BDC BT /F 9 Tf (Milk) Tj ET EMC /P << /MCID 1 >> BDC BT /F 9 Tf ( ) Tj ET EMC /P << /MCID 2 >> BDC EMC " +
			"/P << /MCID 3 >> BDC 0 0 9 9 re f EMC /P << /MCID 4 >> BDC BT /F 9 Tf (Eggs) Tj ET EMC"},
		"<< /S /TOCI /K << /S /Link >> >>", "<< /S /Link >>", "<< /S /P >>", "<< /S /P /K << /S /Link >> >>", "<< /S /TOC /K << /S /TOCI >> >>",
		"<< /Type /Annot /Subtype /Link /Rect [0 0 9 9] >>", "13 0 R", "<< /S /TOCI /K [<< /S /P /K 14 0 R >>] >>"))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func run(t *testing.T, rule ruleFunc, kids string) rule.Result {
	t.Helper()
	result, err := rule(t.Context(), open(t, kids))
	if err != nil {
		t.Fatal(err)
	}
	for i := range result.Findings { // as the engine does
		result.Findings[i].RuleID = result.RuleID
	}
	if err := result.Complete(t.Context()); err != nil {
		t.Fatal(err)
	}
	return result
}

// check compares the outcome, the code of each finding and the path of its place.
func check(t *testing.T, rule ruleFunc, samples []sample) {
	t.Helper()
	for _, tt := range samples {
		result := run(t, rule, tt.kids)
		got := string(result.Outcome)
		for _, f := range result.Findings {
			got += " " + f.Code + "@" + strings.ReplaceAll(f.Location.StructPath, "[1]", "")
		}
		if got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func element(name string, kids ...string) string {
	name, entries, _ := strings.Cut(name, " ")
	return "<< /S /" + name + " " + entries + " /K [" + strings.Join(kids, "") + "] >> "
}

func toc(kids ...string) string  { return element("TOC", kids...) }
func toci(kids ...string) string { return element("TOCI", kids...) }
func sect(kids ...string) string { return element("Sect", kids...) }
func wrap(kids ...string) string { return element("NonStruct", kids...) }

var (
	link      = element("Link")
	reference = element("Reference", link)
	entry     = toci(element("Lbl"), reference, wrap(), element("Reference"))
	p         = element("P")
	capt      = element("Caption")
	bad       = element("Bad")
	lost      = "13 0 R "
)

func TestContents(t *testing.T) {
	check(t, Contents, []sample{
		{"entries", sect(toc(entry, entry)), "pass"},
		{"caption and entries", sect(toc(capt, entry)), "pass"},
		{"as in the example of the standard", sect(toc(capt, entry, toc(entry, entry), entry, toc(entry))), "pass"},
		{"only tables of contents", sect(toc(toc(entry), toc(entry))), "pass"},
		{"in an entry", sect(toc(toci(p, toc(entry)))), "pass"},
		{"grouped", sect(toc(wrap(entry, wrap(toc(entry))))), "pass"},
		{"mapped", sect(element("Contents", element("Entry"), element("Line"))), "pass"},
		{"standard type mapped to an entry", sect(toc(element("Quote"))), "pass"},
		{"no entries", sect(toc()), "pass"},
		{"in no standard type", element("Mine", toc(entry)), "pass"},
		{"none", p + element("Mine"), "not_applicable"},
		{"in private", element("Private", toc(p)), "not_applicable"},

		{"top", toc(entry), "warn element-at-top-level@/TOC"},
		{"grouped at the top", wrap(toc(entry)), "warn element-at-top-level@/NonStruct/TOC"},
		{"in a list", sect(element("L", toc(entry))), "fail parent-not-suitable@/Sect/L/TOC"},
		{"grouped in a list", sect(element("L", wrap(toc(entry)))), "fail parent-not-suitable@/Sect/L/NonStruct/TOC"},
		{"in a table", element("Table", toc(entry)), "not_applicable"}, // The rule for the parent has the finding.
		{"grouped in a row", element("TR", wrap(toc(entry))), "not_applicable"},
		{"wrong child in a table", element("Table", toc(p)), "fail child-not-allowed@/Table/TOC/P"},
		{"in ruby", element("Ruby", toc(entry)), "fail parent-not-suitable@/Ruby/TOC"},
		{"in warichu", element("Warichu", toc(entry)), "fail parent-not-suitable@/Warichu/TOC"},

		{"in a paragraph", element("P", toc(entry)), "warn toc-in-line@/P/TOC"},
		{"in a paragraph that is a block", element("P /A << /O /Layout /Placement /Block >>", toc(entry)), "warn toc-in-line@/P/TOC"},
		{"in a heading", element("H7", toc(entry)), "warn toc-in-line@/H7/TOC"},
		{"in a link", element("Link", toc(entry)), "warn toc-in-line@/Link/TOC"},
		{"in an inline span", element("Remark /A << /O /Layout /Placement /Inline >>", toc(entry)), "warn toc-in-line@/Remark/TOC"},
		{"in a span that is a block", element("Remark /A << /O /Layout /Placement /Block >>", toc(entry)), "pass"},
		{"in a span before the text", element("Remark /A << /O /Layout /Placement /Before >>", toc(entry)), "pass"},
		{"in a span at the start", element("Remark /A << /O /Layout /Placement /Start >>", toc(entry)), "pass"},
		{"in a span at the end", element("Remark /A << /O /Layout /Placement /End >>", toc(entry)), "pass"},
		{"in a span with another layout", element("Remark /A << /O /Layout /Placement /Mine >>", toc(entry)), "undecided placement-unknown@/Remark/TOC"},
		{"in a span with an unread layout", element("Remark /A 13 0 R", toc(entry)), "undecided placement-unknown@/Remark/TOC"},

		{"paragraph", sect(toc(entry, p, entry)), "fail child-not-allowed@/Sect/TOC/P"},
		{"several children", sect(toc(element("H1"), wrap(element("Span")), element("Div", entry))), "fail child-not-allowed@/Sect/TOC/H1 child-not-allowed@/Sect/TOC/NonStruct/Span child-not-allowed@/Sect/TOC/Div"},
		{"two of a kind", sect(toc(p, p)), "fail child-not-allowed@/Sect/TOC/P child-not-allowed@/Sect/TOC/P[2]"},
		{"child without a standard type", sect(toc(element("Mine"), element("Loop"))), "fail child-not-allowed@/Sect/TOC/Mine child-not-allowed@/Sect/TOC/Loop"},
		{"in an inner one", sect(toc(entry, toc(entry, p))), "fail child-not-allowed@/Sect/TOC/TOC/P"},
		{"wrong place and child", sect(element("L", toc(p))), "fail parent-not-suitable@/Sect/L/TOC child-not-allowed@/Sect/L/TOC/P"},
		{"private child", sect(toc(element("Private", p), entry)), "pass"},

		{"text", sect(element("TOC /Pg 5 0 R", "0", entry)), "fail content-outside-entries@/Sect/TOC"},
		{"text in a group", sect(toc(element("NonStruct /Pg 5 0 R", "0"), entry)), "fail content-outside-entries@/Sect/TOC/NonStruct"},
		{"text and a child", sect(element("TOC /Pg 5 0 R", "0", p)), "fail content-outside-entries@/Sect/TOC child-not-allowed@/Sect/TOC/P"},
		{"annotation", sect(toc(entry, "<< /Type /OBJR /Obj 12 0 R /Pg 5 0 R >>")), "fail content-outside-entries@/Sect/TOC"},
		{"drawing", sect(element("TOC /Pg 5 0 R", entry, "3")), "undecided drawing-outside-entries@/Sect/TOC"},
		{"blank content", sect(element("TOC /Pg 5 0 R", entry, "1", element("NonStruct /Pg 5 0 R", "2"))), "pass"},
		{"blank content and text", sect(element("TOC /Pg 5 0 R", entry, "1 4")), "fail content-outside-entries@/Sect/TOC"},
		{"text on no page", sect(toc(entry, "0")), "undecided content-not-read@/Sect/TOC"},
		{"damaged reference", sect(toc(entry, "-1")), "undecided content-not-read@/Sect/TOC"},
		{"damaged reference in a group", sect(toc(entry, wrap("(x)"))), "undecided content-not-read@/Sect/TOC/NonStruct"},
		{"damaged reference and text", sect(element("TOC /Pg 5 0 R", entry, "-1 0")), "fail content-outside-entries@/Sect/TOC"},
		{"damaged reference in the wrong place", element("L", toc(entry, "-1")), "fail parent-not-suitable@/L/TOC content-not-read@/L/TOC"},
		{"text in a caption and an entry", sect(toc(element("Caption /Pg 5 0 R", "0"), element("TOCI /Pg 5 0 R", "4"))), "pass"},

		{"child of unknown type", sect(toc(entry, bad)), "undecided wrong-type@/Sect/TOC/Bad"},
		{"wrong child and one of unknown type", sect(toc(p, bad)), "fail child-not-allowed@/Sect/TOC/P wrong-type@/Sect/TOC/Bad"},
		{"lost child", sect(toc(entry, lost)), "undecided object-unreadable@/Sect/TOC"},
		{"wrong and lost child", sect(toc(p, lost)), "fail child-not-allowed@/Sect/TOC/P object-unreadable@/Sect/TOC"},
		{"below an unknown type", element("Bad", toc(p)), "undecided wrong-type@/Bad"},
		{"entry twice", sect(toc("7 0 R 7 0 R")), "pass"},
		{"paragraph twice", sect(toc("9 0 R 9 0 R")), "fail child-not-allowed@/Sect/TOC/P"},
		{"entry of another one", sect(toc("7 0 R"), toc("7 0 R")), "undecided kid-shared@/Sect/TOC[2]"},
		{"in two places", sect("11 0 R") + element("Div", "11 0 R"), "undecided kid-shared@/Sect/TOC"},
	})
}

func TestEntry(t *testing.T) {
	check(t, Entry, []sample{
		{"label, title, leader and page", sect(toc(entry)), "pass"},
		{"paragraph and a table of contents", toc(toci(p, toc(entry))), "pass"},
		{"empty", toc(toci()), "pass"},
		{"grouped", toc(wrap(toci(wrap(reference)))), "pass"},
		{"mapped", element("Contents", element("Line", reference)), "pass"},
		{"with a leader in a group", toc(toci(reference, element("NonStruct /Pg 5 0 R", "0"))), "pass"},
		{"none", toc(), "not_applicable"},
		{"in private", element("Private", toci()), "not_applicable"},

		{"outside", sect(entry), "fail not-in-toc@/Sect/TOCI"},
		{"at the top", entry, "fail not-in-toc@/TOCI"},
		{"grouped at the top", wrap(entry), "fail not-in-toc@/NonStruct/TOCI"},
		{"in an entry", toc(toci(entry)), "fail not-in-toc@/TOC/TOCI/TOCI"},
		{"in a group in a table of contents", toc(element("Div", entry)), "fail not-in-toc@/TOC/Div/TOCI"},
		{"in a list", element("L", entry), "fail not-in-toc@/L/TOCI"},
		{"in a table", element("Table", entry), "not_applicable"}, // The rule for the parent has the finding.
		{"grouped in a list item", element("LI", wrap(entry)), "not_applicable"},
		{"in no standard type", element("Mine", entry), "fail not-in-toc@/Mine/TOCI"},

		{"link", toc(toci(link)), "undecided child-not-listed@/TOC/TOCI/Link"},
		{"other children", toc(toci(element("Lbl"), element("Span"), wrap(element("Div")), element("Mine"))), "undecided child-not-listed@/TOC/TOCI/Span child-not-listed@/TOC/TOCI/NonStruct/Div child-not-listed@/TOC/TOCI/Mine"},
		{"private child", toc(toci(element("Private", link), p)), "pass"},
		{"wrong place and a link", sect(toci(link)), "fail not-in-toc@/Sect/TOCI child-not-listed@/Sect/TOCI/Link"},
		{"one wrong and one with a link", toc(toci(link)) + sect(entry), "fail child-not-listed@/TOC/TOCI/Link not-in-toc@/Sect/TOCI"},

		{"text", toc(element("TOCI /Pg 5 0 R", "0", reference)), "fail content-outside-parts@/TOC/TOCI"},
		{"annotation", toc(toci("<< /Type /OBJR /Obj 12 0 R /Pg 5 0 R >>", reference)), "fail content-outside-parts@/TOC/TOCI"},
		{"drawing", toc(element("TOCI /Pg 5 0 R", "3", reference)), "undecided drawing-outside-parts@/TOC/TOCI"},
		{"text in a private element", toc(toci(element("Private /Pg 5 0 R", "0"), reference)), "pass"},
		{"drawing and text", toc(element("TOCI /Pg 5 0 R", "3 0", reference)), "fail content-outside-parts@/TOC/TOCI"},
		{"content on no page and text", toc(toci("0 << /Type /MCR /Pg 5 0 R /MCID 0 >>", reference)), "fail content-outside-parts@/TOC/TOCI"},
		{"damaged reference and text", toc(element("TOCI /Pg 5 0 R", "-1 0", reference)), "fail content-outside-parts@/TOC/TOCI"},
		{"damaged reference and drawing", toc(element("TOCI /Pg 5 0 R", "-1 3", reference)), "undecided drawing-outside-parts@/TOC/TOCI"},
		{"lost child and text", toc(element("TOCI /Pg 5 0 R", "0 ", lost)), "fail content-outside-parts@/TOC/TOCI object-unreadable@/TOC/TOCI"},
		{"link and text", toc(element("TOCI /Pg 5 0 R", "0", link)), "fail content-outside-parts@/TOC/TOCI child-not-listed@/TOC/TOCI/Link"},
		{"text in a table", element("Table", element("TOCI /Pg 5 0 R", "0")), "fail content-outside-parts@/Table/TOCI"},
		{"blank content", toc(element("TOCI /Pg 5 0 R", "1 2", reference)), "pass"},
		{"text on no page", toc(toci("0", reference)), "undecided content-not-read@/TOC/TOCI"},
		{"damaged reference", toc(toci("-1", reference)), "undecided content-not-read@/TOC/TOCI"},
		{"wrong place and text", sect(element("TOCI /Pg 5 0 R", "0")), "fail not-in-toc@/Sect/TOCI content-outside-parts@/Sect/TOCI"},
		{"wrong place and drawing", sect(element("TOCI /Pg 5 0 R", "3")), "fail not-in-toc@/Sect/TOCI drawing-outside-parts@/Sect/TOCI"},

		{"child of unknown type", toc(toci(bad)), "undecided wrong-type@/TOC/TOCI/Bad"},
		{"lost child", toc(toci(lost)), "undecided object-unreadable@/TOC/TOCI"},
		{"lost sibling", toc(entry, lost), "undecided object-unreadable@/TOC"},
		{"outside and a lost element", sect(entry, lost), "fail not-in-toc@/Sect/TOCI object-unreadable@/Sect"},
		{"below an unknown type", element("Bad", entry), "undecided wrong-type@/Bad"},
		{"twice", toc("7 0 R 7 0 R"), "undecided child-not-listed@/TOC/TOCI/Link"},
		{"in two tables of contents", toc("14 0 R") + toc("14 0 R"), "undecided kid-shared@/TOC/TOCI"},
	})
}

func TestOneLink(t *testing.T) {
	check(t, OneLink, []sample{
		{"direct", toc(toci(link)), "pass"},
		{"in a reference", toc(entry), "pass"},
		{"deep", toc(toci(element("P", element("Span", wrap(reference))))), "pass"},
		{"mapped", toc(element("Entry", element("Jump"))), "pass"},
		{"in no standard type", toc(toci(element("Mine", link))), "pass"},
		{"outside a table of contents", sect(entry), "pass"},
		{"beside an inner entry", toc(toci(link, toc(toci(link), toci(link)))), "pass"},
		{"none", sect(toc(p)) + link, "not_applicable"},
		{"in private", element("Private", toci()), "not_applicable"},

		{"no link", toc(toci(p)), "warn no-link@/TOC/TOCI"},
		{"empty", toc(toci()), "warn no-link@/TOC/TOCI"},
		{"only in a private element", toc(toci(element("Private", link))), "warn no-link@/TOC/TOCI"},
		{"only in an inner entry", toc(toci(p, toc(toci(link)))), "warn no-link@/TOC/TOCI"},
		{"inner entry without", toc(toci(link, toc(toci(p)))), "warn no-link@/TOC/TOCI/TOC/TOCI"},
		{"only in a misplaced entry", toc(toci(toci(link))), "warn no-link@/TOC/TOCI"},
		{"only an annotation", toc(toci("<< /Type /OBJR /Obj 12 0 R /Pg 5 0 R >>")), "warn no-link@/TOC/TOCI"},
		{"two", toc(toci(link, reference)), "warn several-links@/TOC/TOCI"},
		{"one in another", toc(toci(element("Link", link))), "warn several-links@/TOC/TOCI"},
		{"different entries", toc(toci(link), toci(p), toci(link, link)), "warn no-link@/TOC/TOCI[2] several-links@/TOC/TOCI[3]"},

		{"link twice", toc(toci("8 0 R 8 0 R")), "undecided link-listed-twice@/TOC/TOCI"},
		{"paragraph with a link twice", toc(toci("10 0 R 10 0 R")), "undecided link-listed-twice@/TOC/TOCI"},
		{"paragraph without a link twice", toc(toci("9 0 R 9 0 R", link)), "pass"},
		{"link twice and another", toc(toci("8 0 R 8 0 R", link)), "warn several-links@/TOC/TOCI"},
		{"link of another entry", toc(toci("8 0 R"), toci("8 0 R")), "undecided links-unknown@/TOC/TOCI[2]"},
		{"loop", toc("14 0 R"), "undecided links-unknown@/TOC/TOCI"},
		{"child of unknown type", toc(toci(link, bad)), "undecided links-unknown@/TOC/TOCI wrong-type@/TOC/TOCI/Bad"},
		{"lost child", toc(toci(link, element("P", lost))), "undecided links-unknown@/TOC/TOCI object-unreadable@/TOC/TOCI/P"},
		{"two and a lost child", toc(toci(link, link, lost)), "warn several-links@/TOC/TOCI object-unreadable@/TOC/TOCI"},
		{"lost in an inner entry", toc(toci(link, toc(toci(link, lost)))), "undecided links-unknown@/TOC/TOCI/TOC/TOCI object-unreadable@/TOC/TOCI/TOC/TOCI"},
		{"damaged content", toc(toci(link, "-1")), "pass"},
		{"lost sibling", toc(toci(link), lost), "undecided object-unreadable@/TOC"},
	})
}

// The message names the element that the table of contents has to leave.
func TestUnsuitableParent(t *testing.T) {
	for parent, name := range map[string]string{"L": "list (L)", "Ruby": "Ruby", "Warichu": "Warichu"} {
		got := run(t, Contents, sect(element(parent, wrap(toc(entry))))).Findings[0].Message
		want := "This table of contents (TOC) is directly in a " + name + ". Move it out of the " + name + ", into a part of the document such as a section (Sect)."
		if got != want {
			t.Errorf("%s: got %q", parent, got)
		}
	}
}

// A finding about content leads to that content, not to the first in the element.
func TestPlaceOfContent(t *testing.T) {
	for _, tt := range []struct {
		rule ruleFunc
		kids string
	}{
		{Contents, sect(element("TOC /Pg 5 0 R", "1", element("TOCI /Pg 5 0 R", "0"), "4"))},
		{Entry, toc(element("TOCI /Pg 5 0 R", "1", element("P /Pg 5 0 R", "0"), "4"))},
	} {
		place := run(t, tt.rule, tt.kids).Findings[0].Location
		if place.Page != 1 || place.Text != "Eggs" || fmt.Sprint(place.MCIDs) != "[4]" {
			t.Errorf("%s: got %+v", tt.kids, place)
		}
	}
}

// The ID stays when something before the element changes, and differs for each element.
func TestIDs(t *testing.T) {
	paragraph := element("P /Pg 5 0 R", "0")
	first := run(t, Contents, sect(toc(entry, paragraph))).Findings
	moved := run(t, Contents, sect(p, toc(entry, entry, element("P /Pg 5 0 R", "4"), paragraph))).Findings
	if len(first) != 1 || len(moved) != 2 || first[0].ID != moved[1].ID || first[0].ID == moved[0].ID {
		t.Errorf("got %+v and %+v", first, moved)
	}
}

func TestCounts(t *testing.T) {
	for _, tt := range []struct {
		name string
		rule ruleFunc
		kids string
		want rule.Counts
	}{
		{"wrong children", Contents, sect(toc(p, p), toc(entry)), rule.Counts{Passed: 2, Failed: 2}},
		{"wrong text", Contents, sect(element("TOC /Pg 5 0 R", "0")), rule.Counts{Failed: 1}},
		{"entries", Entry, sect(toc(entry, toci(link)), entry), rule.Counts{Passed: 2, Failed: 1}},
		{"text in an entry", Entry, toc(element("TOCI /Pg 5 0 R", "0 4")), rule.Counts{Failed: 1}},
		{"links", OneLink, toc(toci(link), toci(), toci(link, link)), rule.Counts{Passed: 1, Warned: 2}},
	} {
		if got := run(t, tt.rule, tt.kids).Counts; got != tt.want {
			t.Errorf("%s: got %+v, want %+v", tt.name, got, tt.want)
		}
	}
}

func TestStop(t *testing.T) {
	for _, f := range []ruleFunc{Contents, Entry, OneLink} {
		ctx, cancel := context.WithCancel(t.Context())
		doc := open(t, sect(element("TOC /Pg 5 0 R", "0", element("TOCI /Pg 5 0 R", "0"))))
		if _, err := doc.Tree(ctx); err != nil {
			t.Fatal(err)
		}
		cancel()
		if _, err := f(ctx, doc); !errors.Is(err, context.Canceled) {
			t.Errorf("got %v", err)
		}
		doc = open(t, "")
		if _, err := f(ctx, doc); !errors.Is(err, context.Canceled) {
			t.Errorf("without a tree: got %v", err)
		}
	}
}

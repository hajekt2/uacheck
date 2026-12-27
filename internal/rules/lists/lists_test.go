package lists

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

// run judges the kids of the structure tree root. Object 5 is the page. On it, items 0 and
// 4 are text, 1 is a space, 2 is empty and 3 is an area. Object 7 is an LI with a
// body, 8 an LBody, 9 an Lbl, 10 a NonStruct with a body, 11 an array with a body, 12 an L
// with an item and 14 an annotation. Object 13 cannot be read.
func run(t *testing.T, rule ruleFunc, kids string) rule.Result {
	t.Helper()
	doc, err := facts.Open(t.Context(), pdftest.Tagged("/RoleMap << /Bad 7 /Bullets /L /Item /Entry /Entry /LI /Text /LBody /Loop /Pool /Pool /Loop /Quote /LI /Remark /Span >> /ClassMap << /Block << /O /Layout /Placement /Block >> >> /K ["+kids+"]",
		[]string{"/P << /MCID 0 >> BDC BT /F 9 Tf (Milk) Tj ET EMC /P << /MCID 1 >> BDC BT /F 9 Tf ( ) Tj ET EMC /P << /MCID 2 >> BDC EMC " +
			"/P << /MCID 3 >> BDC 0 0 9 9 re f EMC /P << /MCID 4 >> BDC BT /F 9 Tf (Eggs) Tj ET EMC"},
		"<< /S /LI /K << /S /LBody >> >>", "<< /S /LBody >>", "<< /S /Lbl >>", "<< /S /NonStruct /K << /S /LBody >> >>", "[<< /S /LBody >>]", "<< /S /L /K << /S /LI /K << /S /LBody >> >> >>", "13 0 R", "<< /Type /Annot /Subtype /Link /Rect [0 0 9 9] >>"))
	if err != nil {
		t.Fatal(err)
	}
	result, err := rule(t.Context(), doc)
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

func list(kids ...string) string { return element("L", kids...) }
func item(kids ...string) string { return element("LI", kids...) }
func sect(kids ...string) string { return element("Sect", kids...) }

var (
	lbl  = element("Lbl")
	body = element("LBody")
	li   = item(lbl, body)
	p    = element("P")
	bad  = element("Bad")
	lost = "13 0 R "
)

func TestList(t *testing.T) {
	check(t, List, []sample{
		{"items", sect(list(li, li)), "pass"},
		{"caption and items", sect(list(element("Caption"), li)), "pass"},
		{"in a list", sect(list(li, list(li), li)), "pass"},
		{"in a body", sect(list(item(lbl, element("LBody", p, list(li))))), "pass"},
		{"in a cell", sect(element("TD", list(li))), "pass"},
		{"in no standard type", element("Mine", list(li)), "pass"},
		{"grouped", sect(list(element("NonStruct", li, element("NonStruct", li)))), "pass"},
		{"mapped", sect(element("Bullets", element("Item", element("Text")))), "pass"},
		{"top", list(li), "warn element-at-top-level@/L"},
		{"grouped at the top", element("NonStruct", list(li)), "warn element-at-top-level@/NonStruct/L"},
		{"in a table", element("Table", list(li)), "fail parent-not-suitable@/Table/L"},
		{"in a row", element("TR", element("NonStruct", list(li))), "fail parent-not-suitable@/TR/NonStruct/L"},
		{"in a table of contents", element("TOC", list(li)), "fail parent-not-suitable@/TOC/L"},
		{"in ruby", element("Ruby", list(li)), "fail parent-not-suitable@/Ruby/L"},
		{"in warichu", element("Warichu", list(li)), "fail parent-not-suitable@/Warichu/L"},
		{"none", p + element("Mine"), "not_applicable"},
		{"in private", element("Private", element("P", list(p))), "not_applicable"},

		{"in a paragraph", element("P", list(li)), "warn list-in-line@/P/L"},
		{"in a paragraph that is a block", element("P /A << /O /Layout /Placement /Block >>", list(li)), "warn list-in-line@/P/L"},
		{"in a heading", element("H7", list(li)), "warn list-in-line@/H7/L"},
		{"in a note", element("Note", list(li)), "warn list-in-line@/Note/L"},
		{"in an inline note", element("Note /A << /O /Layout /Placement /Inline >>", list(li)), "warn list-in-line@/Note/L"},
		{"in a note that is a block", element("Note /A << /O /Layout /Placement /Block >>", list(li)), "pass"},
		{"in a note before the text", element("Note /A << /O /Layout /Placement /Before >>", list(li)), "pass"},
		{"in a remark at the start", element("Remark /A << /O /Layout /Placement /Start >>", list(li)), "pass"},
		{"in a remark at the end", element("Remark /A << /O /Layout /Placement /End >>", list(li)), "pass"},
		{"in a paragraph at the end", element("P /A << /O /Layout /Placement /End >>", list(li)), "warn list-in-line@/P/L"},
		{"in a note that is a block by its class", element("Note /C /Block", list(li)), "pass"},
		{"in a note with an unread layout", element("Note /A 13 0 R", list(li)), "undecided placement-unknown@/Note/L"},
		{"in a note with another layout", element("Note /A << /O /Layout /Placement /Mine >>", list(li)), "undecided placement-unknown@/Note/L"},
		{"in a note with a layout of the wrong type", element("Note /A << /O /Layout /Placement 1 >>", list(li)), "undecided placement-unknown@/Note/L"},

		{"other children", sect(list(li, p, element("NonStruct", element("Figure")), element("Div", li))), "undecided child-may-be-item@/Sect/L/P child-may-be-item@/Sect/L/NonStruct/Figure child-may-be-item@/Sect/L/Div"},
		{"child without a standard type", sect(list(li, element("Mine"))), "undecided child-may-be-item@/Sect/L/Mine"},
		{"child with a loop in the role map", sect(list(li, element("Loop"))), "undecided child-may-be-item@/Sect/L/Loop"},
		{"standard type mapped to an item", sect(list(element("Quote", body))), "pass"},
		{"children with rules of their own", sect(list(lbl, body)), "pass"},
		{"private child", sect(list(element("Private", p), li)), "pass"},
		{"no items", sect(list()), "pass"},

		{"text", sect(element("L /Pg 5 0 R", "0", li)), "undecided content-may-be-item@/Sect/L"},
		{"only text", sect(element("L /Pg 5 0 R", "0 4")), "undecided content-may-be-item@/Sect/L"},
		{"text in a group", sect(list(element("NonStruct /Pg 5 0 R", "0"), li)), "undecided content-may-be-item@/Sect/L/NonStruct"},
		{"text in two groups and in the list", sect(element("L /Pg 5 0 R", "0", element("NonStruct", element("NonStruct /Pg 5 0 R", "4", li)))), "undecided content-may-be-item@/Sect/L/NonStruct/NonStruct content-may-be-item@/Sect/L"},
		{"drawing", sect(element("L /Pg 5 0 R", li, "3")), "undecided content-may-be-item@/Sect/L"},
		{"annotation", sect(list(li, "<< /Type /OBJR /Obj 14 0 R /Pg 5 0 R >>")), "undecided content-may-be-item@/Sect/L"},
		{"blank content", sect(element("L /Pg 5 0 R", li, "1", element("NonStruct /Pg 5 0 R", "2"))), "pass"},
		{"blank content and text", sect(element("L /Pg 5 0 R", li, "1 0 2")), "undecided content-may-be-item@/Sect/L"},
		{"text on no page", sect(list(li, "0")), "undecided content-not-read@/Sect/L"},
		{"unread content in a group", sect(list(li, element("NonStruct", "0"))), "undecided content-not-read@/Sect/L/NonStruct"},
		{"unread content and text", sect(element("L /Pg 5 0 R", li, "0 << /Type /OBJR /Obj 13 0 R >>")), "undecided content-may-be-item@/Sect/L"},
		{"negative number", sect(element("L /Pg 5 0 R", li, "1 -1")), "undecided content-not-read@/Sect/L"},
		{"string", sect(list(li, "(x)")), "undecided content-not-read@/Sect/L"},
		{"reference without a number", sect(list(li, "<< /Type /MCR /Pg 5 0 R >>")), "undecided content-not-read@/Sect/L"},
		{"reference to no stream", sect(list(li, "<< /Type /MCR /Pg 5 0 R /MCID 0 /Stm 5 0 R >>")), "undecided content-not-read@/Sect/L"},
		{"damaged reference in a group", sect(list(li, element("NonStruct", element("NonStruct", "-1")))), "undecided content-not-read@/Sect/L/NonStruct/NonStruct"},
		{"damaged reference and text", sect(element("L /Pg 5 0 R", li, "-1 0")), "undecided content-may-be-item@/Sect/L"},
		{"damaged reference in the wrong place", element("Table", list(li, "-1")), "fail content-not-read@/Table/L parent-not-suitable@/Table/L"},
		{"damaged references in the items", sect(list(item("-1"), item(element("LBody", "(x)")))), "pass"},
		{"damaged reference in a private element", sect(list(li, element("Private", "-1"))), "pass"},
		{"damaged page of the list", sect(element("L /Pg 7", li)), "pass"},
		{"text only in the items", sect(list(element("LI /Pg 5 0 R", "0"), item(element("LBody /Pg 5 0 R", "4")))), "pass"},
		{"text in a private element", sect(list(li, element("Private /Pg 5 0 R", "0"))), "pass"},
		{"text in a caption", sect(list(element("Caption /Pg 5 0 R", "0"), li)), "pass"},
		{"text in another element", sect(list(li, element("P /Pg 5 0 R", "0"))), "undecided child-may-be-item@/Sect/L/P"},
		{"text in the wrong place", element("Table", element("L /Pg 5 0 R", li, "0")), "fail content-may-be-item@/Table/L parent-not-suitable@/Table/L"},
		{"text in a line", element("P", element("L /Pg 5 0 R", li, "0")), "warn content-may-be-item@/P/L list-in-line@/P/L"},
		{"text and a wrong list elsewhere", sect(element("L /Pg 5 0 R", li, "0")) + element("TR", list(li)), "fail content-may-be-item@/Sect/L parent-not-suitable@/TR/L"},

		{"child of unknown type", sect(list(li, bad)), "undecided wrong-type@/Sect/L/Bad"},
		{"lost child", sect(list(li, lost)), "undecided object-unreadable@/Sect/L"},
		{"another and a lost child", sect(list(p, lost)), "undecided child-may-be-item@/Sect/L/P object-unreadable@/Sect/L"},
		{"wrong place and another child", element("Table", list(p)), "fail parent-not-suitable@/Table/L child-may-be-item@/Table/L/P"},
		{"wrong place and a lost child", element("Table", list(li, lost)), "fail parent-not-suitable@/Table/L object-unreadable@/Table/L"},
		{"below an unknown type", element("Bad", list(p)), "undecided wrong-type@/Bad"},
		{"item twice", sect(list("7 0 R 7 0 R")), "pass"},
		{"item of another list", sect(list("7 0 R"), list(li, "7 0 R")), "undecided kid-shared@/Sect/L[2]"},
		{"in two places", sect("12 0 R") + element("Div", "12 0 R"), "undecided kid-shared@/Sect/L"},
	})
}

func TestItem(t *testing.T) {
	check(t, Item, []sample{
		{"label and body", sect(list(li)), "pass"},
		{"only a body", list(item(body)), "pass"},
		{"only a label", list(item(lbl)), "pass"},
		{"several of both", list(item(lbl, lbl, body, body)), "pass"},
		{"empty", list(item()), "pass"},
		{"only text", list(element("LI /Pg 5 0 R", "0")), "pass"},
		{"in an inner list", list(li, list(li)), "pass"},
		{"grouped", list(element("NonStruct", item(element("NonStruct", lbl, body)))), "pass"},
		{"mapped", element("Bullets", element("Item", element("Text"))), "pass"},
		{"outside", sect(li), "fail not-in-list@/Sect/LI"},
		{"at the top", li, "fail not-in-list@/LI"},
		{"grouped at the top", element("NonStruct", li), "fail not-in-list@/NonStruct/LI"},
		{"in a group in a list", list(element("Div", li)), "fail not-in-list@/L/Div/LI"},
		{"in an item", list(item(li)), "fail not-in-list@/L/LI/LI"},
		{"in no standard type", element("Mine", li), "fail not-in-list@/Mine/LI"},
		{"none", list(), "not_applicable"},
		{"in private", element("Private", li), "not_applicable"},

		{"wrong children", list(item(lbl, p, element("NonStruct", p)), item(element("Div", body))), "fail child-not-allowed@/L/LI/P child-not-allowed@/L/LI/NonStruct/P child-not-allowed@/L/LI[2]/Div"},
		{"list beside the body", list(item(lbl, body, list(li))), "fail child-not-allowed@/L/LI/L"},
		{"child without a standard type", list(item(element("Mine"))), "fail child-not-allowed@/L/LI/Mine"},
		{"private child", list(item(element("Private", p), body)), "pass"},
		{"parts of ruby and warichu", list(item(element("RB"), element("NonStruct", element("RT"), element("WP")), body)), "pass"},
		{"part of ruby and another child", list(item(element("RP"), p)), "fail child-not-allowed@/L/LI/P"},
		{"ruby and warichu", list(item(element("Ruby"), element("NonStruct", element("Warichu")))), "fail child-not-allowed@/L/LI/Ruby child-not-allowed@/L/LI/NonStruct/Warichu"},
		{"wrong place and child", sect(item(p)), "fail not-in-list@/Sect/LI child-not-allowed@/Sect/LI/P"},

		{"child of unknown type", list(item(lbl, bad)), "undecided wrong-type@/L/LI/Bad"},
		{"lost child", list(item(body, lost)), "undecided object-unreadable@/L/LI"},
		{"wrong and lost children", list(li, item(p, lost)), "fail child-not-allowed@/L/LI[2]/P object-unreadable@/L/LI[2]"},
		{"lost sibling", list(li, lost), "undecided object-unreadable@/L"},
		{"outside and a lost element", sect(li, lost), "fail not-in-list@/Sect/LI object-unreadable@/Sect"},
		{"below an unknown type", element("Bad", li), "undecided wrong-type@/Bad"},
		{"twice in a list", list("7 0 R 7 0 R"), "pass"},
		{"in two lists", list("7 0 R") + list("7 0 R"), "undecided kid-shared@/L/LI"},
		{"body of another item", list(item("8 0 R"), item(lbl, "8 0 R")), "undecided kid-shared@/L/LI[2]"},
	})
}

func TestBody(t *testing.T) {
	check(t, Body, []sample{
		{"in an item", list(item(body, element("NonStruct", body)), element("Item", element("Text"))), "pass"},
		{"in a list", list(li, body), "fail not-in-list-item@/L/LBody"},
		{"in a section", sect(body), "fail not-in-list-item@/Sect/LBody"},
		{"in a body", list(item(element("LBody", body))), "fail not-in-list-item@/L/LI/LBody/LBody"},
		{"in a group in an item", list(item(element("Div", body))), "fail not-in-list-item@/L/LI/Div/LBody"},
		{"at the top", body, "fail not-in-list-item@/LBody"},
		{"in private", element("Private", body), "not_applicable"},
		{"none", list(item(lbl)), "not_applicable"},
		{"with a child of unknown type", list(item(element("LBody", bad))), "undecided wrong-type@/L/LI/LBody/Bad"},
		{"below an unknown type", list(element("Bad", body)), "undecided wrong-type@/L/Bad"},
		{"in a list and a lost element", list(body, lost), "fail not-in-list-item@/L/LBody object-unreadable@/L"},
		{"twice in an item", list(item("8 0 R 8 0 R")), "pass"},
		{"in two items", list(item("8 0 R"), item("8 0 R")), "undecided kid-shared@/L/LI/LBody"},
	})
}

func TestLabel(t *testing.T) {
	for _, parent := range []string{"LI", "TOCI", "Note", "BibEntry", "Caption", "P", "Figure", "Sect", "LBody", "Mine"} {
		check(t, Label, []sample{{parent, element(parent, lbl, element("NonStruct", lbl)), "pass"}})
	}
	for _, parent := range []string{"L", "Table", "TR", "THead", "TBody", "TFoot", "TOC", "Ruby", "Warichu", "Bullets"} {
		check(t, Label, []sample{{parent, element(parent, lbl), "fail parent-not-suitable@/" + parent + "/Lbl"}})
	}
	check(t, Label, []sample{
		{"grouped in a list", list(element("NonStruct", lbl)), "fail parent-not-suitable@/L/NonStruct/Lbl"},
		{"at the top", lbl, "warn element-at-top-level@/Lbl"},
		{"in private", element("Private", lbl), "not_applicable"},
		{"none", list(item(body)), "not_applicable"},
		{"below an unknown type", list(element("Bad", lbl)), "undecided wrong-type@/L/Bad"},
		{"in a list and a lost element", list(lbl, lost), "fail parent-not-suitable@/L/Lbl object-unreadable@/L"},
		{"in two items", list(item("9 0 R"), item("9 0 R")), "undecided kid-shared@/L/LI/Lbl"},
	})
}

func TestOneBody(t *testing.T) {
	check(t, OneBody, []sample{
		{"one", list(li, item(body), item(element("NonStruct", body)), element("Item", element("Text"))), "pass"},
		{"with a list in it", list(item(lbl, element("LBody", list(li)))), "pass"},
		{"with a list beside it", list(item(body, list(li))), "pass"},
		{"none", list(li, item(lbl)), "fail no-body@/L/LI[2]"},
		{"none but a paragraph", list(item(p)), "fail no-body@/L/LI"},
		{"only in a private element", list(item(element("Private", body))), "fail no-body@/L/LI"},
		{"only in a group", list(item(element("Div", body))), "fail no-body@/L/LI"},
		{"two", list(item(body, body)), "fail several-bodies@/L/LI"},
		{"one of two grouped", list(item(body, element("NonStruct", body))), "fail several-bodies@/L/LI"},
		{"outside a list", sect(li), "pass"},
		{"no items", list(), "not_applicable"},
		{"in private", element("Private", item()), "not_applicable"},

		{"none that is known", list(item(lbl, lost)), "undecided object-unreadable@/L/LI"},
		{"one and a lost child", list(item(body, lost)), "undecided object-unreadable@/L/LI"},
		{"one and a lost child in a group", list(item(body, element("NonStruct", lost))), "undecided object-unreadable@/L/LI/NonStruct"},
		{"two and a lost child", list(item(body, body, lost)), "fail several-bodies@/L/LI object-unreadable@/L/LI"},
		{"none and a type that is not known", list(item(bad)), "undecided wrong-type@/L/LI/Bad"},
		{"one and a type that is not known", list(item(body, bad)), "undecided wrong-type@/L/LI/Bad"},
		{"none, and a lost item", list(item(lbl), lost), "fail no-body@/L/LI object-unreadable@/L"},
		{"the same twice", list(item("8 0 R 8 0 R")), "undecided body-listed-twice@/L/LI"},
		{"the same group twice", list(item("10 0 R 10 0 R")), "undecided body-listed-twice@/L/LI"},
		{"the same label twice", list(item("9 0 R 9 0 R", body)), "pass"},
		{"the same twice and another", list(item("8 0 R 8 0 R", body)), "fail several-bodies@/L/LI"},
		{"that of another item", list(item("8 0 R"), item("8 0 R")), "undecided kid-shared@/L/LI[2]"},
		{"in a shared array", list("<< /S /LI /K 11 0 R >> << /S /LI /K 11 0 R >>"), "undecided kid-shared@/L/LI[2]"},
	})
}

// An element in a wrong place counts as failed once, and its parent is judged apart.
func TestCounts(t *testing.T) {
	for _, tt := range []struct {
		name string
		rule ruleFunc
		kids string
		want rule.Counts
	}{
		{"list with another child", List, sect(list(li, p)), rule.Counts{Passed: 1}},
		{"list with text", List, sect(element("L /Pg 5 0 R", li, "0"), list(li)), rule.Counts{Passed: 1}},
		{"list with text in a group", List, sect(list(li, element("NonStruct /Pg 5 0 R", "0"))), rule.Counts{}},
		{"list in a paragraph", List, element("P", list(li)), rule.Counts{Warned: 1}},
		{"wrong item with a wrong child", Item, sect(item(p)), rule.Counts{Failed: 2}},
		{"two paragraphs for bodies", Item, list(item(lbl, p), item(lbl, p), li), rule.Counts{Passed: 3, Failed: 2}},
		{"items that are not known", OneBody, list(li, item(lost), item(bad)), rule.Counts{Passed: 1}},
	} {
		if got := run(t, tt.rule, tt.kids).Counts; got != tt.want {
			t.Errorf("%s: got %+v, want %+v", tt.name, got, tt.want)
		}
	}
}

// A finding names the page, object and path of the element.
func TestLocation(t *testing.T) {
	result := run(t, OneBody, list("7 0 R", "<< /S /LI /Pg 5 0 R /K 0 >>"))
	if len(result.Findings) != 1 {
		t.Fatalf("got %+v", result.Findings)
	}
	if l := result.Findings[0].Location; l.Page != 1 || l.StructPath != "/L[1]/LI[2]" || l.Text != "Milk" {
		t.Errorf("got %+v", l)
	}
}

// A finding about content of the list itself leads to that content, not to blank content
// before it or to the text of an item. Object 5 is the first page and 7 the second.
func TestContentLocation(t *testing.T) {
	const items = "<< /S /LI /Pg 5 0 R /K 0 >> "
	pages := []string{
		"/P << /MCID 0 >> BDC BT /F 9 Tf (Milk) Tj ET EMC /P << /MCID 1 >> BDC BT /F 9 Tf ( ) Tj ET EMC",
		"/P << /MCID 3 >> BDC BT /F 9 Tf (Peaches) Tj ET EMC /P << /MCID 4 >> BDC BT /G 9 Tf (Plums) Tj ET EMC /P << /MCID 5 >> BDC 0 0 9 9 re f EMC",
	}
	item := func(mcid string) string { return "<< /Type /MCR /Pg 7 0 R /MCID " + mcid + " >> " }
	for _, tt := range []struct{ name, kids, want string }{
		{"text", element("L /Pg 5 0 R", items, "1 ", item("3")), "content-may-be-item /L[1] page 2 [3] Peaches"},
		{"text in a group", list(items, element("NonStruct /Pg 5 0 R", "1 ", item("3"))), "content-may-be-item /L[1]/NonStruct[1] page 2 [3] Peaches"},
		{"drawing", element("L /Pg 5 0 R", items, "1 ", item("5")), "content-may-be-item /L[1] page 2 [5] "},
		{"unread", element("L /Pg 5 0 R", items, "1 ", item("4")), "content-not-read /L[1] page 2 [4] "},
		{"unread in a group", list(items, element("NonStruct /Pg 5 0 R", "1 ", item("4"))), "content-not-read /L[1]/NonStruct[1] page 2 [4] "},
		{"damaged", element("L /Pg 5 0 R", items, "1 -1"), "content-not-read /L[1] page 0 [] "},
		{"damaged in a group", list(items, element("NonStruct /Pg 5 0 R", "1 (x)")), "content-not-read /L[1]/NonStruct[1] page 0 [] "},
		{"damaged and text", element("L /Pg 5 0 R", items, "1 -1 ", item("3")), "content-may-be-item /L[1] page 2 [3] Peaches"},
		{"on no page", list(items, "<< /Type /MCR /Pg 5 0 R /MCID 1 >> 3"), "content-not-read /L[1] page 0 [] "},
	} {
		doc, err := facts.Open(t.Context(), pdftest.Tagged("/K ["+tt.kids+"]", pages))
		if err != nil {
			t.Fatal(err)
		}
		result, err := List(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, f := range result.Findings {
			if f.Code == "element-at-top-level" {
				continue
			}
			l, _, err := f.Target.Locate(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, fmt.Sprintf("%s %s page %d %v %s", f.Code, l.StructPath, l.Page, l.MCIDs, l.Text))
		}
		if len(got) != 1 || got[0] != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestCanceled(t *testing.T) {
	doc, err := facts.Open(t.Context(), pdftest.Tagged("/K "+list(li), []string{""}))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, rule := range []ruleFunc{List, Item, Body, Label, OneBody} {
		if _, err := rule(ctx, doc); err == nil {
			t.Error("no error")
		}
	}
	// The tree is read, but the content is not yet.
	for _, kids := range []string{element("L /Pg 5 0 R", li, "0"), list(element("NonStruct /Pg 5 0 R", "0"))} {
		doc, err := facts.Open(t.Context(), pdftest.Tagged("/K "+kids, []string{"/P << /MCID 0 >> BDC EMC"}))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := doc.Tree(t.Context()); err != nil {
			t.Fatal(err)
		}
		if result, err := List(ctx, doc); !errors.Is(err, context.Canceled) {
			t.Errorf("got %+v, %v", result, err)
		}
	}
}

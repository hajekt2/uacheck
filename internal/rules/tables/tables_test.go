package tables

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

type sample struct{ name, kids, want string }

// run judges the kids of the structure tree root. Object 5 is the page, 7 a row
// with a cell, 8 a cell, 9 a cell that lists a paragraph twice, 10 a long string
// 11 an attribute object that names it, and 12 the paragraph. Object 13 cannot be read,
// 14 is an attribute object that names a and b, 15 a TBody, 16 a group with a cell,
// and 17 a TH.
func run(t *testing.T, rule ruleFunc, kids string) rule.Result {
	t.Helper()
	var page strings.Builder
	page.WriteString("/P << /MCID 1 >> BDC 0 0 9 9 re f EMC /P << /MCID 2 >> BDC BT /F 9 Tf ( ) Tj () Tj ET EMC /P << /MCID 3 >> BDC EMC ")
	for _, mcid := range []string{"0", "11", "12", "13", "14", "15"} {
		page.WriteString("/P << /MCID " + mcid + " >> BDC BT /F 9 Tf (Sales) Tj ET EMC ")
		if mcid != "0" {
			kids = strings.Replace(kids, "#", mcid, 1)
		}
	}
	if strings.Contains(kids, "#") {
		t.Fatal("too many texts")
	}
	doc, err := facts.Open(t.Context(), pdftest.Tagged("/RoleMap << /Bad 7 /Row /TR >> /ClassMap << /Head << /O /Table /Scope /Column /ColSpan 2 >> >> /K ["+kids+"]",
		[]string{page.String()},
		"<< /S /TR /K << /S /TD >> >>", "<< /S /TD >>", "<< /S /TD /K [12 0 R 12 0 R] >>", "("+strings.Repeat("a", maxID+1)+")",
		"<< /O /Table /Headers [10 0 R] >>", "<< /S /P >>", "13 0 R", "<< /O /Table /Headers [(a) (b)] >>", "<< /S /TBody >>", "<< /S /NonStruct /K << /S /TD >> >>", "<< /S /TH >>"))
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
			got += " " + f.Code + "@" + strings.NewReplacer("/Table[1]", "", "[1]", "").Replace(f.Location.StructPath)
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

func table(kids ...string) string { return element("Table", kids...) }

// attr is a table attribute for the entries of an element.
func attr(entries string) string { return " /A << /O /Table " + entries + " >>" }

// text is an entry for content of its own. Run writes another number for each.
const text = "/Pg 5 0 R /K #"

var (
	td   = element("TD")
	th   = element("TH")
	row  = element("TR", td)
	head = element("THead", row)
	body = element("TBody", row)
	foot = element("TFoot", row)
	capt = element("Caption")
	p    = element("P")
	lost = "13 0 R "
)

func TestTable(t *testing.T) {
	check(t, Table, []sample{
		{"parts", element("Sect", table(capt, head, body, foot)), "pass"},
		{"in a cell", element("Div", element("TR", element("TD", table(row)))), "pass"},
		{"top", table(row), "warn element-at-top-level@"},
		{"grouped at the top", element("NonStruct", table(row)), "warn element-at-top-level@/NonStruct"},
		{"in a table", element("Div", element("Table", table(row))), "fail parent-not-suitable@/Div"},
		{"in a list", element("L", table(row)), "fail parent-not-suitable@/L"},
		{"in a paragraph", element("P", table(row)), "warn table-in-line@/P"},
		{"in a heading", element("H7", table(row)), "warn table-in-line@/H7"},
		{"wrong children", element("Div", table(row, p, element("NonStruct", p), element("Div", row))), "fail child-not-allowed@/Div/P child-not-allowed@/Div/NonStruct/P child-not-allowed@/Div/Div"},
		{"child without a standard type", element("Div", table(element("Mine"))), "fail child-not-allowed@/Div/Mine"},
		{"children with rules of their own", element("Div", table(td, th, row)), "pass"},
		{"private child", element("Div", table(element("Private", p), row)), "pass"},
		{"child of unknown type", element("Div", table(element("Bad"), row)), "undecided wrong-type@/Div/Bad"},
		{"text", element("Div", element("Table /Pg 5 0 R", row, "1 0")), "fail content-outside-cells@/Div"},
		{"text in a group", element("Div", table(row, element("NonStruct /Pg 5 0 R", "0"))), "fail content-outside-cells@/Div"},
		{"lines of a border", element("Div", element("Table /Pg 5 0 R", row, "1")), "undecided drawing-outside-cells@/Div"},
		{"text that is not found", element("Div", element("Table", row, "0")), "undecided content-not-read@/Div"},
		{"blank content", element("Div", element("Table /Pg 5 0 R", row, "2 3")), "pass"},
		{"lines and unread content", element("Div", element("Table /Pg 5 0 R", row, "1", element("NonStruct", "0"))), "undecided content-not-read@/Div"},
		{"lost child", element("Div", table(row, lost)), "undecided object-unreadable@/Div"},
		{"none", p, "not_applicable"},

		{"empty", element("Div", table()), "fail no-rows@/Div"},
		{"only captions", element("Div", table(capt, element("NonStruct", capt), element("Private", row))), "fail no-rows@/Div"},
		{"only lines of a border", element("Div", element("Table /Pg 5 0 R", "1")), "fail no-rows@/Div"},
		{"only a body", element("Div", table(element("TBody"))), "pass"},
		{"only a head", element("Div", table(head)), "pass"}, // The head has the finding.
		{"only cells", element("Div", table(td)), "pass"},    // The cells have the findings.
		{"only a figure", element("Div", table(element("Figure"))), "fail child-not-allowed@/Div/Figure"},
		// The rules for ruby and warichu report these themselves.
		{"ruby and warichu", element("Div", table(row, element("Ruby"), element("NonStruct", element("WP")))), "pass"},
		{"only ruby", element("Div", table(element("Ruby"))), "fail no-rows@/Div"},
		{"row twice", element("Div", table("7 0 R 7 0 R")), "pass"},
		{"only text", element("Div", element("Table /Pg 5 0 R", "0")), "fail content-outside-cells@/Div"},
		{"no rows that are known", element("Div", table(capt, lost)), "undecided object-unreadable@/Div"},

		{"negative number", element("Div", table(row, "-1")), "undecided content-not-read@/Div"},
		{"string as a kid", element("Div", table(row, "(x)")), "undecided content-not-read@/Div"},
		{"reference without a number", element("Div", table(row, "<< /Type /MCR /Pg 5 0 R >>")), "undecided content-not-read@/Div"},
		{"reference to no stream", element("Div", table(row, "<< /Type /MCR /Pg 5 0 R /MCID 0 /Stm 5 0 R >>")), "undecided content-not-read@/Div"},
		{"damaged reference in a group", element("Div", table(row, element("NonStruct", element("NonStruct", "-1")))), "undecided content-not-read@/Div/NonStruct/NonStruct"},
		{"damaged reference and blank content", element("Div", element("Table /Pg 5 0 R", row, "2 -1 3")), "undecided content-not-read@/Div"},
		{"damaged reference and lines", element("Div", element("Table /Pg 5 0 R", row, "1 -1")), "undecided drawing-outside-cells@/Div"},
		{"damaged reference and text", element("Div", element("Table /Pg 5 0 R", row, "-1 0")), "fail content-outside-cells@/Div"},
		{"damaged reference and no rows", element("Div", table("-1")), "fail no-rows@/Div"},
		{"damaged reference in the wrong place", element("L", table(row, "-1")), "fail parent-not-suitable@/L content-not-read@/L"},
		{"damaged reference in one of two tables", element("Div", table(row, "-1"), table(row)), "undecided content-not-read@/Div"},
		{"damaged references elsewhere", element("Div", table(element("TR", element("TD", "-1"), "-1"), element("Caption", "(x)"), element("Private", "-1")), element("P", "-1")), "pass"},
		{"strings that are entries", element("Div", element("Table /ID (a) /ActualText (x) /Alt (x)", row)), "pass"},
	})
	// An element that has a finding itself does not count as passed too.
	for _, tt := range []struct {
		name, kids string
		want       rule.Counts
	}{
		{"text", element("Div", element("Table /Pg 5 0 R", row, "0")), rule.Counts{Failed: 1}},
		{"lines", element("Div", element("Table /Pg 5 0 R", row, "1")), rule.Counts{}},
		{"wrong child", element("Div", table(row, p)), rule.Counts{Passed: 1, Failed: 1}},
		{"damaged reference", element("Div", table(row, "-1")), rule.Counts{}},
		{"damaged sibling", element("Div", table(row, "-1"), table(row)), rule.Counts{Passed: 1}},
	} {
		if got := run(t, Table, tt.kids).Counts; got != tt.want {
			t.Errorf("%s: got %+v, want %+v", tt.name, got, tt.want)
		}
	}
	for _, kids := range []string{table(element("TR /Pg 5 0 R", td, "0")), element("Div", element("TR /Pg 5 0 R", td, "0"))} {
		if got := run(t, Row, kids).Counts; got != (rule.Counts{Failed: 1}) {
			t.Errorf("row with text: got %+v", got)
		}
	}
}

// A damaged reference must not take the page or text of the content beside it.
func TestContentLocation(t *testing.T) {
	pages := []string{
		"/P << /MCID 0 >> BDC BT /F 9 Tf (Milk) Tj ET EMC /P << /MCID 1 >> BDC BT /F 9 Tf ( ) Tj ET EMC",
		"/P << /MCID 3 >> BDC BT /F 9 Tf (Peaches) Tj ET EMC /P << /MCID 4 >> BDC BT /G 9 Tf (Plums) Tj ET EMC /P << /MCID 5 >> BDC 0 0 9 9 re f EMC",
	}
	item := func(mcid string) string { return "<< /Type /MCR /Pg 7 0 R /MCID " + mcid + " >> " }
	row := element("TR", "<< /S /TD /Pg 5 0 R /K 0 >> ")
	table := func(kids ...string) string { return element("Table /Pg 5 0 R", kids...) }
	group := func(kids ...string) string { return element("NonStruct /Pg 5 0 R", kids...) }
	for _, tt := range []struct {
		name string
		rule ruleFunc
		kids string
		want []string
	}{
		{"damaged", Table, table(row, "1 -1"), []string{"content-not-read /Table[1] page 0 [] "}},
		{"damaged in a group", Table, table(row, group("1 (x)")), []string{"content-not-read /Table[1]/NonStruct[1] page 0 [] "}},
		{"damaged in the second group", Table, table(row, group("1"), group("(x)")), []string{"content-not-read /Table[1]/NonStruct[2] page 0 [] "}},
		{"damaged row", Row, table(element("TR /Pg 5 0 R", "<< /S /TD /K 0 >> ", "1 -1")), []string{"content-not-read /Table[1]/TR[1] page 0 [] "}},
		{"damaged head", TableHead, table(element("THead /Pg 5 0 R", row, "1 -1"), element("TBody", row)), []string{"content-not-read /Table[1]/THead[1] page 0 [] "}},
		{"damaged in the wrong place", Table, element("L", table(row, "1 -1")), []string{"parent-not-suitable /L[1]/Table[1] page 1 [1] Milk", "content-not-read /L[1]/Table[1] page 0 [] "}},
		{"damaged and text", Table, table(row, "1 -1 ", item("3")), []string{"content-outside-cells /Table[1] page 1 [1] Milk Peaches"}},
		{"damaged and drawing", Table, table(row, "1 -1 ", item("5")), []string{"drawing-outside-cells /Table[1] page 1 [1] Milk"}},
		{"damaged and unread", Table, table(row, "1 -1 ", item("4")), []string{"content-not-read /Table[1] page 1 [1] Milk"}},
		{"damaged and no rows", Table, table("1 -1"), []string{"no-rows /Table[1] page 1 [1] "}},
	} {
		doc, err := facts.Open(t.Context(), pdftest.Tagged("/K ["+tt.kids+"]", pages))
		if err != nil {
			t.Fatal(err)
		}
		result, err := tt.rule(t.Context(), doc)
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
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestRowGroups(t *testing.T) {
	const unknown = "undecided children-unknown@"
	check(t, TableHead, []sample{
		{"first", table(head, body), "pass"},
		{"after a caption", table(capt, head, body, foot), "pass"},
		{"grouped", table(element("NonStruct", head), element("NonStruct", body)), "pass"},
		{"second", table(head, head, body), "fail second-of-its-kind@/THead[2]"},
		{"after the body", table(body, head), "fail head-not-first@/THead"},
		{"after a row", table(row, head, body), "fail head-not-first@/THead"},
		{"after the foot", table(foot, head, body), "pass"}, // The foot has the finding.
		{"no body", table(head, capt), "fail no-table-body@/THead"},
		{"no body but rows", table(head, row, row), "pass"}, // The rows have the findings.
		{"no body but a foot", table(head, foot), "fail no-table-body@/THead"},
		{"outside", element("Div", head), "fail not-in-table@/Div/THead"},
		{"at the top", head, "fail not-in-table@/THead"},
		{"wrong child", table(element("THead", row, p), body), "fail child-not-allowed@/THead/P"},
		{"content", table(element("THead /Pg 5 0 R", "0"), body), "fail content-outside-cells@/THead"},
		{"lost sibling", table(head, body, lost), unknown + " object-unreadable@"},
		{"sibling of unknown type", table(element("Bad"), head, body), unknown + " wrong-type@/Bad"},
		{"wrong in spite of a lost sibling", table(body, lost, head), "fail children-unknown@ head-not-first@/THead object-unreadable@"},
		{"row twice", table(element("THead", "7 0 R 7 0 R"), body), "pass"},
		{"order with a row group twice", table(head, "15 0 R 15 0 R"), unknown},
		{"damaged reference", table(element("THead", row, "-1"), body), "undecided content-not-read@/THead"},
		{"damaged reference in a group", table(element("THead", row, element("NonStruct", "(x)")), body), "undecided content-not-read@/THead/NonStruct"},
		{"damaged reference beside the head", table(head, element("TBody", row, "-1"), "-1"), "pass"},
		{"no table", p, "not_applicable"},
	})
	check(t, TableFoot, []sample{
		{"last", table(head, body, foot), "pass"},
		{"before a caption", table(body, foot, capt), "pass"},
		{"second", table(body, foot, foot), "fail second-of-its-kind@/TFoot[2]"},
		{"before the body", table(foot, body), "fail foot-not-last@/TFoot"},
		{"before a row", table(body, foot, row), "fail foot-not-last@/TFoot"},
		{"no body", table(foot), "fail no-table-body@/TFoot"},
		{"no body but a head", table(foot, head), "pass"}, // The head has the finding.
		{"damaged reference", table(body, element("TFoot", row, "<< /Type /MCR /Pg 5 0 R /MCID -1 >>")), "undecided content-not-read@/TFoot"},
	})
	check(t, TableBody, []sample{
		{"several", table(body, body), "pass"},
		{"outside", element("Div", body), "fail not-in-table@/Div/TBody"},
		{"wrong child", table(element("TBody", row, element("Div", row))), "fail child-not-allowed@/TBody/Div"},
		{"damaged reference in one of two", table(element("TBody", row, "-1"), body), "undecided content-not-read@/TBody"},
		{"damaged reference and text", table(element("TBody /Pg 5 0 R", row, "-1 0")), "fail content-outside-cells@/TBody"},
	})
}

func TestRow(t *testing.T) {
	check(t, Row, []sample{
		{"rows", table(capt, row, row), "pass"},
		{"in groups", table(head, body, foot), "pass"},
		{"mapped and grouped", table(element("NonStruct", element("Row", td))), "pass"},
		{"beside a group", table(body, row, row), "fail row-beside-row-groups@/TR row-beside-row-groups@/TR[2]"},
		{"outside", element("Div", row), "fail not-in-table@/Div/TR"},
		{"at the top", row, "fail not-in-table@/TR"},
		{"in a row", table(element("TR", row)), "fail not-in-table@/TR/TR"},
		{"in no standard type", table(element("Mine", row)), "fail not-in-table@/Mine/TR"},
		{"below an unknown type", table(element("Bad", row)), "undecided wrong-type@/Bad"},
		{"wrong children", table(element("TR", td, p, element("NonStruct", p, td))), "fail child-not-allowed@/TR/P child-not-allowed@/TR/NonStruct/P"},
		{"content", table(element("TR /Pg 5 0 R", td, "0")), "fail content-outside-cells@/TR"},
		{"damaged reference", table(element("TR", td, "(x)"), row), "undecided content-not-read@/TR"},
		{"damaged reference in a group", table(element("TR", td, element("NonStruct", "-1"))), "undecided content-not-read@/TR/NonStruct"},
		{"damaged reference and text", table(element("TR /Pg 5 0 R", td, "-1 0")), "fail content-outside-cells@/TR"},
		{"damaged reference and blank content", table(element("TR /Pg 5 0 R", td, "2 3")) + table(element("TR /Pg 5 0 R", td, "2 -1")), "undecided content-not-read@/Table[2]/TR"},
		{"damaged reference in a cell", table(element("TR", element("TD", "-1"))), "pass"},
		{"sibling of unknown type", table(row, row, element("Bad")), "undecided children-unknown@ wrong-type@/Bad"},
		{"cell twice", table(element("TR", "8 0 R 8 0 R")), "pass"},
		{"cell twice in a group", table(element("TR", element("NonStruct", "8 0 R 8 0 R"))), "pass"},
		{"cell twice and elsewhere", table(element("TR", "8 0 R 8 0 R"), element("TR", td, "8 0 R")), "undecided kid-shared@/TR[2]"},
		{"cell twice and a lost one", table(element("TR", "8 0 R 8 0 R", lost)), "undecided content-not-read@/TR object-unreadable@/TR"},
		{"twice in a table", table("7 0 R 7 0 R", capt), "pass"},
		{"twice beside a group", table(body, "7 0 R 7 0 R"), "fail row-beside-row-groups@/TR"},
		{"twice in a group", table(element("TBody", "7 0 R 7 0 R")), "pass"},
		{"in two tables", table("7 0 R") + table("7 0 R"), "undecided kid-shared@/TR"},
	})
}

func TestCells(t *testing.T) {
	for name, rule := range map[string]ruleFunc{"TH": HeaderCell, "TD": DataCell} {
		cell := element(name)
		check(t, rule, []sample{
			{"in a row", table(element("TR", cell, element("NonStruct", cell))), "pass"},
			{"in a table", table(cell), "fail not-in-row@/" + name},
			{"in a group", table(element("THead", cell)), "fail not-in-row@/THead/" + name},
			{"at the top", cell, "fail not-in-row@/" + name},
			{"only the other", element("TR", element("TX")), "not_applicable"},
		})
	}
	check(t, DataCell, []sample{
		{"twice in a row", table(element("TR", "8 0 R 8 0 R")), "pass"},
		{"in two rows", table(element("TR", "8 0 R"), element("TR", "8 0 R")), "undecided kid-shared@/TR/TD"},
		{"with a paragraph twice", table(element("TR", "9 0 R")), "pass"},
	})
}

func TestCaption(t *testing.T) {
	check(t, Caption, []sample{
		{"first", table(capt, row, row), "pass"},
		{"last", table(row, row, capt), "pass"},
		{"alone", table(capt), "pass"},
		{"between", table(row, capt, row), "fail caption-not-first-or-last@/Caption"},
		{"first and last", table(capt, row, capt), "fail second-caption@/Caption[2]"},
		{"lost sibling", table(row, capt, lost), "undecided children-unknown@ object-unreadable@"},
		{"first in a list", element("L", capt, element("LI")), "pass"},
		{"last in a list", element("L", element("LI"), capt), "fail caption-not-first@/L/Caption"},
		{"last in a table of contents", element("TOC", element("TOCI"), capt), "fail caption-not-first@/TOC/Caption"},
		{"in a row", table(element("TR", capt)), "fail parent-not-suitable@/TR/Caption"},
		{"in a figure", element("Figure", p, capt, p), "pass"},
		{"in a paragraph", element("P", capt), "warn caption-in-line@/P/Caption"},
		{"row twice", table(capt, "7 0 R 7 0 R"), "undecided children-unknown@"},
		{"at the top", capt, "warn element-at-top-level@/Caption"},
	})
}

func TestHeaderAssociation(t *testing.T) {
	scope := func(value string) string { return element("TH" + attr("/Scope "+value)) }
	id := func(name string) string { return "<< /S /TH /ID (" + name + ") >> " }
	names := func(headers string) string { return "<< /S /TD " + text + attr("/Headers "+headers) + " >> " }
	full := "<< /S /TD " + text + " >> "
	const (
		missing      = "fail scope-missing@/TR/TH"
		wrongLink    = "fail headers-wrong@/TR[2]/TD scope-missing@/TR/TH"
		unknown      = "undecided table-cells-unknown@"
		unknownCells = unknown + "/Table[2]"
		unreadID     = "<< /S /P /ID (b) /ID (c) >> "
	)
	check(t, HeaderAssociation, []sample{
		{"scope", table(element("TR", scope("/Column"), scope("/Row"), scope("/Both")), element("TR", full)), "pass"},
		{"no scope", table(element("TR", scope("/Column"), th, th), element("TR", full)), missing + "[2] scope-missing@/TR/TH[3]"},
		{"not a scope", table(element("TR", scope("/Col")), row), missing},
		{"scope is a string", table(element("TR", scope("(Row)")), row), missing},
		{"scope from a class", table(element("TR", element("TH /C /Head")), row), "pass"},
		{"other owner", table(element("TR", element("TH /A << /O /Layout /Scope /Row >>")), row), missing},
		{"two scopes", table(element("TR", element("TH /A [<< /O /Table /Scope /Row >> << /O /Table /Scope /Both >>]")), element("TR", full)), "undecided scope-unknown@/TR/TH"},
		{"no data cells", table(element("TR", th)), missing},
		{"replacement text in a cell", table(element("TR", id("a"), names("[(a)]"), element("TD", element("P /ActualText (42)")))), missing},
		{"expansion of a cell", table(element("TR", id("a"), names("[(a)]"), element("TD /E (42)"))), missing},
		{"empty replacement text", table(element("TR", id("a"), names("[(a)]"), element("TD /ActualText () /Alt ( )"))), "pass"},
		{"unread replacement text", table(element("TR", id("a"), names("[(a)]"), element("TD /Alt 7"))), "undecided headers-unknown@"},
		{"private content in a cell", table(element("TR", id("a"), names("[(a)]"), element("TD", element("Private", "<< /S /P "+text+" >>")))), "undecided headers-unknown@"},
		{"private and other content", table(element("TR", id("a"), names("[(a)]"), element("TD", element("Private", "<< /S /P "+text+" >>"), "<< /S /P "+text+" >>"))), missing},
		{"empty private element", table(element("TR", id("a"), names("[(a)]"), element("TD", element("Private", p)))), "pass"},
		{"paragraph listed twice in an empty cell", table(element("TR", id("a"), names("[(a)]"), "9 0 R")), "undecided headers-unknown@"},
		{"no header cells", table(row), "not_applicable"},
		{"header outside a table", element("TR", th), "not_applicable"},

		{"headers", table(element("TR", id("a"), id("b")), element("TR", names("[(a)]"), names("[(b) (a)]"))), "pass"},
		{"headers beside a header that nothing names", table(element("TR", th, id("a")), element("TR", names("[(a)]"))), "pass"},
		{"headers and an empty cell", table(element("TR", element("TD", element("P")), id("a")), element("TR", names("[(a)]"))), "pass"},
		{"header in another table", table(element("TR", scope("/Row"), id("a"))) + table(element("TR", th, names("[(a)]"))), "fail scope-missing@/TR/TH[2] headers-wrong@/Table[2]/TR/TD scope-missing@/Table[2]/TR/TH"},
		{"header in a table in the cell", table(element("TR", th, "<< /S /TD "+attr("/Headers [(a)]")+" /K "+table(element("TR", "<< /S /TH /ID (a) "+attr("/Scope /Row")+" >>", full))+" >> ")), "fail headers-wrong@/TR/TD scope-missing@/TR/TH"},
		{"header in no table", table(element("TR", th, names("[(a)]"))) + id("a"), "fail headers-wrong@/TR/TD scope-missing@/TR/TH"},
		{"one header here and one elsewhere", table(element("TR", id("a"), names("[(a) (b)]"), names("[(b)]"))) + table(element("TR", id("b"), names("[(b)]"))), "fail headers-wrong@/TR/TD headers-wrong@/TR/TD[2] scope-missing@/TR/TH"},
		{"tables that share a list", table(element("TR", id("a"), "<< /S /TD "+text+" /A 14 0 R >> ")) + table(element("TR", id("b"), "<< /S /TD "+text+" /A 14 0 R >> ")), "fail headers-wrong@/TR/TD scope-missing@/TR/TH headers-wrong@/Table[2]/TR/TD scope-missing@/Table[2]/TR/TH"},
		{"header elsewhere of a table with a gap", table("7 0 R") + table(element("TR", th, names("[(a)]")), "7 0 R") + table(element("TR", id("a"), names("[(a)]"))), "undecided table-cells-unknown@/Table[2]"},
		{"wrong link where a Scope is not known", table(element("TR", element("TH"+attr("/Scope 13 0 R")), names("[(w)]"))), "undecided scope-unknown@/TR/TH"},
		{"wrong link beside a chain that is not read", table(element("TR", element("TH /ID (a)"+attr("/Headers 13 0 R")), names("[(a)]"), names("[(w)]"))), "fail headers-wrong@/TR/TD[2]"},
		{"right and wrong links where a Scope is not known", table(element("TR", element("TH /ID (a)"+attr("/Scope 13 0 R")), names("[(a)]"), names("[(w)]"))), "undecided scope-unknown@/TR/TH"},
		{"broken chain", table(element("TR", element("TH /ID (a)"+attr("/Headers [(w)]")), id("b")), element("TR", names("[(a)]"), names("[(b)]"))), "undecided header-chain-broken@/TR/TH"},
		{"broken chain and a wrong link", table(element("TR", element("TH /ID (a)"+attr("/Headers [(w)]"))), element("TR", names("[(a)]"), names("[(w)]"))), "fail headers-wrong@/TR[2]/TD[2] header-chain-broken@/TR/TH"},
		{"broken chain further on", table(element("TR", element("TH /ID (a)"+attr("/Headers [(b)]")), element("TH /ID (b)"+attr("/Scope /Row /Headers 7"))), element("TR", names("[(a)]"))), "undecided header-chain-broken@/TR/TH[2]"},
		{"chain to another table", table(element("TR", element("TH /ID (a)"+attr("/Headers [(b)]")), names("[(a)]"))) + table(element("TR", element("TH /ID (b)"+attr("/Scope /Row")), full)), "undecided header-chain-broken@/TR/TH"},
		{"chain that is not read", table(element("TR", element("TH /ID (a)"+attr("/Headers 13 0 R")), names("[(a)]"))), "undecided headers-unknown@"},
		{"broken list of a header that nothing leads to", table(element("TR", id("a"), element("TH"+attr("/Headers [(w)]"))), element("TR", names("[(a)]"))), "pass"},
		{"circle", table(element("TR", element("TH /ID (a)"+attr("/Headers [(b)]")), element("TH /ID (b)"+attr("/Headers [(a)]"))), element("TR", names("[(a)]"))), "pass"},
		{"mixed with a wrong link", table(element("TR", scope("/Row"), id("a")), element("TR", names("[(a) (w)]"), full)), "fail headers-wrong@/TR[2]/TD scope-missing@/TR/TH[2]"},
		{"mixed beside a wrong link", table(element("TR", scope("/Row"), id("a")), element("TR", names("[(a)]"), names("[(w)]"))), "fail headers-wrong@/TR[2]/TD[2] scope-and-headers-mixed@/TR/TH[2]"},
		{"mixed with a wrong list of a header", table(element("TR", id("a"), element("TH"+attr("/Scope /Row /Headers [(a) (w)]"))), element("TR", full)), missing},
		{"perhaps mixed, Scope not known", table(element("TR", id("a"), element("TH"+attr("/Scope 13 0 R"))), element("TR", names("[(a)]"), full)), "undecided headers-unknown@/TR/TH scope-unknown@/TR/TH[2]"},
		{"perhaps mixed, Headers not known", table(element("TR", id("a"), scope("/Row")), element("TR", names("13 0 R"), full)), "undecided headers-unknown@/TR/TH"},
		{"perhaps mixed, Headers of a header not known", table(element("TR", id("a"), element("TH /A [<< /O /Table /Scope /Row >> << /O /Table /Headers 13 0 R >>]")), element("TR", full)), "undecided headers-unknown@/TR/TH"},
		{"Headers not known and no Scope", table(element("TR", id("a")), element("TR", names("13 0 R"), full)), missing},
		{"both reasons in one header cell", table(element("TR", element("TH /ID (a)"+attr("/Headers [(w)]"))), element("TR", names("[(a)]"), full)), "fail header-chain-broken@/TR/TH scope-missing@/TR/TH"},
		{"blank cells", table(element("TR", id("a"), names("[(a)]"), "<< /S /TD /Pg 5 0 R /K [2 3] >> ")), "pass"},
		{"blank cell with a wrong link", table(element("TR", id("a")), element("TR", element("TD"+attr("/Headers [(w)]")), names("[(a)]"))), "fail headers-wrong@/TR[2]/TD"},
		{"cell with lines only", table(element("TR", id("a"), names("[(a)]"), "<< /S /TD /Pg 5 0 R /K 1 >> ")), "undecided headers-unknown@"},
		{"cell with lines only in a table that fails anyway", table(element("TR", id("a"), "<< /S /TD /Pg 5 0 R /K 1 >> ")), missing},
		{"hexadecimal ID", table(element("TR", "<< /S /TH /ID <61 4> >> ", names("[(a@)]"))), "pass"},
		{"unknown ID", table(element("TR", id("a")), element("TR", names("[(b)]"))), "fail headers-wrong@/TR[2]/TD scope-missing@/TR/TH"},
		{"few without headers", table(element("TR", id("a")), element("TR", names("[(a)]"), names("[(a) (b)]"), names("[(a)]"), full)), "fail headers-wrong@/TR[2]/TD[2] headers-missing@/TR[2]/TD[4]"},
		{"few with headers", table(element("TR", id("a")), element("TR", names("[(a)]"), full, full)), missing},
		{"wrong ID but all have a scope", table(element("TR", scope("/Column")), element("TR", names("[(b)]"))), "pass"},
		{"ID of two elements", table(element("TR", id("a"), id("a")), element("TR", names("[(a)]"), names("[(a)]"))), "fail headers-wrong@/TR[2]/TD headers-wrong@/TR[2]/TD[2] scope-missing@/TR/TH scope-missing@/TR/TH[2]"},
		{"ID of a data cell", table(element("TR", th, "<< /S /TD /ID (a) >> "), element("TR", names("[(a)]"))), "fail headers-wrong@/TR[2]/TD scope-missing@/TR/TH"},
		{"headers not an array", table(element("TR", id("a")), element("TR", names("(a)"))), "fail headers-wrong@/TR[2]/TD scope-missing@/TR/TH"},
		{"headers with a name", table(element("TR", id("a")), element("TR", names("[/a]"))), "fail headers-wrong@/TR[2]/TD scope-missing@/TR/TH"},
		{"empty headers", table(element("TR", id("a")), element("TR", names("[]"))), missing},
		{"headers of a header", table(element("TR", scope("/Column")), element("TR", id("a")), element("TR", "<< /S /TH"+attr("/Scope /Row /Headers [(a)]")+" >> ", full)), "undecided scope-and-headers-mixed@/TR[2]/TH"},
		{"headers of a header without data cells", table(element("TR", scope("/Column")), element("TR", id("a"), "<< /S /TH"+attr("/Scope /Row /Headers [(a)]")+" >> ")), "undecided scope-and-headers-mixed@/TR[2]/TH"},
		{"unread headers", table(element("TR", id("a")), element("TR", names("[(a)]"), names("13 0 R"))), "undecided headers-unknown@"},
		{"very long ID", table(element("TR", th), element("TR", "<< /S /TD "+text+" /A 11 0 R >> ")), wrongLink},
		{"very long ID of the header", table(element("TR", "<< /S /TH /ID 10 0 R >> ", "<< /S /TD "+text+" /A 11 0 R >> ")), "undecided headers-unknown@"},
		{"ID of an unknown type", table(element("TR", th), element("TR", names("[(a)]"))) + "<< /S /Bad /ID (a) >> ", wrongLink + " wrong-type@/Bad"},
		{"ID that may be lost", table(element("TR", th), element("TR", names("[(a)]"))) + lost, wrongLink + " object-unreadable@"},
		{"wrong ID beside one that is not read", table(element("TR", th), element("TR", names("[(a)]"))) + unreadID, wrongLink},
		{"wrong ID that is private", table(element("TR", th), element("TR", names("[(a)]"))) + element("Private", "<< /S /TH /ID (a) >>"), wrongLink},
		{"unread ID of the header", table(element("TR", "<< /S /TH /ID (b) /ID (c) >> "), element("TR", names("[(a)]"))), "undecided headers-unknown@"},
		{"unread ID of the header but no link", table(element("TR", "<< /S /TH /ID (b) /ID (c) >> "), element("TR", full)), missing},
		{"ID of the wrong type of the header", table(element("TR", "<< /S /TH /ID 5 >> "), element("TR", names("[(a)]"))), wrongLink},
		{"right ID that may exist twice", table(element("TR", id("a")), element("TR", names("[(a)]"))) + unreadID, "undecided headers-unknown@"},
		{"right ID and a lost element", table(element("TR", id("a")), element("TR", names("[(a)]"))) + lost, "undecided headers-unknown@ object-unreadable@"},
		{"right ID and one of the wrong type", table(element("TR", id("a")), element("TR", names("[(a)]"))) + "<< /S /P /ID 5 >> ", "pass"},
		{"right ID that a private element has too", table(element("TR", id("a")), element("TR", names("[(a)]"))) + element("Private", "<< /S /P /ID (a) >>"), wrongLink},
		{"row twice", table(element("TR", scope("/Row")), "7 0 R 7 0 R"), "pass"},
		{"group of cells twice", table(element("TR", scope("/Row"), "16 0 R 16 0 R")), "pass"},
		{"cell twice", table(element("TR", id("a"), names("[(a)]"), "8 0 R 8 0 R")), "pass"},
		{"row of another table", table("7 0 R") + table(element("TR", scope("/Row"), full), "7 0 R"), unknownCells},
		{"row that may be in a mixed table", table("7 0 R") + table(element("TR", scope("/Row"), id("a"), full), "7 0 R"), unknownCells},
		{"only header cell in another table", table("17 0 R") + table(element("TR", "17 0 R", full)), "fail scope-missing@/TH table-cells-unknown@/Table[2]"},
		{"only header cell in a section", element("Sect", "17 0 R") + table(element("TR", "17 0 R", full)), unknown},
		{"lost header cell", table(element("TR", lost, full)), "undecided table-cells-unknown@ object-unreadable@/TR"},
		{"cell of unknown type", table(element("TR", scope("/Row"), element("Bad"))), "undecided table-cells-unknown@ wrong-type@/TR/Bad"},
		{"content that is not read", table(element("TR", id("a"), names("[(a)]"), "<< /S /TD /K << /Type /MCR >> >>")), "undecided headers-unknown@"},
		{"row listed again", table("7 0 R") + table(element("TR", id("a")), element("TR", names("[(a)]")), "7 0 R"), unknownCells},
		{"table in a cell", table(element("TR", scope("/Row"), element("TD", table(element("TR", th, full))))), "fail scope-missing@/TR/TD/TR/TH"},
	})
	// All answers about one table count.
	if got := run(t, HeaderAssociation, table(element("TR", scope("/Row"), th, th))).Counts; got != (rule.Counts{Passed: 1, Failed: 2}) {
		t.Errorf("counts: %+v", got)
	}
}

// Any number of cells may share one text, so it must not be read again for each.
func TestSharedBlankText(t *testing.T) {
	const cells = 5000
	blank := strings.Repeat(" ", 1<<20)
	start := time.Now()
	if strings.ContainsFunc(blank, func(r rune) bool { return !unicode.IsSpace(r) }) {
		t.Fatal("not blank")
	}
	limit := time.Since(start) * cells / 10 // so the speed of the host does not matter
	kids := table(element("TR", "<< /S /TH /ID (a) >> ", "<< /S /TD /E (x) "+attr("/Headers [(a)]")+" >> ", strings.Repeat("<< /S /TD /ActualText 7 0 R /Alt 7 0 R >> ", cells)))

	start = time.Now()
	doc, err := facts.Open(t.Context(), pdftest.Tagged("/K "+kids, []string{""}, "("+blank+")"))
	if err != nil {
		t.Fatal(err)
	}
	result, err := HeaderAssociation(t.Context(), doc)
	if took := time.Since(start); err != nil || result.Counts != (rule.Counts{Passed: 1}) || took > limit {
		t.Errorf("got %+v, %v after %s, limit %s", result, err, took, limit)
	}
}

func TestHeaderAndDataCells(t *testing.T) {
	check(t, HeaderAndDataCells, []sample{
		{"both", table(element("THead", element("TR", th)), body), "pass"},
		{"no headers", table(row), "warn no-header-cells@"},
		{"headers in an inner table", table(element("TR", element("TD", table(element("TR", th, td))))), "warn no-header-cells@"},
		{"only headers", table(element("TR", th)), "warn no-data-cells@"},
		{"empty", table(), "warn no-cells@"},
		{"both in spite of a lost row", table(element("TR", th, td), lost), "undecided object-unreadable@"},
		{"lost row", table(row, lost), "undecided table-cells-unknown@ object-unreadable@"},
		{"cell of unknown type", table(element("TR", td, element("Bad"))), "undecided table-cells-unknown@ wrong-type@/TR/Bad"},
	})
}

func TestRegularRows(t *testing.T) {
	span := func(columns, rows any) string {
		return element("TD" + attr(fmt.Sprintf("/ColSpan %v /RowSpan %v", columns, rows)))
	}
	tr := func(cells ...string) string { return element("TR", cells...) }
	const differs, below, unknown = "warn row-width-differs@", "warn cell-below-last-row@", "undecided table-cells-unknown@"
	check(t, RegularRows, []sample{
		{"even", table(tr(th, td), tr(td, td)), "pass"},
		{"spans", table(tr(span(1, 2), span(2, 1)), tr(td, td), tr(span(3, 1))), "pass"},
		{"span over three rows", table(tr(td, span(2, 3)), tr(td), tr(td), tr(td, td, td)), "pass"},
		{"span from a class", table(tr(td, td), tr(element("TD /C /Head"))), "pass"},
		{"across row groups", table(element("THead", tr(td, td)), element("TBody", tr(td, td), tr(td))), differs + "/TBody/TR[2]"},
		{"short and long", table(tr(td, td), tr(td), tr(td, td, td)), differs + "/TR[2] row-width-differs@/TR[3]"},
		{"span into the next row", table(tr(td, span(1, 2)), tr(td, td)), differs + "/TR[2]"},
		{"row without cells", table(tr(td), tr()), differs + "/TR[2]"},
		{"span below the last row", table(tr(td, td), tr(td, span(1, 2))), below + "/TR[2]/TD[2]"},
		{"huge spans", table(tr(span(2147483647, 2147483647), span(2147483647, 1)), tr(td)), below + "/TR/TD row-width-differs@/TR[2]"},
		{"larger than any integer", table(tr(span("2147483648", 1))), "undecided span-unknown@/TR/TD"},
		{"zero", table(tr(td, span(0, 1))), "undecided span-unknown@/TR/TD[2]"},
		{"negative", table(tr(span(1, -1))), "undecided span-unknown@/TR/TD"},
		{"not whole", table(tr(span("1.5", 1))), "undecided span-unknown@/TR/TD"},
		{"unread", table(tr(span("13 0 R", 1))), "undecided span-unknown@/TR/TD"},
		{"only that table", table(tr(span(0, 1))) + table(tr(td), tr(td, td)), "warn span-unknown@/TR/TD row-width-differs@/Table[2]/TR[2]"},
		{"grouped", table(element("NonStruct", tr(td, td)), element("Div", tr(element("NonStruct", td)))), differs + "/Div/TR"},
		{"cell in no row", table(td, tr(td), tr(td)), "pass"},
		{"inner table", table(tr(element("TD", table(tr(td, td), tr(td)))), tr(td)), differs + "/TR/TD/TR[2]"},
		{"no rows", table(capt), "not_applicable"},
		{"cell twice", table(tr("8 0 R 8 0 R")), unknown},
		{"cell of the row before", table(tr("8 0 R"), tr(td, "8 0 R")), unknown},
		{"paragraph twice", table(tr("9 0 R"), tr(td)), "pass"},
		{"cell of unknown type", table(tr(td, element("Bad"))), unknown + " wrong-type@/TR/Bad"},
		{"lost cell", table(tr(td, lost)), unknown + " object-unreadable@/TR"},
		{"private", table(tr(td), element("Private", tr(td, td)), tr(td)), "pass"},
	})
	want := "This row covers 3 columns, the first row covers 4."
	result := run(t, RegularRows, table(tr(td, span(3, 1)), tr(td, td, td)))
	if len(result.Findings) != 1 || result.Findings[0].Message != want {
		t.Errorf("got %+v, want %q", result.Findings, want)
	}
}

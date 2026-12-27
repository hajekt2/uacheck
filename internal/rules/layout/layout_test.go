package layout

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

var groupingRules = map[string]ruleFunc{"Art": Art, "BlockQuote": BlockQuote, "Div": Div, "Sect": Sect, "Index": Index}

var headingRules = map[string]ruleFunc{"H": H, "H1": H1, "H2": H2, "H3": H3, "H4": H4, "H5": H5, "H6": H6}

var inlineRules = map[string]ruleFunc{"BibEntry": BibEntry, "Code": Code, "Note": Note, "Quote": Quote, "Reference": Reference, "Span": Span, "Annot": Annot, "Form": Form, "Link": Link}

// run judges the kids of the structure tree root. Object 7 cannot be read.
func run(t *testing.T, rule ruleFunc, kids string) rule.Result {
	t.Helper()
	doc, err := facts.Open(t.Context(), pdftest.Tagged("/RoleMap << /Box /Div /Bit /Span /Para /P /Anchor /Link /Chapter /Sect /Loop /Pool /Pool /Loop >> "+
		"/ClassMap << /Block << /O /Layout /Placement /Block >> /Before << /O /Layout /Placement /Before >> /Inline << /O /Layout /Placement /Inline >> >> /K ["+kids+"]",
		[]string{""}, "7 0 R"))
	if err != nil {
		t.Fatal(err)
	}
	result, err := rule(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	complete(t, &result)
	return result
}

// complete does what the engine does with a result.
func complete(t *testing.T, result *rule.Result) {
	t.Helper()
	for i := range result.Findings {
		result.Findings[i].RuleID = result.RuleID
	}
	if err := result.Complete(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// answer is the outcome with the code and the path of each finding.
func answer(r rule.Result) string {
	got := string(r.Outcome)
	for _, f := range r.Findings {
		got += " " + f.Code + "@" + strings.ReplaceAll(f.Location.StructPath, "[1]", "")
	}
	return got
}

func element(name string, kids ...string) string {
	name, entries, _ := strings.Cut(name, " ")
	return "<< /S /" + name + " " + entries + " /K [" + strings.Join(kids, "") + "] >> "
}

func placed(name, placement string) string {
	return name + " /A << /O /Layout /Placement /" + placement + " >>"
}

type sample struct{ name, parent, want string }

// check puts the element into each parent, a chain of types with "|" between them. A
// chain with the type of the rule is left out, as that element would be judged too.
func check(t *testing.T, rules map[string]ruleFunc, child string, samples []sample) {
	t.Helper()
	for name, rule := range rules {
		for _, tt := range samples {
			kid := element(strings.Replace(child, "*", name, 1))
			var chain []string
			if tt.parent != "" {
				chain = strings.Split(tt.parent, "|")
			}
			if slices.ContainsFunc(chain, func(c string) bool { kind, _, _ := strings.Cut(c, " "); return kind == name }) {
				continue
			}
			for i := len(chain) - 1; i >= 0; i-- {
				kid = element(chain[i], kid)
			}
			got := answer(run(t, rule, kid))
			if want := strings.ReplaceAll(tt.want, "*", name); got != want {
				t.Errorf("%s %s: got %q, want %q", name, tt.name, got, want)
			}
		}
	}
}

const none = "not_applicable"

// The parents that hold both kinds alike.
var sharedParents = []sample{
	{"top", "", "warn element-at-top-level@/*"},
	{"grouped at the top", "NonStruct", "warn element-at-top-level@/NonStruct/*"},
	{"list", "L", "fail parent-not-suitable@/L/*"},
	{"grouped in a list", "L|NonStruct", "fail parent-not-suitable@/L/NonStruct/*"},
	// The conformance rule of the parent reports these.
	{"table", "Table", none},
	{"row", "Table|TR", none},
	{"head", "Table|THead", none},
	{"body", "Table|TBody", none},
	{"foot", "Table|TFoot", none},
	{"table of contents", "TOC", none},
	{"list item", "L|LI", none},
	{"grouped in a row", "TR|NonStruct", none},
	{"ruby", "Ruby", none},

	{"cell", "Table|TR|TD", "pass"},
	{"header cell", "Table|TR|TH", "pass"},
	{"list body", "L|LI|LBody", "pass"},
	{"entry", "TOC|TOCI", "pass"},
	{"figure", "Figure", "pass"},
	{"no standard type", "Mine", none},
	{"looped parent", "Loop", none},
	{"grouped below no standard type", "Mine|NonStruct", none},
	{"private", "Private|P", none},
}

func TestGroupingParents(t *testing.T) {
	check(t, groupingRules, "*", sharedParents)
	checkLines(t, groupingRules, "warn grouping-in-line@")
	// The layout of a grouping element does not make it part of the line.
	check(t, groupingRules, placed("*", "Inline"), []sample{{"inline in a paragraph", "P", "warn grouping-in-line@/P/*"}, {"inline in a section", "Sect", "pass"}})
}

func TestHeadingParents(t *testing.T) {
	check(t, headingRules, "*", sharedParents)
	checkLines(t, headingRules, "warn heading-in-line@")
	// The Placement of a heading does not make it part of the line.
	check(t, headingRules, placed("*", "Inline"), []sample{{"inline in a paragraph", "P", "warn heading-in-line@/P/*"}, {"inline in a section", "Sect", "pass"}})
}

// checkLines puts the elements into the parents that do and do not hold a line of text.
func checkLines(t *testing.T, rules map[string]ruleFunc, inLine string) {
	t.Helper()
	check(t, rules, "*", []sample{
		{"document", "Document", "pass"},
		{"caption", "Caption", "pass"},
		{"paragraph", "P", inLine + "/P/*"},
		{"paragraph that is placed", placed("P", "Block"), inLine + "/P/*"},
		{"heading", "H", inLine + "/H/*"},
		{"numbered heading", "H1", inLine + "/H1/*"},
		{"deep heading", "H12", inLine + "/H12/*"},
		{"span", "Span", inLine + "/Span/*"},
		{"link", "Link", inLine + "/Link/*"},
		{"warichu", "Warichu", inLine + "/Warichu/*"},
		{"ruby text", "Ruby|RT", inLine + "/Ruby/RT/*"},
		{"warichu text", "Warichu|WT", inLine + "/Warichu/WT/*"},
		{"inline by its layout", placed("Span", "Inline"), inLine + "/Span/*"},
		{"block span", placed("Span", "Block"), "pass"},
		{"floating note", placed("Note", "Before"), "pass"},
		{"link at the start", placed("Link", "Start"), "pass"},
		{"link at the end", placed("Link", "End"), "pass"},
		{"block warichu", placed("Warichu", "Block"), "pass"},
		{"block by class", "Span /C /Block", "pass"},
		{"inline by class", "Span /C /Inline", inLine + "/Span/*"},
		{"direct before class", "Span /C /Block /A << /O /Layout /Placement /Inline >>", inLine + "/Span/*"},
		{"unknown value", placed("Span", "Mine"), "undecided parent-placement-unknown@/Span/*"},
		{"wrong type", "Span /A << /O /Layout /Placement 1 >>", "undecided parent-placement-unknown@/Span/*"},
		{"conflict", "Span /A [<< /O /Layout /Placement /Block >> << /O /Layout /Placement /Inline >>]", "undecided parent-placement-unknown@/Span/*"},
		{"unread", "Span /A 7 0 R", "undecided parent-placement-unknown@/Span/*"},
	})
}

func TestInlineParents(t *testing.T) {
	check(t, inlineRules, "*", sharedParents[:len(sharedParents)-1])
	const among = "warn inline-among-blocks@"
	for _, parent := range []string{"Document", "Part", "Art", "Sect", "Div", "BlockQuote", "Caption", "Index"} {
		check(t, inlineRules, "*", []sample{{parent, parent, among + "/" + parent + "/*"}})
	}
	for _, parent := range []string{"P", "H", "H6", "H7", "Span", "Quote", "Note", "Reference", "Link", "Annot", "Warichu", "Ruby|RB"} {
		check(t, inlineRules, "*", []sample{{parent, parent, "pass"}})
	}
}

func TestInlineLayout(t *testing.T) {
	const block = "warn block-in-line@"
	for _, value := range []string{"Block", "Before", "Start", "End"} {
		check(t, inlineRules, placed("*", value), []sample{{value + " in a section", "Sect", "pass"}})
	}
	check(t, inlineRules, "* /C /Block", []sample{{"block by class", "Sect", "pass"}})
	check(t, inlineRules, "* /C /Block /A << /O /Layout /Placement /Inline >>", []sample{{"direct before class", "Sect", "warn inline-among-blocks@/Sect/*"}})
	check(t, inlineRules, placed("*", "Block"), []sample{
		{"paragraph", "P", block + "/P/*"},
		{"paragraph that is placed", placed("P", "Block"), block + "/P/*"},
		{"heading", "H8", block + "/H8/*"},
		{"link", "Link", block + "/Link/*"},
		{"warichu", "Warichu", block + "/Warichu/*"},
		{"block link", placed("Link", "Block"), "pass"},
		{"floating note", "Note /C /Before", "pass"},
		{"cell", "Table|TR|TD", "pass"},
		{"parent unknown", "Span /A 7 0 R", "undecided parent-placement-unknown@/Span/*"},
	})
	check(t, inlineRules, placed("*", "End"), []sample{{"floating in a paragraph", "P", "pass"}})
	check(t, inlineRules, placed("*", "Mine"), []sample{
		{"unknown in a section", "Sect", "undecided placement-unknown@/Sect/*"},
		{"unknown in a paragraph", "P", "undecided placement-unknown@/P/*"},
		{"unknown in a block link", placed("Link", "Block"), "pass"},
		{"unknown in a cell", "TD", "pass"},
		{"unknown at the top", "", "warn element-at-top-level@/*"},
		{"unknown in a list", "L", "fail parent-not-suitable@/L/*"},
	})
	check(t, inlineRules, "* /A 7 0 R", []sample{{"unread", "Sect", "undecided placement-unknown@/Sect/*"}})
}

func TestTree(t *testing.T) {
	doc := func(kids ...string) string { return element("Document", kids...) }
	p := func(kids ...string) string { return element("P", kids...) }
	for _, tt := range []struct {
		name string
		rule ruleFunc
		kids string
		want string
	}{
		{"empty", Div, "", none},
		{"no such type", Div, doc(p()), none},
		{"mixed", Div, doc(element("Div"), p(element("Div")), element("L", element("Div"))), "fail grouping-in-line@/Document/P/Div parent-not-suitable@/Document/L/Div"},
		{"role map", Div, doc(p(element("Box"))), "warn grouping-in-line@/Document/P/Box"},
		{"mapped child", Span, doc(element("Bit")), "warn inline-among-blocks@/Document/Bit"},
		{"looped type", Span, doc(element("Loop")), none},
		{"unknown type", Span, doc("<< /K [] >>"), "undecided type-missing@/Document/#"},
		{"below an unknown type", Span, doc("<< /K [<< /S /Span >>] >>"), "undecided type-missing@/Document/#"},
		{"unknown type beside a mistake", Span, doc(element("Span"), "<< /K [] >>"), "warn inline-among-blocks@/Document/Span type-missing@/Document/#"},
		{"unreadable kid beside a mistake", Sect, doc(p(element("Sect")), "7 0 R"), "warn grouping-in-line@/Document/P/Sect object-unreadable@/Document"},
		{"unreadable root", Sect, "7 0 R", "undecided object-unreadable@"},
	} {
		if got := answer(run(t, tt.rule, tt.kids)); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// Only a parent of a standard type makes a place that can be judged.
func TestParentTypes(t *testing.T) {
	doc := func(kids ...string) string { return element("Document", kids...) }
	for name, check := range map[string]ruleFunc{"Div": Div, "Span": Span} {
		// Right in a section or in a paragraph, wrong in the other.
		good, bad, code := "Sect", "P", "grouping-in-line"
		if name == "Span" {
			good, bad, code = "P", "Sect", "inline-among-blocks"
		}
		child := element(name)
		parent := func(kind string) string { return element(kind, child) }
		unknown := "<< /K [" + child + "] >> "
		wrong := "warn " + code + "@/Document/" + bad + "/" + name
		for _, tt := range []struct {
			name, kids, want string
			counts           rule.Counts
		}{
			{"no standard type", doc(parent("Mine")), none, rule.Counts{}},
			{"loop", doc(parent("Loop")), none, rule.Counts{}},
			{"unknown", doc(unknown), "undecided type-missing@/Document/#", rule.Counts{}},
			{"mapped", doc(parent(map[string]string{"P": "Para", "Sect": "Chapter"}[bad])), "warn " + code + "@/Document/" + map[string]string{"P": "Para", "Sect": "Chapter"}[bad] + "/" + name, rule.Counts{Warned: 1}},
			{"mixed", doc(parent("Mine"), parent("Loop"), parent(good), parent(bad)), wrong, rule.Counts{Passed: 1, Warned: 1}},
			{"mixed with unknown", doc(unknown, parent(good)), "undecided type-missing@/Document/#", rule.Counts{Passed: 1}},
			{"unknown beside a mistake", doc(unknown, parent(bad)), wrong + " type-missing@/Document/#", rule.Counts{Warned: 1}},
			{"mistake in a list beside no standard type", doc(parent("Mine"), parent("L")), "fail parent-not-suitable@/Document/L/" + name, rule.Counts{Failed: 1}},
		} {
			result := run(t, check, tt.kids)
			if got := answer(result); got != tt.want || result.Counts != tt.counts {
				t.Errorf("%s %s: got %q %+v, want %q %+v", name, tt.name, got, result.Counts, tt.want, tt.counts)
			}
		}
	}
}

// Art, Sect and Div may be at the top of a fragment of a document, so only their advice
// there, and their description, say so.
func TestTopOfFragment(t *testing.T) {
	catalogue, err := rule.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	all := maps.Clone(groupingRules)
	maps.Copy(all, inlineRules)
	maps.Copy(all, headingRules)
	for name, check := range all {
		fragment := name == "Art" || name == "Sect" || name == "Div"
		result := run(t, check, element(name))
		if answer(result) != "warn element-at-top-level@/"+name {
			t.Fatalf("%s: got %q", name, answer(result))
		}
		i := slices.IndexFunc(catalogue.Definitions(), func(d rule.Definition) bool { return d.ID == result.RuleID })
		def := catalogue.Definitions()[i]
		for what, text := range map[string]string{"message": result.Findings[0].Message, "description": def.Description, "remediation": def.Remediation} {
			if strings.Contains(text, "fragment") != fragment || fragment && !strings.Contains(text, "complete document") {
				t.Errorf("%s %s: %s", name, what, text)
			}
		}
	}
}

// The repairs that the advice names give no other advice.
func TestRepairs(t *testing.T) {
	for name, check := range inlineRules {
		child, block := element(name), element(placed(name, "Block"))
		for _, tt := range []struct{ name, kids, want string }{
			{"directly in a caption", element("Caption", child), "warn inline-among-blocks@/Caption/" + name},
			{"in a paragraph in a caption", element("Caption", element("P", child)), "pass"},
			{"a block in a caption", element("Caption", block), "pass"},
			{"in a list body", element("L", element("LI", element("LBody", child))), "pass"},
			{"a block in a list body", element("L", element("LI", element("LBody", block))), "pass"},
			{"a block in the document", element("Document", block), "pass"},
		} {
			if got := answer(run(t, check, tt.kids)); got != tt.want {
				t.Errorf("%s %s: got %q, want %q", name, tt.name, got, tt.want)
			}
		}

		// From a list, beside an item of its own: into its body, or out of the list.
		item := func(kids string) string { return element("LI", element("LBody", kids)) }
		list := func(kids ...string) string { return element("L", kids...) }
		doc := func(kids ...string) string { return element("Document", kids...) }
		// A block by its own attribute and by a class, and inline text.
		for _, layout := range []string{name, placed(name, "Block"), name + " /C /Block"} {
			kid := element(layout)
			// Inline text needs a paragraph, a block stands directly among blocks.
			inParagraph, inSection, inDocument := "pass", "warn inline-among-blocks@/Document/Sect/"+name, "warn inline-among-blocks@/Document/"+name
			if layout != name {
				inParagraph, inSection, inDocument = "warn block-in-line@/Document/P/"+name, "pass", "pass"
			}
			for _, tt := range []struct{ name, kids, want string }{
				{"in the list", doc(list(kid, item(""))), "fail parent-not-suitable@/Document/L/" + name},
				{"in the body of the item", doc(list(item(kid))), "pass"},
				{"in a paragraph", doc(list(item("")), element("P", kid)), inParagraph},
				{"in a section", doc(list(item("")), element("Sect", kid)), inSection},
				{"in the document", doc(list(item("")), kid), inDocument},
			} {
				if got := answer(run(t, check, tt.kids)); got != tt.want {
					t.Errorf("%s %s: got %q, want %q", layout, tt.name, got, tt.want)
				}
			}
		}

		// In a line, a class may still make the element a block when its own Block is
		// deleted. Its own Inline overrides the class, which other elements keep.
		classed := name + " /C /Block"
		both, overridden := placed(classed, "Block"), placed(classed, "Inline")
		warned := "warn block-in-line@/Document/P/" + name
		for _, tt := range []struct{ name, kids, want string }{
			{"its own Block and the class", doc(element("P", element(both))), warned},
			{"its own Block deleted", doc(element("P", element(classed))), warned},
			{"its own Inline and the class", doc(element("P", element(overridden))), "pass"},
			{"another use of the class", doc(element("P", element(overridden)), element("P", element(classed))), "warn block-in-line@/Document/P[2]/" + name},
			{"out of the line", doc(element("Sect", element(both))), "pass"},
		} {
			if got := answer(run(t, check, tt.kids)); got != tt.want {
				t.Errorf("%s %s: got %q, want %q", name, tt.name, got, tt.want)
			}
		}
	}
}

// A kid that is listed twice has one finding where it is first, and a doubt about that.
func TestListedTwice(t *testing.T) {
	doc, err := facts.Open(t.Context(), pdftest.Tagged("/K [ << /S /P /K 7 0 R >> << /S /Sect /K 7 0 R >> ]", []string{""}, "<< /S /Div >>"))
	if err != nil {
		t.Fatal(err)
	}
	result, err := Div(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	codes := ""
	for _, f := range result.Findings {
		codes += " " + f.Code
	}
	if result.Outcome != rule.OutcomeWarn || codes != " grouping-in-line kid-shared" {
		t.Errorf("got %s%s", result.Outcome, codes)
	}
}

// A stop is an error, not an answer.
func TestStop(t *testing.T) {
	doc, err := facts.Open(t.Context(), pdftest.Tagged("/K << /S /Span >>", []string{""}))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Span(ctx, doc); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
}

// An element may hold any number of children. Its attributes are read once a run, not for
// each child: that took seconds here, and on larger files the conformance answer was lost.
func TestManyChildrenOfOneParent(t *testing.T) {
	const n = 5000
	for _, tt := range []struct {
		name, kid, code string
		check           ruleFunc
	}{
		{"grouping", "<< /S /Div >> ", "grouping-in-line", Div},
		{"inline", "<< /S /Code /A << /O /Layout /Placement /Block >> >> ", "block-in-line", Code},
	} {
		doc, err := facts.Open(t.Context(), pdftest.Tagged("/K << /S /Span /A ["+strings.Repeat("<< /O /HTML >> ", n)+
			"] /K ["+strings.Repeat(tt.kid, n)+"] >>", []string{""}))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := doc.Tree(t.Context()); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		result, err := tt.check(t.Context(), doc)
		took := time.Since(start)
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Findings) != n || result.Findings[0].Code != tt.code || result.Findings[n-1].Code != tt.code {
			t.Errorf("%s: got %s, %d findings", tt.name, result.Outcome, len(result.Findings))
		}
		// Far above the few milliseconds it takes, far below one read for each child.
		if took > time.Second {
			t.Errorf("%s: %d children took %s", tt.name, n, took)
		}
	}
}

// stopAfter is a context that is cancelled once it was asked left times.
type stopAfter struct {
	context.Context
	left int
}

func (c *stopAfter) Err() error {
	if c.left == 0 {
		return context.Canceled
	}
	c.left--
	return nil
}

// The children of parents with different layouts alternate. Each gets the answer of its
// own parent, also on the run after one that was stopped at any point.
func TestParentsTakeTurns(t *testing.T) {
	for _, tt := range []struct {
		check ruleFunc
		kid   string
		want  string
	}{
		{Div, "Div", "warn grouping-in-line@/Span/Span/Div parent-placement-unknown@/Span/Span[2]/Div parent-placement-unknown@/Span/Span[2]/Div[2]"},
		{Code, placed("Code", "Block"), "warn block-in-line@/Span/Span/Code parent-placement-unknown@/Span/Span[2]/Code parent-placement-unknown@/Span/Span[2]/Code[2]"},
	} {
		kid := element(tt.kid)
		// The outer Span is a block, the first inner one inline, the second unknown.
		doc, err := facts.Open(t.Context(), pdftest.Tagged("/K "+element(placed("Span", "Block"),
			kid, element("Span", kid), kid, element(placed("Span", "Odd"), kid, kid), kid), []string{""}))
		if err != nil {
			t.Fatal(err)
		}
		run := func(ctx context.Context) (string, error) {
			result, err := tt.check(ctx, doc)
			if err == nil {
				complete(t, &result)
			}
			return answer(result), err
		}
		stops := 0
		for ; ; stops++ {
			got, err := run(&stopAfter{t.Context(), stops})
			if err == nil {
				if got != tt.want {
					t.Errorf("after %d checks: got %q", stops, got)
				}
				break
			}
			if !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			if got, err := run(t.Context()); err != nil || got != tt.want {
				t.Fatalf("after a stop at check %d: got %q, %v", stops, got, err)
			}
		}
		if stops == 0 {
			t.Error("no run was stopped")
		}
	}
}

// Each rule is about one standard type after the role map, so an H is no H1 and no H7.
func TestExactHeadingTypes(t *testing.T) {
	types := []string{"H", "H1", "H2", "H3", "H4", "H5", "H6", "H7", "H12"}
	for name, rule := range headingRules {
		for _, other := range types {
			want := none
			if other == name {
				want = "warn heading-in-line@/P/" + other
			}
			if got := answer(run(t, rule, element("P", element(other)))); got != want {
				t.Errorf("%s on %s: got %q, want %q", name, other, got, want)
			}
		}
	}
}

func TestHeadingTree(t *testing.T) {
	doc := func(kids ...string) string { return element("Document", kids...) }
	p := func(kids ...string) string { return element("P", kids...) }
	h1 := element("H1")
	for _, tt := range []struct {
		name, kids, want string
		counts           rule.Counts
	}{
		{"same siblings", doc(p(h1, h1, h1)), "warn heading-in-line@/Document/P/H1 heading-in-line@/Document/P/H1[2] heading-in-line@/Document/P/H1[3]", rule.Counts{Warned: 3}},
		{"moved out", doc(h1, h1, h1, p()), "pass", rule.Counts{Passed: 3}},
		{"two mistakes", doc(p(h1), element("L", h1), h1), "fail heading-in-line@/Document/P/H1 parent-not-suitable@/Document/L/H1", rule.Counts{Passed: 1, Warned: 1, Failed: 1}},
		{"mapped to the type", doc(p(element("Head"))), "warn heading-in-line@/Document/P/Head", rule.Counts{Warned: 1}},
		{"standard type mapped away", doc(p(element("H6"))), none, rule.Counts{}},
		// A heading from H7 up keeps its level, also when the role map names a lower one.
		{"deep heading mapped to the type", doc(p(element("H8"))), none, rule.Counts{}},
		{"mapped parent", doc(element("Para", h1)), "warn heading-in-line@/Document/Para/H1", rule.Counts{Warned: 1}},
		{"private", doc(element("Private", p(h1))), none, rule.Counts{}},
		{"no standard type", doc(element("Mine", h1)), none, rule.Counts{}},
		{"unknown beside a mistake", doc(p(h1), "<< /K [<< /S /H1 >>] >>"), "warn heading-in-line@/Document/P/H1 type-missing@/Document/#", rule.Counts{Warned: 1}},
		{"mistake beside an unknown parent", doc(element(placed("Span", "Odd"), h1), element("L", h1)), "fail parent-placement-unknown@/Document/Span/H1 parent-not-suitable@/Document/L/H1", rule.Counts{Failed: 1}},
		{"unreadable root", "7 0 R", "undecided object-unreadable@", rule.Counts{}},
	} {
		roles, err := facts.Open(t.Context(), pdftest.Tagged("/RoleMap << /Head /H1 /H6 /P /H8 /H1 /Para /P >> /K ["+tt.kids+"]", []string{""}, "7 0 R"))
		if err != nil {
			t.Fatal(err)
		}
		check := H1
		if tt.name == "standard type mapped away" {
			check = H6
		}
		result, err := check(t.Context(), roles)
		if err != nil {
			t.Fatal(err)
		}
		complete(t, &result)
		if got := answer(result); got != tt.want || result.Counts != tt.counts {
			t.Errorf("%s: got %q %+v, want %q %+v", tt.name, got, result.Counts, tt.want, tt.counts)
		}
		ids := map[string]bool{}
		for _, f := range result.Findings {
			if ids[f.ID] {
				t.Errorf("%s: two findings with the ID %s", tt.name, f.ID)
			}
			ids[f.ID] = true
		}
	}
}

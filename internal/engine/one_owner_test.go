package engine

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// resultsOf runs every rule on the kids of a Document element.
func resultsOf(t *testing.T, kids string) map[string]rule.Result {
	t.Helper()
	doc, err := facts.Open(t.Context(), pdftest.Tagged("/K << /S /Document /K ["+kids+"] >>", []string{""}))
	if err != nil {
		t.Fatal(err)
	}
	results, err := Run(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]rule.Result{}
	for _, r := range results {
		byID[r.RuleID] = r
	}
	return byID
}

// failures runs every rule on the kids of a Document element and returns the failures of
// conformance rules that have a place, as rule, code and path.
func failures(t *testing.T, kids string) []string {
	t.Helper()
	doc, err := facts.Open(t.Context(), pdftest.Tagged("/K << /S /Document /K ["+kids+"] >>", []string{""}))
	if err != nil {
		t.Fatal(err)
	}
	results, err := Run(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	catalogue, err := rule.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	conformance := map[string]bool{}
	for _, def := range catalogue.Definitions() {
		conformance[def.ID] = def.Category == rule.Conformance
	}
	var found []string
	for _, r := range results {
		for _, f := range r.Findings {
			if f.Outcome == rule.OutcomeFail && conformance[r.RuleID] && f.Location.StructPath != "" {
				path := strings.TrimPrefix(strings.ReplaceAll(f.Location.StructPath, "[1]", ""), "/Document")
				found = append(found, fmt.Sprintf("%s:%s@%s", strings.TrimSuffix(r.RuleID, "-element-placement"), f.Code, path))
			}
		}
	}
	slices.Sort(found)
	return found
}

func el(name string, kids ...string) string {
	return "<< /S /" + name + " /K [" + strings.Join(kids, "") + "] >> "
}

// assemblyParts has the elements of ruby and warichu with the code of their own rule for
// one that is directly in a table.
var assemblyParts = []struct{ name, element, code string }{
	{"Ruby", el("Ruby", el("RB"), el("RT")), "parent-not-suitable"},
	{"Warichu", el("Warichu", el("WP"), el("WT"), el("WP")), "parent-not-suitable"},
	{"RB", el("RB"), "not-in-ruby"}, {"RT", el("RT"), "not-in-ruby"}, {"RP", el("RP"), "not-in-ruby"},
	{"WT", el("WT"), "not-in-warichu"}, {"WP", el("WP"), "not-in-warichu"},
}

// An element of ruby or warichu that is directly in a table, a row or a row group is one
// mistake, and the rule for that element has the finding. Other mistakes beside it keep
// theirs.
func TestOneRuleOwnsRubyAndWarichuInTables(t *testing.T) {
	td := el("TD")
	row := el("TR", td)
	for _, part := range assemblyParts {
		name, child := part.name, part.element
		own := strings.ToLower(name) + ":" + part.code + "@"
		for _, tt := range []struct {
			kids string
			want []string
		}{
			{el("Table", row, child), []string{own + "/Table/" + name}},
			{el("Table", el("TR", td, child)), []string{own + "/Table/TR/" + name}},
			{el("Table", el("TR", td, el("NonStruct", child))), []string{own + "/Table/TR/NonStruct/" + name}},
			{el("Table", el("THead", row, child), el("TBody", row)), []string{own + "/Table/THead/" + name}},
			{el("Table", el("TBody", row, child)), []string{own + "/Table/TBody/" + name}},
			{el("Table", el("TBody", row), el("TFoot", row, child)), []string{own + "/Table/TFoot/" + name}},

			{el("Table", child), []string{own + "/Table/" + name, "table:no-rows@/Table"}},
			{el("Table", el("Caption"), child), []string{own + "/Table/" + name, "table:no-rows@/Table"}},
			{el("Table", child, el("P")), []string{own + "/Table/" + name, "table:child-not-allowed@/Table/P"}},
			{el("Table", el("TR", td, child, el("P"))), []string{own + "/Table/TR/" + name, "tr:child-not-allowed@/Table/TR/P"}},
			{el("TR", child), []string{own + "/TR/" + name, "tr:not-in-table@/TR"}},
			{el("Table", el("THead", row), child), []string{own + "/Table/" + name, "thead:no-table-body@/Table/THead"}},
		} {
			slices.Sort(tt.want)
			if got := failures(t, tt.kids); !slices.Equal(got, tt.want) {
				t.Errorf("%s: got %q, want %q", tt.kids, got, tt.want)
			}
		}
	}
	// A mistake inside the element is another one.
	want := []string{"ruby:no-annotation-text@/Table/TR/Ruby", "ruby:parent-not-suitable@/Table/TR/Ruby"}
	if got := failures(t, el("Table", el("TR", td, el("Ruby", el("RB"))))); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// The same is true in a list item for the parts. A Ruby or Warichu suits the item as far as
// its own rule knows, so there the rule for the item has the finding.
func TestOneRuleOwnsRubyAndWarichuInListItems(t *testing.T) {
	for _, part := range assemblyParts {
		name, child := part.name, part.element
		own := strings.ToLower(name) + ":" + part.code + "@"
		if part.code == "parent-not-suitable" {
			own = "li:child-not-allowed@"
		}
		for _, tt := range []struct {
			kids string
			want []string
		}{
			{el("L", el("LI", child)), []string{own + "/L/LI/" + name}},
			{el("L", el("LI", el("Lbl"), child, el("LBody"))), []string{own + "/L/LI/" + name}},
			{el("L", el("LI", el("NonStruct", el("NonStruct", child)), el("LBody"))), []string{own + "/L/LI/NonStruct/NonStruct/" + name}},

			{el("L", el("LI", child, el("P"))), []string{own + "/L/LI/" + name, "li:child-not-allowed@/L/LI/P"}},
			{el("L", el("LI", child, child)), []string{own + "/L/LI/" + name, own + "/L/LI/" + name + "[2]"}},
			{el("LI", child), []string{own + "/LI/" + name, "li:not-in-list@/LI"}},
		} {
			slices.Sort(tt.want)
			if got := failures(t, tt.kids); !slices.Equal(got, tt.want) {
				t.Errorf("%s: got %q, want %q", tt.kids, got, tt.want)
			}
		}
	}
	for _, tt := range []struct {
		kids string
		want []string
	}{
		// A mistake inside the wrapper is another one.
		{el("L", el("LI", el("Ruby", el("RB")))), []string{"li:child-not-allowed@/L/LI/Ruby", "ruby:no-annotation-text@/L/LI/Ruby"}},
		{el("L", el("LI", el("Warichu", el("WT")))), []string{"li:child-not-allowed@/L/LI/Warichu", "wt:not-between-punctuation@/L/LI/Warichu/WT"}},
		// In the body, only the part is wrong.
		{el("L", el("LI", el("LBody", el("Ruby", el("RB"), el("RT")), el("RB")))), []string{"rb:not-in-ruby@/L/LI/LBody/RB"}},
	} {
		if got := failures(t, tt.kids); !slices.Equal(got, tt.want) {
			t.Errorf("%s: got %q, want %q", tt.kids, got, tt.want)
		}
	}
}

// Where a conformance rule fails a paragraph, grouping or inline element or a heading, the
// advice about its place says nothing. In a list and in a warichu no conformance rule fails it.
func TestOneRuleOwnsGroupingAndInlineElements(t *testing.T) {
	row := el("TR", el("TD"))
	for _, name := range []string{"P", "Art", "BlockQuote", "Div", "Sect", "BibEntry", "Code", "Note", "Quote", "Reference", "Span", "Index", "H", "H1", "H2", "H3", "H4", "H5", "H6", "Annot", "Form", "Link"} {
		id := strings.ToLower(name) + "-element-placement"
		child := el(name)
		for _, tt := range []struct{ kids, owner, path string }{
			{el("Table", row, child), "table", "/Table"},
			{el("Table", el("TR", el("TD"), child)), "tr", "/Table/TR"},
			{el("Table", el("THead", row, child), el("TBody", row)), "thead", "/Table/THead"},
			{el("Table", el("TBody", row, child)), "tbody", "/Table/TBody"},
			{el("Table", el("TBody", row), el("TFoot", row, child)), "tfoot", "/Table/TFoot"},
			{el("TOC", child), "toc", "/TOC"},
			{el("L", el("LI", child)), "li", "/L/LI"},
			{el("Ruby", el("RB"), el("RT"), child), "ruby", "/Ruby"},
			{el("L", child), "", "/L"},
		} {
			path := tt.path + "/" + name
			var want []string
			if tt.owner != "" {
				want = []string{tt.owner + ":child-not-allowed@" + path}
			}
			var at []string // the conformance failures of the child
			for _, failure := range failures(t, tt.kids) {
				// A heading level or a missing note ID is another mistake than the place.
				if strings.HasSuffix(failure, "@"+path) && !strings.HasPrefix(failure, "first-numbered-heading-h1:") && !strings.HasPrefix(failure, "note-id:") {
					at = append(at, failure)
				}
			}
			if !slices.Equal(at, want) {
				t.Errorf("%s: conformance says %q, want %q", tt.kids, at, want)
			}
			result := resultsOf(t, tt.kids)[id]
			switch {
			case tt.owner != "" && (len(result.Findings) != 0 || result.Outcome != rule.OutcomeNotApplicable):
				t.Errorf("%s: %s says %s with %+v beside its owner", tt.kids, id, result.Outcome, result.Findings)
			case tt.owner == "" && (len(result.Findings) != 1 || !strings.HasSuffix(strings.ReplaceAll(result.Findings[0].Location.StructPath, "[1]", ""), path)):
				t.Errorf("%s: %s says %+v", tt.kids, id, result.Findings)
			}
		}
	}
}

// Each Span in a row is a mistake of its own, which the rule for the row finds. In a
// cell, none is left.
func TestEverySpanInARowHasOneOwner(t *testing.T) {
	const span, row = "span-element-placement", "tr-element-placement"
	spans := el("Span") + el("Span") + el("Span")
	kids := el("Table", el("TR", el("TD"), spans))
	want := []string{
		"tr:child-not-allowed@/Table/TR/Span",
		"tr:child-not-allowed@/Table/TR/Span[2]",
		"tr:child-not-allowed@/Table/TR/Span[3]",
	}
	if got := failures(t, kids); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	results := resultsOf(t, kids)
	if r := results[row]; r.Counts.Failed != 3 || len(r.Findings) != 3 {
		t.Errorf("%s: %+v %+v", row, r.Counts, r.Findings)
	}
	if r := results[span]; r.Outcome != rule.OutcomeNotApplicable || r.Counts != (rule.Counts{}) || len(r.Findings) != 0 {
		t.Errorf("%s: %+v", span, r)
	}
	repaired := el("Table", el("TR", el("TD", spans)))
	if got := failures(t, repaired); len(got) != 0 {
		t.Errorf("repaired: %q", got)
	}
	if r := resultsOf(t, repaired)[span]; r.Counts != (rule.Counts{Passed: 3}) || len(r.Findings) != 0 {
		t.Errorf("repaired: %+v", r)
	}
}

// A P directly in a list or a warichu is certain advice, although the conformance rules
// for those two cannot decide whether it may be there.
func TestParagraphAdviceBesideUndecidedConformance(t *testing.T) {
	for _, tt := range []struct {
		kids, owner string
		advice      rule.Outcome
	}{
		{el("L", el("P")), "l-element-placement", rule.OutcomeFail},
		{el("P", el("Warichu", el("P"))), "warichu-element-placement", rule.OutcomeWarn},
	} {
		results := resultsOf(t, tt.kids)
		if r := results[tt.owner]; r.Outcome != rule.OutcomeUndecided {
			t.Errorf("%s: %s says %s", tt.kids, tt.owner, r.Outcome)
		}
		if r := results["p-element-placement"]; r.Outcome != tt.advice || len(r.Findings) != 1 {
			t.Errorf("%s: advice says %s with %+v", tt.kids, r.Outcome, r.Findings)
		}
	}
}

// Document and Part yield to conformance rules that already fail them in the same
// container, while Private is ignored by conformance rules and reports its own placement
// in HoldsOnlyParts containers with zero duplicate conformance findings.
func TestOneRuleOwnsDocumentPartAndPrivate(t *testing.T) {
	row := el("TR", el("TD"))
	containers := func(child string) []struct{ kids, owner, path string } {
		return []struct{ kids, owner, path string }{
			{el("Table", row, child), "table", "/Table"},
			{el("Table", el("TR", el("TD"), child)), "tr", "/Table/TR"},
			{el("Table", el("THead", row, child), el("TBody", row)), "thead", "/Table/THead"},
			{el("Table", el("TBody", row, child)), "tbody", "/Table/TBody"},
			{el("Table", el("TBody", row), el("TFoot", row, child)), "tfoot", "/Table/TFoot"},
			{el("TOC", child), "toc", "/TOC"},
			{el("L", el("LI", child)), "li", "/L/LI"},
			{el("Ruby", el("RB"), el("RT"), child), "ruby", "/Ruby"},
			{el("L", child), "", "/L"},
			{el("P", el("Warichu", child)), "", "/P/Warichu"},
		}
	}

	for _, spec := range []struct {
		name, id       string
		inL, inWarichu rule.Outcome
	}{
		{"Document", "document-structure-root", rule.OutcomeWarn, rule.OutcomeWarn},
		{"Part", "part-element-placement", rule.OutcomeFail, rule.OutcomeWarn},
	} {
		for _, tt := range containers(el(spec.name)) {
			path := tt.path + "/" + spec.name
			var want []string
			if tt.owner != "" {
				want = []string{tt.owner + ":child-not-allowed@" + path}
			}
			var at []string
			for _, failure := range failures(t, tt.kids) {
				if strings.HasSuffix(failure, "@"+path) {
					at = append(at, failure)
				}
			}
			if !slices.Equal(at, want) {
				t.Errorf("%s in %s: conformance says %q, want %q", spec.name, tt.path, at, want)
			}
			res := resultsOf(t, tt.kids)[spec.id]
			var childFindings []rule.Finding
			for _, f := range res.Findings {
				if strings.TrimPrefix(strings.ReplaceAll(f.Location.StructPath, "[1]", ""), "/Document") == path {
					childFindings = append(childFindings, f)
				}
			}
			switch {
			case tt.owner != "" && len(childFindings) != 0:
				t.Errorf("%s in %s: %s duplicated owner %s with %+v", spec.name, tt.path, spec.id, tt.owner, childFindings)
			case tt.path == "/L" && (len(childFindings) != 1 || childFindings[0].Outcome != spec.inL):
				t.Errorf("%s in L: got %+v", spec.name, childFindings)
			case tt.path == "/P/Warichu" && (len(childFindings) != 1 || childFindings[0].Outcome != spec.inWarichu):
				t.Errorf("%s in Warichu: got %+v", spec.name, childFindings)
			}
		}
	}

	// Private: no conformance rule fails Private; Private fails in all 9 HoldsOnlyParts containers and passes in LI.
	for _, tt := range containers(el("Private")) {
		path := tt.path + "/Private"
		for _, failure := range failures(t, tt.kids) {
			if strings.HasSuffix(failure, "@"+path) {
				t.Errorf("Private in %s: unexpected conformance failure %q", tt.path, failure)
			}
		}
		res := resultsOf(t, tt.kids)["private-element-placement"]
		if tt.path == "/L/LI" {
			if res.Outcome != rule.OutcomePass || len(res.Findings) != 0 {
				t.Errorf("Private in LI: got %s %+v", res.Outcome, res.Findings)
			}
			continue
		}
		if res.Outcome != rule.OutcomeFail || len(res.Findings) != 1 ||
			strings.TrimPrefix(strings.ReplaceAll(res.Findings[0].Location.StructPath, "[1]", ""), "/Document") != path {
			t.Errorf("Private in %s: got %s %+v", tt.path, res.Outcome, res.Findings)
		}
	}
}

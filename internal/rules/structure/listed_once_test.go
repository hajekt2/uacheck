package structure

import (
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func TestStructureElementsListedOnce(t *testing.T) {
	// The page is object 5, a group 7, and two paragraphs with content 8 and 9.
	const (
		text  = "/P << /MCID 0 >> BDC BT /F 12 Tf 20 100 Td (One) Tj ET EMC /P << /MCID 1 >> BDC BT /F 12 Tf 20 80 Td (Two) Tj ET EMC /P << /MCID 2 >> BDC EMC /Figure << /MCID 3 >> BDC 20 20 40 40 re f EMC"
		first = "<< /S /P /P 7 0 R /Pg 5 0 R /K 0 >>"
		other = "<< /S /P /P 7 0 R /Pg 5 0 R /K 1 >>"
	)
	sect := func(kids string) string { return "<< /S /Sect /P 3 0 R /K " + kids + " >>" }
	for _, tt := range []struct {
		name    string
		root    string
		objects []string
		want    string
		counts  rule.Counts
		message string
	}{
		{"once", "/K 7 0 R", []string{sect("[8 0 R 9 0 R]"), first, other}, "", rule.Counts{Passed: 3}, ""},
		{"twice in one parent", "/K 7 0 R", []string{sect("[8 0 R 9 0 R 8 0 R]"), first, other}, "warn:element-listed-again", rule.Counts{Passed: 2, Warned: 1}, "because its parent lists it more than once"},
		{"three times in one parent", "/K 7 0 R", []string{sect("[8 0 R 8 0 R 8 0 R 9 0 R]"), first, other}, "warn:element-listed-again", rule.Counts{Passed: 2, Warned: 1}, "because its parent lists it more than once"},
		{"in two parents", "/K [7 0 R 10 0 R]", []string{sect("[8 0 R]"), first, other, sect("[9 0 R 8 0 R]")}, "warn:element-listed-again", rule.Counts{Passed: 3, Warned: 1}, "listed in more than one place"},
		{"one list for two parents", "/K [7 0 R 10 0 R]", []string{sect("11 0 R"), first, other, sect("11 0 R"), "[8 0 R]"}, "warn:element-listed-again", rule.Counts{Passed: 2, Warned: 1}, "listed in more than one place"},
		{"a whole group", "/K [7 0 R 7 0 R]", []string{sect("[8 0 R 9 0 R]"), first, other}, "warn:element-listed-again", rule.Counts{Passed: 2, Warned: 1}, "its parent lists it more than once"},
		{"without content", "/K 7 0 R", []string{sect("[8 0 R 9 0 R 8 0 R]"), "<< /S /P /P 7 0 R >>", other}, "", rule.Counts{Passed: 3}, ""},
		{"again in a Private element", "/K [7 0 R 10 0 R]", []string{sect("[8 0 R 9 0 R]"), first, other, "<< /S /Private /P 3 0 R /K 8 0 R >>"}, "", rule.Counts{Passed: 4}, ""},
		{"a Private element twice", "/K 7 0 R", []string{sect("[8 0 R 9 0 R 8 0 R]"), "<< /S /Private /P 7 0 R /Pg 5 0 R /K 0 >>", other}, "", rule.Counts{Passed: 3}, ""},
		{"a role that is Private twice", "/RoleMap << /Own /Private >> /K 7 0 R", []string{sect("[8 0 R 9 0 R 8 0 R]"), "<< /S /Own /P 7 0 R /Pg 5 0 R /K 0 >>", other}, "", rule.Counts{Passed: 3}, ""},
		{"a group with only a Private element", "/K [7 0 R 7 0 R]", []string{sect("8 0 R"), "<< /S /Private /P 7 0 R /K 9 0 R >>", other}, "", rule.Counts{Passed: 2}, ""},
		{"with an empty sequence", "/K 7 0 R", []string{sect("[8 0 R 9 0 R 8 0 R]"), "<< /S /P /P 7 0 R /Pg 5 0 R /K 2 >>", other}, "", rule.Counts{Passed: 3}, ""},
		{"with a reference to nothing", "/K 7 0 R", []string{sect("[8 0 R 9 0 R 8 0 R]"), "<< /S /P /P 7 0 R /Pg 5 0 R /K 999 >>", other}, "", rule.Counts{Passed: 3}, ""},
		{"a drawing", "/K 7 0 R", []string{sect("[8 0 R 9 0 R 8 0 R]"), "<< /S /Figure /P 7 0 R /Pg 5 0 R /K 3 >>", other}, "warn:element-listed-again", rule.Counts{Passed: 2, Warned: 1}, ""},
		{"a loop through a list", "/K 7 0 R", []string{sect("10 0 R"), "<< /S /P /P 7 0 R /Pg 5 0 R /K [0 10 0 R] >>", other, "[8 0 R]"}, "", rule.Counts{Passed: 2}, ""},
		{"a loop", "/K 7 0 R", []string{sect("[8 0 R]"), "<< /S /P /P 7 0 R /Pg 5 0 R /K [0 7 0 R] >>", other}, "", rule.Counts{Passed: 2}, ""},
		{"no elements", "/K []", nil, "", rule.Counts{}, ""},
		{"a part cannot be read", "/K 7 0 R", []string{sect("[8 0 R] /K [9 0 R]"), first, other}, "undecided:duplicate-key", rule.Counts{Passed: 1}, ""},
	} {
		data := pdftest.Tagged(tt.root, []string{text}, tt.objects...)
		res := runIntegrityRule(t, listedOnce(t), data)
		if got := strings.Join(findingCodes(res), " "); got != tt.want || res.Counts != tt.counts {
			t.Errorf("%s: got %s %q %+v, want %q %+v", tt.name, res.Outcome, got, res.Counts, tt.want, tt.counts)
		}
		if tt.message != "" && !strings.Contains(res.Findings[0].Message, tt.message) {
			t.Errorf("%s: %s", tt.name, res.Findings[0].Message)
		}
	}
	untagged := pdftest.Serialize([]string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 9 9] >>"})
	if res := runIntegrityRule(t, listedOnce(t), untagged); res.Outcome != rule.OutcomeNotApplicable {
		t.Errorf("without a structure tree: %s", res.Outcome)
	}
}

// listedOnce runs the rule and names it in the findings, as the engine does.
func listedOnce(t *testing.T) func(*facts.Document) (rule.Result, error) {
	return func(doc *facts.Document) (rule.Result, error) {
		res, err := StructureElementsListedOnce(t.Context(), doc)
		for i := range res.Findings {
			res.Findings[i].RuleID = res.RuleID
		}
		return res, err
	}
}

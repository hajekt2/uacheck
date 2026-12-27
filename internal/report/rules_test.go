package report

import (
	"io"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/rule"
)

func textOf(t *testing.T, v interface{ WriteText(io.Writer) error }) string {
	t.Helper()
	var b strings.Builder
	if err := v.WriteText(&b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestTextOfFinding(t *testing.T) {
	file := build(t, "broken.pdf", Options{}, failing(t)...)
	id := file.Findings[0].ID
	found, err := file.Show(id, "")
	if err != nil {
		t.Fatal(err)
	}
	want := `broken.pdf: FAIL - 2 conformance rules failed, 1 could not decide everything; advice from 1 rule

FAILED
  Figure has alternative text (ISO 14289-1:2014 7.3): 2 items [figure-alternative-text]
    - page 1, /Document[1]/Figure[1], under "Sales": Figure has no alternative text. [` + id + `]
    Fix: Add alternative text that says what the figure shows, or mark a purely decorative image as an artifact.
    Meaning: Every Figure element has alternative text (Alt) or replacement text (ActualText). An entry that is empty, or holds only white space or invisible characters, does not count. Whether the text describes the figure is not checked.
    Evidence:
`
	got := textOf(t, found)
	if !strings.HasPrefix(got, want) || !strings.Contains(got, "\n      - object 15 0 R (in this file only)\n") ||
		!strings.HasSuffix(got, "\n    Rule figure-alternative-text in this file: fail (1 passed, 0 warned, 2 failed)\n") {
		t.Errorf("got\n%s", got)
	}
	absent, err := file.Show("000000000000", "text-maps-to-unicode")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"\nNOT FOUND: 000000000000\n    Note: No such finding.", ruleIsOpen, "\n    Rule text-maps-to-unicode in this file: undecided (3 passed, 0 warned, 0 failed)\n"} {
		if got := textOf(t, absent); !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
}

// Every rule can be explained, and the list has each rule and each condition once.
func TestRules(t *testing.T) {
	catalogue := builtin(t)
	list := ListRules(catalogue)
	text := textOf(t, list)
	stated := map[string]bool{}
	for i, def := range catalogue.Definitions() {
		e, ok := Explain(catalogue, def.ID)
		if !ok || e.RuleID != def.ID || len(e.ConditionDetails) != len(def.Conditions) || list.Rules[i].RuleID != def.ID {
			t.Errorf("%s: %+v", def.ID, e)
		}
		if err := CheckSchema(t, "#/$defs/explanation", e); err != nil {
			t.Error(err)
		}
		about := textOf(t, e)
		for _, want := range append(slices.Clone(def.Conditions), def.Title, "Meaning: "+def.Description, "If undecided: Check this point by hand.", "Fix: "+def.Remediation, def.Clause) {
			if !strings.Contains(about, want) {
				t.Errorf("no %q in\n%s", want, about)
			}
		}
		if strings.Contains(about, "Conformance rule") != (def.Category == rule.Conformance) || strings.Contains(about, "Quality rule") != (def.Category == rule.Quality) {
			t.Errorf("wrong category:\n%s", about)
		}
		line := slices.IndexFunc(strings.Split(text, "\n"), func(line string) bool {
			fields := strings.Fields(line)
			return len(fields) > 2 && fields[0] == string(def.Category) && fields[1] == def.ID
		})
		if line < 0 {
			t.Errorf("%s is not listed", def.ID)
		}
		for _, id := range def.Conditions {
			stated[id] = true
		}
	}
	for _, c := range list.NotChecked {
		if stated[c.ID] || !strings.Contains(text, "\n  "+c.ID+"  "+c.Title+" (ISO 14289-1:2014 ") {
			t.Errorf("condition %s: tested %t", c.ID, stated[c.ID])
		}
	}
	if len(stated)+len(list.NotChecked) != rule.MachineConditionCount() || len(list.Rules) != len(catalogue.Definitions()) {
		t.Errorf("%d rules, %d conditions with and %d without a rule", len(list.Rules), len(stated), len(list.NotChecked))
	}
	for _, def := range standIns {
		if e, ok := Explain(catalogue, def.ID); !ok || e.Description == "" || e.WhenUndecided != "" {
			t.Errorf("%s: %+v", def.ID, e)
		}
	}
	if _, ok := Explain(catalogue, "absent"); ok {
		t.Error("explains a rule that does not exist")
	}
}

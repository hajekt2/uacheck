package engine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules/figures"
)

// numbered is a target of its own for each number. It counts how often one is located.
type numbered struct {
	n       int
	located *int
}

func (t numbered) Locate(context.Context) (rule.Location, rule.Identity, error) {
	*t.located++
	return rule.Location{On: rule.OnPage, Page: t.n}, rule.Identity{Type: "page", Content: fmt.Sprint(t.n), N: 1}, nil
}

// numberedFindings returns n findings of each outcome, one outcome after the other in turn.
func numberedFindings(id string, n int, located *int, outcomes ...rule.Outcome) []rule.Finding {
	var list []rule.Finding
	for i := range n {
		for _, outcome := range outcomes {
			list = append(list, rule.Finding{RuleID: id, Outcome: outcome, Code: "seen-" + string(outcome), Message: "Seen.", Target: numbered{i + 1, located}})
		}
	}
	return list
}

func TestManyFindings(t *testing.T) {
	const count = 10
	for _, ruleErr := range []error{nil, errors.New("broken")} {
		for _, limit := range []int{1, count - 1, count, 3 * count} {
			located := 0
			got, err := runRule(t.Context(), Rule{ID: "sample", Run: func(context.Context, *facts.Document) (rule.Result, error) {
				r := sample(rule.OutcomeFail, 4, count, count, numberedFindings("sample", count, &located, rule.OutcomeWarn, rule.OutcomeFail, rule.OutcomeUndecided)...)
				r.Drop(rule.OutcomeUndecided, 7) // by the rule itself
				return r, ruleErr
			}}, nil, limit)
			if err != nil {
				t.Fatal(err)
			}
			if err := got.Validate(); err != nil {
				t.Errorf("limit %d: %v", limit, err)
			}
			if got.Outcome != rule.OutcomeFail || got.Counts != (rule.Counts{Passed: 4, Warned: count, Failed: count}) {
				t.Errorf("limit %d changed the answer to %s %+v", limit, got.Outcome, got.Counts)
			}
			want := map[rule.Outcome]int{rule.OutcomeUndecided: 7}
			if limit < count {
				want = map[rule.Outcome]int{rule.OutcomeWarn: count - limit, rule.OutcomeFail: count - limit, rule.OutcomeUndecided: count - limit + 7}
			}
			if !maps.Equal(got.Dropped, want) {
				t.Errorf("limit %d, error %v: dropped %v, want %v", limit, ruleErr, got.Dropped, want)
			}
			kept := map[rule.Outcome]int{}
			for _, f := range got.Findings {
				if f.Outcome == rule.OutcomeError { // of the engine
					continue
				}
				if kept[f.Outcome]++; f.Location.Page != kept[f.Outcome] {
					t.Errorf("limit %d: %s finding %d is that of page %d", limit, f.Outcome, kept[f.Outcome], f.Location.Page)
				}
			}
			if n := min(limit, count); kept[rule.OutcomeWarn] != n || kept[rule.OutcomeFail] != n || kept[rule.OutcomeUndecided] != n || located != 3*n {
				t.Errorf("limit %d: kept %v, located %d", limit, kept, located)
			}
		}
	}
}

// A document has a limit too, but every rule can name some places.
func TestManyFindingsInManyRules(t *testing.T) {
	const rulesInRun, count = 8, MaxFindings + 1
	var defs []rule.Definition
	var list []Rule
	located := 0
	for i := range rulesInRun {
		id := fmt.Sprintf("rule-%d", i)
		defs = append(defs, rule.Definition{ID: id, Category: rule.Conformance})
		list = append(list, Rule{ID: id, Run: func(context.Context, *facts.Document) (rule.Result, error) {
			return rule.Result{RuleID: id, Outcome: rule.OutcomeFail, Counts: rule.Counts{Failed: count}, Findings: numberedFindings(id, count, &located, rule.OutcomeFail)}, nil
		}})
	}
	results, err := run(t.Context(), defs, list, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range results {
		want := MaxFindings
		if i*MaxFindings >= enoughFindings {
			want = fewFindings
		}
		if len(r.Findings) != want || r.Dropped[rule.OutcomeFail] != count-want || r.Counts.Failed != count {
			t.Errorf("%s: %d findings, dropped %v, %+v", r.RuleID, len(r.Findings), r.Dropped, r.Counts)
		}
	}
}

// deepTarget has the longest path a location can hold.
type deepTarget struct{ numbered }

func (t deepTarget) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	_, identity, err := t.numbered.Locate(ctx)
	return rule.Location{On: rule.OnElement, StructPath: "/" + strings.Repeat("\U0001F600", rule.MaxStructPath-4) + "[1]"}, identity, err
}

// Long places fill the output of a worker before there are many findings.
func TestManyBytesInManyRules(t *testing.T) {
	const rulesInRun, count = 5, 6000 // 24 MB for each rule
	var defs []rule.Definition
	var list []Rule
	located := 0
	for i := range rulesInRun {
		id := fmt.Sprintf("rule-%d", i)
		defs = append(defs, rule.Definition{ID: id, Category: rule.Conformance})
		list = append(list, Rule{ID: id, Run: func(context.Context, *facts.Document) (rule.Result, error) {
			found := numberedFindings(id, count, &located, rule.OutcomeFail)
			for i := range found {
				found[i].Target = deepTarget{found[i].Target.(numbered)}
			}
			return rule.Result{RuleID: id, Outcome: rule.OutcomeFail, Counts: rule.Counts{Failed: count}, Findings: found}, nil
		}})
	}
	results, err := run(t.Context(), defs, list, nil)
	if err != nil {
		t.Fatal(err)
	}
	size := 0
	for i, r := range results {
		want := count
		if i >= 2 { // The third would pass the limit.
			want = fewFindings
		}
		if len(r.Findings) != want || r.Dropped[rule.OutcomeFail] != count-want || r.Counts.Failed != count {
			t.Errorf("%s: %d findings, dropped %v, %+v", r.RuleID, len(r.Findings), r.Dropped, r.Counts)
		}
		if err := r.Validate(); err != nil {
			t.Error(err)
		}
		size += jsonBytes(r)
	}
	if size > enoughBytes {
		t.Errorf("results take %d bytes", size)
	}
	// Only the rule that passes the limit does the work for findings it then drops.
	if want := 3*count + 2*fewFindings; located != want {
		t.Errorf("located %d findings, want %d", located, want)
	}
}

// Results that take exactly enoughBytes are kept whole, one byte more is too much.
func TestExactlyEnoughBytes(t *testing.T) {
	const count = 150
	outcomes := []rule.Outcome{rule.OutcomeFail, rule.OutcomeUndecided}
	located, long := 0, strings.Repeat("x", enoughBytes/(2*count)-1000)
	// kept runs a rule with long findings and one with short ones after it.
	kept := func(extra int) []rule.Result {
		var defs []rule.Definition
		var list []Rule
		for _, id := range []string{"long", "short"} {
			found := numberedFindings(id, count, &located, outcomes...)
			for i := range found {
				if id == "long" {
					found[i].Message = long
				}
			}
			if id == "long" {
				found[0].Message += strings.Repeat("x", extra)
			}
			defs = append(defs, rule.Definition{ID: id, Category: rule.Conformance})
			list = append(list, Rule{ID: id, Run: func(context.Context, *facts.Document) (rule.Result, error) {
				return rule.Result{RuleID: id, Outcome: rule.OutcomeFail, Counts: rule.Counts{Failed: count}, Findings: found}, nil
			}})
		}
		results, err := run(t.Context(), defs, list, nil)
		if err != nil {
			t.Fatal(err)
		}
		return results
	}
	missing := enoughBytes - jsonBytes(kept(0)[0])
	for extra, want := range map[int][2]int{missing: {count, fewFindings}, missing + 1: {fewFindings, fewFindings}} {
		for i, r := range kept(extra) {
			n := map[rule.Outcome]int{}
			for _, f := range r.Findings {
				n[f.Outcome]++
			}
			for _, outcome := range outcomes {
				if n[outcome] != want[i] || r.Dropped[outcome] != count-want[i] || r.Counts.Failed != count {
					t.Errorf("%d bytes over, rule %s: %d findings with %s, dropped %v, %+v", extra-missing, r.RuleID, n[outcome], outcome, r.Dropped, r.Counts)
				}
			}
		}
	}
}

// Elements that are alike say so, also when the finding of the other is dropped.
func TestDroppedTwin(t *testing.T) {
	const figure = "<< /S /Figure /Pg 5 0 R /K %d >> "
	doc, err := facts.Open(t.Context(), pdftest.Tagged("/K ["+fmt.Sprintf(strings.Repeat(figure, 3), 0, 1, 2)+"]", []string{
		"/P << /MCID 0 >> BDC BT /F 9 Tf (Costs) Tj ET EMC /P << /MCID 1 >> BDC BT /F 9 Tf (Sales) Tj ET EMC /P << /MCID 2 >> BDC BT /F 9 Tf (Sales) Tj ET EMC"}))
	if err != nil {
		t.Fatal(err)
	}
	r := Rule{"figure-alternative-text", figures.AlternativeText}
	all, err := runRule(t.Context(), r, doc, 3)
	if err != nil {
		t.Fatal(err)
	}
	cut, err := runRule(t.Context(), r, doc, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Findings) != 3 || len(cut.Findings) != 2 || cut.Dropped[rule.OutcomeFail] != 1 {
		t.Fatalf("got %+v and %+v", all, cut)
	}
	for i, mayMove := range []bool{false, true} {
		if a, b := all.Findings[i], cut.Findings[i]; a.ID != b.ID || a.IDMayMove != mayMove || b.IDMayMove != mayMove {
			t.Errorf("finding %d: %s %v, after a cut %s %v", i, a.ID, a.IDMayMove, b.ID, b.IDMayMove)
		}
	}
}

// The limit changes the length of the list and nothing else, whatever a rule got wrong.
func TestLimitKeepsTheVerdict(t *testing.T) {
	const fail, warn = rule.OutcomeFail, rule.OutcomeWarn
	defs := []rule.Definition{{ID: "sample", Category: rule.Conformance}}
	located := 0
	// compare returns the result without a limit and whether a limit cut something.
	compare := func(name string, reported rule.Result, ruleErr error) (whole rule.Result, cut bool) {
		for i := range reported.Findings {
			if reported.Findings[i].Target != nil {
				reported.Findings[i].Target = numbered{i + 1, &located}
			}
		}
		found := func(r rule.Result) map[rule.Outcome]int {
			n := maps.Clone(r.Dropped)
			if n == nil {
				n = map[rule.Outcome]int{}
			}
			for _, f := range r.Findings {
				n[f.Outcome]++
			}
			return n
		}
		for _, limit := range []int{MaxFindings, 2, 1} {
			got, err := runCopy(t, reported, ruleErr, limit)
			if err != nil {
				t.Fatal(err)
			}
			if err := got.Validate(); err != nil {
				t.Fatalf("%s, limit %d: %v", name, limit, err)
			}
			if limit == MaxFindings {
				whole = got
				continue
			}
			cut = cut || len(got.Findings) < len(whole.Findings)
			before, after := rule.Conclude(defs, []rule.Result{whole}), rule.Conclude(defs, []rule.Result{got})
			if before != after || got.Outcome != whole.Outcome || got.Counts != whole.Counts || !maps.Equal(found(got), found(whole)) {
				t.Fatalf("%s: %+v with the error %v\nlimit %d: %s %+v\nwithout: %s %+v", name, reported, ruleErr, limit, after, got, before, whole)
			}
		}
		return whole, cut
	}

	negative := sample(fail, 0, 0, 2, finding(fail, "bad"), finding(fail, "bad"))
	negative.Drop(fail, -1)
	silent, foreign := finding(warn, "odd"), finding(fail, "bad")
	silent.Message, foreign.RuleID = "", "other"
	for name, tt := range map[string]struct {
		reported rule.Result
		verdict  rule.Verdict
	}{
		"invalid finding":                     {sample(warn, 0, 2, 0, finding(warn, "odd"), silent), rule.VerdictIncomplete},
		"foreign finding":                     {sample(fail, 0, 0, 0, foreign, foreign), rule.VerdictFail},
		"negative number of dropped findings": {negative, rule.VerdictFail},
		"foreign findings only":               {sample(rule.OutcomePass, 1, 0, 0, foreign, foreign), rule.VerdictIncomplete},
	} {
		whole, _ := compare(name, tt.reported, nil)
		if got := rule.Conclude(defs, []rule.Result{whole}); got != tt.verdict {
			t.Errorf("%s: verdict %s, want %s", name, got, tt.verdict)
		}
	}

	r := rand.New(rand.NewPCG(3, 4))
	cuts, verdicts := map[bool]int{}, map[rule.Verdict]int{}
	for range 20000 {
		var reported rule.Result
		reported.RuleID = "sample"
		n := map[rule.Outcome]int{}
		// Most rules get nothing or one thing wrong, so most findings are right.
		sloppy := r.IntN(2) == 0
		for i := range r.IntN(8) {
			g := generateFinding(r, i)
			for !sloppy && !g.usable && r.IntN(8) > 0 {
				g = generateFinding(r, i)
			}
			reported.Findings = append(reported.Findings, g.finding)
			n[g.finding.Outcome]++
		}
		reported.Counts = rule.Counts{Passed: r.IntN(2), Warned: n[warn], Failed: n[fail]}
		switch {
		case r.IntN(5) == 0:
			reported.Counts.Failed = r.IntN(3) - 1
		case r.IntN(5) == 0:
			reported.Counts.Warned = r.IntN(3) - 1
		}
		for _, outcome := range []rule.Outcome{rule.OutcomeNotApplicable, rule.OutcomePass, rule.OutcomeUndecided, rule.OutcomeError, warn, fail} {
			if outcome == rule.OutcomeNotApplicable || outcome == rule.OutcomePass && reported.Counts.Passed > 0 || n[outcome] > 0 {
				reported.Outcome = outcome
			}
		}
		if r.IntN(10) == 0 {
			reported.Drop(rule.OutcomeUndecided, r.IntN(5)-2)
		}
		var ruleErr error
		if r.IntN(5) == 0 {
			ruleErr = errors.New("broken")
		}
		whole, cut := compare("random", reported, ruleErr)
		if cut {
			cuts[len(whole.Findings) > 0 && whole.Findings[0].Code == "rule-result-invalid"]++
			verdicts[rule.Conclude(defs, []rule.Result{whole})]++
		}
	}
	if cuts[true] < 1000 || cuts[false] < 1000 || len(verdicts) != 3 {
		t.Errorf("shortened: broken or not %v, verdicts %v: too few to prove anything", cuts, verdicts)
	}
}

// runCopy runs a rule that returns a copy of the result.
func runCopy(t *testing.T, reported rule.Result, ruleErr error, limit int) (rule.Result, error) {
	return runRule(t.Context(), Rule{ID: "sample", Run: func(context.Context, *facts.Document) (rule.Result, error) {
		returned := reported
		returned.Findings, returned.Dropped = slices.Clone(reported.Findings), maps.Clone(reported.Dropped)
		return returned, ruleErr
	}}, nil, limit)
}

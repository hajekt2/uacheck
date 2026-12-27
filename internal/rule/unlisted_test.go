package rule

import "testing"

func TestUnlistedItems(t *testing.T) {
	stopped := Result{RuleID: "sample-rule", Outcome: OutcomeFail, Counts: Counts{Warned: 2, Failed: 3}, Findings: findings(OutcomeError)}
	list := stopped.UnlistedItems()
	if len(list) != 2 || list[0].Outcome != OutcomeFail || list[1].Outcome != OutcomeWarn || list[0].ID == list[1].ID {
		t.Fatalf("got %+v", list)
	}
	for _, f := range list {
		if !reservedCode(f.Code) || !f.IDMayMove || !findingIDPattern.MatchString(f.ID) || f.Location.validate() != nil {
			t.Errorf("incomplete finding %+v", f)
		}
		stopped.Findings = append(stopped.Findings, f)
	}
	if list := stopped.UnlistedItems(); list != nil {
		t.Errorf("listed items are reported again: %+v", list)
	}
	if stopped.Validate() == nil {
		t.Error("a result may use the reserved codes")
	}

	// A rule that uses a reserved code fails in Complete, where the engine turns
	// the mistake into an error of this rule only.
	r := failing(DocumentTarget())
	r.Findings[0].Code = codeFailedNotListed
	if r.Complete(t.Context()) == nil {
		t.Error("Complete accepts a reserved code")
	}
}

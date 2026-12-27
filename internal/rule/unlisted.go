package rule

import "fmt"

// Codes of the findings that UnlistedItems makes. Validate rejects them in a
// result, because a finding of the rule could then get the same ID.
const (
	codeFailedNotListed = "failed-items-not-listed"
	codeWarnedNotListed = "warned-items-not-listed"
)

func reservedCode(code string) bool {
	return code == codeFailedNotListed || code == codeWarnedNotListed
}

// UnlistedItems returns a finding for failed or warned items that a rule only
// counted before it stopped with an error. Without it a report would show the
// error but not the failure. The findings are for a report, not for r.
func (r Result) UnlistedItems() []Finding {
	var list []Finding
	add := func(outcome Outcome, items int, code, verb string) {
		if items == 0 || r.has(outcome) {
			return
		}
		location := Location{On: OnUnknown, Why: "location-not-available"}
		identity := Identity{Type: string(OnUnknown), Content: location.Why, N: 1}
		list = append(list, Finding{
			ID: findingID(r.RuleID, code, location.On, identity), IDMayMove: true,
			RuleID: r.RuleID, Outcome: outcome, Code: code, Location: location,
			Message: fmt.Sprintf("Number of items that %s: %d. The rule does not say where they are.", verb, items),
		})
	}
	add(OutcomeFail, r.Counts.Failed, codeFailedNotListed, "failed")
	add(OutcomeWarn, r.Counts.Warned, codeWarnedNotListed, "need attention")
	return list
}

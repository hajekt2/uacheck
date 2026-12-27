package annotations

import (
	"context"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
)

// TabOrder implements ISO 14289-1, 7.18.3 (Matterhorn 28-008 and 28-009):
// every page on which there is an annotation shall contain in its page
// dictionary the Tabs entry, and its value shall be S. Tabs is not inheritable,
// and every annotation on the page triggers the requirement regardless of
// subtype or visibility.
func TabOrder(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	const id = "page-tab-order-follows-structure"
	tabs, err := doc.PageTabOrders(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	r := rule.Result{RuleID: id}
	for _, p := range tabs.Pages {
		target := rule.PageTarget(p.Page)
		switch p.HasAnnots {
		case facts.Absent:
			continue
		case facts.Unknown:
			r.Findings = append(r.Findings, rule.Finding{
				RuleID:  id,
				Outcome: rule.OutcomeUndecided,
				Code:    p.AnnotsWhy,
				Message: "The annotations of this page could not be read, so uacheck does not know whether this page requires a Tabs entry set to /S.",
				Target:  target,
			})
			continue
		}
		switch {
		case p.Tabs == facts.Unknown:
			r.Findings = append(r.Findings, rule.Finding{
				RuleID:  id,
				Outcome: rule.OutcomeUndecided,
				Code:    p.TabsWhy,
				Message: "The Tabs entry of this page could not be read, so uacheck does not know whether its tab order follows the structure tree.",
				Target:  target,
			})
		case p.Tabs == facts.Absent:
			r.Counts.Failed++
			r.Findings = append(r.Findings, rule.Finding{
				RuleID:  id,
				Outcome: rule.OutcomeFail,
				Code:    "tabs-missing",
				Message: "This page has annotations but no Tabs entry in its page dictionary. Set Tabs to /S on the page dictionary so tab order follows the structure tree.",
				Target:  target,
			})
		case p.TabsOverlong || p.TabsName != "S":
			r.Counts.Failed++
			f := rule.Finding{
				RuleID:  id,
				Outcome: rule.OutcomeFail,
				Code:    "tabs-not-structure",
				Message: "This page has annotations and sets Tabs to a value other than /S. Set Tabs to /S on the page dictionary so tab order follows the structure tree.",
				Target:  target,
			}
			if !p.TabsOverlong {
				f.Facts = map[string]any{"tabs": rule.EscapeName(p.TabsName)}
			}
			r.Findings = append(r.Findings, f)
		default:
			r.Counts.Passed++
		}
	}
	if tabs.PageTreeIncomplete {
		r.Findings = append(r.Findings, rule.Finding{
			RuleID:  id,
			Outcome: rule.OutcomeUndecided,
			Code:    "page-tree-incomplete",
			Message: "The document's page tree is incomplete or could not be read, so uacheck could not check every page for Tabs /S.",
			Target:  rule.DocumentTarget(),
		})
	}
	switch {
	case r.Counts.Failed > 0:
		r.Outcome = rule.OutcomeFail
	case len(r.Findings) > 0:
		r.Outcome = rule.OutcomeUndecided
	case r.Counts.Passed > 0:
		r.Outcome = rule.OutcomePass
	default:
		r.Outcome = rule.OutcomeNotApplicable
	}
	return r, nil
}

package annotations

import (
	"context"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// NoTrapNet implements ISO 14289-1, 7.18.2 (Matterhorn 28-007): a document
// shall not contain any TrapNet annotations. Hidden and off-page annotations
// are not exempt.
func NoTrapNet(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	list, err := doc.Annotations(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	incomplete, err := doc.PageTreeIncomplete(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	c, err := rules.Start(ctx, doc, "no-trapnet-annotations", rules.Alone, noElement)
	if err != nil {
		return rule.Result{}, err
	}
	if incomplete {
		c.Undecided(rule.DocumentTarget(), "page-tree-incomplete", "The document's page tree is incomplete or could not be read, so uacheck could not check annotations on every page.")
	}
	for _, a := range list {
		if a.Duplicate || unreadable(c, a) {
			continue
		}
		if a.Subtype == "TrapNet" {
			c.Fail(a, "trapnet-annotation", "This annotation has subtype TrapNet, which PDF/UA-1 does not allow.")
			continue
		}
		c.Pass()
	}
	return c.Decided()
}

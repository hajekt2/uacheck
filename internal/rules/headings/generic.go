package headings

import (
	"context"
	"fmt"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// OneGenericPerParent implements ISO 14289-1, 7.4.4: each node of the tree contains at
// most one child H. The root is a node too, and a NonStruct element is one of its
// own. The view is Alone because the kids of the H itself do not matter here. An H that
// is listed more than once is looked at below.
func OneGenericPerParent(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "one-generic-heading-per-parent", rules.Alone, rules.OfType("H"))
	if err != nil {
		return rule.Result{}, err
	}
	has := map[*facts.Element]bool{} // the parents with an H, nil for the root
	for _, e := range c.Elements {
		switch {
		case e.ListedAgain():
			c.Undecided(e, "parent-unknown", "The structure tree lists this heading in more than one place, so uacheck does not know where it belongs.")
		case has[e.Parent]:
			c.Fail(e, "second-heading", "The parent of this heading already has an H. It may contain only one.")
		case e.ListedTwice():
			has[e.Parent] = true
			c.Undecided(e, "heading-listed-twice", "The parent of this heading lists it more than once, so uacheck does not know whether it has a second H.")
		default:
			has[e.Parent] = true
			c.Pass()
		}
	}
	return c.Done()
}

// OneStyle implements ISO 14289-1, 7.4.4: a document is strongly or weakly
// structured, not both. Strong structure shows the level of a heading by nesting and
// uses H, weak structure uses H1 and up (ISO 32000-1, 14.8.4.3.5), so a document
// with both kinds fails. The clause also lets a strongly structured document use
// numbered headings, so one with numbered headings only passes, however it nests.
func OneStyle(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "one-heading-style-per-document", rules.Alone, (*facts.Element).IsHeading)
	if err != nil {
		return rule.Result{}, err
	}
	var generic, withNumber []*facts.Element
	for _, e := range c.Elements {
		if e.Type == "H" {
			generic = append(generic, e)
		} else {
			withNumber = append(withNumber, e)
		}
	}
	switch {
	case len(generic) == 0 && len(withNumber) == 0:
	case len(generic) == 0 || len(withNumber) == 0:
		c.Pass()
	default:
		rarer := generic
		if len(withNumber) < len(generic) {
			rarer = withNumber
		}
		message := fmt.Sprintf("The document mixes two kinds of headings: uacheck found %d with the type H and %d with a number, such as H1.", len(generic), len(withNumber))
		if len(generic) != len(withNumber) {
			message += " This is the first of the kind that it found less often."
		}
		c.Fail(rarer[0], "heading-styles-mixed", message)
		return c.Decided()
	}
	return c.Done()
}

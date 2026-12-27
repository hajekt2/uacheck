// Package headings checks headings, and what leads to them.
package headings

import (
	"context"
	"fmt"
	"math/big"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// FirstIsH1 implements ISO 14289-1, 7.4.2: if there are numbered headings, H1 is the
// first. What comes after the first one does not matter.
func FirstIsH1(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "first-numbered-heading-h1", rules.Alone, (*facts.Element).IsNumberedHeading)
	if err != nil {
		return rule.Result{}, err
	}
	if len(c.Elements) == 0 {
		return c.Done()
	}
	switch first := c.Elements[0]; {
	case !first.NumberedHeadingsKnownSince(nil):
		c.Undecided(first, "earlier-heading-unknown", "The structure tree is damaged or contradicts itself before this heading or at it, so uacheck does not know whether this is the first numbered heading.")
	case first.Type == "H1":
		c.Pass()
	default:
		c.Fail(first, "first-heading-not-h1", "The first numbered heading is "+first.Type+", not H1.")
	}
	return c.Decided()
}

// LevelsNotSkipped implements ISO 14289-1, 7.4.2: a heading is at most one level
// below the numbered heading before it in document order. Two headings with nothing
// unknown between them are always compared, and after an unknown place the
// comparison starts again. H1 and H2 skip nothing, whatever comes before them.
func LevelsNotSkipped(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "numbered-headings-do-not-skip-level", rules.Alone, (*facts.Element).IsNumberedHeading)
	if err != nil {
		return rule.Result{}, err
	}
	var before *facts.Element
	for _, e := range c.Elements {
		switch known := e.NumberedHeadingsKnownSince(before); {
		case e.Type == "H1", e.Type == "H2", known && before == nil: // FirstIsH1 judges the first one
			c.Pass()
		case !known:
			c.Undecided(e, "earlier-heading-unknown", "The structure tree is damaged or contradicts itself before this heading or at it, so uacheck does not know which heading comes before it and whether a level is skipped.")
		default:
			if missing := levelsBetween(before, e); missing == "" {
				c.Pass()
			} else {
				c.Fail(e, "level-skipped", fmt.Sprintf("%s follows %s; %s missing.", e.Type, before.Type, missing))
			}
		}
		before = e
	}
	return c.Done()
}

// levelsBetween names the levels that are skipped from one heading to the next, with
// the verb. It is empty when there are none.
func levelsBetween(before, e *facts.Element) string {
	one := big.NewInt(1)
	first, last := level(before), level(e)
	switch first.Add(first, one).Cmp(last.Sub(last, one)) {
	case -1:
		return fmt.Sprintf("H%s to H%s are", first, last)
	case 0:
		return fmt.Sprintf("H%s is", first)
	}
	return ""
}

func level(e *facts.Element) *big.Int {
	n, _ := new(big.Int).SetString(e.Type[1:], 10)
	return n
}

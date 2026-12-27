package structure

import (
	"context"
	"slices"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// StructureElementsListedOnce checks that the K entries lead to every structure element once.
// Each one belongs to one parent (ISO 32000-1:2008, 14.7.2, Table 323), and everything in an
// element that is listed again is read again. A loop belongs to StructureElementsWellFormed.
//
// The standards have no condition of their own for this, so it is a quality rule.
func StructureElementsListedOnce(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "structure-elements-listed-once", rules.Alone, nil)
	if err != nil {
		return rule.Result{}, err
	}
	again := func(e *facts.Element) bool { return (e.ListedTwice() || e.ListedAgain()) && !e.ListedInItself() }
	var shows map[*facts.Element]bool
	if slices.ContainsFunc(c.Elements, again) {
		if shows, err = shown(ctx, c.Elements); err != nil {
			return rule.Result{}, err
		}
	}
	for _, e := range c.Elements {
		switch {
		case !again(e) || !shows[e]:
			c.Pass()
		case e.ListedAgain():
			c.Warn(e, "element-listed-again", "The structure tree leads to this element more than once, because it is listed in more than one place. "+listedAgainAdvice)
		default:
			c.Warn(e, "element-listed-again", "The structure tree leads to this element more than once, because its parent lists it more than once. "+listedAgainAdvice)
		}
	}
	return c.Done()
}

const listedAgainAdvice = "Assistive technology can read it and everything in it each time. Keep the reference at the place where the content belongs, and remove the others from the K entries."

// shown returns the elements that show something, themselves or in an element below them. Nobody
// reads what a Private element has (ISO 32000-1, Table 333).
func shown(ctx context.Context, elements []*facts.Element) (map[*facts.Element]bool, error) {
	shows := map[*facts.Element]bool{}
	for _, e := range slices.Backward(elements) { // parents last
		if e.Type == "Private" {
			continue
		}
		own, err := e.ShowsOwn(ctx)
		if err != nil {
			return nil, err
		}
		if shows[e] || own == facts.ShowsContent || own == facts.ShowsDrawing {
			shows[e], shows[e.Parent] = true, true
		}
	}
	return shows, nil
}

package lists

import (
	"context"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// OneBody is advice: ISO 14289-1, 7.6 lets an item have no body, and ISO 32000-1,
// Table 336 lets it have several. But then a reader cannot tell the text of the item
// from its label, or where it ends.
func OneBody(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "list-item-one-body", rules.Related, rules.OfType("LI"))
	if err != nil {
		return rule.Result{}, err
	}
	for _, e := range c.Elements {
		bodies, twice, known := countBodies(e)
		switch {
		case bodies > 1:
			c.Fail(e, "several-bodies", "This list item (LI) has more than one list body (LBody).")
		case twice:
			c.Undecided(e, "body-listed-twice", "This list item lists the same list body (LBody) more than once, so uacheck does not know whether it has a second one.")
		case !known: // Done reports what is missing
		case bodies == 0:
			c.Fail(e, "no-body", "This list item (LI) has no list body (LBody) directly in it.")
		default:
			c.Pass()
		}
	}
	return c.Done()
}

// countBodies counts the list bodies that are directly in an element, or in one there
// that only groups. Twice says that one of them is listed more than once. Known says
// that there is no other.
func countBodies(e *facts.Element) (n int, twice, known bool) {
	known = e.HasEveryChild()
	for _, kid := range e.Children {
		switch {
		case kid.TypeUnknown():
			known = false
		case kid.Type == "LBody":
			n++
			twice = twice || kid.ListedTwice()
		case kid.Type == "NonStruct":
			inside, again, all := countBodies(kid)
			n += inside
			twice = twice || again || inside > 0 && kid.ListedTwice()
			known = known && all
		}
	}
	return n, twice, known
}

// Package layout gives advice on where grouping elements, headings and inline elements
// are.
package layout

import (
	"context"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// The rules of this package are advice (ISO 32000-1, 14.8.4). Where a conformance rule
// already reports an element in the same place, they say nothing.

type ruleFunc = func(context.Context, *facts.Document) (rule.Result, error)

// ownedByParent selects the parents whose conformance rules fail these elements.
var ownedByParent = rules.OfType("Table", "TR", "THead", "TBody", "TFoot", "TOC", "LI", "Ruby")

// holdsLine adds Warichu, an inline element that may hold text of its own. The standard
// does not say that nothing but its parts may be in it.
func holdsLine(e *facts.Element) bool { return e.Type == "Warichu" || rules.HoldsLine(e) }

// repair is the advice that differs between the types.
type repair struct{ top, list string }

// place returns a rule for the elements of one type. judge gets those that have a parent
// of a standard type which no other rule answers for. around is from rules.LayoutsAround.
func place(id, name string, advice repair, judge func(c *rules.Check, e, parent *facts.Element, around func(*facts.Element) rules.Layout)) ruleFunc {
	return func(ctx context.Context, doc *facts.Document) (rule.Result, error) {
		c, err := rules.Start(ctx, doc, id, rules.Upward, rules.OfType(name))
		if err != nil {
			return rule.Result{}, err
		}
		around := rules.LayoutsAround()
		for _, e := range c.Elements {
			switch parent := rules.Parent(e); {
			case parent == nil:
				c.Warn(e, "element-at-top-level", advice.top)
			// Without a standard type nothing is known about the place. The rules for the
			// role map report that. An element below an unknown type is Hidden.
			case parent.Type == "":
			case ownedByParent(parent):
			case parent.Type == "L":
				c.Fail(e, "parent-not-suitable", advice.list)
			default:
				judge(c, e, parent, around)
			}
		}
		return c.Done()
	}
}

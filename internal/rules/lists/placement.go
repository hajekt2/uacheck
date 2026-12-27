// Package lists checks how lists are built.
package lists

import (
	"context"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// The rules in this file follow ISO 32000-1, Table 336, which ISO 14289-1, 7.6 makes
// binding. An item belongs to a list, a body to an item, and the only elements directly
// in an item are labels and bodies.
//
// Table 336 says what a list holds in a sentence with "should", so anything else in it
// breaks no requirement by that alone. But 7.6 requires that every item is an LI. Whether
// another element, or content of the list itself, is an item depends on what it means, so
// the rule is undecided there. A list directly in a list is right: the example in
// ISO 32000-1, H.8 has it. The rule for Caption judges where a caption is.
//
// Content of an item itself is a child of it too (ISO 32000-1, 14.7.2), and Table 336
// names only labels and bodies. But it names them as structure types, 14.7.4.1 lets any
// element have content, and 7.6 only says that Lbl and LBody may be included. So an item
// that holds its content without them does not fail.

// List judges where a list is and what is directly in it.
func List(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "l-element-placement", rules.Related, rules.OfType("L"))
	if err != nil {
		return rule.Result{}, err
	}
	around := rules.LayoutsAround()
	for _, e := range c.Elements {
		none, err := judgeContent(ctx, c, e)
		if err != nil {
			return rule.Result{}, err
		}
		right := false
		switch parent := rules.Parent(e); {
		case parent == nil:
			c.Warn(e, "element-at-top-level", "This list is at the top of the structure tree, not in a document, part or section.")
		case parent.Type == "L":
			right = true
		case rules.HoldsOnlyParts(parent):
			c.Fail(e, "parent-not-suitable", "The parent of this list is a table, a row, a row group, a table of contents, ruby or warichu. It may only contain its own parts.")
		case rules.HoldsLine(parent):
			right = inLine(c, e, around(parent))
		default:
			right = true
		}
		if right && none {
			c.Pass()
		}
		eachKid(e, func(kid *facts.Element) {
			if !mayBeInList(kid) && !kid.TypeUnknown() {
				c.Undecided(kid, "child-may-be-item", "This element is directly in a list (L) but is no list item (LI), nested list or caption. Every item has to be an LI. uacheck cannot tell whether this is an item.")
			}
		})
	}
	return c.Done()
}

// judgeContent looks for content that is directly in a list, or in a NonStruct there, and
// so in none of its items. It says whether there is none. Blank content does not count. A
// finding is about the first item of the content that it is for. A reference that is too
// damaged to lead to content counts only when nothing else does.
func judgeContent(ctx context.Context, c *rules.Check, e *facts.Element) (bool, error) {
	none := true
	for _, kid := range e.Children {
		if kid.Type == "NonStruct" {
			inside, err := judgeContent(ctx, c, kid)
			if err != nil {
				return false, err
			}
			none = none && inside
		}
	}
	shown, content, err := e.ShowsOwnIn(ctx)
	if err != nil {
		return false, err
	}
	if shown == facts.ShowsNothing && e.DroppedContent() != nil {
		shown, content = facts.ShowsUnread, e.DroppedContent()
	}
	switch shown {
	case facts.ShowsNothing:
		return none, nil
	case facts.ShowsUnread:
		c.Undecided(content, "content-not-read", "There is content directly in a list (L), in none of its items, that uacheck could not read. Every item has to be an LI, so uacheck does not know whether this content has to be in one.")
	default:
		c.Undecided(content, "content-may-be-item", "There is text, an image, a drawing or an annotation directly in a list (L), in none of its items. Every item has to be an LI. uacheck cannot tell whether this is an item.")
	}
	return false, nil
}

// inLine judges a list whose parent contains a line of text, and says whether it is
// right. The layout is that of the parent. An inline element with another Placement than
// Inline is a block (ISO 32000-1, 14.8.4.3.1), so a list may be in it.
func inLine(c *rules.Check, e *facts.Element, layout rules.Layout) bool {
	switch layout {
	case rules.Inline:
		c.Warn(e, "list-in-line", "The parent of this list contains a line of text.")
	case rules.Block, rules.Floating:
		return true
	default:
		c.Undecided(e, "placement-unknown", "The Placement of the element around this list could not be read or is not a known value, so uacheck does not know whether the list is in a line of text.")
	}
	return false
}

// Item judges where a list item is and which elements are directly in it.
func Item(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "li-element-placement", rules.Related, rules.OfType("LI"))
	if err != nil {
		return rule.Result{}, err
	}
	for _, e := range c.Elements {
		if parent := rules.Parent(e); parent != nil && parent.Type == "L" {
			c.Pass()
		} else {
			c.Fail(e, "not-in-list", "This list item (LI) is not directly in a list (L).")
		}
		eachKid(e, func(kid *facts.Element) {
			if !mayBeInItem(kid) && !rules.NeedsAssembly(kid) && !kid.TypeUnknown() {
				c.Fail(kid, "child-not-allowed", "This element is directly in a list item (LI). The only elements that may be there are labels (Lbl) and bodies (LBody).")
			}
		})
	}
	return c.Done()
}

// An element that has a rule of its own in this file may be wrong here too. That rule
// reports it. The rules for the parts of ruby and warichu do the same in a list item.
var (
	mayBeInList = rules.OfType("LI", "L", "Caption", "Lbl", "LBody")
	mayBeInItem = rules.OfType("Lbl", "LBody", "LI")
)

// Body judges where a list body is.
func Body(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "lbody-element-placement", rules.Upward, rules.OfType("LBody"))
	if err != nil {
		return rule.Result{}, err
	}
	for _, e := range c.Elements {
		if parent := rules.Parent(e); parent != nil && parent.Type == "LI" {
			c.Pass()
		} else {
			c.Fail(e, "not-in-list-item", "This list body (LBody) is not directly in a list item (LI).")
		}
	}
	return c.Done()
}

// Label judges where a label is. It is not only for list items: Table 336 also names
// "other groups of like items", and an entry of a table of contents, a note and a
// bibliography entry may have one (ISO 32000-1, Tables 333 and 338). So it fails only
// in elements that may contain nothing but other parts.
func Label(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "lbl-element-placement", rules.Upward, rules.OfType("Lbl"))
	if err != nil {
		return rule.Result{}, err
	}
	for _, e := range c.Elements {
		switch parent := rules.Parent(e); {
		case parent == nil:
			c.Warn(e, "element-at-top-level", "This label is at the top of the structure tree, so it does not say what it belongs to.")
		case rules.HoldsOnlyParts(parent):
			c.Fail(e, "parent-not-suitable", "The parent of this label (Lbl) is a list, a table, a row, a row group, a table of contents, ruby or warichu. A label belongs in the item or entry that it names.")
		default:
			c.Pass()
		}
	}
	return c.Done()
}

// eachKid calls visit for every element that is directly in e. NonStruct elements only
// group, and Private ones are not to be interpreted (ISO 32000-1, Table 333).
func eachKid(e *facts.Element, visit func(*facts.Element)) {
	for _, kid := range e.Children {
		switch kid.Type {
		case "NonStruct":
			eachKid(kid, visit)
		case "Private":
		default:
			visit(kid)
		}
	}
}

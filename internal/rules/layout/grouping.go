package layout

import (
	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rules"
)

// Art, BlockQuote, Div and Sect judge where these grouping elements are.
var (
	Art        = grouping("art-element-placement", "Art", topOfFragment)
	BlockQuote = grouping("blockquote-element-placement", "BlockQuote", topOfDocument)
	Div        = grouping("div-element-placement", "Div", topOfFragment)
	Sect       = grouping("sect-element-placement", "Sect", topOfFragment)
)

const (
	topOfDocument = "This element is at the top of the structure tree, not in a document, part or section. Move it into the Document element."
	// Art, Sect and Div may be the top element of a fragment (ISO 32000-1, 14.8.4.2).
	topOfFragment = "This element is at the top of the structure tree. For a complete document, ISO 32000-1, 14.8.4.2 recommends a Document element there, so put this one into it. A file that holds only a fragment of a document may have it as its one top element."
	inListGroup   = "This element is directly in a list (L), in none of its items, so it is not clear which item it belongs to. Move it into the body (LBody) of an item, or out of the list."
)

// grouping warns about a group of blocks inside a line of text.
func grouping(id, name, top string) ruleFunc {
	return block(id, name, repair{top, inListGroup}, "grouping-in-line", "This grouping element is inside a paragraph, heading or inline element, which holds a line of text. Move it out of that element, or use a Span if it only marks part of the line.")
}

// block warns about an element that stands on its own, inside a line of text.
func block(id, name string, advice repair, code, inLine string) ruleFunc {
	return place(id, name, advice, outOfLine(code, inLine))
}

// outOfLine judges an element that is a block and so does not belong in a line of text.
func outOfLine(code, message string) func(*rules.Check, *facts.Element, *facts.Element, func(*facts.Element) rules.Layout) {
	return func(c *rules.Check, e, parent *facts.Element, around func(*facts.Element) rules.Layout) {
		if !holdsLine(parent) {
			c.Pass()
			return
		}
		switch around(parent) {
		case rules.Inline:
			c.Warn(e, code, message)
		case rules.UnknownLayout:
			c.Undecided(e, "parent-placement-unknown", "The Placement of the element around this one could not be read or is not a known value, so uacheck does not know whether that contains a line of text.")
		default:
			c.Pass()
		}
	}
}

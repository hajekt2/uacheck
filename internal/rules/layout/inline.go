package layout

import (
	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rules"
)

// BibEntry, Code, Quote and Span judge where these inline elements are.
var (
	BibEntry = inline("bibentry-element-placement", "BibEntry")
	Code     = inline("code-element-placement", "Code")
	Quote    = inline("quote-element-placement", "Quote")
	Span     = inline("span-element-placement", "Span")
)

var inlineRepair = repair{
	top:  "This element is at the top of the structure tree, not in a paragraph or another part of the document. Put it into a paragraph (P) in the Document element, or into the Document element itself if it is laid out as a block.",
	list: "This element is directly in a list (L), in none of its items, so it is not clear which item it belongs to. If it is part of an item, move it into the body (LBody) of that item. Otherwise move it out of the list: inline text into a paragraph (P), and an element that is laid out as a block directly into a grouping element such as Sect or Document.",
}

// judged is the advice on an element that stays where it is in the tree.
type judged struct{ amongBlocks, blockInLine string }

var inlineJudged = judged{
	amongBlocks: "This element is part of a line of text, but its parent groups blocks. Move it into a paragraph (P), or set its Placement to Block if it stands on its own.",
	blockInLine: "This element is laid out as a block, but its parent contains a line of text. If it belongs in the line, set its own Placement to Inline, which overrides any class setting. If it stands on its own, move it out of the line into a grouping element such as Sect.",
}

func inline(id, name string) ruleFunc { return byLayout(id, name, inlineRepair, inlineJudged) }

// byLayout warns about an element whose layout does not suit its parent. An inline element
// with another Placement than Inline is a block (ISO 32000-1, 14.8.4.3.1), and blocks
// may be among blocks and in one another (14.8.3).
func byLayout(id, name string, advice repair, text judged) ruleFunc {
	return place(id, name, advice, func(c *rules.Check, e, parent *facts.Element, around func(*facts.Element) rules.Layout) {
		switch {
		case rules.Groups(parent):
			switch rules.LayoutOf(e) {
			case rules.Inline:
				c.Warn(e, "inline-among-blocks", text.amongBlocks)
			case rules.UnknownLayout:
				placementUnknown(c, e)
			default:
				c.Pass()
			}
		case holdsLine(parent):
			own := rules.LayoutOf(e)
			if own == rules.Inline || own == rules.Floating {
				c.Pass()
				return
			}
			switch outer := around(parent); {
			case outer == rules.Block || outer == rules.Floating:
				c.Pass()
			case own == rules.UnknownLayout:
				placementUnknown(c, e)
			case outer == rules.UnknownLayout:
				c.Undecided(e, "parent-placement-unknown", "This element is laid out as a block. The Placement of the element around it could not be read or is not a known value, so uacheck does not know whether that contains a line of text.")
			default:
				c.Warn(e, "block-in-line", text.blockInLine)
			}
		default:
			c.Pass()
		}
	})
}

func placementUnknown(c *rules.Check, e *facts.Element) {
	c.Undecided(e, "placement-unknown", "The Placement of this element could not be read or is not a known value, so uacheck does not know whether it suits its parent.")
}

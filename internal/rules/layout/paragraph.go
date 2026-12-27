package layout

import (
	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rules"
)

// Paragraph judges where a P element is. A paragraph is a block (ISO 32000-1, 14.8.4.3).
var Paragraph = paragraph()

const paragraphAtTop = "This paragraph (P) is at the top of the structure tree, not in a document, part or section. Move it into the Document element."

func paragraph() ruleFunc {
	const code = "paragraph-in-line"
	outside := outOfLine(code, "This paragraph (P) is inside another paragraph, a heading or an inline element, which holds a line of text. If its text is part of that line, remove this P tag but leave its content where it is. Use the paragraph or heading that already holds the line; only if there is none, put one P around the whole line, never a P inside a P. Linked running text ends up as P > Link > Span, with the linked text and the annotation reference together under the Link and unlinked text outside it. If this is a separate paragraph, keep it tagged as P and move it to a block container such as a section (Sect), a table cell or a list body (LBody), not into another P, but only if any linked or annotated text in it stays together with its annotation reference under Link or Annot. Set Placement to Block only on the inline element that directly contains this P (NonStruct does not count), and only if that element itself stands on its own among blocks, not inside a line of text.")
	// Moving only the P out of a link would part the linked text from its annotation, and
	// a P around a link that is already in one would nest them.
	inLink := outOfLine(code, "This paragraph (P) is directly in a link (Link), which holds a line of text. Do not move only the P out of the Link: keep the linked text and the reference to its link annotation together under the Link. For a link in running text, remove this P tag but leave its content in the Link, so that the result is P > Link. Use the paragraph or heading that already holds the Link; only if there is none, put one P around the whole line, never a P inside a P, and leave unlinked text outside the Link. If the whole link stands on its own among blocks, set the Link's own Placement to Block instead.")
	return place("p-element-placement", "P", repair{paragraphAtTop, inListGroup}, func(c *rules.Check, e, parent *facts.Element, around func(*facts.Element) rules.Layout) {
		switch parent.Type {
		// A note may run to several paragraphs.
		case "Note":
			c.Pass()
		case "Link":
			inLink(c, e, parent, around)
		default:
			outside(c, e, parent, around)
		}
	})
}

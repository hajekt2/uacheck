package layout

// Annot, Form and Link judge where the elements that hold annotations are. They are laid
// out as inline elements are.
var (
	Annot = annotation("annot-element-placement", "Annot", "its contents and object references (OBJR)")
	Form  = annotation("form-element-placement", "Form", "its contents and the object reference (OBJR) to its widget")
	Link  = annotation("link-element-placement", "Link", "its text and other contents and the object reference (OBJR) to its link annotation")
)

// outerKept protects a Link or Annot around the element. A repair that takes linked text out
// of one gets no finding anywhere, so only the advice can prevent it.
const outerKept = " Do not move it alone if that takes text out of a Link or Annot around it. If that whole Link or Annot stands on its own, move the outer one instead, with its text and reference, into a grouping element such as Sect, and set its own Placement to Block. Leave it where it is if running text needs it."

// annotation words the advice so that no repair separates an annotation from its element
// or its text. kept says what has to move with the element.
func annotation(id, name, kept string) ruleFunc {
	element := "This " + name + " element"
	moving := " Its own Placement overrides any class setting. If you move it, move the whole element, with " + kept + "." + outerKept
	outside := " If it belongs in running text, move it into a paragraph (P) and, if it is laid out as a block, set its own Placement to Inline. If it stands on its own, for example when it holds a paragraph, move it into a grouping element such as Sect, not into a P, and set its own Placement to Block." + moving
	return byLayout(id, name, repair{
		top:  element + " is at the top of the structure tree, not in a paragraph or another part of the document." + outside,
		list: element + " is directly in a list (L), in none of its items. If it is part of an item, move it into the body (LBody) of that item. Otherwise move it out of the list." + outside,
	}, judged{
		amongBlocks: element + " is laid out as part of a line of text, but its parent groups blocks. If it stands on its own, for example when it holds a paragraph, set its own Placement to Block. If it belongs in running text, move it into a paragraph (P)." + moving,
		blockInLine: element + " is laid out as a block, but its parent contains a line of text. If it belongs in running text, set its own Placement to Inline. If it stands on its own, move it out of the line into a grouping element such as Sect." + moving,
	})
}

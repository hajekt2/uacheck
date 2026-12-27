package rule

var listRules = []Definition{
	quality(Definition{
		ID:          "list-item-one-body",
		Title:       "List item has one body",
		Description: "Every LI element has exactly one LBody directly in it, so readers can tell the item's text from its label. The standard does not require that. NonStruct elements in between and Private elements are ignored.",
		Remediation: "Put the item's content in a single LBody, next to its Lbl if it has one.",
	}),
	quality(Definition{
		ID:          "list-label-is-label",
		Title:       "List label holds only a label",
		Description: "The label (Lbl) of a list item holds its number, mark or term (ISO 32000-1:2008, Table 336) and not the text of the item. Reported are a label with words beside an empty body (LBody), and one beside a body that holds only the mark of the item: a bullet, or a number or letter that continues the label of the item before or after it. A long label, or a body that is a number of another kind, such as a price, is no evidence. Not compared: items with other elements than one label and one body, labels and bodies with an alternative or replacement text, labels that end with a colon and have an empty body, and text that cannot be read.",
		Remediation: "Put the number or mark of the item in its Lbl and its text in the LBody.",
	}),
	conformance(Definition{
		ID:          "lbl-element-placement",
		Title:       "Lbl element placement",
		Description: "An Lbl element is not directly in a list, table, row group, table row, table of contents, ruby or warichu. At the top of the structure tree it gives a warning. In other elements, such as an LI, TOCI or Note, it passes.",
		Clause:      "7.6", Conditions: []string{"09-005"},
		Remediation: "Move the Lbl into the list item, note or caption that it labels.",
	}),
	conformance(Definition{
		ID:          "lbody-element-placement",
		Title:       "LBody element placement",
		Description: "An LBody element is a direct child of an LI element.",
		Clause:      "7.6", Conditions: []string{"09-005"},
		Remediation: "Wrap the LBody in an LI element inside a list.",
	}),
	conformance(Definition{
		ID:          "li-element-placement",
		Title:       "LI element placement",
		Description: "An LI element is directly in an L element. The only elements directly in it are Lbl and LBody, but neither is required, so an LI may hold its content without them. An RB, RT, RP, WT or WP there is reported by the rule for that element. NonStruct elements in between and Private elements are ignored.",
		Clause:      "7.6", Conditions: []string{"09-005"},
		Remediation: "Put the list item directly in an L element. Put its number or bullet in an Lbl, and everything else in it, such as a paragraph or a nested list, in an LBody.",
	}),
	conformance(Definition{
		ID:          "l-element-placement",
		Title:       "L element placement",
		Description: "An L element is not directly in a table, row group, table row, table of contents, ruby or warichu. At the top of the structure tree, or in a paragraph, heading or inline element, it gives a warning, but not in an inline element whose Placement is Block, Before, Start or End. Another element than an LI, L or Caption directly in it, or content of its own, leaves the rule undecided: every item has to be an LI, and uacheck cannot tell whether this is an item. An Lbl or LBody there is reported by the rule for that element. Blank content is ignored. A list without items is not checked. NonStruct elements in between and Private elements are ignored.",
		Clause:      "7.6", Conditions: []string{"09-005"},
		Remediation: "Move the list out of the paragraph or table structure, into a grouping element, a list, a list body or a cell. If an element or content directly in the list is an item, put it in the LBody of an LI. If not, move it out of the list.",
	}),
}

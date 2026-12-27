package rule

var figureRules = []Definition{
	conformance(Definition{
		ID:          "figure-alternative-text",
		Title:       "Figure has alternative text",
		Description: "Every Figure element has alternative text (Alt) or replacement text (ActualText). An entry that is empty, or holds only white space or invisible characters, does not count. Whether the text describes the figure is not checked.",
		Clause:      "7.3", Conditions: []string{"13-004"},
		Remediation: "Add alternative text that says what the figure shows, or mark a purely decorative image as an artifact.",
	}),
	quality(Definition{
		ID:          "alternative-text-not-path",
		Title:       "Alternative text is not a file path",
		Description: "The alternative text (Alt) of a structure element does not look like a file name or path, which some authoring tools put there by themselves. Empty alternative text is not reported here.",
		Remediation: "Replace the alternative text with a short description of what the element shows or is there for.",
	}),
	quality(Definition{
		ID:          "text-elements-carry-no-alternative-text",
		Title:       "Text elements have no alternative text",
		Description: "A paragraph, heading, label, note, quote, reference, bibliography entry, code or span that shows text does not also have alternative text (Alt), which assistive technology reads instead of the text. One without text of its own, such as a span around an icon, may have it.",
		Remediation: "Remove the Alt entry from the text element so its own text is read.",
	}),
	quality(Definition{
		ID:          "figure-bounding-box",
		Title:       "Figure has a bounding box",
		Description: "Every Figure element whose content is on one page has a BBox layout attribute with four numbers, so that software can show or move the figure as a whole. Whether the box fits the figure is not checked. A figure with replacement text (ActualText) is left out.",
		Remediation: "Add a BBox layout attribute to the Figure element, or correct the one it has.",
	}),
	quality(Definition{
		ID:          "figure-element-placement",
		Title:       "Figure element placement",
		Description: "A Figure element is not placed directly inside a list, ruby or warichu structure, nor at the top of the structure tree. Inside a paragraph, heading or other line of text, its Placement attribute is not Block. One that is directly in a table, row group, table row or table of contents is reported by the placement rule for that element.",
		Remediation: "If the Figure element is directly in a list, ruby or warichu structure, or at the top of the tree, move it into a parent that can hold it, such as a list item body or a section. If it is a block inside a line of text, put it beside the paragraph, or set its Placement attribute to Inline.",
	}),
	conformance(Definition{
		ID:          "caption-element-placement",
		Title:       "Caption element placement",
		Description: "A Caption element is the only one of its table, list or table of contents. It comes first there, or last in a table. Directly in a table row, row group, ruby or warichu it fails. At the top of the structure tree, or in a paragraph, heading or inline element, it gives a warning. In other elements, such as a figure, its position is not checked.",
		Clause:      "7.2", Conditions: []string{"09-004", "09-005", "09-006"},
		Remediation: "Move the Caption to the start of the table, list or table of contents it describes, or to the end of a table, and keep only one there.",
	}),
	conformance(Definition{
		ID:          "formula-alternative-text",
		Title:       "Formula has alternative text",
		Description: "Every Formula element has alternative text (Alt). An entry that is empty, or holds only white space or invisible characters, does not count, and neither does replacement text (ActualText). Whether the text describes the formula is not checked.",
		Clause:      "7.7", Conditions: []string{"17-002"},
		Remediation: "Add an Alt entry that reads the formula aloud in words.",
	}),
	quality(Definition{
		ID:          "formula-element-placement",
		Title:       "Formula element placement",
		Description: "A Formula element is not placed directly inside a list, ruby or warichu structure, nor at the top of the structure tree. Inside a paragraph, heading or other line of text, its Placement attribute is not Block. One that is directly in a table, row group, table row or table of contents is reported by the placement rule for that element.",
		Remediation: "If the Formula element is directly in a list, ruby or warichu structure, or at the top of the tree, move it into a parent that can hold it, such as a list item body or a section. If it is a block inside a line of text, put it beside the paragraph, or set its Placement attribute to Inline.",
	}),
}

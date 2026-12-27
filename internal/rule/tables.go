package rule

var tableRules = []Definition{
	conformance(Definition{
		ID:          "table-element-placement",
		Title:       "Table element placement",
		Description: "A Table element is not directly in another table, a table row, a list, a table of contents, ruby or warichu. At the top of the structure tree, or in a paragraph, heading or inline element, it gives a warning. It has at least one TR or TBody. Directly in it are only TR, THead, TBody, TFoot and Caption elements and no text, image or annotation. Lines of its own, such as those of a border, or content that cannot be read leave the rule undecided. NonStruct and Private elements are ignored. A TH, TD, another table or any element of ruby or warichu that is directly in it is reported by the rule for that element.",
		Clause:      "7.5", Conditions: []string{"09-004"},
		Remediation: "Move the Table element to the Document element, a grouping element such as Sect or Div, or a cell. Put its rows into it as TR elements. Move anything that is directly in the table into a cell or out of the table, and mark the lines of a border as an artifact.",
	}),
	conformance(Definition{
		ID:          "tbody-element-placement",
		Title:       "TBody element placement",
		Description: "A TBody element is directly in a Table and holds only TR elements, and no text, image or annotation of its own. Any other part of a table in it, and any element of ruby or warichu, is reported by the rule for that element. Its place among the other parts of the table is judged by the rules for THead, TFoot and TR.",
		Clause:      "7.5", Conditions: []string{"09-004"},
		Remediation: "Move the TBody directly into its Table, and everything in it into the cells of a TR element.",
	}),
	conformance(Definition{
		ID:          "tfoot-element-placement",
		Title:       "TFoot element placement",
		Description: "A TFoot element is the only one directly in its Table, no TR or TBody comes after it, and the table has a TBody too. A missing TBody is reported by the rule for TR or THead if the table has one of these. It holds only TR elements, and no text, image or annotation of its own. Any other part of a table in it, and any element of ruby or warichu, is reported by the rule for that element.",
		Clause:      "7.5", Conditions: []string{"09-004"},
		Remediation: "Put the rows into one or more TBody elements and one TFoot after them, and put everything in the TFoot into the cells of a TR element.",
	}),
	conformance(Definition{
		ID:          "thead-element-placement",
		Title:       "THead element placement",
		Description: "A THead element is the only one directly in its Table, no TR or TBody comes before it, and the table has a TBody too. A missing TBody is reported by the rule for TR if the table has rows outside a group. It holds only TR elements, and no text, image or annotation of its own. Any other part of a table in it, and any element of ruby or warichu, is reported by the rule for that element.",
		Clause:      "7.5", Conditions: []string{"09-004"},
		Remediation: "Put the rows into one THead and one or more TBody elements after it, and put everything in the THead into the cells of a TR element.",
	}),
	conformance(Definition{
		ID:          "tr-element-placement",
		Title:       "TR element placement",
		Description: "A TR element is directly in a THead, TBody or TFoot, or in a Table that has none of these. Directly in it are only TH and TD elements and no text, image or annotation. Lines of its own, such as those of a border, or content that cannot be read leave the rule undecided. NonStruct and Private elements are ignored. Any other part of a table in it, and any element of ruby or warichu, is reported by the rule for that element.",
		Clause:      "7.5", Conditions: []string{"09-004"},
		Remediation: "Place each TR directly in a table or row group, do not mix loose rows with row groups, and put everything in a row into its cells.",
	}),
	conformance(Definition{
		ID:          "td-element-placement",
		Title:       "TD element placement",
		Description: "A TD element is directly in a TR element.",
		Clause:      "7.5", Conditions: []string{"09-004"},
		Remediation: "Wrap the data cell in a TR element.",
	}),
	conformance(Definition{
		ID:          "th-element-placement",
		Title:       "TH element placement",
		Description: "A TH element is directly in a TR element.",
		Clause:      "7.5", Conditions: []string{"09-004"},
		Remediation: "Wrap the header cell in a TR element.",
	}),
	conformance(Definition{
		ID:          "table-header-association",
		Title:       "Header cells are linked to their cells",
		Description: "In a table with TH elements, each of them has a Scope of Row, Column or Both, or each data cell names its header cells: its Headers attribute lists IDs, and each of them belongs to exactly one element of the document, a TH in the same table. A data cell that shows nothing and has no replacement text needs no Headers, but a wrong ID in it counts too. The rule is undecided when a header cell that is named has a wrong link itself, and when other header cells have a Scope and a header cell without one is named by some cells only. Whether header cells name each other in a circle is not checked. Whether the Scope or the named headers are the right ones is not checked.",
		Clause:      "7.5", Conditions: []string{"15-003"},
		Remediation: "Choose one way for the whole table. Either set Scope to Row, Column or Both on every TH. Or give the TH elements unique IDs and list those that apply in the Headers attribute of every cell with content, and correct the wrong ones.",
	}),
	quality(Definition{
		ID:          "table-header-and-data-cells",
		Title:       "Table has header and data cells",
		Description: "A Table element has at least one header cell (TH) and one data cell (TD), without those of a table in one of its cells.",
		Remediation: "Tag the header cells as TH, or do not use a table for content that is only laid out in columns.",
	}),
	quality(Definition{
		ID:          "table-rows-regular",
		Title:       "Table rows are regular",
		Description: "Every row covers as many columns as the first row, counting ColSpan and the cells that reach into it from above, and no RowSpan goes beyond the last row. Whether cells overlap within a row is not checked.",
		Remediation: "Add the missing cells or correct RowSpan and ColSpan so all rows have the same width.",
	}),
	quality(Definition{
		ID:          "table-cells-read-in-order",
		Title:       "Table cells are read in order",
		Description: "The cells of a row are read from left to right, and the rows of a table from top to bottom. Reported are a cell whose text stands completely to the left of that of the cell read just before it in the same row, and a row whose text stands completely above that of the row read just before it, in the same column. A cell in the wrong row or place is read under the wrong headers. Not compared: tables with text that is written from right to left or with a WritingMode other than LrTb, in the table or in one around it, the step from a header cell at the right end of a row to the first value, pages shown turned, and cells with text that is turned, vertical, invisible, outside the visible page, hidden or possibly hidden by a clipping path, or at an unknown place.",
		Remediation: "Put the TD and TH elements into the row that they stand in on the page, in the order of the columns, and the TR elements into the order of the rows. For a cell over several rows, set RowSpan and keep it in the first of them.",
	}),
}

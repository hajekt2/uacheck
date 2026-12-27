package layout

// H, H1 to H6 judge where headings are. A heading stands on its own (ISO 32000-1,
// 14.8.4.3), so a repair moves it and keeps its tag.
var (
	H  = heading("h-element-placement", "H")
	H1 = heading("h1-element-placement", "H1")
	H2 = heading("h2-element-placement", "H2")
	H3 = heading("h3-element-placement", "H3")
	H4 = heading("h4-element-placement", "H4")
	H5 = heading("h5-element-placement", "H5")
	H6 = heading("h6-element-placement", "H6")
)

// Index judges where an index is. It is a grouping element (ISO 32000-1, Table 333) that
// may not be the top element of a fragment (14.8.4.2).
var Index = block("index-element-placement", "Index", repair{
	top:  "This index is at the top of the structure tree, not in a document, part or section. Move it into the Document element and keep its Index tag.",
	list: "This index is directly in a list (L), in none of its items. Keep its Index tag and move it into the body (LBody) of the item it belongs to, or out of the list.",
}, "grouping-in-line", "This index is inside a paragraph, heading or inline element, which holds a line of text. Move it out of that element into Document or another grouping element, and keep its Index tag.")

func heading(id, name string) ruleFunc {
	return block(id, name, repair{
		top:  "This heading is at the top of the structure tree, not in a document, part or section. Move it into the Document element and keep its heading tag.",
		list: "This heading is directly in a list (L), in none of its items. Keep its heading tag and move it into the body (LBody) of the item it belongs to, or, if it is the title of the whole list, to just before the list.",
	}, "heading-in-line", "This heading is inside a paragraph, heading or inline element, which holds a line of text. Move it out of that element and keep its heading tag.")
}

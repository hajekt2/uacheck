package layout

// Note and Reference judge where these elements are. Both are inline elements (ISO
// 32000-1, Table 338) with repairs of their own: a note may stand apart from the text that
// refers to it, and a reference mark stays in its text.
var (
	Note      = byLayout("note-element-placement", "Note", noteRepair, noteJudged)
	Reference = byLayout("reference-element-placement", "Reference", referenceRepair, referenceJudged)
)

var noteRepair = repair{
	top:  "This Note is at the top of the structure tree, not in a part of the document. Move the whole Note, with its label, ID and content, into the grouping element it belongs to, such as Sect or Document, and set its own Placement to Block. Leave the reference mark where it is in the text.",
	list: "This Note is directly in a list (L), in none of its items. If it is part of an item, move the whole Note into the body (LBody) of that item. Otherwise move it out of the list into a grouping element such as Sect and set its own Placement to Block. Keep its label, ID and content, and leave the reference mark where it is in the text.",
}

var noteJudged = judged{
	amongBlocks: "This Note is laid out as inline text, but its parent groups blocks. For a note of its own, such as a footnote or endnote, set its own Placement to Block and leave it here. Keep its label, ID and content, and leave the reference mark where it is in the text.",
	blockInLine: "This Note is laid out as a block, but its parent contains a line of text. If it belongs in the line, set its own Placement to Inline, which overrides any class setting. If it is a note of its own, move the whole Note, with its label, ID and content, into a grouping element such as Sect, keep it a block, and leave the reference mark in the text.",
}

var referenceRepair = repair{
	top:  "This Reference is at the top of the structure tree, not in a part of the document. Move the whole element, with its text, child elements and links, to where it belongs. In running text that is the paragraph (P) it is part of, with its own Placement set to Inline. If it stands on its own, that is a grouping element such as Sect or Document, with its own Placement set to Block.",
	list: "This Reference is directly in a list (L), in none of its items. If it is part of an item, move the whole element, with its text, child elements and links, into the body (LBody) of that item. Otherwise move it out of the list: running text into the paragraph (P) it is part of, with its own Placement set to Inline, and an element that stands on its own into a grouping element such as Sect, with its own Placement set to Block.",
}

var referenceJudged = judged{
	amongBlocks: "This Reference is laid out as inline text, but its parent groups blocks. If it is part of a line of text, move the whole element, with its text, child elements and links, into that paragraph (P). If it stands on its own, set its own Placement to Block and leave it here.",
	blockInLine: "This Reference is laid out as a block, but its parent contains a line of text. If it is part of that line, such as a reference mark, leave it there and set its own Placement to Inline, which overrides any class setting. Only if it stands on its own, move the whole element, with its text, child elements and links, into a grouping element such as Sect.",
}

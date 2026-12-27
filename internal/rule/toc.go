package rule

var tocRules = []Definition{
	conformance(Definition{
		ID:          "toc-element-placement",
		Title:       "TOC element placement",
		Description: "A TOC element is not directly in a list, ruby or warichu. At the top of the structure tree, or in a paragraph, heading or inline element, it gives a warning, but not in an inline element whose Placement is Block, Before, Start or End. Directly in it are only TOCI, TOC and Caption elements and no text, image or annotation. Lines of its own, or content that cannot be read, leave the rule undecided. Blank content is ignored. The rule does not fail a TOC merely because it has no entries; its place and any content in it are still checked. NonStruct elements in between and Private elements are ignored. A TOC directly in a table, row group or table row is reported by the rule for that element, and so is a caption, list, table, ruby, warichu or a part of one of these that is directly in the TOC.",
		Clause:      "7.2", Conditions: []string{"09-006"},
		Remediation: "Put the TOC element in the Document element, a grouping element such as Sect, or another TOC or TOCI. Put every entry in it into a TOCI, with its text in elements such as Lbl and Reference and not in the TOCI itself, and move anything else, such as a heading, out of it. Its title can be a Caption at its start.",
	}),
	conformance(Definition{
		ID:          "toci-element-placement",
		Title:       "TOCI element placement",
		Description: "A TOCI element is directly in a TOC element and has no text, image or annotation of its own, because it only groups elements. Content in an element in it, such as a leader in a NonStruct or a link annotation in a Link inside a Reference, is right. The standard names Lbl, Reference, NonStruct, P and TOC as elements that may be directly in it. Another element, such as a Link, leaves the rule undecided, because the standard does not say clearly whether that is allowed. Lines of its own, or content that cannot be read, also leave it undecided. Blank content is ignored. The rule does not fail a TOCI merely because it is empty; its place and any content in it are still checked. NonStruct elements in between and Private elements are ignored. A TOCI directly in a table, row group, table row or list item is reported by the rule for that element, and so is a part of a list, table, ruby or warichu that is directly in the TOCI.",
		Clause:      "7.2", Conditions: []string{"09-006"},
		Remediation: "Put the TOCI directly in a TOC element. Put its number in an Lbl, its title and page number in a Reference, the link annotation in a Link inside that Reference, and entries below it in a TOC. Keep no content in the TOCI itself: put a leader in a NonStruct, or mark it as an artifact.",
	}),
	quality(Definition{
		ID:          "toc-entry-contains-one-link",
		Title:       "TOC entry has one link",
		Description: "Every TOCI element has exactly one Link element in it, at any depth, so readers can jump to what the entry names and pass it in one step. The standard does not require that. An entry in another entry is judged on its own, and its links count only there. Private elements are ignored. Whether the Link works is not checked.",
		Remediation: "Put the title and page number of the entry in one Reference element with a single Link element in it.",
	}),
	quality(Definition{
		ID:          "toc-entry-links-heading",
		Title:       "TOC entry leads to its heading",
		Description: "The link of every entry in a table of contents (TOCI) leads to the heading that the entry names, so readers who follow it arrive there and can go on by headings. The standard does not require that. The rule looks for a heading with the text of the entry, or a longer one with that text in it, on the page that the link annotation leads to. Case, accents, punctuation, leaders, the page number and a section number that only one of them has do not count. It warns when the link leads nowhere, when no heading on the page matches, or when the heading is above the place that the link names and so out of view. It is undecided when the text, the destination or a heading cannot be read, when the link does something else than go to a place in the document or has more actions after that, when its structure destination and its page do not agree, when a heading is only worded alike or has a figure or alternate description in it, when a heading elsewhere has the number of the entry and the one there does not, or the other way round, when the link leads to a caption, to another heading before the right one or to the end of the page before, when the page is shown turned and the link does not show all of it, and when neither the document nor the table shows that the entries name headings. An entry is only right when all of its links are. If one of several annotations in one Link element is wrong, the entry gets a warning. If the entry has several Link elements, it is undecided then. An entry without a Link is not judged, because the rule toc-entry-contains-one-link reports it. Private elements are ignored.",
		Remediation: "Point the link of the entry at the heading it names, or generate the table of contents again. If the text on that page is a title, tag it as a heading (H1 to H6 or H).",
	}),
}

package rule

import "strings"

var headingRules = []Definition{
	quality(Definition{
		ID:          "headings-present",
		Title:       "Headings are present",
		Description: "The document has at least one heading element: H, or H1 and up. The rule also asks a person about paragraphs (P) that look like a heading. These are short texts that stand on their own, outside tables, lists and notes, are no sentence, and stand out from most of the running text in other paragraphs: at least 1.3 times as large, or bold and at least 1.12 times as large, or a bold line of the same size right before a sentence or a list. It does not find every one: a paragraph whose text or font cannot be read gets no question, and neither does one in a style that the document uses for most of its text or in a running header. A paragraph that the rule section-titles-tagged-headings reports gets no question either. The questions never change the outcome of the rule, and a paragraph that is no heading can stay as it is.",
		Remediation: "Tag section titles as headings, H1 and up, so readers can navigate by heading.",
	}),
	quality(Definition{
		ID:          "outline-present-headings",
		Title:       "Bookmarks present when headings are used",
		Description: "A document with at least four pages and at least two heading elements (H, or H1 and up) has at least one bookmark (an item in its outline). A document with at most three pages or at most one heading gets no advice. uacheck does not compare the bookmarks with the headings.",
		Remediation: "Generate bookmarks from the headings when you export the document.",
	}),
	headingPlacement("H1"),
	headingPlacement("H2"),
	headingPlacement("H3"),
	headingPlacement("H4"),
	headingPlacement("H5"),
	headingPlacement("H6"),
	headingPlacement("H"),
	conformance(Definition{
		ID:          "one-generic-heading-per-parent",
		Title:       "One generic heading per section",
		Description: "No element of the structure tree has more than one H as a direct child, and neither has the root of the tree. The first H passes and each further one fails.",
		Clause:      "7.4.4", Conditions: []string{"14-006"},
		Remediation: "Split the content so each section has one H element, or use numbered headings, H1 and up.",
	}),
	conformance(Definition{
		ID:          "first-numbered-heading-h1",
		Title:       "First numbered heading is H1",
		Description: "The first numbered heading (H1 and up) in the order of the structure tree is H1.",
		Clause:      "7.4.2", Conditions: []string{"14-002"},
		Remediation: "Tag the first heading as H1 and number the following levels from it.",
	}),
	conformance(Definition{
		ID:          "numbered-headings-do-not-skip-level",
		Title:       "Heading levels are not skipped",
		Description: "A numbered heading (H1 and up, also above H6) is at most one level below the numbered heading before it in the order of the structure tree. Going back up by any number of levels is allowed. The first numbered heading passes at any level, because another rule is about it.",
		Clause:      "7.4.2", Conditions: []string{"14-003"},
		Remediation: "Change the heading tag to the next level down, for example H2 instead of H3 after H1.",
	}),
	conformance(Definition{
		ID:          "one-heading-style-per-document",
		Title:       "One heading style per document",
		Description: "The document does not use both H elements and numbered headings (H1 and up).",
		Clause:      "7.4.4", Conditions: []string{"14-007"},
		Remediation: "Use either H elements or numbered headings (H1 and up) throughout the document, not both.",
	}),
	quality(Definition{
		ID:          "section-titles-tagged-headings",
		Title:       "Section titles that look like headings are tagged as headings",
		Description: "No paragraph (P) that begins a section looks exactly like the headings of the same document. Readers with a screen reader move from heading to heading and miss a title that is tagged as a paragraph. The headings of the document are the evidence, so at least three of them have to look the same. Reported is a short text in the same font, size, weight and colour with running text or a list right after it. Left out is one right after a heading or a figure, one right before a table, one that stands twice in the document, one in a table, and text that cannot be read. The rule headings-present can still ask about these.",
		Remediation: "Tag the paragraph as a heading of the level that fits its place, or use the heading style in the program that made the file. If it is no title, it can stay as it is.",
	}),
	quality(Definition{
		ID:          "heading-levels-match-numbers",
		Title:       "Heading levels match the section numbers",
		Description: "A heading (H1 and up) with a section number has a level that fits this number: 2.1 is below the heading 2 of its section, and 2.1, 2.2 and 2.3 have the same level when they look the same. A screen reader says the level, so a wrong one tells the listener that a section begins or ends where it does not. Only a series of numbers is evidence. Left out are a single pair of numbers, sections whose own level is in doubt, letters and Roman numerals, headings without a number, entries of a table of contents, and text that cannot be read.",
		Remediation: "Give the subsections a level below the heading of their section, for example H3 for 2.1 when 2 is an H2, and give sections with numbers of the same kind the same level.",
	}),
	quality(Definition{
		ID:          "headings-are-titles",
		Title:       "Headings are titles, not running text",
		Description: "A heading (H, or H1 and up) holds a title. Readers with a screen reader use the headings as a list of the sections, and have to listen to a whole paragraph when it is tagged as one. Reported is a long text in sentences that looks like the running text of the document. Left out is a long text with a look of its own, because a real title can be long and end with a full stop, and text that cannot be read. A heading without any text is left to the rule tagged-text-not-only-whitespace.",
		Remediation: "Tag the running text as a paragraph (P). If it begins with a title, tag only the title as a heading. A real title can stay as it is.",
	}),
}

// headingPlacement is the advice about where the headings of one type are.
func headingPlacement(name string) Definition {
	description := "Advice on where an " + name + " element is: not at the top of the structure tree, not directly in a list, and not inside a paragraph, heading, Warichu or inline element, which holds a line of text. An inline element or Warichu with the Placement Block, Before, Start or End is a block. One that is directly in a table, table row or row group, list item, table of contents or Ruby is left to the conformance rules for those. One whose parent has no standard type is not judged; the rules for the role map report that type. The level of the heading is not checked here."
	if name == "H" {
		description += " This rule is about the type H only. H1 and up are other types."
	}
	return quality(Definition{
		ID:          strings.ToLower(name) + "-element-placement",
		Title:       name + " element placement",
		Description: description,
		Remediation: "Move the " + name + " element out of the list or line of text it is in, or from the top of the structure tree, into Document or another grouping element, or into the body of a list item. Keep its " + name + " tag.",
	})
}

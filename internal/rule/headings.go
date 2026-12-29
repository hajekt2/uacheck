package rule

import "strings"

var headingRules = []Definition{
	quality(Definition{
		ID:          "headings-present",
		Title:       "Headings are present",
		Description: "The document has at least one heading element: H, or H1 and up. The rule also asks a person about paragraphs (P) that look like a heading. These are short texts that stand on their own, outside tables, lists and notes, are no sentence, and stand out from most of the running text in other paragraphs: at least 1.3 times as large, or bold and at least 1.12 times as large, or a bold line of the same size right before a sentence or a list. It does not find every one: a paragraph whose text or font cannot be read gets no question, and neither does one in a style that the document uses for most of its text or in a running header. A paragraph that looks the same as headings of the document gets no question either: the rule section-titles-tagged-headings reports it. The questions never change the outcome of the rule, and a paragraph that is no heading can stay as it is.",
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
		Description: "No paragraph (P) looks exactly like the headings of the same document. Readers with a screen reader move from heading to heading and miss a title that is tagged as a paragraph. The headings of the document are the evidence: at least three have the same font, size, weight and colour, no more paragraphs than headings have it, and hardly any running text does. Reported is a paragraph in that look that stands on its own, outside tables, lists and notes, reads like a title (at least four letters and up to 120 characters in up to three lines, beginning with a capital letter or a number, and no sentence), and begins at the left edge of such a heading or has the same middle. Left out are paragraphs without a section number on the first page before any heading in that look, because names and titles of a cover or letterhead stand there, those with other text on the same line, and running headers. There is one finding for each look, which counts all paragraphs and names the pages. Text that cannot be read, or whose look is not known, such as invisible text over a scan, is not compared.",
		Remediation: "Tag the paragraph as a heading of the level that fits its place, or use the heading style in the program that made the file. If it is no title, it can stay as it is.",
	}),
	quality(Definition{
		ID:          "heading-levels-match-numbers",
		Title:       "Heading levels match the section numbers",
		Description: "A numbered heading (H1 and up) whose text begins with a section number has a level that fits this number. A heading 2.1 is on a lower level than the heading 2 of its section, and headings 2.1 and 2.2 that look the same have the same level. A screen reader says the level, so another one tells the reader that a section begins or ends where it does not. A number has parts of one or two digits with full stops between them, may begin with a section sign, and is followed by a space and a word. When the first heading that is found in a section has a number above 3 in its last part, or a heading before it cannot be read, uacheck does not know its section and does not compare it. Letters and Roman numerals are not compared, and neither are headings without a number, however they look, or in invisible text, as over a scan. There is at most one finding for each of the two cases, which counts all headings and names the pages.",
		Remediation: "Give the subsections a level below the heading of their section, for example H3 for 2.1 when 2 is an H2, and give sections with numbers of the same kind the same level.",
	}),
	quality(Definition{
		ID:          "headings-are-titles",
		Title:       "Headings are titles, not running text",
		Description: "A heading (H, or H1 and up) holds a title. Reported are a heading that is running text and one that is the number of a page. Readers with a screen reader use the headings as a list of the sections, and whole paragraphs in it make it useless. Running text has at least 150 letters, or 100 when at least a tenth of the running text in paragraphs looks the same, and ends as a sentence or has the end of a sentence in its first 120 characters. A question does not count as a sentence, and neither does a note in brackets at the end. The number of a page stands in the top or bottom 15% of the page, alone or with the number of all pages, as in 2 of 8, and ends with a digit: 2. is more likely the number of a section. There is at most one finding for each of the two, which counts all headings and names the pages. A heading in invisible text, as over a scan, is not judged. A heading without any text is left to the rule tagged-text-not-only-whitespace.",
		Remediation: "Tag the running text as a paragraph (P). If it begins with a title, tag only the title as a heading. Mark the number of a page as an artifact.",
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

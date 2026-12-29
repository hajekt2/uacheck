package rule

var qualityRules = []Definition{
	quality(Definition{
		ID:          "text-contrast",
		Title:       "Text contrast is sufficient",
		Description: "Visible text stands out from its background by at least 4.5:1, or 3:1 for large text (18 points, or 14 points bold, and larger), so people with low vision can read it. Text marked as an artifact, whitespace-only text, invisible text (rendering mode 3), and text hidden behind a full-page covering image are ignored. Backgrounds are checked for up to 100 pages per document, and drawing stops after a page that takes more than 20 seconds or three failed draws.",
		Remediation: "Darken the text or lighten the background until the ratio is at least 4.5:1, or 3:1 for text of 18 points (14 points bold) and larger.",
	}),
	quality(Definition{
		ID:          "body-text-not-artifact",
		Title:       "Body text is not an artifact",
		Description: "Text with letters in the body area of the page (the visible page box inset by 15% from top and bottom, exempting text covered by a figure with alternative text) is tagged rather than marked as an artifact that assistive technology skips.",
		Remediation: "Tag the text as a paragraph or other structure element.",
	}),
	quality(Definition{
		ID:          "tagged-content-stays-on-page",
		Title:       "Tagged content is on the page",
		Description: "Tagged non-artifact content overlaps the visible area of its page (CropBox clipped to MediaBox), so assistive technology does not read content hidden off the page.",
		Remediation: "Move the content onto the page, or mark it as an artifact if it is not meant to be read.",
	}),
	quality(Definition{
		ID:          "tagged-text-not-only-whitespace",
		Title:       "Tags do not hold only whitespace",
		Description: "Text-bearing structure elements (H, H1 to H6, P, Lbl, Quote, Note, Reference, BibEntry, Code, Annot, L, Table, Caption, and BlockQuote) contain readable text, alternative or replacement text, or visual content rather than being empty or holding only whitespace.",
		Remediation: "Delete the empty tag, or mark the whitespace as an artifact.",
	}),
	quality(Definition{
		ID:          "link-like-text-tagged-link",
		Title:       "Web and email addresses are links",
		Description: "Visible tagged text matching a web address or email address pattern sits inside a Link structure element so readers can recognize and follow it.",
		Remediation: "Make the address a real link and tag it with a Link element.",
	}),
	quality(Definition{
		ID:          "blocks-read-top-down",
		Title:       "Text blocks are read from top to bottom",
		Description: "Reading does not go from one block of text straight to one that stands above it in the same column, or to one on an earlier page. A block is a paragraph, heading, list item, entry of a table of contents or whole table. Two blocks are in one column when they share at least half the width of the narrower one, which columns and sidebars beside each other do not. The upper block has to end above the first line of the lower one by more than half a line, and both need at least two letters. A block on an earlier page counts when it and the block that is read before it are running text: they are in one column with each other, and each with the longest block of its page, which has another block in its column. Boxes and margins beside that are left out, and so is a step from one article (Art) to another. Tables and pages that are wider than high, such as the sheets of a folded leaflet, are left out of the comparison of pages. Not compared at all: what is in a group that has a text to be read instead, figures, formulas, captions, notes, form fields, a page footer that is read before the text or a header that is read after it (blocks with their middle in the bottom or top 15% of the page), a block that goes on at the top of the next column, pages shown turned, and text that is turned, vertical, invisible, written from right to left, outside the visible page, hidden or possibly hidden by a clipping path, or at an unknown place.",
		Remediation: "Compare the order of the tags with the page. If the text is meant to be read from top to bottom, change the order in the structure tree or in the program that made the file. A list item stays in a list: move the whole list, or put the text where the list allows it. If the block is a separate box or sidebar, the order may be right as it is.",
	}),
	quality(Definition{
		ID:          "lines-read-top-down",
		Title:       "Lines in a text block are read in order",
		Description: "The text inside one paragraph, heading, list item, caption, note, table cell or entry of a table of contents is read in the order of its lines: not from a line to one above it in the same column, not back to the left in one line, and not away from the middle of a line and back to the rest of it later. Baselines less than half a line apart are one line, and so is a small raised or lowered character beside the text. Pieces with fewer than two letters or digits, such as bullets, do not count. Not compared: elements with an alternative or replacement text, parts of a text that have one, and text that is turned, vertical, invisible, written from right to left, outside the visible page, hidden or possibly hidden by a clipping path, or at an unknown place.",
		Remediation: "Put the marked content of the element into the order in which the lines are to be read, in its K entry or with the reading-order tool of the program that made the file.",
	}),
	quality(Definition{
		ID:          "replacement-text-matches-page",
		Title:       "Replacement text says what the page shows",
		Description: "A replacement text (ActualText) of a structure element or marked content, and an alternative text (Alt) of a paragraph, heading, list item, cell or span that has only text, says the same as the characters on the page. Reported are a blank ActualText over words, letters or digits; another number in a text that is the same apart from its digits; and a text that lacks at least three of the words with four letters or more that the page shows, and more than half of them. Not reported: a number that is written in another way, a date whose day and month are exchanged, a single other word, and other words where one of the texts has an acronym or as many digits as words, or where digits that only one has can stand for the missing words, up to two for each digit, unless the replacement is just the beginning of the text. An abbreviation of a word counts as the word. A formula may be read in any words. Not compared: text with an image; text that is invisible, turned, hidden or possibly hidden by a clipping path, outside the visible page or written from right to left; and text in a font that does not say for certain which characters it shows, or whose encoding and ToUnicode map do not agree. Whether an alternative text describes a picture is for a person to judge.",
		Remediation: "Compare the text with the page. If it is wrong, correct the ActualText or Alt, or remove it when the text on the page can be read as it is. Do not change it when it repairs text that cannot be read as it is, such as decorated letters.",
	}),
	quality(Definition{
		ID:          "declared-language-fits-text",
		Title:       "The declared language is that of the text",
		Description: "The language that Lang declares for a text is the one that the text seems to be written in, so that a screen reader reads it with the right voice. The text of each paragraph, heading, list item, cell, caption and note is compared with the Lang entry that applies to it: that of a Span in the content, then that of the nearest tag, then that of the document. So are texts that follow each other and are too short on their own, such as the items of a list. A language is recognised by its most common short words, such as articles and prepositions, or by its script. A text in another language needs at least four different such words that the declared language lacks, or three in a sentence, and they have to be a large enough share of its words. All passages with the same mistake that need the same change are one finding: a correction of the document language, a correction of the Lang entries that the tags or the content have, or a new Lang entry. A correction is advised when more than half of the text that an entry is for is in the other language. When it is about more than half of all text, the finding is about the document. Not reported: a text in two languages; a text that may be made of names or titles, with a year or mostly capitalised words, unless it has eight different words of the other language; words of two letters in capitals, such as the codes of countries, and those of three unless the longer words are in capitals too; and languages that are much alike, which are Danish and Norwegian, Czech and Slovak, Croatian, Serbian and Bosnian, Portuguese and Galician, and Dutch and Afrikaans. Text in Chinese characters needs a full stop, because names have none. Nor is a text in the language that a Lang entry on other marked content around it names: the standard ignores that entry, but a reader may use it. The country in a language tag is not compared. Languages that uacheck does not know, figures, formulas, code, bibliography entries and texts with an alternative text are left out.",
		Remediation: "Read the text at the place that the finding names. If the document language is wrong, correct the Lang entry of the catalog, for example in the document properties of the program that made the file. If only a passage is in another language, set the language of that text in the source, or Lang in its tag.",
	}),
}

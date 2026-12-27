package layout

import (
	"context"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// Document, Part and Private give practical placement advice for top-level and special
// grouping elements (informed by ISO 32000-1, 14.8.4.2 and Table 333). They are quality
// advice only and never decide PDF/UA conformance.

// Document checks whether each Document element stands directly at the top of the
// structure tree, not nested inside another element (including a NonStruct wrapper). It
// does not report the absence of a Document element when a file is a fragment with
// another root, nor multiple top-level Document elements. One directly inside a parent
// whose conformance rule already fails it is left to that rule.
func Document(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "document-structure-root", rules.Upward, rules.OfType("Document"))
	if err != nil {
		return rule.Result{}, err
	}
	for _, e := range c.Elements {
		switch parent := rules.Parent(e); {
		case e.Parent == nil:
			c.Pass()
		case parent != nil && ownedByParent(parent):
		case parent == nil:
			c.Warn(e, "document-not-root", "This Document element is wrapped in NonStruct instead of standing directly at the top of the structure tree. Replace the NonStruct wrapper with this Document only if that leaves one top-level element under the structure tree root; otherwise combine its contents and all siblings in reading order into one top-level Document (with no nested Document tags or bare top-level items), preserving any Private elements and keeping linked or annotated text together with its annotation reference (OBJR) under its Link or Annot.")
		case parent.Type == "L":
			c.Warn(e, "document-not-root", "This Document element is directly inside a list (L). Unwrap it or replace it with Div or Sect and move it into the relevant item's LBody or out of the list, keeping any linked or annotated text together with its annotation reference (OBJR) under its Link or Annot.")
		case parent.Type == "Link" || parent.Type == "Annot":
			c.Warn(e, "document-not-root", "This Document element is nested inside a "+parent.Type+". For running inline text, unwrap the Document tag (and any redundant inner P tags) or replace it with Span around inline content only (not around P) so the text and its annotation reference (OBJR) stay together under the "+parent.Type+"; move genuine separate paragraphs into a suitable block container while preserving their links, link scope, reading order and annotations.")
		case parent.Type == "Warichu":
			c.Warn(e, "document-not-root", "This Document element is nested inside a Warichu. Unwrap the Document tag so Warichu directly holds its own text or its WP, WT and WP parts (never place Span, Link or Annot directly under Warichu). Keep any enclosing Link or Annot with its annotation reference (OBJR); if a Link or Annot sits inside this Document, place it around the Warichu only when the whole Warichu text belongs to it, or keep the Link or Annot (with its text and OBJR) inside WT in a WP, WT and WP sequence so its scope stays unchanged.")
		case holdsLine(parent):
			c.Warn(e, "document-not-root", "This Document element is nested inside "+parent.Type+", which holds a line of text. For running inline text, unwrap the Document tag (and any redundant inner P tags) or replace it with Span around inline content only (not around P), keeping any linked or annotated text together with its annotation reference (OBJR) under its Link or Annot; move genuine separate paragraphs into a suitable block container while preserving their links, link scope, reading order and annotations.")
		case parent.Type == "TOCI":
			c.Warn(e, "document-not-root", "This Document element is nested inside a TOCI. Do not leave bare text, images or annotation references (OBJR) directly under TOCI: replace or unwrap this Document so entry content sits in standard TOCI children (Lbl, Reference, P or TOC), keeping any linked text and its OBJR together inside a Link under Reference.")
		case parent.Type == "Document":
			c.Warn(e, "document-not-root", "This Document element is nested inside another Document. Keep one Document at the top; unwrap this inner Document tag or replace it with Part, Sect or Div, preserving reading order and any enclosing Link or Annot with its text and annotation reference (OBJR).")
		default:
			c.Warn(e, "document-not-root", "This Document element is nested inside another element instead of standing directly at the top of the structure tree. Unwrap this nested Document tag or replace it with Sect or Div, keeping any linked or annotated text together with its annotation reference (OBJR) under its Link or Annot.")
		}
	}
	return c.Done()
}

const partInList = "This Part element is directly in a list (L), in none of its items. As practical advice, place top-level Part divisions directly under Document; move this Part out of the list under Document, or if its content belongs to a list item, place it in that item's LBody using Div or Sect instead of Part. Keep any linked or annotated text together with its annotation reference (OBJR) under its Link or Annot."

// Part gives practical placement advice for Part elements. Placing Part directly under
// Document is practical guidance for complete documents, while a document fragment may
// have Part as its top element (ISO 32000-1, 14.8.4.2 and Table 333). Placement
// attributes are not read.
var Part = place("part-element-placement", "Part", repair{topOfFragment, partInList}, func(c *rules.Check, e, parent *facts.Element, _ func(*facts.Element) rules.Layout) {
	switch {
	case parent.Type == "Document":
		c.Pass()
	case parent.Type == "Link" || parent.Type == "Annot":
		c.Warn(e, "part-not-in-document", "This Part element is inside a "+parent.Type+". For running inline text, unwrap the Part tag (and any redundant inner P tags) or replace it with Span around inline content only (not around P) so the text and its annotation reference (OBJR) stay together under the "+parent.Type+"; move genuine separate paragraphs into a suitable block container (or a top-level division directly under Document) while preserving their links, link scope, reading order and annotations.")
	case parent.Type == "Warichu":
		c.Warn(e, "part-not-in-document", "This Part element is inside a Warichu. Unwrap the Part tag so Warichu directly holds its own text or its WP, WT and WP parts (never place Span, Link or Annot directly under Warichu), or move a separate document division directly under Document without splitting linked or annotated text from its annotation reference (OBJR). Keep any enclosing Link or Annot with its OBJR; if a Link or Annot sits inside this Part, place it around the Warichu only when the whole Warichu text belongs to it, or keep the Link or Annot (with its text and OBJR) inside WT in a WP, WT and WP sequence so its scope stays unchanged.")
	case holdsLine(parent):
		c.Warn(e, "part-not-in-document", "This Part element is inside "+parent.Type+", which holds a line of text. For running inline text, unwrap the Part tag (and any redundant inner P tags) or replace it with Span around inline content only (not around P), keeping any linked or annotated text together with its annotation reference (OBJR) under its Link or Annot; move genuine separate paragraphs into a suitable block container (or a top-level division directly under Document) while preserving their links, link scope, reading order and annotations.")
	case parent.Type == "TOCI":
		c.Warn(e, "part-not-in-document", "This Part element is inside a TOCI. Move a document division directly under Document, or replace or unwrap this Part without leaving bare text, images or annotation references (OBJR) directly under TOCI: put entry content in standard TOCI children (Lbl, Reference, P or TOC), keeping any linked text and its OBJR together inside a Link under Reference.")
	default:
		c.Warn(e, "part-not-in-document", "This Part element is inside "+parent.Type+" rather than directly under Document. As practical advice, place Part directly under Document; move it there if it is a top-level division, or unwrap it or replace the Part tag with Sect or Div. Keep any linked or annotated text together with its annotation reference (OBJR) under its Link or Annot.")
	}
})

// Private judges where a Private element itself sits, without traversing or reporting its
// descendants or exposing their text (ISO 32000-1, Table 333). Table 333 defines Private
// as writer-defined application data rather than ordinary document structure; conformance
// rules ignore Private children, so this practical advice keeps Private intact and
// separate from container-specific parts without duplicating a conformance finding.
func Private(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "private-element-placement", rules.Upward, rules.OfType("Private"))
	if err != nil {
		return rule.Result{}, err
	}
	for _, e := range c.Elements {
		switch parent := rules.Parent(e); {
		case parent == nil:
			c.Pass()
		case parent.Type == "":
		case rules.HoldsOnlyParts(parent):
			c.Fail(e, "parent-not-suitable", privateInContainer(parent.Type))
		default:
			c.Pass()
		}
	}
	return c.Done()
}

func privateInContainer(parentType string) string {
	switch parentType {
	case "Table", "TR", "THead", "TBody", "TFoot":
		return "This Private element is directly inside a " + parentType + ". Keep Private intact and separate from table structure: move the whole Private element into a table cell (TD or TH) or beside the table in an enclosing block container such as Document, Sect or Div, preserving reading order and any enclosing Link or Annot with its text and annotation reference (OBJR)."
	case "L":
		return "This Private element is directly inside a list (L). Keep Private intact and separate from list structure: move the whole Private element into the relevant item's LBody or beside the list in an enclosing block container such as Document, Sect or Div, preserving reading order and any enclosing Link or Annot with its text and annotation reference (OBJR)."
	case "TOC":
		return "This Private element is directly inside a TOC. Keep Private intact and separate from table of contents structure: move the whole Private element into the relevant TOCI or beside the TOC in an enclosing block container such as Document, Sect or Div, preserving reading order and any enclosing Link or Annot with its text and annotation reference (OBJR)."
	default:
		// Ruby and Warichu: Warichu can hold text directly, so keep the advice
		// practical and move Private intact beside the element in its enclosing parent.
		return "This Private element is directly inside a " + parentType + ". Keep Private intact and separate from " + parentType + " parts: move the whole Private element beside the " + parentType + " inside its enclosing element (such as P, Link or Annot), preserving reading order and keeping any linked or annotated text together with its annotation reference (OBJR)."
	}
}

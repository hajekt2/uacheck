// Package toc checks how tables of contents are built.
package toc

import (
	"context"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// The rules in this file follow ISO 32000-1, Table 333. ISO 14289-1, 7.1 and 7.2 ask for
// the right standard type as 14.8 of ISO 32000-1 defines it.
//
// Table 333 defines a TOC as "a list made up of" TOCI and other TOC elements. Anything
// else in it is no part of such a list, so it fails. The example in H.8.1 also has a
// caption there, which the rule for Caption judges.
//
// About a TOCI the table only says that its children "may be any of" Lbl, Reference,
// NonStruct, P and TOC. It does not say that others are wrong, and no clause of
// ISO 14289-1 makes the table binding by name, as 7.5 and 7.6 do for tables and lists. So
// another element, such as a Link, leaves the rule undecided.
//
// Text, an image or an annotation directly in a TOCI fails. ISO 14289-1, 7.1 asks for real
// content to be tagged as 14.8 of ISO 32000-1 defines it, and by 14.8.4.2 grouping
// elements, TOCI among them, are used "solely to group other structure elements" and "are
// not directly associated with content items". 14.7.4.1 describes structure elements in
// general and makes no exception for Tagged PDF. Lines and areas alone stay undecided. In
// H.8.1 the leader is content of a NonStruct, not of the TOCI. Text directly in a TOC fails
// too, because it is in no entry of the list.

// Contents judges where a TOC is and what is directly in it.
func Contents(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "toc-element-placement", rules.Related, rules.OfType("TOC"))
	if err != nil {
		return rule.Result{}, err
	}
	around := rules.LayoutsAround()
	for _, e := range c.Elements {
		right := suitsParent(c, e, around)
		holders, kids := inside(e)
		for _, holder := range holders {
			shown, content, err := ownContent(ctx, holder)
			if err != nil {
				return rule.Result{}, err
			}
			switch right = right && shown == facts.ShowsNothing; shown {
			case facts.ShowsNothing:
			case facts.ShowsUnread:
				c.Undecided(content, "content-not-read", "There is content directly in a table of contents (TOC), in none of its entries, that uacheck could not read, so it does not know whether that has to be in one.")
			case facts.ShowsDrawing:
				c.Undecided(content, "drawing-outside-entries", "There are lines or areas directly in a table of contents (TOC), in none of its entries. The standard does not say clearly whether that is allowed.")
			default:
				c.Fail(content, "content-outside-entries", "There is text, an image or an annotation directly in a table of contents (TOC), in none of its entries. Put its title into a Caption at the start. What belongs to an entry goes into an element in a TOCI, not into the TOCI itself: a label into an Lbl, a title or page number into a Reference, a link annotation into a Link inside a Reference, a leader into a NonStruct. Move anything else out of the TOC, or mark decoration as an artifact.")
			}
		}
		if right {
			c.Pass()
		}
		for _, kid := range kids {
			if !mayBeInContents(kid) && !kid.TypeUnknown() {
				c.Fail(kid, "child-not-allowed", "This element is directly in a table of contents (TOC), which may only contain entries (TOCI), other tables of contents and a caption (Caption).")
			}
		}
	}
	return c.Done()
}

// Entry judges where a TOCI is and what is directly in it.
func Entry(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "toci-element-placement", rules.Related, rules.OfType("TOCI"))
	if err != nil {
		return rule.Result{}, err
	}
	for _, e := range c.Elements {
		parent, right := rules.Parent(e), false
		switch {
		case parent != nil && parent.Type == "TOC":
			right = true
		case parent != nil && (rules.PartOfTable(parent) || parent.Type == "LI"): // reported by the rule for the parent
		default:
			c.Fail(e, "not-in-toc", "This entry (TOCI) is not directly in a table of contents (TOC).")
		}
		// Only the entry itself: a NonStruct in it may hold the leader before the page number.
		shown, content, err := ownContent(ctx, e)
		if err != nil {
			return rule.Result{}, err
		}
		switch shown {
		case facts.ShowsNothing:
			if right {
				c.Pass()
			}
		case facts.ShowsUnread:
			c.Undecided(content, "content-not-read", "There is content directly in an entry of a table of contents (TOCI), in none of its elements, that uacheck could not read, so it does not know whether that has to be in one.")
		case facts.ShowsDrawing:
			c.Undecided(content, "drawing-outside-parts", "There are lines or areas directly in an entry of a table of contents (TOCI), in none of its elements. uacheck cannot tell whether they have to be in one.")
		default:
			c.Fail(content, "content-outside-parts", "There is text, an image or an annotation directly in an entry of a table of contents (TOCI), in none of its elements. An entry only groups elements (ISO 14289-1, 7.1; ISO 32000-1, 14.8.4.2). Move it into one: a number into an Lbl, a title or page number into a Reference, a link annotation into a Link inside a Reference, a leader into a NonStruct, or mark decoration as an artifact.")
		}
		_, kids := inside(e)
		for _, kid := range kids {
			if !mayBeInEntry(kid) && !kid.TypeUnknown() {
				c.Undecided(kid, "child-not-listed", "This element is directly in an entry of a table of contents (TOCI). The standard names Lbl, Reference, NonStruct, P and TOC as elements that may be there and does not say clearly whether others are allowed.")
			}
		}
	}
	return c.Done()
}

// An element with a conformance rule of its own that fails it in the same place is not
// judged again here.
var (
	mayBeInContents = either(rules.OfType("TOCI", "TOC", "Caption", "L", "Lbl", "Table", "Ruby", "Warichu"), looseParts)
	mayBeInEntry    = either(rules.OfType("Lbl", "Reference", "P", "TOC", "TOCI"), looseParts)
	// looseParts may be in nothing but the list, table, ruby or warichu they are part of.
	looseParts = rules.OfType("LI", "LBody", "THead", "TBody", "TFoot", "TR", "TH", "TD", "RB", "RT", "RP", "WT", "WP")
)

func either(a, b func(*facts.Element) bool) func(*facts.Element) bool {
	return func(e *facts.Element) bool { return a(e) || b(e) }
}

// suitsParent judges where a TOC is and says whether that is right. layoutAround is from
// rules.LayoutsAround.
func suitsParent(c *rules.Check, e *facts.Element, layoutAround func(*facts.Element) rules.Layout) bool {
	switch parent := rules.Parent(e); {
	case parent == nil:
		c.Warn(e, "element-at-top-level", "This table of contents is at the top of the structure tree, not in a document, part or section.")
	case parent.Type == "TOC":
		return true
	case rules.PartOfTable(parent): // reported by the rule for the parent
	case rules.HoldsOnlyParts(parent):
		name := parent.Type
		if name == "L" {
			name = "list (L)"
		}
		c.Fail(e, "parent-not-suitable", "This table of contents (TOC) is directly in a "+name+". Move it out of the "+name+", into a part of the document such as a section (Sect).")
	case rules.HoldsLine(parent):
		return inLine(c, e, layoutAround(parent))
	default:
		return true
	}
	return false
}

// inLine judges a TOC whose parent contains a line of text and has the layout. An inline
// element with another Placement than Inline is a block (ISO 32000-1, 14.8.4.3.1), so it
// may have one.
func inLine(c *rules.Check, e *facts.Element, layout rules.Layout) bool {
	switch layout {
	case rules.Inline:
		c.Warn(e, "toc-in-line", "The parent of this table of contents contains a line of text.")
	case rules.Block, rules.Floating:
		return true
	default:
		c.Undecided(e, "placement-unknown", "The Placement of the element around this table of contents could not be read or is not a known value, so uacheck does not know whether it is in a line of text.")
	}
	return false
}

// inside returns the elements that are directly in e, and those that may have content of
// it: e itself and each NonStruct there. NonStruct elements only group, and Private ones
// are not to be interpreted (ISO 32000-1, Table 333).
func inside(e *facts.Element) (holders, kids []*facts.Element) {
	var add func(*facts.Element)
	add = func(e *facts.Element) {
		holders = append(holders, e)
		for _, kid := range e.Children {
			switch kid.Type {
			case "NonStruct":
				add(kid)
			case "Private":
			default:
				kids = append(kids, kid)
			}
		}
	}
	add(e)
	return holders, kids
}

// ownContent says what an element shows outside the elements in it, and returns the first
// content item that shows it. A reference that is too damaged to lead to content counts
// only when nothing else does. Blank content shows nothing.
func ownContent(ctx context.Context, e *facts.Element) (facts.Shown, *facts.Content, error) {
	shown, content, err := e.ShowsOwnIn(ctx)
	if err == nil && shown == facts.ShowsNothing && e.DroppedContent() != nil {
		return facts.ShowsUnread, e.DroppedContent(), nil
	}
	return shown, content, err
}

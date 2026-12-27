package figures

import (
	"context"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// BoundingBox checks that a figure says which part of the page it covers. Tools
// need that to show, enlarge or move the figure as a whole. ISO 32000-1, Table
// 344 requires it for a figure that is entirely on one page.
func BoundingBox(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "figure-bounding-box", rules.Alone, rules.OfType("Figure"))
	if err != nil {
		return rule.Result{}, err
	}
	for _, e := range c.Elements {
		// Replacement text stands for the figure, which is then read as text.
		replaced := rules.Text(e.ActualText)
		if replaced == facts.Present {
			continue
		}
		box := e.Attribute("Layout", "BBox")
		if box.State == facts.Present && isRectangle(box) {
			c.Pass()
			continue
		}
		pages, known := pagesOf(e)
		switch {
		case pages > 1:
			c.Pass()
		case pages == 0 && known: // it has no content that a box could surround
		case replaced == facts.Unknown:
			c.Undecided(e, "replacement-text-unreadable", "This figure has no usable bounding box (BBox), and its replacement text (ActualText) could not be read, so uacheck does not know whether it needs one.")
		case box.State == facts.Unknown:
			c.Undecided(e, "bounding-box-unknown", "The layout attributes of this figure could not be read or contradict each other, so uacheck does not know its bounding box (BBox).")
		case !known:
			c.Undecided(e, "figure-pages-unknown", "This figure has no usable bounding box (BBox), and uacheck does not know whether all of it is on one page.")
		case box.State == facts.Present:
			c.Fail(e, "bounding-box-invalid", "The bounding box (BBox) of this figure is not an array of four numbers.")
		default:
			c.Fail(e, "bounding-box-missing", "This figure has no bounding box (BBox).")
		}
	}
	return c.Done()
}

func isRectangle(box facts.Attribute) bool {
	if len(box.Value.Array) != 4 { // any number of figures may share a long one
		return false
	}
	for _, v := range box.Value.Array {
		if v.Kind != "integer" && v.Kind != "real" {
			return false
		}
	}
	return true
}

// pagesOf counts the pages that the content of an element is on, up to two. Known is
// false when there may be content on another one.
func pagesOf(e *facts.Element) (count int, known bool) {
	first := 0
	known = e.Gap() == nil
	var visit func(*facts.Element)
	visit = func(e *facts.Element) {
		for _, content := range e.Content {
			switch {
			case content.Page == 0:
				known = false
			case first == 0:
				first, count = content.Page, 1
			case content.Page != first:
				count = 2
			}
		}
		for _, child := range e.Children {
			visit(child)
		}
	}
	visit(e)
	return count, known
}

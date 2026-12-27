package notes

import (
	"cmp"
	"context"
	"math"
	"slices"
	"sort"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

const (
	referringLinkID = "note-referring-link"
	// linkMargin widens the place a destination names, in default user space units.
	linkMargin = 4
	// maxComparisons bounds how often a note is compared with a destination in one
	// document. Real pages need a few for each note.
	maxComparisons = 1 << 24
)

// ReferringLink advises that a link leads to every Note: the destination of a link
// annotation in a Link element (ISO 32000-1, 14.8.4.4.2 and 12.3.2) is where the
// Note is on its page. The standard does not ask for that, so this is quality
// advice. It judges a Note that has a page and an area on it. Which text refers to
// the Note is not checked.
func ReferringLink(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, referringLinkID, rules.Alone, rules.OfType("Note"))
	if err != nil {
		return rule.Result{}, err
	}
	if len(c.Elements) == 0 {
		return c.Done()
	}
	notes, err := placedNotes(ctx, doc, c)
	if err != nil {
		return rule.Result{}, err
	}
	if len(notes) == 0 {
		return c.Done()
	}
	links, err := linkAreas(ctx, doc)
	if err != nil {
		return rule.Result{}, err
	}
	budget := maxComparisons
	for _, n := range notes {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		found, searched := links.pages[n.page].meets(n.box, &budget)
		switch {
		case found:
			c.Pass()
		case !searched:
			c.Undecided(n.element, "link-match-limit", "There are too many links and notes to compare, so uacheck does not know whether a link leads to this Note.")
		case n.partial:
			c.Undecided(n.element, "note-content-unknown", "No link found leads to this Note, but not all of its content is known, so uacheck does not know where else it is.")
		case links.why != "":
			c.Undecided(n.element, "link-destination-unknown", "No link found leads to this Note, but a link could not be read or followed, so uacheck does not know whether that one does.")
			c.Observed(map[string]any{"reason": links.why})
		default:
			c.Warn(noteTarget{n.element, n.page, n.box}, "note-not-linked", "No link annotation in a Link element has a destination where this Note is on its page.")
		}
	}
	return c.Done()
}

type placedNote struct {
	element *facts.Element
	page    int
	box     facts.Rect
	// partial is set when the note may cover more than box.
	partial bool
}

// placedNotes finds the page and area of each note. A note without either is left
// out, unless something of it is not known.
func placedNotes(ctx context.Context, doc *facts.Document, c *rules.Check) ([]placedNote, error) {
	geo, err := doc.ContentGeometry(ctx)
	if err != nil {
		return nil, err
	}
	var notes []placedNote
	for _, e := range c.Elements {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		partial := !allPlaced(e)
		page := geo.ElementFirstPage(e)
		if page == 0 {
			if partial {
				c.Undecided(e, "note-page-unknown", "uacheck does not know which page this Note is on, so it does not know whether a link leads to it.")
			}
			continue
		}
		box, why, err := geo.ElementBox(ctx, e, page)
		if err != nil {
			return nil, err
		}
		if why != "" {
			c.Undecided(e, "note-box-unknown", "uacheck could not establish where this Note is on its page, so it does not know whether a link leads to it.")
			c.Observed(map[string]any{"reason": why})
			continue
		}
		if pg := geo.Page(page); geo.PageTreeWhy != "" || pg == nil || pg.ContentWhy != "" || pg.Truncated || pg.UnknownFormOwnerWhy != "" {
			partial = true
		}
		switch {
		case box != nil:
			notes = append(notes, placedNote{e, page, *box, partial})
		case partial:
			c.Undecided(e, "note-content-unknown", "Not all content of this Note or its page is known, so uacheck does not know where the Note is or whether a link leads to it.")
		}
	}
	return notes, nil
}

// allPlaced reports whether all content of e is known and on a known page. As for
// the area of an element, Private elements in it do not count.
func allPlaced(e *facts.Element) bool {
	if e.Gap() != nil {
		return false
	}
	for _, c := range e.Content {
		if c.Page == 0 || c.Kind == facts.OtherObject || c.Kind != facts.MarkedContent && c.Object == nil {
			return false
		}
	}
	for _, child := range e.Children {
		if child.Type != "Private" && !allPlaced(child) {
			return false
		}
	}
	return true
}

type documentLinks struct {
	pages map[int]*pageAreas
	// why is set when there may be more destinations than these.
	why string
}

// linkAreas collects where the links of all Link elements lead. Of each element the
// first object reference to a link annotation counts.
func linkAreas(ctx context.Context, doc *facts.Document) (documentLinks, error) {
	links := documentLinks{pages: map[int]*pageAreas{}}
	tree, err := doc.Tree(ctx)
	if err != nil {
		return links, err
	}
	for _, gap := range tree.Gaps() {
		// As among the gaps that are reported, what a Private element lacks does not count.
		if e := gap.Element; gap.Loses && (e == nil || e.Type != "Private" && !e.Hidden()) {
			links.why = cmp.Or(links.why, gap.Reason)
		}
	}
	type target struct {
		page int
		area facts.Rect
	}
	seen := map[target]bool{}
	for _, e := range tree.Elements {
		if err := ctx.Err(); err != nil {
			return links, err
		}
		if e.Hidden() {
			continue
		}
		if e.TypeUnknown() {
			links.why = cmp.Or(links.why, e.TypeWhy)
		}
		if e.Type != "Link" {
			continue
		}
		found := false
		for _, item := range e.Content {
			if item.Kind != facts.Annotation && item.Kind != facts.OtherObject {
				continue
			}
			if item.Object == nil {
				links.why = cmp.Or(links.why, facts.WhyUnreadable)
				continue
			}
			annotation, err := doc.LinkAnnotation(ctx, *item.Object)
			if err != nil {
				return links, err
			}
			if annotation.Link != facts.Present {
				if annotation.Link == facts.Unknown {
					links.why = cmp.Or(links.why, annotation.Why)
				}
				continue
			}
			found = true
			links.why = cmp.Or(links.why, annotation.Why)
			if d := annotation.Destination; d != nil {
				if area, ok := destinationArea(d); ok && !seen[target{d.Page, area}] {
					seen[target{d.Page, area}] = true
					if links.pages[d.Page] == nil {
						links.pages[d.Page] = &pageAreas{}
					}
					links.pages[d.Page].areas = append(links.pages[d.Page].areas, area)
				}
			}
			break
		}
		if e.DroppedContent() != nil || !found && e.Gap() != nil {
			links.why = cmp.Or(links.why, e.Gap().Reason)
		}
	}
	for _, page := range links.pages {
		page.sort()
	}
	return links, nil
}

// destinationArea is the place on its page that a destination names. One that only
// says which page to show, or how far from the left, names none: notes are told
// apart by their height (ISO 32000-1, Table 151). XYZ puts its point at the upper
// left corner of the window, so what is to the right of it is shown too.
func destinationArea(d *facts.Destination) (facts.Rect, bool) {
	switch d.Fit {
	case "XYZ", "FitH", "FitBH":
		if d.Top == nil {
			return facts.Rect{}, false
		}
		area := facts.Rect{X0: -math.MaxFloat64, Y0: *d.Top - linkMargin, X1: math.MaxFloat64, Y1: *d.Top + linkMargin}
		if d.Left != nil {
			area.X0 = *d.Left - linkMargin
		}
		return area, true
	case "FitR":
		if d.Left == nil || d.Bottom == nil || d.Right == nil || d.Top == nil {
			return facts.Rect{}, false
		}
		return facts.Rect{
			X0: min(*d.Left, *d.Right) - linkMargin,
			Y0: min(*d.Bottom, *d.Top) - linkMargin,
			X1: max(*d.Left, *d.Right) + linkMargin,
			Y1: max(*d.Bottom, *d.Top) + linkMargin,
		}, true
	}
	return facts.Rect{}, false
}

// pageAreas are the destinations on one page, ordered by their lower edge.
type pageAreas struct {
	areas []facts.Rect
	// highest[i] is the highest upper edge of areas[:i+1].
	highest []float64
}

func (p *pageAreas) sort() {
	slices.SortFunc(p.areas, func(a, b facts.Rect) int { return cmp.Compare(a.Y0, b.Y0) })
	p.highest = make([]float64, len(p.areas))
	for i, area := range p.areas {
		p.highest[i] = area.Y1
		if i > 0 {
			p.highest[i] = max(area.Y1, p.highest[i-1])
		}
	}
}

// meets reports whether an area overlaps box. Searched is false when the budget ran
// out before that was known.
func (p *pageAreas) meets(box facts.Rect, budget *int) (found, searched bool) {
	if p == nil {
		return false, true
	}
	below := sort.Search(len(p.areas), func(i int) bool { return p.areas[i].Y0 >= box.Y1 })
	for i := below - 1; i >= 0 && p.highest[i] > box.Y0; i-- {
		if *budget == 0 {
			return false, false
		}
		*budget--
		if p.areas[i].Overlaps(box) {
			return true, true
		}
	}
	return false, true
}

// noteTarget adds the page and area that were judged to the place of a Note.
type noteTarget struct {
	element *facts.Element
	page    int
	box     facts.Rect
}

func (t noteTarget) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	l, id, err := t.element.Locate(ctx)
	if err != nil {
		return rule.Location{}, rule.Identity{}, err
	}
	if l.Page != t.page {
		l.MCIDs, l.MCIDsTruncated = nil, false
	}
	l.On, l.Why, l.Page = rule.OnElement, "", t.page
	box := t.box.BBox()
	if !slices.ContainsFunc(box[:], func(v float64) bool { return math.IsNaN(v) || math.IsInf(v, 0) }) {
		l.BBox = &box
	}
	return l, id, nil
}

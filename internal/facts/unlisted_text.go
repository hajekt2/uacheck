package facts

import (
	"cmp"
	"context"
	"slices"

	"ua1.dev/uacheck/internal/pdf"
)

// UnlistedText is visible text of one page, or of one form on it, whose marked content the parent
// tree gives to an element while no element lists it.
type UnlistedText struct {
	Page        int
	FormRef     *pdf.Ref
	FormOrdinal int // 1-based among the forms on the page that are named here, 0 for the page
	Count       int // of text operations
	// MCIDs are the first identifiers, in the order in which the text is painted.
	MCIDs []int
}

// maxUnlistedMCIDs is how many identifiers UnlistedText names.
const maxUnlistedMCIDs = 10

// WhyUnlistedGraphics is the reason when no element lists an image, a path or a shading. It may show
// nothing of its own: some programs write such images behind text, in the shape of its letters.
const WhyUnlistedGraphics = "graphics-not-in-structure-tree"

// contentListing says which marked content the elements list. An element refers to its content
// with K (ISO 32000-1, 14.7.4). The parent tree is only a way to find the element from the content
// (14.7.4.4), so an entry there does not put anything into the structure tree.
type contentListing struct {
	pages   map[markedLeaf]bool // the stream is zero
	streams *structureLinks
	// anywhere has the elements that list an identifier for a page that is not known.
	anywhere map[int][]*Element
}

func (t *Tree) contentListing() *contentListing {
	l := &contentListing{pages: map[markedLeaf]bool{}, streams: t.streamLinks(), anywhere: map[int][]*Element{}}
	for _, c := range t.contents {
		switch {
		case c.Kind != MarkedContent:
		case c.Page == 0:
			l.anywhere[c.MCID] = append(l.anywhere[c.MCID], c.element)
		case c.Stream == nil:
			l.pages[markedLeaf{page: c.Page, mcid: c.MCID}] = true
		}
	}
	return l
}

func leafOf(s *MarkedSequence) markedLeaf {
	m := markedLeaf{page: s.Page, mcid: s.MCID}
	if s.Stream != nil {
		m.stream = *s.Stream
	}
	return m
}

func (l *contentListing) has(m markedLeaf) bool {
	if m.stream == (pdf.Ref{}) {
		return l.pages[m]
	}
	return l.streams.marks[m.stream][m.mcid] || l.streams.objects[m.stream]
}

// lists says whether an element lists the sequence or one around it.
func (l *contentListing) lists(g *ContentGeometry, s *MarkedSequence) (State, string) {
	state, why := Absent, ""
	for ; s != nil; s = s.Parent {
		// Some files name the page for content in a form, without the form.
		onPage := s.Stream != nil && s.Owner != nil && l.pages[markedLeaf{page: s.Page, mcid: s.MCID}] &&
			len(g.OwnedFormSequencesFor(s.Page, s.Owner, s.MCID)) > 0
		// The parent tree fills in for an element that lists the identifier without a page.
		byOwner := s.HasMCID && s.Owner != nil && slices.Contains(l.anywhere[s.MCID], s.Owner)
		switch {
		case s.HasMCID && (l.has(leafOf(s)) || onPage) || byOwner, s.Stream != nil && l.streams.objects[*s.Stream]:
			return Present, ""
		case state == Unknown:
		case s.MCIDWhy != "":
			state, why = Unknown, s.MCIDWhy
		case s.HasMCID && len(l.anywhere[s.MCID]) > 0:
			state, why = Unknown, WhyNoPage
		}
	}
	if state == Absent && l.streams.lost != "" {
		return Unknown, l.streams.lost
	}
	return state, why
}

// UnlistedText returns the visible text that belongs to no element although the parent tree names
// one for it, and where uacheck cannot tell. Content without an entry in the parent tree is left to
// ContentMarking.
func (d *Document) UnlistedText(ctx context.Context) ([]UnlistedText, []ContentMarkingGap, error) {
	marking, err := d.ContentMarking(ctx)
	if err != nil {
		return nil, nil, err
	}
	tree, err := d.Tree(ctx)
	if err != nil {
		return nil, nil, err
	}
	listing := tree.contentListing()
	suspects, pages := map[markedLeaf]bool{}, map[int]bool{}
	for _, m := range marking.marked {
		if !listing.has(m) {
			suspects[m], pages[m.page] = true, true
		}
	}
	if len(pages) == 0 {
		return nil, nil, nil
	}
	g, err := d.ContentGeometry(ctx)
	if err != nil {
		return nil, nil, err
	}
	var list []UnlistedText
	var gaps []ContentMarkingGap
	seen := map[string]int{} // the gap for a reason
	for number := 1; number <= len(d.PDF.Pages); number++ {
		page := g.Page(number)
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if !pages[number] || page == nil {
			continue
		}
		found, why := listing.unlistedText(g, page, suspects)
		list = append(list, found...)
		if why = cmp.Or(page.ContentWhy, why); why == "" {
			continue
		}
		if i, ok := seen[why]; ok {
			gaps[i].Later++
			continue
		}
		seen[why] = len(gaps)
		gaps = append(gaps, ContentMarkingGap{Page: number, Why: why})
	}
	return list, gaps, nil
}

func (l *contentListing) unlistedText(g *ContentGeometry, page *PageGeometry, suspects map[markedLeaf]bool) (list []UnlistedText, why string) {
	places := map[pdf.Ref]int{} // index in list
	forms := 0
	for _, s := range page.Sequences {
		if !s.HasMCID || s.UnderArtifact || !suspects[leafOf(s)] {
			continue
		}
		listed, listedWhy := l.lists(g, s)
		if listed == Present {
			continue
		}
		texts, textsWhy := page.visibleTexts(s)
		if listed == Unknown && (texts > 0 || textsWhy != "") {
			textsWhy = listedWhy
		}
		if listed == Unknown || texts == 0 {
			why = cmp.Or(why, textsWhy)
			continue
		}
		var stream pdf.Ref
		if s.Stream != nil {
			stream = *s.Stream
		}
		i, ok := places[stream]
		if !ok {
			i = len(list)
			places[stream] = i
			one := UnlistedText{Page: page.Page, FormRef: cloneMarkingRef(s.Stream)}
			if s.Stream != nil {
				forms++
				one.FormOrdinal = forms
			}
			list = append(list, one)
		}
		list[i].Count += texts
		if len(list[i].MCIDs) < maxUnlistedMCIDs {
			list[i].MCIDs = append(list[i].MCIDs, s.MCID)
		}
	}
	return list, why
}

// visibleTexts counts the texts that s paints itself on the page, other than spaces. Whatever has
// an element of its own in s is not counted. When s may show more, it says why.
func (p *PageGeometry) visibleTexts(s *MarkedSequence) (count int, why string) {
	why = s.ItemsWhy
	for i := range s.Items {
		item := &s.Items[i]
		if item.Kind == ItemNestedSequence {
			if n := item.Nested; !n.UnderArtifact && (!n.HasMCID || n.OwnerState == Absent) {
				c, w := p.visibleTexts(n)
				count, why = count+c, cmp.Or(why, w)
			}
			continue
		}
		if item.Kind == ItemTextRun && (item.Painted == Absent || !item.HasNonWS && item.TextWhy == "") {
			continue
		}
		if item.Box != nil && p.VisibleBox != nil && !item.Box.Overlaps(*p.VisibleBox) {
			continue
		}
		switch {
		case item.Kind != ItemTextRun:
			why = cmp.Or(why, WhyUnlistedGraphics)
		case item.Painted == Unknown:
			why = cmp.Or(why, WhyUnreadable)
		case !item.HasNonWS:
			why = cmp.Or(why, item.TextWhy)
		case item.Box == nil || p.VisibleBox == nil:
			why = cmp.Or(why, item.BoxWhy, p.BoxWhy, WhyUnreadable)
		default:
			count++
		}
	}
	return count, why
}

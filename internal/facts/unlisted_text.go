package facts

import (
	"cmp"
	"context"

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

const (
	// WhyUnlistedGraphics is the reason when no element lists an image, a path or a shading. It may
	// show nothing of its own: some programs write such images behind text, in the shape of its
	// letters.
	WhyUnlistedGraphics = "graphics-not-in-structure-tree"
	// WhyUnlistedObject is the reason when no element lists an XObject that belongs to the
	// structure as a whole. What it shows is not looked at.
	WhyUnlistedObject = "object-not-in-structure-tree"
	// WhyRepeatedMCID is the reason when an element lists an identifier that several visible texts
	// of one stream have. It may mean one of them only.
	WhyRepeatedMCID = "mcid-repeated"
)

// markedLeaf is a marked-content sequence. Stream is the form that has it, and zero for the page.
type markedLeaf struct {
	page   int
	stream pdf.Ref
	mcid   int
}

// contentListing says which marked content the elements list. An element refers to its content
// with K (ISO 32000-1, 14.7.4). The parent tree is only a way to find the element from the content
// (14.7.4.4), so an entry there does not put anything into the structure tree.
type contentListing struct {
	pages   map[markedLeaf]bool // the stream is zero
	streams *structureLinks
	// anywhere has the identifiers that elements list for a page that is not known.
	anywhere map[int]bool
}

func (t *Tree) contentListing() *contentListing {
	l := &contentListing{pages: map[markedLeaf]bool{}, streams: t.streamLinks(), anywhere: map[int]bool{}}
	for _, c := range t.contents {
		switch {
		case c.Kind != MarkedContent || c.Stream != nil:
		case c.Page == 0:
			l.anywhere[c.MCID] = true
		default:
			l.pages[markedLeaf{page: c.Page, mcid: c.MCID}] = true
		}
	}
	return l
}

func (l *contentListing) has(m markedLeaf) bool {
	if l == nil {
		return false
	}
	if m.stream == (pdf.Ref{}) {
		return l.pages[m]
	}
	return l.streams.marks[m.stream][m.mcid]
}

// lists says whether an element lists one of the open sequences or forms.
func (l *contentListing) lists(page int, stack []mcFrame) (State, string) {
	why := l.streams.lost
	for _, f := range stack {
		switch {
		case f.numbered && l.has(markedLeaf{page, f.stream, f.number}), l.streams.objects[f.stream]:
			return Present, ""
		case f.assoc == Unknown:
			why = cmp.Or(why, f.assocWhy, WhyUnreadable)
		case f.numbered && f.stream == (pdf.Ref{}) && l.anywhere[f.number]:
			why = cmp.Or(why, WhyNoPage)
		}
	}
	if why != "" {
		return Unknown, why
	}
	return Absent, ""
}

// UnlistedText returns the visible text that belongs to no element although the parent tree names
// one for it, and where uacheck cannot tell. Content without an entry in the parent tree is left to
// ContentMarking.
func (d *Document) UnlistedText(ctx context.Context) ([]UnlistedText, []ContentMarkingGap, error) {
	marking, err := d.ContentMarking(ctx)
	if err != nil {
		return nil, nil, err
	}
	pages := map[int]bool{}
	for m := range marking.unlisted {
		pages[m.page] = true
	}
	for m := range marking.repeated {
		pages[m.page] = true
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
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		page := g.Page(number)
		if !pages[number] || page == nil {
			continue
		}
		found, why := marking.unlistedText(page)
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

func (m *ContentMarking) unlistedText(page *PageGeometry) (list []UnlistedText, why string) {
	places := map[pdf.Ref]int{} // index in list
	forms := 0
	shown := map[markedLeaf]bool{}
	for _, s := range page.Sequences {
		leaf := markedLeaf{page: s.Page, mcid: s.MCID}
		if s.Stream != nil {
			leaf.stream = *s.Stream
		}
		doubt, unlisted := m.unlisted[leaf]
		if !s.HasMCID || s.UnderArtifact || !unlisted && !m.repeated[leaf] {
			continue
		}
		texts, textsWhy := visibleTexts(s)
		if !unlisted {
			if texts > 0 && shown[leaf] {
				why = cmp.Or(why, WhyRepeatedMCID)
			}
			shown[leaf] = shown[leaf] || texts > 0
			continue
		}
		if doubt != "" || texts == 0 {
			if texts > 0 || textsWhy != "" {
				why = cmp.Or(why, doubt, textsWhy)
			}
			continue
		}
		i, ok := places[leaf.stream]
		if !ok {
			i = len(list)
			places[leaf.stream] = i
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

// visibleTexts counts the texts that s shows itself, other than spaces. Whatever has an element of
// its own in s is not counted. When s may show more, it says why.
func visibleTexts(s *MarkedSequence) (count int, why string) {
	why = s.ItemsWhy
	for i := range s.Items {
		switch item := &s.Items[i]; {
		case item.Kind == ItemNestedSequence:
			if n := item.Nested; !n.UnderArtifact && (!n.HasMCID || n.OwnerState == Absent) {
				c, w := visibleTexts(n)
				count, why = count+c, cmp.Or(why, w)
			}
		case item.Kind != ItemTextRun:
			why = cmp.Or(why, WhyUnlistedGraphics)
		case item.Shown == Absent || !item.HasNonWS && item.TextWhy == "":
		case item.Shown == Unknown:
			why = cmp.Or(why, item.ShownWhy)
		case !item.HasNonWS:
			why = cmp.Or(why, item.TextWhy)
		default:
			count++
		}
	}
	return count, why
}

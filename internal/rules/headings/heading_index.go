package headings

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strings"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdf"
)

const (
	// maxTitle is the longest heading or entry, in characters, that is compared.
	maxTitle = 2_000
	// maxOther is how much of other text on a page is compared.
	maxOther = 400
	// maxInner is the most parts of an entry that are read on their own.
	maxInner = 4
	// A word in more headings than these, or than this share of all, says nothing about
	// one of them.
	commonHeadings = 3
	commonShare    = 0.05
	// maxTitleSteps bounds how often a heading is looked at for an entry in one
	// document. The index finds nearly all of them, so real files need few.
	maxTitleSteps = 1 << 24
)

// whyNoText is the reason for something that is only drawn, such as an image.
const whyNoText = "no-text"

// headingIndex finds the headings of a document by page and title.
type headingIndex struct {
	geometry *facts.ContentGeometry
	wordings *facts.WordingReader
	steps    int // left of maxTitleSteps

	byElement  map[*facts.Element]*heading
	elements   map[pdf.Ref]*facts.Element
	pages      map[int]*pageHeadings
	everywhere titleIndex
	counts     map[string]int // of the headings with a word
	// incomplete is the reason why there may be another heading on a page.
	incomplete string

	// others are the elements with text of their own that belong to no heading or table
	// of contents, by their first page. The text of a page is read when it is asked for.
	others    map[int][]*facts.Element
	otherText *facts.WordingReader
	texts     map[int]pageTexts
	floors    map[int]float64
}

// pageTexts has how the elements on a page begin that are in no heading.
type pageTexts struct{ captions, others []title }

// wording is what a heading or an entry says.
type wording struct {
	// titles are its readings. Each has all of its text. There are none when it is not
	// known, or when there is no text.
	titles []title
	// inner are readings of a part that may stand for all of it, such as the text
	// without a label (Lbl).
	inner []title
	// words are the keywords of the titles.
	words []string
	why   string
	// described is set when there is a figure or an alternate description too, and drawn
	// when there is anything that is not text. Either can stand for more words.
	described, drawn bool
}

func (w *wording) loose() bool {
	return slices.ContainsFunc(w.titles, func(t title) bool { return t.loose })
}

// addInner adds readings of a part. A label may be in the rest.
func (w *wording) addInner(titles []title) {
	for _, t := range titles {
		if len(t.labels) == 0 {
			t.labels = []string{otherLabel}
		}
		w.inner = append(w.inner, t)
	}
}

type heading struct {
	wording
	element *facts.Element
	pages   []int
	boxes   map[int]headingBox
}

type headingBox struct {
	box *facts.Rect
	why string
}

// pageHeadings are the headings with something on one page.
type pageHeadings struct {
	index    titleIndex
	headings []*heading
	loose    []*heading // those with a loose title
	words    map[string]bool
	// unread is the reason why a heading on the page has no known text.
	unread string
	// graphic is set when a heading on the page has more in it than text.
	graphic bool
}

func readHeadings(ctx context.Context, doc *facts.Document) (*headingIndex, error) {
	tree, err := doc.Tree(ctx)
	if err != nil {
		return nil, err
	}
	geometry, err := doc.ContentGeometry(ctx)
	if err != nil {
		return nil, err
	}
	wordings, err := doc.Wordings(ctx)
	if err != nil {
		return nil, err
	}
	x := &headingIndex{
		geometry: geometry, wordings: wordings, steps: maxTitleSteps,
		byElement: map[*facts.Element]*heading{}, elements: map[pdf.Ref]*facts.Element{}, pages: map[int]*pageHeadings{},
		everywhere: titleIndex{}, counts: map[string]int{},
		others: map[int][]*facts.Element{}, texts: map[int]pageTexts{}, floors: map[int]float64{},
	}
	if x.otherText, err = doc.Wordings(ctx); err != nil {
		return nil, err
	}
	for _, gap := range tree.Gaps() {
		// What a Private element lacks does not count.
		if e := gap.Element; gap.Loses && (e == nil || e.Type != "Private" && !e.Hidden()) {
			x.incomplete = cmp.Or(x.incomplete, gap.Reason)
		}
	}
	for _, e := range tree.Elements {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if e.Ref != nil {
			x.elements[*e.Ref] = e
		}
		if e.Hidden() {
			continue
		}
		if e.TypeUnknown() {
			x.incomplete = cmp.Or(x.incomplete, e.TypeWhy)
		}
		if !e.IsHeading() || inEntry(e) {
			if len(e.Content) > 0 {
				page := geometry.ElementFirstPage(e)
				x.others[page] = append(x.others[page], e)
			}
			continue
		}
		w, err := x.readHeading(ctx, e)
		if err != nil {
			return nil, err
		}
		if len(w.titles) == 0 && w.why == "" {
			continue // an empty element
		}
		x.add(&heading{wording: *w, element: e, pages: pagesOf(geometry, e), boxes: map[int]headingBox{}})
	}
	return x, nil
}

// textsOn reads what is on a page in elements other than headings.
func (x *headingIndex) textsOn(ctx context.Context, page int) (pageTexts, error) {
	if known, ok := x.texts[page]; ok {
		return known, nil
	}
	var texts pageTexts
	for _, e := range x.others[page] {
		list := &texts.others
		for up := e; up != nil && list != nil; up = up.Parent {
			switch {
			case up.IsHeading(), up.Type == "TOC", up.Type == "TOCI":
				list = nil
			case up.Type == "Caption":
				list = &texts.captions
			}
		}
		if list == nil {
			continue
		}
		read, err := x.otherText.Read(ctx, e, maxOther, notOfHeading)
		if err != nil {
			return pageTexts{}, err
		}
		for _, text := range []string{read.Spoken, read.Shown} {
			if found, _ := parts(text); len(found) > 0 {
				*list = append(*list, newTitle(found))
			}
		}
	}
	x.texts[page] = texts
	return texts, nil
}

// begins reports whether one of the texts begins with a title. Known is false when the
// limit was reached.
func (x *headingIndex) begins(texts, titles []title) (found, known bool) {
	for _, t := range titles {
		for _, text := range texts {
			if x.steps--; x.steps < 0 {
				return false, false
			}
			if t.words != "" && strings.HasPrefix(text.words, t.words) && t.sameLabel(text) || t.maybeIn(text) && strings.HasPrefix(text.whole, t.whole) {
				return true, true
			}
		}
	}
	return false, true
}

// floor is the lower edge of the lowest tagged content on a page.
func (x *headingIndex) floor(page int) float64 {
	if known, ok := x.floors[page]; ok {
		return known
	}
	floor := math.Inf(1)
	for _, s := range x.geometry.Page(page).Sequences {
		if s.HasMCID && !s.UnderArtifact && s.OwnBox != nil && (s.OwnHasNonWS || s.OwnHasVisualNonText) {
			floor = min(floor, s.OwnBox.Y0)
		}
	}
	x.floors[page] = floor
	return floor
}

func (x *headingIndex) add(h *heading) {
	x.byElement[h.element] = h
	if len(h.pages) == 0 {
		x.incomplete = cmp.Or(x.incomplete, facts.WhyNoPage)
	}
	if len(h.pages) > 0 {
		x.everywhere.add(h)
	}
	for _, word := range h.words {
		x.counts[word]++
	}
	for _, at := range h.pages {
		page := x.pages[at]
		if page == nil {
			page = &pageHeadings{index: titleIndex{}, words: map[string]bool{}}
			x.pages[at] = page
		}
		page.headings = append(page.headings, h)
		if h.loose() {
			page.loose = append(page.loose, h)
		}
		page.index.add(h)
		for _, word := range h.words {
			page.words[word] = true
		}
		if len(h.titles) == 0 {
			page.unread = cmp.Or(page.unread, h.why)
		}
		page.graphic = page.graphic || h.drawn || h.described
	}
}

// common reports whether so many headings have a word that it does not tell them apart.
func (x *headingIndex) common(word string) bool {
	n := x.counts[word]
	return n > commonHeadings && float64(n) > commonShare*float64(len(x.byElement))
}

// box is the area of a heading on one of its pages, or the reason why that is not known.
func (x *headingIndex) box(ctx context.Context, h *heading, page int) (*facts.Rect, string, error) {
	known, ok := h.boxes[page]
	if !ok {
		box, why, err := x.geometry.ElementBox(ctx, h.element, page)
		if err != nil {
			return nil, "", err
		}
		known = headingBox{box, why}
		h.boxes[page] = known
	}
	return known.box, known.why, nil
}

// pagesOf returns every page with content of an element or, when it has none, the page
// that the element names.
func pagesOf(geometry *facts.ContentGeometry, e *facts.Element) (pages []int) {
	seen := map[int]bool{0: true}
	var walk func(*facts.Element)
	walk = func(e *facts.Element) {
		for _, c := range e.Content {
			if !seen[c.Page] {
				seen[c.Page] = true
				pages = append(pages, c.Page)
			}
		}
		for _, kid := range e.Children {
			if !notOfHeading(kid) {
				walk(kid)
			}
		}
	}
	walk(e)
	if first := geometry.ElementFirstPage(e); len(pages) == 0 && first != 0 {
		pages = []int{first}
	}
	return pages
}

// notOfEntry selects elements in an entry that are no part of it: other entries, and
// Private elements, which are not to be interpreted (ISO 32000-1, Table 333).
func notOfEntry(e *facts.Element) bool {
	return e.Type == "TOC" || e.Type == "TOCI" || e.Type == "Private" || e.TypeUnknown()
}

// notOfHeading does the same for a heading. Another heading in it stands for itself.
func notOfHeading(e *facts.Element) bool { return e.IsHeading() || notOfEntry(e) }

// inEntry reports whether an element is in an entry of a table of contents.
func inEntry(e *facts.Element) bool {
	for ; e != nil; e = e.Parent {
		if e.Type == "TOCI" {
			return true
		}
	}
	return false
}

func (x *headingIndex) readHeading(ctx context.Context, e *facts.Element) (*wording, error) {
	return x.read(ctx, e, notOfHeading, readings)
}

// readEntry returns the wording of an entry. The text of a Reference or Link in it may
// stand for all of it, because leaders and other remarks can be outside of these.
func (x *headingIndex) readEntry(ctx context.Context, e *facts.Element) (*wording, error) {
	w, err := x.read(ctx, e, notOfEntry, entryTitles)
	if err != nil || len(w.titles) == 0 {
		return w, err
	}
	var inside []*facts.Element
	var walk func(*facts.Element)
	walk = func(e *facts.Element) {
		for _, kid := range e.Children {
			if notOfEntry(kid) || len(inside) == maxInner {
				continue
			}
			if kid.Type == "Reference" || kid.Type == "Link" {
				inside = append(inside, kid)
			}
			walk(kid)
		}
	}
	walk(e)
	for _, kid := range inside {
		part, err := x.read(ctx, kid, notOfEntry, entryTitles)
		if err != nil {
			return nil, err
		}
		w.addInner(part.titles)
	}
	w.inner = slices.DeleteFunc(w.inner, func(t title) bool { return !t.hasLetters() })
	return w, nil
}

// read reads an element without what skip selects. The function makes titles of its text.
func (x *headingIndex) read(ctx context.Context, e *facts.Element, skip func(*facts.Element) bool, titles func([]part) []title) (*wording, error) {
	all, err := x.wordings.Read(ctx, e, maxTitle, skip)
	if err != nil {
		return nil, err
	}
	w := &wording{described: all.Described, drawn: all.Drawn}
	bare, err := x.wordings.Read(ctx, e, maxTitle, func(e *facts.Element) bool { return e.Type == "Lbl" || skip(e) })
	if err != nil {
		return nil, err
	}
	readable := func(text, why string) []part {
		list, ok := parts(text)
		if why != "" || !ok {
			w.why = cmp.Or(w.why, why, facts.WhyBadText)
			return nil
		}
		return list
	}
	add := func(list []part) {
		if len(list) == 0 {
			return
		}
		w.titles = append(w.titles, titles(list)...)
		words := keywords(list, longWord)
		if len(words) == 0 {
			words = keywords(list, shortWord)
		}
		w.words = append(w.words, words...)
	}
	add(readable(all.Spoken, all.SpokenWhy))
	if all.Shown != all.Spoken {
		add(readable(all.Shown, all.ShownWhy))
	}
	if list := readable(bare.Spoken, bare.SpokenWhy); bare.Spoken != all.Spoken && len(list) > 0 {
		w.addInner(titles(list))
	}
	slices.Sort(w.words)
	w.words = slices.Compact(w.words)
	if len(w.titles) == 0 && w.why == "" && (all.Drawn || all.Described) {
		w.why = whyNoText
	}
	return w, nil
}

package facts

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strings"
)

// maxSpokenText bounds the bytes of all passages. Any number of elements may share an ActualText.
const maxSpokenText = 16 << 20

// SpokenText is the text of one paragraph, heading, list item, cell or the like that is on one page and
// has its language from one place, as it is read: with ActualText in place of what it replaces.
type SpokenText struct {
	Element *Element
	Text    string
	SpokenLanguage
	// Page and Box are where the text begins. Box is nil when the area is not known.
	Page int
	Box  *Rect
}

// SpokenLanguage is the language that is declared for a text.
type SpokenLanguage struct {
	// Lang is the primary language subtag in lower case, such as "en". It is empty when no language
	// is declared or it is not known which.
	Lang string
	// From is the element with the entry. It is nil for the entry of the catalog, and for one of
	// marked content, which Marked says.
	From   *Element
	Marked bool
	// Ignored is a different subtag from the marked content around the text, where the standard
	// ignores it. Some readers may not.
	Ignored string
}

// notSpoken has the types whose text is no running text in the language of the document, or is
// not read as it is.
var notSpoken = map[string]bool{
	"Figure": true, "Formula": true, "Code": true, "BibEntry": true, "Reference": true,
	"Private": true, "Annot": true, "Ruby": true, "Warichu": true, "Lbl": true,
}

type spokenPlace struct {
	block *Element
	SpokenLanguage
	// replaced is the outermost element whose ActualText is read instead of what is in it.
	replaced *Element
	left     bool // out, with everything below
	// unknown says that it is not known which tag some content belongs to.
	unknown bool
}

// SpokenTexts returns the text of the document in reading order, and what could not be read.
func (d *Document) SpokenTexts(ctx context.Context) (texts []*SpokenText, unread []Unread, err error) {
	tree, err := d.Tree(ctx)
	if err != nil {
		return nil, nil, err
	}
	g, err := d.ContentGeometry(ctx)
	if err != nil {
		return nil, nil, err
	}
	catalog, err := d.CatalogLanguage(ctx)
	if err != nil {
		return nil, nil, err
	}
	complete, pages := readCompletely(tree, g)
	declared := catalog.Primary != ""
	places := make([]spokenPlace, len(tree.Elements))
	for i, e := range tree.Elements { // parents first
		p := spokenPlace{SpokenLanguage: SpokenLanguage{Lang: catalog.Primary}}
		if e.Parent != nil {
			p = places[e.Parent.index]
		}
		if e.Lang.State != Absent || e.ListedAgain() { // else it is not known what is around it
			p.SpokenLanguage = SpokenLanguage{From: e}
			if e.Lang.State == Present && e.Lang.Why == "" {
				p.Lang, _ = parseLanguageTag(e.Lang.Value)
			}
		}
		p.left = p.left || notSpoken[e.Type] || e.TypeUnknown() || e.hidden || e.Alt.State != Absent || e.ActualText.State == Unknown
		if p.replaced == nil && (e.Type == "Note" || !inlineTypes[e.Type] || p.block == nil) {
			p.block = e
		}
		if p.replaced == nil && e.ActualText.State == Present {
			p.replaced = e
		}
		places[i], declared = p, declared || p.Lang != ""
	}
	r := spokenReader{places: places, languages: map[*MarkedSequence]SpokenLanguage{nil: {Lang: catalog.Primary}}, read: map[*MarkedSequence]bool{}, known: map[spokenKey]*spokenPart{}, bytes: maxSpokenText}
	done := map[*Element]bool{} // whose ActualText was read
	for _, c := range tree.contents {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		p := places[c.element.index]
		if c.Kind != MarkedContent || p.left || !complete[c.Page] {
			continue
		}
		if e := p.replaced; e != nil {
			if !done[e] {
				done[e] = true
				r.passage(places[e.index], c.Page).add(e.ActualText.Value, &r.bytes)
			}
			continue
		}
		for _, s := range g.SequencesOf(c) {
			at := p
			at.SpokenLanguage = r.language(s)
			r.sequence(at, s)
		}
	}
	if unread = r.unread; declared { // else those pages have no text with a language to compare
		unread = append(pages, unread...)
	}
	if r.bytes < 0 {
		unread = append(unread, Unread{Why: WhyPageContentLimit})
	}
	for _, t := range r.list {
		t.Text = t.text.String()
		texts = append(texts, &t.SpokenText)
	}
	return texts, unread, nil
}

type spokenKey struct {
	block *Element
	SpokenLanguage
	page int
}

type spokenPart struct {
	SpokenText
	text strings.Builder
	last *PaintedItem
}

type spokenReader struct {
	places    []spokenPlace // of the elements
	languages map[*MarkedSequence]SpokenLanguage
	list      []*spokenPart
	known     map[spokenKey]*spokenPart
	read      map[*MarkedSequence]bool
	now       *spokenPart
	unread    []Unread // one for each page and reason
	bytes     int      // that are left of maxSpokenText
}

// passage returns the text that something at a place belongs to. A space parts it from what was
// read between.
func (r *spokenReader) passage(p spokenPlace, page int) *spokenPart {
	if p.unknown {
		p.SpokenLanguage = SpokenLanguage{}
	}
	key := spokenKey{p.block, p.SpokenLanguage, page}
	t := r.known[key]
	if t == nil {
		t = &spokenPart{SpokenText: SpokenText{Element: p.block, SpokenLanguage: p.SpokenLanguage, Page: page}}
		r.known[key], r.list = t, append(r.list, t)
	}
	if t != r.now {
		t.text.WriteByte(' ')
		t.last, r.now = nil, t
	}
	return t
}

func (t *spokenPart) add(text string, left *int) {
	if *left -= len(text); *left >= 0 {
		t.text.WriteString(text)
	}
}

func (r *spokenReader) sequence(p spokenPlace, s *MarkedSequence) {
	if r.read[s] || s.UnderArtifact || s.Alt.State != Absent || s.ActualText.State == Unknown {
		return
	}
	r.read[s] = true
	p.unknown = p.unknown || s.MCIDWhy != "" || s.HasMCID && s.Owner == nil && s.OwnerState != Absent
	if s.ActualText.State == Present {
		r.passage(p, s.Page).add(s.ActualText.Value, &r.bytes)
		return
	}
	for i := range s.Items {
		switch item := &s.Items[i]; item.Kind {
		case ItemTextRun:
			why := item.TextWhy
			if item.TextDoubtful {
				why = cmp.Or(why, WhyBadText)
			}
			if u := (Unread{item.Page, why}); why == "" {
				r.passage(p, item.Page).run(item, &r.bytes)
			} else {
				t := r.passage(p, item.Page)
				if t.add(" ", &r.bytes); t.Lang != "" && !slices.Contains(r.unread, u) {
					r.unread = append(r.unread, u)
				}
			}
		case ItemNestedSequence:
			if item.Nested.belongsToOuter() {
				inner := p
				inner.SpokenLanguage = r.inside(item.Nested, p.SpokenLanguage)
				r.sequence(inner, item.Nested)
			}
		}
	}
}

// language returns the language for the content of a sequence.
func (r *spokenReader) language(s *MarkedSequence) SpokenLanguage {
	l, known := r.languages[s]
	if !known {
		l = r.inside(s, r.language(s.Parent))
		r.languages[s] = l
	}
	return l
}

// inside returns the language inside a sequence from the one around it. The order is that of ISO 32000-1,
// 14.9.2.3, and of the rule about content without a language: a Span with Lang, then the element that
// the MCID belongs to, and then what is around the sequence.
func (r *spokenReader) inside(s *MarkedSequence, around SpokenLanguage) SpokenLanguage {
	l, ignored := around, around.Ignored
	switch {
	case s.lang != nil && s.Tag == "Span":
		l = SpokenLanguage{Lang: *s.lang, Marked: true}
	case s.Owner != nil:
		l = r.places[s.Owner.index].SpokenLanguage
		if around.Marked {
			ignored = around.Lang
		}
	}
	if s.lang != nil && s.Tag != "Span" {
		ignored = *s.lang
	}
	if l.Ignored = ignored; ignored == l.Lang {
		l.Ignored = ""
	}
	return l
}

func (t *spokenPart) run(item *PaintedItem, left *int) {
	if item.HasNonWS {
		if last := t.last; last != nil && (last.Box == nil || item.Box == nil || last.Page != item.Page || !besideOnLine(*last.Box, *item.Box)) {
			t.add(" ", left)
		}
		if t.last == nil && t.Box == nil {
			t.Page, t.Box = item.Page, item.Box
		} else if t.Box != nil && item.Box != nil && t.Page == item.Page {
			box := t.Box.Union(*item.Box)
			t.Box = &box
		}
		t.last = item
	}
	t.add(item.Text, left)
}

// besideOnLine reports whether some text goes on where the one before it ends. It works for
// invisible text too, whose font size is not known.
func besideOnLine(before, after Rect) bool {
	height := min(before.Height(), after.Height())
	return math.Abs(before.Y0-after.Y0) < height/2 && after.X0-before.X1 < wordingGap*height && after.X0 >= before.X0
}

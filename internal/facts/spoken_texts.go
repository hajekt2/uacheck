package facts

import (
	"context"
	"math"
	"strings"
)

// maxSpokenText bounds the bytes of all passages. Any number of elements may share an ActualText.
const maxSpokenText = 16 << 20

// SpokenText is the text of one paragraph, heading, list item, cell or the like in one declared
// language, as it is read: with ActualText in place of what it replaces.
type SpokenText struct {
	Element *Element
	Text    string
	// Lang is the primary language subtag of the entry in lower case, such as "en". It is empty
	// when no language is declared or the entry is no language tag.
	Lang string
	// From is the element with the entry that applies where the text begins. It is nil for the entry
	// of the catalog, and for one of marked content, which Marked says.
	From   *Element
	Marked bool
	// Page and Box are where the text begins. Box is nil when the area is not known.
	Page int
	Box  *Rect
}

type appliedLang struct {
	tag    string
	from   *Element
	marked bool
}

// inside returns the language that applies below a Lang entry.
func (l appliedLang) inside(entry Entry, from *Element) appliedLang {
	if entry.State == Absent {
		return l
	}
	l = appliedLang{from: from, marked: from == nil}
	if entry.State == Present && entry.Why == "" {
		l.tag, _ = parseLanguageTag(entry.Value)
	}
	return l
}

// notSpoken has the types whose text is no running text in the language of the document, or is
// not read as it is.
var notSpoken = map[string]bool{
	"Figure": true, "Formula": true, "Code": true, "BibEntry": true, "Reference": true,
	"Private": true, "Annot": true, "Ruby": true, "Warichu": true, "Lbl": true,
}

type spokenPlace struct {
	block *Element
	appliedLang
	// replaced is the outermost element whose ActualText is read instead of what is in it.
	replaced *Element
	left     bool // out, with everything below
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
	complete, unread := readCompletely(tree, g)
	places := make([]spokenPlace, len(tree.Elements))
	for i, e := range tree.Elements { // parents first
		p := spokenPlace{appliedLang: appliedLang{tag: catalog.Primary}}
		if e.Parent != nil {
			p = places[e.Parent.index]
		}
		p.appliedLang = p.inside(e.Lang, e)
		p.left = p.left || notSpoken[e.Type] || e.TypeUnknown() || e.hidden || e.Alt.State != Absent || e.ActualText.State == Unknown
		if p.replaced == nil && (e.Type == "Note" || !inlineTypes[e.Type] || p.block == nil) {
			p.block = e
		}
		if p.replaced == nil && e.ActualText.State == Present {
			p.replaced = e
		}
		places[i] = p
	}
	r := spokenReader{read: map[*MarkedSequence]bool{}, known: map[spokenKey]*spokenPart{}, readable: map[int]bool{}, unreadable: map[int]string{}, bytes: maxSpokenText}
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
			r.sequence(p, s)
		}
	}
	for _, p := range g.Pages { // that have text, but none that can be read
		if why := r.unreadable[p.Page]; why != "" && !r.readable[p.Page] {
			unread = append(unread, Unread{p.Page, why})
		}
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
	tag   string
}

type spokenPart struct {
	SpokenText
	text strings.Builder
	last *PaintedItem
}

type spokenReader struct {
	list  []*spokenPart
	known map[spokenKey]*spokenPart
	read  map[*MarkedSequence]bool
	now   *spokenPart
	// readable has the pages with text whose characters are known, and unreadable those with other
	// text and the reason.
	readable   map[int]bool
	unreadable map[int]string
	bytes      int // that are left of maxSpokenText
}

// passage returns the text that something at a place belongs to. A space parts it from what was
// read between.
func (r *spokenReader) passage(p spokenPlace, page int) *spokenPart {
	key := spokenKey{p.block, p.tag}
	t := r.known[key]
	if t == nil {
		t = &spokenPart{SpokenText: SpokenText{Element: p.block, Lang: p.tag, From: p.from, Marked: p.marked, Page: page}}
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
	p.appliedLang = p.inside(s.Lang, nil)
	if s.ActualText.State == Present {
		r.passage(p, s.Page).add(s.ActualText.Value, &r.bytes)
		return
	}
	for i := range s.Items {
		switch item := &s.Items[i]; item.Kind {
		case ItemTextRun:
			if item.TextWhy != "" {
				r.unreadable[item.Page] = item.TextWhy
			} else if item.HasNonWS {
				r.readable[item.Page] = true
			}
			r.passage(p, item.Page).run(item, &r.bytes)
		case ItemNestedSequence:
			if item.Nested.belongsToOuter() {
				r.sequence(p, item.Nested)
			}
		}
	}
}

func (t *spokenPart) run(item *PaintedItem, left *int) {
	if item.TextWhy != "" {
		t.add(" ", left)
		return
	}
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

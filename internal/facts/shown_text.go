package facts

import (
	"context"
	"strings"
	"unicode"
)

// maxReplacedText bounds the characters of replacement and shown text that are returned for one
// document. Any number of elements can have the same long string.
const maxReplacedText = 16 << 20

// Replacement is a text that is read instead of what the page shows (ISO 32000-1, 14.9.4), or as an
// alternative for text (14.9.3), together with the text that the page shows there.
type Replacement struct {
	// Element has the text itself, or it has the content with the marked content that has it.
	Element *Element
	// Page and Box say where the shown text begins.
	Page int
	Box  Rect
	// Alternative says that the text is an Alt entry, and not ActualText.
	Alternative bool
	// Formula says that it is a formula or in one, which is read in words of its own.
	Formula bool
	// Text is what is read, and Shown what the characters on the page are, with a space where
	// there is a gap and where a line ends.
	Text, Shown string
}

// ReplacementTexts has the replacements of a document whose shown text is known for certain.
type ReplacementTexts struct {
	Known []Replacement
	// Limited says that there are more than uacheck compares.
	Limited bool
}

// hasOwnText has the types whose Alt entry stands for text when they have nothing but text. For
// others, such as a Link, Table or Figure, it describes something.
var hasOwnText = map[string]bool{"P": true, "LI": true, "LBody": true, "Lbl": true, "Span": true, "Quote": true, "BlockQuote": true, "TD": true, "TH": true}

// ReplacementTexts returns the replacements around visible text whose characters are all known. Only
// the outermost of several inside each other counts, because it is the one that is read. Left out
// are texts with an image, and text that is invisible, turned, clipped, outside the page, written
// from right to left or in a font that does not say which characters it shows: nothing is known
// about these for certain.
func (d *Document) ReplacementTexts(ctx context.Context) (*ReplacementTexts, error) {
	tree, err := d.Tree(ctx)
	if err != nil {
		return nil, err
	}
	g, err := d.ContentGeometry(ctx)
	if err != nil {
		return nil, err
	}
	res := &ReplacementTexts{}
	left := maxReplacedText
	add := func(r Replacement, s *shownReader) {
		if !s.usable() {
			return
		}
		r.Page, r.Box, r.Shown = s.page, s.first, s.text.String()
		if left -= len(r.Text) + len(r.Shown); left < 0 {
			res.Limited = true
			return
		}
		res.Known = append(res.Known, r)
	}
	read := map[*MarkedSequence]bool{}
	formula := make([]bool, len(tree.Elements))
	inside := make([]bool, len(tree.Elements)) // in something that is read as another text
	for i, e := range tree.Elements {          // parents first
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		formula[i] = e.Type == "Formula" || e.Parent != nil && formula[e.Parent.index]
		if e.Parent != nil && inside[e.Parent.index] || e.hidden {
			inside[i] = true
			continue
		}
		r := Replacement{Element: e, Formula: formula[i], Text: e.ActualText.Value}
		switch {
		case e.ActualText.State == Present && e.ActualText.Why == "":
		case e.ActualText.State == Absent && e.Alt.State == Present && e.Alt.Why == "" && (hasOwnText[e.Type] || e.IsHeading()):
			r.Alternative, r.Text = true, e.Alt.Value
		default:
			inside[i] = e.ActualText.State != Absent || e.Alt.State != Absent
			continue
		}
		inside[i] = true
		s := &shownReader{geometry: g, read: read}
		for _, c := range tree.contents[e.contentStart:e.contentEnd] {
			s.content(c)
		}
		add(r, s)
	}
	for _, c := range tree.contents {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if inside[c.element.index] {
			continue
		}
		for _, seq := range g.SequencesOf(c) {
			for _, outer := range replacedIn(seq, read, nil) {
				if outer.ActualText.State != Present || outer.ActualText.Why != "" || outer.Tag != "Span" {
					continue
				}
				s := &shownReader{geometry: g, read: map[*MarkedSequence]bool{}}
				s.sequence(outer)
				add(Replacement{Element: c.element, Formula: formula[c.element.index], Text: outer.ActualText.Value}, s)
			}
		}
	}
	return res, nil
}

// replacedIn appends the outermost sequences in s, or s itself, that have a replacement text. It
// looks at each sequence once.
func replacedIn(s *MarkedSequence, read map[*MarkedSequence]bool, list []*MarkedSequence) []*MarkedSequence {
	if read[s] || s.UnderArtifact {
		return list
	}
	read[s] = true
	if s.ActualText.State != Absent {
		return append(list, s)
	}
	for i := range s.Items {
		if n := s.Items[i].Nested; n != nil && (!n.HasMCID || n.OwnerState != Present) {
			list = replacedIn(n, read, list)
		}
	}
	return list
}

// shownReader collects the text that some content shows.
type shownReader struct {
	geometry *ContentGeometry
	read     map[*MarkedSequence]bool
	unknown  bool
	page     int
	first    Rect
	last     *PaintedItem
	text     strings.Builder
}

func (s *shownReader) usable() bool { return !s.unknown && s.last != nil }

func (s *shownReader) content(c *Content) {
	page := s.geometry.Page(c.Page)
	if c.Kind == Annotation {
		return // the text is in the content beside it
	}
	if c.Kind != MarkedContent || page == nil || page.ContentWhy != "" || page.Truncated {
		s.unknown = true
		return
	}
	sequences := s.geometry.SequencesOf(c)
	s.unknown = s.unknown || len(sequences) == 0
	for _, seq := range sequences {
		s.sequence(seq)
	}
}

func (s *shownReader) sequence(seq *MarkedSequence) {
	if s.unknown || s.read[seq] || seq.UnderArtifact {
		return
	}
	s.read[seq] = true
	s.unknown = s.unknown || seq.ItemsWhy != "" || !seq.Closed
	for i := range seq.Items {
		switch item := &seq.Items[i]; item.Kind {
		case ItemTextRun:
			s.run(item)
		case ItemNestedSequence:
			if n := item.Nested; !n.HasMCID || n.OwnerState != Present { // else its element refers to it
				s.sequence(n)
			}
		case ItemImage, ItemShading:
			s.unknown = true
		}
	}
}

func (s *shownReader) run(item *PaintedItem) {
	if !item.HasNonWS && item.TextWhy == "" {
		if s.last != nil {
			s.text.WriteByte(' ')
		}
		return
	}
	page := s.geometry.Page(item.Page)
	if item.TextWhy != "" || item.Font == nil || item.Box == nil || item.Clipped || page == nil || page.VisibleBox == nil || !item.Box.Overlaps(*page.VisibleBox) ||
		writtenFromRight(item.Text) || strings.ContainsFunc(item.Text, meansNothing) {
		s.unknown = true
		return
	}
	switch last := s.last; {
	case last == nil:
		s.page, s.first = item.Page, *item.Box
	case last.Page != item.Page || !OnOneLine(item.Baseline, last.Baseline, item.Size, last.Size) || item.Box.X0 > last.Box.X1+last.Size/5 || item.Box.X1 < last.Box.X0:
		s.text.WriteByte(' ')
	}
	s.last = item
	s.text.WriteString(item.Text)
}

// meansNothing reports whether a character says nothing about what a glyph looks like.
func meansNothing(r rune) bool {
	return r == unicode.ReplacementChar || unicode.Is(unicode.Co, r) || unicode.IsControl(r) && !unicode.IsSpace(r)
}

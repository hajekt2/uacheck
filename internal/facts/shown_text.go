package facts

import (
	"cmp"
	"context"
	"strings"
	"unicode"
)

// Replacement is a text that is read instead of what the page shows (ISO 32000-1, 14.9.4), or as an
// alternative for text (14.9.3), together with the text that the page shows there.
type Replacement struct {
	// Element has the text itself, or it has the content with the marked content that has it.
	Element *Element
	// Alternative says that the text is an Alt entry, and not ActualText. Formula says that it is
	// about a formula, which is read in words of its own.
	Alternative, Formula bool
	// Text is what is read, and Shown what the page shows, with a space at a gap or a new line.
	Text, Shown string
	parts       []shownPart // where Shown is, in its order
}

type shownPart struct {
	from int // in Shown
	*PaintedItem
}

// Place returns the page and area of the line that has a byte of Shown.
func (r *Replacement) Place(at int) (page int, box Rect) {
	i := 0
	for i+1 < len(r.parts) && r.parts[i+1].from <= at {
		i++
	}
	there := r.parts[i]
	box = *there.Box
	for _, p := range r.parts {
		if there.onLine(p.PaintedItem) {
			box = box.Union(*p.Box)
		}
	}
	return there.Page, box
}

func (i *PaintedItem) onLine(other *PaintedItem) bool {
	return i.Page == other.Page && OnOneLine(i.Baseline, other.Baseline, i.Size, other.Size)
}

// Unread is a reason why some replacements are not known, on a page or with page 0 in the document.
type Unread struct {
	Page int
	Why  string
}

// hasOwnText has the types whose Alt entry stands for text when they have nothing but text. For
// others, such as a Link, Table or Figure, it describes something.
var hasOwnText = map[string]bool{"P": true, "LI": true, "LBody": true, "Lbl": true, "Span": true, "Quote": true, "BlockQuote": true, "TD": true, "TH": true}

// ReplacementTexts returns the replacements around visible text whose characters are all known. Only
// the outermost of several inside each other counts, because it is the one that is read. Left out
// are texts with an image, and text that is invisible, turned, clipped, outside the page, written
// from right to left or in a font that does not say for certain which characters it shows.
func (d *Document) ReplacementTexts(ctx context.Context) (known []Replacement, unread []Unread, err error) {
	tree, err := d.Tree(ctx)
	if err != nil {
		return nil, nil, err
	}
	g, err := d.ContentGeometry(ctx)
	if err != nil {
		return nil, nil, err
	}
	complete, unread := readCompletely(tree, g)
	lost := func(page int, why string) { unread = append(unread, Unread{page, why}) }
	add := func(r Replacement, s *shownReader) {
		if !s.unknown && len(s.parts) > 0 {
			r.Shown, r.parts = s.text.String(), s.parts
			known = append(known, r)
		}
	}
	read := map[*MarkedSequence]bool{}
	formula := make([]bool, len(tree.Elements))
	inside := make([]bool, len(tree.Elements)) // something that is read as another text
	for i, e := range tree.Elements {          // parents first
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		formula[i] = e.Type == "Formula" || e.Parent != nil && formula[e.Parent.index]
		if inside[i] = e.hidden || e.Parent != nil && inside[e.Parent.index]; inside[i] {
			continue
		}
		inside[i] = e.ActualText.State != Absent || e.Alt.State != Absent
		r, entry := Replacement{Element: e, Formula: formula[i]}, e.ActualText
		if entry.State == Absent && (hasOwnText[e.Type] || e.IsHeading()) {
			entry, r.Alternative = e.Alt, true
		}
		if entry.State != Present || entry.Why != "" {
			continue
		}
		if e.gap != nil {
			lost(0, e.gap.Reason)
			continue
		}
		s := &shownReader{geometry: g, read: read}
		for _, c := range tree.contents[e.contentStart:e.contentEnd] {
			if c.Kind == Annotation { // its text is in the content beside it
				continue
			}
			if c.Kind == MarkedContent && g.Page(c.Page) == nil {
				lost(0, WhyNoPage)
			}
			// What another reference has already would be missing here, or be here twice.
			sequences := g.SequencesOf(c)
			s.unknown = s.unknown || !complete[c.Page] || len(sequences) == 0 || read[sequences[0]]
			for i := 0; i < len(sequences) && !s.unknown; i++ {
				s.sequence(sequences[i])
			}
		}
		r.Text = entry.Value
		add(r, s)
	}
	owner := map[*MarkedSequence]*Element{} // of what is not read as another text
	for _, p := range g.Pages {
		for _, seq := range p.Sequences { // the outer ones first
			e := seq.Owner
			if seq.belongsToOuter() {
				e = owner[seq.Parent]
			}
			if e == nil || inside[e.index] || !complete[p.Page] || read[seq] || seq.UnderArtifact {
				continue
			}
			if seq.ActualText.State == Absent {
				owner[seq] = e
			} else if seq.ActualText.State == Present && seq.ActualText.Why == "" && seq.Tag == "Span" {
				s := &shownReader{geometry: g, read: read}
				s.sequence(seq)
				add(Replacement{Element: e, Formula: formula[e.index], Text: seq.ActualText.Value}, s)
			}
		}
	}
	return known, unread, nil
}

// readCompletely says which pages were read to their end, and why some content is not known.
func readCompletely(tree *Tree, g *ContentGeometry) (complete map[int]bool, unread []Unread) {
	lost := func(page int, why string) { unread = append(unread, Unread{page, why}) }
	if g.PageTreeWhy != "" {
		lost(0, g.PageTreeWhy)
	}
	for _, gap := range tree.Gaps() {
		if gap.Loses {
			lost(0, gap.Reason)
		}
	}
	complete = map[int]bool{}
	for _, p := range g.Pages {
		if complete[p.Page] = p.ContentWhy == "" && !p.Truncated; !complete[p.Page] {
			lost(p.Page, cmp.Or(p.ContentWhy, WhyPageContentLimit))
		}
	}
	return complete, unread
}

// belongsToOuter reports whether a nested sequence belongs to the element of the one around it.
func (s *MarkedSequence) belongsToOuter() bool { return !s.HasMCID || s.OwnerState != Present }

// shownReader collects the text that some content shows.
type shownReader struct {
	geometry *ContentGeometry
	read     map[*MarkedSequence]bool
	unknown  bool
	parts    []shownPart
	text     strings.Builder
}

func (s *shownReader) sequence(seq *MarkedSequence) {
	if s.read[seq] {
		return
	}
	s.read[seq] = true
	if seq.UnderArtifact {
		return
	}
	s.unknown = seq.ItemsWhy != "" || !seq.Closed
	for i := 0; i < len(seq.Items) && !s.unknown; i++ {
		switch item := &seq.Items[i]; item.Kind {
		case ItemTextRun:
			s.run(item)
		case ItemNestedSequence:
			if item.Nested.belongsToOuter() {
				s.sequence(item.Nested)
			}
		case ItemImage, ItemShading:
			s.unknown = true
		}
	}
}

func (s *shownReader) run(item *PaintedItem) {
	visible := s.geometry.Page(item.Page).VisibleBox
	saysNothing := func(r rune) bool { // about what a glyph looks like
		return r == unicode.ReplacementChar || unicode.Is(unicode.Co, r) || unicode.IsControl(r) && !unicode.IsSpace(r)
	}
	// Invisible text has no font.
	s.unknown = item.TextWhy != "" || item.TextDoubtful || item.HasNonWS && (item.Font == nil || item.Box == nil || item.Clipped || visible == nil ||
		!item.Box.Overlaps(*visible) || writtenFromRight(item.Text) || strings.ContainsFunc(item.Text, saysNothing))
	if s.unknown || !item.HasNonWS {
		s.text.WriteByte(' ')
		return
	}
	if n := len(s.parts); n > 0 {
		last := s.parts[n-1]
		if !last.onLine(item) || item.Box.X0 > last.Box.X1+last.Size/5 || item.Box.X1 < last.Box.X0 {
			s.text.WriteByte(' ')
		}
	}
	s.parts = append(s.parts, shownPart{s.text.Len(), item})
	s.text.WriteString(item.Text)
}

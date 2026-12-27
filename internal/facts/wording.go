package facts

import (
	"cmp"
	"context"
	"math"
	"unicode"
)

const (
	// maxWordingSteps bounds the painted items and bytes of text that one WordingReader
	// looks at. Any number of elements may name the same marked content.
	maxWordingSteps = 64 << 20
	// wordingGap is the least distance between two runs of text on a line that counts as a
	// space, as a share of the font size.
	wordingGap = 0.15
)

// WhyLongText is the reason for a text that is longer than the caller asked for.
const WhyLongText = "text-too-long"

// Wording is the whole text of an element, for comparing it with other text. No report
// may have it.
type Wording struct {
	// Shown is the text on the page and Spoken the text with every ActualText entry in
	// place of what it replaces (ISO 32000-1, 14.9.4). There is a space where the text
	// goes on in another line or after a gap. A space may still be missing where one
	// operator writes both sides of a gap.
	Shown, Spoken string
	// The reasons why some of each is missing or not known.
	ShownWhy, SpokenWhy string
	// Drawn is set when there are images, lines or areas too.
	Drawn bool
	// Described is set when there is a Figure or an Alt entry too, which can stand for
	// more words.
	Described bool
}

// WordingReader reads the text of elements from the marked content of their pages.
type WordingReader struct {
	geometry *ContentGeometry
	left     int // of maxWordingSteps

	// Of the current element.
	ctx           context.Context
	shown, spoken wordingText
	// replaced is above zero inside something that ActualText replaces.
	replaced int
	most     int
	drawn    bool
	// described is as in Wording.
	described bool
	item      *Content
	last      *PaintedItem
	lastItem  *Content
}

type wordingText struct {
	text  []rune
	space bool // before the next character
	why   string
}

func (t *wordingText) add(r rune) {
	if unicode.IsSpace(r) || unicode.IsControl(r) {
		t.space = true
		return
	}
	if t.space && len(t.text) > 0 {
		t.text = append(t.text, ' ')
	}
	t.space = false
	t.text = append(t.text, r)
}

// Wordings returns a reader for the elements of the document. The error is that of a stop.
func (d *Document) Wordings(ctx context.Context) (*WordingReader, error) {
	geometry, err := d.ContentGeometry(ctx)
	if err != nil {
		return nil, err
	}
	return &WordingReader{geometry: geometry, left: maxWordingSteps}, nil
}

// Read returns the text of an element, at most a number of characters. What is in an
// element that skip selects is left out. The error is that of a stop.
func (r *WordingReader) Read(ctx context.Context, e *Element, most int, skip func(*Element) bool) (Wording, error) {
	*r = WordingReader{geometry: r.geometry, left: r.left, ctx: ctx, most: most}
	r.element(e, skip)
	if err := ctx.Err(); err != nil {
		return Wording{}, err
	}
	return Wording{Shown: string(r.shown.text), Spoken: string(r.spoken.text), ShownWhy: r.shown.why, SpokenWhy: r.spoken.why, Drawn: r.drawn, Described: r.described}, nil
}

// unknown notes that some content is not known. What ActualText replaces does not matter
// for what is spoken.
func (r *WordingReader) unknown(why string) {
	r.shown.why = cmp.Or(r.shown.why, why)
	if r.replaced == 0 {
		r.spoken.why = cmp.Or(r.spoken.why, why)
	}
}

// full reports whether there is no point in reading on.
func (r *WordingReader) full() bool {
	if len(r.shown.text) > r.most || len(r.spoken.text) > r.most {
		r.shown.why, r.spoken.why = cmp.Or(r.shown.why, WhyLongText), cmp.Or(r.spoken.why, WhyLongText)
		return true
	}
	return r.ctx.Err() != nil
}

// element calls itself for the elements inside. The tree reader limits how deep that is.
func (r *WordingReader) element(e *Element, skip func(*Element) bool) {
	if r.full() {
		return
	}
	if e.ownGap != nil {
		r.unknown(e.ownGap.Reason)
	}
	if e.Type == "Figure" || e.Alt.State != Absent {
		r.described = true
	}
	defer r.replace(e.ActualText)()
	content := e.Content
	for _, child := range e.Children {
		for len(content) > 0 && content[0].index < child.contentStart {
			r.content(content[0])
			content = content[1:]
		}
		switch {
		case child.TypeUnknown():
			r.unknown(child.TypeWhy)
		case !skip(child):
			r.element(child, skip)
		}
	}
	for _, c := range content {
		r.content(c)
	}
}

// replace adds the text of an ActualText entry. Until the function that it returns is
// called, what follows only counts as shown.
func (r *WordingReader) replace(entry Entry) func() {
	if r.replaced == 0 {
		r.spoken.why = cmp.Or(r.spoken.why, entry.Why)
	}
	if entry.State != Present {
		return func() {}
	}
	if r.replaced == 0 {
		n := 0
		for _, c := range entry.Value {
			if n++; n > r.most+1 {
				r.spoken.why = cmp.Or(r.spoken.why, WhyLongText)
				break
			}
			r.spoken.add(c)
		}
	}
	r.replaced++
	return func() { r.replaced-- }
}

func (r *WordingReader) content(c *Content) {
	if c.Kind != MarkedContent { // an annotation has no text of its own
		if c.Kind != Annotation {
			r.drawn = true
		}
		return
	}
	page := r.geometry.Page(c.Page)
	if page == nil {
		r.unknown(WhyNoPage)
		return
	}
	sequences := r.geometry.SequencesOf(c)
	if len(sequences) == 0 {
		r.unknown(cmp.Or(page.ContentWhy, page.UnknownFormOwnerWhy))
	}
	r.item = c
	for _, s := range sequences {
		r.sequence(s)
	}
}

func (r *WordingReader) sequence(s *MarkedSequence) {
	r.unknown(s.ItemsWhy)
	if !s.Closed {
		r.unknown(WhyPageContentUnread)
	}
	if s.Alt.State != Absent {
		r.described = true
	}
	defer r.replace(s.ActualText)()
	for i := range s.Items {
		if r.left -= 1 + len(s.Items[i].Text); r.left < 0 {
			r.unknown(WhyPageContentLimit)
			return
		}
		if r.full() {
			return
		}
		switch item := &s.Items[i]; item.Kind {
		case ItemTextRun:
			r.run(item)
		case ItemPath, ItemImage, ItemShading:
			r.drawn = true
		case ItemNestedSequence:
			nested := item.Nested
			switch {
			case nested.Artifact, nested.HasMCID && nested.OwnerState == Present: // the element that has it reads it
			case nested.MCIDWhy != "" || nested.HasMCID && nested.OwnerState == Unknown:
				r.unknown(cmp.Or(nested.MCIDWhy, nested.OwnerWhy, WhyOwnerUnreadable))
			default:
				r.sequence(nested)
			}
		}
	}
}

func (r *WordingReader) run(item *PaintedItem) {
	r.unknown(item.TextWhy)
	if item.Text == "" { // its codes stand for no character
		r.unknown(WhyBadText)
	}
	if r.apart(item) {
		r.shown.space, r.spoken.space = true, true
	}
	if item.HasNonWS {
		r.last, r.lastItem = item, r.item
	}
	for _, c := range item.Text {
		r.shown.add(c)
		if r.replaced == 0 {
			r.spoken.add(c)
		}
	}
}

// apart reports whether a run of text does not go on where the one before it ends.
func (r *WordingReader) apart(item *PaintedItem) bool {
	last := r.last
	switch {
	case last == nil || !item.HasNonWS:
		return false
	case last.Font == nil || item.Font == nil:
		return r.lastItem != r.item
	case last.Page != item.Page || math.Abs(item.Baseline-last.Baseline) > min(item.Size, last.Size)/2:
		return true
	}
	return last.Box != nil && item.Box != nil && (item.Box.X0-last.Box.X1 > item.Size*wordingGap || item.Box.X0 < last.Box.X0)
}

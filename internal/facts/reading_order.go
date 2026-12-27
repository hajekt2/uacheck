package facts

import (
	"cmp"
	"context"
	"math"
	"slices"
	"unicode"
)

// TextBlock is the text of one paragraph, heading, list item or entry of a table of
// contents on one page, or a whole table.
type TextBlock struct {
	Element *Element
	Page    int
	// Box is the area of the text.
	Box Rect
	// Size is the largest font size of the text.
	Size float64
	// Letters counts the letters of the text.
	Letters int
	// Top and Bottom are the baselines of the highest and the lowest line.
	Top, Bottom float64
	// Lines are the pieces of lines in the order in which they are read. Text inside the element
	// that is read as another text is left out.
	Lines []TextLine
	// Order is the place of the block among those of all pages in reading order.
	Order int
	// Continued says that the block has text on a page that is read before this one.
	Continued bool
	// Replaced says that the element, or something around it, has text that is read instead of what
	// the page shows.
	Replaced bool
	// Table says that the block is a table. Its cells are no blocks.
	Table bool
	// Split says that the text goes on higher up, as at the top of the next column. The block has
	// no single place on the page then.
	Split bool
	// Unknown says that the place of some of the text is not known, or that uacheck does not
	// know how to order it: it is turned, invisible or written from right to left, or the page
	// does not have the content that the element lists.
	Unknown bool
	// Clipped says that a clipping path hides some of the text, or may do so. It is Unknown too.
	Clipped bool
	// FromRight says that some of the text is written from right to left. It is Unknown too.
	FromRight bool

	last TextLine // the piece that is read last
}

// TextLine is a piece of a line that is read without leaving the line and without going back in it.
type TextLine struct {
	Box      Rect
	Baseline float64
	Size     float64
	// Letters counts the letters and Digits the digits.
	Letters, Digits int
	// First and Last are the areas of the text that the piece begins with, and of the last one in it
	// with more than one letter or digit.
	First, Last Rect
}

// ReadingPage has the text blocks of one page in reading order. Text that has a place of its own
// beside the text around it is left out: captions, notes, figures, formulas and forms.
type ReadingPage struct {
	Page   int // 0 for the content on pages that are not known
	Blocks []*TextBlock
	// Parts are the innermost elements with lines of their own: paragraphs, headings, list items,
	// captions, notes and table cells, wherever they are. Only they have Lines.
	Parts []*TextBlock
	// Cells are the table cells. Text in a table inside a cell belongs to the inner cell only.
	Cells []*TextBlock
	// Why is the reason when the content of the page could not be read completely. There are no
	// blocks then.
	Why string
}

// blockRole says what a structure type is in a sequence of blocks.
type blockRole int

const (
	partOfBlock blockRole = iota // or a block when nothing around it is one
	groupsBlocks
	ownBlock
	wholeTable
	besideText
)

var blockRoles = map[string]blockRole{
	"Document": groupsBlocks, "Part": groupsBlocks, "Art": groupsBlocks, "Sect": groupsBlocks, "Div": groupsBlocks,
	"BlockQuote": groupsBlocks, "NonStruct": groupsBlocks, "L": groupsBlocks, "TOC": groupsBlocks, "Index": groupsBlocks,
	"P": ownBlock, "LI": ownBlock, "TOCI": ownBlock,
	"Table":  wholeTable,
	"Figure": besideText, "Formula": besideText, "Form": besideText, "Caption": besideText, "Note": besideText,
	"Annot": besideText, "Private": besideText, "Ruby": besideText, "Warichu": besideText,
}

type blockOwner struct {
	element *Element // nil when what is in it belongs to no block
	beside  bool
	table   bool
	// replaced says that the element or one in the block around it is read as another text.
	replaced bool
	// part is the innermost element whose lines are read one after the other, in a table, caption
	// or note too, and cell the innermost table cell.
	part, cell *Element
	// partReplaced says that part or something around it is read as another text, and inReplaced
	// that something below part is.
	partReplaced, inReplaced bool
}

// hasLines has the types of the elements that a part is, apart from headings.
var hasLines = map[string]bool{"P": true, "LI": true, "TOCI": true, "Caption": true, "Note": true, "TD": true, "TH": true}

// blockOwners returns for each element the block that its own content belongs to.
func (t *Tree) blockOwners() []blockOwner {
	owners := make([]blockOwner, len(t.Elements))
	for i, e := range t.Elements { // parents first
		var o blockOwner
		if e.Parent != nil {
			o = owners[e.Parent.index]
		}
		if o.replaced && o.element == nil { // what is in a group that is read as another text
			o.beside = true
		}
		another := e.ActualText.State != Absent || e.Alt.State != Absent
		o.replaced = o.replaced || another
		switch {
		case hasLines[e.Type] || e.IsHeading():
			o.part, o.partReplaced, o.inReplaced = e, o.partReplaced || o.inReplaced || another, false
		case e.Type == "" || e.hidden || e.Type != "Caption" && e.Type != "Note" && blockRoles[e.Type] == besideText:
			o.part = nil
		default:
			o.inReplaced = o.inReplaced || another
		}
		switch e.Type {
		case "TD", "TH":
			o.cell = e
		case "Table":
			o.cell = nil
		}
		if e.hidden {
			o.part, o.cell = nil, nil
		}
		if !o.beside && !o.table {
			switch role := blockRoles[e.Type]; {
			case role == besideText || e.Type == "" || e.hidden:
				o.element, o.beside = nil, true
			case role == groupsBlocks:
				if e.Type != "NonStruct" {
					o.element = nil
				}
			case role == wholeTable:
				o.element, o.table = e, true
			case role == ownBlock || e.IsHeading() || o.element == nil:
				o.element = e
			}
		}
		if o.part == nil && o.element == e && !o.table {
			o.part, o.partReplaced, o.inReplaced = e, o.replaced, false
		}
		owners[i] = o
	}
	return owners
}

// ReadingPages returns the pages that have text blocks or could not be read, in page order. A page
// that is shown turned is left out.
func (d *Document) ReadingPages(ctx context.Context) ([]ReadingPage, error) {
	if d.readingPages == nil {
		pages, err := d.readPages(ctx)
		if err != nil {
			return nil, err
		}
		d.readingPages = pages
	}
	return d.readingPages, nil
}

func (d *Document) readPages(ctx context.Context) ([]ReadingPage, error) {
	tree, err := d.Tree(ctx)
	if err != nil {
		return nil, err
	}
	g, err := d.ContentGeometry(ctx)
	if err != nil {
		return nil, err
	}
	owners := tree.blockOwners()
	pages := make([]ReadingPage, len(g.Pages))
	lost := false
	var blocks, cells orderReader
	parts := orderReader{lines: true}
	for _, c := range tree.contents {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		page, owner := g.Page(c.Page), owners[c.element.index]
		if c.Kind != MarkedContent || owner.element == nil && owner.part == nil && owner.cell == nil {
			continue
		}
		if page == nil {
			lost = true
			continue
		}
		if page.Turned != Absent {
			continue
		}
		p := &pages[c.Page-1]
		if page.ContentWhy != "" || page.Truncated {
			p.Why = cmp.Or(page.ContentWhy, WhyPageContentLimit)
			continue
		}
		sequences := g.SequencesOf(c)
		if owner.element != nil {
			blocks.add(&p.Blocks, owner.element, owner, c.Page, sequences, page.VisibleBox)
		}
		if owner.part != nil {
			parts.add(&p.Parts, owner.part, owner, c.Page, sequences, page.VisibleBox)
		}
		if owner.cell != nil {
			cells.add(&p.Cells, owner.cell, owner, c.Page, sequences, page.VisibleBox)
		}
	}
	list := []ReadingPage{}
	if lost {
		list = append(list, ReadingPage{Why: WhyNoPage})
	}
	for i, p := range pages {
		p.Page = i + 1
		nothing := func(b *TextBlock) bool { return b.Size == 0 && !b.Unknown }
		p.Blocks, p.Parts, p.Cells = slices.DeleteFunc(p.Blocks, nothing), slices.DeleteFunc(p.Parts, nothing), slices.DeleteFunc(p.Cells, nothing)
		if len(p.Blocks)+len(p.Parts)+len(p.Cells) > 0 || p.Why != "" {
			list = append(list, p)
		}
	}
	return list, nil
}

// orderReader collects the text of one kind of blocks.
type orderReader struct {
	lines        bool // of the text are kept
	blocks       map[blockKey]*TextBlock
	before       map[*Element]bool // has text on some page
	read, listed map[*MarkedSequence]bool
}

type blockKey struct {
	element *Element
	page    int
}

// add adds the sequences of one content item to the block of an element on a page.
func (r *orderReader) add(list *[]*TextBlock, e *Element, owner blockOwner, page int, sequences []*MarkedSequence, visible *Rect) {
	if r.blocks == nil {
		r.blocks, r.before = map[blockKey]*TextBlock{}, map[*Element]bool{}
		r.read, r.listed = map[*MarkedSequence]bool{}, map[*MarkedSequence]bool{}
	}
	k := blockKey{e, page}
	b := r.blocks[k]
	if b == nil {
		b = &TextBlock{Element: e, Page: page, Table: !r.lines && owner.table, Replaced: r.lines && owner.partReplaced, Order: len(r.blocks), Continued: r.before[e]}
		r.blocks[k], r.before[e] = b, true
		*list = append(*list, b)
	}
	if len(sequences) == 0 {
		b.Unknown = true
		return
	}
	// Any number of references may name the same sequences.
	if r.listed[sequences[0]] {
		return
	}
	r.listed[sequences[0]] = true
	for _, s := range sequences {
		r.sequence(b, s, visible, owner.inReplaced)
	}
}

// sequence adds a marked-content sequence. It calls itself for one inside it that belongs to the
// same element. The content reader limits how deep that is.
func (r *orderReader) sequence(b *TextBlock, s *MarkedSequence, visible *Rect, replaced bool) {
	if r.read[s] || s.UnderArtifact {
		return
	}
	r.read[s] = true
	replaced = replaced || s.ActualText.State != Absent || s.Alt.State != Absent
	b.Unknown = b.Unknown || s.ItemsWhy != ""
	for i := range s.Items {
		switch item := &s.Items[i]; item.Kind {
		case ItemTextRun:
			if r.lines && replaced { // the order of its parts does not matter
				if writtenFromRight(item.Text) {
					b.Unknown, b.FromRight = true, true
				}
				continue
			}
			b.addRun(item, visible, r.lines)
		case ItemNestedSequence:
			if n := item.Nested; !n.HasMCID || n.OwnerState != Present {
				r.sequence(b, n, visible, replaced)
			}
		}
	}
}

func (b *TextBlock) addRun(item *PaintedItem, visible *Rect, lines bool) {
	if !item.HasNonWS && item.TextWhy == "" || item.Box != nil && visible != nil && !item.Box.Overlaps(*visible) {
		return // nobody sees it
	}
	b.FromRight = b.FromRight || writtenFromRight(item.Text)
	if item.Clipped {
		b.Unknown, b.Clipped = true, true
		return
	}
	if item.Font == nil || item.Box == nil || visible == nil || writtenFromRight(item.Text) {
		b.Unknown = true
		return
	}
	letters, digits := 0, 0
	for _, r := range item.Text {
		if unicode.IsLetter(r) {
			letters++
		} else if unicode.IsDigit(r) {
			digits++
		}
	}
	raised := b.Size > 0 && letters+digits <= raisedLength && isRaised(item, &b.last)
	switch {
	case b.Size == 0:
		b.Box, b.Top, b.Bottom = *item.Box, item.Baseline, item.Baseline
	case raised:
		b.Box = b.Box.Union(*item.Box)
	default:
		b.Box, b.Top, b.Bottom = b.Box.Union(*item.Box), max(b.Top, item.Baseline), min(b.Bottom, item.Baseline)
	}
	b.Size = max(b.Size, item.Size)
	b.Letters += letters
	word := letters+digits >= 2
	last := &b.last
	onlyMarks := last.Letters+last.Digits < 2
	// A mark, such as a large bullet, does not say how high the line is.
	itemSize, lastSize := item.Size, last.Size
	if !word && !onlyMarks {
		itemSize = lastSize
	} else if word && onlyMarks {
		lastSize = itemSize
	}
	if last.Size > 0 && (raised || OnOneLine(item.Baseline, last.Baseline, itemSize, lastSize)) && (!word || !LeftOf(*item.Box, last.Last, item.Size)) {
		if word { // a mark may be painted back over its letter
			last.Last = *item.Box
		}
		if word && onlyMarks && !raised {
			last.Baseline = item.Baseline
		}
		last.Box, last.Size = last.Box.Union(*item.Box), max(itemSize, lastSize)
		last.Letters, last.Digits = last.Letters+letters, last.Digits+digits
	} else {
		b.Split = b.Split || !b.Table && last.Size > 0 && !raised && item.Baseline > last.Baseline && !OnOneLine(item.Baseline, last.Baseline, item.Size, last.Size)
		b.last = TextLine{Box: *item.Box, Baseline: item.Baseline, Size: item.Size, Letters: letters, Digits: digits, First: *item.Box, Last: *item.Box}
		if raised { // it stands before the piece that it belongs to
			b.last.Baseline = last.Baseline
		}
		if lines {
			b.Lines = append(b.Lines, b.last)
		}
		return
	}
	if lines {
		b.Lines[len(b.Lines)-1] = b.last
	}
}

// raisedSize is how large a raised or lowered character is at most, as a share of the text around
// it. Programs set them at 58% to 70% of the size.
const raisedSize = 0.75

// raisedLength is how many letters and digits it has at most, such as "TM" or the number of a note.
const raisedLength = 4

// isRaised reports whether some text is a raised or lowered part of the line before it: it is much
// smaller and right beside it. A large letter at the start of a paragraph is no line.
func isRaised(item *PaintedItem, line *TextLine) bool {
	near := Rect{X0: line.Box.X0 - line.Size, Y0: line.Box.Y0, X1: line.Box.X1 + line.Size, Y1: line.Box.Y1}
	return line.Letters+line.Digits >= 2 && item.Size <= raisedSize*line.Size && item.Box.Overlaps(near)
}

// LeftOf reports whether a box ends before another one begins. They may overlap by a quarter of the
// font size, which is the width of a space: a piece of a line often ends with one.
func LeftOf(a, b Rect, size float64) bool { return a.X1 <= b.X0+size/4 }

// OnOneLine reports whether two baselines are less than half of the larger font size apart. That
// is more than a raised or lowered character, and less than the distance of two lines.
func OnOneLine(a, b, sizeA, sizeB float64) bool { return math.Abs(a-b) <= max(sizeA, sizeB)/2 }

func writtenFromRight(text string) bool {
	for _, r := range text {
		if r >= 0x590 && unicode.In(r, unicode.Hebrew, unicode.Arabic, unicode.Syriac, unicode.Thaana, unicode.Nko) {
			return true
		}
	}
	return false
}

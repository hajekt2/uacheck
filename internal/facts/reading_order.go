package facts

import (
	"cmp"
	"context"
	"math"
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
	// Lines are the pieces of lines in the order in which they are read. A table has none.
	Lines []TextLine
	// Replaced says that the element, or something around it or in it, has text that is read
	// instead of what the page shows.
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
}

// TextLine is a piece of a line that is read without leaving the line and without going back in it.
type TextLine struct {
	Box      Rect
	Baseline float64
	Size     float64
	Letters  int
	// First and Last are the areas of the text that the piece begins with, and of the last one in it
	// with more than a letter.
	First, Last Rect
}

// ReadingPage has the text blocks of one page in reading order. Text that has a place of its own
// beside the text around it is left out: captions, notes, figures, formulas and forms.
type ReadingPage struct {
	Page   int // 0 for the content on pages that are not known
	Blocks []*TextBlock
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
}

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
		o.replaced = o.replaced || e.ActualText.State != Absent || e.Alt.State != Absent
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
	type key struct {
		element *Element
		page    int
	}
	blocks := map[key]*TextBlock{}
	lost := false
	read, listed := map[*MarkedSequence]bool{}, map[*MarkedSequence]bool{}
	for _, c := range tree.contents {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		page, owner := g.Page(c.Page), owners[c.element.index]
		if c.Kind != MarkedContent || owner.element == nil {
			continue
		}
		if page == nil {
			lost = true
			continue
		}
		if page.Turned != Absent {
			continue
		}
		if page.ContentWhy != "" || page.Truncated {
			pages[c.Page-1].Why = cmp.Or(page.ContentWhy, WhyPageContentLimit)
			continue
		}
		k := key{owner.element, c.Page}
		b := blocks[k]
		if b == nil {
			b = &TextBlock{Element: owner.element, Page: c.Page, Table: owner.table}
			blocks[k] = b
			pages[c.Page-1].Blocks = append(pages[c.Page-1].Blocks, b)
		}
		b.Replaced = b.Replaced || owner.replaced
		sequences := g.SequencesOf(c)
		if len(sequences) == 0 {
			b.Unknown = true
			continue
		}
		// Any number of references may name the same sequences.
		if listed[sequences[0]] {
			continue
		}
		listed[sequences[0]] = true
		for _, s := range sequences {
			b.read(s, page.VisibleBox, read)
		}
	}
	list := []ReadingPage{}
	if lost {
		list = append(list, ReadingPage{Why: WhyNoPage})
	}
	for i, p := range pages {
		kept := p.Blocks[:0]
		for _, b := range p.Blocks {
			if b.Size > 0 || b.Unknown {
				kept = append(kept, b)
			}
		}
		if len(kept) > 0 || p.Why != "" {
			list = append(list, ReadingPage{Page: i + 1, Blocks: kept, Why: p.Why})
		}
	}
	return list, nil
}

// read adds a marked-content sequence. It calls itself for one inside it that belongs to the same
// element. The content reader limits how deep that is.
func (b *TextBlock) read(s *MarkedSequence, visible *Rect, done map[*MarkedSequence]bool) {
	if done[s] || s.UnderArtifact {
		return
	}
	done[s] = true
	b.Replaced = b.Replaced || s.ActualText.State != Absent || s.Alt.State != Absent
	b.Unknown = b.Unknown || s.ItemsWhy != ""
	for i := range s.Items {
		switch item := &s.Items[i]; item.Kind {
		case ItemTextRun:
			b.addRun(item, visible)
		case ItemNestedSequence:
			if n := item.Nested; !n.HasMCID || n.OwnerState != Present {
				b.read(n, visible, done)
			}
		}
	}
}

func (b *TextBlock) addRun(item *PaintedItem, visible *Rect) {
	if !item.HasNonWS && item.TextWhy == "" || item.Box != nil && visible != nil && !item.Box.Overlaps(*visible) {
		return // nobody sees it
	}
	if item.Clipped {
		b.Unknown, b.Clipped = true, true
		return
	}
	if item.Font == nil || item.Box == nil || visible == nil || writtenFromRight(item.Text) {
		b.Unknown = true
		return
	}
	if b.Size == 0 {
		b.Box, b.Top, b.Bottom = *item.Box, item.Baseline, item.Baseline
	} else {
		b.Box, b.Top, b.Bottom = b.Box.Union(*item.Box), max(b.Top, item.Baseline), min(b.Bottom, item.Baseline)
	}
	b.Size = max(b.Size, item.Size)
	letters := 0
	for _, r := range item.Text {
		if unicode.IsLetter(r) {
			letters++
		}
	}
	b.Letters += letters
	if b.Table {
		return
	}
	if n := len(b.Lines); n > 0 {
		last := &b.Lines[n-1]
		if OnOneLine(item.Baseline, last.Baseline, item.Size, last.Size) && (letters < 2 || item.Box.X1 > last.Last.X0) {
			if letters >= 2 { // a mark may be painted back over its letter
				last.Last = *item.Box
			}
			last.Box, last.Size, last.Letters = last.Box.Union(*item.Box), max(last.Size, item.Size), last.Letters+letters
			return
		}
		b.Split = b.Split || item.Baseline > last.Baseline && !OnOneLine(item.Baseline, last.Baseline, item.Size, last.Size)
	}
	b.Lines = append(b.Lines, TextLine{Box: *item.Box, Baseline: item.Baseline, Size: item.Size, Letters: letters, First: *item.Box, Last: *item.Box})
}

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

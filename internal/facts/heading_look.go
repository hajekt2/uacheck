package facts

import (
	"cmp"
	"context"
	"hash/fnv"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"ua1.dev/uacheck/internal/pdf"
)

// The thresholds below are uacheck's own quality heuristics, not values from a standard.
const (
	// MinSameLook is the least number of headings that show what a heading of the document
	// looks like. They also have to be at least half of all paragraphs and headings with
	// that look, and maxBodyShare is the most of the running text that may have it.
	MinSameLook  = 3
	maxBodyShare = 0.02
	// sameEdge is how far apart, in user space units, the left edges or the middles of two
	// texts are when they are aligned.
	sameEdge = 2
	// minTitleLetters is the least number of letters in a title without a heading tag.
	minTitleLetters = 4
	// maxLooks is the most looks that are counted for one element. Real text has a few, and
	// only text with a single one is compared.
	maxLooks = 16

	// A heading with this many letters that ends as a sentence, or has the end of one in it,
	// is running text. It needs fewer when at least bodyLookShare of the running text in
	// paragraphs has the same look.
	longHeading     = 150
	longBodyHeading = 100
	bodyLookShare   = 0.1

	// maxPageWords is the most letters beside the number of a page.
	maxPageWords = 12

	// maxFirstPart is the highest number of the first part that a section can be sure to
	// have. Before a higher one the parts with lower numbers are missing, so the heading in
	// front is more likely something else than its section.
	maxFirstPart = 3
)

// setColor keeps what tells one fill colour from another, zero for black. Colours that
// look the same can differ when they are written in different colour spaces.
func (s *geoGraphicsState) setColor(operator string, operands []pdf.ContentValue, scanner *pdf.ContentScanner) {
	var name string // of a colour space or a pattern
	var values []byte
	for _, v := range operands[:min(len(operands), 8)] {
		switch {
		case v.Kind == pdf.KindName:
			name = scanner.Name(v)
		case v.IsNumber():
			values = append(values, byte(math.Round(255*min(max(v.Number(), 0), 1))))
		}
	}
	switch operator {
	case "cs":
		s.color, s.space = 0, name
		return
	case "g", "rg", "k":
		s.space = operator
	}
	if c := s.space + string(values); c == "g\x00" || c == "rg\x00\x00\x00" || c == "k\x00\x00\x00\xff" {
		s.color = 0
		return
	}
	h := fnv.New32a()
	h.Write([]byte(s.space + "/" + name + "/"))
	h.Write(values)
	s.color = h.Sum32()
}

func (b *block) addLook(l look, letters int) {
	for i := range b.looks {
		if b.looks[i].look == l {
			b.looks[i].letters += letters
			return
		}
	}
	if len(b.looks) == maxLooks {
		return
	}
	b.looks = append(b.looks, lookLetters{l, letters})
}

// look returns how most of the text looks. Only reports whether all of it does.
func (b *block) look() (most look, only bool) {
	letters := -1
	for _, l := range b.looks {
		if l.letters > letters {
			most, letters = l.look, l.letters
		}
	}
	return most, len(b.looks) == 1
}

// UntaggedTitles are paragraphs (P) that look exactly like headings of the same document.
type UntaggedTitles struct {
	// Titles are in document order, and Like is a heading with the same look and edge as the
	// first of them.
	Titles []PlacedElement
	Like   PlacedElement
	// Headings is the number of headings with this look, and Types are their types.
	Headings int
	Types    []string
	Font     string
	Size     float64
	Bold     bool
}

// PlacedElement is an element with the page and area of its text.
type PlacedElement struct {
	Element *Element
	Page    int
	Box     *Rect // nil when it is not known
}

func (b *block) placed() PlacedElement { return PlacedElement{b.element, b.page, b.box} }

type untaggedTitles struct {
	titles, headings []*block
	look             look
	edges            map[edge]*block // the last heading so far, or else the first one
	started          bool            // a heading came before
}

// edge is the left edge of a text or its middle, in steps of sameEdge.
type edge struct {
	middle bool
	at     int
}

func edgesOf(box *Rect) [2]edge {
	step := func(v float64) int { return int(math.Round(v / sameEdge)) }
	return [2]edge{{false, step(box.X0)}, {true, step((box.X0 + box.X1) / 2)}}
}

// UntaggedTitles returns a group for each look. Compared says whether some headings of the
// document show what a heading looks like. The error is that of a stop.
func (d *Document) UntaggedTitles(ctx context.Context) (groups []UntaggedTitles, compared bool, err error) {
	p, err := d.readParagraphs(ctx)
	if err != nil {
		return nil, false, err
	}
	for _, found := range p.untaggedTitles() {
		compared = true
		if len(found.titles) == 0 {
			continue
		}
		g := UntaggedTitles{Like: found.titles[0].like.placed(), Headings: len(found.headings), Font: found.look.font, Size: float64(found.look.size) / 10, Bold: found.look.bold}
		for _, b := range found.titles {
			g.Titles = append(g.Titles, b.placed())
		}
		for _, b := range found.headings {
			g.Types = append(g.Types, b.element.Type)
		}
		slices.Sort(g.Types)
		g.Types = slices.Compact(g.Types)
		groups = append(groups, g)
	}
	return groups, compared, ctx.Err()
}

// untaggedTitles returns the looks that belong to headings, each with the paragraphs that
// have it too and read like a heading. Left out are paragraphs without a number on the first
// page before a heading with that look, those that stand beside other text or where no
// heading of that look stands, and running headers.
func (p *paragraphs) untaggedTitles() []*untaggedTitles {
	if p.looksKnown {
		return p.titles
	}
	p.looksKnown = true
	byLook := map[look]*untaggedTitles{}
	others, body, all := map[look]int{}, map[look]int{}, 0
	for _, b := range p.blocks {
		if !b.known || b.letters == 0 {
			continue
		}
		l, only := b.look()
		switch {
		case !b.element.IsHeading():
			others[l]++
			if b.prose {
				body[l] += b.letters
				all += b.letters
			}
		case only:
			t := byLook[l]
			if t == nil {
				t = &untaggedTitles{look: l, edges: map[edge]*block{}}
				byLook[l] = t
				p.titles = append(p.titles, t)
			}
			t.headings = append(t.headings, b)
		}
	}
	p.titles = slices.DeleteFunc(p.titles, func(t *untaggedTitles) bool {
		if len(t.headings) < max(MinSameLook, others[t.look]) || float64(body[t.look]) > maxBodyShare*float64(all) {
			delete(byLook, t.look)
			return true
		}
		for _, h := range slices.Backward(t.headings) {
			t.stands(h)
		}
		return false
	})
	lines := runningLines{}
	var before *block // with text
	for i, b := range p.blocks {
		if !b.known || b.runes == 0 {
			continue
		}
		l, only := b.look()
		t := byLook[l]
		switch {
		case b.element.IsHeading():
			if t != nil && only {
				t.stands(b)
				t.started = true
			}
		case t != nil && only && !b.prose:
			lines.add(b)
			// The first page often begins with a letterhead, names and titles of its own kind.
			begun := t.started || b.page > 1 || sectionNumber(b.start) != nil
			if begun && b.plain && !b.nested && b.letters >= minTitleLetters && b.readsLikeHeading() && !b.beside(before) && !b.beside(nextWithText(p.blocks[i+1:])) {
				if b.like = t.aligned(b); b.like != nil {
					t.titles = append(t.titles, b)
				}
			}
		}
		before = b
	}
	for _, t := range p.titles {
		t.titles = slices.DeleteFunc(t.titles, func(b *block) bool {
			if lines.has(b) {
				b.like = nil
			}
			return b.like == nil
		})
	}
	return p.titles
}

// stands notes where a heading stands.
func (t *untaggedTitles) stands(h *block) {
	if h.box != nil {
		for _, e := range edgesOf(h.box) {
			t.edges[e] = h
		}
	}
}

func nextWithText(blocks []*block) *block {
	for _, b := range blocks {
		if b.known && b.runes > 0 {
			return b
		}
	}
	return nil
}

// beside reports whether another block has a line at the height of this one, as beside a
// run-in title or a label.
func (b *block) beside(other *block) bool {
	near := func(line float64) bool {
		return OnOneLine(b.first, line, float64(b.style.size)/10, float64(b.style.size)/10)
	}
	return other != nil && other.page == b.page && (near(other.first) || near(other.line))
}

// aligned returns a heading that begins at the same left edge or has the same middle: one of
// the last before the block, or else the first one after it.
func (t *untaggedTitles) aligned(b *block) (found *block) {
	if b.box == nil {
		return nil
	}
	for _, e := range edgesOf(b.box) {
		for _, near := range []int{0, -1, 1} {
			found = cmp.Or(found, t.edges[edge{e.middle, e.at + near}])
		}
	}
	return found
}

// HeadingText is what the text of a heading says about its place in the document.
type HeadingText struct {
	PlacedElement
	// Known is false when its text or how that looks could not be read, and then nothing
	// but Element is set.
	Known bool
	// Level is zero for the type H.
	Level          int
	Letters, Lines int
	// Running says that it is as long as running text and written in sentences.
	Running bool
	// PageNumber says that it is the number of its page, in the top or bottom margin.
	PageNumber bool
	// Section is the heading that has the number of the section around this one, such as
	// "2" for "2.1". Previous is the one with the number just before this one in the same
	// section, such as "2.1" for "2.2", if it looks the same. Each is nil when there is
	// none or when it is not certain.
	Section, Previous *HeadingText

	number []int
	look   look
}

// HeadingTexts returns the headings with text of their own in document order. One whose text
// can be read but has no look is left out, such as invisible text over a scan. The error is
// that of a stop.
func (d *Document) HeadingTexts(ctx context.Context) ([]*HeadingText, error) {
	p, err := d.readParagraphs(ctx)
	if err != nil {
		return nil, err
	}
	body, all := map[look]int{}, 0
	for _, b := range p.blocks {
		if b.prose {
			l, _ := b.look()
			body[l] += b.letters
			all += b.letters
		}
	}
	var list, open []*HeadingText
	for _, b := range p.blocks {
		e := b.element
		if !e.IsHeading() || b.known && b.runes == 0 {
			continue
		}
		if b.noLook {
			open = nil // it may have a number
			continue
		}
		h := &HeadingText{PlacedElement: PlacedElement{Element: e}, Known: b.known}
		list = append(list, h)
		if !b.known {
			open = nil
			continue
		}
		h.PlacedElement, h.Letters, h.Lines = b.placed(), b.letters, b.lines
		h.look, _ = b.look()
		h.PageNumber = b.isPageNumber(p.reader.geometry)
		if e.ActualText.State != Absent || e.Alt.State != Absent {
			continue // that is what is read
		}
		// The end of a question is no sign, because many titles are questions, and neither
		// is that of a note in brackets.
		sentence := !b.bracket && strings.ContainsRune(sentenceEnds, b.last) && !strings.ContainsRune(questionMarks, b.last) || sentenceInside(b.start)
		h.Running = sentence && (b.letters >= longHeading || b.letters >= longBodyHeading && float64(body[h.look]) >= bodyLookShare*float64(all) && all > 0)
		if h.Level, _ = strconv.Atoi(e.Type[1:]); h.Level == 0 {
			continue
		}
		if h.number = sectionNumber(b.start); h.number != nil {
			open = h.follow(open)
		}
	}
	return list, ctx.Err()
}

// isPageNumber reports whether the text is the number of its page alone, or also that of all
// pages with a word or two, such as "Page 2 of 8". One with a full stop, "2.", is more
// likely that of a section.
func (b *block) isPageNumber(g *ContentGeometry) bool {
	page := g.Page(b.page)
	if b.letters > maxPageWords || !unicode.IsDigit(b.last) || page == nil || page.VisibleBox == nil {
		return false
	}
	if body := page.VisibleBox.BodyArea(); b.first >= body.Y0 && b.first <= body.Y1 {
		return false
	}
	numbers := strings.FieldsFunc(string(b.start), func(r rune) bool { return !unicode.IsDigit(r) })
	if len(numbers) == 0 || numbers[0] != strconv.Itoa(b.page) {
		return false
	}
	return len(numbers) == 1 && b.letters == 0 || len(numbers) == 2 && len(g.Pages) > 1 && numbers[1] == strconv.Itoa(len(g.Pages))
}

// follow finds the section and the previous part of a heading among those that are open: the
// last numbered heading and the sections around it. It returns the new ones.
func (h *HeadingText) follow(open []*HeadingText) []*HeadingText {
	var sibling *HeadingText
	last := len(h.number) - 1
	for len(open) > 0 {
		o := open[len(open)-1]
		if len(o.number) == len(h.number) && slices.Equal(o.number[:last], h.number[:last]) {
			sibling = o
		}
		if len(o.number) <= last && slices.Equal(o.number, h.number[:len(o.number)]) {
			break
		}
		open = open[:len(open)-1]
	}
	switch {
	case sibling != nil:
		h.Section = sibling.Section
		if sibling.look == h.look && sibling.number[last]+1 == h.number[last] {
			h.Previous = sibling
		}
	case len(open) > 0 && h.number[last] <= maxFirstPart:
		h.Section = open[len(open)-1]
	}
	return append(open, h)
}

// sectionNumber reads a number such as "2", "2.1." or "§ 3" at the start of a title. It is
// nil when there is none, when it does not stand apart from the title, or when what
// follows is no word: then it may be a date, an amount or a part of a longer number.
func sectionNumber(text []rune) []int {
	i := 0
	if len(text) > 0 && text[0] == '§' {
		for i = 1; i < len(text) && text[i] == ' '; i++ {
		}
	}
	var number []int
	for {
		n, digits := 0, 0
		for ; i < len(text) && digits < 3 && text[i] >= '0' && text[i] <= '9'; i++ {
			n, digits = 10*n+int(text[i]-'0'), digits+1
		}
		if digits == 0 {
			break // after the last mark
		}
		if digits > 2 {
			return nil
		}
		if number = append(number, n); i == len(text) || text[i] != '.' && text[i] != ')' {
			break
		}
		if i++; text[i-1] == ')' {
			break
		}
	}
	if len(number) == 0 || i >= len(text) || text[i] != ' ' {
		return nil
	}
	word := 0
	for i++; i < len(text) && unicode.IsLetter(text[i]); i++ {
		word++
	}
	if word == 0 {
		return nil
	}
	return number
}

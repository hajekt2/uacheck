package facts

import (
	"cmp"
	"context"
	"hash/fnv"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"ua1.dev/uacheck/internal/pdf"
)

// The thresholds below are uacheck's own quality heuristics, not values from a standard.
const (
	// MinSameLook is the least number of headings that show what a heading of the document
	// looks like. They also have to be at least half of all paragraphs and headings with
	// that look, and maxBodyShare is the most of the running text that may have it.
	MinSameLook  = 3
	maxBodyShare = 0.02
	// minTitleLetters is the least number of letters in a title without a heading tag.
	minTitleLetters = 4
	// maxLooks is the most looks that are counted for one element. Real text has a few, and
	// only text with a single one is compared.
	maxLooks = 16

	// longHeading is the least number of letters in a heading that is running text, and
	// bodyLookShare how much of the running text in paragraphs has to look the same.
	longHeading   = 100
	bodyLookShare = 0.1

	// maxFirstPart is the highest number of the first part that a section can be sure to
	// have. Before a higher one the parts with lower numbers are missing.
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

// UntaggedTitles are paragraphs (P) that look exactly like headings of the same document and
// begin a section as they do.
type UntaggedTitles struct {
	// Titles are in document order, and Like is a heading with the same look: the last one
	// before the first of them, or else the first one after it.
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

// UntaggedTitles returns a group for each look. Compared says whether some headings of the
// document show what a heading looks like. The error is that of a stop.
func (d *Document) UntaggedTitles(ctx context.Context) (groups []UntaggedTitles, compared bool, err error) {
	p, err := d.readParagraphs(ctx)
	if err != nil {
		return nil, false, err
	}
	for _, h := range p.titleLooks() {
		compared = true
		if len(h.titles) == 0 {
			continue
		}
		g := UntaggedTitles{Like: h.titles[0].like.placed(), Headings: len(h.headings), Font: h.look.font, Size: float64(h.look.size) / 10, Bold: h.look.bold}
		for _, b := range h.titles {
			g.Titles = append(g.Titles, b.placed())
		}
		for _, b := range h.headings {
			g.Types = append(g.Types, b.element.Type)
		}
		slices.Sort(g.Types)
		g.Types = slices.Compact(g.Types)
		groups = append(groups, g)
	}
	return groups, compared, ctx.Err()
}

// titleLook is a look that belongs to headings.
type titleLook struct {
	look
	headings, titles []*block // titles have no heading tag
}

// titleLooks finds the paragraphs that have the look of headings, read like one, and begin a
// section. The sign of this is a section number, or that running text or a list follows and
// no heading, figure or line in that look stands right before. No other paragraph or heading
// has the same text.
func (p *paragraphs) titleLooks() []*titleLook {
	if p.looksKnown {
		return p.looks
	}
	p.looksKnown = true
	byLook, others, texts := map[look]*titleLook{}, map[look]int{}, map[string]int{}
	for _, b := range p.blocks {
		if !b.known || b.letters == 0 {
			continue
		}
		texts[string(b.start)]++
		l, only := b.look()
		switch {
		case !b.element.IsHeading():
			others[l]++
		case only:
			if byLook[l] == nil {
				byLook[l] = &titleLook{look: l}
				p.looks = append(p.looks, byLook[l])
			}
			byLook[l].headings = append(byLook[l].headings, b)
		}
	}
	p.looks = slices.DeleteFunc(p.looks, func(h *titleLook) bool {
		few := len(h.headings) < max(MinSameLook, others[h.look]) || float64(p.body[h.look]) > maxBodyShare*float64(p.prose)
		if few {
			delete(byLook, h.look)
		}
		return few
	})
	last := map[look]*block{}
	var before, title *block // a title waits for what follows
	for _, b := range p.blocks {
		if b.element.Type == "P" && b.runes == 0 {
			continue
		}
		if title != nil {
			if (sectionNumber(string(title.start)) != nil || b.isText()) && !title.beside(b) {
				h := byLook[title.looks[0].look]
				title.like = cmp.Or(last[h.look], h.headings[0])
				h.titles = append(h.titles, title)
			}
			title = nil
		}
		l, only := b.look()
		h := byLook[l]
		switch {
		case h == nil || !only || !b.known:
		case b.element.IsHeading():
			last[l] = b
		case b.plain && !b.prose && b.letters >= minTitleLetters && b.readsLikeHeading() && texts[string(b.start)] == 1 && !b.goesOn(before):
			title = b
		}
		before = b
	}
	return p.looks
}

// isText reports whether the block is what stands below a title: running text, also when it
// leads to something with a colon, or a list.
func (b *block) isText() bool {
	return b.prose || b.element.Type == "L" || b.element.Type == "TOC" ||
		b.element.Type == "P" && b.letters >= sentenceLetters && strings.ContainsRune(pauses, b.last)
}

// goesOn reports whether the block belongs to what stands before it.
func (b *block) goesOn(before *block) bool {
	if before == nil {
		return false
	}
	l, _ := before.look()
	part := before.element.IsHeading() || before.element.Type == "Figure" || l == b.looks[0].look
	return part && sectionNumber(string(b.start)) == nil || b.beside(before)
}

// beside reports whether another block has a line at the height of this one, as beside a
// run-in title or a label.
func (b *block) beside(other *block) bool {
	near := func(line float64) bool {
		return OnOneLine(b.first, line, float64(b.style.size)/10, float64(b.style.size)/10)
	}
	return other != nil && other.page == b.page && (near(other.first) || near(other.line))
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
	// Running says that it is written in sentences and looks like the running text.
	Running bool
	// Section is the heading with the number of the section around this one, such as "2" for
	// "2.1". Like is one with the same look and the level that most headings of the same
	// section have. Each is nil when there is none or when it is not certain.
	Section, Like *HeadingText

	look   look
	number []int
	parts  *parts
}

// parts are headings with consecutive numbers in one section, which is nil when it is not
// known.
type parts struct {
	section *HeadingText
	list    []*HeadingText
}

// level returns the one that most of at least two parts have, and zero without one.
func (p *parts) level() int {
	count := map[int]int{}
	for _, h := range p.list {
		if count[h.Level]++; count[h.Level] > max(1, len(p.list)/2) {
			return h.Level
		}
	}
	return 0
}

// HeadingTexts returns the headings with text of their own in document order. One whose text
// can be read but has no look is left out, such as invisible text over a scan, and so is an
// entry of the contents with a row of dots. The error is that of a stop.
func (d *Document) HeadingTexts(ctx context.Context) ([]*HeadingText, error) {
	p, err := d.readParagraphs(ctx)
	if err != nil {
		return nil, err
	}
	if p.headings != nil {
		return p.headings, nil
	}
	p.headings = []*HeadingText{}
	var open []*HeadingText // the last heading with a number and the sections around it
	for _, b := range p.blocks {
		e := b.element
		if !e.IsHeading() || b.known && b.runes == 0 || strings.Contains(string(b.start), "....") {
			continue
		}
		h := &HeadingText{PlacedElement: PlacedElement{Element: e}, Known: b.known}
		if !b.noLook {
			p.headings = append(p.headings, h)
		}
		if !b.known {
			open = nil // it may have a number
			continue
		}
		h.PlacedElement, h.Letters, h.Lines = b.placed(), b.letters, b.lines
		h.look, _ = b.look()
		h.Level, _ = strconv.Atoi(e.Type[1:])
		if e.ActualText.State != Absent || e.Alt.State != Absent {
			open = nil // that is what is read
			continue
		}
		sentence := strings.ContainsRune(sentenceEnds, b.last) && !strings.ContainsRune(questionMarks, b.last) || sentenceInside(b.start)
		h.Running = sentence && b.letters >= longHeading && p.prose > 0 && float64(p.body[h.look]) >= bodyLookShare*float64(p.prose)
		h.number = sectionNumber(string(b.start))
		if h.number == nil || h.Level == 0 {
			// It can begin a section with numbers of its own.
			if at := slices.IndexFunc(open, func(o *HeadingText) bool { return o.Level >= h.Level }); at >= 0 {
				open = open[:at]
			}
			continue
		}
		open = h.follow(open)
	}
	for _, h := range p.headings {
		h.compare()
	}
	return p.headings, ctx.Err()
}

// follow finds the parts that a heading belongs to among those that are open, and returns
// the new ones.
func (h *HeadingText) follow(open []*HeadingText) []*HeadingText {
	last := len(h.number) - 1
	for ; len(open) > 0; open = open[:len(open)-1] {
		o := open[len(open)-1]
		if len(o.number) <= last && slices.Equal(o.number, h.number[:len(o.number)]) {
			break
		}
		if len(o.number) == len(h.number) && slices.Equal(o.number[:last], h.number[:last]) && o.number[last]+1 == h.number[last] {
			h.parts = o.parts
		}
	}
	if h.parts == nil {
		h.parts = &parts{}
		if len(open) > 0 && h.number[last] <= maxFirstPart {
			h.parts.section = open[len(open)-1]
		}
	}
	h.parts.list = append(h.parts.list, h)
	return append(open, h)
}

// compare sets Section and Like. What a heading is compared with has the same level as most
// parts beside it, so that not the right one of two is reported.
func (h *HeadingText) compare() {
	if h.parts == nil {
		return
	}
	level, section := h.parts.level(), h.parts.section
	if section != nil && section.parts.level() == section.Level {
		h.Section = section
	}
	if level == 0 || section != nil && level <= section.Level {
		return
	}
	for _, o := range h.parts.list {
		if o != h && o.Level == level && o.look == h.look {
			h.Like = o
			break
		}
	}
}

var numbered = regexp.MustCompile(`^(?:§ ?)?([1-9]\d?(?:\.[1-9]\d?)*)[.)]? \p{L}`)

// sectionNumber reads a number such as "2", "2.1." or "§ 3" at the start of a title. It is
// nil when there is none or when no word follows: then it may be a date, an amount or a part
// of a longer number.
func sectionNumber(text string) (number []int) {
	found := numbered.FindStringSubmatch(text)
	if found == nil {
		return nil
	}
	for part := range strings.SplitSeq(found[1], ".") {
		n, _ := strconv.Atoi(part)
		number = append(number, n)
	}
	return number
}

package facts

import (
	"context"
	"maps"
	"math"
	"slices"
	"strings"
	"unicode"

	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/rule"
)

// FontFace is what a font says about how its text looks.
type FontFace struct {
	// Name is the font name without a subset prefix, as written by rule.EscapeName. It
	// is empty when there is none or when it is too long for a report.
	Name string
	Bold bool
}

const (
	// forceBold is bit 19 of the font flags (ISO 32000-1, Table 123).
	forceBold = 1 << 18
	// boldWeight is the lowest FontWeight that counts as bold (ISO 32000-1, Table 122:
	// 400 is normal and 700 is bold).
	boldWeight = 600
	// Text of another size cannot be read on any page: the largest one has 14,400 units.
	minTextSize = 0.1
	maxTextSize = 14_400
)

// subsetPrefix reports whether a font name starts like "ABCDEF+" (ISO 32000-1, 9.6.4).
func subsetPrefix(name string) bool {
	return len(name) > 7 && name[6] == '+' && strings.Trim(name[:6], "ABCDEFGHIJKLMNOPQRSTUVWXYZ") == ""
}

// readFontFace returns nil for a Type 3 font: its size says nothing about how high its
// text is.
func (r *geoReader) readFontFace(d dict, subtype string) *FontFace {
	if subtype == "Type3" {
		return nil
	}
	face := &FontFace{}
	if base, why := r.get(d, "BaseFont", "name"); why == "" && len(base.Name) <= rule.MaxFont {
		name := base.Name
		if subsetPrefix(name) {
			name = name[7:]
		}
		face.Bold = boldName(name)
		if name = rule.EscapeName(name); len(name) <= rule.MaxFont {
			face.Name = name
		}
	}
	if subtype == "Type0" {
		fonts, why := r.get(d, "DescendantFonts", "array")
		if why != "" || len(fonts.Array) == 0 {
			return face
		}
		descendant, why := r.resolve(fonts.Array[0], "dictionary")
		if why != "" {
			return face
		}
		d = r.newDict(descendant)
	}
	descriptor, why := r.get(d, "FontDescriptor", "dictionary")
	if why != "" || descriptor.Kind == "" {
		return face
	}
	d = r.newDict(descriptor)
	if flags, why := r.get(d, "Flags", "integer"); why == "" && flags.Integer != nil && *flags.Integer&forceBold != 0 {
		face.Bold = true
	}
	if weight, why := r.get(d, "FontWeight"); why == "" {
		if n, ok := syntaxNumber(weight.SyntaxValue); ok && n >= boldWeight {
			face.Bold = true
		}
	}
	return face
}

// boldName reports whether the name of a font says that it is bold.
func boldName(name string) bool {
	name = strings.ToLower(name)
	for _, part := range []string{"bold", "heavy", "-demi", "-black", ",black"} {
		if strings.Contains(name, part) {
			return true
		}
	}
	return false
}

// addTextStyle fills Font, Size and Baseline of a text run. The matrix leads from the
// text space at the start of the run to the page.
func (r *geoReader) addTextStyle(item *PaintedItem, page pdf.Ref, span pdf.TextSpan, m geoMatrix) {
	if span.Font.Resource == nil || span.Font.Size == nil || *span.Font.Resource >= len(r.content.Fonts.Resources) ||
		rendered(span.RenderingMode, Present) != Present || *span.RenderingMode.Value.Integer == 7 {
		return
	}
	font, why := r.loadFont(page, *span.Font.Resource)
	if why != "" || font.face == nil || font.vertical {
		return
	}
	size := *span.Font.Size
	// A slant, as in m[2], does not change the height of the text.
	across, up := size*m[0], size*m[3]
	if !allFinite(across, up, m[1], m[5]) || across <= 0 || up < minTextSize || up > maxTextSize || math.Abs(size*m[1]) > across/100 {
		return
	}
	item.Font, item.Size, item.Baseline = font.face, up, m[5]
}

// The thresholds below are uacheck's own quality heuristics, not values from a standard.
const (
	// maxHeadingLike is the most paragraphs that HeadingLike keeps. It only counts the
	// others.
	maxHeadingLike = 10_000

	// proseLetters is from how many letters on a paragraph counts as running text. One
	// that ends as a sentence needs only sentenceLetters, but a question alone is none.
	proseLetters    = 100
	sentenceLetters = 15
	// proseShare is the share of the letters in running text that BodySize covers, and
	// boldShare the one from which on bold does not set a paragraph apart.
	proseShare = 0.9
	boldShare  = 0.25

	// maxHeadingRunes and maxHeadingLines are the most that a heading has.
	maxHeadingRunes = 120
	maxHeadingLines = 3
	// How many times the size of the running text a paragraph needs: when it is not
	// bold, and when it is.
	largeRatio     = 1.3
	largeBoldRatio = 1.12
	// sameRatio is the least for one that only stands out because it is bold. It has to
	// be a single line of at most maxBoldRunes before running text or a list.
	sameRatio    = 0.98
	maxBoldRunes = 80
	// A line at the same height with the same text on this many pages is a running
	// header or footer.
	runningPages = 3
)

// HeadingLike is a paragraph (P) that looks like a heading.
type HeadingLike struct {
	Element *Element
	Page    int
	// Box is nil when the area of the text is not known.
	Box *Rect
	// Size is the font size of most of the text, and Font its font.
	Size       float64
	Bold       bool
	Font       string
	Lines      int
	Characters int // without white space
	// BodySize is the size that at least 90% of the letters in running text do not
	// exceed, BodyBold says whether most of these are bold, and BodyFont is the font of
	// most of them.
	BodySize float64
	BodyBold bool
	BodyFont string
}

// HeadingLike returns the paragraphs that look like headings, in document order, and how
// many more there are.
//
// It only looks at P elements that stand on their own, not in a table, list or note, and
// have no other element than Span or Lbl in them. The running text in paragraphs says
// what body text looks like; without any, nothing is known to differ from it.
//
// One with replacement or alternative text of its own is left out. That of a Span or of
// marked content in it does not count: some producers write it for every title, and it
// does not change how the text looks.
//
// A paragraph whose text or font cannot be read is left out, and so is one on a page
// whose content was not completely read. One that UntaggedTitles reports is left out too:
// there is no need to ask. The error is that of a stop.
func (d *Document) HeadingLike(ctx context.Context) ([]HeadingLike, int, error) {
	p, err := d.readParagraphs(ctx)
	if err != nil {
		return nil, 0, err
	}
	body, known := p.reader.body()
	if !known {
		return nil, 0, nil
	}
	p.untaggedTitles()
	found, more := body.headingLike(p.blocks)
	return found, more, ctx.Err()
}

// paragraphs has the text of all paragraphs and headings.
type paragraphs struct {
	// blocks are in document order. Those that are inside another block are nested.
	blocks []*block
	reader blockReader

	titles     []*untaggedTitles
	looksKnown bool
}

func (d *Document) readParagraphs(ctx context.Context) (*paragraphs, error) {
	if d.paragraphs != nil {
		return d.paragraphs, nil
	}
	tree, err := d.Tree(ctx)
	if err != nil {
		return nil, err
	}
	p := &paragraphs{blocks: tree.blocks()}
	if slices.ContainsFunc(p.blocks, (*block).hasText) {
		geometry, err := d.ContentGeometry(ctx)
		if err != nil {
			return nil, err
		}
		p.reader = blockReader{geometry: geometry, read: map[*MarkedSequence]bool{}, sizes: map[int]int{}, fonts: map[string]int{}}
		inText := p.reader
		inText.read = map[*MarkedSequence]bool{}
		for _, b := range p.blocks {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			switch {
			case b.inText:
				inText.readBlock(b)
			case b.hasText():
				p.reader.readBlock(b)
			}
		}
	}
	d.paragraphs = p
	return p, nil
}

// textStyle has the size in tenths, so that rounding in the file does not matter.
type textStyle struct {
	size int
	bold bool
}

// look is all that makes the text of two elements look the same.
type look struct {
	textStyle
	font  string
	color uint32
}

type lookLetters struct {
	look
	letters int
}

// block is an element that is no part of another one, except of elements that only group,
// or a P or heading anywhere. Only a P or heading is read.
type block struct {
	element *Element
	nested  bool // in something else than elements that only group
	inText  bool // in a P, which has the same text
	known   bool // all of its text and how it looks
	noLook  bool // not known because text that can be read has no look, such as invisible text
	plain   bool // a P that can be a heading, going by what is in it
	prose   bool // a P with running text
	// sentence is set for prose, and for a question that may be a heading or running text.
	sentence bool

	style   textStyle // that most letters have
	looks   []lookLetters
	like    *block // set for an untagged title: a heading that it looks like
	font    string // the same
	allBold bool
	letters int
	runes   int    // without white space
	start   []rune // at most maxHeadingRunes+1, with single spaces, nil for prose
	last    rune   // that is no white space, quote or bracket
	bracket bool   // ends with one
	page    int
	lines   int
	first   float64 // baseline of the first line
	line    float64 // and of the last one
	box     *Rect   // nil when it is not known
}

// groupingTypes hold blocks and say nothing about how these look.
var groupingTypes = map[string]bool{"Document": true, "Part": true, "Art": true, "Sect": true, "Div": true, "NonStruct": true}

func (b *block) hasText() bool { return b.element.Type == "P" || b.element.IsHeading() }

// blocks returns the blocks in document order.
func (t *Tree) blocks() []*block {
	var list []*block
	groups := make([]bool, len(t.Elements)) // and everything around it groups too
	inside := make([]*block, len(t.Elements))
	for i, e := range t.Elements { // parents first
		if e.Parent != nil && !groups[e.Parent.index] {
			b := inside[e.Parent.index]
			inside[i] = b
			if b != nil && e.Type != "Span" && e.Type != "Lbl" && e.Type != "NonStruct" {
				b.plain = false
			}
			// What is in a heading belongs to that heading.
			if (e.Type == "P" || e.IsHeading()) && !e.hidden && (b == nil || !b.element.IsHeading()) {
				inside[i] = &block{element: e, nested: true, inText: b != nil && b.hasText()}
				list = append(list, inside[i])
			}
			continue
		}
		if groupingTypes[e.Type] {
			groups[i] = true
			continue
		}
		inside[i] = &block{element: e, plain: e.Type == "P" && e.gap == nil && e.Alt.State == Absent && e.ActualText.State == Absent}
		list = append(list, inside[i])
	}
	return list
}

// blockReader reads paragraphs and adds up what the running text in them looks like.
type blockReader struct {
	geometry *ContentGeometry
	// read has the sequences that belong to a block. Any number of elements may name the
	// same one, and only the first gets it.
	read map[*MarkedSequence]bool

	// Letters of running text by size, by name of the font, in all and in bold.
	sizes     map[int]int
	fonts     map[string]int
	all, bold int

	// Of the current block.
	*block
	byStyle map[textStyle]int
	byFont  map[string]int
	right   float64 // where the last run ends
	noBox   bool
}

// readBlock leaves the block neither plain nor prose when some of it is not known.
func (r *blockReader) readBlock(b *block) {
	r.block, r.byStyle, r.byFont, r.noBox = b, map[textStyle]int{}, map[string]int{}, false
	if !r.readContent() {
		b.plain, b.start = false, nil
		return
	}
	if r.noBox {
		b.box = nil
	}
	b.known, b.allBold = true, true
	most := 0
	for style, n := range r.byStyle {
		b.letters += n
		b.allBold = b.allBold && (style.bold || n == 0)
		if n > most || n == most && style.over(b.style) {
			b.style, most = style, n
		}
	}
	b.font = mostUsed(r.byFont)
	b.sentence = b.letters >= proseLetters || b.letters >= sentenceLetters && strings.ContainsRune(sentenceEnds, b.last)
	// The title of a question ends like a sentence too. Counted as running text it would
	// make the body text as large as the titles.
	b.prose = b.element.Type == "P" && b.sentence && (b.letters >= proseLetters || !strings.ContainsRune(questionMarks, b.last) || sentenceInside(b.start))
	if b.prose {
		b.start = nil
		if !b.nested {
			r.addProse()
		}
	}
}

func (r *blockReader) addProse() {
	for style, n := range r.byStyle {
		r.sizes[style.size] += n
		r.all += n
		if style.bold {
			r.bold += n
		}
	}
	for font, n := range r.byFont {
		r.fonts[font] += n
	}
}

// over orders styles, so that of two with the same number of letters always the same wins.
func (s textStyle) over(other textStyle) bool {
	return s.size > other.size || s.size == other.size && s.bold && !other.bold
}

func (r *blockReader) readContent() bool {
	e, g := r.element, r.geometry
	for _, c := range e.tree.contents[e.contentStart:e.contentEnd] {
		page := g.Page(c.Page)
		if page == nil || page.ContentWhy != "" {
			return false
		}
		if c.Kind != MarkedContent {
			r.plain = false
			continue
		}
		sequences := g.SequencesFor(c.Page, c.Stream, c.MCID)
		if len(sequences) == 0 {
			sequences = g.OwnedFormSequencesFor(c.Page, c.element, c.MCID)
		}
		if len(sequences) == 0 && page.UnknownFormOwnerWhy != "" {
			return false
		}
		for _, s := range sequences {
			if !r.readSequence(s) {
				return false
			}
		}
	}
	return true
}

// readSequence calls itself for marked content inside. The content reader limits how deep
// that is.
func (r *blockReader) readSequence(s *MarkedSequence) bool {
	if r.read[s] || !s.Closed || s.UnderArtifact {
		return false
	}
	r.read[s] = true
	for i := range s.Items {
		item, known := &s.Items[i], true
		switch item.Kind {
		case ItemTextRun:
			known = item.TextWhy == "" && (item.Font != nil || !item.HasNonWS)
			if known {
				r.addRun(item)
			}
			r.noLook = !known && item.TextWhy == ""
		case ItemImage, ItemShading:
			r.plain = false
		case ItemNestedSequence:
			known = r.readNested(item.Nested)
		}
		if !known {
			return false
		}
	}
	return true
}

func (r *blockReader) readNested(s *MarkedSequence) bool {
	switch {
	case s.UnderArtifact, s.HasMCID && s.OwnerState == Present: // the element that has it reads it
		return true
	case s.MCIDWhy != "" || s.HasMCID && s.OwnerState == Unknown:
		return false
	}
	return r.readSequence(s)
}

func (r *blockReader) addRun(item *PaintedItem) {
	if !item.HasNonWS {
		r.space()
		return
	}
	r.place(item)
	letters := 0
	for _, c := range item.Text {
		if unicode.IsSpace(c) || unicode.IsControl(c) {
			r.space()
			continue
		}
		r.runes++
		if unicode.IsLetter(c) {
			letters++
		}
		r.bracket = unicode.Is(unicode.Pe, c)
		if !r.bracket && !unicode.Is(unicode.Pf, c) && c != '"' && c != '\'' {
			r.last = c
		}
		if len(r.start) <= maxHeadingRunes {
			r.start = append(r.start, c)
		}
	}
	style := textStyle{int(math.Round(item.Size * 10)), item.Font.Bold}
	r.byStyle[style] += letters
	r.byFont[item.Font.Name] += letters
	r.addLook(look{style, item.Font.Name, item.color}, letters)
}

// place adds the area of a run, and a space when the run does not go on where the one
// before it ends.
func (r *blockReader) place(item *PaintedItem) {
	switch {
	case r.lines == 0:
		r.page, r.lines, r.first, r.line = item.Page, 1, item.Baseline, item.Baseline
	case item.Page != r.page:
		r.plain = false
		r.space()
	case math.Abs(item.Baseline-r.line) > item.Size/2: // more than a raised or lowered character
		r.lines++
		r.line = item.Baseline
		r.space()
	case item.Box != nil && item.Box.X0-r.right > item.Size*0.15:
		r.space()
	}
	if item.Box == nil {
		r.noBox = true
		return
	}
	box := *item.Box
	r.right = box.X1
	if r.box != nil {
		box = r.box.Union(box)
	}
	r.box = &box
}

func (b *block) space() {
	if n := len(b.start); n > 0 && n <= maxHeadingRunes && b.start[n-1] != ' ' {
		b.start = append(b.start, ' ')
	}
}

// sentenceEnds and pauses are what running text ends with, or a part of it. A heading can
// end with a question mark.
const (
	sentenceEnds  = ".!?\u2026\u3002\uff0e\uff01\uff1f\u061f\u06d4\u0964"
	questionMarks = "?\uff1f\u061f"
	pauses        = ",;:\uff0c\u3001\uff1b\uff1a\u060c\u061b"
)

// bodyText is what running text looks like.
type bodyText struct {
	size int // see textStyle
	bold bool
	// mayBeBold is set when enough of it is bold that this does not set a paragraph apart.
	mayBeBold bool
	font      string
}

// body reports false when there is no running text.
func (r *blockReader) body() (bodyText, bool) {
	if r.all == 0 {
		return bodyText{}, false
	}
	body := bodyText{bold: 2*r.bold > r.all, mayBeBold: float64(r.bold) > boldShare*float64(r.all), font: mostUsed(r.fonts)}
	covered := 0
	for _, size := range slices.Sorted(maps.Keys(r.sizes)) {
		body.size = size
		if covered += r.sizes[size]; float64(covered) >= proseShare*float64(r.all) {
			break
		}
	}
	return body, true
}

// mostUsed returns the font with the most letters, of two the first by name.
func mostUsed(letters map[string]int) string {
	name, most := "", 0
	for font, n := range letters {
		if n > most || n == most && font < name {
			name, most = font, n
		}
	}
	return name
}

// runningLines has the pages with the same text at the same height.
type runningLines map[runningLine]map[int]bool

type runningLine struct {
	text string
	at   int
}

func lineOf(b *block) runningLine {
	return runningLine{string(b.start), int(math.Round(b.first))}
}

func (l runningLines) add(b *block) {
	if at := lineOf(b); l[at] == nil {
		l[at] = map[int]bool{b.page: true}
	} else if len(l[at]) < runningPages {
		l[at][b.page] = true
	}
}

// has reports whether a block is a running header or footer.
func (l runningLines) has(b *block) bool { return len(l[lineOf(b)]) >= runningPages }

// headingLike returns the blocks that look like headings, without the untagged titles, and
// how many more there are.
func (body bodyText) headingLike(blocks []*block) (found []HeadingLike, more int) {
	pages := runningLines{}
	styles := map[textStyle]int{}
	prose := 0
	var candidates []*block
	var next *block // that has something in it
	for _, b := range slices.Backward(blocks) {
		if b.nested {
			continue
		}
		if b.prose {
			prose++
		}
		if body.setsApart(b, next) {
			candidates = append(candidates, b)
			styles[b.style]++
			pages.add(b)
		}
		if b.element.Type != "P" || b.runes > 0 {
			next = b
		}
	}
	for _, b := range slices.Backward(candidates) {
		// A style that more paragraphs have than there are with running text is what the
		// document mostly consists of.
		if pages.has(b) || styles[b.style] > prose || b.like != nil {
			continue
		}
		if len(found) == maxHeadingLike {
			more++
			continue
		}
		found = append(found, HeadingLike{
			Element: b.element, Page: b.page, Box: b.box, Lines: b.lines, Characters: b.runes,
			Size: float64(b.style.size) / 10, Bold: b.style.bold, Font: b.font,
			BodySize: float64(body.size) / 10, BodyBold: body.bold, BodyFont: body.font,
		})
	}
	return found, more
}

// setsApart reports whether the block looks like a heading beside the body text. Next is
// the block after it.
func (body bodyText) setsApart(b, next *block) bool {
	if !b.plain || b.prose || next == nil || !b.readsLikeHeading() {
		return false
	}
	ratio := float64(b.style.size) / float64(body.size)
	bold := b.allBold && !body.mayBeBold
	switch {
	case ratio >= largeRatio || bold && ratio >= largeBoldRatio:
		return true
	case bold && ratio >= sameRatio:
		return b.lines == 1 && len(b.start) <= maxBoldRunes && (next.sentence || next.element.Type == "L")
	}
	return false
}

// readsLikeHeading looks at the text alone: a few words that are no sentence, no part of
// one, and no address.
func (b *block) readsLikeHeading() bool {
	if b.letters < 2 || 2*b.letters < b.runes || len(b.start) > maxHeadingRunes || b.lines > maxHeadingLines {
		return false
	}
	if strings.ContainsRune(sentenceEnds+pauses, b.last) && !strings.ContainsRune(questionMarks, b.last) {
		return false
	}
	// A bullet or dash begins an item of a list, and a small letter the rest of a sentence.
	first := b.start[0]
	if !unicode.In(first, unicode.L, unicode.N, unicode.Ps, unicode.Pi, unicode.Sc) && !strings.ContainsRune("\"'\u00a7\u00bf\u00a1#", first) {
		return false
	}
	if at := slices.IndexFunc(b.start, unicode.IsLetter); unicode.IsLower(b.start[at]) {
		return false
	}
	text := string(b.start)
	return !strings.Contains(text, "@") && !strings.Contains(text, "//") && !sentenceInside(b.start)
}

// sentenceInside reports whether a sentence ends before the end of the text. A short word
// before the mark is more likely an abbreviation.
func sentenceInside(text []rune) bool {
	word := 0
	for i, r := range text {
		switch {
		case unicode.IsLetter(r):
			word++
			continue
		case word > 3 && strings.ContainsRune(sentenceEnds, r) && i+1 < len(text) && text[i+1] == ' ':
			return true
		}
		word = 0
	}
	return false
}

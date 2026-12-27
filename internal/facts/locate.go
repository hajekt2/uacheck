package facts

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/rule"
)

var (
	_ rule.Target = (*Element)(nil)
	_ rule.Target = (*Content)(nil)
)

// places holds what it takes to locate elements. All of it is computed in a few
// passes over the tree when the first element is located, because most rules on
// most files never locate one.
type places struct {
	// By index in Tree.Elements.
	sibling []int // position among the siblings with the same type, from 1
	page    []int
	heading []int    // the heading before the element, -1 when there is none
	content []string // digest of the content, empty when it is not readable
	n       []int
	near    []*stretch // nil for an element that no other one of its type is equal to
	moves   []bool     // a part could not be read, or another element names the content too
	// pathLength is that of each structure path in characters. A path is only
	// written out when a location can hold it: all paths of a deep tree together
	// can be a thousand times larger than the file.
	pathLength []int
	// text is the text of all content items in document order. textAt and
	// digestAt say where each item starts, with one more entry for the end.
	// nextQuote maps each content item index to the first item from there on
	// that is not in a Private element and has a non-space rune in text.
	text      []rune
	textAt    []int
	nextQuote []int
	digestAt  []digest
	// unread counts the items before each one that are not fully readable.
	unread []int
	// drawnAt is the same as digestAt for drawings made of lines or areas.
	drawnAt []digest
}

// stretch counts the equal elements between two neighbours.
//
// A neighbour is an element without children whose text no other one has. Only its
// letters count: page numbers and amounts are what an edit changes most. Its type
// does not count, because that is what many repairs change.
type stretch struct {
	after digest // the letters of the neighbour before it, empty at the start
	n     int
}

// Locate finds the element in the document and identifies it.
//
// The identity is the original type and what the element contains: its text
// without spaces and the digests of its images, or what is drawn in it when it has
// neither. When that does not tell it from the others, or some of it is unread, the
// neighbour before it counts too, with the number of equal elements up to the next
// neighbour and the position among them.
//
// The first call reads the content of the whole document. If that is stopped, nothing
// of it is kept.
func (e *Element) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	l, id, err := e.LocateAlone(ctx)
	if err == nil {
		l.MCIDs, l.MCIDsTruncated = mcidsOn(l.Page, e.Content)
	}
	return l, id, err
}

// LocateAlone is Locate without the marked content of the element, which can be very long.
func (e *Element) LocateAlone(ctx context.Context) (rule.Location, rule.Identity, error) {
	t := e.tree
	p, err := t.located(ctx)
	if err != nil {
		return rule.Location{}, rule.Identity{}, err
	}
	l := rule.Location{Page: p.page[e.index], Text: p.start(e.contentStart, e.contentEnd), ElementID: elementID(e.ID)}
	if p.pathLength[e.index] <= rule.MaxStructPath {
		l.StructPath = p.writePath(e)
	}
	if heading := p.heading[e.index]; heading >= 0 {
		l.Under = p.start(t.Elements[heading].contentStart, t.Elements[heading].contentEnd)
	}
	if e.Ref != nil && e.Ref.Generation <= maxGeneration {
		l.Object = objectName(*e.Ref)
	}
	setPlace(&l)
	id := rule.Identity{Type: e.OriginalType, Content: p.content[e.index], N: p.n[e.index], MayMove: p.moves[e.index]}
	if near := p.near[e.index]; near != nil {
		// With their number, one more or less does not shift the ID to an equal one.
		id.Content = fmt.Sprintf("%s, one of %d after %s", id.Content, near.n, near.after)
		// A new row that begins with an empty cell takes over the ID of the one below.
		id.MayMove = true
	}
	return l, id, nil
}

// setPlace sets what the location is on.
func setPlace(l *rule.Location) {
	l.On, l.Why = rule.OnElement, ""
	if l.Page == 0 && l.StructPath == "" && l.Object == "" && l.ElementID == "" {
		l.On, l.Why = rule.OnUnknown, "path-too-long"
	}
}

// Locate is for a finding about one content item of an element. It gives the element,
// with its identity, but the page, marked content and text are those of the item. What is
// not known of the item stays empty.
func (c *Content) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	l, id, err := c.element.LocateAlone(ctx)
	if err != nil {
		return rule.Location{}, rule.Identity{}, err
	}
	l.Page, l.Text = c.Page, ""
	if c.index >= 0 {
		l.Text = c.element.tree.places.start(c.index, c.index+1)
	}
	l.MCIDs, l.MCIDsTruncated = mcidsOn(c.Page, []*Content{c})
	setPlace(&l)
	return l, id, nil
}

// HasText reports whether text is shown in the element or anything below it.
// Text that cannot be decoded counts, white space alone does not. The answer is
// Unknown when no text was found, but some content could not be read or there may
// be more than the tree has. Like Locate, the first call reads the content of the
// whole document, and the error is that of a stop.
func (e *Element) HasText(ctx context.Context) (State, error) {
	p, err := e.tree.located(ctx)
	switch {
	case err != nil:
		return Unknown, err
	case slices.ContainsFunc(p.text[p.textAt[e.contentStart]:p.textAt[e.contentEnd]], func(r rune) bool { return r != ' ' }):
		return Present, nil
	case p.unread[e.contentEnd] > p.unread[e.contentStart] || e.gap != nil:
		return Unknown, nil
	}
	return Absent, nil
}

// Shown says what the content of an element shows. Of several items the last in this
// list counts.
type Shown int

const (
	ShowsNothing Shown = iota // or only white space
	ShowsDrawing              // made of lines or areas
	ShowsUnread               // something that could not be read or decoded
	ShowsContent              // text, an image or an annotation
)

// ShowsOwn says what the content of the element itself shows, without that of its
// children. When it has any, the first call reads the content of the whole document,
// like Locate.
func (e *Element) ShowsOwn(ctx context.Context) (Shown, error) {
	shown, _, err := e.ShowsOwnIn(ctx)
	return shown, err
}

// ShowsOwnIn does the same and returns the first content item that shows it, nil for
// ShowsNothing.
func (e *Element) ShowsOwnIn(ctx context.Context) (Shown, *Content, error) {
	if len(e.Content) == 0 {
		return ShowsNothing, nil, nil
	}
	p, err := e.tree.located(ctx)
	if err != nil {
		return ShowsUnread, nil, err
	}
	shown, in := ShowsNothing, (*Content)(nil)
	for _, c := range e.Content {
		i, decoded := c.index, false
		images := p.digestAt[i+1].length - p.digestAt[i].length // what the digest has beside the text
		for _, r := range p.text[p.textAt[i]:p.textAt[i+1]] {
			if r != ' ' {
				images--
				decoded = decoded || r != unicode.ReplacementChar
			}
		}
		own := ShowsNothing
		switch {
		case c.Kind == Annotation || decoded || images > 0:
			return ShowsContent, c, nil
		case c.Kind == OtherObject || p.unread[i+1] > p.unread[i]:
			own = ShowsUnread
		case p.drawnAt[i+1].length > p.drawnAt[i].length:
			own = ShowsDrawing
		}
		if own > shown {
			shown, in = own, c
		}
	}
	return shown, in, nil
}

func (t *Tree) located(ctx context.Context) (*places, error) {
	if t.places == nil {
		p, err := t.locateAll(ctx)
		if err != nil {
			return nil, err
		}
		t.places = p
	}
	return t.places, nil
}

// maxGeneration is the highest generation number (ISO 32000-1, Annex C).
const maxGeneration = 65535

func objectName(ref pdf.Ref) string { return fmt.Sprintf("%d %d R", ref.Object, ref.Generation) }

// mcidsOn returns the marked content in the content of the page itself. That in
// other streams is numbered separately. It returns at most rule.MaxMCIDs and
// reports whether there are more.
func mcidsOn(page int, content []*Content) (ids []int, more bool) {
	for _, c := range content {
		if c.Kind == MarkedContent && page != 0 && c.Page == page && c.Stream == nil {
			if len(ids) == rule.MaxMCIDs {
				return ids, true
			}
			ids = append(ids, c.MCID)
		}
	}
	return ids, false
}

func (t *Tree) locateAll(ctx context.Context) (*places, error) {
	passages, err := t.passages(ctx)
	if err != nil {
		return nil, err
	}
	n := len(t.Elements)
	p := &places{sibling: make([]int, n), page: make([]int, n), heading: make([]int, n), content: make([]string, n), n: make([]int, n), near: make([]*stretch, n),
		moves: make([]bool, n), pathLength: make([]int, n)}
	p.countSiblings(t.Children)
	private := make([]bool, n)
	last := -1
	for i, e := range t.Elements {
		p.countSiblings(e.Children)
		p.addPath(e)
		private[i] = e.Type == "Private" || e.Parent != nil && private[e.Parent.index]
		p.heading[i] = last
		if e.IsHeading() && !e.Hidden() {
			last = i
		}
	}
	p.findPages(t.Elements)
	shared, unsure := p.join(t.contents, passages, private)

	type key struct{ name, content string }
	counted := map[key]int{}
	letters, seen := make([]digest, n), map[digest]int{}
	for i, e := range t.Elements {
		p.n[i] = 1
		p.moves[i] = e.gap != nil || shared[e.contentEnd] > shared[e.contentStart]
		if unsure[e.contentEnd] > unsure[e.contentStart] {
			continue
		}
		if d := p.digestAt[e.contentEnd].after(p.digestAt[e.contentStart]); d.length > 0 {
			p.content[i] = d.String()
		} else if d = p.drawnAt[e.contentEnd].after(p.drawnAt[e.contentStart]); d.length > 0 {
			p.content[i] = "drawing " + d.String()
		}
		counted[key{e.OriginalType, p.content[i]}]++
		if len(e.Children) == 0 && !p.moves[i] {
			for _, r := range p.text[p.textAt[e.contentStart]:p.textAt[e.contentEnd]] {
				if unicode.IsLetter(r) {
					letters[i].add(uint32(r))
				}
			}
			seen[letters[i]]++
		}
	}
	type place struct {
		key
		after digest
	}
	stretches, after := map[place]*stretch{}, digest{}
	for i, e := range t.Elements {
		if letters[i].length > 0 && seen[letters[i]] == 1 {
			after = letters[i]
		}
		at := place{key{e.OriginalType, p.content[i]}, after}
		if at.content != "" && counted[at.key] == 1 {
			continue
		}
		if stretches[at] == nil {
			stretches[at] = &stretch{after: after}
		}
		stretches[at].n++
		p.near[i], p.n[i] = stretches[at], stretches[at].n
	}
	return p, nil
}

func (p *places) countSiblings(siblings []*Element) {
	counts := map[string]int{}
	for _, e := range siblings {
		counts[e.OriginalType]++
		p.sibling[e.index] = counts[e.OriginalType]
	}
}

// findPages gives each element the page of its own first content item, else the
// one it names, else that of its first child that has one.
func (p *places) findPages(elements []*Element) {
	for i := len(elements) - 1; i >= 0; i-- { // children first
		e := elements[i]
		page := 0
		for _, c := range e.Content {
			if page = c.Page; page != 0 {
				break
			}
		}
		if page == 0 {
			page = e.page
		}
		if page == 0 {
			page = p.page[i] // left there by the first child
		}
		p.page[i] = page
		if e.Parent != nil && page != 0 {
			p.page[e.Parent.index] = page
		}
	}
}

// join strings the passages together. It returns how many of the first i content items
// another element names too, and how many are unread or have an unknown image.
func (p *places) join(contents []*Content, passages []*passage, private []bool) (shared, unsure []int) {
	p.unread, shared, unsure = make([]int, len(contents)+1), make([]int, len(contents)+1), make([]int, len(contents)+1)
	p.textAt, p.digestAt, p.drawnAt = make([]int, len(contents)+1), make([]digest, len(contents)+1), make([]digest, len(contents)+1)
	space := func() {
		if len(p.text) > 0 && p.text[len(p.text)-1] != ' ' {
			p.text = append(p.text, ' ')
		}
	}
	var line *Element
	for i, c := range contents {
		p.textAt[i], p.digestAt[i+1], p.drawnAt[i+1] = len(p.text), p.digestAt[i], p.drawnAt[i]
		p.unread[i+1], shared[i+1], unsure[i+1] = p.unread[i], shared[i], unsure[i]
		// Text of different blocks does not run together.
		if block := blockOf(c.element); block != line {
			line = block
			space()
		}
		passage := passages[i]
		if passage == nil {
			continue
		}
		p.drawnAt[i+1] = p.drawnAt[i].join(passage.drawing.digest)
		if passage.unread {
			p.unread[i+1]++
		}
		if passage.unread || passage.unknownImage {
			unsure[i+1]++
		}
		if passage.shared {
			shared[i+1]++
		}
		for _, r := range passage.text {
			if unicode.IsSpace(r) || unicode.IsControl(r) {
				space()
			} else {
				p.text = append(p.text, r)
			}
		}
		p.digestAt[i+1] = p.digestAt[i].join(passage.digest)
	}
	p.textAt[len(contents)] = len(p.text)
	p.nextQuote = make([]int, len(contents)+1)
	next := len(contents)
	p.nextQuote[len(contents)] = next
	for i := len(contents) - 1; i >= 0; i-- {
		if !private[contents[i].element.index] && hasVisibleRune(p.text[p.textAt[i]:p.textAt[i+1]]) {
			next = i
		}
		p.nextQuote[i] = next
	}
	return shared, unsure
}

// hasVisibleRune reports whether a slice of p.text has a rune other than a
// space. Because join never puts two spaces together, any slice of two or more
// runes has one.
func hasVisibleRune(text []rune) bool {
	return len(text) > 1 || len(text) == 1 && text[0] != ' '
}

// blockOf returns the nearest element that is not part of a line of text.
func blockOf(e *Element) *Element {
	for inlineTypes[e.Type] && e.Parent != nil {
		e = e.Parent
	}
	return e
}

// start returns how the visible text of the content items from one to before
// another begins, omitting text in Private elements and their descendants
// (ISO 32000-1, Table 333).
func (p *places) start(from, to int) string {
	text, _ := p.quote(from, to, rule.MaxLocationText)
	return text
}

// quote returns the same up to a number of characters, and whether the text goes on.
func (p *places) quote(from, to, most int) (string, bool) {
	// Two more than fit, because the first of them can be a space.
	return cutQuote(p.appendVisible(make([]rune, 0, most+2), from, to, most+2), most)
}

// appendVisible adds at most a number of characters.
func (p *places) appendVisible(out []rune, from, to, most int) []rune {
	most += len(out)
	prevEnd := -1
	for i := p.nextQuote[from]; i < to && len(out) < most; i = p.nextQuote[i+1] {
		part := p.text[p.textAt[i]:p.textAt[i+1]]
		leading := len(part) > 0 && part[0] == ' '
		for len(part) > 0 && part[0] == ' ' {
			part = part[1:]
		}
		if n := len(out); n > 0 && out[n-1] != ' ' && (leading || prevEnd >= 0 && p.textAt[i] > prevEnd) {
			out = append(out, ' ')
		}
		out = append(out, part[:min(len(part), most-len(out))]...)
		prevEnd = p.textAt[i+1]
	}
	return out
}

func cutQuote(text []rune, most int) (string, bool) {
	cut := len(text) > most && hasVisibleRune(text[most:])
	s := strings.TrimRight(string(text[:min(len(text), most)]), " ")
	if strings.Trim(s, " \ufffd") == "" { // nothing that could be decoded
		return "", cut
	}
	return s, cut
}

// addPath extends the path of the parent, which comes first in document order.
func (p *places) addPath(e *Element) {
	step := rule.StructPathStep(e.OriginalType, p.sibling[e.index])
	p.pathLength[e.index] = utf8.RuneCountInString(step)
	if e.Parent != nil {
		p.pathLength[e.index] += p.pathLength[e.Parent.index]
	}
}

func (p *places) writePath(e *Element) string {
	var steps []string
	for ; e != nil; e = e.Parent {
		steps = append(steps, rule.StructPathStep(e.OriginalType, p.sibling[e.index]))
	}
	slices.Reverse(steps)
	return strings.Join(steps, "")
}

func elementID(id Entry) string {
	// No character has more than four bytes, so a longer ID need not be written.
	if id.State != Present || len(id.Value) > 4*rule.MaxElementID {
		return ""
	}
	text := rule.ElementIDText(id.Value)
	if utf8.RuneCountInString(text) > rule.MaxElementID {
		return ""
	}
	return text
}

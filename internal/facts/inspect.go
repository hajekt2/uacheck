package facts

import (
	"context"
	"unicode"

	"ua1.dev/uacheck/internal/pdf"
)

// What is in this file is for looking at a document, not for judging it: package inspect
// shows it to a person. Rules have no need of it.

// Index is the position of the element in Tree.Elements.
func (e *Element) Index() int { return e.index }

// NamedPage is the 1-based number of the page that the Pg entry of the element itself names,
// or zero.
func (e *Element) NamedPage() int { return e.page }

// OwnGap is what could not be read of the element itself. Gap also has what is below it.
func (e *Element) OwnGap() *Gap { return e.ownGap }

// ContentRange says which of Tree.Contents belong to the element and to everything below it:
// those from one position to before another.
func (e *Element) ContentRange() (from, to int) { return e.contentStart, e.contentEnd }

// Contents are the content items of all elements, in the order of the tree.
func (t *Tree) Contents() []*Content { return t.contents }

// Element is the one that lists the content item.
func (c *Content) Element() *Element { return c.element }

// Quote is how some text begins.
type Quote struct {
	Text string
	// Cut says that the text goes on.
	Cut bool
	// Unread says that a part of the content could not be read or decoded.
	Unread bool
}

// Quote returns the text of the content items of the element itself, up to a number of
// characters. That in a Private element is left out, as in a Location. Like Locate, the
// first call reads the content of the whole document.
func (e *Element) Quote(ctx context.Context, most int) (Quote, error) {
	if len(e.Content) == 0 {
		return Quote{}, nil
	}
	p, err := e.tree.located(ctx)
	if err != nil {
		return Quote{}, err
	}
	var q Quote
	var text []rune
	before := e.contentStart - 1
	for _, c := range e.Content {
		q.Unread = q.Unread || p.unread[c.index+1] > p.unread[c.index]
		if len(text) > 0 && text[len(text)-1] != ' ' && c.index > before+1 { // an element stands between them
			text = append(text, ' ')
		}
		before = c.index
		if left := most + 2 - len(text); left > 0 { // else enough to know that it goes on
			text = p.appendVisible(text, c.index, c.index+1, left)
		}
	}
	q.Text, q.Cut = cutQuote(text, most)
	return q, nil
}

// QuoteContent returns the text from one content item to another, both included, as Quote
// does.
func (t *Tree) QuoteContent(ctx context.Context, first, last *Content, most int) (Quote, error) {
	p, err := t.located(ctx)
	if err != nil || first.index < 0 || last.index < first.index {
		return Quote{}, err
	}
	text, cut := p.quote(first.index, last.index+1, most)
	return Quote{Text: text, Cut: cut, Unread: p.unread[last.index+1] > p.unread[first.index]}, nil
}

// Lookup returns the entry for a type name, or nil when RoleMap has none. A RoleMap that is
// Truncated may have one all the same.
func (rm *RoleMap) Lookup(name string) *RoleMapEntry { return rm.bySource[name] }

// CatalogLangEntry is the Lang entry of the document catalog as it is written. A rule must
// not use it: its text could reach a report. The error is that of a stop.
func (d *Document) CatalogLangEntry(ctx context.Context) (Entry, error) {
	r := treeReader{source: &source{ctx: ctx, doc: d.PDF}, strings: map[stringKey]Entry{}}
	why := r.catalogNamed()
	var catalog value
	if why == "" {
		catalog, why = r.resolve(pdf.SyntaxValue{Kind: "reference", Ref: d.PDF.CatalogRef}, "dictionary")
	}
	entry := Entry{Why: why}
	if why == "" {
		entry = r.stringEntry(r.newDict(catalog), "Lang", true)
	}
	return entry, r.stopped()
}

// AsFont is the font, also behind a target such as InAnyMode or OnPage.
func (f *Font) AsFont() *Font { return f }

// Name is the BaseFont as it is written, empty when there is none or it is not known.
func (f *Font) Name() string { return f.name }

// Object is written like "12 0 R", and empty for a font inside another object.
func (f *Font) Object() string {
	return ObjectName(f.ref)
}

// FontEntry is an entry of a font dictionary as it is written, for reading by a person.
type FontEntry struct {
	RawEntry
	// Object is that of a stream or dictionary, written like "12 0 R".
	Object string
	// Base is the BaseEncoding of an Encoding that is a dictionary, and Differences says
	// whether it has such an array.
	Base        RawEntry
	Differences State
	// CMapName is that of an Encoding that is a stream.
	CMapName RawEntry
}

// FontEntries returns the Encoding and ToUnicode of a font. The error is that of a stop.
func (d *Document) FontEntries(ctx context.Context, f *Font) (encoding, toUnicode FontEntry, err error) {
	r := fontReader{source: &source{ctx: ctx, doc: d.PDF}}
	if f.dictionary.Kind == "" {
		unread := FontEntry{RawEntry: RawEntry{Why: WhyUnreadable}}
		return unread, unread, ctx.Err()
	}
	read := func(key string) (FontEntry, dict) {
		raw, v := r.rawEntry(r.newDict(value{SyntaxValue: f.dictionary}), key)
		e := FontEntry{RawEntry: raw}
		if v.Kind == "stream" || v.Kind == "dictionary" {
			e.Object = ObjectName(v.ref)
		}
		return e, r.newDict(v)
	}
	toUnicode, _ = read("ToUnicode")
	encoding, entries := read("Encoding")
	switch encoding.Kind {
	case "dictionary":
		encoding.Base, _ = r.rawEntry(entries, "BaseEncoding")
		differences, _ := r.rawEntry(entries, "Differences")
		switch {
		case differences.Why != "":
		case differences.Kind == "array":
			encoding.Differences = Present
		default:
			encoding.Differences = Absent
		}
	case "stream":
		encoding.CMapName, _ = r.rawEntry(entries, "CMapName")
	}
	return encoding, toUnicode, r.stopped()
}

// UnicodeUse says whether the characters that a ToUnicode CMap has for a code are of use.
type UnicodeUse int

const (
	UsefulUnicode      UnicodeUse = iota // or there are none, see TextCode.Mapped
	PrivateUnicode                       // a private use character, which only its maker can read
	ReplacementUnicode                   // U+FFFD, which stands for a character that is not known
	NoCharacter                          // U+0000, U+FEFF or a code point that is never a character
)

// maxUseRunes bounds the look at one mapping. One of a ligature has a few characters.
const maxUseRunes = 16

func unicodeUse(text string) UnicodeUse {
	n := 0
	for _, r := range text {
		if n++; n > maxUseRunes {
			break
		}
		switch {
		case r == unicode.ReplacementChar:
			return ReplacementUnicode
		case r == 0 || r == 0xfeff || r&0xfffe == 0xfffe || r >= 0xfdd0 && r <= 0xfdef:
			return NoCharacter
		case unicode.Is(unicode.Co, r):
			return PrivateUnicode
		}
	}
	return UsefulUnicode
}

// SequencesOf are the marked-content sequences that a content item stands for: those with
// its MCID in the content of its page or in its stream or, when there are none, those in a
// form on the page that ParentTree leads from to the element.
func (g *ContentGeometry) SequencesOf(c *Content) []*MarkedSequence {
	if c.Kind != MarkedContent || c.Page == 0 {
		return nil
	}
	if seqs := g.SequencesFor(c.Page, c.Stream, c.MCID); len(seqs) > 0 {
		return seqs
	}
	return g.OwnedFormSequencesFor(c.Page, c.element, c.MCID)
}

// Reasons why ContentBox has no area.
const (
	WhyNoPage         = "page-unknown"        // the file names no page of the document for the content
	WhyNotOnPage      = "content-not-on-page" // the page was read to its end and does not have it
	WhyNothingPainted = "nothing-painted"     // the content is there, but has no area
	WhyNotContent     = "object-not-content"  // the reference leads to something that is not on a page
)

// ContentBox is the area of one content item on its page, or a reason why that is not
// known. The error is that of a stop.
func (g *ContentGeometry) ContentBox(ctx context.Context, c *Content) (*Rect, string, error) {
	pg := g.Page(c.Page)
	switch {
	case pg == nil:
		return nil, WhyNoPage, ctx.Err()
	case c.Kind == OtherObject || c.Kind != MarkedContent && c.Object == nil:
		return nil, WhyNotContent, ctx.Err()
	}
	box, why, found, err := g.contentBox(ctx, c, pg)
	switch {
	case err != nil:
		return nil, "", err
	case why == "" && !found:
		why = WhyNotOnPage
	case why == "" && box == nil:
		why = WhyNothingPainted
	}
	return box, why, nil
}

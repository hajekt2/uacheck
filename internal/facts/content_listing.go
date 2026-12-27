package facts

import (
	"cmp"

	"ua1.dev/uacheck/internal/pdf"
)

const (
	// WhyUnlistedGraphics is the reason when no element lists an image, a path or a shading. It may
	// show nothing of its own: some programs write such images behind text, in the shape of its
	// letters.
	WhyUnlistedGraphics = "graphics-not-in-structure-tree"
	// WhyRepeatedMCID is the reason when an element lists an identifier that several texts of one
	// stream have. It may mean one of them only.
	WhyRepeatedMCID = "mcid-repeated"
	// WhyStreamUnclear is the reason when an element lists content in a stream of a page, but not
	// so that it is certain which page or which part of its content that is.
	WhyStreamUnclear = "content-stream-unclear"
)

// contentListing says which marked content the elements list. An element refers to its content
// with K (ISO 32000-1, 14.7.4). The parent tree is only a way to find the element from the content
// (14.7.4.4), so an entry there does not put anything into the structure tree.
type contentListing struct {
	// numbers has the identifiers for each page, and for each stream that Stm names there. The
	// page is 0 when it is not known, and the stream zero for the content of the page.
	numbers map[listedNumber]bool
	streams *structureLinks
}

type listedNumber struct {
	page   int
	stream pdf.Ref
	mcid   int
}

func (t *Tree) contentListing() *contentListing {
	l := &contentListing{numbers: map[listedNumber]bool{}, streams: t.streamLinks()}
	for _, c := range t.contents {
		if c.Kind == MarkedContent {
			n := listedNumber{page: c.Page, mcid: c.MCID}
			if c.Stream != nil {
				n.stream = *c.Stream
			}
			l.numbers[n] = true
		}
	}
	return l
}

// lists says whether an element lists the content in the open sequences and forms of a page.
// Contents are the streams of the page.
func (l *contentListing) lists(page int, contents []pdf.Ref, stack []mcFrame, kind ContentLeafKind) (State, string) {
	why := l.streams.lost
	for i := range stack {
		f := &stack[i]
		listed, doubt := l.frame(page, contents, f)
		if listed && kind == ContentLeafText && f.repeats() {
			listed, doubt = false, WhyRepeatedMCID
		}
		if listed {
			return Present, ""
		}
		why = cmp.Or(why, doubt)
	}
	if why != "" {
		return Unknown, why
	}
	return Absent, ""
}

func (l *contentListing) frame(page int, contents []pdf.Ref, f *mcFrame) (listed bool, doubt string) {
	switch {
	case f.assoc == Unknown:
		return false, cmp.Or(f.assocWhy, WhyUnreadable)
	case f.stream != (pdf.Ref{}): // a form, or an object as a whole
		return l.streams.objects[f.stream] || f.numbered && l.streams.marks[f.stream][f.number], ""
	case !f.numbered:
		return false, ""
	case l.numbers[listedNumber{page: page, mcid: f.number}]:
		return true, ""
	}
	// Stm may name the content of the page too, although it need not (ISO 32000-1, Table 324).
	for _, stream := range contents {
		if len(contents) == 1 && l.numbers[listedNumber{page, stream, f.number}] {
			return true, ""
		}
		if l.streams.marks[stream][f.number] {
			doubt = WhyStreamUnclear
		}
	}
	if doubt == "" && l.numbers[listedNumber{mcid: f.number}] {
		doubt = WhyNoPage
	}
	return false, doubt
}

// repeats notes that the sequence has text, and reports whether an earlier one with the same
// identifier in the same stream had some.
func (f *mcFrame) repeats() bool {
	if !f.numbered {
		return false
	}
	first, ok := f.withText[f.number]
	if !ok {
		f.withText[f.number], first = f.order, f.order
	}
	return first != f.order
}

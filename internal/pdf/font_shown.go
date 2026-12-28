package pdf

// TextReplacement says whether an ActualText takes the place of a text (ISO 32000-1, 14.9.4).
type TextReplacement int

const (
	ReplacementUnknown TextReplacement = iota
	NotReplaced
	Replaced
)

// Within adds what is known about something around it. One ActualText is enough.
func (r TextReplacement) Within(outer TextReplacement) TextReplacement {
	switch {
	case r == Replaced || outer == Replaced:
		return Replaced
	case r == NotReplaced && outer == NotReplaced:
		return NotReplaced
	}
	return ReplacementUnknown
}

// ContentMark is a part of a content stream that can have an ActualText: a marked-content
// sequence or, when it is Whole, everything in a form or in the appearance of an annotation.
type ContentMark struct {
	Page   int // 1-based
	Stream Ref // that has the part, zero for the content of the page itself
	Whole  bool
	// Appearance says that an annotation draws the stream as its appearance, and that no
	// content shows it (ISO 32000-1, 12.5.5).
	Appearance bool
	Tag        string
	// Properties is the operand of BDC, and has no kind for BMC. A name stands for an entry
	// of Properties in Resources.
	Properties, Resources SyntaxValue
}

// TextNotes makes PageFonts note the codes that text shows with each font, as
// FontResource.Shown. It has steps of its own, so that this takes nothing from the pages.
type TextNotes struct {
	Steps ContentSteps
	// Replaces looks for the ActualText of a part. It does not look around it.
	Replaces func(ContentMark) TextReplacement
	// Appearances says that the streams that PageFonts is given are appearances.
	Appearances bool

	spaces map[Ref]*decodedCMap // of the CMaps in Encoding, nil for one that was not read
}

// CharCode is a character code. Codes of the same value and different lengths are different
// codes (ISO 32000-1, 9.7.6.2).
type CharCode struct {
	Value uint32
	Width uint8 // in bytes
}

// TextVisibility says whether text is shown in a text rendering mode other than 3.
type TextVisibility int

const (
	VisibilityUnknown TextVisibility = iota
	Visible
	Invisible
)

func renderVisibility(mode GraphSlot) TextVisibility {
	m := integerSlot(mode)
	if m == nil || *m < 0 || *m > 7 {
		return VisibilityUnknown
	}
	if *m == 3 {
		return Invisible
	}
	return Visible
}

// ShownText are the codes that text shows with one font, in any text rendering mode.
type ShownText struct {
	Codes map[CharCode]FirstPages
	// Unread is for text whose codes are not known: the CMap that would separate them could
	// not be read, or the steps have ended.
	Unread FirstPages
	// Rendered has the first page where a code is shown in a text rendering mode other than
	// 3: index 0 when the mode is known not to be 3, index 1 when the mode is unknown. Codes
	// shown only in mode 3 are absent.
	Rendered       map[CharCode][2]int
	RenderedUnread [2]int
}

// FirstPages has the first page of some text for each TextReplacement, and 0 where there is none.
type FirstPages [Replaced + 1]int

// Add notes a page, which can be 0.
func (f *FirstPages) Add(r TextReplacement, page int) {
	if f[r] == 0 || page != 0 && page < f[r] {
		f[r] = page
	}
}

func addRenderPage(pages *[2]int, vis TextVisibility, page int) {
	if vis == Invisible {
		return
	}
	idx := 0
	if vis == VisibilityUnknown {
		idx = 1
	}
	if pages[idx] == 0 || page != 0 && page < pages[idx] {
		pages[idx] = page
	}
}

const (
	// codesPerStep and stepsPerNewCode are the costs of a code. The second also bounds the
	// memory: 16 Mi steps are enough for one million different codes.
	codesPerStep    = 4
	stepsPerNewCode = 16
	// stepsPerMark is for looking for one ActualText.
	stepsPerMark = 4
)

var identityCodes = &decodedCMap{spaces: []CodeSpace{{Low: []byte{0, 0}, High: []byte{255, 255}}}}

// note adds the codes of a string. The page and TextReplacement are those that the parser has set.
func (f *fontReader) note(font TextFont, data []byte) {
	if f.notes == nil || font.State != "present" || font.Resource == nil {
		return
	}
	r, composite := &f.f.Resources[*font.Resource], f.decoders[*font.Resource].subtype == "Type0"
	if r.Shown == nil {
		r.Shown = &ShownText{Codes: map[CharCode]FirstPages{}, Rendered: map[CharCode][2]int{}}
	}
	left := &f.notes.Steps.Left
	var split *decodedCMap
	if composite {
		split = f.codeSpaces(r.Dictionary.Dict["Encoding"])
	}
	if *left -= 1 + len(data)/codesPerStep; *left < 0 || composite && split == nil {
		*left = max(*left, 0)
		r.Shown.Unread.Add(f.replaced, f.page)
		addRenderPage(&r.Shown.RenderedUnread, f.render, f.page)
		return
	}
	for len(data) > 0 {
		code := cmapCode{value: uint32(data[0]), width: 1}
		if composite {
			*left -= len(split.spaces) / 16 // each is compared
			var known bool
			if code, known = split.next(data); !known {
				r.Shown.Unread.Add(f.replaced, f.page)
				addRenderPage(&r.Shown.RenderedUnread, f.render, f.page)
				return
			}
		}
		data = data[code.width:]
		key := CharCode{code.value, uint8(code.width)}
		pages, before := r.Shown.Codes[key]
		needCode := pages[f.replaced] == 0
		needRender := f.render != Invisible
		renderIdx := 0
		if f.render == VisibilityUnknown {
			renderIdx = 1
		}
		var rpages [2]int
		if needRender {
			rpages = r.Shown.Rendered[key]
			needRender = rpages[renderIdx] == 0
		}
		if !needCode && !needRender { // the pages come in their order
			continue
		}
		if !before {
			*left -= stepsPerNewCode
		}
		if *left < 0 {
			*left = 0
			r.Shown.Unread.Add(f.replaced, f.page)
			addRenderPage(&r.Shown.RenderedUnread, f.render, f.page)
			return
		}
		if needCode {
			pages[f.replaced] = f.page
			r.Shown.Codes[key] = pages
		}
		if needRender {
			rpages[renderIdx] = f.page
			r.Shown.Rendered[key] = rpages
		}
	}
}

// codeSpaces reads which bytes form a code of a composite font. It returns nil when that is
// not known. A predefined CMap other than Identity is not in the file.
func (f *fontReader) codeSpaces(v SyntaxValue) *decodedCMap {
	var ref Ref
	for hops := 0; v.Kind == "reference" && v.Ref != nil; hops++ {
		if hops == 32 {
			return nil
		}
		ref = *v.Ref
		if known, seen := f.notes.spaces[ref]; seen {
			return known
		}
		object, err := f.g.w.doc.SyntaxObject(f.g.w.ctx, ref)
		if err != nil {
			return nil
		}
		v = object
	}
	if v.Kind == "name" && (v.Name == "Identity-H" || v.Name == "Identity-V") {
		return identityCodes
	}
	if v.Kind != "stream" {
		return nil
	}
	if f.notes.spaces == nil {
		f.notes.spaces = map[Ref]*decodedCMap{}
	}
	f.notes.spaces[ref] = nil
	if base := v.Dict["UseCMap"].Kind; base != "" && base != "null" {
		return nil // it can have more of them
	}
	p, err := f.g.w.doc.readCMap(f.g.w.ctx, ref, v, false, &f.notes.Steps)
	if err != nil {
		return nil
	}
	f.notes.spaces[ref] = &decodedCMap{spaces: p.m.spaces}
	return f.notes.spaces[ref]
}

// startPage sets what the text of a page or, when there is one, of a stream on it is in.
func (f *fontReader) startPage(page int, stream *Ref) {
	f.page, f.outer = page, NotReplaced
	if stream != nil {
		f.outer = f.replaces(ContentMark{Page: f.page, Stream: *stream, Whole: true, Appearance: f.notes != nil && f.notes.Appearances})
	}
}

func (f *fontReader) whole(stream Ref) TextReplacement {
	return f.replaces(ContentMark{Page: f.page, Stream: stream, Whole: true})
}

func (f *fontReader) replaces(m ContentMark) TextReplacement {
	if f.notes == nil || f.notes.Replaces == nil {
		return NotReplaced
	}
	if f.notes.Steps.Left < stepsPerMark {
		return ReplacementUnknown
	}
	f.notes.Steps.Left -= stepsPerMark
	return f.notes.Replaces(m)
}

// mark follows the marked-content sequences. PageFonts does not end the content at a
// mistake in them, but nothing in the same read is certain to be replaced then.
func (p *contentParser) mark(op string, args []ContentValue) {
	f := p.c.fonts
	if f.notes == nil {
		return
	}
	if op == "EMC" {
		if len(p.marks) == 0 {
			f.misnested = true
			return
		}
		p.marks = p.marks[:len(p.marks)-1]
		return
	}
	s := p.l.store
	m := ContentMark{Page: f.page, Tag: s.Name(args[0]), Resources: p.resources.value}
	if form := p.c.f.Contexts[p.index].Form; form != nil {
		m.Stream = *form
	}
	if op == "BDC" {
		m.Properties = s.SyntaxValue(args[1])
	}
	p.marks = append(p.marks, f.replaces(m).Within(p.replacement()))
}

func (p *contentParser) replacement() TextReplacement {
	if n := len(p.marks); n > 0 {
		return p.marks[n-1]
	}
	return p.outer
}

// inside reads a form or glyph that the content shows. A glyph is read for the first text
// that shows it only, and an ActualText of that text says nothing about the next one.
func (p *contentParser) inside(stream Ref, glyph bool, read func()) {
	f, outer := p.c.fonts, p.c.fonts.outer
	defer func() { f.outer = outer }()
	if f.outer = p.replacement(); !glyph {
		f.outer = f.whole(stream).Within(f.outer)
	} else if f.outer == Replaced {
		f.outer = ReplacementUnknown
	}
	read()
}

func (f *fontReader) finishNotes() {
	for i := range f.f.Resources {
		shown := f.f.Resources[i].Shown
		if shown == nil || !f.misnested {
			continue
		}
		doubt := func(pages FirstPages) FirstPages {
			if pages[Replaced] != 0 {
				pages.Add(ReplacementUnknown, pages[Replaced])
				pages[Replaced] = 0
			}
			return pages
		}
		shown.Unread = doubt(shown.Unread)
		for code, pages := range shown.Codes {
			shown.Codes[code] = doubt(pages)
		}
	}
}

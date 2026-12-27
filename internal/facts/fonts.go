package facts

import (
	"cmp"
	"context"
	"errors"
	"iter"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"ua1.dev/uacheck/internal/fontprog"
	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/rule"
)

var _ rule.Target = (*Font)(nil)

// maxFontSteps bounds the work of finding the fonts of one document, in steps of the
// content reader.
const maxFontSteps = 64 << 20

// maxPlaces bounds how often a drawing or font that is read once is noted for one more
// page. It is enough for 100 of them on each of 10,000 pages.
const maxPlaces = 1 << 20

// Fonts are the fonts that the document shows text with.
//
// They are looked for in the content of the pages, in the appearances of annotations
// and in what these paint: form XObjects, glyphs of Type 3 fonts, tiling patterns and soft
// masks.
type Fonts struct {
	List []*Font // in the order in which they are first used
	// Gaps are the places where there may be more.
	Gaps []FontGap
}

// FontGap says that some text of a page is not known, or which font it has.
type FontGap struct {
	Page int
	Why  string // one of the reasons for a gap below
	// Cause is the reason that the reader gives, if any.
	Cause string
	// Later is the number of later pages for which the same is true.
	Later int
}

// Reasons for a FontGap.
const (
	WhyContentInvalid = "page-content-invalid"  // a syntax error, and what follows was not read
	WhyContentLimit   = "page-content-limit"    // there is more content than uacheck reads
	WhyPartUnreadable = "page-parts-unreadable" // something with content of its own is missing or damaged
	WhyFontUnresolved = "text-font-unresolved"  // the font of some text is not known or not there
	// WhyInvisibleFontUnresolved is the same for text in mode 3, which does not matter to a
	// rule about fonts that show something.
	WhyInvisibleFontUnresolved = "invisible-text-font-unresolved"
)

// Reasons why Program is Absent.
const (
	WhyNoDescendant = "descendant-font-missing"
	WhyNoDescriptor = "font-descriptor-missing"
	WhyNoProgram    = "font-program-missing"
	WhyOtherProgram = "font-program-wrong-entry" // the type of the font does not allow the only one that is there
)

// WhyNoProgramType is a reason why Program is Unknown: the one in FontFile3 has no
// Subtype, which would tell its format.
const WhyNoProgramType = "font-program-type-missing"

// WhyInvalidProgram is the reason why an embedded font program stream fails
// validation under fonts-embedded. WhyProgramUnreadable and
// WhyProgramUnsupported are declared in font_programs.go.
const WhyInvalidProgram = "font-program-invalid"

// maxFontProgramBytes bounds the total decoded font-program bytes inspected per
// document across distinct font streams, charging decode-limit refusals at the
// per-stream limit so repeated decompression bombs cannot bypass the cap while
// tiny non-limit decode errors stay proportional to the stream size.
const (
	maxFontProgramBytes          = 256 << 20
	fontProgramLimitDecodeCharge = 64 << 20
	fontProgramMinDecodeCharge   = 4096
	fontProgramUnknownCharge     = 1 << 20
	maxFontProgramDecodeFailures = 64
)

// Font is one font that text selects. It implements rule.Target.
type Font struct {
	// Subtype is that of the font dictionary, empty when it is not known.
	Subtype string
	// Program says whether the file has the font program (ISO 32000-1, 9.9), not whether
	// that is valid. Why has the reason when it is not Present. It is Present for a Type
	// 3 font, whose glyphs are drawn by content in the file.
	Program State
	Why     string
	// ProgramValid says whether the embedded font program stream (for a font with
	// Program == Present and Rendered != Absent) decodes and parses as a font
	// program of its declared format. Present means valid (or an unsupported valid
	// format feature), Absent means malformed bytes (WhyInvalidProgram), and
	// Unknown means the stream could not be decoded or hit a parser limit.
	ProgramValid    State
	ProgramValidWhy string
	// Rendered says whether it shows a glyph in another text rendering mode than 3, which
	// makes text invisible. Unknown means that the mode is not known, or that nothing
	// tells whether the content that uses the font is painted.
	Rendered State
	// Pages are those where it is Rendered, or may be when that is Unknown.
	Pages []int
	// Used says whether text refers to one of its glyphs, in any text rendering mode. It is
	// Unknown, like Rendered, when nothing tells whether the content with the text is
	// painted. UsedOn are the pages where it is Used, or may be when that is Unknown.
	Used   State
	UsedOn []int
	// Symbolic is what the flags of a simple font say (ISO 32000-1, 9.8.2). It is Absent
	// for a non-symbolic font. SymbolicWhy has the reason when it is Unknown.
	Symbolic    State
	SymbolicWhy string
	Encoding    Encoding // only of a TrueType font

	cmap    *CMap // only of a composite font, see CMaps
	unicode *CMap // and ToUnicode
	cid     *CIDFont
	name    string // BaseFont
	ref     *pdf.Ref
	read    bool // Encoding, or the CMaps and cid, are known as far as they can be
	n       int  // position among those with the same type and name
	twin    bool // there is more than one of them

	programRef    *pdf.Ref
	programFormat string

	dictionary pdf.SyntaxValue // empty when it cannot be read, for TextMaps
	shown      shownText
}

// Fonts reads the content of the whole document on first use. The error is that of a
// stop.
func (d *Document) Fonts(ctx context.Context) (*Fonts, error) {
	if d.fonts != nil {
		return d.fonts, ctx.Err()
	}
	annotations, err := d.Annotations(ctx)
	if err != nil {
		return nil, err
	}
	fonts, err := d.readFonts(ctx, annotations, maxFontSteps, maxNameSteps, maxCMapSteps, maxUnicodeSteps)
	if err != nil {
		return nil, err
	}
	d.fonts = fonts
	return fonts, nil
}

func (d *Document) readFonts(ctx context.Context, annotations []*Annot, steps, names, encodings, unicode int) (*Fonts, error) {
	return d.readFontsWithText(ctx, annotations, steps, names, encodings, unicode, maxNoteSteps, maxElsewhereSteps)
}

func (d *Document) readFontsWithText(ctx context.Context, annotations []*Annot, steps, names, encodings, unicode, notes, elsewhere int) (*Fonts, error) {
	tree, err := d.Tree(ctx)
	if err != nil {
		return nil, err
	}
	r := fontReader{source: &source{ctx: ctx, doc: d.PDF}, steps: pdf.ContentSteps{Left: steps}, names: names, encodings: newCMapReader(encodings), unicode: newCMapReader(unicode), fonts: &Fonts{},
		pages: map[pdf.Ref]int{}, byKey: map[fontKey]*Font{}, gaps: map[FontGap]int{}, paints: map[paintsKey]*paints{}}
	r.replaced = newReplacedText(r.source, tree)
	r.notes = pdf.TextNotes{Steps: pdf.ContentSteps{Left: notes}, Replaces: r.replaced.replaces}
	for i, page := range slices.Backward(d.PDF.Pages) {
		r.pages[page.ObjectRef] = i + 1
	}
	if err := r.read(annotations); err != nil {
		return nil, err
	}
	if err := r.readElsewhere(elsewhere); err != nil {
		return nil, err
	}
	if err := r.validateFontPrograms(); err != nil {
		return nil, err
	}
	if err := r.stopped(); err != nil {
		return nil, err
	}
	r.fonts.number()
	return r.fonts, nil
}

// fontReader holds what is needed only while the fonts are looked for.
type fontReader struct {
	*source
	steps pdf.ContentSteps
	names int // left of maxNameSteps
	// encodings and unicode read the CMaps in Encoding and ToUnicode.
	encodings, unicode cmapReader
	notes              pdf.TextNotes
	replaced           *replacedText
	shared             []sharedDrawing // see elsewhere.go

	fonts *Fonts
	pages map[pdf.Ref]int
	byKey map[fontKey]*Font
	gaps  map[FontGap]int // where the one for a page and reason is in fonts
	// perhaps are drawings that resources name but that may not be painted. That one is
	// certainly painted somewhere does not count here, and the other way round.
	perhaps drawings
	paints  map[paintsKey]*paints
	entries int // of the resources in paints
	places  int // see maxPlaces
}

// fontKey tells fonts apart. A dictionary without an object number may be written on
// every page again, so its content takes the place of the number.
type fontKey struct {
	ref    pdf.Ref
	digest string
}

// drawings are streams with content, and the pages that each of them is on. Its fonts can
// be others on each page, because one without resources uses those of the page.
type drawings struct {
	list []pdf.Ref // each once
	on   map[pdf.Ref][]int
	seen map[drawnOn]bool // stays when the list is read
}

type drawnOn struct {
	page   int
	stream pdf.Ref
}

// add ignores what it has had before.
func (d *drawings) add(page int, stream pdf.Ref) {
	if d.seen == nil {
		d.seen = map[drawnOn]bool{}
	}
	if d.on == nil {
		d.on = map[pdf.Ref][]int{}
	}
	if d.seen[drawnOn{page, stream}] {
		return
	}
	d.seen[drawnOn{page, stream}] = true
	if d.on[stream] == nil {
		d.list = append(d.list, stream)
	}
	d.on[stream] = append(d.on[stream], page)
}

// read begins with what is certainly painted.
func (r *fontReader) read(annotations []*Annot) error {
	if err := r.readStreams(nil, nil, Present); err != nil {
		return err
	}
	var appearances drawings
	for _, a := range annotations {
		replaced := r.replaced.annotation(a)
		for _, page := range append([]int{a.Page}, a.Again...) {
			if a.AppearanceWhy != "" {
				r.gap(page, WhyPartUnreadable, a.AppearanceWhy)
			}
			for _, stream := range a.Appearance {
				if !r.place(page) {
					break
				}
				appearances.add(page, stream)
				r.replaced.drawn(page, stream, replaced)
			}
		}
	}
	r.notes.Appearances = true
	if err := r.readDrawings(appearances, Present); err != nil {
		return err
	}
	r.notes.Appearances = false
	for len(r.perhaps.list) > 0 {
		next := r.perhaps
		r.perhaps = drawings{seen: next.seen}
		if err := r.readDrawings(next, Unknown); err != nil {
			return err
		}
	}
	return nil
}

// readDrawings reads each of them once and, when its fonts depend on the page, also for
// every other page that it is on.
func (r *fontReader) readDrawings(d drawings, painted State) error {
	first, others := map[pdf.Ref][]pdf.Ref{}, map[pdf.Ref][]pdf.Ref{}
	add := func(streams map[pdf.Ref][]pdf.Ref, page int, stream pdf.Ref) {
		ref := r.doc.Pages[page-1].ObjectRef
		streams[ref] = append(streams[ref], stream)
	}
	for _, stream := range d.list {
		add(first, d.on[stream][0], stream)
	}
	if err := r.readStreams(first, d.on, painted); err != nil {
		return err
	}
	for _, stream := range d.list {
		for _, page := range d.on[stream][1:] { // none when the first read was enough
			add(others, page, stream)
		}
	}
	return r.readStreams(others, nil, painted)
}

// place says whether one more thing can be noted for the page.
func (r *fontReader) place(page int) bool {
	if r.places++; r.places > maxPlaces {
		r.gap(page, WhyContentLimit, "")
		return false
	}
	return true
}

func (r *fontReader) gap(page int, why, cause string) *FontGap {
	one := FontGap{Page: page, Why: why}
	i, known := r.gaps[one]
	if !known { // the first cause is enough
		i = len(r.fonts.Gaps)
		r.gaps[one] = i
		r.fonts.Gaps = append(r.fonts.Gaps, FontGap{Page: page, Why: why, Cause: strings.ReplaceAll(cause, "_", "-")})
	}
	return &r.fonts.Gaps[i]
}

// readStreams reads the streams of each page or, when they are nil, the content of all
// pages. Painted is Unknown when nothing tells whether that is painted. On has all pages
// that a stream is on. Those that need no read of their own are removed from it.
func (r *fontReader) readStreams(streams map[pdf.Ref][]pdf.Ref, on map[pdf.Ref][]int, painted State) error {
	pages := r.doc.Pages
	if streams != nil {
		pages = slices.DeleteFunc(slices.Clone(pages), func(p pdf.Page) bool { return streams[p.ObjectRef] == nil })
	}
	read := func(pages []pdf.Page) (*pdf.ContentFacts, error) {
		return r.doc.PageFonts(r.ctx, pages, streams, &r.steps, &r.notes)
	}
	readAll := func(pages []pdf.Page) (*pdf.ContentFacts, error) {
		content, err := read(pages)
		if err == nil && len(pages) > 1 && stoppedEarly(content) {
			r.partly(content, painted)
		}
		return content, err
	}
	left, err := inBatches(pages, &r.steps, readAll, func(pages []pdf.Page, content *pdf.ContentFacts, early bool) {
		r.content(pages, content, early, on, painted)
	})
	if len(left) > 0 {
		later := r.gap(r.pages[left[0].ObjectRef], WhyContentLimit, "")
		later.Later = max(later.Later, len(left)-1)
	}
	return err
}

// partly notes the fonts that several pages show before a limit, in case that none of the
// steps are left to read these pages in smaller batches. That they are read again adds
// nothing to these fonts. What is not known is left to the last read, or to the gap for
// the pages without one.
func (r *fontReader) partly(content *pdf.ContentFacts, painted State) {
	for contexts := range roots(content.Contexts) {
		f := r.find(contexts, content.Fonts.Resources, nil, painted)
		f.uses = slices.DeleteFunc(f.uses, func(u use) bool { return u.font == nil || u.font.Program == Unknown })
		r.note(r.pages[contexts[0].Page], &found{uses: f.uses})
	}
	r.noteText(content, painted)
}

// roots goes through the pages or drawings, each with the forms and glyphs in it.
func roots(contexts []pdf.ContentContext) iter.Seq[[]pdf.ContentContext] {
	return func(yield func([]pdf.ContentContext) bool) {
		for len(contexts) > 0 {
			n := 1
			for n < len(contexts) && contexts[n].InvokedAt != nil {
				n++
			}
			if !yield(contexts[:n]) {
				return
			}
			contexts = contexts[n:]
		}
	}
}

// readAnyway has what the content reader reports about content that it read to the end.
var readAnyway = []string{"trailing_operands", "text_unclosed", "compatibility_unclosed"}

// found is what a page or drawing, with the forms inside it, uses.
type found struct {
	uses []use
	seen map[use]bool
	gaps gapList
	// paints has what else its resources can paint.
	paints []*paints
	// ofPage says that its fonts are, or may be, those of the page that it is on.
	ofPage bool
}

// gapList has the first gap for each reason, without a page.
type gapList []FontGap

func (l *gapList) add(why, cause string) {
	if !slices.ContainsFunc(*l, func(g FontGap) bool { return g.Why == why }) {
		*l = append(*l, FontGap{Why: why, Cause: cause})
	}
}

// use is a font as some text has it. The font is nil when it is not known.
type use struct {
	font           *Font
	rendered, used State
}

func (r *fontReader) content(pages []pdf.Page, content *pdf.ContentFacts, early bool, on map[pdf.Ref][]int, painted State) {
	causes := map[string]string{}
	for _, d := range content.Diagnostics {
		if causes[d.Path] == "" && !slices.Contains(readAnyway, d.Code) {
			causes[d.Path] = d.Code
		}
	}
	read := map[int]bool{}
	for contexts := range roots(content.Contexts) {
		root := &contexts[0]
		page := r.pages[root.Page]
		read[page] = true
		f := r.find(contexts, content.Fonts.Resources, causes, painted)
		r.note(page, f)
		if root.Form != nil && len(on[*root.Form]) > 1 && !f.ofPage && !early {
			if r.replaced.parts != nil {
				r.noteShared(contexts, f.uses, on[*root.Form])
			}
			for _, other := range on[*root.Form][1:] {
				if r.places += len(f.uses) + len(f.paints); r.place(other) {
					r.note(other, f)
				}
			}
			on[*root.Form] = on[*root.Form][:1]
		}
	}
	r.noteText(content, painted)
	for _, p := range pages {
		if page := r.pages[p.ObjectRef]; early {
			r.gap(page, WhyContentLimit, "")
		} else if !read[page] {
			r.gap(page, WhyPartUnreadable, "")
		}
	}
}

func (r *fontReader) find(contexts []pdf.ContentContext, resources []pdf.FontResource, causes map[string]string, painted State) *found {
	f := &found{seen: map[use]bool{}}
	looked, listed := map[pdf.Ref]bool{}, map[*paints]bool{}
	for i := range contexts {
		c := &contexts[i]
		f.ofPage = f.ofPage || c.PageResources
		if cause := causes[c.Path]; !c.Complete && cause != "" {
			f.gaps.add(whyUnread(cause), cause)
		}
		if c.GlyphsUnknown {
			for _, b := range c.Fonts {
				f.add(use{r.font(&resources[b.Resource]), Unknown, Unknown})
			}
			if r.slotState(c.FontResources) == Unknown {
				f.gaps.add(WhyPartUnreadable, "")
			}
		}
		if form := c.Form; !c.Glyph && (form == nil || !looked[*form]) {
			if form != nil {
				looked[*form] = true
			}
			if p := r.perhapsPainted(c); !listed[p] {
				listed[p] = true
				f.paints = append(f.paints, p)
			}
		}
		for _, text := range c.Text {
			if !slices.ContainsFunc(text.Strings, func(s pdf.TextCodes) bool { return s.ByteLength > 0 }) {
				continue
			}
			shown := rendered(text.RenderingMode, painted)
			if text.Font.State == "present" && text.Font.Resource != nil {
				f.add(use{r.font(&resources[*text.Font.Resource]), shown, painted})
			} else {
				f.add(use{nil, shown, painted})
			}
		}
	}
	return f
}

func (f *found) add(u use) {
	if !f.seen[u] {
		f.seen[u] = true
		f.uses = append(f.uses, u)
	}
}

// note adds what was found to a page.
func (r *fontReader) note(page int, found *found) {
	for _, g := range found.gaps {
		r.gap(page, g.Why, g.Cause)
	}
	for _, u := range found.uses {
		f := u.font
		if f == nil {
			why := WhyFontUnresolved
			if u.rendered == Absent {
				why = WhyInvisibleFontUnresolved
			}
			r.gap(page, why, "")
			continue
		}
		f.Rendered, f.Pages = noteOn(f.Rendered, f.Pages, u.rendered, page)
		f.Used, f.UsedOn = noteOn(f.Used, f.UsedOn, u.used, page)
	}
	for _, p := range found.paints {
		for _, g := range p.gaps {
			r.gap(page, g.Why, g.Cause)
		}
		for _, stream := range p.streams {
			if !r.place(page) {
				return
			}
			r.perhaps.add(page, stream)
		}
	}
}

// noteOn adds a page to those where something is true or, while that is known of none,
// where it may be.
func noteOn(before State, pages []int, now State, page int) (State, []int) {
	if now == Present && before != Present {
		before, pages = Present, nil
	} else if now == Unknown && before == Absent {
		before = Unknown
	}
	if now == before && now != Absent {
		pages = append(pages, page)
	}
	return before, pages
}

func whyUnread(cause string) string {
	switch {
	case strings.HasSuffix(cause, "_limit"):
		return WhyContentLimit
	case strings.HasPrefix(cause, "xobject_"), strings.HasPrefix(cause, "content"), cause == "form_stream_missing", cause == "resource_parent_cycle", cause == "glyph_unavailable":
		return WhyPartUnreadable
	}
	return WhyContentInvalid
}

// rendered says whether text in this mode shows its glyphs (ISO 32000-1, 9.3.6).
func rendered(mode pdf.GraphSlot, painted State) State {
	if mode.State != "present" || mode.Value == nil || mode.Value.Integer == nil || *mode.Value.Integer < 0 || *mode.Value.Integer > 7 {
		return Unknown
	}
	if *mode.Value.Integer == 3 {
		return Absent
	}
	return painted
}

// keyOf returns the object of the font too, when it has a number.
func keyOf(resource *pdf.FontResource) (fontKey, *pdf.Ref) {
	if refs := resource.Slot.References; len(refs) > 0 {
		ref := &refs[len(refs)-1].Ref
		return fontKey{ref: *ref}, ref
	}
	return fontKey{digest: resource.Digest}, nil
}

func (r *fontReader) font(resource *pdf.FontResource) *Font {
	f := &Font{Subtype: slotName(resource.Fields["Subtype"]), Rendered: Absent, Used: Absent, name: slotName(resource.Fields["BaseFont"])}
	f.Program, f.Why, f.programRef, f.programFormat = r.program(resource, f.Subtype)
	if f.Subtype != "Type0" {
		f.Symbolic, f.SymbolicWhy = r.symbolic(resource.Descriptor)
	}
	var key fontKey
	key, f.ref = keyOf(resource)
	before := r.byKey[key]
	if before == nil {
		r.byKey[key] = f
		r.fonts.List = append(r.fonts.List, f)
		before = f
	}
	// A limit can hide it on one page only, the first or a later one.
	if before != f && before.Program == Unknown && (f.Subtype != "" || before.Subtype == "") {
		before.Subtype, before.name, before.Program, before.Why = f.Subtype, f.name, f.Program, f.Why
		before.programRef, before.programFormat = f.programRef, f.programFormat
		if before.Symbolic == Unknown && (before.SymbolicWhy == "" || before.SymbolicWhy == WhyUnreadable) {
			before.Symbolic, before.SymbolicWhy = f.Symbolic, f.SymbolicWhy
		}
	}
	if before.dictionary.Kind == "" {
		before.dictionary = resource.Dictionary
	}
	if dictionary := (value{SyntaxValue: resource.Dictionary}); !before.read && f.Subtype == "TrueType" {
		before.read, before.Encoding = true, r.encoding(dictionary)
	} else if !before.read && f.Subtype == "Type0" {
		d := r.newDict(dictionary)
		before.read, before.cmap, before.unicode = true, r.cmap(&r.encodings, d, "Encoding"), r.cmap(&r.unicode, d, "ToUnicode")
		before.cid = r.cidFont(d)
	}
	return before
}

// programs says where the program of each type of font can be: in an entry of the font
// descriptor or, for FontFile3, with a Subtype (ISO 32000-1, Table 126).
var programs = map[string][]string{
	"Type1": {"FontFile", "Type1C", "OpenType"}, "MMType1": {"FontFile", "Type1C"},
	"TrueType": {"FontFile2", "OpenType"}, "CIDFontType2": {"FontFile2", "OpenType"},
	"CIDFontType0": {"CIDFontType0C", "OpenType"},
}

func (r *fontReader) program(font *pdf.FontResource, subtype string) (State, string, *pdf.Ref, string) {
	descriptor := font.Descriptor
	switch subtype {
	case "Type3":
		return Present, "", nil, ""
	case "Type0":
		if len(font.Descendants) == 0 {
			if r.slotState(font.Fields["DescendantFonts"]) == Absent {
				return Absent, WhyNoDescendant, nil, ""
			}
			return Unknown, WhyUnreadable, nil, ""
		}
		child := font.Descendants[0]
		switch r.slotState(child.Slot) {
		case Absent:
			return Absent, WhyNoDescendant, nil, ""
		case Unknown:
			return Unknown, WhyUnreadable, nil, ""
		}
		subtype, descriptor = slotName(child.Fields["Subtype"]), child.Descriptor
	}
	allowed := programs[subtype]
	switch {
	case r.slotState(font.Slot) != Present:
		return Unknown, WhyUnreadable, nil, ""
	case allowed == nil:
		return Unknown, WhyNoType, nil, ""
	case r.slotState(descriptor.Slot) == Absent:
		return Absent, WhyNoDescriptor, nil, ""
	case r.slotState(descriptor.Slot) == Unknown:
		return Unknown, WhyUnreadable, nil, ""
	}
	state, why := Absent, WhyNoProgram
	for _, p := range descriptor.Programs {
		there, unknown := r.slotState(p.Slot), WhyUnreadable
		format := p.Kind
		if format == "FontFile3" && there == Present {
			subtype := p.Fields["Subtype"]
			if format = slotName(subtype); format == "" {
				there = Unknown
				if r.slotState(subtype) == Absent {
					unknown = WhyNoProgramType
				}
			}
		}
		switch {
		case there == Present && slices.Contains(allowed, format):
			var ref *pdf.Ref
			if refs := p.Slot.References; len(refs) > 0 {
				r := refs[len(refs)-1].Ref
				ref = &r
			}
			return Present, "", ref, format
		case there == Present && state == Absent:
			why = WhyOtherProgram
		case there == Unknown:
			state, why = Unknown, unknown
		}
	}
	return state, why, nil, ""
}

type fontProgKey struct {
	ref    pdf.Ref
	format string
}

type fontProgResult struct {
	state State
	why   string
}

func (r *fontReader) validateFontPrograms() error {
	checked := map[fontProgKey]fontProgResult{}
	var bytesUsed int64
	var decodeFailures int
	for _, f := range r.fonts.List {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		if f.Program != Present {
			continue
		}
		if f.Subtype == "Type3" {
			f.ProgramValid = Present
			continue
		}
		if f.Rendered == Absent {
			continue
		}
		if f.programRef == nil {
			f.ProgramValid, f.ProgramValidWhy = Unknown, WhyProgramUnreadable
			continue
		}
		key := fontProgKey{ref: *f.programRef, format: f.programFormat}
		res, cached := checked[key]
		if !cached {
			if bytesUsed >= maxFontProgramBytes || decodeFailures >= maxFontProgramDecodeFailures {
				res = fontProgResult{state: Unknown, why: WhyProgramUnreadable}
			} else {
				data, known, err := r.doc.ContentStreamBytes(r.ctx, *f.programRef)
				if err != nil {
					r.source.note(err)
					if stop := r.stopped(); stop != nil {
						return stop
					}
					if errors.Is(err, pdf.ErrLimit) {
						bytesUsed += fontProgramLimitDecodeCharge
					} else {
						bytesUsed += r.fontProgramRawCharge(*f.programRef)
						decodeFailures++
					}
					res = fontProgResult{state: Unknown, why: WhyProgramUnreadable}
				} else if !known {
					bytesUsed += fontProgramUnknownCharge
					res = fontProgResult{state: Unknown, why: WhyProgramUnreadable}
				} else {
					bytesUsed += max(int64(len(data)), 1024)
					res = parseFontProgramHeader(f.programFormat, data)
				}
			}
			checked[key] = res
		}
		f.ProgramValid, f.ProgramValidWhy = res.state, res.why
	}
	return nil
}

func (r *fontReader) fontProgramRawCharge(ref pdf.Ref) int64 {
	v, err := r.doc.SyntaxObject(r.ctx, ref)
	if err == nil && v.Kind == "stream" {
		if l, ok := v.Dict["Length"]; ok && l.Kind == "integer" && l.Integer != nil && *l.Integer > fontProgramMinDecodeCharge {
			return *l.Integer
		}
	}
	return fontProgramMinDecodeCharge
}

func parseFontProgramHeader(format string, data []byte) fontProgResult {
	var err error
	switch format {
	case "FontFile2", "OpenType":
		var sfnt *fontprog.SFNT
		sfnt, err = fontprog.ParseSFNT(data)
		if err == nil {
			err = sfnt.ValidateEmbedded()
		}
	case "Type1C", "CIDFontType0C":
		_, err = fontprog.ParseCFF(data)
	case "FontFile":
		var t1 *fontprog.Type1
		t1, err = fontprog.ParseType1(data)
		if err == nil {
			_, err = t1.GlyphNames()
		}
	default:
		return fontProgResult{state: Unknown, why: WhyProgramUnreadable}
	}
	switch {
	case err == nil:
		return fontProgResult{state: Present}
	case errors.Is(err, fontprog.ErrMalformed):
		return fontProgResult{state: Absent, why: WhyInvalidProgram}
	case errors.Is(err, fontprog.ErrUnsupported):
		return fontProgResult{state: Unknown, why: WhyProgramUnsupported}
	default:
		return fontProgResult{state: Unknown, why: WhyProgramUnreadable}
	}
}

// slotState says whether a dictionary has a usable entry. One of another type than the
// entry allows is as good as none, and so is one that leads to an undefined object.
func (r *fontReader) slotState(slot pdf.GraphSlot) State {
	switch slot.State {
	case "present":
		if slot.Value != nil && slot.Value.Duplicate { // nothing says which value counts
			return Unknown
		}
		return Present
	case "absent", "null", "wrong_type":
		return Absent
	}
	if n := len(slot.References); n > 0 {
		last := slot.References[n-1].Ref
		if r.generation(last.Object) != last.Generation && r.provesUndefined(last) {
			return Absent
		}
	}
	return Unknown
}

func slotName(slot pdf.GraphSlot) string {
	if slot.State != "present" || slot.Value == nil {
		return ""
	}
	return string(slot.Value.Name)
}

// paints are streams that some resources name and that an operator can paint without
// naming them as an XObject: tiling patterns, and the groups of soft masks. That it does
// is not traced.
type paints struct {
	streams []pdf.Ref
	gaps    gapList
}

// paintsKey is a resource dictionary, or the page or form that has resources.
type paintsKey struct {
	ref   pdf.Ref
	owner bool
}

func (r *fontReader) perhapsPainted(c *pdf.ContentContext) *paints {
	owner, form := c.Page, pdf.Ref{}
	if c.Form != nil && !c.PageResources {
		owner, form = *c.Form, *c.Form
	}
	if p := r.paints[paintsKey{owner, true}]; p != nil {
		return p
	}
	resources, reason := r.resourcesOf(c.Page, form)
	var p *paints
	if resources.ref != nil {
		p = r.paints[paintsKey{*resources.ref, false}]
	}
	if p == nil {
		p = r.readPaints(resources, reason)
	}
	r.paints[paintsKey{owner, true}] = p
	if resources.ref != nil {
		r.paints[paintsKey{*resources.ref, false}] = p
	}
	return p
}

func (r *fontReader) readPaints(resources value, reason string) *paints {
	p := &paints{}
	note := func(reason string) {
		if reason != "" {
			p.gaps.add(WhyPartUnreadable, reason)
		}
	}
	note(reason)
	// each calls visit for the entries of one kind of resource.
	each := func(kind string, visit func(d dict, name string)) {
		v, reason := r.get(r.newDict(resources), kind, "dictionary")
		note(reason)
		if r.entries += len(v.Dict); r.entries > maxNodes {
			p.gaps.add(WhyContentLimit, "")
			return
		}
		d := r.newDict(v)
		for _, name := range slices.Sorted(maps.Keys(v.Dict)) {
			visit(d, name)
		}
	}
	add := func(d dict, name string, others ...string) {
		v, reason := r.get(d, name, append(others, "stream")...)
		note(reason)
		if v.Kind == "stream" {
			p.streams = append(p.streams, *v.ref)
		}
	}
	each("Pattern", func(d dict, name string) { add(d, name, "dictionary") }) // a shading pattern
	each("ExtGState", func(d dict, name string) {
		state, reason := r.get(d, name, "dictionary")
		note(reason)
		mask, reason := r.get(r.newDict(state), "SMask", "dictionary", "name")
		note(reason)
		if mask.Kind == "dictionary" {
			add(r.newDict(mask), "G")
		}
	})
	return p
}

// subsetTag is what a producer puts before the name of a font of which it embeds a part
// only. Each export can have another one.
var subsetTag = regexp.MustCompile(`^[A-Z]{6}\+`)

func (l *Fonts) number() {
	last := map[[2]string]*Font{}
	for _, f := range l.List {
		slices.Sort(f.Pages)
		f.Pages = slices.Compact(f.Pages)
		slices.Sort(f.UsedOn)
		f.UsedOn = slices.Compact(f.UsedOn)
		key := [2]string{f.Subtype, subsetTag.ReplaceAllString(f.name, "")}
		f.n = 1
		if before := last[key]; before != nil {
			f.n, f.twin, before.twin = before.n+1, true, true
		}
		last[key] = f
	}
}

// InAnyMode is the font as a target of a rule that invisible text matters to as well. The
// page is the first that shows the font or, when that is not certain of any, the first that
// uses it. The identity is that of the font.
func (f *Font) InAnyMode() rule.Target { return usedFont{f} }

type usedFont struct{ *Font }

func (f usedFont) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	l, id, err := f.Font.Locate(ctx)
	if f.Rendered != Present && len(f.UsedOn) > 0 {
		l.Page = f.UsedOn[0]
	}
	return l, id, err
}

// Locate gives the first page that shows the font, or may show it. The identity is its type
// and its name without the tag of a subset.
func (f *Font) Locate(context.Context) (rule.Location, rule.Identity, error) {
	l := rule.Location{On: rule.OnFont}
	if len(f.Pages) > 0 {
		l.Page = f.Pages[0]
	}
	if f.name != "" && len(f.name) <= 4*rule.MaxFont { // no character has more than four bytes
		if name := rule.EscapeName(f.name); utf8.RuneCountInString(name) <= rule.MaxFont {
			l.Font = name
		}
	}
	if f.ref != nil && f.ref.Generation <= maxGeneration {
		l.Object = objectName(*f.ref)
	}
	id := rule.Identity{Type: cmp.Or(f.Subtype, "font"), Content: subsetTag.ReplaceAllString(f.name, ""), N: f.n, MayMove: f.twin || f.name == ""}
	return l, id, nil
}

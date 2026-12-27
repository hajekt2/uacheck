package facts

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"ua1.dev/uacheck/internal/fontprog"
	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/rule"
)

// maxNoteSteps bounds the work of noting which codes text shows, and maxTextMapSteps that
// of reading what they mean. They are no part of maxFontSteps, because they must not take
// anything from the pages.
const (
	maxNoteSteps    = 16 << 20
	maxTextMapSteps = 16 << 20
)

// Reasons why something about the text of a font is not known.
const (
	WhyFontUse         = "font-use-unknown"         // it may not be painted
	WhyReplacement     = "replacement-text-unknown" // it may have an ActualText
	WhyCodesUnread     = "text-codes-unread"        // nothing separates the codes, or there are too many
	WhyMapPart         = "unicode-map-partly-read"  // something in the ToUnicode CMap was not understood
	WhyOutsideSpace    = "code-outside-codespace"   // the ToUnicode CMap has a row for the code and no codespace range
	WhyMapLimit        = "text-map-limit"           // the fonts have more than uacheck reads
	WhyBuiltIn         = "built-in-encoding-unread" // the font program has the names
	WhyUnknownEncoding = "encoding-unknown"         // the Encoding is not one of ISO 32000-1
	WhyMethod          = "unicode-method-unclear"   // the code has a name, but no method of ISO 32000-1, 9.10.2, is certain to apply
)

// TextMap says which characters the codes of a font stand for, as far as the file tells
// that (ISO 32000-1, 9.10.2). It has no characters, only whether there is one and of which
// kind.
type TextMap struct {
	// Map is how the font gives a ToUnicode CMap. MapWhy is the reason when that is not
	// known, or when a CMapStream was not read to its end.
	Map    CMapKind
	MapWhy string
	// Codespace has the first ranges that the CMap declares, when a code is outside them.
	Codespace []string
	// Codes are those that text shows, each once.
	Codes []TextCode
	// Unread is the text whose codes are not known, with UnreadWhy. Without any, its Used
	// is Absent.
	Unread    TextUse
	UnreadWhy string
	// Unlisted says that Differences has, or may have, a name that the Adobe Glyph List does
	// not have, whether text is known to use it or not.
	Unlisted bool
	// Predefined says whether the Encoding of a simple font, or its BaseEncoding, is
	// MacRomanEncoding, MacExpertEncoding or WinAnsiEncoding. PredefinedWhy is the reason when
	// that is not known.
	Predefined    State
	PredefinedWhy string
	// Collection says whether the CIDFont of a composite font uses one of the character
	// collections Adobe-GB1, Adobe-CNS1, Adobe-Japan1 and Adobe-Korea1.
	Collection    State
	CollectionWhy string
	// Invalid has the values that a CMapStream may not have. More are possible when MapWhy is
	// set.
	Invalid InvalidValues
}

// InvalidValues are the codes for which a ToUnicode CMap has U+0000, U+FEFF or U+FFFE, alone or
// among other values.
type InvalidValues struct {
	Count  int      // of the codes in the CMap
	Values []string // which of the three, such as "U+0000"
	// Replaced says that a later entry of the CMap has another value for each of the codes. When
	// that is so for only some of them, these are left out.
	Replaced bool
	// First are the first codes. Shown are those that text shows, or may show, each once.
	First []TextCode
	Shown []TextCode
}

// maxInvalidCodes is the most codes in InvalidValues.First.
const maxInvalidCodes = 10

// TextCode is one character code of a font.
type TextCode struct {
	Value uint32
	Width uint8 // in bytes; codes of different lengths are different ones
	// Mapped says whether the ToUnicode CMap has it. A CMap that is unfinished or malformed
	// proves that for no code.
	Mapped State
	// Outside says that a CMap that was read in full has a row of the length of the code, but
	// no codespace range with the code. Mapped is Unknown then, as the row proves no character
	// and the code is not missing either.
	Outside bool
	// Use says whether the characters that the CMap has for it are of use. No rule looks at
	// it.
	Use UnicodeUse
	// Named says whether the dictionary of a simple font gives it the name of a glyph that
	// the Adobe Glyph List has. All names of the Symbol font are in that list. It is Unknown,
	// with NamedWhy, when only the font program tells the name.
	Named    State
	NamedWhy string
	// Decoded says whether the encoding of a simple font leads from the code to a character
	// by the method of ISO 32000-1, 9.10.2. That needs more than a listed name. It is Unknown,
	// with DecodedWhy, for a name that comes from neither of the two kinds of encoding there.
	Decoded    State
	DecodedWhy string
	// Differs says that the name is in Differences.
	Differs bool
	TextUse
}

// TextUse says where some text is.
type TextUse struct {
	// Used is Unknown when nothing tells whether the text is painted. Page is the first one
	// where it is used, or may be.
	Used State
	Page int
	// Plain says whether some of it is where no ActualText replaces it. PlainPage is the
	// first page with that, or where that may be, and PlainWhy the reason when it is Unknown.
	Plain     State
	PlainPage int
	PlainWhy  string
}

// shownText is the text of a font, apart from that of which nothing tells whether it is
// painted.
type shownText struct {
	certain, perhaps pdf.ShownText
}

func addShown(to, more *pdf.ShownText) {
	join := func(a, b pdf.FirstPages) pdf.FirstPages {
		for r, page := range b {
			a.Add(pdf.TextReplacement(r), page)
		}
		return a
	}
	joinRender := func(a, b [2]int) [2]int {
		for i, page := range b {
			if a[i] == 0 || page != 0 && page < a[i] {
				a[i] = page
			}
		}
		return a
	}
	if to.Codes == nil {
		to.Codes = map[pdf.CharCode]pdf.FirstPages{}
	}
	if to.Rendered == nil {
		to.Rendered = map[pdf.CharCode][2]int{}
	}
	to.Unread = join(to.Unread, more.Unread)
	for code, pages := range more.Codes {
		to.Codes[code] = join(to.Codes[code], pages)
	}
	to.RenderedUnread = joinRender(to.RenderedUnread, more.RenderedUnread)
	for code, pages := range more.Rendered {
		to.Rendered[code] = joinRender(to.Rendered[code], pages)
	}
}

// noteText adds the codes to the fonts that are known already.
func (r *fontReader) noteText(content *pdf.ContentFacts, painted State) {
	note := func(resource *pdf.FontResource, shown *pdf.ShownText) {
		key, _ := keyOf(resource)
		if f := r.byKey[key]; f == nil || shown == nil {
			return
		} else if painted == Present {
			addShown(&f.shown.certain, shown)
		} else {
			addShown(&f.shown.perhaps, shown)
		}
	}
	resources := content.Fonts.Resources
	for i := range resources {
		note(&resources[i], resources[i].Shown)
	}
	painted = Unknown
	for _, c := range content.Contexts {
		if c.GlyphsUnknown { // they may show any text
			var any pdf.ShownText
			page := r.pages[c.Page]
			any.Unread.Add(pdf.ReplacementUnknown, page)
			any.RenderedUnread[1] = page
			for _, b := range c.Fonts {
				note(&resources[b.Resource], &any)
			}
		}
	}
}

func useOf(certain, perhaps pdf.FirstPages) TextUse {
	first := func(pages ...int) int {
		found := 0
		for _, page := range pages {
			if found == 0 || page != 0 && page < found {
				found = page
			}
		}
		return found
	}
	u := TextUse{Used: Present, Page: first(certain[:]...)}
	if u.Page == 0 {
		u.Used, u.Page = Unknown, first(perhaps[:]...)
	}
	if u.Page == 0 {
		return TextUse{Used: Absent, Plain: Absent}
	}
	doubt := first(perhaps[pdf.NotReplaced], perhaps[pdf.ReplacementUnknown])
	switch {
	case certain[pdf.NotReplaced] != 0:
		u.Plain, u.PlainPage = Present, certain[pdf.NotReplaced]
	case certain[pdf.ReplacementUnknown] != 0:
		u.PlainPage, u.PlainWhy = certain[pdf.ReplacementUnknown], WhyReplacement
	case doubt != 0:
		u.PlainPage, u.PlainWhy = doubt, WhyFontUse
	default:
		u.Plain = Absent
	}
	return u
}

// TextMaps reads what the text of each font means on first use. It has every font in
// Fonts.List whose dictionary could be read. The error is that of a stop.
func (d *Document) TextMaps(ctx context.Context) (map[*Font]*TextMap, error) {
	if d.textMaps == nil {
		list, err := d.readTextMaps(ctx, maxTextMapSteps)
		if err != nil {
			return nil, err
		}
		d.textMaps = list
	}
	return d.textMaps, ctx.Err()
}

func (d *Document) readTextMaps(ctx context.Context, steps int) (map[*Font]*TextMap, error) {
	fonts, err := d.Fonts(ctx)
	if err != nil {
		return nil, err
	}
	r := textMapReader{source: &source{ctx: ctx, doc: d.PDF}, steps: pdf.ContentSteps{Left: steps}}
	list := map[*Font]*TextMap{}
	sharing := map[pdf.Ref][]sharedTextMap{}
	var streams []pdf.Ref // each once
	for _, f := range fonts.List {
		if f.dictionary.Kind == "" || f.Used == Absent {
			continue
		}
		entries := r.newDict(value{SyntaxValue: f.dictionary})
		m, stream := r.toUnicode(entries)
		if stream != nil {
			if sharing[*stream] == nil {
				streams = append(streams, *stream)
			}
			sharing[*stream] = append(sharing[*stream], sharedTextMap{simple: isSimpleFont(f.Subtype), text: m})
		}
		m.Codes, m.Unread = codesOf(&f.shown)
		if m.Unread.Used != Absent {
			m.UnreadWhy = WhyCodesUnread
			if m.Unread.Used == Unknown {
				m.UnreadWhy = WhyFontUse
			}
		}
		if f.Subtype == "Type0" {
			m.Collection, m.CollectionWhy = r.collection(entries)
		} else {
			r.names(m, f, entries)
		}
		list[f] = m
	}
	for _, stream := range streams { // each is kept only while it is compared
		r.compare(stream, sharing[stream])
	}
	return list, r.stopped()
}

type textMapReader struct {
	*source
	steps pdf.ContentSteps
}

func codesOf(shown *shownText) ([]TextCode, TextUse) {
	all := map[pdf.CharCode]bool{}
	for _, codes := range []map[pdf.CharCode]pdf.FirstPages{shown.certain.Codes, shown.perhaps.Codes} {
		for code := range codes {
			all[code] = true
		}
	}
	list := make([]TextCode, 0, len(all))
	for _, code := range slices.SortedFunc(maps.Keys(all), byValue) {
		list = append(list, TextCode{Value: code.Value, Width: code.Width, Mapped: Absent, Named: Absent, Decoded: Absent, TextUse: useOf(shown.certain.Codes[code], shown.perhaps.Codes[code])})
	}
	return list, useOf(shown.certain.Unread, shown.perhaps.Unread)
}

func byValue(a, b pdf.CharCode) int {
	return cmp.Or(cmp.Compare(a.Value, b.Value), cmp.Compare(a.Width, b.Width))
}

// toUnicode returns the stream too, when there is one.
func (r *textMapReader) toUnicode(font dict) (*TextMap, *pdf.Ref) {
	v, why := r.get(font, "ToUnicode")
	switch {
	case why != "":
		return &TextMap{Map: CMapUnknown, MapWhy: why}, nil
	case v.Kind == "":
		return &TextMap{Map: CMapMissing}, nil
	case v.Kind == "name":
		return &TextMap{Map: CMapNamed}, nil
	case v.Kind != "stream":
		return &TextMap{Map: CMapInvalid}, nil
	}
	return &TextMap{Map: CMapStream}, v.ref
}

type sharedTextMap struct {
	simple bool
	text   *TextMap
}

func isSimpleFont(subtype string) bool {
	switch subtype {
	case "Type1", "MMType1", "TrueType", "Type3":
		return true
	}
	return false
}

// simpleCodeInTwoByteSpace reports whether a 1-byte character code of a simple
// font falls inside a 2-byte codespace range of the ToUnicode CMap byte by byte
// (for example <0000>-<FFFF>, where high byte 0x00 is in [Low[0], High[0]] and
// low byte is in [Low[1], High[1]]). Simple-font character codes in content
// streams are always 1 byte (ISO 32000-1, 9.4.3 and 9.6), while real-world
// producers frequently declare a 2-byte codespace range in their ToUnicode CMaps.
func simpleCodeInTwoByteSpace(spaces []pdf.CodeSpace, value uint32) bool {
	if value > 0xff {
		return false
	}
	b := byte(value)
	for _, s := range spaces {
		if len(s.Low) != 2 || len(s.High) != 2 {
			continue
		}
		if s.Low[0] == 0x00 && b >= s.Low[1] && b <= s.High[1] {
			return true
		}
	}
	return false
}

// hasForbiddenUnicode reports whether a ToUnicode mapping contains U+0000,
// U+FEFF, or U+FFFE (ISO 14289-1, 7.21.7).
func hasForbiddenUnicode(text string) bool {
	for _, r := range text {
		if r == 0 || r == 0xfeff || r == 0xfffe {
			return true
		}
	}
	return false
}

// compare looks up the codes of the fonts that share a ToUnicode CMap.
func (r *textMapReader) compare(stream pdf.Ref, fonts []sharedTextMap) {
	var found *pdf.UnicodeMap
	why := WhyMapLimit
	if r.steps.Left > 0 {
		var known bool
		var err error
		found, known, err = r.doc.UnicodeMap(r.ctx, stream, &r.steps)
		r.note(err)
		switch {
		case known && found.Complete:
			why = ""
		case r.steps.Left <= 0:
		case known && found.Sound:
			why = WhyMapPart
		default:
			why = WhyUnreadable // it could not be decoded, or is unfinished or malformed
		}
	}
	invalid, all := invalidValues(found)
	for _, sm := range fonts {
		m := sm.text
		m.MapWhy, m.Invalid = why, invalid
		for _, c := range m.Codes {
			if invalid.Count > 0 && all[pdf.CharCode{Value: c.Value, Width: c.Width}] {
				m.Invalid.Shown = append(m.Invalid.Shown, c)
			}
		}
		for i := range m.Codes {
			c, row := &m.Codes[i], pdf.CodeAbsent
			if code := (pdf.CharCode{Value: c.Value, Width: c.Width}); found != nil && found.Sound {
				row, c.Use = found.Lookup(code), unicodeUse(found.Text(code))
				if row == pdf.CodeOutside && why == "" && sm.simple && c.Width == 1 && !found.HasConflict(code) && simpleCodeInTwoByteSpace(found.Codespace, c.Value) {
					if text := found.OutsideText(code); text != "" && !hasForbiddenUnicode(text) {
						row, c.Use = pdf.CodeMapped, unicodeUse(text)
					}
				}
			}
			switch {
			case row == pdf.CodeMapped:
				c.Mapped = Present
			case why != "":
				c.Mapped = Unknown
			case row == pdf.CodeOutside:
				c.Mapped, c.Outside = Unknown, true
				if m.Codespace == nil {
					m.Codespace = ranges(found.Codespace)
				}
			}
		}
	}
}

// invalidValues also returns the codes. A CMap that is unfinished or malformed proves none.
func invalidValues(m *pdf.UnicodeMap) (found InvalidValues, all map[pdf.CharCode]bool) {
	if m == nil || !m.Sound {
		return found, nil
	}
	var any pdf.InvalidUnicode
	var codes []pdf.CharCode
	all, found.Replaced = map[pdf.CharCode]bool{}, true
	for _, has := range m.Invalid() {
		found.Replaced = found.Replaced && has.Replaced
	}
	for code, has := range m.Invalid() {
		if has.Replaced && !found.Replaced {
			continue
		}
		all[code], codes = true, append(codes, code)
		any.Zero, any.ByteOrderMark, any.Reversed = any.Zero || has.Zero, any.ByteOrderMark || has.ByteOrderMark, any.Reversed || has.Reversed
	}
	slices.SortFunc(codes, byValue)
	for _, code := range codes[:min(len(codes), maxInvalidCodes)] {
		found.First = append(found.First, TextCode{Value: code.Value, Width: code.Width})
	}
	found.Count = len(codes)
	for _, v := range []struct {
		has  bool
		name string
	}{{any.Zero, "U+0000"}, {any.ByteOrderMark, "U+FEFF"}, {any.Reversed, "U+FFFE"}} {
		if v.has {
			found.Values = append(found.Values, v.name)
		}
	}
	return found, all
}

// ranges writes the first codespace ranges as a CMap has them.
func ranges(spaces []pdf.CodeSpace) []string {
	var list []string
	for _, s := range spaces[:min(len(spaces), 10)] {
		list = append(list, fmt.Sprintf("<%X>-<%X>", s.Low, s.High))
	}
	return list
}

func (r *textMapReader) collection(font dict) (State, string) {
	list, why := r.get(font, "DescendantFonts", "array")
	if why != "" {
		return Unknown, why
	}
	if len(list.Array) == 0 {
		return Absent, ""
	}
	child, why := r.resolve(list.Array[0], "dictionary")
	if why != "" {
		return Unknown, why
	}
	info, why := r.get(r.newDict(child), "CIDSystemInfo", "dictionary")
	if why != "" {
		return Unknown, why
	}
	registry, why := r.get(r.newDict(info), "Registry", "string")
	ordering, other := r.get(r.newDict(info), "Ordering", "string")
	switch {
	case why == "" && string(registry.Bytes) != "Adobe", other == "" && !slices.Contains([]string{"GB1", "CNS1", "Japan1", "Korea1"}, string(ordering.Bytes)):
		return Absent, ""
	case why != "" || other != "":
		return Unknown, cmp.Or(why, other)
	}
	return Present, ""
}

// encoded has the codes that have a character in an encoding (ISO 32000-1, D.2 and D.4).
// All their names are in the Adobe Glyph List. In WinAnsiEncoding the unused codes from 040
// (octal) on stand for a bullet. StandardEncoding is not a predefined one.
var encoded = map[string]*[256]bool{
	"StandardEncoding":  codeSet("32-126 161-175 177-180 182-189 191 193-200 202-203 205-208 225 227 232-235 241 245 248-251"),
	"MacRomanEncoding":  codeSet("32-126 128-172 174-175 177 180-181 187-188 190-194 196 199-214 216-239 241-255"),
	"WinAnsiEncoding":   codeSet("32-255"),
	"MacExpertEncoding": codeSet("32-59 61 63 68 71-79 86-91 93-126 129-130 135-159 161-167 169-170 172 174-176 178-180 182 185 187-194 201 207-209 214 216 218-226 228-230 233-235 241-251"),
}

func codeSet(ranges string) *[256]bool {
	set := new([256]bool)
	for _, r := range strings.Fields(ranges) {
		first, last, _ := strings.Cut(r, "-")
		from, _ := strconv.Atoi(first)
		to, _ := strconv.Atoi(cmp.Or(last, first))
		for code := from; code <= to; code++ {
			set[code] = true
		}
	}
	return set
}

// names finds out for which codes of a simple font the dictionary tells the character. ISO
// 32000-1, 9.10.2, wants one of the three predefined encodings, or Differences with only the
// names of two character sets. Its step a maps a code by the encoding and Differences, so a
// font with one of the three keeps this method for the names that Differences puts in. No
// Differences at all, or an empty array, does not make StandardEncoding one of the three.
func (r *textMapReader) names(m *TextMap, f *Font, font dict) {
	entry, why := r.get(font, "Encoding")
	base, differences, standard := entry, map[uint32]string(nil), false
	differencesWhy, dictionary := "", entry.Kind == "dictionary"
	if dictionary {
		d := r.newDict(entry)
		base, why = r.get(d, "BaseEncoding")
		differences, standard, differencesWhy = r.differences(d)
		m.Unlisted = differencesWhy != ""
		for _, name := range differences {
			m.Unlisted = m.Unlisted || !inGlyphList(name)
		}
	}
	m.Predefined = Absent
	switch {
	case why != "":
		m.Predefined, m.PredefinedWhy = Unknown, why
	case base.Kind == "name" && base.Name != "StandardEncoding" && encoded[base.Name] != nil:
		m.Predefined = Present
	case base.Kind == "":
		why = r.implicit(f, dictionary, &base)
	case encoded[base.Name] == nil:
		why = WhyUnknownEncoding
	}
	set := encoded[base.Name]
	for i := range m.Codes {
		c, predefined := &m.Codes[i], false // the name comes by way of a predefined encoding
		name, differs := differences[c.Value]
		switch {
		case differs:
			c.Differs, c.Named = true, Absent
			if inGlyphList(name) {
				c.Named, predefined = Present, m.Predefined == Present
			}
		case differencesWhy != "" || why != "":
			c.Named, c.NamedWhy = Unknown, cmp.Or(differencesWhy, why)
		case set != nil && set[c.Value]:
			c.Named, predefined = Present, m.Predefined == Present
		case f.Subtype == "TrueType" && dictionary && encoded["StandardEncoding"][c.Value]: // 9.6.6.4
			c.Named = Present
		}
		switch {
		case c.Named != Present:
			c.Decoded, c.DecodedWhy = c.Named, c.NamedWhy
		case predefined || standard:
			c.Decoded = Present
		default:
			c.Decoded, c.DecodedWhy = Unknown, WhyMethod
		}
	}
}

// implicit gives the encoding of a font that names none a name, or a reason why that is not
// known (ISO 32000-1, Table 114, 9.6.6.3 and 9.6.6.4). A Type 3 font has no other names
// than those in Differences.
func (r *textMapReader) implicit(f *Font, dictionary bool, base *value) string {
	switch {
	case f.Subtype == "Type3":
		return ""
	case f.Subtype == "TrueType" && dictionary && f.Symbolic == Absent, f.Subtype != "TrueType" && f.Program == Absent && (f.Symbolic == Absent || f.SymbolicWhy == WhyNoDescriptor && slices.Contains(latinFonts, f.name)):
		base.Name = "StandardEncoding"
		return ""
	}
	return WhyBuiltIn
}

// latinFonts are those of the 14 standard fonts whose built-in encoding is StandardEncoding.
// They need no font descriptor.
var latinFonts = strings.Fields("Times-Roman Times-Bold Times-Italic Times-BoldItalic Helvetica Helvetica-Bold Helvetica-Oblique Helvetica-BoldOblique Courier Courier-Bold Courier-Oblique Courier-BoldOblique")

// differences reads the names in Differences. A reason means that some are not known.
// Standard says that there are any, and that all of them, also for codes that no text shows,
// are in the standard Latin character set or in the Symbol font.
func (r *textMapReader) differences(encoding dict) (names map[uint32]string, standard bool, why string) {
	array, why := r.get(encoding, "Differences", "array")
	names, code := map[uint32]string{}, int64(-1)
	standard = true
	for _, raw := range array.Array {
		if r.steps.Left--; r.steps.Left < 0 {
			r.steps.Left = 0
			return nil, false, WhyMapLimit
		}
		item, reason := r.resolve(raw, "integer", "name")
		switch {
		case reason != "":
			return nil, false, reason
		case item.Kind == "integer" && *item.Integer >= 0 && *item.Integer <= 255:
			code = *item.Integer
			continue
		case item.Kind != "name" || code < 0 || code > 255:
			return nil, false, WhyUnknownEncoding
		}
		if before, twice := names[uint32(code)]; twice && before != item.Name {
			return nil, false, WhyConflict
		}
		names[uint32(code)] = item.Name
		standard = standard && (fontprog.IsStandardLatin(item.Name) || inSymbolFont(item.Name))
		code++
	}
	return names, standard && len(names) > 0, why
}

// OnPage is the font as a target of a finding about some text on a page. The identity is that
// of the font.
func (f *Font) OnPage(page int) rule.Target { return fontOnPage{f, page} }

type fontOnPage struct {
	*Font
	page int
}

func (f fontOnPage) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	l, id, err := f.Font.Locate(ctx)
	l.Page = f.page
	return l, id, err
}

func inSymbolFont(name string) bool {
	_, found := slices.BinarySearch(symbolNames, name)
	return found
}

// symbolNames are the 189 named characters in the Symbol font (ISO 32000-1:2008, Annex D.5,
// "Symbol Set and Encoding"), in alphabetical order. They were compared with that table on
// 2026-12-26: it has the same 189 names. docs/licenses.md says how.
var symbolNames = strings.Fields(`
Alpha Beta Chi Delta Epsilon Eta Euro Gamma Ifraktur Iota Kappa Lambda Mu Nu Omega Omicron Phi Pi Psi Rfraktur
Rho Sigma Tau Theta Upsilon Upsilon1 Xi Zeta aleph alpha ampersand angle angleleft angleright approxequal
arrowboth arrowdblboth arrowdbldown arrowdblleft arrowdblright arrowdblup arrowdown arrowhorizex arrowleft
arrowright arrowup arrowvertex asteriskmath bar beta braceex braceleft braceleftbt braceleftmid bracelefttp
braceright bracerightbt bracerightmid bracerighttp bracketleft bracketleftbt bracketleftex bracketlefttp
bracketright bracketrightbt bracketrightex bracketrighttp bullet carriagereturn chi circlemultiply circleplus
club colon comma congruent copyrightsans copyrightserif degree delta diamond divide dotmath eight element
ellipsis emptyset epsilon equal equivalence eta exclam existential five florin four fraction gamma gradient
greater greaterequal heart infinity integral integralbt integralex integraltp intersection iota kappa lambda
less lessequal logicaland logicalnot logicalor lozenge minus minute mu multiply nine notelement notequal
notsubset nu numbersign omega omega1 omicron one parenleft parenleftbt parenleftex parenlefttp parenright
parenrightbt parenrightex parenrighttp partialdiff percent period perpendicular phi phi1 pi plus plusminus
product propersubset propersuperset proportional psi question radical radicalex reflexsubset reflexsuperset
registersans registerserif rho second semicolon seven sigma sigma1 similar six slash space spade suchthat
summation tau therefore theta theta1 three trademarksans trademarkserif two underscore union universal upsilon
weierstrass xi zero zeta`)

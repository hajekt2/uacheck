package fontprog

import (
	"math"
	"slices"
	"sync"
)

// CFF is a Compact Font Format program, name-keyed or CID-keyed.
type CFF struct {
	data        []byte
	top         cffDict
	strings     cffIndex
	globalSubrs cffIndex
	charStrings cffIndex
	cid         bool

	charset  func() ([]uint16, error) // glyph id to SID, or to CID
	names    func() ([]string, error)
	byName   func() (map[string]uint32, error)
	byCID    func() (map[uint16]uint32, error)
	fdSelect func() ([]uint8, error)
	fonts    func() ([]func() (cffFont, error), error)
}

// cffFont is one font DICT and its private data. A name-keyed program has
// exactly one, described by the Top DICT.
type cffFont struct {
	matrix  *Matrix // nil for the Top DICT of a name-keyed program
	private func() (cffPrivate, error)
}

type cffPrivate struct {
	defaultWidth, nominalWidth float64
	subrs                      cffIndex
}

// ParseCFF reads the header, the indexes and the Top DICT of a CFF program.
func ParseCFF(data []byte) (*CFF, error) {
	if err := checkSize(data); err != nil {
		return nil, err
	}
	if len(data) < 4 {
		return nil, malformed("CFF header truncated")
	}
	switch data[0] {
	case 1:
	case 2:
		return nil, unsupported("CFF major version 2")
	default:
		return nil, malformed("unknown CFF major version %d", data[0])
	}
	if data[2] < 4 {
		return nil, malformed("CFF header size %d", data[2])
	}
	f := &CFF{data: data}
	names, at, err := readIndex(data, uint64(data[2]))
	if err != nil {
		return nil, err
	}
	tops, at, err := readIndex(data, at)
	if err != nil {
		return nil, err
	}
	if names.count == 0 || tops.count != names.count {
		return nil, malformed("CFF names %d fonts and describes %d", names.count, tops.count)
	}
	if names.count > 1 {
		return nil, unsupported("CFF set of %d fonts", names.count)
	}
	if f.strings, at, err = readIndex(data, at); err != nil {
		return nil, err
	}
	if f.globalSubrs, _, err = readIndex(data, at); err != nil {
		return nil, err
	}
	top, err := tops.item(0)
	if err != nil {
		return nil, err
	}
	if f.top, err = readDict(top); err != nil {
		return nil, err
	}
	if _, synthetic := f.top[opSyntheticBase]; synthetic {
		return nil, unsupported("synthetic CFF font")
	}
	_, f.cid = f.top[opROS]
	offset, ok, err := f.top.offset(opCharStrings, len(data))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, malformed("no CharStrings")
	}
	if f.charStrings, _, err = readIndex(data, offset); err != nil {
		return nil, err
	}
	if f.charStrings.count == 0 {
		return nil, malformed("empty CharStrings")
	}
	f.charset = sync.OnceValues(f.readCharset)
	f.names = sync.OnceValues(f.readNames)
	f.byName = sync.OnceValues(f.readByName)
	f.byCID = sync.OnceValues(f.readByCID)
	f.fdSelect = sync.OnceValues(f.readFDSelect)
	f.fonts = sync.OnceValues(f.readFonts)
	return f, nil
}

// IsCID reports whether glyphs are known by CID rather than by name.
func (f *CFF) IsCID() bool { return f.cid }

// GlyphCount returns the number of charstrings.
func (f *CFF) GlyphCount() int { return f.charStrings.count }

// HasGlyph reports whether gid is a glyph of the program.
func (f *CFF) HasGlyph(gid uint32) bool { return uint64(gid) < uint64(f.charStrings.count) }

// IsNotdef reports whether gid is the missing glyph.
func (f *CFF) IsNotdef(gid uint32) bool { return gid == 0 }

func (f *CFF) requireGlyph(gid uint32) error {
	if !f.HasGlyph(gid) {
		return absent("glyph %d", gid)
	}
	return nil
}

func (f *CFF) readCharset() ([]uint16, error) {
	offset, _, err := f.top.offset(opCharset, len(f.data))
	if err != nil {
		return nil, err
	}
	count := f.charStrings.count
	if offset <= 2 {
		switch {
		case f.cid:
			return nil, malformed("CID font with a predefined charset")
		case offset != 0:
			return nil, unsupported("predefined Expert charset")
		case count > 229:
			return nil, malformed("%d glyphs exceed the ISOAdobe charset", count)
		}
		ids := make([]uint16, count)
		for i := range ids {
			ids[i] = uint16(i)
		}
		return ids, nil
	}
	if offset >= uint64(len(f.data)) {
		return nil, malformed("charset outside the program")
	}
	format, rest := f.data[offset], f.data[offset+1:]
	ids := make([]uint16, 1, count) // glyph 0 is .notdef, id 0
	switch format {
	case 0:
		list, ok := span(rest, 0, 2*uint64(count-1))
		if !ok {
			return nil, malformed("charset truncated")
		}
		for ; len(list) > 0; list = list[2:] {
			ids = append(ids, be16(list))
		}
	case 1, 2:
		size := 2 + int(format)
		for len(ids) < count {
			if len(rest) < size {
				return nil, malformed("charset truncated")
			}
			first, left := int(be16(rest)), int(rest[2])
			if format == 2 {
				left = int(be16(rest[2:]))
			}
			if first+left > 0xffff || len(ids)+left+1 > count {
				return nil, malformed("charset range too long")
			}
			for id := first; id <= first+left; id++ {
				ids = append(ids, uint16(id))
			}
			rest = rest[size:]
		}
	default:
		return nil, malformed("charset format %d", format)
	}
	return ids, nil
}

// str resolves a string id.
func (f *CFF) str(sid uint16) (string, error) {
	if int(sid) < len(cffStandardStrings) {
		return cffStandardStrings[sid], nil
	}
	item, err := f.strings.item(int(sid) - len(cffStandardStrings))
	if err != nil {
		return "", err
	}
	if len(item) > maxNameBytes {
		return "", exceeded("name of %d bytes", len(item))
	}
	return string(item), nil
}

func (f *CFF) readNames() ([]string, error) {
	if f.cid {
		return nil, absent("a CID-keyed font has no glyph names")
	}
	ids, err := f.charset()
	if err != nil {
		return nil, err
	}
	names := make([]string, len(ids))
	// Glyphs may repeat a SID, so each string is copied once.
	copied := map[uint16]string{}
	for gid, sid := range ids {
		name, ok := copied[sid]
		if !ok {
			if name, err = f.str(sid); err != nil {
				return nil, err
			}
			copied[sid] = name
		}
		names[gid] = name
	}
	return names, nil
}

// GlyphNames returns the glyph names of a name-keyed font in glyph id order.
func (f *CFF) GlyphNames() ([]string, error) {
	names, err := f.names()
	return slices.Clone(names), err
}

// GlyphName returns the name of gid in a name-keyed font.
func (f *CFF) GlyphName(gid uint32) (string, error) {
	if f.cid {
		return "", absent("a CID-keyed font has no glyph names")
	}
	if err := f.requireGlyph(gid); err != nil {
		return "", err
	}
	ids, err := f.charset()
	if err != nil {
		return "", err
	}
	return f.str(ids[gid])
}

func (f *CFF) readByName() (map[string]uint32, error) {
	names, err := f.names()
	if err != nil {
		return nil, err
	}
	return firstIndex(names), nil
}

// GIDForName returns the first glyph of a name-keyed font with the name.
func (f *CFF) GIDForName(name string) (uint32, error) {
	byName, err := f.byName()
	if err != nil {
		return 0, err
	}
	gid, ok := byName[name]
	if !ok {
		return 0, absent("glyph %q", name)
	}
	return gid, nil
}

// CIDs returns the CIDs of a CID-keyed font in glyph id order.
func (f *CFF) CIDs() ([]uint16, error) {
	if !f.cid {
		return nil, absent("a name-keyed font has no CIDs")
	}
	ids, err := f.charset()
	return slices.Clone(ids), err
}

// CID returns the CID of gid in a CID-keyed font.
func (f *CFF) CID(gid uint32) (uint16, error) {
	if !f.cid {
		return 0, absent("a name-keyed font has no CIDs")
	}
	if err := f.requireGlyph(gid); err != nil {
		return 0, err
	}
	ids, err := f.charset()
	if err != nil {
		return 0, err
	}
	return ids[gid], nil
}

func (f *CFF) readByCID() (map[uint16]uint32, error) {
	if !f.cid {
		return nil, absent("a name-keyed font has no CIDs")
	}
	ids, err := f.charset()
	if err != nil {
		return nil, err
	}
	return firstIndex(ids), nil
}

// GIDForCID returns the first glyph of a CID-keyed font with the CID.
func (f *CFF) GIDForCID(cid uint16) (uint32, error) {
	byCID, err := f.byCID()
	if err != nil {
		return 0, err
	}
	gid, ok := byCID[cid]
	if !ok {
		return 0, absent("CID %d", cid)
	}
	return gid, nil
}

func firstIndex[K comparable](keys []K) map[K]uint32 {
	index := make(map[K]uint32, len(keys))
	for i, key := range keys {
		if _, ok := index[key]; !ok {
			index[key] = uint32(i)
		}
	}
	return index
}

// readFDSelect returns the font DICT index of every glyph of a CID font.
func (f *CFF) readFDSelect() ([]uint8, error) {
	offset, ok, err := f.top.offset(opFDSelect, len(f.data))
	if err != nil {
		return nil, err
	}
	if !ok || offset >= uint64(len(f.data)) {
		return nil, malformed("CID font without FDSelect")
	}
	count := f.charStrings.count
	switch format, rest := f.data[offset], f.data[offset+1:]; format {
	case 0:
		if len(rest) < count {
			return nil, malformed("FDSelect truncated")
		}
		return rest[:count], nil
	case 3:
		if len(rest) < 2 {
			return nil, malformed("FDSelect truncated")
		}
		// Each range ends where the next one, or the sentinel, begins.
		ranges := int(be16(rest))
		body, ok := span(rest, 2, 3*uint64(ranges)+2)
		if !ok || ranges == 0 || be16(body) != 0 || int(be16(body[3*ranges:])) != count {
			return nil, malformed("FDSelect ranges do not cover the glyphs")
		}
		selected := make([]uint8, count)
		for i := range ranges {
			first, next := int(be16(body[3*i:])), int(be16(body[3*i+3:]))
			if next <= first || next > count {
				return nil, malformed("FDSelect ranges out of order")
			}
			for gid := first; gid < next; gid++ {
				selected[gid] = body[3*i+2]
			}
		}
		return selected, nil
	default:
		return nil, malformed("FDSelect format %d", format)
	}
}

func (f *CFF) readFonts() ([]func() (cffFont, error), error) {
	if !f.cid {
		private := sync.OnceValues(func() (cffPrivate, error) { return f.readPrivate(f.top) })
		return []func() (cffFont, error){func() (cffFont, error) { return cffFont{private: private}, nil }}, nil
	}
	offset, ok, err := f.top.offset(opFDArray, len(f.data))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, malformed("CID font without FDArray")
	}
	array, _, err := readIndex(f.data, offset)
	if err != nil {
		return nil, err
	}
	if array.count == 0 || array.count > 256 {
		return nil, malformed("FDArray of %d fonts", array.count)
	}
	fonts := make([]func() (cffFont, error), array.count)
	for i := range fonts {
		fonts[i] = sync.OnceValues(func() (cffFont, error) {
			item, err := array.item(i)
			if err != nil {
				return cffFont{}, err
			}
			dict, err := readDict(item)
			if err != nil {
				return cffFont{}, err
			}
			matrix, err := dict.matrix()
			if err != nil {
				return cffFont{}, err
			}
			private := sync.OnceValues(func() (cffPrivate, error) { return f.readPrivate(dict) })
			return cffFont{matrix: matrix, private: private}, nil
		})
	}
	return fonts, nil
}

// font returns the font DICT that governs gid.
func (f *CFF) font(gid uint32) (cffFont, error) {
	fonts, err := f.fonts()
	if err != nil {
		return cffFont{}, err
	}
	index := 0
	if f.cid {
		selected, err := f.fdSelect()
		if err != nil {
			return cffFont{}, err
		}
		index = int(selected[gid])
		if index >= len(fonts) {
			return cffFont{}, malformed("FDSelect names font %d of %d", index, len(fonts))
		}
	}
	return fonts[index]()
}

func (f *CFF) readPrivate(dict cffDict) (cffPrivate, error) {
	operands, ok := dict[opPrivate]
	if !ok || len(operands) != 2 {
		return cffPrivate{}, malformed("Private entry missing or incomplete")
	}
	size, sizeOK := asOffset(operands[0], len(f.data))
	offset, offsetOK := asOffset(operands[1], len(f.data))
	body, inside := span(f.data, offset, size)
	if !sizeOK || !offsetOK || !inside {
		return cffPrivate{}, malformed("Private DICT outside the program")
	}
	entries, err := readDict(body)
	if err != nil {
		return cffPrivate{}, err
	}
	var p cffPrivate
	if p.defaultWidth, err = entries.number(opDefaultWidthX); err != nil {
		return cffPrivate{}, err
	}
	if p.nominalWidth, err = entries.number(opNominalWidthX); err != nil {
		return cffPrivate{}, err
	}
	// Subrs are addressed from the start of the Private DICT.
	subrs, ok, err := entries.offset(opSubrs, len(f.data))
	if err != nil {
		return cffPrivate{}, err
	}
	if ok {
		if p.subrs, _, err = readIndex(f.data, offset+subrs); err != nil {
			return cffPrivate{}, err
		}
	}
	return p, nil
}

// FontMatrix returns the matrix that applies to gid. For a CID font it joins the
// matrices of the font DICT and the Top DICT, whichever are present.
func (f *CFF) FontMatrix(gid uint32) (Matrix, error) {
	if err := f.requireGlyph(gid); err != nil {
		return Matrix{}, err
	}
	matrix, err := f.top.matrix()
	if err != nil {
		return Matrix{}, err
	}
	if f.cid {
		font, err := f.font(gid)
		if err != nil {
			return Matrix{}, err
		}
		switch {
		case font.matrix == nil:
		case matrix == nil:
			matrix = font.matrix
		default:
			joined := font.matrix.then(*matrix)
			matrix = &joined
		}
	}
	if matrix == nil {
		return Matrix{0.001, 0, 0, 0.001, 0, 0}, nil
	}
	return *matrix, nil
}

// Advance returns the width of gid in charstring units.
func (f *CFF) Advance(gid uint32) (float64, error) {
	if err := f.requireGlyph(gid); err != nil {
		return 0, err
	}
	kind, ok := f.top[opCharstringType]
	if ok && (len(kind) != 1 || kind[0] != 2) {
		return 0, unsupported("charstring type other than 2")
	}
	font, err := f.font(gid)
	if err != nil {
		return 0, err
	}
	private, err := font.private()
	if err != nil {
		return 0, err
	}
	code, err := f.charStrings.item(int(gid))
	if err != nil {
		return 0, err
	}
	width, explicit, err := type2Width(code, private.subrs, f.globalSubrs)
	if err != nil {
		return 0, err
	}
	if !explicit {
		return private.defaultWidth, nil
	}
	advance := private.nominalWidth + width
	if math.IsInf(advance, 0) {
		return 0, malformed("width overflows")
	}
	return advance, nil
}

// Width1000 returns the width of gid in thousandths of text space.
func (f *CFF) Width1000(gid uint32) (float64, error) {
	advance, err := f.Advance(gid)
	if err != nil {
		return 0, err
	}
	matrix, err := f.FontMatrix(gid)
	if err != nil {
		return 0, err
	}
	return matrix.width1000(advance)
}

// BuiltinEncoding returns the encoding of a name-keyed font. The predefined
// Standard encoding names glyphs whether or not the font holds them.
func (f *CFF) BuiltinEncoding() (*Encoding, error) {
	if f.cid {
		return nil, absent("a CID-keyed font has no encoding")
	}
	offset, _, err := f.top.offset(opEncoding, len(f.data))
	if err != nil {
		return nil, err
	}
	switch offset {
	case 0:
		encoding := standardEncoding
		return &encoding, nil
	case 1:
		return nil, unsupported("predefined Expert encoding")
	}
	ids, err := f.charset()
	if err != nil {
		return nil, err
	}
	if offset+2 > uint64(len(f.data)) {
		return nil, malformed("encoding outside the program")
	}
	format, count, rest := f.data[offset], int(f.data[offset+1]), f.data[offset+2:]
	var encoding Encoding
	for i := range encoding {
		encoding[i] = NotdefName
	}
	gid := 1
	assign := func(code int) error {
		if code > 0xff || gid >= len(ids) {
			return malformed("encoding covers more than the glyphs or codes")
		}
		name, err := f.str(ids[gid])
		encoding[code] = name
		gid++
		return err
	}
	switch format & 0x7f {
	case 0:
		if len(rest) < count {
			return nil, malformed("encoding truncated")
		}
		for _, code := range rest[:count] {
			if err := assign(int(code)); err != nil {
				return nil, err
			}
		}
		rest = rest[count:]
	case 1:
		if len(rest) < 2*count {
			return nil, malformed("encoding truncated")
		}
		for i := range count {
			first := int(rest[2*i])
			for code := first; code <= first+int(rest[2*i+1]); code++ {
				if err := assign(code); err != nil {
					return nil, err
				}
			}
		}
		rest = rest[2*count:]
	default:
		return nil, malformed("encoding format %d", format&0x7f)
	}
	if format&0x80 == 0 {
		return &encoding, nil
	}
	if len(rest) < 1 || len(rest)-1 < 3*int(rest[0]) {
		return nil, malformed("encoding supplement truncated")
	}
	for i := range int(rest[0]) {
		entry := rest[1+3*i:]
		if encoding[entry[0]], err = f.str(be16(entry[1:])); err != nil {
			return nil, err
		}
	}
	return &encoding, nil
}

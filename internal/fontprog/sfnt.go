package fontprog

import (
	"errors"
	"sync"
)

const maxTables = 512

// SFNT is a TrueType or OpenType program.
type SFNT struct {
	data   []byte
	tables map[string]tableRecord

	unitsPerEm func() (int, error)
	glyphCount func() (int, error)
	metrics    func() (metrics, error)
	outlines   func() (glyfOutlines, error)
	cmaps      func() ([]*CMapSubtable, error)
	post       func() (postTable, error)
	cff        func() (*CFF, error)
}

type tableRecord struct{ offset, length uint32 }

// ParseSFNT reads the table directory of a TrueType or OpenType program.
func ParseSFNT(data []byte) (*SFNT, error) {
	if err := checkSize(data); err != nil {
		return nil, err
	}
	if len(data) < 12 {
		return nil, malformed("sfnt header truncated")
	}
	switch tag := string(data[:4]); tag {
	case "\x00\x01\x00\x00", "OTTO", "true":
	case "ttcf", "typ1", "wOFF", "wOF2":
		return nil, unsupported("sfnt container %q", tag)
	default:
		return nil, malformed("unknown sfnt version %q", tag)
	}
	count := int(be16(data[4:]))
	if count == 0 {
		return nil, malformed("no tables")
	}
	if count > maxTables {
		return nil, exceeded("%d tables", count)
	}
	records, ok := span(data, 12, uint64(count)*16)
	if !ok {
		return nil, malformed("table directory truncated")
	}
	f := &SFNT{data: data, tables: make(map[string]tableRecord, count)}
	for ; len(records) > 0; records = records[16:] {
		tag := string(records[:4])
		if _, seen := f.tables[tag]; seen {
			return nil, malformed("table %q listed twice", tag)
		}
		offset, length := be32(records[8:]), be32(records[12:])
		if _, ok := span(data, uint64(offset), uint64(length)); !ok {
			return nil, malformed("table %q truncated", tag)
		}
		f.tables[tag] = tableRecord{offset: offset, length: length}
	}
	f.unitsPerEm = sync.OnceValues(f.readUnitsPerEm)
	f.glyphCount = sync.OnceValues(f.readGlyphCount)
	f.metrics = sync.OnceValues(f.readMetrics)
	f.outlines = sync.OnceValues(f.readGlyfOutlines)
	f.cmaps = sync.OnceValues(f.readCMap)
	f.post = sync.OnceValues(f.readPost)
	f.cff = sync.OnceValues(f.readCFF)
	return f, nil
}

// ValidateEmbedded checks that an embedded TrueType or OpenType program
// contains structurally valid required tables. Per ISO 32000-1 Table 126,
// OpenType CFF programs ("OTTO") require a valid CFF table rather than
// TrueType glyf-outline tables; TrueType programs require head, maxp, hhea,
// and hmtx.
func (f *SFNT) ValidateEmbedded() error {
	if string(f.data[:4]) == "OTTO" {
		if !f.HasTable("CFF ") && f.HasTable("CFF2") {
			return unsupported("CFF2 table")
		}
		if _, err := f.CFF(); err != nil {
			if errors.Is(err, ErrAbsent) {
				return malformed("required table %q missing", "CFF ")
			}
			return err
		}
		return nil
	}
	if _, err := f.UnitsPerEm(); err != nil {
		return err
	}
	if _, err := f.GlyphCount(); err != nil {
		return err
	}
	if _, err := f.Advance(0); err != nil {
		return err
	}
	return nil
}

// IsOTTO reports whether the SFNT header declares an OpenType CFF program ("OTTO").
func (f *SFNT) IsOTTO() bool {
	return len(f.data) >= 4 && string(f.data[:4]) == "OTTO"
}

type glyfOutlines struct {
	loca     []byte
	glyfLen  uint64
	longLoca bool
}

func (f *SFNT) readGlyfOutlines() (glyfOutlines, error) {
	head, err := f.required("head", 54)
	if err != nil {
		return glyfOutlines{}, err
	}
	locFmt := be16(head[50:])
	if locFmt != 0 && locFmt != 1 {
		return glyfOutlines{}, malformed("head indexToLocFormat %d", locFmt)
	}
	loca, err := f.required("loca", 0)
	if err != nil {
		return glyfOutlines{}, err
	}
	glyf, err := f.required("glyf", 0)
	if err != nil {
		return glyfOutlines{}, err
	}
	return glyfOutlines{loca: loca, glyfLen: uint64(len(glyf)), longLoca: locFmt == 1}, nil
}

// CheckGlyphOutline verifies that gid has a valid entry in the outline tables:
// CFF CharStrings for "OTTO" OpenType programs, or loca/glyf bounds (allowing
// empty start == end outlines such as spaces) for TrueType programs.
func (f *SFNT) CheckGlyphOutline(gid uint32) error {
	if f.IsOTTO() {
		cff, err := f.CFF()
		if err != nil {
			if errors.Is(err, ErrAbsent) {
				return malformed("required table %q missing", "CFF ")
			}
			return err
		}
		if !cff.HasGlyph(gid) {
			return absent("glyph %d", gid)
		}
		return nil
	}
	if err := f.requireGlyph(gid); err != nil {
		return err
	}
	o, err := f.outlines()
	if err != nil {
		return err
	}
	var start, end uint64
	if o.longLoca {
		pos := uint64(gid) * 4
		if pos+8 > uint64(len(o.loca)) {
			return malformed("loca truncated for glyph %d", gid)
		}
		start = uint64(be32(o.loca[pos:]))
		end = uint64(be32(o.loca[pos+4:]))
	} else {
		pos := uint64(gid) * 2
		if pos+4 > uint64(len(o.loca)) {
			return malformed("loca truncated for glyph %d", gid)
		}
		start = uint64(be16(o.loca[pos:])) * 2
		end = uint64(be16(o.loca[pos+2:])) * 2
	}
	if start > end || end > o.glyfLen {
		return malformed("glyf bounds [%d:%d] exceed table length %d", start, end, o.glyfLen)
	}
	return nil
}

// HasTable reports whether the directory lists the four-byte tag.
func (f *SFNT) HasTable(tag string) bool {
	_, ok := f.tables[tag]
	return ok
}

// required reads a table the format demands. Its absence is damage, so that no
// caller takes it for a statement about a glyph.
func (f *SFNT) required(tag string, atLeast int) ([]byte, error) {
	if !f.HasTable(tag) {
		return nil, malformed("required table %q missing", tag)
	}
	return f.table(tag, atLeast)
}

func (f *SFNT) table(tag string, atLeast int) ([]byte, error) {
	record, ok := f.tables[tag]
	if !ok {
		return nil, absent("table %q", tag)
	}
	table, ok := span(f.data, uint64(record.offset), uint64(record.length))
	if !ok || len(table) < atLeast {
		return nil, malformed("table %q truncated", tag)
	}
	return table, nil
}

// UnitsPerEm returns the em size declared by head.
func (f *SFNT) UnitsPerEm() (int, error) { return f.unitsPerEm() }

func (f *SFNT) readUnitsPerEm() (int, error) {
	head, err := f.required("head", 54)
	if err != nil {
		return 0, err
	}
	units := int(be16(head[18:]))
	if units < 16 || units > 16384 {
		return 0, malformed("unitsPerEm %d", units)
	}
	return units, nil
}

// GlyphCount returns the number of glyphs declared by maxp.
func (f *SFNT) GlyphCount() (int, error) { return f.glyphCount() }

func (f *SFNT) readGlyphCount() (int, error) {
	maxp, err := f.required("maxp", 6)
	if err != nil {
		return 0, err
	}
	count := int(be16(maxp[4:]))
	if count == 0 {
		return 0, malformed("maxp declares no glyphs")
	}
	return count, nil
}

// HasGlyph reports whether gid is a glyph of the program.
func (f *SFNT) HasGlyph(gid uint32) (bool, error) {
	count, err := f.GlyphCount()
	if err != nil {
		return false, err
	}
	return uint64(gid) < uint64(count), nil
}

// IsNotdef reports whether gid is the missing glyph.
func (f *SFNT) IsNotdef(gid uint32) bool { return gid == 0 }

func (f *SFNT) requireGlyph(gid uint32) error {
	has, err := f.HasGlyph(gid)
	if err == nil && !has {
		return absent("glyph %d", gid)
	}
	return err
}

type metrics struct {
	table []byte
	long  uint32
}

func (f *SFNT) readMetrics() (metrics, error) {
	hhea, err := f.required("hhea", 36)
	if err != nil {
		return metrics{}, err
	}
	table, err := f.required("hmtx", 0)
	if err != nil {
		return metrics{}, err
	}
	long := uint32(be16(hhea[34:]))
	if long == 0 || int(long)*4 > len(table) {
		return metrics{}, malformed("hmtx does not hold %d metrics", long)
	}
	return metrics{table: table, long: long}, nil
}

// Advance returns the hmtx advance width of gid in font units.
func (f *SFNT) Advance(gid uint32) (float64, error) {
	if err := f.requireGlyph(gid); err != nil {
		return 0, err
	}
	m, err := f.metrics()
	if err != nil {
		return 0, err
	}
	// Glyphs after the last full record share its advance width.
	return float64(be16(m.table[4*min(gid, m.long-1):])), nil
}

// Width1000 returns the hmtx advance width of gid in thousandths of an em.
func (f *SFNT) Width1000(gid uint32) (float64, error) {
	advance, err := f.Advance(gid)
	if err != nil {
		return 0, err
	}
	units, err := f.UnitsPerEm()
	if err != nil {
		return 0, err
	}
	return advance * 1000 / float64(units), nil
}

// CFF returns the CFF table of an OpenType program.
func (f *SFNT) CFF() (*CFF, error) { return f.cff() }

func (f *SFNT) readCFF() (*CFF, error) {
	table, err := f.table("CFF ", 0)
	if err != nil {
		return nil, err
	}
	return ParseCFF(table)
}

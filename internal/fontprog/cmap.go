package fontprog

import (
	"math"
	"slices"
	"sort"
	"sync"
)

const (
	maxCMapRecords     = 64
	maxFormat14Records = 65536
)

// CMapSubtable is one encoding record of the cmap table.
type CMapSubtable struct {
	Platform, Encoding uint16

	body   []byte // from the subtable start to the end of cmap
	lookup func() (func(uint32) (uint32, error), error)
}

// CMap lists the cmap subtables in directory order.
func (f *SFNT) CMap() ([]*CMapSubtable, error) {
	subtables, err := f.cmaps()
	return slices.Clone(subtables), err
}

func (f *SFNT) readCMap() ([]*CMapSubtable, error) {
	table, err := f.table("cmap", 4)
	if err != nil {
		return nil, err
	}
	if version := be16(table); version != 0 {
		return nil, unsupported("cmap version %d", version)
	}
	count := int(be16(table[2:]))
	if count > maxCMapRecords {
		return nil, exceeded("%d cmap subtables", count)
	}
	records, ok := span(table, 4, uint64(count)*8)
	if !ok {
		return nil, malformed("cmap directory truncated")
	}
	dirEnd := uint64(4) + uint64(count)*8
	subtables := make([]*CMapSubtable, 0, count)
	for ; len(records) > 0; records = records[8:] {
		s := &CMapSubtable{Platform: be16(records), Encoding: be16(records[2:])}
		// An offset outside the subtable area (before the end of the directory or
		// past the end of the cmap table) leaves body empty, so this record reports
		// malformed without hiding the others.
		if offset := uint64(be32(records[4:])); offset >= dirEnd && offset < uint64(len(table)) {
			s.body = table[offset:]
		}
		s.lookup = sync.OnceValues(s.read)
		subtables = append(subtables, s)
	}
	return subtables, nil
}

// Format returns the format number of the subtable.
func (s *CMapSubtable) Format() (int, error) {
	if len(s.body) < 2 {
		return 0, malformed("cmap subtable outside the table")
	}
	return int(be16(s.body)), nil
}

// Validate checks that the subtable lies after the cmap directory and inside
// the cmap table, and has structurally valid bounds. Supported formats (0, 4,
// 6, 12) undergo full subtable parsing; unsupported standard OpenType formats
// (2, 8, 10, 13, 14) validate their format header and table bounds so a
// truncated subtable is rejected as ErrMalformed while a valid unsupported
// subtable is accepted as present.
func (s *CMapSubtable) Validate() error {
	format, err := s.Format()
	if err != nil {
		return err
	}
	switch format {
	case 0, 4, 6, 12:
		_, err := s.lookup()
		return err
	case 2:
		// format(2) + length(2) + language(2) + subHeaderKeys[256](512) + at least one SubHeader(8) = 526
		if len(s.body) < 526 {
			return malformed("cmap format 2 truncated")
		}
		length := int(be16(s.body[2:]))
		if length < 526 || length > len(s.body) {
			return malformed("cmap format 2 length invalid")
		}
		for i := range 256 {
			key := int(be16(s.body[6+2*i:]))
			if key%8 != 0 || 518+key+8 > length {
				return malformed("cmap format 2 subheader outside subtable")
			}
		}
		return nil
	case 8:
		// format(2) + reserved(2) + length(4) + language(4) + is32[8192] + numGroups(4) = 8208
		if len(s.body) < 8208 {
			return malformed("cmap format 8 truncated")
		}
		body := declared(s.body, uint64(be32(s.body[4:])))
		if len(body) < 8208 {
			return malformed("cmap format 8 truncated")
		}
		groups := uint64(be32(body[8204:]))
		if groups > uint64(len(body)-8208)/12 {
			return malformed("cmap format 8 truncated")
		}
		return nil
	case 10:
		// format(2) + reserved(2) + length(4) + language(4) + startCharCode(4) + numChars(4) = 20
		if len(s.body) < 20 {
			return malformed("cmap format 10 truncated")
		}
		body := declared(s.body, uint64(be32(s.body[4:])))
		if len(body) < 20 {
			return malformed("cmap format 10 truncated")
		}
		chars := uint64(be32(body[16:]))
		if chars > uint64(len(body)-20)/2 {
			return malformed("cmap format 10 truncated")
		}
		return nil
	case 13:
		// format(2) + reserved(2) + length(4) + language(4) + numGroups(4) = 16
		if len(s.body) < 16 {
			return malformed("cmap format 13 truncated")
		}
		body := declared(s.body, uint64(be32(s.body[4:])))
		if len(body) < 16 {
			return malformed("cmap format 13 truncated")
		}
		groups := uint64(be32(body[12:]))
		if groups > uint64(len(body)-16)/12 {
			return malformed("cmap format 13 truncated")
		}
		return nil
	case 14:
		// format(2) + length(4) + numVarSelectorRecords(4) = 10
		if len(s.body) < 10 {
			return malformed("cmap format 14 truncated")
		}
		length := uint64(be32(s.body[2:]))
		if length < 10 || length > uint64(len(s.body)) {
			return malformed("cmap format 14 length invalid")
		}
		body := s.body[:length]
		recs := uint64(be32(body[6:]))
		if recs > uint64(len(body)-10)/11 {
			return malformed("cmap format 14 truncated")
		}
		if recs > maxFormat14Records {
			return exceeded("cmap format 14 has %d records", recs)
		}
		recEnd := 10 + 11*recs
		for i := range int(recs) {
			rec := body[10+11*i:]
			if defOff := uint64(be32(rec[3:])); defOff != 0 {
				if defOff < recEnd || defOff+4 > length {
					return malformed("cmap format 14 default UVS outside subtable")
				}
				ranges := uint64(be32(body[defOff:]))
				if ranges > (length-(defOff+4))/4 {
					return malformed("cmap format 14 default UVS truncated")
				}
			}
			if nonDefOff := uint64(be32(rec[7:])); nonDefOff != 0 {
				if nonDefOff < recEnd || nonDefOff+4 > length {
					return malformed("cmap format 14 non-default UVS outside subtable")
				}
				mappings := uint64(be32(body[nonDefOff:]))
				if mappings > (length-(nonDefOff+4))/5 {
					return malformed("cmap format 14 non-default UVS truncated")
				}
			}
		}
		return nil
	default:
		return malformed("unknown cmap format %d", format)
	}
}

// Glyph returns the glyph that code maps to. A code without a mapping gives
// glyph 0, as the format defines. The glyph id is not checked against maxp.
func (s *CMapSubtable) Glyph(code uint32) (uint32, error) {
	lookup, err := s.lookup()
	if err != nil {
		return 0, err
	}
	return lookup(code)
}

func (s *CMapSubtable) read() (func(uint32) (uint32, error), error) {
	format, err := s.Format()
	if err != nil {
		return nil, err
	}
	switch format {
	case 0:
		return readFormat0(s.body)
	case 4:
		return readFormat4(s.body)
	case 6:
		return readFormat6(s.body)
	case 12:
		return readFormat12(s.body)
	}
	return nil, unsupported("cmap format %d", format)
}

// declared cuts body to the length the subtable states, when that is shorter.
// A length past the table is tolerated, as real fonts have it; readers still check the bytes they need.
func declared(body []byte, length uint64) []byte {
	return body[:min(length, uint64(len(body)))]
}

func readFormat0(body []byte) (func(uint32) (uint32, error), error) {
	if len(body) < 4 {
		return nil, malformed("cmap format 0 truncated")
	}
	body = declared(body, uint64(be16(body[2:])))
	if len(body) < 262 {
		return nil, malformed("cmap format 0 truncated")
	}
	return func(code uint32) (uint32, error) {
		if code > 0xff {
			return 0, nil
		}
		return uint32(body[6+code]), nil
	}, nil
}

func readFormat4(body []byte) (func(uint32) (uint32, error), error) {
	if len(body) < 14 {
		return nil, malformed("cmap format 4 truncated")
	}
	body = declared(body, uint64(be16(body[2:])))
	if len(body) < 14 {
		return nil, malformed("cmap format 4 truncated")
	}
	double := int(be16(body[6:]))
	if double == 0 || double%2 != 0 || 16+4*double > len(body) {
		return nil, malformed("cmap format 4 segment count")
	}
	segments := double / 2
	ends := body[14:]
	starts := body[16+double:]
	deltas := body[16+2*double:]
	offsetsAt := 16 + 3*double
	glyphsAt := offsetsAt + double
	previous := -1
	for i := range segments {
		start, end := int(be16(starts[2*i:])), int(be16(ends[2*i:]))
		if start > end || start <= previous {
			return nil, malformed("cmap format 4 segments out of order")
		}
		previous = end
		if rangeOffset := int(be16(body[offsetsAt+2*i:])); rangeOffset != 0 {
			// Real TrueType fonts occasionally write 0xffff in the terminating
			// 0xffff..0xffff sentinel segment's idRangeOffset instead of 0.
			if start == 0xffff && end == 0xffff && rangeOffset == 0xffff {
				continue
			}
			firstAt := offsetsAt + 2*i + rangeOffset
			lastEnd := firstAt + 2*(end-start) + 2
			if firstAt < glyphsAt || lastEnd > len(body) {
				return nil, malformed("cmap format 4 glyph index outside the subtable")
			}
		}
	}
	return func(code uint32) (uint32, error) {
		if code > 0xffff {
			return 0, nil
		}
		c := uint16(code)
		i := sort.Search(segments, func(i int) bool { return be16(ends[2*i:]) >= c })
		if i == segments || be16(starts[2*i:]) > c {
			return 0, nil
		}
		delta := be16(deltas[2*i:])
		rangeOffset := int(be16(body[offsetsAt+2*i:]))
		if rangeOffset == 0 {
			return uint32(c + delta), nil
		}
		// The offset counts from its own position in the idRangeOffset array.
		at := offsetsAt + 2*i + rangeOffset + 2*int(c-be16(starts[2*i:]))
		if at < glyphsAt || at+2 > len(body) {
			return 0, malformed("cmap format 4 glyph index outside the subtable")
		}
		glyph := be16(body[at:])
		if glyph == 0 {
			return 0, nil
		}
		return uint32(glyph + delta), nil
	}, nil
}

func readFormat6(body []byte) (func(uint32) (uint32, error), error) {
	if len(body) < 10 {
		return nil, malformed("cmap format 6 truncated")
	}
	body = declared(body, uint64(be16(body[2:])))
	if len(body) < 10 {
		return nil, malformed("cmap format 6 truncated")
	}
	first, count := uint32(be16(body[6:])), uint32(be16(body[8:]))
	if 10+2*int(count) > len(body) {
		return nil, malformed("cmap format 6 truncated")
	}
	return func(code uint32) (uint32, error) {
		if code < first || code-first >= count {
			return 0, nil
		}
		return uint32(be16(body[10+2*(code-first):])), nil
	}, nil
}

func readFormat12(body []byte) (func(uint32) (uint32, error), error) {
	if len(body) < 16 {
		return nil, malformed("cmap format 12 truncated")
	}
	body = declared(body, uint64(be32(body[4:])))
	if len(body) < 16 {
		return nil, malformed("cmap format 12 truncated")
	}
	count := uint64(be32(body[12:]))
	if count > uint64(len(body)-16)/12 {
		return nil, malformed("cmap format 12 truncated")
	}
	groups := body[16:]
	for i := range int(count) {
		start, end := be32(groups[12*i:]), be32(groups[12*i+4:])
		if start > end || (i > 0 && start <= be32(groups[12*i-8:])) {
			return nil, malformed("cmap format 12 groups out of order")
		}
		startGlyph := be32(groups[12*i+8:])
		if uint64(startGlyph)+uint64(end-start) > math.MaxUint32 {
			return nil, malformed("cmap format 12 glyph id overflows")
		}
	}
	return func(code uint32) (uint32, error) {
		i := sort.Search(int(count), func(i int) bool { return be32(groups[12*i+4:]) >= code })
		if i == int(count) || be32(groups[12*i:]) > code {
			return 0, nil
		}
		glyph := uint64(be32(groups[12*i+8:])) + uint64(code-be32(groups[12*i:]))
		if glyph > 0xffffffff {
			return 0, malformed("cmap format 12 glyph id overflows")
		}
		return uint32(glyph), nil
	}, nil
}

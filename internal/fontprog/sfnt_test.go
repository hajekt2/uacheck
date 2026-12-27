package fontprog

import (
	"slices"
	"sync"
	"testing"
)

func testSFNT() []byte {
	return sfnt("\x00\x01\x00\x00",
		"head", headTable(2048),
		"maxp", maxpTable(5),
		"hhea", hheaTable(3),
		"hmtx", join(u16(1024, 0, 512, 0, 2048, 0), u16(7, 7)),
		"post", join(postHeader(0x20000), u16(5, 0, 3, 258, 259, 36), pascal("alpha", "beta")),
		"cmap", cmapTable(
			encodingRecord{1, 0, format0(map[int]byte{65: 4, 66: 1})},
			encodingRecord{3, 1, format4([]int{3, 0, 4},
				[4]int{32, 33, -31, 0}, // by delta: 32 to 1, 33 to 2
				[4]int{65, 67, 0, 4},   // through the glyph array
				[4]int{0xffff, 0xffff, 1, 0})},
			encodingRecord{3, 0, format6(0xf020, 1, 2)},
			encodingRecord{3, 10, format12([3]int{65, 66, 2}, [3]int{0x1f600, 0x1f600, 4})},
		),
	)
}

func TestSFNTMetricsAndNames(t *testing.T) {
	f, err := ParseSFNT(testSFNT())
	if err != nil {
		t.Fatal(err)
	}
	if n, err := f.GlyphCount(); n != 5 || err != nil {
		t.Errorf("GlyphCount = %d, %v", n, err)
	}
	if units, err := f.UnitsPerEm(); units != 2048 || err != nil {
		t.Errorf("UnitsPerEm = %d, %v", units, err)
	}
	if !f.HasTable("hmtx") || f.HasTable("glyf") {
		t.Error("HasTable")
	}
	for _, c := range []struct {
		gid               uint32
		advance, width    float64
		name              string
		has, notdefWanted bool
	}{
		{0, 1024, 500, ".notdef", true, true},
		{1, 512, 250, "space", true, false},
		{2, 2048, 1000, "alpha", true, false},
		{3, 2048, 1000, "beta", true, false}, // shares the last full record
		{4, 2048, 1000, "A", true, false},
	} {
		has, err := f.HasGlyph(c.gid)
		if has != c.has || err != nil || f.IsNotdef(c.gid) != c.notdefWanted {
			t.Errorf("glyph %d: has %v, %v", c.gid, has, err)
		}
		if got, err := f.Advance(c.gid); got != c.advance || err != nil {
			t.Errorf("Advance(%d) = %v, %v", c.gid, got, err)
		}
		if got, err := f.Width1000(c.gid); got != c.width || err != nil {
			t.Errorf("Width1000(%d) = %v, %v", c.gid, got, err)
		}
		if got, err := f.GlyphName(c.gid); got != c.name || err != nil {
			t.Errorf("GlyphName(%d) = %q, %v", c.gid, got, err)
		}
	}
	if has, err := f.HasGlyph(5); has || err != nil {
		t.Errorf("HasGlyph(5) = %v, %v", has, err)
	}
	_, err = f.Advance(5)
	wantKind(t, err, ErrAbsent)
	_, err = f.GlyphName(5)
	wantKind(t, err, ErrAbsent)
}

// Run with -race: the first use of each lazily read part may come from any
// goroutine.
func TestConcurrentUse(t *testing.T) {
	f, err := ParseSFNT(testSFNT())
	if err != nil {
		t.Fatal(err)
	}
	cid, err := ParseCFF(cidKeyed([]byte{0, 0, 0, 1, 1}, nil, nil).build())
	if err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			if _, err := f.Width1000(1); err != nil {
				t.Error(err)
			}
			if _, err := f.GlyphName(2); err != nil {
				t.Error(err)
			}
			subtables, err := f.CMap()
			if err != nil {
				t.Error(err)
				return
			}
			if _, err := subtables[1].Glyph(32); err != nil {
				t.Error(err)
			}
			if _, err := cid.Width1000(3); err != nil {
				t.Error(err)
			}
			if _, err := cid.GIDForCID(700); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
}

func TestCMapLookup(t *testing.T) {
	f, err := ParseSFNT(testSFNT())
	if err != nil {
		t.Fatal(err)
	}
	subtables, err := f.CMap()
	if err != nil || len(subtables) != 4 {
		t.Fatalf("CMap = %d, %v", len(subtables), err)
	}
	for i, c := range []struct {
		platform, encoding uint16
		format             int
		glyphs             map[uint32]uint32
	}{
		{1, 0, 0, map[uint32]uint32{65: 4, 66: 1, 67: 0, 300: 0}},
		{3, 1, 4, map[uint32]uint32{31: 0, 32: 1, 33: 2, 34: 0, 65: 3, 66: 0, 67: 4, 68: 0, 0xffff: 0, 0x10041: 0}},
		{3, 0, 6, map[uint32]uint32{0xf01f: 0, 0xf020: 1, 0xf021: 2, 0xf022: 0}},
		{3, 10, 12, map[uint32]uint32{64: 0, 65: 2, 66: 3, 67: 0, 0x1f600: 4, 0x1f601: 0}},
	} {
		s := subtables[i]
		if format, err := s.Format(); s.Platform != c.platform || s.Encoding != c.encoding || format != c.format || err != nil {
			t.Errorf("subtable %d = (%d,%d) format %d, %v", i, s.Platform, s.Encoding, format, err)
		}
		for code, want := range c.glyphs {
			if got, err := s.Glyph(code); got != want || err != nil {
				t.Errorf("format %d: Glyph(%#x) = %d, %v; want %d", c.format, code, got, err, want)
			}
		}
	}
}

func TestCMapDamage(t *testing.T) {
	outside := cmapTable(encodingRecord{3, 1, nil}, encodingRecord{1, 0, format0(nil)})
	copy(outside[8:], u32(1<<20))
	for _, c := range []struct {
		name string
		cmap []byte
		want error
	}{
		{"offset outside the table", outside, ErrMalformed},
		{"unread format", cmapTable(encodingRecord{3, 1, u16(2, 6, 0)}), ErrUnsupported},
		{"format 0 short", cmapTable(encodingRecord{1, 0, u16(0, 6, 0)}), ErrMalformed},
		{"format 4 overlap", cmapTable(encodingRecord{3, 1, format4(nil, [4]int{10, 20, 0, 0}, [4]int{15, 30, 0, 0})}), ErrMalformed},
		{"format 4 index outside", cmapTable(encodingRecord{3, 1, format4(nil, [4]int{65, 65, 0, 40})}), ErrMalformed},
		{"format 6 short", cmapTable(encodingRecord{3, 0, u16(6, 10, 0, 0, 9)}), ErrMalformed},
		{"format 12 order", cmapTable(encodingRecord{3, 10, format12([3]int{65, 70, 1}, [3]int{60, 61, 1})}), ErrMalformed},
		{"format 12 count", cmapTable(encodingRecord{3, 10, join(u16(12, 0), u32(16, 0, 1000))}), ErrMalformed},
	} {
		f, err := ParseSFNT(sfnt("true", "cmap", c.cmap))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		subtables, err := f.CMap()
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		_, err = subtables[0].Glyph(65)
		if err == nil {
			t.Errorf("%s: no error", c.name)
			continue
		}
		wantKind(t, err, c.want)
	}
}

func TestPostFormats(t *testing.T) {
	for _, c := range []struct {
		name string
		post []byte
		gid  uint32
		want string
		kind error
	}{
		{"format 1", postHeader(0x10000), 3, "space", nil},
		{"format 1 last", postHeader(0x10000), 257, "dcroat", nil},
		{"format 1 past the set", postHeader(0x10000), 258, "", ErrAbsent},
		{"format 2 short list", join(postHeader(0x20000), u16(1, 0)), 1, "", ErrAbsent},
		{"format 2 cut name", join(postHeader(0x20000), u16(1, 258), []byte{9, 'a'}), 0, "", ErrMalformed},
		{"format 2 reserved", join(postHeader(0x20000), u16(1, 40000)), 0, "", ErrMalformed},
		{"format 2.5", postHeader(0x25000), 0, "", ErrUnsupported},
		{"format 3", postHeader(0x30000), 0, "", ErrAbsent},
		{"truncated", u32(0x20000), 0, "", ErrMalformed},
		{"no table", nil, 0, "", ErrAbsent},
	} {
		tables := []any{"maxp", maxpTable(300)}
		if c.post != nil {
			tables = append(tables, "post", c.post)
		}
		f, err := ParseSFNT(sfnt("true", tables...))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		got, err := f.GlyphName(c.gid)
		if got != c.want {
			t.Errorf("%s: name = %q", c.name, got)
		}
		if c.kind == nil && err != nil {
			t.Errorf("%s: %v", c.name, err)
		} else if c.kind != nil {
			wantKind(t, err, c.kind)
		}
	}
}

func TestSFNTRejected(t *testing.T) {
	for _, c := range []struct {
		name string
		data []byte
		want error
	}{
		{"empty", nil, ErrMalformed},
		{"short", []byte("OTTO"), ErrMalformed},
		{"unknown version", sfnt("nope", "head", headTable(1000)), ErrMalformed},
		{"collection", sfnt("ttcf", "head", headTable(1000)), ErrUnsupported},
		{"no tables", sfnt("true"), ErrMalformed},
		{"directory cut", sfnt("true", "head", headTable(1000))[:20], ErrMalformed},
		{"repeated table", sfnt("true", "head", headTable(1000), "head", headTable(1000)), ErrMalformed},
		{"too many tables", join([]byte("true"), u16(1000, 0, 0, 0)), ErrLimit},
		{"too large", make([]byte, MaxProgramBytes+1), ErrLimit},
	} {
		_, err := ParseSFNT(c.data)
		if err == nil {
			t.Errorf("%s: accepted", c.name)
			continue
		}
		wantKind(t, err, c.want)
	}
}

func TestSFNTMissingAndDamagedTables(t *testing.T) {
	empty, err := ParseSFNT(sfnt("true", "name", u16(0)))
	if err != nil {
		t.Fatal(err)
	}
	_, err = empty.GlyphCount()
	wantKind(t, err, ErrMalformed)
	_, err = empty.HasGlyph(0)
	wantKind(t, err, ErrMalformed)
	_, err = empty.UnitsPerEm()
	wantKind(t, err, ErrMalformed)
	_, err = empty.Advance(0)
	wantKind(t, err, ErrMalformed)
	_, err = empty.CMap()
	wantKind(t, err, ErrAbsent)
	_, err = empty.CFF()
	wantKind(t, err, ErrAbsent)

	damaged, err := ParseSFNT(sfnt("true",
		"head", headTable(0), "maxp", maxpTable(2), "hhea", hheaTable(2), "hmtx", u16(1, 0), "cmap", u16(0, 1)))
	if err != nil {
		t.Fatal(err)
	}
	_, err = damaged.UnitsPerEm()
	wantKind(t, err, ErrMalformed)
	_, err = damaged.Advance(0)
	wantKind(t, err, ErrMalformed)
	_, err = damaged.CMap()
	wantKind(t, err, ErrMalformed)

	outside := sfnt("true", "maxp", maxpTable(1))
	copy(outside[24:], u32(1000)) // the table length runs past the data
	_, err = ParseSFNT(outside)
	wantKind(t, err, ErrMalformed)

	// 00 01 00 00 00 01 + 22xFF: valid header/numTables=1 but table record offset+length out of bounds.
	ffGarbage := append([]byte{0x00, 0x01, 0x00, 0x00, 0x00, 0x01}, slices.Repeat([]byte{0xFF}, 22)...)
	_, err = ParseSFNT(ffGarbage)
	wantKind(t, err, ErrMalformed)

	// ValidateEmbedded requires head, maxp, hhea, hmtx for TrueType, and CFF for OTTO.
	validSFNT, err := ParseSFNT(testSFNT())
	if err != nil {
		t.Fatal(err)
	}
	if err := validSFNT.ValidateEmbedded(); err != nil {
		t.Errorf("valid SFNT ValidateEmbedded: %v", err)
	}
	// Per ISO 32000-1 Table 126, an OTTO OpenType CFF program with only CFF and
	// cmap (without TrueType head/maxp/hhea/hmtx tables) is valid.
	cffProg := cffSpec{charStrings: [][]byte{cs(endchar), cs(600, endchar)}}.build()
	ottoCFFOnly, err := ParseSFNT(sfnt("OTTO", "CFF ", cffProg, "cmap", cmapTable(encodingRecord{3, 1, format0(map[int]byte{65: 1})})))
	if err != nil {
		t.Fatal(err)
	}
	if err := ottoCFFOnly.ValidateEmbedded(); err != nil {
		t.Errorf("OTTO CFF+cmap-only ValidateEmbedded: %v", err)
	}
	for _, tc := range []struct {
		name string
		data []byte
		want error
	}{
		{"missing maxp/hhea/hmtx", sfnt("\x00\x01\x00\x00", "head", headTable(1000)), ErrMalformed},
		{"OTTO missing CFF", sfnt("OTTO", "head", headTable(1000), "maxp", maxpTable(2), "hhea", hheaTable(1), "hmtx", u16(500, 0)), ErrMalformed},
		{"OTTO with CFF2", sfnt("OTTO", "CFF2", []byte{2, 0, 5, 0, 0}), ErrUnsupported},
	} {
		f, err := ParseSFNT(tc.data)
		if err != nil {
			t.Fatalf("%s: ParseSFNT: %v", tc.name, err)
		}
		wantKind(t, f.ValidateEmbedded(), tc.want)
	}
}

func TestWidthOverflow(t *testing.T) {
	huge := join([]byte{30, 0x1b, 0x30, 0x7f}) // 1E307
	program := cffSpec{charStrings: [][]byte{cs(600, endchar)}, top: entry(opFontMatrix, matrixOperands(huge))}.build()
	f, err := ParseCFF(program)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.Width1000(0)
	wantKind(t, err, ErrMalformed)
}

func TestOpenTypeCFF(t *testing.T) {
	program := cffSpec{charStrings: [][]byte{cs(endchar), cs(600, endchar)}}.build()
	f, err := ParseSFNT(sfnt("OTTO", "maxp", maxpTable(2), "CFF ", program))
	if err != nil {
		t.Fatal(err)
	}
	if !f.IsOTTO() {
		t.Error("expected IsOTTO() true")
	}
	table, err := f.CFF()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := table.Width1000(1); got != 600 || err != nil {
		t.Errorf("Width1000 = %v, %v", got, err)
	}
	if err := f.CheckGlyphOutline(1); err != nil {
		t.Errorf("CheckGlyphOutline(1) on OTTO = %v", err)
	}
	wantKind(t, f.CheckGlyphOutline(2), ErrAbsent)
}

func TestCMapValidate(t *testing.T) {
	// Directory-overlap test whose bytes at offset 12 (< dirEnd=20) form a valid
	// format-6 subtable (format=6, length=12, language=0, firstCode=0, count=1, gid=1).
	// This specifically proves readCMap enforces offset >= dirEnd.
	dirOverlapValidFmt6 := join(u16(0, 2), u16(3, 1), u32(12), u16(6, 12), u32(0), u16(1, 1))
	// Format 4: segment 0 has idRangeOffset=2 pointing into segment 1's idRangeOffset slot.
	fmt4PointIntoOffsets := format4([]int{1, 2}, [4]int{65, 65, 0, 2}, [4]int{0xffff, 0xffff, 1, 0})
	// Format 4: idRangeOffset points past end of subtable (missing glyphIdArray).
	fmt4MissingGlyphArray := format4(nil, [4]int{65, 66, 0, 4}, [4]int{0xffff, 0xffff, 1, 0})
	// Format 12: startGlyphID + (end - start) overflows uint32.
	fmt12GIDOverflow := join(u16(12, 0), u32(28, 0, 1), u32(65, 70, 0xfffffffd))
	// Format 2: valid 526-byte subtable (518-byte header + one 8-byte subheader).
	fmt2Valid := join(u16(2, 526, 0), make([]byte, 512), make([]byte, 8))
	// Format 2: 518-byte header missing even one 8-byte subheader.
	fmt2NoSubheader := join(u16(2, 518, 0), make([]byte, 512))
	// Format 2: subHeaderKeys[0] points past the subtable length.
	fmt2BadSubheaderKey := join(u16(2, 526, 0), u16(8), make([]byte, 510), make([]byte, 8))
	// Format 14: valid 1-record subtable with defaultUVSOffset pointing to a 1-range table.
	fmt14ValidWithUVS := join(u16(14), u32(29, 1), []byte{0x00, 0xFE, 0x00}, u32(21, 0), u32(1), []byte{0x00, 0x00, 0x41, 0x00})
	// Format 14: defaultUVSOffset points past the subtable length.
	fmt14UVSOOB := join(u16(14), u32(21, 1), []byte{0x00, 0xFE, 0x00}, u32(99, 0))
	// Format 14: nonDefaultUVSOffset points inside the varSelectorRecords array.
	fmt14UVSOverlap := join(u16(14), u32(25, 1), []byte{0x00, 0xFE, 0x00}, u32(0, 10), u32(0))
	// Format 14: defaultUVS table claims more ranges than fit in the subtable.
	fmt14UVSTruncated := join(u16(14), u32(25, 1), []byte{0x00, 0xFE, 0x00}, u32(21, 0), u32(5))

	for _, tc := range []struct {
		name      string
		cmap      []byte
		subtables int
		want      error
	}{
		{"valid format 4", cmapTable(encodingRecord{3, 1, format4(nil, [4]int{65, 65, -64, 0}, [4]int{0xffff, 0xffff, 1, 0})}), 1, nil},
		{"valid format 4 with 0xffff sentinel idRangeOffset", cmapTable(encodingRecord{3, 1, format4(nil, [4]int{65, 65, -64, 0}, [4]int{0xffff, 0xffff, 1, 0xffff})}), 1, nil},
		{"bare 00 04 truncated", cmapTable(encodingRecord{3, 1, u16(4)}), 1, ErrMalformed},
		{"directory overlapping offset into valid format 6", dirOverlapValidFmt6, 2, ErrMalformed},
		{"format 4 missing glyphIdArray", cmapTable(encodingRecord{3, 1, fmt4MissingGlyphArray}), 1, ErrMalformed},
		{"format 4 idRangeOffset into offset array", cmapTable(encodingRecord{3, 1, fmt4PointIntoOffsets}), 1, ErrMalformed},
		{"format 12 glyph id overflow", cmapTable(encodingRecord{3, 10, fmt12GIDOverflow}), 1, ErrMalformed},
		{"valid format 2 with subheader", cmapTable(encodingRecord{3, 1, fmt2Valid}), 1, nil},
		{"format 2 missing subheader", cmapTable(encodingRecord{3, 1, fmt2NoSubheader}), 1, ErrMalformed},
		{"format 2 subheader key out of bounds", cmapTable(encodingRecord{3, 1, fmt2BadSubheaderKey}), 1, ErrMalformed},
		{"truncated format 2", cmapTable(encodingRecord{3, 1, u16(2, 6, 0)}), 1, ErrMalformed},
		{"valid format 14 empty", cmapTable(encodingRecord{0, 5, join(u16(14), u32(10, 0))}), 1, nil},
		{"valid format 14 with UVS", cmapTable(encodingRecord{0, 5, fmt14ValidWithUVS}), 1, nil},
		{"truncated format 14", cmapTable(encodingRecord{0, 5, join(u16(14), u32(10, 5))}), 1, ErrMalformed},
		{"format 14 UVS offset out of bounds", cmapTable(encodingRecord{0, 5, fmt14UVSOOB}), 1, ErrMalformed},
		{"format 14 UVS offset overlaps records", cmapTable(encodingRecord{0, 5, fmt14UVSOverlap}), 1, ErrMalformed},
		{"format 14 UVS table truncated", cmapTable(encodingRecord{0, 5, fmt14UVSTruncated}), 1, ErrMalformed},
		{"unknown format 99", cmapTable(encodingRecord{3, 1, u16(99, 10, 0, 0, 0)}), 1, ErrMalformed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := ParseSFNT(sfnt("\x00\x01\x00\x00", "cmap", tc.cmap))
			if err != nil {
				t.Fatal(err)
			}
			subs, err := f.CMap()
			if err != nil || len(subs) != tc.subtables {
				t.Fatalf("CMap = %d, %v", len(subs), err)
			}
			got := subs[0].Validate()
			if tc.want == nil {
				if got != nil {
					t.Fatalf("Validate() = %v, want nil", got)
				}
			} else {
				wantKind(t, got, tc.want)
			}
		})
	}
}

func TestCheckGlyphOutline(t *testing.T) {
	headLong := headTable(1000)
	headLong[51] = 1
	for _, tc := range []struct {
		name string
		data []byte
		gid  uint32
		want error
	}{
		{
			"short loca empty and non-empty",
			sfnt("\x00\x01\x00\x00", "head", headTable(1000), "maxp", maxpTable(3), "loca", u16(0, 0, 0, 4), "glyf", make([]byte, 8)),
			2, nil,
		},
		{
			"long loca empty space glyph",
			sfnt("\x00\x01\x00\x00", "head", headLong, "maxp", maxpTable(2), "loca", u32(0, 0, 0), "glyf", []byte{}),
			1, nil,
		},
		{
			"missing glyf",
			sfnt("\x00\x01\x00\x00", "head", headTable(1000), "maxp", maxpTable(2), "loca", u16(0, 0, 0)),
			1, ErrMalformed,
		},
		{
			"loca too short for gid",
			sfnt("\x00\x01\x00\x00", "head", headTable(1000), "maxp", maxpTable(3), "loca", u16(0, 0), "glyf", make([]byte, 8)),
			2, ErrMalformed,
		},
		{
			"glyf bounds exceed table",
			sfnt("\x00\x01\x00\x00", "head", headLong, "maxp", maxpTable(2), "loca", u32(0, 0, 20), "glyf", make([]byte, 8)),
			1, ErrMalformed,
		},
		{
			"loca inverted start > end",
			sfnt("\x00\x01\x00\x00", "head", headLong, "maxp", maxpTable(2), "loca", u32(0, 8, 4), "glyf", make([]byte, 8)),
			1, ErrMalformed,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := ParseSFNT(tc.data)
			if err != nil {
				t.Fatal(err)
			}
			got := f.CheckGlyphOutline(tc.gid)
			if tc.want == nil {
				if got != nil {
					t.Fatalf("CheckGlyphOutline(%d) = %v, want nil", tc.gid, got)
				}
			} else {
				wantKind(t, got, tc.want)
			}
		})
	}
}

package fontprog

import "testing"

// The targets call every accessor: none may panic, and every error must be one
// of the declared kinds.

const fuzzGlyphs = 64

func FuzzSFNT(f *testing.F) {
	f.Add(testSFNT())
	f.Add(sfnt("OTTO", "maxp", maxpTable(10), "CFF ", nameKeyed().build()))
	f.Add(sfnt("true", "maxp", maxpTable(300), "post", postHeader(0x10000)))
	f.Fuzz(func(t *testing.T, data []byte) {
		font, err := ParseSFNT(data)
		checkKind(t, err)
		if err != nil {
			return
		}
		_, err = font.GlyphCount()
		checkKind(t, err)
		_, err = font.UnitsPerEm()
		checkKind(t, err)
		for gid := range uint32(fuzzGlyphs) {
			_, err = font.HasGlyph(gid)
			checkKind(t, err)
			_, err = font.Width1000(gid)
			checkKind(t, err)
			_, err = font.GlyphName(gid)
			checkKind(t, err)
		}
		subtables, err := font.CMap()
		checkKind(t, err)
		for _, s := range subtables {
			_, err = s.Format()
			checkKind(t, err)
			for _, code := range []uint32{0, 32, 65, 255, 0xf041, 0xffff, 0x1f600, 0xffffffff} {
				_, err = s.Glyph(code)
				checkKind(t, err)
			}
		}
		if table, err := font.CFF(); err != nil {
			checkKind(t, err)
		} else {
			exerciseCFF(t, table)
		}
	})
}

func exerciseCFF(t *testing.T, font *CFF) {
	_, err := font.BuiltinEncoding()
	checkKind(t, err)
	names, err := font.GlyphNames()
	checkKind(t, err)
	for _, name := range names[:min(len(names), fuzzGlyphs)] {
		_, err = font.GIDForName(name)
		checkKind(t, err)
	}
	cids, err := font.CIDs()
	checkKind(t, err)
	for _, cid := range cids[:min(len(cids), fuzzGlyphs)] {
		_, err = font.GIDForCID(cid)
		checkKind(t, err)
	}
	for gid := range uint32(min(font.GlyphCount(), fuzzGlyphs)) {
		_, err = font.GlyphName(gid)
		checkKind(t, err)
		_, err = font.CID(gid)
		checkKind(t, err)
		_, err = font.Width1000(gid)
		checkKind(t, err)
	}
}

func FuzzCFF(f *testing.F) {
	f.Add(nameKeyed().build())
	f.Add(cidKeyed([]byte{0, 0, 0, 1, 1}, matrixOperands(milli), matrixOperands(half)).build())
	f.Add(cidKeyed(join([]byte{3}, u16(2, 0), []byte{0}, u16(2), []byte{1}, u16(4)), nil, nil).build())
	f.Add(cffSpec{charStrings: [][]byte{cs(endchar), cs(endchar)}, encoding: []byte{0x81, 1, 40, 0, 1, 99, 0, 34}}.build())
	f.Fuzz(func(t *testing.T, data []byte) {
		font, err := ParseCFF(data)
		checkKind(t, err)
		if err != nil {
			return
		}
		exerciseCFF(t, font)
	})
}

func FuzzType1(f *testing.F) {
	none := -1
	f.Add(type1Spec{glyphs: testGlyphs()}.build())
	f.Add(type1Spec{glyphs: testGlyphs(), hex: true, subrs: [][]byte{{11}}}.build())
	f.Add(type1Spec{glyphs: testGlyphs(), lenIV: &none, rd: "-|", nd: "|-"}.build())
	// The private part is encrypted, so mutate its plain text as well.
	f.Add([]byte("XXXX/lenIV 0 def /Subrs 1 array dup 0 1 RD x NP ND /CharStrings 1 dict dup begin /a 1 RD x ND end"))
	f.Add([]byte("%!\n/FontMatrix [1 0 0 1 0 0] /Encoding 256 array 0 1 255 {1 index exch /.notdef put} for dup 1 /a put def"))
	f.Fuzz(func(t *testing.T, data []byte) {
		exerciseType1(t, data)
		exerciseType1(t, join([]byte(plainHeader+"\n"), encrypt(data, 55665)))
	})
}

func exerciseType1(t *testing.T, data []byte) {
	font, err := ParseType1(data)
	checkKind(t, err)
	if err != nil {
		return
	}
	_, err = font.FontMatrix()
	checkKind(t, err)
	_, err = font.BuiltinEncoding()
	checkKind(t, err)
	names, err := font.GlyphNames()
	checkKind(t, err)
	for _, name := range names[:min(len(names), fuzzGlyphs)] {
		_, err = font.HasGlyph(name)
		checkKind(t, err)
		_, err = font.Width1000(name)
		checkKind(t, err)
	}
}

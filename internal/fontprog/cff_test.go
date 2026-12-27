package fontprog

import (
	"runtime"
	"slices"
	"strings"
	"testing"
)

func nameKeyed() cffSpec {
	return cffSpec{
		charStrings: [][]byte{
			cs(endchar),                       // default width
			cs(100, endchar),                  // explicit
			cs(110, 10, 20, rmoveto, endchar), // before rmoveto
			cs(120, 10, hmoveto, endchar),     // before hmoveto
			cs(10, vmoveto, endchar),          // none
			cs(130, 1, 2, hstem, endchar),     // before a stem
			cs(140, hintmask, endchar),        // before a mask
			cs(0, call(-107)),                 // ends in a local subroutine
			cs(call(-107, gsubr), endchar),    // through a global subroutine
			cs(150, 1, 2, 3, 4, endchar),      // accented form
		},
		// Glyphs 1 to 9: space, exclam, two strings of our own, then more.
		charset: join([]byte{0}, u16(1, 2, 391, 392, 34, 35, 36, 37, 38)),
		strings: []string{"custom", "other"},
		global:  [][]byte{cs(170, ret)},
		private: privateSpec{defaultWidth: 500, nominalWidth: 200, subrs: [][]byte{cs(endchar, ret)}},
	}
}

// call pushes a biased subroutine number and calls it, locally unless the global
// operator is given.
func call(number int, op ...[]byte) []byte {
	operator := callsubr
	if len(op) > 0 {
		operator = op[0]
	}
	return join(cs(number), operator)
}

func TestCFFNameKeyed(t *testing.T) {
	f, err := ParseCFF(nameKeyed().build())
	if err != nil {
		t.Fatal(err)
	}
	if f.IsCID() || f.GlyphCount() != 10 || !f.HasGlyph(9) || f.HasGlyph(10) || !f.IsNotdef(0) {
		t.Fatalf("shape: cid %v, count %d", f.IsCID(), f.GlyphCount())
	}
	names := []string{".notdef", "space", "exclam", "custom", "other", "A", "B", "C", "D", "E"}
	if got, err := f.GlyphNames(); !slices.Equal(got, names) || err != nil {
		t.Errorf("GlyphNames = %q, %v", got, err)
	}
	for gid, name := range names {
		if got, err := f.GlyphName(uint32(gid)); got != name || err != nil {
			t.Errorf("GlyphName(%d) = %q, %v", gid, got, err)
		}
		if got, err := f.GIDForName(name); got != uint32(gid) || err != nil {
			t.Errorf("GIDForName(%q) = %d, %v", name, got, err)
		}
	}
	// Glyph 7 leaves a zero width below the number of the subroutine that ends it.
	for gid, want := range []float64{500, 300, 310, 320, 500, 330, 340, 200, 370, 350} {
		if got, err := f.Advance(uint32(gid)); got != want || err != nil {
			t.Errorf("Advance(%d) = %v, %v; want %v", gid, got, err, want)
		}
		if got, err := f.Width1000(uint32(gid)); got != want || err != nil {
			t.Errorf("Width1000(%d) = %v, %v", gid, got, err)
		}
	}
	_, err = f.GIDForName("missing")
	wantKind(t, err, ErrAbsent)
	_, err = f.Advance(10)
	wantKind(t, err, ErrAbsent)
	_, err = f.GlyphName(10)
	wantKind(t, err, ErrAbsent)
	_, err = f.CIDs()
	wantKind(t, err, ErrAbsent)
	_, err = f.CID(0)
	wantKind(t, err, ErrAbsent)
	_, err = f.GIDForCID(0)
	wantKind(t, err, ErrAbsent)
	if m, err := f.FontMatrix(0); m != (Matrix{0.001, 0, 0, 0.001, 0, 0}) || err != nil {
		t.Errorf("FontMatrix = %v, %v", m, err)
	}
}

func TestCFFCharsets(t *testing.T) {
	glyphs := [][]byte{cs(endchar), cs(endchar), cs(endchar), cs(endchar)}
	for _, c := range []struct {
		name    string
		charset []byte
		want    []string
		kind    error
	}{
		{"ISOAdobe", nil, []string{".notdef", "space", "exclam", "quotedbl"}, nil},
		{"format 1", join([]byte{1}, u16(34), []byte{2}), []string{".notdef", "A", "B", "C"}, nil},
		{"format 2", join([]byte{2}, u16(66, 2)), []string{".notdef", "a", "b", "c"}, nil},
		{"range too long", join([]byte{1}, u16(34), []byte{9}), nil, ErrMalformed},
		{"unknown format", []byte{7}, nil, ErrMalformed},
		{"string outside", join([]byte{0}, u16(999, 999, 999)), nil, ErrMalformed},
	} {
		f, err := ParseCFF(cffSpec{charStrings: glyphs, charset: c.charset}.build())
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		got, err := f.GlyphNames()
		if c.kind != nil {
			if err == nil {
				t.Errorf("%s: accepted %q", c.name, got)
			} else {
				wantKind(t, err, c.kind)
			}
			continue
		}
		if !slices.Equal(got, c.want) || err != nil {
			t.Errorf("%s: %q, %v", c.name, got, err)
		}
	}
	expert, err := ParseCFF(cffSpec{charStrings: glyphs, top: entry(opCharset, num(1))}.build())
	if err != nil {
		t.Fatal(err)
	}
	_, err = expert.GlyphNames()
	wantKind(t, err, ErrUnsupported)
	outside, err := ParseCFF(cffSpec{charStrings: glyphs, top: entry(opCharset, num(1<<20))}.build())
	if err != nil {
		t.Fatal(err)
	}
	_, err = outside.GlyphNames()
	wantKind(t, err, ErrMalformed)
}

// sharedName builds a font whose glyphs after .notdef all carry one custom name.
func sharedName(glyphs, length int) []byte {
	return cffSpec{
		charStrings: make([][]byte, glyphs),
		charset:     join([]byte{0}, u16(slices.Repeat([]int{391}, glyphs-1)...)),
		strings:     []string{strings.Repeat("n", length)},
	}.build()
}

func TestCFFSharedNameAllocation(t *testing.T) {
	const glyphs = 60000
	f, err := ParseCFF(sharedName(glyphs, maxNameBytes))
	if err != nil {
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	names, err := f.GlyphNames()
	runtime.ReadMemStats(&after)
	if len(names) != glyphs || err != nil {
		t.Fatalf("GlyphNames = %d, %v", len(names), err)
	}
	// Two slices of string headers and the charset; a copy per glyph is 7 MB more.
	if got := after.TotalAlloc - before.TotalAlloc; got > 3<<20 {
		t.Errorf("GlyphNames allocated %d bytes", got)
	}
}

func TestCFFNameLimit(t *testing.T) {
	longest, err := ParseCFF(sharedName(2, 127))
	if err != nil {
		t.Fatal(err)
	}
	if name, err := longest.GlyphName(1); len(name) != 127 || err != nil {
		t.Errorf("GlyphName = %d bytes, %v", len(name), err)
	}
	over, err := ParseCFF(sharedName(2, 128))
	if err != nil {
		t.Fatal(err)
	}
	_, err = over.GlyphName(1)
	wantKind(t, err, ErrLimit)
	_, err = over.GlyphNames()
	wantKind(t, err, ErrLimit)
	_, err = over.GIDForName(".notdef")
	wantKind(t, err, ErrLimit)
}

func cidKeyed(fdSelect []byte, topMatrix, fdMatrix []byte) cffSpec {
	s := cffSpec{
		cid:         true,
		charStrings: [][]byte{cs(endchar), cs(10, endchar), cs(endchar), cs(20, endchar)},
		charset:     join([]byte{0}, u16(5, 9, 700)),
		strings:     []string{"Adobe", "Identity"},
		fdSelect:    fdSelect,
		fonts: []fontDictSpec{
			{private: privateSpec{defaultWidth: 1000, nominalWidth: 100}},
			{matrix: fdMatrix, private: privateSpec{defaultWidth: 250, nominalWidth: 300}},
		},
	}
	if topMatrix != nil {
		s.top = entry(opFontMatrix, topMatrix)
	}
	return s
}

// real encodes 0.001 and 0.5 as packed decimals.
var (
	milli = []byte{30, 0x0a, 0x00, 0x1f}
	half  = []byte{30, 0x0a, 0x5f}
)

func matrixOperands(a []byte) []byte { return join(a, num(0), num(0), a, num(0), num(0)) }

func TestCFFCIDKeyed(t *testing.T) {
	format0 := []byte{0, 0, 0, 1, 1}
	format3 := join([]byte{3}, u16(2, 0), []byte{0}, u16(2), []byte{1}, u16(4))
	for name, fdSelect := range map[string][]byte{"format 0": format0, "format 3": format3} {
		f, err := ParseCFF(cidKeyed(fdSelect, nil, nil).build())
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !f.IsCID() {
			t.Fatalf("%s: not CID", name)
		}
		if got, err := f.CIDs(); !slices.Equal(got, []uint16{0, 5, 9, 700}) || err != nil {
			t.Errorf("%s: CIDs = %v, %v", name, got, err)
		}
		if gid, err := f.GIDForCID(700); gid != 3 || err != nil {
			t.Errorf("%s: GIDForCID = %d, %v", name, gid, err)
		}
		if cid, err := f.CID(2); cid != 9 || err != nil {
			t.Errorf("%s: CID = %d, %v", name, cid, err)
		}
		_, err = f.GIDForCID(6)
		wantKind(t, err, ErrAbsent)
		_, err = f.GlyphNames()
		wantKind(t, err, ErrAbsent)
		_, err = f.GIDForName("A")
		wantKind(t, err, ErrAbsent)
		_, err = f.BuiltinEncoding()
		wantKind(t, err, ErrAbsent)
		for gid, want := range []float64{1000, 110, 250, 320} {
			if got, err := f.Width1000(uint32(gid)); got != want || err != nil {
				t.Errorf("%s: Width1000(%d) = %v, %v; want %v", name, gid, got, err, want)
			}
		}
	}
}

func TestCFFMatrices(t *testing.T) {
	format0 := []byte{0, 0, 0, 1, 1}
	for _, c := range []struct {
		name    string
		top, fd []byte
		want    float64 // matrix a of glyph 3
	}{
		{"neither", nil, nil, 0.001},
		{"top only", matrixOperands(half), nil, 0.5},
		{"font DICT only", nil, matrixOperands(half), 0.5},
		{"both joined", matrixOperands(milli), matrixOperands(half), 0.0005},
	} {
		f, err := ParseCFF(cidKeyed(format0, c.top, c.fd).build())
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if m, err := f.FontMatrix(3); m[0] != c.want || err != nil {
			t.Errorf("%s: a = %v, %v", c.name, m[0], err)
		}
	}
}

func TestCFFFDSelectDamage(t *testing.T) {
	for name, fdSelect := range map[string][]byte{
		"unknown format": {9},
		"short sentinel": join([]byte{3}, u16(1, 0), []byte{0}, u16(2)),
		"not from zero":  join([]byte{3}, u16(1, 1), []byte{0}, u16(4)),
		"font too high":  {0, 7, 7, 7, 7},
	} {
		f, err := ParseCFF(cidKeyed(fdSelect, nil, nil).build())
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		_, err = f.Advance(1)
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		wantKind(t, err, ErrMalformed)
	}
}

func TestCFFBuiltinEncoding(t *testing.T) {
	glyphs := [][]byte{cs(endchar), cs(endchar), cs(endchar), cs(endchar)}
	for _, c := range []struct {
		name     string
		encoding []byte
		want     map[int]string
	}{
		{"standard", nil, map[int]string{32: "space", 65: "A", 0: ".notdef", 251: "germandbls"}},
		{"format 0", []byte{0, 3, 10, 20, 30}, map[int]string{10: "space", 20: "exclam", 30: "quotedbl", 32: ".notdef"}},
		{"format 1", []byte{1, 1, 40, 2}, map[int]string{40: "space", 41: "exclam", 42: "quotedbl"}},
		{"supplement", join([]byte{0x80, 1, 10, 1, 99}, u16(34)), map[int]string{10: "space", 99: "A"}},
	} {
		f, err := ParseCFF(cffSpec{charStrings: glyphs, encoding: c.encoding}.build())
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		got, err := f.BuiltinEncoding()
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		for code, want := range c.want {
			if got[code] != want {
				t.Errorf("%s: code %d = %q, want %q", c.name, code, got[code], want)
			}
		}
	}
	for _, c := range []struct {
		name     string
		top      []byte
		encoding []byte
		want     error
	}{
		{"expert", entry(opEncoding, num(1)), nil, ErrUnsupported},
		{"too many codes", nil, []byte{0, 9, 1, 2, 3, 4, 5, 6, 7, 8, 9}, ErrMalformed},
		{"unknown format", nil, []byte{5, 0}, ErrMalformed},
	} {
		f, err := ParseCFF(cffSpec{charStrings: glyphs, top: c.top, encoding: c.encoding}.build())
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		_, err = f.BuiltinEncoding()
		if err == nil {
			t.Errorf("%s: accepted", c.name)
			continue
		}
		wantKind(t, err, c.want)
	}
}

func TestCharStringDamage(t *testing.T) {
	// Each level calls the next many times, which only a step budget stops.
	bomb := make([][]byte, 10)
	for i := range bomb {
		bomb[i] = cs(ret)
		if i < len(bomb)-1 {
			bomb[i] = nil
			for range 40 {
				bomb[i] = append(bomb[i], call(i+1-107)...)
			}
			bomb[i] = append(bomb[i], ret...)
		}
	}
	for _, c := range []struct {
		name  string
		code  []byte
		subrs [][]byte
		want  error
	}{
		{"self recursion", call(-107), [][]byte{call(-107)}, ErrMalformed},
		{"call bomb", call(-107), bomb, ErrLimit},
		{"missing subroutine", call(5), nil, ErrMalformed},
		{"no operand", callsubr, nil, ErrMalformed},
		{"path before width", cs(1, 2, rlineto), nil, ErrMalformed},
		{"arithmetic", cs(1, 2, []byte{12, 10}), nil, ErrUnsupported},
		{"unterminated", cs(1), nil, ErrMalformed},
		{"cut number", []byte{28, 0}, nil, ErrMalformed},
		{"cut fixed", []byte{255, 0}, nil, ErrMalformed},
		{"return at the top", cs(ret), nil, ErrMalformed},
		{"rmoveto arity", cs(1, rmoveto), nil, ErrMalformed},
		{"overflow", cs(slices.Repeat([]any{1}, 49)...), nil, ErrMalformed},
	} {
		f, err := ParseCFF(cffSpec{charStrings: [][]byte{c.code}, private: privateSpec{subrs: c.subrs}}.build())
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		_, err = f.Advance(0)
		if err == nil {
			t.Errorf("%s: accepted", c.name)
			continue
		}
		wantKind(t, err, c.want)
	}
}

func TestCFFFixedWidth(t *testing.T) {
	f, err := ParseCFF(cffSpec{charStrings: [][]byte{cs([]byte{255, 0, 100, 128, 0}, endchar)}}.build())
	if err != nil {
		t.Fatal(err)
	}
	if got, err := f.Advance(0); got != 100.5 || err != nil {
		t.Errorf("Advance = %v, %v", got, err)
	}
}

func TestCFFRejected(t *testing.T) {
	valid := cffSpec{charStrings: [][]byte{cs(endchar)}}.build()
	version2 := slices.Clone(valid)
	version2[0] = 2
	two := join([]byte{1, 0, 4, 1}, index([]byte("a"), []byte("b")), index(nil, nil), index(), index())
	for _, c := range []struct {
		name string
		data []byte
		want error
	}{
		{"empty", nil, ErrMalformed},
		{"header only", []byte{1, 0, 4, 1}, ErrMalformed},
		{"version 2", version2, ErrUnsupported},
		{"font set", two, ErrUnsupported},
		{"truncated", valid[:len(valid)/2], ErrMalformed},
		{"synthetic", cffSpec{charStrings: [][]byte{cs(endchar)}, top: entry(opSyntheticBase, num(0))}.build(), ErrUnsupported},
		{"no charstrings", cffSpec{}.build(), ErrMalformed},
		{"repeated key", cffSpec{top: entry(opCharStrings, num(0))}.build(), ErrMalformed},
	} {
		_, err := ParseCFF(c.data)
		if err == nil {
			t.Errorf("%s: accepted", c.name)
			continue
		}
		wantKind(t, err, c.want)
	}
	old, err := ParseCFF(cffSpec{charStrings: [][]byte{cs(endchar)}, top: entry(opCharstringType, num(1))}.build())
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.Advance(0)
	wantKind(t, err, ErrUnsupported)
}

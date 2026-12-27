package fontprog

import (
	"slices"
	"strings"
	"testing"
)

func testGlyphs() []type1Glyph {
	return []type1Glyph{
		{".notdef", hsbw(250)},
		{"A", hsbw(722)},
		{"wide", join(t1num(0), t1num(0), t1num(900), t1num(0), []byte{12, 7, 14})}, // sbw
		{"frac", join(t1num(0), t1num(1001), t1num(2), []byte{12, 12, 13, 14})},     // div
		{"small", []byte{139, 247, 0, 13, 14}},                                      // short number forms: 0 108
		{"end", hsbw(10)},                                                           // a name that is also a keyword
	}
}

func TestType1(t *testing.T) {
	zero, none, eight := 0, -1, 8
	subrs := [][]byte{[]byte("} ) ( > %"), {11}} // bytes that would not lex
	for name, spec := range map[string]type1Spec{
		"binary":      {},
		"hex":         {hex: true},
		"subrs":       {subrs: subrs},
		"short names": {rd: "-|", nd: "|-", subrs: subrs},
		// The dictionary is stored before CharStrings opens.
		"dup after":   {subrs: subrs, close: "noaccess def\nend noaccess put\ndup"},
		"lenIV 0":     {lenIV: &zero},
		"lenIV 8":     {lenIV: &eight, hex: true},
		"unencrypted": {lenIV: &none},
	} {
		spec.glyphs = testGlyphs()
		f, err := ParseType1(spec.build())
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		want := []string{".notdef", "A", "wide", "frac", "small", "end"}
		if got, err := f.GlyphNames(); !slices.Equal(got, want) || err != nil {
			t.Fatalf("%s: GlyphNames = %q, %v", name, got, err)
		}
		for glyph, width := range map[string]float64{".notdef": 250, "A": 722, "wide": 900, "frac": 500.5, "small": 108, "end": 10} {
			if got, err := f.Advance(glyph); got != width || err != nil {
				t.Errorf("%s: Advance(%q) = %v, %v; want %v", name, glyph, got, err, width)
			}
			if got, err := f.Width1000(glyph); got != width || err != nil {
				t.Errorf("%s: Width1000(%q) = %v, %v", name, glyph, got, err)
			}
		}
		if has, err := f.HasGlyph("A"); !has || err != nil {
			t.Errorf("%s: HasGlyph(A) = %v, %v", name, has, err)
		}
		if has, err := f.HasGlyph("B"); has || err != nil {
			t.Errorf("%s: HasGlyph(B) = %v, %v", name, has, err)
		}
		_, err = f.Advance("B")
		wantKind(t, err, ErrAbsent)
		if m, err := f.FontMatrix(); m != (Matrix{0.001, 0, 0, 0.001, 0, 0}) || err != nil {
			t.Errorf("%s: FontMatrix = %v, %v", name, m, err)
		}
		encoding, err := f.BuiltinEncoding()
		if err != nil || encoding[65] != "A" || encoding[0] != NotdefName {
			t.Errorf("%s: BuiltinEncoding %v", name, err)
		}
	}
}

func TestType1Header(t *testing.T) {
	array := "[" + strings.Repeat("/.notdef ", 65) + "/A " + strings.Repeat("/.notdef ", 190) + "]"
	loop := "256 array\n0 1 255 {1 index exch /.notdef put} for\ndup 65 /A put\ndup 97 /a.alt put\nreadonly def"
	for _, c := range []struct {
		name, encoding string
		want           map[int]string
		kind           error
	}{
		{"filled array", loop, map[int]string{65: "A", 97: "a.alt", 66: ".notdef"}, nil},
		{"literal array", array + " def", map[int]string{65: "A", 64: ".notdef"}, nil},
		{"short literal array", "[/A] def", nil, ErrMalformed},
		{"other named", "ISOLatin1Encoding def", nil, ErrUnsupported},
		{"computed", "256 array 0 1 255 {1 index exch /x put} for def", nil, ErrUnsupported},
		{"code out of range", "256 array dup 300 /A put def", nil, ErrMalformed},
		{"other operator", "256 array copy def", nil, ErrUnsupported},
		{"missing", "", nil, ErrAbsent},
	} {
		header := "%!\n/FontMatrix [0.002 0 0 0.001 0 0] def\n"
		if c.encoding != "" {
			header += "/Encoding " + c.encoding + "\n"
		}
		f, err := ParseType1(type1Spec{header: header + "currentfile eexec", glyphs: testGlyphs()}.build())
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		got, err := f.BuiltinEncoding()
		if c.kind != nil {
			if err == nil {
				t.Errorf("%s: accepted", c.name)
			} else {
				wantKind(t, err, c.kind)
			}
		} else if err != nil {
			t.Errorf("%s: %v", c.name, err)
		} else {
			for code, want := range c.want {
				if got[code] != want {
					t.Errorf("%s: code %d = %q, want %q", c.name, code, got[code], want)
				}
			}
		}
		// A doubled horizontal scale doubles the width in text space.
		if width, err := f.Width1000("A"); width != 1444 || err != nil {
			t.Errorf("%s: Width1000 = %v, %v", c.name, width, err)
		}
	}
}

func TestType1Matrix(t *testing.T) {
	for _, c := range []struct {
		header string
		want   error
	}{
		{"%!\ncurrentfile eexec", ErrAbsent},
		{"%!\n/FontMatrix {0.001 0 0 0.001 0 0} def currentfile eexec", ErrUnsupported},
		{"%!\n/FontMatrix [0.001 0 0] def currentfile eexec", ErrMalformed},
	} {
		f, err := ParseType1(type1Spec{header: c.header, glyphs: testGlyphs()}.build())
		if err != nil {
			t.Fatalf("%q: %v", c.header, err)
		}
		_, err = f.FontMatrix()
		wantKind(t, err, c.want)
		_, err = f.Width1000("A")
		wantKind(t, err, c.want)
	}
}

func TestType1CharStringDamage(t *testing.T) {
	for _, c := range []struct {
		name string
		code []byte
		want error
	}{
		{"no width", []byte{14}, ErrMalformed},
		{"empty", nil, ErrMalformed},
		{"division by zero", join(t1num(1), t1num(0), []byte{12, 12, 13}), ErrMalformed},
		{"subroutine first", []byte{139, 10}, ErrUnsupported},
		{"cut number", []byte{255, 0}, ErrMalformed},
		{"wrong arity", []byte{139, 13}, ErrMalformed},
		{"endless prefix", join(t1num(5), slices.Repeat(join(t1num(1), []byte{12, 12}), 20)), ErrLimit},
	} {
		f, err := ParseType1(type1Spec{glyphs: []type1Glyph{{"g", c.code}}}.build())
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		_, err = f.Advance("g")
		if err == nil {
			t.Errorf("%s: accepted", c.name)
			continue
		}
		wantKind(t, err, c.want)
	}
}

func TestType1Rejected(t *testing.T) {
	valid := type1Spec{glyphs: testGlyphs()}.build()
	for _, c := range []struct {
		name string
		data []byte
		want error
	}{
		{"empty", nil, ErrMalformed},
		{"valid PFB segment headers", []byte("\x80\x01\x04\x00\x00\x00%!\r\n\x80\x03"), ErrUnsupported},
		{"single 0x80 byte", []byte{0x80}, ErrMalformed},
		{"truncated PFB header", []byte{0x80, 1, 4, 0}, ErrMalformed},
		{"PFB length past EOF", []byte{0x80, 1, 99, 0, 0, 0, '%', '!'}, ErrMalformed},
		{"bare eexec without header", []byte("eexec\n"), ErrMalformed},
		{"garbage before eexec", []byte("hello world eexec"), ErrMalformed},
		{"empty eexec section", []byte("%!PS-AdobeFont-1.0\ncurrentfile eexec\n"), ErrMalformed},
		{"truncated eexec section", []byte("%!PS-AdobeFont-1.0\ncurrentfile eexec\n0000\n"), ErrMalformed},
		{"no eexec", []byte("%!\n/FontMatrix [1 0 0 1 0 0] def"), ErrMalformed},
		{"open string", []byte("%!\n(never closed"), ErrMalformed},
		{"open hex string", []byte("%!\n<0011"), ErrMalformed},
		{"long name", []byte("%!\n/" + strings.Repeat("a", 128)), ErrLimit},
	} {
		_, err := ParseType1(c.data)
		if err == nil {
			t.Errorf("%s: accepted", c.name)
			continue
		}
		wantKind(t, err, c.want)
	}
	cut, err := ParseType1(valid[:len(plainHeader)+100])
	if err != nil {
		t.Fatal(err)
	}
	_, err = cut.GlyphNames()
	wantKind(t, err, ErrMalformed)
}

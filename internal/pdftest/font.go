package pdftest

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"
)

// ASCIIType1Program returns a minimal valid Type 1 font program defining .notdef and
// all 95 printable ASCII glyphs (codes 32..126) with advance width 500 (in 1/1000 em)
// and a simple rectangular glyph outline so renderers paint visible glyphs.
func ASCIIType1Program() string {
	const header = `%!PS-AdobeFont-1.0: Sample 001.000
11 dict begin
/FontName /Sample def
/PaintType 0 def
/FontType 1 def
/FontMatrix [0.001 0 0 0.001 0 0] readonly def
/Encoding StandardEncoding def
/FontBBox {0 -200 500 700} readonly def
currentdict end
currentfile eexec
`
	names := []string{
		".notdef",
		"space", "exclam", "quotedbl", "numbersign", "dollar", "percent", "ampersand", "quotesingle",
		"parenleft", "parenright", "asterisk", "plus", "comma", "hyphen", "period", "slash",
		"zero", "one", "two", "three", "four", "five", "six", "seven",
		"eight", "nine", "colon", "semicolon", "less", "equal", "greater", "question",
		"at", "A", "B", "C", "D", "E", "F", "G",
		"H", "I", "J", "K", "L", "M", "N", "O",
		"P", "Q", "R", "S", "T", "U", "V", "W",
		"X", "Y", "Z", "bracketleft", "backslash", "bracketright", "asciicircum", "underscore",
		"grave", "a", "b", "c", "d", "e", "f", "g",
		"h", "i", "j", "k", "l", "m", "n", "o",
		"p", "q", "r", "s", "t", "u", "v", "w",
		"x", "y", "z", "braceleft", "bar", "braceright", "asciitilde",
	}
	t1Int := func(v int32) []byte {
		b := [5]byte{255}
		binary.BigEndian.PutUint32(b[1:], uint32(v))
		return b[:]
	}
	encrypt := func(plain []byte, r uint16) []byte {
		in := append(make([]byte, 4), plain...)
		out := make([]byte, len(in))
		for i, p := range in {
			out[i] = p ^ byte(r>>8)
			r = (uint16(out[i])+r)*52845 + 22719
		}
		return out
	}
	// Space has no outline; every other glyph draws a 300x600 rectangle at (100, 50).
	var blankCS, rectCS []byte
	blankCS = append(blankCS, t1Int(0)...)
	blankCS = append(blankCS, t1Int(500)...)
	blankCS = append(blankCS, 13, 14) // hsbw endchar

	rectCS = append(rectCS, t1Int(100)...)
	rectCS = append(rectCS, t1Int(500)...)
	rectCS = append(rectCS, 13) // hsbw
	rectCS = append(rectCS, t1Int(0)...)
	rectCS = append(rectCS, t1Int(50)...)
	rectCS = append(rectCS, 21) // rmoveto
	rectCS = append(rectCS, t1Int(300)...)
	rectCS = append(rectCS, 6) // hlineto
	rectCS = append(rectCS, t1Int(600)...)
	rectCS = append(rectCS, 7) // vlineto
	rectCS = append(rectCS, t1Int(-300)...)
	rectCS = append(rectCS, 6, 9, 14) // hlineto closepath endchar

	subr := encrypt([]byte{11}, 4330)
	var priv strings.Builder
	priv.WriteString("dup /Private 8 dict dup begin\n")
	priv.WriteString("/RD {string currentfile exch readstring pop} executeonly def\n")
	priv.WriteString("/ND {noaccess def} executeonly def\n")
	priv.WriteString("/NP {noaccess put} executeonly def\n")
	priv.WriteString("/BlueValues [] def\n")
	priv.WriteString("/password 5839 def\n")
	fmt.Fprintf(&priv, "/Subrs 1 array\ndup 0 %d RD %s NP\nND\n", len(subr), subr)
	fmt.Fprintf(&priv, "2 index /CharStrings %d dict dup begin\n", len(names))
	for _, name := range names {
		raw := rectCS
		if name == "space" {
			raw = blankCS
		}
		enc := encrypt(raw, 4330)
		fmt.Fprintf(&priv, "/%s %d RD %s ND\n", name, len(enc), enc)
	}
	priv.WriteString("end\nend\nreadonly put\nnoaccess put\ndup /FontName get exch definefont pop\nmark currentfile closefile\n")
	cipher := hex.EncodeToString(encrypt([]byte(priv.String()), 55665))
	trailer := strings.Repeat(strings.Repeat("0", 64)+"\n", 8) + "cleartomark\n"
	return header + cipher + "\n" + trailer
}

package facts

import (
	"strconv"
	"strings"

	"ua1.dev/uacheck/internal/fontprog"
)

// PDF simple-font encoding tables from ISO 32000-1:2008, Annex D.2 (Latin
// Character Set and Encodings) and Annex D.4 (MacExpertEncoding), together with
// glyph-name-to-Unicode mappings for TrueType (3,1) cmap lookups (ISO 32000-1,
// 9.6.6.4).

var (
	standardEncodingNames  = buildEncoding(standardEncodingEntries)
	winAnsiEncodingNames   = buildWinAnsiEncoding()
	macRomanEncodingNames  = buildEncoding(macRomanEncodingEntries)
	macExpertEncodingNames = buildEncoding(macExpertEncodingEntries)

	macOSRomanByName = buildMacOSRomanByName()
	glyphToUnicode   = buildGlyphUnicodeMap()
)

func buildEncoding(entries map[byte]string) [256]string {
	var e [256]string
	for i := range e {
		e[i] = fontprog.NotdefName
	}
	for code, name := range entries {
		e[code] = name
	}
	return e
}

// buildWinAnsiEncoding builds WinAnsiEncoding per ISO 32000-1, Annex D.2.
// Note 1 of Annex D.2: all unused codes greater than 040 (octal, 32 decimal)
// map to the bullet character. Note 6: code 0240 (160) maps to space.
// Note 7: code 0255 (173) maps to hyphen.
func buildWinAnsiEncoding() [256]string {
	e := buildEncoding(winAnsiEncodingEntries)
	for code := 32; code <= 255; code++ {
		if e[code] == fontprog.NotdefName {
			e[code] = "bullet"
		}
	}
	return e
}

// buildMacOSRomanByName builds the reverse glyph-name-to-code table for Mac OS
// Roman encoding, used only for TrueType (1,0) cmap lookups (ISO 32000-1, 9.6.6.4
// and Table 115). PDF's MacRomanEncoding (Annex D.2) omits 15 Mac OS Roman
// characters and assigns currency rather than Euro at code 219 (0xDB); keep
// macRomanEncodingNames unchanged for PDF code decoding and apply all 16 Table 115
// differences here.
func buildMacOSRomanByName() map[string]byte {
	table := macRomanEncodingNames
	for code, name := range macOSRomanDiffEntries {
		table[code] = name
	}
	return buildReverseEncoding(table)
}

// macOSRomanDiffEntries lists all 16 differences between PDF MacRomanEncoding
// (ISO 32000-1, Annex D.2) and Mac OS Roman encoding (ISO 32000-1, Table 115):
// 15 characters absent from MacRomanEncoding plus Euro replacing currency at 0xDB.
var macOSRomanDiffEntries = map[byte]string{
	0xAD: "notequal",
	0xB0: "infinity",
	0xB2: "lessequal",
	0xB3: "greaterequal",
	0xB6: "partialdiff",
	0xB7: "summation",
	0xB8: "product",
	0xB9: "pi",
	0xBA: "integral",
	0xBD: "Omega",
	0xC3: "radical",
	0xC5: "approxequal",
	0xC6: "Delta",
	0xD7: "lozenge",
	0xDB: "Euro",
	0xF0: "apple",
}

func buildReverseEncoding(table [256]string) map[string]byte {
	m := make(map[string]byte, 256)
	for code, name := range table {
		if name == fontprog.NotdefName {
			continue
		}
		if _, exists := m[name]; !exists {
			m[name] = byte(code)
		}
	}
	return m
}

// pdfEncodingNames returns the 256-entry code-to-glyph-name table for one of
// the four named PDF Latin/Expert encodings.
func pdfEncodingNames(name string) (*[256]string, bool) {
	switch name {
	case "StandardEncoding":
		return &standardEncodingNames, true
	case "WinAnsiEncoding":
		return &winAnsiEncodingNames, true
	case "MacRomanEncoding":
		return &macRomanEncodingNames, true
	case "MacExpertEncoding":
		return &macExpertEncodingNames, true
	}
	return nil, false
}

// glyphNameToUnicode resolves a glyph name to a Unicode scalar value for
// TrueType (3,1) cmap lookup. Returns ok=false when the name is not in the
// built-in Latin/Symbol/Expert/AGL subset or uniXXXX/uXXXX form.
func glyphNameToUnicode(name string) (rune, bool) {
	if r, ok := glyphToUnicode[name]; ok {
		return r, true
	}
	// Strip single glyph-variant suffix (e.g. "A.sc" -> "A") only if not needed?
	// No: ISO 32000-1 9.6.6.4 uses exact Adobe Glyph List lookup, then post table.
	// Support uniXXXX (single BMP scalar) and uXXXX..uXXXXXX per AGL specification.
	if len(name) == 7 && strings.HasPrefix(name, "uni") && isUpperHex(name[3:]) {
		if v, err := strconv.ParseUint(name[3:], 16, 32); err == nil && validUnicodeScalar(v) {
			return rune(v), true
		}
	}
	if len(name) >= 5 && len(name) <= 7 && name[0] == 'u' && isUpperHex(name[1:]) {
		if v, err := strconv.ParseUint(name[1:], 16, 32); err == nil && validUnicodeScalar(v) {
			return rune(v), true
		}
	}
	return 0, false
}

func isUpperHex(s string) bool {
	for i := range len(s) {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return len(s) > 0
}

func validUnicodeScalar(v uint64) bool {
	return v <= 0x10FFFF && (v < 0xD800 || v > 0xDFFF)
}

var standardEncodingEntries = map[byte]string{
	0x20: "space", 0x21: "exclam", 0x22: "quotedbl", 0x23: "numbersign",
	0x24: "dollar", 0x25: "percent", 0x26: "ampersand", 0x27: "quoteright",
	0x28: "parenleft", 0x29: "parenright", 0x2A: "asterisk", 0x2B: "plus",
	0x2C: "comma", 0x2D: "hyphen", 0x2E: "period", 0x2F: "slash",
	0x30: "zero", 0x31: "one", 0x32: "two", 0x33: "three",
	0x34: "four", 0x35: "five", 0x36: "six", 0x37: "seven",
	0x38: "eight", 0x39: "nine", 0x3A: "colon", 0x3B: "semicolon",
	0x3C: "less", 0x3D: "equal", 0x3E: "greater", 0x3F: "question",
	0x40: "at", 0x41: "A", 0x42: "B", 0x43: "C",
	0x44: "D", 0x45: "E", 0x46: "F", 0x47: "G",
	0x48: "H", 0x49: "I", 0x4A: "J", 0x4B: "K",
	0x4C: "L", 0x4D: "M", 0x4E: "N", 0x4F: "O",
	0x50: "P", 0x51: "Q", 0x52: "R", 0x53: "S",
	0x54: "T", 0x55: "U", 0x56: "V", 0x57: "W",
	0x58: "X", 0x59: "Y", 0x5A: "Z", 0x5B: "bracketleft",
	0x5C: "backslash", 0x5D: "bracketright", 0x5E: "asciicircum", 0x5F: "underscore",
	0x60: "quoteleft", 0x61: "a", 0x62: "b", 0x63: "c",
	0x64: "d", 0x65: "e", 0x66: "f", 0x67: "g",
	0x68: "h", 0x69: "i", 0x6A: "j", 0x6B: "k",
	0x6C: "l", 0x6D: "m", 0x6E: "n", 0x6F: "o",
	0x70: "p", 0x71: "q", 0x72: "r", 0x73: "s",
	0x74: "t", 0x75: "u", 0x76: "v", 0x77: "w",
	0x78: "x", 0x79: "y", 0x7A: "z", 0x7B: "braceleft",
	0x7C: "bar", 0x7D: "braceright", 0x7E: "asciitilde",
	0xA1: "exclamdown", 0xA2: "cent", 0xA3: "sterling", 0xA4: "fraction",
	0xA5: "yen", 0xA6: "florin", 0xA7: "section", 0xA8: "currency",
	0xA9: "quotesingle", 0xAA: "quotedblleft", 0xAB: "guillemotleft", 0xAC: "guilsinglleft",
	0xAD: "guilsinglright", 0xAE: "fi", 0xAF: "fl",
	0xB1: "endash", 0xB2: "dagger", 0xB3: "daggerdbl", 0xB4: "periodcentered",
	0xB6: "paragraph", 0xB7: "bullet", 0xB8: "quotesinglbase", 0xB9: "quotedblbase",
	0xBA: "quotedblright", 0xBB: "guillemotright", 0xBC: "ellipsis", 0xBD: "perthousand",
	0xBF: "questiondown",
	0xC1: "grave", 0xC2: "acute", 0xC3: "circumflex", 0xC4: "tilde",
	0xC5: "macron", 0xC6: "breve", 0xC7: "dotaccent", 0xC8: "dieresis",
	0xCA: "ring", 0xCB: "cedilla", 0xCD: "hungarumlaut", 0xCE: "ogonek",
	0xCF: "caron", 0xD0: "emdash",
	0xE1: "AE", 0xE3: "ordfeminine", 0xE8: "Lslash", 0xE9: "Oslash",
	0xEA: "OE", 0xEB: "ordmasculine",
	0xF1: "ae", 0xF5: "dotlessi", 0xF8: "lslash", 0xF9: "oslash",
	0xFA: "oe", 0xFB: "germandbls",
}

var winAnsiEncodingEntries = map[byte]string{
	0x20: "space", 0x21: "exclam", 0x22: "quotedbl", 0x23: "numbersign",
	0x24: "dollar", 0x25: "percent", 0x26: "ampersand", 0x27: "quotesingle",
	0x28: "parenleft", 0x29: "parenright", 0x2A: "asterisk", 0x2B: "plus",
	0x2C: "comma", 0x2D: "hyphen", 0x2E: "period", 0x2F: "slash",
	0x30: "zero", 0x31: "one", 0x32: "two", 0x33: "three",
	0x34: "four", 0x35: "five", 0x36: "six", 0x37: "seven",
	0x38: "eight", 0x39: "nine", 0x3A: "colon", 0x3B: "semicolon",
	0x3C: "less", 0x3D: "equal", 0x3E: "greater", 0x3F: "question",
	0x40: "at", 0x41: "A", 0x42: "B", 0x43: "C",
	0x44: "D", 0x45: "E", 0x46: "F", 0x47: "G",
	0x48: "H", 0x49: "I", 0x4A: "J", 0x4B: "K",
	0x4C: "L", 0x4D: "M", 0x4E: "N", 0x4F: "O",
	0x50: "P", 0x51: "Q", 0x52: "R", 0x53: "S",
	0x54: "T", 0x55: "U", 0x56: "V", 0x57: "W",
	0x58: "X", 0x59: "Y", 0x5A: "Z", 0x5B: "bracketleft",
	0x5C: "backslash", 0x5D: "bracketright", 0x5E: "asciicircum", 0x5F: "underscore",
	0x60: "grave", 0x61: "a", 0x62: "b", 0x63: "c",
	0x64: "d", 0x65: "e", 0x66: "f", 0x67: "g",
	0x68: "h", 0x69: "i", 0x6A: "j", 0x6B: "k",
	0x6C: "l", 0x6D: "m", 0x6E: "n", 0x6F: "o",
	0x70: "p", 0x71: "q", 0x72: "r", 0x73: "s",
	0x74: "t", 0x75: "u", 0x76: "v", 0x77: "w",
	0x78: "x", 0x79: "y", 0x7A: "z", 0x7B: "braceleft",
	0x7C: "bar", 0x7D: "braceright", 0x7E: "asciitilde",
	0x80: "Euro", 0x82: "quotesinglbase", 0x83: "florin", 0x84: "quotedblbase",
	0x85: "ellipsis", 0x86: "dagger", 0x87: "daggerdbl", 0x88: "circumflex",
	0x89: "perthousand", 0x8A: "Scaron", 0x8B: "guilsinglleft", 0x8C: "OE",
	0x8E: "Zcaron", 0x91: "quoteleft", 0x92: "quoteright", 0x93: "quotedblleft",
	0x94: "quotedblright", 0x95: "bullet", 0x96: "endash", 0x97: "emdash",
	0x98: "tilde", 0x99: "trademark", 0x9A: "scaron", 0x9B: "guilsinglright",
	0x9C: "oe", 0x9E: "zcaron", 0x9F: "Ydieresis",
	0xA0: "space", 0xA1: "exclamdown", 0xA2: "cent", 0xA3: "sterling",
	0xA4: "currency", 0xA5: "yen", 0xA6: "brokenbar", 0xA7: "section",
	0xA8: "dieresis", 0xA9: "copyright", 0xAA: "ordfeminine", 0xAB: "guillemotleft",
	0xAC: "logicalnot", 0xAD: "hyphen", 0xAE: "registered", 0xAF: "macron",
	0xB0: "degree", 0xB1: "plusminus", 0xB2: "twosuperior", 0xB3: "threesuperior",
	0xB4: "acute", 0xB5: "mu", 0xB6: "paragraph", 0xB7: "periodcentered",
	0xB8: "cedilla", 0xB9: "onesuperior", 0xBA: "ordmasculine", 0xBB: "guillemotright",
	0xBC: "onequarter", 0xBD: "onehalf", 0xBE: "threequarters", 0xBF: "questiondown",
	0xC0: "Agrave", 0xC1: "Aacute", 0xC2: "Acircumflex", 0xC3: "Atilde",
	0xC4: "Adieresis", 0xC5: "Aring", 0xC6: "AE", 0xC7: "Ccedilla",
	0xC8: "Egrave", 0xC9: "Eacute", 0xCA: "Ecircumflex", 0xCB: "Edieresis",
	0xCC: "Igrave", 0xCD: "Iacute", 0xCE: "Icircumflex", 0xCF: "Idieresis",
	0xD0: "Eth", 0xD1: "Ntilde", 0xD2: "Ograve", 0xD3: "Oacute",
	0xD4: "Ocircumflex", 0xD5: "Otilde", 0xD6: "Odieresis", 0xD7: "multiply",
	0xD8: "Oslash", 0xD9: "Ugrave", 0xDA: "Uacute", 0xDB: "Ucircumflex",
	0xDC: "Udieresis", 0xDD: "Yacute", 0xDE: "Thorn", 0xDF: "germandbls",
	0xE0: "agrave", 0xE1: "aacute", 0xE2: "acircumflex", 0xE3: "atilde",
	0xE4: "adieresis", 0xE5: "aring", 0xE6: "ae", 0xE7: "ccedilla",
	0xE8: "egrave", 0xE9: "eacute", 0xEA: "ecircumflex", 0xEB: "edieresis",
	0xEC: "igrave", 0xED: "iacute", 0xEE: "icircumflex", 0xEF: "idieresis",
	0xF0: "eth", 0xF1: "ntilde", 0xF2: "ograve", 0xF3: "oacute",
	0xF4: "ocircumflex", 0xF5: "otilde", 0xF6: "odieresis", 0xF7: "divide",
	0xF8: "oslash", 0xF9: "ugrave", 0xFA: "uacute", 0xFB: "ucircumflex",
	0xFC: "udieresis", 0xFD: "yacute", 0xFE: "thorn", 0xFF: "ydieresis",
}

var macRomanEncodingEntries = map[byte]string{
	0x20: "space", 0x21: "exclam", 0x22: "quotedbl", 0x23: "numbersign",
	0x24: "dollar", 0x25: "percent", 0x26: "ampersand", 0x27: "quotesingle",
	0x28: "parenleft", 0x29: "parenright", 0x2A: "asterisk", 0x2B: "plus",
	0x2C: "comma", 0x2D: "hyphen", 0x2E: "period", 0x2F: "slash",
	0x30: "zero", 0x31: "one", 0x32: "two", 0x33: "three",
	0x34: "four", 0x35: "five", 0x36: "six", 0x37: "seven",
	0x38: "eight", 0x39: "nine", 0x3A: "colon", 0x3B: "semicolon",
	0x3C: "less", 0x3D: "equal", 0x3E: "greater", 0x3F: "question",
	0x40: "at", 0x41: "A", 0x42: "B", 0x43: "C",
	0x44: "D", 0x45: "E", 0x46: "F", 0x47: "G",
	0x48: "H", 0x49: "I", 0x4A: "J", 0x4B: "K",
	0x4C: "L", 0x4D: "M", 0x4E: "N", 0x4F: "O",
	0x50: "P", 0x51: "Q", 0x52: "R", 0x53: "S",
	0x54: "T", 0x55: "U", 0x56: "V", 0x57: "W",
	0x58: "X", 0x59: "Y", 0x5A: "Z", 0x5B: "bracketleft",
	0x5C: "backslash", 0x5D: "bracketright", 0x5E: "asciicircum", 0x5F: "underscore",
	0x60: "grave", 0x61: "a", 0x62: "b", 0x63: "c",
	0x64: "d", 0x65: "e", 0x66: "f", 0x67: "g",
	0x68: "h", 0x69: "i", 0x6A: "j", 0x6B: "k",
	0x6C: "l", 0x6D: "m", 0x6E: "n", 0x6F: "o",
	0x70: "p", 0x71: "q", 0x72: "r", 0x73: "s",
	0x74: "t", 0x75: "u", 0x76: "v", 0x77: "w",
	0x78: "x", 0x79: "y", 0x7A: "z", 0x7B: "braceleft",
	0x7C: "bar", 0x7D: "braceright", 0x7E: "asciitilde",
	0x80: "Adieresis", 0x81: "Aring", 0x82: "Ccedilla", 0x83: "Eacute",
	0x84: "Ntilde", 0x85: "Odieresis", 0x86: "Udieresis", 0x87: "aacute",
	0x88: "agrave", 0x89: "acircumflex", 0x8A: "adieresis", 0x8B: "atilde",
	0x8C: "aring", 0x8D: "ccedilla", 0x8E: "eacute", 0x8F: "egrave",
	0x90: "ecircumflex", 0x91: "edieresis", 0x92: "iacute", 0x93: "igrave",
	0x94: "icircumflex", 0x95: "idieresis", 0x96: "ntilde", 0x97: "oacute",
	0x98: "ograve", 0x99: "ocircumflex", 0x9A: "odieresis", 0x9B: "otilde",
	0x9C: "uacute", 0x9D: "ugrave", 0x9E: "ucircumflex", 0x9F: "udieresis",
	0xA0: "dagger", 0xA1: "degree", 0xA2: "cent", 0xA3: "sterling",
	0xA4: "section", 0xA5: "bullet", 0xA6: "paragraph", 0xA7: "germandbls",
	0xA8: "registered", 0xA9: "copyright", 0xAA: "trademark", 0xAB: "acute",
	0xAC: "dieresis", 0xAE: "AE", 0xAF: "Oslash",
	0xB1: "plusminus", 0xB4: "yen", 0xB5: "mu",
	0xBB: "ordfeminine", 0xBC: "ordmasculine", 0xBE: "ae", 0xBF: "oslash",
	0xC0: "questiondown", 0xC1: "exclamdown", 0xC2: "logicalnot", 0xC4: "florin",
	0xC7: "guillemotleft", 0xC8: "guillemotright", 0xC9: "ellipsis", 0xCA: "space",
	0xCB: "Agrave", 0xCC: "Atilde", 0xCD: "Otilde", 0xCE: "OE",
	0xCF: "oe", 0xD0: "endash", 0xD1: "emdash", 0xD2: "quotedblleft",
	0xD3: "quotedblright", 0xD4: "quoteleft", 0xD5: "quoteright", 0xD6: "divide",
	0xD8: "ydieresis", 0xD9: "Ydieresis", 0xDA: "fraction", 0xDB: "currency",
	0xDC: "guilsinglleft", 0xDD: "guilsinglright", 0xDE: "fi", 0xDF: "fl",
	0xE0: "daggerdbl", 0xE1: "periodcentered", 0xE2: "quotesinglbase", 0xE3: "quotedblbase",
	0xE4: "perthousand", 0xE5: "Acircumflex", 0xE6: "Ecircumflex", 0xE7: "Aacute",
	0xE8: "Edieresis", 0xE9: "Egrave", 0xEA: "Iacute", 0xEB: "Icircumflex",
	0xEC: "Idieresis", 0xED: "Igrave", 0xEE: "Oacute", 0xEF: "Ocircumflex",
	0xF1: "Ograve", 0xF2: "Uacute", 0xF3: "Ucircumflex", 0xF4: "Ugrave",
	0xF5: "dotlessi", 0xF6: "circumflex", 0xF7: "tilde", 0xF8: "macron",
	0xF9: "breve", 0xFA: "dotaccent", 0xFB: "ring", 0xFC: "cedilla",
	0xFD: "hungarumlaut", 0xFE: "ogonek", 0xFF: "caron",
}

// ISO 32000-1:2008, Annex D.4, MacExpertEncoding.
var macExpertEncodingEntries = map[byte]string{
	0x20: "space", 0x21: "exclamsmall", 0x22: "Hungarumlautsmall", 0x23: "centoldstyle",
	0x24: "dollaroldstyle", 0x25: "dollarsuperior", 0x26: "ampersandsmall", 0x27: "Acutesmall",
	0x28: "parenleftsuperior", 0x29: "parenrightsuperior", 0x2A: "twodotenleader", 0x2B: "onedotenleader",
	0x2C: "comma", 0x2D: "hyphen", 0x2E: "period", 0x2F: "fraction",
	0x30: "zerooldstyle", 0x31: "oneoldstyle", 0x32: "twooldstyle", 0x33: "threeoldstyle",
	0x34: "fouroldstyle", 0x35: "fiveoldstyle", 0x36: "sixoldstyle", 0x37: "sevenoldstyle",
	0x38: "eightoldstyle", 0x39: "nineoldstyle", 0x3A: "colon", 0x3B: "semicolon",
	0x3D: "threequartersemdash", 0x3F: "questionsmall",
	0x44: "Ethsmall", 0x47: "onequarter", 0x48: "onehalf", 0x49: "threequarters",
	0x4A: "oneeighth", 0x4B: "threeeighths", 0x4C: "fiveeighths", 0x4D: "seveneighths",
	0x4E: "onethird", 0x4F: "twothirds",
	0x56: "ff", 0x57: "fi", 0x58: "fl", 0x59: "ffi", 0x5A: "ffl", 0x5B: "parenleftinferior",
	0x5D: "parenrightinferior", 0x5E: "Circumflexsmall", 0x5F: "hypheninferior",
	0x60: "Gravesmall", 0x61: "Asmall", 0x62: "Bsmall", 0x63: "Csmall",
	0x64: "Dsmall", 0x65: "Esmall", 0x66: "Fsmall", 0x67: "Gsmall",
	0x68: "Hsmall", 0x69: "Ismall", 0x6A: "Jsmall", 0x6B: "Ksmall",
	0x6C: "Lsmall", 0x6D: "Msmall", 0x6E: "Nsmall", 0x6F: "Osmall",
	0x70: "Psmall", 0x71: "Qsmall", 0x72: "Rsmall", 0x73: "Ssmall",
	0x74: "Tsmall", 0x75: "Usmall", 0x76: "Vsmall", 0x77: "Wsmall",
	0x78: "Xsmall", 0x79: "Ysmall", 0x7A: "Zsmall", 0x7B: "colonmonetary",
	0x7C: "onefitted", 0x7D: "rupiah", 0x7E: "Tildesmall",
	0x81: "asuperior", 0x82: "centsuperior", 0x87: "Aacutesmall", 0x88: "Agravesmall",
	0x89: "Acircumflexsmall", 0x8A: "Adieresissmall", 0x8B: "Atildesmall", 0x8C: "Aringsmall",
	0x8D: "Ccedillasmall", 0x8E: "Eacutesmall", 0x8F: "Egravesmall",
	0x90: "Ecircumflexsmall", 0x91: "Edieresissmall", 0x92: "Iacutesmall", 0x93: "Igravesmall",
	0x94: "Icircumflexsmall", 0x95: "Idieresissmall", 0x96: "Ntildesmall", 0x97: "Oacutesmall",
	0x98: "Ogravesmall", 0x99: "Ocircumflexsmall", 0x9A: "Odieresissmall", 0x9B: "Otildesmall",
	0x9C: "Uacutesmall", 0x9D: "Ugravesmall", 0x9E: "Ucircumflexsmall", 0x9F: "Udieresissmall",
	0xA1: "eightsuperior", 0xA2: "fourinferior", 0xA3: "threeinferior", 0xA4: "sixinferior",
	0xA5: "eightinferior", 0xA6: "seveninferior", 0xA7: "Scaronsmall", 0xA9: "centinferior",
	0xAA: "twoinferior", 0xAC: "Dieresissmall", 0xAE: "Caronsmall", 0xAF: "osuperior",
	0xB0: "fiveinferior", 0xB2: "commainferior", 0xB3: "periodinferior", 0xB4: "Yacutesmall",
	0xB6: "dollarinferior", 0xB9: "Thornsmall", 0xBB: "nineinferior", 0xBC: "zeroinferior",
	0xBD: "Zcaronsmall", 0xBE: "AEsmall", 0xBF: "Oslashsmall",
	0xC0: "questiondownsmall", 0xC1: "oneinferior", 0xC2: "Lslashsmall",
	0xC9: "Cedillasmall", 0xCF: "OEsmall", 0xD0: "figuredash", 0xD1: "hyphensuperior",
	0xD6: "exclamdownsmall", 0xD8: "Ydieresissmall", 0xDA: "zerosuperior", 0xDB: "onesuperior",
	0xDC: "twosuperior", 0xDD: "threesuperior", 0xDE: "foursuperior", 0xDF: "fivesuperior",
	0xE0: "sixsuperior", 0xE1: "sevensuperior", 0xE2: "ninesuperior",
	0xE4: "esuperior", 0xE5: "rsuperior", 0xE6: "tsuperior",
	0xE9: "isuperior", 0xEA: "ssuperior", 0xEB: "dsuperior",
	0xF1: "lsuperior", 0xF2: "Ogoneksmall", 0xF3: "Brevesmall", 0xF4: "Macronsmall",
	0xF5: "bsuperior", 0xF6: "nsuperior", 0xF7: "msuperior", 0xF8: "commasuperior",
	0xF9: "periodsuperior", 0xFA: "Dotaccentsmall", 0xFB: "Ringsmall",
}

func buildGlyphUnicodeMap() map[string]rune {
	m := map[string]rune{
		// ASCII & Latin (ISO 32000-1 Annex D.2)
		"space": 0x0020, "exclam": 0x0021, "quotedbl": 0x0022, "numbersign": 0x0023,
		"dollar": 0x0024, "percent": 0x0025, "ampersand": 0x0026, "quotesingle": 0x0027,
		"parenleft": 0x0028, "parenright": 0x0029, "asterisk": 0x002A, "plus": 0x002B,
		"comma": 0x002C, "hyphen": 0x002D, "period": 0x002E, "slash": 0x002F,
		"zero": 0x0030, "one": 0x0031, "two": 0x0032, "three": 0x0033,
		"four": 0x0034, "five": 0x0035, "six": 0x0036, "seven": 0x0037,
		"eight": 0x0038, "nine": 0x0039, "colon": 0x003A, "semicolon": 0x003B,
		"less": 0x003C, "equal": 0x003D, "greater": 0x003E, "question": 0x003F,
		"at": 0x0040, "bracketleft": 0x005B, "backslash": 0x005C, "bracketright": 0x005D,
		"asciicircum": 0x005E, "underscore": 0x005F, "grave": 0x0060,
		"braceleft": 0x007B, "bar": 0x007C, "braceright": 0x007D, "asciitilde": 0x007E,
		"nbspace": 0x00A0, "nonbreakingspace": 0x00A0,
		"exclamdown": 0x00A1, "cent": 0x00A2, "sterling": 0x00A3, "currency": 0x00A4,
		"yen": 0x00A5, "brokenbar": 0x00A6, "section": 0x00A7, "dieresis": 0x00A8,
		"copyright": 0x00A9, "ordfeminine": 0x00AA, "guillemotleft": 0x00AB, "guillemetleft": 0x00AB,
		"logicalnot": 0x00AC, "notsign": 0x00AC, "sfthyphen": 0x00AD, "softhyphen": 0x00AD,
		"registered": 0x00AE, "macron": 0x00AF, "degree": 0x00B0, "plusminus": 0x00B1,
		"twosuperior": 0x00B2, "threesuperior": 0x00B3, "acute": 0x00B4, "mu": 0x00B5,
		"paragraph": 0x00B6, "periodcentered": 0x00B7, "cedilla": 0x00B8, "onesuperior": 0x00B9,
		"ordmasculine": 0x00BA, "guillemotright": 0x00BB, "guillemetright": 0x00BB,
		"onequarter": 0x00BC, "onehalf": 0x00BD, "threequarters": 0x00BE, "questiondown": 0x00BF,
		"Agrave": 0x00C0, "Aacute": 0x00C1, "Acircumflex": 0x00C2, "Atilde": 0x00C3,
		"Adieresis": 0x00C4, "Aring": 0x00C5, "AE": 0x00C6, "Ccedilla": 0x00C7,
		"Egrave": 0x00C8, "Eacute": 0x00C9, "Ecircumflex": 0x00CA, "Edieresis": 0x00CB,
		"Igrave": 0x00CC, "Iacute": 0x00CD, "Icircumflex": 0x00CE, "Idieresis": 0x00CF,
		"Eth": 0x00D0, "Ntilde": 0x00D1, "Ograve": 0x00D2, "Oacute": 0x00D3,
		"Ocircumflex": 0x00D4, "Otilde": 0x00D5, "Odieresis": 0x00D6, "multiply": 0x00D7,
		"Oslash": 0x00D8, "Ugrave": 0x00D9, "Uacute": 0x00DA, "Ucircumflex": 0x00DB,
		"Udieresis": 0x00DC, "Yacute": 0x00DD, "Thorn": 0x00DE, "germandbls": 0x00DF,
		"agrave": 0x00E0, "aacute": 0x00E1, "acircumflex": 0x00E2, "atilde": 0x00E3,
		"adieresis": 0x00E4, "aring": 0x00E5, "ae": 0x00E6, "ccedilla": 0x00E7,
		"egrave": 0x00E8, "eacute": 0x00E9, "ecircumflex": 0x00EA, "edieresis": 0x00EB,
		"igrave": 0x00EC, "iacute": 0x00ED, "icircumflex": 0x00EE, "idieresis": 0x00EF,
		"eth": 0x00F0, "ntilde": 0x00F1, "ograve": 0x00F2, "oacute": 0x00F3,
		"ocircumflex": 0x00F4, "otilde": 0x00F5, "odieresis": 0x00F6, "divide": 0x00F7,
		"oslash": 0x00F8, "ugrave": 0x00F9, "uacute": 0x00FA, "ucircumflex": 0x00FB,
		"udieresis": 0x00FC, "yacute": 0x00FD, "thorn": 0x00FE, "ydieresis": 0x00FF,
		// Extended Latin & accents (Annex D.2)
		"dotlessi": 0x0131, "Lslash": 0x0141, "lslash": 0x0142,
		"OE": 0x0152, "oe": 0x0153, "Scaron": 0x0160, "scaron": 0x0161,
		"Ydieresis": 0x0178, "Zcaron": 0x017D, "zcaron": 0x017E, "florin": 0x0192,
		"circumflex": 0x02C6, "caron": 0x02C7, "breve": 0x02D8, "dotaccent": 0x02D9,
		"ring": 0x02DA, "ogonek": 0x02DB, "tilde": 0x02DC, "hungarumlaut": 0x02DD,
		// Punctuation, currency, math, ligatures
		"figuredash": 0x2012, "endash": 0x2013, "emdash": 0x2014,
		"quoteleft": 0x2018, "quoteright": 0x2019, "quotesinglbase": 0x201A,
		"quotedblleft": 0x201C, "quotedblright": 0x201D, "quotedblbase": 0x201E,
		"dagger": 0x2020, "daggerdbl": 0x2021, "bullet": 0x2022,
		"onedotenleader": 0x2024, "twodotenleader": 0x2025, "ellipsis": 0x2026,
		"perthousand": 0x2030, "minute": 0x2032, "second": 0x2033,
		"guilsinglleft": 0x2039, "guilsinglright": 0x203A, "fraction": 0x2044,
		"zerosuperior": 0x2070, "foursuperior": 0x2074, "fivesuperior": 0x2075,
		"sixsuperior": 0x2076, "sevensuperior": 0x2077, "eightsuperior": 0x2078,
		"ninesuperior": 0x2079, "zeroinferior": 0x2080, "oneinferior": 0x2081,
		"twoinferior": 0x2082, "threeinferior": 0x2083, "fourinferior": 0x2084,
		"fiveinferior": 0x2085, "sixinferior": 0x2086, "seveninferior": 0x2087,
		"eightinferior": 0x2088, "nineinferior": 0x2089,
		"colonmonetary": 0x20A1, "Euro": 0x20AC, "trademark": 0x2122,
		"onethird": 0x2153, "twothirds": 0x2154, "oneeighth": 0x215B,
		"threeeighths": 0x215C, "fiveeighths": 0x215D, "seveneighths": 0x215E,
		"minus": 0x2212, "ff": 0xFB00, "fi": 0xFB01, "fl": 0xFB02, "ffi": 0xFB03, "ffl": 0xFB04,
		// Common Greek & Symbol names (ISO 32000-1 Annex D.5)
		"Alpha": 0x0391, "Beta": 0x0392, "Gamma": 0x0393, "Delta": 0x2206, "Deltagreek": 0x0394,
		"Epsilon": 0x0395, "Zeta": 0x0396, "Eta": 0x0397, "Theta": 0x0398,
		"Iota": 0x0399, "Kappa": 0x039A, "Lambda": 0x039B, "Mu": 0x039C,
		"Nu": 0x039D, "Xi": 0x039E, "Omicron": 0x039F, "Pi": 0x03A0,
		"Rho": 0x03A1, "Sigma": 0x03A3, "Tau": 0x03A4, "Upsilon": 0x03A5,
		"Phi": 0x03A6, "Chi": 0x03A7, "Psi": 0x03A8, "Omega": 0x2126, "Omegagreek": 0x03A9,
		"Upsilon1": 0x03D2, "theta1": 0x03D1, "phi1": 0x03D5, "omega1": 0x03D6,
		"alpha": 0x03B1, "beta": 0x03B2, "gamma": 0x03B3, "delta": 0x03B4,
		"epsilon": 0x03B5, "zeta": 0x03B6, "eta": 0x03B7, "theta": 0x03B8,
		"iota": 0x03B9, "kappa": 0x03BA, "lambda": 0x03BB, "nu": 0x03BD,
		"xi": 0x03BE, "omicron": 0x03BF, "pi": 0x03C0, "rho": 0x03C1,
		"sigma1": 0x03C2, "sigma": 0x03C3, "tau": 0x03C4, "upsilon": 0x03C5,
		"phi": 0x03C6, "chi": 0x03C7, "psi": 0x03C8, "omega": 0x03C9,
		"Ifraktur": 0x2111, "weierstrass": 0x2118, "Rfraktur": 0x211C, "aleph": 0x2135,
		"arrowleft": 0x2190, "arrowup": 0x2191, "arrowright": 0x2192, "arrowdown": 0x2193,
		"arrowboth": 0x2194, "carriagereturn": 0x21B5,
		"arrowdblleft": 0x21D0, "arrowdblup": 0x21D1, "arrowdblright": 0x21D2,
		"arrowdbldown": 0x21D3, "arrowdblboth": 0x21D4,
		"universal": 0x2200, "partialdiff": 0x2202, "existential": 0x2203, "emptyset": 0x2205,
		"gradient": 0x2207, "element": 0x2208, "notelement": 0x2209, "suchthat": 0x220B,
		"product": 0x220F, "summation": 0x2211, "asteriskmath": 0x2217, "radical": 0x221A,
		"proportional": 0x221D, "infinity": 0x221E, "angle": 0x2220,
		"logicaland": 0x2227, "logicalor": 0x2228, "intersection": 0x2229, "union": 0x222A,
		"integral": 0x222B, "therefore": 0x2234, "similar": 0x223C, "congruent": 0x2245,
		"approxequal": 0x2248, "notequal": 0x2260, "equivalence": 0x2261,
		"lessequal": 0x2264, "greaterequal": 0x2265, "propersubset": 0x2282,
		"propersuperset": 0x2283, "notsubset": 0x2284, "reflexsubset": 0x2286,
		"reflexsuperset": 0x2287, "circleplus": 0x2295, "circlemultiply": 0x2297,
		"perpendicular": 0x22A5, "dotmath": 0x22C5, "angleleft": 0x2329, "angleright": 0x232A,
		"lozenge": 0x25CA, "spade": 0x2660, "club": 0x2663, "heart": 0x2665, "diamond": 0x2666,
	}
	for c := byte('A'); c <= 'Z'; c++ {
		m[string(c)] = rune(c)
	}
	for c := byte('a'); c <= 'z'; c++ {
		m[string(c)] = rune(c)
	}
	return m
}

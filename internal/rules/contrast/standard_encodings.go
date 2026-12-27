package contrast

import "ua1.dev/uacheck/internal/pdf"

// ISO 32000-1 Annex D.2 Latin encoding tables, used when a simple font decodes
// through WinAnsiEncoding, MacRomanEncoding or StandardEncoding. The metrics of
// the standard fonts are in standard_fonts.go.
//
// Attribution: the encoding tables are derived from ISO 32000-1, Annex D.2 "Latin
// Character Set and Encodings", and the Adobe Glyph List
// (adobe-type-tools/agl-aglfn, Copyright 2002-2019 Adobe, BSD-3-Clause;
// docs/adobe-glyph-list-license.md).

const builtinCodeCount = 256

type standardFont struct {
	advances *[256]uint16
	bottom   float64
	top      float64
}

func (w *walker) standardFont(font pdf.SyntaxValue, subtype string) (standardFont, bool) {
	if subtype != "Type1" {
		return standardFont{}, false
	}
	base, present, err := w.r.entry(font, "BaseFont", "font-base-font")
	if err != nil || !present || base.Kind != "name" {
		return standardFont{}, false
	}
	builtin, ok := standardFonts[base.Name]
	return builtin, ok
}

var standardEncodingTable = [256]int32{
	-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1,
	-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1,
	32, 33, 34, 35, 36, 37, 38, 8217, 40, 41, 42, 43, 44, 45, 46, 47,
	48, 49, 50, 51, 52, 53, 54, 55, 56, 57, 58, 59, 60, 61, 62, 63,
	64, 65, 66, 67, 68, 69, 70, 71, 72, 73, 74, 75, 76, 77, 78, 79,
	80, 81, 82, 83, 84, 85, 86, 87, 88, 89, 90, 91, 92, 93, 94, 95,
	8216, 97, 98, 99, 100, 101, 102, 103, 104, 105, 106, 107, 108, 109, 110, 111,
	112, 113, 114, 115, 116, 117, 118, 119, 120, 121, 122, 123, 124, 125, 126, -1,
	-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1,
	-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1,
	-1, 161, 162, 163, 8260, 165, 402, 167, 164, 39, 8220, 171, 8249, 8250, 64257, 64258,
	-1, 8211, 8224, 8225, 183, -1, 182, 8226, 8218, 8222, 8221, 187, 8230, 8240, -1, 191,
	-1, 96, 180, 710, 732, 175, 728, 729, 168, -1, 730, 184, -1, 733, 731, 711,
	8212, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1,
	-1, 198, -1, 170, -1, -1, -1, -1, 321, 216, 338, 186, -1, -1, -1, -1,
	-1, 230, -1, -1, -1, 305, -1, -1, 322, 248, 339, 223, -1, -1, -1, -1,
}

var macRomanEncodingTable = [256]int32{
	-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1,
	-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1,
	32, 33, 34, 35, 36, 37, 38, 39, 40, 41, 42, 43, 44, 45, 46, 47,
	48, 49, 50, 51, 52, 53, 54, 55, 56, 57, 58, 59, 60, 61, 62, 63,
	64, 65, 66, 67, 68, 69, 70, 71, 72, 73, 74, 75, 76, 77, 78, 79,
	80, 81, 82, 83, 84, 85, 86, 87, 88, 89, 90, 91, 92, 93, 94, 95,
	96, 97, 98, 99, 100, 101, 102, 103, 104, 105, 106, 107, 108, 109, 110, 111,
	112, 113, 114, 115, 116, 117, 118, 119, 120, 121, 122, 123, 124, 125, 126, -1,
	196, 197, 199, 201, 209, 214, 220, 225, 224, 226, 228, 227, 229, 231, 233, 232,
	234, 235, 237, 236, 238, 239, 241, 243, 242, 244, 246, 245, 250, 249, 251, 252,
	8224, 176, 162, 163, 167, 8226, 182, 223, 174, 169, 8482, 180, 168, -1, 198, 216,
	-1, 177, -1, -1, 165, 181, -1, -1, -1, -1, -1, 170, 186, -1, 230, 248,
	191, 161, 172, -1, 402, -1, -1, 171, 187, 8230, -1, 192, 195, 213, 338, 339,
	8211, 8212, 8220, 8221, 8216, 8217, 247, -1, 255, 376, 8260, 164, 8249, 8250, 64257, 64258,
	8225, 183, 8218, 8222, 8240, 194, 202, 193, 203, 200, 205, 206, 207, 204, 211, 212,
	-1, 210, 218, 219, 217, 305, 710, 732, 175, 728, 729, 730, 184, 733, 731, 711,
}

var winAnsiEncodingTable = [256]int32{
	-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1,
	-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1,
	32, 33, 34, 35, 36, 37, 38, 39, 40, 41, 42, 43, 44, 45, 46, 47,
	48, 49, 50, 51, 52, 53, 54, 55, 56, 57, 58, 59, 60, 61, 62, 63,
	64, 65, 66, 67, 68, 69, 70, 71, 72, 73, 74, 75, 76, 77, 78, 79,
	80, 81, 82, 83, 84, 85, 86, 87, 88, 89, 90, 91, 92, 93, 94, 95,
	96, 97, 98, 99, 100, 101, 102, 103, 104, 105, 106, 107, 108, 109, 110, 111,
	112, 113, 114, 115, 116, 117, 118, 119, 120, 121, 122, 123, 124, 125, 126, -1,
	8364, -1, 8218, 402, 8222, 8230, 8224, 8225, 710, 8240, 352, 8249, 338, -1, 381, -1,
	-1, 8216, 8217, 8220, 8221, 8226, 8211, 8212, 732, 8482, 353, 8250, 339, -1, 382, 376,
	-1, 161, 162, 163, 164, 165, 166, 167, 168, 169, 170, 171, 172, 173, 174, 175,
	176, 177, 178, 179, 180, 181, 182, 183, 184, 185, 186, 187, 188, 189, 190, 191,
	192, 193, 194, 195, 196, 197, 198, 199, 200, 201, 202, 203, 204, 205, 206, 207,
	208, 209, 210, 211, 212, 213, 214, 215, 216, 217, 218, 219, 220, 221, 222, 223,
	224, 225, 226, 227, 228, 229, 230, 231, 232, 233, 234, 235, 236, 237, 238, 239,
	240, 241, 242, 243, 244, 245, 246, 247, 248, 249, 250, 251, 252, 253, 254, 255,
}

func encodingTableByName(name string) ([256]int32, bool) {
	switch name {
	case "StandardEncoding":
		return standardEncodingTable, true
	case "MacRomanEncoding":
		return macRomanEncodingTable, true
	case "WinAnsiEncoding":
		return winAnsiEncodingTable, true
	}
	return [256]int32{}, false
}

func glyphNameUnicode(name string) string {
	if len(name) == 7 && name[0] == 'u' && name[1] == 'n' && name[2] == 'i' {
		var value rune
		for i := 3; i < 7; i++ {
			digit := hexDigit(name[i])
			if digit < 0 {
				return "\uFFFD"
			}
			value = value*16 + rune(digit)
		}
		if value > 0 && value < 0x110000 {
			return string(value)
		}
		return "\uFFFD"
	}
	if value, ok := standardGlyphNames[name]; ok {
		return string(value)
	}
	return "\uFFFD"
}

func hexDigit(b byte) int {
	switch {
	case b >= '0' && b <= '9':
		return int(b - '0')
	case b >= 'a' && b <= 'f':
		return int(b-'a') + 10
	case b >= 'A' && b <= 'F':
		return int(b-'A') + 10
	}
	return -1
}

var standardGlyphNames = map[string]rune{
	"space": ' ', "exclam": '!', "quotedbl": '"', "numbersign": '#',
	"dollar": '$', "percent": '%', "ampersand": '&', "quotesingle": '\'',
	"parenleft": '(', "parenright": ')', "asterisk": '*', "plus": '+',
	"comma": ',', "hyphen": '-', "period": '.', "slash": '/',
	"zero": '0', "one": '1', "two": '2', "three": '3', "four": '4',
	"five": '5', "six": '6', "seven": '7', "eight": '8', "nine": '9',
	"colon": ':', "semicolon": ';', "less": '<', "equal": '=',
	"greater": '>', "question": '?', "at": '@',
	"bracketleft": '[', "backslash": '\\', "bracketright": ']',
	"asciicircum": '^', "underscore": '_', "grave": '`',
	"braceleft": '{', "bar": '|', "braceright": '}', "asciitilde": '~',
	"A": 'A', "B": 'B', "C": 'C', "D": 'D', "E": 'E', "F": 'F', "G": 'G',
	"H": 'H', "I": 'I', "J": 'J', "K": 'K', "L": 'L', "M": 'M', "N": 'N',
	"O": 'O', "P": 'P', "Q": 'Q', "R": 'R', "S": 'S', "T": 'T', "U": 'U',
	"V": 'V', "W": 'W', "X": 'X', "Y": 'Y', "Z": 'Z',
	"a": 'a', "b": 'b', "c": 'c', "d": 'd', "e": 'e', "f": 'f', "g": 'g',
	"h": 'h', "i": 'i', "j": 'j', "k": 'k', "l": 'l', "m": 'm', "n": 'n',
	"o": 'o', "p": 'p', "q": 'q', "r": 'r', "s": 's', "t": 't', "u": 'u',
	"v": 'v', "w": 'w', "x": 'x', "y": 'y', "z": 'z',
	"exclamdown": 0xA1, "cent": 0xA2, "sterling": 0xA3, "currency": 0xA4,
	"yen": 0xA5, "brokenbar": 0xA6, "section": 0xA7, "dieresis": 0xA8,
	"copyright": 0xA9, "ordfeminine": 0xAA, "guillemotleft": 0xAB,
	"guillemetleft": 0xAB, "notsign": 0xAC, "registered": 0xAE,
	"macron": 0xAF, "degree": 0xB0, "plusminus": 0xB1, "twosuperior": 0xB2,
	"threesuperior": 0xB3, "acute": 0xB4, "mu": 0xB5, "paragraph": 0xB6,
	"periodcentered": 0xB7, "cedilla": 0xB8, "onesuperior": 0xB9,
	"ordmasculine": 0xBA, "guillemotright": 0xBB, "guillemetright": 0xBB,
	"onequarter": 0xBC, "onehalf": 0xBD, "threequarters": 0xBE,
	"questiondown": 0xBF, "Agrave": 0xC0, "Aacute": 0xC1, "Acircumflex": 0xC2,
	"Atilde": 0xC3, "Adieresis": 0xC4, "Aring": 0xC5, "AE": 0xC6,
	"Ccedilla": 0xC7, "Egrave": 0xC8, "Eacute": 0xC9, "Ecircumflex": 0xCA,
	"Edieresis": 0xCB, "Igrave": 0xCC, "Iacute": 0xCD, "Icircumflex": 0xCE,
	"Idieresis": 0xCF, "Eth": 0xD0, "Ntilde": 0xD1, "Ograve": 0xD2,
	"Oacute": 0xD3, "Ocircumflex": 0xD4, "Otilde": 0xD5, "Odieresis": 0xD6,
	"multiply": 0xD7, "Oslash": 0xD8, "Ugrave": 0xD9, "Uacute": 0xDA,
	"Ucircumflex": 0xDB, "Udieresis": 0xDC, "Yacute": 0xDD, "Thorn": 0xDE,
	"germandbls": 0xDF, "agrave": 0xE0, "aacute": 0xE1, "acircumflex": 0xE2,
	"atilde": 0xE3, "adieresis": 0xE4, "aring": 0xE5, "ae": 0xE6,
	"ccedilla": 0xE7, "egrave": 0xE8, "eacute": 0xE9, "ecircumflex": 0xEA,
	"edieresis": 0xEB, "igrave": 0xEC, "iacute": 0xED, "icircumflex": 0xEE,
	"idieresis": 0xEF, "eth": 0xF0, "ntilde": 0xF1, "ograve": 0xF2,
	"oacute": 0xF3, "ocircumflex": 0xF4, "otilde": 0xF5, "odieresis": 0xF6,
	"divide": 0xF7, "oslash": 0xF8, "ugrave": 0xF9, "uacute": 0xFA,
	"ucircumflex": 0xFB, "udieresis": 0xFC, "yacute": 0xFD, "thorn": 0xFE,
	"ydieresis": 0xFF, "nobreakspace": 0xA0, "enfadingspace": 0x2002,
	"endash": 0x2013, "emdash": 0x2014, "bullet": 0x2022, "ellipsis": 0x2026,
	"quoteleft": 0x2018, "quoteright": 0x2019,
	"quotedblleft": 0x201C, "quotedblright": 0x201D,
	"dagger": 0x2020, "daggerdbl": 0x2021, "perthousand": 0x2030,
	"guilsinglleft": 0x2039, "guilsinglright": 0x203A, "Euro": 0x20AC,
	"trademark": 0x2122, "florin": 0x0192, "circumflex": 0x02C6,
	"tilde": 0x02DC, "Scaron": 0x0160, "scaron": 0x0161, "Zcaron": 0x017D,
	"zcaron": 0x017E, "OE": 0x0152, "oe": 0x0153, "Ydieresis": 0x0178,
	"fraction": 0x2044, "minute": 0x2032, "second": 0x2033,
}

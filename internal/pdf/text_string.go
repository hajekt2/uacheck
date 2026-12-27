package pdf

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"unicode/utf16"
	"unicode/utf8"
)

type TextEncoding string

const (
	TextPDFDoc  TextEncoding = "pdfdocencoding"
	TextUTF16BE TextEncoding = "utf16be"
	TextUTF8    TextEncoding = "utf8"
)

// LanguageEscape records a language change at a Unicode code-point offset in
// Text. Codes retain their source spelling; no document language is inferred.
type LanguageEscape struct {
	Offset   int    `json:"offset"`
	Language string `json:"language"`
	Country  string `json:"country,omitempty"`
}

type TextString struct {
	Encoding  TextEncoding     `json:"encoding"`
	Text      string           `json:"text"`
	Languages []LanguageEscape `json:"languages,omitempty"`
}

// TextStringError never includes source text. Offset is a byte offset in the
// original decoded PDF string, including its BOM. No partial Text is returned.
type TextStringError struct {
	Code   string
	Offset int
}

func (e *TextStringError) Error() string { return fmt.Sprintf("%s at byte %d", e.Code, e.Offset) }

// DecodeTextString decodes already unescaped/decrypted PDF string bytes. This
// is ISO 32000 syntax plumbing, not title selection or normalization.
func DecodeTextString(data []byte) (TextString, error) {
	result := TextString{Encoding: TextPDFDoc}
	pos := 0
	switch {
	case bytes.HasPrefix(data, []byte{0xfe, 0xff}):
		result.Encoding = TextUTF16BE
		pos = 2
	case bytes.HasPrefix(data, []byte{0xef, 0xbb, 0xbf}):
		result.Encoding = TextUTF8
		pos = 3
	}
	var text []rune
	fail := func(code string, offset int) (TextString, error) {
		return TextString{Encoding: result.Encoding}, &TextStringError{code, offset}
	}
	for pos < len(data) {
		start := pos
		var r rune
		switch result.Encoding {
		case TextPDFDoc:
			r = pdfDocEncoding[data[pos]]
			pos++
			if r < 0 {
				return fail("pdfdoc_undefined_byte", start)
			}
		case TextUTF8:
			value, n := utf8.DecodeRune(data[pos:])
			if value == utf8.RuneError && n == 1 {
				return fail("utf8_invalid", start)
			}
			r = value
			pos += n
		case TextUTF16BE:
			if len(data)-pos < 2 {
				return fail("utf16_truncated_unit", start)
			}
			u := binary.BigEndian.Uint16(data[pos:])
			pos += 2
			r = rune(u)
			if u >= 0xdc00 && u <= 0xdfff {
				return fail("utf16_unpaired_surrogate", start)
			}
			if u >= 0xd800 && u <= 0xdbff {
				if len(data)-pos < 2 {
					return fail("utf16_unpaired_surrogate", start)
				}
				low := binary.BigEndian.Uint16(data[pos:])
				if low < 0xdc00 || low > 0xdfff {
					return fail("utf16_unpaired_surrogate", start)
				}
				r = utf16.DecodeRune(r, rune(low))
				pos += 2
			}
		}
		if r != 0x1b || result.Encoding == TextPDFDoc {
			text = append(text, r)
			continue
		}
		// ISO 32000-2 7.9.2.2.2: the two/four code bytes are ASCII even in
		// UTF-16BE strings. Only the two ESCAPE delimiters use Unicode encoding.
		end := pos
		for end < len(data) && asciiLetter(data[end]) && end-pos < 5 {
			end++
		}
		n := end - pos
		if n != 2 && n != 4 {
			return fail("language_escape_invalid", start)
		}
		marker := []byte{0x1b}
		if result.Encoding == TextUTF16BE {
			marker = []byte{0, 0x1b}
		}
		if !bytes.HasPrefix(data[end:], marker) {
			return fail("language_escape_unterminated", start)
		}
		escape := LanguageEscape{Offset: len(text), Language: string(data[pos : pos+2])}
		if n == 4 {
			escape.Country = string(data[pos+2 : end])
		}
		result.Languages = append(result.Languages, escape)
		pos = end + len(marker)
	}
	result.Text = string(text)
	return result, nil
}

func asciiLetter(b byte) bool { return b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' }

// Own transcription of ISO 32000-1:2008 Annex D, Table D.2 (PDF 2.0 D.3),
// including the Unicode column's U+2212 at 0x8a. -1 marks every undefined
// position (Notes U), not U+FFFD. No library/vendor encoding table is used.
// https://opensource.adobe.com/dc-acrobat-sdk-docs/pdfstandards/PDF32000_2008.pdf
// https://pdf-issues.pdfa.org/32000-2-2020/clauseAnnexD.html
var pdfDocEncoding = [256]rune{
	-1, -1, -1, -1, -1, -1, -1, -1, -1, 0x0009, 0x000a, -1, -1, 0x000d, -1, -1,
	-1, -1, -1, -1, -1, -1, -1, -1, 0x02d8, 0x02c7, 0x02c6, 0x02d9, 0x02dd, 0x02db, 0x02da, 0x02dc,
	0x0020, 0x0021, 0x0022, 0x0023, 0x0024, 0x0025, 0x0026, 0x0027, 0x0028, 0x0029, 0x002a, 0x002b, 0x002c, 0x002d, 0x002e, 0x002f,
	0x0030, 0x0031, 0x0032, 0x0033, 0x0034, 0x0035, 0x0036, 0x0037, 0x0038, 0x0039, 0x003a, 0x003b, 0x003c, 0x003d, 0x003e, 0x003f,
	0x0040, 0x0041, 0x0042, 0x0043, 0x0044, 0x0045, 0x0046, 0x0047, 0x0048, 0x0049, 0x004a, 0x004b, 0x004c, 0x004d, 0x004e, 0x004f,
	0x0050, 0x0051, 0x0052, 0x0053, 0x0054, 0x0055, 0x0056, 0x0057, 0x0058, 0x0059, 0x005a, 0x005b, 0x005c, 0x005d, 0x005e, 0x005f,
	0x0060, 0x0061, 0x0062, 0x0063, 0x0064, 0x0065, 0x0066, 0x0067, 0x0068, 0x0069, 0x006a, 0x006b, 0x006c, 0x006d, 0x006e, 0x006f,
	0x0070, 0x0071, 0x0072, 0x0073, 0x0074, 0x0075, 0x0076, 0x0077, 0x0078, 0x0079, 0x007a, 0x007b, 0x007c, 0x007d, 0x007e, -1,
	0x2022, 0x2020, 0x2021, 0x2026, 0x2014, 0x2013, 0x0192, 0x2044, 0x2039, 0x203a, 0x2212, 0x2030, 0x201e, 0x201c, 0x201d, 0x2018,
	0x2019, 0x201a, 0x2122, 0xfb01, 0xfb02, 0x0141, 0x0152, 0x0160, 0x0178, 0x017d, 0x0131, 0x0142, 0x0153, 0x0161, 0x017e, -1,
	0x20ac, 0x00a1, 0x00a2, 0x00a3, 0x00a4, 0x00a5, 0x00a6, 0x00a7, 0x00a8, 0x00a9, 0x00aa, 0x00ab, 0x00ac, -1, 0x00ae, 0x00af,
	0x00b0, 0x00b1, 0x00b2, 0x00b3, 0x00b4, 0x00b5, 0x00b6, 0x00b7, 0x00b8, 0x00b9, 0x00ba, 0x00bb, 0x00bc, 0x00bd, 0x00be, 0x00bf,
	0x00c0, 0x00c1, 0x00c2, 0x00c3, 0x00c4, 0x00c5, 0x00c6, 0x00c7, 0x00c8, 0x00c9, 0x00ca, 0x00cb, 0x00cc, 0x00cd, 0x00ce, 0x00cf,
	0x00d0, 0x00d1, 0x00d2, 0x00d3, 0x00d4, 0x00d5, 0x00d6, 0x00d7, 0x00d8, 0x00d9, 0x00da, 0x00db, 0x00dc, 0x00dd, 0x00de, 0x00df,
	0x00e0, 0x00e1, 0x00e2, 0x00e3, 0x00e4, 0x00e5, 0x00e6, 0x00e7, 0x00e8, 0x00e9, 0x00ea, 0x00eb, 0x00ec, 0x00ed, 0x00ee, 0x00ef,
	0x00f0, 0x00f1, 0x00f2, 0x00f3, 0x00f4, 0x00f5, 0x00f6, 0x00f7, 0x00f8, 0x00f9, 0x00fa, 0x00fb, 0x00fc, 0x00fd, 0x00fe, 0x00ff,
}

// PDFDocRune returns the Unicode scalar of one PDFDocEncoding byte and whether
// the byte is defined by Table D.2. A consumer that owns a different rule for
// the undefined positions reads the boolean and decides those positions itself.
func PDFDocRune(b byte) (rune, bool) {
	r := pdfDocEncoding[b]
	return r, r >= 0
}

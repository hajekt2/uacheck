package xmlsyntax

import "unicode/utf8"

// Char [2], NameStartChar [4] and NameChar [4a] from XML 1.0 Fifth Edition.
// Namespaces [4, 7-11] excludes colons from each NCName in a QName.
func character(r rune) bool {
	return r == 0x9 || r == 0xa || r == 0xd || r >= 0x20 && r <= 0xd7ff ||
		r >= 0xe000 && r <= 0xfffd || r >= 0x10000 && r <= 0x10ffff
}

func nameStart(r rune) bool {
	return r == '_' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' ||
		r >= 0xc0 && r <= 0xd6 || r >= 0xd8 && r <= 0xf6 || r >= 0xf8 && r <= 0x2ff ||
		r >= 0x370 && r <= 0x37d || r >= 0x37f && r <= 0x1fff || r >= 0x200c && r <= 0x200d ||
		r >= 0x2070 && r <= 0x218f || r >= 0x2c00 && r <= 0x2fef || r >= 0x3001 && r <= 0xd7ff ||
		r >= 0xf900 && r <= 0xfdcf || r >= 0xfdf0 && r <= 0xfffd || r >= 0x10000 && r <= 0xeffff
}

func nameChar(r rune) bool {
	return nameStart(r) || r == '-' || r == '.' || r >= '0' && r <= '9' ||
		r == 0xb7 || r >= 0x300 && r <= 0x36f || r >= 0x203f && r <= 0x2040
}

func (p *parser) ncname() string {
	start := p.pos
	for p.pos < len(p.data) {
		r, width := utf8.DecodeRuneInString(p.data[p.pos:])
		if p.pos == start && !nameStart(r) || !nameChar(r) {
			break
		}
		p.pos += width
	}
	return p.data[start:p.pos]
}

func (p *parser) qname() (string, error) {
	start := p.pos
	if p.ncname() == "" {
		return "", ErrSyntax
	}
	if p.take(":") && p.ncname() == "" {
		return "", ErrSyntax
	}
	return p.data[start:p.pos], nil
}

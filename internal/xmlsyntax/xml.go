// Package xmlsyntax checks XML 1.0 (Fifth Edition) and Namespaces in XML 1.0
// (Third Edition) well-formedness before an application selects XMP properties.
// It accepts UTF-8 only, forbids DTDs and has owned size/depth limits. It does
// not implement recovery or validation semantics.
package xmlsyntax

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"
)

const (
	MaxBytes = 1 << 20
	MaxDepth = 64
	xmlURI   = "http://www.w3.org/XML/1998/namespace"
	xmlnsURI = "http://www.w3.org/2000/xmlns/"
)

var (
	ErrSyntax   = errors.New("XML is not namespace-well-formed")
	ErrDoctype  = errors.New("XML DOCTYPE is excluded")
	ErrEncoding = errors.New("XML encoding is not UTF-8")
	ErrVersion  = errors.New("XML version is not 1.0")
	ErrSize     = errors.New("XML byte limit exceeded")
	ErrDepth    = errors.New("XML depth limit exceeded")
)

type element struct {
	name       string
	namespaces map[string]string // Only declarations on this element.
}

type parser struct {
	data  string
	pos   int
	stack []element
}

// Check follows document [1], prolog [22], Misc [27] and content [43].
// DTDs are excluded, so only predefined entities and character references can
// occur. No external input is read. Errors contain no document content.
// https://www.w3.org/TR/2008/REC-xml-20081126/
// https://www.w3.org/TR/2009/REC-xml-names-20091208/
func Check(ctx context.Context, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(data) > MaxBytes {
		return ErrSize
	}
	if !utf8.Valid(data) {
		return ErrSyntax
	}
	p := parser{data: string(data)}
	for i, r := range p.data {
		if i%4096 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		if !character(r) {
			return ErrSyntax
		}
	}
	p.take("\ufeff") // A UTF-8 signature is allowed only at byte zero.
	if strings.HasPrefix(p.data[p.pos:], "<?xml") && len(p.data)-p.pos > 5 && space(p.data[p.pos+5]) {
		if err := p.declaration(); err != nil {
			return err
		}
	}
	root := false
	for p.pos < len(p.data) {
		if err := ctx.Err(); err != nil {
			return err
		}
		var err error
		switch {
		case p.take("<!--"):
			err = p.comment()
		case p.take("<?"):
			err = p.instruction()
		case strings.HasPrefix(p.data[p.pos:], "<!DOCTYPE"):
			if len(p.stack) != 0 || root {
				return ErrSyntax
			}
			return ErrDoctype
		case len(p.stack) == 0 && p.skipSpace():
			continue
		case len(p.stack) == 0 && root:
			return ErrSyntax
		case p.take("</"):
			err = p.endTag()
		case p.take("<![CDATA["):
			if len(p.stack) == 0 {
				return ErrSyntax
			}
			err = p.until("]]>")
		case p.take("<"):
			err = p.startTag()
			root = true
		case len(p.stack) != 0:
			err = p.text()
		default:
			return ErrSyntax
		}
		if err != nil {
			return err
		}
	}
	if !root || len(p.stack) != 0 {
		return ErrSyntax
	}
	return nil
}

func (p *parser) take(s string) bool {
	if !strings.HasPrefix(p.data[p.pos:], s) {
		return false
	}
	p.pos += len(s)
	return true
}

func space(b byte) bool { return b == ' ' || b == '\t' || b == '\r' || b == '\n' }

func (p *parser) skipSpace() bool {
	start := p.pos
	for p.pos < len(p.data) && space(p.data[p.pos]) {
		p.pos++
	}
	return p.pos != start
}

func (p *parser) until(delimiter string) error {
	end := strings.Index(p.data[p.pos:], delimiter)
	if end < 0 {
		return ErrSyntax
	}
	p.pos += end + len(delimiter)
	return nil
}

// Comment [15] forbids both internal "--" and a trailing hyphen.
func (p *parser) comment() error {
	if err := p.until("--"); err != nil || !p.take(">") {
		return ErrSyntax
	}
	return nil
}

// PI [16-17]; Namespaces section 7 requires an NCName target.
func (p *parser) instruction() error {
	target := p.ncname()
	if target == "" || strings.EqualFold(target, "xml") {
		return ErrSyntax
	}
	if p.take("?>") {
		return nil
	}
	if !p.skipSpace() {
		return ErrSyntax
	}
	return p.until("?>")
}

// XMLDecl [23-26, 32, 80-81]. Its pseudo-attributes have a fixed order;
// references and extra attributes are forbidden. Check calls this only first.
func (p *parser) declaration() error {
	p.take("<?xml")
	if !p.skipSpace() {
		return ErrSyntax
	}
	stage := 0
	non10 := false
	for {
		name, err := p.qname()
		if err != nil {
			return err
		}
		start := p.pos
		value, err := p.attributeValue()
		if err != nil {
			return err
		}
		if strings.Contains(p.data[start:p.pos], "&") {
			return ErrSyntax
		}
		// Unlike AttValue, declaration literals cannot contain references.
		// All permitted values below contain only literal ASCII characters.
		switch {
		case stage == 0 && name == "version" && value == "1.0":
			stage = 1
		case stage == 0 && name == "version" && isXMLVersion1x(value):
			non10 = true
			stage = 1
		case stage == 1 && name == "encoding":
			if !strings.EqualFold(value, "utf-8") {
				return ErrEncoding
			}
			stage = 2
		case (stage == 1 || stage == 2) && name == "standalone" && (value == "yes" || value == "no"):
			stage = 3
		default:
			return ErrSyntax
		}
		hasSpace := p.skipSpace()
		if p.take("?>") {
			if non10 {
				return ErrVersion
			}
			return nil
		}
		if !hasSpace {
			return ErrSyntax
		}
	}
}

// isXMLVersion1x matches XML 1.0 Fifth Edition [26] VersionNum ::= '1.' [0-9]+.
func isXMLVersion1x(v string) bool {
	if len(v) < 3 || v[0] != '1' || v[1] != '.' {
		return false
	}
	for i := 2; i < len(v); i++ {
		if v[i] < '0' || v[i] > '9' {
			return false
		}
	}
	return true
}

// CharData [14] and Reference [67-69] occur only in element content.
func (p *parser) text() error {
	for p.pos < len(p.data) && p.data[p.pos] != '<' {
		if strings.HasPrefix(p.data[p.pos:], "]]>") {
			return ErrSyntax
		}
		if p.take("&") {
			if _, err := p.reference(); err != nil {
				return err
			}
		} else {
			p.pos++ // The complete UTF-8/Char check ran before scanning markup.
		}
	}
	return nil
}

// Attribute [41], Eq [25] and AttValue [10], including section 3.3.3's
// normalization. Literal CRLF becomes one space; referenced whitespace stays
// literal. This distinction matters when comparing namespace names.
func (p *parser) attributeValue() (string, error) {
	p.skipSpace()
	if !p.take("=") {
		return "", ErrSyntax
	}
	p.skipSpace()
	if p.pos == len(p.data) || p.data[p.pos] != '\'' && p.data[p.pos] != '"' {
		return "", ErrSyntax
	}
	quote := p.data[p.pos]
	p.pos++
	var value strings.Builder
	for p.pos < len(p.data) {
		b := p.data[p.pos]
		p.pos++
		switch b {
		case quote:
			return value.String(), nil
		case '<':
			return "", ErrSyntax
		case '&':
			r, err := p.reference()
			if err != nil {
				return "", err
			}
			value.WriteRune(r)
		case '\r':
			p.take("\n")
			value.WriteByte(' ')
		case '\n', '\t':
			value.WriteByte(' ')
		default:
			value.WriteByte(b)
		}
	}
	return "", ErrSyntax
}

func (p *parser) reference() (rune, error) {
	if !p.take("#") {
		name := p.ncname()
		if !p.take(";") {
			return 0, ErrSyntax
		}
		switch name {
		case "amp":
			return '&', nil
		case "lt":
			return '<', nil
		case "gt":
			return '>', nil
		case "apos":
			return '\'', nil
		case "quot":
			return '"', nil
		}
		return 0, ErrSyntax
	}
	base := rune(10)
	if p.take("x") {
		base = 16
	}
	start, value := p.pos, rune(0)
	for p.pos < len(p.data) && p.data[p.pos] != ';' {
		b, digit := p.data[p.pos], rune(-1)
		switch {
		case b >= '0' && b <= '9':
			digit = rune(b - '0')
		case b >= 'a' && b <= 'f':
			digit = rune(b-'a') + 10
		case b >= 'A' && b <= 'F':
			digit = rune(b-'A') + 10
		}
		if digit < 0 || digit >= base || value > (utf8.MaxRune-digit)/base {
			return 0, ErrSyntax
		}
		value = value*base + digit
		p.pos++
	}
	if p.pos == start || !p.take(";") || !character(value) {
		return 0, ErrSyntax
	}
	return value, nil
}

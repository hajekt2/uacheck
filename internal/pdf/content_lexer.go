package pdf

import (
	"encoding/hex"
	"fmt"
	"strconv"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// This lexer has no object-reference production. Content operands are direct
// objects. String bytes are never interpreted as operators. The font reader
// observes showing operands separately from PDF metadata text strings.
type contentLexer struct {
	data           []byte
	pos            int
	charge         func(int) bool
	ends           []int
	segment        int
	nextScanCharge int
	// retained counts the values read since the last operator; maxRetained > 0 bounds it.
	retained, maxRetained int
	// accept, if set, is asked before each value is read.
	accept func() bool
}

// Each Contents segment ends a lexical token. Containers may span segments
// between tokens; words, strings and opaque image data may not.
func (l *contentLexer) limit() int {
	if len(l.ends) > 0 {
		return l.ends[l.segment]
	}
	return len(l.data)
}

func (l *contentLexer) advanceSegment() {
	for l.pos == l.limit() && l.segment+1 < len(l.ends) {
		l.segment++
	}
}

// Lexing spends work by the bytes it reads: one unit per KiB for every token,
// string, name and comment byte, with depth checked whenever literal-string
// nesting increases. Bytes remain independently bounded, so token density no
// longer spends graph nodes a document's size does not need.
func (l *contentLexer) scan(depth int) bool {
	if l.pos < l.nextScanCharge {
		return true
	}
	l.nextScanCharge = l.pos + 1024
	return l.charge(depth)
}

func (l *contentLexer) space() bool {
	for l.pos < len(l.data) {
		l.advanceSegment()
		if !l.scan(0) {
			return false
		}
		if rawPDFSpace(l.data[l.pos]) {
			l.pos++
			continue
		}
		if l.data[l.pos] != '%' {
			break
		}
		for l.pos < l.limit() && l.data[l.pos] != '\r' && l.data[l.pos] != '\n' {
			if !l.scan(0) {
				return false
			}
			l.pos++
		}
	}
	return true
}

func (l *contentLexer) word() string {
	start := l.pos
	for l.pos < l.limit() && !rawPDFDelimiter(l.data[l.pos]) {
		if !l.scan(0) {
			break
		}
		l.pos++
	}
	return string(l.data[start:l.pos])
}

func (l *contentLexer) value(depth int) (SyntaxValue, error) {
	if !l.space() {
		return SyntaxValue{}, fmt.Errorf("content_limit")
	}
	if l.accept != nil && !l.accept() {
		return SyntaxValue{}, fmt.Errorf("content_limit")
	}
	if l.maxRetained > 0 {
		if l.retained++; l.retained > l.maxRetained {
			return SyntaxValue{}, fmt.Errorf("content_limit")
		}
	}
	if l.pos == len(l.data) {
		return SyntaxValue{}, fmt.Errorf("operand_truncated")
	}
	b := l.data[l.pos]
	l.pos++
	switch b {
	case '/':
		name, err := types.DecodeName(l.word())
		if err != nil {
			err = fmt.Errorf("name_invalid")
		}
		return SyntaxValue{Kind: "name", Name: name}, err
	case '(':
		start := l.pos
		nesting := 1
		for l.pos < l.limit() && nesting > 0 {
			if !l.scan(depth + nesting) {
				return SyntaxValue{}, fmt.Errorf("content_limit")
			}
			b = l.data[l.pos]
			l.pos++
			if b == '\\' {
				if l.pos < l.limit() {
					l.pos++
				}
			} else if b == '(' {
				nesting++
				if !l.charge(depth + nesting) {
					return SyntaxValue{}, fmt.Errorf("content_limit")
				}
			} else if b == ')' {
				nesting--
			}
		}
		if nesting != 0 {
			return SyntaxValue{}, fmt.Errorf("literal_truncated")
		}
		decoded, err := unescapeLiteralString(string(l.data[start : l.pos-1]))
		if err != nil {
			err = fmt.Errorf("literal_invalid")
		}
		return SyntaxValue{Kind: "string", Bytes: decoded}, err
	case '<':
		if l.pos < l.limit() && l.data[l.pos] == '<' {
			// A container spends one unit where it opens, so nesting stays
			// depth-checked without charging every member.
			if !l.charge(depth) {
				return SyntaxValue{}, fmt.Errorf("content_limit")
			}
			l.pos++
			v := SyntaxValue{Kind: "dictionary", Dict: map[string]SyntaxValue{}}
			for l.space() && l.pos < len(l.data) {
				if l.data[l.pos] == '>' && l.pos+1 < l.limit() && l.data[l.pos+1] == '>' {
					l.pos += 2
					return v, nil
				}
				key, err := l.value(depth + 1)
				if err != nil && err.Error() == "content_limit" {
					return v, err
				}
				if err != nil || key.Kind != "name" {
					return v, fmt.Errorf("dictionary_key_invalid")
				}
				item, err := l.value(depth + 1)
				if err != nil {
					return v, err
				}
				if _, ok := v.Dict[key.Name]; ok {
					return v, fmt.Errorf("duplicate_property_key")
				}
				v.Dict[key.Name] = item
			}
			return v, fmt.Errorf("dictionary_truncated")
		}
		start := l.pos
		for l.pos < l.limit() {
			if !l.scan(depth) {
				return SyntaxValue{}, fmt.Errorf("content_limit")
			}
			b = l.data[l.pos]
			l.pos++
			if b == '>' {
				digits := make([]byte, 0, l.pos-start)
				for _, c := range l.data[start : l.pos-1] {
					if !rawPDFSpace(c) {
						digits = append(digits, c)
					}
				}
				if len(digits)%2 != 0 {
					digits = append(digits, '0')
				}
				decoded, err := hex.DecodeString(string(digits))
				return SyntaxValue{Kind: "string", Bytes: decoded}, err
			}
			if !rawPDFSpace(b) && !(b >= '0' && b <= '9' || b >= 'A' && b <= 'F' || b >= 'a' && b <= 'f') {
				return SyntaxValue{}, fmt.Errorf("hex_invalid")
			}
		}
		return SyntaxValue{}, fmt.Errorf("hex_truncated")
	case '[':
		if !l.charge(depth) {
			return SyntaxValue{}, fmt.Errorf("content_limit")
		}
		v := SyntaxValue{Kind: "array"}
		for l.space() && l.pos < len(l.data) {
			if l.data[l.pos] == ']' {
				l.pos++
				return v, nil
			}
			item, err := l.value(depth + 1)
			if err != nil {
				return v, err
			}
			v.Array = append(v.Array, item)
		}
		return v, fmt.Errorf("array_truncated")
	default:
		l.pos--
		word := l.word()
		switch word {
		case "null":
			return SyntaxValue{Kind: "null"}, nil
		case "true", "false":
			return SyntaxValue{Kind: "boolean", Boolean: word == "true"}, nil
		}
		if looksLikeInteger(word) {
			if n, err := strconv.ParseInt(word, 10, 64); err == nil {
				return SyntaxValue{Kind: "integer", Integer: &n}, nil
			}
		}
		if validPDFReal([]byte(word)) {
			if n, err := strconv.ParseFloat(word, 64); err == nil {
				return SyntaxValue{Kind: "real", Number: n}, nil
			}
		}
		return SyntaxValue{}, fmt.Errorf("operand_invalid")
	}
}

func contentOperand(b byte) bool {
	return b == '/' || b == '(' || b == '<' || b == '[' || b == '+' || b == '-' || b == '.' || b >= '0' && b <= '9'
}

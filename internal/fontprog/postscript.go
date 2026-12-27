package fontprog

import (
	"bytes"
	"strconv"
	"strings"
)

// The subset of PostScript syntax a Type 1 program is written in. Nothing is
// executed.

type psKind int

const (
	psEOF  psKind = iota
	psName        // literal name, without the slash
	psWord        // executable name, number or delimiter such as [ or {
	psText        // string
)

type psToken struct {
	kind psKind
	text []byte
}

func (t psToken) is(word string) bool { return t.kind == psWord && string(t.text) == word }

func (t psToken) integer() (int, bool) {
	if t.kind != psWord {
		return 0, false
	}
	v, err := strconv.Atoi(string(t.text))
	return v, err == nil
}

type psLexer struct {
	data []byte
	pos  int
}

func psSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\f' || c == 0
}

func psDelimiter(c byte) bool { return strings.IndexByte("()<>[]{}/%", c) >= 0 }

func (l *psLexer) regular() []byte {
	start := l.pos
	for l.pos < len(l.data) && !psSpace(l.data[l.pos]) && !psDelimiter(l.data[l.pos]) {
		l.pos++
	}
	return l.data[start:l.pos]
}

func (l *psLexer) next() (psToken, error) {
	for l.pos < len(l.data) {
		switch c := l.data[l.pos]; {
		case psSpace(c):
			l.pos++
		case c == '%':
			for l.pos < len(l.data) && l.data[l.pos] != '\n' && l.data[l.pos] != '\r' {
				l.pos++
			}
		case c == '(':
			return l.str()
		case c == '<':
			return l.angle()
		case c == '/':
			l.pos++
			name := l.regular()
			if len(name) > maxNameBytes {
				return psToken{}, exceeded("name of %d bytes", len(name))
			}
			return psToken{psName, name}, nil
		case c == '>' && l.pos+1 < len(l.data) && l.data[l.pos+1] == '>':
			l.pos += 2
			return psToken{psWord, l.data[l.pos-2 : l.pos]}, nil
		case c == ')' || c == '>':
			return psToken{}, malformed("unbalanced %q", c)
		case psDelimiter(c):
			l.pos++
			return psToken{psWord, l.data[l.pos-1 : l.pos]}, nil
		default:
			return psToken{psWord, l.regular()}, nil
		}
	}
	return psToken{}, nil
}

func (l *psLexer) str() (psToken, error) {
	start, depth := l.pos, 0
	for ; l.pos < len(l.data); l.pos++ {
		switch l.data[l.pos] {
		case '\\':
			l.pos++
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				l.pos++
				return psToken{psText, l.data[start:l.pos]}, nil
			}
		}
	}
	return psToken{}, malformed("string not closed")
}

func (l *psLexer) angle() (psToken, error) {
	start := l.pos
	l.pos++
	if l.pos < len(l.data) && l.data[l.pos] == '<' {
		l.pos++
		return psToken{psWord, l.data[start:l.pos]}, nil
	}
	end := bytes.IndexByte(l.data[l.pos:], '>')
	if end < 0 {
		return psToken{}, malformed("hex string not closed")
	}
	l.pos += end + 1
	return psToken{psText, l.data[start:l.pos]}, nil
}

// binary takes the n raw bytes that follow the one separator after a read
// operator.
func (l *psLexer) binary(n int) ([]byte, error) {
	if n < 0 || l.pos >= len(l.data) || n > len(l.data)-l.pos-1 {
		return nil, malformed("binary data truncated")
	}
	start := l.pos + 1
	l.pos = start + n
	return l.data[start:l.pos:l.pos], nil
}

// match consumes the next tokens when each satisfies its test, and otherwise
// leaves the position unchanged.
func (l *psLexer) match(tests ...func(psToken) bool) ([]psToken, bool, error) {
	mark := l.pos
	tokens := make([]psToken, len(tests))
	for i, test := range tests {
		t, err := l.next()
		if err != nil {
			return nil, false, err
		}
		if !test(t) {
			l.pos = mark
			return nil, false, nil
		}
		tokens[i] = t
	}
	return tokens, true, nil
}

func isWord(word string) func(psToken) bool {
	return func(t psToken) bool { return t.is(word) }
}

func isInteger(t psToken) bool { _, ok := t.integer(); return ok }
func isName(t psToken) bool    { return t.kind == psName }
func isAnyWord(t psToken) bool { return t.kind == psWord }

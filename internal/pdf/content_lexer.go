package pdf

import (
	"fmt"
	"strconv"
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
	// store lends the memory for operands. Without one, only value can be used.
	store *operandStore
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
		if len(l.ends) > 0 {
			l.advanceSegment()
		}
		if l.pos >= l.nextScanCharge && !l.scan(0) {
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

func (l *contentLexer) word() string { return string(l.token()) }

// token returns the bytes up to the next delimiter as they stand in the data.
func (l *contentLexer) token() []byte {
	start, limit := l.pos, l.limit()
	for l.pos < limit && !pdfDelimiters[l.data[l.pos]] {
		if l.pos >= l.nextScanCharge && !l.scan(0) {
			break
		}
		l.pos++
	}
	return l.data[start:l.pos]
}

// pdfDelimiters is rawPDFDelimiter as a table.
var pdfDelimiters = func() (table [256]bool) {
	for b := range table {
		table[b] = rawPDFDelimiter(byte(b))
	}
	return table
}()

// value reads one value that the caller can keep.
func (l *contentLexer) value(depth int) (v SyntaxValue, err error) {
	err = l.read(&v, depth, false)
	return v, err
}

// operand reads one value into the list of operands of the store. The memory of the value
// is lent, see operandStore.
func (l *contentLexer) operand() error {
	s := l.store
	s.operands = append(s.operands, SyntaxValue{})
	err := l.read(&s.operands[len(s.operands)-1], 0, true)
	if err != nil {
		s.operands = s.operands[:len(s.operands)-1]
	}
	return err
}

// read reads one value into v, which is empty. Lend says that the memory for it can come
// from the store.
func (l *contentLexer) read(v *SyntaxValue, depth int, lend bool) error {
	if !l.space() {
		return fmt.Errorf("content_limit")
	}
	if l.accept != nil && !l.accept() {
		return fmt.Errorf("content_limit")
	}
	if l.maxRetained > 0 {
		if l.retained++; l.retained > l.maxRetained {
			return fmt.Errorf("content_limit")
		}
	}
	if l.pos == len(l.data) {
		return fmt.Errorf("operand_truncated")
	}
	b := l.data[l.pos]
	l.pos++
	switch b {
	case '/':
		name, err := l.name(l.token())
		if err != nil {
			err = fmt.Errorf("name_invalid")
		}
		v.Kind, v.Name = "name", name
		return err
	case '(':
		start, limit := l.pos, l.limit()
		nesting, plain := 1, true
		for l.pos < limit && nesting > 0 {
			if l.pos >= l.nextScanCharge && !l.scan(depth+nesting) {
				return fmt.Errorf("content_limit")
			}
			b = l.data[l.pos]
			l.pos++
			switch b {
			case '\\':
				plain = false
				if l.pos < limit {
					l.pos++
				}
			case '\r':
				plain = false
			case '(':
				nesting++
				if !l.charge(depth + nesting) {
					return fmt.Errorf("content_limit")
				}
			case ')':
				nesting--
			}
		}
		if nesting != 0 {
			return fmt.Errorf("literal_truncated")
		}
		v.Kind, v.Bytes = "string", l.literal(l.data[start:l.pos-1], plain, lend)
		return nil
	case '<':
		if l.pos < l.limit() && l.data[l.pos] == '<' {
			// A container spends one unit where it opens, so nesting stays
			// depth-checked without charging every member.
			if !l.charge(depth) {
				return fmt.Errorf("content_limit")
			}
			l.pos++
			v.Kind, v.Dict = "dictionary", map[string]SyntaxValue{}
			for l.space() && l.pos < len(l.data) {
				if l.data[l.pos] == '>' && l.pos+1 < l.limit() && l.data[l.pos+1] == '>' {
					l.pos += 2
					return nil
				}
				key, err := l.value(depth + 1)
				if err != nil && err.Error() == "content_limit" {
					return err
				}
				if err != nil || key.Kind != "name" {
					return fmt.Errorf("dictionary_key_invalid")
				}
				item, err := l.value(depth + 1)
				if err != nil {
					return err
				}
				if _, ok := v.Dict[key.Name]; ok {
					return fmt.Errorf("duplicate_property_key")
				}
				v.Dict[key.Name] = item
			}
			return fmt.Errorf("dictionary_truncated")
		}
		start := l.pos
		for l.pos < l.limit() {
			if l.pos >= l.nextScanCharge && !l.scan(depth) {
				return fmt.Errorf("content_limit")
			}
			b = l.data[l.pos]
			l.pos++
			if b == '>' {
				v.Kind, v.Bytes = "string", l.hexadecimal(l.data[start:l.pos-1], lend)
				return nil
			}
			if !rawPDFSpace(b) && !(b >= '0' && b <= '9' || b >= 'A' && b <= 'F' || b >= 'a' && b <= 'f') {
				return fmt.Errorf("hex_invalid")
			}
		}
		return fmt.Errorf("hex_truncated")
	case '[':
		if !l.charge(depth) {
			return fmt.Errorf("content_limit")
		}
		v.Kind = "array"
		// Only one array at a time can grow in the store, so one within another has its own
		// memory.
		members := &v.Array
		first := 0
		if lend && depth == 0 {
			members = &l.store.members
			first = len(*members)
		}
		for l.space() && l.pos < len(l.data) {
			if l.data[l.pos] == ']' {
				l.pos++
				if n := len(*members); n > first {
					v.Array = (*members)[first:n:n]
				}
				return nil
			}
			*members = append(*members, SyntaxValue{})
			if err := l.read(&(*members)[len(*members)-1], depth+1, lend); err != nil {
				return err
			}
		}
		return fmt.Errorf("array_truncated")
	default:
		l.pos--
		word := l.token()
		if integer, number, real, ok := shortNumber(word); ok {
			if real {
				v.Kind, v.Number = "real", number
			} else {
				v.Kind, v.Integer = "integer", l.integer(integer)
			}
			return nil
		}
		switch string(word) {
		case "null":
			v.Kind = "null"
			return nil
		case "true", "false":
			v.Kind, v.Boolean = "boolean", len(word) == len("true")
			return nil
		}
		v.Long = len(word) > maxNumberLength
		if looksLikeInteger(string(word)) {
			if n, err := strconv.ParseInt(string(word), 10, 64); err == nil {
				v.Kind, v.Integer = "integer", l.integer(n)
				return nil
			}
		}
		if validPDFReal(word) {
			if n, err := strconv.ParseFloat(string(word), 64); err == nil {
				v.Kind, v.Number = "real", n
				return nil
			}
		}
		return fmt.Errorf("operand_invalid")
	}
}

func contentOperand(b byte) bool {
	return b == '/' || b == '(' || b == '<' || b == '[' || b == '+' || b == '-' || b == '.' || b >= '0' && b <= '9'
}

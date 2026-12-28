package pdf

import (
	"bytes"
	"errors"
	"math"
	"strconv"
)

var (
	errContentLimit     = errors.New("content_limit")
	errOperandTruncated = errors.New("operand_truncated")
	errNameInvalid      = errors.New("name_invalid")
	errLiteralTruncated = errors.New("literal_truncated")
	errDictKeyInvalid   = errors.New("dictionary_key_invalid")
	errDupPropertyKey   = errors.New("duplicate_property_key")
	errDictTruncated    = errors.New("dictionary_truncated")
	errHexInvalid       = errors.New("hex_invalid")
	errHexTruncated     = errors.New("hex_truncated")
	errArrayTruncated   = errors.New("array_truncated")
	errOperandInvalid   = errors.New("operand_invalid")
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
	// acceptG, if set, spends stepsPerValue before each value is read.
	acceptG *graphReader
	// store lends the flat memory for operands. Without one, value lazily creates a scratch store.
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
	data := l.data
	n := len(data)
	for l.pos < n {
		if len(l.ends) > 0 {
			l.advanceSegment()
		}
		if l.pos >= l.nextScanCharge && !l.scan(0) {
			return false
		}
		limit := n
		if len(l.ends) > 0 {
			limit = l.ends[l.segment]
		}
		end := min(limit, l.nextScanCharge)
		p := l.pos
		for p < end && pdfSpaces[data[p]] {
			p++
		}
		l.pos = p
		if p == end {
			continue
		}
		if data[p] != '%' {
			break
		}
		for l.pos < limit && data[l.pos] != '\r' && data[l.pos] != '\n' {
			if l.pos >= l.nextScanCharge && !l.scan(0) {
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
	data := l.data
	start, limit := l.pos, l.limit()
	for l.pos < limit {
		end := min(limit, l.nextScanCharge)
		p := l.pos
		for p < end && !pdfDelimiters[data[p]] {
			p++
		}
		l.pos = p
		if p == limit || pdfDelimiters[data[p]] {
			break
		}
		if !l.scan(0) {
			break
		}
	}
	return data[start:l.pos]
}

// pdfDelimiters and pdfSpaces are lookup tables for rawPDFDelimiter and rawPDFSpace.
var pdfDelimiters = func() (table [256]bool) {
	for b := range table {
		table[b] = rawPDFDelimiter(byte(b))
	}
	return table
}()

var pdfSpaces = func() (table [256]bool) {
	for b := range table {
		table[b] = rawPDFSpace(byte(b))
	}
	return table
}()

var literalSpecial = [256]bool{
	'\\': true,
	'\r': true,
	'(':  true,
	')':  true,
}

// value reads one value that the caller can keep as an owned SyntaxValue.
func (l *contentLexer) value(depth int) (SyntaxValue, error) {
	s := l.store
	if s == nil {
		s = &operandStore{}
		l.store = s
	}
	bLen, mLen, tLen := len(s.bytes), len(s.members), len(s.tmp)
	v, err := l.readFlat(s, depth)
	if err != nil {
		s.bytes, s.members, s.tmp = s.bytes[:bLen], s.members[:mLen], s.tmp[:tLen]
		return SyntaxValue{}, err
	}
	sv := s.SyntaxValue(v)
	s.bytes, s.members, s.tmp = s.bytes[:bLen], s.members[:mLen], s.tmp[:tLen]
	return sv, nil
}

// operand reads one flat value into the list of operands of the store.
func (l *contentLexer) operand() error {
	s := l.store
	v, err := l.readFlat(s, 0)
	if err != nil {
		return err
	}
	s.operands = append(s.operands, v)
	return nil
}

// readFlat reads one flat operand value into s.
func (l *contentLexer) readFlat(s *operandStore, depth int) (ContentValue, error) {
	if !l.space() {
		return ContentValue{}, errContentLimit
	}
	if l.acceptG != nil && !l.acceptG.spend(stepsPerValue) {
		return ContentValue{}, errContentLimit
	}
	if l.maxRetained > 0 {
		if l.retained++; l.retained > l.maxRetained {
			return ContentValue{}, errContentLimit
		}
	}
	if l.pos == len(l.data) {
		return ContentValue{}, errOperandTruncated
	}
	data := l.data
	b := data[l.pos]
	l.pos++
	switch b {
	case '/':
		from := len(s.bytes)
		var ok bool
		s.bytes, ok = appendDecodedName(s.bytes, l.token())
		if !ok {
			s.bytes = s.bytes[:from]
			return ContentValue{}, errNameInvalid
		}
		return ContentValue{Kind: KindName, bits: packRange(from, len(s.bytes)-from)}, nil
	case '(':
		start, limit := l.pos, l.limit()
		nesting, plain := 1, true
		for l.pos < limit && nesting > 0 {
			end := min(limit, l.nextScanCharge)
			p := l.pos
			for p < end && !literalSpecial[data[p]] {
				p++
			}
			l.pos = p
			if p == limit {
				break
			}
			if p >= l.nextScanCharge && !l.scan(depth+nesting) {
				return ContentValue{}, errContentLimit
			}
			b = data[l.pos]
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
					return ContentValue{}, errContentLimit
				}
			case ')':
				nesting--
			}
		}
		if nesting != 0 {
			return ContentValue{}, errLiteralTruncated
		}
		from := len(s.bytes)
		raw := data[start : l.pos-1]
		if plain {
			s.bytes = append(s.bytes, raw...)
		} else {
			s.bytes = appendLiteralString(s.bytes, raw)
		}
		return ContentValue{Kind: KindString, bits: packRange(from, len(s.bytes)-from)}, nil
	case '<':
		if l.pos < l.limit() && data[l.pos] == '<' {
			// A container spends one unit where it opens, so nesting stays
			// depth-checked without charging every member.
			if !l.charge(depth) {
				return ContentValue{}, errContentLimit
			}
			l.pos++
			base := len(s.tmp)
			var seen map[string]struct{}
			for l.space() && l.pos < len(data) {
				if data[l.pos] == '>' && l.pos+1 < l.limit() && data[l.pos+1] == '>' {
					l.pos += 2
					return s.seal(KindDict, base), nil
				}
				key, err := l.readFlat(s, depth+1)
				if err == errContentLimit {
					return ContentValue{}, err
				}
				if err != nil || key.Kind != KindName {
					return ContentValue{}, errDictKeyInvalid
				}
				item, err := l.readFlat(s, depth+1)
				if err != nil {
					return ContentValue{}, err
				}
				kBytes := s.Bytes(key)
				pairs := (len(s.tmp) - base) / 2
				if seen != nil {
					if _, dup := seen[string(kBytes)]; dup {
						return ContentValue{}, errDupPropertyKey
					}
					seen[string(kBytes)] = struct{}{}
				} else if pairs < 16 {
					for i := base; i < len(s.tmp); i += 2 {
						if bytes.Equal(s.Bytes(s.tmp[i]), kBytes) {
							return ContentValue{}, errDupPropertyKey
						}
					}
				} else {
					seen = make(map[string]struct{}, pairs+8)
					for i := base; i < len(s.tmp); i += 2 {
						seen[string(s.Bytes(s.tmp[i]))] = struct{}{}
					}
					if _, dup := seen[string(kBytes)]; dup {
						return ContentValue{}, errDupPropertyKey
					}
					seen[string(kBytes)] = struct{}{}
				}
				s.tmp = append(s.tmp, key, item)
			}
			return ContentValue{}, errDictTruncated
		}
		from := len(s.bytes)
		limit := l.limit()
		var high byte
		half := false
		for l.pos < limit {
			if l.pos >= l.nextScanCharge && !l.scan(depth) {
				return ContentValue{}, errContentLimit
			}
			b = data[l.pos]
			l.pos++
			if b == '>' {
				if half {
					s.bytes = append(s.bytes, high)
				}
				return ContentValue{Kind: KindString, bits: packRange(from, len(s.bytes)-from)}, nil
			}
			if pdfSpaces[b] {
				continue
			}
			n := hexTable[b]
			if n < 0 {
				return ContentValue{}, errHexInvalid
			}
			if half {
				s.bytes = append(s.bytes, high|byte(n))
			} else {
				high = byte(n) << 4
			}
			half = !half
		}
		return ContentValue{}, errHexTruncated
	case '[':
		if !l.charge(depth) {
			return ContentValue{}, errContentLimit
		}
		base := len(s.tmp)
		for l.space() && l.pos < len(data) {
			if data[l.pos] == ']' {
				l.pos++
				return s.seal(KindArray, base), nil
			}
			v, err := l.readFlat(s, depth+1)
			if err != nil {
				return ContentValue{}, err
			}
			s.tmp = append(s.tmp, v)
		}
		return ContentValue{}, errArrayTruncated
	default:
		l.pos--
		word := l.token()
		if integer, number, real, ok := shortNumber(word); ok {
			if real {
				return ContentValue{Kind: KindReal, bits: math.Float64bits(number)}, nil
			}
			return ContentValue{Kind: KindInt, bits: uint64(integer)}, nil
		}
		switch string(word) {
		case "null":
			return ContentValue{Kind: KindNull}, nil
		case "true":
			return ContentValue{Kind: KindBool, bits: 1}, nil
		case "false":
			return ContentValue{Kind: KindBool, bits: 0}, nil
		}
		long := len(word) > maxNumberLength
		if looksLikeInteger(string(word)) {
			if n, err := strconv.ParseInt(string(word), 10, 64); err == nil {
				return ContentValue{Kind: KindInt, bits: uint64(n), Long: long}, nil
			}
		}
		if validPDFReal(word) {
			if n, err := strconv.ParseFloat(string(word), 64); err == nil {
				return ContentValue{Kind: KindReal, bits: math.Float64bits(n), Long: long}, nil
			}
		}
		return ContentValue{}, errOperandInvalid
	}
}

func contentOperand(b byte) bool {
	return b == '/' || b == '(' || b == '<' || b == '[' || b == '+' || b == '-' || b == '.' || b >= '0' && b <= '9'
}

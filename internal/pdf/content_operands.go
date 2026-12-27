package pdf

import (
	"math"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// operandStore lends the memory for the operands of one operator. Content has far more
// operands than anything else in a document, and nearly all of them are looked at once.
//
// What is lent is the list of operands, the members of an array in that list, and the
// bytes of a string in either. The next operator overwrites it. Whatever stands in a
// dictionary has memory of its own, because readers keep property lists.
type operandStore struct {
	operands []SyntaxValue
	members  []SyntaxValue
	bytes    []byte
	// integers is a block that has room for the next integers. It is never used again, so
	// they can be kept.
	integers []int64
	// names has the decoded names by their spelling.
	names map[string]string
}

const (
	integerBlock = 32
	// maxStoredNames bounds the names that one store keeps. Content uses few names, but a
	// hostile one can use a new one for every operator.
	maxStoredNames = 1024
	// maxLentValues and maxLentBytes bound the memory that stays for the next operator. No
	// limit counts it, and forms within forms each hold a store. An ordinary operator needs
	// far less.
	maxLentValues = 1024
	maxLentBytes  = 64 << 10
)

// next forgets the operands of the last operator, and gives back the memory of a large one.
func (s *operandStore) next() {
	if cap(s.operands) > maxLentValues {
		s.operands = nil
	}
	if cap(s.members) > maxLentValues {
		s.members = nil
	}
	if cap(s.bytes) > maxLentBytes {
		s.bytes = nil
	}
	s.operands, s.members, s.bytes = s.operands[:0], s.members[:0], s.bytes[:0]
}

func (l *contentLexer) integer(n int64) *int64 {
	if l.store == nil {
		return &n
	}
	s := l.store
	if len(s.integers) == cap(s.integers) {
		s.integers = make([]int64, 0, integerBlock)
	}
	s.integers = append(s.integers, n)
	return &s.integers[len(s.integers)-1]
}

func (l *contentLexer) name(spelled []byte) (string, error) {
	if l.store == nil {
		return types.DecodeName(string(spelled))
	}
	s := l.store
	if name, known := s.names[string(spelled)]; known {
		return name, nil
	}
	name, err := types.DecodeName(string(spelled))
	if err == nil && len(s.names) < maxStoredNames {
		if s.names == nil {
			s.names = map[string]string{}
		}
		s.names[string(spelled)] = name
	}
	return name, err
}

// literal decodes what stands between the parentheses of a string. plain says that it has
// neither a backslash nor a carriage return, so that it stands for itself.
func (l *contentLexer) literal(raw []byte, plain, lend bool) []byte {
	var out []byte
	if lend {
		out = l.store.bytes
	} else if len(raw) > 0 {
		out = make([]byte, 0, len(raw))
	}
	start := len(out)
	if plain {
		out = append(out, raw...)
	} else {
		out = appendLiteralString(out, raw)
	}
	if lend {
		l.store.bytes = out
	}
	if len(out) == start {
		return nil
	}
	return out[start:len(out):len(out)]
}

// hexadecimal decodes the digits of a hexadecimal string. They were checked before.
func (l *contentLexer) hexadecimal(raw []byte, lend bool) []byte {
	var out []byte
	if lend {
		out = l.store.bytes
	} else {
		out = make([]byte, 0, (len(raw)+1)/2)
	}
	start := len(out)
	high, half := byte(0), false
	for _, c := range raw {
		if rawPDFSpace(c) {
			continue
		}
		switch {
		case c >= 'a':
			c -= 'a' - 10
		case c >= 'A':
			c -= 'A' - 10
		default:
			c -= '0'
		}
		if half {
			out = append(out, high|c)
		} else {
			high = c << 4
		}
		half = !half
	}
	if half {
		out = append(out, high)
	}
	if lend {
		l.store.bytes = out
	}
	if len(out) == start {
		return []byte{}
	}
	return out[start:len(out):len(out)]
}

// smallPowers are the powers of ten that a float64 holds exactly.
var smallPowers = [...]float64{1e0, 1e1, 1e2, 1e3, 1e4, 1e5, 1e6, 1e7, 1e8, 1e9, 1e10, 1e11, 1e12, 1e13, 1e14, 1e15}

// shortNumber reads a number with at most 15 digits. Both the digits and the power of ten
// are exact as a float64 then, so that one division rounds as strconv does. It reports
// false for everything else, which strconv has to decide.
func shortNumber(word []byte) (integer int64, number float64, real, ok bool) {
	digits, fraction, negative := 0, 0, false
	for i, b := range word {
		switch {
		case b >= '0' && b <= '9':
			integer = integer*10 + int64(b-'0')
			if digits++; digits > 15 {
				return 0, 0, false, false
			}
			if real {
				fraction++
			}
		case b == '.' && !real:
			real = true
		case i == 0 && (b == '+' || b == '-'):
			negative = b == '-'
		default:
			return 0, 0, false, false
		}
	}
	if digits == 0 {
		return 0, 0, false, false
	}
	if !real {
		if negative {
			integer = -integer
		}
		return integer, 0, false, true
	}
	number = float64(integer) / smallPowers[fraction]
	if negative {
		number = math.Copysign(number, -1)
	}
	return 0, number, true, true
}

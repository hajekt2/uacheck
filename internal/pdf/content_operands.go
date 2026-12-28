package pdf

import "math"

// ContentKind identifies the type of a flat content stream operand value.
type ContentKind uint8

const (
	KindNull ContentKind = iota
	KindBool
	KindInt
	KindReal
	KindString
	KindName
	KindArray
	KindDict
)

// ContentValue is a compact, pointer-free content stream operand value.
// Integers store int64(bits); reals store math.Float64bits(f); booleans store 0 or 1.
// Strings and names pack (offset<<32 | length) into the store's byte buffer.
// Arrays and dictionaries pack (offset<<32 | count) into the store's member slice,
// with dictionaries stored as alternating key and value pairs.
type ContentValue struct {
	bits uint64
	Kind ContentKind
	Long bool
}

// ContentReal constructs a flat KindReal ContentValue.
func ContentReal(f float64) ContentValue {
	return ContentValue{Kind: KindReal, bits: math.Float64bits(f)}
}

// Int returns the integer value of a KindInt operand.
func (v ContentValue) Int() int64 { return int64(v.bits) }

// Real returns the float64 value of a KindReal operand.
func (v ContentValue) Real() float64 { return math.Float64frombits(v.bits) }

// Number returns the numeric value of a KindInt or KindReal operand.
func (v ContentValue) Number() float64 {
	if v.Kind == KindInt {
		return float64(int64(v.bits))
	}
	return math.Float64frombits(v.bits)
}

// IsNumber reports whether v is a KindInt or KindReal operand.
func (v ContentValue) IsNumber() bool { return v.Kind == KindInt || v.Kind == KindReal }

// Bool returns the boolean value of a KindBool operand.
func (v ContentValue) Bool() bool { return v.bits != 0 }

func packRange(off, n int) uint64 { return uint64(uint32(off))<<32 | uint64(uint32(n)) }

func unpackRange(bits uint64) (off, n uint32) { return uint32(bits >> 32), uint32(bits) }

// operandStore lends flat, pointer-free memory for the operands of one operator.
// Content has far more operands than anything else in a document, and nearly all
// of them are looked at once. The next operator overwrites the lent slices.
type operandStore struct {
	operands []ContentValue
	members  []ContentValue
	tmp      []ContentValue
	bytes    []byte
	// names caches interned Go strings for decoded names, bounded by maxStoredNames.
	names map[string]string
}

const (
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
	if cap(s.tmp) > maxLentValues {
		s.tmp = nil
	}
	if cap(s.bytes) > maxLentBytes {
		s.bytes = nil
	}
	s.operands, s.members, s.tmp, s.bytes = s.operands[:0], s.members[:0], s.tmp[:0], s.bytes[:0]
}

func (s *operandStore) seal(kind ContentKind, base int) ContentValue {
	n := len(s.tmp) - base
	if n == 0 {
		return ContentValue{Kind: kind}
	}
	off := len(s.members)
	s.members = append(s.members, s.tmp[base:]...)
	s.tmp = s.tmp[:base]
	return ContentValue{Kind: kind, bits: packRange(off, n)}
}

// Bytes returns the lent bytes of a KindString or KindName operand.
func (s *operandStore) Bytes(v ContentValue) []byte {
	off, n := unpackRange(v.bits)
	if n == 0 {
		return nil
	}
	return s.bytes[off : off+n : off+n]
}

// Name returns the decoded Go string of a KindName operand, interning repeated names.
func (s *operandStore) Name(v ContentValue) string {
	off, n := unpackRange(v.bits)
	if n == 0 {
		return ""
	}
	raw := s.bytes[off : off+n]
	if name, known := s.names[string(raw)]; known {
		return name
	}
	name := string(raw)
	if len(s.names) < maxStoredNames {
		if s.names == nil {
			s.names = map[string]string{}
		}
		s.names[name] = name
	}
	return name
}

// Items returns the lent children of a KindArray or KindDict operand.
// For KindDict, items are alternating key (KindName) and value pairs.
func (s *operandStore) Items(v ContentValue) []ContentValue {
	off, n := unpackRange(v.bits)
	if n == 0 {
		return nil
	}
	return s.members[off : off+n : off+n]
}

// DictEntry looks up key in a flat KindDict operand without allocating a map.
func (s *operandStore) DictEntry(v ContentValue, key string) (ContentValue, bool) {
	items := s.Items(v)
	for i := 0; i+1 < len(items); i += 2 {
		if string(s.Bytes(items[i])) == key {
			return items[i+1], true
		}
	}
	return ContentValue{}, false
}

// SyntaxValue converts a flat ContentValue into an owned SyntaxValue.
func (s *operandStore) SyntaxValue(v ContentValue) SyntaxValue {
	switch v.Kind {
	case KindNull:
		return SyntaxValue{Kind: "null"}
	case KindBool:
		return SyntaxValue{Kind: "boolean", Boolean: v.Bool()}
	case KindInt:
		n := v.Int()
		return SyntaxValue{Kind: "integer", Integer: &n, Long: v.Long}
	case KindReal:
		return SyntaxValue{Kind: "real", Number: v.Real(), Long: v.Long}
	case KindName:
		return SyntaxValue{Kind: "name", Name: s.Name(v)}
	case KindString:
		raw := s.Bytes(v)
		var out []byte
		if len(raw) > 0 {
			out = append([]byte(nil), raw...)
		}
		return SyntaxValue{Kind: "string", Bytes: out}
	case KindArray:
		items := s.Items(v)
		var arr []SyntaxValue
		if len(items) > 0 {
			arr = make([]SyntaxValue, len(items))
			for i, item := range items {
				arr[i] = s.SyntaxValue(item)
			}
		}
		return SyntaxValue{Kind: "array", Array: arr}
	case KindDict:
		items := s.Items(v)
		dict := make(map[string]SyntaxValue, len(items)/2)
		for i := 0; i+1 < len(items); i += 2 {
			dict[s.Name(items[i])] = s.SyntaxValue(items[i+1])
		}
		return SyntaxValue{Kind: "dictionary", Dict: dict}
	}
	return SyntaxValue{}
}

var hexTable = func() (table [256]int8) {
	for i := range table {
		table[i] = -1
	}
	for c := byte('0'); c <= '9'; c++ {
		table[c] = int8(c - '0')
	}
	for c := byte('A'); c <= 'F'; c++ {
		table[c] = int8(c - 'A' + 10)
	}
	for c := byte('a'); c <= 'f'; c++ {
		table[c] = int8(c - 'a' + 10)
	}
	return table
}()

// appendDecodedName decodes a PDF name token (ISO 32000-1, 7.3.5) into dst,
// matching types.DecodeName validation: rejecting null bytes and invalid #xx escapes.
func appendDecodedName(dst, raw []byte) ([]byte, bool) {
	hasEscape := false
	for _, c := range raw {
		if c == 0 {
			return dst, false
		}
		if c == '#' {
			hasEscape = true
			break
		}
	}
	if !hasEscape {
		return append(dst, raw...), true
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c == 0 {
			return dst, false
		}
		if c != '#' {
			dst = append(dst, c)
			continue
		}
		if i+2 >= len(raw) {
			return dst, false
		}
		hi, lo := hexTable[raw[i+1]], hexTable[raw[i+2]]
		if hi < 0 || lo < 0 {
			return dst, false
		}
		b := byte(hi<<4 | lo)
		if b == 0 {
			return dst, false
		}
		dst = append(dst, b)
		i += 2
	}
	return dst, true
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

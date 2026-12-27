package pdf

import (
	"bytes"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// parserLiteralString decodes a string with the parser's own function, which leaves the
// end-of-line markers that no backslash precedes to its caller.
func parserLiteralString(t *testing.T, raw []byte) []byte {
	var normal strings.Builder
	for i := 0; i < len(raw); i++ {
		switch b := raw[i]; {
		case b == '\\' && i+1 < len(raw):
			i++
			normal.Write([]byte{b, raw[i]})
			if raw[i] == '\r' && i+1 < len(raw) && raw[i+1] == '\n' {
				i++
				normal.WriteByte('\n')
			}
		case b == '\r':
			normal.WriteByte('\n')
			if i+1 < len(raw) && raw[i+1] == '\n' {
				i++
			}
		default:
			normal.WriteByte(b)
		}
	}
	decoded, err := types.Unescape(normal.String())
	if err != nil {
		t.Fatal(err)
	}
	return decoded
}

func TestLiteralStringDecodesLikeTheParser(t *testing.T) {
	// All short strings over the characters that mean something, and one that does not.
	alphabet := []byte("\\\r\n0189nb(q")
	var try func(prefix []byte, left int)
	try = func(prefix []byte, left int) {
		if got, want := appendLiteralString(nil, prefix), parserLiteralString(t, prefix); !bytes.Equal(got, want) {
			t.Fatalf("%q decodes to %q, want %q", prefix, got, want)
		}
		if left > 0 {
			for _, b := range alphabet {
				try(append(prefix[:len(prefix):len(prefix)], b), left-1)
			}
		}
	}
	try(nil, 5)
}

func FuzzLiteralString(f *testing.F) {
	for _, seed := range []string{"a\\\r\r\nb", "\\777\\1x\\08", "\\"} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		if got, want := appendLiteralString(nil, raw), parserLiteralString(t, raw); !bytes.Equal(got, want) {
			t.Fatalf("%q decodes to %q, want %q", raw, got, want)
		}
	})
}

func FuzzShortNumber(f *testing.F) {
	for _, seed := range []string{"0", "-0.0", "+.5", "5.", ".", "-", "", "1.2.3", "0.1", "123456789.123456", "999999999999999", "000000000000000.1", "-12"} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, word []byte) {
		integer, number, real, ok := shortNumber(word)
		if !ok {
			return
		}
		if real {
			want, err := strconv.ParseFloat(string(word), 64)
			if err != nil || !validPDFReal(word) || math.Float64bits(number) != math.Float64bits(want) {
				t.Fatalf("%q reads as %v, want %v (%v)", word, number, want, err)
			}
			return
		}
		want, err := strconv.ParseInt(string(word), 10, 64)
		if err != nil || !looksLikeInteger(string(word)) || integer != want {
			t.Fatalf("%q reads as %d, want %d (%v)", word, integer, want, err)
		}
	})
}

// What a reader may keep has to survive the operators after it.
func TestScannerLendsOnlyWhatTheNextOperatorMayOverwrite(t *testing.T) {
	scanner := NewContentScanner([]byte("/Span << /MCID 7 /Alt (kept) /Box [1 2 (three)] >> BDC "+
		"[(x) 9 [8 (y)] (z)] TJ /Other << /MCID 1 /Alt (lost) /Box [4 5 (six)] >> BDC"), nil)
	_, first, _, err := scanner.Next()
	if err != nil {
		t.Fatal(err)
	}
	tag, properties := first[0], first[1]
	_, shown, _, err := scanner.Next()
	if err != nil {
		t.Fatal(err)
	}
	array := shown[0].Array
	if len(array) != 4 || string(array[0].Bytes) != "x" || *array[1].Integer != 9 || len(array[2].Array) != 2 ||
		string(array[2].Array[1].Bytes) != "y" || string(array[3].Bytes) != "z" {
		t.Fatalf("array read as %+v", array)
	}
	if _, _, _, err := scanner.Next(); err != nil {
		t.Fatal(err)
	}
	box := properties.Dict["Box"].Array
	if tag.Name != "Span" || *properties.Dict["MCID"].Integer != 7 || string(properties.Dict["Alt"].Bytes) != "kept" ||
		len(box) != 3 || *box[1].Integer != 2 || string(box[2].Bytes) != "three" {
		t.Fatalf("the properties changed to %+v", properties)
	}
}

// Each form within a form holds a store, so a large operator must not leave its memory there.
func TestOperandStoreGivesBackTheMemoryOfLargeOperators(t *testing.T) {
	const many = 50_000
	numbers := strings.Repeat("1 ", many)
	for _, large := range []string{numbers + "zz", "[" + numbers + "] zz", "(" + strings.Repeat("a", 4*maxLentBytes) + ") Tj"} {
		scanner := NewContentScanner([]byte(large+" /X Do"), nil)
		for range 2 {
			if _, _, more, err := scanner.Next(); err != nil || !more {
				t.Fatalf("%.20q: %v", large, err)
			}
		}
		if s := &scanner.store; cap(s.operands) > maxLentValues || cap(s.members) > maxLentValues || cap(s.bytes) > maxLentBytes {
			t.Errorf("%.20q leaves room for %d operands, %d members and %d bytes", large, cap(s.operands), cap(s.members), cap(s.bytes))
		}
	}
}

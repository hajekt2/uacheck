package fontprog

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

var (
	// ErrAbsent reports that the program does not hold the requested item.
	ErrAbsent = errors.New("fontprog: not present in font program")
	// ErrMalformed reports bytes that break the font format.
	ErrMalformed = errors.New("fontprog: malformed font program")
	// ErrUnsupported reports a valid construct that this package does not read.
	ErrUnsupported = errors.New("fontprog: unsupported font program feature")
	// ErrLimit reports that a resource limit stopped the reading.
	ErrLimit = errors.New("fontprog: font program limit exceeded")
)

// MaxProgramBytes is the largest decoded font program the parsers accept.
const MaxProgramBytes = 64 << 20

const (
	maxNameBytes       = 127 // the longest name PostScript allows
	maxOperands        = 48
	maxSubrDepth       = 10
	maxCharStringSteps = 1000
)

// NotdefName is the glyph name of the missing glyph.
const NotdefName = ".notdef"

// Encoding maps each single-byte code to a glyph name. Unencoded codes hold
// [NotdefName].
type Encoding [256]string

// Matrix is a FontMatrix [a b c d tx ty] mapping glyph space to text space.
type Matrix [6]float64

// then returns the transformation that applies m and afterwards n.
func (m Matrix) then(n Matrix) Matrix {
	return Matrix{
		m[0]*n[0] + m[1]*n[2], m[0]*n[1] + m[1]*n[3],
		m[2]*n[0] + m[3]*n[2], m[2]*n[1] + m[3]*n[3],
		m[4]*n[0] + m[5]*n[2] + n[4], m[4]*n[1] + m[5]*n[3] + n[5],
	}
}

// width1000 converts a horizontal advance in glyph space to thousandths of text
// space. Scaling the matrix first keeps the usual 0.001 matrix exact.
func (m Matrix) width1000(advance float64) (float64, error) {
	width := advance * (m[0] * 1000)
	if math.IsInf(width, 0) || math.IsNaN(width) {
		return 0, malformed("width is not a finite number")
	}
	return width, nil
}

func absent(format string, args ...any) error      { return wrap(ErrAbsent, format, args) }
func malformed(format string, args ...any) error   { return wrap(ErrMalformed, format, args) }
func unsupported(format string, args ...any) error { return wrap(ErrUnsupported, format, args) }
func exceeded(format string, args ...any) error    { return wrap(ErrLimit, format, args) }

func wrap(kind error, format string, args []any) error {
	return fmt.Errorf("%w: "+format, append([]any{kind}, args...)...)
}

func checkSize(data []byte) error {
	if len(data) > MaxProgramBytes {
		return exceeded("program of %d bytes", len(data))
	}
	if len(data) == 0 {
		return malformed("empty program")
	}
	return nil
}

// span returns the n bytes at off, or false when any of them lie outside data.
func span(data []byte, off, n uint64) ([]byte, bool) {
	if off > uint64(len(data)) || n > uint64(len(data))-off {
		return nil, false
	}
	return data[off : off+n : off+n], true
}

func be16(b []byte) uint16 { return binary.BigEndian.Uint16(b) }
func be32(b []byte) uint32 { return binary.BigEndian.Uint32(b) }

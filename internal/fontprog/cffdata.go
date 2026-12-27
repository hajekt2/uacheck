package fontprog

import (
	"math"
	"strconv"
)

// Larger than any DICT a font needs, and small enough that many font DICTs
// sharing one Private DICT stay cheap.
const maxDictBytes = 1 << 16

// cffIndex is an INDEX structure; items are read on demand.
type cffIndex struct {
	count, offSize int
	offsets, data  []byte
}

// readIndex reads the INDEX at off and returns the position that follows it.
func readIndex(data []byte, off uint64) (cffIndex, uint64, error) {
	head, ok := span(data, off, 2)
	if !ok {
		return cffIndex{}, 0, malformed("INDEX outside the program")
	}
	x := cffIndex{count: int(be16(head))}
	if x.count == 0 {
		return x, off + 2, nil
	}
	size, ok := span(data, off+2, 1)
	if !ok || size[0] < 1 || size[0] > 4 {
		return cffIndex{}, 0, malformed("INDEX offset size")
	}
	x.offSize = int(size[0])
	length := uint64(x.count+1) * uint64(x.offSize)
	if x.offsets, ok = span(data, off+3, length); !ok {
		return cffIndex{}, 0, malformed("INDEX offsets truncated")
	}
	last := x.offset(x.count)
	if last < 1 {
		return cffIndex{}, 0, malformed("INDEX data offset")
	}
	if x.data, ok = span(data, off+3+length, last-1); !ok {
		return cffIndex{}, 0, malformed("INDEX data truncated")
	}
	return x, off + 3 + length + last - 1, nil
}

func (x cffIndex) offset(i int) uint64 {
	var v uint64
	for _, b := range x.offsets[i*x.offSize : (i+1)*x.offSize] {
		v = v<<8 | uint64(b)
	}
	return v
}

func (x cffIndex) item(i int) ([]byte, error) {
	if i < 0 || i >= x.count {
		return nil, malformed("INDEX has no item %d", i)
	}
	start, end := x.offset(i), x.offset(i+1)
	if start < 1 || end < start || end-1 > uint64(len(x.data)) {
		return nil, malformed("INDEX item %d outside its data", i)
	}
	return x.data[start-1 : end-1], nil
}

// DICT operators; two-byte operators carry the escape byte 12 above.
const (
	opCharset        = 15
	opEncoding       = 16
	opCharStrings    = 17
	opPrivate        = 18
	opSubrs          = 19
	opDefaultWidthX  = 20
	opNominalWidthX  = 21
	opCharstringType = 12<<8 | 6
	opFontMatrix     = 12<<8 | 7
	opSyntheticBase  = 12<<8 | 20
	opROS            = 12<<8 | 30
	opFDArray        = 12<<8 | 36
	opFDSelect       = 12<<8 | 37
)

type cffDict map[int][]float64

func readDict(b []byte) (cffDict, error) {
	if len(b) > maxDictBytes {
		return nil, exceeded("DICT of %d bytes", len(b))
	}
	dict := cffDict{}
	var operands []float64
	for len(b) > 0 {
		b0 := b[0]
		if b0 <= 21 {
			op := int(b0)
			b = b[1:]
			if b0 == 12 {
				if len(b) == 0 {
					return nil, malformed("DICT operator truncated")
				}
				op, b = 12<<8|int(b[0]), b[1:]
			}
			if _, seen := dict[op]; seen {
				return nil, malformed("DICT operator %d repeated", op)
			}
			dict[op], operands = operands, nil
			continue
		}
		var value float64
		var err error
		switch {
		case b0 == 29:
			if len(b) < 5 {
				return nil, malformed("DICT number truncated")
			}
			value, b = float64(int32(be32(b[1:]))), b[5:]
		case b0 == 30:
			value, b, err = readReal(b[1:])
		case b0 == 28 || (b0 >= 32 && b0 <= 254):
			value, b, err = readInteger(b)
		default:
			err = malformed("reserved DICT byte %d", b0)
		}
		if err != nil {
			return nil, err
		}
		if len(operands) == maxOperands {
			return nil, malformed("too many DICT operands")
		}
		operands = append(operands, value)
	}
	if len(operands) != 0 {
		return nil, malformed("DICT ends with operands")
	}
	return dict, nil
}

// readInteger reads the integer forms DICTs and Type 2 charstrings share.
func readInteger(b []byte) (float64, []byte, error) {
	b0 := int(b[0])
	switch {
	case b0 >= 32 && b0 <= 246:
		return float64(b0 - 139), b[1:], nil
	case b0 == 28:
		if len(b) >= 3 {
			return float64(int16(be16(b[1:]))), b[3:], nil
		}
	case len(b) >= 2 && b0 <= 250:
		return float64((b0-247)*256 + int(b[1]) + 108), b[2:], nil
	case len(b) >= 2:
		return float64(-(b0-251)*256 - int(b[1]) - 108), b[2:], nil
	}
	return 0, nil, malformed("number truncated")
}

// readReal reads a packed decimal real number.
func readReal(b []byte) (float64, []byte, error) {
	var text []byte
	for i, pair := range b {
		for _, nibble := range [2]byte{pair >> 4, pair & 0x0f} {
			switch nibble {
			case 0x0f:
				value, err := strconv.ParseFloat(string(text), 64)
				if err != nil || math.IsInf(value, 0) {
					return 0, nil, malformed("real number %q", text)
				}
				return value, b[i+1:], nil
			case 0x0a:
				text = append(text, '.')
			case 0x0b:
				text = append(text, 'E')
			case 0x0c:
				text = append(text, 'E', '-')
			case 0x0d:
				return 0, nil, malformed("reserved nibble in real number")
			case 0x0e:
				text = append(text, '-')
			default:
				text = append(text, '0'+nibble)
			}
		}
		if len(text) > 64 {
			return 0, nil, exceeded("real number too long")
		}
	}
	return 0, nil, malformed("real number not terminated")
}

func asOffset(v float64, limit int) (uint64, bool) {
	if v < 0 || v > float64(limit) || v != math.Trunc(v) {
		return 0, false
	}
	return uint64(v), true
}

// offset returns a single offset operand, and false when the key is missing.
func (d cffDict) offset(op, limit int) (uint64, bool, error) {
	operands, ok := d[op]
	if !ok {
		return 0, false, nil
	}
	if len(operands) == 1 {
		if v, ok := asOffset(operands[0], limit); ok {
			return v, true, nil
		}
	}
	return 0, false, malformed("DICT operator %d does not hold an offset", op)
}

// number returns a single operand, 0 when the key is missing.
func (d cffDict) number(op int) (float64, error) {
	operands, ok := d[op]
	if ok && len(operands) != 1 {
		return 0, malformed("DICT operator %d takes one number", op)
	}
	if !ok {
		return 0, nil
	}
	return operands[0], nil
}

// matrix returns the FontMatrix entry, or nil when the DICT has none.
func (d cffDict) matrix() (*Matrix, error) {
	operands, ok := d[opFontMatrix]
	if !ok {
		return nil, nil
	}
	if len(operands) != 6 {
		return nil, malformed("FontMatrix needs six numbers")
	}
	return (*Matrix)(operands), nil
}

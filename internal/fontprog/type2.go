package fontprog

import "math"

// type2Width runs a Type 2 charstring up to its first stack-clearing operator,
// which is the only place a width may appear (Adobe Technical Note 5177). It
// returns false when the glyph takes the default width.
func type2Width(code []byte, local, global cffIndex) (float64, bool, error) {
	var stack [maxOperands]float64
	var callers [maxSubrDepth][]byte
	n, depth := 0, 0
	for range maxCharStringSteps {
		if len(code) == 0 {
			return 0, false, malformed("charstring ends without endchar or return")
		}
		op := code[0]
		if op == 28 || op >= 32 {
			if n == len(stack) {
				return 0, false, malformed("charstring stack overflow")
			}
			if op == 255 {
				if len(code) < 5 {
					return 0, false, malformed("number truncated")
				}
				stack[n], code = float64(int32(be32(code[1:])))/65536, code[5:]
			} else {
				value, rest, err := readInteger(code)
				if err != nil {
					return 0, false, err
				}
				stack[n], code = value, rest
			}
			n++
			continue
		}
		code = code[1:]
		var explicit, valid bool
		switch op {
		case 1, 3, 18, 23: // stem hints take pairs
			explicit, valid = n%2 == 1, n >= 2
		case 19, 20: // hint masks may follow an empty stack
			explicit, valid = n%2 == 1, true
		case 21: // rmoveto
			explicit, valid = n == 3, n == 2 || n == 3
		case 4, 22: // vmoveto, hmoveto
			explicit, valid = n == 2, n == 1 || n == 2
		case 14: // endchar, with four operands for an accented glyph
			explicit, valid = n == 1 || n == 5, n == 0 || n == 1 || n == 4 || n == 5
		case 10, 29: // callsubr, callgsubr
			subrs := local
			if op == 29 {
				subrs = global
			}
			if n == 0 || stack[n-1] != math.Trunc(stack[n-1]) {
				return 0, false, malformed("subroutine number missing")
			}
			n--
			index := stack[n] + float64(subrBias(subrs.count))
			if index < 0 || index >= float64(subrs.count) {
				return 0, false, malformed("subroutine outside its INDEX")
			}
			if depth == maxSubrDepth {
				return 0, false, malformed("subroutines nested too deeply")
			}
			body, err := subrs.item(int(index))
			if err != nil {
				return 0, false, err
			}
			callers[depth], code = code, body
			depth++
			continue
		case 11: // return
			if depth == 0 {
				return 0, false, malformed("return outside a subroutine")
			}
			depth--
			code = callers[depth]
			continue
		case 12:
			return 0, false, unsupported("escaped operator before the width")
		}
		if !valid {
			return 0, false, malformed("operator %d with %d operands before the width", op, n)
		}
		if !explicit {
			return 0, false, nil
		}
		return stack[0], true, nil
	}
	return 0, false, exceeded("charstring too long before its width")
}

func subrBias(count int) int {
	switch {
	case count < 1240:
		return 107
	case count < 33900:
		return 1131
	}
	return 32768
}

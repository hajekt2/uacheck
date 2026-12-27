package pdf

// Codes are ordered with the last byte changing fastest inside the rectangle.
// Count before expansion; four bytes have at most 2^32 combinations.
func rectangleSize(r CodeSpace) (uint64, bool) {
	n := uint64(1)
	for i, low := range r.Low {
		if low > r.High[i] {
			return 0, false
		}
		n *= uint64(r.High[i]) - uint64(low) + 1
	}
	return n, true
}

func rectangleCode(r CodeSpace, index uint64) cmapCode {
	var value uint32
	for i := len(r.Low) - 1; i >= 0; i-- {
		width := uint64(r.High[i]) - uint64(r.Low[i]) + 1
		value |= uint32(uint64(r.Low[i])+index%width) << (8 * (len(r.Low) - 1 - i))
		index /= width
	}
	return cmapCode{value: value, width: len(r.Low)}
}

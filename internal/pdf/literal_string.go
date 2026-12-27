package pdf

// appendLiteralString decodes what stands between the parentheses of a string (ISO 32000-1,
// 7.3.4.2): an end-of-line marker that no backslash precedes is one line feed, an escaped
// one is nothing, and a backslash before any other character than those of Table 3 is
// ignored.
func appendLiteralString(out, raw []byte) []byte {
	for i := 0; i < len(raw); i++ {
		b := raw[i]
		switch b {
		case '\r':
			if i+1 < len(raw) && raw[i+1] == '\n' {
				i++
			}
			out = append(out, '\n')
			continue
		case '\\':
		default:
			out = append(out, b)
			continue
		}
		if i++; i == len(raw) {
			break // a backslash alone at the end
		}
		switch b = raw[i]; b {
		case '\n':
		case '\r':
			// The next end-of-line marker belongs to an escaped carriage return, also when it
			// begins with another one.
			if i+1 < len(raw) && raw[i+1] == '\r' {
				i++
			}
			if i+1 < len(raw) && raw[i+1] == '\n' {
				i++
			}
		case 'n':
			out = append(out, '\n')
		case 'r':
			out = append(out, '\r')
		case 't':
			out = append(out, '\t')
		case 'b':
			out = append(out, '\b')
		case 'f':
			out = append(out, '\f')
		case '0', '1', '2', '3', '4', '5', '6', '7':
			code := b - '0' // the overflow of three digits is ignored
			for n := 1; n < 3 && i+1 < len(raw) && raw[i+1] >= '0' && raw[i+1] <= '7'; n++ {
				i++
				code = code<<3 | (raw[i] - '0')
			}
			out = append(out, code)
		default:
			out = append(out, b)
		}
	}
	return out
}

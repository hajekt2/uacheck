package pdf

import (
	"strings"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// ISO 32000-1 7.3.4.2 normalizes unescaped literal EOLs before decoding
// escapes. Preserve escaped CRs, octal bytes and backslash line continuations.
func unescapeLiteralString(raw string) ([]byte, error) {
	var normalized strings.Builder
	normalized.Grow(len(raw))
	for i := 0; i < len(raw); i++ {
		b := raw[i]
		if b == '\\' && i+1 < len(raw) {
			normalized.WriteByte(b)
			i++
			normalized.WriteByte(raw[i])
			if raw[i] == '\r' && i+1 < len(raw) && raw[i+1] == '\n' {
				i++
				normalized.WriteByte(raw[i])
			}
			continue
		}
		if b == '\r' {
			b = '\n'
			if i+1 < len(raw) && raw[i+1] == '\n' {
				i++
			}
		}
		normalized.WriteByte(b)
	}
	return types.Unescape(normalized.String())
}

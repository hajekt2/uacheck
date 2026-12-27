package rules

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// pathOrFileName matches a drive, a file address, a network path or a single
// word with a file name extension. RE2 counts only ASCII white space as \s.
// uacheck limits bare names to common extension lengths to avoid flagging ordinary prose.
var pathOrFileName = regexp.MustCompile(`^([A-Za-z]:\\|file:/|\\\\|[^\s\pZ\x{85}]*\.[A-Za-z0-9]{3,4}$)`)

// surround reports what does not belong to a name at its start or end. Some tools
// end every text with a zero byte, which is no character of a PDF text string.
func surround(r rune) bool { return unicode.IsSpace(r) || r == utf8.RuneError }

// Trimmed is text without what surrounds a name. It is empty for a blank text.
func Trimmed(text string) string { return strings.TrimFunc(text, surround) }

// IsPathOrFileName reports whether text is a file name or path rather than words.
func IsPathOrFileName(text string) bool { return pathOrFileName.MatchString(Trimmed(text)) }

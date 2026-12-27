package pdftest

import (
	"bytes"
	"fmt"
	"strings"
)

// SelectedTitleWith builds a synthetic document with a title. It supplies matching direct Info /Title and XMP
// dc:title values; it is test input, not a validation expectation.
func SelectedTitleWith(title string) []byte {
	xmp := strings.Replace(CatalogXMP, "Original test document", title, 1)
	objects := CatalogObjects(xmp)
	objects[13] = fmt.Sprintf("<< /Title (%s) >>", escapePDFLiteral(title))
	return SerializeWithInfo(objects, 14)
}

// escapePDFLiteral wraps nothing and prefixes `\` before every `(`, `)` or `\`.
func escapePDFLiteral(s string) string {
	var out bytes.Buffer
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(', ')', '\\':
			out.WriteByte('\\')
		}
		out.WriteByte(s[i])
	}
	return out.String()
}

// SelectedTitleAbsent omits both title properties in the selected-metadata class.
func SelectedTitleAbsent() []byte {
	xmp := strings.Replace(CatalogXMP, `<dc:title><rdf:Alt><rdf:li xml:lang="x-default">Original test document</rdf:li></rdf:Alt></dc:title>`, "", 1)
	objects := CatalogObjects(xmp)
	objects[13] = "<< /Producer (test) >>"
	return SerializeWithInfo(objects, 14)
}

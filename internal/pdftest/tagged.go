package pdftest

import (
	"fmt"
	"slices"
	"strings"
)

// Tagged builds a tagged file with one page for each of the contents. The structure
// tree root has the given entries, and its elements can be written in place. The
// first page is object 5, the second is 7 and so on, and the other objects follow
// the last page content. The font is F.
func Tagged(root string, contents []string, objects ...string) []byte {
	var pages []string
	var kids strings.Builder
	for i, content := range contents {
		fmt.Fprintf(&kids, "%d 0 R ", 5+2*i)
		pages = append(pages, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /Contents %d 0 R /Resources << /Font << /F 4 0 R >> >> >>", 6+2*i), Stream("", content))
	}
	return Serialize(slices.Concat([]string{
		"<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /StructTreeRoot 3 0 R >>",
		fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d /MediaBox [0 0 200 200] >>", kids.String(), len(contents)),
		"<< /Type /StructTreeRoot " + root + " >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
	}, pages, objects))
}

// Annotated builds a tagged file with one page of 200 by 200 for each of the pages,
// which are its entries, such as Annots. The structure tree root has the given entries.
// It is the form too, so that they may have Fields. The first page is object 4, and the
// other objects follow the pages.
func Annotated(root string, pages []string, objects ...string) []byte {
	var kids strings.Builder
	list := slices.Clone(pages)
	for i, entries := range pages {
		fmt.Fprintf(&kids, "%d 0 R ", 4+i)
		list[i] = "<< /Type /Page /Parent 2 0 R " + entries + " >>"
	}
	return Serialize(slices.Concat([]string{
		"<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /StructTreeRoot 3 0 R /AcroForm 3 0 R >>",
		fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d /MediaBox [0 0 200 200] >>", kids.String(), len(pages)),
		"<< /Type /StructTreeRoot " + root + " >>",
	}, list, objects))
}

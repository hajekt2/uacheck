// Package pdftest builds original synthetic PDFs in memory. It is test support,
// not a document writer or a downloaded corpus. No PDF binaries are committed.
package pdftest

import (
	"bytes"
	"fmt"
	"strings"
)

func Stream(dict, content string) string {
	return fmt.Sprintf("<< %s /Length %d >>\nstream\n%sendstream", dict, len(content), content)
}

// FormObjects describes two pages that draw one Form at different places. collision adds
// Form-local MCID 0 beside page-local MCID 0 to exercise separate namespaces.
func FormObjects(collision bool) []string {
	formContent := "0 0 10 10 re f\n"
	kids := "[11 0 R 12 0 R]"
	if collision {
		formContent = "/P << /MCID 0 >> BDC\n" + formContent + "EMC\n"
		kids = "[11 0 R 12 0 R 13 0 R]"
	}
	return []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 5 0 R /MarkInfo << /Marked true >> /Lang (en-US) >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << /XObject << /Fm0 10 0 R >> >> /Contents 8 0 R /StructParents 0 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << /XObject << /Fm0 10 0 R >> >> /Contents 9 0 R /StructParents 1 >>",
		"<< /Type /StructTreeRoot /K 6 0 R /RoleMap << /Custom /Figure >> /ParentTree 7 0 R >>",
		"<< /Type /StructElem /S /Document /Lang (en-US) /P 5 0 R /K " + kids + " >>",
		"<< /Nums [0 [11 0 R] 1 [12 0 R] 2 [13 0 R]] >>",
		Stream("", "/Custom << /MCID 0 >> BDC\nq 2 0 0 3 20 30 cm /Fm0 Do Q\nEMC\n"),
		Stream("", "/Custom << /MCID 0 >> BDC\nq 1 0 0 1 100 20 cm /Fm0 Do Q\nEMC\n"),
		Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Matrix [1 0 0 1 0 0] /Resources << >> /StructParents 2", formContent),
		"<< /Type /StructElem /S /Custom /P 6 0 R /Pg 3 0 R /Alt (synthetic box) /Lang (fr) /K 0 >>",
		"<< /Type /StructElem /S /Custom /P 6 0 R /Pg 4 0 R /Alt (synthetic box) /K 0 >>",
		"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K << /Type /MCR /Pg 3 0 R /Stm 10 0 R /MCID 0 >> >>",
	}
}

func Form(collision bool) []byte { return Serialize(FormObjects(collision)) }

// CatalogXMP is original test metadata, not a copied document or a verdict.
const CatalogXMP = `<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description rdf:about="" xmlns:pdfuaid="http://www.aiim.org/pdfua/ns/id/" xmlns:dc="http://purl.org/dc/elements/1.1/"><pdfuaid:part>1</pdfuaid:part><dc:title><rdf:Alt><rdf:li xml:lang="x-default">Original test document</rdf:li></rdf:Alt></dc:title></rdf:Description></rdf:RDF></x:xmpmeta>`

// CatalogObjects supplies authored syntax for input/worker tests, not an
// accessibility expectation or a validation baseline.
func CatalogObjects(xmp string) []string {
	objects := FormObjects(false)
	objects[0] = "<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 5 0 R /MarkInfo << /Marked true >> /Lang (en-US) /Metadata 15 0 R /ViewerPreferences 16 0 R >>"
	// The two Custom elements resolve to Figure through the RoleMap. Each gets a
	// layout bounding box, so that no rule reports a figure without one.
	for _, i := range []int{10, 11} {
		objects[i] = strings.Replace(objects[i], " /K 0 >>", " /A << /O /Layout /BBox [0 0 10 10] >> /K 0 >>", 1)
	}
	return append(objects, "<< /Title (Original test document) >>", Stream("/Type /Metadata /Subtype /XML", xmp), "<< /DisplayDocTitle true >>")
}

func Catalog(xmp string) []byte { return SerializeWithInfo(CatalogObjects(xmp), 14) }

func Serialize(objects []string) []byte { return SerializeWithInfo(objects, 0) }

// SerializeWithInfo adds an optional trailer /Info reference for catalog tests.
func SerializeWithInfo(objects []string, info int) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	offsets := []int{0}
	for i, o := range objects {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, n := range offsets[1:] {
		fmt.Fprintf(&b, "%010d 00000 n \n", n)
	}
	infoEntry := ""
	if info > 0 {
		infoEntry = fmt.Sprintf(" /Info %d 0 R", info)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R%s >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), infoEntry, xref)
	return b.Bytes()
}

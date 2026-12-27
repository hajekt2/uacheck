package pdftest

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strconv"
	"unicode/utf16"
)

// TitleV2 supplies independent Info and Metadata sources. A nil pointer omits
// the source object reference; an empty dictionary/packet is a different input.
func TitleV2(info, xmp *string) []byte {
	catalog := "<< /Type /Catalog /Pages 2 0 R"
	objects := []string{"", "<< /Type /Pages /Count 1 /Kids [3 0 R] >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << >> >>", "null", "null"}
	if info != nil {
		objects[3] = *info
	}
	if xmp != nil {
		catalog += " /Metadata 5 0 R"
		objects[4] = Stream("/Type /Metadata /Subtype /XML", *xmp)
	}
	objects[0] = catalog + " >>"
	infoRef := 0
	if info != nil {
		infoRef = 4
	}
	return SerializeWithInfo(objects, infoRef)
}

// UTF16Title is a PDF hex string, including a big-endian BOM.
func UTF16Title(value string) string {
	b := []byte{0xfe, 0xff}
	for _, unit := range utf16.Encode([]rune(value)) {
		b = binary.BigEndian.AppendUint16(b, unit)
	}
	return "<" + hex.EncodeToString(b) + ">"
}

// TitleV2Update appends one same-generation object replacement. The original
// source references and Size remain unchanged. Its base has an Info object.
func TitleV2Update(base []byte, object int, body string) []byte {
	marker := []byte("\nstartxref\n")
	start := bytes.LastIndex(base, marker) + len(marker)
	end := bytes.IndexByte(base[start:], '\n')
	previous, err := strconv.Atoi(string(base[start : start+end]))
	if err != nil {
		panic(err)
	}
	var b bytes.Buffer
	b.Write(base)
	offset := b.Len()
	fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", object, body)
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n%d 1\n%010d 00000 n \ntrailer\n<< /Size 6 /Root 1 0 R /Info 4 0 R /Prev %d >>\nstartxref\n%d\n%%%%EOF\n", object, offset, previous, xref)
	return b.Bytes()
}

package pdftest

import (
	"context"
	"fmt"
	"strings"
)

// PlainForm builds a one-page form that is only painted: rules to write on and a label
// in each of five fonts, which name no font program. It is not tagged. The
// fonts are the objects 5, 7, 9, 11 and 13. The catalog has the given entries, and the
// other objects follow from number 15 on.
func PlainForm(catalog string, objects ...string) []byte {
	var fonts, content strings.Builder
	var list []string
	for i, label := range []string{"Boat", "Berth", "Length", "Arrival", "Signature"} {
		number := 5 + 2*i
		fmt.Fprintf(&fonts, "/F%d %d 0 R ", i, number)
		fmt.Fprintf(&content, "BT /F%d 10 Tf 20 %d Td (%s) Tj ET 80 %d m 180 %d l S\n", i, 170-30*i, label, 168-30*i, 168-30*i)
		name := fmt.Sprintf("Harbour%d", i)
		list = append(list,
			fmt.Sprintf("<< /Type /Font /Subtype /TrueType /BaseFont /%s /Encoding /WinAnsiEncoding /FirstChar 32 /LastChar 122 /Widths [%s] /FontDescriptor %d 0 R >>",
				name, strings.Repeat("500 ", 91), number+1),
			fmt.Sprintf("<< /Type /FontDescriptor /FontName /%s /Flags 32 /FontBBox [0 -200 900 800] /ItalicAngle 0 /Ascent 800 /Descent -200 /CapHeight 700 /StemV %d >>",
				name, 80+i))
	}
	return Serialize(append(append([]string{
		"<< /Type /Catalog /Pages 2 0 R " + catalog + " >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /Font << " + fonts.String() + ">> >> >>",
		Stream("", content.String()),
	}, list...), objects...))
}

// EncryptedForm is PlainForm behind the standard security handler of revision 2 (RC4, 40
// bits) with an empty user password.
func EncryptedForm(ctx context.Context, catalog string, objects ...string) ([]byte, error) {
	return EncryptPermissions(ctx, PlainForm(catalog, objects...), 2, true, 0xfffffffc)
}

package pdf

import (
	"bytes"
	"compress/zlib"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

func TestContentInlineImagesDoNotLexBinaryOperators(t *testing.T) {
	var zipped bytes.Buffer
	z := zlib.NewWriter(&zipped)
	_, _ = z.Write([]byte("EMC EI BT Tj"))
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	cases := []string{
		"/W 12 /H 1 /BPC 8 /CS /G ID EMC EI BT Tj",
		"/W 2 /H 2 /BPC 1 /IM true ID \xff\x00",
		"/W 1 /H 1 /BPC 8 /CS /RGB ID abc",
		"/W 1 /H 1 /BPC 8 /CS /CMYK ID abcd",
		"/F /AHx ID 45 4d 43>",
		"/F [/A85] ID z~>",
		"/F /RL ID \x02EMC\x80",
		"/F /Fl ID " + zipped.String(),
	}
	for _, image := range cases {
		o := contentObjects("BI " + image + " EI /P /P0 BDC BT (visible) Tj ET EMC")
		o[6] = "<< /Nums [0 [6 0 R]] >>"
		f := readContent(t, o)
		if !f.Complete || f.Contexts[0].InlineImages != 1 || f.Contexts[0].TextInside != 1 {
			t.Fatal(image, f.Diagnostics)
		}
	}
}

func TestContentInlineImageRefusals(t *testing.T) {
	for _, image := range []string{
		"/W 99 /H 1 /BPC 8 /CS /G ID x EI",
		"/W 1 /H 1 /BPC 8 /CS /G ID x /P /P0 BDC EMC",
		"/W 1 /H 1 /BPC 8 /CS /Unknown ID x EI",
		"/F /DCT ID EI EMC EI",
		"/F /AHx ID xyz EI",
		"/F /A85 ID ~x EI",
		"/F /Fl ID invalid EI",
		"/F /RL ID \x80EI",
		"/W 1 /W 2 ID x EI",
		"/Width 1 /W 2 ID x EI",
		"ID", "IDx x EI", "/W 1 IDx x EI",
	} {
		f := readContent(t, contentObjects("BI "+image+" BT (hidden) Tj ET"))
		if f.Parsed || len(f.Contexts[0].Text) != 0 {
			t.Fatal("image data became text", image, f)
		}
	}
}

func TestContentSourcesAndStates(t *testing.T) {
	for _, value := range []string{"null", "[]", ""} {
		o := contentObjects("")
		o[2] = strings.ReplaceAll(o[2], "/Contents 4 0 R", "/Contents "+value)
		if value == "" {
			o[2] = strings.ReplaceAll(o[2], "/Contents ", "")
		}
		f := readContent(t, o)
		if !f.Parsed {
			t.Fatal(value, f.Diagnostics)
		}
	}
	for _, value := range []string{"1", "[null]", "[4 1 R]", "<< >>"} {
		o := contentObjects("")
		o[2] = strings.ReplaceAll(o[2], "4 0 R", value)
		if readContent(t, o).Parsed {
			t.Fatal(value, "accepted")
		}
	}
	for _, dict := range []string{"/Filter /DCTDecode", "/F (external)", "/Length 99", "/Filter 9 1 R"} {
		o := contentObjects("")
		if strings.HasPrefix(dict, "/Length") {
			o[3] = "<< /Length 99 >>\nstream\nq\nendstream"
		} else {
			o[3] = pdftest.Stream(dict, "q")
		}
		o = append(o, "/FlateDecode")
		d, err := Read(t.Context(), pdftest.Serialize(o))
		if err != nil {
			continue
		} // Strict loading may refuse first.
		f, err := d.ContentSyntax(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if f.Parsed {
			t.Fatal(dict, "exposed unsupported bytes")
		}
	}
}

func TestContentStreamAllowsMoreThanMetadataCeiling(t *testing.T) {
	data := pdftest.Serialize(contentObjects(strings.Repeat(" ", (1<<20)+1)))
	d, err := Read(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	b, known, err := d.ContentStreamBytes(t.Context(), Ref{Object: 4})
	if err != nil || !known || len(b) != (1<<20)+1 {
		t.Fatal(known, len(b), err)
	}
}

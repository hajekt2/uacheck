package structure

import (
	"encoding/json"
	"testing"

	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/pdftest"
)

func TestExtractIncludesContentWithoutChangingNormalRead(t *testing.T) {
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Contents 4 0 R /Resources << >> >>",
		pdftest.Stream("", "/Artifact BMC BT (sample) Tj ET EMC"),
	})
	ordinary, err := pdf.Read(t.Context(), data)
	if err != nil || ordinary.Content != nil {
		t.Fatal("ordinary Read changed", err)
	}
	out, err := Extract(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	if out.Document.Content == nil || !out.Document.Content.Complete || out.Document.Content.Contexts[0].TextInside != 1 || !out.Document.Content.Contexts[0].Marked[0].Artifact {
		t.Fatal("content facts missing", out.Document.Content)
	}
}

func TestExtractTransportsFontAndCodeFacts(t *testing.T) {
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
		pdftest.Stream("", "BT /F1 9 Tf (A) Tj ET"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /ToUnicode 6 0 R >>",
		pdftest.Stream("", "begincmap 1 begincodespacerange <00> <ff> endcodespacerange 1 beginbfchar <41> <0041> endbfchar endcmap"),
	})
	out, err := Extract(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	var transport Output
	encoded, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(encoded, &transport); err != nil {
		t.Fatal(err)
	}
	font := transport.Document.Content.Fonts.Resources[0]
	span := transport.Document.Content.Contexts[0].Text[0]
	if font.Standard14 == nil || !*font.Standard14 || font.UnicodeComplete == nil || !*font.UnicodeComplete || span.Font.Resource == nil || *span.Strings[0].Codes[0].Unicode != "A" {
		t.Fatal("font facts lost in objects snapshot", font, span)
	}
}

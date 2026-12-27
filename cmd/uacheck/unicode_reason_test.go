package main

import (
	"fmt"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// A Unicode answer that is open because of the font dictionary names the reason, the font and
// the page, and show finds it again.
func TestShownUnicodeWithoutKnownExemption(t *testing.T) {
	needsSafeInput(t)
	const unicode = "text-maps-to-unicode"
	for _, tt := range []struct{ name, font, code string }{
		// Object 5 is a reference to itself.
		{"base encoding", "/Subtype /Type1 /Encoding << /BaseEncoding 5 0 R /Differences [65 /A] >>", "object-unreadable"},
		{"subtype", "/Subtype /Foo /Encoding << /Differences [65 /A] >>", "type-missing"},
	} {
		path := writePDF(t, t.TempDir(), "font.pdf", pdftest.Annotated("", []string{"/Contents 6 0 R /Resources << /Font << /F 7 0 R >> >>"},
			"5 0 R", pdftest.Stream("", "BT /F 9 Tf (A) Tj ET"),
			"<< /Type /Font /BaseFont /Sample /FontDescriptor << /Flags 4 >> "+tt.font+" >>"))
		_, out, _ := check("-format", "json", path)
		var ids []string
		for _, f := range decodeReport(t, out).Findings {
			if f.RuleID != unicode {
				continue
			}
			if f.Code != tt.code || f.Outcome != rule.OutcomeUndecided || f.Location.Page != 1 || f.Location.Font != "Sample" {
				t.Fatalf("%s: %+v", tt.name, f)
			}
			ids = append(ids, f.ID)
		}
		if len(ids) != 1 {
			t.Fatalf("%s: %d findings\n%s", tt.name, len(ids), out)
		}
		_, out, _ = show(path, ids[0], "-format", "json")
		if f := decodeShown(t, out).Finding; f == nil || f.Code != tt.code || f.ID != ids[0] {
			t.Errorf("%s: %s", tt.name, out)
		}
	}
}

// The codes that a CMap lacks and their page are in the report and in show, also when it is
// not known whether the font needs them.
func TestShownMissingCodesOfAnOpenExemption(t *testing.T) {
	needsSafeInput(t)
	pages := []string{"/Contents 6 0 R /Resources << /Font << /F 8 0 R >> >>", "/Contents 7 0 R /Resources << /Font << /F 8 0 R >> >>"}
	path := writePDF(t, t.TempDir(), "font.pdf", pdftest.Annotated("", pages,
		pdftest.Stream("", "BT /F 9 Tf (A) Tj ET"), pdftest.Stream("", "BT /F 9 Tf (C) Tj ET"),
		"<< /Type /Font /Subtype /Foo /BaseFont /Sample /Encoding << /Differences [65 /A 67 /C] >> /ToUnicode 9 0 R >>",
		pdftest.Stream("", "begincmap 1 begincodespacerange <00> <ff> endcodespacerange 1 beginbfchar <41> <0041> endbfchar endcmap")))
	_, out, _ := check("-format", "json", path)
	var ids []string
	for _, f := range decodeReport(t, out).Findings {
		if f.RuleID == "text-maps-to-unicode" {
			if f.Code != "type-missing" || f.Location.Page != 2 {
				t.Fatalf("%+v", f)
			}
			ids = append(ids, f.ID)
		}
	}
	if len(ids) != 1 {
		t.Fatalf("%d findings\n%s", len(ids), out)
	}
	_, out, _ = show(path, ids[0], "-format", "json")
	f := decodeShown(t, out).Finding
	if f == nil || f.Location.Page != 2 || fmt.Sprint(f.Facts["codes"]) != "[0x43]" {
		t.Errorf("%s", out)
	}
}

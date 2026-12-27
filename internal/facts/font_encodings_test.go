package facts

import (
	"testing"

	"ua1.dev/uacheck/internal/fontprog"
)

func TestSimpleEncodingTablesMatchEncodedSets(t *testing.T) {
	for _, name := range []string{"StandardEncoding", "MacRomanEncoding", "WinAnsiEncoding", "MacExpertEncoding"} {
		table, ok := pdfEncodingNames(name)
		if !ok {
			t.Fatalf("missing table %s", name)
		}
		wantSet := encoded[name]
		for code := range 256 {
			has := table[code] != fontprog.NotdefName
			if has != wantSet[code] {
				t.Errorf("%s code %d (0x%02x): table=%q, encoded=%v", name, code, code, table[code], wantSet[code])
			}
			if has && !inGlyphList(table[code]) {
				t.Errorf("%s code %d: %q not in Adobe Glyph List", name, code, table[code])
			}
		}
	}
	if got, ok := glyphNameToUnicode("uni0041"); !ok || got != 'A' {
		t.Errorf("uni0041 = (%U, %v), want ('A', true)", got, ok)
	}
	if got, ok := glyphNameToUnicode("u1F600"); !ok || got != 0x1F600 {
		t.Errorf("u1F600 = (%U, %v), want (U+1F600, true)", got, ok)
	}
	if _, ok := glyphNameToUnicode("uniD800"); ok {
		t.Errorf("surrogate uniD800 should not be valid")
	}
}

// ISO 32000-1 Table 115: Mac OS Roman (used only for TrueType (1,0) cmap lookup)
// adds 15 glyph names absent from PDF MacRomanEncoding and replaces currency at
// 0xDB (219) with Euro. PDF MacRomanEncoding itself must remain unchanged.
func TestMacOSRomanTable115Differences(t *testing.T) {
	diffs := []struct {
		code byte
		name string
	}{
		{0xAD, "notequal"},
		{0xB0, "infinity"},
		{0xB2, "lessequal"},
		{0xB3, "greaterequal"},
		{0xB6, "partialdiff"},
		{0xB7, "summation"},
		{0xB8, "product"},
		{0xB9, "pi"},
		{0xBA, "integral"},
		{0xBD, "Omega"},
		{0xC3, "radical"},
		{0xC5, "approxequal"},
		{0xC6, "Delta"},
		{0xD7, "lozenge"},
		{0xDB, "Euro"},
		{0xF0, "apple"},
	}
	if len(diffs) != 16 {
		t.Fatalf("expected 16 Table 115 differences, got %d", len(diffs))
	}
	macPDF, ok := pdfEncodingNames("MacRomanEncoding")
	if !ok {
		t.Fatal("MacRomanEncoding missing")
	}
	for _, tt := range diffs {
		got, ok := macOSRomanByName[tt.name]
		if !ok || got != tt.code {
			t.Errorf("macOSRomanByName[%q] = (0x%02X, %v), want (0x%02X, true)", tt.name, got, ok, tt.code)
		}
		if tt.code == 0xDB {
			if macPDF[0xDB] != "currency" {
				t.Errorf("PDF MacRomanEncoding[0xDB] = %q, want currency", macPDF[0xDB])
			}
		} else if macPDF[tt.code] != fontprog.NotdefName {
			t.Errorf("PDF MacRomanEncoding[0x%02X] = %q, want .notdef", tt.code, macPDF[tt.code])
		}
	}
	if code, ok := macOSRomanByName["currency"]; ok {
		t.Errorf("currency must not be in Mac OS Roman, got 0x%02X", code)
	}
}

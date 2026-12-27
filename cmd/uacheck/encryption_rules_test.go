package main

import (
	"bytes"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// The finding about an encrypted file is on the document. Shown alone, it names
// the encryption dictionary and the flags, not a page or a security string.
func TestEncryptionFindings(t *testing.T) {
	needsSafeInput(t)
	const id = "encryption-allows-accessibility"
	// Revision 2 with bit 5 set and bit 10 clear.
	data, err := pdftest.EncryptPermissions(t.Context(), pdftest.Catalog(pdftest.CatalogXMP), 2, true, 0xfffff0d0)
	if err != nil {
		t.Fatal(err)
	}
	path := writePDF(t, t.TempDir(), "encrypted.pdf", data)

	code, out, _ := check("-format", "json", path)
	report := decodeReport(t, out)
	var finding rule.Finding
	for _, f := range report.Findings {
		if f.RuleID == id {
			finding = f
		}
		if f.RuleID == "encryption-permissions-present" {
			t.Errorf("unexpected finding %+v", f)
		}
	}
	if code != ExitFindings || finding.Code != "accessibility-permission-off" || finding.Outcome != rule.OutcomeFail ||
		finding.Location.On != rule.OnDocument || finding.Location.Page != 0 {
		t.Fatalf("exit %d finding %+v\n%s", code, finding, out)
	}
	code, out, _ = show(path, finding.ID, "-format", "json")
	shown := decodeShown(t, out)
	l := shown.Finding.Location
	if code != ExitFindings || !shown.Found || shown.Finding.RuleID != id || l.On != rule.OnDocument || l.Page != 0 ||
		!strings.HasSuffix(l.Object, " 0 R") || len(shown.Finding.Facts) != 1 || shown.Finding.Facts["P"] != float64(-3888) {
		t.Errorf("show: exit %d %+v\n%s", code, shown, out)
	}

	var explained, log bytes.Buffer
	if code := runExplain([]string{id}, &explained, &log); code != ExitOK {
		t.Fatalf("explain: exit %d %s", code, log.String())
	}
	if text := explained.String(); !strings.Contains(text, "7.16") || !strings.Contains(text, "26-002") ||
		!strings.Contains(text, "bit 10") || strings.Contains(text, "bit 5") {
		t.Errorf("explain:\n%s", text)
	}
}

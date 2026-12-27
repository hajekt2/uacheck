package main

import (
	"bytes"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func TestCLIContentMarkingRulesAndQualityVerdict(t *testing.T) {
	needsSafeInput(t)
	// A minimal PDF where Div holds direct marked content: marked-content-sits-legal-position
	// warns, conformance verdict must stay no_failures_found and default exit code must stay
	// ExitOK (0), while -fail-on quality exits ExitFindings (1).
	xmp := `<?xpacket begin="" id="W5M0MpCehiHzreSzNTczkc9d"?><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:pdfuaid="http://www.aiim.org/pdfua/ns/id/"><rdf:Description rdf:about=""><pdfuaid:part>1</pdfuaid:part><dc:title><rdf:Alt><rdf:li xml:lang="en">Sample</rdf:li></rdf:Alt></dc:title></rdf:Description></rdf:RDF></x:xmpmeta><?xpacket end="r"?>`
	makeContainer := func(role string) []byte {
		return pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /Lang (en) /MarkInfo << /Marked true >> /Metadata 8 0 R /ViewerPreferences << /DisplayDocTitle true >> /StructTreeRoot 3 0 R >>",
			"<< /Type /Pages /Kids [5 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
			"<< /Type /StructTreeRoot /K 4 0 R /ParentTree << /Nums [0 [7 0 R]] >> >>",
			"<< /Type /StructElem /S /Document /P 3 0 R /K [7 0 R] >>",
			"<< /Type /Page /Parent 2 0 R /StructParents 0 /Contents 6 0 R /Resources << >> >>",
			pdftest.Stream("", "/"+role+" << /MCID 0 >> BDC 0 0 10 10 re f EMC"),
			"<< /Type /StructElem /S /" + role + " /P 4 0 R /Pg 5 0 R /K 0 >>",
			pdftest.Stream("/Type /Metadata /Subtype /XML", xmp),
		})
	}
	dir := t.TempDir()
	divPath := writePDF(t, dir, "div-direct-content.pdf", makeContainer("Div"))

	code, out, errOut := check("-format", "json", "-rules", divPath)
	if code != ExitOK {
		t.Fatalf("expected default exit code %d for quality-only warning, got %d (stderr=%s)\n%s", ExitOK, code, errOut, out)
	}
	rep := decodeReport(t, out)
	if rep.Verdict != rule.VerdictNoFailuresFound {
		t.Fatalf("verdict=%q, want %q", rep.Verdict, rule.VerdictNoFailuresFound)
	}
	foundWarn := false
	for _, f := range rep.Findings {
		if f.RuleID == "marked-content-sits-legal-position" {
			if f.Outcome != rule.OutcomeWarn || f.Code != "content-in-grouping-container" {
				t.Fatalf("unexpected finding: %+v", f)
			}
			foundWarn = true
		}
	}
	if !foundWarn {
		t.Fatalf("expected marked-content-sits-legal-position warn finding, got %+v", rep.Findings)
	}

	// With -fail-on quality, exit code becomes ExitFindings (1).
	qCode, _, _ := check("-format", "json", "-fail-on", "quality", divPath)
	if qCode != ExitFindings {
		t.Fatalf("expected exit code %d with -fail-on quality, got %d", ExitFindings, qCode)
	}

	// Structural container (Table) also emits warn (never fail) on this quality rule.
	tblPath := writePDF(t, dir, "table-direct-content.pdf", makeContainer("Table"))
	_, tblOut, _ := check("-format", "json", "-rules", tblPath)
	tblRep := decodeReport(t, tblOut)
	foundTblWarn := false
	for _, f := range tblRep.Findings {
		if f.RuleID == "marked-content-sits-legal-position" {
			if f.Outcome != rule.OutcomeWarn || f.Code != "content-in-structural-container" {
				t.Fatalf("expected warn/content-in-structural-container on Table, got %+v", f)
			}
			foundTblWarn = true
		}
	}
	if !foundTblWarn {
		t.Fatalf("expected marked-content-sits-legal-position warn finding on Table, got %+v", tblRep.Findings)
	}
}

func TestCLIContentMarkingExplainShowAndNoLeak(t *testing.T) {
	needsSafeInput(t)
	for _, id := range []string{
		"content-tagged-or-artifact",
		"tagged-content-not-artifact",
		"artifact-content-not-tagged",
		"marked-content-sits-legal-position",
	} {
		var stdout, stderr bytes.Buffer
		code := run([]string{"explain", id}, &stdout, &stderr)
		if code != ExitOK || stderr.Len() != 0 || !strings.Contains(stdout.String(), id) {
			t.Fatalf("explain %s failed: code=%d err=%q out=%q", id, code, stderr.String(), stdout.String())
		}
	}

	const secret = "PRIVATE_DO_NOT_LEAK_71"
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /StructTreeRoot 3 0 R >>",
		"<< /Type /Pages /Kids [5 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
		"<< /Type /StructTreeRoot /K 4 0 R /ParentTree << /Nums [0 [7 0 R]] >> >>",
		"<< /Type /StructElem /S /Document /P 3 0 R /K [7 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /StructParents 0 /Contents 6 0 R /Resources << /Font << /F1 << /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >> >> >> >>",
		pdftest.Stream("", "BT /F1 12 Tf ("+secret+") Tj ET /P << /MCID 0 >> BDC /Artifact BMC 0 0 10 10 re f EMC EMC"),
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 5 0 R /K 0 >>",
	})
	dir := t.TempDir()
	pdfPath := writePDF(t, dir, "untagged-secret.pdf", data)

	code, out, _ := check("-format", "json", pdfPath)
	if code != ExitFindings {
		t.Fatalf("expected exit code %d, got %d\n%s", ExitFindings, code, out)
	}
	if strings.Contains(out, secret) {
		t.Fatalf("CLI JSON output leaked page text %q", secret)
	}
	rep := decodeReport(t, out)
	var checked int
	for _, f := range rep.Findings {
		if f.RuleID != "content-tagged-or-artifact" && f.RuleID != "tagged-content-not-artifact" {
			continue
		}
		checked++
		showCode, showOut, _ := show(pdfPath, f.ID, "-format", "json")
		s := decodeShown(t, showOut)
		if showCode != ExitFindings || !s.Found || strings.Contains(showOut, secret) {
			t.Fatalf("show %s/%s failed or leaked secret: code=%d out=%q", f.RuleID, f.ID, showCode, showOut)
		}
	}
	if checked < 2 {
		t.Fatalf("expected at least 2 content-marking findings checked via show, got %d", checked)
	}
}

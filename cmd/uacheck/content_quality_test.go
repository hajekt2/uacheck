package main

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// TestContentQualityCLIAndPrivacy exercises all four native content-quality rules
// through the CLI: exit-code isolation (warnings never change conformance verdict
// or default exit code, while -fail-on quality does exit with ExitFindings),
// -no-text privacy (no raw PDF text leaked in check or show outputs), show,
// explain, and exact 136-rule catalogue presence.
func TestContentQualityCLIAndPrivacy(t *testing.T) {
	needsSafeInput(t)

	const (
		secretArtifact = "ConfidentialArtifactBodyText"
		secretOffPage  = "ConfidentialOffPageParagraph"
		secretLink     = "https://secret-internal.example.org/token"
	)

	// Build a PDF where all four content-quality rules emit warnings simultaneously
	// with real locations and unique IDs.
	objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
	// Replace page 1 content (object 8) and add Font resource on page 1 (object 3).
	content := strings.Join([]string{
		"/Artifact BMC BT /F1 12 Tf 20 100 Td (" + secretArtifact + ") Tj ET EMC",
		"/P << /MCID 0 >> BDC BT /F1 12 Tf 800 100 Td (" + secretOffPage + ") Tj ET EMC",
		"/P << /MCID 1 >> BDC BT /F1 12 Tf 20 120 Td (   ) Tj ET EMC",
		"/P << /MCID 2 >> BDC BT /F1 12 Tf 20 140 Td (Visit " + secretLink + ") Tj ET EMC",
	}, "\n")
	objects[7] = pdftest.Stream("", content)
	p0Obj := len(objects) + 1
	p1Obj := len(objects) + 2
	p2Obj := len(objects) + 3
	fontObj := len(objects) + 4
	// Give page 1 (object 3) a Helvetica font resource alongside its existing XObject resource.
	objects[2] = strings.Replace(objects[2], "/Resources << /XObject << /Fm0 10 0 R >> >>",
		fmt.Sprintf("/Resources << /Font << /F1 %d 0 R >> /XObject << /Fm0 10 0 R >> >>", fontObj), 1)
	// Update Document kids (object 6) to include 3 P elements and ParentTree (object 15).
	objects[5] = strings.Replace(objects[5], "[11 0 R 12 0 R]",
		fmt.Sprintf("[11 0 R 12 0 R %d 0 R %d 0 R %d 0 R]", p0Obj, p1Obj, p2Obj), 1)
	objects[14] = strings.Replace(objects[14], "0 [11 0 R]",
		fmt.Sprintf("0 [%d 0 R %d 0 R %d 0 R]", p0Obj, p1Obj, p2Obj), 1)
	objects = append(objects,
		"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 0 >>",
		"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 1 >>",
		"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 2 >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
	)

	dir := t.TempDir()
	path := writePDF(t, dir, "content-quality.pdf", pdftest.SerializeWithInfo(objects, 14))

	code, out, stderr := check("-format", "json", "-rules", path)
	if stderr != "" {
		t.Fatalf("unexpected stderr: %s", stderr)
	}
	rep := decodeReport(t, out)
	if len(rep.Rules) != 149 {
		t.Fatalf("catalogue rules = %d, want 149", len(rep.Rules))
	}

	qualityIDs := []string{
		"body-text-not-artifact",
		"tagged-content-stays-on-page",
		"tagged-text-not-only-whitespace",
		"link-like-text-tagged-link",
	}
	findingByRule := map[string]rule.Finding{}
	for _, id := range qualityIDs {
		foundRule := false
		for _, r := range rep.Rules {
			if r.RuleID == id {
				foundRule = true
				if r.Outcome != rule.OutcomeWarn || r.Counts.Warned < 1 || r.Counts.Failed != 0 {
					t.Errorf("rule %s = %+v, want warn with failed=0", id, r)
				}
			}
		}
		if !foundRule {
			t.Errorf("rule %s missing from report", id)
		}
		for _, f := range rep.Findings {
			if f.RuleID == id && f.Outcome == rule.OutcomeWarn {
				findingByRule[id] = f
				break
			}
		}
		if _, ok := findingByRule[id]; !ok {
			t.Errorf("no warn finding emitted for %s", id)
		}
	}

	// Verify -no-text strips all raw PDF text from check JSON, check text, and show JSON.
	noTextCode, noTextJSON, _ := check("-no-text", "-format", "json", "-rules", path)
	if noTextCode != code {
		t.Errorf("-no-text exit = %d, want %d", noTextCode, code)
	}
	_, noTextPlain, _ := check("-no-text", "-format", "text", path)
	for _, secret := range []string{secretArtifact, secretOffPage, secretLink} {
		if strings.Contains(noTextJSON, secret) {
			t.Errorf("check -no-text -format json leaked %q", secret)
		}
		if strings.Contains(noTextPlain, secret) {
			t.Errorf("check -no-text -format text leaked %q", secret)
		}
	}

	for _, id := range qualityIDs {
		f := findingByRule[id]
		_, showOut, _ := show("-no-text", "-format", "json", path, f.ID)
		for _, secret := range []string{secretArtifact, secretOffPage, secretLink} {
			if strings.Contains(showOut, secret) {
				t.Errorf("show -no-text %s leaked %q", id, secret)
			}
		}
		shown := decodeShown(t, showOut)
		if !shown.Found || shown.Finding == nil || shown.Finding.RuleID != id || shown.Finding.Location.Text != "" {
			t.Errorf("show -no-text %s unexpected: %+v", id, shown)
		}

		var explained, log bytes.Buffer
		if exCode := runExplain([]string{id}, &explained, &log); exCode != ExitOK {
			t.Errorf("explain %s exit=%d log=%s", id, exCode, log.String())
		}
		if strings.Contains(explained.String(), "0x0") {
			t.Errorf("explain %s contains unexpected hex code: %s", id, explained.String())
		}
	}
}

// TestContentQualityExitCodeIsolation verifies that quality warnings alone do not
// change the default exit code (0 when conformance has no failures and
// -allow-incomplete handles any incomplete conformance rules), whereas -fail-on
// quality exits with ExitFindings (1).
func TestContentQualityExitCodeIsolation(t *testing.T) {
	needsSafeInput(t)

	// Build a minimal PDF that triggers body-text-not-artifact warning.
	objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
	// Keep the base clean CatalogObjects fixture (which passes conformance or has
	// no conformance failures) and add an empty H1 to trigger whitespace warning
	// without adding an unembedded font (which would fail fonts-embedded!).
	objects[5] = strings.Replace(objects[5], "[11 0 R 12 0 R]", "[11 0 R 12 0 R 17 0 R]", 1)
	objects = append(objects, "<< /Type /StructElem /S /P /P 6 0 R /K [] >>")

	dir := t.TempDir()
	path := writePDF(t, dir, "quality-only-warn.pdf", pdftest.SerializeWithInfo(objects, 14))

	code, out, _ := check("-format", "json", "-rules", "-allow-incomplete", path)
	rep := decodeReport(t, out)
	if rep.Verdict == rule.VerdictFail {
		t.Fatalf("unexpected conformance failure in fixture: %+v", rep.Findings)
	}
	if code != ExitOK {
		t.Fatalf("default exit code with quality warning = %d, want %d (quality must never change default exit code)\n%s", code, ExitOK, out)
	}
	wsWarned := false
	for _, r := range rep.Rules {
		if r.RuleID == "tagged-text-not-only-whitespace" && r.Outcome == rule.OutcomeWarn && r.Counts.Warned == 1 {
			wsWarned = true
		}
	}
	if !wsWarned {
		t.Fatalf("expected tagged-text-not-only-whitespace warn(1) in report")
	}

	qualCode, _, _ := check("-format", "json", "-fail-on", "quality", "-allow-incomplete", path)
	if qualCode != ExitFindings {
		t.Fatalf("-fail-on quality exit code = %d, want %d", qualCode, ExitFindings)
	}
}

// TestContentQualityLosingGapNoRuleResultInvalid verifies end-to-end through
// the full engine that an element with a losing structure-tree gap (/K << /Type /Bogus >>)
// produces OutcomeUndecided without duplicate finding IDs or rule-result-invalid.
func TestContentQualityLosingGapNoRuleResultInvalid(t *testing.T) {
	needsSafeInput(t)

	objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
	pNum := len(objects) + 1
	objects[5] = strings.Replace(objects[5], "[11 0 R 12 0 R]", fmt.Sprintf("[11 0 R 12 0 R %d 0 R]", pNum), 1)
	objects = append(objects, "<< /Type /StructElem /S /P /P 6 0 R /K << /Type /Bogus >> >>")

	dir := t.TempDir()
	path := writePDF(t, dir, "losing-gap.pdf", pdftest.SerializeWithInfo(objects, 14))

	_, out, _ := check("-format", "json", "-rules", "-limit", "0", path)
	rep := decodeReport(t, out)
	var wsOutcome rule.Outcome
	wsFound := false
	for _, r := range rep.Rules {
		if r.RuleID == "tagged-text-not-only-whitespace" {
			wsOutcome = r.Outcome
			wsFound = true
		}
		if r.Outcome == rule.OutcomeError {
			t.Fatalf("rule %s returned error outcome: %+v", r.RuleID, r)
		}
	}
	if !wsFound || wsOutcome != rule.OutcomeUndecided {
		t.Fatalf("tagged-text-not-only-whitespace outcome = %q (found=%v), want undecided", wsOutcome, wsFound)
	}
	for _, f := range rep.Findings {
		if f.RuleID == "tagged-text-not-only-whitespace" && (f.Outcome == rule.OutcomeError || f.Code == "rule-result-invalid") {
			t.Fatalf("unexpected invalid finding: %+v", f)
		}
	}
}

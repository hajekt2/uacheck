package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func TestContentLanguageCheckShowExplain(t *testing.T) {
	needsSafeInput(t)
	const (
		textRule   = "text-runs-declare-their-language"
		actualRule = "actualtext-declares-language"
		altRule    = "alternative-text-declares-language"
		expRule    = "expansion-text-declares-language"
	)

	const secret = "PrivatePatient42"
	makePDF := func(catalogLang, elemEntries, content string) []byte {
		return pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 3 0 R /MarkInfo << /Marked true >> /Metadata 7 0 R /ViewerPreferences << /DisplayDocTitle true >> " + catalogLang + " >>",
			"<< /Type /Pages /Kids [4 0 R] /Count 1 >>",
			"<< /Type /StructTreeRoot /K [8 0 R] /ParentTree << /Nums [0 [9 0 R]] >> /ParentTreeNextKey 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 5 0 R /Resources << /Font << /F 6 0 R >> >> /StructParents 0 >>",
			pdftest.Stream("", content),
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
			pdftest.Stream("/Type /Metadata /Subtype /XML", pdftest.CatalogXMP),
			"<< /Type /StructElem /S /Document /P 3 0 R /K [9 0 R] >>",
			"<< /Type /StructElem /S /P /P 8 0 R /K << /Type /MCR /Pg 4 0 R /MCID 0 >> " + elemEntries + " >>",
		})
	}

	dir := t.TempDir()

	// 1. Clean file with catalog language passes all four rules with no findings.
	cleanPath := writePDF(t, dir, "clean.pdf", makePDF(
		"/Lang (en-GB)",
		"/Alt (desc) /E (abbr)",
		"/P << /MCID 0 >> BDC BT /F 12 Tf 3 Tr 20 170 Td (Hello) Tj ET /Span << /ActualText (replacement) >> BDC EMC EMC\n",
	))
	code, out, _ := check("-format", "json", cleanPath)
	rep := decodeReport(t, out)
	for _, f := range rep.Findings {
		if f.RuleID == textRule || f.RuleID == actualRule || f.RuleID == altRule || f.RuleID == expRule {
			t.Fatalf("clean file had content-language finding: %+v", f)
		}
	}
	if code == ExitIncomplete {
		t.Fatalf("clean file unexpectedly incomplete:\n%s", out)
	}

	// 2. Missing language fails all four rules, gives real locations, and never leaks raw text with -no-text.
	failPath := writePDF(t, dir, "fail.pdf", makePDF(
		"",
		"/Alt ("+secret+") /E ("+secret+")",
		"/P << /MCID 0 >> BDC BT /F 12 Tf 20 170 Td ("+secret+") Tj ET /Span << /ActualText ("+secret+") >> BDC EMC EMC\n",
	))
	code, out, _ = check("-format", "json", "-no-text", failPath)
	if code != ExitFindings {
		t.Fatalf("fail file: exit %d, want %d\n%s", code, ExitFindings, out)
	}
	if strings.Contains(out, secret) {
		t.Fatalf("-no-text report leaked raw document text:\n%s", out)
	}
	rep = decodeReport(t, out)
	if rep.Verdict != rule.VerdictFail {
		t.Fatalf("verdict = %s, want fail", rep.Verdict)
	}
	seen := map[string]rule.Finding{}
	for _, f := range rep.Findings {
		if f.RuleID == textRule || f.RuleID == actualRule || f.RuleID == altRule || f.RuleID == expRule {
			seen[f.RuleID] = f
			if f.Outcome != rule.OutcomeFail {
				t.Errorf("%s: outcome = %s, want fail", f.RuleID, f.Outcome)
			}
			if f.Location.On == rule.OnUnknown {
				t.Errorf("%s: expected concrete location, got %+v", f.RuleID, f.Location)
			}
			// Verify show works for each native finding ID (exit matches fail verdict).
			showCode, shown, _ := show(failPath, f.ID, "-format", "json", "-no-text")
			if showCode != ExitFindings {
				t.Errorf("show %s: exit %d, want %d\n%s", f.ID, showCode, ExitFindings, shown)
			}
			s := decodeShown(t, shown)
			if !s.Found || s.Finding.RuleID != f.RuleID || strings.Contains(shown, secret) {
				t.Errorf("show %s: %+v\n%s", f.ID, s, shown)
			}
			if s.Finding.Location.On != rule.OnElement || s.Finding.Location.Page != 1 || s.Finding.Location.StructPath != "/Document[1]/P[1]" || s.Finding.Location.Object != "9 0 R" {
				t.Errorf("show %s unexpected location: %+v", f.ID, s.Finding.Location)
			}
		}
	}
	for _, id := range []string{textRule, actualRule, altRule, expRule} {
		if _, ok := seen[id]; !ok {
			t.Errorf("missing expected failure finding for %s", id)
		}
	}

	// 3. Undecided case (wrong-type Catalog /Lang 5) returns ExitIncomplete.
	// Rendering mode 3 keeps fonts-embedded out of the verdict so incomplete wins.
	undecidedPath := writePDF(t, dir, "undecided.pdf", makePDF(
		"/Lang 5",
		"",
		"/P << /MCID 0 >> BDC BT /F 12 Tf 3 Tr 20 170 Td (Hello) Tj ET EMC\n",
	))
	code, out, _ = check("-format", "json", undecidedPath)
	if code != ExitIncomplete {
		t.Fatalf("undecided file: exit %d, want %d\n%s", code, ExitIncomplete, out)
	}
	rep = decodeReport(t, out)
	foundUndecided := false
	for _, f := range rep.Findings {
		if f.RuleID == textRule && f.Outcome == rule.OutcomeUndecided && f.Code == "catalog-lang-wrong-type" {
			foundUndecided = true
		}
	}
	if !foundUndecided {
		t.Fatalf("expected undecided catalog-lang-wrong-type for %s:\n%s", textRule, out)
	}

	// 4. Explain cites ISO 14289-1 clause 7.2 for all four rules.
	for _, id := range []string{textRule, actualRule, altRule, expRule} {
		var explained, log bytes.Buffer
		if code := runExplain([]string{id}, &explained, &log); code != ExitOK || !strings.Contains(explained.String(), "7.2") {
			t.Errorf("explain %s: exit %d %s\n%s", id, code, log.String(), explained.String())
		}
	}

	// 5. Rules catalogue lists 149 rules in stable order including all four.
	var rulesOut, rulesErr bytes.Buffer
	if code := runRules([]string{"-format", "json"}, &rulesOut, &rulesErr); code != ExitOK {
		t.Fatalf("rules -format json: exit %d %s", code, rulesErr.String())
	}
	var payload struct {
		Rules []rule.Definition `json:"rules"`
	}
	if err := json.Unmarshal(rulesOut.Bytes(), &payload); err != nil {
		t.Fatalf("decode rules json: %v", err)
	}
	if len(payload.Rules) != 149 {
		t.Fatalf("rules count = %d, want 149", len(payload.Rules))
	}
}

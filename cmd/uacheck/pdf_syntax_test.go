package main

import (
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// pdf-syntax is a quality rule: it reports a mistake in the content and changes
// neither the verdict nor the default exit code, and -no-text quotes nothing.
func TestPDFSyntaxCLI(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	file := func(extra string) string {
		objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
		objects[7] = pdftest.Stream("", "/Custom << /MCID 0 >> BDC\nq 2 0 0 3 20 30 cm /Fm0 Do Q\nEMC\n"+extra)
		return writePDF(t, dir, "syntax.pdf", pdftest.SerializeWithInfo(objects, 14))
	}
	run := func(extra string, args ...string) (int, string, rule.Verdict, rule.Outcome) {
		t.Helper()
		code, out, log := check(append(append([]string{"-format", "json", "-rules"}, args...), file(extra))...)
		if log != "" {
			t.Fatalf("stderr: %s", log)
		}
		report := decodeReport(t, out)
		catalogue, err := rule.Builtin()
		if err != nil {
			t.Fatal(err)
		}
		definitions := catalogue.Definitions()
		if len(report.Rules) != len(definitions) || len(definitions) != 155 {
			t.Fatalf("%d rules in the report, %d in the catalogue", len(report.Rules), len(definitions))
		}
		var outcome rule.Outcome
		for i, r := range report.Rules {
			if r.RuleID != definitions[i].ID {
				t.Fatalf("rule %d is %s, want %s", i, r.RuleID, definitions[i].ID)
			}
			if r.RuleID == "pdf-syntax" {
				outcome = r.Outcome
			}
		}
		return code, out, report.Verdict, outcome
	}

	cleanCode, _, cleanVerdict, cleanOutcome := run("")
	if cleanOutcome != rule.OutcomePass {
		t.Fatalf("clean file: %s", cleanOutcome)
	}
	code, out, verdict, outcome := run("q\n")
	if outcome != rule.OutcomeWarn || code != cleanCode || verdict != cleanVerdict {
		t.Errorf("unbalanced q: %s, exit %d and verdict %s, clean %d and %s", outcome, code, verdict, cleanCode, cleanVerdict)
	}
	if !strings.Contains(out, `"graphics-state-unbalanced"`) {
		t.Errorf("no finding: %s", out)
	}
	if _, out, _, outcome = run("BT /F 1 Tf (SECRET) Tj ET SECRET\n", "-no-text"); outcome != rule.OutcomeWarn || strings.Contains(out, "SECRET") {
		t.Errorf("unknown operator: %s: %s", outcome, out)
	}
	if _, out, _, outcome = run("/SECRET#zz Do\n", "-no-text"); outcome != rule.OutcomeWarn || !strings.Contains(out, `"content-token-malformed"`) || strings.Contains(out, "SECRET") {
		t.Errorf("bad name escape: %s: %s", outcome, out)
	}
}

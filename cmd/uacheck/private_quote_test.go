package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// Existing rules must not quote text from a Private element or its descendants
// (including role aliases) in Location.Text or Location.Under across check JSON,
// check text, check SARIF, show JSON, show text, and -no-text.
func TestPrivateTextWithheldInQuotations(t *testing.T) {
	needsSafeInput(t)

	mark := func(mcid int, text string) string {
		return fmt.Sprintf("/P << /MCID %d >> BDC BT /F 12 Tf 10 %d Td (%s) Tj ET EMC ", mcid, 180-15*mcid, text)
	}
	content := mark(0, "Public") +
		mark(1, "TopSecret") +
		mark(2, "NestedSecret") +
		mark(3, "Overview") +
		mark(4, "Before") +
		mark(5, "AliasSecret") +
		mark(6, "After") +
		mark(7, "OnlySecret") +
		mark(8, "Ordinary quote")

	// Existing rules triggered on this synthetic PDF:
	// - first-numbered-heading-h1: H2 is the first numbered heading (quotes H2 Text)
	// - p-element-placement: nested P inside P (quotes P Text and H2 Under)
	// - figure-alternative-text: Figure without Alt containing only Private (quotes Figure Text="" and H2 Under)
	// - p-element-placement: ordinary nested P control (quotes "Ordinary quote" and H2 Under)
	pdfData := pdftest.Tagged(
		"/RoleMap << /Secret /Private >> /K << /S /Document /K ["+
			"<< /S /H2 /Pg 5 0 R /K [0 << /S /Private /Pg 5 0 R /K [1 << /S /P /Pg 5 0 R /K 2 >>] >> 3] >> "+
			"<< /S /P /Pg 5 0 R /K << /S /P /Pg 5 0 R /K [4 << /S /Secret /Pg 5 0 R /K 5 >> 6] >> >> "+
			"<< /S /Figure /Pg 5 0 R /K << /S /Private /Pg 5 0 R /K 7 >> >> "+
			"<< /S /P /Pg 5 0 R /K << /S /P /Pg 5 0 R /K 8 >> >>"+
			"] >>",
		[]string{content},
	)
	path := writePDF(t, t.TempDir(), "private-quotes.pdf", pdfData)

	secrets := []string{"TopSecret", "NestedSecret", "AliasSecret", "OnlySecret"}
	assertNoSecret := func(where, out string) {
		t.Helper()
		for _, s := range secrets {
			if strings.Contains(out, s) {
				t.Errorf("%s leaked private text %q:\n%s", where, s, out)
			}
		}
	}

	_, jsonOut, _ := check("-format", "json", path)
	assertNoSecret("check json", jsonOut)
	rep := decodeReport(t, jsonOut)

	_, textOut, _ := check(path)
	assertNoSecret("check text", textOut)
	for _, want := range []string{
		`text "Public Overview"`,
		`text "Before After"`,
		`text "Ordinary quote"`,
		`under "Public Overview"`,
	} {
		if !strings.Contains(textOut, want) {
			t.Errorf("check text missing %s:\n%s", want, textOut)
		}
	}

	_, sarifOut, _ := check("-format", "sarif", path)
	assertNoSecret("check sarif", sarifOut)

	findByPath := func(ruleID, structPath string) rule.Finding {
		t.Helper()
		i := slices.IndexFunc(rep.Findings, func(f rule.Finding) bool {
			return f.RuleID == ruleID && f.Location.StructPath == structPath
		})
		if i < 0 {
			t.Fatalf("missing finding for %s at %s in:\n%s", ruleID, structPath, jsonOut)
		}
		return rep.Findings[i]
	}

	h2Finding := findByPath("first-numbered-heading-h1", "/Document[1]/H2[1]")
	if h2Finding.Location.Text != "Public Overview" || h2Finding.Location.Under != "" {
		t.Errorf("H2 finding location: got Text=%q Under=%q", h2Finding.Location.Text, h2Finding.Location.Under)
	}

	mixedP := findByPath("p-element-placement", "/Document[1]/P[1]/P[1]")
	if mixedP.Location.Text != "Before After" || mixedP.Location.Under != "Public Overview" {
		t.Errorf("mixed P finding location: got Text=%q Under=%q", mixedP.Location.Text, mixedP.Location.Under)
	}

	privOnlyFig := findByPath("figure-alternative-text", "/Document[1]/Figure[1]")
	if privOnlyFig.Location.Text != "" || privOnlyFig.Location.Under != "Public Overview" {
		t.Errorf("private-only Figure finding location: got Text=%q Under=%q", privOnlyFig.Location.Text, privOnlyFig.Location.Under)
	}

	ordinaryP := findByPath("p-element-placement", "/Document[1]/P[2]/P[1]")
	if ordinaryP.Location.Text != "Ordinary quote" || ordinaryP.Location.Under != "Public Overview" {
		t.Errorf("ordinary P finding location: got Text=%q Under=%q", ordinaryP.Location.Text, ordinaryP.Location.Under)
	}

	// Verify uacheck show (JSON and text) for each finding.
	for _, f := range []rule.Finding{h2Finding, mixedP, privOnlyFig, ordinaryP} {
		_, showJSON, _ := show(path, f.ID, "-format", "json")
		assertNoSecret("show json "+f.ID, showJSON)
		shown := decodeShown(t, showJSON)
		if !shown.Found || shown.Finding == nil {
			t.Fatalf("show %s did not find finding: %s", f.ID, showJSON)
		}
		if shown.Finding.Location.Text != f.Location.Text || shown.Finding.Location.Under != f.Location.Under {
			t.Errorf("show %s location mismatch: got %+v, want %+v", f.ID, shown.Finding.Location, f.Location)
		}

		_, showText, _ := show(path, f.ID)
		assertNoSecret("show text "+f.ID, showText)

		// Verify -no-text removes quotes while keeping IDs and place metadata intact.
		_, noTextShowJSON, _ := show("-no-text", "-format", "json", path, f.ID)
		assertNoSecret("show -no-text json "+f.ID, noTextShowJSON)
		hidden := decodeShown(t, noTextShowJSON)
		if !hidden.Found || hidden.Finding == nil || hidden.Finding.ID != f.ID ||
			hidden.Finding.Location.Text != "" || hidden.Finding.Location.Under != "" ||
			hidden.Finding.Location.StructPath != f.Location.StructPath || hidden.Finding.Location.Page != f.Location.Page {
			t.Errorf("show -no-text %s: got %+v", f.ID, hidden.Finding)
		}
	}

	// Verify check -no-text leaves out quotes and preserves IDs/verdict.
	_, noTextCheckJSON, _ := check("-no-text", "-format", "json", path)
	assertNoSecret("check -no-text json", noTextCheckJSON)
	noTextRep := decodeReport(t, noTextCheckJSON)
	if noTextRep.Verdict != rep.Verdict || len(noTextRep.Findings) != len(rep.Findings) {
		t.Fatalf("check -no-text changed verdict/count: %v/%d vs %v/%d", noTextRep.Verdict, len(noTextRep.Findings), rep.Verdict, len(rep.Findings))
	}
	for i, f := range noTextRep.Findings {
		if f.ID != rep.Findings[i].ID || f.Location.Text != "" || f.Location.Under != "" {
			t.Errorf("check -no-text finding %d: got ID=%q Text=%q Under=%q", i, f.ID, f.Location.Text, f.Location.Under)
		}
	}
}

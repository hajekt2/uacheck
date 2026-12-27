package main

import (
	"bytes"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func TestAnnotationLanguageCLICheckShowExplainAndNoText(t *testing.T) {
	needsSafeInput(t)
	const (
		annotLangRule = "annotation-text-declares-language"
		formLangRule  = "form-field-text-declares-language"
		secretAnnot   = "SECRET_ANNOT_TEXT_4481"
		secretField   = "SECRET_FORM_TOOLTIP_8823"
	)

	dir := t.TempDir()

	// Red PDF: fails both annotation-text-declares-language (obj 5) and
	// form-field-text-declares-language (obj 6), with secret Contents/TU text
	// that must never appear in any output (with or without -no-text).
	redPath := writePDF(t, dir, "red.pdf", pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R /AcroForm << /Fields [6 0 R] >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [5 0 R 6 0 R] >>",
		"<< /Type /StructTreeRoot /K [7 0 R 8 0 R] >>",
		"<< /Subtype /Text /Rect [10 20 40 50] /Contents (" + secretAnnot + ") >>",
		"<< /Subtype /Widget /FT /Tx /T (email) /TU (" + secretField + ") /Rect [60 20 120 50] >>",
		"<< /Type /StructElem /S /Annot /P 4 0 R /K << /Type /OBJR /Obj 5 0 R >> >>",
		"<< /Type /StructElem /S /Form /P 4 0 R /K << /Type /OBJR /Obj 6 0 R >> >>",
	}))

	code, out, _ := check("-format", "json", "-rules", redPath)
	if code != ExitFindings {
		t.Fatalf("red check exit = %d, want %d\n%s", code, ExitFindings, out)
	}
	if strings.Contains(out, secretAnnot) || strings.Contains(out, secretField) {
		t.Fatalf("check json leaked secret Contents or TU text:\n%s", out)
	}

	_, noTextOut, _ := check("-format", "json", "-no-text", "-rules", redPath)
	if strings.Contains(noTextOut, secretAnnot) || strings.Contains(noTextOut, secretField) {
		t.Fatalf("check -no-text json leaked secret Contents or TU text:\n%s", noTextOut)
	}

	_, textOut, _ := check("-format", "text", "-no-text", redPath)
	if strings.Contains(textOut, secretAnnot) || strings.Contains(textOut, secretField) {
		t.Fatalf("check -no-text text leaked secret Contents or TU text:\n%s", textOut)
	}

	rep := decodeReport(t, out)
	byRule := map[string]rule.Finding{}
	for _, f := range rep.Findings {
		if f.RuleID == annotLangRule || f.RuleID == formLangRule {
			byRule[f.RuleID] = f
		}
	}
	for _, want := range []struct {
		id     string
		code   string
		object string
	}{
		{annotLangRule, "language-missing", "5 0 R"},
		{formLangRule, "language-missing", "6 0 R"},
	} {
		f, ok := byRule[want.id]
		if !ok {
			t.Fatalf("missing finding for %s", want.id)
		}
		if f.Outcome != rule.OutcomeFail || f.Code != want.code || f.Location.On != rule.OnAnnotation || f.Location.Page != 1 {
			t.Errorf("%s finding = %+v, want fail/%s on annotation page 1", want.id, f, want.code)
		}
		showCode, showOut, _ := show(redPath, f.ID, "-format", "json", "-no-text")
		if strings.Contains(showOut, secretAnnot) || strings.Contains(showOut, secretField) {
			t.Errorf("show -no-text %s leaked secret text:\n%s", want.id, showOut)
		}
		shown := decodeShown(t, showOut)
		if showCode != ExitFindings || !shown.Found || shown.Finding.RuleID != want.id || shown.Finding.Location.Object != want.object {
			t.Errorf("show %s: exit=%d shown=%+v want obj %q", want.id, showCode, shown, want.object)
		}
		var explained, log bytes.Buffer
		if exCode := runExplain([]string{want.id}, &explained, &log); exCode != ExitOK || !strings.Contains(explained.String(), want.id) {
			t.Errorf("explain %s: exit=%d out=%q log=%q", want.id, exCode, explained.String(), log.String())
		}
	}

	// Outer-tag undecided PDF: Form element has no Lang, enclosing P has Lang (en),
	// no Catalog Lang -> form-field-text-declares-language reports undecided with
	// description-language-only-further-out.
	outerPath := writePDF(t, dir, "outer.pdf", pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R /AcroForm << /Fields [5 0 R] >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [5 0 R] >>",
		"<< /Type /StructTreeRoot /K [7 0 R] >>",
		"<< /Subtype /Widget /FT /Tx /T (email) /TU (Enter email) /Rect [60 20 120 50] >>",
		"<< /Type /StructElem /S /Form /P 7 0 R /K << /Type /OBJR /Obj 5 0 R >> >>",
		"<< /Type /StructElem /S /P /P 4 0 R /Lang (en) /K [6 0 R] >>",
	}))
	_, outerOut, _ := check("-format", "json", "-rules", outerPath)
	outerRep := decodeReport(t, outerOut)
	foundOuter := false
	for _, f := range outerRep.Findings {
		if f.RuleID == formLangRule && f.Outcome == rule.OutcomeUndecided && f.Code == "description-language-only-further-out" {
			foundOuter = true
			if f.Location.On != rule.OnAnnotation || f.Location.Page != 1 {
				t.Errorf("outer finding location = %+v, want annotation page 1", f.Location)
			}
		}
	}
	if !foundOuter {
		t.Fatalf("missing description-language-only-further-out finding in:\n%s", outerOut)
	}

	// Green PDF: declaring Lang on Catalog makes both rules pass.
	greenPath := writePDF(t, dir, "green.pdf", pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /Lang (en) /StructTreeRoot 4 0 R /AcroForm << /Fields [6 0 R] >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [5 0 R 6 0 R] >>",
		"<< /Type /StructTreeRoot /K [7 0 R 8 0 R] >>",
		"<< /Subtype /Text /Rect [10 20 40 50] /Contents (Helpful note) >>",
		"<< /Subtype /Widget /FT /Tx /T (email) /TU (Enter email) /Rect [60 20 120 50] >>",
		"<< /Type /StructElem /S /Annot /P 4 0 R /K << /Type /OBJR /Obj 5 0 R >> >>",
		"<< /Type /StructElem /S /Form /P 4 0 R /K << /Type /OBJR /Obj 6 0 R >> >>",
	}))
	_, greenOut, _ := check("-format", "json", "-rules", greenPath)
	greenRep := decodeReport(t, greenOut)
	for _, r := range greenRep.Rules {
		if r.RuleID == annotLangRule || r.RuleID == formLangRule {
			if r.Outcome != rule.OutcomePass {
				t.Errorf("green %s = %s (counts=%+v), want pass", r.RuleID, r.Outcome, r.Counts)
			}
		}
	}

	// Live CLI repros: 0 0 R in /Annots (on a repaired xref) and unreadable entry
	// alongside /Subtype /annotation must produce undecided (never internal error / rule-result-invalid).
	rawZero := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /Lang (en) >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [0 0 R] >>",
	})
	at := bytes.LastIndex(rawZero, []byte("startxref\n")) + len("startxref\n")
	zeroRefPath := writePDF(t, dir, "zero-ref.pdf", append(append(bytes.Clone(rawZero[:at]), '1'), rawZero[at:]...))
	_, zeroOut, _ := check("-format", "json", "-rules", zeroRefPath)
	zeroRep := decodeReport(t, zeroOut)
	for _, r := range zeroRep.Rules {
		if r.RuleID == annotLangRule && r.Outcome != rule.OutcomeUndecided {
			t.Errorf("zero-ref %s = %s, want undecided", r.RuleID, r.Outcome)
		}
	}

	subtypeAnnotPath := writePDF(t, dir, "subtype-annotation.pdf", pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /Lang (en) >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [42 4 0 R] >>",
		"<< /Subtype /annotation /Rect [10 10 50 50] /Contents (hi) /StructParent (bad) >>",
	}))
	_, subOut, _ := check("-format", "json", "-rules", subtypeAnnotPath)
	subRep := decodeReport(t, subOut)
	subFindings := 0
	for _, r := range subRep.Rules {
		if r.RuleID == annotLangRule && r.Outcome != rule.OutcomeUndecided {
			t.Errorf("subtype-annotation %s = %s, want undecided", r.RuleID, r.Outcome)
		}
	}
	for _, f := range subRep.Findings {
		if f.RuleID == annotLangRule && f.Outcome == rule.OutcomeUndecided {
			subFindings++
		}
	}
	if subFindings != 2 {
		t.Errorf("subtype-annotation %s findings = %d, want 2 distinct undecided findings", annotLangRule, subFindings)
	}
}

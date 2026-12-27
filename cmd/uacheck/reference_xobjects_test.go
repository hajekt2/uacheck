package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/report"
	"ua1.dev/uacheck/internal/rule"
)

// TestReferenceXObjectsCLICheckShowExplainAndPrivacy exercises check, show, and
// explain end to end for no-reference-xobjects (ISO 14289-1 clause 7.20;
// Matterhorn 30-001), verifying page/object locations, privacy (no external
// filename leakage), and catalogue rule count preservation.
func TestReferenceXObjectsCLICheckShowExplainAndPrivacy(t *testing.T) {
	needsSafeInput(t)

	const secretPath = "/home/private/secret-reference-source.pdf"

	cleanWithForm := func(formExtra string) []byte {
		objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
		objects[5] = "<< /Type /StructElem /S /Document /Lang (en-US) /P 5 0 R /K [11 0 R 12 0 R] >>"
		if formExtra != "" {
			objects[9] = strings.Replace(objects[9], "/Subtype /Form", "/Subtype /Form"+formExtra, 1)
		}
		return pdftest.SerializeWithInfo(objects, 14)
	}

	dir := t.TempDir()
	path := writePDF(t, dir, "refxobj.pdf", cleanWithForm(""))

	// 1. Clean normal Form XObject passes no-reference-xobjects and preserves all 149 catalogue rules.
	code, out, log := check("-format", "json", "-rules", path)
	if code != ExitOK || log != "" {
		t.Fatalf("clean form check: exit=%d stderr=%q\n%s", code, log, out)
	}
	rep := decodeReport(t, out)
	if len(rep.Rules) != 149 {
		t.Fatalf("rules count = %d, want 149", len(rep.Rules))
	}
	var cleanRule *report.RuleResult
	for i := range rep.Rules {
		if rep.Rules[i].RuleID == "no-reference-xobjects" {
			cleanRule = &rep.Rules[i]
			break
		}
	}
	if cleanRule == nil || cleanRule.Outcome != rule.OutcomePass || cleanRule.Counts.Passed != 1 {
		t.Fatalf("clean no-reference-xobjects rule = %+v, want pass(1)", cleanRule)
	}

	// 2. Reference XObject fails with exit 1, reports Page + Object in show, and never leaks /Ref /F.
	writePDF(t, dir, "refxobj.pdf", cleanWithForm(" /Ref << /F ("+secretPath+") /Page 0 /ID [<AABBCCDD> <11223344>] >>"))
	code, out, log = check("-format", "json", "-rules", path)
	if code != ExitFindings || log != "" {
		t.Fatalf("ref xobject check: exit=%d stderr=%q\n%s", code, log, out)
	}
	if strings.Contains(out, secretPath) || strings.Contains(out, "AABBCCDD") {
		t.Fatalf("check JSON output leaked Ref metadata:\n%s", out)
	}
	rep = decodeReport(t, out)
	if rep.Verdict != rule.VerdictFail {
		t.Fatalf("verdict = %s, want fail", rep.Verdict)
	}
	var refFinding *rule.Finding
	for i := range rep.Findings {
		if rep.Findings[i].RuleID == "no-reference-xobjects" {
			refFinding = &rep.Findings[i]
			break
		}
	}
	if refFinding == nil {
		t.Fatalf("no-reference-xobjects finding missing: %+v", rep.Findings)
	}
	if refFinding.Outcome != rule.OutcomeFail || refFinding.Code != "reference-xobject-present" ||
		refFinding.Location.On != rule.OnPage || refFinding.Location.Page != 1 {
		t.Fatalf("ref finding = %+v, want fail reference-xobject-present on page 1", refFinding)
	}

	// 3. `uacheck show` resolves the finding with Page and Object and leaks no secret path.
	sCode, sOut, sLog := show(path, refFinding.ID, "-format", "json")
	if sCode != ExitFindings || sLog != "" {
		t.Fatalf("show json: exit=%d stderr=%q\n%s", sCode, sLog, sOut)
	}
	if strings.Contains(sOut, secretPath) || strings.Contains(sOut, "AABBCCDD") {
		t.Fatalf("show JSON output leaked Ref metadata:\n%s", sOut)
	}
	var shown struct {
		Found   bool         `json:"found"`
		Finding rule.Finding `json:"finding"`
	}
	if err := json.Unmarshal([]byte(sOut), &shown); err != nil {
		t.Fatalf("decode show output: %v\n%s", err, sOut)
	}
	if !shown.Found || shown.Finding.Location.Page != 1 || shown.Finding.Location.Object != "10 0 R" ||
		shown.Finding.Facts["origin"] != "page-xobject" || shown.Finding.Facts["ref_kind"] != "dictionary" {
		t.Fatalf("shown = %+v", shown)
	}
	if tCode, tOut, tLog := show(path, refFinding.ID, "-format", "text"); tCode != ExitFindings || tLog != "" ||
		!strings.Contains(tOut, "10 0 R") || strings.Contains(tOut, secretPath) {
		t.Fatalf("show text: exit=%d stderr=%q\n%s", tCode, tLog, tOut)
	}

	// 4. `uacheck explain no-reference-xobjects` describes clause 7.20 and Matterhorn 30-001.
	var eOut, eErr bytes.Buffer
	eCode := run([]string{"explain", "no-reference-xobjects"}, &eOut, &eErr)
	if eCode != ExitOK || eErr.Len() != 0 {
		t.Fatalf("explain: exit=%d stderr=%q\n%s", eCode, eErr.String(), eOut.String())
	}
	if !strings.Contains(eOut.String(), "7.20") || !strings.Contains(eOut.String(), "30-001") {
		t.Fatalf("explain output missing clause/condition:\n%s", eOut.String())
	}

	// 5. Wrong-type array element in Page /Annots preserves value_kind in `show -format json`.
	badAnnotPDF := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [42] >>",
	})
	badAnnotPath := writePDF(t, dir, "bad-annot.pdf", badAnnotPDF)
	_, bOut, bLog := check("-format", "json", badAnnotPath)
	if bLog != "" {
		t.Fatalf("bad-annot check stderr=%q", bLog)
	}
	bRep := decodeReport(t, bOut)
	var gapFinding *rule.Finding
	for i := range bRep.Findings {
		if bRep.Findings[i].RuleID == "no-reference-xobjects" {
			gapFinding = &bRep.Findings[i]
			break
		}
	}
	if gapFinding == nil {
		t.Fatalf("expected no-reference-xobjects undecided finding for Annots [42]")
	}
	_, bsOut, bsLog := show(badAnnotPath, gapFinding.ID, "-format", "json")
	if bsLog != "" {
		t.Fatalf("bad-annot show stderr=%q", bsLog)
	}
	var badShown struct {
		Found   bool         `json:"found"`
		Finding rule.Finding `json:"finding"`
	}
	if err := json.Unmarshal([]byte(bsOut), &badShown); err != nil {
		t.Fatalf("decode bad-annot show: %v\n%s", err, bsOut)
	}
	if !badShown.Found || badShown.Finding.Facts["value_kind"] != "integer" || !strings.HasPrefix(badShown.Finding.Message, "An Annots ") {
		t.Fatalf("bad-annot shown = %+v, want value_kind=integer and 'An Annots ' prefix", badShown)
	}
}

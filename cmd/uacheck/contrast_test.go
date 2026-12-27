package main

import (
	"bytes"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func TestTextContrastCheckShowExplain(t *testing.T) {
	needsSafeInput(t)
	const secret = "PRIVATE-CONTRAST-SAMPLE"
	// Clean one-page document where only text contrast changes.
	fontWidths := strings.Repeat("500 ", 95)
	buildOnePage := func(colour string) []byte {
		return pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 3 0 R /MarkInfo << /Marked true >> /Metadata 7 0 R /ViewerPreferences << /DisplayDocTitle true >> /Lang (en-GB) >>",
			"<< /Type /Pages /Kids [4 0 R] /Count 1 >>",
			"<< /Type /StructTreeRoot /K [8 0 R] /ParentTree << /Nums [0 [9 0 R]] >> /ParentTreeNextKey 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 200] /Contents 5 0 R /Resources << /Font << /F 6 0 R >> >> /StructParents 0 >>",
			pdftest.Stream("", "/H1 << /MCID 0 >> BDC "+colour+" BT /F 12 Tf 20 150 Td ("+secret+") Tj ET EMC\n"),
			"<< /Type /Font /Subtype /Type1 /BaseFont /Sample /FirstChar 32 /LastChar 126 /Widths [" + fontWidths + "] /FontDescriptor 10 0 R /Encoding /WinAnsiEncoding >>",
			pdftest.Stream("/Type /Metadata /Subtype /XML", pdftest.CatalogXMP),
			"<< /Type /StructElem /S /Document /Lang (en-GB) /P 3 0 R /K [9 0 R] >>",
			"<< /Type /StructElem /S /H1 /P 8 0 R /K << /Type /MCR /Pg 4 0 R /MCID 0 >> >>",
			"<< /Type /FontDescriptor /FontName /Sample /Flags 32 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 /FontFile 11 0 R >>",
			pdftest.Stream("", pdftest.ASCIIType1Program()),
		})
	}

	dir := t.TempDir()

	// High-contrast text passes with no findings, even under -fail-on quality.
	goodPath := writePDF(t, dir, "good.pdf", buildOnePage("0 g"))
	code, out, log := check("-format", "json", "-rules", "-fail-on", "quality", goodPath)
	if log != "" || code != ExitOK {
		t.Fatalf("high-contrast: exit %d, stderr %q\n%s", code, log, out)
	}
	good := decodeReport(t, out)
	if good.Verdict != rule.VerdictNoFailuresFound || len(good.Findings) != 0 {
		t.Fatalf("high-contrast: verdict %s, findings %+v", good.Verdict, good.Findings)
	}
	if r := outcomeOf(t, good, "text-contrast"); r.Outcome != rule.OutcomePass || r.Counts != (rule.Counts{Passed: 1}) {
		t.Errorf("high-contrast text-contrast = %+v, want pass 1", r)
	}

	// Low-contrast text emits OutcomeWarn: default exit stays ExitOK and verdict stays
	// VerdictNoFailuresFound, while -fail-on quality exits ExitFindings.
	lowPath := writePDF(t, dir, "low.pdf", buildOnePage("0.85 g"))
	code, out, log = check("-format", "json", "-rules", lowPath)
	if log != "" || code != ExitOK {
		t.Fatalf("low-contrast default: exit %d, stderr %q\n%s", code, log, out)
	}
	low := decodeReport(t, out)
	// The rule quotes no text. The list of headings does, unless -no-text is given.
	if low.Structure == nil || len(low.Structure.Outline) != 1 || low.Structure.Outline[0].Text != secret || strings.Count(out, secret) != 1 {
		t.Fatalf("low-contrast report has the document text outside of the list of headings:\n%s", out)
	}
	if _, out, _ := check("-format", "json", "-rules", "-no-text", lowPath); strings.Contains(out, secret) {
		t.Fatalf("low-contrast report leaked raw document text with -no-text:\n%s", out)
	}
	if low.Verdict != rule.VerdictNoFailuresFound {
		t.Errorf("low-contrast verdict = %s, want %s", low.Verdict, rule.VerdictNoFailuresFound)
	}
	if r := outcomeOf(t, low, "text-contrast"); r.Outcome != rule.OutcomeWarn || r.Counts != (rule.Counts{Warned: 1}) {
		t.Errorf("low-contrast rule = %+v, want warn 1", r)
	}
	if len(low.Findings) != 1 {
		t.Fatalf("low-contrast findings = %+v, want 1", low.Findings)
	}
	f := low.Findings[0]
	if f.RuleID != "text-contrast" || f.Outcome != rule.OutcomeWarn || f.Code != "low-contrast" ||
		f.Location.On != rule.OnPage || f.Location.Page != 1 {
		t.Errorf("low-contrast finding = %+v", f)
	}

	if qCode, qOut, qLog := check("-fail-on", "quality", lowPath); qCode != ExitFindings || qLog != "" {
		t.Errorf("-fail-on quality: exit %d, stderr %q\n%s", qCode, qLog, qOut)
	}

	// show reveals BBox and structured contrast facts, with zero leaked raw text.
	sCode, shownJSON, sLog := show(lowPath, f.ID, "-format", "json")
	if sCode != ExitOK || sLog != "" || strings.Contains(shownJSON, secret) {
		t.Fatalf("show json: exit %d, stderr %q\n%s", sCode, sLog, shownJSON)
	}
	shown := decodeShown(t, shownJSON)
	if !shown.Found || shown.Finding.Location.BBox == nil {
		t.Fatalf("show json missing bbox: %+v", shown)
	}
	for _, key := range []string{"contrast_ratio", "required_ratio", "large_text", "font_size_pt", "foreground", "background"} {
		if _, ok := shown.Finding.Facts[key]; !ok {
			t.Errorf("show json missing fact %q in %+v", key, shown.Finding.Facts)
		}
	}
	_, shownText, _ := show(lowPath, f.ID)
	if !strings.Contains(shownText, "box ") || strings.Contains(shownText, secret) {
		t.Errorf("show text unexpected:\n%s", shownText)
	}
	_, noTextOut, _ := show(lowPath, f.ID, "-no-text")
	if strings.Contains(noTextOut, secret) {
		t.Errorf("show -no-text leaked text:\n%s", noTextOut)
	}

	// Low-contrast page beside an undecided (rotated) page reports warn + partly_undecided.
	mixedPath := writePDF(t, dir, "mixed.pdf", pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 3 0 R /MarkInfo << /Marked true >> /Metadata 8 0 R /ViewerPreferences << /DisplayDocTitle true >> /Lang (en-GB) >>",
		"<< /Type /Pages /Kids [4 0 R 5 0 R] /Count 2 >>",
		"<< /Type /StructTreeRoot /K [9 0 R] /ParentTree << /Nums [0 [10 0 R] 1 [11 0 R]] >> /ParentTreeNextKey 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 200] /Contents 6 0 R /Resources << /Font << /F 7 0 R >> >> /StructParents 0 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 200] /Rotate 90 /Contents 12 0 R /Resources << /Font << /F 7 0 R >> >> /StructParents 1 >>",
		pdftest.Stream("", "/H1 << /MCID 0 >> BDC 0.85 g BT /F 12 Tf 20 150 Td (Low) Tj ET EMC\n"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		pdftest.Stream("/Type /Metadata /Subtype /XML", pdftest.CatalogXMP),
		"<< /Type /StructElem /S /Document /Lang (en-GB) /P 3 0 R /K [10 0 R 11 0 R] >>",
		"<< /Type /StructElem /S /H1 /P 9 0 R /K << /Type /MCR /Pg 4 0 R /MCID 0 >> >>",
		"<< /Type /StructElem /S /P /P 9 0 R /K << /Type /MCR /Pg 5 0 R /MCID 0 >> >>",
		pdftest.Stream("", "/P << /MCID 0 >> BDC 0 g BT /F 12 Tf 20 150 Td (Rotated) Tj ET EMC\n"),
	}))
	_, mixedOut, mixedLog := check("-format", "json", "-rules", mixedPath)
	if mixedLog != "" {
		t.Fatalf("mixed stderr %q", mixedLog)
	}
	mixed := decodeReport(t, mixedOut)
	if r := outcomeOf(t, mixed, "text-contrast"); r.Outcome != rule.OutcomeWarn || r.Counts.Warned != 1 || r.Open != 1 {
		t.Errorf("mixed text-contrast = %+v, want warn with Warned=1 Open=1", r)
	}
	if mixed.Summary.Quality.Rules.PartlyUndecided < 1 {
		t.Errorf("mixed quality summary = %+v, want PartlyUndecided >= 1", mixed.Summary.Quality.Rules)
	}

	// explain text-contrast matches implemented thresholds and limits.
	var explained, explainLog bytes.Buffer
	if eCode := runExplain([]string{"text-contrast"}, &explained, &explainLog); eCode != ExitOK || explainLog.Len() != 0 {
		t.Fatalf("explain text-contrast: exit %d, stderr %q", eCode, explainLog.String())
	}
	for _, want := range []string{"4.5:1", "3:1", "18 points", "14 points bold", "100 pages"} {
		if !strings.Contains(explained.String(), want) {
			t.Errorf("explain text-contrast missing %q:\n%s", want, explained.String())
		}
	}
}

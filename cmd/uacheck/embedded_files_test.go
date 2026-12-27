package main

import (
	"bytes"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// embedded-file-carries-names isolates its own findings on an otherwise clean
// document, reports truthful document and annotation locations without private
// filenames, explains ISO 14289-1 7.11 and 7.18.7 (Matterhorn 21-001 and
// 28-016), preserves untouched finding IDs across partial repairs, and returns
// the expected CLI exit codes.
func TestEmbeddedFileFindingsShowExplainAndExits(t *testing.T) {
	needsSafeInput(t)
	const ruleID = "embedded-file-carries-names"
	const secretName = "private-client-dossier.txt"

	build := func(catalogExtra, pageExtra string, extra ...string) []byte {
		objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
		if catalogExtra != "" {
			objects[0] = strings.Replace(objects[0], "/MarkInfo << /Marked true >>", "/MarkInfo << /Marked true >> "+catalogExtra, 1)
		}
		if pageExtra != "" {
			objects[2] = strings.Replace(objects[2], "/StructParents 0 >>", "/StructParents 0 "+pageExtra+" >>", 1)
		}
		objects[5] = "<< /Type /StructElem /S /Document /Lang (en-US) /P 5 0 R /K [11 0 R 12 0 R] >>"
		objects = append(objects, extra...)
		return pdftest.SerializeWithInfo(objects, 14)
	}

	dir := t.TempDir()
	stream := pdftest.Stream("/Type /EmbeddedFile", "attachment bytes")

	// Object 17: embedded file stream.
	// Object 18: EmbeddedFiles tree spec (missing UF).
	// Object 19: EmbeddedFiles tree spec (missing F).
	path := writePDF(t, dir, "ef.pdf", build(
		"/Names << /EmbeddedFiles << /Names [(first) 18 0 R (second) 19 0 R] >> >>",
		"",
		stream,
		"<< /Type /Filespec /F ("+secretName+") /EF << /F 17 0 R >> >>",
		"<< /Type /Filespec /UF (second.txt) /EF << /F 17 0 R >> >>",
	))

	code, out, _ := check("-format", "json", path)
	before := decodeReport(t, out)
	var efFindings []rule.Finding
	for _, f := range before.Findings {
		if f.RuleID == ruleID {
			efFindings = append(efFindings, f)
		}
	}
	if code != ExitFindings || before.Verdict != rule.VerdictFail || len(efFindings) != 2 {
		t.Fatalf("exit %d verdict %s efFindings=%+v\n%s", code, before.Verdict, efFindings, out)
	}
	if strings.Contains(out, secretName) || strings.Contains(out, "second.txt") {
		t.Fatalf("JSON report leaked raw embedded filename:\n%s", out)
	}

	firstID, secondID := efFindings[0].ID, efFindings[1].ID
	if firstID == secondID {
		t.Fatalf("distinct embedded files produced identical ID %s", firstID)
	}

	// show reports the exact object and document location without leaking filenames.
	sCode, sOut, _ := show(path, firstID, "-format", "json")
	s := decodeShown(t, sOut)
	if sCode != ExitFindings || !s.Found || s.Finding.RuleID != ruleID || s.Finding.Code != "uf-missing" || s.Finding.Location.On != rule.OnDocument || s.Finding.Location.Object != "18 0 R" {
		t.Fatalf("show %s: exit %d shown %+v\n%s", firstID, sCode, s, sOut)
	}
	if strings.Contains(sOut, secretName) {
		t.Fatalf("show leaked raw embedded filename:\n%s", sOut)
	}

	// explain covers ISO 14289-1 7.11, 7.18.7, and Matterhorn 21-001 and 28-016.
	var explained, log bytes.Buffer
	if eCode := runExplain([]string{ruleID}, &explained, &log); eCode != ExitOK {
		t.Fatalf("explain %s: exit %d %s", ruleID, eCode, log.String())
	}
	for _, want := range []string{"7.11", "7.18.7", "21-001", "28-016", "UF"} {
		if !strings.Contains(explained.String(), want) {
			t.Errorf("explain %s missing %q:\n%s", ruleID, want, explained.String())
		}
	}

	// Partial repair: fix the first spec -> second finding keeps its exact ID.
	writePDF(t, dir, "ef.pdf", build(
		"/Names << /EmbeddedFiles << /Names [(first) 18 0 R (second) 19 0 R] >> >>",
		"",
		stream,
		"<< /Type /Filespec /F ("+secretName+") /UF ("+secretName+") /EF << /F 17 0 R >> >>",
		"<< /Type /Filespec /UF (second.txt) /EF << /F 17 0 R >> >>",
	))
	code, out, _ = check("-format", "json", path)
	partial := decodeReport(t, out)
	var remaining []rule.Finding
	for _, f := range partial.Findings {
		if f.RuleID == ruleID {
			remaining = append(remaining, f)
		}
	}
	if code != ExitFindings || partial.Verdict != rule.VerdictFail || len(remaining) != 1 || remaining[0].ID != secondID || remaining[0].Code != "f-missing" {
		t.Fatalf("partial repair: exit %d verdict %s remaining=%+v (want ID %s)\n%s", code, partial.Verdict, remaining, secondID, out)
	}

	// Full repair: both specs have F and UF -> ExitOK.
	writePDF(t, dir, "ef.pdf", build(
		"/Names << /EmbeddedFiles << /Names [(first) 18 0 R (second) 19 0 R] >> >>",
		"",
		stream,
		"<< /Type /Filespec /F ("+secretName+") /UF ("+secretName+") /EF << /F 17 0 R >> >>",
		"<< /Type /Filespec /F (second.txt) /UF (second.txt) /EF << /F 17 0 R >> >>",
	))
	code, out, _ = check("-format", "json", path)
	clean := decodeReport(t, out)
	if code != ExitOK || clean.Verdict != rule.VerdictNoFailuresFound {
		t.Fatalf("clean repair: exit %d verdict %s\n%s", code, clean.Verdict, out)
	}

	// Undecided case: EmbeddedFiles entry without an embedded stream -> ExitIncomplete.
	writePDF(t, dir, "ef.pdf", build(
		"/Names << /EmbeddedFiles << /Names [(broken) 17 0 R] >> >>",
		"",
		"<< /Type /Filespec /F (a.txt) /UF (a.txt) /EF << >> >>",
	))
	code, out, _ = check("-format", "json", path)
	inc := decodeReport(t, out)
	var incFindings []rule.Finding
	for _, f := range inc.Findings {
		if f.RuleID == ruleID {
			incFindings = append(incFindings, f)
		}
	}
	if code != ExitIncomplete || inc.Verdict != rule.VerdictIncomplete || len(incFindings) != 1 || incFindings[0].Code != "ef-no-stream" {
		t.Fatalf("undecided: exit %d verdict %s findings=%+v\n%s", code, inc.Verdict, incFindings, out)
	}

	// Nested invalid Filespec inside an EmbeddedFiles entry's EF stream /AF -> ExitFindings.
	writePDF(t, dir, "ef.pdf", build(
		"/Names << /EmbeddedFiles << /Names [(outer) 17 0 R] >> >>",
		"",
		"<< /Type /Filespec /F (outer.txt) /UF (outer.txt) /EF << /F 18 0 R >> >>",
		pdftest.Stream("/Type /EmbeddedFile /Filter /FlateDecode /AF [19 0 R]", "not-zlib"),
		"<< /Type /Filespec /F (inner.txt) /EF << /F 20 0 R >> >>",
		stream,
	))
	code, out, _ = check("-format", "json", path)
	nested := decodeReport(t, out)
	var nestedFindings []rule.Finding
	for _, f := range nested.Findings {
		if f.RuleID == ruleID {
			nestedFindings = append(nestedFindings, f)
		}
	}
	if code != ExitFindings || nested.Verdict != rule.VerdictFail || len(nestedFindings) != 1 || nestedFindings[0].Code != "uf-missing" {
		t.Fatalf("nested AF inside EF stream: exit %d verdict %s findings=%+v\n%s", code, nested.Verdict, nestedFindings, out)
	}
	nsCode, nsOut, _ := show(path, nestedFindings[0].ID, "-format", "json")
	ns := decodeShown(t, nsOut)
	if nsCode != ExitFindings || !ns.Found || ns.Finding.Location.On != rule.OnDocument || ns.Finding.Location.Object != "19 0 R" {
		t.Fatalf("show nested AF %s: exit %d shown %+v\n%s", nestedFindings[0].ID, nsCode, ns, nsOut)
	}

	// Untyped FileAttachment /FS with empty /EF << >> -> ExitIncomplete (ef-no-stream).
	writePDF(t, dir, "ef.pdf", build(
		"",
		"/Annots [17 0 R]",
		"<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 10 10] /FS 18 0 R /Contents (note) /F 4 >>",
		"<< /F (a.txt) /EF << >> >>",
	))
	code, out, _ = check("-format", "json", path)
	annotInc := decodeReport(t, out)
	var annotFindings []rule.Finding
	for _, f := range annotInc.Findings {
		if f.RuleID == ruleID {
			annotFindings = append(annotFindings, f)
		}
	}
	if len(annotFindings) != 1 || annotFindings[0].Outcome != rule.OutcomeUndecided || annotFindings[0].Code != "ef-no-stream" || annotFindings[0].Location.On != rule.OnAnnotation || annotFindings[0].Location.Page != 1 {
		t.Fatalf("untyped FileAttachment empty EF: exit %d findings=%+v\n%s", code, annotFindings, out)
	}
}

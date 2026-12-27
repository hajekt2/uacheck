package main

import (
	"bytes"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// Each flag has its own finding, which the other one's repair leaves as it is.
func TestMarkInfoFindingsAndRepairs(t *testing.T) {
	needsSafeInput(t)
	const marked, suspects = "document-marked-tagged", "no-suspect-content-flagged"
	file := func(entry string) []byte {
		objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
		objects[0] = strings.Replace(objects[0], "/MarkInfo << /Marked true >>", entry, 1)
		objects[5] = "<< /Type /StructElem /S /Document /Lang (en-US) /P 5 0 R /K [11 0 R 12 0 R] >>"
		return pdftest.SerializeWithInfo(objects, 14)
	}
	dir := t.TempDir()
	path := writePDF(t, dir, "a.pdf", file("/MarkInfo << /Marked false /Suspects true >>"))
	code, out, _ := check("-format", "json", path)
	before := decodeReport(t, out)
	ids := map[string]string{}
	for _, f := range before.Findings {
		if f.RuleID != marked && f.RuleID != suspects {
			continue // the fixture has other advice
		}
		if f.Location.On != rule.OnDocument {
			t.Fatalf("finding = %+v", f)
		}
		ids[f.RuleID] = f.ID
	}
	if code != ExitFindings || ids[marked] == "" || ids[suspects] == "" {
		t.Fatalf("exit %d\n%s", code, out)
	}
	for _, id := range []string{marked, suspects} {
		code, out, _ := show(path, ids[id], "-format", "json")
		if s := decodeShown(t, out); code != ExitFindings || !s.Found || s.Finding.RuleID != id {
			t.Errorf("show %s: exit %d\n%s", id, code, out)
		}
		var explained, log bytes.Buffer
		if code := runExplain([]string{id}, &explained, &log); code != ExitOK || !strings.Contains(explained.String(), "7.1") {
			t.Errorf("explain %s: exit %d %s\n%s", id, code, log.String(), explained.String())
		}
	}

	for _, tt := range []struct {
		entry   string
		code    int
		verdict rule.Verdict
		left    []string
	}{
		{"/MarkInfo << /Marked true /Suspects true >>", ExitFindings, rule.VerdictFail, []string{suspects}},
		{"/MarkInfo << /Marked false /Suspects false >>", ExitFindings, rule.VerdictFail, []string{marked}},
		{"/MarkInfo << /Marked true >>", ExitOK, rule.VerdictNoFailuresFound, nil},
		{"/MarkInfo << /Marked true /Suspects /false >>", ExitIncomplete, rule.VerdictIncomplete, []string{suspects}},
		{"/MarkInfo << /Marked false /Suspects /false >>", ExitFindings, rule.VerdictFail, []string{marked, suspects}},
	} {
		writePDF(t, dir, "a.pdf", file(tt.entry))
		code, out, _ := check("-format", "json", path)
		after := decodeReport(t, out)
		var left []string
		for _, f := range after.Findings {
			if f.RuleID != marked && f.RuleID != suspects {
				continue
			}
			left = append(left, f.RuleID)
			// The finding that the repair did not touch keeps its ID.
			if f.Outcome == rule.OutcomeFail && f.ID != ids[f.RuleID] {
				t.Errorf("%s: %s changed its ID from %s to %s", tt.entry, f.RuleID, ids[f.RuleID], f.ID)
			}
		}
		if code != tt.code || after.Verdict != tt.verdict || strings.Join(left, " ") != strings.Join(tt.left, " ") {
			t.Errorf("%s: exit %d, verdict %s, findings %q\n%s", tt.entry, code, after.Verdict, left, out)
		}
	}
}

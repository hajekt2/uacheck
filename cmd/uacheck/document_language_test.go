package main

import (
	"bytes"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func TestDocumentLanguageCheckShowExplain(t *testing.T) {
	needsSafeInput(t)
	const wellFormed, known = "document-language-well-formed", "document-language-names-known-language"
	// One heading whose language comes from its parent, so that only the catalog
	// entry differs between the files and no other rule has anything to say.
	file := func(entry string) []byte {
		return pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 3 0 R /MarkInfo << /Marked true >> /Metadata 7 0 R /ViewerPreferences << /DisplayDocTitle true >> " + entry + " >>",
			"<< /Type /Pages /Kids [4 0 R] /Count 1 >>",
			"<< /Type /StructTreeRoot /K [8 0 R] /ParentTree << /Nums [0 [9 0 R]] >> /ParentTreeNextKey 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 5 0 R /Resources << /Font << /F 6 0 R >> >> /StructParents 0 >>",
			pdftest.Stream("", "/H1 << /MCID 0 >> BDC BT /F 12 Tf 3 Tr 20 170 Td (Overview) Tj ET EMC\n"),
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
			pdftest.Stream("/Type /Metadata /Subtype /XML", strings.Replace(pdftest.CatalogXMP, `xml:lang="x-default"`, `xml:lang="en-US"`, 1)),
			"<< /Type /StructElem /S /Document /Lang (en) /P 3 0 R /K [9 0 R] >>",
			"<< /Type /StructElem /S /H1 /P 8 0 R /K << /Type /MCR /Pg 4 0 R /MCID 0 >> >>",
		})
	}
	dir := t.TempDir()
	path := writePDF(t, dir, "a.pdf", file("/Lang (en-GB)"))
	code, out, _ := check("-format", "json", "-fail-on", "quality", path)
	if clean := decodeReport(t, out); code != ExitOK || clean.Verdict != rule.VerdictNoFailuresFound || len(clean.Findings) != 0 {
		t.Fatalf("clean file: exit %d\n%s", code, out)
	}

	ids := map[string]string{}
	for _, tt := range []struct {
		entry         string
		code, quality int
		verdict       rule.Verdict
		findings      string
	}{
		{"", ExitOK, ExitOK, rule.VerdictNoFailuresFound, ""},
		{"/Lang null", ExitOK, ExitOK, rule.VerdictNoFailuresFound, ""},
		{"/Lang ()", ExitOK, ExitOK, rule.VerdictNoFailuresFound, ""},
		{"/Lang (zz)", ExitOK, ExitFindings, rule.VerdictNoFailuresFound, known + " warn"},
		{"/Lang (x-custom)", ExitOK, ExitFindings, rule.VerdictNoFailuresFound, known + " warn"},
		{"/Lang (qqq)", ExitOK, ExitFindings, rule.VerdictNoFailuresFound, known + " warn"},
		{"/Lang (Secret_name)", ExitFindings, ExitFindings, rule.VerdictFail, wellFormed + " fail, " + known + " warn"},
		{"/Lang /en", ExitIncomplete, ExitIncomplete, rule.VerdictIncomplete, known + " undecided, " + wellFormed + " undecided"},
	} {
		writePDF(t, dir, "a.pdf", file(tt.entry))
		code, out, _ := check("-format", "json", path)
		got := decodeReport(t, out)
		var findings []string
		for _, f := range got.Findings {
			// Text rules read the catalog entry too; they are not under test here.
			if f.RuleID != wellFormed && f.RuleID != known {
				continue
			}
			findings = append(findings, f.RuleID+" "+string(f.Outcome))
			key := f.RuleID + " " + f.Code
			if old, seen := ids[key]; seen && old != f.ID {
				t.Errorf("%s: %s changed its ID from %s to %s", tt.entry, key, old, f.ID)
			}
			ids[key] = f.ID
			// Only the view of one finding names the object.
			_, shown, _ := show(path, f.ID, "-format", "json")
			s := decodeShown(t, shown)
			if !s.Found || s.Finding.RuleID != f.RuleID || s.Finding.Location.On != rule.OnDocument || s.Finding.Location.Object != "1 0 R" || s.Finding.Location.Page != 0 {
				t.Errorf("%s: show %s:\n%s", tt.entry, f.ID, shown)
			}
			_, text, _ := show(path, f.ID)
			if !strings.Contains(text, "object 1 0 R") || strings.Contains(text, "Secret") || strings.Contains(shown, "Secret") {
				t.Errorf("%s: show %s:\n%s", tt.entry, f.ID, text)
			}
		}
		if code != tt.code || got.Verdict != tt.verdict || strings.Join(findings, ", ") != tt.findings || strings.Contains(out, "Secret") {
			t.Errorf("%s: exit %d, verdict %s, findings %q\n%s", tt.entry, code, got.Verdict, findings, out)
		}
		if code, out, _ := check("-fail-on", "quality", path); code != tt.quality {
			t.Errorf("%s: -fail-on quality: exit %d, want %d\n%s", tt.entry, code, tt.quality, out)
		}
	}

	for id, want := range map[string]string{wellFormed: "7.2", known: "ISO 639"} {
		var explained, log bytes.Buffer
		if code := runExplain([]string{id}, &explained, &log); code != ExitOK || !strings.Contains(explained.String(), want) {
			t.Errorf("explain %s: exit %d %s\n%s", id, code, log.String(), explained.String())
		}
	}
}

package main

import (
	"bytes"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// Each way to miss the preference has its own finding on the document, and the
// repair that it names removes it without touching the other preferences.
func TestDisplayTitleFindingsAndRepairs(t *testing.T) {
	needsSafeInput(t)
	const id = "display-document-title-preference"
	file := func(entry string) []byte {
		objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
		objects[0] = strings.Replace(objects[0], "/ViewerPreferences 16 0 R", entry, 1)
		objects[5] = "<< /Type /StructElem /S /Document /Lang (en-US) /P 5 0 R /K [11 0 R 12 0 R] >>"
		return pdftest.SerializeWithInfo(objects, 14)
	}
	const repaired = "/ViewerPreferences << /HideToolbar true /DisplayDocTitle true >>"
	dir := t.TempDir()
	path := writePDF(t, dir, "a.pdf", file(repaired))
	if code, out, _ := check("-format", "json", path); code != ExitOK || decodeReport(t, out).Verdict != rule.VerdictNoFailuresFound {
		t.Fatalf("the repaired file is not clean: exit %d\n%s", code, out)
	}

	ids := map[string]string{} // by finding ID, the entry it was seen on
	for _, tt := range []struct {
		entry, code        string
		exit, allowed      int
		verdict            rule.Verdict
		outcome            rule.Outcome
		sameFindingAsEntry string // another file with the same answer
	}{
		{"", "viewer-preferences-missing", ExitFindings, ExitFindings, rule.VerdictFail, rule.OutcomeFail, "/ViewerPreferences null"},
		{"/ViewerPreferences << /HideToolbar true >>", "display-doc-title-missing", ExitFindings, ExitFindings, rule.VerdictFail, rule.OutcomeFail, "/ViewerPreferences << >>"},
		{"/ViewerPreferences << /HideToolbar true /DisplayDocTitle false >>", "display-doc-title-false", ExitFindings, ExitFindings, rule.VerdictFail, rule.OutcomeFail, "/ViewerPreferences << /DisplayDocTitle false >>"},
		{"/ViewerPreferences << /HideToolbar true /DisplayDocTitle (true) >>", "wrong-type", ExitIncomplete, ExitOK, rule.VerdictIncomplete, rule.OutcomeUndecided, "/ViewerPreferences << /DisplayDocTitle /true >>"},
	} {
		writePDF(t, dir, "a.pdf", file(tt.entry))
		code, out, _ := check("-format", "json", path)
		report := decodeReport(t, out)
		if code != tt.exit || report.Verdict != tt.verdict {
			t.Fatalf("%s: exit %d, verdict %s\n%s", tt.entry, code, report.Verdict, out)
		}
		var found string
		for _, f := range report.Findings {
			if f.RuleID != id {
				continue // the fixture has other advice
			}
			if found != "" || f.Location.On != rule.OnDocument || f.Code != tt.code || f.Outcome != tt.outcome {
				t.Fatalf("%s: finding = %+v", tt.entry, f)
			}
			found = f.ID
		}
		if found == "" || ids[found] != "" {
			t.Fatalf("%s: finding ID %q, seen on %q", tt.entry, found, ids[found])
		}
		ids[found] = tt.entry
		if code, out, _ := check("-format", "json", "-allow-incomplete", path); code != tt.allowed {
			t.Errorf("%s: allow incomplete: exit %d, want %d\n%s", tt.entry, code, tt.allowed, out)
		}
		code, out, _ = show(path, found, "-format", "json")
		if s := decodeShown(t, out); code != tt.exit || !s.Found || s.Finding.RuleID != id {
			t.Errorf("%s: show: exit %d\n%s", tt.entry, code, out)
		}

		writePDF(t, dir, "a.pdf", file(tt.sameFindingAsEntry))
		if code, out, _ := show(path, found, "-format", "json"); !decodeShown(t, out).Found {
			t.Errorf("%s: exit %d, the finding of %q is not there\n%s", tt.sameFindingAsEntry, code, tt.entry, out)
		}

		writePDF(t, dir, "a.pdf", file(repaired))
		code, out, _ = show(path, found, "-format", "json")
		if s := decodeShown(t, out); code != ExitOK || s.Found {
			t.Errorf("%s: after the repair: exit %d\n%s", tt.entry, code, out)
		}
	}

	var explained, log bytes.Buffer
	if code := runExplain([]string{id}, &explained, &log); code != ExitOK {
		t.Fatalf("explain: exit %d %s", code, log.String())
	}
	for _, want := range []string{"7.1", "07-001", "07-002", "DisplayDocTitle"} {
		if !strings.Contains(explained.String(), want) {
			t.Errorf("explain does not say %q\n%s", want, explained.String())
		}
	}
}

// null and a reference to an undefined object leave the preference out, yet the
// key is written. The advice has to say to change that value: a second key would
// leave the file with no answer at all.
func TestDisplayTitleAdviceForAWrittenKey(t *testing.T) {
	needsSafeInput(t)
	const (
		id           = "display-document-title-preference"
		noDictionary = "The document catalog has no ViewerPreferences dictionary. A reader may then show the file name instead of the document title. If the ViewerPreferences key is there with null or a reference to an undefined object, replace that value with a dictionary that has DisplayDocTitle set to true. Add the key only if it is absent. Export settings often call this 'show document title'."
		noEntry      = "The ViewerPreferences dictionary has no DisplayDocTitle entry. A reader may then show the file name instead of the document title. If the DisplayDocTitle key is there with null or a reference to an undefined object, set its value to true in place. Add the key only if it is absent. Keep the other viewer preferences."
	)
	file := func(entry string) []byte {
		objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
		objects[0] = strings.Replace(objects[0], "/ViewerPreferences 16 0 R", entry, 1)
		objects[5] = "<< /Type /StructElem /S /Document /Lang (en-US) /P 5 0 R /K [11 0 R 12 0 R] >>"
		return pdftest.SerializeWithInfo(objects, 14)
	}
	dir := t.TempDir()
	path := writePDF(t, dir, "a.pdf", file(""))
	// finding is the rule's answer for a file with this catalog entry.
	finding := func(t *testing.T, entry string) (int, []rule.Finding) {
		t.Helper()
		writePDF(t, dir, "a.pdf", file(entry))
		code, out, _ := check("-format", "json", path)
		var found []rule.Finding
		for _, f := range decodeReport(t, out).Findings {
			if f.RuleID == id {
				found = append(found, f)
			}
		}
		return code, found
	}

	const dictionary, entry = "/ViewerPreferences ", "/ViewerPreferences << /HideToolbar true /DisplayDocTitle "
	const whole = dictionary + "<< /DisplayDocTitle true >>"
	for _, tt := range []struct {
		name, before, code, advice, after string
		added                             string // the same key a second time, for a written one
	}{
		{"dictionary absent", "", "viewer-preferences-missing", noDictionary, whole, ""},
		{"dictionary null", dictionary + "null", "viewer-preferences-missing", noDictionary, whole, dictionary + "null " + whole},
		{"dictionary undefined", dictionary + "90 0 R", "viewer-preferences-missing", noDictionary, whole, dictionary + "90 0 R " + whole},
		{"entry absent", "/ViewerPreferences << /HideToolbar true >>", "display-doc-title-missing", noEntry, entry + "true >>", ""},
		{"entry null", entry + "null >>", "display-doc-title-missing", noEntry, entry + "true >>", entry + "null /DisplayDocTitle true >>"},
		{"entry undefined", entry + "90 0 R >>", "display-doc-title-missing", noEntry, entry + "true >>", entry + "90 0 R /DisplayDocTitle true >>"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			code, found := finding(t, tt.before)
			if code != ExitFindings || len(found) != 1 || found[0].Code != tt.code || found[0].Message != tt.advice {
				t.Fatalf("exit %d, findings = %+v", code, found)
			}
			code, out, _ := show(path, found[0].ID, "-format", "json")
			if s := decodeShown(t, out); code != ExitFindings || !s.Found || s.Finding.Message != tt.advice {
				t.Errorf("show: exit %d\n%s", code, out)
			}
			if tt.added != "" {
				code, again := finding(t, tt.added)
				if code != ExitIncomplete || len(again) != 1 || again[0].Code != "duplicate-key" {
					t.Errorf("a second key: exit %d, findings = %+v", code, again)
				}
			}
			if code, left := finding(t, tt.after); code != ExitOK || len(left) != 0 {
				t.Errorf("repaired: exit %d, findings = %+v", code, left)
			}
			code, out, _ = show(path, found[0].ID, "-format", "json")
			if s := decodeShown(t, out); code != ExitOK || s.Found {
				t.Errorf("show after the repair: exit %d\n%s", code, out)
			}
		})
	}
}

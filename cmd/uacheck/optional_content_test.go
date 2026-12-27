package main

import (
	"bytes"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// Both optional content rules isolate their own findings on an otherwise clean
// document, report document-level locations with indirect object references,
// explain their ISO 14289-1 7.10 requirements, and preserve untouched finding
// IDs across partial repairs.
func TestOptionalContentFindingsAndRepairs(t *testing.T) {
	needsSafeInput(t)
	const nameRule = "optional-content-configuration-name"
	const asRule = "optional-content-declares-no-usage-state"

	file := func(ocProperties string, extra ...string) []byte {
		objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
		if ocProperties != "" {
			objects[0] = strings.Replace(objects[0], "/MarkInfo << /Marked true >>", "/MarkInfo << /Marked true >> "+ocProperties, 1)
		}
		objects[5] = "<< /Type /StructElem /S /Document /Lang (en-US) /P 5 0 R /K [11 0 R 12 0 R] >>"
		objects = append(objects, extra...)
		return pdftest.SerializeWithInfo(objects, 14)
	}

	dir := t.TempDir()
	// Object 17 is D (missing Name, has AS); object 18 is Configs[0] (named, no AS).
	path := writePDF(t, dir, "oc.pdf", file(
		"/OCProperties << /OCGs [] /D 17 0 R /Configs [18 0 R] >>",
		"<< /AS [] >>",
		"<< /Name (Print) >>",
	))

	code, out, _ := check("-format", "json", path)
	before := decodeReport(t, out)
	ids := map[string]string{}
	for _, f := range before.Findings {
		if f.RuleID != nameRule && f.RuleID != asRule {
			continue
		}
		if f.Location.On != rule.OnDocument {
			t.Fatalf("finding location = %+v, want OnDocument", f.Location)
		}
		ids[f.RuleID] = f.ID
	}
	if code != ExitFindings || before.Verdict != rule.VerdictFail || ids[nameRule] == "" || ids[asRule] == "" {
		t.Fatalf("exit %d verdict %s ids %v\n%s", code, before.Verdict, ids, out)
	}
	if ids[nameRule] == ids[asRule] {
		t.Fatalf("distinct rules produced identical ID %s", ids[nameRule])
	}

	for _, tc := range []struct {
		ruleID   string
		wantCode string
		wantText []string
	}{
		{nameRule, "name-missing", []string{"7.10", "20-001", "20-002", "Configs"}},
		{asRule, "usage-state-present", []string{"7.10", "20-003", "AS"}},
	} {
		code, out, _ := show(path, ids[tc.ruleID], "-format", "json")
		s := decodeShown(t, out)
		if code != ExitFindings || !s.Found || s.Finding.RuleID != tc.ruleID || s.Finding.Code != tc.wantCode || s.Finding.Location.On != rule.OnDocument || s.Finding.Location.Object != "17 0 R" || s.Finding.Facts["slot"] != "D" {
			t.Errorf("show %s: exit %d shown %+v\n%s", tc.ruleID, code, s, out)
		}
		var explained, log bytes.Buffer
		if code := runExplain([]string{tc.ruleID}, &explained, &log); code != ExitOK {
			t.Errorf("explain %s: exit %d %s", tc.ruleID, code, log.String())
		}
		for _, want := range tc.wantText {
			if !strings.Contains(explained.String(), want) {
				t.Errorf("explain %s missing %q:\n%s", tc.ruleID, want, explained.String())
			}
		}
	}

	for _, tt := range []struct {
		name    string
		oc      string
		extra   []string
		code    int
		verdict rule.Verdict
		left    []string
	}{
		{
			name:    "add Name to D leaves AS failure with same ID",
			oc:      "/OCProperties << /OCGs [] /D 17 0 R /Configs [18 0 R] >>",
			extra:   []string{"<< /Name (Default) /AS [] >>", "<< /Name (Print) >>"},
			code:    ExitFindings,
			verdict: rule.VerdictFail,
			left:    []string{asRule},
		},
		{
			name:    "remove AS from D leaves Name failure with same ID",
			oc:      "/OCProperties << /OCGs [] /D 17 0 R /Configs [18 0 R] >>",
			extra:   []string{"<< >>", "<< /Name (Print) >>"},
			code:    ExitFindings,
			verdict: rule.VerdictFail,
			left:    []string{nameRule},
		},
		{
			name:    "remove Configs makes Name not applicable while AS still fails on D",
			oc:      "/OCProperties << /OCGs [] /D 17 0 R >>",
			extra:   []string{"<< /AS [] >>"},
			code:    ExitFindings,
			verdict: rule.VerdictFail,
			left:    []string{asRule},
		},
		{
			name:    "default only without Name or AS passes cleanly",
			oc:      "/OCProperties << /OCGs [] /D 17 0 R >>",
			extra:   []string{"<< >>"},
			code:    ExitOK,
			verdict: rule.VerdictNoFailuresFound,
		},
		{
			name:    "named D and named Configs without AS passes cleanly",
			oc:      "/OCProperties << /OCGs [] /D 17 0 R /Configs [18 0 R] >>",
			extra:   []string{"<< /Name (Default) >>", "<< /Name (Print) >>"},
			code:    ExitOK,
			verdict: rule.VerdictNoFailuresFound,
		},
		{
			name:    "null D with named Configs leaves both rules incomplete",
			oc:      "/OCProperties << /OCGs [] /D null /Configs [17 0 R] >>",
			extra:   []string{"<< /Name (Print) >>"},
			code:    ExitIncomplete,
			verdict: rule.VerdictIncomplete,
			left:    []string{nameRule, asRule},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			writePDF(t, dir, "oc.pdf", file(tt.oc, tt.extra...))
			code, out, _ := check("-format", "json", path)
			after := decodeReport(t, out)
			var left []string
			for _, f := range after.Findings {
				if f.RuleID != nameRule && f.RuleID != asRule {
					continue
				}
				left = append(left, f.RuleID)
				if f.Outcome == rule.OutcomeFail && f.ID != ids[f.RuleID] {
					t.Errorf("%s changed ID from %s to %s", f.RuleID, ids[f.RuleID], f.ID)
				}
			}
			if code != tt.code || after.Verdict != tt.verdict || strings.Join(left, " ") != strings.Join(tt.left, " ") {
				t.Errorf("exit %d verdict %s findings %q, want exit %d verdict %s findings %q\n%s",
					code, after.Verdict, left, tt.code, tt.verdict, tt.left, out)
			}
		})
	}
}

func TestOptionalContentPDFDocEncodingNames(t *testing.T) {
	needsSafeInput(t)
	const nameRule = "optional-content-configuration-name"
	const asRule = "optional-content-declares-no-usage-state"

	file := func(ocProperties string) []byte {
		objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
		objects[0] = strings.Replace(objects[0], "/MarkInfo << /Marked true >>", "/MarkInfo << /Marked true >> "+ocProperties, 1)
		objects[5] = "<< /Type /StructElem /S /Document /Lang (en-US) /P 5 0 R /K [11 0 R 12 0 R] >>"
		return pdftest.SerializeWithInfo(objects, 14)
	}

	dir := t.TempDir()
	path := writePDF(t, dir, "oc-text.pdf", file(""))

	for _, tc := range []struct {
		name         string
		oc           string
		wantCode     int
		verdict      rule.Verdict
		wantCodeName string
	}{
		{
			name:     "alternate efbbbf passes as three PDFDocEncoding characters",
			oc:       "/OCProperties << /OCGs [] /D << /Name (D) >> /Configs [<< /Name <EFBBBF> >>] >>",
			wantCode: ExitOK,
			verdict:  rule.VerdictNoFailuresFound,
		},
		{
			name:     "default efbbbf passes as three PDFDocEncoding characters",
			oc:       "/OCProperties << /OCGs [] /D << /Name <EFBBBF> >> /Configs [<< /Name (Alt) >>] >>",
			wantCode: ExitOK,
			verdict:  rule.VerdictNoFailuresFound,
		},
		{
			name:     "alternate efbbbfe9 passes as four PDFDocEncoding characters",
			oc:       "/OCProperties << /OCGs [] /D << /Name (D) >> /Configs [<< /Name <EFBBBFE9> >>] >>",
			wantCode: ExitOK,
			verdict:  rule.VerdictNoFailuresFound,
		},
		{
			name:     "default efbbbfe9 passes as four PDFDocEncoding characters",
			oc:       "/OCProperties << /OCGs [] /D << /Name <EFBBBFE9> >> /Configs [<< /Name (Alt) >>] >>",
			wantCode: ExitOK,
			verdict:  rule.VerdictNoFailuresFound,
		},
		{
			name:         "alternate efbbbf00 is undecided due to undefined PDFDocEncoding byte",
			oc:           "/OCProperties << /OCGs [] /D << /Name (D) >> /Configs [<< /Name <EFBBBF00> >>] >>",
			wantCode:     ExitIncomplete,
			verdict:      rule.VerdictIncomplete,
			wantCodeName: "name-undecodable",
		},
		{
			name:         "default efbbbf00 is undecided due to undefined PDFDocEncoding byte",
			oc:           "/OCProperties << /OCGs [] /D << /Name <EFBBBF00> >> /Configs [<< /Name (Alt) >>] >>",
			wantCode:     ExitIncomplete,
			verdict:      rule.VerdictIncomplete,
			wantCodeName: "name-undecodable",
		},
		{
			name:     "alternate utf16be equivalent of efbbbf passes",
			oc:       "/OCProperties << /OCGs [] /D << /Name (D) >> /Configs [<< /Name <FEFF00EF00BB00BF> >>] >>",
			wantCode: ExitOK,
			verdict:  rule.VerdictNoFailuresFound,
		},
		{
			name:     "default utf16be equivalent of efbbbf passes",
			oc:       "/OCProperties << /OCGs [] /D << /Name <FEFF00EF00BB00BF> >> /Configs [<< /Name (Alt) >>] >>",
			wantCode: ExitOK,
			verdict:  rule.VerdictNoFailuresFound,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writePDF(t, dir, "oc-text.pdf", file(tc.oc))
			code, out, _ := check("-format", "json", path)
			rep := decodeReport(t, out)
			if code != tc.wantCode || rep.Verdict != tc.verdict {
				t.Fatalf("exit %d verdict %s, want exit %d verdict %s\n%s", code, rep.Verdict, tc.wantCode, tc.verdict, out)
			}
			var gotID string
			for _, f := range rep.Findings {
				if f.RuleID != nameRule {
					continue
				}
				if tc.wantCodeName == "" {
					t.Fatalf("unexpected %s finding: %+v", nameRule, f)
				}
				if f.Outcome != rule.OutcomeUndecided || f.Code != tc.wantCodeName {
					t.Fatalf("finding = %+v, want undecided:%s", f, tc.wantCodeName)
				}
				gotID = f.ID
			}
			if tc.wantCodeName != "" {
				if gotID == "" {
					t.Fatalf("missing %s finding", tc.wantCodeName)
				}
				sCode, sOut, _ := show(path, gotID, "-format", "json")
				s := decodeShown(t, sOut)
				if sCode != ExitIncomplete || !s.Found || s.Finding.Code != tc.wantCodeName {
					t.Fatalf("show %s: exit %d shown %+v\n%s", gotID, sCode, s, sOut)
				}
				if strings.Contains(sOut, "EFBBBF") || strings.Contains(sOut, "\u00ef\u00bb\u00bf") {
					t.Fatalf("show output leaked raw name bytes:\n%s", sOut)
				}
			}
		})
	}

	t.Run("CLI finding IDs match between efbbbf and utf16be and do not conflate efbbbf51 with Q", func(t *testing.T) {
		runAS := func(oc string) []rule.Finding {
			writePDF(t, dir, "oc-text.pdf", file(oc))
			code, out, _ := check("-format", "json", path)
			rep := decodeReport(t, out)
			if code != ExitFindings || rep.Verdict != rule.VerdictFail {
				t.Fatalf("exit %d verdict %s\n%s", code, rep.Verdict, out)
			}
			var outFindings []rule.Finding
			for _, f := range rep.Findings {
				if f.RuleID == nameRule {
					t.Fatalf("unexpected name failure on %s: %+v", oc, f)
				}
				if f.RuleID == asRule {
					outFindings = append(outFindings, f)
				}
			}
			return outFindings
		}

		singlePDFDoc := runAS("/OCProperties << /OCGs [] /D << /Name (D) >> /Configs [<< /Name <EFBBBF> /AS [] >>] >>")
		singleUTF16 := runAS("/OCProperties << /OCGs [] /D << /Name (D) >> /Configs [<< /Name <FEFF00EF00BB00BF> /AS [] >>] >>")
		if len(singlePDFDoc) != 1 || len(singleUTF16) != 1 {
			t.Fatalf("got %d and %d AS findings, want 1 each", len(singlePDFDoc), len(singleUTF16))
		}
		if singlePDFDoc[0].ID != singleUTF16[0].ID || singlePDFDoc[0].IDMayMove || singleUTF16[0].IDMayMove {
			t.Fatalf("equivalent names should share stable ID: pdfdoc=%+v utf16=%+v", singlePDFDoc[0], singleUTF16[0])
		}

		bothEquiv := runAS("/OCProperties << /OCGs [] /D << /Name (D) >> /Configs [<< /Name <EFBBBF> /AS [] >> << /Name <FEFF00EF00BB00BF> /AS [] >>] >>")
		if len(bothEquiv) != 2 || !bothEquiv[0].IDMayMove || !bothEquiv[1].IDMayMove || bothEquiv[0].ID == bothEquiv[1].ID {
			t.Fatalf("duplicate equivalent names should both mark IDMayMove=true with distinct IDs: %+v", bothEquiv)
		}

		notConflated := runAS("/OCProperties << /OCGs [] /D << /Name (D) >> /Configs [<< /Name <EFBBBF51> /AS [] >> << /Name (Q) /AS [] >>] >>")
		if len(notConflated) != 2 || notConflated[0].IDMayMove || notConflated[1].IDMayMove || notConflated[0].ID == notConflated[1].ID {
			t.Fatalf("<EFBBBF51> and (Q) must have distinct fixed IDs: %+v", notConflated)
		}
	})
}

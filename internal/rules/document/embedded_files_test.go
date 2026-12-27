package document

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func efRuleRun(t *testing.T, doc *facts.Document) rule.Result {
	t.Helper()
	res, err := EmbeddedFileCarriesNames(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := res.Complete(t.Context()); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if err := res.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	return res
}

func efFindingCodes(r rule.Result) []string {
	codes := make([]string, len(r.Findings))
	for i, f := range r.Findings {
		codes[i] = string(f.Outcome) + ":" + f.Code
	}
	return codes
}

func efPDF(catalogExtra, pageExtra string, extra ...string) []byte {
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R " + catalogExtra + " >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << >> " + pageExtra + " >>",
	}
	objs = append(objs, extra...)
	return pdftest.Serialize(objs)
}

func efDamagedPDF(catalogExtra, pageExtra string, extra ...string) []byte {
	return append([]byte("% damaged\n"), efPDF(catalogExtra, pageExtra, extra...)...)
}

func efStreamObj(body string) string {
	return pdftest.Stream("/Type /EmbeddedFile", body)
}

func TestEmbeddedFileCarriesNamesMatrix(t *testing.T) {
	stream := efStreamObj("hello")
	tests := []struct {
		name         string
		data         []byte
		wantOutcome  rule.Outcome
		wantCounts   rule.Counts
		wantCodes    []string
		wantLocation rule.Place
		wantPage     int
	}{
		{
			name:        "no embedded files is not applicable",
			data:        efPDF("", ""),
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:        "empty EmbeddedFiles tree is not applicable",
			data:        efPDF("/Names << /EmbeddedFiles << /Names [] >> >>", ""),
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:        "EmbeddedFiles tree with both F and UF passes",
			data:        efPDF("/Names << /EmbeddedFiles << /Names [(a) 4 0 R] >> >>", "", "<< /Type /Filespec /F (a.txt) /UF (a.txt) /EF << /F 5 0 R >> >>", stream),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 1},
		},
		{
			name:        "EmbeddedFiles tree with F and UF passes without Desc",
			data:        efPDF("/Names << /EmbeddedFiles << /Names [(a) 4 0 R] >> >>", "", "<< /Type /Filespec /F (a.txt) /UF <FEFF0061002E007400780074> /EF << /UF 5 0 R >> >>", stream),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 1},
		},
		{
			name:         "EmbeddedFiles tree missing F fails",
			data:         efPDF("/Names << /EmbeddedFiles << /Names [(a) 4 0 R] >> >>", "", "<< /Type /Filespec /UF (a.txt) /EF << /F 5 0 R >> >>", stream),
			wantOutcome:  rule.OutcomeFail,
			wantCounts:   rule.Counts{Failed: 1},
			wantCodes:    []string{"fail:f-missing"},
			wantLocation: rule.OnDocument,
		},
		{
			name:         "EmbeddedFiles tree missing UF fails",
			data:         efPDF("/Names << /EmbeddedFiles << /Names [(a) 4 0 R] >> >>", "", "<< /Type /Filespec /F (a.txt) /EF << /F 5 0 R >> >>", stream),
			wantOutcome:  rule.OutcomeFail,
			wantCounts:   rule.Counts{Failed: 1},
			wantCodes:    []string{"fail:uf-missing"},
			wantLocation: rule.OnDocument,
		},
		{
			name:         "EmbeddedFiles tree missing both fails once",
			data:         efPDF("/Names << /EmbeddedFiles << /Names [(a) 4 0 R] >> >>", "", "<< /Type /Filespec /EF << /F 5 0 R >> >>", stream),
			wantOutcome:  rule.OutcomeFail,
			wantCounts:   rule.Counts{Failed: 1},
			wantCodes:    []string{"fail:file-names-missing"},
			wantLocation: rule.OnDocument,
		},
		{
			name:         "EmbeddedFiles tree null F and null UF fails once",
			data:         efPDF("/Names << /EmbeddedFiles << /Names [(a) 4 0 R] >> >>", "", "<< /Type /Filespec /F null /UF null /EF << /F 5 0 R >> >>", stream),
			wantOutcome:  rule.OutcomeFail,
			wantCounts:   rule.Counts{Failed: 1},
			wantCodes:    []string{"fail:file-names-null"},
			wantLocation: rule.OnDocument,
		},
		{
			name:         "EmbeddedFiles tree empty F and UF fails once",
			data:         efPDF("/Names << /EmbeddedFiles << /Names [(a) 4 0 R] >> >>", "", "<< /Type /Filespec /F () /UF () /EF << /F 5 0 R >> >>", stream),
			wantOutcome:  rule.OutcomeFail,
			wantCounts:   rule.Counts{Failed: 1},
			wantCodes:    []string{"fail:file-names-empty"},
			wantLocation: rule.OnDocument,
		},
		{
			name:         "EmbeddedFiles tree UTF-16 BOM-only UF fails",
			data:         efPDF("/Names << /EmbeddedFiles << /Names [(a) 4 0 R] >> >>", "", "<< /Type /Filespec /F (a.txt) /UF <FEFF> /EF << /F 5 0 R >> >>", stream),
			wantOutcome:  rule.OutcomeFail,
			wantCounts:   rule.Counts{Failed: 1},
			wantCodes:    []string{"fail:uf-empty"},
			wantLocation: rule.OnDocument,
		},
		{
			name:        "whitespace-only F and UF pass",
			data:        efPDF("/Names << /EmbeddedFiles << /Names [(a) 4 0 R] >> >>", "", "<< /Type /Filespec /F ( ) /UF ( ) /EF << /F 5 0 R >> >>", stream),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 1},
		},
		{
			name:         "wrong-type F fails per ISO 32000-1 Table 44",
			data:         efPDF("/AF [4 0 R]", "", "<< /Type /Filespec /F [] /UF (a.txt) /EF << /F 5 0 R >> >>", stream),
			wantOutcome:  rule.OutcomeFail,
			wantCounts:   rule.Counts{Failed: 1},
			wantCodes:    []string{"fail:f-wrong-type"},
			wantLocation: rule.OnDocument,
		},
		{
			name:         "wrong-type UF fails per ISO 32000-1 Table 44",
			data:         efPDF("/AF [4 0 R]", "", "<< /Type /Filespec /F (a.txt) /UF true /EF << /F 5 0 R >> >>", stream),
			wantOutcome:  rule.OutcomeFail,
			wantCounts:   rule.Counts{Failed: 1},
			wantCodes:    []string{"fail:uf-wrong-type"},
			wantLocation: rule.OnDocument,
		},
		{
			name:        "FileAttachment annotation indirect FS with both names passes",
			data:        efPDF("", "/Annots [4 0 R]", "<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 10 10] /FS 5 0 R >>", "<< /Type /Filespec /F (a.txt) /UF (a.txt) /EF << /F 6 0 R >> >>", stream),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 1},
		},
		{
			name:         "FileAttachment annotation direct FS missing UF fails on page 1",
			data:         efPDF("", "/Annots [4 0 R]", "<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 10 10] /FS << /Type /Filespec /F (a.txt) /EF << /F 5 0 R >> >> >>", stream),
			wantOutcome:  rule.OutcomeFail,
			wantCounts:   rule.Counts{Failed: 1},
			wantCodes:    []string{"fail:uf-missing"},
			wantLocation: rule.OnAnnotation,
			wantPage:     1,
		},
		{
			name:         "FileAttachment annotation missing FS is undecided on page 1",
			data:         efPDF("", "/Annots [4 0 R]", "<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 10 10] >>"),
			wantOutcome:  rule.OutcomeUndecided,
			wantCodes:    []string{"undecided:file-attachment-fs-missing"},
			wantLocation: rule.OnAnnotation,
			wantPage:     1,
		},
		{
			name:         "FileAttachment annotation null FS is undecided on page 1",
			data:         efPDF("", "/Annots [4 0 R]", "<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 10 10] /FS null >>"),
			wantOutcome:  rule.OutcomeUndecided,
			wantCodes:    []string{"undecided:file-attachment-fs-null"},
			wantLocation: rule.OnAnnotation,
			wantPage:     1,
		},
		{
			name:         "typed Filespec with malformed EF entry is undecided",
			data:         efPDF("/AF [4 0 R]", "", "<< /Type /Filespec /F (a.txt) /UF (a.txt) /EF << /F 5 >> >>"),
			wantOutcome:  rule.OutcomeUndecided,
			wantCodes:    []string{"undecided:ef-entry-wrong-type"},
			wantLocation: rule.OnDocument,
		},
		{
			name:         "typed Filespec with wrong-type EF is undecided",
			data:         efPDF("/AF [4 0 R]", "", "<< /Type /Filespec /F (a.txt) /UF (a.txt) /EF 42 >>"),
			wantOutcome:  rule.OutcomeUndecided,
			wantCodes:    []string{"undecided:ef-wrong-type"},
			wantLocation: rule.OnDocument,
		},
		{
			name:        "repeated shared indirect spec counted once",
			data:        efPDF("/Names << /EmbeddedFiles << /Names [(a) 5 0 R (b) 5 0 R] >> >> /AF [5 0 R]", "/Annots [4 0 R]", "<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 10 10] /FS 5 0 R >>", "<< /Type /Filespec /F (a.txt) /UF (a.txt) /EF << /F 6 0 R >> >>", stream),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 1},
		},
		{
			name:         "known failure preserved beside unreadable sibling in same tree",
			data:         efPDF("/Names << /EmbeddedFiles << /Names [(bad) 4 0 R (broken) 5 0 R] >> >>", "", "<< /Type /Filespec /F (a.txt) /EF << /F 6 0 R >> >>", "5 0 R", stream),
			wantOutcome:  rule.OutcomeFail,
			wantCounts:   rule.Counts{Failed: 1},
			wantCodes:    []string{"fail:uf-missing", "undecided:tree-entry-unreadable"},
			wantLocation: rule.OnDocument,
		},
		{
			name:         "known failure preserved beside unreadable UF on same spec",
			data:         efPDF("/Names << /EmbeddedFiles << /Names [(one) 4 0 R] >> >>", "", "<< /Type /Filespec /UF 5 0 R /EF << /F 6 0 R >> >>", "5 0 R", stream),
			wantOutcome:  rule.OutcomeFail,
			wantCounts:   rule.Counts{Failed: 1},
			wantCodes:    []string{"fail:f-missing", "undecided:uf-unreadable"},
			wantLocation: rule.OnDocument,
		},
		{
			name:         "known failure in FileAttachment preserved beside unreadable Names",
			data:         efPDF("/Names 4 0 R", "/Annots [5 0 R]", "4 0 R", "<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 10 10] /FS 6 0 R >>", "<< /Type /Filespec /F (a.txt) /EF << /F 7 0 R >> >>", stream),
			wantOutcome:  rule.OutcomeFail,
			wantCounts:   rule.Counts{Failed: 1},
			wantCodes:    []string{"fail:uf-missing", "undecided:names-unreadable"},
			wantLocation: rule.OnAnnotation,
			wantPage:     1,
		},
		{
			name:         "damaged PDF missing F reference is undecided",
			data:         efDamagedPDF("/AF [4 0 R]", "", "<< /Type /Filespec /F 90 0 R /UF (a.txt) /EF << /F 5 0 R >> >>", stream),
			wantOutcome:  rule.OutcomeUndecided,
			wantCodes:    []string{"undecided:f-unresolved"},
			wantLocation: rule.OnDocument,
		},
		{
			name:         "duplicate UF key is undecided",
			data:         efPDF("/AF [4 0 R]", "", "<< /Type /Filespec /F (a.txt) /UF (a.txt) /UF (b.txt) /EF << /F 5 0 R >> >>", stream),
			wantOutcome:  rule.OutcomeUndecided,
			wantCodes:    []string{"undecided:uf-duplicate-key"},
			wantLocation: rule.OnDocument,
		},
		{
			name:         "undecodable UF text string is undecided",
			data:         efPDF("/AF [4 0 R]", "", "<< /Type /Filespec /F (a.txt) /UF <FEFF00> /EF << /F 5 0 R >> >>", stream),
			wantOutcome:  rule.OutcomeUndecided,
			wantCodes:    []string{"undecided:uf-undecodable"},
			wantLocation: rule.OnDocument,
		},
		{
			name: "property list resource named EF pointing to Form XObject is not applicable",
			data: pdftest.Serialize([]string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Properties << /EF << /F 4 0 R >> >> >> >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 1 1]", ""),
			}),
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name: "property list resource named XY pointing to Form XObject is not applicable",
			data: pdftest.Serialize([]string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Properties << /XY << /F 4 0 R >> >> >> >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 1 1]", ""),
			}),
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name: "indirect property list resource named EF with untyped stream is not applicable",
			data: pdftest.Serialize([]string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Properties 5 0 R >> >>",
				pdftest.Stream("", "raw"),
				"<< /EF << /F 4 0 R >> >>",
			}),
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name: "actual filespec nested inside Resources Properties still fails",
			data: pdftest.Serialize([]string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Properties << /EF << /AF [4 0 R] >> >> >> >>",
				"<< /Type /Filespec /F (nested.txt) /EF << /F 5 0 R >> >>",
				stream,
			}),
			wantOutcome:  rule.OutcomeFail,
			wantCounts:   rule.Counts{Failed: 1},
			wantCodes:    []string{"fail:uf-missing"},
			wantLocation: rule.OnDocument,
		},
		{
			name: "actual filespec nested inside Form XObject resource still fails",
			data: pdftest.Serialize([]string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /XObject << /Fm0 4 0 R >> >> >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 1 1] /AF [5 0 R]", ""),
				"<< /Type /Filespec /F (nested.txt) /EF << /F 6 0 R >> >>",
				stream,
			}),
			wantOutcome:  rule.OutcomeFail,
			wantCounts:   rule.Counts{Failed: 1},
			wantCodes:    []string{"fail:uf-missing"},
			wantLocation: rule.OnDocument,
		},
		{
			name:         "ambiguous untyped dictionary with untyped stream is undecided",
			data:         efPDF("/Custom << /EF << /F 4 0 R >> >>", "", pdftest.Stream("", "raw")),
			wantOutcome:  rule.OutcomeUndecided,
			wantCodes:    []string{"undecided:untyped-ef-ambiguous"},
			wantLocation: rule.OnDocument,
		},
		{
			name:         "typed Filespec with non-EmbeddedFile stream type is undecided",
			data:         efPDF("/AF [4 0 R]", "", "<< /Type /Filespec /F (a.txt) /UF (a.txt) /EF << /F 5 0 R >> >>", pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 1 1]", "")),
			wantOutcome:  rule.OutcomeUndecided,
			wantCodes:    []string{"undecided:ef-stream-wrong-type"},
			wantLocation: rule.OnDocument,
		},
		{
			name:         "known failure preserved beside ambiguous untyped dictionary",
			data:         efPDF("/Names << /EmbeddedFiles << /Names [(a) 4 0 R] >> >> /Custom << /EF << /F 6 0 R >> >>", "", "<< /Type /Filespec /F (a.txt) /EF << /F 5 0 R >> >>", stream, pdftest.Stream("", "raw")),
			wantOutcome:  rule.OutcomeFail,
			wantCounts:   rule.Counts{Failed: 1},
			wantCodes:    []string{"fail:uf-missing", "undecided:untyped-ef-ambiguous"},
			wantLocation: rule.OnDocument,
		},
		{
			name: "shared resource map with Other before Resources is not applicable",
			data: pdftest.Serialize([]string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Other << /Child 4 0 R >> /Resources << /Properties 4 0 R >> >>",
				"<< /EF << /F 5 0 R >> >>",
				pdftest.Stream("", "x"),
			}),
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name: "shorter catalog Custom alias to page resource map is not applicable",
			data: pdftest.Serialize([]string{
				"<< /Type /Catalog /Custom 4 0 R /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Properties 4 0 R >> >>",
				"<< /EF << /F 5 0 R >> >>",
				pdftest.Stream("", "x"),
			}),
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:         "catalog Custom before AF still fails file-names-missing",
			data:         efPDF("/Custom [4 0 R] /AF [4 0 R]", "", "<< /EF << /F 5 0 R >> >>", pdftest.Stream("", "x")),
			wantOutcome:  rule.OutcomeFail,
			wantCounts:   rule.Counts{Failed: 1},
			wantCodes:    []string{"fail:file-names-missing"},
			wantLocation: rule.OnDocument,
		},
		{
			name: "contradictory AF and resource-map role is undecided ef-context-conflict",
			data: pdftest.Serialize([]string{
				"<< /Type /Catalog /AF [4 0 R] /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Properties 4 0 R >> >>",
				"<< /EF << /F 5 0 R >> >>",
				pdftest.Stream("", "x"),
			}),
			wantOutcome:  rule.OutcomeUndecided,
			wantCodes:    []string{"undecided:ef-context-conflict"},
			wantLocation: rule.OnDocument,
		},
		{
			name: "resource map referencing explicit EmbeddedFile stream is undecided ef-context-conflict",
			data: pdftest.Serialize([]string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Properties << /EF << /F 4 0 R >> >> >> >>",
				stream,
			}),
			wantOutcome:  rule.OutcomeUndecided,
			wantCodes:    []string{"undecided:ef-context-conflict"},
			wantLocation: rule.OnDocument,
		},
		{
			name: "known failure preserved beside contradictory role conflict",
			data: pdftest.Serialize([]string{
				"<< /Type /Catalog /Names << /EmbeddedFiles << /Names [(a) 6 0 R] >> >> /AF [4 0 R] /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Properties 4 0 R >> >>",
				"<< /EF << /F 5 0 R >> >>",
				pdftest.Stream("", "x"),
				"<< /Type /Filespec /F (a.txt) /EF << /F 7 0 R >> >>",
				stream,
			}),
			wantOutcome:  rule.OutcomeFail,
			wantCounts:   rule.Counts{Failed: 1},
			wantCodes:    []string{"fail:uf-missing", "undecided:ef-context-conflict"},
			wantLocation: rule.OnDocument,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := facts.Open(t.Context(), tc.data)
			if err != nil {
				t.Fatal(err)
			}
			res := efRuleRun(t, doc)
			if res.Outcome != tc.wantOutcome {
				t.Fatalf("outcome = %s, want %s (findings: %+v)", res.Outcome, tc.wantOutcome, res.Findings)
			}
			if res.Counts != tc.wantCounts {
				t.Fatalf("counts = %+v, want %+v", res.Counts, tc.wantCounts)
			}
			if tc.wantCodes != nil {
				if got := efFindingCodes(res); !slices.Equal(got, tc.wantCodes) {
					t.Fatalf("codes = %v, want %v", got, tc.wantCodes)
				}
			}
			if tc.wantLocation != "" && len(res.Findings) > 0 {
				loc := res.Findings[0].Location
				if loc.On != tc.wantLocation || loc.Page != tc.wantPage {
					t.Fatalf("first finding location = %+v, want on=%s page=%d", loc, tc.wantLocation, tc.wantPage)
				}
			}
		})
	}
}

func TestEmbeddedFileCarriesNamesStableIDsAndNoFilenameLeak(t *testing.T) {
	stream := efStreamObj("payload")
	const secret = "confidential-payroll-2026.xlsx"
	docBefore, err := facts.Open(t.Context(), efPDF(
		"/Names << /EmbeddedFiles << /Names [(first) 4 0 R (second) 5 0 R] >> >>",
		"",
		"<< /Type /Filespec /F ("+secret+") /EF << /F 6 0 R >> >>",
		"<< /Type /Filespec /F (other.pdf) /EF << /F 6 0 R >> >>",
		stream,
	))
	if err != nil {
		t.Fatal(err)
	}
	resBefore := efRuleRun(t, docBefore)
	if len(resBefore.Findings) != 2 {
		t.Fatalf("expected 2 findings, got %d", len(resBefore.Findings))
	}
	for _, f := range resBefore.Findings {
		if strings.Contains(f.Message, secret) || strings.Contains(f.Message, "other.pdf") {
			t.Fatalf("filename leaked into message: %q", f.Message)
		}
		rawFacts, _ := json.Marshal(f.Facts)
		if strings.Contains(string(rawFacts), secret) || strings.Contains(string(rawFacts), "other.pdf") {
			t.Fatalf("filename leaked into facts: %s", rawFacts)
		}
	}
	secondID := resBefore.Findings[1].ID

	// Repair the first embedded file and renumber objects: the second finding's ID must stay identical.
	docAfter, err := facts.Open(t.Context(), efPDF(
		"/Names << /EmbeddedFiles << /Names [(first) 5 0 R (second) 6 0 R] >> >>",
		"",
		"<< /Filler true >>",
		"<< /Type /Filespec /F ("+secret+") /UF ("+secret+") /EF << /F 7 0 R >> >>",
		"<< /Type /Filespec /F (other.pdf) /EF << /F 7 0 R >> >>",
		stream,
	))
	if err != nil {
		t.Fatal(err)
	}
	resAfter := efRuleRun(t, docAfter)
	if len(resAfter.Findings) != 1 || resAfter.Findings[0].ID != secondID {
		t.Fatalf("second finding ID changed from %s to %+v", secondID, resAfter.Findings)
	}
}

func TestEmbeddedFileCarriesNamesCancellation(t *testing.T) {
	doc, err := facts.Open(t.Context(), efPDF("", ""))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := EmbeddedFileCarriesNames(ctx, doc); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled run err = %v, want context.Canceled", err)
	}
}

func TestEmbeddedFilePDFs(t *testing.T) {
	for _, c := range fileAndLayerCases(t, "files-", 10) {
		t.Run(c.ID, func(t *testing.T) {
			doc, err := facts.Open(t.Context(), pdftest.Serialize(c.Objects))
			if err != nil {
				t.Fatal(err)
			}
			c.Expected.check(t, efRuleRun(t, doc))
		})
	}
}

func TestEmbeddedFileCarriesNamesReviewFindings(t *testing.T) {
	stream := efStreamObj("hello")
	untypedStream := pdftest.Stream("", "x")
	corruptFlateNestedAF := pdftest.Stream("/Type /EmbeddedFile /Filter /FlateDecode /AF [6 0 R]", "not-valid-zlib-bytes")
	formXObject := pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10]", "q Q")

	pageWithResources := func(catalogExtra, resBody string, extra ...string) []byte {
		objs := []string{
			"<< /Type /Catalog /Pages 2 0 R " + catalogExtra + " >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << " + resBody + " >> >>",
		}
		objs = append(objs, extra...)
		return pdftest.Serialize(objs)
	}

	t.Run("follows EF dictionaries and stream dicts from EmbeddedFiles and FileAttachment without decoding payload", func(t *testing.T) {
		tests := []struct {
			name        string
			data        []byte
			wantOutcome rule.Outcome
			wantCounts  rule.Counts
			wantCodes   []string
		}{
			{
				name: "EmbeddedFiles entry EF stream nested AF invalid inner Filespec fails",
				data: efPDF(
					"/Names << /EmbeddedFiles << /Names [(outer) 4 0 R] >> >>",
					"",
					"<< /Type /Filespec /F (outer.txt) /UF (outer.txt) /EF << /F 5 0 R >> >>",
					corruptFlateNestedAF,
					"<< /Type /Filespec /F (inner.txt) /EF << /F 7 0 R >> >>",
					stream,
				),
				wantOutcome: rule.OutcomeFail,
				wantCounts:  rule.Counts{Passed: 1, Failed: 1},
				wantCodes:   []string{"fail:uf-missing"},
			},
			{
				name: "FileAttachment FS EF stream nested AF invalid inner Filespec fails",
				data: efPDF(
					"",
					"/Annots [8 0 R]",
					"<< /Type /Filespec /F (outer.txt) /UF (outer.txt) /EF << /F 5 0 R >> >>",
					corruptFlateNestedAF,
					"<< /Type /Filespec /F (inner.txt) /EF << /F 7 0 R >> >>",
					stream,
					"<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 10 10] /FS 4 0 R >>",
				),
				wantOutcome: rule.OutcomeFail,
				wantCounts:  rule.Counts{Passed: 1, Failed: 1},
				wantCodes:   []string{"fail:uf-missing"},
			},
			{
				name: "direct EmbeddedFiles entry EF stream nested AF invalid inner Filespec fails",
				data: efPDF(
					"/Names << /EmbeddedFiles << /Names [(outer) << /Type /Filespec /F (outer.txt) /UF (outer.txt) /EF << /F 5 0 R >> >>] >> >>",
					"",
					"<< /Placeholder true >>",
					corruptFlateNestedAF,
					"<< /Type /Filespec /F (inner.txt) /EF << /F 7 0 R >> >>",
					stream,
				),
				wantOutcome: rule.OutcomeFail,
				wantCounts:  rule.Counts{Passed: 1, Failed: 1},
				wantCodes:   []string{"fail:uf-missing"},
			},
			{
				name: "cycle from EF stream AF back to outer tree Filespec counts once",
				data: efPDF(
					"/Names << /EmbeddedFiles << /Names [(outer) 4 0 R] >> >>",
					"",
					"<< /Type /Filespec /F (outer.txt) /UF (outer.txt) /EF << /F 5 0 R >> >>",
					pdftest.Stream("/Type /EmbeddedFile /AF [4 0 R]", "payload"),
				),
				wantOutcome: rule.OutcomePass,
				wantCounts:  rule.Counts{Passed: 1},
			},
			{
				name: "tree entry valid F with duplicate UF in EF (valid then cyclic) is undecided",
				data: efPDF(
					"/Names << /EmbeddedFiles << /Names [(a) 4 0 R] >> >>",
					"",
					"<< /Type /Filespec /F (a.txt) /UF (a.txt) /EF << /F 5 0 R /UF 5 0 R /UF 6 0 R >> >>",
					stream,
					"6 0 R",
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCounts:  rule.Counts{Passed: 1},
			},
			{
				name: "tree entry valid F with duplicate UF in EF (cyclic then valid) is undecided",
				data: efPDF(
					"/Names << /EmbeddedFiles << /Names [(a) 4 0 R] >> >>",
					"",
					"<< /Type /Filespec /F (a.txt) /UF (a.txt) /EF << /F 5 0 R /UF 6 0 R /UF 5 0 R >> >>",
					stream,
					"6 0 R",
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCounts:  rule.Counts{Passed: 1},
			},
			{
				name: "tree entry valid F with duplicate UF in EF and missing outer UF retains proven failure",
				data: efPDF(
					"/Names << /EmbeddedFiles << /Names [(a) 4 0 R] >> >>",
					"",
					"<< /Type /Filespec /F (a.txt) /EF << /F 5 0 R /UF 5 0 R /UF 6 0 R >> >>",
					stream,
					stream,
				),
				wantOutcome: rule.OutcomeFail,
				wantCounts:  rule.Counts{Failed: 1},
				wantCodes:   []string{"fail:uf-missing", "undecided:ef-entry-duplicate-key"},
			},
			{
				name: "tree entry with duplicate AF key is undecided",
				data: efPDF(
					"/Names << /EmbeddedFiles << /Names [(a) 4 0 R] >> >>",
					"",
					"<< /Type /Filespec /F (a.txt) /UF (a.txt) /EF << /F 5 0 R >> /AF [] /AF [] >>",
					stream,
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCounts:  rule.Counts{Passed: 1},
				wantCodes:   []string{"undecided:document-graph-duplicate-key"},
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				doc, err := facts.Open(t.Context(), tc.data)
				if err != nil {
					t.Fatal(err)
				}
				res := efRuleRun(t, doc)
				if res.Outcome != tc.wantOutcome || res.Counts != tc.wantCounts {
					t.Fatalf("got outcome=%s counts=%+v codes=%v, want outcome=%s counts=%+v",
						res.Outcome, res.Counts, efFindingCodes(res), tc.wantOutcome, tc.wantCounts)
				}
				if tc.wantCodes != nil {
					if got := efFindingCodes(res); !slices.Equal(got, tc.wantCodes) {
						t.Fatalf("codes = %v, want %v", got, tc.wantCodes)
					}
				}
			})
		}
	})

	t.Run("graph gaps are suppressed only for the same defect actually reported", func(t *testing.T) {
		tests := []struct {
			name        string
			data        []byte
			wantOutcome rule.Outcome
			wantCounts  rule.Counts
			wantCodes   []string
		}{
			{
				name: "Resources Properties EF cyclic ref beside passing tree spec is undecided",
				data: pageWithResources(
					"/Names << /EmbeddedFiles << /Names [(ok) 6 0 R] >> >>",
					"/Properties << /EF << /F 5 0 R >> >>",
					"<< /Placeholder true >>",
					"5 0 R",
					"<< /Type /Filespec /F (ok.txt) /UF (ok.txt) /EF << /F 7 0 R >> >>",
					stream,
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCounts:  rule.Counts{Passed: 1},
				wantCodes:   []string{"undecided:document-graph-unreadable"},
			},
			{
				name: "Resources Properties XY cyclic ref control matches EF",
				data: pageWithResources(
					"/Names << /EmbeddedFiles << /Names [(ok) 6 0 R] >> >>",
					"/Properties << /XY << /F 5 0 R >> >>",
					"<< /Placeholder true >>",
					"5 0 R",
					"<< /Type /Filespec /F (ok.txt) /UF (ok.txt) /EF << /F 7 0 R >> >>",
					stream,
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCounts:  rule.Counts{Passed: 1},
				wantCodes:   []string{"undecided:document-graph-unreadable"},
			},
			{
				name: "Resources Properties EF cyclic ref shared with Catalog Extra is undecided",
				data: pageWithResources(
					"/Extra 5 0 R /Names << /EmbeddedFiles << /Names [(ok) 6 0 R] >> >>",
					"/Properties << /EF << /F 5 0 R >> >>",
					"<< /Placeholder true >>",
					"5 0 R",
					"<< /Type /Filespec /F (ok.txt) /UF (ok.txt) /EF << /F 7 0 R >> >>",
					stream,
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCounts:  rule.Counts{Passed: 1},
				wantCodes:   []string{"undecided:document-graph-unreadable"},
			},
			{
				name: "Resources Properties EF cyclic ref alone is undecided (not N/A)",
				data: pageWithResources(
					"",
					"/Properties << /EF << /F 5 0 R >> >>",
					"<< /Placeholder true >>",
					"5 0 R",
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCodes:   []string{"undecided:document-graph-unreadable"},
			},
			{
				name: "Resources Properties EF stream with cyclic Type is undecided",
				data: pageWithResources(
					"/Names << /EmbeddedFiles << /Names [(ok) 6 0 R] >> >>",
					"/Properties << /EF << /F 4 0 R >> >>",
					pdftest.Stream("/Type 5 0 R", "x"),
					"5 0 R",
					"<< /Type /Filespec /F (ok.txt) /UF (ok.txt) /EF << /F 7 0 R >> >>",
					stream,
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCounts:  rule.Counts{Passed: 1},
				wantCodes:   []string{"undecided:document-graph-unreadable"},
			},
			{
				name: "valid EF stream beside cyclic EF UF ref and Catalog Extra is undecided",
				data: efPDF(
					"/Extra 5 0 R /AF [6 0 R]",
					"",
					stream,
					"5 0 R",
					"<< /Type /Filespec /F (ok.txt) /UF (ok.txt) /EF << /F 4 0 R /UF 5 0 R >> >>",
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCounts:  rule.Counts{Passed: 1},
				wantCodes:   []string{"undecided:document-graph-unreadable"},
			},
			{
				name: "valid EF stream beside cyclic EF UF ref retains missing-name failure",
				data: efPDF(
					"/Extra 5 0 R /AF [6 0 R]",
					"",
					stream,
					"5 0 R",
					"<< /Type /Filespec /F (ok.txt) /EF << /F 4 0 R /UF 5 0 R >> >>",
				),
				wantOutcome: rule.OutcomeFail,
				wantCounts:  rule.Counts{Failed: 1},
				wantCodes:   []string{"fail:uf-missing", "undecided:document-graph-unreadable"},
			},
			{
				name: "damaged PDF valid EF stream beside missing EF UF ref is undecided",
				data: efDamagedPDF(
					"/Extra 90 0 R /AF [6 0 R]",
					"",
					stream,
					"<< /Placeholder true >>",
					"<< /Type /Filespec /F (ok.txt) /UF (ok.txt) /EF << /F 4 0 R /UF 90 0 R >> >>",
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCounts:  rule.Counts{Passed: 1},
				wantCodes:   []string{"undecided:document-graph-unresolved"},
			},
			{
				name: "AF Filespec with only cyclic EF entry suppresses duplicate graph gap",
				data: efPDF(
					"/AF [6 0 R]",
					"",
					"<< /Placeholder true >>",
					"5 0 R",
					"<< /Type /Filespec /F (ok.txt) /UF (ok.txt) /EF << /F 5 0 R >> >>",
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCodes:   []string{"undecided:ef-entry-unreadable"},
			},
			{
				name: "wrong-type Names pointing to stream with duplicate AF does not suppress graph gap",
				data: efPDF(
					"/Names 4 0 R /Other 4 0 R",
					"",
					pdftest.Stream("/AF [] /AF []", "x"),
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCodes:   []string{"undecided:names-wrong-type", "undecided:document-graph-duplicate-key"},
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				doc, err := facts.Open(t.Context(), tc.data)
				if err != nil {
					t.Fatal(err)
				}
				res := efRuleRun(t, doc)
				if res.Outcome != tc.wantOutcome || res.Counts != tc.wantCounts {
					t.Fatalf("got outcome=%s counts=%+v codes=%v, want outcome=%s counts=%+v",
						res.Outcome, res.Counts, efFindingCodes(res), tc.wantOutcome, tc.wantCounts)
				}
				if got := efFindingCodes(res); !slices.Equal(got, tc.wantCodes) {
					t.Fatalf("codes = %v, want %v", got, tc.wantCodes)
				}
			})
		}
	})

	t.Run("uncertain Type in generic context does not decide applicability", func(t *testing.T) {
		tests := []struct {
			name        string
			data        []byte
			wantOutcome rule.Outcome
			wantCounts  rule.Counts
			wantCodes   []string
		}{
			{
				name: "duplicate non-Filespec Type with F and EF stream is undecided (not fail)",
				data: efPDF(
					"/Custom 4 0 R",
					"",
					"<< /Type /Font /Type /ExtGState /F (x) /EF << /F 5 0 R >> >>",
					untypedStream,
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCodes:   []string{"undecided:filespec-type-duplicate-key"},
			},
			{
				name: "duplicate Type with both F and UF and EF stream is undecided (not pass)",
				data: efPDF(
					"/Custom 4 0 R",
					"",
					"<< /Type /Font /Type /ExtGState /F (a.txt) /UF (a.txt) /EF << /F 5 0 R >> >>",
					untypedStream,
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCodes:   []string{"undecided:filespec-type-duplicate-key"},
			},
			{
				name: "wrong-type Type with F and EF stream is undecided",
				data: efPDF(
					"/Custom 4 0 R",
					"",
					"<< /Type 42 /F (x) /EF << /F 5 0 R >> >>",
					untypedStream,
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCodes:   []string{"undecided:filespec-type-wrong-type"},
			},
			{
				name: "cyclic Type ref with F and EF stream is undecided without duplicate graph gap",
				data: efPDF(
					"/Custom 4 0 R",
					"",
					"<< /Type 6 0 R /F (x) /EF << /F 5 0 R >> >>",
					untypedStream,
					"6 0 R",
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCodes:   []string{"undecided:filespec-type-unreadable"},
			},
			{
				name: "duplicate Type in AF with EF stream is undecided",
				data: efPDF(
					"/AF [4 0 R]",
					"",
					"<< /Type /Font /Type /ExtGState /F (x) /EF << /F 5 0 R >> >>",
					untypedStream,
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCodes:   []string{"undecided:filespec-type-duplicate-key"},
			},
			{
				name: "duplicate Type without EF is not applicable",
				data: efPDF(
					"/Custom 4 0 R",
					"",
					"<< /Type /Font /Type /ExtGState /F (x) >>",
				),
				wantOutcome: rule.OutcomeNotApplicable,
				wantCodes:   []string{},
			},
			{
				name: "duplicate Type in Resources Properties with non-EmbeddedFile stream is undecided",
				data: pageWithResources(
					"",
					"/Properties << /Type /X /Type /Y /EF << /F 4 0 R >> >>",
					formXObject,
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCodes:   []string{"undecided:filespec-type-duplicate-key"},
			},
			{
				name: "explicit non-Filespec Type with EF stream is not applicable",
				data: efPDF(
					"/Custom 4 0 R",
					"",
					"<< /Type /Font /F (x) /EF << /F 5 0 R >> >>",
					untypedStream,
				),
				wantOutcome: rule.OutcomeNotApplicable,
				wantCodes:   []string{},
			},
			{
				name: "untyped generic dict (no Type) with F and EF stream still fails",
				data: efPDF(
					"/Custom 4 0 R",
					"",
					"<< /F (x) /EF << /F 5 0 R >> >>",
					untypedStream,
				),
				wantOutcome: rule.OutcomeFail,
				wantCounts:  rule.Counts{Failed: 1},
				wantCodes:   []string{"fail:uf-missing"},
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				doc, err := facts.Open(t.Context(), tc.data)
				if err != nil {
					t.Fatal(err)
				}
				res := efRuleRun(t, doc)
				if res.Outcome != tc.wantOutcome || res.Counts != tc.wantCounts {
					t.Fatalf("got outcome=%s counts=%+v codes=%v, want outcome=%s counts=%+v",
						res.Outcome, res.Counts, efFindingCodes(res), tc.wantOutcome, tc.wantCounts)
				}
				if got := efFindingCodes(res); !slices.Equal(got, tc.wantCodes) {
					t.Fatalf("codes = %v, want %v", got, tc.wantCodes)
				}
			})
		}
	})

	t.Run("untyped FileAttachment FS with empty EF is undecided ef-no-stream while typed Filespec boundary is preserved", func(t *testing.T) {
		tests := []struct {
			name         string
			data         []byte
			wantOutcome  rule.Outcome
			wantCounts   rule.Counts
			wantCodes    []string
			wantLocation rule.Place
			wantPage     int
			forbidSubstr string
		}{
			{
				name: "untyped FileAttachment FS with empty EF and missing UF is undecided ef-no-stream",
				data: efPDF(
					"",
					"/Annots [4 0 R]",
					"<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 10 10] /FS 5 0 R >>",
					"<< /F (a.txt) /EF << >> >>",
				),
				wantOutcome:  rule.OutcomeUndecided,
				wantCodes:    []string{"undecided:ef-no-stream"},
				wantLocation: rule.OnAnnotation,
				wantPage:     1,
				forbidSubstr: "EmbeddedFiles name tree",
			},
			{
				name: "untyped FileAttachment FS with empty EF and both names is undecided ef-no-stream",
				data: efPDF(
					"",
					"/Annots [4 0 R]",
					"<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 10 10] /FS 5 0 R >>",
					"<< /F (a.txt) /UF (a.txt) /EF << >> >>",
				),
				wantOutcome:  rule.OutcomeUndecided,
				wantCodes:    []string{"undecided:ef-no-stream"},
				wantLocation: rule.OnAnnotation,
				wantPage:     1,
				forbidSubstr: "EmbeddedFiles name tree",
			},
			{
				name: "typed FileAttachment FS (/Type /Filespec) with empty EF missing UF fails",
				data: efPDF(
					"",
					"/Annots [4 0 R]",
					"<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 10 10] /FS 5 0 R >>",
					"<< /Type /Filespec /F (a.txt) /EF << >> >>",
				),
				wantOutcome:  rule.OutcomeFail,
				wantCounts:   rule.Counts{Failed: 1},
				wantCodes:    []string{"fail:uf-missing"},
				wantLocation: rule.OnAnnotation,
				wantPage:     1,
			},
			{
				name: "typed FileAttachment FS (/Type /Filespec) with empty EF and both names passes",
				data: efPDF(
					"",
					"/Annots [4 0 R]",
					"<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 10 10] /FS 5 0 R >>",
					"<< /Type /Filespec /F (a.txt) /UF (a.txt) /EF << >> >>",
				),
				wantOutcome: rule.OutcomePass,
				wantCounts:  rule.Counts{Passed: 1},
				wantCodes:   []string{},
			},
			{
				name: "untyped FileAttachment FS with valid EF stream missing UF still fails",
				data: efPDF(
					"",
					"/Annots [4 0 R]",
					"<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 10 10] /FS 5 0 R >>",
					"<< /F (a.txt) /EF << /F 6 0 R >> >>",
					stream,
				),
				wantOutcome:  rule.OutcomeFail,
				wantCounts:   rule.Counts{Failed: 1},
				wantCodes:    []string{"fail:uf-missing"},
				wantLocation: rule.OnAnnotation,
				wantPage:     1,
			},
			{
				name: "untyped FileAttachment FS without EF is not applicable",
				data: efPDF(
					"",
					"/Annots [4 0 R]",
					"<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 10 10] /FS 5 0 R >>",
					"<< /F (a.txt) >>",
				),
				wantOutcome: rule.OutcomeNotApplicable,
				wantCodes:   []string{},
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				doc, err := facts.Open(t.Context(), tc.data)
				if err != nil {
					t.Fatal(err)
				}
				res := efRuleRun(t, doc)
				if res.Outcome != tc.wantOutcome || res.Counts != tc.wantCounts {
					t.Fatalf("got outcome=%s counts=%+v codes=%v, want outcome=%s counts=%+v",
						res.Outcome, res.Counts, efFindingCodes(res), tc.wantOutcome, tc.wantCounts)
				}
				if got := efFindingCodes(res); !slices.Equal(got, tc.wantCodes) {
					t.Fatalf("codes = %v, want %v", got, tc.wantCodes)
				}
				if tc.wantLocation != "" && len(res.Findings) > 0 {
					loc := res.Findings[0].Location
					if loc.On != tc.wantLocation || loc.Page != tc.wantPage {
						t.Fatalf("location = %+v, want on=%s page=%d", loc, tc.wantLocation, tc.wantPage)
					}
				}
				if tc.forbidSubstr != "" && len(res.Findings) > 0 && strings.Contains(res.Findings[0].Message, tc.forbidSubstr) {
					t.Fatalf("finding message %q unexpectedly contains %q", res.Findings[0].Message, tc.forbidSubstr)
				}
			})
		}
	})

	t.Run("EmbeddedFiles tree node extra entries and catalog duplicate AF are not missed", func(t *testing.T) {
		badSpec := "<< /Type /Filespec /F (bad.txt) /EF << /F 7 0 R >> >>"
		goodSpec := "<< /Type /Filespec /F (ok.txt) /UF (ok.txt) /EF << /F 7 0 R >> >>"
		tests := []struct {
			name        string
			data        []byte
			wantOutcome rule.Outcome
			wantCounts  rule.Counts
			wantCodes   []string
		}{
			{
				name: "EmbeddedFiles tree node with AF pointing to failing Filespec fails (no tree entries)",
				data: efPDF(
					"/Names << /EmbeddedFiles 4 0 R >>",
					"",
					"<< /Names [] /AF [5 0 R] >>",
					badSpec,
					"<< /Placeholder true >>",
					stream,
				),
				wantOutcome: rule.OutcomeFail,
				wantCounts:  rule.Counts{Failed: 1},
				wantCodes:   []string{"fail:uf-missing"},
			},
			{
				name: "EmbeddedFiles tree node with AF pointing to failing Filespec fails beside passing tree entry",
				data: efPDF(
					"/Names << /EmbeddedFiles 4 0 R >>",
					"",
					"<< /Names [(ok) 6 0 R] /AF [5 0 R] >>",
					badSpec,
					goodSpec,
					stream,
				),
				wantOutcome: rule.OutcomeFail,
				wantCounts:  rule.Counts{Passed: 1, Failed: 1},
				wantCodes:   []string{"fail:uf-missing"},
			},
			{
				name: "EmbeddedFiles tree node with duplicate AF is undecided",
				data: efPDF(
					"/Names << /EmbeddedFiles 4 0 R >>",
					"",
					"<< /Names [(ok) 5 0 R] /AF [] /AF [] >>",
					"<< /Type /Filespec /F (ok.txt) /UF (ok.txt) /EF << /F 6 0 R >> >>",
					stream,
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCounts:  rule.Counts{Passed: 1},
				wantCodes:   []string{"undecided:document-graph-duplicate-key"},
			},
			{
				name: "Catalog duplicate AF keeping passing spec is undecided (not pass)",
				data: efPDF(
					"/AF [4 0 R] /AF [5 0 R]",
					"",
					"<< /Type /Filespec /F (ok.txt) /UF (ok.txt) /EF << /F 6 0 R >> >>",
					"<< /Type /Filespec /F (ok2.txt) /UF (ok2.txt) /EF << /F 6 0 R >> >>",
					stream,
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCounts:  rule.Counts{Passed: 1},
				wantCodes:   []string{"undecided:document-graph-duplicate-key"},
			},
			{
				name: "Catalog duplicate AF keeping empty array is undecided (not N/A)",
				data: efPDF(
					"/AF [4 0 R] /AF []",
					"",
					"<< /Type /Filespec /F (bad.txt) /EF << /F 5 0 R >> >>",
					stream,
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCodes:   []string{"undecided:document-graph-duplicate-key"},
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				doc, err := facts.Open(t.Context(), tc.data)
				if err != nil {
					t.Fatal(err)
				}
				res := efRuleRun(t, doc)
				if res.Outcome != tc.wantOutcome || res.Counts != tc.wantCounts {
					t.Fatalf("got outcome=%s counts=%+v codes=%v, want outcome=%s counts=%+v",
						res.Outcome, res.Counts, efFindingCodes(res), tc.wantOutcome, tc.wantCounts)
				}
				if got := efFindingCodes(res); !slices.Equal(got, tc.wantCodes) {
					t.Fatalf("codes = %v, want %v", got, tc.wantCodes)
				}
			})
		}
	})

	t.Run("wrong-type containers still traverse readable children and preserve proven failures", func(t *testing.T) {
		badSpec := "<< /Type /Filespec /F (bad.txt) /EF << /F 6 0 R >> >>"
		tests := []struct {
			name        string
			data        []byte
			wantOutcome rule.Outcome
			wantCounts  rule.Counts
			wantCodes   []string
		}{
			{
				name: "Page Annots as single FileAttachment dict preserves failure and gap",
				data: efPDF(
					"",
					"/Annots 4 0 R",
					"<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 10 10] /FS 5 0 R >>",
					badSpec,
					stream,
				),
				wantOutcome: rule.OutcomeFail,
				wantCounts:  rule.Counts{Failed: 1},
				wantCodes:   []string{"fail:uf-missing", "undecided:page-annots-wrong-type"},
			},
			{
				name: "EmbeddedFiles tree entry as array containing Filespec preserves failure and gap",
				data: efPDF(
					"/Names << /EmbeddedFiles << /Names [(a) [5 0 R]] >> >>",
					"",
					"<< /Placeholder true >>",
					badSpec,
					stream,
				),
				wantOutcome: rule.OutcomeFail,
				wantCounts:  rule.Counts{Failed: 1},
				wantCodes:   []string{"fail:uf-missing", "undecided:tree-entry-wrong-type"},
			},
			{
				name: "EmbeddedFiles tree entry as stream with AF preserves failure and gap",
				data: efPDF(
					"/Names << /EmbeddedFiles << /Names [(a) 4 0 R] >> >>",
					"",
					pdftest.Stream("/AF [5 0 R]", "x"),
					badSpec,
					stream,
				),
				wantOutcome: rule.OutcomeFail,
				wantCounts:  rule.Counts{Failed: 1},
				wantCodes:   []string{"fail:uf-missing", "undecided:tree-entry-wrong-type"},
			},
			{
				name: "EmbeddedFiles Names odd trailing element Filespec preserves failure and gap",
				data: efPDF(
					"/Names << /EmbeddedFiles << /Names [5 0 R] >> >>",
					"",
					"<< /Placeholder true >>",
					badSpec,
					stream,
				),
				wantOutcome: rule.OutcomeFail,
				wantCounts:  rule.Counts{Failed: 1},
				wantCodes:   []string{"fail:uf-missing", "undecided:tree-names-malformed"},
			},
			{
				name: "Catalog Names as array containing Filespec preserves failure and gap",
				data: efPDF(
					"/Names [5 0 R]",
					"",
					"<< /Placeholder true >>",
					badSpec,
					stream,
				),
				wantOutcome: rule.OutcomeFail,
				wantCounts:  rule.Counts{Failed: 1},
				wantCodes:   []string{"fail:uf-missing", "undecided:names-wrong-type"},
			},
			{
				name: "Names EmbeddedFiles as array containing Filespec preserves failure and gap",
				data: efPDF(
					"/Names << /EmbeddedFiles [5 0 R] >>",
					"",
					"<< /Placeholder true >>",
					badSpec,
					stream,
				),
				wantOutcome: rule.OutcomeFail,
				wantCounts:  rule.Counts{Failed: 1},
				wantCodes:   []string{"fail:uf-missing", "undecided:embedded-files-wrong-type"},
			},
			{
				name: "Tree node Kids as dictionary containing AF preserves failure and gap",
				data: efPDF(
					"/Names << /EmbeddedFiles << /Kids << /AF [5 0 R] >> >> >>",
					"",
					"<< /Placeholder true >>",
					badSpec,
					stream,
				),
				wantOutcome: rule.OutcomeFail,
				wantCounts:  rule.Counts{Failed: 1},
				wantCodes:   []string{"fail:uf-missing", "undecided:tree-kids-wrong-type"},
			},
			{
				name: "Tree kid as array containing Filespec preserves failure and gap",
				data: efPDF(
					"/Names << /EmbeddedFiles << /Kids [[5 0 R]] >> >>",
					"",
					"<< /Placeholder true >>",
					badSpec,
					stream,
				),
				wantOutcome: rule.OutcomeFail,
				wantCounts:  rule.Counts{Failed: 1},
				wantCodes:   []string{"fail:uf-missing", "undecided:tree-kid-wrong-type"},
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				doc, err := facts.Open(t.Context(), tc.data)
				if err != nil {
					t.Fatal(err)
				}
				res := efRuleRun(t, doc)
				if res.Outcome != tc.wantOutcome || res.Counts != tc.wantCounts {
					t.Fatalf("got outcome=%s counts=%+v codes=%v, want outcome=%s counts=%+v",
						res.Outcome, res.Counts, efFindingCodes(res), tc.wantOutcome, tc.wantCounts)
				}
				if got := efFindingCodes(res); !slices.Equal(got, tc.wantCodes) {
					t.Fatalf("codes = %v, want %v", got, tc.wantCodes)
				}
			})
		}
	})

	t.Run("contradictory Type vs AF or typed EmbeddedFile stream is undecided context-conflict", func(t *testing.T) {
		tests := []struct {
			name        string
			data        []byte
			wantOutcome rule.Outcome
			wantCodes   []string
		}{
			{
				name: "AF entry with non-Filespec Type /F and typed EmbeddedFile stream is undecided",
				data: efPDF(
					"/AF [4 0 R]",
					"",
					"<< /Type /F /F (a.txt) /EF << /F 5 0 R >> >>",
					stream,
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCodes:   []string{"undecided:ef-context-conflict"},
			},
			{
				name: "AF entry with untyped spec and EF dict carrying /Type /EF is undecided",
				data: efPDF(
					"/AF [4 0 R]",
					"",
					"<< /F (a.txt) /EF << /Type /EF /F 5 0 R >> >>",
					stream,
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCodes:   []string{"undecided:ef-context-conflict"},
			},
			{
				name: "generic dict with /Type /F and typed EmbeddedFile stream is undecided",
				data: efPDF(
					"/Custom 4 0 R",
					"",
					"<< /Type /F /F (a.txt) /EF << /F 5 0 R >> >>",
					stream,
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCodes:   []string{"undecided:ef-context-conflict"},
			},
			{
				name: "generic dict with EF dict carrying /Type /EF and typed EmbeddedFile stream is undecided",
				data: efPDF(
					"/Custom 4 0 R",
					"",
					"<< /F (a.txt) /EF << /Type /EF /F 5 0 R >> >>",
					stream,
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCodes:   []string{"undecided:ef-context-conflict"},
			},
			{
				name: "plain generic dict with /Type /Font and untyped stream remains not applicable",
				data: efPDF(
					"/Custom 4 0 R",
					"",
					"<< /Type /Font /F (a.txt) /EF << /F 5 0 R >> >>",
					untypedStream,
				),
				wantOutcome: rule.OutcomeNotApplicable,
				wantCodes:   []string{},
			},
			{
				name: "plain generic dict with EF carrying /Type /Font and untyped stream remains not applicable",
				data: efPDF(
					"/Custom 4 0 R",
					"",
					"<< /F (a.txt) /EF << /Type /Font /F 5 0 R >> >>",
					untypedStream,
				),
				wantOutcome: rule.OutcomeNotApplicable,
				wantCodes:   []string{},
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				doc, err := facts.Open(t.Context(), tc.data)
				if err != nil {
					t.Fatal(err)
				}
				res := efRuleRun(t, doc)
				if res.Outcome != tc.wantOutcome {
					t.Fatalf("got outcome=%s counts=%+v codes=%v, want outcome=%s",
						res.Outcome, res.Counts, efFindingCodes(res), tc.wantOutcome)
				}
				if got := efFindingCodes(res); !slices.Equal(got, tc.wantCodes) {
					t.Fatalf("codes = %v, want %v", got, tc.wantCodes)
				}
			})
		}
	})

	t.Run("duplicate EF stream key in generic dict is order-independent beside wrong-type EF entry", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			ef   string
		}{
			{"dup then wrong-type", "<< /F 5 0 R /F 5 /UF 5 >>"},
			{"wrong-type then dup", "<< /F 5 /UF 5 0 R /UF 5 >>"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				doc, err := facts.Open(t.Context(), efPDF(
					"/Custom 4 0 R",
					"",
					"<< /EF "+tc.ef+" >>",
					"42",
				))
				if err != nil {
					t.Fatal(err)
				}
				res := efRuleRun(t, doc)
				if res.Outcome != rule.OutcomeUndecided || !slices.Equal(efFindingCodes(res), []string{"undecided:ef-entry-duplicate-key"}) {
					t.Fatalf("got outcome=%s codes=%v, want undecided ef-entry-duplicate-key", res.Outcome, efFindingCodes(res))
				}
			})
		}
	})

	t.Run("aliased EmbeddedFiles tree root containing a direct specification is counted once", func(t *testing.T) {
		doc, err := facts.Open(t.Context(), efPDF(
			"/Names << /EmbeddedFiles 4 0 R >> /X 4 0 R",
			"",
			"<< /Names [(a) << /Type /Filespec /F (a.txt) /EF << /F 5 0 R >> >>] >>",
			stream,
		))
		if err != nil {
			t.Fatal(err)
		}
		res := efRuleRun(t, doc)
		if res.Outcome != rule.OutcomeFail || res.Counts != (rule.Counts{Failed: 1}) || !slices.Equal(efFindingCodes(res), []string{"fail:uf-missing"}) {
			t.Fatalf("got outcome=%s counts=%+v codes=%v, want single fail uf-missing", res.Outcome, res.Counts, efFindingCodes(res))
		}
	})

	t.Run("EmbeddedFiles root or kid node that is itself a Filespec is judged", func(t *testing.T) {
		goodSpec := "<< /Type /Filespec /F (ok.txt) /UF (ok.txt) /EF << /F 6 0 R >> >>"
		tests := []struct {
			name        string
			data        []byte
			wantOutcome rule.Outcome
			wantCounts  rule.Counts
			wantCodes   []string
		}{
			{
				name: "EmbeddedFiles root is typed Filespec without Names",
				data: efPDF(
					"/Names << /EmbeddedFiles 4 0 R >>",
					"",
					"<< /Type /Filespec /F (root.txt) /EF << /F 5 0 R >> >>",
					stream,
				),
				wantOutcome: rule.OutcomeFail,
				wantCounts:  rule.Counts{Failed: 1},
				wantCodes:   []string{"fail:uf-missing"},
			},
			{
				name: "EmbeddedFiles root is untyped Filespec without Names",
				data: efPDF(
					"/Names << /EmbeddedFiles 4 0 R >>",
					"",
					"<< /F (root.txt) /EF << /F 5 0 R >> >>",
					stream,
				),
				wantOutcome: rule.OutcomeFail,
				wantCounts:  rule.Counts{Failed: 1},
				wantCodes:   []string{"fail:uf-missing"},
			},
			{
				name: "EmbeddedFiles root is direct Filespec with passing Names entry",
				data: efPDF(
					"/Names << /EmbeddedFiles << /Type /Filespec /F (root.txt) /EF << /F 6 0 R >> /Names [(ok) 5 0 R] >> >>",
					"",
					"<< /Placeholder true >>",
					goodSpec,
					stream,
				),
				wantOutcome: rule.OutcomeFail,
				wantCounts:  rule.Counts{Passed: 1, Failed: 1},
				wantCodes:   []string{"fail:uf-missing"},
			},
			{
				name: "EmbeddedFiles kid node is Filespec without Names",
				data: efPDF(
					"/Names << /EmbeddedFiles << /Kids [4 0 R] >> >>",
					"",
					"<< /Type /Filespec /F (kid.txt) /EF << /F 5 0 R >> >>",
					stream,
				),
				wantOutcome: rule.OutcomeFail,
				wantCounts:  rule.Counts{Failed: 1},
				wantCodes:   []string{"fail:uf-missing", "undecided:tree-node-empty"},
			},
			{
				name: "EmbeddedFiles kid node is Filespec with passing Names entry",
				data: efPDF(
					"/Names << /EmbeddedFiles << /Kids [4 0 R] >> >>",
					"",
					"<< /Type /Filespec /F (kid.txt) /EF << /F 6 0 R >> /Names [(ok) 5 0 R] >>",
					goodSpec,
					stream,
				),
				wantOutcome: rule.OutcomeFail,
				wantCounts:  rule.Counts{Passed: 1, Failed: 1},
				wantCodes:   []string{"fail:uf-missing"},
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				doc, err := facts.Open(t.Context(), tc.data)
				if err != nil {
					t.Fatal(err)
				}
				res := efRuleRun(t, doc)
				if res.Outcome != tc.wantOutcome || res.Counts != tc.wantCounts {
					t.Fatalf("got outcome=%s counts=%+v codes=%v, want outcome=%s counts=%+v",
						res.Outcome, res.Counts, efFindingCodes(res), tc.wantOutcome, tc.wantCounts)
				}
				if got := efFindingCodes(res); !slices.Equal(got, tc.wantCodes) {
					t.Fatalf("codes = %v, want %v", got, tc.wantCodes)
				}
			})
		}
	})

	t.Run("unreadable EmbeddedFiles Names key records graph gap beside valid spec", func(t *testing.T) {
		tests := []struct {
			name        string
			data        []byte
			wantOutcome rule.Outcome
			wantCounts  rule.Counts
			wantCodes   []string
		}{
			{
				name: "cyclic Names key ref beside valid spec is undecided",
				data: efPDF(
					"/Names << /EmbeddedFiles << /Names [4 0 R 5 0 R] >> >>",
					"",
					"4 0 R",
					"<< /Type /Filespec /F (ok.txt) /UF (ok.txt) /EF << /F 6 0 R >> >>",
					stream,
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCounts:  rule.Counts{Passed: 1},
				wantCodes:   []string{"undecided:document-graph-unreadable"},
			},
			{
				name: "damaged missing Names key ref beside valid spec is undecided",
				data: efDamagedPDF(
					"/Names << /EmbeddedFiles << /Names [90 0 R 4 0 R] >> >>",
					"",
					"<< /Type /Filespec /F (ok.txt) /UF (ok.txt) /EF << /F 5 0 R >> >>",
					stream,
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCounts:  rule.Counts{Passed: 1},
				wantCodes:   []string{"undecided:document-graph-unresolved"},
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				doc, err := facts.Open(t.Context(), tc.data)
				if err != nil {
					t.Fatal(err)
				}
				res := efRuleRun(t, doc)
				if res.Outcome != tc.wantOutcome || res.Counts != tc.wantCounts {
					t.Fatalf("got outcome=%s counts=%+v codes=%v, want outcome=%s counts=%+v",
						res.Outcome, res.Counts, efFindingCodes(res), tc.wantOutcome, tc.wantCounts)
				}
				if got := efFindingCodes(res); !slices.Equal(got, tc.wantCodes) {
					t.Fatalf("codes = %v, want %v", got, tc.wantCodes)
				}
			})
		}
	})

	t.Run("duplicate EF key or repeated EF stream key is undecided on resource-map, non-Filespec Type, and typed EF dicts", func(t *testing.T) {
		tests := []struct {
			name      string
			data      []byte
			wantCodes []string
		}{
			{
				name: "non-Filespec Type with duplicate EF key",
				data: efPDF(
					"/Custom 4 0 R",
					"",
					"<< /Type /Font /EF << /F 5 0 R >> /EF << /F 6 0 R >> >>",
					stream,
					untypedStream,
				),
				wantCodes: []string{"undecided:ef-duplicate-key"},
			},
			{
				name: "Resources Properties with duplicate EF key",
				data: pageWithResources(
					"",
					"/Properties << /EF << /F 4 0 R >> /EF << /F 5 0 R >> >>",
					stream,
					formXObject,
				),
				wantCodes: []string{"undecided:ef-duplicate-key"},
			},
			{
				name: "non-Filespec Type with repeated EF stream key",
				data: efPDF(
					"/Custom 4 0 R",
					"",
					"<< /Type /Font /EF << /F 5 0 R /F 6 0 R >> >>",
					stream,
					untypedStream,
				),
				wantCodes: []string{"undecided:ef-entry-duplicate-key"},
			},
			{
				name: "EF dict carrying Type with repeated EF stream key",
				data: efPDF(
					"/Custom 4 0 R",
					"",
					"<< /F (x) /EF << /Type /EF /F 5 0 R /F 6 0 R >> >>",
					stream,
					untypedStream,
				),
				wantCodes: []string{"undecided:ef-entry-duplicate-key"},
			},
			{
				name: "Resources Properties with repeated EF stream key",
				data: pageWithResources(
					"",
					"/Properties << /EF << /F 4 0 R /F 5 0 R >> >>",
					stream,
					formXObject,
				),
				wantCodes: []string{"undecided:ef-entry-duplicate-key"},
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				doc, err := facts.Open(t.Context(), tc.data)
				if err != nil {
					t.Fatal(err)
				}
				res := efRuleRun(t, doc)
				if res.Outcome != rule.OutcomeUndecided {
					t.Fatalf("got outcome=%s counts=%+v codes=%v, want undecided",
						res.Outcome, res.Counts, efFindingCodes(res))
				}
				if got := efFindingCodes(res); !slices.Equal(got, tc.wantCodes) {
					t.Fatalf("codes = %v, want %v", got, tc.wantCodes)
				}
			})
		}
	})

	t.Run("repeated Type on spec or EF stream stays undecided in resource-map, non-Filespec Type, and typed-EF branches", func(t *testing.T) {
		dupStreamTypeFirst := pdftest.Stream("/Type /EmbeddedFile /Type /XObject", "x")
		dupStreamTypeLast := pdftest.Stream("/Type /XObject /Type /EmbeddedFile", "x")
		tests := []struct {
			name      string
			data      []byte
			wantCodes []string
		}{
			{
				name: "repeated Type on spec under EF dict with Type (Filespec first)",
				data: efPDF(
					"/Custom 4 0 R",
					"",
					"<< /Type /Filespec /Type /Font /F (x) /EF << /Type /EF /F 5 0 R >> >>",
					untypedStream,
				),
				wantCodes: []string{"undecided:filespec-type-duplicate-key"},
			},
			{
				name: "repeated Type on spec under EF dict with Type (Filespec last)",
				data: efPDF(
					"/Custom 4 0 R",
					"",
					"<< /Type /Font /Type /Filespec /F (x) /EF << /Type /EF /F 5 0 R >> >>",
					untypedStream,
				),
				wantCodes: []string{"undecided:filespec-type-duplicate-key"},
			},
			{
				name: "repeated Type on spec in Resources Properties with untyped stream (Filespec first)",
				data: pageWithResources(
					"",
					"/Properties << /Type /Filespec /Type /Font /F (x) /EF << /F 4 0 R >> >>",
					untypedStream,
				),
				wantCodes: []string{"undecided:filespec-type-duplicate-key"},
			},
			{
				name: "repeated Type on spec in Resources Properties with untyped stream (Filespec last)",
				data: pageWithResources(
					"",
					"/Properties << /Type /Font /Type /Filespec /F (x) /EF << /F 4 0 R >> >>",
					untypedStream,
				),
				wantCodes: []string{"undecided:filespec-type-duplicate-key"},
			},
			{
				name: "repeated Type on EF stream under non-Filespec Type (EmbeddedFile first)",
				data: efPDF(
					"/Custom 4 0 R",
					"",
					"<< /Type /Font /F (x) /EF << /F 5 0 R >> >>",
					dupStreamTypeFirst,
				),
				wantCodes: []string{"undecided:ef-stream-type-duplicate-key"},
			},
			{
				name: "repeated Type on EF stream under non-Filespec Type (EmbeddedFile last)",
				data: efPDF(
					"/Custom 4 0 R",
					"",
					"<< /Type /Font /F (x) /EF << /F 5 0 R >> >>",
					dupStreamTypeLast,
				),
				wantCodes: []string{"undecided:ef-stream-type-duplicate-key"},
			},
			{
				name: "repeated Type on EF stream under EF dict carrying Type (EmbeddedFile first)",
				data: efPDF(
					"/Custom 4 0 R",
					"",
					"<< /F (x) /EF << /Type /EF /F 5 0 R >> >>",
					dupStreamTypeFirst,
				),
				wantCodes: []string{"undecided:ef-stream-type-duplicate-key"},
			},
			{
				name: "repeated Type on EF stream under EF dict carrying Type (EmbeddedFile last)",
				data: efPDF(
					"/Custom 4 0 R",
					"",
					"<< /F (x) /EF << /Type /EF /F 5 0 R >> >>",
					dupStreamTypeLast,
				),
				wantCodes: []string{"undecided:ef-stream-type-duplicate-key"},
			},
			{
				name: "repeated Type on EF stream in Resources Properties (EmbeddedFile first)",
				data: pageWithResources(
					"",
					"/Properties << /EF << /F 4 0 R >> >>",
					dupStreamTypeFirst,
				),
				wantCodes: []string{"undecided:ef-stream-type-duplicate-key"},
			},
			{
				name: "repeated Type on EF stream in Resources Properties (EmbeddedFile last)",
				data: pageWithResources(
					"",
					"/Properties << /EF << /F 4 0 R >> >>",
					dupStreamTypeLast,
				),
				wantCodes: []string{"undecided:ef-stream-type-duplicate-key"},
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				doc, err := facts.Open(t.Context(), tc.data)
				if err != nil {
					t.Fatal(err)
				}
				res := efRuleRun(t, doc)
				if res.Outcome != rule.OutcomeUndecided {
					t.Fatalf("got outcome=%s counts=%+v codes=%v, want undecided",
						res.Outcome, res.Counts, efFindingCodes(res))
				}
				if got := efFindingCodes(res); !slices.Equal(got, tc.wantCodes) {
					t.Fatalf("codes = %v, want %v", got, tc.wantCodes)
				}
			})
		}
	})

	t.Run("catalog dictionary itself is judged when carrying EF", func(t *testing.T) {
		tests := []struct {
			name        string
			data        []byte
			wantOutcome rule.Outcome
			wantCounts  rule.Counts
			wantCodes   []string
		}{
			{
				name: "catalog with /Type /Catalog and typed EmbeddedFile stream under EF is undecided conflict",
				data: efPDF(
					"/F (cat.txt) /EF << /F 4 0 R >>",
					"",
					stream,
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCodes:   []string{"undecided:ef-context-conflict"},
			},
			{
				name: "catalog with duplicate EF key is undecided",
				data: efPDF(
					"/EF << /F 4 0 R >> /EF << /F 5 0 R >>",
					"",
					stream,
					untypedStream,
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCodes:   []string{"undecided:ef-duplicate-key"},
			},
			{
				name: "catalog with /Type /Filespec and EF stream missing UF fails",
				data: pdftest.Serialize([]string{
					"<< /Type /Filespec /Pages 2 0 R /F (cat.txt) /EF << /F 4 0 R >> >>",
					"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
					"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << >> >>",
					stream,
				}),
				wantOutcome: rule.OutcomeFail,
				wantCounts:  rule.Counts{Failed: 1},
				wantCodes:   []string{"fail:uf-missing"},
			},
			{
				name: "untyped catalog with F and EF stream missing UF fails",
				data: pdftest.Serialize([]string{
					"<< /Pages 2 0 R /F (cat.txt) /EF << /F 4 0 R >> >>",
					"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
					"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << >> >>",
					untypedStream,
				}),
				wantOutcome: rule.OutcomeFail,
				wantCounts:  rule.Counts{Failed: 1},
				wantCodes:   []string{"fail:uf-missing"},
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				doc, err := facts.Open(t.Context(), tc.data)
				if err != nil {
					t.Fatal(err)
				}
				res := efRuleRun(t, doc)
				if res.Outcome != tc.wantOutcome || res.Counts != tc.wantCounts {
					t.Fatalf("got outcome=%s counts=%+v codes=%v, want outcome=%s counts=%+v",
						res.Outcome, res.Counts, efFindingCodes(res), tc.wantOutcome, tc.wantCounts)
				}
				if got := efFindingCodes(res); !slices.Equal(got, tc.wantCodes) {
					t.Fatalf("codes = %v, want %v", got, tc.wantCodes)
				}
			})
		}
	})

	t.Run("repeated Type on spec stays undecided even when EF holds no valid stream", func(t *testing.T) {
		typeOrders := []struct {
			label string
			types string
		}{
			{"Filespec+Filespec", "/Type /Filespec /Type /Filespec"},
			{"Filespec+Font", "/Type /Filespec /Type /Font"},
			{"Font+Filespec", "/Type /Font /Type /Filespec"},
		}
		for _, ord := range typeOrders {
			t.Run("non-dict EF array/"+ord.label, func(t *testing.T) {
				doc, err := facts.Open(t.Context(), efPDF(
					"/Custom 4 0 R",
					"",
					"<< "+ord.types+" /EF [5 0 R] >>",
					stream,
				))
				if err != nil {
					t.Fatal(err)
				}
				res := efRuleRun(t, doc)
				if res.Outcome != rule.OutcomeUndecided || !slices.Equal(efFindingCodes(res), []string{"undecided:filespec-type-duplicate-key"}) {
					t.Fatalf("got outcome=%s codes=%v, want undecided filespec-type-duplicate-key", res.Outcome, efFindingCodes(res))
				}
			})
			t.Run("Resources Properties empty EF/"+ord.label, func(t *testing.T) {
				doc, err := facts.Open(t.Context(), pageWithResources(
					"",
					"/Properties << "+ord.types+" /EF << >> >>",
				))
				if err != nil {
					t.Fatal(err)
				}
				res := efRuleRun(t, doc)
				if res.Outcome != rule.OutcomeUndecided || !slices.Equal(efFindingCodes(res), []string{"undecided:filespec-type-duplicate-key"}) {
					t.Fatalf("got outcome=%s codes=%v, want undecided filespec-type-duplicate-key", res.Outcome, efFindingCodes(res))
				}
			})
			t.Run("Resources Properties XObject EF/"+ord.label, func(t *testing.T) {
				doc, err := facts.Open(t.Context(), pageWithResources(
					"",
					"/Properties << "+ord.types+" /EF << /F 4 0 R >> >>",
					formXObject,
				))
				if err != nil {
					t.Fatal(err)
				}
				res := efRuleRun(t, doc)
				if res.Outcome != rule.OutcomeUndecided || !slices.Equal(efFindingCodes(res), []string{"undecided:filespec-type-duplicate-key"}) {
					t.Fatalf("got outcome=%s codes=%v, want undecided filespec-type-duplicate-key", res.Outcome, efFindingCodes(res))
				}
			})
			t.Run("EF dict carrying Type with XObject/"+ord.label, func(t *testing.T) {
				doc, err := facts.Open(t.Context(), efPDF(
					"/Custom 4 0 R",
					"",
					"<< "+ord.types+" /EF << /Type /EF /F 5 0 R >> >>",
					formXObject,
				))
				if err != nil {
					t.Fatal(err)
				}
				res := efRuleRun(t, doc)
				if res.Outcome != rule.OutcomeUndecided || !slices.Equal(efFindingCodes(res), []string{"undecided:filespec-type-duplicate-key"}) {
					t.Fatalf("got outcome=%s codes=%v, want undecided filespec-type-duplicate-key", res.Outcome, efFindingCodes(res))
				}
			})
		}
	})

	t.Run("uncertain EF dict Type and embedded stream Type report truthful codes and messages", func(t *testing.T) {
		tests := []struct {
			name        string
			data        []byte
			wantCode    string
			wantSubstr  string
			forbidSubst string
		}{
			{
				name: "EF dict wrong-type Type",
				data: efPDF(
					"/Custom 4 0 R",
					"",
					"<< /F (x) /EF << /Type 5 /F 5 0 R >> >>",
					stream,
				),
				wantCode:    "undecided:ef-dict-type-wrong-type",
				wantSubstr:  "Type entry that is not a name",
				forbidSubst: "file entry that is not a stream",
			},
			{
				name: "EF dict duplicate Type",
				data: efPDF(
					"/Custom 4 0 R",
					"",
					"<< /F (x) /EF << /Type /Font /Type /ExtGState /F 5 0 R >> >>",
					stream,
				),
				wantCode:    "undecided:ef-dict-type-duplicate-key",
				wantSubstr:  "more than one Type entry",
				forbidSubst: "repeated file key",
			},
			{
				name: "EF dict cyclic unreadable Type",
				data: efPDF(
					"/Custom 4 0 R",
					"",
					"<< /F (x) /EF << /Type 6 0 R /F 5 0 R >> >>",
					stream,
					"6 0 R",
				),
				wantCode:    "undecided:ef-dict-type-unreadable",
				wantSubstr:  "unreadable Type entry",
				forbidSubst: "unreadable file entry",
			},
			{
				name: "embedded stream wrong-type Type",
				data: efPDF(
					"/AF [4 0 R]",
					"",
					"<< /Type /Filespec /F (x) /UF (x) /EF << /F 5 0 R >> >>",
					pdftest.Stream("/Type 5", ""),
				),
				wantCode:    "undecided:ef-stream-type-wrong-type",
				wantSubstr:  "stream whose Type entry is not a name",
				forbidSubst: "file entry that is not a stream",
			},
			{
				name: "embedded stream duplicate Type",
				data: efPDF(
					"/AF [4 0 R]",
					"",
					"<< /Type /Filespec /F (x) /UF (x) /EF << /F 5 0 R >> >>",
					pdftest.Stream("/Type /EmbeddedFile /Type /XObject", "x"),
				),
				wantCode:    "undecided:ef-stream-type-duplicate-key",
				wantSubstr:  "stream with more than one Type entry",
				forbidSubst: "repeated file key",
			},
			{
				name: "embedded stream cyclic unreadable Type",
				data: efPDF(
					"/AF [4 0 R]",
					"",
					"<< /Type /Filespec /F (x) /UF (x) /EF << /F 5 0 R >> >>",
					pdftest.Stream("/Type 6 0 R", "x"),
					"6 0 R",
				),
				wantCode:    "undecided:ef-stream-type-unreadable",
				wantSubstr:  "stream whose Type entry could not be read",
				forbidSubst: "unreadable file entry",
			},
			{
				name: "embedded stream missing Type ref in damaged PDF",
				data: efDamagedPDF(
					"/AF [4 0 R]",
					"",
					"<< /Type /Filespec /F (x) /UF (x) /EF << /F 5 0 R >> >>",
					pdftest.Stream("/Type 90 0 R", ""),
				),
				wantCode:    "undecided:ef-stream-type-unresolved",
				wantSubstr:  "stream whose Type entry refers to a missing object",
				forbidSubst: "repeated file key",
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				doc, err := facts.Open(t.Context(), tc.data)
				if err != nil {
					t.Fatal(err)
				}
				res := efRuleRun(t, doc)
				if res.Outcome != rule.OutcomeUndecided || !slices.Equal(efFindingCodes(res), []string{tc.wantCode}) {
					t.Fatalf("got outcome=%s codes=%v, want undecided [%s]", res.Outcome, efFindingCodes(res), tc.wantCode)
				}
				msg := res.Findings[0].Message
				if !strings.Contains(msg, tc.wantSubstr) {
					t.Fatalf("message %q missing %q", msg, tc.wantSubstr)
				}
				if tc.forbidSubst != "" && strings.Contains(msg, tc.forbidSubst) {
					t.Fatalf("message %q unexpectedly contains %q", msg, tc.forbidSubst)
				}
			})
		}
	})

	t.Run("proven missing F/UF failures are preserved beside EF uncertainty on EmbeddedFiles, FileAttachment, and typed Filespec", func(t *testing.T) {
		dupStreamType := pdftest.Stream("/Type /EmbeddedFile /Type /XObject", "x")
		cyclicStreamType := pdftest.Stream("/Type 6 0 R", "x")

		tests := []struct {
			name        string
			data        []byte
			wantOutcome rule.Outcome
			wantCounts  rule.Counts
			wantCodes   []string
		}{
			{
				name: "EmbeddedFiles entry missing UF with repeated stream Type fails beside EF uncertainty",
				data: efPDF(
					"/Names << /EmbeddedFiles << /Names [(a) 4 0 R] >> >>",
					"",
					"<< /Type /Filespec /F (a.txt) /EF << /F 5 0 R >> >>",
					dupStreamType,
				),
				wantOutcome: rule.OutcomeFail,
				wantCounts:  rule.Counts{Failed: 1},
				wantCodes:   []string{"fail:uf-missing", "undecided:ef-stream-type-duplicate-key"},
			},
			{
				name: "EmbeddedFiles entry with good F+UF and repeated stream Type stays undecided (not pass)",
				data: efPDF(
					"/Names << /EmbeddedFiles << /Names [(a) 4 0 R] >> >>",
					"",
					"<< /Type /Filespec /F (a.txt) /UF (a.txt) /EF << /F 5 0 R >> >>",
					dupStreamType,
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCodes:   []string{"undecided:ef-stream-type-duplicate-key"},
			},
			{
				name: "EmbeddedFiles entry missing UF with cyclic stream Type fails beside EF uncertainty",
				data: efPDF(
					"/Names << /EmbeddedFiles << /Names [(a) 4 0 R] >> >>",
					"",
					"<< /Type /Filespec /F (a.txt) /EF << /F 5 0 R >> >>",
					cyclicStreamType,
					"6 0 R",
				),
				wantOutcome: rule.OutcomeFail,
				wantCounts:  rule.Counts{Failed: 1},
				wantCodes:   []string{"fail:uf-missing", "undecided:ef-stream-type-unreadable"},
			},
			{
				name: "EmbeddedFiles entry missing UF with XObject stream fails beside ef-stream-wrong-type",
				data: efPDF(
					"/Names << /EmbeddedFiles << /Names [(a) 4 0 R] >> >>",
					"",
					"<< /Type /Filespec /F (a.txt) /EF << /F 5 0 R >> >>",
					formXObject,
				),
				wantOutcome: rule.OutcomeFail,
				wantCounts:  rule.Counts{Failed: 1},
				wantCodes:   []string{"fail:uf-missing", "undecided:ef-stream-wrong-type"},
			},
			{
				name: "EmbeddedFiles entry missing UF with non-stream EF entry fails beside ef-entry-wrong-type",
				data: efPDF(
					"/Names << /EmbeddedFiles << /Names [(a) 4 0 R] >> >>",
					"",
					"<< /Type /Filespec /F (a.txt) /EF << /F 5 >> >>",
				),
				wantOutcome: rule.OutcomeFail,
				wantCounts:  rule.Counts{Failed: 1},
				wantCodes:   []string{"fail:uf-missing", "undecided:ef-entry-wrong-type"},
			},
			{
				name: "EmbeddedFiles entry missing UF with repeated EF file key fails beside single ef-entry-duplicate-key",
				data: efPDF(
					"/Names << /EmbeddedFiles << /Names [(a) 4 0 R] >> >>",
					"",
					"<< /Type /Filespec /F (a.txt) /EF << /F 5 0 R /F 6 0 R >> >>",
					stream,
					stream,
				),
				wantOutcome: rule.OutcomeFail,
				wantCounts:  rule.Counts{Failed: 1},
				wantCodes:   []string{"fail:uf-missing", "undecided:ef-entry-duplicate-key"},
			},
			{
				name: "EmbeddedFiles entry with good F+UF and repeated EF file key stays undecided (not pass)",
				data: efPDF(
					"/Names << /EmbeddedFiles << /Names [(a) 4 0 R] >> >>",
					"",
					"<< /Type /Filespec /F (a.txt) /UF (a.txt) /EF << /F 5 0 R /F 6 0 R >> >>",
					stream,
					stream,
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCodes:   []string{"undecided:ef-entry-duplicate-key"},
			},
			{
				name: "typed Filespec in AF missing UF with repeated stream Type fails beside EF uncertainty",
				data: efPDF(
					"/AF [4 0 R]",
					"",
					"<< /Type /Filespec /F (a.txt) /EF << /F 5 0 R >> >>",
					dupStreamType,
				),
				wantOutcome: rule.OutcomeFail,
				wantCounts:  rule.Counts{Failed: 1},
				wantCodes:   []string{"fail:uf-missing", "undecided:ef-stream-type-duplicate-key"},
			},
			{
				name: "typed Filespec in AF with good F+UF and repeated stream Type stays undecided",
				data: efPDF(
					"/AF [4 0 R]",
					"",
					"<< /Type /Filespec /F (a.txt) /UF (a.txt) /EF << /F 5 0 R >> >>",
					dupStreamType,
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCodes:   []string{"undecided:ef-stream-type-duplicate-key"},
			},
			{
				name: "FileAttachment FS missing UF with repeated stream Type fails beside EF uncertainty",
				data: efPDF(
					"",
					"/Annots [4 0 R]",
					"<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 10 10] /FS 5 0 R >>",
					"<< /F (a.txt) /EF << /F 6 0 R >> >>",
					dupStreamType,
				),
				wantOutcome: rule.OutcomeFail,
				wantCounts:  rule.Counts{Failed: 1},
				wantCodes:   []string{"fail:uf-missing", "undecided:ef-stream-type-duplicate-key"},
			},
			{
				name: "FileAttachment FS with good F+UF and repeated stream Type stays undecided",
				data: efPDF(
					"",
					"/Annots [4 0 R]",
					"<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 10 10] /FS 5 0 R >>",
					"<< /F (a.txt) /UF (a.txt) /EF << /F 6 0 R >> >>",
					dupStreamType,
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCodes:   []string{"undecided:ef-stream-type-duplicate-key"},
			},
			{
				name: "control: EmbeddedFiles entry with empty EF and missing UF still returns undecided ef-no-stream",
				data: efPDF(
					"/Names << /EmbeddedFiles << /Names [(a) 4 0 R] >> >>",
					"",
					"<< /Type /Filespec /F (a.txt) /EF << >> >>",
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCodes:   []string{"undecided:ef-no-stream"},
			},
			{
				name: "EmbeddedFiles entry with cyclic EF ref and valid names reports only ef-entry-unreadable",
				data: efPDF(
					"/Names << /EmbeddedFiles << /Names [(a) 4 0 R] >> >>",
					"",
					"<< /Type /Filespec /F (a.txt) /UF (a.txt) /EF << /F 5 0 R >> >>",
					"5 0 R",
				),
				wantOutcome: rule.OutcomeUndecided,
				wantCodes:   []string{"undecided:ef-entry-unreadable"},
			},
			{
				name: "EmbeddedFiles entry with cyclic EF ref and missing UF reports failure and ef-entry-unreadable without duplicate graph gap",
				data: efPDF(
					"/Names << /EmbeddedFiles << /Names [(a) 4 0 R] >> >>",
					"",
					"<< /Type /Filespec /F (a.txt) /EF << /F 5 0 R >> >>",
					"5 0 R",
				),
				wantOutcome: rule.OutcomeFail,
				wantCounts:  rule.Counts{Failed: 1},
				wantCodes:   []string{"fail:uf-missing", "undecided:ef-entry-unreadable"},
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				doc, err := facts.Open(t.Context(), tc.data)
				if err != nil {
					t.Fatal(err)
				}
				res := efRuleRun(t, doc)
				if res.Outcome != tc.wantOutcome || res.Counts != tc.wantCounts {
					t.Fatalf("got outcome=%s counts=%+v codes=%v, want outcome=%s counts=%+v",
						res.Outcome, res.Counts, efFindingCodes(res), tc.wantOutcome, tc.wantCounts)
				}
				if got := efFindingCodes(res); !slices.Equal(got, tc.wantCodes) {
					t.Fatalf("codes = %v, want %v", got, tc.wantCodes)
				}
			})
		}
	})
}

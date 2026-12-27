package report_test

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/engine"
	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/report"
	"ua1.dev/uacheck/internal/rule"
)

// The results of a real run make a report that matches the schema.
func TestReportOfEngineRun(t *testing.T) {
	doc, err := facts.Open(t.Context(), pdftest.Form(false))
	if err != nil {
		t.Fatal(err)
	}
	results, err := engine.Run(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	catalogue, err := rule.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	input := report.FileFacts{Path: "form.pdf", SHA256: doc.SHA256, Pages: 1}
	for _, opts := range []report.Options{{Rules: true}, {Limit: 1, NoText: true}} {
		f, err := report.Build(input, catalogue, results, opts)
		if err != nil {
			t.Fatal(err)
		}
		if err := report.CheckSchema(t, "#", f); err != nil {
			t.Error(err)
		}
		if f.Verdict != rule.VerdictFail || len(f.Findings) == 0 {
			t.Errorf("verdict %s with %d findings", f.Verdict, len(f.Findings))
		}
		if opts.Rules && len(f.Rules) != len(catalogue.Definitions()) {
			t.Errorf("report lists %d rules", len(f.Rules))
		}
		for _, finding := range f.Findings {
			shown, err := f.Show(finding.ID, "")
			if err != nil {
				t.Fatal(err)
			}
			if !shown.Found || shown.Finding.RuleID != finding.RuleID {
				t.Errorf("%s of %s is not found", finding.ID, finding.RuleID)
			}
			if err := report.CheckSchema(t, "#/$defs/shown", shown); err != nil {
				t.Error(err)
			}
		}
	}
}

func buildFormDAGReportPDF(n int, leafContent string) []byte {
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /XObject << /F 6 0 R >> >> >>",
		pdftest.Stream("", "/F Do"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
	}
	for i := 0; i < n; i++ {
		nextObj := 6 + i + 1
		objs = append(objs, pdftest.Stream(
			fmt.Sprintf("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /XObject << /F %d 0 R >> >>", nextObj),
			"/F Do /F Do",
		))
	}
	objs = append(objs, pdftest.Stream(
		"/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /Font << /Fn 5 0 R >> >>",
		leafContent,
	))
	return pdftest.Serialize(objs)
}

func TestReportContentLanguageSaturatedDAGCountsAndSchema(t *testing.T) {
	catalogue, err := rule.Builtin()
	if err != nil {
		t.Fatal(err)
	}

	t.Run("dag-text-63 full JSON and text report never overflows", func(t *testing.T) {
		doc, err := facts.Open(t.Context(), buildFormDAGReportPDF(63, "BT /Fn 12 Tf (x) Tj ET"))
		if err != nil {
			t.Fatal(err)
		}
		results, err := engine.Run(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		input := report.FileFacts{Path: "dag-text-63.pdf", SHA256: doc.SHA256, Pages: 1}
		f, err := report.Build(input, catalogue, results, report.Options{Rules: true})
		if err != nil {
			t.Fatal(err)
		}
		if err := report.CheckSchema(t, "#", f); err != nil {
			t.Fatalf("schema check failed: %v", err)
		}
		if f.Summary.Conformance.Items.Failed <= 0 {
			t.Fatalf("Summary.Conformance.Items.Failed = %d, want > 0", f.Summary.Conformance.Items.Failed)
		}
		var buf bytes.Buffer
		if err := f.WriteText(&buf); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(buf.String(), "-922337203685477") {
			t.Fatalf("negative overflow in text report:\n%s", buf.String())
		}
	})

	t.Run("dag-undecided-10010-63 full JSON and text report never overflows", func(t *testing.T) {
		leaf := strings.Repeat("/Span << /Alt 1 >> BDC EMC\n", 10010)
		doc, err := facts.Open(t.Context(), buildFormDAGReportPDF(63, leaf))
		if err != nil {
			t.Fatal(err)
		}
		results, err := engine.Run(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		input := report.FileFacts{Path: "dag-undecided-10010-63.pdf", SHA256: doc.SHA256, Pages: 1}
		f, err := report.Build(input, catalogue, results, report.Options{Rules: true})
		if err != nil {
			t.Fatal(err)
		}
		if err := report.CheckSchema(t, "#", f); err != nil {
			t.Fatalf("schema check failed: %v", err)
		}
		for _, r := range f.Rules {
			if r.Open < 0 {
				t.Fatalf("rule %s has negative Open = %d", r.RuleID, r.Open)
			}
			if r.RuleID == "alternative-text-declares-language" && r.Open < 1 {
				t.Fatalf("alternative-text-declares-language Open = %d, want >= 1", r.Open)
			}
		}
		var buf bytes.Buffer
		if err := f.WriteText(&buf); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(buf.String(), "-922337203685477") {
			t.Fatalf("negative overflow in text report:\n%s", buf.String())
		}
	})
}

func TestReportContentLanguageCappedTextGroups12000(t *testing.T) {
	catalogue, err := rule.Builtin()
	if err != nil {
		t.Fatal(err)
	}

	build12k := func(elemLang string) []byte {
		const n = 12000
		// 1: Catalog, 2: Pages, 3: Page, 4: Contents, 5: Font, 6: StructTreeRoot, 7: ParentTree, 8..: StructElems
		var elemRefs strings.Builder
		var content strings.Builder
		objs := make([]string, 0, 7+n)
		objs = append(objs,
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 6 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /StructParents 0 /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
			"", // 4: Contents
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
			"", // 6: StructTreeRoot
			"", // 7: ParentTree
		)
		for i := 0; i < n; i++ {
			ref := 8 + i
			fmt.Fprintf(&elemRefs, "%d 0 R ", ref)
			fmt.Fprintf(&content, "/P << /MCID %d >> BDC BT /F1 12 Tf (a) Tj (b) Tj (c) Tj (d) Tj (e) Tj ET EMC\n", i)
			objs = append(objs, fmt.Sprintf("<< /Type /StructElem /S /P /P 6 0 R %s /K [%d] >>", elemLang, i))
		}
		objs[3] = pdftest.Stream("", content.String())
		objs[5] = fmt.Sprintf("<< /Type /StructTreeRoot /K [%s] /ParentTree 7 0 R >>", elemRefs.String())
		objs[6] = fmt.Sprintf("<< /Nums [0 [%s]] >>", elemRefs.String())
		return pdftest.Serialize(objs)
	}

	t.Run("12000 failing elements x 5 Tj -> exact findings_truncated.fail == 11995", func(t *testing.T) {
		doc, err := facts.Open(t.Context(), build12k(""))
		if err != nil {
			t.Fatal(err)
		}
		results, err := engine.Run(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		input := report.FileFacts{Path: "12k-fail.pdf", SHA256: doc.SHA256, Pages: 1}
		f, err := report.Build(input, catalogue, results, report.Options{Limit: report.DefaultLimit, Rules: true})
		if err != nil {
			t.Fatal(err)
		}
		if got := f.FindingsTruncated["text-runs-declare-their-language"][rule.OutcomeFail]; got != 11995 {
			t.Fatalf("findings_truncated.fail = %d, want 11995", got)
		}
	})

	t.Run("12000 undecided elements x 5 Tj -> exact open == 12000", func(t *testing.T) {
		doc, err := facts.Open(t.Context(), build12k("/Lang 1"))
		if err != nil {
			t.Fatal(err)
		}
		results, err := engine.Run(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		input := report.FileFacts{Path: "12k-undec.pdf", SHA256: doc.SHA256, Pages: 1}
		f, err := report.Build(input, catalogue, results, report.Options{Limit: report.DefaultLimit, Rules: true})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range f.Rules {
			if r.RuleID == "text-runs-declare-their-language" {
				if r.Open != 12000 {
					t.Fatalf("open = %d, want 12000", r.Open)
				}
				return
			}
		}
		t.Fatal("missing text-runs-declare-their-language")
	})
}

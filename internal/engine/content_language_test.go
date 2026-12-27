package engine

import (
	"fmt"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// TestContentLanguageSharedElementWithTreeGapNoDuplicateID reproduces a shared
// element that is both ListedAgain() and carries a Loses kid-shared tree gap
// while also having /ActualText, /Alt, and /E. All three structure-entry rules
// must produce OutcomeUndecided with valid unique finding IDs (never
// OutcomeError / rule-result-invalid).
func TestContentLanguageSharedElementWithTreeGapNoDuplicateID(t *testing.T) {
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 6 0 R /Lang (en) >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		pdftest.Stream("", "BT /F1 12 Tf (hi) Tj ET"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		// 6: StructTreeRoot /K [Private(7), Div1(8), Div2(9)]
		"<< /Type /StructTreeRoot /K [7 0 R 8 0 R 9 0 R] >>",
		// 7: Private /K [Span(11)] -> Span is hidden under Private
		"<< /Type /StructElem /S /Private /P 6 0 R /K [11 0 R] >>",
		// 8: Div1 /K [P(10)]
		"<< /Type /StructElem /S /Div /P 6 0 R /K [10 0 R] >>",
		// 9: Div2 /K [P(10)] -> P is ListedAgain()
		"<< /Type /StructElem /S /Div /P 6 0 R /K [10 0 R] >>",
		// 10: P with /ActualText, /Alt, /E and /K [Span(11)] -> Span already seen under Private -> Loses kid-shared gap on P
		"<< /Type /StructElem /S /P /P 8 0 R /ActualText (a) /Alt (b) /E (c) /K [11 0 R] >>",
		// 11: Span
		"<< /Type /StructElem /S /Span /P 7 0 R >>",
	})
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	results, err := Run(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]rule.Result{}
	for _, r := range results {
		byID[r.RuleID] = r
	}
	for _, id := range []string{
		"actualtext-declares-language",
		"alternative-text-declares-language",
		"expansion-text-declares-language",
	} {
		r, ok := byID[id]
		if !ok {
			t.Fatalf("missing rule %s", id)
		}
		if r.Outcome == rule.OutcomeError {
			t.Fatalf("%s returned OutcomeError (findings=%+v)", id, r.Findings)
		}
		if r.Outcome != rule.OutcomeUndecided {
			t.Fatalf("%s outcome = %s, want undecided (findings=%+v)", id, r.Outcome, r.Findings)
		}
		for _, f := range r.Findings {
			if f.Code == "rule-result-invalid" {
				t.Fatalf("%s emitted rule-result-invalid: %+v", id, f)
			}
		}
	}
}

// TestContentLanguageTreeGapDeduplication ensures that multiple Loses gaps with
// the same reason on the same structure element are deduplicated cleanly and
// never produce duplicate finding IDs.
func TestContentLanguageTreeGapDeduplication(t *testing.T) {
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 6 0 R /Lang (en) >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		pdftest.Stream("", "BT /F1 12 Tf (hi) Tj ET"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		// 6: StructTreeRoot /K [Private(7), P(8)]
		"<< /Type /StructTreeRoot /K [7 0 R 8 0 R] >>",
		// 7: Private /K [Span1(9), Span2(10)]
		"<< /Type /StructElem /S /Private /P 6 0 R /K [9 0 R 10 0 R] >>",
		// 8: P /K [Span1(9), Span2(10)] -> two Loses kid-shared gaps on the same P
		"<< /Type /StructElem /S /P /P 6 0 R /K [9 0 R 10 0 R] >>",
		"<< /Type /StructElem /S /Span /P 7 0 R >>",
		"<< /Type /StructElem /S /Span /P 7 0 R >>",
	})
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	results, err := Run(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]rule.Result{}
	for _, r := range results {
		byID[r.RuleID] = r
	}
	for _, id := range []string{
		"actualtext-declares-language",
		"alternative-text-declares-language",
		"expansion-text-declares-language",
	} {
		r := byID[id]
		if r.Outcome != rule.OutcomeUndecided {
			t.Fatalf("%s outcome = %s, want undecided (findings=%+v)", id, r.Outcome, r.Findings)
		}
		for _, f := range r.Findings {
			if f.Code == "rule-result-invalid" {
				t.Fatalf("%s emitted rule-result-invalid: %+v", id, f)
			}
		}
	}
}

// buildFormDAGPDF constructs a 2-way Form XObject DAG of depth n where each
// form F_i invokes F_{i+1} twice and the leaf form runs leafContent.
func buildFormDAGPDF(n int, leafContent string) []byte {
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

func TestContentLanguageFormDAGBoundedAndNoOverflow(t *testing.T) {
	t.Run("text DAG N=64 saturates without overflow or rule-result-invalid", func(t *testing.T) {
		doc, err := facts.Open(t.Context(), buildFormDAGPDF(63, "BT /Fn 12 Tf (x) Tj ET"))
		if err != nil {
			t.Fatal(err)
		}
		results, err := Run(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range results {
			if r.RuleID != "text-runs-declare-their-language" {
				continue
			}
			if r.Outcome != rule.OutcomeFail {
				t.Fatalf("outcome = %s, want fail (findings=%+v)", r.Outcome, r.Findings)
			}
			if r.Counts.Failed != facts.MaxContentLangCount {
				t.Fatalf("Counts.Failed = %d, want MaxContentLangCount (%d)", r.Counts.Failed, facts.MaxContentLangCount)
			}
			if len(r.Findings) != 1 {
				t.Fatalf("len(Findings) = %d, want 1", len(r.Findings))
			}
			for _, f := range r.Findings {
				if f.Code == "rule-result-invalid" {
					t.Fatalf("emitted rule-result-invalid: %+v", f)
				}
			}
			return
		}
		t.Fatal("missing text-runs-declare-their-language")
	})

	t.Run("Span Alt DAG N=26 bounded memory and single deduplicated finding", func(t *testing.T) {
		doc, err := facts.Open(t.Context(), buildFormDAGPDF(26, "/Span << /Alt (d) >> BDC EMC"))
		if err != nil {
			t.Fatal(err)
		}
		results, err := Run(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range results {
			if r.RuleID != "alternative-text-declares-language" {
				continue
			}
			if r.Outcome != rule.OutcomeFail {
				t.Fatalf("outcome = %s, want fail (findings=%+v)", r.Outcome, r.Findings)
			}
			if r.Counts.Failed != 1<<26 {
				t.Fatalf("Counts.Failed = %d, want %d", r.Counts.Failed, 1<<26)
			}
			if len(r.Findings) != 1 {
				t.Fatalf("len(Findings) = %d, want 1", len(r.Findings))
			}
			return
		}
		t.Fatal("missing alternative-text-declares-language")
	})

	t.Run("Span Alt DAG N=63 saturates without overflow or rule-result-invalid", func(t *testing.T) {
		doc, err := facts.Open(t.Context(), buildFormDAGPDF(63, "/Span << /Alt (d) >> BDC EMC"))
		if err != nil {
			t.Fatal(err)
		}
		results, err := Run(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range results {
			if r.RuleID != "alternative-text-declares-language" {
				continue
			}
			if r.Outcome != rule.OutcomeFail {
				t.Fatalf("outcome = %s, want fail (findings=%+v)", r.Outcome, r.Findings)
			}
			if r.Counts.Failed != facts.MaxContentLangCount {
				t.Fatalf("Counts.Failed = %d, want MaxContentLangCount (%d)", r.Counts.Failed, facts.MaxContentLangCount)
			}
			if len(r.Findings) != 1 {
				t.Fatalf("len(Findings) = %d, want 1", len(r.Findings))
			}
			return
		}
		t.Fatal("missing alternative-text-declares-language")
	})
}

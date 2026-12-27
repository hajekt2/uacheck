package text

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

type langDoc struct {
	catalog string
	page    string
	element string
	kids    string
	page0   string
	tree    string
	content string
	extra   []string // objects starting at 10
}

func (d langDoc) bytes() []byte {
	if d.page0 == "" {
		d.page0 = "6 0 R"
	}
	return pdftest.Serialize(append([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 5 0 R /MarkInfo << /Marked true >> " + d.catalog + " >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /StructParents 0 /Contents 4 0 R /Resources << /Font << /F1 9 0 R >> /XObject << /X1 8 0 R >> " + d.page + " >> >>",
		pdftest.Stream("", d.content),
		"<< /Type /StructTreeRoot /K [6 0 R " + d.kids + "] /ParentTree 7 0 R >>",
		"<< /Type /StructElem /S /P /P 5 0 R /Pg 3 0 R /K 0 " + d.element + " >>",
		"<< /Nums [0 [" + d.page0 + "] " + d.tree + "] >>",
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 200 200] /Resources << /Font << /F1 9 0 R >> >>", "BT /F1 12 Tf (inside) Tj ET"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
	}, d.extra...))
}

func runAllLangRules(t *testing.T, data []byte) map[string]rule.Result {
	t.Helper()
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	funcs := map[string]func(context.Context, *facts.Document) (rule.Result, error){
		"text-runs-declare-their-language":   TextRunsLanguage,
		"actualtext-declares-language":       ActualTextLanguage,
		"alternative-text-declares-language": AlternativeTextLanguage,
		"expansion-text-declares-language":   ExpansionTextLanguage,
	}
	out := make(map[string]rule.Result, len(funcs))
	for id, fn := range funcs {
		res, err := fn(t.Context(), doc)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if err := res.Complete(t.Context()); err != nil {
			t.Fatalf("%s: Complete failed: %v\nresult=%+v", id, err, res)
		}
		out[id] = res
	}
	return out
}

func TestTextWithoutAnyLanguageFailsAndCatalogLangPasses(t *testing.T) {
	const drawn = "/P << /MCID 0 >> BDC BT /F1 12 Tf 20 100 Td (text) Tj ET EMC"
	const empty = "/P << /MCID 0 >> BDC EMC"
	span := func(entry string) string {
		return "/P << /MCID 0 >> BDC /Span << " + entry + " >> BDC EMC EMC"
	}
	cases := []struct {
		name   string
		ruleID string
		doc    langDoc
	}{
		{"tagged page text", "text-runs-declare-their-language", langDoc{content: drawn}},
		{"untagged page text", "text-runs-declare-their-language", langDoc{content: "BT /F1 12 Tf (text) Tj ET"}},
		{"artifact text", "text-runs-declare-their-language", langDoc{content: "/Artifact BMC BT /F1 12 Tf (header) Tj ET EMC"}},
		{"text in a form XObject", "text-runs-declare-their-language", langDoc{content: "/P << /MCID 0 >> BDC /X1 Do EMC"}},
		{"ActualText of an element", "actualtext-declares-language", langDoc{content: drawn, element: "/ActualText (text)"}},
		{"empty ActualText of an element", "actualtext-declares-language", langDoc{content: drawn, element: "/ActualText ()"}},
		{"Alt of an element", "alternative-text-declares-language", langDoc{content: empty, element: "/Alt (text)"}},
		{"empty Alt of an element", "alternative-text-declares-language", langDoc{content: empty, element: "/Alt ()"}},
		{"E of an element", "expansion-text-declares-language", langDoc{content: empty, element: "/E (text)"}},
		{"empty E of an element", "expansion-text-declares-language", langDoc{content: empty, element: "/E ()"}},
		{"ActualText of a Span", "actualtext-declares-language", langDoc{content: span("/ActualText (text)")}},
		{"Alt of a Span", "alternative-text-declares-language", langDoc{content: span("/Alt (text)")}},
		{"E of a Span", "expansion-text-declares-language", langDoc{content: span("/E (text)")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := runAllLangRules(t, tc.doc.bytes())
			r := got[tc.ruleID]
			if r.Outcome != rule.OutcomeFail || r.Counts.Failed != 1 {
				t.Errorf("no language: %s = %s %+v, want fail(1)", tc.ruleID, r.Outcome, r.Counts)
			}
			tc.doc.catalog = "/Lang (en)"
			got = runAllLangRules(t, tc.doc.bytes())
			r = got[tc.ruleID]
			if r.Outcome != rule.OutcomePass || r.Counts.Passed != 1 {
				t.Errorf("catalog Lang: %s = %s %+v, want pass(1)", tc.ruleID, r.Outcome, r.Counts)
			}
		})
	}
}

func TestEmptyLangBlocksInheritance(t *testing.T) {
	const drawn = "/P << /MCID 0 >> BDC BT /F1 12 Tf (text) Tj ET EMC"
	// Element /Lang () blocks Catalog /Lang (en).
	got := runAllLangRules(t, langDoc{catalog: "/Lang (en)", element: "/Lang () /Alt (a) /ActualText (b) /E (c)", content: drawn}.bytes())
	for _, id := range []string{"actualtext-declares-language", "alternative-text-declares-language", "expansion-text-declares-language"} {
		if r := got[id]; r.Outcome != rule.OutcomeFail || r.Findings[0].Code != "language-empty" {
			t.Errorf("%s: got %s %+v, want fail language-empty", id, r.Outcome, r.Findings)
		}
	}
	// Page text is excused by element's ActualText (b).
	if r := got["text-runs-declare-their-language"]; r.Outcome != rule.OutcomeNotApplicable {
		t.Errorf("text excused by ActualText: got %s %+v, want not_applicable", r.Outcome, r.Counts)
	}

	// Span /Lang (   ) blocks Catalog /Lang (en) for text inside it, but not after EMC.
	got = runAllLangRules(t, langDoc{
		catalog: "/Lang (en)",
		content: "/P << /MCID 0 >> BDC /Span << /Lang (   ) >> BDC BT /F1 12 Tf (x) Tj ET EMC BT /F1 12 Tf (y) Tj ET EMC",
	}.bytes())
	r := got["text-runs-declare-their-language"]
	if r.Outcome != rule.OutcomeFail || r.Counts.Passed != 1 || r.Counts.Failed != 1 || r.Findings[0].Code != "language-empty" {
		t.Fatalf("Span blank Lang: got %s %+v %+v", r.Outcome, r.Counts, r.Findings)
	}

	// Inner Span /Lang (fr) overrides outer element /Lang ().
	got = runAllLangRules(t, langDoc{
		catalog: "/Lang (en)",
		element: "/Lang ()",
		content: "/P << /MCID 0 >> BDC /Span << /Lang (fr) >> BDC BT /F1 12 Tf (x) Tj ET EMC EMC",
	}.bytes())
	if r := got["text-runs-declare-their-language"]; r.Outcome != rule.OutcomePass || r.Counts.Passed != 1 {
		t.Fatalf("inner override: got %s %+v", r.Outcome, r.Counts)
	}
}

func TestActualTextExcusalMatrix(t *testing.T) {
	// Outer element has ActualText; child element has ActualText, Alt, and E.
	// Child's ActualText and Alt are excused; child's E is NOT excused.
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 5 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /StructParents 0 /Contents 4 0 R /Resources << /Font << /F1 9 0 R >> >> >>",
		pdftest.Stream("", "/P << /MCID 0 >> BDC BT /F1 12 Tf (x) Tj ET EMC"),
		"<< /Type /StructTreeRoot /K [6 0 R] /ParentTree 7 0 R >>",
		"<< /Type /StructElem /S /Div /P 5 0 R /ActualText (outer) /K [8 0 R] >>",
		"<< /Nums [0 [8 0 R]] >>",
		"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 0 /ActualText (inner) /Alt (inner alt) /E (inner exp) >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
	})
	got := runAllLangRules(t, data)
	if r := got["text-runs-declare-their-language"]; r.Outcome != rule.OutcomeNotApplicable {
		t.Errorf("text runs: got %s %+v, want not_applicable", r.Outcome, r.Counts)
	}
	if r := got["actualtext-declares-language"]; r.Outcome != rule.OutcomeFail || r.Counts.Failed != 1 {
		t.Errorf("actualtext: got %s %+v, want fail(1) for outer only", r.Outcome, r.Counts)
	}
	if r := got["alternative-text-declares-language"]; r.Outcome != rule.OutcomeNotApplicable {
		t.Errorf("alt: got %s %+v, want not_applicable (excused by outer ActualText)", r.Outcome, r.Counts)
	}
	if r := got["expansion-text-declares-language"]; r.Outcome != rule.OutcomeFail || r.Counts.Failed != 1 {
		t.Errorf("expansion: got %s %+v, want fail(1) (never excused by ActualText)", r.Outcome, r.Counts)
	}

	// Sibling ActualText, Alt, and E on the SAME Span all fail (self ActualText does not excuse self Alt).
	got = runAllLangRules(t, langDoc{
		content: "/Span << /ActualText (a) /Alt (b) /E (c) >> BDC BT /F1 12 Tf (x) Tj ET EMC",
	}.bytes())
	if r := got["text-runs-declare-their-language"]; r.Outcome != rule.OutcomeNotApplicable {
		t.Errorf("text inside Span ActualText: got %s, want not_applicable", r.Outcome)
	}
	for _, id := range []string{"actualtext-declares-language", "alternative-text-declares-language", "expansion-text-declares-language"} {
		if r := got[id]; r.Outcome != rule.OutcomeFail || r.Counts.Failed != 1 {
			t.Errorf("%s on same Span: got %s %+v, want fail(1)", id, r.Outcome, r.Counts)
		}
	}
}

func TestUnreachedAndPrivateActualTextExcusesNothing(t *testing.T) {
	const drawn = "/P << /MCID 0 >> BDC BT /F1 12 Tf 20 100 Td (text) Tj ET EMC"
	paragraph := "<< /Type /StructElem /S /P /P 5 0 R /Pg 3 0 R /K 0 /ActualText (other) >>"
	inner := "<< /Type /StructElem /S /Span /P 11 0 R /Pg 3 0 R /K 0 >>"
	private := "<< /Type /StructElem /S /Private /P 5 0 R /K 10 0 R >>"
	cases := []struct {
		name   string
		ruleID string
		doc    langDoc
		kid    string
	}{
		{"page text, unreached", "text-runs-declare-their-language", langDoc{content: drawn, page0: "10 0 R", extra: []string{paragraph}}, "10 0 R"},
		{"page text, unreached parent", "text-runs-declare-their-language", langDoc{content: drawn, page0: "10 0 R", extra: []string{inner, paragraph}}, "11 0 R"},
		{"page text, below Private", "text-runs-declare-their-language", langDoc{content: drawn, page0: "10 0 R", kids: "11 0 R", extra: []string{paragraph, private}}, "10 0 R"},
		{"page text, direct element", "text-runs-declare-their-language", langDoc{content: drawn, page0: paragraph}, ""},
		{"Alt of Span, unreached", "alternative-text-declares-language", langDoc{content: "/P << /MCID 0 >> BDC /Span << /Alt (text) >> BDC EMC EMC", page0: "10 0 R", extra: []string{paragraph}}, "10 0 R"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := runAllLangRules(t, tc.doc.bytes())
			if r := got[tc.ruleID]; r.Outcome != rule.OutcomeFail || r.Counts.Failed == 0 {
				t.Errorf("unreached: %s = %s %+v, want fail", tc.ruleID, r.Outcome, r.Counts)
			}
			if r := got["actualtext-declares-language"]; r.Outcome != rule.OutcomeNotApplicable {
				t.Errorf("unreached: actualtext = %s %+v, want not_applicable", r.Outcome, r.Counts)
			}
			if tc.kid == "" {
				return
			}
			// Once reached from root, ActualText fails and excuses the inner content.
			tc.doc.kids = tc.kid
			got = runAllLangRules(t, tc.doc.bytes())
			if r := got["actualtext-declares-language"]; r.Outcome != rule.OutcomeFail || r.Counts.Failed != 1 {
				t.Errorf("reached: actualtext = %s %+v, want fail(1)", r.Outcome, r.Counts)
			}
			if r := got[tc.ruleID]; r.Outcome == rule.OutcomeFail {
				t.Errorf("reached: %s = %s %+v, want excused", tc.ruleID, r.Outcome, r.Counts)
			}
		})
	}
}

func TestIncompleteStructureWalkReturnsUndecidedForActualTextExcusal(t *testing.T) {
	// Damaged PDF with an unresolved reference 99 0 R in StructTreeRoot /K so the
	// tree walk has a Loses gap, while ParentTree links MCID 0 to 10 0 R carrying ActualText.
	raw := langDoc{
		content: "/P << /MCID 0 >> BDC BT /F1 12 Tf 20 100 Td (text) Tj ET EMC",
		page0:   "10 0 R",
		kids:    "99 0 R",
		extra:   []string{"<< /Type /StructElem /S /P /P 5 0 R /Pg 3 0 R /K 0 /ActualText (other) >>"},
	}.bytes()
	// Shift xref offsets by adding a comment after header so 99 0 R is not proven undefined.
	damaged := bytes.Replace(raw, []byte("%PDF-1.7\n"), []byte("%PDF-1.7\n%pad\n"), 1)
	got := runAllLangRules(t, damaged)
	if r := got["actualtext-declares-language"]; r.Outcome != rule.OutcomeUndecided {
		t.Errorf("actualtext with Loses gap: got %s %+v, want undecided", r.Outcome, r.Findings)
	}
	if r := got["text-runs-declare-their-language"]; r.Outcome != rule.OutcomeUndecided {
		t.Errorf("text runs with uncertain ActualText reachability: got %s %+v, want undecided", r.Outcome, r.Findings)
	}
}

func TestUnknownValuesAndMalformedEntriesAreUndecided(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    map[string]rule.Outcome
	}{
		{
			name:    "non-string ActualText on Span",
			content: "/Span << /ActualText 5 >> BDC BT /F1 12 Tf (x) Tj ET EMC",
			want: map[string]rule.Outcome{
				"actualtext-declares-language":     rule.OutcomeUndecided,
				"text-runs-declare-their-language": rule.OutcomeUndecided,
			},
		},
		{
			name:    "odd UTF-16 Lang on Span",
			content: "/Span << /Lang <FEFF00> >> BDC BT /F1 12 Tf (x) Tj ET EMC",
			want: map[string]rule.Outcome{
				"text-runs-declare-their-language": rule.OutcomeUndecided,
			},
		},
		{
			name:    "non-string Lang on Span",
			content: "/Span << /Lang 5 >> BDC BT /F1 12 Tf (x) Tj ET EMC",
			want: map[string]rule.Outcome{
				"text-runs-declare-their-language": rule.OutcomeUndecided,
			},
		},
		{
			name:    "non-string Alt and E on Span",
			content: "/Span << /Alt 5 /E 5 >> BDC EMC",
			want: map[string]rule.Outcome{
				"alternative-text-declares-language": rule.OutcomeUndecided,
				"expansion-text-declares-language":   rule.OutcomeUndecided,
			},
		},
		{
			name:    "missing Properties resource",
			content: "/Span /Missing BDC BT /F1 12 Tf (x) Tj ET EMC",
			want: map[string]rule.Outcome{
				"text-runs-declare-their-language":   rule.OutcomeUndecided,
				"actualtext-declares-language":       rule.OutcomeUndecided,
				"alternative-text-declares-language": rule.OutcomeUndecided,
				"expansion-text-declares-language":   rule.OutcomeUndecided,
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := runAllLangRules(t, langDoc{content: tc.content}.bytes())
			for id, wantOutcome := range tc.want {
				if got[id].Outcome != wantOutcome {
					t.Errorf("%s: got %s %+v, want %s", id, got[id].Outcome, got[id].Findings, wantOutcome)
				}
			}
		})
	}
}

func TestFailBeatsUndecidedAcrossPages(t *testing.T) {
	// Page 1 has failing text and failing ActualText/Alt/E; page 2 has invalid operator "foo".
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 5 0 R /Resources << /Font << /F1 7 0 R >> >> >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 6 0 R /Resources << /Font << /F1 7 0 R >> >> >>",
		pdftest.Stream("", "BT /F1 12 Tf (x) Tj ET /Span << /ActualText (a) /Alt (b) /E (c) >> BDC EMC"),
		pdftest.Stream("", "foo"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
	})
	got := runAllLangRules(t, data)
	for _, id := range []string{
		"text-runs-declare-their-language",
		"actualtext-declares-language",
		"alternative-text-declares-language",
		"expansion-text-declares-language",
	} {
		r := got[id]
		if r.Outcome != rule.OutcomeFail || r.Counts.Failed != 1 {
			t.Errorf("%s: got %s %+v, want fail(1) beside invalid page 2", id, r.Outcome, r.Counts)
		}
		// Must also carry the undecided finding for page 2.
		hasUndecidedPage2 := false
		for _, f := range r.Findings {
			if f.Outcome == rule.OutcomeUndecided && f.Location.Page == 2 {
				hasUndecidedPage2 = true
			}
		}
		if !hasUndecidedPage2 {
			t.Errorf("%s: expected undecided finding for page 2 in %+v", id, r.Findings)
		}
	}
}

func TestEmptyTextStringsIgnored(t *testing.T) {
	got := runAllLangRules(t, langDoc{
		content: "BT /F1 12 Tf () Tj [() 120 ()] TJ ET",
	}.bytes())
	if r := got["text-runs-declare-their-language"]; r.Outcome != rule.OutcomeNotApplicable || r.Counts != (rule.Counts{}) {
		t.Fatalf("empty text strings: got %s %+v, want not_applicable", r.Outcome, r.Counts)
	}
}

func TestRulesNilDocAndCanceledContext(t *testing.T) {
	funcs := []func(context.Context, *facts.Document) (rule.Result, error){
		TextRunsLanguage, ActualTextLanguage, AlternativeTextLanguage, ExpansionTextLanguage,
	}
	for _, fn := range funcs {
		res, err := fn(t.Context(), nil)
		if err != nil {
			t.Fatalf("nil doc returned err: %v", err)
		}
		if err := res.Complete(t.Context()); err != nil {
			t.Fatalf("nil doc Complete failed: %v", err)
		}
		if res.Outcome != rule.OutcomeUndecided {
			t.Fatalf("nil doc outcome = %s, want undecided", res.Outcome)
		}
		canceled, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := fn(canceled, nil); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled ctx: got %v, want context.Canceled", err)
		}
	}
}

func TestNoRawPDFTextInMessagesOrFacts(t *testing.T) {
	const secret = "SuperSecretStringXYZ"
	data := langDoc{
		element: fmt.Sprintf("/Alt (%s) /E (%s)", secret, secret),
		content: fmt.Sprintf("/P << /MCID 0 >> BDC BT /F1 12 Tf (%s) Tj ET EMC /Span << /ActualText (%s) >> BDC EMC", secret, secret),
	}.bytes()
	got := runAllLangRules(t, data)
	for id, res := range got {
		for _, f := range res.Findings {
			if strings.Contains(f.Message, secret) {
				t.Errorf("%s: message leaked raw text: %q", id, f.Message)
			}
			if strings.Contains(fmt.Sprintf("%+v", f.Facts), secret) {
				t.Errorf("%s: facts leaked raw text: %+v", id, f.Facts)
			}
		}
	}
}

func TestEmptyPathPaintAndStrayPathOpsDoNotHideDownstreamText(t *testing.T) {
	cases := []struct {
		name    string
		content string
	}{
		{"artifact fill then stroke", "/Artifact BMC 0 0 1 1 re f s EMC BT /F1 12 Tf (x) Tj ET"},
		{"re f h", "0 0 1 1 re f h BT /F1 12 Tf (x) Tj ET"},
		{"stray W and W* on page", "W W* S f B b BT /F1 12 Tf (x) Tj ET"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := runAllLangRules(t, langDoc{content: tc.content}.bytes())
			r := got["text-runs-declare-their-language"]
			if r.Outcome != rule.OutcomeFail || r.Counts.Failed != 1 {
				t.Fatalf("no lang: got %s %+v %+v, want fail(1)", r.Outcome, r.Counts, r.Findings)
			}
			got = runAllLangRules(t, langDoc{catalog: "/Lang (en)", content: tc.content}.bytes())
			r = got["text-runs-declare-their-language"]
			if r.Outcome != rule.OutcomePass || r.Counts.Passed != 1 {
				t.Fatalf("with lang: got %s %+v %+v, want pass(1)", r.Outcome, r.Counts, r.Findings)
			}
		})
	}
}

func TestInterleavedMarkedContentAndTextObjects(t *testing.T) {
	cases := []struct {
		name    string
		content string
	}{
		{"BDC before BT, EMC before ET", "/P << /MCID 0 >> BDC BT /F1 12 Tf (x) Tj EMC ET"},
		{"BT before BDC, ET before EMC", "BT /P << /MCID 0 >> BDC /F1 12 Tf (x) Tj ET EMC"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := runAllLangRules(t, langDoc{content: tc.content}.bytes())
			r := got["text-runs-declare-their-language"]
			if r.Outcome != rule.OutcomeFail || r.Counts.Failed != 1 {
				t.Fatalf("no lang: got %s %+v %+v, want fail(1)", r.Outcome, r.Counts, r.Findings)
			}
			got = runAllLangRules(t, langDoc{catalog: "/Lang (en)", content: tc.content}.bytes())
			r = got["text-runs-declare-their-language"]
			if r.Outcome != rule.OutcomePass || r.Counts.Passed != 1 {
				t.Fatalf("with lang: got %s %+v %+v, want pass(1)", r.Outcome, r.Counts, r.Findings)
			}
		})
	}
}

func TestOrphanParentTreeEntryWithoutPIsUnassociated(t *testing.T) {
	// Orphaned StructElem in ParentTree (no /P): cannot supply /Lang or excuse
	// text with /ActualText, and falls back to Catalog /Lang when present.
	mk := func(catalog string) []byte {
		return pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 6 0 R " + catalog + " >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /StructParents 0 /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
			pdftest.Stream("", "/Artifact << /MCID 0 >> BDC BT /F1 12 Tf (x) Tj ET EMC"),
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
			"<< /Type /StructTreeRoot /K [] /ParentTree 7 0 R >>",
			"<< /Nums [0 [8 0 R]] >>",
			"<< /Type /StructElem /S /Artifact /Lang (en) /ActualText (ignored) >>",
		})
	}
	// Without Catalog /Lang, the detached dict's /Lang and /ActualText must NOT pass or excuse.
	got := runAllLangRules(t, mk(""))
	if r := got["text-runs-declare-their-language"]; r.Outcome != rule.OutcomeFail || r.Counts.Failed != 1 {
		t.Fatalf("orphan without catalog lang: got %s %+v %+v, want fail(1)", r.Outcome, r.Counts, r.Findings)
	}
	// With Catalog /Lang, content falls back cleanly and passes (never undecided).
	got = runAllLangRules(t, mk("/Lang (en)"))
	if r := got["text-runs-declare-their-language"]; r.Outcome != rule.OutcomePass || r.Counts.Passed != 1 {
		t.Fatalf("orphan with catalog lang: got %s %+v %+v, want pass(1)", r.Outcome, r.Counts, r.Findings)
	}
}

func TestTrailingNulInSingleByteLang(t *testing.T) {
	// Real PDF producers occasionally emit C-style NUL-terminated /Lang strings
	// such as (EN-US\000). Presence check treats non-blank strings as declared,
	// while a NUL-only /Lang (\000) counts as empty and blocks outer inheritance.
	got := runAllLangRules(t, langDoc{
		element: "/Lang <454E2D555300>",
		content: "/P << /MCID 0 >> BDC BT /F1 12 Tf (x) Tj ET EMC",
	}.bytes())
	if r := got["text-runs-declare-their-language"]; r.Outcome != rule.OutcomePass || r.Counts.Passed != 1 {
		t.Fatalf("EN-US\\x00: got %s %+v %+v, want pass(1)", r.Outcome, r.Counts, r.Findings)
	}
	got = runAllLangRules(t, langDoc{
		catalog: "/Lang (en)",
		element: "/Lang <00>",
		content: "/P << /MCID 0 >> BDC BT /F1 12 Tf (x) Tj ET EMC",
	}.bytes())
	if r := got["text-runs-declare-their-language"]; r.Outcome != rule.OutcomeFail || r.Counts.Failed != 1 {
		t.Fatalf("NUL-only /Lang: got %s %+v %+v, want fail(1)", r.Outcome, r.Counts, r.Findings)
	}
}

func TestFormXObjectTransitivePageResources(t *testing.T) {
	// F1 has its own /Resources referencing F2, while F2 omits /Resources and
	// reads /Properties from the calling page. Page 1 provides /MC0 << /Lang (en) >>;
	// Page 2 varies /Properties so F1 must NOT replay Page 1's cached summary on Page 2.
	mk := func(catalog, page2Res string) []byte {
		return pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R " + catalog + " >>",
			"<< /Type /Pages /Kids [3 0 R 6 0 R] /Count 2 >>",
			// 3: Page 1
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /XObject << /F1 8 0 R >> /Font << /Fn 5 0 R >> /Properties << /MC0 << /Lang (en) >> >> >> >>",
			pdftest.Stream("", "/F1 Do"),
			// 5: Font
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
			// 6: Page 2
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 7 0 R /Resources << /XObject << /F1 8 0 R >> /Font << /Fn 5 0 R >> " + page2Res + " >> >>",
			pdftest.Stream("", "/F1 Do"),
			// 8: F1 with own /Resources pointing to F2
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /XObject << /F2 9 0 R >> >>", "/F2 Do"),
			// 9: F2 with NO /Resources -> inherits page /Resources /Properties
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100]", "/Span /MC0 BDC BT /Fn 12 Tf (hi) Tj ET EMC"),
		})
	}

	t.Run("page2 empty MC0 fails without catalog lang", func(t *testing.T) {
		got := runAllLangRules(t, mk("", "/Properties << /MC0 << >> >>"))
		r := got["text-runs-declare-their-language"]
		if r.Outcome != rule.OutcomeFail || r.Counts.Passed != 1 || r.Counts.Failed != 1 {
			t.Fatalf("got %s %+v %+v, want fail(passed=1, failed=1)", r.Outcome, r.Counts, r.Findings)
		}
	})

	t.Run("page2 empty Lang shadows catalog lang", func(t *testing.T) {
		got := runAllLangRules(t, mk("/Lang (en)", "/Properties << /MC0 << /Lang () >> >>"))
		r := got["text-runs-declare-their-language"]
		if r.Outcome != rule.OutcomeFail || r.Counts.Passed != 1 || r.Counts.Failed != 1 {
			t.Fatalf("got %s %+v %+v, want fail(passed=1, failed=1)", r.Outcome, r.Counts, r.Findings)
		}
	})

	t.Run("page2 missing Properties is undecided", func(t *testing.T) {
		got := runAllLangRules(t, mk("/Lang (en)", ""))
		r := got["text-runs-declare-their-language"]
		if r.Outcome != rule.OutcomeUndecided {
			t.Fatalf("got %s %+v %+v, want undecided", r.Outcome, r.Counts, r.Findings)
		}
	})
}

func TestEmptyActualTextDoesNotExcuse(t *testing.T) {
	t.Run("struct elem empty ActualText fails both ActualText and text runs", func(t *testing.T) {
		got := runAllLangRules(t, langDoc{
			element: "/ActualText ()",
			content: "/P << /MCID 0 >> BDC BT /F1 12 Tf (Hello) Tj ET EMC",
		}.bytes())
		if r := got["actualtext-declares-language"]; r.Outcome != rule.OutcomeFail || r.Counts.Failed != 1 {
			t.Fatalf("actualtext: got %s %+v, want fail(1)", r.Outcome, r.Counts)
		}
		if r := got["text-runs-declare-their-language"]; r.Outcome != rule.OutcomeFail || r.Counts.Failed != 1 {
			t.Fatalf("text-runs: got %s %+v, want fail(1)", r.Outcome, r.Counts)
		}
	})

	t.Run("Span empty ActualText () fails both ActualText and text runs", func(t *testing.T) {
		got := runAllLangRules(t, langDoc{
			content: "/Span << /ActualText () >> BDC BT /F1 12 Tf (Hello) Tj ET EMC",
		}.bytes())
		if r := got["actualtext-declares-language"]; r.Outcome != rule.OutcomeFail || r.Counts.Failed != 1 {
			t.Fatalf("actualtext: got %s %+v, want fail(1)", r.Outcome, r.Counts)
		}
		if r := got["text-runs-declare-their-language"]; r.Outcome != rule.OutcomeFail || r.Counts.Failed != 1 {
			t.Fatalf("text-runs: got %s %+v, want fail(1)", r.Outcome, r.Counts)
		}
	})

	t.Run("Span empty UTF-16BE BOM ActualText <FEFF> fails both", func(t *testing.T) {
		got := runAllLangRules(t, langDoc{
			content: "/Span << /ActualText <FEFF> >> BDC BT /F1 12 Tf (Hello) Tj ET EMC",
		}.bytes())
		if r := got["actualtext-declares-language"]; r.Outcome != rule.OutcomeFail || r.Counts.Failed != 1 {
			t.Fatalf("actualtext: got %s %+v, want fail(1)", r.Outcome, r.Counts)
		}
		if r := got["text-runs-declare-their-language"]; r.Outcome != rule.OutcomeFail || r.Counts.Failed != 1 {
			t.Fatalf("text-runs: got %s %+v, want fail(1)", r.Outcome, r.Counts)
		}
	})

	t.Run("Document empty ActualText does not excuse child empty Lang Alt, inner ActualText, or text", func(t *testing.T) {
		data := pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 6 0 R /Lang (en) >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /StructParents 0 /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
			pdftest.Stream("", "/P << /MCID 0 >> BDC BT /F1 12 Tf (Hello) Tj ET EMC"),
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
			"<< /Type /StructTreeRoot /K [7 0 R] /ParentTree 9 0 R >>",
			"<< /Type /StructElem /S /Document /P 6 0 R /ActualText () /K [8 0 R] >>",
			"<< /Type /StructElem /S /P /P 7 0 R /Lang () /Alt (desc) /ActualText (inner) /K [0] >>",
			"<< /Nums [0 [8 0 R]] >>",
		})
		got := runAllLangRules(t, data)
		// Document's /ActualText () passes via catalog /Lang (en), while child P's
		// /ActualText (inner) is NOT excused by empty outer /ActualText () -> fails!
		if r := got["actualtext-declares-language"]; r.Outcome != rule.OutcomeFail || r.Counts.Passed != 1 || r.Counts.Failed != 1 {
			t.Fatalf("actualtext: got %s %+v %+v, want fail(passed=1, failed=1)", r.Outcome, r.Counts, r.Findings)
		}
		if r := got["alternative-text-declares-language"]; r.Outcome != rule.OutcomeFail || r.Counts.Failed != 1 {
			t.Fatalf("alt: got %s %+v %+v, want fail(1)", r.Outcome, r.Counts, r.Findings)
		}
		// Child P has non-empty /ActualText (inner), which excuses its own text.
		// Verify without child /ActualText that text ALSO fails!
		data2 := pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 6 0 R /Lang (en) >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /StructParents 0 /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
			pdftest.Stream("", "/P << /MCID 0 >> BDC BT /F1 12 Tf (Hello) Tj ET EMC"),
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
			"<< /Type /StructTreeRoot /K [7 0 R] /ParentTree 9 0 R >>",
			"<< /Type /StructElem /S /Document /P 6 0 R /ActualText () /K [8 0 R] >>",
			"<< /Type /StructElem /S /P /P 7 0 R /Lang () /Alt (desc) /K [0] >>",
			"<< /Nums [0 [8 0 R]] >>",
		})
		got2 := runAllLangRules(t, data2)
		if r := got2["actualtext-declares-language"]; r.Outcome != rule.OutcomePass || r.Counts.Passed != 1 {
			t.Fatalf("actualtext2: got %s %+v, want pass(1)", r.Outcome, r.Counts)
		}
		if r := got2["alternative-text-declares-language"]; r.Outcome != rule.OutcomeFail || r.Counts.Failed != 1 {
			t.Fatalf("alt2: got %s %+v, want fail(1)", r.Outcome, r.Counts)
		}
		if r := got2["text-runs-declare-their-language"]; r.Outcome != rule.OutcomeFail || r.Counts.Failed != 1 {
			t.Fatalf("text2: got %s %+v, want fail(1)", r.Outcome, r.Counts)
		}
	})
}

func TestSharedElementAmbiguity(t *testing.T) {
	t.Run("shared element with differing parent Lang is undecided for text and Alt", func(t *testing.T) {
		data := pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 6 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /StructParents 0 /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
			pdftest.Stream("", "/P << /MCID 0 >> BDC BT /F1 12 Tf (hi) Tj ET EMC"),
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
			"<< /Type /StructTreeRoot /K [7 0 R 8 0 R] /ParentTree 10 0 R >>",
			"<< /Type /StructElem /S /Div /P 6 0 R /Lang (en) /K [9 0 R] >>",
			"<< /Type /StructElem /S /Div /P 6 0 R /K [9 0 R] >>",
			"<< /Type /StructElem /S /P /P 7 0 R /Alt (desc) /K [0] >>",
			"<< /Nums [0 [9 0 R]] >>",
		})
		got := runAllLangRules(t, data)
		if r := got["text-runs-declare-their-language"]; r.Outcome != rule.OutcomeUndecided {
			t.Fatalf("text-runs: got %s %+v %+v, want undecided", r.Outcome, r.Counts, r.Findings)
		}
		if r := got["alternative-text-declares-language"]; r.Outcome != rule.OutcomeUndecided {
			t.Fatalf("alt: got %s %+v %+v, want undecided", r.Outcome, r.Counts, r.Findings)
		}
	})

	t.Run("shared element with ActualText on only one parent is undecided for Alt and text", func(t *testing.T) {
		data := pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 6 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /StructParents 0 /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
			pdftest.Stream("", "/P << /MCID 0 >> BDC BT /F1 12 Tf (hi) Tj ET EMC"),
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
			"<< /Type /StructTreeRoot /K [7 0 R 8 0 R] /ParentTree 10 0 R >>",
			"<< /Type /StructElem /S /Div /P 6 0 R /Lang (en) /ActualText (outer) /K [9 0 R] >>",
			"<< /Type /StructElem /S /Div /P 6 0 R /K [9 0 R] >>",
			"<< /Type /StructElem /S /P /P 7 0 R /Alt (desc) /K [0] >>",
			"<< /Nums [0 [9 0 R]] >>",
		})
		got := runAllLangRules(t, data)
		if r := got["alternative-text-declares-language"]; r.Outcome != rule.OutcomeUndecided {
			t.Fatalf("alt: got %s %+v %+v, want undecided", r.Outcome, r.Counts, r.Findings)
		}
		if r := got["text-runs-declare-their-language"]; r.Outcome != rule.OutcomeUndecided {
			t.Fatalf("text-runs: got %s %+v %+v, want undecided", r.Outcome, r.Counts, r.Findings)
		}
	})
}

func TestVisitedElementMissingPKeepsOwnLang(t *testing.T) {
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 6 0 R /Lang (en) >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /StructParents 0 /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		pdftest.Stream("", "/P << /MCID 0 >> BDC BT /F1 12 Tf (hi) Tj ET EMC"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		"<< /Type /StructTreeRoot /K [7 0 R] /ParentTree 8 0 R >>",
		// 7: Visited element missing /P, with /Lang () and /Alt (desc)
		"<< /Type /StructElem /S /P /Lang () /Alt (desc) /K [0] >>",
		"<< /Nums [0 [7 0 R]] >>",
	})
	got := runAllLangRules(t, data)
	for _, id := range []string{"alternative-text-declares-language", "text-runs-declare-their-language"} {
		r := got[id]
		if r.Outcome != rule.OutcomeFail || r.Counts.Failed != 1 {
			t.Fatalf("%s: got %s %+v %+v, want fail(1)", id, r.Outcome, r.Counts, r.Findings)
		}
		if len(r.Findings) == 0 || r.Findings[0].Code != "language-empty" {
			t.Fatalf("%s: got findings %+v, want language-empty", id, r.Findings)
		}
	}
}

func TestParentTreeDuplicateNumsKey(t *testing.T) {
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 6 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /StructParents 0 /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		pdftest.Stream("", "/P << /MCID 0 >> BDC BT /F1 12 Tf (hi) Tj ET EMC"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		"<< /Type /StructTreeRoot /K [7 0 R 8 0 R] /ParentTree 9 0 R >>",
		"<< /Type /StructElem /S /P /P 6 0 R /Lang (en) /K [0] >>",
		"<< /Type /StructElem /S /P /P 6 0 R /K [0] >>",
		"<< /Nums [0 [8 0 R] 0 [7 0 R]] >>",
	})
	got := runAllLangRules(t, data)
	if r := got["text-runs-declare-their-language"]; r.Outcome != rule.OutcomeUndecided {
		t.Fatalf("duplicate ParentTree key: got %s %+v %+v, want undecided", r.Outcome, r.Counts, r.Findings)
	}
}

func TestNonSpanMarkedContentAttributesIgnored(t *testing.T) {
	// ISO 32000-1 14.9.3-14.9.5 define marked-content /ActualText, /Alt, and /E
	// specifically on Span sequences, not arbitrary tags like /P or /Artifact.
	got := runAllLangRules(t, langDoc{
		content: "/P << /ActualText (a) /Alt (b) /E (c) >> BDC BT /F1 12 Tf (x) Tj ET EMC",
	}.bytes())
	for _, id := range []string{"actualtext-declares-language", "alternative-text-declares-language", "expansion-text-declares-language"} {
		if r := got[id]; r.Outcome != rule.OutcomeNotApplicable {
			t.Fatalf("%s on non-Span BDC: got %s %+v, want not_applicable", id, r.Outcome, r.Counts)
		}
	}
	if r := got["text-runs-declare-their-language"]; r.Outcome != rule.OutcomeFail || r.Counts.Failed != 1 {
		t.Fatalf("text-runs inside non-Span ActualText: got %s %+v, want fail(1)", r.Outcome, r.Counts)
	}
}

func TestSingleBDCWithMCIDAndAltExcusal(t *testing.T) {
	// Structure element carries /Lang (en) and /ActualText (repl).
	// A Span BDC with BOTH /MCID 0 and /Alt (a) and /Lang () must be excused by
	// the element's /ActualText (matching the nested /P BDC /Span BDC form).
	got := runAllLangRules(t, langDoc{
		element: "/Lang (en) /ActualText (repl)",
		content: "/Span << /MCID 0 /Lang () /Alt (a) >> BDC EMC",
	}.bytes())
	if r := got["alternative-text-declares-language"]; r.Outcome != rule.OutcomeNotApplicable {
		t.Fatalf("Alt excused by element ActualText on same BDC: got %s %+v %+v, want not_applicable", r.Outcome, r.Counts, r.Findings)
	}
	if r := got["actualtext-declares-language"]; r.Outcome != rule.OutcomePass || r.Counts.Passed != 1 {
		t.Fatalf("element ActualText: got %s %+v, want pass(1)", r.Outcome, r.Counts)
	}

	// Same structure element /ActualText (repl) also excuses a Span's inner /ActualText on the same BDC.
	got = runAllLangRules(t, langDoc{
		element: "/Lang (en) /ActualText (repl)",
		content: "/Span << /MCID 0 /Lang () /ActualText (inner) >> BDC EMC",
	}.bytes())
	if r := got["actualtext-declares-language"]; r.Outcome != rule.OutcomePass || r.Counts.Passed != 1 {
		t.Fatalf("inner ActualText excused by element ActualText on same BDC: got %s %+v %+v, want pass(1)", r.Outcome, r.Counts, r.Findings)
	}

	// Negative case: a Span's OWN /ActualText must NOT excuse its own /ActualText or /Alt on the same Span.
	got = runAllLangRules(t, langDoc{
		content: "/Span << /MCID 0 /Lang () /ActualText (self) /Alt (a) >> BDC EMC",
	}.bytes())
	if r := got["actualtext-declares-language"]; r.Outcome != rule.OutcomeFail || r.Counts.Failed != 1 {
		t.Fatalf("Span own ActualText: got %s %+v, want fail(1)", r.Outcome, r.Counts)
	}
	if r := got["alternative-text-declares-language"]; r.Outcome != rule.OutcomeFail || r.Counts.Failed != 1 {
		t.Fatalf("Span own ActualText must not excuse own Alt: got %s %+v, want fail(1)", r.Outcome, r.Counts)
	}
}

func TestFormCacheKeyOuterLangAndOuterAct(t *testing.T) {
	// Same Form XObject invoked under two different outerLang values must not
	// replay the first invocation's pass for the second invocation's empty Lang.
	dataLang := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /XObject << /F 6 0 R >> >> >>",
		pdftest.Stream("", "/Span << /Lang (en) >> BDC /F Do EMC /Span << /Lang () >> BDC /F Do EMC"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /Font << /Fn 5 0 R >> >>", "BT /Fn 12 Tf (hi) Tj ET"),
	})
	got := runAllLangRules(t, dataLang)
	if r := got["text-runs-declare-their-language"]; r.Outcome != rule.OutcomeFail || r.Counts.Passed != 1 || r.Counts.Failed != 1 {
		t.Fatalf("outerLang differentiation: got %s %+v %+v, want fail(passed=1, failed=1)", r.Outcome, r.Counts, r.Findings)
	}

	// Same Form XObject invoked first under outer ActualText (excused), then
	// outside ActualText (must fail) must not replay the excused summary.
	dataAct := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /XObject << /F 6 0 R >> >> >>",
		pdftest.Stream("", "/Span << /Lang (en) /ActualText (repl) >> BDC /F Do EMC /F Do"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /Font << /Fn 5 0 R >> >>", "BT /Fn 12 Tf (hi) Tj ET"),
	})
	got = runAllLangRules(t, dataAct)
	if r := got["text-runs-declare-their-language"]; r.Outcome != rule.OutcomeFail || r.Counts.Failed != 1 {
		t.Fatalf("outerAct differentiation: got %s %+v %+v, want fail(failed=1)", r.Outcome, r.Counts, r.Findings)
	}
}

func TestFormUsedPageResPropagatedOnCacheHit(t *testing.T) {
	// Page 1 invokes F2 directly (caching F2 under pageKey with usedPageRes=true),
	// then invokes F1 (own /Resources -> F2) which HITS F2's pageKey cache.
	// F1 must propagate usedPageRes=true from the cache hit so F1 is NOT cached
	// under pageResKey=0 and Page 2 still evaluates F2 against Page 2's /Properties.
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /Lang (en) >>",
		"<< /Type /Pages /Kids [3 0 R 6 0 R] /Count 2 >>",
		// 3: Page 1 — calls /F2 Do first, then /F1 Do
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /XObject << /F1 8 0 R /F2 9 0 R >> /Font << /Fn 5 0 R >> /Properties << /MC0 << /Lang (en) >> >> >> >>",
		pdftest.Stream("", "/F2 Do /F1 Do"),
		// 5: Font
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		// 6: Page 2 — /MC0 has empty /Lang () shadowing Catalog /Lang (en)
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 7 0 R /Resources << /XObject << /F1 8 0 R >> /Font << /Fn 5 0 R >> /Properties << /MC0 << /Lang () >> >> >> >>",
		pdftest.Stream("", "/F1 Do"),
		// 8: F1 with own /Resources pointing to F2
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /XObject << /F2 9 0 R >> >>", "/F2 Do"),
		// 9: F2 with NO /Resources -> inherits page /Resources /Properties
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100]", "/Span /MC0 BDC BT /Fn 12 Tf (hi) Tj ET EMC"),
	})
	got := runAllLangRules(t, data)
	if r := got["text-runs-declare-their-language"]; r.Outcome != rule.OutcomeFail || r.Counts.Passed != 2 || r.Counts.Failed != 1 {
		t.Fatalf("cache-hit usedPageRes propagation: got %s %+v %+v, want fail(passed=2, failed=1)", r.Outcome, r.Counts, r.Findings)
	}
}

func TestSharedElementExpansionLanguageAmbiguity(t *testing.T) {
	// Tests ListedAgain() language branches in BOTH analyzeStructure and
	// combineChainSteps using /E (which ActualText never excuses).
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 6 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /StructParents 0 /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		pdftest.Stream("", "/Span << /MCID 0 /E (marked-exp) >> BDC BT /F1 12 Tf (hi) Tj ET EMC"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		"<< /Type /StructTreeRoot /K [7 0 R 8 0 R] /ParentTree 10 0 R >>",
		"<< /Type /StructElem /S /Div /P 6 0 R /Lang (en) /K [9 0 R] >>",
		"<< /Type /StructElem /S /Div /P 6 0 R /K [9 0 R] >>",
		"<< /Type /StructElem /S /P /P 7 0 R /E (struct-exp) /K [0] >>",
		"<< /Nums [0 [9 0 R]] >>",
	})
	got := runAllLangRules(t, data)
	if r := got["expansion-text-declares-language"]; r.Outcome != rule.OutcomeUndecided || r.Counts.Passed != 0 {
		t.Fatalf("expansion on shared element: got %s %+v %+v, want undecided(passed=0)", r.Outcome, r.Counts, r.Findings)
	}
	if len(got["expansion-text-declares-language"].Findings) < 2 {
		t.Fatalf("expected both structure and marked /E undecided findings, got %+v", got["expansion-text-declares-language"].Findings)
	}
	if r := got["text-runs-declare-their-language"]; r.Outcome != rule.OutcomeUndecided {
		t.Fatalf("text-runs on shared element: got %s %+v, want undecided", r.Outcome, r.Counts)
	}
}

func TestVisitedElementMissingPParentWalkAndFallback(t *testing.T) {
	t.Run("walks elem.Parent when /P missing and inherits parent empty Lang", func(t *testing.T) {
		data := pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 6 0 R /Lang (en) >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /StructParents 0 /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
			pdftest.Stream("", "/P << /MCID 0 >> BDC BT /F1 12 Tf (hi) Tj ET EMC"),
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
			"<< /Type /StructTreeRoot /K [7 0 R] /ParentTree 9 0 R >>",
			// 7: Div with /Lang ()
			"<< /Type /StructElem /S /Div /P 6 0 R /Lang () /K [8 0 R] >>",
			// 8: P missing /P -> must walk up via elem.Parent to Div (7) and fail via empty /Lang ()
			"<< /Type /StructElem /S /P /K [0] >>",
			"<< /Nums [0 [8 0 R]] >>",
		})
		got := runAllLangRules(t, data)
		if r := got["text-runs-declare-their-language"]; r.Outcome != rule.OutcomeFail || r.Counts.Failed != 1 {
			t.Fatalf("elem.Parent walk with empty Lang: got %s %+v %+v, want fail(1)", r.Outcome, r.Counts, r.Findings)
		}
	})

	t.Run("direct unreferenced parent produces parent-missing undecided", func(t *testing.T) {
		data := pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 6 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /StructParents 0 /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
			pdftest.Stream("", "/P << /MCID 0 >> BDC BT /F1 12 Tf (hi) Tj ET EMC"),
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
			// 6: StructTreeRoot with a DIRECT (inline) Div dictionary whose /K contains 7 0 R
			"<< /Type /StructTreeRoot /K [<< /Type /StructElem /S /Div /P 6 0 R /K [7 0 R] >>] /ParentTree 8 0 R >>",
			// 7: P missing /P; elem.Parent has Ref==nil -> tailWhy = parent-missing
			"<< /Type /StructElem /S /P /K [0] >>",
			"<< /Nums [0 [7 0 R]] >>",
		})
		got := runAllLangRules(t, data)
		r := got["text-runs-declare-their-language"]
		if r.Outcome != rule.OutcomeUndecided || len(r.Findings) == 0 || r.Findings[0].Code != "parent-missing" {
			t.Fatalf("direct parent fallback: got %s %+v %+v, want undecided(parent-missing)", r.Outcome, r.Counts, r.Findings)
		}
	})
}

func TestNonSpanMarkedContentLangIgnored(t *testing.T) {
	// ISO 32000-1 14.9.2.3: /Lang on a non-Span marked-content property list
	// does not declare the natural language for enclosed text.
	got := runAllLangRules(t, langDoc{
		content: "/P << /Lang (en) >> BDC BT /F1 12 Tf (x) Tj ET EMC",
	}.bytes())
	if r := got["text-runs-declare-their-language"]; r.Outcome != rule.OutcomeFail || r.Counts.Failed != 1 {
		t.Fatalf("non-Span /Lang: got %s %+v %+v, want fail(1)", r.Outcome, r.Counts, r.Findings)
	}
}

func TestContentLanguageDepthLimitsAndNoCacheOnDepth(t *testing.T) {
	t.Run("marked-content depth limit", func(t *testing.T) {
		nested := strings.Repeat("/Span BMC ", 257) + "BT /F1 12 Tf (x) Tj ET" + strings.Repeat(" EMC", 257)
		got := runAllLangRules(t, langDoc{catalog: "/Lang (en)", content: nested}.bytes())
		r := got["text-runs-declare-their-language"]
		if r.Outcome != rule.OutcomeUndecided || len(r.Findings) == 0 || r.Findings[0].Code != "depth-limit" {
			t.Fatalf("mc depth limit: got %s %+v %+v, want undecided(depth-limit)", r.Outcome, r.Counts, r.Findings)
		}
	})

	t.Run("form depth limit does not poison cache for shallow invocation", func(t *testing.T) {
		// Build a 64-deep chain F0 -> F1 -> ... -> F63 -> Leaf (Leaf at depth 65 -> depth-limit).
		// Page 1 calls /F0 Do (Leaf hits depth-limit and must NOT be cached!).
		// Page 2 calls /Leaf Do directly at depth 1 -> must fail (not replay depth-limit!).
		objs := []string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R 6 0 R] /Count 2 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /XObject << /F0 8 0 R >> >> >>",
			pdftest.Stream("", "/F0 Do"),
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 7 0 R /Resources << /XObject << /Leaf 72 0 R >> >> >>",
			pdftest.Stream("", "/Leaf Do"),
		}
		// Objects 8..71 are F0..F63 (64 forms), each invoking the next.
		for i := 0; i < 64; i++ {
			nextObj := 8 + i + 1
			objs = append(objs, pdftest.Stream(
				fmt.Sprintf("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /XObject << /N %d 0 R >> >>", nextObj),
				"/N Do",
			))
		}
		// Object 72 is Leaf: fails text-runs when run cleanly, hits depth-limit when invoked at depth 65.
		objs = append(objs, pdftest.Stream(
			"/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /Font << /Fn 5 0 R >> >>",
			"BT /Fn 12 Tf (hi) Tj ET",
		))
		got := runAllLangRules(t, pdftest.Serialize(objs))
		r := got["text-runs-declare-their-language"]
		// Page 1 is undecided (depth-limit), Page 2 fails (language-missing). Fail beats undecided!
		if r.Outcome != rule.OutcomeFail || r.Counts.Failed != 1 {
			t.Fatalf("shallow invocation after depth-limit: got %s %+v %+v, want fail(1)", r.Outcome, r.Counts, r.Findings)
		}
		foundDepthLimit := false
		for _, f := range r.Findings {
			if f.Outcome == rule.OutcomeUndecided && f.Code == "depth-limit" {
				foundDepthLimit = true
			}
		}
		if !foundDepthLimit {
			t.Fatalf("expected depth-limit undecided finding from page 1, got %+v", r.Findings)
		}
	})
}

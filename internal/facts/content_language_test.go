package facts

import (
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

func contentLangPDF(catalog, content string, extra ...string) []byte {
	return pdftest.Serialize(append([]string{
		"<< /Type /Catalog /Pages 2 0 R " + catalog + " >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		pdftest.Stream("", content),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
	}, extra...))
}

func openContentLang(t *testing.T, data []byte) *ContentLanguage {
	t.Helper()
	doc, err := Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	cl, err := doc.ContentLanguage(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return cl
}

func TestContentLanguageNilAndCanceled(t *testing.T) {
	var nilDoc *Document
	cl, err := nilDoc.ContentLanguage(t.Context())
	if err != nil || cl == nil || !cl.CatalogUnknown || !cl.PageTreeIncomplete {
		t.Fatalf("nil doc: cl=%+v err=%v", cl, err)
	}

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := nilDoc.ContentLanguage(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("nil doc canceled: %v", err)
	}

	// Verify cancellation at every step never caches a poisoned result and retry succeeds.
	data := contentLangPDF("/Lang (en)", "BT /F1 12 Tf (hello) Tj ET")
	stops := 0
	for after := 0; ; after++ {
		doc, err := Open(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		_, err = doc.ContentLanguage(&stopAfter{Context: t.Context(), left: after})
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("after %d: unexpected error %v", after, err)
			}
			if doc.contentLanguage != nil {
				t.Fatalf("after %d: canceled call poisoned cache", after)
			}
			stops++
		}
		got, retryErr := doc.ContentLanguage(t.Context())
		if retryErr != nil || got.TextRuns.Passed != 1 || got.TextRuns.Failed != 0 || len(got.TextRuns.Undecided) != 0 {
			t.Fatalf("after %d: retry got=%+v err=%v", after, got.TextRuns, retryErr)
		}
		// Cached call still honors canceled context.
		if _, err := doc.ContentLanguage(canceled); !errors.Is(err, context.Canceled) {
			t.Fatalf("cached canceled call: %v", err)
		}
		if err == nil {
			break
		}
	}
	if stops == 0 {
		t.Fatal("expected at least one cancellation point")
	}
}

func TestContentLanguageCatalogStates(t *testing.T) {
	cases := []struct {
		name      string
		catalog   string
		extra     []string
		wantState LangState
	}{
		{"absent", "", nil, LangAbsent},
		{"null", "/Lang null", nil, LangAbsent},
		{"undefined ref", "/Lang 99 0 R", nil, LangAbsent},
		{"empty", "/Lang ()", nil, LangEmpty},
		{"blank spaces", "/Lang (   )", nil, LangEmpty},
		{"empty UTF-16", "/Lang <FEFF>", nil, LangEmpty},
		{"blank UTF-16", "/Lang <FEFF0020>", nil, LangEmpty},
		{"declared", "/Lang (en-GB)", nil, LangDeclared},
		{"indirect declared", "/Lang 6 0 R", []string{"(fr)"}, LangDeclared},
		{"malformed underscore still declared", "/Lang (en_US)", nil, LangDeclared},
		{"malformed space still declared", "/Lang (en US)", nil, LangDeclared},
		{"pdfdoc high bytes declared", "/Lang <EFBBBFFF>", nil, LangDeclared},
		{"UTF-16 declared", "/Lang <FEFF0065>", nil, LangDeclared},
		{"wrong type integer", "/Lang 5", nil, LangUnknown},
		{"duplicate key", "/Lang (en) /Lang (fr)", nil, LangUnknown},
		{"odd UTF-16", "/Lang <FEFF00>", nil, LangUnknown},
		{"lone surrogate", "/Lang <FEFFD800>", nil, LangUnknown},
		{"UTF-16 escape", "/Lang <FEFF001B656E001B0065>", nil, LangUnknown},
		{"trailing NUL declared", "/Lang <656E00>", nil, LangDeclared},
		{"only NUL empty", "/Lang <00>", nil, LangEmpty},
		{"UTF-16BE only NUL empty", "/Lang <FEFF0000>", nil, LangEmpty},
		{"UTF-16BE trailing NUL declared", "/Lang <FEFF0065006E0000>", nil, LangDeclared},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cl := openContentLang(t, contentLangPDF(tc.catalog, "BT /F1 12 Tf (x) Tj ET", tc.extra...))
			if cl.CatalogLang.State != tc.wantState {
				t.Fatalf("CatalogLang.State = %v (why=%q), want %v", cl.CatalogLang.State, cl.CatalogLang.Why, tc.wantState)
			}
		})
	}
}

func TestContentLanguageRepeatedTrailerKey(t *testing.T) {
	two := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /Lang (en) >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		pdftest.Stream("", "BT /F1 12 Tf (x) Tj ET"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		"<< /Type /Catalog /Pages 2 0 R >>",
	})
	dupRoot := bytes.Replace(two, []byte("/Root 1 0 R >>\nstartxref"), []byte("/Root 1 0 R /Root 6 0 R >>\nstartxref"), 1)
	cl := openContentLang(t, dupRoot)
	if !cl.CatalogUnknown || cl.CatalogWhy != WhyDuplicateKey || !cl.PageTreeIncomplete {
		t.Fatalf("dup Root: CatalogUnknown=%v why=%q pageTree=%v", cl.CatalogUnknown, cl.CatalogWhy, cl.PageTreeIncomplete)
	}
	if cl.TextRuns.Passed != 0 || len(cl.TextRuns.Undecided) == 0 {
		t.Fatalf("dup Root text runs must be undecided: %+v", cl.TextRuns)
	}
}

func TestContentLanguagePageTreeCompleteness(t *testing.T) {
	// PageCountMismatch must mark PageTreeIncomplete and never give false pass/not_applicable.
	mismatch := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /Lang (en) >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		pdftest.Stream("", "BT /F1 12 Tf (x) Tj ET"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
	})
	cl := openContentLang(t, mismatch)
	if !cl.PageTreeIncomplete {
		t.Fatalf("expected PageTreeIncomplete for Count=2 with 1 page")
	}
	for name, rf := range map[string]ContentLangRuleFacts{
		"text": cl.TextRuns, "actualtext": cl.ActualText, "alt": cl.AltText, "expansion": cl.Expansion,
	} {
		if len(rf.Undecided) == 0 {
			t.Errorf("%s: expected undecided finding for incomplete page tree", name)
		}
	}

	// Duplicate /Kids on /Pages node must also mark PageTreeIncomplete.
	dupKids := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /Lang (en) >>",
		"<< /Type /Pages /Kids [3 0 R] /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		pdftest.Stream("", ""),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
	})
	cl = openContentLang(t, dupKids)
	if !cl.PageTreeIncomplete || cl.PageTreeWhy != WhyDuplicateKey {
		t.Fatalf("dup Kids: incomplete=%v why=%q, want duplicate-key", cl.PageTreeIncomplete, cl.PageTreeWhy)
	}

	// Duplicate /Count on /Pages node (same value so PageCountMismatch is false, caught by duplicate check).
	dupCount := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /Lang (en) >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		pdftest.Stream("", ""),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
	})
	cl = openContentLang(t, dupCount)
	if !cl.PageTreeIncomplete || cl.PageTreeWhy != WhyDuplicateKey {
		t.Fatalf("dup Count: incomplete=%v why=%q, want duplicate-key", cl.PageTreeIncomplete, cl.PageTreeWhy)
	}
}

func TestContentLanguageIndirectEntries(t *testing.T) {
	// Indirect /Lang, /ActualText, /Alt, /E in both Properties resource and StructElem.
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 5 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /StructParents 0 /Contents 4 0 R /Resources << /Font << /F1 8 0 R >> /Properties << /MC0 9 0 R >> >> >>",
		pdftest.Stream("", "/P << /MCID 0 >> BDC BT /F1 12 Tf (a) Tj ET EMC /Span /MC0 BDC BT /F1 12 Tf (b) Tj ET EMC"),
		"<< /Type /StructTreeRoot /K [6 0 R] /ParentTree 7 0 R >>",
		"<< /Type /StructElem /S /P /P 5 0 R /Pg 3 0 R /K 0 /Lang 10 0 R /Alt 11 0 R /E 12 0 R >>",
		"<< /Nums [0 [6 0 R]] >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		"<< /Lang 10 0 R /ActualText 13 0 R >>",
		"(en)",
		"(alt text)",
		"(expansion)",
		"(actual text)",
	})
	cl := openContentLang(t, data)
	// Text (a) is covered by element's indirect /Lang (en) -> pass.
	// Text (b) is excused by Span's indirect /ActualText -> excused.
	if cl.TextRuns.Passed != 1 || cl.TextRuns.Failed != 0 || len(cl.TextRuns.Undecided) != 0 {
		t.Fatalf("TextRuns: %+v, want Passed=1", cl.TextRuns)
	}
	if cl.ActualText.Passed != 1 || cl.ActualText.Failed != 0 || len(cl.ActualText.Undecided) != 0 {
		t.Fatalf("ActualText: %+v, want Passed=1", cl.ActualText)
	}
	if cl.AltText.Passed != 1 || cl.AltText.Failed != 0 || len(cl.AltText.Undecided) != 0 {
		t.Fatalf("AltText: %+v, want Passed=1", cl.AltText)
	}
	if cl.Expansion.Passed != 1 || cl.Expansion.Failed != 0 || len(cl.Expansion.Undecided) != 0 {
		t.Fatalf("Expansion: %+v, want Passed=1", cl.Expansion)
	}
}

func TestContentLanguageFormXObjectCycleAndMemoization(t *testing.T) {
	// Self-referencing Form XObject cycle must terminate cleanly with WhyFormXObjectCycle.
	cycle := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /Lang (en) >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /XObject << /F1 5 0 R >> >> >>",
		pdftest.Stream("", "/F1 Do"),
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /XObject << /F1 5 0 R >> >>", "/F1 Do"),
	})
	cl := openContentLang(t, cycle)
	if len(cl.TextRuns.Undecided) != 1 || cl.TextRuns.Undecided[0].Why != WhyFormXObjectCycle {
		t.Fatalf("form cycle: %+v, want WhyFormXObjectCycle", cl.TextRuns.Undecided)
	}

	// Repeated invocations of a shared Form XObject must stay bounded and fast.
	calls := strings.Repeat("/F1 Do\n", 500)
	repeated := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /XObject << /F1 5 0 R >> >> >>",
		pdftest.Stream("", calls),
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /Font << /Fn 6 0 R >> >>", "BT /Fn 12 Tf (hi) Tj ET"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
	})
	cl = openContentLang(t, repeated)
	if cl.TextRuns.Failed != 500 || len(cl.TextRuns.Failures) != 1 {
		t.Fatalf("repeated form: Failed=%d Failures=%d, want Failed=500 grouped into 1 finding", cl.TextRuns.Failed, len(cl.TextRuns.Failures))
	}
	if cl.TextRuns.Failures[0].Facts["text_runs"] != 500 {
		t.Fatalf("text_runs fact = %v, want 500", cl.TextRuns.Failures[0].Facts["text_runs"])
	}
}

func TestContentLanguageParentChainCycleGuard(t *testing.T) {
	// Two unreached StructElems pointing to each other via /P must not loop forever.
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 5 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /StructParents 0 /Contents 4 0 R /Resources << /Font << /F1 8 0 R >> >> >>",
		pdftest.Stream("", "/P << /MCID 0 >> BDC BT /F1 12 Tf (x) Tj ET EMC"),
		"<< /Type /StructTreeRoot /K [] /ParentTree 7 0 R >>",
		"<< /Type /StructElem /S /P /P 9 0 R /Pg 3 0 R /K 0 >>",
		"<< /Nums [0 [6 0 R]] >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		"<< /Type /StructElem /S /Div /P 6 0 R >>",
	})
	cl := openContentLang(t, data)
	if len(cl.TextRuns.Undecided) == 0 || cl.TextRuns.Undecided[0].Code != WhyKidLoop {
		t.Fatalf("cyclic /P chain: %+v, want WhyKidLoop", cl.TextRuns.Undecided)
	}
}

func TestContentLanguageDoesNotRetainRawText(t *testing.T) {
	const secret = "ConfidentialPatient98765"
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 5 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /StructParents 0 /Contents 4 0 R /Resources << /Font << /F1 8 0 R >> >> >>",
		pdftest.Stream("", "/P << /MCID 0 >> BDC BT /F1 12 Tf ("+secret+") Tj ET EMC /Span << /ActualText ("+secret+") /Alt ("+secret+") /E ("+secret+") >> BDC EMC"),
		"<< /Type /StructTreeRoot /K [6 0 R] /ParentTree 7 0 R >>",
		"<< /Type /StructElem /S /P /P 5 0 R /Pg 3 0 R /K 0 /Alt (" + secret + ") /E (" + secret + ") >>",
		"<< /Nums [0 [6 0 R]] >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
	})
	cl := openContentLang(t, data)
	dump := fmt.Sprintf("%+v", cl)
	if strings.Contains(dump, secret) {
		t.Fatalf("ContentLanguage retained raw user text: %s", dump)
	}
	for _, rf := range []ContentLangRuleFacts{cl.TextRuns, cl.ActualText, cl.AltText, cl.Expansion} {
		for _, issue := range append(rf.Failures, rf.Undecided...) {
			if strings.Contains(fmt.Sprintf("%+v", issue.Facts), secret) {
				t.Fatalf("issue facts retained raw text: %+v", issue.Facts)
			}
			_, id, err := issue.Target.Locate(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(fmt.Sprintf("%+v", id), secret) {
				t.Fatalf("target identity retained raw text: %+v", id)
			}
		}
	}
}

func TestContentLanguageInlineImageDecodeBudget(t *testing.T) {
	// Each 10x10 8-bit DeviceGray inline image has 100 bytes of image data.
	imgBytes := strings.Repeat("a", 100)
	oneImg := "BI /W 10 /H 10 /BPC 8 /CS /G ID " + imgBytes + " EI\n"
	content := strings.Repeat(oneImg, 5) + "BT /F1 12 Tf (ok) Tj ET\n"
	data := contentLangPDF("/Lang (en)", content)

	// With default budget, all 5 inline images and downstream text pass cleanly.
	cl := openContentLang(t, data)
	if cl.TextRuns.Passed != 1 || len(cl.TextRuns.Undecided) != 0 {
		t.Fatalf("within budget: %+v, want Passed=1 and no undecided", cl.TextRuns)
	}

	// With a tight decoded-byte budget that covers the stream itself plus only 2
	// inline images, cumulative inline-image decode cost hits WhyContentLimit.
	prev := maxContentLangDecodedBytes
	maxContentLangDecodedBytes = int64(len(content) + 250)
	t.Cleanup(func() { maxContentLangDecodedBytes = prev })

	cl = openContentLang(t, data)
	if len(cl.TextRuns.Undecided) != 1 || cl.TextRuns.Undecided[0].Why != WhyContentLimit {
		t.Fatalf("over inline-image budget: %+v, want WhyContentLimit", cl.TextRuns.Undecided)
	}
}

func TestContentLanguageStreamDecodeBudgetStopsImmediately(t *testing.T) {
	// 5 pages each with a 100-byte stream; budget allows only 150 bytes so Page 1
	// passes, Page 2 trips WhyContentLimit, and Pages 3..5 stop immediately
	// without exceeding the budget or retaining decoded streams.
	payload := strings.Repeat(" ", 80) + "BT /F1 12 Tf (x) Tj ET"
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /Lang (en) >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R 5 0 R 6 0 R 7 0 R] /Count 5 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 9 0 R /Resources << /Font << /F1 8 0 R >> >> >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 10 0 R /Resources << /Font << /F1 8 0 R >> >> >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 11 0 R /Resources << /Font << /F1 8 0 R >> >> >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 12 0 R /Resources << /Font << /F1 8 0 R >> >> >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 13 0 R /Resources << /Font << /F1 8 0 R >> >> >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		pdftest.Stream("", payload),
		pdftest.Stream("", payload),
		pdftest.Stream("", payload),
		pdftest.Stream("", payload),
		pdftest.Stream("", payload),
	}
	data := pdftest.Serialize(objs)

	prev := maxContentLangDecodedBytes
	maxContentLangDecodedBytes = int64(len(payload) + 10)
	t.Cleanup(func() { maxContentLangDecodedBytes = prev })

	cl := openContentLang(t, data)
	if cl.TextRuns.Passed != 1 {
		t.Fatalf("page 1 should still pass: Passed=%d", cl.TextRuns.Passed)
	}
	if len(cl.TextRuns.Undecided) != 4 {
		t.Fatalf("pages 2..5 should be undecided(content-limit): got %d (%+v)", len(cl.TextRuns.Undecided), cl.TextRuns.Undecided)
	}
	for _, u := range cl.TextRuns.Undecided {
		if u.Why != WhyContentLimit {
			t.Fatalf("got why=%q, want %q", u.Why, WhyContentLimit)
		}
	}
}

func TestContentLanguageParentTreeLimitAndEviction(t *testing.T) {
	// 4 pages, each with its own StructParents array of 2 entries.
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 7 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R 5 0 R 6 0 R] /Count 4 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /StructParents 0 /Contents 10 0 R /Resources << /Font << /F1 9 0 R >> >> >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /StructParents 1 /Contents 10 0 R /Resources << /Font << /F1 9 0 R >> >> >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /StructParents 2 /Contents 10 0 R /Resources << /Font << /F1 9 0 R >> >> >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /StructParents 3 /Contents 10 0 R /Resources << /Font << /F1 9 0 R >> >> >>",
		"<< /Type /StructTreeRoot /K [11 0 R] /ParentTree 8 0 R >>",
		"<< /Nums [0 [11 0 R null] 1 [11 0 R null] 2 [11 0 R null] 3 [11 0 R null]] >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		pdftest.Stream("", "/P << /MCID 0 >> BDC BT /F1 12 Tf (x) Tj ET EMC"),
		"<< /Type /StructElem /S /P /P 7 0 R /Lang (en) /K [0] >>",
	}
	data := pdftest.Serialize(objs)

	t.Run("cache eviction preserves correctness across pages", func(t *testing.T) {
		prevCache := maxContentLangParentTreeCache
		maxContentLangParentTreeCache = 2
		t.Cleanup(func() { maxContentLangParentTreeCache = prevCache })

		cl := openContentLang(t, data)
		if cl.TextRuns.Passed != 4 || cl.TextRuns.Failed != 0 || len(cl.TextRuns.Undecided) != 0 {
			t.Fatalf("after cache eviction: %+v, want Passed=4", cl.TextRuns)
		}
	})

	t.Run("ParentTree array entry budget stops with WhyNodeLimit", func(t *testing.T) {
		prevBudget := maxContentLangParentTreeEntries
		maxContentLangParentTreeEntries = 3 // allows page 1 (2 entries), blocks page 2 (+2 > 3)
		t.Cleanup(func() { maxContentLangParentTreeEntries = prevBudget })

		cl := openContentLang(t, data)
		if cl.TextRuns.Passed != 1 || len(cl.TextRuns.Undecided) == 0 {
			t.Fatalf("over ParentTree entry budget: %+v, want Passed=1 and undecided(node-limit)", cl.TextRuns)
		}
		foundNodeLimit := false
		for _, u := range cl.TextRuns.Undecided {
			if u.Code == WhyNodeLimit {
				foundNodeLimit = true
			}
		}
		if !foundNodeLimit {
			t.Fatalf("expected WhyNodeLimit undecided finding, got %+v", cl.TextRuns.Undecided)
		}
	})
}

func TestContentLanguagePropCacheCancellationGuard(t *testing.T) {
	// Canceled context while resolving an indirect Properties dictionary must
	// return context.Canceled and must NOT poison doc's ContentLanguage cache.
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /Lang (en) >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> /Properties << /MC0 6 0 R >> >> >>",
		pdftest.Stream("", "/Span /MC0 BDC BT /F1 12 Tf (x) Tj ET EMC"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		"<< /Lang (fr) >>",
	})
	doc, err := Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := doc.ContentLanguage(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled ContentLanguage: got %v, want context.Canceled", err)
	}
	cl, err := doc.ContentLanguage(t.Context())
	if err != nil {
		t.Fatalf("subsequent live ContentLanguage failed: %v", err)
	}
	if cl.TextRuns.Passed != 1 || cl.TextRuns.Failed != 0 || len(cl.TextRuns.Undecided) != 0 {
		t.Fatalf("after canceled call: %+v, want Passed=1", cl.TextRuns)
	}
}

func TestContentLanguageFormUnreadableStructParentPreservesOuterActualText(t *testing.T) {
	// Form XObject has an unreadable /StructParent (-1 -> wrong type), but is
	// invoked inside an enclosing non-empty /ActualText. Enclosing /ActualText
	// must still excuse text runs and /Alt inside the Form, while /E (which is
	// not excusable by ActualText) still reports undecided.
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /Lang (en) >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /XObject << /F 6 0 R >> >> >>",
		pdftest.Stream("", "/Span << /ActualText (replacement) >> BDC /F Do EMC"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		pdftest.Stream(
			"/Type /XObject /Subtype /Form /BBox [0 0 100 100] /StructParent -1 /Resources << /Font << /Fn 5 0 R >> >>",
			"BT /Fn 12 Tf (hi) Tj ET /Span << /Alt (desc) /E (exp) >> BDC EMC",
		),
	})
	cl := openContentLang(t, data)
	if cl.TextRuns.Passed != 0 || cl.TextRuns.Failed != 0 || len(cl.TextRuns.Undecided) != 0 {
		t.Fatalf("TextRuns inside outer ActualText + bad Form StructParent: %+v, want excused (0/0/0)", cl.TextRuns)
	}
	if cl.AltText.Passed != 0 || cl.AltText.Failed != 0 || len(cl.AltText.Undecided) != 0 {
		t.Fatalf("AltText inside outer ActualText + bad Form StructParent: %+v, want excused (0/0/0)", cl.AltText)
	}
	if len(cl.Expansion.Undecided) != 1 {
		t.Fatalf("Expansion (not excusable by ActualText): %+v, want 1 undecided", cl.Expansion)
	}
}

func TestContentLanguageUndecidedReplayDoesNotInflateDropped(t *testing.T) {
	// Form L has maxContentLangIssues+10 distinct undecided /Span /Alt entries.
	// Invoking L twice from the page must NOT inflate DroppedUndecided beyond 10.
	n := maxContentLangIssues + 10
	leaf := strings.Repeat("/Span << /Alt 1 >> BDC EMC\n", n)
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /Lang (en) >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /XObject << /F 5 0 R >> >> >>",
		pdftest.Stream("", "/F Do /F Do"),
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100]", leaf),
	})
	cl := openContentLang(t, data)
	if len(cl.AltText.Undecided) != maxContentLangIssues {
		t.Fatalf("len(Undecided) = %d, want %d", len(cl.AltText.Undecided), maxContentLangIssues)
	}
	if cl.AltText.DroppedUndecided != 10 {
		t.Fatalf("DroppedUndecided = %d, want 10 (must not double-count on replay)", cl.AltText.DroppedUndecided)
	}
}

func TestContentLanguageOuterActCacheKeyWithoutLang(t *testing.T) {
	// Same Form /F invoked once inside /Span << /ActualText (r) >> BDC (WITHOUT
	// /Lang on the Span) and once outside. The first call is excused; the second
	// call must fail text-runs-declare-their-language (never reuse the excused
	// cached summary).
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /XObject << /F 6 0 R >> >> >>",
		pdftest.Stream("", "/Span << /ActualText (r) >> BDC /F Do EMC /F Do"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		pdftest.Stream(
			"/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /Font << /Fn 5 0 R >> >>",
			"BT /Fn 12 Tf (hi) Tj ET",
		),
	})
	cl := openContentLang(t, data)
	if cl.TextRuns.Failed != 1 || cl.TextRuns.Passed != 0 || len(cl.TextRuns.Undecided) != 0 {
		t.Fatalf("outerAct cache key without Lang: %+v, want Failed=1 Passed=0 Undecided=0", cl.TextRuns)
	}
}

func TestContentLanguageDecodeStreamEarlyStopSkipsCorruptStream(t *testing.T) {
	// Page 1 consumes 102 bytes of a 112-byte budget (10 bytes remain).
	// Page 2 attempts to decode 102 bytes (> 10) -> trips decodedBytesExhausted.
	// Page 3 has an unreadable Flate stream (4 bytes < 10 remaining!) AND Page 4
	// has a 0-byte empty stream. Because decodedBytesExhausted is set, Pages 3
	// and 4 must stop immediately with WhyContentLimit without decoding Page 3
	// (otherwise Page 3 would return WhyContentUnreadable).
	payload := strings.Repeat(" ", 80) + "BT /F1 12 Tf (x) Tj ET"
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /Lang (en) >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R 5 0 R 6 0 R] /Count 4 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 8 0 R /Resources << /Font << /F1 7 0 R >> >> >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 9 0 R /Resources << /Font << /F1 7 0 R >> >> >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 10 0 R /Resources << /Font << /F1 7 0 R >> >> >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 11 0 R /Resources << /Font << /F1 7 0 R >> >> >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		pdftest.Stream("", payload),
		pdftest.Stream("", payload),
		pdftest.Stream("/Filter /FlateDecode", "XXXX"),
		pdftest.Stream("", ""),
	}
	data := pdftest.Serialize(objs)

	prev := maxContentLangDecodedBytes
	maxContentLangDecodedBytes = int64(len(payload) + 10)
	t.Cleanup(func() { maxContentLangDecodedBytes = prev })

	cl := openContentLang(t, data)
	if cl.TextRuns.Passed != 1 {
		t.Fatalf("page 1 should pass: Passed=%d", cl.TextRuns.Passed)
	}
	if len(cl.TextRuns.Undecided) != 3 {
		t.Fatalf("pages 2..4 undecided = %d (%+v), want 3", len(cl.TextRuns.Undecided), cl.TextRuns.Undecided)
	}
	for i, u := range cl.TextRuns.Undecided {
		if u.Why != WhyContentLimit {
			t.Fatalf("undecided[%d] why = %q, want %q", i, u.Why, WhyContentLimit)
		}
	}
}

func TestContentLanguageAddMarkedRecordCap(t *testing.T) {
	// Exceed maxContentLangIssues on a single page for both failing and
	// undecided marked-content /Alt entries and verify exact counts + dropped.
	prev := maxContentLangIssues
	maxContentLangIssues = 25
	t.Cleanup(func() { maxContentLangIssues = prev })

	content := strings.Repeat("/Span << /Alt (a) >> BDC EMC\n", 40) +
		strings.Repeat("/Span << /Alt 1 >> BDC EMC\n", 35)
	cl := openContentLang(t, contentLangPDF("", content))
	if cl.AltText.Failed != 40 {
		t.Fatalf("AltText.Failed = %d, want 40", cl.AltText.Failed)
	}
	if len(cl.AltText.Failures) != 25 || cl.AltText.DroppedFailures != 15 {
		t.Fatalf("AltText failures = %d dropped = %d, want 25 / 15", len(cl.AltText.Failures), cl.AltText.DroppedFailures)
	}
	if len(cl.AltText.Undecided) != 25 || cl.AltText.DroppedUndecided != 10 {
		t.Fatalf("AltText undecided = %d dropped = %d, want 25 / 10", len(cl.AltText.Undecided), cl.AltText.DroppedUndecided)
	}
}

func TestContentLanguageReplayBudgetAndCaps(t *testing.T) {
	t.Run("replayFormSummary charges stepsLeft and hits WhyContentLimit", func(t *testing.T) {
		// Leaf Form has 500 marked records (~8,001 replay steps per call); 20,000
		// calls from one page exceeds maxContentLangSteps (128 Mi) cleanly.
		leaf := strings.Repeat("/Span << /Alt (d) >> BDC EMC\n", 500)
		pageContent := strings.Repeat("/F Do\n", 20000)
		data := pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /XObject << /F 5 0 R >> >> >>",
			pdftest.Stream("", pageContent),
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100]", leaf),
		})
		cl := openContentLang(t, data)
		if len(cl.AltText.Undecided) != 1 || cl.AltText.Undecided[0].Why != WhyContentLimit {
			t.Fatalf("expected WhyContentLimit on excessive Form replays, got %+v", cl.AltText.Undecided)
		}
	})

	t.Run("formCacheRecords caps retained summaries across distinct Forms", func(t *testing.T) {
		prevCache := maxContentLangFormCacheRecords
		maxContentLangFormCacheRecords = 60
		t.Cleanup(func() { maxContentLangFormCacheRecords = prevCache })

		// Leaf L has 20 distinct failing /Span /Alt entries; 10 distinct Forms
		// F1..F10 each invoke L. Caching stops after ~2 Forms without error.
		leaf := strings.Repeat("/Span << /Alt (d) >> BDC EMC\n", 20)
		var xobjEntries strings.Builder
		var pageCalls strings.Builder
		objs := []string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"", // 3: Page (filled below)
			"", // 4: Page Contents (filled below)
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100]", leaf), // 5: L
		}
		for i := 0; i < 10; i++ {
			refNum := 6 + i
			fmt.Fprintf(&xobjEntries, "/F%d %d 0 R ", i, refNum)
			fmt.Fprintf(&pageCalls, "/F%d Do\n", i)
			objs = append(objs, pdftest.Stream(
				"/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /XObject << /L 5 0 R >> >>",
				"/L Do",
			))
		}
		objs[2] = fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /XObject << %s>> >> >>", xobjEntries.String())
		objs[3] = pdftest.Stream("", pageCalls.String())
		cl := openContentLang(t, pdftest.Serialize(objs))
		if cl.AltText.Failed != 200 || len(cl.AltText.Undecided) != 0 {
			t.Fatalf("distinct Forms past formCacheRecords cap: %+v, want Failed=200 Undecided=0", cl.AltText)
		}
	})

	t.Run("textRunGroups caps document-wide retained groups across pages", func(t *testing.T) {
		prevIssues := maxContentLangIssues
		maxContentLangIssues = 15
		t.Cleanup(func() { maxContentLangIssues = prevIssues })

		// 30 pages each calling a Form with a failing text run -> 30 distinct
		// page text-run groups; retained groups cap at 15, DroppedFailures = 15,
		// Failed = 30.
		var kids strings.Builder
		objs := []string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"", // 2: Pages
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /Font << /Fn 3 0 R >> >>", "BT /Fn 12 Tf (x) Tj ET"),
			pdftest.Stream("", "/F Do"),
		}
		for i := 0; i < 30; i++ {
			pageObj := 6 + i
			fmt.Fprintf(&kids, "%d 0 R ", pageObj)
			objs = append(objs, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 5 0 R /Resources << /XObject << /F 4 0 R >> >> >>")
		}
		objs[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count 30 >>", kids.String())
		cl := openContentLang(t, pdftest.Serialize(objs))
		if cl.TextRuns.Failed != 30 {
			t.Fatalf("TextRuns.Failed = %d, want 30", cl.TextRuns.Failed)
		}
		if len(cl.TextRuns.Failures) != 15 || cl.TextRuns.DroppedFailures != 15 {
			t.Fatalf("TextRuns failures=%d dropped=%d, want 15/15", len(cl.TextRuns.Failures), cl.TextRuns.DroppedFailures)
		}
	})
}

func TestContentLanguageEmptyFlateStreamChargedAndCached(t *testing.T) {
	// Real empty FlateDecode stream referenced 500 times in one /Contents array
	// across 2 pages; tight decoded-byte budget trips WhyContentLimit via the
	// fixed per-decode byte charge without re-decompressing Flate 500 times.
	var zbuf bytes.Buffer
	zw := zlib.NewWriter(&zbuf)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	emptyFlate := zbuf.String()

	refs := strings.Repeat("5 0 R ", 500)
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /Lang (en) >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
		fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents [%s] >>", refs),
		fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents [%s] >>", refs),
		pdftest.Stream("/Filter /FlateDecode", emptyFlate),
	})

	prev := maxContentLangDecodedBytes
	maxContentLangDecodedBytes = int64(streamDecodeMinBytes * 400) // allows 400 refs, stops at 401st
	t.Cleanup(func() { maxContentLangDecodedBytes = prev })

	cl := openContentLang(t, data)
	if len(cl.TextRuns.Undecided) != 2 {
		t.Fatalf("empty Flate refs over budget: undecided=%d (%+v), want 2", len(cl.TextRuns.Undecided), cl.TextRuns.Undecided)
	}
	for i, u := range cl.TextRuns.Undecided {
		if u.Why != WhyContentLimit {
			t.Fatalf("undecided[%d] why = %q, want %q", i, u.Why, WhyContentLimit)
		}
	}
}

func TestContentLanguageSmallFormsCachedAfterLargeBudgetFull(t *testing.T) {
	// Fill the large-summary Form cache budget exactly with 5 large Forms (each
	// having 80 > 64 /Alt records -> 5 * 81 = 405 records total with budget 405).
	// Then Page 2 invokes a 30-level Form DAG (small summaries, 1 record each)
	// and Page 3 has a plain failing text run. Small Forms must still be cached
	// so the 30-level DAG never explodes stepsLeft and Page 3's failure is preserved.
	prevBudget := maxContentLangFormCacheRecords
	maxContentLangFormCacheRecords = 405
	t.Cleanup(func() { maxContentLangFormCacheRecords = prevBudget })

	largeBody := strings.Repeat("/Span << /Alt (a) >> BDC EMC\n", 80)
	// Objects:
	// 1: Catalog, 2: Pages, 3: Page1, 4: Page2, 5: Page3,
	// 6: Page1 contents, 7: Page2 contents, 8: Page3 contents, 9: Font
	// 10..14: 5 large Forms (L0..L4)
	// 15..44: 30 DAG levels (D0..D29), 45: DAG leaf (draws 1 failing text run)
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R 5 0 R] /Count 3 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 6 0 R /Resources << /XObject << /L0 10 0 R /L1 11 0 R /L2 12 0 R /L3 13 0 R /L4 14 0 R >> >> >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 7 0 R /Resources << /XObject << /D 15 0 R >> >> >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 8 0 R /Resources << /Font << /Fn 9 0 R >> >> >>",
		pdftest.Stream("", "/L0 Do /L1 Do /L2 Do /L3 Do /L4 Do"),
		pdftest.Stream("", "/D Do"),
		pdftest.Stream("", "BT /Fn 12 Tf (page3) Tj ET"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
	}
	for i := 0; i < 5; i++ {
		objs = append(objs, pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100]", largeBody))
	}
	for i := 0; i < 30; i++ {
		nextRef := 15 + i + 1
		objs = append(objs, pdftest.Stream(
			fmt.Sprintf("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /XObject << /D %d 0 R >> >>", nextRef),
			"/D Do /D Do",
		))
	}
	objs = append(objs, pdftest.Stream(
		"/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /Font << /Fn 9 0 R >> >>",
		"BT /Fn 12 Tf (dag) Tj ET",
	))

	cl := openContentLang(t, pdftest.Serialize(objs))
	if len(cl.TextRuns.Undecided) != 0 {
		t.Fatalf("unexpected undecided after large cache filled: %+v", cl.TextRuns.Undecided)
	}
	wantFailed := (1 << 30) + 1
	if cl.TextRuns.Failed != wantFailed {
		t.Fatalf("TextRuns.Failed = %d, want %d (2^30 from DAG + 1 from Page 3)", cl.TextRuns.Failed, wantFailed)
	}
	if len(cl.TextRuns.Failures) != 2 {
		t.Fatalf("len(TextRuns.Failures) = %d, want 2 (Page 2 DAG + Page 3 text)", len(cl.TextRuns.Failures))
	}
}

func TestContentLanguageFormReplayedUnderDistinctElements(t *testing.T) {
	// Same Form /F invoked inside 6 distinct structure elements on 1 page while
	// maxContentLangIssues is 3. Every distinct element must produce its own
	// text-run group (3 stored + 3 dropped = 6 total, never suppressed by
	// alreadyReplayed).
	prev := maxContentLangIssues
	maxContentLangIssues = 3
	t.Cleanup(func() { maxContentLangIssues = prev })

	// 1: Catalog, 2: Pages, 3: Page, 4: PageContents, 5: Font, 6: Form,
	// 7: StructTreeRoot, 8: ParentTree, 9..14: 6 StructElems
	var elemRefs, content strings.Builder
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 7 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /StructParents 0 /Contents 4 0 R /Resources << /XObject << /F 6 0 R >> >> >>",
		"", // 4: PageContents
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /Font << /Fn 5 0 R >> >>", "BT /Fn 12 Tf (x) Tj ET"),
		"", // 7: StructTreeRoot
		"", // 8: ParentTree
	}
	for i := 0; i < 6; i++ {
		ref := 9 + i
		fmt.Fprintf(&elemRefs, "%d 0 R ", ref)
		fmt.Fprintf(&content, "/P << /MCID %d >> BDC /F Do EMC\n", i)
		objs = append(objs, fmt.Sprintf("<< /Type /StructElem /S /P /P 7 0 R /K [%d] >>", i))
	}
	objs[3] = pdftest.Stream("", content.String())
	objs[6] = fmt.Sprintf("<< /Type /StructTreeRoot /K [%s] /ParentTree 8 0 R >>", elemRefs.String())
	objs[7] = fmt.Sprintf("<< /Nums [0 [%s]] >>", elemRefs.String())

	cl := openContentLang(t, pdftest.Serialize(objs))
	if cl.TextRuns.Failed != 6 {
		t.Fatalf("TextRuns.Failed = %d, want 6", cl.TextRuns.Failed)
	}
	if len(cl.TextRuns.Failures) != 3 || cl.TextRuns.DroppedFailures != 3 {
		t.Fatalf("failures=%d dropped=%d, want 3/3", len(cl.TextRuns.Failures), cl.TextRuns.DroppedFailures)
	}
}

func TestContentLanguageInternalGuardInvariants(t *testing.T) {
	openWithReader := func(t *testing.T, data []byte) (*ContentLanguage, *contentLangReader) {
		t.Helper()
		doc, err := Open(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		cl, r, err := readContentLanguageWithReader(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		return cl, r
	}

	t.Run("summary.markedRecords capped directly at maxContentLangIssues", func(t *testing.T) {
		prev := maxContentLangIssues
		maxContentLangIssues = 20
		t.Cleanup(func() { maxContentLangIssues = prev })

		body := strings.Repeat("/Span << /Alt (a) >> BDC EMC\n", 35) +
			strings.Repeat("/Span << /Alt 1 >> BDC EMC\n", 30)
		data := pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /XObject << /F 5 0 R >> >> >>",
			pdftest.Stream("", "/F Do"),
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100]", body),
		})
		_, r := openWithReader(t, data)
		if len(r.formCache) != 1 {
			t.Fatalf("len(formCache) = %d, want 1", len(r.formCache))
		}
		for _, s := range r.formCache {
			if len(s.markedRecords) != 40 {
				t.Fatalf("len(summary.markedRecords) = %d, want 40 (20 fail + 20 undecided)", len(s.markedRecords))
			}
			if s.altDroppedFail != 15 || s.altDroppedUndec != 10 {
				t.Fatalf("summary dropped fail=%d undec=%d, want 15/10", s.altDroppedFail, s.altDroppedUndec)
			}
		}
	})

	t.Run("formCacheRecords caps large Forms while still caching small Forms up to entry cap", func(t *testing.T) {
		prevRecords := maxContentLangFormCacheRecords
		prevEntries := maxContentLangFormCacheEntries
		maxContentLangFormCacheRecords = 243 // fits 3 large Forms of 80 records (3 * 81 = 243)
		maxContentLangFormCacheEntries = 6
		t.Cleanup(func() {
			maxContentLangFormCacheRecords = prevRecords
			maxContentLangFormCacheEntries = prevEntries
		})

		largeBody := strings.Repeat("/Span << /Alt (a) >> BDC EMC\n", 80)
		// 5 large Forms (L0..L4, 80 > 64 records each) + 5 small Forms (S0..S4, q Q -> 0 records)
		var xobjs, calls strings.Builder
		objs := []string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"", // 3: Page
			"", // 4: Contents
		}
		for i := 0; i < 5; i++ {
			ref := 5 + i
			fmt.Fprintf(&xobjs, "/L%d %d 0 R ", i, ref)
			fmt.Fprintf(&calls, "/L%d Do\n", i)
			objs = append(objs, pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100]", largeBody))
		}
		for i := 0; i < 5; i++ {
			ref := 10 + i
			fmt.Fprintf(&xobjs, "/S%d %d 0 R ", i, ref)
			fmt.Fprintf(&calls, "/S%d Do\n", i)
			objs = append(objs, pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100]", "q Q"))
		}
		objs[2] = fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /XObject << %s>> >> >>", xobjs.String())
		objs[3] = pdftest.Stream("", calls.String())

		_, r := openWithReader(t, pdftest.Serialize(objs))
		// 3 large Forms (243 records) + 3 small Forms (3 records) = 6 entries (entry cap) and 246 total records.
		if len(r.formCache) != 6 {
			t.Fatalf("len(formCache) = %d, want 6 (3 large + 3 small capped by entry cap)", len(r.formCache))
		}
		if r.formCacheRecords != 246 {
			t.Fatalf("r.formCacheRecords = %d, want 246 (large Forms L3/L4 must not be cached past 243)", r.formCacheRecords)
		}
	})

	t.Run("textRunGroups capped document-wide in reader", func(t *testing.T) {
		prev := maxContentLangIssues
		maxContentLangIssues = 12
		t.Cleanup(func() { maxContentLangIssues = prev })

		var kids strings.Builder
		objs := []string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"", // 2: Pages
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
			pdftest.Stream("", "BT /Fn 12 Tf (x) Tj ET"),
		}
		for i := 0; i < 25; i++ {
			fmt.Fprintf(&kids, "%d 0 R ", 5+i)
			objs = append(objs, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /Font << /Fn 3 0 R >> >> >>")
		}
		objs[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count 25 >>", kids.String())

		cl, r := openWithReader(t, pdftest.Serialize(objs))
		if len(r.textRunGroups) != 12 || len(r.textRunOrder) != 12 {
			t.Fatalf("len(textRunGroups)=%d len(textRunOrder)=%d, want 12/12", len(r.textRunGroups), len(r.textRunOrder))
		}
		if cl.TextRuns.Failed != 25 || cl.TextRuns.DroppedFailures != 13 {
			t.Fatalf("Failed=%d DroppedFailures=%d, want 25/13", cl.TextRuns.Failed, cl.TextRuns.DroppedFailures)
		}

		// Undecided variant: 25 pages each with an undecided text run -> 12 stored + 13 dropped.
		objs[3] = pdftest.Stream("", "/Span << /Lang 1 >> BDC BT /Fn 12 Tf (x) Tj ET EMC")
		clU, rU := openWithReader(t, pdftest.Serialize(objs))
		if len(rU.textRunGroups) != 12 || len(rU.textRunOrder) != 12 {
			t.Fatalf("undecided len(textRunGroups)=%d len(textRunOrder)=%d, want 12/12", len(rU.textRunGroups), len(rU.textRunOrder))
		}
		if len(clU.TextRuns.Undecided) != 12 || clU.TextRuns.DroppedUndecided != 13 {
			t.Fatalf("Undecided=%d DroppedUndecided=%d, want 12/13", len(clU.TextRuns.Undecided), clU.TextRuns.DroppedUndecided)
		}
	})

	t.Run("streamCache decodes non-empty, empty, and unreadable streams only once", func(t *testing.T) {
		deflate := func(s string) string {
			var buf bytes.Buffer
			w := zlib.NewWriter(&buf)
			if _, err := w.Write([]byte(s)); err != nil {
				t.Fatal(err)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			return buf.String()
		}

		// Non-empty 1-byte ("\n") Flate stream with 200 extra dict keys referenced 10 times.
		var extraKeys strings.Builder
		for i := 0; i < 200; i++ {
			fmt.Fprintf(&extraKeys, "/K%d %d ", i, i)
		}
		refs10 := strings.Repeat("4 0 R ", 10)
		nonEmptyData := pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /Lang (en) >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents [%s] >>", refs10),
			pdftest.Stream("/Filter /FlateDecode "+extraKeys.String(), deflate("\n")),
		})
		_, r1 := openWithReader(t, nonEmptyData)
		if r1.streamDecodeCount != 1 {
			t.Fatalf("non-empty repeated Flate streamDecodeCount = %d, want 1", r1.streamDecodeCount)
		}

		// Empty Flate stream referenced 10 times.
		emptyData := pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /Lang (en) >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents [%s] >>", refs10),
			pdftest.Stream("/Filter /FlateDecode", deflate("")),
		})
		_, r2 := openWithReader(t, emptyData)
		if r2.streamDecodeCount != 1 {
			t.Fatalf("empty repeated Flate streamDecodeCount = %d, want 1", r2.streamDecodeCount)
		}

		// Corrupt/unreadable Flate stream referenced across 2 pages.
		badData := pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /Lang (en) >>",
			"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 5 0 R >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 5 0 R >>",
			pdftest.Stream("/Filter /FlateDecode", "XXXX"),
		})
		cl3, r3 := openWithReader(t, badData)
		if r3.streamDecodeCount != 1 {
			t.Fatalf("unreadable repeated Flate streamDecodeCount = %d, want 1", r3.streamDecodeCount)
		}
		if len(cl3.TextRuns.Undecided) != 2 || cl3.TextRuns.Undecided[0].Why != WhyContentUnreadable || cl3.TextRuns.Undecided[1].Why != WhyContentUnreadable {
			t.Fatalf("unreadable repeated Flate undecided = %+v, want 2 WhyContentUnreadable", cl3.TextRuns.Undecided)
		}

		// Cached stream hits must charge max(streamDecodeMinBytes, len(data)),
		// not a fixed 64 bytes: a 200-byte stream referenced 3 times spends
		// 600 bytes (> 450 budget), whereas 200 + 64 + 64 = 328 would fit.
		prevBudget := maxContentLangDecodedBytes
		maxContentLangDecodedBytes = 450
		t.Cleanup(func() { maxContentLangDecodedBytes = prevBudget })

		payload200 := strings.Repeat(" ", 177) + "BT /F1 12 Tf (x) Tj ET\n" // 200 bytes
		cachedChargeData := pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /Lang (en) >>",
			"<< /Type /Pages /Kids [3 0 R 4 0 R 5 0 R] /Count 3 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 7 0 R /Resources << /Font << /F1 6 0 R >> >> >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 7 0 R /Resources << /Font << /F1 6 0 R >> >> >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 7 0 R /Resources << /Font << /F1 6 0 R >> >> >>",
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
			pdftest.Stream("/Filter /FlateDecode", deflate(payload200)),
		})
		cl4, r4 := openWithReader(t, cachedChargeData)
		if r4.streamDecodeCount != 1 {
			t.Fatalf("cached byte-charge streamDecodeCount = %d, want 1", r4.streamDecodeCount)
		}
		if cl4.TextRuns.Passed != 2 || len(cl4.TextRuns.Undecided) != 1 || cl4.TextRuns.Undecided[0].Why != WhyContentLimit {
			t.Fatalf("cached byte-charge: Passed=%d Undecided=%+v, want Passed=2 and 1 WhyContentLimit", cl4.TextRuns.Passed, cl4.TextRuns.Undecided)
		}
	})
}

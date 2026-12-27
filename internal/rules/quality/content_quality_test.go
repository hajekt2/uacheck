package quality_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules/quality"
)

const plainHelvetica = "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>"

func runQualityRule(t *testing.T, fn func(context.Context, *facts.Document) (rule.Result, error), data []byte) rule.Result {
	t.Helper()
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatalf("facts.Open: %v", err)
	}
	res, err := fn(t.Context(), doc)
	if err != nil {
		t.Fatalf("rule returned error: %v", err)
	}
	for i := range res.Findings {
		if res.Findings[i].RuleID == "" {
			res.Findings[i].RuleID = res.RuleID
		}
	}
	if err := res.Complete(t.Context()); err != nil {
		t.Fatalf("Complete failed (rule=%s): %v", res.RuleID, err)
	}
	// Quality rules MUST NEVER emit OutcomeFail.
	if res.Outcome == rule.OutcomeFail || res.Counts.Failed > 0 {
		t.Fatalf("quality rule %s emitted fail: %+v", res.RuleID, res)
	}
	seenIDs := map[string]bool{}
	for _, f := range res.Findings {
		if f.Outcome == rule.OutcomeFail {
			t.Fatalf("quality rule %s emitted fail finding: %+v", res.RuleID, f)
		}
		if f.ID == "" || seenIDs[f.ID] {
			t.Fatalf("duplicate or empty finding ID %q in %s", f.ID, res.RuleID)
		}
		seenIDs[f.ID] = true
	}
	return res
}

func assertNoRawSecretLeak(t *testing.T, res rule.Result, secret string) {
	t.Helper()
	for _, f := range res.Findings {
		if strings.Contains(f.Message, secret) {
			t.Errorf("%s leaked secret %q in Message: %q", res.RuleID, secret, f.Message)
		}
		if len(f.Facts) > 0 {
			raw, _ := json.Marshal(f.Facts)
			if strings.Contains(string(raw), secret) {
				t.Errorf("%s leaked secret %q in Facts: %s", res.RuleID, secret, raw)
			}
		}
	}
}

func simplePagePDF(content string, structObjs ...string) []byte {
	rootExtra := ""
	if len(structObjs) > 0 {
		rootExtra = " /StructTreeRoot 6 0 R"
	}
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R" + rootExtra + " >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /StructParents 0 /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		pdftest.Stream("", content),
		plainHelvetica,
	}
	objects = append(objects, structObjs...)
	return pdftest.Serialize(objects)
}

func TestBodyTextNotArtifact(t *testing.T) {
	t.Run("warns on body artifact text with bbox and unique IDs", func(t *testing.T) {
		secret := "SecretBodyParagraphAlpha"
		content := "f s 0 0 10 10 re f h " +
			"/Artifact BMC BT /F1 12 Tf 20 100 Td (" + secret + ") Tj ET EMC " +
			"/Artifact BMC BT /F1 12 Tf 20 70 Td (SecondBodyLine) Tj ET EMC"
		res := runQualityRule(t, quality.BodyTextNotArtifact, simplePagePDF(content))
		if res.Outcome != rule.OutcomeWarn || res.Counts.Warned != 2 || len(res.Findings) != 2 {
			t.Fatalf("got %s counts=%+v findings=%d", res.Outcome, res.Counts, len(res.Findings))
		}
		for _, f := range res.Findings {
			if f.Code != "artifact-body-text" || f.Location.On != rule.OnPage || f.Location.Page != 1 || f.Location.BBox == nil {
				t.Errorf("unexpected finding: %+v", f)
			}
		}
		assertNoRawSecretLeak(t, res, secret)
	})

	t.Run("margins and non-letter artifacts are not applicable", func(t *testing.T) {
		content := "/Artifact BMC BT /F1 12 Tf 20 185 Td (Header) Tj ET EMC " +
			"/Artifact BMC BT /F1 12 Tf 20 5 Td (Footer) Tj ET EMC " +
			"/Artifact BMC BT /F1 12 Tf 20 100 Td (123-456) Tj ET EMC"
		res := runQualityRule(t, quality.BodyTextNotArtifact, simplePagePDF(content))
		if res.Outcome != rule.OutcomeNotApplicable || res.Counts != (rule.Counts{}) {
			t.Fatalf("got %s counts=%+v, want not_applicable", res.Outcome, res.Counts)
		}
	})

	t.Run("figure with Alt exempts overlapping body artifact text as pass", func(t *testing.T) {
		content := "/Figure << /MCID 0 >> BDC 10 80 120 50 re f EMC " +
			"/Artifact BMC BT /F1 12 Tf 20 100 Td (ChartLabel) Tj ET EMC"
		data := simplePagePDF(content,
			"<< /Type /StructTreeRoot /K [7 0 R] /ParentTree << /Nums [0 [7 0 R]] >> >>",
			"<< /Type /StructElem /S /Figure /P 6 0 R /Pg 3 0 R /Alt (Bar chart) /K 0 >>",
		)
		res := runQualityRule(t, quality.BodyTextNotArtifact, data)
		if res.Outcome != rule.OutcomePass || res.Counts.Passed != 1 || res.Counts.Warned != 0 {
			t.Fatalf("got %s counts=%+v, want pass(1)", res.Outcome, res.Counts)
		}
	})

	t.Run("form XObject body text is transformed into page space", func(t *testing.T) {
		data := pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> /XObject << /Fm1 6 0 R >> >> >>",
			pdftest.Stream("", "q 1 0 0 1 20 100 cm /Fm1 Do Q"),
			plainHelvetica,
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 30]",
				"/Artifact BMC BT /F1 12 Tf 0 0 Td (FormBody) Tj ET EMC"),
		})
		res := runQualityRule(t, quality.BodyTextNotArtifact, data)
		if res.Outcome != rule.OutcomeWarn || res.Counts.Warned != 1 {
			t.Fatalf("got %s counts=%+v, want warn(1)", res.Outcome, res.Counts)
		}
	})

	t.Run("missing page box yields undecided while keeping proven warning on readable page", func(t *testing.T) {
		data := pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 5 0 R /Resources << /Font << /F1 6 0 R >> >> >>",
			"<< /Type /Page /Parent 2 0 R >>", // missing MediaBox
			pdftest.Stream("", "/Artifact BMC BT /F1 12 Tf 20 100 Td (Body) Tj ET EMC"),
			plainHelvetica,
		})
		res := runQualityRule(t, quality.BodyTextNotArtifact, data)
		if res.Outcome != rule.OutcomeWarn || res.Counts.Warned != 1 {
			t.Fatalf("got %s counts=%+v, want warn(1)", res.Outcome, res.Counts)
		}
		hasUndecided := false
		for _, f := range res.Findings {
			if f.Outcome == rule.OutcomeUndecided && f.Location.Page == 2 {
				hasUndecided = true
			}
		}
		if !hasUndecided {
			t.Fatalf("expected undecided finding for page 2, got %+v", res.Findings)
		}
	})
}

func TestTaggedContentStaysOnPage(t *testing.T) {
	t.Run("on-page content passes", func(t *testing.T) {
		content := "/P << /MCID 0 >> BDC BT /F1 12 Tf 20 100 Td (Visible) Tj ET EMC " +
			"/Figure << /MCID 1 >> BDC 10 10 40 40 re f EMC"
		data := simplePagePDF(content,
			"<< /Type /StructTreeRoot /K [7 0 R 8 0 R] /ParentTree << /Nums [0 [7 0 R 8 0 R]] >> >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 0 >>",
			"<< /Type /StructElem /S /Figure /P 6 0 R /Pg 3 0 R /K 1 >>",
		)
		res := runQualityRule(t, quality.TaggedContentStaysOnPage, data)
		if res.Outcome != rule.OutcomePass || res.Counts.Passed != 2 || res.Counts.Warned != 0 {
			t.Fatalf("got %s counts=%+v, want pass(2)", res.Outcome, res.Counts)
		}
	})

	t.Run("off-page text, path, and image warn with element location and bbox", func(t *testing.T) {
		secret := "HiddenOffPageText"
		content := "f s 0 0 10 10 re f h " +
			"/P << /MCID 0 >> BDC BT /F1 12 Tf 250 100 Td (" + secret + ") Tj ET EMC " +
			"/Figure << /MCID 1 >> BDC 300 300 20 20 re f EMC " +
			"/Figure << /MCID 2 >> BDC q 20 0 0 20 -50 10 cm BI /W 1 /H 1 /CS /G /BPC 8 ID \x00 EI Q EMC " +
			"/P << /MCID 3 >> BDC BT /F1 12 Tf 250 50 Td (   ) Tj ET EMC" // whitespace-only off-page skipped
		data := simplePagePDF(content,
			"<< /Type /StructTreeRoot /K [7 0 R 8 0 R 9 0 R 10 0 R] /ParentTree << /Nums [0 [7 0 R 8 0 R 9 0 R 10 0 R]] >> >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 0 >>",
			"<< /Type /StructElem /S /Figure /P 6 0 R /Pg 3 0 R /K 1 >>",
			"<< /Type /StructElem /S /Figure /P 6 0 R /Pg 3 0 R /K 2 >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 3 >>",
		)
		res := runQualityRule(t, quality.TaggedContentStaysOnPage, data)
		if res.Outcome != rule.OutcomeWarn || res.Counts.Warned != 3 || len(res.Findings) != 3 {
			t.Fatalf("got %s counts=%+v findings=%+v", res.Outcome, res.Counts, res.Findings)
		}
		for _, f := range res.Findings {
			if f.Code != "content-outside-page" || f.Location.On != rule.OnElement || f.Location.Page != 1 || f.Location.BBox == nil {
				t.Errorf("unexpected finding: %+v", f)
			}
		}
		assertNoRawSecretLeak(t, res, secret)
	})

	t.Run("cropbox clips visible region", func(t *testing.T) {
		data := pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 6 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /CropBox [0 0 100 100] /StructParents 0 /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
			pdftest.Stream("", "/P << /MCID 0 >> BDC BT /F1 12 Tf 150 150 Td (CroppedOut) Tj ET EMC"),
			plainHelvetica,
			"<< /Type /StructTreeRoot /K [7 0 R] /ParentTree << /Nums [0 [7 0 R]] >> >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 0 >>",
		})
		res := runQualityRule(t, quality.TaggedContentStaysOnPage, data)
		if res.Outcome != rule.OutcomeWarn || res.Counts.Warned != 1 {
			t.Fatalf("got %s counts=%+v, want warn(1)", res.Outcome, res.Counts)
		}
	})

	t.Run("incomplete page tree yields undecided", func(t *testing.T) {
		data := pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 2 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>",
		})
		res := runQualityRule(t, quality.TaggedContentStaysOnPage, data)
		if res.Outcome != rule.OutcomeUndecided {
			t.Fatalf("got %s, want undecided", res.Outcome)
		}
	})
}

func TestTaggedTextNotOnlyWhitespace(t *testing.T) {
	t.Run("empty and whitespace-only text tags warn while real content passes", func(t *testing.T) {
		content := "/P << /MCID 0 >> BDC BT /F1 12 Tf 20 100 Td (Hello) Tj ET EMC " +
			"/P << /MCID 1 >> BDC BT /F1 12 Tf 20 80 Td (   \\240 ) Tj ET EMC " +
			"/P << /MCID 2 >> BDC 10 10 30 30 re f EMC"
		data := simplePagePDF(content,
			"<< /Type /StructTreeRoot /K [7 0 R 8 0 R 9 0 R 10 0 R 11 0 R 12 0 R 13 0 R 14 0 R] /ParentTree << /Nums [0 [7 0 R 8 0 R 11 0 R]] >> >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 0 >>",                  // readable text -> pass
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 1 >>",                  // whitespace-only -> warn
			"<< /Type /StructElem /S /H1 /P 6 0 R /K [] >>",                          // empty H1 -> warn
			"<< /Type /StructElem /S /P /P 6 0 R /Alt (Described) /K [] >>",          // Alt -> pass
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 2 >>",                  // visual path -> pass
			"<< /Type /StructElem /S /P /P 6 0 R /ActualText (Replacement) /K [] >>", // ActualText -> pass
			"<< /Type /StructElem /S /Div /P 6 0 R /K [] >>",                         // Div not in 19 roles -> ignored
			"<< /Type /StructElem /S /Private /P 6 0 R /K [15 0 R] >>",               // Private subtree skipped
			"<< /Type /StructElem /S /P /P 14 0 R /K [] >>",                          // inside Private -> skipped
		)
		res := runQualityRule(t, quality.TaggedTextNotOnlyWhitespace, data)
		if res.Outcome != rule.OutcomeWarn || res.Counts.Passed != 4 || res.Counts.Warned != 2 || len(res.Findings) != 2 {
			t.Fatalf("got %s counts=%+v findings=%+v", res.Outcome, res.Counts, res.Findings)
		}
		for _, f := range res.Findings {
			if f.Code != "whitespace-only-tag" || f.Location.On != rule.OnElement {
				t.Errorf("unexpected finding: %+v", f)
			}
		}
	})

	t.Run("all 19 text-bearing roles are checked", func(t *testing.T) {
		roles := []string{
			"H", "H1", "H2", "H3", "H4", "H5", "H6",
			"P", "Lbl", "Quote", "Note", "Reference", "BibEntry", "Code",
			"Annot", "L", "Table", "Caption", "BlockQuote",
		}
		var kids []string
		objs := []string{""} // placeholder for StructTreeRoot at obj 6
		for i, role := range roles {
			objNum := 7 + i
			kids = append(kids, fmt.Sprintf("%d 0 R", objNum))
			objs = append(objs, fmt.Sprintf("<< /Type /StructElem /S /%s /P 6 0 R /K [] >>", role))
		}
		objs[0] = fmt.Sprintf("<< /Type /StructTreeRoot /K [%s] >>", strings.Join(kids, " "))
		res := runQualityRule(t, quality.TaggedTextNotOnlyWhitespace, simplePagePDF("", objs...))
		if res.Outcome != rule.OutcomeWarn || res.Counts.Warned != 19 || len(res.Findings) != 19 {
			t.Fatalf("got %s counts=%+v findings=%d, want warn(19)", res.Outcome, res.Counts, len(res.Findings))
		}
	})

	t.Run("undecodable text yields undecided instead of false warn", func(t *testing.T) {
		data := pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 6 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /StructParents 0 /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
			pdftest.Stream("", "/P << /MCID 0 >> BDC BT /F1 12 Tf 20 100 Td <0001> Tj ET EMC"),
			"<< /Type /Font /Subtype /Type0 /BaseFont /Custom /Encoding /Identity-H /DescendantFonts [8 0 R] >>",
			"<< /Type /StructTreeRoot /K [7 0 R] /ParentTree << /Nums [0 [7 0 R]] >> >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 0 >>",
			"<< /Type /Font /Subtype /CIDFontType2 /BaseFont /Custom /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /FontDescriptor 9 0 R /DW 500 >>",
			"<< /Type /FontDescriptor /FontName /Custom /Flags 4 /Ascent 800 /Descent -200 >>",
		})
		res := runQualityRule(t, quality.TaggedTextNotOnlyWhitespace, data)
		if res.Outcome != rule.OutcomeUndecided || res.Counts.Warned != 0 {
			t.Fatalf("got %s counts=%+v, want undecided with 0 warnings", res.Outcome, res.Counts)
		}
	})
}

func TestLinkLikeTextTaggedLink(t *testing.T) {
	t.Run("URLs and emails outside Link warn while inside Link pass", func(t *testing.T) {
		secretEmail := "secret.person@private.example.org"
		secretURL := "https://secret-portal.example.org/docs"
		content := "/P << /MCID 0 >> BDC BT /F1 12 Tf 10 150 Td (Visit " + secretURL + ") Tj ET EMC " +
			"/P << /MCID 1 >> BDC BT /F1 12 Tf 10 120 Td (Mail " + secretEmail + ") Tj ET EMC " +
			"/Span << /MCID 2 >> BDC BT /F1 12 Tf 10 90 Td (www.example.com) Tj ET EMC " +
			"/Artifact BMC BT /F1 12 Tf 10 60 Td (https://artifact.example.org) Tj ET EMC " +
			"/P << /MCID 3 >> BDC BT /F1 12 Tf 300 60 Td (https://offpage.example.org) Tj ET EMC"
		data := simplePagePDF(content,
			"<< /Type /StructTreeRoot /K [7 0 R 8 0 R 9 0 R 11 0 R] /ParentTree << /Nums [0 [7 0 R 8 0 R 10 0 R 11 0 R]] >> >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 0 >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 1 >>",
			"<< /Type /StructElem /S /Link /P 6 0 R /K [10 0 R] >>",
			"<< /Type /StructElem /S /Span /P 9 0 R /Pg 3 0 R /K 2 >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 3 >>",
		)
		res := runQualityRule(t, quality.LinkLikeTextTaggedLink, data)
		if res.Outcome != rule.OutcomeWarn || res.Counts.Passed != 1 || res.Counts.Warned != 2 || len(res.Findings) != 2 {
			t.Fatalf("got %s counts=%+v findings=%+v", res.Outcome, res.Counts, res.Findings)
		}
		for _, f := range res.Findings {
			if f.Code != "untagged-link-text" || f.Location.On != rule.OnElement || f.Location.Page != 1 || f.Location.BBox == nil {
				t.Errorf("unexpected finding: %+v", f)
			}
		}
		assertNoRawSecretLeak(t, res, secretURL)
		assertNoRawSecretLeak(t, res, secretEmail)
	})

	t.Run("unresolved parent chain yields undecided", func(t *testing.T) {
		content := "/P << /MCID 0 >> BDC BT /F1 12 Tf 10 100 Td (https://example.org) Tj ET EMC"
		data := simplePagePDF(content,
			"<< /Type /StructTreeRoot /K [7 0 R] /ParentTree << /Nums [0 [7 0 R]] >> >>",
			"<< /Type /StructElem /S /P /P 8 0 R /Pg 3 0 R /K 0 >>",
			"<< /Type /StructElem /S /Div /P 7 0 R >>", // cycle in /P
		)
		res := runQualityRule(t, quality.LinkLikeTextTaggedLink, data)
		if res.Outcome != rule.OutcomeUndecided || res.Counts.Warned != 0 {
			t.Fatalf("got %s counts=%+v, want undecided", res.Outcome, res.Counts)
		}
	})
}

func TestQualityRulesRespectCancellation(t *testing.T) {
	data := simplePagePDF("/Artifact BMC BT /F1 12 Tf 20 100 Td (Hello) Tj ET EMC")
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	for name, fn := range map[string]func(context.Context, *facts.Document) (rule.Result, error){
		"body-text-not-artifact":          quality.BodyTextNotArtifact,
		"tagged-content-stays-on-page":    quality.TaggedContentStaysOnPage,
		"tagged-text-not-only-whitespace": quality.TaggedTextNotOnlyWhitespace,
		"link-like-text-tagged-link":      quality.LinkLikeTextTaggedLink,
	} {
		if _, err := fn(canceled, doc); !errors.Is(err, context.Canceled) {
			t.Errorf("%s: canceled err = %v, want context.Canceled", name, err)
		}
	}
}

func TestTaggedTextNotOnlyWhitespaceLosingGapNoDuplicateID(t *testing.T) {
	// Element /P with a losing tree gap (/K << /Type /Bogus >> -> kid-invalid) must
	// complete cleanly as OutcomeUndecided without duplicating (elem, kid-invalid)
	// between the element loop and c.Done().
	data := simplePagePDF("",
		"<< /Type /StructTreeRoot /K [7 0 R] >>",
		"<< /Type /StructElem /S /P /P 6 0 R /K << /Type /Bogus >> >>",
	)
	res := runQualityRule(t, quality.TaggedTextNotOnlyWhitespace, data)
	if res.Outcome != rule.OutcomeUndecided {
		t.Fatalf("got outcome %s, want undecided (findings=%+v)", res.Outcome, res.Findings)
	}
	if len(res.Findings) != 1 || res.Findings[0].Code != "kid-invalid" {
		t.Fatalf("got findings %+v, want single kid-invalid finding", res.Findings)
	}
}

func TestNestedArtifactAndMCIDIsolation(t *testing.T) {
	t.Run("nested Link MCID inside P does not warn on P", func(t *testing.T) {
		content := "/P << /MCID 0 >> BDC /Link << /MCID 1 >> BDC BT /F1 12 Tf 20 100 Td (https://example.com) Tj ET EMC EMC"
		data := simplePagePDF(content,
			"<< /Type /StructTreeRoot /K [7 0 R] /ParentTree << /Nums [0 [7 0 R 8 0 R]] >> >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K [0 8 0 R] >>",
			"<< /Type /StructElem /S /Link /P 7 0 R /Pg 3 0 R /K 1 >>",
		)
		res := runQualityRule(t, quality.LinkLikeTextTaggedLink, data)
		if res.Outcome != rule.OutcomePass || res.Counts.Passed != 1 || res.Counts.Warned != 0 {
			t.Fatalf("got %s counts=%+v findings=%+v, want pass=1 warn=0", res.Outcome, res.Counts, res.Findings)
		}
	})

	t.Run("nested Artifact inside P does not warn untagged-link-text on P", func(t *testing.T) {
		content := "/P << /MCID 0 >> BDC /Artifact BMC BT /F1 12 Tf 20 100 Td (https://example.com) Tj ET EMC EMC"
		data := simplePagePDF(content,
			"<< /Type /StructTreeRoot /K [7 0 R] /ParentTree << /Nums [0 [7 0 R]] >> >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 0 >>",
		)
		res := runQualityRule(t, quality.LinkLikeTextTaggedLink, data)
		if res.Outcome != rule.OutcomeNotApplicable || res.Counts.Warned != 0 {
			t.Fatalf("got %s counts=%+v findings=%+v, want not_applicable warn=0", res.Outcome, res.Counts, res.Findings)
		}
	})

	t.Run("empty P containing only nested Artifact warns whitespace-only-tag", func(t *testing.T) {
		content := "/P << /MCID 0 >> BDC /Artifact BMC BT /F1 12 Tf 20 100 Td (Decorative) Tj ET EMC EMC"
		data := simplePagePDF(content,
			"<< /Type /StructTreeRoot /K [7 0 R] /ParentTree << /Nums [0 [7 0 R]] >> >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 0 >>",
		)
		res := runQualityRule(t, quality.TaggedTextNotOnlyWhitespace, data)
		if res.Outcome != rule.OutcomeWarn || res.Counts.Warned != 1 {
			t.Fatalf("got %s counts=%+v, want warn=1", res.Outcome, res.Counts)
		}
	})

	t.Run("non-MCID non-Artifact nested Span still folds ActualText into P", func(t *testing.T) {
		content := "/P << /MCID 0 >> BDC /Span << /ActualText (https://example.com) >> BDC BT /F1 12 Tf 20 100 Td (link) Tj ET EMC EMC"
		data := simplePagePDF(content,
			"<< /Type /StructTreeRoot /K [7 0 R] /ParentTree << /Nums [0 [7 0 R]] >> >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 0 >>",
		)
		res := runQualityRule(t, quality.LinkLikeTextTaggedLink, data)
		if res.Outcome != rule.OutcomeWarn || res.Counts.Warned != 1 {
			t.Fatalf("got %s counts=%+v, want warn=1", res.Outcome, res.Counts)
		}
	})
}

func TestBodyTextNotArtifactFigureAltAndBBoxEdgeCases(t *testing.T) {
	content := "" +
		"/Figure << /MCID 0 >> BDC 10 40 160 120 re f EMC\n" +
		"/Artifact BMC BT /F1 12 Tf 20 100 Td (Chart label) Tj ET EMC\n"

	t.Run("Figure with empty Alt does not exempt body artifact text", func(t *testing.T) {
		data := simplePagePDF(content,
			"<< /Type /StructTreeRoot /K [7 0 R] >>",
			"<< /Type /StructElem /S /Figure /P 6 0 R /Pg 3 0 R /Alt () /K 0 >>",
		)
		res := runQualityRule(t, quality.BodyTextNotArtifact, data)
		if res.Outcome != rule.OutcomeWarn || res.Counts.Warned != 1 || res.Counts.Passed != 0 {
			t.Fatalf("got %s counts=%+v, want warn=1 pass=0", res.Outcome, res.Counts)
		}
	})

	t.Run("Figure with undecodable Alt yields undecided", func(t *testing.T) {
		data := simplePagePDF(content,
			"<< /Type /StructTreeRoot /K [7 0 R] >>",
			"<< /Type /StructElem /S /Figure /P 6 0 R /Pg 3 0 R /Alt <FEFF00> /K 0 >>",
		)
		res := runQualityRule(t, quality.BodyTextNotArtifact, data)
		if res.Outcome != rule.OutcomeUndecided || res.Counts.Passed != 0 || res.Counts.Warned != 0 {
			t.Fatalf("got %s counts=%+v findings=%+v, want undecided", res.Outcome, res.Counts, res.Findings)
		}
	})

	t.Run("Figure with valid Alt and unreadable Layout attribute yields undecided", func(t *testing.T) {
		artOnly := "/Artifact BMC BT /F1 12 Tf 20 100 Td (Chart label) Tj ET EMC\n"
		data := simplePagePDF(artOnly,
			"<< /Type /StructTreeRoot /K [7 0 R] >>",
			"<< /Type /StructElem /S /Figure /P 6 0 R /Pg 3 0 R /Alt (Chart) /A 42 >>",
		)
		res := runQualityRule(t, quality.BodyTextNotArtifact, data)
		if res.Outcome != rule.OutcomeUndecided || res.Counts.Warned != 0 {
			t.Fatalf("got %s counts=%+v findings=%+v, want undecided", res.Outcome, res.Counts, res.Findings)
		}
	})
}

func TestTaggedTextNotOnlyWhitespaceUndecodableAndCorruptActualText(t *testing.T) {
	t.Run("undecodable Alt on empty P yields undecided", func(t *testing.T) {
		data := simplePagePDF("",
			"<< /Type /StructTreeRoot /K [7 0 R] >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Alt <FEFF00> >>",
		)
		res := runQualityRule(t, quality.TaggedTextNotOnlyWhitespace, data)
		if res.Outcome != rule.OutcomeUndecided || res.Counts.Passed != 0 || res.Counts.Warned != 0 {
			t.Fatalf("got %s counts=%+v, want undecided", res.Outcome, res.Counts)
		}
	})

	t.Run("undecodable ActualText on empty P yields undecided", func(t *testing.T) {
		data := simplePagePDF("",
			"<< /Type /StructTreeRoot /K [7 0 R] >>",
			"<< /Type /StructElem /S /P /P 6 0 R /ActualText <FEFF00> >>",
		)
		res := runQualityRule(t, quality.TaggedTextNotOnlyWhitespace, data)
		if res.Outcome != rule.OutcomeUndecided || res.Counts.Passed != 0 || res.Counts.Warned != 0 {
			t.Fatalf("got %s counts=%+v, want undecided", res.Outcome, res.Counts)
		}
	})

	t.Run("undecodable ActualText on marked-content sequence yields undecided", func(t *testing.T) {
		content := "/P << /MCID 0 /ActualText <FEFF00> >> BDC BT /F1 12 Tf 20 100 Td ( ) Tj ET EMC"
		data := simplePagePDF(content,
			"<< /Type /StructTreeRoot /K [7 0 R] >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 0 >>",
		)
		res := runQualityRule(t, quality.TaggedTextNotOnlyWhitespace, data)
		if res.Outcome != rule.OutcomeUndecided || res.Counts.Passed != 0 || res.Counts.Warned != 0 {
			t.Fatalf("got %s counts=%+v, want undecided", res.Outcome, res.Counts)
		}
	})

	t.Run("empty ActualText with unreadable page content stream yields undecided", func(t *testing.T) {
		// Page 1 content stream declares FlateDecode with corrupt payload so PageContent cannot read it.
		data := pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 5 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R >>",
			pdftest.Stream("/Filter /FlateDecode", "not-valid-zlib-bytes"),
			"<< /Type /StructTreeRoot /K [6 0 R] >>",
			"<< /Type /StructElem /S /P /P 5 0 R /Pg 3 0 R /ActualText () /K 0 >>",
		})
		res := runQualityRule(t, quality.TaggedTextNotOnlyWhitespace, data)
		if res.Outcome != rule.OutcomeUndecided || res.Counts.Warned != 0 {
			t.Fatalf("got %s counts=%+v findings=%+v, want undecided", res.Outcome, res.Counts, res.Findings)
		}
	})
}

func TestTJTrailingKerningDoesNotShiftEarlierString(t *testing.T) {
	content := "/P << /MCID 0 >> BDC BT /F1 12 Tf 50 100 Td [(Hello) 100 500000] TJ ET EMC"
	data := simplePagePDF(content,
		"<< /Type /StructTreeRoot /K [7 0 R] /ParentTree << /Nums [0 [7 0 R]] >> >>",
		"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 0 >>",
	)
	res := runQualityRule(t, quality.TaggedContentStaysOnPage, data)
	if res.Outcome != rule.OutcomePass || res.Counts.Passed != 1 || res.Counts.Warned != 0 {
		t.Fatalf("got %s counts=%+v findings=%+v, want pass=1 warn=0", res.Outcome, res.Counts, res.Findings)
	}
}

func TestUnownedNestedMCIDSequences(t *testing.T) {
	t.Run("Form with MCID 0 and no StructParents inside P passes whitespace", func(t *testing.T) {
		data := pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 7 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /StructParents 0 /Resources << /XObject << /Fm0 6 0 R >> >> /Contents 4 0 R >>",
			pdftest.Stream("", "/P << /MCID 0 >> BDC /Fm0 Do EMC"),
			plainHelvetica,
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 200 200] /Resources << /Font << /F1 5 0 R >> >>",
				"/P << /MCID 0 >> BDC BT /F1 12 Tf 20 100 Td (Hello) Tj ET EMC"),
			"<< /Type /StructTreeRoot /K [8 0 R] /ParentTree << /Nums [0 [8 0 R]] >> >>",
			"<< /Type /StructElem /S /P /P 7 0 R /Pg 3 0 R /K 0 >>",
		})
		res := runQualityRule(t, quality.TaggedTextNotOnlyWhitespace, data)
		if res.Outcome != rule.OutcomePass || res.Counts.Passed != 1 || res.Counts.Warned != 0 {
			t.Fatalf("got %s counts=%+v findings=%+v, want pass=1 warn=0", res.Outcome, res.Counts, res.Findings)
		}
	})

	t.Run("Form with MCID 0 and no StructParents painting URL inside Link passes link rule", func(t *testing.T) {
		data := pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 7 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /StructParents 0 /Resources << /XObject << /Fm0 6 0 R >> >> /Contents 4 0 R >>",
			pdftest.Stream("", "/Link << /MCID 0 >> BDC /Fm0 Do EMC"),
			plainHelvetica,
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 200 200] /Resources << /Font << /F1 5 0 R >> >>",
				"/P << /MCID 0 >> BDC BT /F1 12 Tf 20 100 Td (https://example.com) Tj ET EMC"),
			"<< /Type /StructTreeRoot /K [8 0 R] /ParentTree << /Nums [0 [8 0 R]] >> >>",
			"<< /Type /StructElem /S /Link /P 7 0 R /Pg 3 0 R /K 0 >>",
		})
		res := runQualityRule(t, quality.LinkLikeTextTaggedLink, data)
		if res.Outcome != rule.OutcomePass || res.Counts.Passed != 1 || res.Counts.Warned != 0 {
			t.Fatalf("got %s counts=%+v findings=%+v, want pass=1 warn=0", res.Outcome, res.Counts, res.Findings)
		}
	})

	t.Run("unreferenced inner Span MCID inside P folds into P for whitespace", func(t *testing.T) {
		content := "/P << /MCID 0 >> BDC /Span << /MCID 1 >> BDC BT /F1 12 Tf 20 100 Td (Hello) Tj ET EMC EMC"
		data := simplePagePDF(content,
			"<< /Type /StructTreeRoot /K [7 0 R] /ParentTree << /Nums [0 [7 0 R]] >> >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 0 >>",
		)
		res := runQualityRule(t, quality.TaggedTextNotOnlyWhitespace, data)
		if res.Outcome != rule.OutcomePass || res.Counts.Passed != 1 || res.Counts.Warned != 0 {
			t.Fatalf("got %s counts=%+v findings=%+v, want pass=1 warn=0", res.Outcome, res.Counts, res.Findings)
		}
	})

	t.Run("unknown ParentTree ownership on nested MCID yields undecided rather than false warn", func(t *testing.T) {
		data := pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 7 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /StructParents 0 /Resources << /XObject << /Fm0 6 0 R >> >> /Contents 4 0 R >>",
			pdftest.Stream("", "/P << /MCID 0 >> BDC /Fm0 Do EMC"),
			plainHelvetica,
			// Invalid non-integer StructParents on Form makes inner MCID ownership unknown.
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 200 200] /StructParents (bad) /Resources << /Font << /F1 5 0 R >> >>",
				"/P << /MCID 0 >> BDC BT /F1 12 Tf 20 100 Td (Hello) Tj ET EMC"),
			"<< /Type /StructTreeRoot /K [8 0 R] /ParentTree << /Nums [0 [8 0 R]] >> >>",
			"<< /Type /StructElem /S /P /P 7 0 R /Pg 3 0 R /K 0 >>",
		})
		res := runQualityRule(t, quality.TaggedTextNotOnlyWhitespace, data)
		if res.Outcome != rule.OutcomeUndecided || res.Counts.Warned != 0 {
			t.Fatalf("got %s counts=%+v findings=%+v, want undecided warn=0", res.Outcome, res.Counts, res.Findings)
		}
	})
}

func TestIncompleteCodesSetBoxWhyForBothRules(t *testing.T) {
	// Type0 font with /90ms-RKSJ-H CMap and no ToUnicode yields
	// incomplete text codes (!seg.codes.Complete). Both tagged-content-stays-on-page
	// and link-like-text-tagged-link must return undecided (not not_applicable).
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 8 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /StructParents 0 /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
		pdftest.Stream("", "/P << /MCID 0 >> BDC BT /F1 12 Tf 20 100 Td <82A0> Tj ET EMC"),
		"<< /Type /Font /Subtype /Type0 /BaseFont /KozMinPro-Regular /Encoding /90ms-RKSJ-H /DescendantFonts [6 0 R] >>",
		"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /KozMinPro-Regular /CIDSystemInfo << /Registry (Adobe) /Ordering (Japan1) /Supplement 2 >> /FontDescriptor 7 0 R /DW 1000 >>",
		"<< /Type /FontDescriptor /FontName /KozMinPro-Regular /Ascent 880 /Descent -120 /FontBBox [0 -120 1000 880] >>",
		"<< /Type /StructTreeRoot /K [9 0 R] /ParentTree << /Nums [0 [9 0 R]] >> >>",
		"<< /Type /StructElem /S /P /P 8 0 R /Pg 3 0 R /K 0 >>",
	})
	for name, fn := range map[string]func(context.Context, *facts.Document) (rule.Result, error){
		"tagged-content-stays-on-page": quality.TaggedContentStaysOnPage,
		"link-like-text-tagged-link":   quality.LinkLikeTextTaggedLink,
	} {
		res := runQualityRule(t, fn, data)
		if res.Outcome != rule.OutcomeUndecided {
			t.Errorf("%s: got %s findings=%+v, want undecided", name, res.Outcome, res.Findings)
		}
	}
}

func TestEmptyAltOnMarkedContentDoesNotHideText(t *testing.T) {
	// /P << /MCID 0 /Alt () >> BDC (Hello) Tj EMC must treat empty
	// /Alt as absent so visible text (Hello) passes whitespace check.
	content := "/P << /MCID 0 /Alt () >> BDC BT /F1 12 Tf 20 100 Td (Hello) Tj ET EMC"
	data := simplePagePDF(content,
		"<< /Type /StructTreeRoot /K [7 0 R] /ParentTree << /Nums [0 [7 0 R]] >> >>",
		"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 0 >>",
	)
	res := runQualityRule(t, quality.TaggedTextNotOnlyWhitespace, data)
	if res.Outcome != rule.OutcomePass || res.Counts.Passed != 1 || res.Counts.Warned != 0 {
		t.Fatalf("got %s counts=%+v findings=%+v, want pass=1 warn=0", res.Outcome, res.Counts, res.Findings)
	}
}

func TestMarkedContentMissingOrNonPagePgYieldsUndecided(t *testing.T) {
	// MCID element with no /Pg or non-page /Pg must return undecided,
	// not warn whitespace-only-tag.
	t.Run("missing Pg", func(t *testing.T) {
		content := "/P << /MCID 0 >> BDC BT /F1 12 Tf 20 100 Td (Hello) Tj ET EMC"
		data := simplePagePDF(content,
			"<< /Type /StructTreeRoot /K [7 0 R] >>",
			"<< /Type /StructElem /S /P /P 6 0 R /K 0 >>",
		)
		res := runQualityRule(t, quality.TaggedTextNotOnlyWhitespace, data)
		if res.Outcome != rule.OutcomeUndecided || res.Counts.Warned != 0 {
			t.Fatalf("missing /Pg: got %s counts=%+v findings=%+v, want undecided", res.Outcome, res.Counts, res.Findings)
		}
	})

	t.Run("non-page Pg", func(t *testing.T) {
		content := "/P << /MCID 0 >> BDC BT /F1 12 Tf 20 100 Td (Hello) Tj ET EMC"
		data := simplePagePDF(content,
			"<< /Type /StructTreeRoot /K [7 0 R] >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 5 0 R /K 0 >>", // obj 5 is a Font, not a Page
		)
		res := runQualityRule(t, quality.TaggedTextNotOnlyWhitespace, data)
		if res.Outcome != rule.OutcomeUndecided || res.Counts.Warned != 0 {
			t.Fatalf("non-page /Pg: got %s counts=%+v findings=%+v, want undecided", res.Outcome, res.Counts, res.Findings)
		}
	})
}

func TestQualityRuleMutationCoverage(t *testing.T) {
	t.Run("doubt deduplication on same page", func(t *testing.T) {
		// Two sequences on page 1 both failing text decode must deduplicate to 1 undecided finding.
		content := "" +
			"/P << /MCID 0 >> BDC BT /F1 12 Tf 20 100 Td <00> Tj ET EMC\n" +
			"/P << /MCID 1 >> BDC BT /F1 12 Tf 20 80 Td <00> Tj ET EMC\n"
		data := simplePagePDF(content,
			"<< /Type /StructTreeRoot /K [7 0 R] /ParentTree << /Nums [0 [7 0 R 7 0 R]] >> >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K [0 1] >>",
		)
		res := runQualityRule(t, quality.LinkLikeTextTaggedLink, data)
		if res.Outcome != rule.OutcomeUndecided || len(res.Findings) != 1 {
			t.Fatalf("expected 1 deduplicated undecided finding, got %s len=%d findings=%+v", res.Outcome, len(res.Findings), res.Findings)
		}
	})

	t.Run("doubt cap at 100 pages drops extras cleanly", func(t *testing.T) {
		const nPages = 105
		// Objects: 1=Catalog, 2=Pages, 3=Font, 4=ContentStream, 5..(4+nPages)=Pages (missing MediaBox -> undecided per page).
		var kids []string
		for i := range nPages {
			kids = append(kids, fmt.Sprintf("%d 0 R", 5+i))
		}
		objs := []string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), nPages),
			plainHelvetica,
			pdftest.Stream("", ""),
		}
		for range nPages {
			objs = append(objs, "<< /Type /Page /Parent 2 0 R /Contents 4 0 R >>")
		}
		res := runQualityRule(t, quality.BodyTextNotArtifact, pdftest.Serialize(objs))
		if res.Outcome != rule.OutcomeUndecided || len(res.Findings) != 100 || res.Dropped[rule.OutcomeUndecided] != 5 {
			t.Fatalf("doubt cap: outcome=%s findings=%d dropped=%v, want undecided findings=100 dropped=5",
				res.Outcome, len(res.Findings), res.Dropped)
		}
	})

	t.Run("sequence index keeps element finding IDs unique for multiple sequences on same page", func(t *testing.T) {
		content := "" +
			"/P << /MCID 0 >> BDC BT /F1 12 Tf 300 100 Td (Off1) Tj ET EMC\n" +
			"/P << /MCID 1 >> BDC BT /F1 12 Tf 300 80 Td (Off2) Tj ET EMC\n"
		data := simplePagePDF(content,
			"<< /Type /StructTreeRoot /K [7 0 R] /ParentTree << /Nums [0 [7 0 R 7 0 R]] >> >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K [0 1] >>",
		)
		res := runQualityRule(t, quality.TaggedContentStaysOnPage, data)
		if res.Outcome != rule.OutcomeWarn || res.Counts.Warned != 2 || len(res.Findings) != 2 {
			t.Fatalf("got %s counts=%+v findings=%+v, want 2 unique warnings", res.Outcome, res.Counts, res.Findings)
		}
		if res.Findings[0].ID == res.Findings[1].ID {
			t.Fatalf("expected distinct IDs for two sequences on same element, got %q", res.Findings[0].ID)
		}
	})

	t.Run("artifact inheritance skips nested MCIDs in outside-page and link rules", func(t *testing.T) {
		content := "" +
			"/Artifact BMC /P << /MCID 0 >> BDC BT /F1 12 Tf 300 100 Td (https://art.example.org) Tj ET EMC EMC\n" +
			"/Artifact BMC /P << /MCID 1 >> BDC BT /F1 12 Tf 20 100 Td (https://art2.example.org) Tj ET EMC EMC\n"
		data := simplePagePDF(content,
			"<< /Type /StructTreeRoot /K [7 0 R] /ParentTree << /Nums [0 [7 0 R 7 0 R]] >> >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K [0 1] >>",
		)
		offRes := runQualityRule(t, quality.TaggedContentStaysOnPage, data)
		if offRes.Outcome != rule.OutcomeNotApplicable || offRes.Counts.Warned != 0 {
			t.Fatalf("outside-page under artifact: got %s counts=%+v, want not_applicable", offRes.Outcome, offRes.Counts)
		}
		linkRes := runQualityRule(t, quality.LinkLikeTextTaggedLink, data)
		if linkRes.Outcome != rule.OutcomeNotApplicable || linkRes.Counts.Warned != 0 {
			t.Fatalf("link rule under artifact: got %s counts=%+v, want not_applicable", linkRes.Outcome, linkRes.Counts)
		}
	})

	t.Run("Alt precedence on link-like-text-tagged-link", func(t *testing.T) {
		// Alt with URL over plain text -> warn; Alt with plain text over URL -> not_applicable.
		altURL := "/P << /MCID 0 /Alt (https://alt.example.org) >> BDC BT /F1 12 Tf 20 100 Td (plain) Tj ET EMC"
		data1 := simplePagePDF(altURL,
			"<< /Type /StructTreeRoot /K [7 0 R] /ParentTree << /Nums [0 [7 0 R]] >> >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 0 >>",
		)
		res1 := runQualityRule(t, quality.LinkLikeTextTaggedLink, data1)
		if res1.Outcome != rule.OutcomeWarn || res1.Counts.Warned != 1 {
			t.Fatalf("Alt URL precedence: got %s counts=%+v, want warn=1", res1.Outcome, res1.Counts)
		}

		altPlain := "/P << /MCID 0 /Alt (plain label) >> BDC BT /F1 12 Tf 20 100 Td (https://body.example.org) Tj ET EMC"
		data2 := simplePagePDF(altPlain,
			"<< /Type /StructTreeRoot /K [7 0 R] /ParentTree << /Nums [0 [7 0 R]] >> >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 0 >>",
		)
		res2 := runQualityRule(t, quality.LinkLikeTextTaggedLink, data2)
		if res2.Outcome != rule.OutcomeNotApplicable || res2.Counts.Warned != 0 {
			t.Fatalf("Alt plain precedence: got %s counts=%+v, want not_applicable", res2.Outcome, res2.Counts)
		}
	})

	t.Run("undecodable text triggers undecided in outside-page and link rules", func(t *testing.T) {
		offContent := "/P << /MCID 0 >> BDC BT /F1 12 Tf 300 100 Td <00> Tj ET EMC"
		offData := simplePagePDF(offContent,
			"<< /Type /StructTreeRoot /K [7 0 R] /ParentTree << /Nums [0 [7 0 R]] >> >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 0 >>",
		)
		offRes := runQualityRule(t, quality.TaggedContentStaysOnPage, offData)
		if offRes.Outcome != rule.OutcomeUndecided {
			t.Fatalf("off-page undecodable text: got %s, want undecided", offRes.Outcome)
		}

		onContent := "/P << /MCID 0 >> BDC BT /F1 12 Tf 20 100 Td <00> Tj ET EMC"
		onData := simplePagePDF(onContent,
			"<< /Type /StructTreeRoot /K [7 0 R] /ParentTree << /Nums [0 [7 0 R]] >> >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 0 >>",
		)
		onRes := runQualityRule(t, quality.LinkLikeTextTaggedLink, onData)
		if onRes.Outcome != rule.OutcomeUndecided {
			t.Fatalf("on-page undecodable text: got %s, want undecided", onRes.Outcome)
		}
	})

	t.Run("whitespace rule passes Annotation OBJR, skips Private child, and marks unclosed sequence undecided", func(t *testing.T) {
		// Annotation OBJR on Annot element -> pass.
		annotPDF := pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 6 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [5 0 R] /Contents 4 0 R >>",
			pdftest.Stream("", ""),
			"<< /Type /Annot /Subtype /Text /Rect [10 10 30 30] /Contents (Note) >>",
			"<< /Type /StructTreeRoot /K [7 0 R] >>",
			"<< /Type /StructElem /S /Annot /P 6 0 R /Pg 3 0 R /K << /Type /OBJR /Pg 3 0 R /Obj 5 0 R >> >>",
		})
		annotRes := runQualityRule(t, quality.TaggedTextNotOnlyWhitespace, annotPDF)
		if annotRes.Outcome != rule.OutcomePass || annotRes.Counts.Passed != 1 {
			t.Fatalf("Annot OBJR: got %s counts=%+v, want pass=1", annotRes.Outcome, annotRes.Counts)
		}

		// P whose only non-empty descendant is inside Private -> warn whitespace-only-tag.
		privContent := "/P << /MCID 0 >> BDC BT /F1 12 Tf 20 100 Td (Hidden) Tj ET EMC"
		privData := simplePagePDF(privContent,
			"<< /Type /StructTreeRoot /K [7 0 R] >>",
			"<< /Type /StructElem /S /P /P 6 0 R /K [8 0 R] >>",
			"<< /Type /StructElem /S /Private /P 7 0 R /K [9 0 R] >>",
			"<< /Type /StructElem /S /P /P 8 0 R /Pg 3 0 R /K 0 >>",
		)
		privRes := runQualityRule(t, quality.TaggedTextNotOnlyWhitespace, privData)
		if privRes.Outcome != rule.OutcomeWarn || privRes.Counts.Warned != 1 {
			t.Fatalf("Private child only: got %s counts=%+v, want warn=1", privRes.Outcome, privRes.Counts)
		}

		// Unclosed sequence (missing EMC) with only whitespace -> undecided (not warn).
		unclosedContent := "/P << /MCID 0 >> BDC BT /F1 12 Tf 20 100 Td (   ) Tj ET"
		unclosedData := simplePagePDF(unclosedContent,
			"<< /Type /StructTreeRoot /K [7 0 R] >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 0 >>",
		)
		unclosedRes := runQualityRule(t, quality.TaggedTextNotOnlyWhitespace, unclosedData)
		if unclosedRes.Outcome != rule.OutcomeUndecided || unclosedRes.Counts.Warned != 0 {
			t.Fatalf("unclosed sequence: got %s counts=%+v, want undecided warn=0", unclosedRes.Outcome, unclosedRes.Counts)
		}
	})
}

func TestDuplicateMCIDDoesNotTruncatePageContent(t *testing.T) {
	// Duplicate MCID 0 emits a non-fatal diagnostic while c.Complete==true.
	// Subsequent content on the same page (MCID 1 text, body artifact text, untagged URL,
	// and off-page tagged text) must NOT be dropped.
	content := "" +
		"/P << /MCID 0 >> BDC BT /F1 12 Tf 20 120 Td (First) Tj ET EMC\n" +
		"/P << /MCID 0 >> BDC BT /F1 12 Tf 20 110 Td (Dup) Tj ET EMC\n" +
		"/P << /MCID 1 >> BDC BT /F1 12 Tf 20 100 Td (Visible) Tj ET EMC\n" +
		"/Artifact BMC BT /F1 12 Tf 20 90 Td (Artifact body) Tj ET EMC\n" +
		"/P << /MCID 2 >> BDC BT /F1 12 Tf 20 80 Td (https://example.org) Tj ET EMC\n" +
		"/P << /MCID 3 >> BDC BT /F1 12 Tf 300 80 Td (OffPage) Tj ET EMC\n"
	data := simplePagePDF(content,
		"<< /Type /StructTreeRoot /K [7 0 R 8 0 R 9 0 R 10 0 R] /ParentTree << /Nums [0 [7 0 R 8 0 R 9 0 R 10 0 R]] >> >>",
		"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 0 >>",
		"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 1 >>",
		"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 2 >>",
		"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 3 >>",
	)
	ws := runQualityRule(t, quality.TaggedTextNotOnlyWhitespace, data)
	if ws.Outcome != rule.OutcomePass || ws.Counts.Passed != 4 || ws.Counts.Warned != 0 {
		t.Fatalf("whitespace after dup MCID: got %s counts=%+v findings=%+v, want pass=4 warn=0", ws.Outcome, ws.Counts, ws.Findings)
	}
	art := runQualityRule(t, quality.BodyTextNotArtifact, data)
	if art.Outcome != rule.OutcomeWarn || art.Counts.Warned != 1 {
		t.Fatalf("artifact after dup MCID: got %s counts=%+v, want warn=1", art.Outcome, art.Counts)
	}
	link := runQualityRule(t, quality.LinkLikeTextTaggedLink, data)
	if link.Outcome != rule.OutcomeWarn || link.Counts.Warned != 1 {
		t.Fatalf("link after dup MCID: got %s counts=%+v, want warn=1", link.Outcome, link.Counts)
	}
	off := runQualityRule(t, quality.TaggedContentStaysOnPage, data)
	if off.Outcome != rule.OutcomeWarn || off.Counts.Warned != 1 {
		t.Fatalf("off-page after dup MCID: got %s counts=%+v, want warn=1", off.Outcome, off.Counts)
	}
}

func TestFormMCIDWithoutStmFindsOwnedFormContent(t *testing.T) {
	// /P has /Pg 3 0 R /K 0 (no /MCR /Stm), while MCID 0 lives inside
	// Form XObject /Fm0 with /StructParents 1 mapped by ParentTree to /P. Must pass,
	// not falsely warn whitespace-only-tag.
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 7 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << /XObject << /Fm0 6 0 R >> >> /Contents 4 0 R >>",
		pdftest.Stream("", "/Fm0 Do"),
		plainHelvetica,
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 200 200] /StructParents 1 /Resources << /Font << /F1 5 0 R >> >>",
			"/P << /MCID 0 >> BDC BT /F1 12 Tf 20 100 Td (Inside form) Tj ET EMC"),
		"<< /Type /StructTreeRoot /K [8 0 R] /ParentTree << /Nums [1 [8 0 R]] >> >>",
		"<< /Type /StructElem /S /P /P 7 0 R /Pg 3 0 R /K 0 >>",
	})
	res := runQualityRule(t, quality.TaggedTextNotOnlyWhitespace, data)
	if res.Outcome != rule.OutcomePass || res.Counts.Passed != 1 || res.Counts.Warned != 0 {
		t.Fatalf("Form MCID without /Stm: got %s counts=%+v findings=%+v, want pass=1 warn=0", res.Outcome, res.Counts, res.Findings)
	}

	// Also verify MCR whose /Stm points to the page content stream (or an outer wrapper
	// stream) while the actual MCID is painted in an inner Form owned by /P via ParentTree.
	dataWrap := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 7 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << /XObject << /Fm0 6 0 R >> >> /Contents 4 0 R >>",
		pdftest.Stream("", "/Fm0 Do"),
		plainHelvetica,
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 200 200] /StructParents 1 /Resources << /Font << /F1 5 0 R >> >>",
			"/P << /MCID 0 >> BDC BT /F1 12 Tf 20 100 Td (Inside nested form) Tj ET EMC"),
		"<< /Type /StructTreeRoot /K [8 0 R] /ParentTree << /Nums [1 [8 0 R]] >> >>",
		"<< /Type /StructElem /S /P /P 7 0 R /Pg 3 0 R /K << /Type /MCR /Pg 3 0 R /Stm 4 0 R /MCID 0 >> >>",
	})
	resWrap := runQualityRule(t, quality.TaggedTextNotOnlyWhitespace, dataWrap)
	if resWrap.Outcome != rule.OutcomePass || resWrap.Counts.Passed != 1 || resWrap.Counts.Warned != 0 {
		t.Fatalf("Form MCID with outer /Stm: got %s counts=%+v findings=%+v, want pass=1 warn=0", resWrap.Outcome, resWrap.Counts, resWrap.Findings)
	}
}

func TestBrokenParentTreeOwnerAndSameOwnerNestedMCID(t *testing.T) {
	// 1) Missing object (99 0 R), object 0 (0 0 R), or non-StructElem (Page 3 0 R)
	//    as ParentTree owner must yield OwnerState=Unknown -> undecided, never false warn.
	for name, ptEntry := range map[string]string{
		"missing ref 99 0 R": "99 0 R",
		"zero ref 0 0 R":     "0 0 R",
		"page object 3 0 R":  "3 0 R",
	} {
		t.Run(name, func(t *testing.T) {
			content := "/P << /MCID 0 >> BDC /Span << /MCID 1 >> BDC BT /F1 12 Tf 20 100 Td (https://example.org) Tj ET EMC EMC"
			data := simplePagePDF(content,
				fmt.Sprintf("<< /Type /StructTreeRoot /K [7 0 R] /ParentTree << /Nums [0 [7 0 R %s]] >> >>", ptEntry),
				"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 0 >>",
			)
			ws := runQualityRule(t, quality.TaggedTextNotOnlyWhitespace, data)
			if ws.Outcome != rule.OutcomeUndecided || ws.Counts.Warned != 0 {
				t.Errorf("%s whitespace: got %s counts=%+v findings=%+v, want undecided warn=0", name, ws.Outcome, ws.Counts, ws.Findings)
			}
			link := runQualityRule(t, quality.LinkLikeTextTaggedLink, data)
			if link.Outcome != rule.OutcomeUndecided || link.Counts.Warned != 0 {
				t.Errorf("%s link: got %s counts=%+v findings=%+v, want undecided warn=0", name, link.Outcome, link.Counts, link.Findings)
			}
		})
	}

	// 2) Same-owner nested MCID ([7 0 R 7 0 R]): inner sequence has the same owner as
	//    enclosing sequence, so it folds into parent (pass whitespace, single link warning/pass).
	t.Run("same owner nested MCID folds into parent", func(t *testing.T) {
		content := "/P << /MCID 0 >> BDC /Span << /MCID 1 >> BDC BT /F1 12 Tf 20 100 Td (Hello) Tj ET EMC EMC"
		data := simplePagePDF(content,
			"<< /Type /StructTreeRoot /K [7 0 R] /ParentTree << /Nums [0 [7 0 R 7 0 R]] >> >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 0 >>",
		)
		ws := runQualityRule(t, quality.TaggedTextNotOnlyWhitespace, data)
		if ws.Outcome != rule.OutcomePass || ws.Counts.Passed != 1 || ws.Counts.Warned != 0 {
			t.Fatalf("same-owner whitespace: got %s counts=%+v findings=%+v, want pass=1 warn=0", ws.Outcome, ws.Counts, ws.Findings)
		}

		linkContent := "/Link << /MCID 0 >> BDC /Span << /MCID 1 >> BDC BT /F1 12 Tf 20 100 Td (https://example.org) Tj ET EMC EMC"
		linkData := simplePagePDF(linkContent,
			"<< /Type /StructTreeRoot /K [7 0 R] /ParentTree << /Nums [0 [7 0 R 7 0 R]] >> >>",
			"<< /Type /StructElem /S /Link /P 6 0 R /Pg 3 0 R /K 0 >>",
		)
		linkRes := runQualityRule(t, quality.LinkLikeTextTaggedLink, linkData)
		if linkRes.Outcome != rule.OutcomePass || linkRes.Counts.Passed != 1 || linkRes.Counts.Warned != 0 {
			t.Fatalf("same-owner link pass: got %s counts=%+v findings=%+v, want pass=1 warn=0", linkRes.Outcome, linkRes.Counts, linkRes.Findings)
		}

		warnContent := "/P << /MCID 0 >> BDC /Span << /MCID 1 >> BDC BT /F1 12 Tf 20 100 Td (https://example.org) Tj ET EMC EMC"
		warnData := simplePagePDF(warnContent,
			"<< /Type /StructTreeRoot /K [7 0 R] /ParentTree << /Nums [0 [7 0 R 7 0 R]] >> >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 0 >>",
		)
		warnRes := runQualityRule(t, quality.LinkLikeTextTaggedLink, warnData)
		if warnRes.Outcome != rule.OutcomeWarn || warnRes.Counts.Warned != 1 {
			t.Fatalf("same-owner link warn: got %s counts=%+v, want single warn=1", warnRes.Outcome, warnRes.Counts)
		}
	})
}

func TestSharedActualTextRulesDoNotRescan(t *testing.T) {
	// 200 sequences sharing a 512 KB /ActualText of spaces (whitespace rule)
	// and a 512 KB /ActualText of 'a's (link rule) must complete quickly without rescanning.
	const nSeqs = 200
	bigSpaces := strings.Repeat(" ", 512*1024)
	bigAs := strings.Repeat("a", 512*1024)

	build := func(propText string) []byte {
		var stream strings.Builder
		var pKids []string
		var ptRefs []string
		for i := range nSeqs {
			fmt.Fprintf(&stream, "/P << /MCID %d >> BDC /Span /P1 BDC BT /F1 12 Tf 20 100 Td ( ) Tj ET EMC EMC\n", i)
			elemObj := 7 + i
			pKids = append(pKids, fmt.Sprintf("%d 0 R", elemObj))
			ptRefs = append(ptRefs, fmt.Sprintf("%d 0 R", elemObj))
		}
		objs := []string{
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 6 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /StructParents 0 /Resources << /Font << /F1 5 0 R >> /Properties << /P1 %d 0 R >> >> /Contents 4 0 R >>", 7+nSeqs),
			pdftest.Stream("", stream.String()),
			plainHelvetica,
			fmt.Sprintf("<< /Type /StructTreeRoot /K [%s] /ParentTree << /Nums [0 [%s]] >> >>", strings.Join(pKids, " "), strings.Join(ptRefs, " ")),
		}
		for i := range nSeqs {
			objs = append(objs, fmt.Sprintf("<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K %d >>", i))
		}
		objs = append(objs,
			fmt.Sprintf("<< /ActualText %d 0 R >>", 8+nSeqs),
			"("+propText+")",
		)
		return pdftest.Serialize(objs)
	}

	wsRes := runQualityRule(t, quality.TaggedTextNotOnlyWhitespace, build(bigSpaces))
	if wsRes.Outcome != rule.OutcomeWarn || wsRes.Counts.Warned != nSeqs {
		t.Fatalf("shared whitespace ActualText: got %s counts=%+v findings[0]=%+v, want warn=%d", wsRes.Outcome, wsRes.Counts, wsRes.Findings[:min(len(wsRes.Findings), 2)], nSeqs)
	}
	linkRes := runQualityRule(t, quality.LinkLikeTextTaggedLink, build(bigAs))
	if linkRes.Outcome != rule.OutcomeUndecided {
		t.Fatalf("shared 512KB 'a' ActualText: got %s findings=%+v, want undecided (text-scan-limit)", linkRes.Outcome, linkRes.Findings)
	}
}

func TestLinkExcerptCachedAcrossSharedActualText(t *testing.T) {
	// 200 sequences sharing a 255 KiB spaces + URL /ActualText
	// (and URL + 255 KiB spaces) must cache sanitized excerpt alongside match
	// outcome by MarkedTextID and preserve all 200 warnings with the right excerpt.
	const nSeqs = 200
	pad := strings.Repeat(" ", 255*1024)
	for name, propText := range map[string]string{
		"leading spaces then URL":  pad + "www.example.com",
		"URL then trailing spaces": "www.example.com" + pad,
	} {
		t.Run(name, func(t *testing.T) {
			var stream strings.Builder
			var pKids []string
			var ptRefs []string
			for i := range nSeqs {
				fmt.Fprintf(&stream, "/P << /MCID %d >> BDC /Span /P1 BDC BT /F1 12 Tf 20 100 Td ( ) Tj ET EMC EMC\n", i)
				elemObj := 7 + i
				pKids = append(pKids, fmt.Sprintf("%d 0 R", elemObj))
				ptRefs = append(ptRefs, fmt.Sprintf("%d 0 R", elemObj))
			}
			objs := []string{
				"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 6 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /StructParents 0 /Resources << /Font << /F1 5 0 R >> /Properties << /P1 %d 0 R >> >> /Contents 4 0 R >>", 7+nSeqs),
				pdftest.Stream("", stream.String()),
				plainHelvetica,
				fmt.Sprintf("<< /Type /StructTreeRoot /K [%s] /ParentTree << /Nums [0 [%s]] >> >>", strings.Join(pKids, " "), strings.Join(ptRefs, " ")),
			}
			for i := range nSeqs {
				objs = append(objs, fmt.Sprintf("<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K %d >>", i))
			}
			objs = append(objs,
				fmt.Sprintf("<< /ActualText %d 0 R >>", 8+nSeqs),
				"("+propText+")",
			)
			res := runQualityRule(t, quality.LinkLikeTextTaggedLink, pdftest.Serialize(objs))
			if res.Outcome != rule.OutcomeWarn || res.Counts.Warned != nSeqs || len(res.Findings) != nSeqs {
				t.Fatalf("%s: got %s counts=%+v findings=%d, want warn=%d", name, res.Outcome, res.Counts, len(res.Findings), nSeqs)
			}
			if res.Findings[0].Location.Text != "www.example.com" {
				t.Fatalf("%s: excerpt = %q, want %q", name, res.Findings[0].Location.Text, "www.example.com")
			}
		})
	}
}

func TestSameOwnerNestedMCIDIntermediateShapes(t *testing.T) {
	// Verify all three intermediate nesting shapes between two sequences
	// with the same owner (7):
	//   1) 7 > plain Span > 7 (folds through plain Span into outer 7)
	//   2) 7 > unowned MCID > 7 (folds through unowned MCID into outer 7)
	//   3) 7 > 8 > 7 (different intermediate owner 8: inner 7 is NOT folded into 8 and NOT skipped!)
	t.Run("7 > plain Span > 7", func(t *testing.T) {
		// Link text (on-page URL inside inner 7).
		urlStream := "/P << /MCID 0 >> BDC /Span BMC /P << /MCID 1 >> BDC BT /F1 12 Tf 20 100 Td (https://example.org) Tj ET EMC EMC EMC"
		urlData := simplePagePDF(urlStream,
			"<< /Type /StructTreeRoot /K [7 0 R] /ParentTree << /Nums [0 [7 0 R 7 0 R]] >> >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 0 >>",
		)
		linkRes := runQualityRule(t, quality.LinkLikeTextTaggedLink, urlData)
		if linkRes.Outcome != rule.OutcomeWarn || linkRes.Counts.Warned != 1 {
			t.Errorf("link: got %s counts=%+v, want warn=1", linkRes.Outcome, linkRes.Counts)
		}
		wsRes := runQualityRule(t, quality.TaggedTextNotOnlyWhitespace, urlData)
		if wsRes.Outcome != rule.OutcomePass || wsRes.Counts.Passed != 1 || wsRes.Counts.Warned != 0 {
			t.Errorf("whitespace: got %s counts=%+v, want pass=1 warn=0", wsRes.Outcome, wsRes.Counts)
		}

		// Off-page content inside inner 7.
		offStream := "/P << /MCID 0 >> BDC /Span BMC /P << /MCID 1 >> BDC BT /F1 12 Tf 300 100 Td (Off) Tj ET EMC EMC EMC"
		offData := simplePagePDF(offStream,
			"<< /Type /StructTreeRoot /K [7 0 R] /ParentTree << /Nums [0 [7 0 R 7 0 R]] >> >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 0 >>",
		)
		offRes := runQualityRule(t, quality.TaggedContentStaysOnPage, offData)
		if offRes.Outcome != rule.OutcomeWarn || offRes.Counts.Warned != 1 {
			t.Errorf("stays-on-page: got %s counts=%+v, want warn=1", offRes.Outcome, offRes.Counts)
		}
	})

	t.Run("7 > unowned MCID > 7", func(t *testing.T) {
		// MCID 0 -> 7, MCID 1 -> null (unowned), MCID 2 -> 7.
		urlStream := "/P << /MCID 0 >> BDC /Span << /MCID 1 >> BDC /P << /MCID 2 >> BDC BT /F1 12 Tf 20 100 Td (https://example.org) Tj ET EMC EMC EMC"
		urlData := simplePagePDF(urlStream,
			"<< /Type /StructTreeRoot /K [7 0 R] /ParentTree << /Nums [0 [7 0 R null 7 0 R]] >> >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 0 >>",
		)
		linkRes := runQualityRule(t, quality.LinkLikeTextTaggedLink, urlData)
		if linkRes.Outcome != rule.OutcomeWarn || linkRes.Counts.Warned != 1 {
			t.Errorf("link: got %s counts=%+v, want warn=1", linkRes.Outcome, linkRes.Counts)
		}
		wsRes := runQualityRule(t, quality.TaggedTextNotOnlyWhitespace, urlData)
		if wsRes.Outcome != rule.OutcomePass || wsRes.Counts.Passed != 1 || wsRes.Counts.Warned != 0 {
			t.Errorf("whitespace: got %s counts=%+v, want pass=1 warn=0", wsRes.Outcome, wsRes.Counts)
		}

		offStream := "/P << /MCID 0 >> BDC /Span << /MCID 1 >> BDC /P << /MCID 2 >> BDC BT /F1 12 Tf 300 100 Td (Off) Tj ET EMC EMC EMC"
		offData := simplePagePDF(offStream,
			"<< /Type /StructTreeRoot /K [7 0 R] /ParentTree << /Nums [0 [7 0 R null 7 0 R]] >> >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 0 >>",
		)
		offRes := runQualityRule(t, quality.TaggedContentStaysOnPage, offData)
		if offRes.Outcome != rule.OutcomeWarn || offRes.Counts.Warned != 1 {
			t.Errorf("stays-on-page: got %s counts=%+v, want warn=1", offRes.Outcome, offRes.Counts)
		}
	})

	t.Run("7 > 8 > 7", func(t *testing.T) {
		// MCID 0 -> 7 (P), MCID 1 -> 8 (Span/P with different owner), MCID 2 -> 7 (P).
		// Inner 7 must NOT fold into 8 and must NOT be skipped by link or stays-on-page rules.
		urlStream := "/P << /MCID 0 >> BDC /P << /MCID 1 >> BDC /P << /MCID 2 >> BDC BT /F1 12 Tf 20 100 Td (https://example.org) Tj ET EMC EMC EMC"
		urlData := simplePagePDF(urlStream,
			"<< /Type /StructTreeRoot /K [7 0 R 8 0 R] /ParentTree << /Nums [0 [7 0 R 8 0 R 7 0 R]] >> >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K [0 2] >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 1 >>",
		)
		linkRes := runQualityRule(t, quality.LinkLikeTextTaggedLink, urlData)
		if linkRes.Outcome != rule.OutcomeWarn || linkRes.Counts.Warned != 1 {
			t.Errorf("link: got %s counts=%+v, want warn=1", linkRes.Outcome, linkRes.Counts)
		}
		// Element 7 has MCID 2 with text -> passes; Element 8 only has empty MCID 1 -> warns!
		wsRes := runQualityRule(t, quality.TaggedTextNotOnlyWhitespace, urlData)
		if wsRes.Outcome != rule.OutcomeWarn || wsRes.Counts.Passed != 1 || wsRes.Counts.Warned != 1 {
			t.Errorf("whitespace: got %s counts=%+v, want pass=1 warn=1", wsRes.Outcome, wsRes.Counts)
		}

		offStream := "/P << /MCID 0 >> BDC /P << /MCID 1 >> BDC /P << /MCID 2 >> BDC BT /F1 12 Tf 300 100 Td (Off) Tj ET EMC EMC EMC"
		offData := simplePagePDF(offStream,
			"<< /Type /StructTreeRoot /K [7 0 R 8 0 R] /ParentTree << /Nums [0 [7 0 R 8 0 R 7 0 R]] >> >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K [0 2] >>",
			"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 1 >>",
		)
		offRes := runQualityRule(t, quality.TaggedContentStaysOnPage, offData)
		if offRes.Outcome != rule.OutcomeWarn || offRes.Counts.Warned != 1 {
			t.Errorf("stays-on-page: got %s counts=%+v, want warn=1", offRes.Outcome, offRes.Counts)
		}
	})
}

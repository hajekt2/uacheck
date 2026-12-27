package document

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf16"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func outlinePDF(catalogEntries string, extra ...string) []byte {
	objects := append([]string{
		"<< /Type /Catalog /Pages 2 0 R " + catalogEntries + " >>",
		"<< /Type /Pages /Kids [] /Count 0 >>",
	}, extra...)
	return pdftest.Serialize(objects)
}

func runOutlineRule(t *testing.T, data []byte) rule.Result {
	t.Helper()
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatalf("facts.Open: %v", err)
	}
	res, err := OutlineLanguage(t.Context(), doc)
	if err != nil {
		t.Fatalf("OutlineLanguage: %v", err)
	}
	if err := res.Complete(t.Context()); err != nil {
		t.Fatalf("Result.Complete: %v (result=%+v)", err, res)
	}
	for _, f := range res.Findings {
		if f.Location.On != rule.OnDocument || f.Location.Page != 0 {
			t.Errorf("finding %s has non-document or page location: %+v", f.Code, f.Location)
		}
		if f.Location.Text != "" || f.Location.Under != "" {
			t.Errorf("finding %s leaked text in location: %+v", f.Code, f.Location)
		}
	}
	return res
}

func utf16BEHex(parts ...any) string {
	b := []byte{0xfe, 0xff}
	for _, p := range parts {
		switch v := p.(type) {
		case string:
			for _, u := range utf16.Encode([]rune(v)) {
				b = binary.BigEndian.AppendUint16(b, u)
			}
		case []byte:
			b = append(b, v...)
		default:
			panic(fmt.Sprintf("unsupported part type %T", p))
		}
	}
	return "<" + strings.ToUpper(hex.EncodeToString(b)) + ">"
}

func inlineLang(code string) []byte {
	out := make([]byte, 0, 4+len(code))
	out = append(out, 0x00, 0x1b)
	out = append(out, code...)
	out = append(out, 0x00, 0x1b)
	return out
}

func TestOutlineLanguageAbsentEmptyAndBlank(t *testing.T) {
	for _, tc := range []struct {
		name    string
		catalog string
		extra   []string
	}{
		{"no outlines no lang", "", nil},
		{"no outlines with lang", "/Lang (en-US)", nil},
		{"no outlines with invalid lang stays not applicable", "/Lang true", nil},
		{"null outlines", "/Outlines null", nil},
		{"proven undefined outlines ref", "/Outlines 99 0 R", nil},
		{"empty outlines dict", "/Outlines 3 0 R", []string{"<< /Type /Outlines /Count 0 >>"}},
		{"null first", "/Outlines 3 0 R", []string{"<< /Type /Outlines /First null >>"}},
		{"proven undefined first", "/Outlines 3 0 R", []string{"<< /Type /Outlines /First 99 0 R >>"}},
		{"empty title without lang", "/Outlines 3 0 R", []string{"<< /Type /Outlines /First 4 0 R >>", "<< /Title () >>"}},
		{"blank title without lang", "/Outlines 3 0 R", []string{"<< /Type /Outlines /First 4 0 R >>", "<< /Title (  \t\r\n) >>"}},
		{"utf16be bom-only title without lang", "/Outlines 3 0 R", []string{"<< /Type /Outlines /First 4 0 R >>", "<< /Title <FEFF> >>"}},
		{"utf16be escape-only title without lang", "/Outlines 3 0 R", []string{"<< /Type /Outlines /First 4 0 R >>", "<< /Title " + utf16BEHex(inlineLang("en")) + " >>"}},
		{"blank title with lang", "/Lang (en) /Outlines 3 0 R", []string{"<< /Type /Outlines /First 4 0 R >>", "<< /Title (   ) >>"}},
		{"blank title with invalid lang", "/Lang true /Outlines 3 0 R", []string{"<< /Type /Outlines /First 4 0 R >>", "<< /Title () >>"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := runOutlineRule(t, outlinePDF(tc.catalog, tc.extra...))
			if res.Outcome != rule.OutcomeNotApplicable || res.Counts != (rule.Counts{}) || len(res.Findings) != 0 {
				t.Fatalf("got outcome=%s counts=%+v findings=%+v, want not_applicable", res.Outcome, res.Counts, res.Findings)
			}
		})
	}
}

func TestOutlineLanguageInheritedAndInlineOverrides(t *testing.T) {
	t.Run("inherited catalog lang passes closed subtrees and siblings", func(t *testing.T) {
		res := runOutlineRule(t, outlinePDF("/Lang (en-US) /Outlines 3 0 R",
			"<< /Type /Outlines /First 4 0 R /Count 1 >>",
			"<< /Title (Part 1) /Count -1 /First 5 0 R /Next 6 0 R >>",
			"<< /Title (Hidden Child) >>",
			"<< /Title (Part 2) >>",
		))
		if res.Outcome != rule.OutcomePass || res.Counts != (rule.Counts{Passed: 3}) || len(res.Findings) != 0 {
			t.Fatalf("got %+v", res)
		}
	})

	t.Run("complete UTF-16BE inline override passes without catalog lang", func(t *testing.T) {
		res := runOutlineRule(t, outlinePDF("/Outlines 3 0 R",
			"<< /Type /Outlines /First 4 0 R >>",
			"<< /Title "+utf16BEHex(inlineLang("en"), "Hello ", inlineLang("fr"), "Bonjour")+" /Next 5 0 R >>",
			"<< /Title "+utf16BEHex(" \t", inlineLang("jaJP"), "世界")+" >>",
		))
		if res.Outcome != rule.OutcomePass || res.Counts != (rule.Counts{Passed: 2}) || len(res.Findings) != 0 {
			t.Fatalf("got %+v", res)
		}
	})

	t.Run("complete UTF-16BE inline override passes even when catalog lang is malformed", func(t *testing.T) {
		res := runOutlineRule(t, outlinePDF("/Lang true /Outlines 3 0 R",
			"<< /Type /Outlines /First 4 0 R >>",
			"<< /Title "+utf16BEHex(inlineLang("enUS"), "Title")+" >>",
		))
		if res.Outcome != rule.OutcomePass || res.Counts != (rule.Counts{Passed: 1}) || len(res.Findings) != 0 {
			t.Fatalf("got %+v", res)
		}
	})

	t.Run("partial inline override passes when catalog lang is declared", func(t *testing.T) {
		res := runOutlineRule(t, outlinePDF("/Lang (en) /Outlines 3 0 R",
			"<< /Type /Outlines /First 4 0 R >>",
			"<< /Title "+utf16BEHex("Chapter ", inlineLang("fr"), "Un")+" >>",
		))
		if res.Outcome != rule.OutcomePass || res.Counts != (rule.Counts{Passed: 1}) {
			t.Fatalf("got %+v", res)
		}
	})

	t.Run("partial inline override fails when catalog lang is absent or null or empty or blank", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			lang string
		}{
			{"absent", ""},
			{"null", "/Lang null"},
			{"empty", "/Lang ()"},
			{"blank", "/Lang (  )"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				res := runOutlineRule(t, outlinePDF(tc.lang+" /Outlines 3 0 R",
					"<< /Type /Outlines /First 4 0 R >>",
					"<< /Title "+utf16BEHex("Chapter ", inlineLang("fr"), "Un")+" >>",
				))
				if res.Outcome != rule.OutcomeFail || res.Counts != (rule.Counts{Failed: 1}) || len(res.Findings) != 1 || res.Findings[0].Code != "title-language-partial" {
					t.Fatalf("got %+v", res)
				}
				if res.Findings[0].Location.Object != "4 0 R" {
					t.Errorf("object=%q, want 4 0 R", res.Findings[0].Location.Object)
				}
			})
		}
	})

	t.Run("no declaration codes distinguish absent, null, empty and blank catalog lang", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			lang     string
			wantCode string
		}{
			{"absent", "", "language-missing"},
			{"null", "/Lang null", "language-null"},
			{"proven undefined ref", "/Lang 99 0 R", "language-null"},
			{"empty", "/Lang ()", "language-empty"},
			{"utf16be bom only", "/Lang <FEFF>", "language-empty"},
			{"blank", "/Lang ( \t)", "language-blank"},
			{"utf16be unicode space", "/Lang " + utf16BEHex("\u00a0\u3000"), "language-blank"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				res := runOutlineRule(t, outlinePDF(tc.lang+" /Outlines 3 0 R",
					"<< /Type /Outlines /First 4 0 R >>",
					"<< /Title (Private Secret Heading) /Next 5 0 R >>",
					"<< /Title (Another Secret) >>",
				))
				if res.Outcome != rule.OutcomeFail || res.Counts != (rule.Counts{Failed: 2}) || len(res.Findings) != 2 {
					t.Fatalf("got %+v", res)
				}
				for i, f := range res.Findings {
					if f.Code != tc.wantCode {
						t.Errorf("finding %d code=%q, want %q", i, f.Code, tc.wantCode)
					}
					if strings.Contains(f.Message, "Private") || strings.Contains(f.Message, "Secret") {
						t.Errorf("finding %d leaked raw title text: %q", i, f.Message)
					}
				}
				if res.Findings[0].Location.Object != "4 0 R" || res.Findings[1].Location.Object != "5 0 R" {
					t.Errorf("locations = %q, %q", res.Findings[0].Location.Object, res.Findings[1].Location.Object)
				}
			})
		}
	})

	t.Run("UTF-16BE non-whitespace control without lang fails, with lang passes", func(t *testing.T) {
		failRes := runOutlineRule(t, outlinePDF("/Outlines 3 0 R",
			"<< /Type /Outlines /First 4 0 R >>",
			"<< /Title <FEFF0000> >>",
		))
		if failRes.Outcome != rule.OutcomeFail || failRes.Counts != (rule.Counts{Failed: 1}) {
			t.Fatalf("without lang: %+v", failRes)
		}
		passRes := runOutlineRule(t, outlinePDF("/Lang (en) /Outlines 3 0 R",
			"<< /Type /Outlines /First 4 0 R >>",
			"<< /Title <FEFF0000> >>",
		))
		if passRes.Outcome != rule.OutcomePass || passRes.Counts != (rule.Counts{Passed: 1}) {
			t.Fatalf("with lang: %+v", passRes)
		}
	})
}

func TestOutlineLanguageMissingDamagedAndUncertain(t *testing.T) {
	t.Run("missing and null titles are undecided even with or without catalog lang", func(t *testing.T) {
		for _, lang := range []string{"", "/Lang (en)"} {
			for _, tc := range []struct {
				name     string
				item     string
				wantCode string
			}{
				{"missing title", "<< /Parent 3 0 R >>", "title-missing"},
				{"null title", "<< /Title null /Parent 3 0 R >>", "title-null"},
				{"proven undefined title ref", "<< /Title 99 0 R /Parent 3 0 R >>", "title-null"},
				{"wrong type title", "<< /Title 42 /Parent 3 0 R >>", "title-wrong-type"},
				{"duplicate title key", "<< /Title (A) /Title (B) /Parent 3 0 R >>", "title-duplicate-key"},
				{"invalid UTF-16BE language escape", "<< /Title <FEFF001B656E0041> >>", facts.WhyOutlineTitleEscapeInvalid},
				{"hyphenated tag in UTF-16BE escape", "<< /Title <FEFF001B656E2D5553001B0041> >>", facts.WhyOutlineTitleEscapeInvalid},
				{"odd UTF-16BE title", "<< /Title <FEFF004100> >>", "title-undecodable"},
				{"lone surrogate title", "<< /Title <FEFFD800> >>", "title-undecodable"},
				{"undefined PDFDocEncoding byte title", "<< /Title <410042> >>", "title-undecodable"},
			} {
				t.Run(lang+"/"+tc.name, func(t *testing.T) {
					res := runOutlineRule(t, outlinePDF(lang+" /Outlines 3 0 R",
						"<< /Type /Outlines /First 4 0 R >>",
						tc.item,
					))
					if res.Outcome != rule.OutcomeUndecided || res.Counts != (rule.Counts{}) || len(res.Findings) != 1 || res.Findings[0].Code != tc.wantCode {
						t.Fatalf("got %+v, want undecided %q", res, tc.wantCode)
					}
				})
			}
		}
	})

	t.Run("catalog and outlines root unknown states", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			catalog  string
			extra    []string
			wantCode string
		}{
			{"outlines wrong type", "/Outlines 42", nil, "outlines-wrong-type"},
			{"outlines duplicate", "/Outlines 3 0 R /Outlines 3 0 R", []string{"<< /Type /Outlines >>"}, "outlines-duplicate-key"},
			{"root first wrong type", "/Outlines 3 0 R", []string{"<< /Type /Outlines /First 42 >>"}, "outline-branch-wrong-type"},
			{"root first cycle", "/Outlines 3 0 R", []string{"<< /Type /Outlines /First 3 0 R >>"}, facts.WhyOutlineCycle},
			{"catalog lang wrong type", "/Lang /en /Outlines 3 0 R", []string{"<< /Type /Outlines /First 4 0 R >>", "<< /Title (A) >>"}, "catalog-lang-wrong-type"},
			{"catalog lang duplicate", "/Lang (en) /Lang (fr) /Outlines 3 0 R", []string{"<< /Type /Outlines /First 4 0 R >>", "<< /Title (A) >>"}, "catalog-lang-duplicate-key"},
			{"catalog lang escape", "/Lang " + utf16BEHex(inlineLang("en"), "en") + " /Outlines 3 0 R", []string{"<< /Type /Outlines /First 4 0 R >>", "<< /Title (A) >>"}, "catalog-lang-escape"},
			{"catalog lang undecodable", "/Lang <FEFF00> /Outlines 3 0 R", []string{"<< /Type /Outlines /First 4 0 R >>", "<< /Title (A) >>"}, "catalog-lang-undecodable"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				res := runOutlineRule(t, outlinePDF(tc.catalog, tc.extra...))
				if res.Outcome != rule.OutcomeUndecided || len(res.Findings) != 1 || res.Findings[0].Code != tc.wantCode {
					t.Fatalf("got %+v, want undecided %q", res, tc.wantCode)
				}
			})
		}
	})

	t.Run("preserves decided sibling failures alongside local branch and title uncertainty", func(t *testing.T) {
		// Item 1 (obj 4): valid title, no Lang -> FAIL; also has broken First -> local UNDECIDED
		// Item 2 (obj 5): malformed escape -> local UNDECIDED
		// Item 3 (obj 6): complete inline override -> PASS
		// Item 4 (obj 7): valid title, no Lang -> FAIL
		res := runOutlineRule(t, outlinePDF("/Outlines 3 0 R",
			"<< /Type /Outlines /First 4 0 R >>",
			"<< /Title (One) /First (broken) /Next 5 0 R >>",
			"<< /Title <FEFF001B656E> /Next 6 0 R >>",
			"<< /Title "+utf16BEHex(inlineLang("en"), "Three")+" /Next 7 0 R >>",
			"<< /Title (Four) >>",
		))
		if res.Outcome != rule.OutcomeFail || res.Counts != (rule.Counts{Passed: 1, Failed: 2}) {
			t.Fatalf("got outcome=%s counts=%+v, want fail passed=1 failed=2", res.Outcome, res.Counts)
		}
		var codes []string
		for _, f := range res.Findings {
			codes = append(codes, fmt.Sprintf("%s:%s@%s", f.Outcome, f.Code, f.Location.Object))
		}
		want := "fail:language-missing@4 0 R, undecided:title-language-escape-invalid@5 0 R, fail:language-missing@7 0 R, undecided:outline-branch-wrong-type@4 0 R"
		if strings.Join(codes, ", ") != want {
			t.Fatalf("findings = %s\nwant       %s", strings.Join(codes, ", "), want)
		}
	})

	t.Run("unresolved refs in repaired file stay undecided", func(t *testing.T) {
		data := outlinePDF("/Lang 99 0 R /Outlines 3 0 R",
			"<< /Type /Outlines /First 4 0 R >>",
			"<< /Title (A) >>",
		)
		damaged := bytes.Replace(data, []byte("%PDF-1.7\n"), []byte("%PDF-1.7\n%pad\n"), 1)
		res := runOutlineRule(t, damaged)
		if res.Outcome != rule.OutcomeUndecided || len(res.Findings) != 1 || res.Findings[0].Code != "catalog-lang-unresolved" {
			t.Fatalf("got %+v", res)
		}
	})
}

func TestOutlineLanguageStableIDsAcrossRenumberingAndPartialRepair(t *testing.T) {
	before := runOutlineRule(t, outlinePDF("/Outlines 3 0 R",
		"<< /Type /Outlines /First 4 0 R >>",
		"<< /Title (Alpha) /Next 5 0 R >>",
		"<< /Title (Beta) >>",
	))
	if len(before.Findings) != 2 || before.Findings[0].IDMayMove || before.Findings[1].IDMayMove {
		t.Fatalf("before findings = %+v", before.Findings)
	}
	betaID := before.Findings[1].ID

	// Fix Alpha with an inline override and shift Beta to a different object number (obj 6).
	after := runOutlineRule(t, outlinePDF("/Outlines 3 0 R",
		"<< /Type /Outlines /First 4 0 R >>",
		"<< /Title "+utf16BEHex(inlineLang("en"), "Alpha")+" /Next 6 0 R >>",
		"<< /Unused true >>",
		"<< /Title (Beta) >>",
	))
	if after.Outcome != rule.OutcomeFail || after.Counts != (rule.Counts{Passed: 1, Failed: 1}) || len(after.Findings) != 1 {
		t.Fatalf("after = %+v", after)
	}
	if after.Findings[0].ID != betaID || after.Findings[0].Location.Object != "6 0 R" {
		t.Fatalf("Beta ID changed from %s to %s (obj=%s)", betaID, after.Findings[0].ID, after.Findings[0].Location.Object)
	}
}

func TestOutlineLanguageCancellation(t *testing.T) {
	doc, err := facts.Open(t.Context(), outlinePDF("/Outlines 3 0 R",
		"<< /Type /Outlines /First 4 0 R >>",
		"<< /Title (A) >>",
	))
	if err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := OutlineLanguage(canceled, doc); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	res, err := OutlineLanguage(t.Context(), doc)
	if err != nil || res.Outcome != rule.OutcomeFail || res.Counts.Failed != 1 {
		t.Fatalf("retry failed: %+v %v", res, err)
	}
}

func TestOutlineLanguageEndpointEvidenceAndInlineCodeRegressions(t *testing.T) {
	t.Run("disconnected root Last with passing inline item is undecided; reconnecting Next fails on second item", func(t *testing.T) {
		disconnected := runOutlineRule(t, outlinePDF("/Outlines 3 0 R",
			"<< /Type /Outlines /First 4 0 R /Last 5 0 R /Count 2 >>",
			"<< /Title "+utf16BEHex(inlineLang("en"), "A")+" /Parent 3 0 R >>",
			"<< /Title (Two) /Parent 3 0 R /Prev 4 0 R >>",
		))
		if disconnected.Outcome != rule.OutcomeUndecided || disconnected.Counts != (rule.Counts{Passed: 1}) ||
			len(disconnected.Findings) != 1 || disconnected.Findings[0].Code != facts.WhyOutlineLastMismatch ||
			disconnected.Findings[0].Location.Object != "5 0 R" {
			t.Fatalf("disconnected = %+v", disconnected)
		}

		connected := runOutlineRule(t, outlinePDF("/Outlines 3 0 R",
			"<< /Type /Outlines /First 4 0 R /Last 5 0 R /Count 2 >>",
			"<< /Title "+utf16BEHex(inlineLang("en"), "A")+" /Parent 3 0 R /Next 5 0 R >>",
			"<< /Title (Two) /Parent 3 0 R /Prev 4 0 R >>",
		))
		if connected.Outcome != rule.OutcomeFail || connected.Counts != (rule.Counts{Passed: 1, Failed: 1}) ||
			len(connected.Findings) != 1 || connected.Findings[0].Code != "language-missing" ||
			connected.Findings[0].Location.Object != "5 0 R" {
			t.Fatalf("connected = %+v", connected)
		}
	})

	t.Run("Last and Count without First is undecided, not not_applicable", func(t *testing.T) {
		res := runOutlineRule(t, outlinePDF("/Outlines 3 0 R",
			"<< /Type /Outlines /Last 4 0 R /Count 1 >>",
			"<< /Title (One) /Parent 3 0 R >>",
		))
		if res.Outcome != rule.OutcomeUndecided || res.Counts != (rule.Counts{}) ||
			len(res.Findings) != 1 || res.Findings[0].Code != facts.WhyOutlineMissingFirst ||
			res.Findings[0].Location.Object != "4 0 R" {
			t.Fatalf("got %+v", res)
		}
	})

	t.Run("Last mismatch preserves decided failure on visited item", func(t *testing.T) {
		res := runOutlineRule(t, outlinePDF("/Outlines 3 0 R",
			"<< /Type /Outlines /First 4 0 R /Last 5 0 R /Count 2 >>",
			"<< /Title (One) /Parent 3 0 R >>",
			"<< /Title (Two) /Parent 3 0 R /Prev 4 0 R >>",
		))
		if res.Outcome != rule.OutcomeFail || res.Counts != (rule.Counts{Failed: 1}) || len(res.Findings) != 2 {
			t.Fatalf("got %+v", res)
		}
		if res.Findings[0].Code != "language-missing" || !res.Findings[0].IDMayMove ||
			res.Findings[1].Code != facts.WhyOutlineLastMismatch {
			t.Fatalf("findings = %+v", res.Findings)
		}
	})

	t.Run("unrecognized, historical, or reserved inline language/country code is undecided even with catalog Lang", func(t *testing.T) {
		for _, lang := range []string{"", "/Lang (en-US)"} {
			for _, code := range []string{"zz", "in", "jw", "bh", "Bh", "sh", "sH", "enZZ", "enAA", "enXA", "enQM", "enXK", "enEU", "enUN", "enUK", "enSU", "enAC", "enFQ", "enFq", "enYU"} {
				t.Run(lang+"/"+code, func(t *testing.T) {
					res := runOutlineRule(t, outlinePDF(lang+" /Outlines 3 0 R",
						"<< /Type /Outlines /First 4 0 R /Last 4 0 R /Count 1 >>",
						"<< /Title "+utf16BEHex(inlineLang(code), "PrivateSecretTitle")+" /Parent 3 0 R >>",
					))
					if res.Outcome != rule.OutcomeUndecided || res.Counts != (rule.Counts{}) ||
						len(res.Findings) != 1 || res.Findings[0].Code != facts.WhyOutlineTitleLangUnrecognized {
						t.Fatalf("got %+v, want undecided %q", res, facts.WhyOutlineTitleLangUnrecognized)
					}
					msg := res.Findings[0].Message
					if !strings.Contains(msg, "cannot verify") || strings.Contains(msg, "PrivateSecretTitle") {
						t.Fatalf("unexpected diagnostic message: %q", msg)
					}
				})
			}
		}
	})

	t.Run("unverifiable inline code preserves confirmed sibling failure", func(t *testing.T) {
		res := runOutlineRule(t, outlinePDF("/Outlines 3 0 R",
			"<< /Type /Outlines /First 4 0 R /Last 5 0 R /Count 2 >>",
			"<< /Title "+utf16BEHex(inlineLang("enFq"), "SecretOne")+" /Parent 3 0 R /Next 5 0 R >>",
			"<< /Title (SecretTwo) /Parent 3 0 R >>",
		))
		if res.Outcome != rule.OutcomeFail || res.Counts != (rule.Counts{Failed: 1}) || len(res.Findings) != 2 {
			t.Fatalf("got %+v", res)
		}
		if res.Findings[0].Code != facts.WhyOutlineTitleLangUnrecognized || res.Findings[1].Code != "language-missing" {
			t.Fatalf("findings = %+v", res.Findings)
		}
		for _, f := range res.Findings {
			if strings.Contains(f.Message, "Secret") {
				t.Fatalf("leaked private title in %+v", f)
			}
		}
	})

	t.Run("null-equivalent written First with Last or Count explains null-equivalent semantics", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			root string
		}{
			{"explicit null First with Last", "<< /Type /Outlines /First null /Last 4 0 R /Count 1 >>"},
			{"undefined First ref with Count", "<< /Type /Outlines /First 99 0 R /Count 1 >>"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				res := runOutlineRule(t, outlinePDF("/Outlines 3 0 R", tc.root, "<< /Title (One) /Parent 3 0 R >>"))
				if res.Outcome != rule.OutcomeUndecided || len(res.Findings) != 1 || res.Findings[0].Code != facts.WhyOutlineMissingFirst {
					t.Fatalf("got %+v", res)
				}
				msg := res.Findings[0].Message
				if !strings.Contains(msg, "null, or refers to an undefined object") || !strings.Contains(msg, "in place") || strings.Contains(msg, "omits First") {
					t.Fatalf("missing-first wording inaccurate for written null/undefined First: %q", msg)
				}
			})
		}
	})

	t.Run("case-insensitive valid inline language and country pass without catalog Lang", func(t *testing.T) {
		res := runOutlineRule(t, outlinePDF("/Outlines 3 0 R",
			"<< /Type /Outlines /First 4 0 R /Last 6 0 R /Count 3 >>",
			"<< /Title "+utf16BEHex(inlineLang("EN"), "Hello")+" /Parent 3 0 R /Next 5 0 R >>",
			"<< /Title "+utf16BEHex(inlineLang("enUs"), "World")+" /Parent 3 0 R /Next 6 0 R >>",
			"<< /Title "+utf16BEHex(inlineLang("nbNO"), "Hei")+" /Parent 3 0 R >>",
		))
		if res.Outcome != rule.OutcomePass || res.Counts != (rule.Counts{Passed: 3}) {
			t.Fatalf("got %+v", res)
		}
	})

	t.Run("undefined Lang and Title references explain null-equivalent semantics and in-place replacement", func(t *testing.T) {
		resLang := runOutlineRule(t, outlinePDF("/Lang 99 0 R /Outlines 3 0 R",
			"<< /Type /Outlines /First 4 0 R /Last 4 0 R /Count 1 >>",
			"<< /Title (Alpha) /Parent 3 0 R >>",
		))
		if len(resLang.Findings) != 1 || !strings.Contains(resLang.Findings[0].Message, "undefined object") || !strings.Contains(resLang.Findings[0].Message, "in place") {
			t.Fatalf("undefined Lang finding message = %q", resLang.Findings[0].Message)
		}
		resTitle := runOutlineRule(t, outlinePDF("/Lang (en) /Outlines 3 0 R",
			"<< /Type /Outlines /First 4 0 R /Last 4 0 R /Count 1 >>",
			"<< /Title 99 0 R /Parent 3 0 R >>",
		))
		if len(resTitle.Findings) != 1 || !strings.Contains(resTitle.Findings[0].Message, "undefined object") || !strings.Contains(resTitle.Findings[0].Message, "in place") {
			t.Fatalf("undefined Title finding message = %q", resTitle.Findings[0].Message)
		}
	})

	t.Run("broken branch advice preserves bookmarks and destinations instead of advising removal", func(t *testing.T) {
		res := runOutlineRule(t, outlinePDF("/Lang (en) /Outlines 3 0 R",
			"<< /Type /Outlines /First 4 0 R /Last 4 0 R /Count 1 >>",
			"<< /Title (One) /First (broken) /Parent 3 0 R >>",
		))
		if len(res.Findings) != 1 {
			t.Fatalf("got %+v", res)
		}
		msg := res.Findings[0].Message
		if strings.Contains(strings.ToLower(msg), "remove") || !strings.Contains(msg, "destinations") {
			t.Fatalf("unsafe branch advice: %q", msg)
		}
	})

	t.Run("in-subtree Last pointing to last pre-order descendant or earlier sibling passes with fixed IDs", func(t *testing.T) {
		// Pattern A: root Last points to deepest pre-order descendant in a closed subtree.
		patternA := runOutlineRule(t, outlinePDF("/Lang (en-US) /Outlines 3 0 R",
			"<< /Type /Outlines /First 4 0 R /Last 6 0 R /Count 2 >>",
			"<< /Title (One) /Count -1 /First 5 0 R /Last 5 0 R /Next 7 0 R >>",
			"<< /Title (One-One) >>",
			"<< /Title (Two-One) >>",
			"<< /Title (Two) /Count -1 /First 6 0 R /Last 6 0 R >>",
		))
		if patternA.Outcome != rule.OutcomePass || patternA.Counts != (rule.Counts{Passed: 4}) || len(patternA.Findings) != 0 {
			t.Fatalf("patternA = %+v, want pass 4", patternA)
		}

		// Pattern B: root and nested Last point to earlier visited immediate siblings.
		patternB := runOutlineRule(t, outlinePDF("/Lang (en-US) /Outlines 3 0 R",
			"<< /Type /Outlines /First 4 0 R /Last 4 0 R /Count 2 >>",
			"<< /Title (One) /First 5 0 R /Last 5 0 R /Next 7 0 R >>",
			"<< /Title (One-One) /Next 6 0 R >>",
			"<< /Title (One-Two) >>",
			"<< /Title (Two) >>",
		))
		if patternB.Outcome != rule.OutcomePass || patternB.Counts != (rule.Counts{Passed: 4}) || len(patternB.Findings) != 0 {
			t.Fatalf("patternB = %+v, want pass 4", patternB)
		}

		// Without catalog Lang, both patterns fail cleanly with fixed (non-movable) finding IDs.
		failA := runOutlineRule(t, outlinePDF("/Outlines 3 0 R",
			"<< /Type /Outlines /First 4 0 R /Last 6 0 R /Count 2 >>",
			"<< /Title (One) /First 5 0 R /Last 5 0 R /Next 7 0 R >>",
			"<< /Title (One-One) >>",
			"<< /Title (Two-One) >>",
			"<< /Title (Two) /First 6 0 R /Last 6 0 R >>",
		))
		if failA.Outcome != rule.OutcomeFail || failA.Counts != (rule.Counts{Failed: 4}) || len(failA.Findings) != 4 {
			t.Fatalf("failA = %+v, want fail 4", failA)
		}
		for i, f := range failA.Findings {
			if f.Code != "language-missing" || f.IDMayMove {
				t.Errorf("failA finding %d = %+v, want language-missing with IDMayMove=false", i, f)
			}
		}
	})

	t.Run("out-of-subtree Last stays undecided even with catalog Lang and preserves sibling failures", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			extra []string
		}{
			{
				name: "root Last to Outlines root",
				extra: []string{
					"<< /Type /Outlines /First 4 0 R /Last 3 0 R >>",
					"<< /Title (One) >>",
				},
			},
			{
				name: "nested Last to container self",
				extra: []string{
					"<< /Type /Outlines /First 4 0 R /Last 4 0 R >>",
					"<< /Title (One) /First 5 0 R /Last 4 0 R >>",
					"<< /Title (One-One) >>",
				},
			},
			{
				name: "nested Last to ancestor",
				extra: []string{
					"<< /Type /Outlines /First 4 0 R /Last 4 0 R >>",
					"<< /Title (One) /First 5 0 R /Last 5 0 R >>",
					"<< /Title (One-One) /First 6 0 R /Last 4 0 R >>",
					"<< /Title (One-One-One) >>",
				},
			},
			{
				name: "nested Last to earlier cross-branch item",
				extra: []string{
					"<< /Type /Outlines /First 4 0 R /Last 6 0 R >>",
					"<< /Title (One) /First 5 0 R /Last 5 0 R /Next 6 0 R >>",
					"<< /Title (One-One) >>",
					"<< /Title (Two) /First 7 0 R /Last 5 0 R >>",
					"<< /Title (Two-One) >>",
				},
			},
			{
				name: "nested Last to later cross-branch item",
				extra: []string{
					"<< /Type /Outlines /First 4 0 R /Last 6 0 R >>",
					"<< /Title (One) /First 5 0 R /Last 6 0 R /Next 6 0 R >>",
					"<< /Title (One-One) >>",
					"<< /Title (Two) >>",
				},
			},
			{
				name: "direct dictionary Last",
				extra: []string{
					"<< /Type /Outlines /First 4 0 R /Last << /Title (Inline) >> >>",
					"<< /Title (One) >>",
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				res := runOutlineRule(t, outlinePDF("/Lang (en-US) /Outlines 3 0 R", tc.extra...))
				if res.Outcome != rule.OutcomeUndecided || len(res.Findings) != 1 || res.Findings[0].Code != facts.WhyOutlineLastMismatch {
					t.Fatalf("got %+v, want undecided %q", res, facts.WhyOutlineLastMismatch)
				}
			})
		}

		// Mixed: in-subtree Pattern A Last alongside an independent missing-first and damaged title.
		mixed := runOutlineRule(t, outlinePDF("/Outlines 3 0 R",
			"<< /Type /Outlines /First 4 0 R /Last 5 0 R >>",
			"<< /Title (One) /First 5 0 R /Last 5 0 R /Next 6 0 R >>",
			"<< /Title <FEFF00> >>",
			"<< /Title (Two) /Count -1 >>",
		))
		if mixed.Outcome != rule.OutcomeFail || mixed.Counts != (rule.Counts{Failed: 2}) || len(mixed.Findings) != 4 {
			t.Fatalf("mixed = %+v", mixed)
		}
		var codes []string
		for _, f := range mixed.Findings {
			codes = append(codes, fmt.Sprintf("%s:%s", f.Outcome, f.Code))
		}
		want := "fail:language-missing, undecided:title-undecodable, fail:language-missing, undecided:outline-missing-first"
		if strings.Join(codes, ", ") != want {
			t.Fatalf("mixed findings = %s, want %s", strings.Join(codes, ", "), want)
		}
	})

	t.Run("10000th item with child and no Next preserves proven failures alongside outline-item-limit", func(t *testing.T) {
		build10001 := func(lang string) []byte {
			const topCount = 10_000
			// obj 3: Outlines; obj 4..10003: top-level items; obj 10004: child of obj 10003.
			extra := make([]string, 0, topCount+2)
			extra = append(extra, fmt.Sprintf("<< /Type /Outlines /First 4 0 R /Last %d 0 R /Count %d >>", 3+topCount, topCount))
			for i := range topCount {
				objNum := 4 + i
				switch {
				case i+1 < topCount:
					extra = append(extra, fmt.Sprintf("<< /Title (Item %d) /Parent 3 0 R /Next %d 0 R >>", i+1, objNum+1))
				default:
					childNum := 4 + topCount
					extra = append(extra, fmt.Sprintf("<< /Title (Item %d) /Parent 3 0 R /First %d 0 R /Last %d 0 R >>", i+1, childNum, childNum))
				}
			}
			extra = append(extra, fmt.Sprintf("<< /Title (Child) /Parent %d 0 R >>", 3+topCount))
			return outlinePDF(lang+" /Outlines 3 0 R", extra...)
		}

		noLang := runOutlineRule(t, build10001(""))
		if noLang.Outcome != rule.OutcomeFail || noLang.Counts != (rule.Counts{Failed: 10_000}) || len(noLang.Findings) != 10_001 {
			t.Fatalf("noLang = outcome=%s counts=%+v findings=%d, want fail 10000 and 10001 findings", noLang.Outcome, noLang.Counts, len(noLang.Findings))
		}
		last := noLang.Findings[len(noLang.Findings)-1]
		if last.Outcome != rule.OutcomeUndecided || last.Code != facts.WhyOutlineItemLimit {
			t.Fatalf("last finding = %+v, want undecided:%s", last, facts.WhyOutlineItemLimit)
		}
		if noLang.Findings[0].Code != "language-missing" || !noLang.Findings[0].IDMayMove {
			t.Fatalf("first finding = %+v, want language-missing with IDMayMove=true", noLang.Findings[0])
		}

		withLang := runOutlineRule(t, build10001("/Lang (en-US)"))
		if withLang.Outcome != rule.OutcomeUndecided || withLang.Counts != (rule.Counts{Passed: 10_000}) ||
			len(withLang.Findings) != 1 || withLang.Findings[0].Code != facts.WhyOutlineItemLimit {
			t.Fatalf("withLang = outcome=%s counts=%+v findings=%+v, want undecided 10000 passed and 1 %s",
				withLang.Outcome, withLang.Counts, withLang.Findings, facts.WhyOutlineItemLimit)
		}
	})
}

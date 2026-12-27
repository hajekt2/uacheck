package facts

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

	"ua1.dev/uacheck/internal/pdf"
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

func openOutlineDoc(t *testing.T, data []byte) *Document {
	t.Helper()
	doc, err := Open(t.Context(), data)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return doc
}

func encodeUTF16BEHex(parts ...any) string {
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

func langEsc(code string) []byte {
	out := make([]byte, 0, 4+len(code))
	out = append(out, 0x00, 0x1b)
	out = append(out, code...)
	out = append(out, 0x00, 0x1b)
	return out
}

func TestOutlineAbsentEmptyAndRootStates(t *testing.T) {
	t.Run("nil document gives catalog unknown", func(t *testing.T) {
		got, err := (*Document)(nil).Outline(t.Context())
		if err != nil || !got.CatalogUnknown || got.State != OutlineEntryUnknown || got.Why != WhyMissing {
			t.Fatalf("got %+v err %v", got, err)
		}
	})

	t.Run("catalog absent or wrong type", func(t *testing.T) {
		doc := openOutlineDoc(t, outlinePDF(""))
		doc.PDF.CatalogRef = nil
		got, err := doc.Outline(t.Context())
		if err != nil || !got.CatalogUnknown || got.Why != WhyMissing {
			t.Fatalf("nil CatalogRef: %+v err %v", got, err)
		}
	})

	for _, tc := range []struct {
		name      string
		catalog   string
		extra     []string
		state     OutlineEntryState
		why       string
		valueKind string
		problems  int
		probWhy   string
	}{
		{"absent outlines", "", nil, OutlineEntryAbsent, "", "", 0, ""},
		{"null outlines", "/Outlines null", nil, OutlineEntryNull, "", "", 0, ""},
		{"proven undefined outlines ref", "/Outlines 99 0 R", nil, OutlineEntryNull, "", "", 0, ""},
		{"wrong type outlines", "/Outlines [1 2]", nil, OutlineEntryUnknown, WhyWrongType, "array", 0, ""},
		{"duplicate outlines key", "/Outlines 3 0 R /Outlines 3 0 R", []string{"<< /Type /Outlines >>"}, OutlineEntryUnknown, WhyDuplicateKey, "", 0, ""},
		{"empty outlines dict", "/Outlines 3 0 R", []string{"<< /Type /Outlines /Count 0 >>"}, OutlineEntryPresent, "", "", 0, ""},
		{"null first", "/Outlines 3 0 R", []string{"<< /Type /Outlines /First null >>"}, OutlineEntryPresent, "", "", 0, ""},
		{"proven undefined first", "/Outlines 3 0 R", []string{"<< /Type /Outlines /First 99 0 R >>"}, OutlineEntryPresent, "", "", 0, ""},
		{"wrong type first", "/Outlines 3 0 R", []string{"<< /Type /Outlines /First (x) >>"}, OutlineEntryPresent, "", "", 1, WhyWrongType},
		{"duplicate first key", "/Outlines 3 0 R", []string{"<< /Type /Outlines /First 4 0 R /First 4 0 R >>", "<< /Title (A) >>"}, OutlineEntryPresent, "", "", 1, WhyDuplicateKey},
		{"root self cycle", "/Outlines 3 0 R", []string{"<< /Type /Outlines /First 3 0 R >>"}, OutlineEntryPresent, "", "", 1, WhyOutlineCycle},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := openOutlineDoc(t, outlinePDF(tc.catalog, tc.extra...)).Outline(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if got.CatalogUnknown || got.State != tc.state || got.Why != tc.why || got.ValueKind != tc.valueKind {
				t.Fatalf("got state=%v why=%q kind=%q, want %v %q %q", got.State, got.Why, got.ValueKind, tc.state, tc.why, tc.valueKind)
			}
			if len(got.Items) != 0 || len(got.BranchProblems) != tc.problems {
				t.Fatalf("items=%d problems=%+v, want 0 and %d", len(got.Items), got.BranchProblems, tc.problems)
			}
			if tc.problems > 0 && got.BranchProblems[0].Why != tc.probWhy {
				t.Fatalf("problem why=%q, want %q", got.BranchProblems[0].Why, tc.probWhy)
			}
		})
	}
}

func TestOutlineTraversalOrderClosedSubtreesAndUnrelatedDuplicates(t *testing.T) {
	// Tree:
	//   1 (obj 4, Count -2 closed subtree!)
	//     1.1 (obj 5, Count 0)
	//     1.2 (obj 6)
	//   2 (obj 7, direct child 2.1)
	//     2.1 (direct dict)
	data := outlinePDF(
		"/Lang (en-US) /Outlines 3 0 R /MarkInfo << /Marked true >> /MarkInfo << /Marked true >>",
		"<< /Type /Outlines /First 4 0 R /Last 7 0 R /Count 1 >>",
		"<< /Title (One) /Parent 3 0 R /Count -2 /Count -2 /First 5 0 R /Last 6 0 R /Next 7 0 R >>",
		"<< /Title (One-One) /Parent 4 0 R /Count 0 /Next 6 0 R >>",
		"<< /Title (One-Two) /Parent 4 0 R >>",
		"<< /Title (Two) /Parent 3 0 R /First << /Title (Two-One) >> >>",
	)
	got, err := openOutlineDoc(t, data).Outline(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got.Lang.State != CatalogLangDeclared || len(got.BranchProblems) != 0 || got.ItemsTruncated {
		t.Fatalf("lang=%+v problems=%+v truncated=%v", got.Lang, got.BranchProblems, got.ItemsTruncated)
	}
	wantPaths := []string{"1", "1.1", "1.2", "2", "2.1"}
	wantDepths := []int{1, 2, 2, 1, 2}
	wantObjs := []string{"4 0 R", "5 0 R", "6 0 R", "7 0 R", ""}
	if len(got.Items) != len(wantPaths) {
		t.Fatalf("got %d items, want %d", len(got.Items), len(wantPaths))
	}
	for i, item := range got.Items {
		loc, id, err := item.Locate(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if item.Path != wantPaths[i] || item.Depth != wantDepths[i] || loc.Object != wantObjs[i] || loc.On != rule.OnDocument || id.MayMove {
			t.Errorf("item %d: path=%q depth=%d loc=%+v id=%+v", i, item.Path, item.Depth, loc, id)
		}
	}
}

func TestOutlineCyclesAliasesAndLocalBranchPreservation(t *testing.T) {
	t.Run("broken child branch still visits sibling", func(t *testing.T) {
		data := outlinePDF("/Outlines 3 0 R",
			"<< /Type /Outlines /First 4 0 R /Last 5 0 R >>",
			"<< /Title (First) /First (not-a-dict) /Next 5 0 R >>",
			"<< /Title (Second) >>",
		)
		got, err := openOutlineDoc(t, data).Outline(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Items) != 2 || got.Items[0].Path != "1" || got.Items[1].Path != "2" {
			t.Fatalf("items=%+v, want both siblings", got.Items)
		}
		if len(got.BranchProblems) != 1 || got.BranchProblems[0].ParentPath != "1" || got.BranchProblems[0].Link != "First" || got.BranchProblems[0].Why != WhyWrongType {
			t.Fatalf("problems=%+v", got.BranchProblems)
		}
	})

	t.Run("sibling cycle ends level but preserves visited items and parent next", func(t *testing.T) {
		// Parent 1 (obj 4) has children 1.1 (obj 6) -> Next 1.2 (obj 7) -> Next 1.1 (obj 6 cycle)
		// Parent 1 also has Next -> Parent 2 (obj 5), which MUST still be visited!
		data := outlinePDF("/Outlines 3 0 R",
			"<< /Type /Outlines /First 4 0 R /Last 5 0 R >>",
			"<< /Title (P1) /First 6 0 R /Next 5 0 R >>",
			"<< /Title (P2) >>",
			"<< /Title (C1) /Next 7 0 R >>",
			"<< /Title (C2) /Next 6 0 R >>",
		)
		got, err := openOutlineDoc(t, data).Outline(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		wantPaths := []string{"1", "1.1", "1.2", "2"}
		if len(got.Items) != len(wantPaths) {
			t.Fatalf("got %d items, want %d", len(got.Items), len(wantPaths))
		}
		for i, want := range wantPaths {
			if got.Items[i].Path != want {
				t.Errorf("item %d path=%q, want %q", i, got.Items[i].Path, want)
			}
		}
		if len(got.BranchProblems) != 1 || got.BranchProblems[0].ParentPath != "1.2" || got.BranchProblems[0].Link != "Next" || got.BranchProblems[0].Why != WhyOutlineCycle {
			t.Fatalf("problems=%+v", got.BranchProblems)
		}
	})

	t.Run("child to ancestor cycle", func(t *testing.T) {
		data := outlinePDF("/Outlines 3 0 R",
			"<< /Type /Outlines /First 4 0 R >>",
			"<< /Title (A) /First 5 0 R >>",
			"<< /Title (B) /First 4 0 R >>",
		)
		got, err := openOutlineDoc(t, data).Outline(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Items) != 2 || len(got.BranchProblems) != 1 || got.BranchProblems[0].Why != WhyOutlineCycle || got.BranchProblems[0].ParentPath != "1.1" {
			t.Fatalf("items=%d problems=%+v", len(got.Items), got.BranchProblems)
		}
	})

	t.Run("cross-branch alias detected without re-entry", func(t *testing.T) {
		// Item 1 (obj 4) -> First obj 6; Item 2 (obj 5) -> First obj 6 (alias), Next obj 7
		data := outlinePDF("/Outlines 3 0 R",
			"<< /Type /Outlines /First 4 0 R >>",
			"<< /Title (A) /First 6 0 R /Next 5 0 R >>",
			"<< /Title (B) /First 6 0 R /Next 7 0 R >>",
			"<< /Title (Shared) >>",
			"<< /Title (C) >>",
		)
		got, err := openOutlineDoc(t, data).Outline(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		wantPaths := []string{"1", "1.1", "2", "3"}
		if len(got.Items) != len(wantPaths) {
			t.Fatalf("got %d items, want %d", len(got.Items), len(wantPaths))
		}
		if len(got.BranchProblems) != 1 || got.BranchProblems[0].Why != WhyOutlineAlias || got.BranchProblems[0].ParentPath != "2" || got.BranchProblems[0].Link != "First" {
			t.Fatalf("problems=%+v", got.BranchProblems)
		}
		loc, _, err := got.BranchProblems[0].Locate(t.Context())
		if err != nil || loc.Object != "6 0 R" {
			t.Fatalf("alias location=%+v err=%v", loc, err)
		}
	})
}

func TestOutlineWorkLimitsAndStorageSharing(t *testing.T) {
	t.Run("item count limit stops cleanly and preserves visited items", func(t *testing.T) {
		data := outlinePDF("/Outlines 3 0 R",
			"<< /Type /Outlines /First 4 0 R >>",
			"<< /Title (A) /Next 5 0 R >>",
			"<< /Title (B) /Next 6 0 R >>",
			"<< /Title (C) >>",
		)
		doc := openOutlineDoc(t, data)
		lim := defaultOutlineLimits()
		lim.maxItems = 2
		got, err := readOutline(t.Context(), doc, lim)
		if err != nil {
			t.Fatal(err)
		}
		if !got.ItemsTruncated || got.ItemLimit != 2 || len(got.Items) != 2 {
			t.Fatalf("truncated=%v limit=%d items=%d", got.ItemsTruncated, got.ItemLimit, len(got.Items))
		}
		for _, item := range got.Items {
			_, id, err := item.Locate(t.Context())
			if err != nil || !id.MayMove {
				t.Fatalf("truncated outline should mark identities movable: id=%+v err=%v", id, err)
			}
		}
	})

	t.Run("exact item count does not falsely truncate", func(t *testing.T) {
		data := outlinePDF("/Outlines 3 0 R",
			"<< /Type /Outlines /First 4 0 R >>",
			"<< /Title (A) /Next 5 0 R >>",
			"<< /Title (B) >>",
		)
		lim := defaultOutlineLimits()
		lim.maxItems = 2
		got, err := readOutline(t.Context(), openOutlineDoc(t, data), lim)
		if err != nil {
			t.Fatal(err)
		}
		if got.ItemsTruncated || len(got.Items) != 2 {
			t.Fatalf("truncated=%v items=%d", got.ItemsTruncated, len(got.Items))
		}
	})

	t.Run("item count limit reached via First stops cleanly across all Next shapes", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			maxItems  int
			extra     []string
			wantPaths []string
		}{
			{
				name:     "Next absent",
				maxItems: 1,
				extra: []string{
					"<< /Type /Outlines /First 4 0 R /Last 4 0 R >>",
					"<< /Title (A) /First 5 0 R /Last 5 0 R >>",
					"<< /Title (A-1) >>",
				},
				wantPaths: []string{"1"},
			},
			{
				name:     "Next null",
				maxItems: 1,
				extra: []string{
					"<< /Type /Outlines /First 4 0 R /Last 4 0 R >>",
					"<< /Title (A) /First 5 0 R /Last 5 0 R /Next null >>",
					"<< /Title (A-1) >>",
				},
				wantPaths: []string{"1"},
			},
			{
				name:     "Next unknown wrong type",
				maxItems: 1,
				extra: []string{
					"<< /Type /Outlines /First 4 0 R /Last 4 0 R >>",
					"<< /Title (A) /First 5 0 R /Last 5 0 R /Next (bad) >>",
					"<< /Title (A-1) >>",
				},
				wantPaths: []string{"1"},
			},
			{
				name:     "Next cyclic",
				maxItems: 1,
				extra: []string{
					"<< /Type /Outlines /First 4 0 R /Last 4 0 R >>",
					"<< /Title (A) /First 5 0 R /Last 5 0 R /Next 4 0 R >>",
					"<< /Title (A-1) >>",
				},
				wantPaths: []string{"1"},
			},
			{
				name:     "Next aliased to earlier visited item",
				maxItems: 3,
				extra: []string{
					"<< /Type /Outlines /First 4 0 R /Last 6 0 R >>",
					"<< /Title (One) /First 5 0 R /Last 5 0 R /Next 6 0 R >>",
					"<< /Title (One-One) >>",
					"<< /Title (Two) /First 7 0 R /Last 7 0 R /Next 5 0 R >>",
					"<< /Title (Two-One) >>",
				},
				wantPaths: []string{"1", "1.1", "2"},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				lim := defaultOutlineLimits()
				lim.maxItems = tc.maxItems
				got, err := readOutline(t.Context(), openOutlineDoc(t, outlinePDF("/Outlines 3 0 R", tc.extra...)), lim)
				if err != nil {
					t.Fatal(err)
				}
				if !got.ItemsTruncated || got.ItemLimit != tc.maxItems {
					t.Fatalf("truncated=%v limit=%d, want true %d", got.ItemsTruncated, got.ItemLimit, tc.maxItems)
				}
				if len(got.BranchProblems) != 0 {
					t.Fatalf("problems=%+v, want none after immediate item-limit exit", got.BranchProblems)
				}
				if len(got.Items) != len(tc.wantPaths) {
					t.Fatalf("items=%d, want %d", len(got.Items), len(tc.wantPaths))
				}
				for i, want := range tc.wantPaths {
					if got.Items[i].Path != want {
						t.Errorf("item %d path=%q, want %q", i, got.Items[i].Path, want)
					}
					_, id, err := got.Items[i].Locate(t.Context())
					if err != nil || !id.MayMove {
						t.Errorf("item %d id=%+v err=%v, want MayMove=true", i, id, err)
					}
				}
			})
		}
	})

	t.Run("depth limit stops descent and keeps siblings", func(t *testing.T) {
		data := outlinePDF("/Outlines 3 0 R",
			"<< /Type /Outlines /First 4 0 R >>",
			"<< /Title (L1) /First 5 0 R /Next 7 0 R >>",
			"<< /Title (L2) /First 6 0 R >>",
			"<< /Title (L3) >>",
			"<< /Title (S2) >>",
		)
		lim := defaultOutlineLimits()
		lim.maxDepth = 2
		got, err := readOutline(t.Context(), openOutlineDoc(t, data), lim)
		if err != nil {
			t.Fatal(err)
		}
		wantPaths := []string{"1", "1.1", "2"}
		if len(got.Items) != len(wantPaths) {
			t.Fatalf("items=%d want %d", len(got.Items), len(wantPaths))
		}
		if len(got.BranchProblems) != 1 || got.BranchProblems[0].Why != WhyOutlineDepthLimit || got.BranchProblems[0].DepthLimit != 2 {
			t.Fatalf("problems=%+v", got.BranchProblems)
		}
	})

	t.Run("shared indirect title string charges budget per item", func(t *testing.T) {
		// Three items all point /Title 7 0 R to the same 10-byte string.
		data := outlinePDF("/Outlines 3 0 R",
			"<< /Type /Outlines /First 4 0 R >>",
			"<< /Title 7 0 R /Next 5 0 R >>",
			"<< /Title 7 0 R /Next 6 0 R >>",
			"<< /Title 7 0 R >>",
			"(0123456789)",
		)
		lim := defaultOutlineLimits()
		lim.maxTitleBytes = 20
		got, err := readOutline(t.Context(), openOutlineDoc(t, data), lim)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Items) != 3 {
			t.Fatalf("items=%d", len(got.Items))
		}
		if got.Items[0].Title.State != OutlineEntryPresent || got.Items[1].Title.State != OutlineEntryPresent {
			t.Fatalf("first two items should decode: %+v %+v", got.Items[0].Title, got.Items[1].Title)
		}
		if got.Items[2].Title.State != OutlineEntryUnknown || got.Items[2].Title.Why != WhyOutlineTitleLimit {
			t.Fatalf("third item should hit title read limit: %+v", got.Items[2].Title)
		}
	})

	t.Run("lang byte limit marks catalog lang unknown", func(t *testing.T) {
		data := outlinePDF("/Lang (en-US-long-tag) /Outlines 3 0 R",
			"<< /Type /Outlines /First 4 0 R >>",
			"<< /Title (A) >>",
		)
		lim := defaultOutlineLimits()
		lim.maxLangBytes = 4
		got, err := readOutline(t.Context(), openOutlineDoc(t, data), lim)
		if err != nil {
			t.Fatal(err)
		}
		if got.Lang.State != CatalogLangUnknown || got.Lang.Why != WhyOutlineLangLimit {
			t.Fatalf("lang=%+v", got.Lang)
		}
	})
}

func TestOutlineTextStringAndInlineLanguages(t *testing.T) {
	for _, tc := range []struct {
		name               string
		titlePDF           string
		wantState          OutlineEntryState
		wantWhy            string
		wantBlank          bool
		wantEscapes        int
		wantCovered        bool
		wantUnescapedPrefx bool
	}{
		{"pdfdoc plain", "(Chapter 1)", OutlineEntryPresent, "", false, 0, false, false},
		{"pdfdoc empty", "()", OutlineEntryPresent, "", true, 0, false, false},
		{"pdfdoc blank", "( \t\r\n)", OutlineEntryPresent, "", true, 0, false, false},
		{"pdfdoc efbbbf is 3 valid chars", "<EFBBBF>", OutlineEntryPresent, "", false, 0, false, false},
		{"pdfdoc undefined byte 0x00", "<410042>", OutlineEntryUnknown, WhyBadText, false, 0, false, false},
		{"pdfdoc undefined byte 0xAD", "<41AD42>", OutlineEntryUnknown, WhyBadText, false, 0, false, false},
		{"pdfdoc 0x1b is dotaccent not escape", "<1B656E1B41>", OutlineEntryPresent, "", false, 0, false, false},
		{"utf16be bom only", "<FEFF>", OutlineEntryPresent, "", true, 0, false, false},
		{"utf16be unicode whitespace only", encodeUTF16BEHex(" \u00a0\u2003\u3000\u2028\u2029\u000b\u0085"), OutlineEntryPresent, "", true, 0, false, false},
		{"utf16be non-whitespace control NUL", "<FEFF0000>", OutlineEntryPresent, "", false, 0, false, false},
		{"utf16be embedded BOM and text", "<FEFFFEFF0041>", OutlineEntryPresent, "", false, 0, false, false},
		{"utf16be complete inline lang", encodeUTF16BEHex(langEsc("en"), "Hello"), OutlineEntryPresent, "", false, 1, true, false},
		{"utf16be complete inline lang with country", encodeUTF16BEHex(langEsc("enUS"), "Hello"), OutlineEntryPresent, "", false, 1, true, false},
		{"utf16be multiple inline language changes", encodeUTF16BEHex(langEsc("en"), "Hello ", langEsc("fr"), "Bonjour ", langEsc("jaJP"), "世界"), OutlineEntryPresent, "", false, 3, true, false},
		{"utf16be leading whitespace before inline lang", encodeUTF16BEHex(" \t", langEsc("en"), "Hello"), OutlineEntryPresent, "", false, 1, true, false},
		{"utf16be surrogate pair with inline lang", encodeUTF16BEHex(langEsc("en"), "🙂"), OutlineEntryPresent, "", false, 1, true, false},
		{"utf16be escape only is blank", encodeUTF16BEHex(langEsc("en")), OutlineEntryPresent, "", true, 1, false, false},
		{"utf16be escape plus whitespace is blank", encodeUTF16BEHex(langEsc("en"), "  "), OutlineEntryPresent, "", true, 1, false, false},
		{"utf16be partial declaration", encodeUTF16BEHex("Chapter ", langEsc("fr"), "Un"), OutlineEntryPresent, "", false, 1, false, true},
		{"utf16be trailing escape after text", encodeUTF16BEHex("Chapter", langEsc("fr")), OutlineEntryPresent, "", false, 1, false, true},
		{"utf16be NUL before inline lang is partial", encodeUTF16BEHex([]byte{0x00, 0x00}, langEsc("en"), "A"), OutlineEntryPresent, "", false, 1, false, true},
		{"utf16be U+1B00 is not ESC", "<FEFF1B00>", OutlineEntryPresent, "", false, 0, false, false},
		{"utf16be lone ESC", "<FEFF001B>", OutlineEntryUnknown, WhyOutlineTitleEscapeInvalid, false, 0, false, false},
		{"utf16be empty ESC pair", "<FEFF001B001B0041>", OutlineEntryUnknown, WhyOutlineTitleEscapeInvalid, false, 0, false, false},
		{"utf16be unterminated ESC", "<FEFF001B656E0041>", OutlineEntryUnknown, WhyOutlineTitleEscapeInvalid, false, 0, false, false},
		{"utf16be 3-letter code in ESC", "<FEFF001B656E67001B0041>", OutlineEntryUnknown, WhyOutlineTitleEscapeInvalid, false, 0, false, false},
		{"utf16be hyphenated tag in ESC", "<FEFF001B656E2D5553001B0041>", OutlineEntryUnknown, WhyOutlineTitleEscapeInvalid, false, 0, false, false},
		{"utf16be UTF-16BE code inside ESC", "<FEFF001B0065006E001B0041>", OutlineEntryUnknown, WhyOutlineTitleEscapeInvalid, false, 0, false, false},
		{"utf16be valid first then invalid second ESC", encodeUTF16BEHex(langEsc("en"), "Hi", []byte{0x00, 0x1b, 'f'}), OutlineEntryUnknown, WhyOutlineTitleEscapeInvalid, false, 0, false, false},
		{"utf16be odd byte count", "<FEFF004100>", OutlineEntryUnknown, WhyBadText, false, 0, false, false},
		{"utf16be lone high surrogate", "<FEFFD83D>", OutlineEntryUnknown, WhyBadText, false, 0, false, false},
		{"utf16be lone low surrogate", "<FEFFDE42>", OutlineEntryUnknown, WhyBadText, false, 0, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := outlinePDF("/Outlines 3 0 R",
				"<< /Type /Outlines /First 4 0 R >>",
				"<< /Title "+tc.titlePDF+" >>",
			)
			got, err := openOutlineDoc(t, data).Outline(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Items) != 1 {
				t.Fatalf("items=%d", len(got.Items))
			}
			title := got.Items[0].Title
			if title.State != tc.wantState || title.Why != tc.wantWhy || title.Blank != tc.wantBlank ||
				title.EscapeCount != tc.wantEscapes || title.CoveredByInlineLang != tc.wantCovered || title.HasUnescapedPrefix != tc.wantUnescapedPrefx {
				t.Fatalf("title=%+v, want state=%v why=%q blank=%v esc=%d covered=%v prefix=%v",
					title, tc.wantState, tc.wantWhy, tc.wantBlank, tc.wantEscapes, tc.wantCovered, tc.wantUnescapedPrefx)
			}
		})
	}
}

func TestOutlineCatalogLangStates(t *testing.T) {
	item := []string{"<< /Type /Outlines /First 4 0 R >>", "<< /Title (Intro) >>"}
	for _, tc := range []struct {
		name      string
		lang      string
		wantState CatalogLangState
		wantWhy   string
		wantKind  string
	}{
		{"absent", "", CatalogLangAbsent, "", ""},
		{"null", "/Lang null", CatalogLangNull, "", ""},
		{"proven undefined ref", "/Lang 99 0 R", CatalogLangNull, "", ""},
		{"empty", "/Lang ()", CatalogLangEmpty, "", ""},
		{"utf16be bom only", "/Lang <FEFF>", CatalogLangEmpty, "", ""},
		{"blank spaces", "/Lang (  \t\r\n)", CatalogLangBlank, "", ""},
		{"utf16be unicode spaces", "/Lang " + encodeUTF16BEHex("\u00a0\u2003\u3000\u2028\u2029\u000b\u0085"), CatalogLangBlank, "", ""},
		{"declared ascii", "/Lang (en-US)", CatalogLangDeclared, "", ""},
		{"declared utf16be", "/Lang " + encodeUTF16BEHex("en"), CatalogLangDeclared, "", ""},
		{"declared utf16be NUL", "/Lang <FEFF0000>", CatalogLangDeclared, "", ""},
		{"declared utf16be ZWSP", "/Lang <FEFF200B>", CatalogLangDeclared, "", ""},
		{"declared efbbbf pdfdoc", "/Lang <EFBBBF>", CatalogLangDeclared, "", ""},
		{"wrong type name", "/Lang /en", CatalogLangUnknown, WhyWrongType, "name"},
		{"wrong type bool", "/Lang false", CatalogLangUnknown, WhyWrongType, "boolean"},
		{"duplicate lang key", "/Lang (en) /Lang (fr)", CatalogLangUnknown, WhyDuplicateKey, ""},
		{"lang escape inside lang", "/Lang " + encodeUTF16BEHex(langEsc("en"), "en"), CatalogLangUnknown, WhyOutlineLangEscape, ""},
		{"odd utf16be lang", "/Lang <FEFF00>", CatalogLangUnknown, WhyBadText, ""},
		{"lone surrogate lang", "/Lang <FEFFD800>", CatalogLangUnknown, WhyBadText, ""},
		{"undefined pdfdoc byte lang", "/Lang <6500>", CatalogLangUnknown, WhyBadText, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := openOutlineDoc(t, outlinePDF(tc.lang+" /Outlines 3 0 R", item...)).Outline(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if got.Lang.State != tc.wantState || got.Lang.Why != tc.wantWhy || got.Lang.ValueKind != tc.wantKind {
				t.Fatalf("lang=%+v, want state=%v why=%q kind=%q", got.Lang, tc.wantState, tc.wantWhy, tc.wantKind)
			}
		})
	}
}

func TestOutlineCancellationAndRetry(t *testing.T) {
	data := outlinePDF("/Lang (en) /Outlines 3 0 R",
		"<< /Type /Outlines /First 4 0 R >>",
		"<< /Title (A) /Next 5 0 R >>",
		"<< /Title (B) >>",
	)
	doc := openOutlineDoc(t, data)

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := doc.Outline(canceled); !errors.Is(err, context.Canceled) || got != nil {
		t.Fatalf("canceled Outline = %+v, %v; want nil, context.Canceled", got, err)
	}

	// Retry on the same Document with a live context must succeed cleanly.
	got, err := doc.Outline(t.Context())
	if err != nil {
		t.Fatalf("retry Outline: %v", err)
	}
	if len(got.Items) != 2 || got.Lang.State != CatalogLangDeclared {
		t.Fatalf("retry got items=%d lang=%+v", len(got.Items), got.Lang)
	}
}

func TestOutlineEncryptedAndNoStructureReads(t *testing.T) {
	plain := outlinePDF("/Lang (en-US) /Outlines 3 0 R",
		"<< /Type /Outlines /First 4 0 R >>",
		"<< /Title (Secret Title) >>",
	)
	for name, encrypt := range map[string]func([]byte) ([]byte, error){
		"RC4": func(d []byte) ([]byte, error) { return pdftest.EncryptWithRC4Passwords(t.Context(), d, "", "owner") },
		"AES": func(d []byte) ([]byte, error) { return pdftest.EncryptWithAESPasswords(t.Context(), d, "", "owner") },
	} {
		t.Run(name, func(t *testing.T) {
			enc, err := encrypt(plain)
			if err != nil {
				t.Fatal(err)
			}
			doc := openOutlineDoc(t, enc)
			got, err := doc.Outline(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if got.Lang.State != CatalogLangDeclared || len(got.Items) != 1 || got.Items[0].Title.State != OutlineEntryPresent || got.Items[0].Title.Blank {
				t.Fatalf("%s: lang=%+v items=%+v", name, got.Lang, got.Items)
			}
			if doc.tree != nil {
				t.Fatal("Outline must not trigger structure tree reads")
			}
		})
	}
}

func TestOutlineUnresolvedInRepairedFileIsUnknown(t *testing.T) {
	// Corrupt xref offset so VerifyNoRepair fails and dangling refs stay WhyMissing instead of null.
	data := outlinePDF("/Lang 99 0 R /Outlines 3 0 R",
		"<< /Type /Outlines /First 4 0 R >>",
		"<< /Title 98 0 R /Next 97 0 R >>",
	)
	damaged := bytes.Replace(data, []byte("%PDF-1.7\n"), []byte("%PDF-1.7\n%pad\n"), 1)
	doc := openOutlineDoc(t, damaged)
	got, err := doc.Outline(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got.Lang.State != CatalogLangUnknown || got.Lang.Why != WhyMissing {
		t.Fatalf("lang=%+v, want unknown WhyMissing", got.Lang)
	}
	if len(got.Items) != 1 || got.Items[0].Title.State != OutlineEntryUnknown || got.Items[0].Title.Why != WhyMissing {
		t.Fatalf("item=%+v, want title unknown WhyMissing", got.Items)
	}
	if len(got.BranchProblems) != 1 || got.BranchProblems[0].Why != WhyMissing {
		t.Fatalf("problems=%+v, want Next WhyMissing", got.BranchProblems)
	}
}

func TestOutlineEquivalentEncodingIdentitiesMatch(t *testing.T) {
	pdfdoc := outlinePDF("/Outlines 3 0 R",
		"<< /Type /Outlines /First 4 0 R >>",
		"<< /Title <EFBBBF> >>",
	)
	utf16be := outlinePDF("/Outlines 3 0 R",
		"<< /Type /Outlines /First 4 0 R >>",
		"<< /Title <FEFF00EF00BB00BF> >>",
	)
	a, err := openOutlineDoc(t, pdfdoc).Outline(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	b, err := openOutlineDoc(t, utf16be).Outline(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	_, idA, err := a.Items[0].Locate(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	_, idB, err := b.Items[0].Locate(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if idA != idB || idA.MayMove {
		t.Fatalf("equivalent titles should share fixed identity: a=%+v b=%+v", idA, idB)
	}
	// Ensure no raw text is stored in Identity.Content.
	if strings.Contains(idA.Content, "\u00ef") || strings.Contains(idA.Content, "EFBBBF") {
		t.Fatalf("identity leaked raw title text: %+v", idA)
	}
	_ = pdf.Ref{}
}

func TestOutlineEndpointEvidenceAndNoDoubleCounting(t *testing.T) {
	t.Run("root Last mismatch with passing inline item marks undecided and movable", func(t *testing.T) {
		data := outlinePDF("/Outlines 3 0 R",
			"<< /Type /Outlines /First 4 0 R /Last 5 0 R /Count 2 >>",
			"<< /Title "+encodeUTF16BEHex(langEsc("en"), "A")+" /Parent 3 0 R >>",
			"<< /Title (Two) /Parent 3 0 R /Prev 4 0 R >>",
		)
		got, err := openOutlineDoc(t, data).Outline(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Items) != 1 || !got.Items[0].Title.CoveredByInlineLang {
			t.Fatalf("items = %+v", got.Items)
		}
		if len(got.BranchProblems) != 1 || got.BranchProblems[0].Why != WhyOutlineLastMismatch || got.BranchProblems[0].ParentPath != "root" || got.BranchProblems[0].Link != "Last" {
			t.Fatalf("problems = %+v", got.BranchProblems)
		}
		loc, id, err := got.Items[0].Locate(t.Context())
		if err != nil || loc.Object != "4 0 R" || !id.MayMove {
			t.Fatalf("item loc=%+v id=%+v err=%v, want MayMove=true", loc, id, err)
		}
		ploc, _, err := got.BranchProblems[0].Locate(t.Context())
		if err != nil || ploc.Object != "5 0 R" {
			t.Fatalf("problem loc=%+v err=%v, want 5 0 R", ploc, err)
		}
	})

	t.Run("root Last without First or nonzero Count without First gives missing-first", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			root    string
			extra   []string
			wantWhy string
			wantObj string
		}{
			{"Last and Count without First", "<< /Type /Outlines /Last 4 0 R /Count 1 >>", []string{"<< /Title (A) >>"}, WhyOutlineMissingFirst, "4 0 R"},
			{"null First with Last and Count", "<< /Type /Outlines /First null /Last 4 0 R /Count 1 >>", []string{"<< /Title (A) >>"}, WhyOutlineMissingFirst, "4 0 R"},
			{"proven-undefined First with Count", "<< /Type /Outlines /First 99 0 R /Count 1 >>", nil, WhyOutlineMissingFirst, "3 0 R"},
			{"Last only without First", "<< /Type /Outlines /Last 4 0 R >>", []string{"<< /Title (A) >>"}, WhyOutlineMissingFirst, "4 0 R"},
			{"nonzero Count without First or Last", "<< /Type /Outlines /Count 2 >>", nil, WhyOutlineMissingFirst, "3 0 R"},
			{"wrong-type Last without First", "<< /Type /Outlines /Last (bad) >>", nil, WhyWrongType, "3 0 R"},
			{"duplicate Last without First", "<< /Type /Outlines /Last 4 0 R /Last 4 0 R >>", []string{"<< /Title (A) >>"}, WhyDuplicateKey, "3 0 R"},
			{"wrong-type Count without First", "<< /Type /Outlines /Count (bad) >>", nil, WhyWrongType, "3 0 R"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				objs := append([]string{tc.root}, tc.extra...)
				got, err := openOutlineDoc(t, outlinePDF("/Outlines 3 0 R", objs...)).Outline(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if len(got.Items) != 0 || len(got.BranchProblems) != 1 || got.BranchProblems[0].Why != tc.wantWhy {
					t.Fatalf("items=%d problems=%+v, want 0 and %q", len(got.Items), got.BranchProblems, tc.wantWhy)
				}
				loc, _, err := got.BranchProblems[0].Locate(t.Context())
				if err != nil || loc.Object != tc.wantObj {
					t.Fatalf("loc=%+v err=%v, want %q", loc, err, tc.wantObj)
				}
			})
		}
	})

	t.Run("null and proven-undefined endpoints do not cause false problems", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			root string
			more []string
			want int
		}{
			{"absent First with null Last and zero Count", "<< /Type /Outlines /Last null /Count 0 >>", nil, 0},
			{"absent First with proven-undefined Last", "<< /Type /Outlines /Last 99 0 R >>", nil, 0},
			{"present First with null Last", "<< /Type /Outlines /First 4 0 R /Last null >>", []string{"<< /Title (A) >>"}, 1},
			{"present First with proven-undefined Last", "<< /Type /Outlines /First 4 0 R /Last 99 0 R >>", []string{"<< /Title (A) >>"}, 1},
			{"correct single-item First==Last", "<< /Type /Outlines /First 4 0 R /Last 4 0 R /Count 1 >>", []string{"<< /Title (A) >>"}, 1},
			{"correct two-item chain reaching Last", "<< /Type /Outlines /First 4 0 R /Last 5 0 R /Count 2 >>", []string{"<< /Title (A) /Next 5 0 R >>", "<< /Title (B) >>"}, 2},
		} {
			t.Run(tc.name, func(t *testing.T) {
				objs := append([]string{tc.root}, tc.more...)
				got, err := openOutlineDoc(t, outlinePDF("/Outlines 3 0 R", objs...)).Outline(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if len(got.Items) != tc.want || len(got.BranchProblems) != 0 {
					t.Fatalf("items=%d problems=%+v, want %d and 0", len(got.Items), got.BranchProblems, tc.want)
				}
			})
		}
	})

	t.Run("closed item missing First or mismatched Last preserves siblings", func(t *testing.T) {
		// Item 1 (obj 4): closed (/Count -2) with no First -> missing-first; Next -> Item 2 (obj 5)
		// Item 2 (obj 5): closed (/Count -2) with First 6 /Last 7, but 6 has no Next -> last-mismatch; Next -> Item 3 (obj 8)
		data := outlinePDF("/Outlines 3 0 R",
			"<< /Type /Outlines /First 4 0 R /Last 8 0 R /Count 3 >>",
			"<< /Title (One) /Count -2 /Next 5 0 R >>",
			"<< /Title (Two) /Count -2 /First 6 0 R /Last 7 0 R /Next 8 0 R >>",
			"<< /Title (Two-One) >>",
			"<< /Title (Two-Two-Unlinked) >>",
			"<< /Title (Three) >>",
		)
		got, err := openOutlineDoc(t, data).Outline(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Items) != 4 {
			t.Fatalf("got %d items, want 4 (1, 2, 2.1, 3)", len(got.Items))
		}
		if len(got.BranchProblems) != 2 ||
			got.BranchProblems[0].ParentPath != "1" || got.BranchProblems[0].Why != WhyOutlineMissingFirst ||
			got.BranchProblems[1].ParentPath != "2" || got.BranchProblems[1].Why != WhyOutlineLastMismatch {
			t.Fatalf("problems = %+v", got.BranchProblems)
		}
	})

	t.Run("broken Next or item limit does not double-count Last mismatch", func(t *testing.T) {
		// Root Last is 6 0 R, but item 4 has wrong-type Next -> only ONE branch problem.
		data := outlinePDF("/Outlines 3 0 R",
			"<< /Type /Outlines /First 4 0 R /Last 5 0 R >>",
			"<< /Title (A) /Next (bad) >>",
			"<< /Title (B) >>",
		)
		got, err := openOutlineDoc(t, data).Outline(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(got.BranchProblems) != 1 || got.BranchProblems[0].Why != WhyWrongType || got.BranchProblems[0].Link != "Next" {
			t.Fatalf("problems = %+v, want single Next wrong-type without Last double count", got.BranchProblems)
		}
	})

	t.Run("unreadable Last in repaired file is unknown", func(t *testing.T) {
		data := outlinePDF("/Outlines 3 0 R",
			"<< /Type /Outlines /First 4 0 R /Last 99 0 R >>",
			"<< /Title (A) >>",
		)
		damaged := bytes.Replace(data, []byte("%PDF-1.7\n"), []byte("%PDF-1.7\n%pad\n"), 1)
		got, err := openOutlineDoc(t, damaged).Outline(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(got.BranchProblems) != 1 || got.BranchProblems[0].Link != "Last" || got.BranchProblems[0].Why != WhyMissing {
			t.Fatalf("problems = %+v, want Last WhyMissing", got.BranchProblems)
		}
	})

	t.Run("Last pointing to visited item in container proper subtree is accepted with fixed IDs", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			extra     []string
			wantPaths []string
		}{
			{
				name: "root and nested Last point to last pre-order descendant including closed subtree",
				extra: []string{
					// obj 3: root, Last -> obj 7 (deepest descendant of closed item 2)
					"<< /Type /Outlines /First 4 0 R /Last 7 0 R /Count 2 >>",
					// obj 4: item 1 (closed), First 5, Last 6 (grandchild 1.1.1)
					"<< /Title (One) /Count -2 /First 5 0 R /Last 6 0 R /Next 8 0 R >>",
					// obj 5: item 1.1, First 6, Last 6
					"<< /Title (One-One) /First 6 0 R /Last 6 0 R >>",
					// obj 6: item 1.1.1
					"<< /Title (One-One-One) >>",
					// obj 7: item 2.1 (child of obj 8)
					"<< /Title (Two-One) >>",
					// obj 8: item 2 (closed), First 7, Last 7
					"<< /Title (Two) /Count -1 /First 7 0 R /Last 7 0 R >>",
				},
				wantPaths: []string{"1", "1.1", "1.1.1", "2", "2.1"},
			},
			{
				name: "root and nested Last point to earlier visited immediate sibling",
				extra: []string{
					// obj 3: root, First 4 -> Next 7 -> Next 8, Last -> 4 (earlier immediate sibling)
					"<< /Type /Outlines /First 4 0 R /Last 4 0 R /Count 3 >>",
					// obj 4: item 1, First 5 -> Next 6, Last -> 5 (earlier immediate sibling)
					"<< /Title (One) /First 5 0 R /Last 5 0 R /Next 7 0 R >>",
					// obj 5: item 1.1
					"<< /Title (One-One) /Next 6 0 R >>",
					// obj 6: item 1.2
					"<< /Title (One-Two) >>",
					// obj 7: item 2
					"<< /Title (Two) /Next 8 0 R >>",
					// obj 8: item 3
					"<< /Title (Three) >>",
				},
				wantPaths: []string{"1", "1.1", "1.2", "2", "3"},
			},
			{
				name: "container Last points to visited descendant of earlier sibling in same container",
				extra: []string{
					// obj 3: root, Last -> 6 (grandchild of earlier sibling 1)
					"<< /Type /Outlines /First 4 0 R /Last 6 0 R /Count 2 >>",
					// obj 4: item 1 (closed), First 5 -> Next 7, Last -> 6 (child of 1.1)
					"<< /Title (One) /Count -3 /First 5 0 R /Last 6 0 R /Next 8 0 R >>",
					// obj 5: item 1.1
					"<< /Title (One-One) /First 6 0 R /Last 6 0 R /Next 7 0 R >>",
					// obj 6: item 1.1.1
					"<< /Title (One-One-One) >>",
					// obj 7: item 1.2
					"<< /Title (One-Two) >>",
					// obj 8: item 2
					"<< /Title (Two) >>",
				},
				wantPaths: []string{"1", "1.1", "1.1.1", "1.2", "2"},
			},
			{
				name: "direct container item accepts indirect child Last",
				extra: []string{
					"<< /Type /Outlines /First << /Title (Direct) /First 4 0 R /Last 5 0 R >> >>",
					"<< /Title (Child-One) /Next 5 0 R >>",
					"<< /Title (Child-Two) >>",
				},
				wantPaths: []string{"1", "1.1", "1.2"},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got, err := openOutlineDoc(t, outlinePDF("/Lang (en-US) /Outlines 3 0 R", tc.extra...)).Outline(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if len(got.BranchProblems) != 0 || got.ItemsTruncated {
					t.Fatalf("problems=%+v truncated=%v, want none", got.BranchProblems, got.ItemsTruncated)
				}
				if len(got.Items) != len(tc.wantPaths) {
					t.Fatalf("items=%d, want %d", len(got.Items), len(tc.wantPaths))
				}
				for i, want := range tc.wantPaths {
					if got.Items[i].Path != want {
						t.Errorf("item %d path=%q, want %q", i, got.Items[i].Path, want)
					}
					_, id, err := got.Items[i].Locate(t.Context())
					if err != nil || id.MayMove {
						t.Errorf("item %d id=%+v err=%v, want fixed ID", i, id, err)
					}
				}
			})
		}
	})

	t.Run("Last outside container proper subtree remains outline-last-mismatch and marks IDs movable", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			extra      []string
			wantParent string
			wantObj    string
		}{
			{
				name: "root Last points to Outlines root itself",
				extra: []string{
					"<< /Type /Outlines /First 4 0 R /Last 3 0 R >>",
					"<< /Title (One) >>",
				},
				wantParent: "root",
				wantObj:    "3 0 R",
			},
			{
				name: "nested Last points to Outlines root",
				extra: []string{
					"<< /Type /Outlines /First 4 0 R /Last 4 0 R >>",
					"<< /Title (One) /First 5 0 R /Last 3 0 R >>",
					"<< /Title (One-One) >>",
				},
				wantParent: "1",
				wantObj:    "3 0 R",
			},
			{
				name: "nested Last points to container itself",
				extra: []string{
					"<< /Type /Outlines /First 4 0 R /Last 4 0 R >>",
					"<< /Title (One) /First 5 0 R /Last 4 0 R >>",
					"<< /Title (One-One) >>",
				},
				wantParent: "1",
				wantObj:    "4 0 R",
			},
			{
				name: "nested Last points to ancestor",
				extra: []string{
					"<< /Type /Outlines /First 4 0 R /Last 4 0 R >>",
					"<< /Title (One) /First 5 0 R /Last 5 0 R >>",
					"<< /Title (One-One) /First 6 0 R /Last 4 0 R >>",
					"<< /Title (One-One-One) >>",
				},
				wantParent: "1.1",
				wantObj:    "4 0 R",
			},
			{
				name: "nested Last points to earlier cross-branch visited item",
				extra: []string{
					"<< /Type /Outlines /First 4 0 R /Last 6 0 R >>",
					"<< /Title (One) /First 5 0 R /Last 5 0 R /Next 6 0 R >>",
					"<< /Title (One-One) >>",
					"<< /Title (Two) /First 7 0 R /Last 5 0 R >>",
					"<< /Title (Two-One) >>",
				},
				wantParent: "2",
				wantObj:    "5 0 R",
			},
			{
				name: "nested Last points to later cross-branch item",
				extra: []string{
					"<< /Type /Outlines /First 4 0 R /Last 6 0 R >>",
					"<< /Title (One) /First 5 0 R /Last 6 0 R /Next 6 0 R >>",
					"<< /Title (One-One) >>",
					"<< /Title (Two) >>",
				},
				wantParent: "1",
				wantObj:    "6 0 R",
			},
			{
				name: "direct container Last points to earlier indirect sibling outside its subtree",
				extra: []string{
					"<< /Type /Outlines /First 4 0 R /Last 4 0 R >>",
					"<< /Title (One) /Next << /Title (DirectTwo) /First 5 0 R /Last 4 0 R >> >>",
					"<< /Title (Two-One) >>",
				},
				wantParent: "2",
				wantObj:    "4 0 R",
			},
			{
				name: "direct dictionary Last is rejected",
				extra: []string{
					"<< /Type /Outlines /First 4 0 R /Last << /Title (Direct) >> >>",
					"<< /Title (One) >>",
				},
				wantParent: "root",
				wantObj:    "4 0 R",
			},
			{
				name: "nested disconnected unvisited Last is rejected",
				extra: []string{
					"<< /Type /Outlines /First 4 0 R /Last 4 0 R >>",
					"<< /Title (One) /First 5 0 R /Last 6 0 R >>",
					"<< /Title (One-One) >>",
					"<< /Title (Orphan) >>",
				},
				wantParent: "1",
				wantObj:    "6 0 R",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got, err := openOutlineDoc(t, outlinePDF("/Lang (en-US) /Outlines 3 0 R", tc.extra...)).Outline(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if len(got.BranchProblems) != 1 || got.BranchProblems[0].Why != WhyOutlineLastMismatch ||
					got.BranchProblems[0].ParentPath != tc.wantParent || got.BranchProblems[0].Link != "Last" {
					t.Fatalf("problems=%+v, want single %s on %q", got.BranchProblems, WhyOutlineLastMismatch, tc.wantParent)
				}
				ploc, _, err := got.BranchProblems[0].Locate(t.Context())
				if err != nil || ploc.Object != tc.wantObj {
					t.Fatalf("problem loc=%+v err=%v, want %q", ploc, err, tc.wantObj)
				}
				for i, item := range got.Items {
					_, id, err := item.Locate(t.Context())
					if err != nil || !id.MayMove {
						t.Errorf("item %d id=%+v err=%v, want MayMove=true", i, id, err)
					}
				}
			})
		}
	})

	t.Run("in-subtree Last preserves independent missing-first, alias, and damaged title", func(t *testing.T) {
		// Root Last -> 6 (visited descendant of item 1), item 2 has missing First (Count -1),
		// item 1.1 has a damaged title. Only the independent missing-first problem is reported.
		data := outlinePDF("/Lang (en-US) /Outlines 3 0 R",
			"<< /Type /Outlines /First 4 0 R /Last 6 0 R /Count 2 >>",
			"<< /Title (One) /First 5 0 R /Last 6 0 R /Next 7 0 R >>",
			"<< /Title <FEFF00> /First 6 0 R /Last 6 0 R >>",
			"<< /Title (One-One-One) >>",
			"<< /Title (Two) /Count -1 >>",
		)
		got, err := openOutlineDoc(t, data).Outline(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Items) != 4 {
			t.Fatalf("items=%d, want 4", len(got.Items))
		}
		if got.Items[1].Title.State != OutlineEntryUnknown || got.Items[1].Title.Why != WhyBadText {
			t.Fatalf("item 1.1 title=%+v, want WhyBadText", got.Items[1].Title)
		}
		if len(got.BranchProblems) != 1 || got.BranchProblems[0].ParentPath != "2" || got.BranchProblems[0].Why != WhyOutlineMissingFirst {
			t.Fatalf("problems=%+v, want single missing-first on 2", got.BranchProblems)
		}
	})
}

func TestOutlineInlineLanguageAndCountryValidation(t *testing.T) {
	for _, tc := range []struct {
		code   string
		wantOK bool
	}{
		{"en", true},
		{"EN", true},
		{"En", true},
		{"enUS", true},
		{"ENus", true},
		{"enUs", true},
		{"jaJP", true},
		{"nbNO", true},
		{"NbNo", true},
		{"tlPH", true},
		{"twGH", true},
		{"heIL", true},
		{"idID", true},
		// Unknown / unassigned languages
		{"zz", false},
		{"ZZ", false},
		{"xx", false},
		{"qa", false},
		{"zzUS", false},
		// Deprecated CLDR/ISO aliases and historical codes left unmapped by x/text
		{"in", false},
		{"iw", false},
		{"ji", false},
		{"jw", false},
		{"mo", false},
		{"bh", false},
		{"Bh", false},
		{"sh", false},
		{"sH", false},
		// Private-use / user-assigned ISO 3166 regions
		{"enZZ", false},
		{"enAA", false},
		{"enXA", false},
		{"enQM", false},
		{"enXK", false},
		// Macroregions / non-ISO-3166-1 reserved / deprecated aliases / historical regions
		{"enEU", false},
		{"enQO", false},
		{"enUN", false},
		{"enEZ", false},
		{"enUK", false},
		{"enDD", false},
		{"enFX", false},
		{"enAC", false},
		{"enAN", false},
		{"enCP", false},
		{"enCS", false},
		{"enDG", false},
		{"enFQ", false},
		{"enFq", false},
		{"enNT", false},
		{"enPC", false},
		{"enSU", false},
		{"enSu", false},
		{"enTA", false},
		{"enYU", false},
	} {
		t.Run(tc.code, func(t *testing.T) {
			data := outlinePDF("/Outlines 3 0 R",
				"<< /Type /Outlines /First 4 0 R >>",
				"<< /Title "+encodeUTF16BEHex(langEsc(tc.code), "Hello")+" >>",
			)
			got, err := openOutlineDoc(t, data).Outline(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			title := got.Items[0].Title
			if tc.wantOK {
				if title.State != OutlineEntryPresent || !title.CoveredByInlineLang {
					t.Fatalf("%s: got %+v, want present covered", tc.code, title)
				}
			} else {
				if title.State != OutlineEntryUnknown || title.Why != WhyOutlineTitleLangUnrecognized {
					t.Fatalf("%s: got %+v, want unknown %q", tc.code, title, WhyOutlineTitleLangUnrecognized)
				}
			}
		})
	}

	t.Run("exhaustive 676-pair counts match 183 active ISO 639-1 and 249 assigned ISO 3166-1 codes", func(t *testing.T) {
		langs, countries := 0, 0
		for a := byte('a'); a <= 'z'; a++ {
			for b := byte('a'); b <= 'z'; b++ {
				pair := string([]byte{a, b})
				if validOutlineInlineLang(pair) {
					langs++
				}
				if validOutlineInlineCountry(pair) {
					countries++
				}
			}
		}
		if langs != 183 || countries != 249 {
			t.Fatalf("validOutlineInlineLang=%d validOutlineInlineCountry=%d, want 183 and 249", langs, countries)
		}
	})
}

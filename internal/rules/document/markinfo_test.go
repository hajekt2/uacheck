package document

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// answer is "pass", "not_applicable", or the outcome and code of the only finding.
func answer(t *testing.T, doc *facts.Document, check func(context.Context, *facts.Document) (rule.Result, error)) string {
	t.Helper()
	result, err := check(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	completed := result
	completed.Findings = slices.Clone(result.Findings)
	for i := range completed.Findings {
		completed.Findings[i].RuleID = result.RuleID // as the engine does
	}
	if err := completed.Complete(t.Context()); err != nil {
		t.Fatal(err)
	}
	if result.Outcome == rule.OutcomePass {
		if result.Counts != (rule.Counts{Passed: 1}) || len(result.Findings) != 0 {
			t.Fatalf("pass = %+v", result)
		}
		return "pass"
	}
	if result.Outcome == rule.OutcomeNotApplicable {
		if result.Counts != (rule.Counts{}) || len(result.Findings) != 0 {
			t.Fatalf("not applicable = %+v", result)
		}
		return "not_applicable"
	}
	want := rule.Counts{}
	if result.Outcome == rule.OutcomeFail {
		want.Failed = 1
	}
	if result.Counts != want || len(result.Findings) != 1 || completed.Findings[0].Location.On != rule.OnDocument {
		t.Fatalf("result = %+v", result)
	}
	return string(result.Outcome) + " " + result.Findings[0].Code
}

// explains checks the message of an undecided answer: what was not read and why.
// It does not call the file damaged, because a limit of uacheck may be the cause.
func explains(t *testing.T, doc *facts.Document, check func(context.Context, *facts.Document) (rule.Result, error), catalog bool) {
	t.Helper()
	result, err := check(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome != rule.OutcomeUndecided {
		return
	}
	key := map[string]string{"document-marked-tagged": "Marked", "no-suspect-content-flagged": "Suspects"}[result.RuleID]
	got := result.Findings[0]
	start := "uacheck could not read the " + key + " entry of the MarkInfo dictionary. "
	causes := map[string][]string{
		facts.WhyMissing:      {"did not find"},
		facts.WhyUnreadable:   {"may be unreadable or exceed a reader limit", "may form a loop or exceed the limit of 32 in a row"},
		facts.WhyWrongType:    {"is not a dictionary", "the " + key + " value is not true or false"},
		facts.WhyDuplicateKey: {"the " + key + " key is listed more than once"},
	}
	if catalog {
		start = "uacheck could not read the document catalog, so it does not know what the file says in the " + key + " entry of the MarkInfo dictionary. "
		causes = map[string][]string{
			facts.WhyMissing:    {"could not find the catalog object or found a null value"},
			facts.WhyUnreadable: {"may not be a dictionary", "may be unreadable", "may exceed a reader limit", "may form a loop or exceed the limit of 32 in a row"},
		}
	}
	rest, ok := strings.CutPrefix(got.Message, start)
	if !ok || len(causes[got.Code]) == 0 || strings.Contains(rest, "damaged") || !catalog && strings.Contains(rest, "catalog") {
		t.Errorf("%s message = %q", got.Code, got.Message)
	}
	for _, cause := range causes[got.Code] {
		if !strings.Contains(rest, cause) {
			t.Errorf("%s message lacks %q: %q", got.Code, cause, got.Message)
		}
	}
}

func open(t *testing.T, data []byte) *facts.Document {
	t.Helper()
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// file has the catalog entry and a StructTreeRoot dictionary (unless entry
// already specifies one) and, from object 6 on, the other objects.
func file(entry string, objects ...string) []byte {
	if !strings.Contains(entry, "/StructTreeRoot") {
		entry = strings.TrimSpace(entry + " /StructTreeRoot << /Type /StructTreeRoot >>")
	}
	return pdftest.Serialize(append(pdftest.DocumentFlagObjects(entry, ""), objects...))
}

func fileRaw(entry string, objects ...string) []byte {
	return pdftest.Serialize(append(pdftest.DocumentFlagObjects(entry, ""), objects...))
}

func TestMarkInfoFlags(t *testing.T) {
	const (
		pass      = "pass"
		noDict    = "fail mark-info-missing"
		noMarked  = "fail marked-missing"
		unmarked  = "fail marked-false"
		suspect   = "fail suspects-true"
		wrongType = "undecided wrong-type"
		unread    = "undecided object-unreadable"
		twice     = "undecided duplicate-key"
	)
	for _, tc := range []struct {
		name             string
		entry            string
		objects          []string
		marked, suspects string
	}{
		{"no dictionary", "", nil, noDict, pass},
		{"null dictionary", "/MarkInfo null", nil, noDict, pass},
		{"indirect null dictionary", "/MarkInfo 6 0 R", []string{"null"}, noDict, pass},
		{"undefined dictionary", "/MarkInfo 90 0 R", nil, noDict, pass},
		{"wrong generation", "/MarkInfo 6 1 R", []string{"<< /Marked true /Suspects true >>"}, noDict, pass},
		{"empty dictionary", "/MarkInfo << >>", nil, noMarked, pass},
		{"both good", "/MarkInfo << /Marked true /Suspects false >>", nil, pass, pass},
		{"marked only", "/MarkInfo << /Marked true >>", nil, pass, pass},
		{"both bad", "/MarkInfo << /Marked false /Suspects true >>", nil, unmarked, suspect},
		{"suspects only", "/MarkInfo << /Suspects true >>", nil, noMarked, suspect},
		{"null entries", "/MarkInfo << /Marked null /Suspects null >>", nil, noMarked, pass},
		{"indirect values", "/MarkInfo 6 0 R", []string{"<< /Marked 7 0 R /Suspects 8 0 R >>", "true", "true"}, pass, suspect},
		{"reference chain", "/MarkInfo << /Marked 6 0 R >>", []string{"7 0 R", "false"}, unmarked, pass},
		{"indirect null entries", "/MarkInfo << /Marked 6 0 R /Suspects 90 0 R >>", []string{"null"}, noMarked, pass},

		{"number dictionary", "/MarkInfo 42", nil, wrongType, wrongType},
		{"array dictionary", "/MarkInfo [true]", nil, wrongType, wrongType},
		{"stream dictionary", "/MarkInfo 6 0 R", []string{pdftest.Stream("/Marked true", "")}, wrongType, wrongType},
		{"name values", "/MarkInfo << /Marked /true /Suspects /false >>", nil, wrongType, wrongType},
		{"number values", "/MarkInfo << /Marked 1 /Suspects 0 >>", nil, wrongType, wrongType},
		{"string value", "/MarkInfo << /Marked (true) >>", nil, wrongType, pass},
		{"reference loop", "/MarkInfo 6 0 R", []string{"7 0 R", "6 0 R"}, unread, unread},
		{"two dictionaries", "/MarkInfo << /Marked true >> /MarkInfo << /Marked false >>", nil, twice, twice},
		{"other key twice, no dictionary", "/PageMode /UseNone /PageMode /UseNone", nil, noDict, pass},
		{"other key twice", "/PageMode /UseNone /PageMode /UseNone /MarkInfo << /Marked true /Suspects true >>", nil, pass, suspect},

		{"false beside wrong type", "/MarkInfo << /Marked false /Suspects 0 >>", nil, unmarked, wrongType},
		{"true beside wrong type", "/MarkInfo << /Marked 1 /Suspects true >>", nil, wrongType, suspect},
		{"false beside loop", "/MarkInfo << /Marked false /Suspects 6 0 R >>", []string{"6 0 R"}, unmarked, unread},
		{"true beside loop", "/MarkInfo << /Marked 6 0 R /Suspects true >>", []string{"6 0 R"}, unread, suspect},
		{"marked twice", "/MarkInfo << /Marked true /Marked false /Suspects true >>", nil, twice, suspect},
		{"suspects twice", "/MarkInfo << /Marked false /Suspects true /Suspects false >>", nil, unmarked, twice},
		{"marked three times", "/MarkInfo << /Marked true /Marked false /Marked true /Suspects true >>", nil, twice, suspect},
		{"suspects three times", "/MarkInfo << /Marked false /Suspects true /Suspects false /Suspects true >>", nil, unmarked, twice},
		{"both three times", "/MarkInfo << /Marked true /Suspects true /Marked false /Suspects false /Marked true /Suspects true >>", nil, twice, twice},
		{"dictionary three times", "/MarkInfo << /Marked true >> /MarkInfo << /Marked false >> /MarkInfo << /Suspects true >>", nil, twice, twice},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := open(t, file(tc.entry, tc.objects...))
			if got := answer(t, doc, MarkedTagged); got != tc.marked {
				t.Errorf("marked = %q, want %q", got, tc.marked)
			}
			if got := answer(t, doc, NoSuspects); got != tc.suspects {
				t.Errorf("suspects = %q, want %q", got, tc.suspects)
			}
			explains(t, doc, MarkedTagged, false)
			explains(t, doc, NoSuspects, false)
		})
	}
}

// In a file that needs repair an object that is not found may only be lost.
func TestMarkInfoLostObject(t *testing.T) {
	data := file("/MarkInfo << /Marked false /Suspects 90 0 R >>")
	start := bytes.LastIndex(data, []byte("startxref\n"))
	damaged := append(bytes.Clone(data[:start]), "startxref\n7\n%%EOF\n"...)
	doc := open(t, damaged)
	if got := answer(t, doc, MarkedTagged); got != "fail marked-false" {
		t.Errorf("marked = %q", got)
	}
	if got := answer(t, doc, NoSuspects); got != "undecided object-missing" {
		t.Errorf("suspects = %q", got)
	}
	explains(t, doc, NoSuspects, false)
}

// references is a chain of objects, numbered from first, that ends in last. A
// reference to the first one makes n references in a row.
func references(first, n int, last string) []string {
	var objects []string
	for i := 1; i < n; i++ {
		objects = append(objects, fmt.Sprintf("%d 0 R", first+i))
	}
	return append(objects, last)
}

// writtenAgain loses the cross-reference data and writes the number of the
// catalog once more.
func writtenAgain(data []byte, object string) []byte {
	xref := bytes.LastIndex(data, []byte("xref\n0 "))
	start := bytes.LastIndex(data, []byte("startxref\n"))
	return slices.Concat(data[:xref], []byte("1 0 obj\n"+object+"\nendobj\n"), data[xref:start], []byte("startxref\n7\n%%EOF\n"))
}

func TestMarkInfoReferenceLimit(t *testing.T) {
	const unread = "undecided object-unreadable"
	for _, tc := range []struct {
		name, entry, last string
		marked, suspects  string // at the limit
		over              [2]string
	}{
		{"dictionary", "/MarkInfo 6 0 R", "<< /Marked true /Suspects false >>", "pass", "pass", [2]string{unread, unread}},
		{"Marked", "/MarkInfo << /Marked 6 0 R /Suspects true >>", "true", "pass", "fail suspects-true", [2]string{unread, "fail suspects-true"}},
		{"Suspects", "/MarkInfo << /Marked false /Suspects 6 0 R >>", "false", "fail marked-false", "pass", [2]string{"fail marked-false", unread}},
	} {
		for n, want := range map[int][2]string{32: {tc.marked, tc.suspects}, 33: tc.over} {
			t.Run(fmt.Sprintf("%s %d", tc.name, n), func(t *testing.T) {
				doc := open(t, file(tc.entry, references(6, n, tc.last)...))
				if got := [2]string{answer(t, doc, MarkedTagged), answer(t, doc, NoSuspects)}; got != want {
					t.Errorf("answers = %q, want %q", got, want)
				}
				explains(t, doc, MarkedTagged, false)
				explains(t, doc, NoSuspects, false)
			})
		}
	}
	// The catalog is behind a chain only in a file that is read by recovery. The
	// dictionary at the end has no Type, or the reader would take it for the Root.
	for n, want := range map[int]string{32: "pass", 33: unread} {
		t.Run(fmt.Sprintf("catalog %d", n), func(t *testing.T) {
			const entry = "/MarkInfo << /Marked true /Suspects false >> /StructTreeRoot << /Type /StructTreeRoot >>"
			// The trailer and object 1 are the first two references.
			last := strings.Replace(pdftest.DocumentFlagObjects(entry, "")[0], "/Type /Catalog ", "", 1)
			chain := references(6, n-1, last)
			doc := open(t, writtenAgain(file(entry, chain...), "6 0 R"))
			for _, check := range []func(context.Context, *facts.Document) (rule.Result, error){MarkedTagged, NoSuspects} {
				if got := answer(t, doc, check); got != want {
					t.Errorf("answer = %q, want %q", got, want)
				}
				explains(t, doc, check, true)
			}
		})
	}
}

func TestMarkInfoStopped(t *testing.T) {
	doc := open(t, file("/MarkInfo << /Marked 90 0 R /Suspects 90 0 R >>"))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, check := range []func(context.Context, *facts.Document) (rule.Result, error){MarkedTagged, NoSuspects} {
		if _, err := check(ctx, doc); !errors.Is(err, context.Canceled) {
			t.Errorf("error = %v, want canceled", err)
		}
		// A stopped run leaves nothing behind.
		answer(t, doc, check)
	}
	if _, err := doc.MarkInfo(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want canceled", err)
	}
}

// A catalog that is not known says nothing about its MarkInfo entry.
func TestMarkInfoUnknownCatalog(t *testing.T) {
	// The trailer names a generation of the catalog that the file does not have.
	wrongGeneration := func(data []byte) []byte {
		return bytes.Replace(data, []byte("/Root 1 0 R"), []byte("/Root 1 1 R"), 1)
	}
	stream := func(data []byte) []byte { return writtenAgain(data, pdftest.Stream("", "")) }
	null := func(data []byte) []byte { return writtenAgain(data, "null") }
	for _, tc := range []struct {
		name   string
		damage func([]byte) []byte
		want   string
	}{
		{"wrong generation", wrongGeneration, "undecided object-missing"},
		{"stream", stream, "undecided object-unreadable"},
		{"null", null, "undecided object-missing"},
	} {
		for _, entry := range []string{"/MarkInfo << /Marked true /Suspects false >>", "/MarkInfo << /Marked false /Suspects true >>", ""} {
			t.Run(tc.name+" "+entry, func(t *testing.T) {
				doc := open(t, tc.damage(file(entry)))
				for _, check := range []func(context.Context, *facts.Document) (rule.Result, error){MarkedTagged, NoSuspects} {
					if got := answer(t, doc, check); got != tc.want {
						t.Errorf("answer = %q, want %q", got, tc.want)
						continue
					}
					explains(t, doc, check, true)
				}
			})
		}
	}
}

// MarkedTagged requires a StructTreeRoot dictionary in the catalog (ISO 14289-1
// 7.1; ISO 32000-1 14.8.1), even when pages have no content. NoSuspects does
// not depend on StructTreeRoot.
func TestMarkInfoStructTreeRoot(t *testing.T) {
	const (
		missing   = "fail struct-tree-root-missing"
		wrongType = "undecided wrong-type"
		unread    = "undecided object-unreadable"
		twice     = "undecided duplicate-key"
	)
	for _, tc := range []struct {
		name     string
		entry    string
		objects  []string
		marked   string
		suspects string
	}{
		{"missing StructTreeRoot on empty page", "/MarkInfo << /Marked true >>", nil, missing, "pass"},
		{"null StructTreeRoot", "/MarkInfo << /Marked true >> /StructTreeRoot null", nil, missing, "pass"},
		{"undefined StructTreeRoot", "/MarkInfo << /Marked true >> /StructTreeRoot 90 0 R", nil, missing, "pass"},
		{"indirect StructTreeRoot", "/MarkInfo << /Marked true >> /StructTreeRoot 6 0 R", []string{"<< /Type /StructTreeRoot >>"}, "pass", "pass"},
		{"wrong-type StructTreeRoot", "/MarkInfo << /Marked true /Suspects true >> /StructTreeRoot 42", nil, wrongType, "fail suspects-true"},
		{"looping StructTreeRoot", "/MarkInfo << /Marked true /Suspects true >> /StructTreeRoot 6 0 R", []string{"6 0 R"}, unread, "fail suspects-true"},
		{"duplicate StructTreeRoot", "/MarkInfo << /Marked true >> /StructTreeRoot << >> /StructTreeRoot << >>", nil, twice, "pass"},
		{"unreadable MarkInfo with missing StructTreeRoot fails", "/MarkInfo 42", nil, missing, wrongType},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := open(t, fileRaw(tc.entry, tc.objects...))
			if got := answer(t, doc, MarkedTagged); got != tc.marked {
				t.Errorf("marked = %q, want %q", got, tc.marked)
			}
			if got := answer(t, doc, NoSuspects); got != tc.suspects {
				t.Errorf("suspects = %q, want %q", got, tc.suspects)
			}
		})
	}
	// Damaged file with unresolved StructTreeRoot reference stays undecided.
	data := fileRaw("/MarkInfo << /Marked true >> /StructTreeRoot 90 0 R")
	start := bytes.LastIndex(data, []byte("startxref\n"))
	damaged := append(bytes.Clone(data[:start]), "startxref\n7\n%%EOF\n"...)
	doc := open(t, damaged)
	if got := answer(t, doc, MarkedTagged); got != "undecided object-missing" {
		t.Errorf("damaged unresolved StructTreeRoot: marked = %q, want undecided object-missing", got)
	}
}

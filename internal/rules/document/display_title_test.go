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

const (
	titlePass    = "pass"
	titleNoDict  = "fail viewer-preferences-missing"
	titleNoEntry = "fail display-doc-title-missing"
	titleFalse   = "fail display-doc-title-false"
	titleType    = "undecided wrong-type"
	titleUnread  = "undecided object-unreadable"
	titleLost    = "undecided object-missing"
	titleTwice   = "undecided duplicate-key"
)

// titleNotRead is the one message for every answer that cannot say which of its
// causes applies.
const titleNotRead = "uacheck could not read DisplayDocTitle in the catalog's ViewerPreferences dictionary. An object may be missing or unreadable, or a key may be repeated. References may form a loop or exceed the limit of 32 in a row. Check the catalog, preferences and their references, or export the file again."

// needsRepair returns the file with a cross-reference offset that leads nowhere.
func needsRepair(data []byte) []byte {
	start := bytes.LastIndex(data, []byte("startxref\n"))
	return append(bytes.Clone(data[:start]), "startxref\n7\n%%EOF\n"...)
}

func TestDisplayTitle(t *testing.T) {
	for _, tc := range []struct {
		name    string
		entry   string
		objects []string
		want    string
	}{
		{"true", "/ViewerPreferences << /DisplayDocTitle true >>", nil, titlePass},
		{"false", "/ViewerPreferences << /DisplayDocTitle false >>", nil, titleFalse},
		{"no dictionary", "", nil, titleNoDict},
		{"empty dictionary", "/ViewerPreferences << >>", nil, titleNoEntry},
		{"other preferences only", "/ViewerPreferences << /HideToolbar true >>", nil, titleNoEntry},
		{"true beside other preferences", "/ViewerPreferences << /HideToolbar 42 /DisplayDocTitle true >>", nil, titlePass},

		{"indirect dictionary", "/ViewerPreferences 6 0 R", []string{"<< /DisplayDocTitle true >>"}, titlePass},
		{"indirect true", "/ViewerPreferences << /DisplayDocTitle 6 0 R >>", []string{"true"}, titlePass},
		{"indirect false", "/ViewerPreferences 6 0 R", []string{"<< /DisplayDocTitle 7 0 R >>", "false"}, titleFalse},
		{"reference chain", "/ViewerPreferences << /DisplayDocTitle 6 0 R >>", []string{"7 0 R", "true"}, titlePass},

		{"null dictionary", "/ViewerPreferences null", nil, titleNoDict},
		{"indirect null dictionary", "/ViewerPreferences 6 0 R", []string{"null"}, titleNoDict},
		{"undefined dictionary", "/ViewerPreferences 90 0 R", nil, titleNoDict},
		{"dictionary of another generation", "/ViewerPreferences 6 1 R", []string{"<< /DisplayDocTitle true >>"}, titleNoDict},
		{"null entry", "/ViewerPreferences << /DisplayDocTitle null >>", nil, titleNoEntry},
		{"indirect null entry", "/ViewerPreferences << /DisplayDocTitle 6 0 R >>", []string{"null"}, titleNoEntry},
		{"undefined entry", "/ViewerPreferences << /DisplayDocTitle 90 0 R >>", nil, titleNoEntry},
		{"entry of another generation", "/ViewerPreferences << /DisplayDocTitle 6 1 R >>", []string{"true"}, titleNoEntry},

		{"number dictionary", "/ViewerPreferences 42", nil, titleType},
		{"array dictionary", "/ViewerPreferences [true]", nil, titleType},
		{"boolean dictionary", "/ViewerPreferences true", nil, titleType},
		{"stream dictionary", "/ViewerPreferences 6 0 R", []string{pdftest.Stream("/DisplayDocTitle true", "")}, titleType},
		{"name entry", "/ViewerPreferences << /DisplayDocTitle /true >>", nil, titleType},
		{"number entry", "/ViewerPreferences << /DisplayDocTitle 1 >>", nil, titleType},
		{"string entry", "/ViewerPreferences << /DisplayDocTitle (true) >>", nil, titleType},
		{"array entry", "/ViewerPreferences << /DisplayDocTitle [true] >>", nil, titleType},
		{"indirect number entry", "/ViewerPreferences << /DisplayDocTitle 6 0 R >>", []string{"1"}, titleType},
		{"dictionary loop", "/ViewerPreferences 6 0 R", []string{"7 0 R", "6 0 R"}, titleUnread},
		{"entry loop", "/ViewerPreferences << /DisplayDocTitle 6 0 R >>", []string{"6 0 R"}, titleUnread},

		{"escaped keys", "/Viewer#50references << /Display#44ocTitle true >>", nil, titlePass},
		{"two dictionaries", "/ViewerPreferences << /DisplayDocTitle true >> /ViewerPreferences << /DisplayDocTitle false >>", nil, titleTwice},
		{"dictionary and null", "/ViewerPreferences << /DisplayDocTitle true >> /Viewer#50references null", nil, titleTwice},
		{"two entries", "/ViewerPreferences << /DisplayDocTitle true /DisplayDocTitle true >>", nil, titleTwice},
		{"two entries, one escaped", "/ViewerPreferences << /DisplayDocTitle true /Display#44ocTitle false >>", nil, titleTwice},
		{"two entries, one null", "/ViewerPreferences 6 0 R", []string{"<< /DisplayDocTitle null /DisplayDocTitle true >>"}, titleTwice},
		{"other preference twice", "/ViewerPreferences << /HideToolbar true /HideToolbar false /DisplayDocTitle true >>", nil, titlePass},
		{"other preference twice, no entry", "/ViewerPreferences << /HideToolbar true /HideToolbar false >>", nil, titleNoEntry},
		{"other catalog key twice", "/PageMode /UseNone /PageMode /UseNone /ViewerPreferences << /DisplayDocTitle false >>", nil, titleFalse},
		{"other catalog key twice, no dictionary", "/PageMode /UseNone /PageMode /UseNone", nil, titleNoDict},

		{"number structure tree", "/StructTreeRoot 42 /ViewerPreferences << /DisplayDocTitle true >>", nil, titlePass},
		{"looping structure tree", "/StructTreeRoot 6 0 R /ViewerPreferences << /DisplayDocTitle false >>", []string{"6 0 R"}, titleFalse},
		{"broken metadata", "/Metadata 6 0 R /ViewerPreferences << /DisplayDocTitle true >>", []string{"(no stream)"}, titlePass},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := answer(t, open(t, file(tc.entry, tc.objects...)), DisplayTitle); got != tc.want {
				t.Errorf("answer = %q, want %q", got, tc.want)
			}
		})
	}
}

// A catalog that is not read says nothing about the preferences in it: the
// finding must not speak of them as absent or of the wrong type.
func TestDisplayTitleCatalogNotRead(t *testing.T) {
	const entry = "/ViewerPreferences << /DisplayDocTitle true >>"
	for _, tc := range []struct {
		name string
		data []byte
		want string
	}{
		{"trailer names another generation", catalogOfAnotherGeneration(entry), titleLost},
		{"catalog replaced by a stream", catalogReplaced(entry, pdftest.Stream("", "")), titleUnread},
		{"catalog replaced by a number", catalogReplaced(entry, "42"), titleUnread},
		{"catalog replaced by null", catalogReplaced(entry, "null"), titleLost},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := open(t, tc.data)
			if got := answer(t, doc, DisplayTitle); got != tc.want {
				t.Errorf("answer = %q, want %q", got, tc.want)
			}
			result, err := DisplayTitle(t.Context(), doc)
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Findings) != 1 || result.Findings[0].Message != titleNotRead {
				t.Errorf("findings = %+v", result.Findings)
			}
		})
	}
}

// catalogOfAnotherGeneration has a trailer whose Root is not the catalog that is written.
func catalogOfAnotherGeneration(entry string) []byte {
	return bytes.Replace(file(entry), []byte("/Root 1 0 R"), []byte("/Root 1 1 R"), 1)
}

// catalogReplaced is a damaged file that writes the catalog object a second time.
func catalogReplaced(entry, object string) []byte {
	data := file(entry)
	at := bytes.LastIndex(data, []byte("\nxref\n")) + 1
	return needsRepair(slices.Concat(data[:at], []byte("1 0 obj\n"+object+"\nendobj\n"), data[at:]))
}

// A chain of references that is longer than uacheck follows shows no damage.
func TestDisplayTitleReferenceLimit(t *testing.T) {
	// chain ends in value at the given number of references, counting the one in
	// the file's entry, which leads to object 6.
	chain := func(references int, value string) []string {
		var objects []string
		for next := 7; next < 6+references; next++ {
			objects = append(objects, fmt.Sprintf("%d 0 R", next))
		}
		return append(objects, value)
	}
	for _, tc := range []struct{ name, entry, value string }{
		{"dictionary", "/ViewerPreferences 6 0 R", "<< /DisplayDocTitle true >>"},
		{"boolean", "/ViewerPreferences << /DisplayDocTitle 6 0 R >>", "true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, at := range []struct {
				references int
				outcome    rule.Outcome
				counts     rule.Counts
				message    string // of the only finding
			}{
				{32, rule.OutcomePass, rule.Counts{Passed: 1}, ""},
				{33, rule.OutcomeUndecided, rule.Counts{}, titleNotRead},
			} {
				result, err := DisplayTitle(t.Context(), open(t, file(tc.entry, chain(at.references, tc.value)...)))
				if err != nil {
					t.Fatal(err)
				}
				var message, code string
				for _, f := range result.Findings {
					message, code = message+f.Message, code+f.Code
				}
				wantCode := ""
				if at.message != "" {
					wantCode = facts.WhyUnreadable
				}
				if result.Outcome != at.outcome || result.Counts != at.counts || code != wantCode || message != at.message {
					t.Errorf("%d references: %s %q %+v %q", at.references, result.Outcome, code, result.Counts, message)
				}
			}
		})
	}
}

// A value of the wrong type is told apart, with what it has to be instead.
func TestDisplayTitleWrongTypeAdvice(t *testing.T) {
	for _, tc := range []struct{ entry, says string }{
		{"/ViewerPreferences [true]", "is not a dictionary"},
		{"/ViewerPreferences << /DisplayDocTitle (true) >>", "not a string or a name"},
		{"/ViewerPreferences << /DisplayDocTitle /true >>", "not a string or a name"},
	} {
		result, err := DisplayTitle(t.Context(), open(t, file(tc.entry)))
		if err != nil {
			t.Fatal(err)
		}
		message := result.Findings[0].Message
		if !strings.Contains(message, tc.says) || !strings.Contains(message, "boolean true") || !strings.Contains(message, "keep") {
			t.Errorf("%s: message = %q", tc.entry, message)
		}
	}
}

// An update appended to the file replaces the object (ISO 32000-1, 7.5.6).
func TestDisplayTitleNewestRevision(t *testing.T) {
	for _, tc := range []struct{ before, after, want string }{
		{"false", "true", titlePass},
		{"true", "false", titleFalse},
	} {
		data := file("/ViewerPreferences 6 0 R", "<< /DisplayDocTitle "+tc.before+" >>")
		at := bytes.LastIndex(data, []byte("startxref\n")) + len("startxref\n")
		previous, _, _ := bytes.Cut(data[at:], []byte("\n"))
		updated := bytes.NewBuffer(bytes.Clone(data))
		object := updated.Len()
		fmt.Fprintf(updated, "6 0 obj\n<< /DisplayDocTitle %s >>\nendobj\n", tc.after)
		xref := updated.Len()
		fmt.Fprintf(updated, "xref\n6 1\n%010d 00000 n \ntrailer\n<< /Size 7 /Root 1 0 R /Prev %s >>\nstartxref\n%d\n%%%%EOF\n", object, previous, xref)
		if got := answer(t, open(t, updated.Bytes()), DisplayTitle); got != tc.want {
			t.Errorf("%s then %s: answer = %q, want %q", tc.before, tc.after, got, tc.want)
		}
	}
}

// In a file that needs repair an object that is not found may only be lost.
func TestDisplayTitleDamagedFile(t *testing.T) {
	for _, tc := range []struct {
		name    string
		entry   string
		objects []string
		want    string
	}{
		{"direct true", "/ViewerPreferences << /DisplayDocTitle true >>", nil, titlePass},
		{"direct false", "/ViewerPreferences << /DisplayDocTitle false >>", nil, titleFalse},
		{"no dictionary", "", nil, titleNoDict},
		{"lost dictionary", "/ViewerPreferences 90 0 R", nil, titleLost},
		{"lost entry", "/ViewerPreferences << /DisplayDocTitle 90 0 R >>", nil, titleLost},
		{"dictionary of another generation", "/ViewerPreferences 6 1 R", []string{"<< /DisplayDocTitle true >>"}, titleLost},
		{"entry of another generation", "/ViewerPreferences << /DisplayDocTitle 6 1 R >>", []string{"true"}, titleLost},
		{"null entry object", "/ViewerPreferences << /DisplayDocTitle 6 0 R >>", []string{"null"}, titleNoEntry},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := open(t, needsRepair(file(tc.entry, tc.objects...)))
			if got := answer(t, doc, DisplayTitle); got != tc.want {
				t.Errorf("answer = %q, want %q", got, tc.want)
			}
		})
	}
}

// Wherever a run is stopped, it returns an error or the full answer, and leaves
// nothing behind for the next one.
func TestDisplayTitleStopped(t *testing.T) {
	for _, tc := range []struct{ entry, want string }{
		{"/ViewerPreferences 90 0 R", titleNoDict},
		{"/ViewerPreferences << /DisplayDocTitle 90 0 R >>", titleNoEntry},
		{"/ViewerPreferences 6 0 R", titlePass},
		{"/ViewerPreferences << /DisplayDocTitle true >>", titleLost},
	} {
		data := file(tc.entry, "<< /DisplayDocTitle true >>")
		if tc.want == titleLost {
			data = catalogOfAnotherGeneration(tc.entry)
		}
		stops := 0
		for after := 0; ; after++ {
			doc := open(t, data)
			_, err := DisplayTitle(&stopAfter{Context: t.Context(), left: after}, doc)
			if got := answer(t, doc, DisplayTitle); got != tc.want {
				t.Fatalf("%s: answer after %d = %q, want %q", tc.entry, after, got, tc.want)
			}
			if err == nil {
				break
			}
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("%s: error = %v, want canceled", tc.entry, err)
			}
			stops++
		}
		if stops == 0 {
			t.Errorf("%s: no run was stopped", tc.entry)
		}
	}
}

// stopAfter is canceled once its error has been asked for that many times.
type stopAfter struct {
	context.Context
	left int
}

func (c *stopAfter) Err() error {
	if c.left == 0 {
		return context.Canceled
	}
	c.left--
	return nil
}

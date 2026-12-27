package layout

import (
	"context"
	"errors"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

var noteRules = map[string]ruleFunc{"Note": Note, "Reference": Reference}

// Each element is named on its own, beside siblings that are right and one that cannot
// be read.
func TestNoteAndReferenceFindings(t *testing.T) {
	for name, check := range noteRules {
		sect := element("Sect", element(name), element(placed(name, "Block")), element(name+" /A 7 0 R"), element(name),
			element("P", element(name), element(placed(name, "Block"))))
		result := run(t, check, sect)
		want := strings.ReplaceAll("warn inline-among-blocks@/Sect/* placement-unknown@/Sect/*[3] inline-among-blocks@/Sect/*[4] block-in-line@/Sect/P/*[2]", "*", name)
		if got := answer(result); got != want || result.Counts != (rule.Counts{Passed: 2, Warned: 3}) {
			t.Fatalf("%s: got %q %+v, want %q", name, got, result.Counts, want)
		}
		ids := map[string]bool{}
		for _, f := range result.Findings {
			ids[f.ID] = true
		}
		if len(ids) != len(result.Findings) {
			t.Errorf("%s: IDs are not separate: %v", name, ids)
		}
	}
}

// A parent without a standard type is not judged, whether the role map does not send it
// anywhere or it cannot be read. Only the second leaves something undecided.
func TestNoteAndReferenceMappedAndUnknownParents(t *testing.T) {
	for name, check := range noteRules {
		doc, err := facts.Open(t.Context(), pdftest.Tagged("/RoleMap << /Own /"+name+" /Para /P >> /K [<< /S /Document /K ["+
			"<< /S /Para /K << /S /Own >> >> << /S /Sect /K << /S /Own >> >> << /S /Mine /K << /S /Own >> >> "+
			"<< /K << /S /Own >> >> ] >>]", []string{""}))
		if err != nil {
			t.Fatal(err)
		}
		result, err := check(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		complete(t, &result)
		want := "warn inline-among-blocks@/Document/Sect/Own type-missing@/Document/#"
		if got := answer(result); got != want || result.Counts != (rule.Counts{Passed: 1, Warned: 1}) {
			t.Errorf("%s: got %q %+v, want %q", name, got, result.Counts, want)
		}
	}
}

// The repairs for a note and a reference never put a note into a paragraph, where
// note-sits-beside-paragraph would report it, or move a reference mark out of its line.
func TestNoteAndReferenceAdvice(t *testing.T) {
	for _, tt := range []struct {
		name      string
		rule      ruleFunc
		kids      string
		has, lack []string
	}{
		{"note among blocks", Note, element("Sect", element("Note")),
			[]string{"set its own Placement to Block and leave it here", "leave the reference mark"}, []string{"paragraph"}},
		{"note in a list", Note, element("L", element("Note")),
			[]string{"body (LBody)", "Placement to Block"}, []string{"paragraph"}},
		{"note at the top", Note, element("Note"),
			[]string{"grouping element", "Placement to Block"}, []string{"paragraph"}},
		{"reference at the top", Reference, element("Reference"),
			[]string{"at the top of the structure tree", "with its text, child elements and links", "grouping element such as Sect or Document", "Placement set to Inline", "Placement set to Block"}, []string{"note"}},
		{"note in a line", Note, element("P", element(placed("Note", "Block"))),
			[]string{"set its own Placement to Inline", "overrides any class setting", "move the whole Note"}, nil},
		{"reference among blocks", Reference, element("Sect", element("Reference")),
			[]string{"with its text, child elements and links, into that paragraph (P)", "set its own Placement to Block"}, []string{"note"}},
		{"reference in a list", Reference, element("L", element("Reference")),
			[]string{"body (LBody)", "running text into the paragraph (P)", "Placement set to Inline", "Placement set to Block"}, []string{"note"}},
		{"reference in a line", Reference, element("P", element(placed("Reference", "Block"))),
			[]string{"leave it there and set its own Placement to Inline", "overrides any class setting", "Only if it stands on its own"}, []string{"note"}},
	} {
		result := run(t, tt.rule, tt.kids)
		if len(result.Findings) != 1 {
			t.Fatalf("%s: %q", tt.name, answer(result))
		}
		message := result.Findings[0].Message
		for _, part := range tt.has {
			if !strings.Contains(message, part) {
				t.Errorf("%s: no %q in %q", tt.name, part, message)
			}
		}
		for _, part := range tt.lack {
			if strings.Contains(message, part) {
				t.Errorf("%s: %q in %q", tt.name, part, message)
			}
		}
	}
}

// The places and layouts that the tables for all inline elements do not show.
func TestNoteAndReferencePlaces(t *testing.T) {
	const among, inLine = "warn inline-among-blocks@", "warn block-in-line@"
	for name, check := range noteRules {
		child, block := element(name), element(placed(name, "Block"))
		inline := element(placed(name, "Inline"))
		conflict := element(name + " /A [<< /O /Layout /Placement /Block >> << /O /Layout /Placement /Inline >>]")
		for _, tt := range []struct {
			what, kids, want string
			counts           rule.Counts
		}{
			{"inline by attribute in a section", element("Sect", inline), among + "/Sect/*", rule.Counts{Warned: 1}},
			{"inline by attribute in a paragraph", element("P", inline), "pass", rule.Counts{Passed: 1}},
			{"private", element("Private", child), none, rule.Counts{}},
			{"private below a paragraph", element("P", element("Private", element("NonStruct", block))), none, rule.Counts{}},
			{"NonStruct in a section", element("Sect", element("NonStruct", child)), among + "/Sect/NonStruct/*", rule.Counts{Warned: 1}},
			{"NonStruct in a paragraph", element("P", element("NonStruct", child)), "pass", rule.Counts{Passed: 1}},
			{"block in a deep heading", element("H9", block), inLine + "/H9/*", rule.Counts{Warned: 1}},
			{"inline in a deep heading", element("H9", child), "pass", rule.Counts{Passed: 1}},
			{"inline in a warichu", element("Warichu", child), "pass", rule.Counts{Passed: 1}},
			{"block in a warichu", element("Warichu", block), inLine + "/Warichu/*", rule.Counts{Warned: 1}},
			{"block in a block span", element(placed("Span", "Block"), block), "pass", rule.Counts{Passed: 1}},
			{"block in a floating span", element(placed("Span", "Start"), block), "pass", rule.Counts{Passed: 1}},
			{"two placements in a section", element("Sect", conflict), "undecided placement-unknown@/Sect/*", rule.Counts{}},
			{"two placements in a paragraph", element("P", conflict), "undecided placement-unknown@/P/*", rule.Counts{}},
			{"unreadable parent placement", element("Span /A 7 0 R", block, child), "undecided parent-placement-unknown@/Span/*", rule.Counts{Passed: 1}},
			{"unreadable sibling", element("Sect", block, "7 0 R"), "undecided object-unreadable@/Sect", rule.Counts{Passed: 1}},
			{"unreadable sibling beside a mistake", element("Sect", child, "7 0 R"), among + "/Sect/* object-unreadable@/Sect", rule.Counts{Warned: 1}},
			{"unreadable root", "7 0 R", "undecided object-unreadable@", rule.Counts{}},
			{"in a list", element("L", child, block), "fail parent-not-suitable@/L/* parent-not-suitable@/L/*[2]", rule.Counts{Failed: 2}},
		} {
			result := run(t, check, tt.kids)
			want := strings.ReplaceAll(tt.want, "*", name)
			if got := answer(result); got != want || result.Counts != tt.counts {
				t.Errorf("%s %s: got %q %+v, want %q %+v", name, tt.what, got, result.Counts, want, tt.counts)
			}
		}
	}
}

func TestNoteAndReferenceStop(t *testing.T) {
	for name, check := range noteRules {
		doc, err := facts.Open(t.Context(), pdftest.Tagged("/K "+element(name), []string{""}))
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := check(ctx, doc); !errors.Is(err, context.Canceled) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

package notes

import (
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/rule"
)

// advice has the outcome, the passed and warned counts, and the code and path of
// each finding.
func advice(r rule.Result) string {
	got := fmt.Sprintf("%s %d/%d", r.Outcome, r.Counts.Passed, r.Counts.Warned)
	for _, f := range r.Findings {
		got += " " + f.Code + "@" + strings.ReplaceAll(f.Location.StructPath, "[1]", "")
	}
	return got
}

// Object 10 is a label, object 11 a Note and object 12 an element of unknown type.
func openAdvice(t *testing.T, content string, check ruleFunc) string {
	t.Helper()
	return advice(run(t, check, open(t, content, "<< /S /Lbl >>", "<< /S /Note >>", "<< /S 9 0 R >>")))
}

func TestLabel(t *testing.T) {
	lbl, lost := element("Lbl"), "9 0 R "
	in := func(names string, inner string) string {
		parts := strings.Fields(names)
		for i := len(parts) - 1; i >= 0; i-- {
			inner = element(parts[i], kids(inner))
		}
		return inner
	}
	for _, tt := range []struct{ name, kids, want string }{
		{"direct", note(kids(lbl)), "pass 1/0"},
		{"two labels", note(kids(lbl, lbl)), "pass 1/0"},
		{"mapped note", element("Remark", kids(lbl)), "pass 1/0"},
		{"grouped", in("Note NonStruct", lbl), "pass 1/0"},
		{"in a paragraph", in("Note P", lbl), "pass 1/0"},
		{"deep", in("Note Div Span", lbl), "pass 1/0"},
		{"in an element without a standard type", in("Note Mine", lbl), "pass 1/0"},
		{"in a role map loop", in("Note Loop", lbl), "pass 1/0"},
		{"no kids", note(), "warn 0/1 label-missing@/Note"},
		{"other kids", note(kids(element("P"), element("Span"), element("Mine"))), "warn 0/1 label-missing@/Note"},
		{"other case", note(kids(element("lbl"))), "warn 0/1 label-missing@/Note"},
		{"in a private element", in("Note Private", lbl), "warn 0/1 label-missing@/Note"},
		{"in a list", in("Note L LI", lbl), "warn 0/1 label-missing@/Note"},
		{"in a list item", in("Note LI", lbl), "warn 0/1 label-missing@/Note"},
		{"in a table of contents", in("Note TOC", lbl), "warn 0/1 label-missing@/Note"},
		{"in an entry", in("Note TOCI", lbl), "warn 0/1 label-missing@/Note"},
		{"in a table", in("Note Table TR TD", lbl), "warn 0/1 label-missing@/Note"},
		{"in a caption", in("Note Caption", lbl), "warn 0/1 label-missing@/Note"},
		{"in a figure", in("Note Figure", lbl), "warn 0/1 label-missing@/Note"},
		{"in a formula", in("Note Formula", lbl), "warn 0/1 label-missing@/Note"},
		{"in a form", in("Note Form", lbl), "warn 0/1 label-missing@/Note"},
		{"in a bibliography entry", in("Note BibEntry", lbl), "warn 0/1 label-missing@/Note"},
		{"in a mapped bibliography entry", in("Note P BibliographyItem", lbl), "warn 0/1 label-missing@/Note"},
		{"beside a bibliography entry with one", note(kids(lbl, in("BibEntry", lbl))), "pass 1/0"},
		{"beside a mapped bibliography entry with one", note(kids(in("BibliographyItem", lbl), in("P", lbl))), "pass 1/0"},
		{"of a nested note", in("Note P Note", lbl), "warn 1/1 label-missing@/Note"},
		{"of the outer note only", note(kids(lbl, note())), "warn 1/1 label-missing@/Note/Note"},
		{"of another note", note(kids(lbl)) + note(), "warn 1/1 label-missing@/Note[2]"},
		{"many notes", note() + note(), "warn 0/2 label-missing@/Note label-missing@/Note[2]"},
		{"a label listed by two notes", note("/K 10 0 R") + note("/K 10 0 R"), "undecided 1/0 label-unknown@/Note[2]"},
		{"a label listed twice", note("/K [10 0 R 10 0 R]"), "pass 1/0"},
		{"a note listed twice", "11 0 R 11 0 R", "warn 0/1 label-missing@/Note"},
		{"unknown kid", note("/K 12 0 R"), "undecided 0/0 label-unknown@/Note object-unreadable@/Note/#"},
		{"label in an unknown kid", note(kids("<< /S 9 0 R /K << /S /Lbl >> >> ")), "undecided 0/0 label-unknown@/Note object-unreadable@/Note/#"},
		{"lost kid", note("/K 9 0 R"), "undecided 0/0 label-unknown@/Note object-unreadable@/Note"},
		{"lost kid of a wrapper", in("Note P", lost), "undecided 0/0 label-unknown@/Note object-unreadable@/Note/P"},
		{"lost kid beside a label", note(kids(lost, lbl)), "undecided 1/0 object-unreadable@/Note"},
		{"lost kid of a list", in("Note L", lost) + note(), "warn 0/2 label-missing@/Note label-missing@/Note[2] object-unreadable@/Note/L"},
		{"proven beside unknown", note() + note("/K 9 0 R"), "warn 0/1 label-missing@/Note label-unknown@/Note[2] object-unreadable@/Note[2]"},
		{"note in a private element", element("Private", kids(note())), "not_applicable 0/0"},
		{"no notes", element("P", kids(lbl)), "not_applicable 0/0"},
		{"only a gap", lost, "undecided 0/0 object-unreadable@"},
	} {
		if got := openAdvice(t, tt.kids, Label); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestOutsideParagraph(t *testing.T) {
	p := func(content ...string) string { return element("P", kids(content...)) }
	sect := func(content ...string) string { return element("Sect", kids(content...)) }
	for _, tt := range []struct{ name, kids, want string }{
		{"in a paragraph", p(note()), "warn 0/1 in-paragraph@/P/Note"},
		{"grouped in a paragraph", p(element("NonStruct", kids(note()))), "warn 0/1 in-paragraph@/P/NonStruct/Note"},
		{"in a span in a paragraph", p(element("Span", kids(note()))), "pass 1/0"},
		{"in a reference in a paragraph", p(element("Reference", kids(note()))), "pass 1/0"},
		{"after a paragraph", sect(p(), note()), "pass 1/0"},
		{"far from a paragraph", p() + sect(element("H1"), note()), "pass 1/0"},
		{"no paragraph", note(), "pass 1/0"},
		{"several notes", p(note(), note()) + note(), "warn 1/2 in-paragraph@/P/Note in-paragraph@/P/Note[2]"},
		{"note in a note in a paragraph", p(note(kids(note()))), "warn 1/1 in-paragraph@/P/Note"},
		{"parent without a standard type", element("Mine", kids(note())), "pass 1/0"},
		{"listed in a paragraph and a section", p("11 0 R") + sect("11 0 R"), "warn 0/1 in-paragraph@/P/Note kid-shared@/P/Note"},
		{"listed in a section and a paragraph", sect("11 0 R") + p("11 0 R"), "undecided 1/0 kid-shared@/Sect/Note"},
		{"lost sibling", p(note(), "9 0 R "), "warn 0/1 in-paragraph@/P/Note object-unreadable@/P"},
		{"unknown parent", element("Sect", kids("<< /S 9 0 R /K << /S /Note >> >> ")), "undecided 0/0 object-unreadable@/Sect/#"},
		{"private parent", p(element("Private", kids(note()))), "not_applicable 0/0"},
		{"no notes", p(), "not_applicable 0/0"},
		{"only a gap", "9 0 R", "undecided 0/0 object-unreadable@"},
	} {
		if got := openAdvice(t, tt.kids, OutsideParagraph); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

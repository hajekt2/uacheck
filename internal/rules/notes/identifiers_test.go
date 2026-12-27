package notes

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unsafe"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

type ruleFunc = func(context.Context, *facts.Document) (rule.Result, error)

// open makes a file with the kids of the structure tree root. Object 7 is a string,
// object 8 a Note with the ID a, and object 9 cannot be read.
func open(t *testing.T, kids string, more ...string) *facts.Document {
	t.Helper()
	doc, err := facts.Open(t.Context(), pdftest.Tagged("/RoleMap << /Remark /Note /BibliographyItem /BibEntry /Loop /Pool /Pool /Loop >> /K ["+kids+"]",
		[]string{""}, append([]string{"(a)", "<< /S /Note /ID (a) >>", "9 0 R"}, more...)...))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func run(t *testing.T, check ruleFunc, doc *facts.Document) rule.Result {
	t.Helper()
	result, err := check(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	for i := range result.Findings { // as the engine does
		result.Findings[i].RuleID = result.RuleID
	}
	if err := result.Complete(t.Context()); err != nil {
		t.Fatal(err)
	}
	return result
}

// summary has the outcome, the counts, and the code and path of each finding.
func summary(r rule.Result) string {
	got := fmt.Sprintf("%s %d/%d", r.Outcome, r.Counts.Passed, r.Counts.Failed)
	for _, f := range r.Findings {
		got += " " + f.Code + "@" + strings.ReplaceAll(f.Location.StructPath, "[1]", "")
	}
	return got
}

func element(name string, entries ...string) string {
	return "<< /S /" + name + " " + strings.Join(entries, " ") + " >> "
}

func note(entries ...string) string { return element("Note", entries...) }

func kids(entries ...string) string { return "/K [" + strings.Join(entries, "") + "]" }

func TestRules(t *testing.T) {
	a, b, lost := note("/ID (a)"), note("/ID (b)"), "9 0 R "
	for _, tt := range []struct{ name, kids, id, unique string }{
		{"one", a, "pass 1/0", "pass 1/0"},
		{"different", a + b + note("/ID (A)") + note("/ID (a )") + note("/ID <6100>"), "pass 5/0", "pass 5/0"},
		{"white space and zero bytes", note("/ID ( )") + note("/ID <00>"), "pass 2/0", "pass 2/0"},
		{"high bytes", note("/ID <80>") + note("/ID <81>") + note("/ID (?)") + note("/ID <FEFF0061>") + element("P", "/ID <82>"), "pass 4/0", "pass 4/0"},
		{"literal and hex", note("/ID (a)") + note("/ID <61>"), "pass 2/0", "fail 1/1 id-not-unique@/Note[2]"},
		{"equal high bytes", note("/ID <80>") + note("/ID (\\200)"), "pass 2/0", "fail 1/1 id-not-unique@/Note[2]"},
		{"three notes", a + b + a + a, "pass 4/0", "fail 2/2 id-not-unique@/Note[3] id-not-unique@/Note[4]"},
		{"indirect string", note("/ID 7 0 R") + note("/ID 7 0 R") + a, "pass 3/0", "fail 1/2 id-not-unique@/Note[2] id-not-unique@/Note[3]"},
		{"missing", note(), "fail 0/1 id-missing@/Note", "not_applicable 0/0"},
		{"null", note("/ID null"), "fail 0/1 id-missing@/Note", "not_applicable 0/0"},
		{"empty", note("/ID ()") + note("/ID <>") + element("P", "/ID ()"), "fail 0/2 id-empty@/Note id-empty@/Note[2]", "not_applicable 0/0"},
		{"listed twice", "8 0 R 8 0 R", "pass 1/0", "pass 1/0"},
		{"listed in two places", element("Sect", "/K 8 0 R") + element("Div", "/K 8 0 R"), "pass 1/0", "pass 1/0"},

		{"other element first", element("P", "/ID (a)") + a, "pass 1/0", "fail 0/1 id-not-unique@/Note"},
		{"other element last", a + element("P", "/ID <61>"), "pass 1/0", "fail 0/1 id-not-unique@/Note"},
		{"other element between", a + element("P", "/ID (a)") + a, "pass 2/0", "fail 0/2 id-not-unique@/Note id-not-unique@/Note[2]"},
		{"other element below", element("Note", "/ID (a)", kids(element("Span", "/ID (a)"))), "pass 1/0", "fail 0/1 id-not-unique@/Note"},
		{"element without a standard type", a + element("Mine", "/ID (a)"), "pass 1/0", "fail 0/1 id-not-unique@/Note"},
		{"private element", a + element("Private", "/ID (a)"), "pass 1/0", "fail 0/1 id-not-unique@/Note"},
		{"note in a private element", a + element("Private", kids(a, note())), "pass 1/0", "fail 0/1 id-not-unique@/Note"},
		{"only in private", element("Private", kids(note(), a, a)), "not_applicable 0/0", "not_applicable 0/0"},
		{"mapped to a note", element("Remark", "/ID (a)") + element("Remark"), "fail 1/1 id-missing@/Remark[2]", "pass 1/0"},
		{"no notes", element("P", "/ID (a)") + element("P", "/ID (a)") + element("P", "/ID 9 0 R"), "not_applicable 0/0", "not_applicable 0/0"},
		{"no notes, wrong type", element("P", "/ID /a"), "not_applicable 0/0", "not_applicable 0/0"},

		{"unreadable", note("/ID 9 0 R"), "undecided 0/0 id-unreadable@/Note", "undecided 0/0 id-unreadable@/Note"},
		{"wrong type", note("/ID /a"), "undecided 0/0 id-unreadable@/Note", "undecided 0/0 id-unreadable@/Note"},
		{"key twice", note("/ID (a)", "/ID (b)"), "undecided 0/0 id-unreadable@/Note", "undecided 0/0 id-unreadable@/Note"},
		{"unreadable beside a note", a + note("/ID 9 0 R"), "undecided 1/0 id-unreadable@/Note[2]", "undecided 0/0 uniqueness-unknown@/Note id-unreadable@/Note[2]"},
		{"unreadable on another element", a + element("P", "/ID 9 0 R"), "pass 1/0", "undecided 0/0 uniqueness-unknown@/Note"},
		{"wrong type on another element", a + element("P", "/ID 1"), "pass 1/0", "pass 1/0"},
		{"wrong type and a collision", a + element("P", "/ID /a") + note("/ID /a") + a, "undecided 2/0 id-unreadable@/Note[2]", "fail 1/1 id-unreadable@/Note[2] id-not-unique@/Note[3]"},
		{"unreadable and a collision", a + element("P", "/ID 9 0 R") + b + element("P", "/ID (b)"), "pass 2/0", "fail 0/1 uniqueness-unknown@/Note id-not-unique@/Note[2]"},
		{"missing and unreadable", note() + element("P", "/ID 9 0 R"), "fail 0/1 id-missing@/Note", "not_applicable 0/0"},
	} {
		doc := open(t, tt.kids)
		if got := summary(run(t, ID, doc)); got != tt.id {
			t.Errorf("%s: note-id: got %q, want %q", tt.name, got, tt.id)
		}
		if got := summary(run(t, UniqueIDs, doc)); got != tt.unique {
			t.Errorf("%s: note-ids-unique: got %q, want %q", tt.name, got, tt.unique)
		}
	}

	// A kid that cannot be read may be a Note, or have the ID of one.
	for _, tt := range []struct{ name, kids, id, unique string }{
		{"only a gap", lost, "undecided 0/0", "undecided 0/0"},
		{"note and gap", a + lost, "undecided 1/0", "undecided 0/0"},
		{"known collision and gap", a + a + b + lost, "undecided 3/0", "fail 0/1"},
		{"missing and gap", note() + lost, "fail 0/1", "undecided 0/0"},
		{"type unknown", a + "<< /S 9 0 R /ID (a) >>", "undecided 1/0", "fail 0/1"},
	} {
		doc := open(t, tt.kids)
		for i, check := range []ruleFunc{ID, UniqueIDs} {
			want := [...]string{tt.id, tt.unique}[i]
			r := run(t, check, doc)
			if got := fmt.Sprintf("%s %d/%d", r.Outcome, r.Counts.Passed, r.Counts.Failed); got != want {
				t.Errorf("%s: %s: got %q, want %q", tt.name, r.RuleID, got, want)
			}
		}
	}
}

// The role map is applied by the tree. Each sample is one element without an ID.
func TestRoleMap(t *testing.T) {
	for _, tt := range []struct {
		roleMap, source string
		note            bool
	}{
		{"/Foo /Bar /Bar /Note", "Foo", true},
		{"/OwnedNote /Alias /Alias /P", "OwnedNote", false},
		{"/Unused /Note", "Custom", false},
		{"/Custom /Custom", "Custom", false},
		{"/Custom /Other", "Custom", false},
		// A standard type is mapped too, which ISO 14289-1, 7.1 forbids.
		{"/P /Note", "P", true},
		{"/Note /P", "Note", false},
		// From H7 up a name is a heading, whatever the role map says (ISO 14289-1, 7.4.3).
		{"/H7 /Note", "H7", false},
		{"/Foo /H7 /H7 /Note", "Foo", false},
	} {
		doc, err := facts.Open(t.Context(), pdftest.Tagged("/RoleMap << "+tt.roleMap+" >> /K ["+element(tt.source)+"]", []string{""}))
		if err != nil {
			t.Fatal(err)
		}
		want := "not_applicable 0/0"
		if tt.note {
			want = "fail 0/1 id-missing@/" + tt.source
		}
		if got := summary(run(t, ID, doc)); got != want {
			t.Errorf("%s with %s: got %q, want %q", tt.source, tt.roleMap, got, want)
		}
	}
}

func TestIdentifiers(t *testing.T) {
	ids := identifiers{map[string]*use{}, map[stringID]*use{}}
	first := "prefix-a"
	start := first[:6] // the same storage, shorter
	if ids.of(first) != ids.of(strings.Clone(first)) {
		t.Error("equal strings in other storage differ")
	}
	if ids.of(first) == ids.of("prefix-b") {
		t.Error("strings with one prefix and length are equal")
	}
	if ids.of(start) == ids.of(first) {
		t.Error("strings with one storage and other lengths are equal")
	}
	if ids.of(start) != ids.of(strings.Clone(start)) {
		t.Error("a part of a string differs from an equal string")
	}
}

// identifiers reads a shared string once only as long as the tree gives it one storage.
// The string is long, because Go may give equal single bytes one storage anyway.
func TestSharedStringHasOneStorage(t *testing.T) {
	long := strings.Repeat("x", 4<<10)
	tree, err := open(t, note("/ID 10 0 R")+note("/ID 10 0 R"), "("+long+")").Tree(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	first, second := tree.Elements[0].ID.Value, tree.Elements[1].ID.Value
	if first != long || second != long {
		t.Fatalf("got IDs of %d and %d bytes", len(first), len(second))
	}
	if unsafe.StringData(first) != unsafe.StringData(second) {
		t.Fatal("the tree copied the shared string")
	}
}

func TestMessagesDoNotShowTheID(t *testing.T) {
	doc := open(t, note("/ID (secret)")+note("/ID (secret)"))
	for _, f := range run(t, UniqueIDs, doc).Findings {
		if strings.Contains(f.Message, "secret") {
			t.Fatal(f.Message)
		}
	}
}

func TestCancel(t *testing.T) {
	doc := open(t, note("/ID (a)"))
	if _, err := doc.Tree(t.Context()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, check := range []ruleFunc{ID, UniqueIDs} {
		if _, err := check(ctx, doc); !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v", err)
		}
	}
}

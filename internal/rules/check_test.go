package rules

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// judge judges every element of the types as its Alt entry says. Object 7 is a P
// that passes, 8 a Private element with it, and 9 an array with it, which the
// Private element in 10 has. A NonStruct in 11 and a Sect in 12 have it too. The
// other objects follow.
func judge(t *testing.T, root string, view View, about func(*facts.Element) bool, objects ...string) rule.Result {
	t.Helper()
	doc, err := facts.Open(t.Context(), pdftest.Tagged(root, []string{""}, append([]string{
		"<< /S /P /Alt (pass) >>", "<< /S /Private /K 7 0 R >>", "[7 0 R]", "<< /S /Private /K 9 0 R >>",
		"<< /S /NonStruct /K 7 0 R >>", "<< /S /Sect /K 7 0 R >>"}, objects...)...))
	if err != nil {
		t.Fatal(err)
	}
	c, err := Start(t.Context(), doc, "sample", view, about)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range c.Elements {
		switch e.Alt.Value {
		case "pass":
			c.Pass()
		case "warn":
			c.Warn(e, "warned", "Text.")
		case "fail":
			c.Fail(e, "failed", "Text.")
		case "undecided":
			c.Undecided(e, "unsure", "Text.")
		}
	}
	got, err := c.Done()
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// run writes the result as text.
func run(t *testing.T, root string, view View, about func(*facts.Element) bool) string {
	t.Helper()
	got := judge(t, root, view, about)
	var b strings.Builder
	fmt.Fprintf(&b, "%s %d/%d/%d", got.Outcome, got.Counts.Passed, got.Counts.Warned, got.Counts.Failed)
	for _, f := range got.Findings {
		l, _, err := f.Target.Locate(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&b, " %s:%s@%s", f.Outcome, f.Code, l.StructPath)
	}
	return b.String()
}

func element(name, entries string) string { return "<< /S /" + name + " " + entries + " >> " }

func TestResult(t *testing.T) {
	const pass, warn, fail, undecided = "/Alt (pass)", "/Alt (warn)", "/Alt (fail)", "/Alt (undecided)"
	const unread = "<< /Type /Other /S /P >>" // It may be meant as an element.
	const roles = "/RoleMap << /Bad 7 /Loop /Loop /Mine /P >> "
	for _, tt := range []struct{ name, root, want string }{
		{"no tree entries", "", "not_applicable 0/0/0"},
		{"other type", "/K " + element("H1", fail), "not_applicable 0/0/0"},
		{"not judged", "/K " + element("P", ""), "not_applicable 0/0/0"},
		{"pass", "/K " + element("P", pass), "pass 1/0/0"},
		{"fail before all others", "/K [" + element("P", pass) + element("P", undecided) + element("P", warn) + element("P", fail) + "]",
			"fail 1/1/1 undecided:unsure@/P[2] warn:warned@/P[3] fail:failed@/P[4]"},
		{"warn before undecided", "/K [" + element("P", undecided) + element("P", warn) + "]", "warn 0/1/0 undecided:unsure@/P[1] warn:warned@/P[2]"},
		{"undecided before pass", "/K [" + element("P", pass) + element("P", undecided) + "]", "undecided 1/0/0 undecided:unsure@/P[2]"},

		{"mapped type", roles + "/K " + element("Mine", fail), "fail 0/0/1 fail:failed@/Mine[1]"},
		{"no standard type", "/K " + element("Mine", fail), "not_applicable 0/0/0"},
		{"mapped to itself", roles + "/K " + element("Loop", fail), "not_applicable 0/0/0"},
		{"unknown type with a problem", roles + "/K [" + element("Bad", fail) + element("Bad", warn) + element("Bad", pass) + "]",
			"undecided 0/0/0 undecided:wrong-type@/Bad[1]"},
		{"unknown type without a problem", roles + "/K " + element("Bad", pass), "undecided 0/0/0 undecided:wrong-type@/Bad[1]"},
		{"two unknown types", "/RoleMap << /Bad 7 /Worse 7 >> /K [" + element("Worse", "") + element("Bad", "/K "+unread) + element("Bad", "/K "+unread) + "]",
			"undecided 0/0/0 undecided:wrong-type@/Worse[1] undecided:wrong-type@/Bad[1] undecided:wrong-type@/Bad[2]"},
		{"no type name", "/K [<< /Alt (pass) >> << >>]", "undecided 0/0/0 undecided:type-missing@/#[1] undecided:type-missing@/#[2]"},
		{"below an unknown type", roles + "/K " + element("Bad", "/K ["+element("P", fail)+element("Worse", "/K "+unread)+"]"), "undecided 0/0/0 undecided:wrong-type@/Bad[1]"},
		{"below an unknown type and later outside", roles + "/K [" + element("Bad", "/K 7 0 R") + element("Div", "/K 7 0 R") + "]",
			"undecided 0/0/0 undecided:wrong-type@/Bad[1] undecided:kid-shared@/Div[1]"},
		{"below no standard type", "/K " + element("Mine", "/K "+element("P", fail)), "fail 0/0/1 fail:failed@/Mine[1]/P[1]"},
		{"unknown type in private", roles + "/K " + element("Private", "/K "+element("Bad", fail)), "not_applicable 0/0/0"},

		{"private", "/K " + element("Private", "/K "+element("Div", "/K "+element("P", fail))), "not_applicable 0/0/0"},
		{"gap in private", "/K " + element("Private", "/K ["+element("Div", "/K "+unread)+unread+"]"), "not_applicable 0/0/0"},
		{"gap", "/K [" + element("P", pass) + element("Div", "/K "+unread) + "]", "undecided 1/0/0 undecided:kid-invalid@/Div[1]"},
		{"gap at the root", "/K [" + element("P", pass) + unread + "]", "undecided 1/0/0 undecided:kid-invalid@"},
		{"every gap once", "/K " + element("Sect", "/K ["+element("Div", "/K ["+unread+unread+"]")+element("Div", "/K "+unread)+"]"),
			"undecided 0/0/0 undecided:kid-invalid@/Sect[1]/Div[1] undecided:kid-invalid@/Sect[1]/Div[2]"},
		{"unread content", "/K " + element("P", pass+" /K (text)"), "pass 1/0/0"},
		{"listed twice", "/K [7 0 R " + element("Div", "/K 7 0 R") + "]", "pass 1/0/0"},
		{"private and later outside", "/K [8 0 R " + element("Div", "/K 7 0 R") + "]", "undecided 0/0/0 undecided:kid-shared@/Div[1]"},
		{"private and later at the top", "/K [8 0 R 7 0 R]", "undecided 0/0/0 undecided:kid-shared@"},
		{"outside and later private", "/K [7 0 R 8 0 R]", "pass 1/0/0"},
		{"private twice", "/K [8 0 R 8 0 R " + element("Private", "/K 7 0 R") + "]", "not_applicable 0/0/0"},
		{"array in private and later outside", "/K [10 0 R " + element("Div", "/K 9 0 R") + "]", "undecided 0/0/0 undecided:kid-shared@/Div[1]"},
	} {
		if got := run(t, tt.root, Alone, OfType("P")); got != tt.want {
			t.Errorf("%s: got %s, want %s", tt.name, got, tt.want)
		}
	}
	// A rule about every element does not need its type, but what is below one of
	// unknown type may be private.
	for kids, want := range map[string]string{
		element("Bad", fail) + element("Mine", pass):                    "fail 1/0/1 fail:failed@/Bad[1]",
		element("Bad", pass) + element("Bad", "/K "+element("P", fail)): "undecided 1/0/0 undecided:wrong-type@/Bad[2]",
	} {
		if got := run(t, roles+"/K ["+kids+"]", Alone, nil); got != want {
			t.Errorf("all types, %s: got %s, want %s", kids, got, want)
		}
	}
}

// A rule that looks at parents or children has to know about a kid with two
// places, unless there is no element it is about.
func TestRelated(t *testing.T) {
	const passes = "/Alt (pass)"
	for _, tt := range []struct{ name, root, want string }{
		{"listed twice", "/K [7 0 R " + element("Div", "/K 7 0 R") + "]", "undecided 1/0/0 undecided:kid-shared@/P[1]"},
		{"group listed twice", "/K [11 0 R " + element("Div", "/K 11 0 R") + "]", "undecided 1/0/0 undecided:kid-shared@/NonStruct[1]/P[1]"},
		{"other parent listed twice", "/K [12 0 R " + element("Div", "/K 12 0 R") + "]", "pass 1/0/0"},
		{"listed twice by the same parent", "/K [7 0 R 7 0 R]", "pass 1/0/0"},
		{"child listed twice", "/K " + element("P", passes+" /K [12 0 R 12 0 R]"), "pass 2/0/0"},
		{"child listed twice and elsewhere", "/K [" + element("P", "/K [12 0 R 12 0 R]") + element("P", "/K 12 0 R") + "]", "undecided 1/0/0 undecided:kid-shared@/P[2]"},
		{"child of a group listed twice", "/K " + element("P", "/K "+element("NonStruct", "/K [12 0 R 12 0 R]")), "pass 1/0/0"},
		{"array listed twice", "/K [" + element("Div", "/K 9 0 R") + element("Div", "/K 9 0 R") + "]", "undecided 1/0/0 undecided:kid-shared@/Div[1]/P[1]"},
		{"in private", "/K [7 0 R 8 0 R]", "pass 1/0/0"},
		{"unread content", "/K " + element("P", passes+" /K (text)"), "pass 1/0/0"},
	} {
		if got := run(t, tt.root, Related, OfType("P")); got != tt.want {
			t.Errorf("%s: got %s, want %s", tt.name, got, tt.want)
		}
	}
	// A rule that does not look at children only has to know the parent.
	for root, want := range map[string]string{
		"/K [7 0 R " + element("Div", "/K 7 0 R") + "]":    "undecided 1/0/0 undecided:kid-shared@/P[1]",
		"/K " + element("P", passes+" /K [12 0 R 12 0 R]"): "pass 2/0/0",
	} {
		if got := run(t, root, Upward, OfType("P")); got != want {
			t.Errorf("upward, %s: got %s, want %s", root, got, want)
		}
	}
	if got := run(t, "/K [7 0 R "+element("Div", "/K 7 0 R")+"]", Related, OfType("Figure")); got != "not_applicable 0/0/0" {
		t.Errorf("no element of the type: got %s", got)
	}
}

// Done adds only so many findings and counts the others. The answers of the rule
// itself all stay.
func TestManyDoubts(t *testing.T) {
	const gap = "<< /S /Div /K << /Type /X >> >> "
	many := strings.Repeat
	unknown := func(n int, entries string) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "<< /S /Bad%d %s >> ", i, entries)
		}
		return b.String()
	}
	for name, kids := range map[string]func(count int) (kids, shared string){
		"no type name":  func(n int) (string, string) { return many("<< >> ", n), "null" },
		"unknown types": func(n int) (string, string) { return unknown(n, ""), "null" },
		// Each is one place, although its type and its child are both not known.
		"unknown types with a gap": func(n int) (string, string) { return unknown(n, "/K << /Type /X >>"), "null" },
		"two parents": func(n int) (string, string) {
			return many("<< /S /Div /K 13 0 R >> ", 2), "[" + many("<< /S /P >> ", n) + "]"
		},
		"gaps":                   func(n int) (string, string) { return many(gap, n), "null" },
		"no type name and gaps":  func(n int) (string, string) { return many("<< >> ", 50) + many(gap, n-50), "null" },
		"unknown types and gaps": func(n int) (string, string) { return unknown(n-10, "") + many(gap, 10), "null" },
		"two parents and gaps": func(n int) (string, string) {
			return many("<< /S /Div /K 13 0 R >> ", 2) + many(gap, 10), "[" + many("<< /S /P >> ", n-10) + "]"
		},
	} {
		var roles strings.Builder
		for i := range 3 * maxDoubts {
			fmt.Fprintf(&roles, "/Bad%d 7 ", i)
		}
		for _, count := range []int{maxDoubts, maxDoubts + 1, 3 * maxDoubts} {
			kids, shared := kids(count)
			got := judge(t, "/RoleMap << "+roles.String()+">> /K ["+element("P", "/Alt (pass)")+kids+element("P", "/Alt (undecided)")+"]", Related, OfType("P"), shared)
			added := got.Findings[1:] // the first is that of the rule
			if got.Outcome != rule.OutcomeUndecided || got.Counts.Passed != 1 || got.Findings[0].Code != "unsure" || len(added) != maxDoubts {
				t.Errorf("%d %s: %s %+v with %d findings", count, name, got.Outcome, got.Counts, len(added))
				continue
			}
			if dropped := got.Dropped[rule.OutcomeUndecided]; dropped != count-maxDoubts {
				t.Errorf("%d %s: %d places only counted", count, name, dropped)
			}
		}
	}
}

func TestStop(t *testing.T) {
	doc, err := facts.Open(t.Context(), pdftest.Tagged("/K "+element("P", ""), []string{""}))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Start(ctx, doc, "sample", Alone, nil); err == nil {
		t.Error("a stop is not reported")
	}
	if c, err := Start(t.Context(), doc, "sample", Alone, nil); err != nil || len(c.Elements) != 1 {
		t.Errorf("after a stop: %v", err)
	}
}

func TestText(t *testing.T) {
	for entry, want := range map[facts.Entry]facts.State{
		{State: facts.Absent}:                                             facts.Absent,
		{State: facts.Present, Value: " "}:                                facts.Absent,
		{State: facts.Present, Value: "a", Readable: true}:                facts.Present,
		{State: facts.Present, Value: "a", Readable: true, Why: "damage"}: facts.Present,
		{State: facts.Present, Why: "damage"}:                             facts.Unknown,
		{Why: "damage"}:                                                   facts.Unknown,
	} {
		if got := Text(entry); got != want {
			t.Errorf("%+v: got %d, want %d", entry, got, want)
		}
	}
}

package headings

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

type ruleFunc = func(context.Context, *facts.Document) (rule.Result, error)

type sample struct{ name, kids, want string }

// objectNames are the names of objectValues. Object 7 is the first. In s1 and d1, s3
// and d3, and sp and dp, the first lists the second and the second the first.
var (
	objectNames  = strings.Fields("h2 sect p h secth private secth2 s1 d1 s3 d3 sp dp")
	objectValues = []string{
		element("H2", ""), in("Sect", "H2 H3"), element("P", ""), element("H", ""),
		in("Sect", "H"), in("Private", "H2"), in("Sect", "h h2"),
		in("Sect", "H1 d1"), in("Div", "s1"), in("Sect", "H3 d3"), in("Div", "s3"),
		element("Sect", "/K ["+of("H1")+in("Private", "dp")+"]"), in("Div", "sp"),
	}
)

// check runs a rule on the kids of the structure tree root and writes each finding
// as its code and place.
func check(t *testing.T, run ruleFunc, samples []sample) {
	t.Helper()
	for _, tt := range samples {
		result := judge(t, run, "/RoleMap << /Bad 7 /Title /H1 /H8 /P >> /K ["+tt.kids+"]")
		got := string(result.Outcome)
		for _, f := range result.Findings {
			l, _, err := f.Target.Locate(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			got += " " + f.Code + "@" + l.StructPath
		}
		if got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func judge(t *testing.T, run ruleFunc, root string) rule.Result {
	t.Helper()
	doc, err := facts.Open(t.Context(), pdftest.Tagged(root, []string{""}, objectValues...))
	if err != nil {
		t.Fatal(err)
	}
	result, err := run(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func element(name, entries string) string { return "<< /S /" + name + " " + entries + " >> " }

// of writes an element for each name. A name in lower case is one of the objects, or
// "unread": a kid that cannot be read.
func of(names string) string {
	var b strings.Builder
	for _, name := range strings.Fields(names) {
		switch at := slices.Index(objectNames, name); {
		case name == "unread":
			b.WriteString("<< /Type /Other >> ")
		case at >= 0:
			fmt.Fprintf(&b, "%d 0 R ", 7+at)
		default:
			b.WriteString(element(name, ""))
		}
	}
	return b.String()
}

func in(parent, names string) string { return element(parent, "/K ["+of(names)+"]") }

func TestFirstIsH1(t *testing.T) {
	const wrong, unknown = "fail first-heading-not-h1@", "undecided earlier-heading-unknown@"
	check(t, FirstIsH1, []sample{
		{"H1", of("P H1 H3"), "pass"},
		{"H2", of("H2 H1"), wrong + "/H2[1]"},
		{"nested", in("Sect", "P H3") + of("H1"), wrong + "/Sect[1]/H3[1]"},
		{"H7", of("H7"), wrong + "/H7[1]"},
		{"generic only", of("H H"), "not_applicable"},
		{"generic first", of("H H1"), "pass"},
		{"none", of("P"), "not_applicable"},
		{"mapped", of("Title"), "pass"},
		{"mapped away", of("H8"), wrong + "/H8[1]"}, // a level above 6 is what it says
		{"in private", in("Private", "H3") + of("H1"), "pass"},
		{"unread before", of("unread H1"), unknown + "/H1[1]"},
		{"unread before in a sibling", in("Sect", "unread") + of("P H2"), unknown + "/H2[1]"},
		{"unread after", of("H1 unread Bad"), "pass"},
		{"unread after a wrong one", of("H2 unread"), wrong + "/H2[1]"},
		{"unread in private", in("Private", "unread") + of("H1"), "pass"},
		{"unknown type before", of("Bad H1"), unknown + "/H1[1]"},
		{"unknown type with kids before", in("Bad", "P H1") + of("H1"), unknown + "/H1[1]"},
		{"unknown type only", of("Bad"), "undecided wrong-type@/Bad[1]"},
		{"unread only", of("unread"), "undecided kid-invalid@"},
		{"listed twice", of("h2 H1 h2"), unknown + "/H2[1]"},
		{"later ones listed twice", of("H1 h2 h2"), "pass"},
		{"in a branch listed in private first", of("h2 H1") + in("Private", "secth2") + of("secth2"), unknown + "/H2[1]"},
		{"listed again in unknown type", of("h2 H1") + in("Bad", "h2"), unknown + "/H2[1]"},
		{"listed again in private in unknown type", of("h2 H1") + in("Bad", "P") + element("Bad", "/K "+in("Private", "h2")), wrong + "/H2[1]"},
		{"loop, H1 may be last", of("s1 H3 d1"), unknown + "/Sect[1]/H1[1]"},
		{"loop, H1 may be first", of("s3 H1 d3"), unknown + "/Sect[1]/H3[1]"},
		{"loop through private", of("sp H3 dp"), unknown + "/Sect[1]/H1[1]"},
		{"generic listed twice", of("h H3 h"), wrong + "/H3[1]"},
		{"private listed twice", of("private H3 private"), wrong + "/H3[1]"},
	})
}

func TestLevelsNotSkipped(t *testing.T) {
	const skipped, unknown = "level-skipped@", "earlier-heading-unknown@"
	check(t, LevelsNotSkipped, []sample{
		{"note 1", of("H1 H2 H3 H3"), "pass"},
		{"note 3", of("H1 H2 H3 H4 H3 H4 H3 H4 H2 H3"), "pass"},
		{"up by many", of("H1 H2 H3 H4 H1"), "pass"},
		{"skipped", of("H1 H3"), "fail " + skipped + "/H3[1]"},
		{"skipped twice", of("H1 H3 H5 H6 H1 H4"), "fail " + skipped + "/H3[1] " + skipped + "/H5[1] " + skipped + "/H4[1]"},
		{"in other sections", in("Sect", "H1 P") + in("Sect", "P H3"), "fail " + skipped + "/Sect[2]/H3[1]"},
		{"first is H3", of("H3 H4"), "pass"},
		{"generic between", of("H1 H H3"), "fail " + skipped + "/H3[1]"},
		{"mapped", of("Title H3"), "fail " + skipped + "/H3[1]"},
		{"above 6", of("H1 H2 H3 H4 H5 H6 H7 H8 H9 H10 H11"), "pass"},
		{"above 6 and skipped", of("H9 H11"), "fail " + skipped + "/H11[1]"},
		{"very high", of("H99999999999999999999 H100000000000000000000 H100000000000000000002"), "fail " + skipped + "/H100000000000000000002[1]"},
		{"no heading tags", of("H1 H03 HIII H1,247"), "pass"},
		{"none", of("P H"), "not_applicable"},

		// The same headings and the same gap, but only the second skip is certain.
		{"unread between", in("Sect", "H1 unread H3"), "undecided " + unknown + "/Sect[1]/H3[1] kid-invalid@/Sect[1]"},
		{"unread after", in("Sect", "H1 H3 unread"), "fail " + skipped + "/Sect[1]/H3[1] kid-invalid@/Sect[1]"},
		{"unread before", in("Sect", "unread H1 H3"), "fail " + skipped + "/Sect[1]/H3[1] kid-invalid@/Sect[1]"},
		{"unread before H3 H5", in("Sect", "unread H3 H5"), "fail " + unknown + "/Sect[1]/H3[1] " + skipped + "/Sect[1]/H5[1] kid-invalid@/Sect[1]"},
		{"unread before H1", of("H2 unread H1 H2"), "undecided kid-invalid@"},
		{"unread and other elements between", of("H2 unread P P H3"), "undecided " + unknown + "/H3[1] kid-invalid@"},
		{"unread below a heading", element("H1", "/K 1 /K 2") + of("H3"), "undecided " + unknown + "/H3[1] duplicate-key@/H1[1]"},
		{"unread content between", element("H1", "/K (x)") + of("H3"), "fail " + skipped + "/H3[1]"},
		{"unread in private between", of("H1") + in("Private", "unread H2") + of("H3"), "fail " + skipped + "/H3[1]"},
		{"unknown type between", of("H1 Bad H3 H5"), "fail " + unknown + "/H3[1] " + skipped + "/H5[1] wrong-type@/Bad[1]"},
		{"unknown type with kids between", of("H1") + in("Bad", "P H2") + of("H3"), "undecided " + unknown + "/H3[1] wrong-type@/Bad[1]"},

		// H2 belongs before H3 or after it.
		{"listed twice", of("H1 h2 H3 h2 H4"), "undecided " + unknown + "/H3[1] " + unknown + "/H4[1]"},
		{"branch listed twice", of("H1 sect H3 H5 sect H6"), "fail " + unknown + "/H3[1] " + skipped + "/H5[1] " + unknown + "/H6[1]"},
		{"branch without headings listed twice", of("H1 p H3 p H5"), "fail " + skipped + "/H3[1] " + skipped + "/H5[1]"},
		{"listed again in unknown type", of("H1 h2 H4") + in("Bad", "h2"), "undecided " + unknown + "/H4[1] wrong-type@/Bad[1]"},
		{"first one listed again in unknown type", of("h2 H4") + in("Bad", "h2"), "undecided " + unknown + "/H4[1] wrong-type@/Bad[1]"},
		{"in a branch listed in private first and in unknown type", of("H1 h2 H4") + in("Private", "secth2") + in("Bad", "secth2"), "undecided " + unknown + "/H4[1] wrong-type@/Bad[1]"},
		{"loop", of("s1 H3 d1"), "undecided " + unknown + "/H3[1]"},
		{"loop through private", of("sp H3 dp"), "undecided " + unknown + "/H3[1] kid-shared@"},
		{"generic listed twice", of("H1 h H3 h"), "fail " + skipped + "/H3[1]"},
		{"private listed twice", of("H1 private H3 private"), "fail " + skipped + "/H3[1]"},
		{"listed again in private", of("H1 h2 H4") + in("Private", "h2") + of("H6"), "fail " + skipped + "/H4[1] " + skipped + "/H6[1]"},
		{"in a branch listed in private first", of("H1 h2 H3") + in("Private", "secth2") + of("secth2"), "undecided " + unknown + "/H3[1] kid-shared@"},
		{"listed in private first", in("Private", "h2") + of("H1 h2 H3"), "undecided " + unknown + "/H3[1] kid-shared@"},
	})
	for names, want := range map[string]string{
		"H1 H3":     "H3 follows H1; H2 is missing.",
		"H2 H5":     "H5 follows H2; H3 to H4 are missing.",
		"H8 H8 H12": "H12 follows H8; H9 to H11 are missing.",
	} {
		if got := judge(t, LevelsNotSkipped, "/K ["+of(names)+"]"); got.Findings[0].Message != want {
			t.Errorf("%s: got %q", names, got.Findings[0].Message)
		}
	}
	if got := judge(t, LevelsNotSkipped, "/K ["+of("H1 H2 H4 unread H3")+"]").Counts; got != (rule.Counts{Passed: 2, Failed: 1}) {
		t.Errorf("got %+v", got)
	}
}

func TestOneGenericPerParent(t *testing.T) {
	const second, twice = "second-heading@", "heading-listed-twice@"
	check(t, OneGenericPerParent, []sample{
		{"one each", in("Sect", "H P") + in("Sect", "P H"), "pass"},
		{"three", in("Sect", "H P H H"), "fail " + second + "/Sect[1]/H[2] " + second + "/Sect[1]/H[3]"},
		{"at the root", of("H P H"), "fail " + second + "/H[2]"},
		{"one in the other", element("Sect", "/K ["+of("H")+in("Sect", "H")+"]"), "pass"},
		{"grouped", element("Sect", "/K ["+of("H")+in("NonStruct", "H")+"]"), "pass"},
		{"numbered", in("Sect", "H1 H1"), "not_applicable"},
		{"in private", in("Private", "H H"), "not_applicable"},
		{"unread kid", in("Sect", "H unread"), "undecided kid-invalid@/Sect[1]"},
		{"unread kid and two", in("Sect", "H unread H"), "fail " + second + "/Sect[1]/H[2] kid-invalid@/Sect[1]"},
		{"unknown type", in("Sect", "H Bad"), "undecided wrong-type@/Sect[1]/Bad[1]"},
		{"listed again in unknown type", in("Sect", "h H") + in("Bad", "h"), "undecided parent-unknown@/Sect[1]/H[1] wrong-type@/Bad[1]"},
		{"the same twice", in("Sect", "h h"), "undecided " + twice + "/Sect[1]/H[1]"},
		{"the same twice at the root", of("h h"), "undecided " + twice + "/H[1]"},
		{"the same twice and another", in("Sect", "h h H"), "fail " + twice + "/Sect[1]/H[1] " + second + "/Sect[1]/H[2]"},
		{"the same twice after another", in("Sect", "H h h"), "fail " + second + "/Sect[1]/H[2]"},
		{"in two sections", in("Sect", "h") + in("Sect", "P h"), "undecided parent-unknown@/Sect[1]/H[1]"},
		{"in two sections beside another", in("Sect", "h H") + in("Sect", "H h"), "undecided parent-unknown@/Sect[1]/H[1]"},
		{"in two sections beside two others", in("Sect", "h H H") + in("Sect", "h"), "fail parent-unknown@/Sect[1]/H[1] " + second + "/Sect[1]/H[3]"},
		{"in a branch listed in private first", in("Sect", "h H") + in("Private", "secth2") + of("secth2"), "undecided parent-unknown@/Sect[1]/H[1] kid-shared@"},
		{"another kid twice", in("Sect", "H p p"), "pass"},
		{"another kid in two sections", in("Sect", "H p") + in("Sect", "H p"), "pass"},
		{"twice in the heading", in("H", "p p"), "pass"},
	})
	if got := judge(t, OneGenericPerParent, "/K ["+of("H H H")+"]").Counts; got != (rule.Counts{Passed: 1, Failed: 2}) {
		t.Errorf("got %+v", got)
	}
}

func TestOneStyle(t *testing.T) {
	const mixed = "fail heading-styles-mixed@"
	check(t, OneStyle, []sample{
		{"generic", of("H") + in("Sect", "H"), "pass"},
		{"numbered", of("H1 H2 H12"), "pass"},
		{"none", of("P"), "not_applicable"},
		{"one H", of("H1 H2 H H"), mixed + "/H[1]"},
		{"one H1", of("H H H7"), mixed + "/H7[1]"},
		{"as many", of("H1 H"), mixed + "/H[1]"},
		{"in private", of("H1") + in("Private", "H"), "pass"},
		{"mixed and unread", of("H1 unread H Bad"), mixed + "/H[1]"},
		{"one kind and unread", of("H1 unread"), "undecided kid-invalid@"},
		{"unknown type", of("H1 Bad"), "undecided wrong-type@/Bad[1]"},
		{"listed twice", of("h h H"), "pass"},
	})
	for names, want := range map[string]string{
		"H1 H2 H H1": "1 with the type H and 3 with a number, such as H1. This is the first of the kind that it found less often.",
		"H1 H":       "1 with the type H and 1 with a number, such as H1.",
	} {
		if got := judge(t, OneStyle, "/K ["+of(names)+"]").Findings[0].Message; !strings.HasSuffix(got, want) {
			t.Errorf("%s: got %q", names, got)
		}
	}
}

func TestPresent(t *testing.T) {
	check(t, Present, []sample{
		{"numbered", of("P H1"), "pass"},
		{"generic", of("H"), "pass"},
		{"above 6", of("H7"), "pass"},
		{"none", of("P"), "warn no-headings@"},
		{"no tree entries", "", "warn no-headings@"},
		{"in private", in("Private", "H1"), "warn no-headings@"},
		{"one and unread", of("unread H1 Bad"), "pass"},
		{"unread", of("unread"), "undecided kid-invalid@"},
		{"unknown type", of("Bad"), "undecided wrong-type@/Bad[1]"},
	})
	if got := judge(t, Present, "/K 0 /K 0"); got.Outcome != rule.OutcomeUndecided {
		t.Errorf("unreadable root: got %+v", got)
	}
}

// paged is a file with the pages and the catalog entries. Object 3 is an H1 and
// object 4 an outline item.
func paged(pages int, catalog string) []byte {
	var kids strings.Builder
	objects := []string{"<< /Type /Catalog /Pages 2 0 R " + catalog + " >>", "", "<< /S /H1 >>", "<< /First 4 0 R /Title (A) >>"}
	for i := range pages {
		fmt.Fprintf(&kids, "%d 0 R ", 5+i)
		objects = append(objects, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 9 9] >>")
	}
	objects[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids.String(), pages)
	return pdftest.Serialize(objects)
}

func bookmarks(t *testing.T, data []byte) string {
	t.Helper()
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	result, err := Bookmarks(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	got := string(result.Outcome)
	for _, f := range result.Findings {
		got += " " + f.Code
	}
	return got
}

func TestBookmarks(t *testing.T) {
	const (
		two     = "<< /S /H1 >> << /S /H2 >>"
		some    = "/Outlines << /First << /Title (A) >> >>"
		broken  = "/Outlines 7"
		missing = "fail bookmarks-missing"
		none    = "not_applicable"
	)
	for _, tt := range []struct {
		name          string
		pages         int
		kids, catalog string
		want          string
	}{
		{"four pages, two headings", 4, two, "", missing},
		{"three pages", 3, two, "", none},
		{"one heading", 4, "<< /S /H1 >>", "", none},
		{"one heading, many pages", 9, "<< /S /H >>", "", none},
		{"generic and above 6", 4, "<< /S /H >> << /S /H7 >>", "", missing},
		{"nested", 4, "<< /S /Sect /K [<< /S /H1 >> << /S /Sect /K << /S /H2 >> >>] >>", "", missing},
		{"one heading listed twice", 4, "3 0 R 3 0 R", "", none},
		{"one heading in two places", 4, "3 0 R << /S /Sect /K 3 0 R >>", "", none},
		{"second heading in private", 4, "<< /S /H1 >> << /S /Private /K << /S /H2 >> >>", "", none},
		{"no item", 4, two, "/Outlines << /Count 0 >>", missing},
		{"null", 4, two, "/Outlines null", missing},
		{"bookmarks", 4, two, some, "pass"},
		{"bookmarks, short", 1, "<< /S /H1 >>", some, "pass"},
		{"wrong count of bookmarks", 4, two, "/Outlines << /First << /Title (A) >> /Count 0 >>", "pass"},
		{"only bookmarks", 4, "<< /S /P >>", some, "pass"},
		{"bookmarks and unread", 4, "<< /Type /Other >>", some, "pass"},
		{"unreadable", 4, two, broken, "undecided bookmarks-unreadable"},
		{"its own item", 4, two, "/Outlines 4 0 R", "undecided bookmarks-unreadable"},
		{"unreadable item", 4, two, "/Outlines << /First (A) >>", "undecided bookmarks-unreadable"},
		{"unreadable, three pages", 3, two, broken, none},
		{"unreadable, one heading", 4, "<< /S /H1 >>", broken, none},
		{"two headings and unread", 4, two + " << /Type /Other >>", "", missing},
		{"one heading and unread", 4, "<< /S /H1 >> << /Type /Other >>", "", "undecided kid-invalid"},
		{"one heading and unknown type", 4, "<< /S /H1 >> << /S /Bad >>", "", "undecided wrong-type"},
		{"one heading and unread, unreadable", 4, "<< /S /H1 >> << /Type /Other >>", broken, "undecided kid-invalid"},
		{"one heading and unread, three pages", 3, "<< /S /H1 >> << /Type /Other >>", "", none},
		{"no heading", 4, "<< /S /P >>", "", none},
		{"unread only", 4, "<< /Type /Other >>", "", "undecided kid-invalid"},
		{"unread only, three pages", 3, "<< /Type /Other >>", "", none},
	} {
		root := "/StructTreeRoot << /Type /StructTreeRoot /RoleMap << /Bad 7 >> /K [" + tt.kids + "] >> "
		if got := bookmarks(t, paged(tt.pages, root+tt.catalog)); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// Fewer pages than the page tree counts were read, so the document may be long.
func TestBookmarksPagesLost(t *testing.T) {
	const (
		page    = "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 9 9] >>"
		two     = "<< /S /H1 >> << /S /H2 >>"
		unknown = "undecided page-count-unknown"
		// Three pages, objects 3 to 5, and what object 6 says it is.
		nested = "/Kids [3 0 R 4 0 R 5 0 R 6 0 R] /Count 3"
		lost   = "/Count 1"
	)
	for _, tt := range []struct{ name, root, node, headings, catalog, want string }{
		{"no kids", "/Count 9", "", two, "", unknown},
		{"kids not defined", "/Kids 9 0 R /Count 9", "", two, "", unknown},
		{"fewer than counted", "/Kids [3 0 R] /Count 9", "", two, "", unknown},
		{"no count", "/Kids [3 0 R]", "", two, "", unknown},
		{"one heading", "/Count 9", "", "<< /S /H1 >>", "", "not_applicable"},

		// The root counts the pages that were read, a node below it does not.
		{"nested no kids", nested, lost, two, "", unknown},
		{"nested no kids, unreadable bookmarks", nested, lost, two, "/Outlines 7", unknown},
		{"nested no kids, bookmarks", nested, lost, two, "/Outlines << /First << /Title (A) >> >>", "pass"},
		{"nested kids not defined", nested, "/Kids 9 0 R /Count 1", two, "", unknown},
		{"nested no kids and no count", nested, "", two, "", unknown},
		{"nested no kids, count of none", nested, "/Count 0", two, "", unknown},
		{"nested no count", nested, "/Kids []", two, "", unknown},
		{"nested more than counted", nested, "/Kids [] /Count -1", two, "", unknown},
		{"nested unread structure", nested, lost, "<< /Type /Other >>", "", "undecided kid-invalid"},
		{"nested one heading and unread", nested, lost, "<< /S /H1 >> << /Type /Other >>", "", "undecided kid-invalid"},
		{"nested one heading", nested, lost, "<< /S /H1 >>", "", "not_applicable"},
		{"nested empty", nested, "/Kids [] /Count 0", two, "", "not_applicable"},
		{"nested conflicting count", nested, "/Kids [] /Count 1 /Count 0", two, "", unknown},
		{"nested conflicting count, unreadable bookmarks", nested, "/Kids [] /Count 1 /Count 0", two, "/Outlines 7", unknown},
		{"nested conflicting count, one heading", nested, "/Kids [] /Count 1 /Count 0", "<< /S /H1 >>", "", "not_applicable"},
		{"nested, four pages read", "/Kids [3 0 R 4 0 R 5 0 R 7 0 R 6 0 R] /Count 4", lost, two, "", "fail bookmarks-missing"},
		{"two counts", "/Kids [3 0 R 4 0 R 5 0 R] /Count 9 /Count 3", "", two, "", unknown},
	} {
		node := ""
		if tt.node != "" {
			node = " /Parent 2 0 R " + tt.node
		}
		got := bookmarks(t, pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot << /Type /StructTreeRoot /K [" + tt.headings + "] >> " + tt.catalog + " >>",
			"<< /Type /Pages " + tt.root + " >>",
			page, page, page,
			"<< /Type /Pages" + node + " >>",
			page,
		}))
		if got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestEntriesLeadToHeadings(t *testing.T) {
	check(t, EntriesLeadToHeadings, []sample{
		{"no table of contents", of("H1 P"), "not_applicable"},
		{"entries without a link", of("H1") + in("TOC", "Caption TOCI TOCI") + in("TOC", "TOCI"), "not_applicable"},
		{"entry with a link", in("TOCI", "Link"), "undecided link-annotation-unknown@/TOCI[1]"},
		{"no entry", in("TOC", "P"), "not_applicable"},
		{"unread", of("unread"), "undecided kid-invalid@"},
		{"unread and an entry", of("unread TOCI Bad"), "undecided wrong-type@/Bad[1] kid-invalid@"},
	})
}

// A rule passes on a stop and gives no answer then.
func TestStop(t *testing.T) {
	for _, run := range []ruleFunc{FirstIsH1, LevelsNotSkipped, OneGenericPerParent, OneStyle, Present, Bookmarks, EntriesLeadToHeadings, TitlesTagged, LevelsMatchNumbers, AreTitles} {
		doc, err := facts.Open(t.Context(), pdftest.Tagged("/K "+of("H1"), []string{""}))
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := run(ctx, doc); err == nil {
			t.Error("a stop is not reported")
		}
	}
}

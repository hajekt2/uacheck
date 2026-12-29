package headings

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// texts opens a document with one line of text for each element: its page, its type and the
// text, such as "1 H2 Opening hours". Text that ends as running text does is smaller than the other text. An
// element without text has only its type.
func texts(t *testing.T, list ...string) *facts.Document {
	t.Helper()
	contents := []string{""}
	var kids strings.Builder
	lines := map[int]int{}
	for _, s := range list {
		fields := strings.SplitN(s, " ", 3)
		if len(fields) < 3 {
			kids.WriteString(element(s, ""))
			continue
		}
		page := int(fields[0][0] - '0')
		for len(contents) < page {
			contents = append(contents, "")
		}
		n, size := lines[page], 14
		lines[page]++
		if strings.HasSuffix(fields[2], running) {
			size = 9
		}
		text, form := fields[2], "/P << /MCID %d >> BDC BT /F %d Tf 20 %d Td (%s) Tj ET EMC\n"
		if text == "unread" {
			form = strings.Replace(form, "/F", "/Lost", 1)
		}
		contents[page-1] += fmt.Sprintf(form, n, size, 180-15*n, text)
		name, close := fields[1], ""
		if outer, inner, ok := strings.Cut(name, ">"); ok {
			fmt.Fprintf(&kids, "<< /S /%s /K ", outer)
			name, close = inner, ">> "
		}
		kids.WriteString(element(name, fmt.Sprintf("/Pg %d 0 R /K %d", 3+2*page, n)) + close)
	}
	doc, err := facts.Open(t.Context(), pdftest.Tagged("/K ["+kids.String()+"]", contents))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

const running = "Running text that ends as a sentence."

var (
	alike    = []string{"1 H2 Opening hours", "1 P " + running, "1 H2 How to pay", "1 P " + running, "1 H3 Who can help", "1 P " + running}
	sentence = strings.Repeat("The office is open on weekdays and closed on holidays. ", 4) + running
)

func with(list []string, more ...string) []string { return slices.Concat(list, more) }

func TestLookRules(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  ruleFunc
		list []string
		want string // the outcome, and the code and place of each finding
	}{
		{"title tagged P", TitlesTagged, with(alike, "2 P Next steps", "2 P "+running), "warn looks-like-other-headings@/P[4]"},
		{"many of them", TitlesTagged, with(alike, "2 P Next steps", "2 P "+running, "3 P Contact us", "3 P "+running), "warn looks-like-other-headings@/P[4]"},
		{"all titles are headings", TitlesTagged, alike, "pass"},
		{"title in a cell", TitlesTagged, with(alike, "2 TD>P Next steps", "2 P "+running), "pass"},
		{"a value below a question", TitlesTagged, with(alike, "2 H2 How long is it", "2 P Five years", "2 P "+running), "pass"},
		{"a caption twice", TitlesTagged, with(alike, "2 P Narrow hall", "2 P "+running, "2 P Narrow hall", "2 P "+running), "pass"},
		{"after a figure", TitlesTagged, with(alike, "2 Figure Drawing", "2 P Next steps", "2 P "+running), "pass"},
		{"a figure after it", TitlesTagged, with(alike, "2 P Next steps", "2 Figure Drawing", "2 P "+running), "pass"},
		{"a table after it", TitlesTagged, with(alike, "2 P Next steps", "2 Table>TD "+running), "pass"},
		{"a list after it", TitlesTagged, with(alike, "2 P Next steps", "2 L>P "+running), "warn looks-like-other-headings@/P[4]"},
		{"no headings", TitlesTagged, []string{"1 P Next steps", "1 P " + running}, "not_applicable"},
		{"too few to compare", TitlesTagged, []string{"1 H1 Opening hours", "1 P " + running}, "not_applicable"},
		{"one title is not known", TitlesTagged, with(alike, "2 H2 unread"), "pass"},
		{"no title is known", TitlesTagged, []string{"1 H2 unread", "1 H2 unread", "1 H2 unread"}, "undecided heading-text-unknown@/H2[1]"},
		{"too few, and none is known", TitlesTagged, []string{"1 H2 unread", "1 H2 unread"}, "not_applicable"},

		{"not lower", LevelsMatchNumbers, []string{"1 H2 1 One", "1 H2 1.1 Two", "1 H2 2 One"}, "warn subsection-not-lower@/H2[2]"},
		{"higher", LevelsMatchNumbers, []string{"1 H2 1 One", "1 H1 1.1 Two", "1 H2 2 One"}, "warn subsection-not-lower@/H1[1]"},
		{"in a cell", LevelsMatchNumbers, []string{"1 H2 1 One", "1 TD>H2 1.1 Two", "1 H2 2 One"}, "warn subsection-not-lower@/TD[1]/H2[1]"},
		{"another level", LevelsMatchNumbers, []string{"1 H1 1 One", "1 H2 1.1 Two", "1 H3 1.2 Two", "1 H2 1.3 Two"}, "warn same-number-other-level@/H3[1]"},
		{"the first has another level", LevelsMatchNumbers, []string{"1 H3 1 One", "1 H2 2 One", "1 H2 3 One"}, "warn same-number-other-level@/H3[1]"},
		{"both", LevelsMatchNumbers, []string{"1 H1 1 One", "1 H1 1.1 Two", "1 H2 2 One", "1 H1 3 One"}, "warn subsection-not-lower@/H1[2] same-number-other-level@/H2[1]"},
		{"the one before is wrong", LevelsMatchNumbers, []string{"1 H1 1 One", "1 H1 1.1 Two", "1 H2 1.2 Two", "1 H1 2 One"}, "warn subsection-not-lower@/H1[2]"},
		{"levels fit", LevelsMatchNumbers, []string{"1 H1 1 One", "1 H2 1.1 Two", "1 H2 1.2 Two", "1 H1 2 One"}, "pass"},
		{"skipped level", LevelsMatchNumbers, []string{"1 H1 1 One", "1 H3 1.1 Two", "1 H1 2 One"}, "pass"},
		{"a section without a number", LevelsMatchNumbers, []string{"1 H2 1 One", "1 H2 Residence", "1 H3 2 Two", "1 H3 3 Two"}, "pass"},
		{"no numbers", LevelsMatchNumbers, alike, "not_applicable"},
		{"nothing to compare", LevelsMatchNumbers, []string{"1 H1 1 One", "1 H3 4.1 Two"}, "not_applicable"},
		{"versions", LevelsMatchNumbers, []string{"1 H2 2 Initial release", "1 H2 2.1 Bug fixes"}, "not_applicable"},
		{"prices", LevelsMatchNumbers, []string{"1 H2 1 USD per week", "1 H2 2 USD per month", "1 H2 2.00 USD per month"}, "pass"},
		{"addresses", LevelsMatchNumbers, []string{"1 H2 10.0 Local", "1 H2 10.0.0.1 Gateway"}, "not_applicable"},
		{"contents", LevelsMatchNumbers, []string{"1 H2 1 One ...... 1", "1 H2 1.1 Two ...... 1", "1 H2 2 One ...... 2"}, "not_applicable"},
		{"one is not known", LevelsMatchNumbers, []string{"1 H1 1 One", "1 H2 unread"}, "undecided heading-text-unknown@/H2[1]"},
		{"the only one is not known", LevelsMatchNumbers, []string{"1 H1 unread"}, "not_applicable"},
		{"wrong, and one is not known", LevelsMatchNumbers, []string{"1 H1 1 One", "1 H1 1.1 Two", "1 H1 2 One", "1 H2 unread"}, "warn heading-text-unknown@/H2[1] subsection-not-lower@/H1[2]"},

		{"running text", AreTitles, []string{"1 H1 One", "1 P " + running, "1 H2 " + sentence}, "warn running-text-in-heading@/H2[1]"},
		{"generic", AreTitles, []string{"1 P " + running, "1 H " + sentence}, "warn running-text-in-heading@/H[1]"},
		{"in a cell", AreTitles, []string{"1 P " + running, "1 TD>H2 " + sentence}, "warn running-text-in-heading@/TD[1]/H2[1]"},
		{"a long title", AreTitles, []string{"1 P " + running, "1 H1 An Act to amend the provisions relating to the registration of births and deaths in England and Wales and to make further provision with respect to the duties of local registration authorities."}, "pass"},
		{"two questions", AreTitles, []string{"1 P " + running, "1 H1 How do I apply for financial support? What documentation should I submit if I have recently changed my address and my previous employer has stopped issuing paper copies of monthly statements?"}, "pass"},
		{"a step", AreTitles, []string{"1 H1 Step 1 of 2", "2 H1 Step 2 of 2"}, "pass"},
		{"titles", AreTitles, alike, "pass"},
		{"empty heading", AreTitles, []string{"H1"}, "not_applicable"},
		{"no headings", AreTitles, []string{"1 P " + sentence}, "not_applicable"},
		{"not known", AreTitles, []string{"1 H1 One", "1 H2 unread", "1 H2 unread"}, "undecided heading-text-unknown@/H2[1]"},
	} {
		result, err := tt.run(t.Context(), texts(t, tt.list...))
		if err != nil {
			t.Fatal(err)
		}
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

// One finding counts all of a kind, says where they are, and quotes nothing.
func TestLookFindings(t *testing.T) {
	for _, tt := range []struct {
		name    string
		run     ruleFunc
		list    []string
		message string
		facts   string
		page    int
	}{
		{"title", TitlesTagged, with(alike, "2 P Next steps", "2 P "+running),
			"This paragraph looks the same as 3 headings of this document (H2, H3; size 14), such as the H3 on page 1, but it is tagged P. A reader who goes from heading to heading misses it.",
			"map[bold:false compared_with:map[page:1 struct_path:/H3[1]] elements:1 font:Helvetica font_size:14 heading_types:[H2 H3] headings:3]", 2},
		{"titles", TitlesTagged, with(alike, "2 P Next steps", "2 P "+running, "3 P Contact us", "3 P "+running, "4 P Our address", "4 P "+running),
			"This paragraph looks the same as 3 headings of this document (H2, H3; size 14), such as the H3 on page 1, but it is tagged P. A reader who goes from heading to heading misses it. The same is true for 2 more, on pages 3, 4.",
			"map[bold:false compared_with:map[page:1 struct_path:/H3[1]] elements:3 font:Helvetica font_size:14 heading_types:[H2 H3] headings:3 more:[map[compared_with:map[page:1 struct_path:/H3[1]] page:3 struct_path:/P[6]] map[compared_with:map[page:1 struct_path:/H3[1]] page:4 struct_path:/P[8]]]]", 2},
		{"subsection", LevelsMatchNumbers, []string{"1 H2 1 One", "2 H2 1.1 Two", "2 H2 2 One"},
			"The number of this H2 says that it is a part of the section of the H2 on page 1, but its level is not lower. A reader cannot tell that a part of the section begins.",
			"map[compared_with:map[page:1 struct_path:/H2[1]] elements:1]", 2},
		{"subsections", LevelsMatchNumbers, []string{"1 H2 1 One", "2 H2 1.1 Two", "2 H2 2 One", "3 H2 2.1 Two"},
			"This H2 and 1 more, on page 3, have numbers that make them parts of a section, but their level is not lower than that of its heading. A reader cannot tell that a part of the section begins.",
			"map[compared_with:map[page:1 struct_path:/H2[1]] elements:2 more:[map[compared_with:map[page:2 struct_path:/H2[3]] page:3 struct_path:/H2[4]]]]", 2},
		{"level", LevelsMatchNumbers, []string{"1 H1 1 One", "1 H2 2 One", "1 H1 3 One"},
			"The number of this H2 belongs to the same series as that of the H1 on page 1, and both look the same, but it has another level.",
			"map[compared_with:map[page:1 struct_path:/H1[1]] elements:1]", 1},
		{"levels", LevelsMatchNumbers, []string{"1 H1 1 One", "1 H2 2 One", "1 H1 3 One", "1 H1 4 One", "2 H3 5 One"},
			"This H2 and 1 more, on page 2, have numbers of a series of headings that look the same, but another level than most of that series.",
			"map[compared_with:map[page:1 struct_path:/H1[1]] elements:2 more:[map[compared_with:map[page:1 struct_path:/H1[1]] page:2 struct_path:/H3[1]]]]", 1},
		{"running text", AreTitles, []string{"1 P " + running, "1 H2 " + sentence},
			"This H2 is written in sentences and looks like the running text. A screen reader reads all of it in the list of headings.",
			"map[elements:1 letters:206 lines:1]", 1},
		{"not known", AreTitles, []string{"1 H1 unread", "1 H2 unread"},
			"The text of this heading could not be read, so uacheck did not compare it. The number of such headings is 2.", "map[]", 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			result, err := tt.run(t.Context(), texts(t, tt.list...))
			if err != nil || len(result.Findings) != 1 {
				t.Fatalf("%+v, %v", result, err)
			}
			f := result.Findings[0]
			if f.Message != tt.message {
				t.Errorf("message %q", f.Message)
			}
			if got := fmt.Sprint(f.Facts); got != tt.facts {
				t.Errorf("facts %s", got)
			}
			l, _, err := f.Target.Locate(t.Context())
			if err != nil || l.Page != tt.page || f.Outcome == rule.OutcomeWarn && l.BBox == nil {
				t.Errorf("place %+v, %v", l, err)
			}
		})
	}
}

func TestPagesOfAll(t *testing.T) {
	for want, pages := range map[string][]int{
		"page 2":                         {2, 2},
		"pages 2, 3":                     {3, 2, 3},
		"pages 1, 2, 3, 4, 5":            {1, 2, 3, 4, 5},
		"pages 1, 2, 3, 4, 5 and 1 more": {1, 2, 3, 4, 5, 6, 6},
	} {
		var list []pair
		for _, p := range pages {
			list = append(list, pair{PlacedElement: facts.PlacedElement{Page: p}})
		}
		if got := pagesOfAll(list); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

// A finding lists the first places only.
func TestManyPlaces(t *testing.T) {
	list := []string{"1 H1 1 One"}
	for i := range 150 {
		list = append(list, fmt.Sprintf("%d H1 1.%d Two", 2+i/30, 1+i%30))
	}
	list = append(list, "7 H1 2 One")
	result, err := LevelsMatchNumbers(t.Context(), texts(t, list...))
	if err != nil {
		t.Fatal(err)
	}
	f := result.Findings[0]
	if len(result.Findings) != 1 || f.Facts["elements"] != 150 || len(f.Facts["more"].([]map[string]any)) != maxPlaces {
		t.Errorf("%d findings, %v", len(result.Findings), f.Facts)
	}
}

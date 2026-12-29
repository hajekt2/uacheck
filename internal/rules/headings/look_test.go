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
// text, such as "1 H2 Opening hours". Running text is smaller than the other text. An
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
		if fields[2] == running {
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
	sentence = strings.Repeat("The office is open on weekdays and closed on holidays. ", 4) + "Come in."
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
		{"many of them", TitlesTagged, with(alike, "2 P Next steps", "2 P "+running, "3 P Contact us"), "warn looks-like-other-headings@/P[4]"},
		{"all titles are headings", TitlesTagged, alike, "pass"},
		{"title in a cell", TitlesTagged, with(alike, "2 TD>P Next steps", "2 P "+running), "pass"},
		{"no headings", TitlesTagged, []string{"1 P Next steps", "1 P " + running}, "not_applicable"},
		{"too few to compare", TitlesTagged, []string{"1 H1 Opening hours", "1 P " + running}, "not_applicable"},
		{"one title is not known", TitlesTagged, with(alike, "2 H2 unread"), "pass"},
		{"no title is known", TitlesTagged, []string{"1 H2 unread", "1 H2 unread", "1 H2 unread"}, "undecided heading-text-unknown@/H2[1]"},
		{"too few, and none is known", TitlesTagged, []string{"1 H2 unread", "1 H2 unread"}, "not_applicable"},

		{"not lower", LevelsMatchNumbers, []string{"1 H2 1 One", "1 H2 1.1 Two"}, "warn subsection-not-lower@/H2[2]"},
		{"higher", LevelsMatchNumbers, []string{"1 H2 1 One", "1 H1 1.1 Two"}, "warn subsection-not-lower@/H1[1]"},
		{"in a cell", LevelsMatchNumbers, []string{"1 H2 1 One", "1 TD>H2 1.1 Two"}, "warn subsection-not-lower@/TD[1]/H2[1]"},
		{"another level", LevelsMatchNumbers, []string{"1 H1 1 One", "1 H2 1.1 Two", "1 H3 1.2 Two"}, "warn same-number-other-level@/H3[1]"},
		{"both", LevelsMatchNumbers, []string{"1 H1 1 One", "1 H1 1.1 Two", "1 H2 2 One"}, "warn subsection-not-lower@/H1[2] same-number-other-level@/H2[1]"},
		{"levels fit", LevelsMatchNumbers, []string{"1 H1 1 One", "1 H2 1.1 Two", "1 H2 1.2 Two", "1 H1 2 One"}, "pass"},
		{"skipped level", LevelsMatchNumbers, []string{"1 H1 1 One", "1 H3 1.1 Two"}, "pass"},
		{"no numbers", LevelsMatchNumbers, alike, "not_applicable"},
		{"nothing to compare", LevelsMatchNumbers, []string{"1 H1 1 One", "1 H3 4.1 Two"}, "not_applicable"},
		{"one is not known", LevelsMatchNumbers, []string{"1 H1 1 One", "1 H2 unread"}, "undecided heading-text-unknown@/H2[1]"},
		{"the only one is not known", LevelsMatchNumbers, []string{"1 H1 unread"}, "not_applicable"},
		{"wrong, and one is not known", LevelsMatchNumbers, []string{"1 H1 1 One", "1 H1 1.1 Two", "1 H2 unread"}, "warn heading-text-unknown@/H2[1] subsection-not-lower@/H1[2]"},

		{"running text", AreTitles, []string{"1 H1 One", "1 H2 " + sentence}, "warn running-text-in-heading@/H2[1]"},
		{"generic", AreTitles, []string{"1 H " + sentence}, "warn running-text-in-heading@/H[1]"},
		{"in a cell", AreTitles, []string{"1 TD>H2 " + sentence}, "warn running-text-in-heading@/TD[1]/H2[1]"},
		{"page number", AreTitles, []string{"1 H1 1", "1 H2 One"}, "warn page-number-in-heading@/H1[1]"},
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
		{"titles", TitlesTagged, with(alike, "2 P Next steps", "2 P "+running, "3 P Contact us", "4 P Our address"),
			"This paragraph looks the same as 3 headings of this document (H2, H3; size 14), such as the H3 on page 1, but it is tagged P. A reader who goes from heading to heading misses it. The same is true for 2 more paragraphs, on pages 3 and 4.",
			"map[bold:false compared_with:map[page:1 struct_path:/H3[1]] elements:3 font:Helvetica font_size:14 heading_types:[H2 H3] headings:3 more:[map[page:3 struct_path:/P[6]] map[page:4 struct_path:/P[7]]]]", 2},
		{"subsection", LevelsMatchNumbers, []string{"1 H2 1 One", "2 H2 1.1 Two", "2 H2 1.2 Two"},
			"The number of this H2 says that it belongs to the section of the H2 on page 1, but it is not on a lower level. A reader cannot tell that it is a part of that section. The same is true for 1 more heading, on page 2.",
			"map[compared_with:map[page:1 struct_path:/H2[1]] elements:2 more:[map[page:2 struct_path:/H2[3]]]]", 2},
		{"level", LevelsMatchNumbers, []string{"1 H1 1 One", "1 H2 1.1 Two", "2 H3 1.2 Two"},
			"This H3 has the number that follows the H2 on page 1 and looks the same, but has another level.",
			"map[compared_with:map[page:1 struct_path:/H2[1]] elements:1]", 2},
		{"running text", AreTitles, []string{"1 H2 " + sentence},
			"This H2 is no title but running text: it has 182 letters in one line and is written in sentences. A screen reader reads all of it in the list of headings.",
			"map[elements:1 letters:182 lines:1]", 1},
		{"page number", AreTitles, []string{"1 H2 1", "2 H2 2"},
			"This H2 is the number of the page and no title. The same is true for 1 more heading, on page 2.",
			"map[elements:2 more:[map[page:2 struct_path:/H2[2]]]]", 1},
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
		"pages 2 and 3":                  {3, 2, 3},
		"pages 1, 2, 3, 4 and 5":         {1, 2, 3, 4, 5},
		"pages 1, 2, 3, 4, 5 and 2 more": {1, 2, 3, 4, 5, 6, 7},
		"pages 1, 2, 3, 4, 5 and 1 more": {1, 2, 3, 4, 5, 6, 6},
	} {
		var list []facts.PlacedElement
		for _, p := range pages {
			list = append(list, facts.PlacedElement{Page: p})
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
	result, err := LevelsMatchNumbers(t.Context(), texts(t, list...))
	if err != nil {
		t.Fatal(err)
	}
	f := result.Findings[0]
	if len(result.Findings) != 1 || f.Facts["elements"] != 150 || len(f.Facts["more"].([]map[string]any)) != maxPlaces {
		t.Errorf("%d findings, %v", len(result.Findings), f.Facts)
	}
}

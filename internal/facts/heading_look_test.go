package facts

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
)

func title(tag, text string) styled { return styled{text: text, font: "B", size: 14, tag: tag} }

// sections has three headings of one look, each with running text.
func sections() []styled {
	return []styled{
		title("H2", "Opening hours"), body(runningText), title("H2", "How to pay"), body(runningText),
		title("H2", "Who can help"), body(runningText),
	}
}

func TestUntaggedTitles(t *testing.T) {
	const next = "Next steps"
	change := func(change func(*styled)) styled {
		s := title("P", next)
		change(&s)
		return s
	}
	before := func(operators string) styled { return change(func(s *styled) { s.before = operators }) }
	text := func(text string) styled { return title("P", text) }
	after := func(list ...styled) []styled { return append(append(sections(), list...), body(runningText)) }
	first := func(list ...styled) []styled { return append(list, sections()...) }
	onPages := func(texts ...string) []styled {
		list := sections()
		for i, text := range texts {
			list = append(list, styled{text: text, font: "B", size: 14, page: i + 1, y: 800}, styled{text: runningText, size: 11, page: i + 1})
		}
		return list
	}
	on := func(page int, list []styled) []styled {
		for i := range list {
			list[i].page = page
		}
		return list
	}
	for _, tt := range []struct {
		name     string
		list     []styled
		want     int
		compared bool
	}{
		{"the look of the headings", after(text(next)), 1, true},
		{"two of them", after(text(next), body(runningText), text("Contact us")), 2, true},
		{"a question", after(text("What comes next?")), 1, true},
		{"no such paragraph", sections(), 0, true},
		{"two headings", append(sections()[2:], text(next), body(runningText)), 0, false},
		{"no headings", []styled{text(next), body(runningText)}, 0, false},
		{"more paragraphs than headings", after(text("One day"), text("Two days"), text("Three days"), text("Four days")), 0, false},
		{"running text has it too", after(text(next), text(runningText)), 0, false},

		{"larger", after(change(func(s *styled) { s.size = 15 })), 0, true},
		{"not bold", after(change(func(s *styled) { s.font = "R" })), 0, true},
		{"red", after(before("1 0 0 rg")), 0, true},
		{"black in gray", after(before("0 g")), 1, true},
		{"black in RGB", after(before("0 0 0 rg")), 1, true},
		{"black in CMYK", after(before("0 0 0 1 k")), 1, true},
		{"one word of another size", after(change(func(s *styled) { s.after = "BT /B 12 Tf 200 640 Td (today) Tj ET" })), 0, true},

		{"a sentence", after(text("Bring a key.")), 0, true},
		{"three letters", after(text("And")), 0, true},
		{"goes on in small letters", after(text("and next steps")), 0, true},
		{"other text beside it", after(change(func(s *styled) { s.y = 500 }), styled{text: "Room 5", size: 11, y: 500}), 0, true},
		{"beside other text", after(styled{text: "Room 5", size: 11, y: 500}, change(func(s *styled) { s.y = 500 })), 0, true},
		{"another edge", after(before("1 0 0 1 33 0 cm")), 0, true},
		{"the same middle", after(before("1 0 0 1 10.5 0 cm")), 1, true}, // 13 and 10 letters, each 7 wide
		{"replacement text", after(change(func(s *styled) { s.entries = "/ActualText (Other)" })), 0, true},
		{"font not known", after(change(func(s *styled) { s.font = "X" })), 0, true},

		{"first on the first page", first(text(next)), 0, true},
		{"numbered on the first page", first(text("1. Next steps")), 1, true},
		{"first on the second page", on(1, first(text(next), body(runningText))), 1, true},
		{"running header", onPages("Our terms", "Our terms", "Our terms"), 0, true},
		{"the same on two pages", onPages("Our terms", "Our terms"), 2, true},
		{"other text on each page", onPages("Our terms", "Your terms", "All terms"), 3, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			doc := openGeoDoc(t, styledPDF(tt.list, ""))
			groups, compared, err := doc.UntaggedTitles(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			found := 0
			for _, g := range groups {
				found += len(g.Titles)
				if !g.Like.Element.IsHeading() || g.Headings != 3 || !slices.Equal(g.Types, []string{"H2"}) || g.Size != 14 || !g.Bold || g.Font != "Helvetica-Bold" {
					t.Errorf("evidence %+v", g)
				}
			}
			if found != tt.want || compared != tt.compared || len(groups) > 1 {
				t.Errorf("found %d in %d groups, compared %t", found, len(groups), compared)
			}
			// There is no question about what is reported.
			questions, _, err := doc.HeadingLike(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			for _, q := range questions {
				for _, g := range groups {
					if slices.ContainsFunc(g.Titles, func(p PlacedElement) bool { return p.Element == q.Element }) {
						t.Error("asks about a paragraph that is reported")
					}
				}
			}
		})
	}
}

// A paragraph is compared with the last heading before it, or else with the first one. The
// lines are 20 apart from 780 down.
func TestUntaggedTitlesLike(t *testing.T) {
	list := slices.Insert(sections(), 4, title("P", "Next steps"))
	groups, _, err := openGeoDoc(t, styledPDF(list, "")).UntaggedTitles(t.Context())
	if err != nil || len(groups) != 1 || math.Round((780-groups[0].Like.Box.Y0)/20) != 2 {
		t.Errorf("%+v, %v", groups, err)
	}
	list = slices.Insert(sections(), 0, title("P", "1 Next steps"))
	groups, _, err = openGeoDoc(t, styledPDF(list, "")).UntaggedTitles(t.Context())
	if err != nil || len(groups) != 1 || math.Round((780-groups[0].Like.Box.Y0)/20) != 1 {
		t.Errorf("%+v, %v", groups, err)
	}
}

func TestHeadingTextsSections(t *testing.T) {
	for _, tt := range []struct{ name, headings, want string }{
		// For each heading, the number of its section and of the one before it.
		{"sections", "H1 1 One|H2 1.1 Two|H2 1.2 Two|H1 2 One|H2 2.1 Two", "- -|1 -|1 1.1|- 1|2 -"},
		{"three parts", "H1 1 One|H2 1.1 Two|H3 1.1.1 Three|H2 1.2 Two", "- -|1 -|1.1 -|1 1.1"},
		{"no number between", "H1 1 One|H2 More|H2 1.1 Two", "- -|- -|1 -"},
		{"other marks", "H1 1. One|H2 1.1. Two|H2 1.2\\) Two", "- -|1. -|1. 1.1."},
		{"section signs", "H1 § 1 One|H1 § 2 Two", "- -|- §"},
		{"one is left out", "H1 1 One|H2 1.1 Two|H2 1.3 Two", "- -|1 -|1 -"},
		{"a section is left out", "H1 1 One|H2 2.1 Two", "- -|- -"},
		{"the first ones are left out", "H1 1 One|H2 1.4 Two|H2 1.5 Two", "- -|- -|- 1.4"},
		{"begins again", "H1 1 One|H2 1.1 Two|H1 1 One|H2 1.1 Two", "- -|1 -|- -|1 -"},
		{"generic", "H 1 One|H 1.1 Two", "- -|- -"},
		{"no title behind it", "H1 1 One|H2 1.1 25", "- -|- -"},
		{"one without a look", "H1 1 One|T H2 1.1 Two|H2 1.2 Two", "- -|- -"},
		{"one that cannot be read", "H1 1 One|X H2 1.1 Two|H2 1.2 Two", "- -|?|- -"},
	} {
		var list []styled
		for h := range strings.SplitSeq(tt.headings, "|") {
			s := styled{font: "B", size: 14}
			if rest, ok := strings.CutPrefix(h, "X "); ok {
				s.font, h = "X", rest
			}
			if rest, ok := strings.CutPrefix(h, "T "); ok {
				s.before, s.after, h = "3 Tr", "0 Tr", rest
			}
			s.tag, s.text, _ = strings.Cut(h, " ")
			s.text = strings.ReplaceAll(s.text, "§", "\\247")
			list = append(list, s)
		}
		texts, err := openGeoDoc(t, styledPDF(list, "")).HeadingTexts(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		number := func(h *HeadingText) string {
			if h == nil {
				return "-"
			}
			text, _, _ := strings.Cut(list[slices.Index(texts, h)].text, " ")
			return strings.ReplaceAll(text, "\\247", "§")
		}
		var got []string
		for _, h := range texts {
			if !h.Known {
				got = append(got, "?")
				continue
			}
			got = append(got, number(h.Section)+" "+number(h.Previous))
		}
		if s := strings.Join(got, "|"); s != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, s, tt.want)
		}
	}
}

// Headings with consecutive numbers are only alike when they look the same.
func TestHeadingTextsPreviousLook(t *testing.T) {
	small := title("H2", "2 Two")
	small.size = 12
	texts, err := openGeoDoc(t, styledPDF([]styled{title("H1", "1 One"), small}, "")).HeadingTexts(t.Context())
	if err != nil || len(texts) != 2 || texts[1].Previous != nil {
		t.Errorf("%+v, %v", texts, err)
	}
}

func TestHeadingTextsRunning(t *testing.T) {
	const page, words = 595, "The office is open on all weekdays from nine to four"
	long := strings.TrimSpace(strings.Repeat("the office is open on weekdays and ", 6)) // 174 letters
	middle := long[:140]                                                                // 116 letters
	for _, tt := range []struct {
		name    string
		heading styled
		want    string
	}{
		{"title", title("H2", "Opening hours"), ""},
		{"long title", title("H2", long), ""},
		{"long sentence", title("H2", long+"."), "running"},
		{"long question", title("H2", long+"?"), ""},
		{"long note in brackets", title("H2", "Opening hours \\("+long+".\\)"), ""},
		{"sentence inside", title("H2", words+". "+long), "running"},
		{"middle length, own look", title("H2", middle+"."), ""},
		{"middle length, look of the text", styled{text: middle + ".", size: 11, tag: "H2"}, "running"},
		{"short sentence", styled{text: runningText, size: 11, tag: "H2"}, ""},
		{"replacement text", styled{text: long + ".", size: 11, tag: "H2", entries: "/ActualText (Hours)"}, ""},
		{"alternative text", styled{text: long + ".", size: 11, tag: "H2", entries: "/Alt (Hours)"}, ""},
		{"empty", title("H2", " "), "none"},

		{"page number", styled{text: "1", size: 9, tag: "H2", y: 30}, "page"},
		{"page number at the top", styled{text: "- 1", size: 9, tag: "H2", y: 800}, "page"},
		{"of all pages", styled{text: "Page 1 of 2", size: 9, tag: "H2", y: 30}, "page"},
		{"of other pages", styled{text: "Page 1 of 3", size: 9, tag: "H2", y: 30}, ""},
		{"another number", styled{text: "2", size: 9, tag: "H2", y: 30}, ""},
		{"with a word", styled{text: "Part 1", size: 9, tag: "H2", y: 30}, ""},
		{"a word after it", styled{text: "1.2 Hours", size: 9, tag: "H2", y: 30}, ""},
		{"with a full stop", styled{text: "1.", size: 9, tag: "H2", y: 30}, ""},
		{"in the middle", styled{text: "1", size: 9, tag: "H2", y: 400}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			list := []styled{body(runningText), body(runningText), tt.heading, {text: runningText, size: 11, page: 1}}
			texts, err := openGeoDoc(t, styledPDF(list, "")).HeadingTexts(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			got := "none"
			if len(texts) > 0 {
				got = ""
				if texts[0].Running {
					got += "running"
				}
				if texts[0].PageNumber {
					got += "page"
				}
				if !texts[0].Known || texts[0].Page != 1 || texts[0].Box == nil || texts[0].Box.X0 > page {
					t.Errorf("place %+v", texts[0])
				}
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSectionNumber(t *testing.T) {
	for text, want := range map[string]string{
		"2 Scope": "[2]", "2. Scope": "[2]", "2.1 Scope": "[2 1]", "2.1. Scope": "[2 1]", "2.1.10) Scope": "[2 1 10]", "§ 3 Scope": "[3]", "§3 Scope": "[3]",
		"Scope": "[]", "": "[]", "2": "[]", "2 ": "[]", "2.Scope": "[]", "2024 Scope": "[]", "2.100 Scope": "[]", "2 000 members": "[]", "2 - 3 days": "[]", "2,5 days": "[]", "§ Scope": "[]", "A.1 Scope": "[]",
	} {
		if got := fmt.Sprint(sectionNumber([]rune(text))); got != want {
			t.Errorf("%q: got %s, want %s", text, got, want)
		}
	}
}

func TestTextColor(t *testing.T) {
	color := func(operators string) uint32 {
		h := title("H1", "One")
		h.before = operators
		texts, err := openGeoDoc(t, styledPDF([]styled{h}, "")).HeadingTexts(t.Context())
		if err != nil || len(texts) != 1 || !texts[0].Known {
			t.Fatalf("%s: %+v, %v", operators, texts, err)
		}
		return texts[0].look.color
	}
	for _, black := range []string{"", "0 g", "0 0 0 rg", "0 0 0 1 k", "0 0 0 RG", "1 0 0 RG", "1 g /Cs1 cs", "q 1 0 0 rg Q"} {
		if c := color(black); c != 0 {
			t.Errorf("%q: got %x", black, c)
		}
	}
	seen := map[uint32]string{0: "black"}
	for _, operators := range []string{
		"1 g", ".5 g", "1 0 0 rg", "0 0 1 rg", "0 0 0 0 k", "/Cs1 cs 0 sc", "/Cs1 cs 1 scn", "/Cs2 cs 1 scn",
		"/Pattern cs /P1 scn", "/Pattern cs /P2 scn", "/DeviceN cs 0 0 0 0 0 0 0 1 scn",
	} {
		c := color(operators)
		if other, ok := seen[c]; ok {
			t.Errorf("%q is the same as %q", operators, other)
		}
		seen[c] = operators
	}
	if color("1 0 0 rg") != color("2 -1 0 rg") {
		t.Error("values outside the range differ from those at its end")
	}
}

func TestUntaggedTitlesStops(t *testing.T) {
	doc := openGeoDoc(t, styledPDF(sections(), ""))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := doc.UntaggedTitles(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("titles: %v", err)
	}
	if _, err := doc.HeadingTexts(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("texts: %v", err)
	}
	if _, compared, err := doc.UntaggedTitles(t.Context()); err != nil || !compared {
		t.Errorf("after a stop: %t, %v", compared, err)
	}
}

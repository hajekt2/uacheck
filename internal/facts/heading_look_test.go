package facts

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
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
		{"replacement text", after(change(func(s *styled) { s.entries = "/ActualText (Other)" })), 0, true},
		{"font not known", after(change(func(s *styled) { s.font = "X" })), 0, true},

		{"first of all", first(text(next), body(runningText)), 0, true},
		{"no running text after it", after(text(next), body("Bring these things with you:")), 0, true},
		{"the text is far below", after(change(func(s *styled) { s.y = 640 }), styled{text: runningText, size: 11, y: 590}), 0, true},
		{"the text is above, in the next column", after(change(func(s *styled) { s.y = 300 }), styled{text: runningText, size: 11, y: 600}), 0, true},
		{"the text is on the next page", append(sections(), text(next), styled{text: runningText, size: 11, page: 1, y: 640}), 0, true},
		{"a date", after(text("From 1 August 2026")), 0, true},
		{"an amount", after(text("20 USD per month")), 0, true},
		{"a number that no heading has", after(text("4. Next steps")), 0, true},
		{"a number as a heading has", after(title("H2", "3. Who else can help"), body(runningText), text("4. Next steps")), 1, true},
		{"nothing after it", append(sections(), text(next)), 0, true},
		{"a few words after it", append(sections(), text(next), body("Five years"), body(runningText)), 0, true},
		{"a heading after it", first(text(next)), 0, true},
		{"after a heading", after(change(func(s *styled) { s.tag, s.size = "H3", 15 }), text(next)), 0, true},
		{"after a short line", after(body("Excess"), text(next)), 0, true},
		{"after a line that looks the same", after(text("Our terms"), text(next)), 0, true},
		{"a text that repeats", after(text(next), body(runningText), text(next)), 0, true},
		{"text of a heading", after(text("How to pay")), 0, true},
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
				if !g.Like.Element.IsHeading() || g.Headings < 3 || !slices.Equal(g.Types, []string{"H2"}) || g.Size != 14 || !g.Bold || g.Font != "Helvetica-Bold" {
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
	list := slices.Insert(sections(), 4, title("P", "Next steps"), body(runningText))
	groups, _, err := openGeoDoc(t, styledPDF(list, "")).UntaggedTitles(t.Context())
	if err != nil || len(groups) != 1 || math.Round((780-groups[0].Like.Box.Y0)/20) != 2 {
		t.Errorf("%+v, %v", groups, err)
	}
	list = slices.Insert(sections(), 0, body(runningText), title("P", "Next steps"), body(runningText))
	groups, _, err = openGeoDoc(t, styledPDF(list, "")).UntaggedTitles(t.Context())
	if err != nil || len(groups) != 1 || math.Round((780-groups[0].Like.Box.Y0)/20) != 3 {
		t.Errorf("%+v, %v", groups, err)
	}
}

func TestHeadingTextsSections(t *testing.T) {
	for _, tt := range []struct{ name, headings, want string }{
		// For each heading, the number of its section.
		{"sections", "H1 1 One|H2 1.1 Two|H2 1.2 Two|H1 2 One|H2 2.1 Two", "-|1|1|-|-"},
		{"three parts", "H1 1 One|H2 1.1 Two|H3 1.1.1 Three|H3 1.1.2 Three|H2 1.2 Two|H1 2 One", "-|1|1.1|1.1|1|-"},
		{"one section only", "H1 1 One|H1 1.1 Two|H1 1.2 Two", "-|-|-"},
		{"a single number with a dot", "H2 1 One|H2 2 One|H2 2.1 Two", "-|-|-"},
		{"as many of each level", "H1 1 One|H2 2 One|H2 2.1 Two|H2 2.2 Two", "-|-|-|-"},
		{"the section is the wrong one", "H1 1 One|H3 2 One|H2 2.1 Two|H2 2.2 Two|H1 3 One", "-|-|-|-|-"},
		{"all parts are too high", "H2 1 One|H1 1.1 Two|H1 1.2 Two|H2 2 One", "-|1|1|-"},
		{"no number between, lower", "H1 1 One|H3 More|H2 1.1 Two|H2 1.2 Two|H1 2 One", "-|-|1|1|-"},
		{"no number between, not lower", "H1 1 One|H1 More|H2 1.1 Two|H2 1.2 Two|H1 2 One", "-|-|-|-|-"},
		{"other marks", "H1 1. One|H2 1.1. Two|H2 1.2\\) Two|H1 2. One", "-|1.|1.|-"},
		{"section signs", "H1 § 1 One|H1 § 1.1 Two|H1 § 1.2 Two|H1 § 2 Two", "-|§|§|-"},
		{"one is left out", "H1 1 One|H2 1.1 Two|H2 1.3 Two|H2 1.4 Two|H1 2 One", "-|-|1|1|-"},
		{"a section is left out", "H1 1 One|H1 2 One|H2 3.1 Two|H2 3.2 Two", "-|-|-|-"},
		{"the first ones are left out", "H1 1 One|H2 1.4 Two|H2 1.5 Two|H1 2 One", "-|-|-|-"},
		{"generic", "H 1 One|H 1.1 Two|H 1.2 Two|H 2 One", "-|-|-|-"},
		{"no title behind it", "H1 1 One|H2 1.1 25|H2 1.2 25|H1 2 One", "-|-|-|-"},
		{"clauses", "H1 1 One|H1 1.1 You have to pay.|H1 1.2 We have to answer.|H1 2 One", "-|-|-|-"},
		{"contents", "H1 1 One ....... 1|H1 1.1 Two ....... 1|H1 1.2 Two ....... 1|H1 2 One ....... 2|H1 1 One", "-"},
		{"one without a look", "H1 1 One|T H2 1.1 Two|H2 1.2 Two|H2 1.3 Two|H1 2 One", "-|-|-|-"},
		{"one that cannot be read", "H1 1 One|X H2 1.1 Two|H2 1.2 Two|H2 1.3 Two|H1 2 One", "-|?|-|-|-"},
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
		doc := openGeoDoc(t, styledPDF(list, ""))
		texts, err := doc.HeadingTexts(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		numbers := map[*Element]string{}
		for i, e := range headingsOf(t, doc) {
			numbers[e] = list[i].text
		}
		number := func(h *HeadingText) string {
			if h == nil {
				return "-"
			}
			text, _, _ := strings.Cut(numbers[h.Element], " ")
			return strings.ReplaceAll(text, "\\247", "§")
		}
		var got []string
		for _, h := range texts {
			if !h.Known {
				got = append(got, "?")
				continue
			}
			got = append(got, number(h.Section))
		}
		if s := strings.Join(got, "|"); s != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, s, tt.want)
		}
	}
}

func headingsOf(t *testing.T, doc *Document) (list []*Element) {
	t.Helper()
	tree, err := doc.Tree(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range tree.Elements {
		if e.IsHeading() {
			list = append(list, e)
		}
	}
	return list
}

func TestHeadingTextsRunning(t *testing.T) {
	long := strings.TrimSpace(strings.Repeat("the office is open on weekdays and ", 4)) // 116 letters
	inBody := func(text string) styled { return styled{text: text, size: 11, tag: "H2"} }
	for _, tt := range []struct {
		name    string
		heading styled
		want    bool
	}{
		{"title", title("H2", "Opening hours"), false},
		{"a sentence in the look of the text", inBody(long + "."), true},
		{"a question in it", inBody(long + "?"), false},
		{"a sentence inside", inBody("We are here. " + long), true},
		{"no sentence", inBody(long), false},
		{"a short sentence", inBody(runningText), false},
		{"a look of its own", title("H2", long+"."), false},
		{"replacement text", styled{text: long + ".", size: 11, tag: "H2", entries: "/ActualText (Hours)"}, false},
		{"alternative text", styled{text: long + ".", size: 11, tag: "H2", entries: "/Alt (Hours)"}, false},
	} {
		list := []styled{body(runningText), body(runningText), tt.heading}
		texts, err := openGeoDoc(t, styledPDF(list, "")).HeadingTexts(t.Context())
		if err != nil || len(texts) != 1 {
			t.Fatalf("%s: %+v, %v", tt.name, texts, err)
		}
		if h := texts[0]; h.Running != tt.want || !h.Known || h.Page != 1 || h.Box == nil {
			t.Errorf("%s: %+v", tt.name, h)
		}
	}
	texts, err := openGeoDoc(t, styledPDF([]styled{title("H2", " ")}, "")).HeadingTexts(t.Context())
	if err != nil || len(texts) != 0 {
		t.Errorf("empty: %+v, %v", texts, err)
	}
}

func TestSectionNumber(t *testing.T) {
	for text, want := range map[string]string{
		"2 Scope": "[2]", "2. Scope": "[2]", "2.1 Scope": "[2 1]", "2.1. Scope": "[2 1]", "2.1.10) Scope": "[2 1 10]", "§ 3 Scope": "[3]", "§3 Scope": "[3]",
		"Scope": "[]", "": "[]", "2": "[]", "2 ": "[]", "2.Scope": "[]", "2024 Scope": "[]", "2.100 Scope": "[]", "2 000 members": "[]", "2 - 3 days": "[]", "2,5 days": "[]", "§ Scope": "[]", "A.1 Scope": "[]",
	} {
		if got := fmt.Sprint(sectionNumber(text)); got != want {
			t.Errorf("%q: got %s, want %s", text, got, want)
		}
	}
}

func TestTextColor(t *testing.T) {
	color := func(operators string) uint32 {
		h := title("H1", "One")
		h.before = operators
		p, err := openGeoDoc(t, styledPDF([]styled{h}, "")).readParagraphs(t.Context())
		if err != nil || len(p.blocks) != 1 || !p.blocks[0].known {
			t.Fatalf("%s: %+v, %v", operators, p, err)
		}
		l, _ := p.blocks[0].look()
		return l.color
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
	// It also stops when there is nothing left to read.
	if _, err := doc.HeadingTexts(t.Context()); err != nil {
		t.Error(err)
	}
	if _, err := doc.HeadingTexts(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("texts that are known: %v", err)
	}
}

// A heading says nothing new about the paragraphs around it, so it changes no question.
func TestHeadingLikeBeforeQuestionHeading(t *testing.T) {
	bold := func(text string) styled { return styled{text: text, font: "B", size: 11} }
	list := []styled{bold("Closing costs"), body(runningText), bold("Further help"), title("H2", "How can I ask for additional information?")}
	if n := len(headingLike(t, styledPDF(list, ""))); n != 1 {
		t.Errorf("%d questions, want 1", n)
	}
}

// A paragraph with the same content as a heading keeps its question.
func TestHeadingLikeSharedWithHeading(t *testing.T) {
	const content = "/P << /MCID 0 >> BDC BT /F 9 Tf 20 180 Td (" + runningText + ") Tj ET EMC " +
		"/P << /MCID 1 >> BDC BT /F 14 Tf 20 150 Td (Opening hours) Tj ET EMC " +
		"/P << /MCID 2 >> BDC BT /F 9 Tf 20 120 Td (" + runningText + ") Tj ET EMC"
	kid := func(tag string, mcid int) string { return fmt.Sprintf("<< /S /%s /Pg 5 0 R /K %d >> ", tag, mcid) }
	for _, heading := range []string{"", kid("H1", 1)} {
		data := pdftest.Tagged("/K ["+kid("P", 0)+heading+kid("P", 1)+kid("P", 2)+"]", []string{content})
		if n := len(headingLike(t, data)); n != 1 {
			t.Errorf("%q: %d questions, want 1", heading, n)
		}
	}
}

func TestHeadingOverTwoPages(t *testing.T) {
	data := pdftest.Tagged("/K << /S /H1 /Pg 5 0 R /K [0 << /Type /MCR /Pg 7 0 R /MCID 0 >>] >>", []string{
		"/H1 << /MCID 0 >> BDC BT /F 7 Tf 15 182 Td (These terms apply) Tj ET EMC",
		"/H1 << /MCID 0 >> BDC BT /F 7 Tf 15 182 Td (to customers) Tj 0 -10 Td (of the bank) Tj ET EMC",
	})
	texts, err := openGeoDoc(t, data).HeadingTexts(t.Context())
	if err != nil || len(texts) != 1 || texts[0].Page != 1 || texts[0].Lines != 3 || texts[0].Box != nil {
		t.Errorf("%+v, %v", texts, err)
	}
}

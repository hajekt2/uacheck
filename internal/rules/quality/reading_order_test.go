package quality_test

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules/quality"
)

// The font is the first object that pdftest.Document gets.
const orderFonts = "/Font << /F 8 0 R >>"

func orderPDF(pages []pdftest.Page, tags []pdftest.Element) []byte {
	return pdftest.Document(pages, tags, plainHelvetica)
}

// put paints a line of text at a place of the page, which is 300 by 400, as marked content.
func put(mcid, x, y int, text string) string {
	return marked(mcid, fmt.Sprintf("BT /F 10 Tf %d %d Td (%s) Tj ET", x, y, text))
}

func marked(mcid int, operators string) string {
	return fmt.Sprintf("/Span << /MCID %d >> BDC %s EMC ", mcid, operators)
}

func tag(role string, content ...int) pdftest.Element {
	return pdftest.Element{Role: role, Content: content}
}

func group(role string, kids ...pdftest.Element) pdftest.Element {
	return pdftest.Element{Role: role, Kids: kids}
}

// says writes the findings in short: the code, the place and the box of each.
func says(res rule.Result) string {
	var list []string
	for _, f := range res.Findings {
		place := f.Location.StructPath
		if place == "" {
			place = string(f.Location.On)
		}
		if f.Location.Page > 1 {
			place += fmt.Sprintf(" page %d", f.Location.Page)
		}
		list = append(list, f.Code+" "+place)
	}
	return strings.TrimSpace(string(res.Outcome) + " " + strings.Join(list, ", "))
}

type orderTest struct {
	name    string
	content string
	entries string // of the page
	tags    []pdftest.Element
	want    string
}

func (tt orderTest) run(t *testing.T, check func(context.Context, *facts.Document) (rule.Result, error)) rule.Result {
	t.Helper()
	page := pdftest.Page{Entries: tt.entries, Resources: orderFonts, Content: tt.content}
	res := runQualityRule(t, check, orderPDF([]pdftest.Page{page}, []pdftest.Element{group("Document", tt.tags...)}))
	if got := says(res); got != tt.want {
		t.Errorf("%s: got %s, want %s", tt.name, got, tt.want)
	}
	return res
}

func TestBlocksReadTopDown(t *testing.T) {
	three := put(0, 20, 300, "First paragraph of the text") + put(1, 20, 250, "Second paragraph of the text") + put(2, 20, 200, "Third paragraph of the text")
	for _, tt := range []orderTest{
		{name: "in order", content: three, tags: []pdftest.Element{tag("P", 0), tag("P", 1), tag("P", 2)}, want: "pass"},
		{name: "two swapped", content: three, tags: []pdftest.Element{tag("P", 1), tag("P", 0), tag("P", 2)}, want: "warn read-too-early /Document[1]/P[1]"},
		{name: "painted in another order", content: put(1, 20, 250, "Second paragraph") + put(0, 20, 300, "First paragraph"), tags: []pdftest.Element{tag("P", 0), tag("P", 1)}, want: "pass"},
		{name: "last one read first", content: three, tags: []pdftest.Element{tag("P", 2), tag("H1", 0), tag("P", 1)}, want: "warn read-too-early /Document[1]/P[1]"},
		{name: "first one read last", content: three, tags: []pdftest.Element{tag("P", 1), tag("P", 2), tag("H1", 0)}, want: "warn read-too-late /Document[1]/H1[1]"},
		{name: "content of two elements exchanged", content: three, tags: []pdftest.Element{tag("H1", 1), tag("P", 0), tag("P", 2)}, want: "warn read-too-early /Document[1]/H1[1]"},
		{name: "in different groups", content: three, tags: []pdftest.Element{group("Sect", tag("P", 1), tag("P", 2)), group("Sect", tag("P", 0))}, want: "warn read-too-late /Document[1]/Sect[2]/P[1]"},
		{name: "two places", content: three + put(3, 20, 150, "Fourth paragraph") + put(4, 20, 100, "Fifth paragraph"),
			tags: []pdftest.Element{tag("P", 1), tag("P", 0), tag("P", 2), tag("P", 4), tag("P", 3)}, want: "warn read-too-early /Document[1]/P[1], read-too-early /Document[1]/P[4]"},
		{name: "list items", content: three, tags: []pdftest.Element{group("L", group("LI", tag("LBody", 1)), group("LI", tag("LBody", 0)), group("LI", tag("LBody", 2)))}, want: "warn read-too-early /Document[1]/L[1]/LI[1]"},
		{name: "a table before the text above it", content: three, tags: []pdftest.Element{group("Table", group("TR", tag("TD", 1)), group("TR", tag("TD", 2))), tag("P", 0)},
			want: "warn read-too-early /Document[1]/Table[1]"},

		// Silent on purpose.
		{name: "columns", content: put(0, 20, 300, "Left one") + put(1, 20, 200, "Left two") + put(2, 160, 300, "Right one") + put(3, 160, 200, "Right two"),
			tags: []pdftest.Element{tag("P", 0), tag("P", 1), tag("P", 2), tag("P", 3)}, want: "pass"},
		{name: "a paragraph over two columns", content: put(0, 20, 200, "Ends in the") + put(1, 160, 250, "next column") + put(2, 20, 300, "Set apart"),
			tags: []pdftest.Element{tag("P", 0, 1), tag("P", 2)}, want: "not_applicable"},
		{name: "sidebar read first", content: put(0, 220, 100, "Side text") + put(1, 20, 300, "The text beside it"), tags: []pdftest.Element{tag("P", 0), tag("P", 1)}, want: "pass"},
		{name: "table read by column", content: three, tags: []pdftest.Element{group("Table", group("TR", tag("TD", 1), tag("TD", 0)), group("TR", tag("TD", 2)))}, want: "not_applicable"},
		{name: "footer read first", content: put(0, 20, 30, "Page one of two") + put(1, 20, 300, "First paragraph") + put(2, 20, 200, "Second paragraph"),
			tags: []pdftest.Element{tag("P", 0), tag("P", 1), tag("P", 2)}, want: "pass"},
		{name: "header read last", content: put(0, 20, 380, "Name of the text") + put(1, 20, 300, "First paragraph") + put(2, 20, 200, "Second paragraph"),
			tags: []pdftest.Element{tag("P", 1), tag("P", 2), tag("P", 0)}, want: "pass"},
		{name: "note at its mark", content: put(0, 20, 300, "Text with a note") + put(1, 20, 70, "The note") + put(2, 20, 200, "Next text"),
			tags: []pdftest.Element{tag("P", 0), tag("Note", 1), tag("P", 2)}, want: "pass"},
		{name: "caption above a figure", content: put(0, 20, 300, "The caption") + marked(1, "20 200 80 80 re f") + put(2, 20, 150, "Next text") + put(3, 20, 100, "Last text"),
			tags: []pdftest.Element{tag("Figure", 1), tag("Caption", 0), tag("P", 2), tag("P", 3)}, want: "pass"},
		{name: "caption read after its figure", content: put(0, 20, 300, "The caption") + marked(1, "20 200 80 80 re f"), tags: []pdftest.Element{tag("Figure", 1), tag("Caption", 0)}, want: "not_applicable"},
		{name: "form", content: three, tags: []pdftest.Element{tag("P", 1), tag("Form", 0), tag("P", 2)}, want: "pass"},
		{name: "one line", content: put(0, 20, 300, "Text") + put(1, 60, 303, "raised"), tags: []pdftest.Element{tag("P", 0), tag("P", 1)}, want: "pass"},
		{name: "only a sign", content: put(0, 20, 200, "Text of the block") + put(1, 20, 300, "1."), tags: []pdftest.Element{tag("P", 0), tag("P", 1)}, want: "not_applicable"},
		{name: "turned text", content: marked(0, "BT /F 10 Tf 0 1 -1 0 40 200 Tm (Turned text) Tj ET") + put(1, 20, 350, "Text above it"), tags: []pdftest.Element{tag("P", 0), tag("P", 1)}, want: "not_applicable"},
		{name: "invisible text", content: marked(0, "BT 3 Tr /F 10 Tf 20 200 Td (Not shown) Tj ET") + put(1, 20, 300, "Text above it"), tags: []pdftest.Element{tag("P", 0), tag("P", 1)}, want: "not_applicable"},
		{name: "page shown turned", content: three, entries: "/Rotate 90", tags: []pdftest.Element{tag("P", 1), tag("P", 0)}, want: "not_applicable"},
		{name: "private", content: three, tags: []pdftest.Element{tag("P", 1), group("Private", tag("P", 0)), tag("P", 2)}, want: "pass"},

		{name: "an item with a paragraph above its label", content: three, tags: []pdftest.Element{group("L", group("LI", tag("Lbl", 1), group("LBody", tag("P", 0))))}, want: "warn read-too-early /Document[1]/L[1]/LI[1]"},
		{name: "replaced as a whole", content: three, tags: []pdftest.Element{{Role: "Div", Entries: "/ActualText (All of it)", Kids: []pdftest.Element{tag("P", 1), tag("P", 0)}}}, want: "not_applicable"},
		{name: "replaced on its own", content: three, tags: []pdftest.Element{{Role: "P", Entries: "/ActualText (Second)", Content: []int{1}}, tag("P", 0)}, want: "warn read-too-early /Document[1]/P[1]"},
		{name: "outside the visible page", content: put(0, 200, 300, "Upper text") + put(1, 200, 200, "Lower text"), entries: "/CropBox [0 0 150 400]", tags: []pdftest.Element{tag("P", 1), tag("P", 0)}, want: "not_applicable"},
		{name: "a reference to nothing", content: three, tags: []pdftest.Element{tag("P", 0), tag("P", 9), tag("P", 2)}, want: "not_applicable"},
		{name: "a reference to nothing between", content: three, tags: []pdftest.Element{tag("P", 1), tag("P", 9), tag("P", 0)}, want: "not_applicable"},

		{name: "nothing painted", content: marked(0, ""), tags: []pdftest.Element{tag("P", 0)}, want: "not_applicable"},
		{name: "damaged content", content: three + "EMC EMC", tags: []pdftest.Element{tag("P", 1), tag("P", 0)}, want: "undecided page-content-unreadable page"},
	} {
		res := tt.run(t, quality.BlocksReadTopDown)
		for _, f := range res.Findings {
			if f.Outcome == rule.OutcomeWarn && (f.Location.Page != 1 || f.Location.BBox == nil || !strings.HasSuffix(f.Message, "Check the order.")) {
				t.Errorf("%s: %+v", tt.name, f)
			}
		}
	}
}

// A finding says what is out of order with what. It names no place to move to: the block may
// be right where it is, and in a list or a group there may be no such place.
func TestBlocksReadTopDownSaysWhatIsOutOfOrder(t *testing.T) {
	content := put(0, 20, 300, "First text") + put(1, 20, 250, "Second text") + put(2, 20, 200, "Third text") + put(3, 20, 150, "Fourth text")
	for _, tt := range []struct {
		tags    []pdftest.Element
		message string
		blocks  int
	}{
		{[]pdftest.Element{tag("P", 3), tag("P", 0), tag("P", 1), tag("P", 2)},
			"This P is read too early: it stands below the 3 text blocks read just after it, in the same column. Check the order.", 3},
		{[]pdftest.Element{tag("P", 1), tag("P", 2), tag("H1", 0)},
			"This H1 is read too late: it stands above the 2 text blocks read just before it, in the same column. Check the order.", 2},
		{[]pdftest.Element{group("L", group("LI", group("LBody", tag("P", 1)))), tag("P", 0)},
			"This P is read too early: it stands below the P read just after it, in the same column. Check the order.", 1},
		{[]pdftest.Element{group("L", group("LI", tag("LBody", 2)), group("LI", group("LBody", tag("P", 1)))), tag("H2", 0)},
			"This LI is read too early: it stands below the 2 text blocks read just after it, in the same column. Check the order.", 2},
		{[]pdftest.Element{group("Sect", tag("P", 0), tag("P", 2)), group("Div", tag("P", 1))}, // such as a box between two paragraphs
			"This P is read too early: it stands below the P read just after it, in the same column. Check the order.", 1},
	} {
		page := pdftest.Page{Resources: orderFonts, Content: content}
		res := runQualityRule(t, quality.BlocksReadTopDown, orderPDF([]pdftest.Page{page}, tt.tags))
		if len(res.Findings) != 1 || res.Findings[0].Message != tt.message || !maps.Equal(res.Findings[0].Facts, map[string]any{"text_blocks": tt.blocks}) {
			t.Errorf("want %s, got %+v", tt.message, res.Findings)
		}
	}
}

// Text that a clipping path hides, or may hide, has no place to compare.
func TestReadingOrderOfClippedText(t *testing.T) {
	const undecided = "undecided text-clipped page"
	upper, lower := put(0, 20, 300, "Upper text"), put(1, 20, 200, "Lower text")
	for _, tt := range []struct{ name, before, want string }{
		{"no path", "", "warn"},
		{"rectangle around it", "15 290 100 30 re W n", "warn"},
		{"around it, even-odd", "15 290 100 30 re W* n", "warn"},
		{"around it, turned a quarter", "q 0 1 -1 0 0 0 cm 290 -115 30 100 re W n 0 -1 1 0 0 0 cm", "warn"},
		{"painted, not a clipping path", "0 0 1 1 re f", "warn"},
		{"a path without W", "0 0 1 1 re n", "warn"},
		{"rectangle elsewhere", "0 0 1 1 re W n", undecided},
		{"rectangle elsewhere, painted too", "0 0 1 1 re W f", undecided},
		{"a thin part of it", "15 303 100 1 re W n", undecided},
		{"two rectangles that share nothing", "15 290 100 30 re W n 0 0 10 10 re W n", undecided},
		{"two rectangles in one path", "15 290 100 30 re 15 290 100 30 re W* n", undecided},
		{"lines that are not joined", "15 290 m 115 290 l 115 320 m 15 320 l W n", undecided},
		{"curve", "15 290 m 15 390 115 390 115 290 c h W n", undecided},
		{"empty path", "W n", undecided},
		{"slanted", "1 0 .5 1 0 0 cm -500 0 1000 400 re W n 1 0 -.5 1 0 0 cm", undecided},
		{"text as the path", "BT 7 Tr /F 10 Tf 20 100 Td (X) Tj 0 Tr ET", undecided},
	} {
		content := "q " + tt.before + " " + upper + " Q " + lower
		if strings.HasPrefix(tt.before, "q ") {
			content = tt.before + " " + upper + " Q " + lower
		}
		page := pdftest.Page{Resources: orderFonts, Content: content}
		for _, check := range []struct {
			does func(context.Context, *facts.Document) (rule.Result, error)
			tags []pdftest.Element
		}{{quality.BlocksReadTopDown, []pdftest.Element{tag("P", 1), tag("P", 0)}}, {quality.LinesReadTopDown, []pdftest.Element{tag("P", 1, 0)}}} {
			res := runQualityRule(t, check.does, orderPDF([]pdftest.Page{page}, check.tags))
			if got := says(res); !strings.HasPrefix(got, tt.want) || res.Counts.Passed != 0 {
				t.Errorf("%s: %s got %s, want %s", tt.name, res.RuleID, got, tt.want)
			}
		}
	}
}

// The box of a form cuts off what is painted outside of it.
func TestReadingOrderInAForm(t *testing.T) {
	for bbox, want := range map[string]string{"/BBox [0 0 300 400]": "warn", "/BBox [0 0 300 250]": "undecided", "": "undecided"} {
		form := pdftest.Stream("/Type /XObject /Subtype /Form "+bbox+" /Resources << "+orderFonts+" >>", "BT /F 10 Tf 20 300 Td (Upper text) Tj ET")
		page := pdftest.Page{Resources: orderFonts + " /XObject << /X 9 0 R >>", Content: marked(0, "/X Do") + put(1, 20, 200, "Lower text")}
		res := runQualityRule(t, quality.BlocksReadTopDown, pdftest.Document([]pdftest.Page{page}, []pdftest.Element{tag("P", 1), tag("P", 0)}, plainHelvetica, form))
		if string(res.Outcome) != want {
			t.Errorf("%q: got %s, want %s", bbox, says(res), want)
		}
	}
}

// What is on a page that is not known may be read anywhere, so there is no pass.
func TestReadingOrderWithAnUnknownPage(t *testing.T) {
	page := pdftest.Page{Resources: orderFonts, Content: put(0, 20, 300, "Upper text") + put(1, 20, 200, "Lower text") + put(2, 20, 100, "Last text")}
	lost := pdftest.Element{Role: "P", Entries: "/K [<< /Type /MCR /Pg 8 0 R /MCID 2 >>]"} // that is the font
	both := pdftest.Element{Role: "P", Content: []int{0, 1}}
	for _, check := range []func(context.Context, *facts.Document) (rule.Result, error){quality.BlocksReadTopDown, quality.LinesReadTopDown} {
		for _, tags := range [][]pdftest.Element{{tag("P", 0), tag("P", 1), lost}, {both, lost}, {lost}} {
			res := runQualityRule(t, check, orderPDF([]pdftest.Page{page}, tags))
			if got := says(res); got != "undecided page-unknown document" {
				t.Errorf("%s: %s", res.RuleID, got)
			}
		}
	}
}

// Two elements go through all pages, and each page has a finding about one of them. Locating a
// finding must not take longer when the elements have more content.
func TestReadingOrderOfElementsOnManyPages(t *testing.T) {
	few, many := locateTime(t, 1_000), locateTime(t, 8_000)
	t.Log(few, many)
	// The times are about the same, and eight times as long when each one goes through all content.
	if many > 4*few {
		t.Errorf("a finding takes %s with 1,000 pages and %s with 8,000", few, many)
	}
}

// locateTime is the time to locate a finding. It is the best of several rounds, because other
// tests run at the same time.
func locateTime(t *testing.T, count int) time.Duration {
	t.Helper()
	pages := make([]pdftest.Page, count)
	var lower, upper strings.Builder
	for i := range pages {
		pages[i] = pdftest.Page{Resources: orderFonts, Content: put(0, 20, 200, "Lower text") + put(1, 20, 300, "Upper text")}
		fmt.Fprintf(&lower, "<< /Type /MCR /Pg %d 0 R /MCID 0 >> ", 9+2*i)
		fmt.Fprintf(&upper, "<< /Type /MCR /Pg %d 0 R /MCID 1 >> ", 9+2*i)
	}
	doc, err := facts.Open(t.Context(), orderPDF(pages, []pdftest.Element{{Role: "P", Entries: "/K [" + lower.String() + "]"}, {Role: "P", Entries: "/K [" + upper.String() + "]"}}))
	if err != nil {
		t.Fatal(err)
	}
	res, err := quality.BlocksReadTopDown(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	if res.Counts.Warned != count {
		t.Fatalf("got %+v", res.Counts)
	}
	best := time.Hour
	for range 20 {
		start := time.Now()
		for _, f := range res.Findings[:1_000] {
			if _, _, err := f.Target.Locate(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		best = min(best, time.Since(start)/1_000)
	}
	return best
}

// The work grows with the references and the blocks, not with their product.
func TestReadingOrderOfManyReferences(t *testing.T) {
	const many = 10_000 // what the content reader takes for one page
	var marks, climbing strings.Builder
	var blocks []pdftest.Element
	for i := range many {
		marks.WriteString(put(0, 20, 190_000-15*i, "Text"))
		y := 50_000 // every second block is above all blocks before it
		if i%2 == 1 {
			y += 15 * i
		}
		climbing.WriteString(put(i, 20, y, "Text"))
		blocks = append(blocks, tag("P", i))
	}
	for _, tt := range []struct {
		name, content string
		tags          []pdftest.Element
		blocks, lines rule.Counts
	}{
		{"20,000 references to one number", marks.String(), []pdftest.Element{tag("P", make([]int, 2*many)...)}, rule.Counts{}, rule.Counts{Passed: 1}},
		{"blocks that go up and down", climbing.String(), blocks, rule.Counts{Warned: many/2 - 1}, rule.Counts{}},
	} {
		page := pdftest.Page{Entries: "/MediaBox [0 0 300 200000]", Resources: orderFonts, Content: tt.content}
		doc, err := facts.Open(t.Context(), orderPDF([]pdftest.Page{page}, tt.tags))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := doc.ContentGeometry(t.Context()); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		first, err := quality.BlocksReadTopDown(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		second, err := quality.LinesReadTopDown(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		took := time.Since(start)
		t.Log(tt.name, took)
		if first.Counts != tt.blocks || second.Counts != tt.lines {
			t.Errorf("%s: got %+v and %+v, want %+v and %+v", tt.name, first.Counts, second.Counts, tt.blocks, tt.lines)
		}
		// It takes about a tenth of a second, and many seconds when it looks at every pair.
		if took > 5*time.Second {
			t.Errorf("%s: took %s", tt.name, took)
		}
	}
}

// The order is judged on each page alone, and one that cannot be read does not hide a finding.
func TestBlocksReadTopDownOnSeveralPages(t *testing.T) {
	good := pdftest.Page{Resources: orderFonts, Content: put(0, 20, 300, "Upper text") + put(1, 20, 200, "Lower text")}
	broken := pdftest.Page{Resources: orderFonts, Content: good.Content + "EMC"}
	on := func(page int, content ...int) pdftest.Element {
		return pdftest.Element{Role: "P", Page: page, Content: content}
	}
	res := runQualityRule(t, quality.BlocksReadTopDown, orderPDF([]pdftest.Page{good, broken, good},
		[]pdftest.Element{on(0, 0), on(0, 1), on(1, 0), on(1, 1), on(2, 1), on(2, 0)}))
	if got, want := says(res), "warn page-content-unreadable page page 2, read-too-early /P[5] page 3"; got != want || res.Counts != (rule.Counts{Passed: 1, Warned: 1}) {
		t.Errorf("got %s %+v, want %s", got, res.Counts, want)
	}
}

func TestLinesReadTopDown(t *testing.T) {
	lines := put(0, 20, 300, "The first line of the text") + put(1, 20, 288, "and the second line of it") + put(2, 20, 276, "and the third and last line")
	for _, tt := range []orderTest{
		{name: "in order", content: lines, tags: []pdftest.Element{tag("P", 0, 1, 2)}, want: "pass"},
		{name: "backwards", content: lines, tags: []pdftest.Element{tag("P", 2, 1, 0)}, want: "warn text-read-backwards /Document[1]/P[1]"},
		{name: "one line too late", content: lines, tags: []pdftest.Element{tag("H1", 1, 0, 2)}, want: "warn text-read-backwards /Document[1]/H1[1]"},
		{name: "through a span", content: lines, tags: []pdftest.Element{group("P", tag("Span", 1), tag("Span", 0))}, want: "warn text-read-backwards /Document[1]/P[1]"},
		{name: "words of one line", content: put(0, 20, 300, "one") + put(1, 60, 300, "two") + put(2, 100, 300, "three"), tags: []pdftest.Element{tag("P", 2, 1, 0)},
			want: "warn text-read-backwards /Document[1]/P[1]"},
		{name: "back to a word in the middle", content: put(0, 20, 300, "one") + put(1, 100, 300, "three") + put(2, 60, 300, "two") + put(3, 20, 280, "The next line"), tags: []pdftest.Element{tag("P", 0, 1, 2, 3)},
			want: "warn text-read-backwards /Document[1]/P[1]"},
		{name: "amounts of one line", content: put(0, 20, 300, "12.50") + put(1, 60, 300, "13.75"), tags: []pdftest.Element{tag("P", 1, 0)}, want: "warn text-read-backwards /Document[1]/P[1]"},
		{name: "table cell", content: lines, tags: []pdftest.Element{group("Table", group("TR", tag("TD", 1, 0)))}, want: "warn text-read-backwards /Document[1]/Table[1]/TR[1]/TD[1]"},
		{name: "paragraph in a table cell", content: lines, tags: []pdftest.Element{group("Table", group("TR", group("TD", tag("P", 1, 0))))}, want: "warn text-read-backwards /Document[1]/Table[1]/TR[1]/TD[1]/P[1]"},
		{name: "caption and note", content: lines + put(3, 20, 200, "A note") + put(4, 20, 188, "goes on"), tags: []pdftest.Element{tag("Caption", 1, 0), tag("Note", 4, 3)},
			want: "warn text-read-backwards /Document[1]/Caption[1], text-read-backwards /Document[1]/Note[1]"},
		{name: "beside a replaced part", content: lines, tags: []pdftest.Element{group("P", tag("Span", 1), pdftest.Element{Role: "Span", Entries: "/ActualText (Third)", Content: []int{2}}, tag("Span", 0))}, want: "warn text-read-backwards /Document[1]/P[1]"},
		{name: "rest of a line read later", content: put(0, 20, 300, "The first half") + put(1, 20, 288, "is short") + put(2, 95, 300, "of the line"), tags: []pdftest.Element{tag("P", 0, 1, 2)},
			want: "warn text-read-backwards /Document[1]/P[1]"},

		// Silent on purpose.
		{name: "raised letters", content: put(0, 20, 300, "The 1") + put(1, 48, 304, "st") + put(2, 60, 300, "line"), tags: []pdftest.Element{tag("P", 0, 1, 2)}, want: "not_applicable"},
		{name: "marks over letters", content: put(0, 20, 300, "first words") + put(1, 100, 300, "last") + put(2, 90, 300, "i") + put(3, 120, 300, "words") + put(4, 20, 280, "Next line"), tags: []pdftest.Element{tag("P", 0, 1, 2, 3, 4)}, want: "pass"},
		{name: "mark of a note", content: lines + put(3, 20, 312, "2"), tags: []pdftest.Element{tag("P", 0, 1, 2, 3)}, want: "pass"},
		{name: "two columns", content: put(0, 20, 300, "Left one") + put(1, 20, 200, "Left two") + put(2, 160, 300, "Right one"), tags: []pdftest.Element{tag("P", 0, 1, 2)}, want: "pass"},
		{name: "replaced", content: lines, tags: []pdftest.Element{{Role: "P", Entries: "/ActualText (All of the text)", Content: []int{1, 0}}}, want: "not_applicable"},
		{name: "part of it replaced", content: lines + put(3, 20, 264, "and the rest"), tags: []pdftest.Element{group("P", tag("Span", 0), pdftest.Element{Role: "Span", Entries: "/ActualText (Both)", Content: []int{2, 1}}, tag("Span", 3))}, want: "pass"},
		{name: "large first letter", content: marked(0, "BT /F 30 Tf 20 280 Td (T) Tj ET") + put(1, 40, 300, "he first line of the text") + put(2, 40, 288, "and the second line"), tags: []pdftest.Element{tag("P", 0, 1, 2)}, want: "pass"},
		{name: "large bullets first", content: marked(0, "BT /F 24 Tf 20 288 Td (-) Tj ET") + put(1, 40, 300, "The first line of the text") + put(2, 40, 288, "and the second line"), tags: []pdftest.Element{tag("P", 0, 1, 2)}, want: "pass"},
		{name: "raised number in a line", content: put(0, 20, 300, "The first half") + marked(1, "BT /F 5 Tf 76 306 Td (12) Tj ET") + put(2, 83, 300, "and the rest") + put(3, 20, 288, "Next line"), tags: []pdftest.Element{tag("P", 0, 1, 2, 3)}, want: "pass"},
		{name: "table with columns in a cell", content: put(0, 20, 300, "Left one") + put(1, 20, 288, "Left two") + put(2, 160, 300, "Right one"), tags: []pdftest.Element{group("Table", group("TR", tag("TD", 0, 1, 2)))}, want: "pass"},
		{name: "one line of text", content: lines, tags: []pdftest.Element{tag("P", 0)}, want: "not_applicable"},
		{name: "partly turned", content: lines + marked(3, "BT /F 10 Tf 0 1 -1 0 10 200 Tm (Turned) Tj ET"), tags: []pdftest.Element{tag("P", 1, 0, 3)}, want: "not_applicable"},

		{name: "outside the visible page", content: put(0, 200, 300, "Upper text") + put(1, 200, 200, "Lower text"), entries: "/CropBox [0 0 150 400]", tags: []pdftest.Element{tag("P", 1, 0)}, want: "not_applicable"},
		{name: "a reference to nothing", content: lines, tags: []pdftest.Element{tag("P", 0, 9, 2)}, want: "not_applicable"},

		{name: "damaged content", content: lines + "EMC", tags: []pdftest.Element{tag("P", 1, 0)}, want: "undecided page-content-unreadable page"},
	} {
		tt.run(t, quality.LinesReadTopDown)
	}
}

func TestVerticalTextHasNoOrder(t *testing.T) {
	for cmap, want := range map[string]string{"Identity-H": "warn", "Identity-V": "not_applicable"} {
		content := marked(0, "BT /F 10 Tf 20 200 Td <0041004200430044> Tj ET") + marked(1, "BT /F 10 Tf 20 300 Td <0041004200430044> Tj ET")
		res := runQualityRule(t, quality.BlocksReadTopDown, pdftest.Document(
			[]pdftest.Page{{Resources: "/Font << /F 8 0 R >>", Content: content}}, []pdftest.Element{tag("P", 0), tag("P", 1)},
			pdftest.EmbeddedCIDFont("Identity", 0, 9, "/Encoding /"+cmap+" /ToUnicode 10 0 R"), pdftest.FontProgram(),
			pdftest.Stream("", strings.NewReplacer("<00> <FF>", "<0000> <FFFF>", "<20> <7E>", "<0020> <007E>").Replace(pdftest.ASCIIToUnicode))))
		if string(res.Outcome) != want {
			t.Errorf("%s: %s", cmap, says(res))
		}
	}
}

// Text that is written from right to left is not judged, and neither is a tree with a lost part.
func TestReadingOrderWithoutAnAnswer(t *testing.T) {
	hebrew := "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding << /Differences [65 /uni05D0 /uni05D1] >> >>"
	for _, check := range []func(context.Context, *facts.Document) (rule.Result, error){quality.BlocksReadTopDown, quality.LinesReadTopDown} {
		page := pdftest.Page{Resources: orderFonts, Content: put(0, 20, 300, "AB") + put(1, 20, 200, "AB")}
		res := runQualityRule(t, check, pdftest.Document([]pdftest.Page{page}, []pdftest.Element{tag("P", 1), tag("P", 0)}, hebrew))
		if res.Counts.Warned != 0 {
			t.Errorf("right to left: %s", says(res))
		}
		res = runQualityRule(t, check, orderPDF([]pdftest.Page{page}, []pdftest.Element{{Role: "P", Entries: "/K [] /K []"}}))
		if res.Outcome != rule.OutcomeUndecided {
			t.Errorf("lost part: %s", says(res))
		}
	}
}

// Reading goes from a later page back to a block in the text of an earlier one.
func TestBlocksReadFromALaterPage(t *testing.T) {
	text := put(0, 20, 300, "First text") + put(1, 20, 280, "Second text") + put(2, 220, 280, "Definition") + put(3, 220, 300, "Term")
	on := func(role string, page int, content ...int) pdftest.Element {
		return pdftest.Element{Role: role, Page: page, Content: content}
	}
	for _, tt := range []struct {
		name, entries string
		tags          []pdftest.Element
		want          string
	}{
		{"in order", "", []pdftest.Element{on("P", 0, 0), on("P", 0, 1), on("P", 1, 0), on("P", 1, 1)}, "pass"},
		{"last block of a page too late", "", []pdftest.Element{on("P", 0, 0), on("P", 1, 0), on("P", 0, 1), on("P", 1, 1)}, "warn read-after-later-page /P[3]"},
		{"first page last", "", []pdftest.Element{on("P", 1, 0), on("P", 1, 1), on("P", 0, 0), on("P", 0, 1)}, "warn read-after-later-page /P[3]"},
		// Silent on purpose.
		{"after a box on its own", "", []pdftest.Element{on("P", 0, 0), on("H2", 1, 3), on("P", 0, 1), on("P", 1, 0), on("P", 1, 1)}, "pass"},
		{"after a margin and a note", "", []pdftest.Element{on("P", 0, 0), group("Div", on("H2", 1, 3), on("P", 1, 2)), on("Note", 0, 2), on("P", 0, 1), on("P", 1, 0)}, "pass"},
		{"box beside the text", "", []pdftest.Element{on("P", 0, 0), on("P", 0, 1), on("P", 1, 0), on("P", 0, 2)}, "pass"},
		{"caption", "", []pdftest.Element{on("P", 0, 0), on("P", 1, 0), on("Caption", 0, 1), on("P", 1, 1)}, "pass"},
		{"articles side by side", "", []pdftest.Element{group("Art", on("P", 0, 0), on("P", 1, 0)), group("Art", on("P", 0, 1), on("P", 1, 1))}, "pass"},
		{"box alone on its page", "", []pdftest.Element{on("P", 0, 0), group("Div", on("P", 1, 1)), on("P", 0, 1)}, "pass"},
		{"inside one article", "", []pdftest.Element{group("Art", on("P", 1, 0), on("P", 1, 1), on("P", 0, 0), on("P", 0, 1))}, "warn read-after-later-page /Art[1]/P[3]"},
		{"wide sheet", "/MediaBox [0 0 500 400]", []pdftest.Element{on("P", 0, 0), on("P", 1, 0), on("P", 0, 1), on("P", 1, 1)}, "pass"},
		{"table over two pages", "", []pdftest.Element{group("Table", group("TR", on("TD", 1, 0), on("TD", 0, 1))), on("P", 1, 1)}, "pass"},
	} {
		page := pdftest.Page{Entries: tt.entries, Resources: orderFonts, Content: text}
		if got := says(runQualityRule(t, quality.BlocksReadTopDown, orderPDF([]pdftest.Page{page, page}, tt.tags))); got != tt.want {
			t.Errorf("%s: got %s, want %s", tt.name, got, tt.want)
		}
	}
}

func TestTableCellsReadInOrder(t *testing.T) {
	cells := put(0, 20, 300, "Upper left") + put(1, 120, 300, "Upper right") + put(2, 20, 280, "Lower left") + put(3, 120, 280, "Lower right")
	table := func(rows ...pdftest.Element) []pdftest.Element { return []pdftest.Element{group("Table", rows...)} }
	const place = "/Document[1]/Table[1]"
	for _, tt := range []orderTest{
		{name: "in order", content: cells, tags: table(group("TR", tag("TH", 0), tag("TH", 1)), group("TR", tag("TD", 2), tag("TD", 3))), want: "pass"},
		{name: "cells exchanged", content: cells, tags: table(group("TR", tag("TH", 1), tag("TH", 0)), group("TR", tag("TD", 2), tag("TD", 3))), want: "warn cell-read-too-late " + place + "/TR[1]/TH[2]"},
		{name: "header cell in the middle", content: cells + put(4, 220, 300, "Last"), tags: table(group("TR", tag("TH", 1), tag("TD", 0), tag("TD", 4))), want: "warn cell-read-too-late " + place + "/TR[1]/TD[1]"},
		{name: "rows exchanged around a table in a cell", content: cells + put(4, 220, 280, "Nested"), tags: table(group("TR", tag("TD", 2), group("TD", tag("P", 3), group("Table", group("TR", tag("TD", 4))))), group("TR", tag("TD", 0), tag("TD", 1))), want: "warn row-read-too-late " + place + "/TR[2]"},
		{name: "paragraphs in cells", content: cells, tags: table(group("TR", group("TD", tag("P", 1)), group("TD", tag("P", 0)))), want: "warn cell-read-too-late " + place + "/TR[1]/TD[2]"},
		{name: "two rows in one", content: cells, tags: table(group("TR", tag("TD", 0), tag("TD", 1), tag("TD", 2), tag("TD", 3))), want: "warn cell-read-too-late " + place + "/TR[1]/TD[3]"},
		{name: "rows exchanged", content: cells, tags: table(group("TR", tag("TD", 2), tag("TD", 3)), group("TR", tag("TD", 0), tag("TD", 1))), want: "warn row-read-too-late " + place + "/TR[2]"},
		{name: "rows exchanged in a body", content: cells, tags: table(group("TBody", group("TR", tag("TD", 2)), group("TR", tag("TD", 0)))), want: "warn row-read-too-late " + place + "/TBody[1]/TR[2]"},

		// Silent on purpose.
		{name: "cells at different heights", content: put(0, 20, 290, "In the middle") + put(1, 120, 300, "Upper line") + put(2, 200, 280, "Lower line"), tags: table(group("TR", tag("TH", 0), tag("TD", 1), tag("TD", 2))), want: "pass"},
		{name: "table in a cell", content: cells, tags: table(group("TR", group("TD", group("Table", group("TR", tag("TD", 0), tag("TD", 1)))), tag("TD", 2))), want: "pass"},
		{name: "two tables", content: cells, tags: append(table(group("TR", tag("TD", 2))), table(group("TR", tag("TD", 0)))...), want: "not_applicable"},
		{name: "turned text", content: cells + marked(4, "BT /F 10 Tf 0 1 -1 0 10 280 Tm (Turned) Tj ET"), tags: table(group("TR", tag("TD", 1), tag("TH", 4), tag("TD", 0))), want: "not_applicable"},
		{name: "only turned text", content: marked(4, "BT /F 10 Tf 0 1 -1 0 10 280 Tm (Turned) Tj ET"), tags: table(group("TR", tag("TD", 4))), want: "not_applicable"},
		{name: "content that is not there", content: cells, tags: table(group("TR", tag("TD", 8), tag("TD", 9))), want: "not_applicable"},
		{name: "one cell", content: cells, tags: table(group("TR", tag("TD", 0))), want: "not_applicable"},
		{name: "header cell at the right end and values exchanged", content: cells + put(4, 220, 300, "Header"), tags: table(group("TR", tag("TH", 4), tag("TD", 1), tag("TD", 0))), want: "warn cell-read-too-late " + place + "/TR[1]/TD[2]"},
		{name: "header cell at the right end, left of zero", content: put(0, -280, 300, "Value") + put(1, -180, 300, "Header"), entries: "/MediaBox [-300 0 0 400]", tags: table(group("TR", tag("TH", 1), tag("TD", 0))), want: "pass"},
		{name: "header cells at the right end", content: cells, tags: table(group("TR", tag("TH", 1), tag("TD", 0)), group("TR", tag("TH", 3), tag("TD", 2))), want: "pass"},
		{name: "declared direction", content: cells, tags: table(pdftest.Element{Role: "TR", Entries: "/A << /O /Layout /WritingMode /RlTb >>", Kids: []pdftest.Element{tag("TD", 1), tag("TD", 0)}}), want: "not_applicable"},
		{name: "direction declared around the table", content: cells, tags: []pdftest.Element{{Role: "Sect", Entries: "/A << /O /Layout /WritingMode /RlTb >>", Kids: table(group("TR", tag("TD", 1), tag("TD", 0)))}}, want: "not_applicable"},
		{name: "usual direction declared", content: cells, tags: []pdftest.Element{{Role: "Table", Entries: "/A << /O /Layout /WritingMode /LrTb >>", Kids: []pdftest.Element{group("TR", tag("TD", 1), tag("TD", 0))}}}, want: "warn cell-read-too-late " + place + "/TR[1]/TD[2]"},
		{name: "page shown turned", content: cells, entries: "/Rotate 90", tags: table(group("TR", tag("TD", 1), tag("TD", 0))), want: "not_applicable"},
		{name: "no table", content: cells, tags: []pdftest.Element{tag("P", 1), tag("P", 0)}, want: "not_applicable"},
		{name: "damaged content", content: cells + "EMC", tags: table(group("TR", tag("TD", 1), tag("TD", 0))), want: "undecided page-content-unreadable page"},
	} {
		tt.run(t, quality.TableCellsReadInOrder)
	}
}

// The header row is repeated at the top of a page, above the rest of the row that goes on there.
func TestTableRowOverTwoPages(t *testing.T) {
	page := pdftest.Page{Resources: orderFonts, Content: put(0, 20, 300, "Upper text") + put(1, 20, 280, "Lower text")}
	cell := func(page, content int) pdftest.Element {
		return pdftest.Element{Role: "TD", Page: page, Content: []int{content}}
	}
	tags := []pdftest.Element{group("Table", group("TR", cell(0, 0), cell(1, 1)), group("TR", cell(1, 0)))}
	if got := says(runQualityRule(t, quality.TableCellsReadInOrder, orderPDF([]pdftest.Page{page, page}, tags))); got != "not_applicable" {
		t.Error(got)
	}
}

// In a table with text that is written from right to left, the first column may be the right one.
func TestTableFromRightToLeft(t *testing.T) {
	hebrew := "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding << /Differences [65 /uni05D0 /uni05D1] >> >>"
	numbers := pdftest.Page{Resources: orderFonts, Content: put(0, 20, 300, "12") + put(1, 100, 300, "34")}
	words := pdftest.Page{Resources: orderFonts, Content: numbers.Content + put(2, 200, 300, "AB")}
	row := func(page int, content ...int) pdftest.Element {
		tr := group("TR")
		for _, c := range content {
			tr.Kids = append(tr.Kids, pdftest.Element{Role: "TD", Page: page, Content: []int{c}})
		}
		return tr
	}
	for name, tags := range map[string][]pdftest.Element{
		"in the row":              {group("Table", row(0, 2, 1, 0))},
		"on another page":         {group("Table", row(0, 2, 1, 0), row(1, 1, 0))},
		"in the caption":          {group("Table", group("Caption", tag("P", 2)), row(1, 1, 0))},
		"in the table around one": {group("Table", group("TR", tag("TD", 2), group("TD", group("Table", row(1, 1, 0)))))},
	} {
		if got := says(runQualityRule(t, quality.TableCellsReadInOrder, pdftest.Document([]pdftest.Page{words, numbers}, tags, hebrew))); got != "not_applicable" {
			t.Errorf("%s: %s", name, got)
		}
	}
	other := []pdftest.Element{group("Table", row(0, 2, 1, 0)), group("Table", row(1, 1, 0))}
	if got := says(runQualityRule(t, quality.TableCellsReadInOrder, pdftest.Document([]pdftest.Page{words, numbers}, other, hebrew))); got != "warn cell-read-too-late /Table[2]/TR[1]/TD[2] page 2" {
		t.Errorf("another table: %s", got)
	}
}

// Only a comparison counts as a pass, and a row counts once.
func TestTableRowsAreCountedOnce(t *testing.T) {
	cells := put(0, 20, 300, "Upper left") + put(1, 120, 300, "Upper right") + put(2, 20, 280, "Lower left") + put(3, 120, 280, "Lower right")
	res := runQualityRule(t, quality.TableCellsReadInOrder, orderPDF([]pdftest.Page{{Resources: orderFonts, Content: cells}},
		[]pdftest.Element{group("Table", group("TR", tag("TD", 2), tag("TD", 3)), group("TR", tag("TD", 1), tag("TD", 0)), group("TR", tag("TD", 8)))}))
	if res.Counts != (rule.Counts{Passed: 1, Warned: 1}) {
		t.Errorf("%+v", res.Counts)
	}
}

// The small first word of a line below a large one looks like a raised part, but it is not.
func TestSmallWordBelowALargeLine(t *testing.T) {
	page := pdftest.Page{Resources: orderFonts, Content: marked(0, "BT /F 16 Tf 40 300 Td (Rate 14.74%) Tj /F 10 Tf 0 -12 Td (when) Tj 30 0 Td (you open an account) Tj ET")}
	if got := says(runQualityRule(t, quality.LinesReadTopDown, orderPDF([]pdftest.Page{page}, []pdftest.Element{tag("P", 0)}))); got != "pass" {
		t.Error(got)
	}
}

// The work of the rules about lines, cells and pages grows with the content.
func TestOrderOfManyCellsAndPages(t *testing.T) {
	const many = 10_000
	var content, half strings.Builder
	var cells, lines []pdftest.Element
	var pieces []int
	for i := range many {
		content.WriteString(put(i, 20+(i*7919%many)*20, 50_000, "Text"))
		cells = append(cells, tag("TD", i))
		pieces = append(pieces, i)
	}
	for i := range many / 2 {
		half.WriteString(put(i, 20, 50_000-15*i, "Text"))
		lines = append(lines, pdftest.Element{Role: "P", Page: 1, Content: []int{i}}, tag("P", i))
	}
	for _, tt := range []struct {
		name    string
		content string
		tags    []pdftest.Element
		check   func(context.Context, *facts.Document) (rule.Result, error)
	}{
		{"cells of one row", content.String(), []pdftest.Element{group("Table", group("TR", cells...))}, quality.TableCellsReadInOrder},
		{"pieces of one line", content.String(), []pdftest.Element{tag("P", pieces...)}, quality.LinesReadTopDown},
		{"two pages in turn", half.String(), lines, quality.BlocksReadTopDown},
	} {
		page := pdftest.Page{Entries: "/MediaBox [0 0 100000 200000]", Resources: orderFonts, Content: tt.content}
		doc, err := facts.Open(t.Context(), orderPDF([]pdftest.Page{page, page}, tt.tags))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := doc.ContentGeometry(t.Context()); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		res, err := tt.check(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		took := time.Since(start)
		t.Log(tt.name, took, res.Counts)
		if res.Counts.Warned == 0 || took > 5*time.Second {
			t.Errorf("%s: %+v in %s", tt.name, res.Counts, took)
		}
	}
}

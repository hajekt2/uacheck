package quality_test

import (
	"context"
	"fmt"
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

		{name: "an item and a paragraph in it", content: three, tags: []pdftest.Element{group("L", group("LI", tag("Lbl", 1), group("LBody", tag("P", 0))))}, want: "pass"},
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
			if f.Outcome == rule.OutcomeWarn && (f.Location.Page != 1 || f.Location.BBox == nil || !strings.Contains(f.Message, "Move its tag")) {
				t.Errorf("%s: %+v", tt.name, f)
			}
		}
	}
}

func TestBlocksReadTopDownSaysWhereTheyBelong(t *testing.T) {
	res := orderTest{
		name: "three passed", content: put(0, 20, 300, "First text") + put(1, 20, 250, "Second text") + put(2, 20, 200, "Third text") + put(3, 20, 150, "Fourth text"),
		tags: []pdftest.Element{tag("P", 3), tag("P", 0), tag("P", 1), tag("P", 2)}, want: "warn read-too-early /Document[1]/P[1]",
	}.run(t, quality.BlocksReadTopDown)
	if f := res.Findings[0]; f.Facts["passes_blocks"] != 3 || f.Facts["move_after"] != "/Document[1]/P[4]" || !strings.Contains(f.Message, "3 text blocks") {
		t.Errorf("got %+v", f)
	}
}

// An item belongs in a list, so it moves with one when the text to pass is not in the same list.
func TestBlocksReadTopDownSaysWhatToMove(t *testing.T) {
	content := put(0, 20, 300, "First text") + put(1, 20, 250, "Second text") + put(2, 20, 200, "Third text")
	for _, tt := range []struct {
		tags []pdftest.Element
		want string
	}{
		{[]pdftest.Element{group("L", group("LI", tag("LBody", 1)), group("LI", tag("LBody", 0)))}, "Move its tag after that block"},
		{[]pdftest.Element{group("L", group("LI", tag("LBody", 1))), tag("P", 0)}, "Move its tag, or the list around it, after that block"},
	} {
		res := orderTest{name: tt.want, content: content, tags: tt.tags, want: "warn read-too-early /Document[1]/L[1]/LI[1]"}.run(t, quality.BlocksReadTopDown)
		if m := res.Findings[0].Message; !strings.Contains(m, tt.want) {
			t.Errorf("got %s, want %s", m, tt.want)
		}
	}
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
		if took > 2*time.Second {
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

		// Silent on purpose.
		{name: "raised letters", content: put(0, 20, 300, "The 1") + put(1, 48, 304, "st") + put(2, 60, 300, "line"), tags: []pdftest.Element{tag("P", 0, 1, 2)}, want: "not_applicable"},
		{name: "marks over letters", content: put(0, 20, 300, "first words") + put(1, 100, 300, "last") + put(2, 90, 300, "i") + put(3, 120, 300, "words") + put(4, 20, 280, "Next line"), tags: []pdftest.Element{tag("P", 0, 1, 2, 3, 4)}, want: "pass"},
		{name: "mark of a note", content: lines + put(3, 20, 312, "2"), tags: []pdftest.Element{tag("P", 0, 1, 2, 3)}, want: "pass"},
		{name: "two columns", content: put(0, 20, 300, "Left one") + put(1, 20, 200, "Left two") + put(2, 160, 300, "Right one"), tags: []pdftest.Element{tag("P", 0, 1, 2)}, want: "pass"},
		{name: "replaced", content: lines, tags: []pdftest.Element{{Role: "P", Entries: "/ActualText (All of the text)", Content: []int{1, 0}}}, want: "not_applicable"},
		{name: "table", content: lines, tags: []pdftest.Element{group("Table", group("TR", tag("TD", 1, 0)))}, want: "not_applicable"},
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
	hebrew := "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding << /Differences [65 /afii57664 /afii57665] >> >>"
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

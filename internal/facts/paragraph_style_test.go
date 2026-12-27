package facts

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

// styled is an element with one line of text, from top to bottom on its page.
type styled struct {
	text, font string // the font is R, regular, when it is empty
	size       float64
	tag        string // P when it is empty
	entries    string // of the element
	before     string // operators inside the marked content
	after      string
	page       int // from 0
	y          int // when it is not 0
}

const (
	runningText = "The office is open on weekdays and closed on public holidays."
	helvetica   = "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>"
	boldFont    = "<< /Type /Font /Subtype /Type1 /BaseFont /ABCDEF+Helvetica-Bold /Encoding /WinAnsiEncoding /FirstChar 32 /Widths [500] /FontDescriptor << /MissingWidth 500 /Ascent 900 /Descent -200 >> >>"
)

func body(text string) styled { return styled{text: text, size: 11} }

// styledPDF writes the elements into a Document. The fonts are R, B and X, which is null
// when it is empty.
func styledPDF(list []styled, x string) []byte {
	pages := 1
	for _, s := range list {
		pages = max(pages, s.page+1)
	}
	contents, counts := make([]strings.Builder, pages), make([]int, pages)
	var kids, pageKids strings.Builder
	var elements []string
	for i, s := range list {
		if s.font == "" {
			s.font = "R"
		}
		if s.tag == "" {
			s.tag = "P"
		}
		n := counts[s.page]
		counts[s.page]++
		if s.y == 0 {
			s.y = 780 - 20*n
		}
		fmt.Fprintf(&contents[s.page], "/P << /MCID %d >> BDC %s BT /%s %g Tf 50 %d Td (%s) Tj ET %s EMC\n", n, s.before, s.font, s.size, s.y, s.text, s.after)
		fmt.Fprintf(&kids, "%d 0 R ", 7+2*pages+i)
		elements = append(elements, fmt.Sprintf("<< /S /%s /Pg %d 0 R %s /K %d >>", s.tag, 7+2*s.page, s.entries, n))
	}
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /StructTreeRoot 3 0 R >>",
		"",
		"<< /Type /StructTreeRoot /K << /S /Document /K [" + kids.String() + "] >> >>",
		helvetica, boldFont, cmp.Or(x, "null"),
	}
	for i := range contents {
		fmt.Fprintf(&pageKids, "%d 0 R ", 7+2*i)
		objects = append(objects, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /Contents %d 0 R /Resources << /Font << /R 4 0 R /B 5 0 R /X 6 0 R >> >> >>", 8+2*i),
			pdftest.Stream("", contents[i].String()))
	}
	objects[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d /MediaBox [0 0 595 842] >>", pageKids.String(), pages)
	return pdftest.Serialize(append(objects, elements...))
}

// headingLike returns the texts, which it finds by the place of the element.
func headingLike(t *testing.T, data []byte) []HeadingLike {
	t.Helper()
	found, more, err := openGeoDoc(t, data).HeadingLike(t.Context())
	if err != nil || more != 0 {
		t.Fatalf("more %d, %v", more, err)
	}
	return found
}

func TestHeadingLike(t *testing.T) {
	const words = "Opening hours"
	large := styled{text: words, font: "B", size: 16}
	same := styled{text: words, font: "B", size: 11}
	change := func(s styled, change func(*styled)) styled { change(&s); return s }
	with := func(text string) styled { return change(large, func(s *styled) { s.text = text }) }
	many := func(n int, s styled) (list []styled) {
		for i := range n {
			s.text = fmt.Sprintf("Section %c", 'A'+i)
			list = append(list, s)
		}
		return list
	}
	around := func(list ...styled) []styled {
		return slices.Concat([]styled{body(runningText)}, list, []styled{body(runningText)})
	}
	for _, tt := range []struct {
		name string
		list []styled
		want int
	}{
		{"large and bold", around(large), 1},
		{"a little larger and bold", around(change(large, func(s *styled) { s.size = 12.5 })), 1},
		{"large, not bold", around(styled{text: words, size: 15}), 1},
		{"a little larger, not bold", around(styled{text: words, size: 13}), 0},
		{"bold before running text", around(same), 1},
		{"bold before a list", []styled{body(runningText), same, {text: "Bring a key", size: 11, tag: "L"}}, 1},
		{"bold before a short paragraph", []styled{body(runningText), same, body("From nine"), body(runningText)}, 0},
		{"bold before a table", []styled{body(runningText), same, {text: "Nine", size: 11, tag: "Table"}}, 0},
		{"an empty paragraph after it", []styled{body(runningText), same, {text: " ", size: 11}, body(runningText)}, 1},
		{"two bold lines", around(change(same, func(s *styled) { s.after = "BT /B 11 Tf 50 200 Td (Ab) Tj ET" })), 0},
		{"a long bold line", around(change(same, func(s *styled) { s.text = strings.TrimSpace(strings.Repeat("Ab ", 28)) })), 0},
		{"not all of it bold", around(change(same, func(s *styled) { s.after = "BT /R 11 Tf 300 760 Td (today) Tj ET" })), 0},
		{"smaller and bold", around(change(same, func(s *styled) { s.size = 8 })), 0},
		{"nothing follows", []styled{body(runningText), large}, 0},
		{"no running text", []styled{large, body("From nine")}, 0},
		{"the running text is bold too", []styled{{text: runningText, font: "B", size: 11}, same, {text: runningText, font: "B", size: 11}}, 0},
		{"some running text is as large", []styled{body(runningText), {text: words, size: 16}, {text: runningText, size: 16}}, 0},
		{"no size but bold is larger", []styled{{text: runningText, size: 1, before: "11 0 0 11 0 0 cm", y: 3}, large, body(runningText)}, 1},
		{"scaled up", around(styled{text: words, font: "B", size: 1, before: "q 16 0 0 16 0 0 cm", after: "Q", y: 30}), 1},
		{"scaled down", around(styled{text: words, font: "R", size: 16, before: "q .5 0 0 .5 0 0 cm", after: "Q"}), 0},

		{"question", around(with("What is covered?")), 1},
		{"question with more letters", around(with("What is covered by us?")), 1},
		{"question of the same size", around(change(same, func(s *styled) { s.text = "What is covered by us?" })), 1},
		{"question in body text", around(body("What is covered by us?")), 0},
		{"question after a sentence", around(with("The office is closed. Will you come back?")), 0},
		{"long question", around(with(strings.Repeat("What is covered ", 8) + "?")), 0},
		{"question and nothing else to compare with", []styled{body("What is covered by us?"), large, body("Will you come back?")}, 0},
		{"a sentence and a question to compare with", []styled{large, body("The office is closed. Will you come back?")}, 1},
		{"a long question to compare with", []styled{large, body(strings.Repeat("What is covered ", 8) + "?")}, 1},
		{"bold before a question", []styled{body(runningText), same, body("Will you come back tomorrow?")}, 1},
		{"numbered", around(with("2. Opening hours")), 1},
		{"abbreviation inside", around(with("Visit St. Olav square")), 1},
		{"sentence", around(with("The office is open.")), 0},
		{"two sentences", around(with("Closed today. Open tomorrow")), 0},
		{"lead-in", around(with("Opening hours:")), 0},
		{"rest of a sentence", around(with("of the office")), 0},
		{"item with a dash", around(with("- Opening hours")), 0},
		{"address", around(with("Office@example.org")), 0},
		{"number", around(with("12 345")), 0},
		{"mostly digits", around(with("AB 12 345 678")), 0},
		{"too long", around(with(strings.Repeat("Ab ", 41))), 0},

		{"heading element", around(change(large, func(s *styled) { s.tag = "H1" })), 0},
		{"alternative text", around(change(large, func(s *styled) { s.entries = "/Alt (Other)" })), 0},
		{"replacement text", around(change(large, func(s *styled) { s.entries = "/ActualText (Other)" })), 0},
		{"text that cannot be decoded", around(change(large, func(s *styled) { s.after = "BT /X 16 Tf 300 700 Td (A) Tj ET" })), 0},
		{"image inside", around(change(large, func(s *styled) { s.after = "BI /W 1 /H 1 /CS /G /BPC 8 ID \x01 EI" })), 0},
		{"underlined", around(change(large, func(s *styled) { s.after = "50 700 80 1 re f" })), 1},
		{"artifact inside", around(change(large, func(s *styled) { s.after = "/Artifact BMC BT /R 11 Tf 300 700 Td (x. y) Tj ET EMC" })), 1},
		{"plain sequence inside", around(change(same, func(s *styled) { s.after = "/Span BMC BT /R 11 Tf 300 700 Td (today) Tj ET EMC" })), 0},
		{"invisible", around(change(large, func(s *styled) { s.before = "3 Tr"; s.after = "0 Tr" })), 0},
		{"clipping only", around(change(large, func(s *styled) { s.before = "q 7 Tr"; s.after = "Q" })), 0},
		{"turned", around(change(large, func(s *styled) { s.before = "q 0 1 -1 0 600 0 cm"; s.after = "Q" })), 0},
		{"turned a little", around(change(large, func(s *styled) { s.before = "q .7 .7 -.7 .7 300 0 cm"; s.after = "Q" })), 0},
		{"far too large", around(change(large, func(s *styled) { s.size = 20_000 })), 0},
		{"mirrored", around(change(large, func(s *styled) { s.before = "q -1 0 0 1 600 0 cm"; s.after = "Q" })), 0},
		{"slanted", around(change(large, func(s *styled) { s.before = "q 1 0 .3 1 0 0 cm"; s.after = "Q" })), 1},
		{"no such font", around(change(large, func(s *styled) { s.font = "Missing" })), 0},
		{"four lines", around(change(large, func(s *styled) {
			s.after = "BT /B 16 Tf 50 200 Td (Ab) Tj 0 -20 Td (Cd) Tj 0 -20 Td (Ef) Tj ET"
		})), 0},
		{"two lines", around(change(large, func(s *styled) { s.after = "BT /B 16 Tf 50 200 Td (Ab) Tj ET" })), 1},
		{"raised character", around(change(same, func(s *styled) { s.after = "BT /B 7 Tf 130 763 Td (2) Tj ET" })), 1},

		{"as many as paragraphs with running text", around(many(2, large)...), 2},
		{"more than these", around(many(3, large)...), 0},
		{"on three pages", []styled{body(runningText), body(runningText), body(runningText), change(large, func(s *styled) { s.y = 800 }),
			change(large, func(s *styled) { s.page, s.y = 1, 800 }), change(large, func(s *styled) { s.page, s.y = 2, 800 }), body(runningText)}, 0},
		{"on two pages", []styled{body(runningText), body(runningText), body(runningText), change(large, func(s *styled) { s.y = 800 }),
			change(large, func(s *styled) { s.page, s.y = 1, 800 }), body(runningText)}, 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// Nothing says what the codes of the font X mean.
			if found := headingLike(t, styledPDF(tt.list, "<< /Type /Font /Subtype /TrueType /BaseFont /Sample >>")); len(found) != tt.want {
				t.Errorf("found %d, want %d: %+v", len(found), tt.want, found)
			}
		})
	}
}

func TestHeadingLikeEvidence(t *testing.T) {
	found := headingLike(t, styledPDF([]styled{body(runningText), {text: "Next steps", font: "B", size: 16}, body(runningText)}, ""))
	if len(found) != 1 {
		t.Fatalf("found %+v", found)
	}
	got := found[0]
	if got.Element.Type != "P" || got.Box == nil || got.Box.X0 != 50 || got.Box.Y0 >= 760 || got.Box.Y1 <= 760 {
		t.Errorf("element %+v, box %+v", got.Element, got.Box)
	}
	got.Element, got.Box = nil, nil
	want := HeadingLike{Page: 1, Size: 16, Bold: true, Font: "Helvetica-Bold", Lines: 1, Characters: 9, BodySize: 11, BodyFont: "Helvetica"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// The titles of a list of questions and answers are no running text, however large they
// are and however many letters they have.
func TestHeadingLikeQuestions(t *testing.T) {
	list := []styled{{text: "Opening hours", font: "B", size: 16}, body(runningText)}
	for _, text := range []string{"What is covered by us?", "How do we pay for the damage?", "When does the insurance begin?"} {
		list = append(list, styled{text: text, font: "B", size: 16}, body("From nine to four, every day of the week."))
	}
	found := headingLike(t, styledPDF(list, ""))
	if len(found) != 4 {
		t.Fatalf("found %d of 4: %+v", len(found), found)
	}
	for _, h := range found {
		if h.Size != 16 || !h.Bold || h.BodySize != 11 || h.BodyBold || h.BodyFont != "Helvetica" {
			t.Errorf("got %+v", h)
		}
	}
}

// The parent tree says whose content marked content is when it is nested or in a form.
func TestHeadingLikeOwners(t *testing.T) {
	const (
		page   = "/P << /MCID 0 >> BDC BT /R 11 Tf 50 700 Td (" + runningText + ") Tj ET EMC "
		title  = "/P << /MCID 1 >> BDC BT /B 16 Tf 50 650 Td (Next steps) Tj ET "
		nested = "/Span << /MCID 2 >> BDC BT /R 11 Tf 300 650 Td (today) Tj ET EMC EMC "
		last   = "/P << /MCID 3 >> BDC BT /R 11 Tf 50 600 Td (" + runningText + ") Tj ET EMC "
		form   = "/P << /MCID 4 >> BDC BT /B 16 Tf 50 630 Td (and more) Tj ET EMC"
	)
	for _, tt := range []struct {
		name, content, owner, formOwner string
		characters                      int // of the paragraph, 0 for no question
	}{
		{"nested content of another element", page + title + nested + last, "11 0 R", "null", 9},
		{"nested content of nobody", page + title + nested + last, "null", "null", 14},
		{"nested content with an unknown owner", page + title + nested + last, "4 0 R", "null", 0},
		{"content of a form", page + title + "EMC /Fm Do " + last, "null", "10 0 R", 16},
		{"content of a form of another element", page + title + "EMC /Fm Do " + last, "null", "11 0 R", 9},
		{"content of a form with an unknown owner", page + title + "EMC /Fm Do " + last, "null", "4 0 R", 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			found := headingLike(t, pdftest.Serialize([]string{
				"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 3 0 R >>",
				"<< /Type /Pages /Kids [4 0 R] /Count 1 /MediaBox [0 0 595 842] >>",
				"<< /Type /StructTreeRoot /K [9 0 R 10 0 R 12 0 R 11 0 R] /ParentTree << /Nums [0 [9 0 R 10 0 R " + tt.owner + " 12 0 R] 1 [null null null null " + tt.formOwner + "]] >> >>",
				"<< /Type /Page /Parent 2 0 R /StructParents 0 /Contents 5 0 R /Resources << /Font << /R 6 0 R /B 7 0 R >> /XObject << /Fm 8 0 R >> >> >>",
				pdftest.Stream("", tt.content),
				helvetica, boldFont,
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 595 842] /StructParents 1 /Resources << /Font << /B 7 0 R >> >>", form),
				"<< /Type /StructElem /S /P /P 3 0 R /Pg 4 0 R /K 0 >>",
				"<< /Type /StructElem /S /P /P 3 0 R /Pg 4 0 R /K [1 4] >>",
				"<< /Type /StructElem /S /Note /P 3 0 R /Pg 4 0 R /K 2 >>",
				"<< /Type /StructElem /S /P /P 3 0 R /Pg 4 0 R /K 3 >>",
			}))
			characters := 0
			for _, h := range found {
				characters += h.Characters
			}
			if characters != tt.characters {
				t.Errorf("read %d characters, want %d: %+v", characters, tt.characters, found)
			}
		})
	}
}

// What stands in another block than a paragraph, or holds another element, is no question.
func TestHeadingLikeStructure(t *testing.T) {
	const content = "/P << /MCID 0 >> BDC BT /R 11 Tf 50 700 Td (" + runningText + ") Tj ET EMC " +
		"/P << /MCID 1 >> BDC BT /B 16 Tf 50 650 Td (Next steps) Tj ET EMC " +
		"/P << /MCID 3 >> BDC BT /B 16 Tf 50 630 Td (and more) Tj ET EMC " +
		"/P << /MCID 2 >> BDC BT /R 11 Tf 50 600 Td (" + runningText + ") Tj ET EMC"
	const paragraph = "<< /S /P /Pg 4 0 R /K 1 >>"
	in := func(kinds ...string) string {
		kid := paragraph
		for _, kind := range slices.Backward(kinds) {
			kid = "<< /S /" + kind + " /K [" + kid + "] >>"
		}
		return kid
	}
	for _, tt := range []struct {
		name, kid string
		change    []string
		want      int
	}{
		{"alone", paragraph, nil, 1},
		{"in groups", in("Part", "Art", "Sect", "Div", "NonStruct"), nil, 1},
		{"custom type", "<< /S /Body /Pg 4 0 R /K 1 >>", nil, 1},
		{"text in a Span", "<< /S /P /K << /S /Span /Pg 4 0 R /K 1 >> >>", nil, 1},
		{"replacement text of a Span", "<< /S /P /K << /S /Span /ActualText (Other) /Pg 4 0 R /K 1 >> >>", nil, 1},
		{"text in a Link", "<< /S /P /K << /S /Link /Pg 4 0 R /K 1 >> >>", nil, 0},
		{"unknown type", "<< /S /Other /Pg 4 0 R /K 1 >>", nil, 0},
		{"in an unknown type", in("Other"), nil, 0},
		{"in a cell", in("Table", "TR", "TD"), nil, 0},
		{"in a list", in("L", "LI", "LBody"), nil, 0},
		{"in a note", in("Note"), nil, 0},
		{"in a quotation", in("BlockQuote"), nil, 0},
		{"in Private", in("Private"), nil, 0},
		{"in a group in a cell", in("Table", "TR", "TD", "Div"), nil, 0},
		{"an annotation too", "<< /S /P /Pg 4 0 R /K [1 << /Type /OBJR /Obj 6 0 R >>] >>", nil, 0},
		{"a kid that cannot be read", "<< /S /P /Pg 4 0 R /K [1 << /Type /Other >>] >>", nil, 0},
		{"the same content twice", paragraph + paragraph, nil, 1},
		{"goes on on the next page", "<< /S /P /K [<< /Type /MCR /Pg 4 0 R /MCID 1 >> << /Type /MCR /Pg 9 0 R /MCID 0 >>] >>", nil, 0},
		{"goes on on the same page", "<< /S /P /K [<< /Type /MCR /Pg 4 0 R /MCID 1 >> << /Type /MCR /Pg 4 0 R /MCID 3 >>] >>", nil, 1},
		{"no such content", "<< /S /P /Pg 4 0 R /K 9 >>", nil, 0},
		{"page not known", "<< /S /P /K 1 >>", nil, 0},
		{"open to the end", paragraph, []string{"(" + runningText + ") Tj ET EMC\nendstream", "(" + runningText + ") Tj ET    \nendstream"}, 0},
		{"content after it cannot be read", paragraph, []string{" ET EMC\nendstream", " ET EMC >\nendstream"}, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			data := func(content string) []byte {
				return pdftest.Serialize([]string{
					"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 3 0 R >>",
					"<< /Type /Pages /Kids [4 0 R 9 0 R] /Count 2 /MediaBox [0 0 595 842] >>",
					"<< /Type /StructTreeRoot /RoleMap << /Body /P >> /K << /S /Document /K [<< /S /P /Pg 4 0 R /K 0 >> " + tt.kid + " << /S /P /Pg 4 0 R /K 2 >>] >> >>",
					"<< /Type /Page /Parent 2 0 R /Contents 5 0 R /Resources << /Font << /R 7 0 R /B 8 0 R >> >> >>",
					pdftest.Stream("", content),
					"<< /Type /Annot /Subtype /Link /Rect [0 0 1 1] >>",
					helvetica, boldFont,
					"<< /Type /Page /Parent 2 0 R /Contents 10 0 R /Resources << /Font << /B 8 0 R >> >> >>",
					pdftest.Stream("", "/P << /MCID 0 >> BDC BT /B 16 Tf 50 650 Td (and more) Tj ET EMC"),
				})
			}
			text := content
			if tt.change != nil {
				old, now := strings.TrimSuffix(tt.change[0], "\nendstream"), strings.TrimSuffix(tt.change[1], "\nendstream")
				if !strings.HasSuffix(text, old) {
					t.Fatalf("the content does not end with %q", old)
				}
				text = strings.TrimSuffix(text, old) + now
			}
			if found := headingLike(t, data(text)); len(found) != tt.want {
				t.Errorf("found %d, want %d: %+v", len(found), tt.want, found)
			}
		})
	}
}

func TestFontFace(t *testing.T) {
	const widths = "/FirstChar 32 /LastChar 32 /Widths [500] /Encoding /WinAnsiEncoding"
	simple := func(name, descriptor string) string {
		return "<< /Type /Font /Subtype /TrueType /BaseFont /" + name + " " + widths + " /FontDescriptor << /MissingWidth 500 /Ascent 900 /Descent -200 " + descriptor + " >> >>"
	}
	for _, tt := range []struct {
		font, name string
		bold       bool
	}{
		{simple("Sample", ""), "Sample", false},
		{simple("Sample-Medium", "/Flags 32 /FontWeight 500"), "Sample-Medium", false},
		{simple("Sample", "/FontWeight 700"), "Sample", true},
		{simple("Sample", "/Flags 262176"), "Sample", true},
		{simple("ABCDEF+Sample,Bold", ""), "Sample,Bold", true},
		{simple("Sample-SemiBoldItalic", ""), "Sample-SemiBoldItalic", true},
		{simple("Sample-Black", ""), "Sample-Black", true},
		{simple("Blackadder", ""), "Blackadder", false},
		{simple("abcdef+Sample", ""), "abcdef+Sample", false},
		{simple("Sam#2Fple", ""), "Sam#2Fple", false},
		{simple(strings.Repeat("N", 300), ""), "", false},
		{"<< /Type /Font /Subtype /Type0 /BaseFont /Sample /Encoding /Identity-H /ToUnicode 6 0 R /DescendantFonts [<< /Type /Font /Subtype /CIDFontType2 /BaseFont /Sample /DW 500 " +
			"/CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /FontDescriptor << /Ascent 900 /Descent -200 /FontWeight 700 >> >>] >>", "Sample", true},
	} {
		text := "(Next steps)"
		if strings.Contains(tt.font, "/Type0") {
			text = "<0041004200430044>"
		}
		const cmap = "begincmap 1 begincodespacerange <0000> <FFFF> endcodespacerange 1 beginbfrange <0000> <00FF> <0000> endbfrange endcmap"
		doc := openGeoDoc(t, pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 3 0 R >>",
			"<< /Type /Pages /Kids [4 0 R] /Count 1 /MediaBox [0 0 595 842] >>",
			"<< /Type /StructTreeRoot /K [<< /S /P /Pg 4 0 R /K 0 >> << /S /P /Pg 4 0 R /K 1 >>] >>",
			"<< /Type /Page /Parent 2 0 R /Contents 5 0 R /Resources << /Font << /R 7 0 R /X 8 0 R >> >> >>",
			pdftest.Stream("", "/P << /MCID 0 >> BDC BT /X 16 Tf 50 700 Td "+text+" Tj ET EMC /P << /MCID 1 >> BDC BT /R 11 Tf 50 600 Td ("+runningText+") Tj ET EMC"),
			pdftest.Stream("", cmap),
			helvetica, tt.font,
		}))
		found, _, err := doc.HeadingLike(t.Context())
		if err != nil || len(found) != 1 || found[0].Font != tt.name || found[0].Bold != tt.bold {
			t.Errorf("%.80s: %+v, %v; want %q, bold %v", tt.font, found, err, tt.name, tt.bold)
		}
	}
	// The size of a Type 3 font does not say how high its text is.
	type3 := "<< /Type /Font /Subtype /Type3 /FontMatrix [1 0 0 1 0 0] /FontBBox [0 0 1 1] /FirstChar 65 /LastChar 66 /Widths [1 1] /CharProcs << >> /Encoding << /Differences [65 /A /B] >> >>"
	if found := headingLike(t, styledPDF([]styled{{text: "AB", font: "X", size: 16}, body(runningText)}, type3)); len(found) != 0 {
		t.Errorf("Type 3: %+v", found)
	}
}

// A document with very many of them is read once, and only the first are kept.
func TestHeadingLikeManyParagraphs(t *testing.T) {
	const extra = 25
	var list []styled
	for i := range maxHeadingLike + extra {
		page := i / 1000
		list = append(list, styled{text: fmt.Sprintf("Section %d here", i), font: "B", size: 16, page: page, y: 700}, styled{text: runningText, size: 11, page: page, y: 600})
	}
	found, more, err := openGeoDoc(t, styledPDF(list, "")).HeadingLike(t.Context())
	if err != nil || len(found) != maxHeadingLike || more != extra {
		t.Fatalf("found %d and %d more, %v", len(found), more, err)
	}
	if first, last := found[0], found[len(found)-1]; first.Page != 1 || last.Page != 10 {
		t.Errorf("not in document order: page %d to %d", first.Page, last.Page)
	}
}

// Any number of elements may name the same content. It is read once.
func TestHeadingLikeSharedContent(t *testing.T) {
	const n = 1000
	content := "/P << /MCID 0 >> BDC " + strings.Repeat("BT /R 11 Tf 50 700 Td ("+runningText+") Tj ET ", n) + "EMC"
	doc := openGeoDoc(t, pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 3 0 R >>",
		"<< /Type /Pages /Kids [4 0 R] /Count 1 /MediaBox [0 0 595 842] >>",
		"<< /Type /StructTreeRoot /K [" + strings.Repeat("<< /S /P /Pg 4 0 R /K 0 >> ", n) + "] >>",
		"<< /Type /Page /Parent 2 0 R /Contents 5 0 R /Resources << /Font << /R 6 0 R >> >> >>",
		pdftest.Stream("", content),
		helvetica,
	}))
	tree, err := doc.Tree(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	geometry, err := doc.ContentGeometry(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	reader := blockReader{geometry: geometry, read: map[*MarkedSequence]bool{}, sizes: map[int]int{}, fonts: map[string]int{}}
	prose := 0
	for _, b := range tree.blocks() {
		if reader.readBlock(b); b.prose {
			prose++
		}
	}
	if prose != 1 || len(reader.read) != 1 {
		t.Errorf("%d paragraphs with running text, %d sequences read", prose, len(reader.read))
	}
}

// The content reader does not read a page to the end when its marked content is nested
// very deeply.
func TestHeadingLikeNestedMarks(t *testing.T) {
	for depth, want := range map[int]int{1: 1, 50: 1, 5000: 0} {
		nested := styled{text: "Next steps", font: "B", size: 16, before: strings.Repeat("/Span BMC ", depth), after: strings.Repeat("EMC ", depth)}
		if found := headingLike(t, styledPDF([]styled{body(runningText), nested, body(runningText)}, "")); len(found) != want {
			t.Errorf("depth %d: found %d, want %d", depth, len(found), want)
		}
	}
}

func TestHeadingLikeStops(t *testing.T) {
	list := []styled{body(runningText), {text: "Next steps", font: "B", size: 16}, body(runningText)}
	for _, cached := range []bool{false, true} {
		doc := openGeoDoc(t, styledPDF(list, ""))
		if cached {
			if _, err := doc.ContentGeometry(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		// Stop at every place where the context is asked.
		for n := 0; ; n++ {
			ctx := &stopAfter{Context: t.Context(), left: n}
			found, more, err := doc.HeadingLike(ctx)
			if err == nil {
				if len(found) != 1 || n < 4 {
					t.Errorf("cached %v: found %d after %d questions", cached, len(found), n)
				}
				break
			}
			if !errors.Is(err, context.Canceled) || found != nil && len(found) != 1 || more != 0 {
				t.Fatalf("cached %v, stopped after %d: %v, %d found", cached, n, err, len(found))
			}
		}
	}
}

package quality_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules/quality"
)

func TestReplacementTextMatchesPage(t *testing.T) {
	const other, number, word, blank = "warn replacement-other-text", "warn replacement-other-number", "warn replacement-other-word", "warn replacement-blank"
	for _, tt := range []struct{ name, shown, given, want string }{
		{"the same", "Total amount 1 250,00", "Total amount 1 250,00", "pass"},
		{"other amount", "Total amount 1 250,00", "Total amount 1 350,00", number},
		{"other date", "1/1/2026 - 12/31/2026", "January 1, 2016 - December 31, 2026", number},
		{"digits exchanged", "Page 12", "Page 21", number},
		{"other word", "The offer is accepted", "The offer is rejected", word},
		{"one word", "Approved", "Declined", word},
		{"another text", "Payment is due before the first day", "See the terms of our partners", other},
		{"cut off", "Invoice covers delivery, assembly and removal", "Invoice covers", other},
		{"blank", "1 371,00", `\n`, blank},
		{"empty", "Annual fee", "", blank},

		// Silent on purpose.
		{"case, spaces and signs", "ANNUAL FEE - 25%", "annual  fee: 25 percent", "pass"},
		{"hyphen at the end of a line", "inter- national", "international", "pass"},
		{"spaces that are missing", "Annualfee", "Annual fee", "pass"},
		{"grouped digits", "1 371,00", "1371.00", "pass"},
		{"year in short", "2019-20", "2019 to 2020", "pass"},
		{"digits one by one", "045648 (08-01-2025)", "Item number 0 4 5 6 4 8, August 1, 2025", "pass"},
		{"number in words", "12 months", "twelve months", "pass"},
		{"unit written out", "10k", "10000", "pass"},
		{"abbreviations", "NC, Inc. Dept", "North Carolina, Incorporated, Department", "pass"},
		{"acronym", "HTML", "Hypertext Markup Language", "pass"},
		{"another acronym", "ASAP", "As soon as possible", "pass"},
		{"form of a word", "Payments", "Payment", "pass"},
		{"more than the page", "Yes", "Yes, this is included", "pass"},
		{"sign", "x", "multiplied by", "pass"},
		{"hyphen", "-", "", "pass"},
	} {
		escape := strings.NewReplacer("(", `\(`, ")", `\)`).Replace
		page := pdftest.Page{Resources: orderFonts, Content: put(0, 20, 300, escape(tt.shown))}
		if got := says(runQualityRule(t, quality.ReplacementTextMatchesPage, orderPDF([]pdftest.Page{page}, []pdftest.Element{{Role: "P", Entries: "/ActualText (" + escape(tt.given) + ")", Content: []int{0}}}))); strings.TrimSuffix(got, " /P[1]") != tt.want {
			t.Errorf("%s: got %s, want %s", tt.name, got, tt.want)
		}
		marks := pdftest.Page{Resources: orderFonts, Content: marked(0, "/Span << /ActualText ("+escape(tt.given)+") >> BDC BT /F 10 Tf 20 300 Td ("+escape(tt.shown)+") Tj ET EMC")}
		if got := says(runQualityRule(t, quality.ReplacementTextMatchesPage, orderPDF([]pdftest.Page{marks}, []pdftest.Element{tag("P", 0)}))); strings.TrimSuffix(got, " /P[1]") != tt.want {
			t.Errorf("%s, in marked content: got %s, want %s", tt.name, got, tt.want)
		}
	}
}

func TestReplacementTextOfWhat(t *testing.T) {
	text := put(0, 20, 300, "Total amount 125") + put(1, 20, 280, "and more")
	const wrong = "(Total amount 175)"
	with := func(role, entries string, content ...int) pdftest.Element {
		return pdftest.Element{Role: role, Entries: entries, Content: content}
	}
	for _, tt := range []orderTest{
		{name: "alternative of a paragraph", content: text, tags: []pdftest.Element{with("P", "/Alt "+wrong, 0)}, want: "warn replacement-other-number /Document[1]/P[1]"},
		{name: "ActualText wins", content: text, tags: []pdftest.Element{with("P", "/ActualText "+wrong+" /Alt (Total amount 125)", 0)}, want: "warn replacement-other-number /Document[1]/P[1]"},
		{name: "text of elements inside", content: text, tags: []pdftest.Element{{Role: "P", Entries: "/ActualText (Total amount 175 and more)", Kids: []pdftest.Element{tag("Span", 0), tag("Span", 1)}}}, want: "warn replacement-other-number /Document[1]/P[1]"},
		{name: "number in a formula", content: text, tags: []pdftest.Element{with("Formula", "/ActualText "+wrong, 0)}, want: "warn replacement-other-number /Document[1]/Formula[1]"},

		// Silent on purpose.
		{name: "no replacement", content: text, tags: []pdftest.Element{tag("P", 0)}, want: "not_applicable"},
		{name: "words of a formula", content: text, tags: []pdftest.Element{with("Formula", "/ActualText (Everything together)", 0)}, want: "pass"},
		{name: "empty alternative", content: text, tags: []pdftest.Element{with("P", "/Alt ()", 0)}, want: "pass"},
		{name: "alternative of a figure", content: text, tags: []pdftest.Element{with("Figure", "/Alt (Logo of 1999)", 0)}, want: "not_applicable"},
		{name: "alternative of a link", content: text, tags: []pdftest.Element{with("Link", "/Alt (Go to page 7)", 0)}, want: "not_applicable"},
		{name: "the outer one is read", content: text, tags: []pdftest.Element{{Role: "P", Entries: "/ActualText (Total amount 125)", Kids: []pdftest.Element{with("Span", "/ActualText "+wrong, 0)}}}, want: "pass"},
		{name: "with an image", content: marked(0, "BT /F 10 Tf 20 300 Td (Total amount 125) Tj ET BI /W 1 /H 1 /CS /G /BPC 8 ID 0 EI"), tags: []pdftest.Element{with("P", "/ActualText "+wrong, 0)}, want: "not_applicable"},
		{name: "invisible text", content: marked(0, "BT 3 Tr /F 10 Tf 20 300 Td (Total amount 125) Tj ET"), tags: []pdftest.Element{with("P", "/ActualText "+wrong, 0)}, want: "not_applicable"},
		{name: "outside the visible page", content: text, entries: "/CropBox [0 0 300 100]", tags: []pdftest.Element{with("P", "/ActualText "+wrong, 0)}, want: "not_applicable"},
		{name: "a reference to nothing", content: text, tags: []pdftest.Element{with("P", "/ActualText "+wrong, 0, 9)}, want: "not_applicable"},
		{name: "marked content that is no Span", content: marked(0, "/P << /ActualText "+wrong+" >> BDC BT /F 10 Tf 20 300 Td (Total amount 125) Tj ET EMC"), tags: []pdftest.Element{tag("P", 0)}, want: "not_applicable"},
		{name: "private", content: text, tags: []pdftest.Element{group("Private", with("P", "/ActualText "+wrong, 0))}, want: "not_applicable"},
		{name: "damaged content", content: text + "EMC", tags: []pdftest.Element{with("P", "/ActualText "+wrong, 0)}, want: "undecided page-content-unreadable page"},
	} {
		tt.run(t, quality.ReplacementTextMatchesPage)
	}
}

// A font that does not say which characters it shows proves nothing.
func TestReplacementTextOfUnknownCharacters(t *testing.T) {
	for encoding, want := range map[string]string{"/WinAnsiEncoding": "warn", "<< /Differences [65 /g1 /g2] >>": "not_applicable", "<< /Differences [65 /uniE001 /uniE002] >>": "not_applicable", "<< /Differences [65 /uni05D0 /uni05D1] >>": "not_applicable"} {
		page := pdftest.Page{Resources: orderFonts, Content: put(0, 20, 300, "ABBA 12")}
		res := runQualityRule(t, quality.ReplacementTextMatchesPage, pdftest.Document([]pdftest.Page{page}, []pdftest.Element{{Role: "P", Entries: "/ActualText (Other 34)", Content: []int{0}}},
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding "+encoding+" >>"))
		if string(res.Outcome) != want {
			t.Errorf("%s: got %s, want %s", encoding, says(res), want)
		}
	}
}

// Many elements share a long text, or one element has many words that the page does not show.
func TestReplacementTextLimits(t *testing.T) {
	words := func(n int, format string) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, format+" ", string(rune('a'+i%26))+string(rune('a'+i/26%26))+string(rune('a'+i/676%26))+string(rune('a'+i/17576%26)))
		}
		return b.String()
	}
	var marks strings.Builder
	var shared []pdftest.Element
	for i := range 5_000 {
		marks.WriteString(put(i, 20, 300, "Short text"))
		shared = append(shared, pdftest.Element{Role: "P", Entries: "/ActualText 9 0 R", Content: []int{i}})
	}
	long := "(" + words(20_000, "x%sy") + ")"
	for _, tt := range []struct {
		name, content string
		tags          []pdftest.Element
	}{
		{"shared", marks.String(), shared},
		{"many words", put(0, 20, 300, words(20_000, "q%sz")), []pdftest.Element{{Role: "P", Entries: "/ActualText 9 0 R", Content: []int{0}}}},
	} {
		doc, err := facts.Open(t.Context(), orderObjects(tt.content, tt.tags, long))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := doc.ContentGeometry(t.Context()); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		res, err := quality.ReplacementTextMatchesPage(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		took := time.Since(start)
		t.Log(tt.name, took, res.Counts)
		if took > 10*time.Second {
			t.Errorf("%s: took %s", tt.name, took)
		}
		if tt.name == "shared" && !hasCode(res, "replacement-text-limit") {
			t.Errorf("%s: no limit in %+v", tt.name, res.Counts)
		}
	}
}

func orderObjects(content string, tags []pdftest.Element, text string) []byte {
	return pdftest.Document([]pdftest.Page{{Resources: orderFonts, Content: content}}, tags, plainHelvetica, text)
}

func hasCode(res rule.Result, code string) bool {
	for _, f := range res.Findings {
		if f.Code == code {
			return true
		}
	}
	return false
}

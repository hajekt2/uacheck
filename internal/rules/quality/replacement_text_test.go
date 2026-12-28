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
	const other, number, blank = "warn replacement-other-text", "warn replacement-other-number", "warn replacement-blank"
	for _, tt := range []struct{ name, shown, given, want string }{
		{"the same", "Total amount 1 250,00", "Total amount 1 250,00", "pass"},
		{"other amount", "Total amount 1 250,00", "Total amount 1 350,00", number},
		{"other date", "1/1/2026 - 12/31/2026", "1/1/2016 - 12/31/2026", number},
		{"digits exchanged", "Page 12", "Page 21", number},
		{"numbers exchanged", "From 12 to 15", "From 15 to 12", number},
		{"other section", "Section 1.2", "Section 1.3", number},
		{"number beside a date", "No. 17 of 04/07/2026", "No. 19 of 07/04/2026", number},
		{"another text", "Payment is due before the first day", "See the terms of our partners", other},
		{"cut off", "Invoice covers delivery, assembly and removal", "Invoice covers", other},
		{"cut off before a number", "Invoice covers delivery, assembly and removal within 45 days", "Invoice covers", other},
		{"name of an object", "The card and the account are described in the agreement between customer and company", "P42#y1 (Grouped Object)", other},
		{"blank", "1 371,00", `\n`, blank},
		{"empty", "Annual fee", "", blank},
		{"digit", "5", "", blank},
		{"letter", "A", "", blank},

		// Silent on purpose.
		{"a digit more", "Total 1250", "Total 125", "pass"},
		{"a zero before the point", "Rate .75%", "Rate 0.75%", "pass"},
		{"other signs", "Total 1.250,50", "Total 1,250.05", "pass"},
		{"day and month exchanged", "Due on 04/07/2026", "Due on 07/04/2026", "pass"},
		{"date with spaces", "04. 07. 2026", "07. 04. 2026", "pass"},
		{"a period exchanged", "01-02-2026 - 03-02-2026", "02-01-2026 - 02-03-2026", "pass"},
		{"one other word", "The offer is accepted", "The offer is rejected", "pass"},
		{"two other words", "Approved today", "Declined yesterday", "pass"},
		{"number in words in a sentence", "Please pay five hundred sixty seven dollars today", "Please pay 567 dollars today", "pass"},
		{"one word many times", "Very very very good", "Excellent", "pass"},
		{"half of the words", "Annual payment every month without interest", "Annual payment every year", "pass"},
		{"acronym for many words", "Web Content Accessibility Guidelines", "WCAG", "pass"},
		{"amount in words", "Total eight hundred fifty seven euro", "Total 857 EUR", "pass"},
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
		{"date in words", "12/25/26", "December 25, 2026", "pass"},
		{"date the other way round", "04/07/2026", "7/4/2026", "pass"},
		{"date with other signs", "2026-12-25", "25.12.2026", "pass"},
		{"date and digits", "July 4, 2026", "04/07/26", "pass"},
		{"year in short beside a date", "12/25/26", "12/25/2026", "pass"},
		{"time", "14:30", "2:30 pm", "pass"},
		{"time without pm", "14:30", "2:30", "pass"},
		{"seconds", "14:30:00", "2:30 pm", "pass"},
		{"other groups", "Total 1.250,50", "Total 1,250.50", "pass"},
		{"zeros at the end", "$1,250.00", "1250 dollars", "pass"},
		{"no decimals", "Total 1250", "Total 1,250.00", "pass"},
		{"Roman number", "Chapter VIII", "Chapter eight", "pass"},
		{"Roman number in digits", "Chapter VIII", "Chapter 8", "pass"},
		{"many acronyms", "NATO NASA HTML", "North Atlantic Treaty Organization National Aeronautics and Space Administration Hypertext Markup Language", "pass"},
		{"acronyms with a number", "HTML CSS3 WCAG", "Hypertext Markup Language Cascading Style Sheets 3 Web Content Accessibility Guidelines", "pass"},
		{"many abbreviations", "Dept. Assn. Intl. Corp.", "Department Association International Corporation", "pass"},
		{"numbers in words", "eight hundred fifty seven", "857", "pass"},
		{"one short word", "due by noon", "due at noon", "pass"},
		{"bullet", "o", "", "pass"},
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
		{name: "beside content that is not there", content: text, tags: []pdftest.Element{with("P", "/ActualText "+wrong, 0), with("P", "/ActualText (Lost)", 9)}, want: "warn replacement-other-number /Document[1]/P[1]"},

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
		{name: "raised number of a note", content: marked(0, "BT /F 10 Tf 20 300 Td (Total amount 125) Tj /F 6 Tf 76 4 Td (3) Tj ET"), tags: []pdftest.Element{with("P", "/ActualText (Total amount 125, note 3)", 0)}, want: "pass"},
		{name: "content of another element", content: text, tags: []pdftest.Element{with("P", "/ActualText (Total amount 125)", 0), with("P", "/ActualText "+wrong, 1, 0)}, want: "pass"},
		{name: "a reference to nothing", content: text, tags: []pdftest.Element{with("P", "/ActualText "+wrong, 0, 9)}, want: "not_applicable"},
		{name: "marked content that is no Span", content: marked(0, "/P << /ActualText "+wrong+" >> BDC BT /F 10 Tf 20 300 Td (Total amount 125) Tj ET EMC"), tags: []pdftest.Element{tag("P", 0)}, want: "not_applicable"},
		{name: "private", content: text, tags: []pdftest.Element{group("Private", with("P", "/ActualText "+wrong, 0))}, want: "not_applicable"},
		{name: "damaged content", content: text + "EMC", tags: []pdftest.Element{with("P", "/ActualText "+wrong, 0)}, want: "undecided page-content-unreadable page"},
		{name: "damaged content after marked content", content: marked(0, "/Span << /ActualText "+wrong+" >> BDC BT /F 10 Tf 20 300 Td (Total amount 125) Tj ET EMC") + "EMC", tags: []pdftest.Element{tag("P", 0)}, want: "undecided page-content-unreadable page"},
	} {
		tt.run(t, quality.ReplacementTextMatchesPage)
	}
}

// A font that does not say which characters it shows proves nothing. Neither does one that says two
// things: then the replacement text may be the repair.
func TestReplacementTextOfDoubtfulCharacters(t *testing.T) {
	const latin = " /FontDescriptor << /Type /FontDescriptor /FontName /Helvetica /Flags 32 /Ascent 800 /Descent -200 /FontBBox [0 -200 1000 800] >> /FirstChar 32 /LastChar 126 /Widths 10 0 R"
	own := strings.Replace(latin, "/Flags 32", "/Flags 4", 1)
	for _, tt := range []struct{ name, font, row, given, want string }{
		{"encoding only", "/Encoding /WinAnsiEncoding", "", "(Total 175)", "warn"},
		{"names without a character", "/Encoding << /Differences [49 /g1 /g2] >>", "", "(Total 175)", "not_applicable"},
		{"private characters", "/Encoding << /Differences [49 /uniE001 /uniE002] >>", "", "(Total 175)", "not_applicable"},
		{"from right to left", "/Encoding << /Differences [49 /uni05D0 /uni05D1] >>", "", "(Total 175)", "not_applicable"},
		{"map that agrees", "/Encoding /WinAnsiEncoding /ToUnicode 9 0 R", "<31> <31> <0031>", "(Total 175)", "warn"},
		{"map with another digit", "/Encoding /WinAnsiEncoding /ToUnicode 9 0 R", "<31> <31> <0039>", "(Total 125)", "not_applicable"},
		{"map and names that differ", "/Encoding << /BaseEncoding /WinAnsiEncoding /Differences [49 /nine] >> /ToUnicode 9 0 R", "<31> <31> <0031>", "(Total 925)", "not_applicable"},
		{"map to a space", "/Encoding /WinAnsiEncoding /ToUnicode 9 0 R", "<31> <31> <0020>", "(Total 225)", "not_applicable"},
		{"map to nothing", "/Encoding /WinAnsiEncoding /ToUnicode 9 0 R", "<31> <31> <0000>", "(Total 225)", "not_applicable"},
		{"map to a space only", "/Encoding /WinAnsiEncoding /ToUnicode 9 0 R" + own, "<31> <31> <0020>", "(Total 225)", "not_applicable"},
		{"map only", "/ToUnicode 9 0 R" + own, "<31> <31> <0031>", "(Total 175)", "warn"},
		{"encoding of a font with signs", "/Encoding /WinAnsiEncoding" + own, "", "(Total 175)", "not_applicable"},
	} {
		page := pdftest.Page{Resources: orderFonts, Content: marked(0, "BT /F 10 Tf 20 300 Td (Total ) Tj (1) Tj (25) Tj ET")}
		font := tt.font
		if !strings.Contains(font, "/FontDescriptor") {
			font += latin
		}
		cmap := strings.Replace(pdftest.ASCIIToUnicode, "<20> <7E> <0020>", tt.row+" <20> <30> <0020> <32> <7E> <0032>", 1)
		cmap = strings.Replace(cmap, "1 beginbfrange", "3 beginbfrange", 1)
		res := runQualityRule(t, quality.ReplacementTextMatchesPage, pdftest.Document([]pdftest.Page{page}, []pdftest.Element{{Role: "P", Entries: "/ActualText " + tt.given, Content: []int{0}}},
			"<< /Type /Font /Subtype /TrueType /BaseFont /Helvetica "+font+" >>", pdftest.Stream("", cmap), "["+strings.Repeat("500 ", 95)+"]"))
		if string(res.Outcome) != tt.want {
			t.Errorf("%s: got %s, want %s", tt.name, says(res), tt.want)
		}
	}
}

// What is not known about one replacement leaves the document undecided beside one that is right.
func TestReplacementTextInADamagedDocument(t *testing.T) {
	page := pdftest.Page{Resources: orderFonts, Content: put(0, 20, 300, "Correct")}
	right := pdftest.Element{Role: "P", Entries: "/ActualText (Correct)", Content: []int{0}}
	for lost, name := range map[string]string{
		"/ActualText (Unknown) /K [<< /Type /MCR /Pg 8 0 R /MCID 2 >>]":   "page-unknown",
		"/ActualText (Unknown) /K [9 << /Type /MCR /Pg 8 0 R /MCID 2 >>]": "page-unknown",
		"/ActualText (Unknown) /K [] /K []":                               "duplicate-key",
	} {
		res := runQualityRule(t, quality.ReplacementTextMatchesPage, orderPDF([]pdftest.Page{page}, []pdftest.Element{right, {Role: "P", Entries: lost}}))
		if res.Outcome != rule.OutcomeUndecided || !hasCode(res, name) {
			t.Errorf("%s: got %s", name, says(res))
		}
	}
}

// The finding is where the text differs, and not where it begins.
func TestReplacementTextOverTwoPages(t *testing.T) {
	first, second := pdftest.Page{Resources: orderFonts, Content: put(0, 20, 300, "Total 42")}, pdftest.Page{Resources: orderFonts, Content: put(0, 20, 300, "Total 97")}
	for given, want := range map[string]string{"Total 42 Total 15": "warn replacement-other-number /P[1] page 2", "Total 15 Total 97": "warn replacement-other-number /P[1]"} {
		tags := []pdftest.Element{{Role: "P", Entries: "/ActualText (" + given + ")", Content: []int{0}, Kids: []pdftest.Element{{Role: "Span", Page: 1, Content: []int{0}}}}}
		if got := says(runQualityRule(t, quality.ReplacementTextMatchesPage, orderPDF([]pdftest.Page{first, second}, tags))); got != want {
			t.Errorf("%s: got %s, want %s", given, got, want)
		}
	}
}

// Any number of references may name the same content, which may be there any number of times.
func TestReplacementTextOfRepeatedContent(t *testing.T) {
	const many = 20_000
	text := put(0, 20, 300, "Text")
	var owners []pdftest.Element
	for range many {
		owners = append(owners, pdftest.Element{Role: "P", Entries: "/ActualText (Text)", Content: []int{0}})
	}
	one := []pdftest.Element{tag("P", make([]int, many)...)}
	for name, tt := range map[string]struct {
		content string
		tags    []pdftest.Element
	}{"one element": {text, one}, "artifacts": {"/Artifact BMC " + text + " EMC ", one}, "many elements": {text, owners}, "many elements for artifacts": {"/Artifact BMC " + text + " EMC ", owners}} {
		doc, err := facts.Open(t.Context(), orderPDF([]pdftest.Page{{Resources: orderFonts, Content: strings.Repeat(tt.content, many)}}, tt.tags))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := doc.ContentGeometry(t.Context()); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if _, _, err := doc.ReplacementTexts(t.Context()); err != nil || time.Since(start) > 2*time.Second {
			t.Errorf("%s: %v after %s", name, err, time.Since(start))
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
		{"many words", put(0, 20, 300, words(9_000, "q%sz")), []pdftest.Element{{Role: "P", Entries: "/ActualText 9 0 R", Content: []int{0}}}},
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
		if !hasCode(res, "replacement-text-limit") || tt.name != "shared" && res.Counts.Passed > 0 {
			t.Errorf("%s: %s %+v", tt.name, says(res), res.Counts)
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

// The same number may be written with the digits of another script.
func TestReplacementTextWithOtherDigits(t *testing.T) {
	page := pdftest.Page{Resources: orderFonts, Content: put(0, 20, 300, "123")}
	tags := []pdftest.Element{{Role: "P", Entries: "/ActualText <FEFF096709680969>", Content: []int{0}}}
	if got := says(runQualityRule(t, quality.ReplacementTextMatchesPage, orderPDF([]pdftest.Page{page}, tags))); got != "pass" {
		t.Error(got)
	}
}

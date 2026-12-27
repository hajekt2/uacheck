package fonts

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

const (
	badValue      = "fail unicode-value-invalid"
	replacedValue = "undecided unicode-value-replaced"
	valueSpaces   = "begincmap 1 begincodespacerange <00> <ff> endcodespacerange "
)

func valuesRule(t *testing.T, data []byte) (string, rule.Result) {
	t.Helper()
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	r, err := UnicodeValues(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	got := string(r.Outcome)
	for i := range r.Findings {
		got += " " + r.Findings[i].Code
		r.Findings[i].RuleID = r.RuleID
	}
	if err := r.Complete(t.Context()); err != nil {
		t.Errorf("%s: %v", got, err)
	}
	return got, r
}

func rows(list ...string) string {
	return fmt.Sprintf("%d beginbfchar %s endbfchar ", len(list), strings.Join(list, " "))
}

func TestUnicodeValues(t *testing.T) {
	const font = type1 + winAnsi + " /ToUnicode 9 0 R"
	for _, tt := range []struct{ name, content, font, stream, want string }{
		{"sound", text("(A)"), font, rows("<41> <0041>") + "endcmap", "pass"},
		{"U+0000", text("(A)"), font, rows("<41> <0000>") + "endcmap", badValue},
		{"U+FEFF", text("(A)"), font, rows("<41> <FEFF>") + "endcmap", badValue},
		{"U+FFFE", text("(A)"), font, rows("<41> <FFFE>") + "endcmap", badValue},
		{"U+FFFD is no value of the clause", text("(A)"), font, rows("<41> <FFFD>") + "endcmap", "pass"},
		{"one of several values", text("(A)"), font, rows("<41> <004100000042>") + "endcmap", badValue},
		{"code that no text shows", text("(A)"), font, rows("<41> <0041>", "<42> <0000>") + "endcmap", badValue},
		{"invisible text", "BT 3 Tr /F 9 Tf (A) Tj ET", font, rows("<41> <0000>") + "endcmap", badValue},
		{"font that no text uses", "BT ET", font, rows("<41> <0000>") + "endcmap", "not_applicable"},
		{"no ToUnicode", text("(A)"), type1 + winAnsi, rows("<41> <0000>") + "endcmap", "not_applicable"},
		{"null ToUnicode", text("(A)"), type1 + winAnsi + " /ToUnicode null", "endcmap", "not_applicable"},
		{"name as ToUnicode", text("(A)"), type1 + winAnsi + " /ToUnicode /Identity-H", "endcmap", "not_applicable"},
		{"empty CMap", text("(A)"), font, "endcmap", "pass"},
		{"later entry for the code", text("(A)"), font, rows("<41> <0000>", "<41> <0041>") + "endcmap", replacedValue},
		{"later entry, and another code", text("(A)"), font, rows("<41> <0000>", "<41> <0041>", "<42> <0000>") + "endcmap", badValue},
		{"later entry with the value", text("(A)"), font, rows("<41> <0041>", "<41> <0000>") + "endcmap", badValue},

		// What is not read can have such a value.
		{"base", text("(A)"), font, rows("<41> <0041>") + "/Other usecmap endcmap", partOfMap},
		{"base, but a failure too", text("(A)"), font, rows("<41> <0000>") + "/Other usecmap endcmap", badValue},
		{"no end", text("(A)"), font, rows("<41> <0000>"), unreadable},
		{"damaged", text("(A)"), font, rows("<41> <0041>") + ") endcmap", unreadable},
		{"unreadable entry", text("(A)"), type1 + winAnsi + " /ToUnicode 10 0 R", "endcmap", unreadable},
	} {
		data := onePage(tt.content, tt.font, "", resources, pdftest.Stream("", valueSpaces+tt.stream), "10 0 R")
		if got, _ := valuesRule(t, data); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
	if got, _ := valuesRule(t, onePage(text("(A)"), font, "", resources, pdftest.Stream("/Filter /FlateDecode", "damaged"))); got != unreadable {
		t.Errorf("data that cannot be decoded: %q", got)
	}
}

// What is not known about the fonts of some text, or about its use, never passes.
func TestUnicodeValuesOfUnknownFonts(t *testing.T) {
	const font = type1 + winAnsi + " /ToUnicode 9 0 R"
	sound, bad := pdftest.Stream("", valueSpaces+rows("<41> <0041>")+"endcmap"), pdftest.Stream("", valueSpaces+rows("<41> <0000>")+"endcmap")
	pattern := func(font string) string {
		return pdftest.Stream("/PatternType 1 /Resources << /Font << /F "+font+" >> >>", show)
	}
	for _, tt := range []struct{ name, want, content, page, cmap, other string }{
		{"text without its font", "undecided text-font-unresolved", text("(A)") + " BT /G 9 Tf (A) Tj ET", "/Resources << /Font << /F 6 0 R /G 10 0 R >> >>", sound, "10 0 R"},
		{"damaged content", "undecided " + facts.WhyPartUnreadable, text("(A)") + " /X Do", "/Resources << /Font << /F 6 0 R >> /XObject << /X 10 0 R >> >>", sound, "10 0 R"},
		{"pattern that may be painted", "undecided " + facts.WhyFontUse, "", "/Resources << /Pattern << /P 10 0 R >> >>", bad, pattern("6 0 R")},
		{"font that has a key twice", "undecided " + facts.WhyUnreadable, "BT /G 9 Tf (A) Tj ET", "/Resources << /Font << /G 10 0 R >> >>", bad, "<< /Type /Font " + font + " /BaseFont /Other >>"},
		{"pattern that may be painted, sound", "pass", "", "/Resources << /Pattern << /P 10 0 R >> >>", sound, pattern("6 0 R")},
	} {
		got, r := valuesRule(t, onePage(tt.content, font, "", tt.page, tt.cmap, tt.other))
		if got != tt.want {
			t.Errorf("%s: got %q, want %q %+v", tt.name, got, tt.want, r.Findings)
		}
	}
}

// The codes that text shows are named before the others. The place is the page of their first use.
func TestUnicodeValuesFindings(t *testing.T) {
	const font = type1 + winAnsi + " /ToUnicode 8 0 R"
	page := func(content int) string {
		return fmt.Sprintf("/Contents %d 0 R /Resources << /Font << /F 7 0 R >> >>", content)
	}
	file := func(rows string) []byte {
		return pdftest.Annotated("", []string{page(9), page(6)}, pdftest.Stream("", text("(AB)")), "<< /Type /Font "+font+" >>",
			pdftest.Stream("", valueSpaces+rows+"endcmap"), pdftest.Stream("", text("(A)")))
	}
	got, r := valuesRule(t, file(rows("<01> <FEFF>", "<02> <0000>", "<42> <0000>")))
	if got != badValue || r.Counts != (rule.Counts{Failed: 1}) {
		t.Fatalf("%s %+v", got, r.Counts)
	}
	f := r.Findings[0]
	if f.Location.Page != 2 || f.Location.Object != "7 0 R" || fmt.Sprint(f.Facts["codes"], f.Facts["unicode_values"], f.Facts["code_count"], f.Facts["used_code_count"]) != "[0x42] [U+0000 U+FEFF] 3 1" {
		t.Errorf("%+v %v", f.Location, f.Facts)
	}
	if _, r = valuesRule(t, file(rows("<01> <FEFF>", "<02> <0000>"))); r.Findings[0].Location.Page != 1 || r.Findings[0].Facts["used_code_count"] != 0 || !strings.Contains(r.Findings[0].Message, "found no text with these codes") {
		t.Errorf("no text shows the codes: %+v", r.Findings[0])
	}
	// The repair of one entry at a time.
	for _, step := range []struct{ rows, want string }{
		{rows("<41> <0000>", "<42> <FFFE>"), badValue},
		{rows("<41> <0041>", "<42> <FFFE>"), badValue},
		{rows("<41> <0041>", "<42> <0042>"), "pass"},
	} {
		if got, _ := valuesRule(t, file(step.rows)); got != step.want {
			t.Errorf("%s: %s", step.rows, got)
		}
	}
}

// Many fonts share one CMap of the largest size, all of whose values fail.
func TestUnicodeValuesOfALargeMap(t *testing.T) {
	var all strings.Builder
	for i := range 256 {
		fmt.Fprintf(&all, "1 beginbfrange <%02x00> <%02xff> [%s] endbfrange ", i, i, strings.Repeat("<0000>", 256))
	}
	const fonts = 200
	var names, use strings.Builder
	var objects []string
	for i := range fonts {
		fmt.Fprintf(&names, "/F%d %d 0 R ", i, 7+i)
		fmt.Fprintf(&use, "/F%d 9 Tf (A) Tj ", i)
		objects = append(objects, "<< /Type /Font "+type1+winAnsi+" /ToUnicode 6 0 R >>")
	}
	data := pdftest.Annotated("", []string{"/Contents 5 0 R /Resources << /Font << " + names.String() + ">> >>"}, append([]string{
		pdftest.Stream("", "BT "+use.String()+"ET"),
		pdftest.Stream("", "begincmap 1 begincodespacerange <0000> <ffff> endcodespacerange "+all.String()+"endcmap"),
	}, objects...)...)
	_, r := valuesRule(t, data)
	if r.Outcome != rule.OutcomeFail || r.Counts.Failed != fonts || r.Findings[0].Facts["code_count"] != 65536 || len(r.Findings[0].Facts["codes"].([]string)) > 10 {
		t.Errorf("%s %+v", r.Outcome, r.Counts)
	}
}

func TestUnicodeValuesStop(t *testing.T) {
	doc, err := facts.Open(t.Context(), onePage(text("(A)"), type1+winAnsi+" /ToUnicode 9 0 R", "", resources, pdftest.Stream("", valueSpaces+rows("<41> <0000>")+"endcmap")))
	if err != nil {
		t.Fatal(err)
	}
	stopped, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := UnicodeValues(stopped, doc); !errors.Is(err, context.Canceled) {
		t.Errorf("stopped: %v", err)
	}
	if r, err := UnicodeValues(t.Context(), doc); err != nil || r.Outcome != rule.OutcomeFail {
		t.Errorf("after the stop: %+v, %v", r, err)
	}
}

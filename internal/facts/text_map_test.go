package facts_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules/fonts"
)

// mappedFonts has a font on each page that shows the codes A and B. The ToUnicode CMap maps
// both, only A on the pages in lacking, and all fonts can share it. The font on the last page
// has none, and the first font has Differences too.
func mappedFonts(pages int, shared bool, lacking ...int) []byte {
	const symbolic = "<< /Type /Font /Subtype /TrueType /BaseFont /F%d /FontDescriptor << /Type /FontDescriptor /Flags 4 >> %s >>"
	list, objects := []string{}, []string{pdftest.Stream("", "BT /F 9 Tf (AB) Tj ET")}
	for i := range pages {
		list = append(list, fmt.Sprintf("/Contents %d 0 R /Resources << /Font << /F %d 0 R >> >>", pages+4, pages+5+2*i))
		last, stream := "42", pages+6+2*i
		for _, n := range lacking {
			if n == i {
				last = "41"
			}
		}
		if shared {
			stream = pages + 6
		}
		entry := fmt.Sprintf("/ToUnicode %d 0 R", stream)
		if i == 0 {
			entry += " /Encoding << /Differences [65 /A /g1] >>"
		} else if i == pages-1 {
			entry = ""
		}
		objects = append(objects, fmt.Sprintf(symbolic, i, entry), pdftest.Stream("", "begincmap 1 begincodespacerange <00> <ff> endcodespacerange 1 beginbfrange <41> <"+last+"> <0041> endbfrange endcmap"))
	}
	return pdftest.Annotated("", list, objects...)
}

func limitedText(t *testing.T, data []byte, notes, maps int) rule.Result {
	t.Helper()
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.LimitText(t.Context(), notes, maps); err != nil {
		t.Fatal(err)
	}
	r, err := fonts.Unicode(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	if e, err := fonts.Embedded(t.Context(), doc); err != nil || e.Outcome != rule.OutcomeFail || len(e.Findings) != e.Counts.Failed {
		t.Errorf("%d and %d steps took something from the pages: %+v, %v", notes, maps, e, err)
	}
	return r
}

// The steps for the text and its CMaps are for the whole document. When they end, the fonts
// that follow are undecided, and a failure that was found or needs none of them stays.
func TestTextSteps(t *testing.T) {
	const pages, enough = 6, 1 << 24
	data := mappedFonts(pages, false, 1)
	if r := limitedText(t, data, enough, enough); r.Counts != (rule.Counts{Passed: 4, Failed: 2}) || len(r.Findings) != 2 {
		t.Fatalf("%+v", r)
	}
	for name, limit := range map[string]func(int) rule.Result{
		facts.WhyCodesUnread: func(steps int) rule.Result { return limitedText(t, data, steps, enough) },
		facts.WhyMapLimit:    func(steps int) rule.Result { return limitedText(t, data, enough, steps) },
	} {
		some, passed := false, 0
		for steps := 0; ; steps++ {
			r := limit(steps)
			undecided := 0
			for _, f := range r.Findings {
				if f.Outcome == rule.OutcomeUndecided {
					undecided++
					if f.Code != name && f.Code != facts.WhyMapPart {
						t.Errorf("%d steps: %s, want %s", steps, f.Code, name)
					}
				}
			}
			if r.Outcome != rule.OutcomeFail || r.Counts.Passed+r.Counts.Failed+undecided != pages || r.Counts.Passed < passed {
				t.Fatalf("%s, %d steps: %+v", name, steps, r)
			}
			passed = r.Counts.Passed
			some = some || undecided > 0 && r.Counts.Failed == 2
			if undecided == 0 {
				if !some || r.Counts != (rule.Counts{Passed: 4, Failed: 2}) {
					t.Errorf("%s, %d steps: %+v", name, steps, r)
				}
				break
			}
			if steps == 10_000 {
				t.Fatalf("%s: %+v", name, r)
			}
		}
	}
}

// Fonts that share a CMap read it once.
func TestSharedUnicodeMap(t *testing.T) {
	const enough = 1 << 24
	needed := func(data []byte) int {
		for steps := 0; steps < 100_000; steps++ {
			if r := limitedText(t, data, enough, steps); len(r.Findings) == 1 {
				return steps
			}
		}
		t.Fatal("never enough steps")
		return 0
	}
	one, shared := needed(mappedFonts(2, true)), needed(mappedFonts(5, true))
	if one < 5 || shared != one {
		t.Errorf("%d steps for one font, %d for four", one, shared)
	}
	if own := needed(mappedFonts(5, false)); own <= 2*one {
		t.Errorf("%d steps for four CMaps, %d for one", own, one)
	}
}

type stopping struct {
	context.Context
	left int
}

func (c *stopping) Err() error {
	if c.left--; c.left < 0 {
		return context.Canceled
	}
	return nil
}

// A stop at any place is no property of the file, and the next question gets the full answer.
func TestStopWhileReadingTextMaps(t *testing.T) {
	data := mappedFonts(3, false, 1)
	for left := 0; ; left++ {
		doc, err := facts.Open(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := doc.Fonts(t.Context()); err != nil {
			t.Fatal(err)
		}
		_, err = fonts.Unicode(&stopping{t.Context(), left}, doc)
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		r, again := fonts.Unicode(t.Context(), doc)
		if again != nil || r.Counts != (rule.Counts{Passed: 1, Failed: 2}) || len(r.Findings) != 2 {
			t.Fatalf("after %d questions: %+v, %v", left, r, again)
		}
		if err == nil {
			if left < 5 {
				t.Errorf("only %d questions", left)
			}
			return
		}
	}
}

// A font that needs no ToUnicode CMap by its glyph names is only known to be one while the
// codes of all its text are known, also of text that an ActualText replaces (ISO 14289-1,
// 7.21.7). Each case is read with every number of steps up to enough.
func TestTextStepsAndGlyphNames(t *testing.T) {
	const (
		type1    = "/Subtype /Type1 /BaseFont /Sample /FontDescriptor << /Flags 32 >> /Encoding "
		bad      = "<< /Differences [65 /A /g1] >>"
		winAnsi  = "<< /BaseEncoding /WinAnsiEncoding /Differences [65 /A /g1] >>"
		listed   = "<< /BaseEncoding /WinAnsiEncoding /Differences [65 /A /A] >>"
		trueType = "/Subtype /TrueType /BaseFont /Sample /FontDescriptor << /Flags 32 >> /Encoding << /Differences [65 /g1 /g2] >>"
		noMap    = "fail " + "unicode-map-missing"
		unread   = "undecided " + facts.WhyCodesUnread
	)
	replaced := func(codes ...string) string {
		text := "/Span << /ActualText (x) >> BDC "
		for _, c := range codes {
			text += "BT /F 9 Tf " + c + " Tj ET "
		}
		return text + "EMC"
	}
	for _, tt := range []struct {
		name, font, content string
		full                string
		early               []string // the other answers with fewer steps
	}{
		{"bad name after good text", type1 + bad, replaced("(A)", "(B)"), noMap, []string{unread}},
		{"bad name before good text", type1 + bad, replaced("(B)", "(A)"), noMap, []string{unread}},
		{"only listed names", type1 + "<< /Differences [65 /A /A] >>", replaced("(A)", "(B)"), "pass", []string{unread}},
		{"plain text", type1 + bad, "BT /F 9 Tf (A) Tj (B) Tj ET", noMap, []string{unread}},
		{"Type 3", "/Subtype /Type3 /CharProcs << >> /Encoding " + bad, replaced("(A)", "(B)"), noMap, []string{unread}},
		{"predefined base and a name that is not listed", type1 + winAnsi, replaced("(A)", "(B)"), "undecided predefined-encoding-changed", []string{unread}},
		{"predefined base and listed names", type1 + listed, replaced("(A)", "(B)"), "pass", []string{unread}},
		{"non-symbolic TrueType", trueType, replaced("(A)", "(B)"), "pass", []string{unread}},
	} {
		data := pdftest.Annotated("", []string{"/Contents 5 0 R /Resources << /Font << /F 6 0 R >> >>"}, pdftest.Stream("", tt.content), "<< /Type /Font "+tt.font+" >>")
		seen := map[string]bool{}
		for steps := range 200 {
			doc, err := facts.Open(t.Context(), data)
			if err != nil {
				t.Fatal(err)
			}
			if err := doc.LimitText(t.Context(), steps, 1<<20); err != nil {
				t.Fatal(err)
			}
			r, err := fonts.Unicode(t.Context(), doc)
			if err != nil {
				t.Fatal(err)
			}
			got := string(r.Outcome)
			for _, f := range r.Findings {
				got += " " + f.Code
			}
			seen[got] = true
			// With a proven exemption, only the question about the ActualText is left open.
			if tt.full == "pass" && strings.Contains(tt.font, "BaseEncoding") || tt.name == "non-symbolic TrueType" {
				for _, f := range r.Findings {
					if !strings.HasPrefix(f.Message, "Clause 7.2: ") {
						t.Fatalf("%s with %d steps: %q", tt.name, steps, f.Message)
					}
				}
			}
			if got != tt.full && !slices.Contains(tt.early, got) {
				t.Fatalf("%s with %d steps: %q", tt.name, steps, got)
			}
			if steps == 199 && got != tt.full {
				t.Errorf("%s: %q, want %q", tt.name, got, tt.full)
			}
		}
		for _, want := range tt.early {
			if !seen[want] {
				t.Errorf("%s: never %q, only %v", tt.name, want, seen)
			}
		}
	}
}

// A Differences array that was not read to its end settles nothing about a font with a
// predefined base.
func TestNameStepsOfAPredefinedBase(t *testing.T) {
	data := pdftest.Annotated("", []string{"/Contents 5 0 R /Resources << /Font << /F 6 0 R >> >>"},
		pdftest.Stream("", "/Span << /ActualText (x) >> BDC BT /F 9 Tf (AB) Tj ET EMC"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Sample /Encoding << /BaseEncoding /WinAnsiEncoding /Differences [65 /g1 /g2] >> >>")
	for steps := range 10 {
		doc, err := facts.Open(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		if err := doc.LimitText(t.Context(), 1<<20, steps); err != nil {
			t.Fatal(err)
		}
		r, err := fonts.Unicode(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		want := facts.WhyMapLimit
		if steps >= 3 {
			want = "predefined-encoding-changed"
		}
		if len(r.Findings) != 1 || r.Findings[0].Code != want {
			t.Errorf("%d steps: %+v, want %s", steps, r, want)
		}
	}
}

// Without the steps for a CMap nobody knows whether it has a value that ISO 14289-1, 7.21.7,
// rules out. A stop at any place leaves nothing behind.
func TestInvalidUnicodeValuesStepsAndStop(t *testing.T) {
	data := pdftest.Annotated("", []string{"/Contents 5 0 R /Resources << /Font << /F 6 0 R >> >>"}, pdftest.Stream("", "BT /F 9 Tf (A) Tj ET"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Sample /Encoding /WinAnsiEncoding /ToUnicode 7 0 R >>",
		pdftest.Stream("", "begincmap 1 begincodespacerange <00> <ff> endcodespacerange 1 beginbfchar <41> <0000> endbfchar endcmap"))
	open := func() *facts.Document {
		doc, err := facts.Open(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	seen := map[rule.Outcome]bool{}
	for steps := 0; !seen[rule.OutcomeFail]; steps += 10 {
		doc := open()
		if err := doc.LimitText(t.Context(), 1<<20, steps); err != nil {
			t.Fatal(err)
		}
		r, err := fonts.UnicodeValues(t.Context(), doc)
		if err != nil || r.Outcome != rule.OutcomeFail && (r.Outcome != rule.OutcomeUndecided || r.Findings[0].Code != facts.WhyMapLimit) {
			t.Fatalf("%d steps: %+v, %v", steps, r, err)
		}
		seen[r.Outcome] = true
	}
	if !seen[rule.OutcomeUndecided] {
		t.Error("no number of steps is too small")
	}
	for left := 0; ; left++ {
		doc := open()
		_, err := fonts.UnicodeValues(&stopping{t.Context(), left}, doc)
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		if r, again := fonts.UnicodeValues(t.Context(), doc); again != nil || r.Outcome != rule.OutcomeFail || r.Counts.Failed != 1 {
			t.Fatalf("after %d questions: %+v, %v", left, r, again)
		}
		if err == nil {
			return
		}
	}
}

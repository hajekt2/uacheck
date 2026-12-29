package engine

import (
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func TestTextContrastCatalogueAndExecutionOrder(t *testing.T) {
	catalogue, err := rule.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	defs := catalogue.Definitions()
	if len(defs) != 152 {
		t.Fatalf("catalogue has %d rules, want 152", len(defs))
	}
	if len(rules) != 152 {
		t.Fatalf("got %d rules with a check, want 152", len(rules))
	}
	doc, err := facts.Open(t.Context(), contrastFile(-300, "0 g BT /Text 12 Tf 10 50 Td (Hi) Tj ET"))
	if err != nil {
		t.Fatal(err)
	}
	ordered := runOrder(rules)
	if len(ordered) != len(defs) {
		t.Fatalf("execution list has %d rules, want %d", len(ordered), len(defs))
	}
	if got := ordered[len(ordered)-1].ID; got != "text-contrast" {
		t.Errorf("last executed rule is %q, want text-contrast", got)
	}
	results, err := Run(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != len(defs) {
		t.Fatalf("Run returned %d results, want %d", len(results), len(defs))
	}
	for i, def := range defs {
		if results[i].RuleID != def.ID {
			t.Fatalf("result %d is %q, want catalogue entry %q", i, results[i].RuleID, def.ID)
		}
	}
}

// contrastFile has one page for each content. The fonts /Text and /Bold reach 0.7 of
// their size above the baseline and 0.3 below it. The sign of descent is the one in
// the font descriptor. Every character is half as wide as its size.
func contrastFile(descent int, contents ...string) []byte {
	font := func(name string) string {
		return "<< /Type /Font /Subtype /TrueType /BaseFont /" + name + " /Encoding /WinAnsiEncoding /ToUnicode 4 0 R /FirstChar 32 /LastChar 126 /Widths [" + strings.Repeat("500 ", 95) + "]" +
			fmt.Sprintf(" /FontDescriptor << /Type /FontDescriptor /FontName /%s /Flags 32 /Ascent 700 /Descent %d /CapHeight 700 /StemV 80 /FontFile2 3 0 R >> >>", name, descent)
	}
	var kids string
	var pages []string
	for i, content := range contents {
		kids += fmt.Sprintf("%d 0 R ", 5+2*i)
		pages = append(pages, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /Contents %d 0 R >>", 6+2*i), pdftest.Stream("", content))
	}
	return pdftest.Serialize(append([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d /MediaBox [0 0 600 800] /Resources << /Font << /Text %s /Bold %s >> >> >>", kids, len(contents), font("Sample"), font("Sample-Bold")),
		// The background is drawn without the text, so the check needs no real program.
		pdftest.Stream("", "no program"),
		pdftest.Stream("", " begincmap 1 begincodespacerange <00> <FF> endcodespacerange 1 beginbfrange <20> <7E> <0020> endbfrange endcmap "),
	}, pages...))
}

// paint fills the page between two heights.
func paint(from, to int) string { return fmt.Sprintf("0 g 0 %d 600 %d re f\n", from, to-from) }

// The background of a character is looked at in three rows, which are a quarter, a half
// and three quarters up its box. The black character here is 40 points high. Its box
// goes from 12 points below the baseline at 40 up to 68, and the rows are at 38, 48 and
// 58. One black row leaves enough contrast, two do not. So the paint below the baseline
// decides, and only if the box includes the descender. A font can give the depth of the
// descender as a positive number, against ISO 32000-1, table 122.
func TestContrastBelowTheBaseline(t *testing.T) {
	const text = "0 g BT /Text 40 Tf 100 40 Td (g) Tj ET\n"
	pass, warn := rule.Counts{Passed: 1}, rule.Counts{Warned: 1}
	for _, descent := range []int{-300, 300} {
		for _, tt := range []struct {
			name       string
			background string
			want       rule.Counts
		}{
			{"nothing painted", "", pass},
			{"painted from the baseline up", paint(40, 53), pass},
			{"painted from below the baseline up", paint(33, 53), warn},
			{"painted only below the baseline", paint(0, 40), pass},
			// Without the descender all rows would be in this paint.
			{"painted behind the upper half", paint(54, 68), pass},
			{"painted everywhere", paint(0, 800), warn},
		} {
			got := outcomeOf(t, contrastFile(descent, tt.background+text), "text-contrast")
			if got.Counts != tt.want {
				t.Errorf("descent %d, %s: %s %+v %+v, want %+v", descent, tt.name, got.Outcome, got.Counts, got.Findings, tt.want)
			}
			if tt.want.Warned > 0 {
				if got.Outcome != rule.OutcomeWarn || len(got.Findings) != 1 {
					t.Errorf("descent %d, %s: got %s with %d findings, want warn with 1 finding", descent, tt.name, got.Outcome, len(got.Findings))
					continue
				}
				f := got.Findings[0]
				if f.Outcome != rule.OutcomeWarn || f.Code != "low-contrast" || f.Location.On != rule.OnPage || f.Location.Page != 1 || f.Location.BBox == nil {
					t.Errorf("descent %d, %s: unexpected finding %+v", descent, tt.name, f)
				}
			}
		}
	}
}

// Every text counts once, whatever the others give. Text that nobody has to read does
// not count. Each low-contrast run emits a located warning with page, bbox, and
// contrast facts, with unique IDs and no leaked raw text.
func TestContrastCountsEveryText(t *testing.T) {
	// The contrast of a middle gray with white is 4.0, between the limits for small and
	// for large text.
	const (
		black, middle, light, white = "0 g", "0.5 g", "0.8 g", "1 g"
		panel                       = "0 g 0 700 600 100 re f\n"
	)
	var mixed, repaired strings.Builder
	var want rule.Counts
	show := func(colour, font string, size, x, y int, passes bool) {
		text := fmt.Sprintf("BT /%s %d Tf %d %d Td (sample) Tj ET\n", font, size, x, y)
		mixed.WriteString(colour + " " + text)
		if passes {
			want.Passed++
			repaired.WriteString(colour + " " + text)
			return
		}
		want.Warned++
		if y > 700 {
			repaired.WriteString(white + " " + text)
		} else {
			repaired.WriteString(black + " " + text)
		}
	}
	both := func(s string) { mixed.WriteString(s); repaired.WriteString(s) }

	both(panel)
	show(white, "Text", 12, 10, 750, true)
	show(black, "Text", 12, 110, 750, false)
	show(middle, "Text", 12, 10, 650, false)
	show(middle, "Text", 24, 110, 650, true)
	show(middle, "Bold", 12, 210, 650, false)
	show(middle, "Bold", 16, 310, 650, true)
	show(light, "Text", 24, 410, 650, false)
	both("/Artifact BMC 0.8 g BT /Text 12 Tf 10 620 Td (sample) Tj ET EMC\n")
	both("0.8 g BT /Text 12 Tf 110 620 Td (   ) Tj ET\n")
	both("0.8 g BT /Text 12 Tf 3 Tr 210 620 Td (sample) Tj 0 Tr ET\n")
	const rows, columns = 60, 20
	for i := range rows * columns {
		colour := black
		if i%9 == 0 {
			colour = light
		}
		show(colour, "Text", 6, 10+29*(i%columns), 10+10*(i/columns), i%9 != 0)
	}
	page := rule.Counts{Passed: 3 + 1066, Warned: 4 + 134}
	if want != page {
		t.Fatalf("the page has %+v, want %+v", want, page)
	}

	// The last page has one text more, and only the paint below its baseline is wrong.
	descender := paint(33, 53) + "0 g BT /Bold 40 Tf 100 40 Td (g) Tj ET\n"
	for _, descent := range []int{-300, 300} {
		got := outcomeOf(t, contrastFile(descent, mixed.String(), mixed.String(), descender), "text-contrast")
		if want := (rule.Counts{Passed: 2 * page.Passed, Warned: 2*page.Warned + 1}); got.Outcome != rule.OutcomeWarn || got.Counts != want {
			t.Errorf("descent %d: %s %+v, want warn %+v", descent, got.Outcome, got.Counts, want)
		}
		if len(got.Findings) != got.Counts.Warned {
			t.Errorf("descent %d: got %d findings, want %d", descent, len(got.Findings), got.Counts.Warned)
		}
		seenIDs := map[string]bool{}
		for _, f := range got.Findings {
			if f.Outcome != rule.OutcomeWarn || f.Code != "low-contrast" {
				t.Errorf("descent %d: unexpected finding outcome/code %+v", descent, f)
			}
			if f.Location.On != rule.OnPage || f.Location.Page < 1 || f.Location.Page > 3 || f.Location.BBox == nil {
				t.Errorf("descent %d: expected located page+bbox finding, got %+v", descent, f.Location)
			}
			if f.Location.Text != "" || strings.Contains(f.Message, "sample") {
				t.Errorf("descent %d: leaked raw text in finding %+v", descent, f)
			}
			if !f.IDMayMove {
				t.Errorf("descent %d: expected IDMayMove=true on %+v", descent, f)
			}
			if seenIDs[f.ID] {
				t.Errorf("descent %d: duplicate finding ID %s", descent, f.ID)
			}
			seenIDs[f.ID] = true
			if _, ok := f.Facts["contrast_ratio"]; !ok {
				t.Errorf("descent %d: missing contrast_ratio fact in %+v", descent, f.Facts)
			}
			if _, ok := f.Facts["required_ratio"]; !ok {
				t.Errorf("descent %d: missing required_ratio fact in %+v", descent, f.Facts)
			}
			if _, ok := f.Facts["large_text"]; !ok {
				t.Errorf("descent %d: missing large_text fact in %+v", descent, f.Facts)
			}
		}
		// Last finding is on page 3 (the 40pt bold descender run).
		last := got.Findings[len(got.Findings)-1]
		if last.Location.Page != 3 || last.Facts["large_text"] != true || last.Facts["required_ratio"] != 3.0 {
			t.Errorf("descent %d: unexpected page-3 finding %+v", descent, last)
		}
		got = outcomeOf(t, contrastFile(descent, repaired.String(), repaired.String()), "text-contrast")
		if want := (rule.Counts{Passed: 2 * (page.Passed + page.Warned)}); got.Outcome != rule.OutcomePass || got.Counts != want || len(got.Findings) != 0 {
			t.Errorf("descent %d, repaired: %s %+v %+v, want pass %+v", descent, got.Outcome, got.Counts, got.Findings, want)
		}
	}
}

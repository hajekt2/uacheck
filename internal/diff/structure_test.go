package diff

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/report"
	"ua1.dev/uacheck/internal/rule"
)

// headings reads "H1 Annual report | H2 Costs". The place in the list is the page.
func headings(text string) *report.File {
	f := complete(passed(conformanceRule))
	s := f.Structure
	s.HeadingLevels = map[string]int{}
	for i, part := range strings.Split(text, "|") {
		if part = strings.TrimSpace(part); part == "" {
			continue
		}
		level, text, _ := strings.Cut(part, " ")
		s.Outline = append(s.Outline, report.Heading{Level: level, Text: text, Page: i + 1})
		s.HeadingLevels[level]++
		s.Headings++
	}
	return f
}

func written(s *StructureChange) string {
	if s == nil {
		return ""
	}
	var parts []string
	write := func(name string, list []report.Heading) {
		for _, h := range list {
			parts = append(parts, strings.TrimSpace(name+" "+h.Level+" "+h.Text))
		}
	}
	write("lost", s.LostHeadings)
	write("unread", s.UncertainHeadings)
	write("added", s.AddedHeadings)
	for _, c := range append(slices.Clone(s.MovedHeadings), s.ChangedHeadings...) {
		name := c.Change
		if name == "" {
			name = "moved"
		}
		parts = append(parts, fmt.Sprintf("%s %s %s>%s %s", name, c.Before.Level, c.Before.Text, c.After.Level, c.After.Text))
	}
	return strings.Join(parts, "; ")
}

func TestCompareHeadings(t *testing.T) {
	const three = "H1 Report | H2 Costs | H2 Terms"
	for _, tt := range []struct {
		name, before, now, want string
		lost, uncertain         int
		status                  Status
	}{
		{"same", three, three, "", 0, 0, Unchanged},
		{"only on another page", three, " | H1 Report | | H2 Costs | H2 Terms", "", 0, 0, Unchanged},
		{"lost at the end", three, "H1 Report | H2 Costs", "lost H2 Terms", 1, 0, Regressed},
		{"lost in the middle", three, "H1 Report | H2 Terms", "lost H2 Costs", 1, 0, Regressed},
		{"all lost", three, "", "lost H1 Report; lost H2 Costs; lost H2 Terms", 3, 0, Regressed},
		{"lost of several with the same text", "H1 A | H2 Details | H1 B | H2 Details | H1 C | H2 Details", "H1 A | H1 B | H2 Details | H1 C | H2 Details", "lost H2 Details", 1, 0, Regressed},
		{"lost here and new elsewhere", three + " | H2 End", "H1 Report | H2 Terms | H2 End | H2 Annex", "lost H2 Costs; added H2 Annex", 1, 0, Regressed},
		{"lost here and the same text new elsewhere", "H1 A | H2 Details | H1 B | H2 Details | H1 C", "H1 A | H1 B | H2 Details | H1 C | H2 Details", "moved H2 Details>H2 Details", 0, 0, Changed},
		{"chapters that share a heading change places", "H1 A | H2 Overview | H2 Prices | H1 B | H2 Overview | H2 Terms", "H1 B | H2 Overview | H2 Terms | H1 A | H2 Overview | H2 Prices",
			"moved H1 A>H1 A; moved H2 Overview>H2 Overview; moved H2 Prices>H2 Prices", 0, 0, Changed},
		{"three chapters change places", "H1 A | H2 Overview | H1 B | H2 Overview | H1 C | H2 Overview", "H1 C | H2 Overview | H1 B | H2 Overview | H1 A | H2 Overview",
			"moved H1 A>H1 A; moved H1 C>H1 C", 0, 0, Changed},
		{"chapters change places and one shared heading is lost", "H1 A | H2 Overview | H1 B | H2 Overview", "H1 B | H1 A | H2 Overview",
			"lost H2 Overview; moved H1 A>H1 A", 1, 0, Regressed},
		{"added", "H1 Report", "H1 Report | H2 Costs", "added H2 Costs", 0, 0, Changed},
		{"moved", three, "H1 Report | H2 Terms | H2 Costs", "moved H2 Costs>H2 Costs", 0, 0, Changed},
		{"other level", three, "H1 Report | H3 Costs | H2 Terms", "level H2 Costs>H3 Costs", 0, 0, Changed},
		{"other number", "H1 Invoice 2026-01 | H2 Costs", "H1 Invoice  2026-02 | H2 Costs", "text H1 Invoice 2026-01>H1 Invoice  2026-02", 0, 0, Changed},
		{"other words", three, "H1 Report | H2 Prices | H2 Terms", "replaced H2 Costs>H2 Prices", 0, 1, Uncertain},
		{"no text any more", three, "H1 Report | H2 | H2 Terms", "unknown H2 Costs>H2 ", 0, 1, Uncertain},
		{"no text in either", "H1 Report | H2 | H2 Terms", "H1 Report | H2 | H2 Terms", "unknown H2 >H2 ", 0, 1, Uncertain},
		{"no text and another level", "H1 Report | H2 | H2 Terms", "H1 Report | H3 | H2 Terms", "unknown H2 >H3 ", 0, 1, Uncertain},
		{"no text, one lost and one new elsewhere", "H1 Report | H2 | H2 Terms", "H1 Report | H2 Terms | H3", "unknown H2 >H3 ", 0, 1, Uncertain},
		{"no text and lost", "H1 Report | H2 | H2 Terms", "H1 Report | H2 Terms", "lost H2", 1, 0, Regressed},
		{"no text does not show where the others are", "H1 Report | H2 Costs | H2", "H1 Report | H2 | H2 Prices", "replaced H2 Costs>H2 Prices; unknown H2 >H2 ", 0, 2, Uncertain},
		{"no text and new", "H1 Report | H2 Terms", "H1 Report | H2 | H2 Terms", "added H2", 0, 0, Changed},
		{"text partly unreadable", "H1 Report | H2 \ufffdosts | H2 Terms", "H1 Report | H2 \ufffdosts | H2 Terms", "unknown H2 \ufffdosts>H2 \ufffdosts", 0, 1, Uncertain},
		{"text partly unreadable and other numbers", "H1 Report \ufffd 1", "H1 Report \ufffd 2", "unknown H1 Report \ufffd 1>H1 Report \ufffd 2", 0, 1, Uncertain},
		{"only numbers", "H1 2024", "H1 17", "replaced H1 2024>H1 17", 0, 1, Uncertain},
		{"a letter and other numbers", "H1 Q1 2024", "H1 Q2 2025", "text H1 Q1 2024>H1 Q2 2025", 0, 0, Changed},
		{"other punctuation", "H1 Costs, 1st (draft)", "H1 costs 2st - Draft", "text H1 Costs, 1st (draft)>H1 costs 2st - Draft", 0, 0, Changed},
		{"other symbol", "H1 C++ guide", "H1 C# guide", "replaced H1 C++ guide>H1 C# guide", 0, 1, Uncertain},
		{"sign is gone", "H1 C# guide", "H1 C guide", "replaced H1 C# guide>H1 C guide", 0, 1, Uncertain},
		{"other currency", "H1 Costs in €", "H1 Costs in $", "replaced H1 Costs in €>H1 Costs in $", 0, 1, Uncertain},
		{"other vowel marks", "H1 दिन", "H1 दान", "replaced H1 दिन>H1 दान", 0, 1, Uncertain},
		{"other number with vowel marks", "H1 दिन १", "H1 दिन २", "text H1 दिन १>H1 दिन २", 0, 0, Changed},
		{"other words and another level", three, "H1 Report | H3 Prices | H2 Terms", "lost H2 Costs; added H3 Prices", 1, 0, Regressed},
		{"two for one", three, "H1 Report | H2 Prices", "lost H2 Terms; replaced H2 Costs>H2 Prices", 1, 1, Regressed},
	} {
		t.Run(tt.name, func(t *testing.T) {
			before, now := headings(tt.before), headings(tt.now)
			f := Compare("a.pdf", before, now, Options{})
			s := f.Structure
			if f.Status != tt.status || written(s) != tt.want {
				t.Fatalf("%s: %s, want %s", f.Status, written(s), tt.want)
			}
			if s != nil && (s.HeadingsLost != tt.lost || s.HeadingsUncertain != tt.uncertain || s.Compared != ComparedHeadings) {
				t.Errorf("%+v", s)
			}

			// What the candidate could not read may still have the heading.
			now.Structure.Incomplete = "object-missing"
			f = Compare("a.pdf", before, now, Options{})
			if f.Status != Uncertain || slices.Contains(f.Regressions, LostHeading) || !slices.Contains(f.Uncertainties, StructureNotAssessed) {
				t.Errorf("incomplete candidate: %s %q %q", f.Status, f.Regressions, f.Uncertainties)
			}
			if s := f.Structure; s != nil && (s.HeadingsLost != 0 || len(s.LostHeadings) != 0 || s.HeadingsUncertain != tt.lost+tt.uncertain || len(s.UncertainHeadings) != tt.lost) {
				t.Errorf("incomplete candidate: %+v", s)
			}
		})
	}
}

// Without the lists or the text less can be said, and nothing that would be wrong.
func TestCompareHeadingsWithLess(t *testing.T) {
	const three = "H1 Report | H2 Costs | H2 Terms"
	short := func(f *report.File) *report.File { f.Structure.Outline = nil; return f }
	noText := func(f *report.File) *report.File {
		f.Structure.NoText, f.Structure.Outline = true, withoutText(f.Structure.Outline)
		return f
	}
	none := func(f *report.File) *report.File { f.Structure = nil; return f }
	cut := func(f *report.File) *report.File {
		f.Structure.Outline, f.Structure.OutlineOmitted = f.Structure.Outline[:1], f.Structure.Headings-1
		return f
	}
	for _, tt := range []struct {
		name            string
		before, now     *report.File
		status          Status
		lost, uncertain int
		want, warning   string
	}{
		{"numbers only, lost", headings(three), short(headings("H1 Report | H2 Costs")), Regressed, 1, 0, "", "headings-not-listed"},
		{"numbers only, same", short(headings(three)), short(headings(three)), Uncertain, 0, 0, "", "headings-not-listed"},
		{"numbers only, other level", short(headings(three)), short(headings("H1 A | H2 B | H3 C")), Uncertain, 0, 0, "", "headings-not-listed"},
		{"numbers only, more", headings(three), short(headings(three + " | H2 D")), Uncertain, 0, 0, "", "headings-not-listed"},
		{"numbers only, none before", short(headings("")), short(headings(three)), Changed, 0, 0, "", "headings-not-listed"},
		{"list cut", cut(headings(three)), headings("H1 Report"), Regressed, 2, 0, "", "headings-not-listed"},
		{"no text in one, same", noText(headings(three)), headings(three), Uncertain, 0, 3, "unknown H1 >H1 ; unknown H2 >H2 ; unknown H2 >H2 ", "heading-text-not-compared"},
		{"no text, lost", headings(three), noText(headings("H1 Report | H2 Terms")), Regressed, 1, 2, "lost H2; unknown H1 >H1 ; unknown H2 >H2 ", "heading-text-not-compared"},
		{"no text, other level", noText(headings(three)), noText(headings("H1 Report | H3 Costs | H2 Terms")), Uncertain, 0, 3, "unknown H1 >H1 ; unknown H2 >H3 ; unknown H2 >H2 ", "heading-text-not-compared"},
		{"no text, order", noText(headings("H1 A | H2 B | H3 C")), noText(headings("H1 A | H3 C | H2 B")), Uncertain, 0, 3, "unknown H1 >H1 ; unknown H2 >H2 ; unknown H3 >H3 ", "heading-text-not-compared"},
		{"no text, one lost and one new", noText(headings("H1 A | H2 B")), noText(headings("H1 A | H3 C")), Uncertain, 0, 2, "unknown H1 >H1 ; unknown H2 >H3 ", "heading-text-not-compared"},
		{"text not readable", headings("H1 A | H2"), headings("H1 A | H2"), Uncertain, 0, 1, "unknown H2 >H2 ", "heading-text-unreadable"},
		{"old baseline", none(headings(three)), headings(three), Uncertain, 0, 0, "", "structure-not-compared"},
		{"old candidate", headings(three), none(headings(three)), Uncertain, 0, 0, "", "structure-not-compared"},
		{"both old", none(headings(three)), none(headings(three)), Uncertain, 0, 0, "", "structure-not-compared"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := Compare("a.pdf", tt.before, tt.now, Options{})
			s := f.Structure
			if s == nil {
				s = &StructureChange{}
			}
			if f.Status != tt.status || s.HeadingsLost != tt.lost || s.HeadingsUncertain != tt.uncertain || written(s) != tt.want {
				t.Errorf("%s: %+v, %q", f.Status, s, written(s))
			}
			var codes []string
			for _, w := range f.Warnings {
				codes = append(codes, w.Code)
			}
			if strings.Join(codes, " ") != tt.warning {
				t.Errorf("warnings %q", codes)
			}
		})
	}
}

// A longer number moves the end of a text that is cut. That alone is no other wording.
func TestCompareCutHeadings(t *testing.T) {
	const long = "Conditions for the delivery of goods and services to customers abroad"
	cut := func(text string) string { return string([]rune(text)[:min(len([]rune(text)), rule.MaxLocationText)]) }
	for name, tt := range map[string]struct{ before, now, kind string }{
		"one digit more":               {"9 " + long, "10 " + long, HeadingText},
		"one digit less":               {"10 " + long, "9 " + long, HeadingText},
		"three digits more":            {"9 " + long, "1000 " + long, HeadingText},
		"too many":                     {"9 " + long, "10000 " + long, HeadingReplaced},
		"other word":                   {"9 " + long, "10 " + strings.Replace(long, "goods", "wares", 1), HeadingReplaced},
		"other end":                    {"9 " + long[:58], "10 " + long[:56] + "x", HeadingReplaced},
		"shorter, not cut":             {long, long[:rule.MaxLocationText-2], HeadingReplaced},
		"longer, not cut":              {long[:rule.MaxLocationText-2], long, HeadingReplaced},
		"cut at a space":               {"9 What you should do if something happens to your house or the car", "10 What you should do if something happens to your house or the car", HeadingText},
		"cut at a space, digit less":   {"10 What you should do if something happens to your house or the car", "9 What you should do if something happens to your house or the car", HeadingText},
		"cut after a comma":            {"9 What you should do if something happens to your house, garden", "100 What you should do if something happens to your house, garden", HeadingText},
		"one letter more at the end":   {long[:rule.MaxLocationText-1], long[:rule.MaxLocationText], HeadingReplaced},
		"one letter less at the end":   {long[:rule.MaxLocationText], long[:rule.MaxLocationText-1], HeadingReplaced},
		"a letter less than the digit": {"9 " + long, "10 " + long[:rule.MaxLocationText-4], HeadingReplaced},
		"a letter became a full stop":  {long[:rule.MaxLocationText], long[:rule.MaxLocationText-1] + ".", HeadingReplaced},
		"only the new text is cut":     {"9 " + long[:56], "1000 " + long[:55], HeadingText},
		"neither is cut":               {"9 Costs " + strings.Repeat("7", 50) + "ab", "100 Costs " + strings.Repeat("7", 20), HeadingReplaced},
		"no word is left":              {strings.Repeat("1", 59) + "a", strings.Repeat("1", 60), HeadingReplaced},
	} {
		s := Compare("a.pdf", headings("H1 "+cut(tt.before)), headings("H1 "+cut(tt.now)), Options{}).Structure
		if s == nil || len(s.ChangedHeadings) != 1 || s.ChangedHeadings[0].Change != tt.kind {
			t.Errorf("%s: %s", name, written(s))
		}
	}
}

// The same bytes have the same headings, whatever is known about them.
func TestHeadingsOfSameDocument(t *testing.T) {
	report := func() *report.File {
		f := headings("H1 Report | H2 | H2 \ufffd1 | H2")
		f.Input.SHA256 = "aa"
		return f
	}
	if f := Compare("a.pdf", report(), report(), Options{}); f.Status != Unchanged || len(f.Warnings) > 0 {
		t.Errorf("%s %s %+v", f.Status, written(f.Structure), f.Warnings)
	}
	left := report()
	left.Structure.NoText, left.Structure.Outline = true, withoutText(left.Structure.Outline)
	if f := Compare("a.pdf", left, report(), Options{}); f.Status != Unchanged {
		t.Errorf("%s %s", f.Status, written(f.Structure))
	}
}

func TestCompareCounts(t *testing.T) {
	before, now := complete(), complete()
	before.Input.Pages, now.Input.Pages = 2, 3
	*before.Structure = report.Structure{Tree: report.TreePresent, Tables: 1, Figures: 2, Lists: 3, Links: 4, Bookmarks: 5, Outline: []report.Heading{}}
	*now.Structure = report.Structure{Tree: report.TreeAbsent, Bookmarks: 1, BookmarksIncomplete: "outline-cycle", Outline: []report.Heading{}}
	f := Compare("a.pdf", before, now, Options{})
	want := "[{pages 2 3 false} {tables 1 0 false} {figures 2 0 false} {lists 3 0 false} {links 4 0 false} {bookmarks 5 1 true}]"
	if got := fmt.Sprint(f.Structure.Counts); got != want || f.Structure.Tree == nil || f.Status != Changed {
		t.Errorf("%s %s\nwant %s", f.Status, got, want)
	}
	// The number of pages is known without the structure.
	before.Structure, now.Structure = nil, nil
	if f := Compare("a.pdf", before, now, Options{}); f.Structure == nil || !slices.Equal(f.Uncertainties, []string{HeadingsNotCompared}) || f.Structure.Compared != ComparedNothing || len(f.Structure.Counts) != 1 {
		t.Errorf("%+v", f.Structure)
	}
}

// align finds as many matches as the textbook method, in growing order.
func TestAlign(t *testing.T) {
	random := rand.New(rand.NewSource(1))
	for range 2000 {
		a, b := make([]int, random.Intn(12)), make([]int, random.Intn(12))
		for _, list := range [][]int{a, b} {
			for i := range list {
				list[i] = random.Intn(4)
			}
		}
		got, last, n := align(a, b), -1, 0
		for i, j := range got {
			if j < 0 {
				continue
			}
			if j <= last || j >= len(b) || a[i] != b[j] {
				t.Fatalf("%v %v: %v", a, b, got)
			}
			last = j
			n++
		}
		if want := lengths(a, b, false)[len(b)]; n != int(want) {
			t.Fatalf("%v %v: %v has %d matches, want %d", a, b, got, n, want)
		}
	}
	// The longest lists that a report can have.
	a, b := make([]int, maxOutline), make([]int, maxOutline)
	for i := range a {
		a[i], b[i] = random.Intn(3), random.Intn(3)
	}
	align(a, b)
}

// A heading without a known text can be any heading. So it can be the one that seems to be
// gone, and only a number that nothing explains proves a loss.
func TestHeadingsThatUnknownOnesMayBe(t *testing.T) {
	for _, tt := range []struct {
		name, before, now, want string
		lost, uncertain         int
	}{
		{"as many", "H1 Title | H2 | H2 Alpha | H2 Middle", "H1 Title | H2 | H2 Middle | H2 Beta", "unknown H2 >H2 Beta; unknown H2 Alpha>H2 ", 0, 2},
		{"another level", "H1 Title | H2 | H2 Alpha", "H1 Title | H2 | H3 Beta", "unknown H2 >H3 Beta; unknown H2 Alpha>H2 ", 0, 2},
		{"the others moved", "H1 Title | H2 | H2 Alpha | H2 Middle", "H2 Middle | H1 Title | H2 | H3 Beta", "moved H1 Title>H1 Title; unknown H2 >H3 Beta; unknown H2 Alpha>H2 ", 0, 2},
		{"the unknown one moved", "H1 Title | H2 | H2 Middle | H2 Alpha", "H1 Title | H3 Beta | H2 Middle | H2", "unknown H2 >H3 Beta; unknown H2 Alpha>H2 ", 0, 2},
		{"more than before", "H1 Title | H2 | H2 Alpha", "H1 Title | H2 | H3 Beta | H3 Gamma", "added H3 Gamma; unknown H2 >H3 Beta; unknown H2 Alpha>H2 ", 0, 2},
		{"only new ones", "H1 Title | H2", "H1 Title | H2 | H2 Beta", "added H2 Beta; unknown H2 >H2 ", 0, 1},

		{"one fewer", "H1 Title | H2 | H2 Alpha | H2 Beta", "H1 Title | H2 | H2 Gamma", "replaced H2 Alpha>H2 Gamma; unknown H2 Beta>H2 ", 1, 2},
		{"one fewer, nothing new", "H1 Title | H2 | H2 Alpha", "H1 Title | H2", "unknown H2 Alpha>H2 ", 1, 1},
		{"one fewer, only the old one unknown", "H1 Title | H2 Alpha | H2", "H1 Title | H2 Beta", "replaced H2 Alpha>H2 Beta", 1, 1},
		{"one fewer, only the new one unknown", "H1 Title | H2 Alpha | H2 Beta", "H1 Title | H2", "unknown H2 Alpha>H2 ", 1, 1},
		{"one fewer, the others moved", "H1 Title | H2 | H2 Alpha | H2 Middle", "H2 Middle | H1 Title | H2", "moved H1 Title>H1 Title; unknown H2 Alpha>H2 ", 1, 1},
		// One unknown heading cannot be both that are gone, and no other one can be either.
		{"two gone and one unknown", "H1 Title | H2 Alpha | H2 Beta", "H1 Title | H2 | H3 Gamma | H3 Delta", "added H3 Gamma; added H3 Delta; unknown H2 Alpha>H2 ", 1, 1},
		// Nothing can be Alpha, but one of the unknown ones can be Beta.
		{"one is known to be lost", "H1 Title | H2 Alpha | H2 | H2", "H1 Title | H3 Beta", "lost H2 Alpha; unknown H2 >H3 Beta", 2, 1},
		{"all are known to be lost", "H1 Title | H2 Alpha | H2", "H1 Title", "lost H2 Alpha; lost H2", 2, 0},
	} {
		before, now := headings(tt.before), headings(tt.now)
		f := Compare("a.pdf", before, now, Options{})
		s, want := f.Structure, Uncertain
		if tt.lost > 0 {
			want = Regressed
		}
		if s == nil || f.Status != want || written(s) != tt.want || s.HeadingsLost != tt.lost || s.HeadingsUncertain != tt.uncertain {
			t.Errorf("%s: %s: %s\n%+v", tt.name, f.Status, written(s), s)
			continue
		}
		if !slices.Contains(f.Uncertainties, HeadingNotAssessed) != (tt.uncertain == 0) {
			t.Errorf("%s: %q", tt.name, f.Uncertainties)
		}
		text, hidden := output(t, false, KindPDF, f), tt.lost-len(s.LostHeadings)
		if strings.Contains(text, "Which of the old ones is not known") != (hidden > 0) || strings.Contains(text, "LOST HEADINGS") != (tt.lost > 0) {
			t.Errorf("%s: %s", tt.name, text)
		}
		if hidden > 0 && !slices.ContainsFunc(f.Warnings, func(w Warning) bool { return w.Code == "heading-text-unreadable" }) {
			t.Errorf("%s: warnings %+v", tt.name, f.Warnings)
		}

		// What the candidate could not read may have all of them.
		now.Structure.Incomplete = "object-missing"
		if f := Compare("a.pdf", before, now, Options{}); f.Status != Uncertain || f.Structure.HeadingsLost != 0 || f.Structure.HeadingsUncertain != tt.lost+tt.uncertain {
			t.Errorf("%s, incomplete: %s %+v", tt.name, f.Status, f.Structure)
		}
	}
}

// If the new document has every old heading, no loss is reported, whatever is hidden, moved
// or added. If it has some fewer than before in all, at least that many are lost.
func TestHiddenTextNeverProvesALoss(t *testing.T) {
	random := rand.New(rand.NewSource(1))
	hide := func(list []string) string {
		list = slices.Clone(list)
		for i := range list {
			if random.Intn(3) == 0 {
				list[i], _, _ = strings.Cut(list[i], " ")
			}
		}
		return strings.Join(list, " | ")
	}
	heading := func(names string) string {
		return fmt.Sprintf("H%d %c", 1+random.Intn(3), names[random.Intn(len(names))])
	}
	for range 5000 {
		var old, now []string
		for range 1 + random.Intn(6) {
			old = append(old, heading("ABCD"))
		}
		now = slices.Clone(old)
		for range random.Intn(3) {
			now = slices.Insert(now, random.Intn(len(now)+1), heading("ABCDXYZ"))
		}
		if random.Intn(2) == 0 {
			random.Shuffle(len(now), func(i, j int) { now[i], now[j] = now[j], now[i] })
		}
		before, after := hide(old), hide(now)
		if s := Compare("a.pdf", headings(before), headings(after), Options{}).Structure; s != nil && s.HeadingsLost > 0 {
			t.Fatalf("%q\n%q\nhidden as\n%s\n%s\n%s, %d lost", old, now, before, after, written(s), s.HeadingsLost)
		}
		if s := Compare("a.pdf", headings(after), headings(before), Options{}).Structure; len(now) > len(old) && (s == nil || s.HeadingsLost < len(now)-len(old)) {
			t.Fatalf("%s\n%s\n%s", after, before, written(s))
		}
	}
}

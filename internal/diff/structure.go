package diff

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"ua1.dev/uacheck/internal/report"
	"ua1.dev/uacheck/internal/rule"
)

// structureLost reports whether less is known about the structure than before.
func (c *comparison) structureLost() bool {
	before, now := c.base.Structure, c.cand.Structure
	return before != nil && (now == nil || now.Incomplete != "" && before.Incomplete == "")
}

// compareStructure leaves Structure nil when nothing changed.
func (c *comparison) compareStructure() {
	before, now := c.base.Structure, c.cand.Structure
	s := &StructureChange{Compared: ComparedNothing}
	count := func(name string, a, b int, uncertain bool) {
		if a != b {
			s.Counts = append(s.Counts, CountChange{Name: name, Before: a, After: b, Uncertain: uncertain})
		}
	}
	if a, b := c.base.Input.Pages, c.cand.Input.Pages; a > 0 && b > 0 { // Zero is not known.
		count("pages", a, b, false)
	}
	warn := func(code, message string) {
		c.out.Warnings = append(c.out.Warnings, Warning{Code: code, Message: message})
	}
	if before == nil || now == nil {
		who := "Neither report says anything"
		if before != nil || now != nil {
			who = "The report about the " + map[bool]string{true: fromBaseline, false: fromCandidate}[before == nil] + " says nothing"
		}
		warn("structure-not-compared", who+" about the structure, so a lost heading cannot be seen.")
		c.headingsUnknown = !c.sameDocument()
		if len(s.Counts) > 0 {
			c.out.Structure = s
		}
		return
	}
	if before.Tree != now.Tree {
		s.Tree = &TreeChange{Before: before.Tree, After: now.Tree}
	}
	if before.Incomplete != "" || now.Incomplete != "" {
		warn("structure-incomplete", "Not all of the structure tree could be read, so an element that is not counted may still be there.")
	}
	uncertain := before.Incomplete != "" || now.Incomplete != ""
	count("headings", before.Headings, now.Headings, uncertain)
	for _, level := range levels(before, now) {
		count(level, before.HeadingLevels[level], now.HeadingLevels[level], uncertain)
	}
	count("tables", before.Tables, now.Tables, uncertain)
	count("figures", before.Figures, now.Figures, uncertain)
	count("lists", before.Lists, now.Lists, uncertain)
	count("links", before.Links, now.Links, uncertain)
	count("bookmarks", before.Bookmarks, now.Bookmarks, before.BookmarksIncomplete != "" || now.BookmarksIncomplete != "")

	lost := max(0, before.Headings-now.Headings)
	if before.Outline != nil && now.Outline != nil && before.OutlineOmitted == 0 && now.OutlineOmitted == 0 {
		s.Compared = ComparedHeadings
		noText := before.NoText || now.NoText
		if noText && before.Headings+now.Headings > 0 {
			warn("heading-text-not-compared", "The text of the headings was left out of a report, so only their levels were compared. Every heading may be another one than before.")
		}
		unknown := false
		if lost, unknown = s.compareHeadings(before.Outline, now.Outline, noText, c.sameDocument()); unknown && !noText {
			warn("heading-text-unreadable", "The text of a heading could not be read completely, so it may be another heading than before.")
		}
	} else {
		s.Compared = ComparedCounts
		if before.Headings+now.Headings > 0 {
			warn("headings-not-listed", "A report does not list every heading, so only their numbers were compared. A complete one needs -rules.")
		}
		c.headingsUnknown = before.Headings > 0 && !c.sameDocument()
	}
	// What the candidate could not read may still have the heading. One that the baseline
	// lists was there, also when the baseline is not complete.
	if now.Incomplete != "" {
		s.UncertainHeadings, s.LostHeadings = s.LostHeadings, nil
		s.HeadingsUncertain += lost
	} else {
		s.HeadingsLost = lost
	}
	if s.Tree != nil || len(s.Counts)+len(s.AddedHeadings)+len(s.MovedHeadings)+len(s.ChangedHeadings)+s.HeadingsLost+s.HeadingsUncertain > 0 {
		c.out.Structure = s
	}
}

// levels returns the heading levels that either document has, H first and H7+ last.
func levels(structures ...*report.Structure) []string {
	var list []string
	for _, s := range structures {
		for level := range s.HeadingLevels {
			list = append(list, level)
		}
	}
	slices.Sort(list)
	return slices.Compact(list)
}

// compareHeadings matches the headings of both documents in their order. What is left
// over is looked for elsewhere, and then in the same gap between two matches. It returns
// how many are certainly lost, because nothing is left that they could be.
//
// A heading whose text is not known is never the same as another one, only the unknown
// counterpart of any that is left over, and compareHeadings returns whether that matters.
// Then a number can be lost without it being known which ones: LostHeadings has only those
// that no heading of the new document can be. But if the reports are about the same
// document, the headings are the same.
func (s *StructureChange) compareHeadings(before, now []report.Heading, noText, sameDocument bool) (lost int, unknown bool) {
	if noText {
		before, now = withoutText(before), withoutText(now)
	}
	same := func(h report.Heading) bool { return sameDocument || textKnown(h) }
	numbers, next := map[report.Heading]int{}, 0
	number := func(list []report.Heading) []int {
		out := make([]int, len(list))
		for i, h := range list {
			h.Page = 0 // A heading that only moved to another page is no change.
			// Without any text the order of the levels shows best where one is missing.
			if !same(h) && !noText {
				next++
				out[i] = -next
				continue
			}
			if _, ok := numbers[h]; !ok {
				numbers[h] = len(numbers)
			}
			out[i] = numbers[h]
		}
		return out
	}
	matched := align(number(before), number(now))
	taken := make([]bool, len(now))
	// gap numbers the stretches between the matches, in both documents alike.
	gapBefore, gapNow, gap := make([]int, len(before)), make([]int, len(now)), 0
	for i, j := range matched {
		if j >= 0 {
			gap++
			taken[j] = true
			gapNow[j] = gap
		}
		gapBefore[i] = gap
	}
	for j := 1; j < len(now); j++ {
		gapNow[j] = max(gapNow[j], gapNow[j-1])
	}

	pairs := make([]int, len(before)) // With the index in now, -1 for none.
	kinds := make([]string, len(before))
	for i := range pairs {
		pairs[i] = -1
	}
	// pair matches what is left over and has the same name, in order.
	type name struct {
		gap         int
		level, text string
	}
	type namer func(h report.Heading, gap int) (name, bool)
	pairIf := func(kind string, nameBefore, nameNow namer, fits func(before, now report.Heading) bool) {
		free := map[name][]int{}
		for j, h := range now {
			if n, ok := nameNow(h, gapNow[j]); ok && !taken[j] {
				free[n] = append(free[n], j)
			}
		}
		for i, h := range before {
			if matched[i] >= 0 || pairs[i] >= 0 {
				continue
			}
			if n, ok := nameBefore(h, gapBefore[i]); ok && len(free[n]) > 0 && fits(h, now[free[n][0]]) {
				pairs[i], kinds[i] = free[n][0], kind
				taken[free[n][0]], free[n] = true, free[n][1:]
			}
		}
	}
	pairBy := func(kind string, nameBefore, nameNow namer) {
		pairIf(kind, nameBefore, nameNow, func(_, _ report.Heading) bool { return true })
	}
	pair := func(kind string, nameOf namer) { pairBy(kind, nameOf, nameOf) }
	// The same level and text elsewhere is the same heading, or one that says the same. For
	// another level elsewhere, only a text that occurs once shows that.
	countBefore, countNow := map[string]int{}, map[string]int{}
	for _, h := range before {
		countBefore[h.Text]++
	}
	for _, h := range now {
		countNow[h.Text]++
	}
	once := func(h report.Heading) bool { return textKnown(h) && countBefore[h.Text] == 1 && countNow[h.Text] == 1 }
	pair("", func(h report.Heading, _ int) (name, bool) { return name{0, h.Level, h.Text}, textKnown(h) })
	pair(HeadingLevel, func(h report.Heading, _ int) (name, bool) { return name{0, "", h.Text}, once(h) })
	pair(HeadingLevel, func(h report.Heading, gap int) (name, bool) { return name{gap, "", h.Text}, textKnown(h) })
	// A longer number moves the end of a text that is cut, so the other one has up to
	// maxShift letters more.
	wording := func(shift int) namer {
		return func(h report.Heading, gap int) (name, bool) {
			words, _ := wordsOf(h.Text)
			words = words[:max(0, len(words)-shift)]
			return name{gap, h.Level, string(words)}, textKnown(h) && slices.ContainsFunc(words, unicode.IsLetter)
		}
	}
	pair(HeadingText, wording(0))
	for shift := 1; shift <= maxShift; shift++ {
		pairIf(HeadingText, wording(shift), wording(0), func(b, n report.Heading) bool { return cutEarlier(n.Text, b.Text) })
		pairIf(HeadingText, wording(0), wording(shift), func(b, n report.Heading) bool { return cutEarlier(b.Text, n.Text) })
	}
	// What an old heading can be from here on is one of these.
	anyLeft, unknownLeft := false, false
	for j, h := range now {
		anyLeft = anyLeft || !taken[j]
		unknownLeft = unknownLeft || !taken[j] && !textKnown(h)
	}
	pair(HeadingReplaced, func(h report.Heading, gap int) (name, bool) { return name{gap, h.Level, ""}, textKnown(h) })

	// Whatever is left over may be the same as one without a known text. An old heading with
	// a known text can only be one of the new unknown ones, so it gets them first. The old
	// unknown ones can be any of the rest. So as few as possible stay without a counterpart,
	// and that number is certainly lost. Which one gets which is only a guess.
	known := func(h report.Heading) bool { return textKnown(h) }
	hidden := func(h report.Heading) bool { return !textKnown(h) }
	for _, who := range []struct{ before, now func(report.Heading) bool }{{known, hidden}, {hidden, hidden}, {hidden, known}} {
		for _, nameOf := range []func(h report.Heading, gap int) name{
			func(h report.Heading, gap int) name { return name{gap, h.Level, ""} },
			func(_ report.Heading, gap int) name { return name{gap, "", ""} },
			func(h report.Heading, _ int) name { return name{0, h.Level, ""} },
			func(report.Heading, int) name { return name{} },
		} {
			pairBy(HeadingUnknown, func(h report.Heading, gap int) (name, bool) { return nameOf(h, gap), who.before(h) },
				func(h report.Heading, gap int) (name, bool) { return nameOf(h, gap), who.now(h) })
		}
	}

	for i, h := range before {
		if j := matched[i]; j >= 0 && !same(h) {
			pairs[i], kinds[i], matched[i] = j, HeadingUnknown, -1
		}
		switch j := pairs[i]; {
		case matched[i] >= 0:
		case j < 0:
			lost++
			if unknownLeft || anyLeft && !textKnown(h) {
				unknown = true // One of the others can be the lost one instead.
			} else {
				s.LostHeadings = append(s.LostHeadings, h)
			}
		case kinds[i] == "":
			s.MovedHeadings = append(s.MovedHeadings, HeadingChange{Before: h, After: now[j]})
		default:
			if kinds[i] == HeadingReplaced || kinds[i] == HeadingUnknown {
				s.HeadingsUncertain++
			}
			unknown = unknown || kinds[i] == HeadingUnknown
			s.ChangedHeadings = append(s.ChangedHeadings, HeadingChange{Before: h, After: now[j], Change: kinds[i]})
		}
	}
	for j, h := range now {
		if !taken[j] {
			s.AddedHeadings = append(s.AddedHeadings, h)
		}
	}
	return lost, unknown
}

// textKnown reports whether the text of a heading can tell it from another one. A
// character that could not be decoded can be any.
func textKnown(h report.Heading) bool {
	return h.Text != "" && !strings.ContainsRune(h.Text, unicode.ReplacementChar)
}

func withoutText(list []report.Heading) []report.Heading {
	list = slices.Clone(list)
	for i := range list {
		list[i].Text = ""
	}
	return list
}

// maxShift is how many digits more a number of a heading can have than before when the
// text is cut at rule.MaxLocationText.
const maxShift = 3

// wordsOf is the text without what an edit of a number, a date or a space changes, and the
// place of each character that is left.
func wordsOf(text string) (words []rune, at []int) {
	for i, r := range []rune(text) {
		// Signs that are part of a name stay, as in C# and R&D. So do marks, which are the
		// vowels of many scripts, and symbols.
		if unicode.IsNumber(r) || unicode.IsSpace(r) || unicode.In(r, unicode.Cc, unicode.Cf) || unicode.IsPunct(r) && !strings.ContainsRune("#&%@", r) {
			continue
		}
		words, at = append(words, unicode.ToLower(r)), append(at, i)
	}
	return words, at
}

// cutEarlier reports whether text lacks the last letters of other only because it is cut:
// its words are further back, so that the first letter that it lacks would be past the end.
// Text must have a word, and all words of text must be the start of those of other.
func cutEarlier(text, other string) bool {
	if utf8.RuneCountInString(text) < rule.MaxLocationText-1 { // A space at the cut is not in the report.
		return false
	}
	_, at := wordsOf(text)
	_, otherAt := wordsOf(other)
	last := len(at) - 1
	return otherAt[last+1]+at[last]-otherAt[last] >= rule.MaxLocationText
}

// align returns for each value of a the index of the same value in b, or -1, so that the
// indexes grow and as many as possible are found: a longest common subsequence. It takes
// len(a) times len(b) steps, but memory for one row only (Hirschberg's method).
func align(a, b []int) []int {
	out := make([]int, len(a))
	for i := range out {
		out[i] = -1
	}
	alignInto(out, a, b, 0)
	return out
}

func alignInto(out, a, b []int, offset int) {
	for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
		out[0] = offset
		out, a, b, offset = out[1:], a[1:], b[1:], offset+1
	}
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		out[len(a)-1] = offset + len(b) - 1
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	switch {
	case len(a) == 0 || len(b) == 0:
		return
	case len(a) == 1:
		if j := slices.Index(b, a[0]); j >= 0 {
			out[0] = offset + j
		}
		return
	}
	half := len(a) / 2
	first, second := lengths(a[:half], b, false), lengths(a[half:], b, true)
	split, best := 0, int32(-1)
	for j := range first {
		if n := first[j] + second[len(b)-j]; n > best {
			split, best = j, n
		}
	}
	alignInto(out[:half], a[:half], b[:split], offset)
	alignInto(out[half:len(a)], a[half:], b[split:], offset+split)
}

// lengths returns the length of the longest common subsequence of a and each start of b,
// or each end of b when both are read backwards.
func lengths(a, b []int, backwards bool) []int32 {
	at := func(list []int, i int) int {
		if backwards {
			return list[len(list)-1-i]
		}
		return list[i]
	}
	row := make([]int32, len(b)+1)
	for i := range a {
		x, diagonal := at(a, i), int32(0)
		for j := range b {
			above := row[j+1]
			if at(b, j) == x {
				row[j+1] = diagonal + 1
			} else {
				row[j+1] = max(above, row[j])
			}
			diagonal = above
		}
	}
	return row
}

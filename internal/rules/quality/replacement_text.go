package quality

import (
	"context"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
)

const (
	// longWord is from how many letters on a word is compared. Shorter ones are abbreviations and
	// signs, such as "Inc." or "x", which a replacement text writes in full.
	longWord = 4
	// lostWords is how many of the words of the page a replacement text lacks when it is about
	// something else. They also have to be more than half of them.
	lostWords = 3
	// longAcronym is how many letters an acronym has at most, such as "UNICEF".
	longAcronym = 6
	// maxCompareSteps bounds the work of comparing all texts of a document, in characters.
	maxCompareSteps = 64 << 20
)

// ReplacementTextMatchesPage compares ActualText, and Alt where it stands for text, with the text
// that the page shows. A replacement text exists because it may differ, so only what no other way
// of writing explains is reported. Whether an alternative text describes a picture is not judged.
func ReplacementTextMatchesPage(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	res := rule.Result{RuleID: "replacement-text-matches-page"}
	texts, err := doc.ReplacementTexts(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	geo, err := doc.ContentGeometry(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	tree, err := doc.Tree(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	limited := texts.Limited
	c := textComparer{steps: maxCompareSteps}
	found := map[*facts.Element]int{}
	for _, r := range texts.Known {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		code, message, at := "", "", 0
		if r.Text != r.Shown {
			if code, message, at = c.compare(&r); c.steps < 0 {
				limited = true
				break
			}
		}
		if code == "" {
			res.Counts.Passed++
			continue
		}
		name := "replacement text (ActualText)"
		if r.Alternative {
			name = "alternative text (Alt)"
		}
		page, box := r.Place(at)
		res.Counts.Warned++
		found[r.Element]++
		res.Findings = append(res.Findings, rule.Finding{
			RuleID: res.RuleID, Outcome: rule.OutcomeWarn, Code: code, Message: "The " + name + " " + message,
			Target: elementRegionTarget{elem: r.Element, page: page, seqIndex: found[r.Element], bbox: box.BBox()},
		})
	}
	var doubts doubtTracker
	const unread = " so uacheck could not compare every replacement text with the page."
	if limited {
		doubts.addDoc(&res, "replacement-text-limit", "The document has more replacement text than uacheck compares with the pages, so some of it was not looked at.")
	}
	if geo.PageTreeWhy != "" {
		doubts.addDoc(&res, geo.PageTreeWhy, "The page tree is incomplete or unreadable,"+unread)
	}
	if texts.NoPage {
		doubts.addDoc(&res, facts.WhyNoPage, "A replacement text is for content on a page that is not known,"+unread)
	}
	for _, gap := range append(tree.Gaps(), texts.Gap) {
		if gap != nil && (gap.Loses || gap == texts.Gap) {
			doubts.addDoc(&res, gap.Reason, "Part of the structure tree could not be read,"+unread)
		}
	}
	for _, p := range geo.Pages {
		if why := p.ContentWhy; why != "" || p.Truncated {
			if why == "" {
				why = facts.WhyPageContentLimit
			}
			doubts.addPage(&res, p.Page, why, "The content of this page could not be fully read,"+unread)
		}
	}
	return finishQuality(&res), nil
}

type textComparer struct{ steps int }

// compare returns a code, the rest of a sentence, and the place in the shown text when the two texts
// do not say the same. The answer counts only when steps are left after it.
func (c *textComparer) compare(r *facts.Replacement) (code, message string, at int) {
	const advice = " Compare the two, and correct the one that is wrong."
	c.steps -= len(r.Text) + len(r.Shown)
	if c.steps < 0 {
		return "", "", 0
	}
	given, shown := tokensOf(r.Text), tokensOf(r.Shown)
	if strings.TrimFunc(r.Text, blank) == "" {
		// An empty Alt describes nothing, and the text is still read. Programs draw the bullet of a
		// list as the letter "o".
		if r.Alternative || len(shown) == 0 || len(shown) == 1 && shown[0].text == "o" {
			return "", "", 0
		}
		return "replacement-blank", "is blank, so this text on the page is not read. Remove the ActualText entry, or give it the words that the page shows. If the text is only decoration, mark it as an artifact.", shown[0].at
	}
	// The texts are written in the same way when words stand where words do, and numbers where
	// numbers do. In another way, a number may be the same one: "8" and "eight", or a date.
	number, word, alike := -1, -1, len(given) == len(shown)
	for i := 0; i < len(shown) && alike; i++ {
		g, s := &given[i], &shown[i]
		switch {
		case g.number != s.number:
			alike = false
		case g.text == s.text:
		case s.number:
			switch sameNumber(g.text, s.text) {
			case unlike:
				if number < 0 {
					number = s.at
				}
			case unsure:
				alike = false
			}
		case c.excused(s, g):
		case s.long() && g.long():
			if word < 0 {
				word = s.at
			}
		default: // a short word may be written out, and a word of another script says nothing here
			alike = false
		}
	}
	if alike && number >= 0 && word < 0 {
		return "replacement-other-number", "has another number than the page shows." + advice, number
	}
	if r.Formula { // it is written in words
		return "", "", 0
	}
	if lost, words, first := c.lost(given, shown); c.steps >= 0 && lost >= lostWords && 2*lost > words {
		return "replacement-other-text", "lacks most of the words that the page shows." + advice, first
	}
	if alike && word >= 0 {
		return "replacement-other-word", "has another word than the page shows." + advice, word
	}
	return "", "", 0
}

// lost counts the long words of the page, and those that the replacement text has in no form. The
// last value is the place of the first of these. A number that only the replacement has may stand for
// as many words as it has digits, and one more: "857" for "eight hundred fifty seven".
func (c *textComparer) lost(given, shown []textToken) (lost, words, first int) {
	inDigits := 0
	var joined strings.Builder // spaces and hyphens may be missing or stand elsewhere
	byLetter := map[rune][]int{}
	for i := range given {
		if t := &given[i]; t.number {
			inDigits += len(t.text) + 1
		} else {
			joined.WriteString(t.text)
			letter, _ := utf8.DecodeRuneInString(t.text)
			byLetter[letter] = append(byLetter[letter], i)
		}
	}
	missing := map[string]bool{}
	for i := range shown {
		s := &shown[i]
		if s.number {
			inDigits -= len(s.text) + 1
		}
		if !s.long() {
			continue
		}
		words++
		lacks, known := missing[s.text]
		if !known {
			if c.steps -= joined.Len(); c.steps < 0 {
				return 0, 0, 0
			}
			lacks = !strings.Contains(joined.String(), s.text)
			letter, _ := utf8.DecodeRuneInString(s.text)
			for _, at := range byLetter[letter] {
				if !lacks || c.steps < 0 {
					break
				}
				lacks = !c.excused(s, &given[at]) && !c.spells(s, given[at:])
			}
			missing[s.text] = lacks
		}
		if lacks {
			if lost++; lost == 1 {
				first = s.at
			}
		}
	}
	return lost - max(inDigits, 0), words, first
}

// excused reports whether two words may say the same: they begin with the same letters, one is short
// for the other or an acronym that begins with the same letter, or one is a Roman number.
func (c *textComparer) excused(shown, given *textToken) bool {
	c.steps -= len(shown.text) + len(given.text)
	return shown.roman() || given.roman() || related(shown.text, given.text) || shown.acronym() && shown.text[0] == given.text[0]
}

// spells reports whether an acronym has its letters in this order in the words that begin here:
// "HTML" for "Hypertext Markup Language". There may be small words between them.
func (c *textComparer) spells(shown *textToken, given []textToken) bool {
	if !shown.acronym() {
		return false
	}
	letters := []rune(shown.text)
	for _, t := range given[:min(len(given), 2*len(letters))] {
		c.steps -= len(t.text)
		for _, r := range t.text {
			if r == letters[0] {
				if letters = letters[1:]; len(letters) == 0 {
					return true
				}
			}
		}
	}
	return false
}

// textToken is a word, or digits with the signs between them, such as "12/31/2026". Words are without
// case, accents and ligatures.
type textToken struct {
	text     string
	at       int // in the text
	number   bool
	letters  int
	capitals int
	alphabet bool // of letters that are put together to words
}

func (t *textToken) long() bool    { return !t.number && t.alphabet && t.letters >= longWord }
func (t *textToken) acronym() bool { return t.capitals >= 2 && t.letters <= longAcronym }
func (t *textToken) roman() bool {
	return t.capitals == t.letters && t.letters > 0 && strings.Trim(t.text, "ivxlcdm") == ""
}

func tokensOf(text string) []textToken {
	var tokens []textToken
	var word strings.Builder
	var t textToken
	end := func() {
		if word.Len() > 0 {
			t.text = strings.TrimRight(word.String(), numberSigns)
			tokens = append(tokens, t)
			word.Reset()
		}
		t = textToken{}
	}
	add := func(at int, r rune) {
		digit, letter := r >= '0' && r <= '9', unicode.IsLetter(r)
		switch {
		case digit || letter:
			if word.Len() > 0 && t.number != digit {
				end()
			}
			if word.Len() == 0 {
				t.at, t.number, t.alphabet = at, digit, true
			}
			if letter {
				t.letters++
				if unicode.IsUpper(r) {
					t.capitals++
				}
				t.alphabet = t.alphabet && unicode.In(r, unicode.Latin, unicode.Greek, unicode.Cyrillic)
				r = unicode.ToLower(r)
			}
			word.WriteRune(r)
		case unicode.IsMark(r) || r == '\u00ad' || r == '\u200b':
		default:
			if unicode.Is(unicode.Pd, r) || r == '\u2212' {
				r = '-'
			} else if r == '\u2019' {
				r = '\''
			}
			// A sign stays in a number when a digit follows. Two of them end it.
			if s := word.String(); t.number && strings.ContainsRune(numberSigns, r) && !strings.ContainsRune(numberSigns, rune(s[len(s)-1])) {
				word.WriteRune(r)
			} else {
				end()
			}
		}
	}
	for at, r := range text {
		if r < utf8.RuneSelf {
			add(at, r)
			continue
		}
		for _, part := range norm.NFKD.String(string(r)) {
			add(at, part)
		}
	}
	end()
	return tokens
}

// numberSigns are the signs in a number, date, time or range.
const numberSigns = ".,'/:-"

type likeness int

const (
	unlike likeness = iota
	unsure          // they are written in different ways
	alike
)

// sameNumber compares two numbers. "1.250" is one and a quarter or more than a thousand, so they are
// the same when one way to read them is.
func sameNumber(a, b string) likeness {
	x, y := readingsOf(a), readingsOf(b)
	if len(x) > 0 && len(y) > 0 {
		if slices.ContainsFunc(x, func(r reading) bool { return slices.Contains(y, r) }) {
			return alike
		}
		return unlike
	}
	// Dates, times, ranges and numbers of sections.
	partsA, signsA := splitNumber(a)
	partsB, signsB := splitNumber(b)
	if !slices.Equal(signsA, signsB) {
		return unsure
	}
	same := true
	for i := range partsA {
		partsA[i], partsB[i] = strings.TrimLeft(partsA[i], "0"), strings.TrimLeft(partsB[i], "0")
		same = same && partsA[i] == partsB[i]
	}
	last := len(partsA) - 1
	switch {
	case same:
		return alike
	case strings.HasSuffix(partsA[last], partsB[last]) || strings.HasSuffix(partsB[last], partsA[last]): // a short year
		if len(partsA[last]) != len(partsB[last]) {
			return unsure
		}
	}
	if signsA[0] == ":" && partsA[0] != partsB[0] && slices.Equal(partsA[1:], partsB[1:]) { // "2:30" and "14:30"
		return unsure
	}
	slices.Sort(partsA)
	slices.Sort(partsB)
	if slices.Equal(partsA, partsB) { // the day and the month
		return unsure
	}
	return unlike
}

func splitNumber(s string) (parts, signs []string) {
	from := 0
	for i := range len(s) {
		if strings.IndexByte(numberSigns, s[i]) >= 0 {
			parts, signs = append(parts, s[from:i]), append(signs, s[i:i+1])
			from = i + 1
		}
	}
	return append(parts, s[from:]), signs
}

// reading is a number without the zeros that do not count.
type reading struct{ whole, decimals string }

// readingsOf returns the numbers that some digits may be, with points, commas or apostrophes between
// groups of three digits or before the decimals. There are none for a date, time or section.
func readingsOf(s string) (list []reading) {
	parts, signs := splitNumber(s)
	if strings.ContainsAny(s, "/:-") {
		return nil
	}
	groups := func(n int) bool { // the first n parts are groups with one sign between them
		for i := 1; i < n; i++ {
			if len(parts[i]) != 3 || len(parts[0]) > 3 || signs[i-1] != signs[0] {
				return false
			}
		}
		return true
	}
	whole := func(n int) string { return strings.TrimLeft(strings.Join(parts[:n], ""), "0") }
	n := len(parts)
	if groups(n) {
		list = append(list, reading{whole: whole(n)})
	}
	if n > 1 && signs[n-2] != "'" && groups(n-1) && (n == 2 || signs[n-2] != signs[0]) {
		list = append(list, reading{whole(n - 1), strings.TrimRight(parts[n-1], "0")})
	}
	return list
}

// related reports whether two words may be forms of one word or a word and its abbreviation: they
// begin with the same longWord letters, or one has the letters of the other in the same order.
func related(a, b string) bool {
	if len(a) > len(b) {
		a, b = b, a
	}
	x, y := []rune(a), []rune(b)
	if len(x) >= longWord && len(y) >= longWord && slices.Equal(x[:longWord], y[:longWord]) {
		return true
	}
	if len(x) == 0 || len(y) == 0 || x[0] != y[0] {
		return false
	}
	i := 0
	for _, r := range y {
		if i < len(x) && x[i] == r {
			i++
		}
	}
	return i == len(x)
}

// blank reports whether nobody can hear or see a character.
func blank(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
}

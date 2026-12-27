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
	// maxCompareSteps bounds the work of comparing all texts of a document, in characters.
	maxCompareSteps = 64 << 20
)

// ReplacementTextMatchesPage compares ActualText, and Alt where it stands for text, with the text
// that the page shows. It reports other numbers, other words, and a blank text instead of words.
// Whether an alternative text describes a picture is not judged.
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
	var doubts doubtTracker
	limited := texts.Limited
	steps := maxCompareSteps
	found := map[*facts.Element]int{}
	for _, r := range texts.Known {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		code, message := "", ""
		if r.Text != r.Shown {
			if steps < 0 {
				limited = true
				break
			}
			code, message = compareTexts(r, &steps)
		}
		if code == "" {
			res.Counts.Passed++
			continue
		}
		name := "replacement text (ActualText)"
		if r.Alternative {
			name = "alternative text (Alt)"
		}
		res.Counts.Warned++
		found[r.Element]++
		res.Findings = append(res.Findings, rule.Finding{
			RuleID: res.RuleID, Outcome: rule.OutcomeWarn, Code: code, Message: "The " + name + " " + message,
			Target: elementRegionTarget{elem: r.Element, page: r.Page, seqIndex: found[r.Element], bbox: r.Box.BBox()},
		})
	}
	if limited {
		doubts.addDoc(&res, "replacement-text-limit", "The document has more replacement text than uacheck compares with the pages, so some of it was not looked at.")
	}
	for _, p := range geo.Pages {
		if why := p.ContentWhy; why != "" {
			doubts.addPage(&res, p.Page, why, "The content of this page could not be fully read, so uacheck could not compare the replacement texts on it with the text.")
		}
	}
	return finishQuality(&res), nil
}

// compareTexts returns a code and the rest of a sentence when the two texts do not say the same.
func compareTexts(r facts.Replacement, steps *int) (code, message string) {
	given, shown := r.Text, r.Shown
	*steps -= len(given) + len(shown)
	g, s := wordsOf(given), wordsOf(shown)
	if s.letters+s.digits < wordLetters {
		return "", ""
	}
	if strings.TrimFunc(given, blank) == "" {
		if r.Alternative {
			return "", "" // an empty Alt describes nothing, and the text is still read
		}
		return "replacement-blank", "is blank, so this text on the page is not read. Remove the ActualText entry, or give it the words that the page shows."
	}
	if otherNumber(g.numbers, s.numbers, steps) {
		return "replacement-other-number", "has another number than the page shows. Correct it, or remove it when the text on the page can be read as it is."
	}
	if r.Formula { // it is written in words
		return "", ""
	}
	lostGiven, lostShown := missing(g, s, steps), missing(s, g, steps)
	if len(lostShown) >= lostWords && 2*len(lostShown) > len(s.words) {
		return "replacement-other-text", "lacks most of the words that the page shows. Correct it, or remove it when the text on the page can be read as it is."
	}
	*steps -= len(lostGiven)*len(lostShown)*longWord + len(lostShown)*len(given)
	if len(lostGiven) == 0 || *steps < 0 {
		return "", ""
	}
	first := initials(given)
	for _, w := range lostShown {
		if !slices.ContainsFunc(lostGiven, func(o string) bool { return related(w, o) }) && !acronym(w, first) {
			return "replacement-other-word", "has another word than the page shows. Correct it, or remove it when the text on the page can be read as it is."
		}
	}
	return "", ""
}

// textWords is a text without case, accents, spaces, ligatures and signs.
type textWords struct {
	words           []string // with longWord letters or more
	numbers         []string // the digits that stand together
	letters, digits int
	joined          string // all letters, because spaces and hyphens may be missing or stand elsewhere
}

func wordsOf(text string) textWords {
	var w textWords
	var joined, word, number strings.Builder
	endWord := func() {
		if utf8.RuneCountInString(word.String()) >= longWord {
			w.words = append(w.words, word.String())
		}
		word.Reset()
	}
	endNumber := func() {
		if number.Len() > 0 {
			w.numbers = append(w.numbers, number.String())
			number.Reset()
		}
	}
	for _, r := range norm.NFKD.String(text) {
		switch {
		case r >= '0' && r <= '9':
			endWord()
			w.digits++
			number.WriteRune(r)
		case unicode.IsLetter(r):
			endNumber()
			w.letters++
			r = unicode.ToLower(r)
			joined.WriteRune(r)
			if unicode.In(r, unicode.Latin, unicode.Greek, unicode.Cyrillic) { // others have no spaces between words
				word.WriteRune(r)
			}
		case unicode.IsMark(r) || r == '\u00ad' || r == '\u200b':
		default:
			endWord()
			endNumber()
		}
	}
	endWord()
	endNumber()
	w.joined = joined.String()
	return w
}

// otherNumber reports whether each text has a number that the other one lacks. A number on one side
// only may be written out in words on the other. Numbers are the same when they differ in how the
// digits are grouped, spoken one by one, shortened ("2020", "20") or filled up with zeros.
func otherNumber(given, shown []string, steps *int) bool {
	count := map[string]int{}
	for _, n := range given {
		count[strings.TrimLeft(n, "0")]++
	}
	var onlyShown []string
	for _, n := range shown {
		if key := strings.TrimLeft(n, "0"); count[key] > 0 {
			count[key]--
		} else {
			onlyShown = append(onlyShown, n)
		}
	}
	var onlyGiven []string
	for _, n := range given {
		if key := strings.TrimLeft(n, "0"); count[key] > 0 {
			count[key]--
			onlyGiven = append(onlyGiven, n)
		}
	}
	unlike := func(numbers, others []string) bool {
		all := strings.Join(others, "")
		*steps -= len(numbers) * len(all)
		return *steps >= 0 && slices.ContainsFunc(numbers, func(n string) bool { return !strings.Contains(all, strings.TrimLeft(n, "0")) })
	}
	return len(onlyGiven) > 0 && len(onlyShown) > 0 && unlike(onlyGiven, onlyShown) && unlike(onlyShown, onlyGiven)
}

// missing returns the words of one text that another one does not have.
func missing(from, in textWords, steps *int) (list []string) {
	has := make(map[string]bool, len(in.words))
	for _, w := range in.words {
		has[w] = true
	}
	for _, w := range from.words {
		if has[w] {
			continue
		}
		if *steps -= len(in.joined); *steps < 0 {
			return nil
		}
		if !strings.Contains(in.joined, w) {
			list = append(list, w)
		}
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

// initials returns the first letters of all words, which an acronym on the page may stand for.
func initials(text string) string {
	var b strings.Builder
	for _, w := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) }) {
		r, _ := utf8.DecodeRuneInString(w)
		b.WriteRune(r)
	}
	return b.String()
}

// acronym reports whether a word on the page may stand for a text with these initials: "HTML" for
// "Hypertext Markup Language", which has only three of the four letters at the start of a word.
func acronym(word, initials string) bool {
	return strings.Contains(initials, word) || len(initials) >= 3 && related(initials, word)
}

// blank reports whether nobody can hear or see a character.
func blank(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
}

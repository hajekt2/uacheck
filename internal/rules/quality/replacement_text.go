package quality

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
)

const (
	longWord        = 4        // letters of a word that is compared; shorter ones are often abbreviations and units
	lostWords       = 3        // words of the page that a text about something else lacks, and more than half of them
	wordsPerDigit   = 2        // that a digit can stand for at most
	maxCompareSteps = 64 << 20 // characters that are searched, for all texts of a document
	readSteps       = 16       // what it costs to take a character apart, in steps
)

// ReplacementTextMatchesPage compares ActualText, and Alt where it stands for text, with the text
// that the page shows. A replacement text exists because it may differ, so only a blank text, most
// words missing, and other digits in the same text are reported. Whether an alternative text
// describes a picture is not judged.
func ReplacementTextMatchesPage(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	res := rule.Result{RuleID: "replacement-text-matches-page"}
	known, unread, err := doc.ReplacementTexts(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	steps := maxCompareSteps
	found := map[*facts.Element]int{}
	for _, r := range known {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		code, message, at := compareReplacement(&r, &steps)
		if steps < 0 {
			unread = append(unread, facts.Unread{Why: "replacement-text-limit"})
			break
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
	for _, u := range unread {
		doubts.addPage(&res, u.Page, u.Why, "uacheck could not compare every replacement text with the page, because a part of the document could not be read or is too large.")
	}
	return finishQuality(&res), nil
}

// compareReplacement returns a code, the rest of a sentence, and the place in the shown text when the
// two texts do not say the same. The answer counts only when steps are left after it.
func compareReplacement(r *facts.Replacement, steps *int) (code, message string, at int) {
	const advice = " Compare the two, and correct the one that is wrong."
	*steps -= readSteps * (len(r.Text) + len(r.Shown))
	switch {
	case *steps < 0 || r.Text == r.Shown:
	case strings.TrimFunc(r.Text, blank) == "":
		// An empty Alt describes nothing, and the text is still read. Programs draw the bullet of a
		// list as the letter "o".
		at = strings.IndexFunc(r.Shown, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) })
		if at >= 0 && !r.Alternative && strings.TrimSpace(r.Shown) != "o" {
			return "replacement-blank", "is blank, so this text on the page is not read. Remove the ActualText entry, or give it the words that the page shows. If the text is only decoration, mark it as an artifact.", at
		}
	default:
		if at = otherNumber(r.Text, r.Shown); at >= 0 {
			return "replacement-other-number", "has another number than the page shows." + advice, at
		}
		if at = otherText(r.Text, r.Shown, steps); at >= 0 && !r.Formula { // which is read in words
			return "replacement-other-text", "lacks most of the words that the page shows. If it says the same in other words, it can stay. Otherwise give it the words of the page.", at
		}
	}
	return "", "", 0
}

var (
	digit   = regexp.MustCompile(`\p{N}`)
	ascii   = regexp.MustCompile(`[0-9]`)
	date    = regexp.MustCompile(`[0-9]+( ?[-/.] ?[0-9]+)+`)
	acronym = regexp.MustCompile(`(^|\PL)\p{Lu}{2,6}(\PL|$)`) // such as "UNICEF"
	piece   = regexp.MustCompile(`[^\s\p{Z}]+`)
	letters = regexp.MustCompile(`[\p{Latin}\p{Greek}\p{Cyrillic}\p{M}\p{Cf}]+`) // scripts with spaces between words
)

// wordsOf returns the parts of a text without case, accents and ligatures, and where they begin.
func wordsOf(text string, part *regexp.Regexp) (words []string, places []int) {
	for _, m := range part.FindAllStringIndex(text, -1) {
		word := strings.Map(func(r rune) rune {
			if unicode.IsMark(r) || blank(r) {
				return -1
			}
			return unicode.ToLower(r)
		}, norm.NFKD.String(text[m[0]:m[1]]))
		if word != "" {
			words, places = append(words, word), append(places, m[0])
		}
	}
	return words, places
}

// otherNumber returns the place where two texts differ when nothing but the digits 0 to 9 differs,
// and -1 otherwise. A number that is written in another way may be the same one, and so may a date whose day
// and month are exchanged.
func otherNumber(given, shown string) int {
	there, _ := wordsOf(given, piece)
	words, places := wordsOf(shown, piece)
	g, s := strings.Join(there, " "), strings.Join(words, " ")
	if ascii.ReplaceAllString(g, "0") != ascii.ReplaceAllString(s, "0") || date.ReplaceAllStringFunc(g, sortedDate) == date.ReplaceAllStringFunc(s, sortedDate) {
		return -1
	}
	at := 0
	for g[at] == s[at] {
		at++
	}
	return places[strings.Count(s[:at], " ")]
}

func sortedDate(date string) string {
	groups := strings.FieldsFunc(date, func(r rune) bool { return r < '0' || r > '9' })
	slices.Sort(groups)
	return strings.Join(groups, "-")
}

// otherText returns the place of the first word of the page that the replacement text lacks when it
// lacks most of them, and -1 otherwise or when the texts may say the same in another way.
func otherText(given, shown string, steps *int) int {
	there, _ := wordsOf(given, letters)
	words, places := wordsOf(shown, letters)
	if writtenShort(given, there) || writtenShort(shown, words) {
		return -1
	}
	has, all := map[string]bool{}, strings.Join(there, "") // a word may be parted at the end of a line
	for _, t := range there {
		has[t] = true
	}
	long, lost := 0, []int{} // places
	counted := map[string]bool{}
	for i, w := range words {
		if utf8.RuneCountInString(w) < longWord || counted[w] {
			continue
		}
		counted[w] = true
		if long++; has[w] {
			continue
		}
		if *steps -= 2 * len(all); *steps < 0 {
			return -1
		}
		if !strings.Contains(all, w) && !slices.ContainsFunc(there, func(t string) bool { return shortFor(t, w) || shortFor(w, t) }) {
			lost = append(lost, places[i])
		}
	}
	if len(lost) < lostWords || 2*len(lost) <= long {
		return -1
	}
	// Digits that only one text has may stand for words of the other one: "500" for "five hundred".
	// They do not when the replacement is just the beginning of the text.
	digits := len(digit.FindAllString(given, -1)) - len(digit.FindAllString(shown, -1))
	if len(lost) <= wordsPerDigit*max(digits, -digits) && !strings.HasPrefix(strings.Join(words, " "), strings.Join(there, " ")) {
		return -1
	}
	return lost[0]
}

// writtenShort reports whether a text has an acronym, which the other one may write in full, or as
// many digits as words. The words for a number are about as many as its digits.
func writtenShort(text string, words []string) bool {
	return acronym.MatchString(text) || len(digit.FindAllStringIndex(text, -1)) >= len(words)
}

// shortFor reports whether a word may be an abbreviation: it begins with the same letter as the long
// word, which has its other letters in the same order.
func shortFor(short, long string) bool {
	if _, n := utf8.DecodeRuneInString(short); !strings.HasPrefix(long, short[:n]) {
		return false
	}
	for _, r := range long {
		short = strings.TrimPrefix(short, string(r))
	}
	return short == ""
}

// blank reports whether nobody can hear or see a character.
func blank(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
}

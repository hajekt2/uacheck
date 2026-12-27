package headings

import (
	"iter"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// uacheck discounts numbering and repeated leaders so layout differences do not obscure a title match.
const (
	// maxLabelParts is the most groups of numbers in front of a title: the page number,
	// and the number of the section, as in "12 3.1 Title".
	maxLabelParts = 2
	// leaderRun is from how many equal characters on something that cannot be read is
	// taken for a leader.
	leaderRun = 3
	// longWord is from which length on a word usually says something about a title, and
	// shortWord the least when it has no longer one. Forms of a word may differ in up to
	// maxEnding letters at the end.
	longWord  = 4
	shortWord = 3
	maxEnding = 3
)

// title is a heading, or a reading of an entry of a table of contents, in a form that
// can be compared: without case, accents, punctuation and spaces between words.
type title struct {
	// labels are the numbers in front of the title. For an entry with two of them,
	// either both or only the last may be the label of the heading.
	labels []string
	// name is the rest. A title that is only a number is its own name.
	name string
	// words is name with the words kept apart, and a space at both ends. It is empty in
	// a reading that only splits the same text in another way.
	words string
	// whole is the title with its numbers, in the form of name.
	whole string
	// short is the title without the first of two leading numbers, when a title has two.
	short string
	// loose is set when a letter stands alone before another word, as in spaced letters
	// and behind a drop cap. The words are not reliable then.
	loose bool
	// cut is set when a number at the end was left out, which may be the page number.
	cut bool
}

// part is a run of letters or of digits.
type part struct {
	text  string
	digit bool
	// apart is set when white space or a leader stands before it, and not only
	// punctuation as in "3.1".
	apart bool
}

// parts splits a text. It reports false when a character in it cannot be read.
func parts(text string) ([]part, bool) {
	// Compatibility decomposition also resolves ligatures and full-width letters.
	runes := []rune(cases.Fold().String(norm.NFKD.String(text)))
	var list []part
	var run []rune
	digits, apart, marks := false, true, 0 // punctuation marks since the last run
	end := func() {
		if len(run) > 0 {
			list = append(list, part{string(run), digits, apart})
			run, apart, marks = nil, false, 0
		}
	}
	for i := 0; i < len(runes); i++ {
		c := runes[i]
		letter, digit := unicode.IsLetter(c), unicode.Is(unicode.N, c)
		switch {
		case unicode.Is(unicode.Mn, c) && unicode.Is(unicode.Inherited, c) && c != 0x3099 && c != 0x309a, unicode.Is(unicode.Cf, c):
			// An accent, but not a Japanese voicing mark, or a character that nobody
			// sees, such as a soft hyphen.
		case unicode.IsMark(c) && len(run) > 0: // a vowel sign, for example
			run = append(run, c)
		case letter || digit:
			if len(run) > 0 && digit != digits {
				end()
			}
			digits = digit
			run = append(run, c)
		case unicode.IsSpace(c) || unicode.IsControl(c):
			end()
			apart = true
		case c == unicode.ReplacementChar || unicode.Is(unicode.Co, c):
			n := 1
			for i+n < len(runes) && runes[i+n] == c {
				n++
			}
			if n < leaderRun {
				return nil, false
			}
			end()
			apart = true
			i += n - 1
		default:
			end()
			marks++
			apart = apart || marks > 1
		}
	}
	end()
	return list, true
}

// number reports whether a part can be a number: digits, a Roman number or one letter.
func (p part) number() bool {
	return p.digit || utf8.RuneCountInString(p.text) == 1 || roman.MatchString(p.text)
}

// roman matches the numbers up to 89 and nothing, which no part is.
var roman = regexp.MustCompile(`^(xl|l?x{0,3})(ix|iv|v?i{0,3})$`)

// pageWords may stand before the page number of an entry.
var pageWords = map[string]bool{}

func init() {
	for _, word := range strings.Fields("p pp pg page pages s sid sida side sidan seite seiten sivu str strana strona pag pagina pagine") {
		pageWords[word] = true
	}
}

// readings are a title as newTitle splits it, and with fewer numbers in front. What looks
// like a number can be a letter of the title, as in "S U M M A R Y" and "I ntroduction".
func readings(list []part) []title {
	first := newTitle(list)
	titles := []title{first}
	add := func(labels []string, name, short string) {
		titles = append(titles, title{labels: labels, name: name, whole: first.whole, short: short, loose: first.loose})
	}
	if len(first.labels) > 1 {
		at := 0
		for at == 0 || !list[at].apart {
			at++
		}
		rest := join(list[at:])
		add([]string{join(list[:at])}, rest, rest)
	}
	if len(first.labels) > 0 {
		add(nil, first.whole, "")
	}
	return titles
}

// newTitle splits the numbers in front from the rest.
func newTitle(list []part) title {
	at, last := 0, 0 // where the name and the last label begin
	var labels []string
	for len(labels) < maxLabelParts {
		end := at
		for end < len(list) && (end == at || !list[end].apart) && list[end].number() {
			end++
		}
		// "3D" and "A-frame" begin with a word, not with a number.
		if end == at || end == len(list) || !list[end].apart && !list[end-1].digit {
			break
		}
		labels = append(labels, join(list[at:end]))
		last, at = at, end
	}
	if last > 0 {
		labels = []string{join(list[last:at]), join(list[:at])}
	}
	loose := false
	for i := 1; i < len(list); i++ {
		alone := list[i-1]
		loose = loose || alone.apart && !alone.digit && utf8.RuneCountInString(alone.text) == 1 && list[i].apart && !list[i].digit
	}
	return title{labels: labels, name: join(list[at:]), words: " " + spaced(list[at:]) + " ", whole: join(list), loose: loose}
}

// entryTitles are the readings of an entry: as it is, and without a page number at its
// end.
func entryTitles(list []part) []title {
	titles := readings(list)
	cut := func(end int) {
		for _, t := range readings(list[:end]) {
			t.cut = true
			titles = append(titles, t)
		}
	}
	n := len(list)
	if n < 2 || !list[n-1].digit && (!list[n-1].apart || !roman.MatchString(list[n-1].text)) {
		return titles
	}
	cut(n - 1)
	// A page number such as "3-12" or "A-5", or one after a word, as in "p. 5".
	start := n - 1
	for start > 0 && !list[start].apart && list[start-1].number() {
		start--
	}
	if start == n-1 && list[start].apart && list[start-1].apart && pageWords[list[start-1].text] {
		start--
	}
	if start > 0 && start < n-1 {
		cut(start)
	}
	return titles
}

// join writes parts without spaces, because a line break or a hyphen can stand in a
// word. Only numbers stay apart.
func join(list []part) string {
	var b strings.Builder
	for i, p := range list {
		if i > 0 && p.digit && list[i-1].digit {
			if p.apart {
				b.WriteByte(' ')
			} else {
				b.WriteByte('.')
			}
		}
		b.WriteString(p.text)
	}
	return b.String()
}

func spaced(list []part) string {
	texts := make([]string, len(list))
	for i, p := range list {
		texts[i] = p.text
	}
	return strings.Join(texts, " ")
}

// keywords are the words that say something about a title, also without their endings.
// Scripts without spaces have pairs of characters instead.
func keywords(list []part, least int) []string {
	var words []string
	for _, p := range list {
		if p.digit {
			continue
		}
		text := []rune(p.text)
		if slices.ContainsFunc(text, func(r rune) bool {
			return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Thai, unicode.Lao, unicode.Khmer, unicode.Myanmar)
		}) {
			for i := 0; i+1 < len(text); i++ {
				words = append(words, string(text[i:i+2]))
			}
			continue
		}
		if len(text) < least {
			continue
		}
		for n := len(text); n >= shortWord && n >= len(text)-maxEnding; n-- {
			words = append(words, string(text[:n]))
		}
	}
	slices.Sort(words)
	return slices.Compact(words)
}

// sameLabel reports whether the numbers in front of two titles do not differ. One title
// may have none.
func (t title) sameLabel(o title) bool {
	return len(t.labels) == 0 || len(o.labels) == 0 || slices.ContainsFunc(t.labels, func(l string) bool { return slices.Contains(o.labels, l) })
}

func (t title) matches(o title) bool { return t.name == o.name && t.sameLabel(o) }

// maybeIn reports whether a title is in another one if spaces do not count. That is only
// of interest when they are not reliable in one of them.
func (t title) maybeIn(o title) bool {
	return (t.loose || o.loose) && utf8.RuneCountInString(t.name) >= longWord && strings.Contains(o.whole, t.name)
}

// titleIndex finds what has a title that matches another one.
type titleIndex map[string][]*heading

// anyLabel stands for every label in a key of an index.
const anyLabel = "*"

func titleKey(name, label string) string { return name + "\x00" + label }

// wholeKey is for a title with all of its numbers. No name begins like that.
func wholeKey(t title) string { return "\x00" + t.whole }

// shortKey is for a title with either all of its numbers or with the first of two
// leading numbers left out. No name or wholeKey begins like that.
func shortKey(text string) string { return "\x01" + text }

func (x titleIndex) add(h *heading) {
	put := func(key string) {
		if list := x[key]; len(list) == 0 || list[len(list)-1] != h {
			x[key] = append(list, h)
		}
	}
	for _, t := range h.titles {
		put(wholeKey(t))
		put(shortKey(t.whole))
		if t.short != "" {
			put(shortKey(t.short))
		}
	}
	for _, t := range slices.Concat(h.titles, h.inner) {
		put(titleKey(t.name, anyLabel))
		if len(t.labels) == 0 {
			put(titleKey(t.name, ""))
		}
		for _, label := range t.labels {
			if label != otherLabel {
				put(titleKey(t.name, label))
			}
		}
	}
}

// all has the headings that match one of the titles. It may have one more than once.
func (x titleIndex) all(titles []title) iter.Seq[*heading] {
	return func(yield func(*heading) bool) {
		for _, t := range titles {
			labels := []string{anyLabel}
			if len(t.labels) > 0 {
				labels = append([]string{""}, t.labels...)
			}
			for _, label := range labels {
				for _, h := range x[titleKey(t.name, label)] {
					if !yield(h) {
						return
					}
				}
			}
		}
	}
}

// first returns one of the headings that match, or nil.
func (x titleIndex) first(titles []title) *heading {
	for h := range x.all(titles) {
		return h
	}
	return nil
}

// same reports whether a heading has one of the titles with the same numbers in front, or
// none like it.
func (x titleIndex) same(titles []title) bool {
	return slices.ContainsFunc(titles, func(t title) bool { return len(x[wholeKey(t)]) > 0 })
}

// sameShort reports whether a heading matches a title when a leading page number before
// a section label is left out of either one.
func (x titleIndex) sameShort(titles []title) bool {
	return slices.ContainsFunc(titles, func(t title) bool {
		return len(x[shortKey(t.whole)]) > 0 || t.short != "" && len(x[shortKey(t.short)]) > 0
	})
}

// otherLabel is the label of a title that has one, but not one that can be compared. It
// only matches a title without a label.
const otherLabel = "\x00"

func (t title) hasLetters() bool { return strings.ContainsFunc(t.name, unicode.IsLetter) }

// Package language compares the language of a text with the one that is declared for it. It knows
// some languages by their most common short words, and scripts by their letters. It says nothing
// when it is not sure, and nothing about a declared language that it does not know.
package language

import (
	"math/bits"
	"slices"
	"strings"
	"sync"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// What a text needs to be in another language: different common words of that language, and the
// share of its words that such words are. A longer text needs a smaller share, because some languages
// have few short words. A short text needs to be a sentence, because titles have such words too.
const (
	sentenceLength, sentenceWords, sentenceShare = 8, 3, 0.35
	fewWords, fewShare                           = 4, 0.2
	manyWords, manyShare                         = 7, 0.1

	// ownShare is how many words of the declared language may stand beside one of the other.
	// More of them make a text in both.
	ownShare = 0.15
	// titleWords is what a text needs that may be made of titles or names: it has a year, as a
	// citation does, or more than half of its words begin with a capital letter.
	titleWords = 8

	otherScript   = 0.8 // share of the letters
	scriptWords   = 8   // that a text needs in it, where there are spaces between words
	scriptLetters = 20  // and where there are none
)

// Sample is what counts of a text.
type Sample struct {
	Words    int                 // of two letters or more
	common   []uint16            // the words that are in a list
	letters  [len(alphabets)]int // in each script
	capitals int                 // words that begin with a capital letter and go on with a small one
	year     bool
	sentence bool // it ends like one
}

type wordTable struct {
	ids       map[string]uint16
	languages []uint64 // that have a word, one bit for each list
	inNames   []bool
	alike     map[string]uint64 // the lists about a language and those much like it
}

var table = sync.OnceValue(func() (t wordTable) {
	t.ids, t.alike = map[string]uint16{}, map[string]uint64{}
	for i, l := range words {
		for tag := range strings.FieldsSeq(l.tags) {
			t.alike[tag] |= 1 << i
		}
		for word := range strings.FieldsSeq(l.common) {
			id, known := t.ids[word]
			if !known {
				id = uint16(len(t.languages))
				t.ids[word], t.languages = id, append(t.languages, 0)
			}
			t.languages[id] |= 1 << i
		}
	}
	t.inNames = make([]bool, len(t.languages))
	for word := range strings.FieldsSeq(inNames) {
		if id, known := t.ids[word]; known {
			t.inNames[id] = true
		}
	}
	return t
})

// Read counts the words of a text. Web and email addresses and names from programs are left out, and
// so is a text with braces, which is code.
func Read(text string) (s Sample) {
	if strings.ContainsAny(text, "{}") {
		return s
	}
	t := table()
	if strings.ContainsFunc(text, unicode.IsMark) {
		text = norm.NFC.String(text)
	}
	if end := strings.TrimRight(text, " \u00a0\t\r\n"); end != "" {
		s.sentence = strings.Contains(".?!", end[len(end)-1:])
	}
	var word []byte
	letters, digits, number, capital := 0, 0, 0, false
	end := func() {
		if letters > 1 {
			s.Words++
			if capital {
				s.capitals++
			}
			if id, known := t.ids[string(word)]; known {
				s.common = append(s.common, id)
			}
		}
		s.year = s.year || digits == 4 && number >= 1500 && number < 2100
		word, letters, digits, number, capital = word[:0], 0, 0, 0, false
	}
	for chunk := range strings.FieldsSeq(text) {
		if strings.ContainsAny(chunk, "@_\\") || strings.Contains(chunk, "//") || strings.Contains(chunk, "www.") {
			continue
		}
		for _, r := range chunk {
			switch {
			case r >= 'a' && r <= 'z':
				word = append(word, byte(r))
				letters++
				s.letters[0]++
			case unicode.IsLetter(r):
				word = append(word, string(unicode.ToLower(r))...)
				capital = letters == 0 && unicode.IsUpper(r) || capital && !unicode.IsUpper(r)
				letters++
				if i := scriptOf(r); i >= 0 {
					s.letters[i]++
				}
			case r >= '0' && r <= '9':
				digits, number = digits+1, (number*10+int(r-'0'))%10_000
			case r != 0xad && !unicode.IsMark(r): // a soft hyphen
				end()
			}
		}
		end()
	}
	return s
}

func scriptOf(r rune) int {
	if r < 0x250 {
		return 0
	}
	return slices.IndexFunc(alphabets[:], func(a script) bool { return unicode.Is(a.letters, r) })
}

// Add joins another text to this one.
func (s *Sample) Add(other Sample) {
	s.Words += other.Words
	s.capitals += other.capitals
	s.common = append(s.common, other.common...)
	for i, n := range other.letters {
		s.letters[i] += n
	}
	s.year, s.sentence = s.year || other.year, false
}

// Name returns the English name of a language, or nothing when uacheck does not know it.
func Name(tag string) string {
	if name := names[tag]; name != "" {
		return name
	}
	for _, l := range words {
		if l.first() == tag {
			return l.name
		}
	}
	return ""
}

func (l wordList) first() string {
	first, _, _ := strings.Cut(l.tags, " ")
	return first
}

// Other is what a text seems to be written in.
type Other struct {
	Name string
	// Family is the same for languages that are too much alike to tell short texts apart.
	Family string
}

// Compare returns the language of a text when that is clearly not the declared one. Own says that
// the text has common words of the declared language, or that uacheck does not know that language.
func (s *Sample) Compare(declared string) (other Other, sure, own bool) {
	t := table()
	mine, languages := t.alike[declared], t.languages
	if mine == 0 && scripts[declared] == nil {
		return Other{}, false, true
	}
	var score [64]int
	for _, id := range s.common {
		if languages[id]&mine == 0 {
			for left := languages[id]; left != 0; left &= left - 1 {
				score[bits.TrailingZeros64(left)]++
			}
		}
	}
	best := 0
	for i := range words {
		if score[i] > score[best] {
			best = i
		}
	}
	ownWords, otherWords, different := 0, 0, map[uint16]bool{}
	for _, id := range s.common {
		switch has := score[best] > 0 && languages[id]&(1<<best) != 0; {
		case t.inNames[id]:
		case languages[id]&mine == 0 && has:
			otherWords++
			different[id] = true
		case languages[id]&mine != 0 && !has:
			ownWords++
		}
	}
	if score[best] > 0 {
		other = Other{Name: words[best].name, Family: words[best].first()}
	}
	alike := t.alike[other.Family]
	clear := score[best] > 0
	for i, l := range words { // that fit about as well
		switch {
		case i == best || score[i]*10 < score[best]*9:
		case alike&(1<<i) == 0:
			clear = false
		case !strings.Contains(other.Name, l.name):
			other.Name += " or " + l.name
		}
	}
	if alike != 0 {
		other.Family = words[bits.TrailingZeros64(alike)].first()
	}
	share := float64(score[best]) / float64(max(s.Words, 1))
	n := len(different)
	enough := n >= fewWords && share >= fewShare || n >= manyWords && share >= manyShare ||
		s.sentence && s.Words >= sentenceLength && n >= sentenceWords && share >= sentenceShare
	inBoth := float64(ownWords) > ownShare*float64(otherWords)
	title := (s.year || 2*s.capitals > s.Words) && n < titleWords
	sure = clear && enough && !inBoth && !title
	if !sure && ownWords == 0 { // the letters may say enough
		if name := s.foreignScript(declared); name != "" {
			return Other{name, name}, true, false
		}
	}
	return other, sure, ownWords > 0
}

// foreignScript returns what a text seems to be in when nearly all of it is in a script that the
// declared language does not use.
func (s *Sample) foreignScript(declared string) string {
	own := scripts[declared]
	all, foreign, main := 0, 0, 0
	for i, n := range s.letters {
		all += n
		if i == 0 && own == nil || slices.Contains(own, alphabets[i].letters) {
			continue
		}
		foreign += n
		if n > 0 && (main == 0 || alphabets[main].name != "Japanese" && n > s.letters[main]) {
			main = i // Japanese has Chinese letters too
		}
	}
	a := alphabets[main]
	if float64(foreign) < otherScript*float64(all) || a.spaced && s.Words < scriptWords || foreign < scriptLetters {
		return ""
	}
	return a.name
}

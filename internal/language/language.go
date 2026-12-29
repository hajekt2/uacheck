// Package language compares the language of a text with the one that is declared for it. It knows
// some languages by their most common short words, and scripts by their letters. It says nothing
// when it is not sure, and nothing about a declared language that it does not know.
package language

import (
	"cmp"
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
	// likeShare is how well a language much like the best one has to fit to be named beside it, and
	// otherShare is that for any other, which leaves it open what the text is in.
	likeShare, otherShare = 0.85, 0.9

	otherScript   = 0.8 // share of the letters
	scriptWords   = 8   // that a text needs in it, where there are spaces between words
	scriptLetters = 20  // and where there are none
)

// Sample is what counts of a text.
type Sample struct {
	Words    int                 // of two letters or more, or two letters where there are no spaces
	common   []uint16            // the words that are in a list
	letters  [len(alphabets)]int // in each script
	capitals int                 // words that begin with a capital letter and go on with a small one
	year     bool
	sentence bool // it ends like one, or has the full stop of Chinese and Japanese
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
		s.sentence = strings.Contains(".?!", end[len(end)-1:]) || strings.Contains(end, "。")
	}
	var word []byte
	var short []uint16 // words in capitals, which may be codes; those of two letters say nothing
	long, longCapitals := 0, 0
	letters, upper, dense, digits, number := 0, 0, 0, 0, 0
	first := false // the word begins with a capital letter
	end := func() {
		if letters > 1 {
			s.Words += 1 + dense/2
			if first && upper < letters {
				s.capitals++
			}
			id, known := t.ids[string(word)]
			switch {
			case letters > 3:
				long++
				if upper == letters {
					longCapitals++
				}
			case known && upper == letters:
				if letters > 2 {
					short = append(short, id)
				}
				known = false
			}
			if known {
				s.common = append(s.common, id)
			}
		}
		s.year = s.year || digits == 4 && number >= 1500 && number < 2100
		word, letters, upper, dense, digits, number, first = word[:0], 0, 0, 0, 0, 0, false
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
				if unicode.IsUpper(r) {
					first = first || letters == 0
					upper++
				}
				word = append(word, string(unicode.ToLower(r))...)
				letters++
				if i := scriptOf(r); i >= 0 {
					s.letters[i]++
					if !alphabets[i].spaced {
						dense++
					}
				}
			case r >= '0' && r <= '9':
				digits, number = digits+1, (number*10+int(r-'0'))%10_000
			case r != 0xad && !unicode.IsMark(r): // a soft hyphen
				end()
			}
		}
		end()
	}
	if 2*longCapitals > long { // the words around them are in capitals too
		s.common = append(s.common, short...)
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
	tag = shortTag(tag)
	if name := names[tag]; name != "" {
		return name
	}
	for _, l := range words {
		if first, _, _ := strings.Cut(l.tags, " "); first == tag {
			return l.name
		}
	}
	return ""
}

// Other is what a text seems to be written in: a language, or some that are much alike, or any with
// the same letters.
type Other struct {
	script int    // among the alphabets
	lists  uint64 // of the languages, one bit for each, when words say it
}

// Name returns the English names.
func (o Other) Name() string {
	name := ""
	for i, l := range words {
		if o.lists&(1<<i) != 0 && !strings.Contains(name, l.name) {
			name = strings.TrimPrefix(name+" or "+l.name, " or ")
		}
	}
	return cmp.Or(name, alphabets[o.script].name)
}

// And returns what two texts may both be in, and whether there is such a language. What is known by its
// letters only is not joined to a language that is known by its words.
func (o Other) And(p Other) (Other, bool) {
	both := Other{o.script, o.lists & p.lists}
	return both, o.script == p.script && both.lists != 0 || o == p
}

// Compare returns the language of a text when that is clearly not the declared one. Own says that
// the text has common words of the declared language, or that uacheck does not know that language.
func (s *Sample) Compare(declared string) (other Other, sure, own bool) {
	t := table()
	declared = shortTag(declared)
	mine := t.alike[declared]
	if mine == 0 && scripts[declared] == nil {
		return Other{}, false, true
	}
	var score, rest [64]int // words that the declared language lacks, and those that the best one lacks
	count := func(to *[64]int, lists uint64) {
		for ; lists != 0; lists &= lists - 1 {
			to[bits.TrailingZeros64(lists)]++
		}
	}
	for _, id := range s.common {
		if t.languages[id]&mine == 0 {
			count(&score, t.languages[id])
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
		switch has := score[best] > 0 && t.languages[id]&(1<<best) != 0; {
		case t.inNames[id]:
		case !has && t.languages[id]&mine != 0:
			ownWords++
		case !has:
			count(&rest, t.languages[id])
		case t.languages[id]&mine == 0:
			otherWords++
			different[id] = true
		}
	}
	if score[best] > 0 {
		tag, _, _ := strings.Cut(words[best].tags, " ")
		alike, most := t.alike[tag], float64(score[best])
		clear := true
		inBoth := func(n int) bool { return float64(n) > ownShare*float64(otherWords) }
		for i, l := range words {
			switch like := alike&(1<<i) != 0; {
			case l.name == words[best].name || like && float64(score[i]) >= likeShare*most:
				other.lists |= 1 << i
			case !like && (float64(score[i]) >= otherShare*most || rest[i] > 2 && inBoth(rest[i])):
				clear = false
			}
		}
		n, share := len(different), most/float64(s.Words)
		enough := n >= fewWords && share >= fewShare || n >= manyWords && share >= manyShare ||
			s.sentence && s.Words >= sentenceLength && n >= sentenceWords && share >= sentenceShare
		all, foreign, _ := s.outside(tag)
		for i, n := range s.letters {
			if n > s.letters[other.script] {
				other.script = i
			}
		}
		sure = clear && enough && !inBoth(ownWords) && float64(foreign) <= ownShare*float64(all) &&
			(n >= titleWords || !s.year && !s.named())
	}
	if !sure && ownWords == 0 && (len(different) >= titleWords || !s.named()) { // the letters may say enough
		if script := s.foreignScript(declared); script > 0 {
			return Other{script: script}, true, false
		}
	}
	return other, sure, ownWords > 0
}

// named reports whether most words begin with a capital letter, as in names and titles.
func (s *Sample) named() bool { return 2*s.capitals > s.Words }

// outside counts the letters, and those in scripts that a language does not use, with the main one.
func (s *Sample) outside(tag string) (all, foreign, main int) {
	own := scripts[tag]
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
	return all, foreign, main
}

// foreignScript returns what a text seems to be in when nearly all of it is in a script that the
// declared language does not use, and else 0.
func (s *Sample) foreignScript(declared string) int {
	all, foreign, main := s.outside(declared)
	a := alphabets[main]
	if float64(foreign) < otherScript*float64(all) || a.spaced && s.Words < scriptWords || foreign < scriptLetters || a.stops && !s.sentence {
		return 0
	}
	return main
}

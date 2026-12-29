package quality

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/language"
	"ua1.dev/uacheck/internal/rule"
)

// maxNamedPages is how many pages a message about several passages names.
const maxNamedPages = 8

// declaredScope is all text that one language is declared for.
type declaredScope struct {
	tag    string
	run    language.Sample // of the last texts, which say too little on their own
	last   []spokenPassage
	others []*otherLanguage
}

type spokenPassage struct {
	*facts.SpokenText
	words int
	other language.Other
}

// otherLanguage has the passages of a scope that are each clearly in one other language. One of them
// may be made of texts that follow each other.
type otherLanguage struct {
	language.Other
	passages [][]spokenPassage
}

// What has to change for a passage.
const (
	documentLanguage = iota
	ownEntry         // which is on a tag, on one around it or on marked content
	newEntry
	languageRepairs
)

// DeclaredLanguageFitsText compares the language that is declared for a text with the one that it
// seems to be written in. All passages with the same mistake and the same repair are one finding.
func DeclaredLanguageFitsText(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	res := rule.Result{RuleID: "declared-language-fits-text"}
	texts, unread, err := doc.SpokenTexts(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	catalog, err := doc.CatalogLanguage(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	var scopes []*declaredScope
	words, under := 0, map[*facts.Element]int{} // the words that the entry of a tag is for
	for _, t := range texts {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		sample := language.Read(t.Text)
		words += sample.Words
		under[t.From] += sample.Words
		if language.Name(t.Lang) == "" || sample.Words == 0 {
			continue
		}
		i := slices.IndexFunc(scopes, func(s *declaredScope) bool { return s.tag == t.Lang })
		if i < 0 {
			i, scopes = len(scopes), append(scopes, &declaredScope{tag: t.Lang})
		}
		if scopes[i].add(t, sample) {
			res.Counts.Passed++
		}
	}
	under[nil] = words // the document language is about all text
	found := map[*facts.Element]int{}
	for _, s := range scopes {
		s.endRun()
		for _, o := range s.others {
			for repair, passages := range o.byRepair(under) {
				if len(passages) == 0 {
					continue
				}
				f := languageFinding(s.tag, o.Name(), repair, passages, words, found)
				if repair == documentLanguage {
					f.Target = catalog
				}
				f.RuleID, f.Outcome = res.RuleID, rule.OutcomeWarn
				res.Findings = append(res.Findings, f)
				res.Counts.Warned += len(passages)
			}
		}
	}
	var doubts doubtTracker
	for _, u := range unread {
		doubts.addPage(&res, u.Page, u.Why, "uacheck could not compare the declared language with all of the text, because a part of the document could not be read or is too large.")
	}
	return finishQuality(&res), nil
}

// inherits reports whether the document language applies to a text.
func inherits(t *facts.SpokenText) bool { return t.From == nil && !t.Marked }

// add reports whether a text has words of the declared language and is not clearly in another one.
func (s *declaredScope) add(t *facts.SpokenText, sample language.Sample) bool {
	if len(s.last) > 0 && (s.last[0].Ignored != t.Ignored || inherits(s.last[0].SpokenText) != inherits(t)) {
		s.endRun()
	}
	other, sure, own := s.compare(sample, t.Ignored)
	p := spokenPassage{t, sample.Words, other}
	if !sure && !own {
		if len(s.last) > 0 || other.Name() != "" { // else nothing says that it begins here
			s.run.Add(sample)
			s.last = append(s.last, p)
		}
		return false
	}
	s.endRun()
	if sure {
		s.found(other, []spokenPassage{p})
	}
	return !sure
}

// compare compares a text with the declared language. A text that fits an entry that the standard
// ignores counts as right, because a reader may use that entry.
func (s *declaredScope) compare(sample language.Sample, ignored string) (other language.Other, sure, own bool) {
	other, sure, own = sample.Compare(s.tag)
	if sure && ignored != "" {
		_, sure, _ = sample.Compare(ignored)
		own = !sure
	}
	return other, sure, own
}

// endRun looks at the texts that follow each other without a word of the declared language, such as
// the items of a list.
func (s *declaredScope) endRun() {
	if len(s.last) > 1 {
		if other, sure, _ := s.compare(s.run, s.last[0].Ignored); sure {
			first := slices.IndexFunc(s.last, func(p spokenPassage) bool { _, both := p.other.And(other); return both })
			s.found(other, s.last[max(first, 0):])
		}
	}
	s.run, s.last = language.Sample{}, nil
}

// found adds a passage to those that may be in the same language.
func (s *declaredScope) found(other language.Other, passage []spokenPassage) {
	for _, o := range s.others {
		if both, same := o.And(other); same {
			o.Other, o.passages = both, append(o.passages, passage)
			return
		}
	}
	s.others = append(s.others, &otherLanguage{other, [][]spokenPassage{passage}})
}

// byRepair sorts the passages by what has to change. An entry is wrong when more than half of the text
// that it is for is in the other language. Else a passage needs an entry of its own.
func (o *otherLanguage) byRepair(under map[*facts.Element]int) (repairs [languageRepairs][][]spokenPassage) {
	wrong := map[*facts.Element]int{}
	for _, t := range slices.Concat(o.passages...) {
		if !t.Marked {
			wrong[t.From] += t.words
		}
	}
	for _, p := range o.passages {
		repair := newEntry
		switch from := p[0].From; {
		case !p[0].Marked && 2*wrong[from] <= under[from]:
		case inherits(p[0].SpokenText):
			repair = documentLanguage
		default:
			repair = ownEntry
		}
		repairs[repair] = append(repairs[repair], p)
	}
	return repairs
}

// languageFinding is about passages with the same mistake that need the same repair.
func languageFinding(tag, name string, repair int, passages [][]spokenPassage, words int, found map[*facts.Element]int) rule.Finding {
	type entry struct {
		at   *facts.Element
		page int // of marked content
	}
	entries, other := map[entry]bool{}, 0
	for _, t := range slices.Concat(passages...) {
		other += t.words
		if t.Marked {
			entries[entry{t.Element, t.Page}] = true
		} else {
			entries[entry{at: t.From}] = true
		}
	}
	first, at := passages[0][0], passages[0][0].Element
	f := rule.Finding{Code: "passage-language-other", Facts: map[string]any{"declared": tag, "seems_to_be": name}}
	declared := fmt.Sprintf("%s (Lang '%s')", language.Name(tag), tag)
	subject, it := "This passage seems", "it"
	if n := len(passages); n > 1 {
		subject, it = fmt.Sprintf("%d passages on %s seem", n, namePages(passages)), "them"
		f.Facts["passages"] = n
	}
	f.Message = fmt.Sprintf("%s to be in %s, but the declared language is %s. ", subject, name, declared)
	if repair != newEntry && 2*other > words {
		f.Code = "document-language-other"
		f.Message = fmt.Sprintf("Most of the text of the document seems to be in %s, but it is declared as %s. ", name, declared)
	}
	switch repair {
	case documentLanguage:
		f.Message += "Correct the document language, the Lang entry of the catalog."
	case ownEntry:
		what := "marked content"
		if !first.Marked {
			what, at = "tag", first.From
		}
		f.Message += "Correct the Lang entry of this " + what
		if n := len(entries); n > 1 {
			f.Message += fmt.Sprintf(", which is the first of %d with such an entry. Each of them needs the change", n)
			f.Facts["entries"] = n
		}
		f.Message += "."
	default:
		f.Message += fmt.Sprintf("Set Lang for %s to the language of the text.", it)
	}
	found[at]++
	box := [4]float64{math.NaN()} // none
	if first.Box != nil {
		box = first.Box.BBox()
	}
	f.Target = elementRegionTarget{elem: at, page: first.Page, seqIndex: found[at], bbox: box, excerpt: sanitizeExcerpt(first.Text)}
	return f
}

// namePages returns the pages of some passages, such as "pages 2, 3 and 5".
func namePages(passages [][]spokenPassage) string {
	var pages []string
	for _, p := range passages {
		if page := strconv.Itoa(p[0].Page); !slices.Contains(pages, page) {
			if len(pages) == maxNamedPages {
				return "pages " + strings.Join(pages, ", ") + " and more"
			}
			pages = append(pages, page)
		}
	}
	if len(pages) == 1 {
		return "page " + pages[0]
	}
	last := len(pages) - 1
	return "pages " + strings.Join(pages[:last], ", ") + " and " + pages[last]
}

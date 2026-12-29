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
	other language.Other
}

// otherLanguage has the passages of a scope that are each clearly in one other language.
type otherLanguage struct {
	language.Other
	words  int
	places []*facts.SpokenText // where each passage begins
}

// DeclaredLanguageFitsText compares the language that is declared for a text with the one that it
// seems to be written in. All passages with the same mistake are one finding. When they are more than
// half of all text, the finding is about the document.
func DeclaredLanguageFitsText(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	res := rule.Result{RuleID: "declared-language-fits-text"}
	texts, unread, err := doc.SpokenTexts(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	var scopes []*declaredScope
	words := 0
	for _, t := range texts {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		sample := language.Read(t.Text)
		words += sample.Words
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
	found := map[*facts.Element]int{}
	for _, s := range scopes {
		s.endRun()
		for _, o := range s.others {
			f, err := s.finding(ctx, doc, o, 2*o.words > words, found)
			if err != nil {
				return rule.Result{}, err
			}
			f.RuleID, f.Outcome = res.RuleID, rule.OutcomeWarn
			res.Findings = append(res.Findings, f)
			res.Counts.Warned += len(o.places)
		}
	}
	var doubts doubtTracker
	for _, u := range unread {
		doubts.addPage(&res, u.Page, u.Why, "uacheck could not compare the declared language with all of the text, because a part of the document could not be read or is too large.")
	}
	return finishQuality(&res), nil
}

// add reports whether a text has words of the declared language and is not clearly in another one.
func (s *declaredScope) add(t *facts.SpokenText, sample language.Sample) bool {
	if len(s.last) > 0 && s.last[0].Ignored != t.Ignored {
		s.endRun()
	}
	other, sure, own := s.compare(sample, t.Ignored)
	if !sure && !own {
		if len(s.last) > 0 || other.Name() != "" { // else nothing says that it begins here
			s.run.Add(sample)
			s.last = append(s.last, spokenPassage{t, other})
		}
		return false
	}
	s.endRun()
	if sure {
		s.found(other, sample.Words, t)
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
			s.found(other, s.run.Words, s.last[max(first, 0)].SpokenText)
		}
	}
	s.run, s.last = language.Sample{}, nil
}

// found adds a passage to those that may be in the same language.
func (s *declaredScope) found(other language.Other, words int, first *facts.SpokenText) {
	for _, o := range s.others {
		if both, same := o.And(other); same {
			o.Other, o.words, o.places = both, o.words+words, append(o.places, first)
			return
		}
	}
	s.others = append(s.others, &otherLanguage{other, words, []*facts.SpokenText{first}})
}

func (s *declaredScope) finding(ctx context.Context, doc *facts.Document, o *otherLanguage, most bool, found map[*facts.Element]int) (rule.Finding, error) {
	first, name := o.places[0], o.Name()
	declared := fmt.Sprintf("%s (Lang '%s')", language.Name(s.tag), s.tag)
	f := rule.Finding{Facts: map[string]any{"declared": s.tag, "seems_to_be": name}}
	if most {
		f.Code = "document-language-other"
		f.Message = fmt.Sprintf("Most of the text of the document seems to be in %s, but it is declared as %s. ", name, declared)
		switch {
		case slices.ContainsFunc(o.places, func(t *facts.SpokenText) bool { return t.From == nil && !t.Marked }):
			f.Message += "Correct the document language, the Lang entry of the catalog."
			catalog, err := doc.CatalogLanguage(ctx)
			f.Target = catalog
			return f, err
		case first.Marked:
			f.Message += "Correct the Lang entries of the marked content."
		default:
			f.Message += "Correct the Lang entry of this tag, and the document language if it is wrong too."
			f.Target = first.From
			return f, nil
		}
	} else {
		f.Code = "passage-language-other"
		subject, it := "This passage seems", "it"
		if n := len(o.places); n > 1 {
			subject, it = fmt.Sprintf("%d passages on %s seem", n, namePages(o.places)), "them"
			f.Facts["passages"] = n
		}
		f.Message = fmt.Sprintf("%s to be in %s, but the declared language is %s. Set Lang for %s to the language of the text.", subject, name, declared, it)
	}
	at := first.Element
	for e := first.From; e != nil; e = e.Parent {
		if e == first.Element { // the entry is for a part of it
			at = first.From
			break
		}
	}
	found[at]++
	box := [4]float64{math.NaN()} // none
	if first.Box != nil {
		box = first.Box.BBox()
	}
	f.Target = elementRegionTarget{elem: at, page: first.Page, seqIndex: found[at], bbox: box, excerpt: sanitizeExcerpt(first.Text)}
	return f, nil
}

// namePages returns the pages of some passages, such as "pages 2, 3 and 5".
func namePages(places []*facts.SpokenText) string {
	var pages []string
	for _, p := range places {
		if page := strconv.Itoa(p.Page); !slices.Contains(pages, page) {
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

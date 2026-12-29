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
	all    language.Sample
	texts  []*facts.SpokenText
	run    language.Sample // of the last texts, which say too little on their own
	last   []*facts.SpokenText
	others []*otherLanguage
}

// otherLanguage is the text of a scope that is clearly in one other language.
type otherLanguage struct {
	language.Other
	sample language.Sample
	places []*facts.SpokenText // where each passage begins
}

// DeclaredLanguageFitsText compares the language that is declared for a text with the one that it
// seems to be written in. All passages with the same mistake are one finding. When they are most of
// the document, the finding is about the Lang entry of the document.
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
		if language.Name(t.Lang) == "" {
			continue
		}
		i := slices.IndexFunc(scopes, func(s *declaredScope) bool { return s.tag == t.Lang })
		if i < 0 {
			i, scopes = len(scopes), append(scopes, &declaredScope{tag: t.Lang})
		}
		sample := language.Read(t.Text)
		words += sample.Words
		if scopes[i].add(t, sample) {
			res.Counts.Passed++
		}
	}
	found := map[*facts.Element]int{}
	for _, s := range scopes {
		s.endRun()
		if other, sure, _ := s.all.Compare(s.tag); sure {
			places := s.texts
			for _, o := range s.others {
				if o.Family == other.Family {
					places = o.places
				}
			}
			s.others = []*otherLanguage{{Other: other, sample: s.all, places: places}}
			res.Counts.Passed = 0
		}
		for _, o := range s.others {
			f, err := s.finding(ctx, doc, o, 2*o.sample.Words >= words, found)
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
	if sample.Words == 0 {
		return false
	}
	s.all.Add(sample)
	s.texts = append(s.texts, t)
	other, sure, own := sample.Compare(s.tag)
	if !sure && !own {
		if len(s.last) > 0 || other.Name != "" { // else nothing says that it begins here
			s.run.Add(sample)
			s.last = append(s.last, t)
		}
		return false
	}
	s.endRun()
	if sure {
		s.found(other, sample, t)
	}
	return !sure
}

// endRun looks at the texts that follow each other without a word of the declared language, such as
// the items of a list.
func (s *declaredScope) endRun() {
	if len(s.last) > 1 {
		if other, sure, _ := s.run.Compare(s.tag); sure {
			first := slices.IndexFunc(s.last, func(t *facts.SpokenText) bool {
				sample := language.Read(t.Text)
				one, _, _ := sample.Compare(s.tag)
				return one.Family == other.Family
			})
			s.found(other, s.run, s.last[max(first, 0)])
		}
	}
	s.run, s.last = language.Sample{}, nil
}

func (s *declaredScope) found(other language.Other, sample language.Sample, first *facts.SpokenText) {
	i := slices.IndexFunc(s.others, func(o *otherLanguage) bool { return o.Family == other.Family })
	if i < 0 {
		i, s.others = len(s.others), append(s.others, &otherLanguage{Other: other})
	}
	o := s.others[i]
	o.sample.Add(sample)
	o.places = append(o.places, first)
}

func (s *declaredScope) finding(ctx context.Context, doc *facts.Document, o *otherLanguage, most bool, found map[*facts.Element]int) (rule.Finding, error) {
	// All of the text together tells languages apart that are much alike.
	if other, _, _ := o.sample.Compare(s.tag); other.Family == o.Family {
		o.Other = other
	}
	first := o.places[0]
	declared := fmt.Sprintf("%s (Lang '%s')", language.Name(s.tag), s.tag)
	f := rule.Finding{Facts: map[string]any{"declared": s.tag, "seems_to_be": o.Name}}
	if most {
		f.Code = "document-language-other"
		f.Message = fmt.Sprintf("Most of the text of the document seems to be in %s, but it is declared as %s. ", o.Name, declared)
		switch {
		case first.Marked:
			f.Message += "Correct the Lang entries of the marked content."
		case first.From != nil:
			f.Message += "Correct the Lang entry of this tag, and the document language if it is wrong too."
			f.Target = first.From
			return f, nil
		default:
			f.Message += "Correct the document language, the Lang entry of the catalog."
			catalog, err := doc.CatalogLanguage(ctx)
			f.Target = catalog
			return f, err
		}
	} else {
		f.Code = "passage-language-other"
		subject, it := "This passage seems", "it"
		if n := len(o.places); n > 1 {
			subject, it = fmt.Sprintf("%d passages on %s seem", n, namePages(o.places)), "them"
			f.Facts["passages"] = n
		}
		f.Message = fmt.Sprintf("%s to be in %s, but the declared language is %s. Set Lang for %s to the language of the text.", subject, o.Name, declared, it)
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

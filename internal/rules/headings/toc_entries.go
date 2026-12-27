package headings

import (
	"cmp"
	"context"
	"iter"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// uacheck allows for imprecise link placement but requires enough words to distinguish similar headings.
const (
	// placeMargin is how far a heading may be outside of the place that a destination
	// names, in default user space units. That is about a line of text.
	placeMargin = 12
	// farBelow is how far a heading may be below that place, whatever is between them.
	farBelow = 72
	// topShare is the part of a page at its top where a destination means the whole page.
	topShare = 0.05
	// A title that stands in a longer heading is only taken for that heading when it has
	// this many words and characters.
	minInsideWords = 2
	minInsideRunes = 10
)

// EntriesLeadToHeadings advises that the link of every entry in a table of contents
// (TOCI) leads to the heading that the entry names. The standard does not ask for that,
// so this is quality advice. It judges an entry with a link annotation in a Link element
// (ISO 32000-1, 14.8.4.4.2 and 12.3.2). That an entry has none or several is for the
// rule toc-entry-contains-one-link.
func EntriesLeadToHeadings(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "toc-entry-links-heading", rules.Alone, rules.OfType("TOCI"))
	if err != nil {
		return rule.Result{}, err
	}
	if len(c.Elements) == 0 {
		return c.Done()
	}
	r := entryReader{doc: doc}
	verdicts := make([]verdict, len(c.Elements))
	// A table that leads to a heading at least once is one of headings.
	ofHeadings := map[*facts.Element]bool{}
	for i, e := range c.Elements {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		if verdicts[i], err = r.judge(ctx, e); err != nil {
			return rule.Result{}, err
		}
		if verdicts[i].outcome == rule.OutcomePass {
			ofHeadings[tableOf(e)] = true
		}
	}
	for i, e := range c.Elements {
		v := verdicts[i]
		if v.maybeOther && !ofHeadings[tableOf(e)] {
			v = undecided("other-list", "The link of this entry leads to a page where no heading matches the entry. But no other entry of the table leads to a heading either, so it may be a list of something else, such as figures or tables.", "")
		}
		switch v.outcome {
		case "":
			continue
		case rule.OutcomePass:
			c.Pass()
			continue
		case rule.OutcomeWarn:
			c.Warn(e, v.code, v.message)
		default:
			c.Undecided(e, v.code, v.message)
		}
		if v.observed != nil {
			c.Observed(v.observed)
		}
	}
	return c.Done()
}

// tableOf returns the outermost TOC around an entry, nil when there is none.
func tableOf(e *facts.Element) (table *facts.Element) {
	for ; e != nil; e = e.Parent {
		if e.Type == "TOC" {
			table = e
		}
	}
	return table
}

// verdict is the answer for one entry or one of its links. The outcome is empty when
// there is nothing to judge.
type verdict struct {
	outcome       rule.Outcome
	code, message string
	observed      map[string]any
	// maybeOther is set when the entry may name something that is no heading, such as a
	// figure.
	maybeOther bool
}

var passed = verdict{outcome: rule.OutcomePass}

func warned(code, message string, observed map[string]any) verdict {
	return verdict{outcome: rule.OutcomeWarn, code: code, message: message, observed: observed}
}

func undecided(code, message, why string) verdict {
	v := verdict{outcome: rule.OutcomeUndecided, code: code, message: message}
	if why != "" {
		v.observed = map[string]any{"reason": why}
	}
	return v
}

// entryReader keeps what the entries of one document share.
type entryReader struct {
	doc *facts.Document
	// The rest is read for the first entry with a link.
	*headingIndex
}

// entryLinks are the Link elements of an entry and what is known of their annotations.
type entryLinks struct {
	elements    int
	annotations []facts.LinkAnnotation
	// why is set when there may be more of either.
	why string
}

func (r *entryReader) links(ctx context.Context, e *facts.Element, inLink bool, found *entryLinks) error {
	if e.Type == "Link" {
		found.elements++
		inLink = true
	}
	if gap := e.OwnGap(); gap != nil {
		found.why = cmp.Or(found.why, gap.Reason)
	}
	for _, item := range e.Content {
		if !inLink || item.Kind != facts.Annotation && item.Kind != facts.OtherObject {
			continue
		}
		if item.Object == nil {
			found.why = cmp.Or(found.why, facts.WhyUnreadable)
			continue
		}
		annotation, err := r.doc.LinkAnnotation(ctx, *item.Object)
		if err != nil {
			return err
		}
		switch annotation.Link {
		case facts.Present:
			found.annotations = append(found.annotations, annotation)
		case facts.Unknown:
			found.why = cmp.Or(found.why, annotation.Why)
		}
	}
	for _, kid := range e.Children {
		if kid.TypeUnknown() {
			found.why = cmp.Or(found.why, kid.TypeWhy)
		}
		if notOfEntry(kid) {
			continue
		}
		if err := r.links(ctx, kid, inLink, found); err != nil {
			return err
		}
	}
	return nil
}

func (r *entryReader) judge(ctx context.Context, e *facts.Element) (verdict, error) {
	var links entryLinks
	if err := r.links(ctx, e, false, &links); err != nil {
		return verdict{}, err
	}
	switch {
	case links.elements == 0 && links.why == "":
		return verdict{}, nil
	case len(links.annotations) == 0:
		return undecided("link-annotation-unknown", "uacheck found no link annotation in a Link element of this entry, so it does not know where the entry leads.", links.why), nil
	}
	if r.headingIndex == nil {
		index, err := readHeadings(ctx, r.doc)
		if err != nil {
			return verdict{}, err
		}
		r.headingIndex = index
	}
	entry, err := r.readEntry(ctx, e)
	if err != nil {
		return verdict{}, err
	}
	// Several annotations usually belong to the lines of one entry and lead to one place.
	var answer verdict
	for i, link := range links.annotations {
		if i > 0 && sameLink(link, links.annotations[i-1]) {
			continue
		}
		v, err := r.follow(ctx, entry, link)
		if err != nil {
			return verdict{}, err
		}
		if answer.outcome == "" || rank(v.outcome) > rank(answer.outcome) {
			answer = v
		}
	}
	switch {
	case answer.outcome != rule.OutcomeUndecided && links.why != "":
		return undecided("link-annotation-unknown", "uacheck does not know everything that is in this entry, so it does not know where all of its links lead.", links.why), nil
	case answer.outcome == rule.OutcomeWarn && links.elements > 1:
		return undecided("several-links", "This entry has several Link elements, and not all of them lead to a heading that matches it, so uacheck does not know which one is meant to.", ""), nil
	}
	return answer, nil
}

// rank orders outcomes by what counts most for an entry with several links.
func rank(outcome rule.Outcome) int {
	return slices.Index([]rule.Outcome{rule.OutcomePass, rule.OutcomeUndecided, rule.OutcomeWarn}, outcome)
}

func sameLink(a, b facts.LinkAnnotation) bool {
	same := func(a, b *float64) bool { return a == b || a != nil && b != nil && *a == *b }
	d, o := a.Destination, b.Destination
	return d != nil && o != nil && a.Action == b.Action && a.Chained == b.Chained && a.MayWork == b.MayWork && a.Structure == nil && b.Structure == nil &&
		d.Page == o.Page && d.Fit == o.Fit && same(d.Left, o.Left) && same(d.Bottom, o.Bottom) && same(d.Right, o.Right) && same(d.Top, o.Top)
}

// follow judges one link of an entry.
func (r *entryReader) follow(ctx context.Context, entry *wording, link facts.LinkAnnotation) (verdict, error) {
	if link.Action != "" && link.Action != "GoTo" {
		return undecided("leads-outside", "The link of this entry has an action that does not simply go to a place in this document, so uacheck does not know whether it leads to the heading that the entry names.", ""), nil
	}
	if link.Chained {
		return undecided("more-actions", "The link of this entry has an action with more actions after it, so uacheck does not know where readers arrive in the end.", ""), nil
	}
	if link.Structure != nil {
		if e := r.elements[*link.Structure]; e != nil {
			// Viewers that do not know SD only follow D. MayWork is not set when the
			// element is in the place of the page, so that there is no other destination.
			alone := link.Why == facts.WhyDestinationMissing || link.Why == facts.WhyDestinationPage && !link.MayWork
			switch {
			case !r.namesHeading(entry, e), link.Destination == nil && !alone:
				return structureUnclear, nil
			case link.Destination == nil:
				return passed, nil
			}
		}
	}
	switch d := link.Destination; {
	case d == nil:
		return r.nowhere(link), nil
	case len(entry.titles) == 0:
		return undecided("entry-text-unknown", "uacheck could not read what this entry says, so it does not know which heading its link should lead to.", entry.why), nil
	default:
		v, err := r.onPage(ctx, entry, d)
		if v.outcome == rule.OutcomeWarn && link.MayWork {
			return structureUnclear, err
		}
		return v, err
	}
}

var structureUnclear = undecided("structure-destination", "The link of this entry has a structure destination, and uacheck cannot tell whether every viewer goes to the heading that the entry names.", "")

// nowhere is for a link that has no known destination.
func (r *entryReader) nowhere(link facts.LinkAnnotation) verdict {
	switch {
	case link.MayWork:
	case link.Why == "", link.Why == facts.WhyDestinationMissing, link.Why == facts.WhyDestinationNotFound:
		return warned("destination-missing", "The link of this entry leads nowhere: it has no destination, or the document does not define the one that it names.", nil)
	case link.Why == facts.WhyDestinationPage && r.geometry.PageTreeWhy == "":
		return warned("destination-page-invalid", "The destination of the link of this entry names no page of this document.", nil)
	}
	return undecided("destination-unknown", "uacheck could not read where the link of this entry leads.", link.Why)
}

// namesHeading reports whether an element is, or is in, a heading that the entry names.
func (r *entryReader) namesHeading(entry *wording, e *facts.Element) bool {
	for ; e != nil; e = e.Parent {
		if h := r.byElement[e]; h != nil {
			return slices.ContainsFunc(entry.titles, func(t title) bool { return slices.ContainsFunc(h.titles, t.matches) })
		}
	}
	return false
}

// onPage judges a link to a page by the headings there.
func (r *entryReader) onPage(ctx context.Context, entry *wording, d *facts.Destination) (verdict, error) {
	page := r.pages[d.Page]
	if page == nil {
		page = &pageHeadings{}
	}
	if page.index.first(entry.titles) != nil {
		uncut := slices.DeleteFunc(slices.Clone(entry.titles), func(t title) bool { return t.cut })
		if page.index.first(uncut) == nil && r.everywhere.first(uncut) != nil ||
			!page.index.same(entry.titles) && (r.everywhere.same(entry.titles) || !page.index.sameShort(entry.titles) && r.everywhere.sameShort(entry.titles)) {
			return ambiguous, nil
		}
		return r.place(ctx, page.index.all(entry.titles), page, d)
	}
	if r.everywhere.first(entry.titles) != nil {
		if page.index.first(entry.inner) != nil {
			return ambiguous, nil
		}
		return r.unmatched(ctx, entry, page, d)
	}
	// A line above the title, or a number beside it, can be part of one text only.
	if page.index.first(entry.inner) != nil {
		return r.place(ctx, page.index.all(entry.inner), page, d)
	}
	around, known := r.around(entry, page)
	switch {
	case !known:
		return matchLimit, nil
	case len(around) > 0:
		return r.place(ctx, slices.Values(around), page, d)
	}
	return r.unmatched(ctx, entry, page, d)
}

var ambiguous = undecided("entry-ambiguous", "The link of this entry leads to a page with a heading that only matches when a number or label does not count. A heading on another page matches with it, so uacheck does not know which one the entry names.", "")

var matchLimit = undecided("heading-match-limit", "There are too many headings and entries to compare, so uacheck does not know whether the link of this entry leads to its heading.", "")

// unmatched judges a link to a page without a heading that the entry names. It only warns
// when that heading cannot be there.
func (r *entryReader) unmatched(ctx context.Context, entry *wording, page *pageHeadings, d *facts.Destination) (verdict, error) {
	switch {
	case len(r.byElement) == 0 && r.incomplete == "":
		return undecided("no-headings", "The document has no heading, so uacheck cannot tell whether the link of this entry leads to what the entry names.", ""), nil
	case page.unread != "":
		return undecided("heading-text-unknown", "uacheck could not read all headings on the page that the link of this entry leads to, so it does not know whether one of them matches the entry.", page.unread), nil
	case r.incomplete != "":
		return undecided("headings-unknown", "No heading found on the page that the link of this entry leads to matches the entry, but there may be headings that uacheck could not find.", r.incomplete), nil
	}
	texts, err := r.textsOn(ctx, d.Page)
	if err != nil {
		return verdict{}, err
	}
	caption, known := r.begins(texts.captions, entry.titles)
	text, alsoKnown := r.begins(texts.others, entry.titles)
	next, near, pagesKnown := r.nearest(entry, d.Page)
	spaced, spacesKnown := r.spacedOut(entry, page)
	if !known || !alsoKnown || !pagesKnown || !spacesKnown {
		return matchLimit, nil
	}
	observed := map[string]any{"page": d.Page}
	// An entry can also name something that is no heading, such as a figure.
	maybe := func(code, message string) (verdict, error) {
		v := warned(code, message, observed)
		v.maybeOther = true
		return v, nil
	}
	switch {
	case caption:
		return undecided("leads-to-caption", "The link of this entry leads to the page of a matching caption. uacheck does not judge a list of figures or tables.", ""), nil
	case next == d.Page+1 && d.Top != nil && *d.Top-placeMargin <= r.floor(d.Page):
		return undecided("heading-on-next-page", "The link of this entry leads to the end of the page before the one with the heading that the entry names, so readers may well find that heading.", ""), nil
	case spaced, slices.ContainsFunc(entry.words, func(w string) bool { return page.words[w] && !r.common(w) }):
		return undecided("heading-worded-differently", "The page that the link of this entry leads to has a heading with a word of the entry in it, but no heading that matches, so uacheck does not know whether that is the one it names.", ""), nil
	case page.graphic:
		return undecided("heading-has-graphic", "No heading on the page that the link of this entry leads to matches the entry. But one of them has a figure, a drawing or an alternate description in it, which can stand for the words that are missing.", ""), nil
	case entry.described:
		return undecided("entry-text-unknown", "No heading on the page that the link of this entry leads to matches the entry. But the entry has a figure or an alternate description in it, which can stand for more words.", whyNoText), nil
	case text:
		return maybe("title-not-heading", "The link of this entry leads to a page that has the text of the entry, but not in a heading element.")
	case near != 0:
		observed["heading_page"] = near
		return warned("heading-on-other-page", "The link of this entry leads to a page without a heading that matches the entry. There is one on another page.", observed), nil
	case len(page.headings) == 0:
		return maybe("page-without-heading", "The link of this entry leads to a page that has no heading.")
	}
	return maybe("heading-not-on-page", "The link of this entry leads to a page where no heading matches the entry.")
}

// nearest returns the first page after a page with a heading that the entry names, and
// the nearest of all, or zero. Known is false when the limit was reached.
func (r *entryReader) nearest(entry *wording, from int) (next, near int, known bool) {
	for h := range r.everywhere.all(entry.titles) {
		if r.steps -= 1 + len(h.pages); r.steps < 0 {
			return 0, 0, false
		}
		for _, page := range h.pages {
			if page > from && (next == 0 || page < next) {
				next = page
			}
			if near == 0 || max(page-from, from-page) < max(near-from, from-near) {
				near = page
			}
		}
	}
	return next, near, true
}

// spacedOut reports whether a heading on a page may have the name of the entry in it, with
// spaces between its letters. Known is false when the limit was reached.
func (r *entryReader) spacedOut(entry *wording, page *pageHeadings) (found, known bool) {
	headings := page.loose
	if entry.loose() {
		headings = page.headings
	}
	for _, t := range entry.titles {
		for _, h := range headings {
			for _, o := range h.titles {
				if r.steps -= 1 + len(o.whole)/64; r.steps < 0 {
					return false, false
				}
				if t.maybeIn(o) {
					return true, true
				}
			}
		}
	}
	return false, true
}

// around finds the headings on a page that have the whole name of the entry in them, such
// as one with another line above the title. Known is false when the limit was reached.
func (r *entryReader) around(entry *wording, page *pageHeadings) (found []*heading, known bool) {
	for _, t := range entry.titles {
		if strings.Count(t.words, " ") <= minInsideWords || utf8.RuneCountInString(t.name) < minInsideRunes {
			continue
		}
		for _, h := range page.headings {
			for _, o := range h.titles {
				r.steps -= 1 + len(o.words)/64
			}
			if r.steps < 0 {
				return nil, false
			}
			if slices.ContainsFunc(h.titles, func(o title) bool { return strings.Contains(o.words, t.words) && t.sameLabel(o) }) {
				found = append(found, h)
			}
		}
	}
	return found, true
}

// place compares where the headings that match are with the place on the page that the
// destination names. One without a height shows the page from its top, or all of it.
func (r *entryReader) place(ctx context.Context, named iter.Seq[*heading], page *pageHeadings, d *facts.Destination) (verdict, error) {
	if d.Fit == "Fit" || d.Fit == "FitB" {
		return passed, nil
	}
	pg := r.geometry.Page(d.Page)
	if pg.Turned != facts.Absent {
		return undecided("page-turned", "The heading that this entry names is on the page that its link leads to. But the page is shown turned, so uacheck does not know whether the link leads to the place of the heading.", ""), nil
	}
	if d.Top == nil {
		return passed, nil
	}
	view := facts.Rect{Y0: math.Inf(-1), Y1: *d.Top}
	if d.Bottom != nil {
		view.Y0, view.Y1 = min(*d.Top, *d.Bottom), max(*d.Top, *d.Bottom)
	}
	// Of several headings the first one from there on counts.
	var found *facts.Rect
	unknown := ""
	for h := range named {
		if r.steps--; r.steps < 0 {
			return matchLimit, nil
		}
		box, why, err := r.box(ctx, h, d.Page)
		switch {
		case err != nil:
			return verdict{}, err
		case box == nil:
			unknown = cmp.Or(unknown, why, facts.WhyNothingPainted)
		case box.Y0 <= view.Y1+placeMargin && box.Y1 >= view.Y0-placeMargin && (found == nil || box.Y1 > found.Y1):
			found = box
		}
	}
	if found == nil {
		if unknown != "" {
			return undecided("heading-place-unknown", "The heading that this entry names is on the page that its link leads to, but uacheck does not know where on the page it is.", unknown), nil
		}
		if why := cmp.Or(page.unread, r.incomplete); why != "" {
			return undecided("headings-unknown", "The heading that this entry names is out of view where its link leads to, but there may be another one that uacheck could not read or find.", why), nil
		}
		return warned("heading-out-of-view", "The link of this entry leads to the page of the heading that the entry names, but to a place where the heading is out of view.", map[string]any{"page": d.Page}), nil
	}
	atTop := pg.VisibleBox != nil && view.Y1 >= pg.VisibleBox.Y1-topShare*pg.VisibleBox.Height()
	if d.Bottom != nil || atTop || view.Y1-found.Y1 <= farBelow {
		return passed, nil
	}
	return r.before(ctx, found, page, d)
}

// before looks for another heading between the place of a destination and the heading that
// was found below it. The link leads to that one then, unless it is in another column.
func (r *entryReader) before(ctx context.Context, found *facts.Rect, page *pageHeadings, d *facts.Destination) (verdict, error) {
	for _, h := range page.headings {
		if r.steps--; r.steps < 0 {
			return matchLimit, nil
		}
		box, _, err := r.box(ctx, h, d.Page)
		if err != nil {
			return verdict{}, err
		}
		if box != nil && box.Y0 >= found.Y1 && box.Y0 <= *d.Top+placeMargin && box.X0 < found.X1 && box.X1 > found.X0 {
			return undecided("other-heading-first", "The link of this entry leads to the page of the heading that the entry names, but to a place before another heading, so uacheck does not know whether readers find the right one.", ""), nil
		}
	}
	return passed, nil
}

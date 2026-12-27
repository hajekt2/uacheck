package inspect

import (
	"slices"
	"sort"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/rule"
)

var kinds = map[facts.ContentKind]string{
	facts.MarkedContent: "marked-content", facts.Annotation: "annotation", facts.XObject: "xobject", facts.OtherObject: "object",
}

// joins reports whether two content items that follow each other belong into one run.
func joins(a, b *facts.Content) bool {
	return a.Kind == facts.MarkedContent && b.Kind == facts.MarkedContent && a.Element() == b.Element() && a.Page == b.Page &&
		(a.Stream == nil && b.Stream == nil || a.Stream != nil && b.Stream != nil && *a.Stream == *b.Stream)
}

// runLength is the number of items at the start of the list that make one run.
func runLength(list []*facts.Content) int {
	n := 1
	for n < len(list) && n < rule.MaxMCIDs && joins(list[n-1], list[n]) {
		n++
	}
	return n
}

// observedContent returns the first run of the list and its length.
func observedContent(list []*facts.Content) (ObservedContent, int) {
	c, n := list[0], runLength(list)
	out := ObservedContent{Kind: kinds[c.Kind], Page: c.Page, Stream: facts.ObjectName(c.Stream), Object: facts.ObjectName(c.Object)}
	if c.Kind == facts.MarkedContent {
		for _, one := range list[:n] {
			out.MCIDs = append(out.MCIDs, one.MCID)
		}
	}
	return out, n
}

// run is content of one element without anything in between: a range of Tree.Contents.
type run struct{ from, to, page, order int }

// allRuns finds the reading order. It is the order of the structure tree, counted for each
// page.
func (b *builder) allRuns() []run {
	if b.runs != nil {
		return b.runs
	}
	contents, last := b.tree.Contents(), map[int]int{}
	b.runs = []run{}
	for i := 0; i < len(contents); {
		n, page := runLength(contents[i:]), contents[i].Page
		last[page]++
		b.runs = append(b.runs, run{i, i + n, page, last[page]})
		i += n
	}
	return b.runs
}

// runsOf are those of an element and of everything below it.
func (b *builder) runsOf(e *facts.Element) []run {
	from, to := e.ContentRange()
	runs := b.allRuns()
	first := sort.Search(len(runs), func(i int) bool { return runs[i].from >= from })
	end := sort.Search(len(runs), func(i int) bool { return runs[i].from >= to })
	return runs[first:max(first, end)]
}

func (b *builder) item(r run) (Item, error) {
	contents := b.tree.Contents()[r.from:r.to]
	first, last := contents[0], contents[len(contents)-1]
	e := first.Element()
	path, err := b.path(e)
	if err != nil {
		return Item{}, err
	}
	seen, _ := observedContent(contents)
	s, _ := e.SourceType()
	out := Item{Element: e.Index() + 1, StructPath: path, Observed: ObservedItem{S: rule.EscapeName(s), ObservedContent: seen},
		Interpreted: InterpretedItem{Order: r.order, Role: e.Type, Private: isPrivate(e)}}
	var gaps gapList
	area, err := b.region(contents, r.page, &gaps)
	if err != nil {
		return Item{}, err
	}
	if first.Kind == facts.Annotation {
		out.Observed.BBox = area
	} else {
		out.Interpreted.Region = area
	}
	for _, c := range contents {
		seqs := b.geometry.SequencesOf(c)
		if len(seqs) == 0 {
			continue
		}
		if out.Observed.Painted == 0 {
			out.Observed.Tag, out.Observed.Painted = name(seqs[0].Tag), seqs[0].SeqIndex
		}
		// The first disagreement is the one to look at.
		if back := out.Interpreted.ParentTree; back == "" || back == "agrees" {
			out.Interpreted.ParentTree = backLink(seqs[0], e)
		}
	}
	quote, err := b.tree.QuoteContent(b.ctx, first, last, maxText)
	if err != nil {
		return Item{}, err
	}
	if !out.Interpreted.Private { // of that the reader has no quote
		out.Interpreted.Text = b.quoted(quote)
	}
	out.Unavailable = gaps
	return out, nil
}

// backLink says whether the parent tree leads from a sequence to the element that lists it.
func backLink(seq *facts.MarkedSequence, e *facts.Element) string {
	switch {
	case seq.UnderArtifact:
		return "not-used-in-artifact"
	case seq.OwnerState == facts.Absent:
		return "no-entry"
	case seq.OwnerState == facts.Unknown:
		return "unknown"
	case seq.Owner == e:
		return "agrees"
	}
	return "another-element"
}

// link leads from an element to the pages. Only is a page, or zero for all of them.
func (b *builder) link(e *facts.Element, only int) (ContentLink, error) {
	out := ContentLink{Interpreted: InterpretedLink{State: "linked"}}
	read := &out.Interpreted
	runs := slices.DeleteFunc(slices.Clone(b.runsOf(e)), func(r run) bool { return only != 0 && r.page != only })
	var gaps gapList
	usable := 0
	for i, r := range runs {
		if r.page != 0 && len(read.Pages) < maxPages && !slices.Contains(read.Pages, r.page) {
			read.Pages = append(read.Pages, r.page)
		}
		if i >= maxRuns {
			out.Total = len(runs)
			continue
		}
		one, err := b.item(r)
		if err != nil {
			return out, err
		}
		if len(one.Unavailable) == 0 {
			usable++
		}
		for _, g := range one.Unavailable {
			gaps.add(g.What, g.Why)
		}
		out.Items = append(out.Items, one)
	}
	slices.Sort(read.Pages)
	if g := e.Gap(); g != nil && !e.TypeUnknown() {
		gaps.add("kids", g.Reason)
	}
	switch {
	case len(runs) == 0:
		read.State = "unavailable"
		gaps.add("content", whyNoContent)
	case usable == 0:
		read.State = "unavailable"
	case len(gaps) > 0:
		read.State = "partly-linked"
	}
	out.Unavailable = gaps
	return out, nil
}

// claimed says which element lists each marked-content sequence, on one page or, when that
// is zero, on all.
func (b *builder) claimed(page int) map[*facts.MarkedSequence]*facts.Element {
	type key struct {
		page, mcid int
		stream     pdf.Ref
		inForm     *facts.Element
	}
	claims, seen := map[*facts.MarkedSequence]*facts.Element{}, map[key]bool{}
	for _, c := range b.tree.Contents() {
		if c.Kind != facts.MarkedContent || page != 0 && c.Page != page {
			continue
		}
		k := key{page: c.Page, mcid: c.MCID}
		if c.Stream != nil {
			k.stream = *c.Stream
		}
		if len(b.geometry.SequencesFor(c.Page, c.Stream, c.MCID)) == 0 {
			k.inForm = c.Element()
		}
		if seen[k] { // any number of items can name the same sequences
			continue
		}
		seen[k] = true
		for _, seq := range b.geometry.SequencesOf(c) {
			if claims[seq] == nil {
				claims[seq] = c.Element()
			}
		}
	}
	return claims
}

func (b *builder) showOrder() error {
	b.out.Order = []Page{}
	marking, err := b.doc.ContentMarking(b.ctx)
	if err != nil {
		return err
	}
	byPage := map[int][]run{}
	for _, r := range b.allRuns() {
		byPage[r.page] = append(byPage[r.page], r)
	}
	untagged := map[int][]Untagged{}
	for _, u := range marking.Untagged {
		untagged[u.Page] = append(untagged[u.Page], Untagged{Kind: string(u.Kind), Count: u.Count, Object: facts.ObjectName(u.FormRef)})
	}
	unread := map[int]gapList{}
	for _, g := range marking.UntaggedGaps {
		if g.Page == 0 {
			b.gap(gapOf("untagged-content", g.Why))
			continue
		}
		list := unread[g.Page]
		list.add("untagged-content", g.Why)
		unread[g.Page] = list
	}
	claims, forms := b.claimed(b.request.Page), b.claimedForms()
	numbers := []int{b.request.Page}
	if b.request.Page == 0 {
		numbers = numbers[:0]
		for i := range b.geometry.Pages {
			numbers = append(numbers, i+1)
		}
		numbers = append(numbers, 0) // last, content without a known page
	}
	for _, number := range numbers {
		page := Page{Page: number, Items: []Item{}, Untagged: untagged[number]}
		if err := b.fillPage(&page, byPage[number], claims, forms, unread[number]); err != nil {
			return err
		}
		if number == b.request.Page && number != 0 || len(page.Items)+len(page.Artifacts)+len(page.NotInTree)+len(page.Untagged)+len(page.Unavailable) > 0 {
			b.out.Order = append(b.out.Order, page)
		}
	}
	return nil
}

// claimedForms are the forms and images that an element lists as a whole, by page.
func (b *builder) claimedForms() map[formOn]*facts.Element {
	forms := map[formOn]*facts.Element{}
	for _, c := range b.tree.Contents() {
		if c.Kind != facts.XObject || c.Object == nil {
			continue
		}
		if on := (formOn{c.Page, *c.Object}); forms[on] == nil {
			forms[on] = c.Element()
		}
	}
	return forms
}

type formOn struct {
	page int
	form pdf.Ref
}

func (b *builder) fillPage(page *Page, runs []run, claims map[*facts.MarkedSequence]*facts.Element, forms map[formOn]*facts.Element, gaps gapList) error {
	b.out.Total += len(runs)
	for _, r := range runs {
		if b.full() {
			b.out.Truncated = true
			break
		}
		one, err := b.item(r)
		if err != nil {
			return err
		}
		if ok, err := b.admit(one); err != nil {
			return err
		} else if ok {
			page.Items = append(page.Items, one)
			b.out.Shown++
		}
	}
	if g := b.geometry.Page(page.Page); g != nil {
		if g.ContentWhy != "" {
			gaps.add("page-content", g.ContentWhy)
		}
		for _, seq := range g.Sequences {
			artifact := seq.Artifact && (seq.Parent == nil || !seq.Parent.UnderArtifact)
			lost := seq.HasMCID && !seq.UnderArtifact && claims[seq] == nil && (seq.Stream == nil || forms[formOn{page.Page, *seq.Stream}] == nil)
			if !artifact && !lost {
				continue
			}
			b.out.Total++
			if b.full() {
				b.out.Truncated = true
				continue
			}
			one, err := b.outside(seq)
			if err != nil {
				return err
			}
			if ok, err := b.admit(one); err != nil {
				return err
			} else if !ok {
				continue
			}
			b.out.Shown++
			if artifact {
				page.Artifacts = append(page.Artifacts, one)
			} else {
				page.NotInTree = append(page.NotInTree, one)
			}
		}
	}
	page.Unavailable = gaps
	return nil
}

// outside shows a sequence that no element lists.
func (b *builder) outside(seq *facts.MarkedSequence) (Outside, error) {
	var out Outside
	out.Observed.Tag, out.Observed.Stream, out.Observed.Painted = name(seq.Tag), facts.ObjectName(seq.Stream), seq.SeqIndex
	if seq.HasMCID {
		out.Observed.MCID = &seq.MCID
	}
	var gaps gapList
	out.Interpreted.Region, out.Interpreted.Artifact = boxOf(seq.Box), seq.UnderArtifact
	if seq.BoxWhy != "" {
		gaps.add("region", seq.BoxWhy)
	}
	var err error
	if out.Interpreted.Text = b.sequenceText(seq); seq.Owner != nil {
		out.Interpreted.ParentTree, err = b.path(seq.Owner)
	}
	out.Unavailable = gaps
	return out, err
}

func (b *builder) sequenceText(seq *facts.MarkedSequence) *Text {
	if seq.Owner != nil && isPrivate(seq.Owner) {
		return nil
	}
	text, more := cut(seq.CollectionText, maxText)
	if facts.IsBlankText(text) {
		text = ""
	}
	return b.quoted(facts.Quote{Text: text, Cut: more, Unread: seq.CollectionTextWhy != ""})
}

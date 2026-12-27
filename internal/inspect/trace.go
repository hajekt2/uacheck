package inspect

import (
	"cmp"
	"errors"
	"slices"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/report"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules/contrast"
)

// Ask looks up the finding of a request in the results of all rules. The error is a
// *report.WrongRequest when the ID does not lead to one finding, as with uacheck show.
func Ask(catalogue *rule.Catalogue, results []rule.Result, input report.FileFacts, request Request) (*About, error) {
	file, err := report.Build(input, catalogue, results, report.Options{NoText: request.NoText})
	if err != nil {
		return nil, err
	}
	shown, err := file.Show(request.Finding, request.Rule)
	if err != nil {
		return nil, err
	}
	about := &About{Shown: shown}
	for _, r := range results {
		for i := range r.Findings {
			if shown.Found && r.Findings[i].ID == shown.ID {
				about.Finding = &r.Findings[i]
			}
		}
	}
	if shown.Found && about.Finding == nil {
		return nil, errors.New("inspect: the finding is in no result")
	}
	return about, nil
}

// Reasons why no element is linked to a finding.
const (
	whyAboutDocument = "finding-about-document"
	whyAboutPage     = "finding-about-page"
	whyAboutFont     = "finding-about-font"
	whyNotInTree     = "element-not-in-tree"
	whyNoTagged      = "no-tagged-text-at-place"
	whyInArtifact    = "artifact-at-place"
	whyNotListed     = "marked-content-not-in-tree"
	whyListed        = "marked-content-in-tree"
	whyOneWay        = "marked-content-not-in-parent-tree"
	whyByForm        = "content-in-same-form"
	whySmallPart     = "only-small-part-tagged"
	whyNotTagged     = "annotation-not-in-tree"
	whyByArea        = "text-in-same-area"
	whyNoSample      = "contrast-not-measured"
)

func init() {
	for why, message := range map[string]string{
		whyAboutDocument: "The finding is about the document as a whole, so it leads to no element and no page.",
		whyAboutPage:     "The finding is about a page and names no element. The reading order of the page shows which elements are on it.",
		whyAboutFont:     "The finding is about a font. A font is not part of the structure tree, and its pages say where it is used.",
		whyNotInTree:     "The finding names an element that the structure tree does not lead to.",
		whyNoTagged:      "uacheck found no tagged text in this area of the page. The text may be untagged, or its area is not known.",
		whyInArtifact:    "The content at this place of the page is marked as an artifact, and no element has it.",
		whyListed:        "The finding names marked content and no element. The structure tree lists that content in this element.",
		whyOneWay:        "The finding names marked content and no element. The structure tree lists that content in this element, but the parent tree does not lead from the content back to it.",
		whyByForm:        "The finding names a form XObject and no element. This element lists content of that form, but the finding can be about other content in it. uacheck worked that out, the file does not say it.",
		whySmallPart:     "Tagged text covers less than half of this area, so uacheck does not take it for the text of the finding. The candidates name the elements that have it.",
		whyNotListed:     "The marked content is on the page, but no structure element lists it.",
		whyNotTagged:     "No structure element is known to list this annotation.",
		whyByArea:        "The finding names an area of the page and no element. This element has text in the same area. uacheck worked that out, the file does not say it.",
		whyNoSample:      "The contrast on this page was not measured, so there are no colours to show. The finding says why.",
	} {
		reasons[why] = message
	}
}

func (b *builder) showFinding(about *About) error {
	shown := about.Shown
	t := &Trace{ID: shown.ID, Found: shown.Found}
	b.out.Finding = t
	says := &t.Interpreted
	says.Verdict, says.Message, says.Rule = shown.Verdict, shown.Message, shown.Rule
	if !shown.Found {
		return nil
	}
	b.out.Total, b.out.Shown = 1, 1
	f := *shown.Finding // without its quotes and facts when no text is wanted
	says.Finding, says.Title, says.Clause, says.Remediation = &f, shown.Guidance.Title, shown.Guidance.Clause, shown.Guidance.Remediation
	says.FactsOmitted = b.request.NoText && len(about.Finding.Facts) > 0

	e, err := b.structure(t, f.Location, about.Finding.Target)
	if err != nil {
		return err
	}
	if e == nil {
		return b.withoutElement(t, about)
	}
	content, err := b.link(e, pageWithContent(b, e, f.Location.Page))
	if err != nil {
		return err
	}
	if f.Location.On == rule.OnPage {
		if content.Outside, err = b.outsideAt(f.Location); err != nil {
			return err
		}
	}
	t.Content = &content
	if err := b.surroundings(t, e); err != nil {
		return err
	}
	return b.evidence(t, about)
}

// pageWithContent is the page of the finding when the element has content on it, else zero.
func pageWithContent(b *builder, e *facts.Element, page int) int {
	if slices.ContainsFunc(b.runsOf(e), func(r run) bool { return r.page == page }) {
		return page
	}
	return 0
}

// structure finds the element of a finding, or says why there is none.
func (b *builder) structure(t *Trace, l rule.Location, target rule.Target) (*facts.Element, error) {
	link := &StructureLink{State: "unavailable"}
	t.Structure = link
	none := func(why string) (*facts.Element, error) {
		link.Why, link.Message = why, reasons[why]
		return nil, nil
	}
	if b.tree.State == facts.Absent && l.On != rule.OnFont && l.On != rule.OnDocument {
		return none(whyNoTree)
	}
	var e *facts.Element
	switch {
	case l.On == rule.OnFont:
		return none(whyAboutFont)
	case l.On == rule.OnDocument:
		return none(whyAboutDocument)
	case l.StructPath != "":
		e = b.find(l.StructPath)
	case l.On == rule.OnElement && l.Object != "": // the path is too long to be written
		for _, one := range b.tree.Elements {
			if one.Ref != nil && facts.ObjectName(one.Ref) == l.Object {
				e = one
				break
			}
		}
	case l.On == rule.OnAnnotation:
		for _, c := range b.tree.Contents() {
			if c.Kind == facts.Annotation && c.Object != nil && l.Object != "" && facts.ObjectName(c.Object) == l.Object {
				e = c.Element()
				break
			}
		}
		if e == nil {
			return none(whyNotTagged)
		}
	}
	if e == nil {
		// A target that is the element itself needs no place.
		switch place := target.(type) {
		case *facts.Element:
			e = place
		case *facts.Content:
			e = place.Element()
		}
	}
	state := "linked"
	switch {
	case e != nil:
	case l.On == rule.OnElement:
		return none(whyNotInTree)
	case l.On == rule.OnUnknown:
		return none(l.Why)
	case len(l.MCIDs) > 0 || l.BBox != nil || l.Object != "":
		find := b.atContent
		if len(l.MCIDs) == 0 && l.BBox != nil {
			find = b.atArea
		}
		found := find(l)
		if len(found.others) > maxSiblings {
			link.CandidatesTotal, b.out.Truncated = len(found.others), true
		}
		for _, other := range found.others[:min(len(found.others), maxSiblings)] {
			path, err := b.path(other)
			if err != nil {
				return nil, err
			}
			link.Candidates = append(link.Candidates, path)
		}
		if found.e == nil {
			return none(found.why)
		}
		e, state, link.Why, link.Message = found.e, found.state, found.why, reasons[found.why]
	default:
		return none(whyAboutPage)
	}
	link.State = state
	return e, b.neighbours(link, e)
}

// neighbours shows an element with its ancestors and neighbours.
func (b *builder) neighbours(link *StructureLink, e *facts.Element) error {
	list := func(elements []*facts.Element) ([]Element, error) {
		var out []Element
		for _, one := range elements {
			shown, err := b.element(one)
			if err != nil {
				return nil, err
			}
			out = append(out, shown)
		}
		return out, nil
	}
	var ancestors []*facts.Element
	for p := e.Parent; p != nil; p = p.Parent {
		ancestors = append(ancestors, p)
	}
	slices.Reverse(ancestors)
	siblings := b.tree.Children
	if e.Parent != nil {
		siblings = e.Parent.Children
	}
	at := slices.Index(siblings, e)
	self, err := b.element(e)
	link.Element = &self
	for _, part := range []struct {
		to   *[]Element
		from []*facts.Element
	}{
		{&link.Ancestors, ancestors}, {&link.Before, siblings[max(0, at-maxSiblings):at]}, {&link.After, siblings[at+1 : min(len(siblings), at+1+maxSiblings)]},
		{&link.Children, e.Children[:min(len(e.Children), maxKids)]},
	} {
		if err == nil {
			*part.to, err = list(part.from)
		}
	}
	if len(e.Children) > maxKids {
		link.ChildrenTotal, b.out.Truncated = len(e.Children), true
	}
	return err
}

// spot is what was found where a finding is. Without an element, why is the reason.
type spot struct {
	e      *facts.Element
	others []*facts.Element // that have content there too
	state  string
	why    string
}

// atContent finds the elements that list the marked content that a location names, or
// content of the form XObject that it names.
func (b *builder) atContent(l rule.Location) spot {
	claims, forms := b.claimed(l.Page), b.claimedForms()
	var out spot
	seqs, inForm := b.sequencesAt(l)
	add := func(e *facts.Element) {
		if out.e == nil {
			out.e = e
		} else if e != out.e && !slices.Contains(out.others, e) {
			out.others = append(out.others, e)
		}
	}
	artifacts, back := 0, true
	for _, seq := range seqs {
		if seq.UnderArtifact {
			artifacts++
		}
		if e := owner(seq, claims, forms); e != nil {
			add(e)
			back = back && (seq.OwnerState == facts.Present && seq.Owner == e || claims[seq] == nil || seq.UnderArtifact)
		}
	}
	if len(l.MCIDs) > 0 && !inForm { // the content of the page may not have been read as far as that
		for _, c := range b.tree.Contents() {
			if c.Kind == facts.MarkedContent && c.Page == l.Page && c.Stream == nil && slices.Contains(l.MCIDs, c.MCID) && len(b.geometry.SequencesOf(c)) == 0 {
				add(c.Element())
			}
		}
	}
	switch {
	case out.e != nil && len(l.MCIDs) == 0:
		out.state, out.why = "matched-by-form", whyByForm
	case out.e != nil && !back:
		out.state, out.why = "linked", whyOneWay
	case out.e != nil:
		out.state, out.why = "linked", whyListed
	case len(seqs) > 0 && artifacts == len(seqs):
		out.why = whyInArtifact
	case len(l.MCIDs) > 0 || len(seqs) > 0:
		out.why = whyNotListed
	default:
		out.why = whyAboutPage
	}
	return out
}

// owner is the element that lists a sequence or the form that the sequence is in.
func owner(seq *facts.MarkedSequence, claims map[*facts.MarkedSequence]*facts.Element, forms map[formOn]*facts.Element) *facts.Element {
	if e := claims[seq]; e != nil || seq.Stream == nil {
		return e
	}
	return forms[formOn{seq.Page, *seq.Stream}]
}

// holder is the innermost sequence around some content that an element can list or that is
// an artifact, or nil.
func holder(seq *facts.MarkedSequence) *facts.MarkedSequence {
	for seq != nil && !seq.HasMCID && !seq.UnderArtifact {
		seq = seq.Parent
	}
	return seq
}

// sequencesAt are the sequences that a location names, in the order of drawing: marked
// content, everything in a form, or text in an area. Each can hold what an element lists or
// is an artifact. InForm says that the object of the location is a form on the page.
func (b *builder) sequencesAt(l rule.Location) (list []*facts.MarkedSequence, inForm bool) {
	pg := b.geometry.Page(l.Page)
	if pg == nil {
		return nil, false
	}
	isForm := func(ref *pdf.Ref) bool { return l.Object != "" && facts.ObjectName(ref) == l.Object }
	inside := func(item facts.PaintedItem) bool { return isForm(item.Stream) }
	inForm = slices.ContainsFunc(pg.Sequences, func(seq *facts.MarkedSequence) bool { return isForm(seq.Stream) })
	seen := map[*facts.MarkedSequence]bool{}
	for _, seq := range pg.Sequences {
		at := false
		switch {
		case len(l.MCIDs) > 0:
			at = seq.HasMCID && slices.Contains(l.MCIDs, seq.MCID) && (inForm && isForm(seq.Stream) || !inForm && seq.Stream == nil)
		case l.BBox != nil:
			at = coverage(textAt(seq, *l.BBox), *l.BBox) >= sameArea
		default:
			at = isForm(seq.Stream) || slices.ContainsFunc(seq.Items, inside)
		}
		if h := holder(seq); at && h != nil && !seen[h] {
			seen[h], list = true, append(list, h)
		}
	}
	return list, inForm
}

// outsideAt shows the content at a place that no element lists.
func (b *builder) outsideAt(l rule.Location) ([]Outside, error) {
	seqs, _ := b.sequencesAt(l)
	claims, forms := b.claimed(l.Page), b.claimedForms()
	var out []Outside
	for _, seq := range seqs {
		if owner(seq, claims, forms) != nil {
			continue
		}
		if len(out) == maxRuns {
			b.out.Truncated = true
			break
		}
		one, err := b.outside(seq)
		if err != nil {
			return nil, err
		}
		out = append(out, one)
	}
	return out, nil
}

// atArea finds the element whose text covers the area of a location. Its text there is the
// one whose own area is most like it. Others are elements that have text there too, the best
// fit first.
func (b *builder) atArea(l rule.Location) spot {
	pg, area := b.geometry.Page(l.Page), *l.BBox
	if pg == nil {
		return spot{why: facts.WhyNoPage}
	}
	type match struct {
		e        *facts.Element // or nil
		artifact bool           // without an element: an artifact, else marked content that is not listed
	}
	claims, forms := b.claimed(l.Page), b.claimedForms()
	texts, order := map[match]*Box{}, []match{}
	for _, seq := range pg.Sequences {
		text, h := textAt(seq, area), holder(seq)
		if text == nil || h == nil {
			continue
		}
		m := match{e: owner(h, claims, forms)}
		m.artifact = m.e == nil && h.UnderArtifact
		if texts[m] == nil {
			order = append(order, m)
		}
		texts[m] = around(texts[m], *text)
	}
	slices.SortStableFunc(order, func(a, b match) int { return cmp.Compare(likeness(*texts[b], area), likeness(*texts[a], area)) })
	var out spot
	covered := func(m match) bool { return coverage(texts[m], area) >= sameArea }
	for _, m := range order {
		switch {
		case m.e == nil:
		case out.e == nil && covered(m):
			out.e = m.e
		default:
			out.others = append(out.others, m.e)
		}
	}
	switch {
	case out.e != nil:
		out.state, out.why = "matched-by-area", whyByArea
	case covered(match{}):
		out.why = whyNotListed
	case covered(match{artifact: true}):
		out.why = whyInArtifact
	case pg.ContentWhy != "":
		out.why = pg.ContentWhy
	case len(out.others) > 0:
		out.why = whySmallPart
	default:
		out.why = whyNoTagged
	}
	return out
}

// sameArea is how much two areas have to share to be about the same text. The areas of a
// check and of the reading order are worked out apart, so they can differ a little. A check
// can also look at a part of a line, or at several lines.
const sameArea = 0.5

// textAt is the area of the text runs of a sequence that belong to an area: one of the two
// has most of the other.
func textAt(seq *facts.MarkedSequence, area Box) *Box {
	var text *Box
	for _, item := range seq.Items {
		if item.Kind != facts.ItemTextRun || item.Box == nil {
			continue
		}
		run := item.Box.BBox()
		if smaller := min(size(run), size(area)); smaller > 0 && size(shared(run, area))/smaller >= sameArea {
			text = around(text, run)
		}
	}
	return text
}

func size(b Box) float64 { return max(0, b[2]-b[0]) * max(0, b[3]-b[1]) }

func shared(a, b Box) Box {
	return Box{max(a[0], b[0]), max(a[1], b[1]), min(a[2], b[2]), min(a[3], b[3])}
}

// around is the smallest area that has both.
func around(a *Box, b Box) *Box {
	if a != nil {
		b = Box{min(a[0], b[0]), min(a[1], b[1]), max(a[2], b[2]), max(a[3], b[3])}
	}
	return &b
}

// coverage is the part of an area that some text has.
func coverage(text *Box, area Box) float64 {
	if text == nil || size(area) == 0 {
		return 0
	}
	return size(shared(*text, area)) / size(area)
}

// likeness is the part of two areas together that both have: one for the same area.
func likeness(a, b Box) float64 {
	both := size(shared(a, b))
	return both / (size(a) + size(b) - both)
}

// withoutElement shows what is known of a finding that leads to no element.
func (b *builder) withoutElement(t *Trace, about *About) error {
	l := about.Finding.Location
	content := &ContentLink{Interpreted: InterpretedLink{State: "unavailable"}}
	t.Content = content
	if l.Page != 0 {
		content.Interpreted.Pages = []int{l.Page}
	}
	var err error
	if content.Outside, err = b.outsideAt(l); err != nil {
		return err
	}
	if len(content.Outside) > 0 {
		content.Interpreted.State = "linked"
	} else {
		content.Unavailable = []Gap{gapOf("content", t.Structure.Why)}
	}
	return b.evidence(t, about)
}

// surroundings adds the table and figure around an element.
func (b *builder) surroundings(t *Trace, e *facts.Element) error {
	only := e
	b.items = min(b.items, maxTraced)
	for at := e; at != nil && !at.Hidden(); at = at.Parent {
		if at.Type == "TH" || at.Type == "TD" {
			only = at
		}
		if t.Figure == nil && isFigure(at) {
			figure, err := b.figure(at)
			if err != nil {
				return err
			}
			t.Figure = &figure
		}
		if at.Type != "Table" {
			continue
		}
		if at == e {
			only = nil
		}
		table, err := b.table(at, only)
		if err != nil {
			return err
		}
		t.Table = &table
		return nil
	}
	return nil
}

// evidence adds what belongs to the topic of the rule.
func (b *builder) evidence(t *Trace, about *About) error {
	if target, ok := about.Finding.Target.(interface{ AsFont() *facts.Font }); ok {
		font, err := b.font(target.AsFont())
		if err != nil {
			return err
		}
		t.Font = &font
	}
	if about.Finding.RuleID != contrast.RuleID {
		return nil
	}
	// None of these values quotes the document.
	values := about.Finding.Facts
	c := &Contrast{Interpreted: ContrastSample{Region: about.Finding.Location.BBox, Foreground: values["foreground"], Background: values["background"],
		Ratio: values["contrast_ratio"], Required: values["required_ratio"], FontSize: values["font_size_pt"], LargeText: values["large_text"]}}
	if c.Interpreted.Ratio == nil {
		c.Unavailable = []Gap{gapOf("contrast", whyNoSample)}
	}
	t.Contrast = c
	return nil
}

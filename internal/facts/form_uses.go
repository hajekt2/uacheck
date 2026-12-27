package facts

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"

	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/rule"
)

var _ rule.Target = (*FormUse)(nil)

const (
	// maxAppearanceSteps, maxAppearanceBytes and maxAppearanceForms bound the reading of the
	// appearances of all annotations, which has its own share of the work for page content.
	maxAppearanceSteps = 16 << 20
	maxAppearanceBytes = 64 << 20
	maxAppearanceForms = 100_000
	// stepsPerRead is what one read takes from the steps, however short the content is. It bounds
	// what is kept of all reads.
	stepsPerRead = 32
	// maxChoices is the most names of patterns, fonts and graphics states that are noted for the
	// content of all pages.
	maxChoices = 200_000
	// maxFormMCIDs is the most marked content identifiers without an element that are kept
	// for the forms of one document.
	maxFormMCIDs = 200_000
)

// WhyFormMarksLimit is set when forms have more marked content identifiers than uacheck compares
// with the structure tree.
const WhyFormMarksLimit = "form-marks-limit"

// FormUses are the form XObjects that page content or appearances of annotations paint, with how
// often they do and whether marked content in them belongs to a structure element. Those in tiling
// patterns, glyphs of Type 3 fonts and soft masks are there too, when content chooses these.
type FormUses struct {
	List []*FormUse // in the order in which they are first painted
	// Gaps are the places that may paint more forms, or a form again. Dropped is the number of
	// further ones.
	Gaps    []ContentMarkingGap
	Dropped int
}

// FormUse is one form XObject. It implements rule.Target.
type FormUse struct {
	// Page is the first page that paints it.
	Page int
	// Painted is how often a Do operator is certain to paint it. A form in another one is
	// painted each time that the other one is.
	Painted int
	// Shown is how often it may be painted altogether. That also counts each appearance of an
	// annotation, as only one of them is shown at a time, and a form that is itself the
	// appearance of an annotation, for which there is no Do operator.
	Shown int
	// Repeats says that a tiling pattern, a glyph of a Type 3 font or a soft mask paints the
	// form, or that it is a soft mask itself. Nothing here says how often these are painted.
	Repeats bool
	// Linked says whether a structure element has marked content of the form itself. Why is
	// the reason when that is Unknown.
	Linked State
	Why    string

	ref     pdf.Ref
	content string
	n       int
	mayMove bool
}

// FormUses reads them on first use. The error is that of a stop, which leaves nothing behind.
func (d *Document) FormUses(ctx context.Context) (*FormUses, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if d == nil || d.PDF == nil {
		return &FormUses{Gaps: []ContentMarkingGap{{Why: WhyUnreadable}}}, nil
	}
	if d.formUses != nil {
		return d.formUses, nil
	}
	content, err := d.ContentMarking(ctx)
	if err != nil {
		return nil, err
	}
	annotations, err := d.Annotations(ctx)
	if err != nil {
		return nil, err
	}
	tree, err := d.Tree(ctx)
	if err != nil {
		return nil, err
	}
	uses, err := readFormUses(ctx, d.PDF, content, annotations, tree, maxAppearanceSteps)
	if err != nil {
		return nil, err
	}
	d.formUses = uses
	return uses, nil
}

func readFormUses(ctx context.Context, doc *pdf.Document, content *ContentMarking, annotations []*Annot, tree *Tree, steps int) (*FormUses, error) {
	r := newAppearanceReader(ctx, doc, content, tree, steps)
	uses := &FormUses{Gaps: slices.Clone(content.forms.gaps), Dropped: content.forms.dropped}
	all := map[pdf.Ref]*formCount{}
	var order []*formCount
	joined := map[*formMark]bool{} // many places share what one read says
	of := func(m *formMark) *formCount {
		c := all[m.ref]
		if c == nil {
			c = &formCount{mark: m, linked: Absent}
			all[m.ref], order = c, append(order, c)
		}
		if !joined[m] {
			joined[m] = true
			c.join(m.linkedBy(r.links.marks[m.ref], r.links.lost))
		}
		return c
	}
	for _, m := range content.forms.list {
		c := of(m)
		c.pages, c.shown = m.calls, m.calls
	}
	if r.rootState != Absent { // without a structure tree no form has content of an element
		r.shown(annotations, func(m *formMark, pages int) {
			c := of(m)
			c.shown += max(m.calls, 1) * pages
			c.inOne = max(c.inOne, m.calls)
		})
		r.repeated(content.choices, func(m *formMark) {
			c := of(m)
			c.shown += max(m.calls, 1)
			c.repeats = true
		})
	}
	if err := r.stopped(); err != nil {
		return nil, err
	}
	for _, g := range r.gaps.gaps {
		if len(uses.Gaps) >= maxMarkingGaps {
			uses.Dropped++
		} else if !slices.ContainsFunc(uses.Gaps, func(b ContentMarkingGap) bool { return b.Page == g.Page && b.Why == g.Why }) {
			uses.Gaps = append(uses.Gaps, g)
		}
	}
	uses.Dropped += r.gaps.dropped
	if r.rootState == Absent {
		uses.Gaps, uses.Dropped = nil, 0
	}

	for _, c := range order {
		use := &FormUse{Page: c.mark.page, Painted: c.pages + c.inOne, Shown: c.shown, Repeats: c.repeats, Linked: c.linked, Why: c.why, ref: c.mark.ref}
		if use.Linked != Absent {
			use.content = r.digestOf(c.mark.ref)
		}
		uses.List = append(uses.List, use)
	}
	if err := r.stopped(); err != nil {
		return nil, err
	}
	numberForms(uses)
	return uses, nil
}

type formCount struct {
	mark                *formMark // of the first read
	pages, shown, inOne int       // inOne is the most Do operators in one appearance
	repeats             bool
	linked              State
	why                 string
}

// join adds what another read of the form says about its marks. A form without resources looks them
// up by name in those of the page, so each read can say something else. One that finds content of
// an element is enough, and one that could not tell is more than one that finds none.
func (c *formCount) join(linked State, why string) {
	if linked == Present || linked == Unknown && c.linked == Absent {
		c.linked, c.why = linked, why
	}
}

// formMarks are the forms that some content paints.
type formMarks struct {
	list    []*formMark
	byRef   map[pdf.Ref]*formMark
	gaps    []ContentMarkingGap
	dropped int
	// ofPage says that something in the content is looked up by its name in the resources of the
	// page, so that it can be something else on another page.
	ofPage bool
}

func (f *formMarks) lookUp(in cachedResources) { f.ofPage = f.ofPage || in.ofPage }

type formMark struct {
	ref   pdf.Ref
	page  int
	calls int
	// linked is Present when the parent tree leads from one of its marks to an element.
	linked State
	why    string
	// loose are identifiers for which the parent tree has nothing. More says that there are
	// others.
	loose map[int]bool
	more  bool
}

func (f *formMarks) of(ref pdf.Ref, page int) *formMark {
	m := f.byRef[ref]
	if m == nil {
		if f.byRef == nil {
			f.byRef = map[pdf.Ref]*formMark{}
		}
		m = &formMark{ref: ref, page: page, linked: Absent}
		f.byRef[ref], f.list = m, append(f.list, m)
	}
	return m
}

func (f *formMarks) painted(ref pdf.Ref, page int) { f.of(ref, page).calls++ }

// mark notes a marked-content sequence in a form. Left is the number of identifiers without an
// element that can still be kept.
func (f *formMarks) mark(ref pdf.Ref, frame mcFrame, left *int) {
	m := f.byRef[ref]
	switch {
	case m == nil || m.linked == Present:
	case frame.assoc == Present:
		m.linked, m.why, m.loose = Present, "", nil
	case frame.assoc == Unknown:
		m.linked, m.why = Unknown, cmp.Or(m.why, frame.assocWhy, WhyUnreadable)
	case frame.numberWhy != "":
		m.linked, m.why = Unknown, cmp.Or(m.why, frame.numberWhy)
	case !frame.numbered || m.loose[frame.number]:
	case *left <= 0:
		m.more = true
	default:
		if m.loose == nil {
			m.loose = map[int]bool{}
		}
		*left--
		m.loose[frame.number] = true
	}
}

func (f *formMarks) gap(page int, why string, later int) {
	for i := range f.gaps {
		if g := &f.gaps[i]; g.Page == page && g.Why == why {
			g.Later = max(g.Later, later)
			return
		}
	}
	if len(f.gaps) >= maxMarkingGaps {
		f.dropped++
		return
	}
	f.gaps = append(f.gaps, ContentMarkingGap{Page: page, Why: cmp.Or(why, WhyUnreadable), Later: later})
}

// linkedBy says whether an element has marked content of the form. The parent tree or the element
// itself tells that. Listed are the identifiers that elements list for the form, and lost is the
// reason why there may be more.
func (m *formMark) linkedBy(listed map[int]bool, lost string) (State, string) {
	if m.linked == Present {
		return Present, ""
	}
	for number := range m.loose {
		if listed[number] {
			return Present, ""
		}
	}
	switch {
	case m.linked == Unknown:
		return Unknown, m.why
	case m.more && len(listed) > 0:
		return Unknown, WhyFormMarksLimit
	case len(m.loose) > 0 && lost != "":
		return Unknown, lost
	}
	return Absent, ""
}

func numberForms(uses *FormUses) {
	last := map[string]*FormUse{}
	for _, u := range uses.List {
		u.n, u.mayMove = 1, u.content == "" || len(uses.Gaps) > 0
		if before := last[u.content]; before != nil {
			u.n, u.mayMove, before.mayMove = before.n+1, true, true
		}
		last[u.content] = u
	}
}

// Locate finds the first page that paints the form. The identity is what its stream holds.
func (u *FormUse) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	if err := ctx.Err(); err != nil {
		return rule.Location{}, rule.Identity{}, err
	}
	return rule.Location{On: rule.OnPage, Page: u.Page, Object: ObjectName(&u.ref)},
		rule.Identity{Type: "form-xobject", Content: u.content, N: u.n, MayMove: u.mayMove}, nil
}

// appearanceReader reads the content of appearance streams as that of pages, apart from it.
type appearanceReader struct {
	*contentMarkingReader
	known map[drawnOn]*ContentMarking // on page 0 when it is the same on every page
	seen  map[drawnOn]bool            // whose gaps are noted
	gaps  formMarks                   // only the gaps of all appearances
}

func newAppearanceReader(ctx context.Context, doc *pdf.Document, content *ContentMarking, tree *Tree, steps int) *appearanceReader {
	r := &appearanceReader{contentMarkingReader: newContentMarkingReader(ctx, doc, steps), known: map[drawnOn]*ContentMarking{}, seen: map[drawnOn]bool{}}
	r.parentIndex, r.links = content.parents, tree.streamLinks()
	r.decodedBytes, r.inlineBytes = maxMarkingBytes-maxAppearanceBytes, maxMarkingInlineBytes-maxAppearanceBytes
	r.formCalls = maxMarkingFormCalls - maxAppearanceForms
	return r
}

// shown calls note for each form in the appearances of the annotations, with the number of pages for
// which it says the same. It ends with a gap when no steps are left.
func (r *appearanceReader) shown(annotations []*Annot, note func(m *formMark, pages int)) {
	for _, a := range annotations {
		pages := append([]int{a.Page}, a.Again...)
		if a.AppearanceWhy != "" {
			for _, page := range pages {
				r.gaps.gap(page, a.AppearanceWhy, 0)
			}
		}
		for _, stream := range eachOnce(a.Appearance) { // states may share one
			for i, page := range pages {
				if r.stopped() != nil {
					return
				}
				found, same := r.read(page, stream), 1
				if found.sameOnEachPage() && len(found.forms.gaps) == 0 { // a gap is noted for each page
					same = len(pages) - i
				}
				for _, m := range found.forms.list {
					note(m, same)
					r.steps--
				}
				if r.budgetHit = r.budgetHit || r.steps <= 0; r.budgetHit {
					r.gaps.gap(page, WhyContentLimit, len(r.doc.Pages)-page)
					return
				}
				if same > 1 {
					break
				}
			}
		}
	}
}

// sameOnEachPage says whether another page would have the same result. That is also so when the
// content could not be read to its end, because the gap for that is what counts then.
func (c *ContentMarking) sameOnEachPage() bool { return !c.forms.ofPage }

// read returns what is known about the content of one appearance stream. It reads that once, or
// once for each page when a part without resources looks something up in those of the page. After
// the last step it has only a gap for what it did not read before, and does not keep that.
func (r *appearanceReader) read(page int, stream pdf.Ref) *ContentMarking {
	here, everywhere := drawnOn{page, stream}, drawnOn{0, stream}
	found := r.known[everywhere]
	if found == nil {
		found = r.known[here]
	}
	if r.steps--; r.steps <= 0 {
		r.budgetHit = true
	}
	if found == nil {
		found = r.readOnce(page, stream, true, nil)
		switch {
		case r.budgetHit:
		case found.sameOnEachPage():
			r.known[everywhere] = found
		default:
			r.known[here] = found
		}
	}
	if len(found.forms.gaps) > 0 && !r.seen[here] {
		if r.steps -= stepsPerRead; !r.budgetHit {
			r.seen[here] = true
		}
		for _, g := range found.forms.gaps {
			r.gaps.gap(page, g.Why, g.Later)
		}
	}
	return found
}

// readOnce reads the content of a stream with its own resources, unless some are given. An
// element can have marked content in a form, and also the whole form. The result has the counts and
// forms, but does not name each finding.
func (r *appearanceReader) readOnce(page int, stream pdf.Ref, form bool, resources *cachedResources) *ContentMarking {
	if r.steps -= stepsPerRead; r.steps <= 0 {
		r.budgetHit = true
	}
	outer := r.contentMarkingReader
	r.contentMarkingReader = outer.again()
	out := r.out
	r.scan(page, stream, form, resources)
	outer.steps, outer.decodedBytes, outer.inlineBytes, outer.formCalls, outer.budgetHit = r.steps, r.decodedBytes, r.inlineBytes, r.formCalls, r.budgetHit
	r.contentMarkingReader = outer
	out.Untagged, out.ArtifactsInTagged, out.TaggedInArtifact = nil, nil, nil
	return out
}

func (r *appearanceReader) scan(page int, stream pdf.Ref, form bool, resources *cachedResources) {
	if form {
		r.out.forms.of(stream, page) // no Do operator paints it
	}
	if r.budgetHit {
		r.addGapAll(page, WhyContentLimit, 0)
		return
	}
	v, why := r.resolve(reference(stream), "stream")
	if why != "" || v.Kind == "" {
		r.addGapAll(page, cmp.Or(why, WhyUnreadable), 0)
		return
	}
	data, why := r.decodeStream(stream)
	if why != "" {
		r.addGapAll(page, why, 0)
		return
	}
	d := r.newDict(v)
	pageRef := r.doc.Pages[page-1].ObjectRef
	inherited, why := r.resourcesOf(pageRef, pdf.Ref{})
	ofPage := cachedResources{ofPage: true, id: idOf(inherited), dict: r.newDict(inherited), why: why}
	if resources == nil {
		own := r.getFormResources(pageRef, stream, d, ofPage)
		resources = &own
	}
	var stack []mcFrame
	if form {
		switch owner := r.links.object(stream, r.lookupObject(stream, d)); owner.state {
		case Present:
			r.out.TaggedPassed++
			stack = append(stack, mcFrame{inForm: true, assoc: Present, elemRef: owner.elemRef})
		case Unknown:
			r.addTaggedGap(page, owner.why, 0)
			stack = append(stack, mcFrame{inForm: true, assoc: Unknown, assocWhy: owner.why})
		}
	}
	r.activeForms[stream] = true
	r.scanStream(page, pageRef, d, &stream, 1, *resources, ofPage, data, &stack, 1)
	delete(r.activeForms, stream)
}

// digestOf is a digest of the data in a stream, or "" when that is not known.
func (r *appearanceReader) digestOf(stream pdf.Ref) string {
	data, why := r.decodeStream(stream)
	if why != "" {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:16])
}

func eachOnce(streams []pdf.Ref) []pdf.Ref {
	if len(streams) < 2 {
		return streams
	}
	seen := make(map[pdf.Ref]bool, len(streams))
	var once []pdf.Ref
	for _, s := range streams {
		if !seen[s] {
			seen[s] = true
			once = append(once, s)
		}
	}
	return once
}

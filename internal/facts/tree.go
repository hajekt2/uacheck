package facts

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"ua1.dev/uacheck/internal/pdf"
)

// State says what is known about one thing in the file. The zero value is
// Unknown, so that forgetting to look never reads as "not there".
type State int

const (
	// Unknown means the thing could not be read or understood.
	Unknown State = iota
	// Absent means it was looked for and the file does not have it.
	Absent
	Present
)

// Reasons why something is unknown. They are kebab-case, so a rule can use one
// as the code of an undecided finding.
const (
	WhyUnreadable   = "object-unreadable"  // the object is damaged or its identity is not proven
	WhyMissing      = "object-missing"     // the object a reference names was not found, and may be lost
	WhyWrongType    = "wrong-type"         // the value has a type the entry does not allow
	WhyDuplicateKey = "duplicate-key"      // the dictionary holds the key more than once
	WhyBadText      = "text-undecodable"   // some bytes stand for no character
	WhyNoType       = "type-missing"       // the element has no S entry
	WhyLongName     = "name-too-long"      // the name exceeds maxName
	WhyConflict     = "attribute-conflict" // two attribute objects give a value
	WhyBadMCID      = "mcid-invalid"       // a marked-content reference has no usable MCID
	WhySharedKid    = "kid-shared"         // the kid already belongs to another place in the tree
	WhyKidLoop      = "kid-loop"           // the kid is one of the element's own ancestors
	WhyBadKid       = "kid-invalid"        // the kid is nothing that may stand there
	WhyNoField      = "field-unknown"      // it is not certain to which form field a widget belongs
	WhyDepthLimit   = "depth-limit"
	WhyNodeLimit    = "node-limit"
)

// Limits of one tree. A file that reaches one gets a gap, not an error.
const (
	// maxNodes counts the entries of all K values.
	maxNodes = 500_000
	maxDepth = 256
	// maxName is the longest name a PDF processor has to support (ISO 32000-1,
	// Annex C).
	maxName = 127
)

// Tree is the logical structure of a document (ISO 32000-1, 14.7). It is
// read-only. Like the document it comes from, it is not safe for concurrent use.
type Tree struct {
	// State says whether the document has a structure tree at all.
	State State
	// Children are the top-level elements, Elements all of them. Both are in
	// document order, a parent before its children. That a list is empty does not
	// mean that the file has no elements: when the root cannot be read, only Gap
	// says so. An element that no parent lists, but the parent tree names, is in
	// neither, and there is no gap for it.
	Children []*Element
	Elements []*Element

	ownGap   *Gap // of the root
	gap      *Gap
	contents []*Content // of all elements, in document order
	places   *places
	// Element.Attribute reads on demand.
	source      *source
	rootRef     *pdf.Ref
	roleEntries dict
	roleWhy     string
	classes     dict
	classesWhy  string // the whole class map is unknown
	attributes  map[attributeKey]Attribute
	// kidsAgain has the arrays of kids that an element lists after another one did. Only
	// the first one has their content.
	kidsAgain []pdf.Ref
	// openReference is set when an object reference does not say which object it means.
	openReference bool
	// suspectRefs holds indirect objects named by malformed structure entries
	// (such as root-level OBJR or untyped dictionaries carrying /Obj).
	// openSuspectRef is set when an /Obj could not be read, with or without a reference
	// in it, or when a limit cut the search for them short. Then any object may be one
	// that the structure names.
	suspectRefs    map[pdf.Ref]bool
	openSuspectRef bool
}

// Gap is a part of the tree that could not be read.
type Gap struct {
	// Element is the element concerned, nil for the root of the tree.
	Element *Element
	Reason  string
	// Hides is set when there may be elements below that Children do not have,
	// here or at another gap of the same branch. Without it, every element is
	// there, but a type or some content is not known. An element of unknown type
	// may be of any type, so a rule about one type has to look at Element.TypeWhy
	// as well.
	Hides bool
	// Loses is set when Elements may lack them too. A kid that is listed twice
	// hides without loss: it is where it was listed first. So a rule that looks
	// at every element on its own may ignore a gap without Loses, and one about
	// parents or children may not; see Element.ListedAgain too. But a kid that was
	// first listed where it is Hidden is lost when it is listed again elsewhere,
	// because nobody looks at the first place.
	Loses bool
}

// Gap returns the first gap in the tree, or nil when everything that the root
// leads to is known. See Elements for what that leaves out.
func (t *Tree) Gap() *Gap { return t.gap }

// Gaps returns every gap once, in document order: that of the root first, whose
// Element is nil, then at most one for each element. Unlike Gap, each says
// itself whether it hides elements.
func (t *Tree) Gaps() []*Gap {
	var gaps []*Gap
	if t.ownGap != nil {
		gaps = append(gaps, t.ownGap)
	}
	for _, e := range t.Elements {
		if e.ownGap != nil {
			gaps = append(gaps, e.ownGap)
		}
	}
	return gaps
}

// Err returns the error of a stop since the last call of Document.Tree: the
// context is done, or reading one object took longer than the reader allows. An
// attribute may then be unknown only for lack of time, so a rule that read
// attributes has to return this error instead of an answer. When only the proof
// took too long that an object is not defined, that is no stop: the reason is
// WhyMissing, whoever asks and however often.
func (t *Tree) Err() error {
	if t == nil || t.source == nil {
		return nil
	}
	return t.source.stopped()
}

// Tree returns the structure tree, which is read on first use. A part that cannot
// be read becomes a gap. The only error is that of a stop: ctx is done, or the
// reader reached a time limit of its own. The tree keeps ctx to read attributes.
func (d *Document) Tree(ctx context.Context) (*Tree, error) {
	if d == nil || d.PDF == nil {
		return &Tree{State: Unknown, ownGap: &Gap{Reason: WhyMissing, Hides: true, Loses: true}, gap: &Gap{Reason: WhyMissing, Hides: true, Loses: true}}, nil
	}
	if d.tree == nil {
		tree, err := buildTree(ctx, d.PDF)
		if err != nil {
			return nil, err
		}
		d.tree = tree
	}
	d.tree.source.ctx, d.tree.source.stop = ctx, nil
	return d.tree, nil
}

func buildTree(ctx context.Context, doc *pdf.Document) (*Tree, error) {
	src := &source{ctx: ctx, doc: doc}
	t := &Tree{source: src, attributes: map[attributeKey]Attribute{}}
	r := treeReader{source: src, t: t, seen: map[pdf.Ref]visit{}, kidsAgain: map[*Element]bool{}, headings: map[bool]int{}, breaks: map[int]bool{}, pages: map[pdf.Ref]int{}, strings: map[stringKey]Entry{}}
	for i, page := range doc.Pages {
		r.pages[page.ObjectRef] = i + 1
	}
	r.read()
	if err := src.stopped(); err != nil {
		return nil, err
	}
	t.linkGaps()
	return t, nil
}

// linkGaps gives every element the first gap at or below it. Children come
// after their parent, so one backward pass is enough.
func (t *Tree) linkGaps() {
	var below *Gap // of the top-level elements
	for i := len(t.Elements) - 1; i >= 0; i-- {
		e := t.Elements[i]
		e.gap = e.ownGap.before(e.gap)
		if e.Parent != nil {
			e.Parent.gap = e.gap.before(e.Parent.gap)
		} else {
			below = e.gap.before(below)
		}
	}
	t.gap = t.ownGap.before(below)
}

// before returns the first of two gaps, with what both of them hide.
func (g *Gap) before(next *Gap) *Gap {
	if g == nil {
		return next
	}
	if next != nil && (next.Hides && !g.Hides || next.Loses && !g.Loses) {
		return &Gap{g.Element, g.Reason, true, g.Loses || next.Loses}
	}
	return g
}

// treeReader holds what is needed only while the tree is built.
type treeReader struct {
	*source
	t    *Tree
	seen map[pdf.Ref]visit // every object already visited
	// kidsAgain has the elements, nil for the root, with an array of kids that is
	// listed again.
	kidsAgain map[*Element]bool
	// repeats has the kids that were listed again. They wait for the end, because what
	// is in a kid that is part of a loop is known only then.
	repeats []repeat
	// inPrivate has those listed again in a Private element. They do not count,
	// unless what lists them is listed again elsewhere.
	inPrivate     []repeat
	pages         map[pdf.Ref]int
	pageStreams   map[pdf.Ref][]int // see pagesOf
	strings       map[stringKey]Entry
	suspectArrays map[suspectArrayKey]bool // malformed /Obj arrays already walked
	suspectObjRef map[pdf.Ref]bool         // indirect /Obj arrays already walked
	suspectNodes  int                      // tree-wide budget for malformed /Obj arrays
	roles         roleMap
	nodes         int
	stack         []frame
	// headings counts the numbered headings so far and the places where one may be
	// missing, apart for what is Hidden (true) and what is not. breaks has the
	// places that are not: the index in Elements of the element after each. See
	// Element.NumberedHeadingsKnownSince.
	headings map[bool]int
	breaks   map[int]bool
}

// visit is the first visit of an object: an element, or an array of kids.
type visit struct {
	open    bool     // meeting it again closes a loop
	parent  *Element // that lists it, nil for the root
	element *Element // nil for an array
	from    position // what was read before it
	to      position // and with it; not known while it is open
}

// repeat is a kid that parent lists after its first visit.
type repeat struct {
	ref    pdf.Ref
	parent *Element
}

type position struct{ elements, headings int }

// position counts the headings that are as Hidden as a kid of parent is.
func (r *treeReader) position(parent *Element) position {
	return position{len(r.t.Elements), r.headings[hides(parent)]}
}

// missHeading notes that a kid of e may be a numbered heading, or hold one, that is
// not in Elements at this place.
func (r *treeReader) missHeading(e *Element) {
	r.headings[hides(e)]++
	if !hides(e) {
		r.breaks[len(r.t.Elements)] = true
	}
}

// frame is a K value being read. An explicit stack keeps a deep file from
// exhausting the Go stack.
type frame struct {
	element *Element // nil for the root
	depth   int
	kids    []pdf.SyntaxValue
	// ref is the object that is open while the frame is, if there is one.
	ref *pdf.Ref
	// closes is set when the frame holds the whole K value of the element, not
	// just an array inside it.
	closes bool
}

func (r *treeReader) read() {
	t := r.t
	var rootValue value
	catalog, reason := r.resolve(pdf.SyntaxValue{Kind: "reference", Ref: r.doc.CatalogRef}, "dictionary")
	if reason == "" {
		rootValue, reason = r.get(r.newDict(catalog), "StructTreeRoot", "dictionary")
	}
	switch {
	case reason != "":
		r.lose(nil, reason)
		return
	case rootValue.Kind == "":
		t.State = Absent
		return
	}
	t.State = Present
	t.rootRef = cloneRef(rootValue.ref)
	root := r.newDict(rootValue)
	r.roles = newRoleMap(r.source, root)
	t.roleEntries, t.roleWhy = r.roles.entries, r.roles.why
	classes, reason := r.get(root, "ClassMap", "dictionary")
	t.classes, t.classesWhy = r.newDict(classes), reason
	if rootValue.ref != nil {
		r.seen[*rootValue.ref] = visit{open: true}
	}
	r.push(nil, 0, root)
	for len(r.stack) > 0 && r.stopped() == nil {
		f := &r.stack[len(r.stack)-1]
		if len(f.kids) == 0 {
			r.pop()
			continue
		}
		if r.nodes == maxNodes { // only a frame with kids left to read has a gap
			r.lose(f.element, WhyNodeLimit)
			f.kids = nil
			continue
		}
		r.nodes++
		kid := f.kids[0]
		f.kids = f.kids[1:]
		r.kid(*f, kid)
	}
	for _, kid := range r.repeats {
		r.listedAgain(kid)
	}
	stretch := 0
	for i, e := range t.Elements {
		e.again = e.again || r.kidsAgain[e.Parent]
		if r.breaks[i] {
			stretch++
		}
		e.stretch = stretch
	}
}

// push opens the K value of an element or of the root.
func (r *treeReader) push(e *Element, depth int, d dict) {
	k, reason := r.get(d, "K")
	switch {
	case reason != "":
		r.lose(e, reason)
	case k.Kind != "" && depth > maxDepth:
		r.lose(e, WhyDepthLimit)
	case k.Kind == "array" && !r.enter(e, k.ref):
	case k.Kind == "array":
		r.stack = append(r.stack, frame{element: e, depth: depth, kids: k.Array, ref: k.ref, closes: true})
		return
	case k.Kind != "":
		// Keep the reference: it is how a shared or looping kid is recognised.
		r.stack = append(r.stack, frame{element: e, depth: depth, kids: []pdf.SyntaxValue{d.entries["K"]}, closes: true})
		return
	}
	r.close(e)
}

func (r *treeReader) pop() {
	f := r.stack[len(r.stack)-1]
	r.stack = r.stack[:len(r.stack)-1]
	r.leave(f.ref)
	if f.closes {
		r.close(f.element)
	}
}

func (r *treeReader) close(e *Element) {
	if e == nil {
		return
	}
	e.contentEnd = len(r.t.contents)
	if e.TypeUnknown() { // what is in it does not count, and it may be a heading itself
		r.missHeading(e.Parent)
	}
	r.leave(e.Ref)
}

func (r *treeReader) leave(ref *pdf.Ref) {
	if ref != nil {
		first := r.seen[*ref]
		first.open, first.to = false, r.position(first.parent)
		r.seen[*ref] = first
	}
}

// hides reports whether what e lists is Hidden.
func hides(e *Element) bool {
	return e != nil && (e.hidden || e.Type == "Private" || e.TypeUnknown())
}

// inPrivate reports whether what e lists is certainly in a Private element. Hidden
// also covers what is below an element of unknown type, which may show it.
func (e *Element) inPrivate() bool {
	for ; e != nil; e = e.Parent {
		if e.Type == "Private" {
			return true
		}
	}
	return false
}

// lose leaves a gap where Elements may lack one, gap any other.
func (r *treeReader) lose(e *Element, reason string) {
	r.addGap(e, &Gap{e, reason, true, true})
	r.missHeading(e)
}
func (r *treeReader) gap(e *Element, reason string) { r.addGap(e, &Gap{e, reason, false, false}) }

func (r *treeReader) addGap(e *Element, g *Gap) {
	own := &r.t.ownGap
	if e != nil {
		own = &e.ownGap
		if g.Hides { // each of these gaps is for one kid
			e.missing++
		}
	}
	*own = (*own).before(g)
}

// enter marks an object as open. It reports false and leaves a gap when the
// object was visited before, so that every object is expanded once.
func (r *treeReader) enter(parent *Element, ref *pdf.Ref) bool {
	if ref == nil {
		return true
	}
	if first, visited := r.seen[*ref]; visited {
		if first.element == nil && first.parent != parent && parent != nil {
			r.t.kidsAgain = append(r.t.kidsAgain, *ref)
		}
		reason := WhySharedKid
		if first.open {
			reason = WhyKidLoop
		}
		hidden := hides(parent)
		r.addGap(parent, &Gap{parent, reason, true, hides(first.parent) && !hidden})
		if first.open || first.to.headings > first.from.headings {
			r.missHeading(parent)
		}
		if parent.inPrivate() {
			r.inPrivate = append(r.inPrivate, repeat{*ref, parent})
			return false
		}
		r.repeats = append(r.repeats, repeat{*ref, parent})
		if first.parent.inPrivate() {
			r.repeats, r.inPrivate = append(r.repeats, r.inPrivate...), nil
		}
		return false
	}
	r.seen[*ref] = visit{open: true, parent: parent, from: r.position(parent)}
	return true
}

// listedAgain notes that a kid may belong to another place than that of its first
// visit.
func (r *treeReader) listedAgain(kid repeat) {
	first := r.seen[kid.ref]
	if !hides(first.parent) && first.to.headings > first.from.headings {
		r.breaks[first.from.elements], r.breaks[first.to.elements] = true, true
	}
	switch {
	case first.element == nil:
		r.kidsAgain[first.parent] = true
	case first.parent == kid.parent:
		first.element.twice = true
		if kid.parent != nil {
			kid.parent.missing--
		}
	default:
		first.element.again = true
	}
}

func (r *treeReader) kid(f frame, raw pdf.SyntaxValue) {
	v, reason := r.resolve(raw)
	if reason != "" {
		r.lose(f.element, reason)
		return
	}
	switch v.Kind {
	case "":
	case "integer":
		r.markedContent(f.element, v, elementPage(f.element), nil)
	case "array":
		// Not foreseen by Table 323, but there is only one way to read it.
		if r.enter(f.element, v.ref) {
			r.stack = append(r.stack, frame{element: f.element, depth: f.depth, kids: v.Array, ref: v.ref})
		}
	case "dictionary":
		d := r.newDict(v)
		kind, reason := r.get(d, "Type", "name")
		switch {
		case reason != "":
			r.lose(f.element, reason)
		case kind.Kind == "", kind.Name == "StructElem":
			r.element(f, d, v.ref)
		case kind.Name == "MCR":
			r.contentReference(f.element, d)
		case kind.Name == "OBJR":
			r.objectReference(f.element, d)
		default: // it may be meant as an element
			r.lose(f.element, WhyBadKid)
		}
	case "stream": // it may be meant as an element too
		r.lose(f.element, WhyBadKid)
	default:
		r.dropContent(f.element, WhyBadKid)
	}
}

func (r *treeReader) element(f frame, d dict, ref *pdf.Ref) {
	if !r.enter(f.element, ref) {
		return
	}
	t := r.t
	e := &Element{Parent: f.element, Ref: ref, tree: t, entries: d, index: len(t.Elements), hidden: hides(f.element), contentStart: len(t.contents)}
	if ref != nil {
		first := r.seen[*ref]
		first.element = e
		r.seen[*ref] = first
	}
	t.Elements = append(t.Elements, e)
	if e.Parent == nil {
		t.Children = append(t.Children, e)
	} else {
		e.Parent.Children = append(e.Parent.Children, e)
	}
	e.page = r.page(e, d)
	r.readType(e, d)
	if e.IsNumberedHeading() {
		r.headings[e.hidden]++
	}
	e.Alt, e.ActualText = r.stringEntry(d, "Alt", true), r.stringEntry(d, "ActualText", true)
	e.E, e.Lang = r.stringEntry(d, "E", true), r.stringEntry(d, "Lang", true)
	e.ID = r.stringEntry(d, "ID", false)
	r.noteSuspectObj(d)
	r.push(e, f.depth+1, d)
}

func (r *treeReader) noteSuspectRef(ref pdf.Ref) {
	if r.t.suspectRefs == nil {
		r.t.suspectRefs = map[pdf.Ref]bool{}
	}
	r.t.suspectRefs[ref] = true
}

type suspectArrayKey struct {
	ptr *pdf.SyntaxValue
	n   int
}

func (r *treeReader) visitSuspectArray(arr []pdf.SyntaxValue, ref *pdf.Ref) bool {
	if len(arr) == 0 {
		return false
	}
	if ref != nil {
		if r.suspectObjRef[*ref] {
			return false
		}
		if r.suspectObjRef == nil {
			r.suspectObjRef = map[pdf.Ref]bool{}
		}
		r.suspectObjRef[*ref] = true
	}
	key := suspectArrayKey{ptr: &arr[0], n: len(arr)}
	if r.suspectArrays[key] {
		return false
	}
	if r.suspectArrays == nil {
		r.suspectArrays = map[suspectArrayKey]bool{}
	}
	r.suspectArrays[key] = true
	return true
}

// noteSuspectObj records indirect references found in a malformed /Obj entry
// (a single reference or an array of references) without affecting Listed or
// tree traversal limits.
func (r *treeReader) noteSuspectObj(d dict) {
	if r.t.openSuspectRef {
		return
	}
	if _, hasObj := d.entries["Obj"]; !hasObj && !d.duplicates["Obj"] {
		return
	}
	obj, objWhy := r.get(d, "Obj")
	r.noteSuspectObjValue(obj, objWhy)
}

func (r *treeReader) noteSuspectObjValue(obj value, objWhy string) {
	if r.t.openSuspectRef {
		return
	}
	switch {
	case objWhy != "":
		if obj.ref != nil {
			r.noteSuspectRef(*obj.ref)
		}
		r.t.openSuspectRef = true
	case obj.Kind == "array":
		if r.suspectNodes > maxNodes {
			r.t.openSuspectRef = true
			return
		}
		if !r.visitSuspectArray(obj.Array, obj.ref) {
			return
		}
		type item struct {
			arr   []pdf.SyntaxValue
			depth int
		}
		stack := []item{{arr: obj.Array}}
		for len(stack) > 0 && r.stopped() == nil {
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if top.depth >= maxDepth {
				r.t.openSuspectRef = true
				return
			}
			for _, raw := range top.arr {
				if r.suspectNodes++; r.suspectNodes > maxNodes {
					r.t.openSuspectRef = true
					return
				}
				el, elWhy := r.resolve(raw)
				switch {
				case elWhy != "":
					if el.ref != nil {
						r.noteSuspectRef(*el.ref)
					}
					r.t.openSuspectRef = true
					return
				case el.Kind == "array":
					if !r.visitSuspectArray(el.Array, el.ref) {
						continue
					}
					stack = append(stack, item{arr: el.Array, depth: top.depth + 1})
				case el.ref != nil:
					r.noteSuspectRef(*el.ref)
				}
			}
		}
	case obj.ref != nil:
		r.noteSuspectRef(*obj.ref)
	}
}

func (r *treeReader) readType(e *Element, d dict) {
	s, reason := r.get(d, "S", "name")
	switch {
	case reason != "":
		e.sourceTypeWhy, e.TypeWhy = reason, reason
	case s.Kind == "":
		e.sourceTypeWhy, e.TypeWhy = WhyNoType, WhyNoType
	case len(s.Name) > maxName:
		e.OriginalType, e.sourceTypeWhy, e.TypeWhy = s.Name[:maxName], WhyLongName, WhyLongName
	default:
		e.OriginalType = s.Name
		e.Type, e.TypeWhy = r.roles.resolve(s.Name)
	}
	if e.TypeUnknown() {
		r.gap(e, e.TypeWhy)
	}
}

func elementPage(e *Element) int {
	if e == nil {
		return 0
	}
	return e.page
}

// page returns the 1-based number of the page that the Pg entry of an element or
// of one of its content items names, else that of the element. Zero means that
// the object is no page of the document, or not known, which is a gap.
func (r *treeReader) page(e *Element, d dict) int {
	pg, reason := r.get(d, "Pg", "dictionary")
	switch {
	case reason == "" && pg.Kind == "":
		return elementPage(e)
	case reason == "" && pg.ref != nil:
		return r.pages[*pg.ref]
	case reason == "": // the entry has to be a reference
		reason = WhyWrongType
	}
	r.gap(e, reason)
	return 0
}

func (r *treeReader) addContent(e *Element, c Content) {
	if e == nil { // the root holds elements only (ISO 32000-1, Table 322)
		if c.Object != nil {
			r.noteSuspectRef(*c.Object)
		}
		r.gap(nil, WhyBadKid)
		return
	}
	c.element = e
	e.Content = append(e.Content, &c)
	c.index = len(r.t.contents)
	r.t.contents = append(r.t.contents, &c)
}

// dropContent leaves a gap for a content item that e, nil for the root, lists.
func (r *treeReader) dropContent(e *Element, reason string) {
	r.gap(e, reason)
	if e != nil && e.dropped == nil {
		e.dropped = &Content{Kind: OtherObject, element: e, index: -1}
	}
}

func (r *treeReader) markedContent(e *Element, id value, page int, stream *pdf.Ref) {
	if id.Integer == nil || *id.Integer < 0 || int64(int(*id.Integer)) != *id.Integer {
		r.dropContent(e, WhyBadMCID)
		return
	}
	r.addContent(e, Content{Kind: MarkedContent, Page: page, MCID: int(*id.Integer), Stream: stream})
}

func (r *treeReader) contentReference(e *Element, d dict) {
	r.noteSuspectObj(d)
	id, reason := r.get(d, "MCID")
	if reason != "" {
		r.dropContent(e, reason)
		return
	}
	stream, reason := r.get(d, "Stm", "stream")
	if reason != "" {
		r.dropContent(e, reason)
		return
	}
	if stream.Kind == "" { // in the content of the page
		stream.ref = nil
	}
	page := r.page(e, d)
	if stream.ref != nil {
		// The content of a page may be named as a stream too, although it needs no Stm (ISO
		// 32000-1, Table 324). Its numbers are those of the page.
		if pages := r.pagesOf(*stream.ref); len(pages) > 0 {
			stream.ref = nil
			if !slices.Contains(pages, page) {
				page = 0
			}
		}
	}
	r.markedContent(e, id, page, stream.ref)
}

// pagesOf returns the pages that have a stream in their Contents.
func (r *treeReader) pagesOf(stream pdf.Ref) []int {
	if r.pageStreams == nil {
		r.pageStreams = map[pdf.Ref][]int{}
		for i, page := range r.doc.Pages {
			d, _ := r.resolve(reference(page.ObjectRef), "dictionary")
			contents, _ := r.get(r.newDict(d), "Contents", "stream", "array")
			parts := []value{contents}
			for _, raw := range contents.Array {
				part, _ := r.resolve(raw, "stream")
				parts = append(parts, part)
			}
			for _, part := range parts {
				if part.Kind == "stream" && part.ref != nil {
					r.pageStreams[*part.ref] = append(r.pageStreams[*part.ref], i+1)
				}
			}
		}
	}
	return r.pageStreams[stream]
}

func (r *treeReader) objectReference(e *Element, d dict) {
	object, reason := r.get(d, "Obj")
	if reason != "" {
		r.t.openSuspectRef = true
	} else if object.Kind == "array" {
		r.noteSuspectObjValue(object, "")
	}
	if reason != "" && object.ref == nil {
		r.t.openReference = true
	}
	if reason == "" && (object.ref == nil || object.Kind == "") {
		object.ref, reason = nil, WhyBadKid
	}
	kind, kindReason := r.objectKind(object)
	if reason == "" {
		reason = kindReason
	}
	if reason != "" {
		r.gap(e, reason)
	}
	r.addContent(e, Content{Kind: kind, Page: r.page(e, d), Object: object.ref})
}

type stringKey struct {
	ref  pdf.Ref
	ptr  *byte
	n    int
	text bool
}

// stringEntry reads an entry that is text or a byte string. Indirect strings and
// non-empty direct strings are decoded once, because any number of elements or
// pages may share one (the document keeps its syntax values, so the first byte
// address and length identify a direct string).
func (r *treeReader) stringEntry(d dict, key string, text bool) Entry {
	v, reason := r.get(d, key, "string")
	switch {
	case reason != "":
		return Entry{Why: reason}
	case v.Kind == "":
		return Entry{State: Absent}
	}
	var sk stringKey
	cache := false
	switch {
	case v.ref != nil:
		sk, cache = stringKey{ref: *v.ref, text: text}, true
	case len(v.Bytes) > 0:
		sk, cache = stringKey{ptr: &v.Bytes[0], n: len(v.Bytes), text: text}, true
	}
	if cache {
		if known, ok := r.strings[sk]; ok {
			return known
		}
	}
	entry := Entry{State: Present}
	if text {
		decoded, err := pdf.DecodeTextString(v.Bytes)
		if entry.Value = decoded.Text; err != nil {
			entry.Value, entry.Why = decodeDamaged(v.Bytes), WhyBadText
			entry.nulOnly = isAllPDFDocBlankOrNul(v.Bytes)
		} else if len(decoded.Languages) > 0 {
			entry.hasLangEscape = true
		}
		entry.Readable = strings.ContainsFunc(entry.Value, readable)
		if entry.Value != "" && !entry.Readable && entry.Why == "" && !entry.nulOnly {
			if IsBlankText(entry.Value) {
				entry.blankState = entryBlank
			} else {
				entry.blankState = entryNonBlank
			}
		}
	} else {
		entry.Value = string(v.Bytes)
	}
	if cache {
		r.strings[sk] = entry
	}
	return entry
}

// readable leaves out what shows nothing on its own. Many such characters are
// marks or letters, so their category does not tell.
func readable(r rune) bool {
	return r != utf8.RuneError && !unicode.IsSpace(r) &&
		!unicode.In(r, unicode.Cc, unicode.Cf, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point)
}

// decodeDamaged decodes what it can of a text string with undefined bytes. A
// zero byte at the end is the usual case, and the rest is still worth reading.
func decodeDamaged(data []byte) string {
	if bytes.HasPrefix(data, []byte{0xfe, 0xff}) || bytes.HasPrefix(data, []byte{0xef, 0xbb, 0xbf}) {
		return string(utf8.RuneError) // a damaged Unicode string is rare
	}
	var b strings.Builder
	for _, c := range data {
		r, ok := pdf.PDFDocRune(c)
		if !ok {
			r = utf8.RuneError
		}
		b.WriteRune(r)
	}
	return b.String()
}

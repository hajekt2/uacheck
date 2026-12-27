package facts

import (
	"cmp"
	"context"
	"maps"
	"math"
	"slices"

	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/rule"
)

var _ rule.Target = (*Annot)(nil)

// Annot is one annotation of a page (ISO 32000-1, 12.5). It implements rule.Target.
type Annot struct {
	// Page is 1-based.
	Page int
	// Subtype is empty when it is not known, and Why is the reason. Such an entry may
	// also stand for all annotations of the page, or for the rest of the document.
	Subtype string
	Why     string
	// Exempt is Present when the hidden flag is set or the rectangle is outside the
	// crop box, as far as that is inside the media box (ISO 32000-1, 14.11.2.1). ISO
	// 14289-1, 7.18.1 asks nothing of such an annotation.
	Exempt State
	// Listed says whether the structure tree has the annotation. That takes an
	// element that lists it with an object reference (ISO 32000-1, 14.7.4.3). The
	// StructParent entry of the annotation only leads back to the element, and is
	// not looked at. Unknown means that no element was found, or not every one.
	Listed State
	// Elements are the elements known to list it. Usually there is one.
	Elements []*Element
	// Contents is the text description of the annotation itself (ISO 32000-1, Table 164).
	Contents Entry
	// Duplicate is set when the same indirect annotation already appeared earlier
	// in the list as exempt and appears again here for the first page that shows it.
	// Rules that check exempt annotations too skip entries with Duplicate set so
	// each distinct annotation object is checked once.
	Duplicate bool
	// Field is the form field of a widget, nil for other annotations: the widget itself
	// when they are one dictionary, or the one that has the separate widget as a kid.
	Field *Field
	// Appearance are the streams that draw it in each of its states (ISO 32000-1,
	// 12.5.5), perhaps some of them twice. AppearanceWhy is set when there may be more.
	Appearance    []pdf.Ref
	AppearanceWhy string
	// Again are the pages whose lists have it too, although it may be on one page only.
	Again []int

	ref               *pdf.Ref    // nil when it is written inside the list of the page
	box               *[4]float64 // nil when it is not known
	sharedOBJR        bool        // referenced by an OBJR in a shared kids array
	suspectRef        bool        // named by a malformed structure entry (root OBJR, untyped /Obj, direct kid)
	structParentState State       // /StructParent entry of the annotation
	structParent      int64
	structParentWhy   string
	n                 int  // position among those with the same subtype and field name
	twin              bool // there is more than one of them
}

// InStructureTree reports whether any structure element lists this annotation
// with an object reference (ISO 32000-1, 14.7.4.3), including elements inside
// Private or Hidden branches and shared kid arrays. Unknown means no listing
// was found, but part of the structure tree could not be read.
func (a *Annot) InStructureTree() State {
	if len(a.Elements) > 0 || a.Listed == Present || a.sharedOBJR {
		return Present
	}
	return a.Listed
}

// SuspectStructureRef reports whether a malformed structure entry (such as a
// root-level OBJR, an untyped dictionary carrying /Obj, or a direct kid
// reference to the annotation dictionary itself) may refer to this annotation.
func (a *Annot) SuspectStructureRef() bool { return a.suspectRef }

// Field is a form field that has a widget on a page (ISO 32000-1, 12.7.3). Nothing
// is inherited from the fields above.
type Field struct {
	TU Entry // the description
	// Nameless is for a field without a name below another field. The two are the same
	// field (12.7.3.1), so without a TU here, the other one may have it.
	Nameless bool

	name  Entry  // T
	above value  // the field above it, only looked for when there is no name
	why   string // it is not known what is above it
}

// Annotations returns the annotations of all pages in the order of the pages. One
// that several pages list is there for the first page that lists it. When it is exempt
// there, it is there again for the first page that shows it. The error is that of a
// stop.
func (d *Document) Annotations(ctx context.Context) ([]*Annot, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if d == nil || d.PDF == nil {
		return nil, nil
	}
	tree, err := d.Tree(ctx)
	if err != nil || d.annotations != nil {
		return d.annotations, err
	}
	r := annotationReader{
		treeReader: treeReader{source: tree.source, strings: map[stringKey]Entry{}},
		unlisted:   Absent, elements: map[pdf.Ref][]*Element{}, unsure: map[pdf.Ref]bool{}, suspect: map[pdf.Ref]bool{}, openSuspect: tree.openSuspectRef, seen: map[pdf.Ref]*Annot{}, fields: map[pdf.Ref]*Field{}, owners: map[pdf.Ref]pdf.Ref{}, list: []*Annot{},
	}
	if tree.openReference || slices.ContainsFunc(tree.Gaps(), func(g *Gap) bool { return g.Loses }) {
		r.unlisted = Unknown
	}
	for _, e := range tree.Elements {
		if e.Ref != nil {
			r.suspect[*e.Ref] = true
		}
	}
	for ref := range tree.suspectRefs {
		r.suspect[ref] = true
	}
	for _, c := range tree.contents {
		if c.Object == nil || c.Kind == XObject {
			continue
		}
		if e := r.elements[*c.Object]; len(e) == 0 || e[len(e)-1] != c.element {
			r.elements[*c.Object] = append(e, c.element)
		}
	}
	r.readKidsAgain(tree.kidsAgain)
	r.readForm()
	for i, page := range d.PDF.Pages {
		if r.nodes < maxNodes && r.stopped() == nil {
			r.page(i+1, reference(page.ObjectRef))
		}
	}
	if err := r.stopped(); err != nil {
		return nil, err
	}
	r.number()
	d.annotations, d.FormCut = r.list, r.formCut
	return r.list, nil
}

// annotationReader holds what is needed only while the list is built.
type annotationReader struct {
	treeReader  // for its text entries
	elements    map[pdf.Ref][]*Element
	unsure      map[pdf.Ref]bool // objects that more elements list than elements has
	suspect     map[pdf.Ref]bool // objects named by malformed structure entries
	openSuspect bool             // Tree.openSuspectRef: an /Obj was not read, so any object may be named
	unlisted    State            // Listed of an annotation without an element
	seen        map[pdf.Ref]*Annot
	fields      map[pdf.Ref]*Field
	owners      map[pdf.Ref]pdf.Ref // the field that has a field or widget as a kid
	states      int                 // of appearances so far
	formCut     bool
	list        []*Annot
}

// readKidsAgain finds the objects whose references are in arrays of kids that several
// elements share.
func (r *annotationReader) readKidsAgain(arrays []pdf.Ref) {
	var kids []pdf.SyntaxValue
	for _, ref := range arrays {
		kids = append(kids, reference(ref))
	}
	seen := map[pdf.Ref]bool{}
	for len(kids) > 0 && r.stopped() == nil {
		v, _ := r.resolve(kids[len(kids)-1])
		kids = kids[:len(kids)-1]
		switch v.Kind {
		case "array":
			if v.ref == nil || !seen[*v.ref] {
				kids = append(kids, v.Array...)
			}
			if v.ref != nil {
				seen[*v.ref] = true
			}
		case "dictionary":
			d := r.newDict(v)
			if kind, _ := r.get(d, "Type", "name"); kind.Name == "OBJR" {
				if object, _ := r.get(d, "Obj"); object.ref != nil {
					r.unsure[*object.ref] = true
				}
			}
		}
	}
}

func (r *annotationReader) page(number int, ref pdf.SyntaxValue) {
	page, reason := r.resolve(ref, "dictionary")
	d := r.newDict(page)
	var annots value
	if reason == "" {
		annots, reason = r.get(d, "Annots", "array")
	}
	if reason != "" {
		r.list = append(r.list, &Annot{Page: number, Why: reason, AppearanceWhy: reason})
		return
	}
	if len(annots.Array) == 0 {
		return
	}
	media, _ := r.inheritedBox(d, "MediaBox")
	visible := media
	if crop, known := r.inheritedBox(d, "CropBox"); !known {
		visible = nil
	} else if crop != nil && media != nil {
		visible = &[4]float64{max(media[0], crop[0]), max(media[1], crop[1]), min(media[2], crop[2]), min(media[3], crop[3])}
		if noArea(visible) { // everything is outside
			visible = &[4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
		}
	}
	for _, raw := range annots.Array {
		if r.nodes++; r.nodes == maxNodes {
			r.list = append(r.list, &Annot{Page: number, Why: WhyNodeLimit, AppearanceWhy: WhyNodeLimit})
			return
		}
		r.annotation(number, raw, media, visible)
	}
}

func (r *annotationReader) annotation(page int, raw pdf.SyntaxValue, media, visible *[4]float64) {
	v, reason := r.resolve(raw, "dictionary")
	if v.Kind == "" && reason == "" {
		return
	}
	a := &Annot{Page: page, ref: v.ref, Why: reason, AppearanceWhy: reason, Listed: Absent}
	var first *Annot
	if v.ref != nil {
		if first = r.seen[*v.ref]; first != nil && first.Exempt != Present {
			first.Again = append(first.Again, page)
			return
		}
	}
	if d := r.newDict(v); reason == "" {
		a.box, a.Exempt = r.exempt(d, media, visible)
		if first != nil && a.Exempt == Present {
			first.Again = append(first.Again, page)
			return
		}
		if first != nil {
			a.Subtype, a.Why = first.Subtype, first.Why
			a.Contents = first.Contents
			a.Appearance, a.AppearanceWhy = first.Appearance, first.AppearanceWhy
			a.structParentState, a.structParent, a.structParentWhy = first.structParentState, first.structParent, first.structParentWhy
		} else {
			subtype, reason := r.get(d, "Subtype", "name")
			if a.Subtype, a.Why = subtype.Name, reason; a.Subtype == "" && reason == "" {
				a.Why = WhyNoType
			}
			a.Contents = r.stringEntry(d, "Contents", true)
			a.Appearance, a.AppearanceWhy = r.appearance(d)
			sp, spWhy := r.get(d, "StructParent", "integer")
			switch {
			case spWhy != "":
				a.structParentState, a.structParentWhy = Unknown, spWhy
			case sp.Kind == "":
				a.structParentState = Absent
			default:
				a.structParentState, a.structParent = Present, *sp.Integer
			}
		}
	}
	if first != nil {
		a.Duplicate = true
	}
	if v.ref != nil {
		r.seen[*v.ref] = a
		a.Elements, a.Listed = r.elements[*v.ref], r.unlisted
		a.suspectRef = r.suspect[*v.ref] || r.openSuspect
		switch {
		case r.unsure[*v.ref]:
			a.Listed = Unknown
			a.sharedOBJR = true
		case a.Elements != nil:
			a.Listed = Present
		}
	}
	if a.Subtype == "Widget" {
		a.Field = r.widgetField(v)
	}
	r.list = append(r.list, a)
}

// appearance reads the entries for normal, rollover and down. Each is a stream or a
// dictionary with a stream for each state.
func (r *annotationReader) appearance(annotation dict) (streams []pdf.Ref, why string) {
	appearance, why := r.get(annotation, "AP", "dictionary")
	add := func(v value, reason string) {
		if v.Kind == "stream" {
			streams = append(streams, *v.ref)
		}
		why = cmp.Or(why, reason)
	}
	for _, key := range []string{"N", "R", "D"} {
		v, reason := r.get(r.newDict(appearance), key, "stream", "dictionary")
		add(v, reason)
		if v.Kind != "dictionary" {
			continue
		}
		if r.states += len(v.Dict); r.states > maxNodes {
			return streams, cmp.Or(why, WhyNodeLimit)
		}
		states := r.newDict(v)
		for _, name := range slices.Sorted(maps.Keys(v.Dict)) {
			add(r.get(states, name, "stream"))
		}
	}
	return streams, why
}

// exempt takes the media box and the part of it that the crop box shows. Either is nil
// when it is not known.
func (r *annotationReader) exempt(d dict, media, visible *[4]float64) (box *[4]float64, exempt State) {
	flags, flagsWhy := r.get(d, "F", "integer")
	hidden := flags.Integer != nil && *flags.Integer&2 != 0
	rect, rectWhy := r.get(d, "Rect", "array")
	if rect.Kind != "" {
		box = r.rectangle(rect)
	}
	switch {
	case hidden, outside(box, media), outside(box, visible):
		return box, Present
	case flagsWhy != "", rectWhy != "", rect.Kind != "" && box == nil, visible == nil:
		return box, Unknown
	}
	return box, Absent // an annotation without a rectangle is not outside
}

func outside(box, area *[4]float64) bool {
	return box != nil && area != nil && (box[2] <= area[0] || box[0] >= area[2] || box[3] <= area[1] || box[1] >= area[3])
}

func noArea(box *[4]float64) bool { return box[0] >= box[2] || box[1] >= box[3] }

// inheritedBox returns a box that a page has or inherits (ISO 32000-1, 7.7.3.4). It
// is nil when there is none, and also when that is not known. A box without an area
// says nothing.
func (r *annotationReader) inheritedBox(page dict, key string) (box *[4]float64, known bool) {
	for range maxDepth {
		v, reason := r.get(page, key, "array")
		if reason != "" {
			return nil, false
		}
		if v.Kind != "" {
			if box = r.rectangle(v); box == nil || noArea(box) {
				return nil, false
			}
			return box, true
		}
		parent, reason := r.get(page, "Parent", "dictionary")
		if reason != "" || parent.Kind == "" {
			return nil, reason == ""
		}
		page = r.newDict(parent)
	}
	return nil, false
}

// rectangle puts the lower left corner first, because an array may name any two
// opposite corners (ISO 32000-1, 7.9.5). It returns nil for anything else.
func (r *annotationReader) rectangle(v value) *[4]float64 {
	if len(v.Array) != 4 {
		return nil
	}
	var n [4]float64
	for i, raw := range v.Array {
		number, reason := r.resolve(raw, "integer", "real")
		if reason != "" || number.Kind == "" || math.IsInf(number.Number, 0) {
			return nil
		}
		n[i] = number.Number
	}
	return &[4]float64{min(n[0], n[2]), min(n[1], n[3]), max(n[0], n[2]), max(n[1], n[3])}
}

// widgetField returns the widget itself when it has a name, else the field above it.
func (r *annotationReader) widgetField(v value) *Field {
	f := r.field(v)
	switch {
	case f.why != "", f.Nameless && f.name.State == Unknown: // it may be a field of its own
		return &Field{TU: Entry{Why: cmp.Or(f.why, WhyNoField)}}
	case f.Nameless:
		return r.field(f.above)
	}
	return f
}

// field reads a dictionary as a field.
func (r *annotationReader) field(v value) *Field {
	if v.ref != nil && r.fields[*v.ref] != nil {
		return r.fields[*v.ref]
	}
	d := r.newDict(v)
	f := &Field{name: r.stringEntry(d, "T", true), TU: r.stringEntry(d, "TU", true)}
	if f.name.State != Present {
		f.above, f.why = r.get(d, "Parent", "dictionary")
		owner, listed := formItself, false
		if v.ref != nil {
			owner, listed = r.owners[*v.ref]
		}
		switch {
		case f.why != "":
		case !listed && f.above.Kind == "" && f.TU.State == Absent: // it may be a separate widget
			f.TU = Entry{Why: WhyNoField}
		case !listed:
		case f.above.Kind == "" && owner != formItself && owner != severalOwners:
			f.above, f.why = r.resolve(reference(owner), "dictionary")
		case owner == severalOwners, f.above.Kind != "" && (f.above.ref == nil || *f.above.ref != owner):
			f.why = WhyNoField
		}
		f.Nameless = f.why != "" || f.above.Kind != ""
	}
	if v.ref != nil {
		r.fields[*v.ref] = f
	}
	return f
}

var formItself, severalOwners = pdf.Ref{}, pdf.Ref{Object: -1} // owners that are no field

// readForm finds what has each field and widget of the form as a kid (ISO 32000-1,
// 12.7.2). Only one field may have it, and nothing says which one it is otherwise.
func (r *annotationReader) readForm() {
	catalog, _ := r.resolve(pdf.SyntaxValue{Kind: "reference", Ref: r.doc.CatalogRef}, "dictionary")
	form, _ := r.get(r.newDict(catalog), "AcroForm", "dictionary")
	fields, _ := r.get(r.newDict(form), "Fields", "array")
	type list struct {
		owner pdf.Ref
		kids  []pdf.SyntaxValue
	}
	lists := []list{{formItself, fields.Array}}
	for n := 0; len(lists) > 0 && r.stopped() == nil; {
		l := lists[len(lists)-1]
		lists = lists[:len(lists)-1]
		if n += len(l.kids); n > maxNodes {
			r.formCut = true
			return
		}
		for _, raw := range l.kids {
			v, reason := r.resolve(raw, "dictionary")
			if v.ref == nil || reason != "" {
				continue
			}
			switch first, seen := r.owners[*v.ref]; {
			case !seen:
				r.owners[*v.ref] = l.owner
				kids, _ := r.get(r.newDict(v), "Kids", "array")
				lists = append(lists, list{*v.ref, kids.Array})
			case first != l.owner:
				r.owners[*v.ref] = severalOwners
			}
		}
	}
}

func (r *annotationReader) number() {
	last := map[[2]string]*Annot{}
	for _, a := range r.list {
		key := [2]string{cmp.Or(a.Subtype, "annotation"), a.name()}
		a.n = 1
		if before := last[key]; before != nil {
			a.n, a.twin, before.twin = before.n+1, true, true
		}
		last[key] = a
	}
}

// name is what recognises a widget in a later version of the file. Any number of
// widgets may share a name, so a very long one does not count.
func (a *Annot) name() string {
	if a.Field == nil || len(a.Field.name.Value) > 1000 {
		return ""
	}
	return a.Field.name.Value
}

// Locate finds the annotation on its page and, when an element lists it, in the
// structure tree. Its identity is the subtype and the name of its field.
func (a *Annot) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	var l rule.Location
	if len(a.Elements) > 0 {
		var err error
		if l, _, err = a.Elements[0].LocateAlone(ctx); err != nil {
			return rule.Location{}, rule.Identity{}, err
		}
	}
	l.On, l.Why, l.Page, l.Object, l.BBox = rule.OnAnnotation, "", a.Page, "", a.box
	if a.ref != nil && a.ref.Object > 0 && a.ref.Generation >= 0 && a.ref.Generation <= maxGeneration {
		l.Object = objectName(*a.ref)
	}
	id := rule.Identity{Type: a.Subtype, Content: a.name(), N: a.n, MayMove: a.twin || a.name() == ""}
	if id.Type == "" {
		id.Type = "annotation"
	}
	return l, id, nil
}

// annotParentTree holds the integer-keyed entries of StructTreeRoot /ParentTree
// needed to check whether a PrinterMark annotation's /StructParent leads to a
// structure object (ISO 32000-1, 14.7.4.4).
type annotParentTree struct {
	entries    map[int64]State // Present for dictionary target; Unknown for unreadable/duplicate/non-dict
	unreadable bool
}

// PrinterMarkParentTree checks whether a PrinterMark annotation's /StructParent
// entry resolves via StructTreeRoot /ParentTree to an entry in the parent tree.
// Returns:
//   - Absent, "", nil when /StructParent is absent/null or cleanly maps to nothing/null.
//   - Present, "printermark-parent-tree-link", nil when /StructParent maps to a dictionary.
//   - Unknown, reasonCode, nil when /StructParent or /ParentTree is unreadable,
//     duplicate, wrong-type, or truncated.
func (d *Document) PrinterMarkParentTree(ctx context.Context, a *Annot) (State, string, error) {
	if err := ctx.Err(); err != nil {
		return Unknown, "", err
	}
	if a == nil {
		return Absent, "", nil
	}
	switch a.structParentState {
	case Absent:
		return Absent, "", nil
	case Unknown:
		return Unknown, "struct-parent-unreadable", nil
	}
	pt, err := d.readAnnotParentTree(ctx)
	if err != nil {
		return Unknown, "", err
	}
	if st, ok := pt.entries[a.structParent]; ok {
		switch st {
		case Present:
			return Present, "printermark-parent-tree-link", nil
		case Unknown:
			return Unknown, "parent-tree-unreadable", nil
		}
	}
	if pt.unreadable {
		return Unknown, "parent-tree-unreadable", nil
	}
	return Absent, "", nil
}

func (d *Document) readAnnotParentTree(ctx context.Context) (*annotParentTree, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if d == nil || d.PDF == nil {
		return &annotParentTree{unreadable: true}, nil
	}
	if d.annotParentTree != nil {
		return d.annotParentTree, nil
	}
	src := &source{ctx: ctx, doc: d.PDF}
	pt := &annotParentTree{entries: map[int64]State{}}
	if d.PDF.CatalogRef == nil {
		pt.unreadable = true
		d.annotParentTree = pt
		return pt, nil
	}
	cat, catWhy := src.resolve(reference(*d.PDF.CatalogRef), "dictionary")
	if catWhy != "" || cat.Kind == "" {
		pt.unreadable = true
	} else {
		root, rootWhy := src.get(src.newDict(cat), "StructTreeRoot", "dictionary")
		switch {
		case rootWhy != "":
			pt.unreadable = true
		case root.Kind != "":
			top, topWhy := src.get(src.newDict(root), "ParentTree", "dictionary")
			switch {
			case topWhy != "":
				pt.unreadable = true
			case top.Kind != "":
				pt.walk(src, top)
			}
		}
	}
	if err := src.stopped(); err != nil {
		return nil, err
	}
	d.annotParentTree = pt
	return pt, nil
}

func (pt *annotParentTree) walk(src *source, top value) {
	type nodeItem struct {
		val value
		raw pdf.SyntaxValue
		has bool
	}
	stack := []nodeItem{{val: top, has: true}}
	seen := map[pdf.Ref]bool{}
	seenKeys := map[int64]bool{}
	count := 0
	for len(stack) > 0 && src.stopped() == nil {
		item := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		node := item.val
		if !item.has {
			var why string
			node, why = src.resolve(item.raw, "dictionary")
			if why != "" || node.Kind != "dictionary" {
				pt.unreadable = true
				continue
			}
		}
		if node.ref != nil {
			if seen[*node.ref] {
				pt.unreadable = true
				continue
			}
			seen[*node.ref] = true
		}
		nd := src.newDict(node)
		kids, kidsWhy := src.get(nd, "Kids", "array")
		nums, numsWhy := src.get(nd, "Nums", "array")
		if kidsWhy != "" || numsWhy != "" {
			pt.unreadable = true
		}
		if count += 1 + len(kids.Array) + len(nums.Array); count > maxNodes {
			pt.unreadable = true
			return
		}
		for i := len(kids.Array) - 1; i >= 0; i-- {
			stack = append(stack, nodeItem{raw: kids.Array[i]})
		}
		if len(nums.Array)%2 != 0 {
			pt.unreadable = true
		}
		for i := 0; i+1 < len(nums.Array); i += 2 {
			if src.stopped() != nil {
				return
			}
			key, keyWhy := src.resolve(nums.Array[i], "integer")
			if keyWhy != "" || key.Integer == nil {
				pt.unreadable = true
				continue
			}
			k := *key.Integer
			val, valWhy := src.resolve(nums.Array[i+1])
			var st State
			switch {
			case valWhy != "":
				st = Unknown
			case val.Kind == "":
				st = Absent
			case val.Kind == "dictionary":
				st = Present
			default:
				st = Unknown
			}
			if seenKeys[k] {
				pt.entries[k] = Unknown
				continue
			}
			seenKeys[k] = true
			if st != Absent {
				pt.entries[k] = st
			}
		}
	}
}

package facts

import (
	"cmp"
	"context"
	"slices"

	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/rule"
)

func isEntryBlank(e Entry) bool {
	if e.Value == "" {
		return true
	}
	if e.Readable {
		return false
	}
	switch e.blankState {
	case entryBlank:
		return true
	case entryNonBlank:
		return false
	default:
		return IsBlankText(e.Value)
	}
}

// HasNonBlankText reports whether a PDF text string entry contains at least one
// non-whitespace character. Absent/null and empty/whitespace-only strings return
// Absent; unreadable entries and damaged strings with no readable characters
// return Unknown.
func HasNonBlankText(e Entry) State {
	switch e.State {
	case Absent:
		return Absent
	case Unknown:
		return Unknown
	default:
		if e.nulOnly {
			return Absent
		}
		if e.Why != "" && !e.Readable {
			return Unknown
		}
		if isEntryBlank(e) {
			return Absent
		}
		return Present
	}
}

// LangState classifies a single Lang text string entry on a structure element
// (ISO 32000-1, 14.9.2).
type LangState int

const (
	// LangAbsent means the entry is absent, null, or a proven-undefined reference.
	LangAbsent LangState = iota
	// LangEmpty means the entry is present but empty or whitespace-only, which
	// explicitly declares an unknown language and blocks outer inheritance.
	LangEmpty
	// LangDeclared means the entry is present and non-blank.
	LangDeclared
	// LangUnknown means the entry could not be read or decoded.
	LangUnknown
)

// EntryLang classifies a structure element's Lang entry.
func EntryLang(e Entry) LangState {
	switch e.State {
	case Absent:
		return LangAbsent
	case Unknown:
		return LangUnknown
	default:
		if e.nulOnly {
			return LangEmpty
		}
		if e.hasLangEscape {
			return LangUnknown
		}
		if e.Why != "" && !e.Readable {
			return LangUnknown
		}
		if isEntryBlank(e) {
			return LangEmpty
		}
		return LangDeclared
	}
}

// ChainLangKind summarizes the nearest Lang declaration along an annotation or
// widget's structure-element chain.
type ChainLangKind int

const (
	// ChainLangNone means no element in the chain carries a Lang entry (or the
	// annotation is outside the structure tree), so Catalog /Lang applies.
	ChainLangNone ChainLangKind = iota
	// ChainLangOwn means the element directly holding the annotation/widget
	// declares a non-blank Lang.
	ChainLangOwn
	// ChainLangOuter means the holding element has no Lang, and the nearest Lang
	// on an ancestor further out is non-blank.
	ChainLangOuter
	// ChainLangEmpty means the nearest Lang on the holding element or an ancestor
	// is empty or whitespace-only, blocking inheritance from outer elements and
	// from Catalog /Lang.
	ChainLangEmpty
	// ChainLangUnknown means the structure association or a Lang entry along the
	// chain could not be established reliably.
	ChainLangUnknown
)

// AnnotStructLang holds the structure-tree language and ActualText-excusal facts
// for one annotation or form widget.
type AnnotStructLang struct {
	// ActualTextExcused is Present when a reached, non-Private, known-type
	// structure element covering the annotation carries non-empty, non-blank
	// ActualText (ISO 32000-1, 14.9.4), Absent when not excused, or Unknown when
	// excusal cannot be decided reliably.
	ActualTextExcused State
	ActualTextWhy     string
	// Lang is the resolved structure-chain language status.
	Lang    ChainLangKind
	LangWhy string
}

type structParentEntry struct {
	state State
	val   value
}

type structParentTree struct {
	entries    map[int64]structParentEntry
	unreadable bool
}

type annotStructIndex struct {
	tree             *Tree
	elemByRef        map[pdf.Ref]*Element
	objrByRef        map[pdf.Ref][]*Element
	sharedOBJR       map[pdf.Ref]bool
	treeHasLoses     bool
	ptLoaded         bool
	pt               *structParentTree
	elemCache        map[*Element]AnnotStructLang
	unreachedCache   map[pdf.Ref]AnnotStructLang
	unreachedSPCache map[int64]AnnotStructLang
	strings          map[stringKey]Entry
	roleTargets      map[string]role
}

func (d *Document) getAnnotStructIndex(ctx context.Context) (*annotStructIndex, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if d == nil || d.PDF == nil {
		return &annotStructIndex{treeHasLoses: true}, nil
	}
	if d.annotStructIndex != nil {
		return d.annotStructIndex, nil
	}
	tree, err := d.Tree(ctx)
	if err != nil {
		return nil, err
	}
	idx := &annotStructIndex{
		tree:             tree,
		elemByRef:        make(map[pdf.Ref]*Element, len(tree.Elements)),
		objrByRef:        map[pdf.Ref][]*Element{},
		sharedOBJR:       map[pdf.Ref]bool{},
		treeHasLoses:     tree.openReference || slices.ContainsFunc(tree.Gaps(), func(g *Gap) bool { return g.Loses }),
		elemCache:        map[*Element]AnnotStructLang{},
		unreachedCache:   map[pdf.Ref]AnnotStructLang{},
		unreachedSPCache: map[int64]AnnotStructLang{},
		strings:          map[stringKey]Entry{},
		roleTargets:      map[string]role{},
	}
	for _, e := range tree.Elements {
		if e.Ref != nil {
			idx.elemByRef[*e.Ref] = e
		}
	}
	for _, c := range tree.contents {
		if c.Object == nil || c.Kind == XObject {
			continue
		}
		if list := idx.objrByRef[*c.Object]; len(list) == 0 || list[len(list)-1] != c.element {
			idx.objrByRef[*c.Object] = append(list, c.element)
		}
	}
	if len(tree.kidsAgain) > 0 {
		src := &source{ctx: ctx, doc: d.PDF}
		var kids []pdf.SyntaxValue
		for _, ref := range tree.kidsAgain {
			kids = append(kids, reference(ref))
		}
		seen := map[pdf.Ref]bool{}
		for len(kids) > 0 && src.stopped() == nil {
			v, _ := src.resolve(kids[len(kids)-1])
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
				dict := src.newDict(v)
				if kind, _ := src.get(dict, "Type", "name"); kind.Name == "OBJR" {
					if obj, _ := src.get(dict, "Obj"); obj.ref != nil {
						idx.sharedOBJR[*obj.ref] = true
					}
				}
			}
		}
		if err := src.stopped(); err != nil {
			return nil, err
		}
	}
	d.annotStructIndex = idx
	return idx, nil
}

func (d *Document) loadStructParentTree(ctx context.Context, idx *annotStructIndex) (*structParentTree, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if idx.ptLoaded {
		return idx.pt, nil
	}
	if d == nil || d.PDF == nil {
		return &structParentTree{unreadable: true}, nil
	}
	src := &source{ctx: ctx, doc: d.PDF}
	pt := &structParentTree{entries: map[int64]structParentEntry{}}
	if d.PDF.CatalogRef == nil {
		pt.unreadable = true
	} else if why := src.catalogNamed(); why != "" {
		pt.unreadable = true
	} else {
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
	}
	if err := src.stopped(); err != nil {
		return nil, err
	}
	idx.pt = pt
	idx.ptLoaded = true
	return pt, nil
}

func (pt *structParentTree) walk(src *source, top value) {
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
			var entry structParentEntry
			switch {
			case valWhy != "":
				entry = structParentEntry{state: Unknown}
			case val.Kind == "":
				entry = structParentEntry{state: Absent}
			case val.Kind == "dictionary":
				entry = structParentEntry{state: Present, val: val}
			default:
				// An array entry belongs to page/form MCIDs, not a single annotation.
				entry = structParentEntry{state: Unknown}
			}
			if seenKeys[k] {
				pt.entries[k] = structParentEntry{state: Unknown}
				continue
			}
			seenKeys[k] = true
			if entry.state != Absent {
				pt.entries[k] = entry
			}
		}
	}
}

// AnnotStructLang resolves the structure-tree language and ActualText-excusal
// state of a page annotation from both OBJR listings and StructParent/ParentTree.
func (d *Document) AnnotStructLang(ctx context.Context, a *Annot) (AnnotStructLang, error) {
	if err := ctx.Err(); err != nil {
		return AnnotStructLang{}, err
	}
	if d == nil || d.PDF == nil || a == nil {
		return AnnotStructLang{ActualTextExcused: Unknown, Lang: ChainLangUnknown, LangWhy: WhyMissing}, nil
	}
	idx, err := d.getAnnotStructIndex(ctx)
	if err != nil {
		return AnnotStructLang{}, err
	}
	return d.resolveStructLang(ctx, idx, a.ref, a.Listed, a.Elements, a.sharedOBJR, a.SuspectStructureRef(), a.structParentState, a.structParent, a.structParentWhy)
}

// FormWidgetStructLang resolves the structure-tree language state of a widget
// node in AcroForm /Fields from both OBJR listings and StructParent/ParentTree.
func (d *Document) FormWidgetStructLang(ctx context.Context, w *FormFieldNode) (AnnotStructLang, error) {
	if err := ctx.Err(); err != nil {
		return AnnotStructLang{}, err
	}
	if d == nil || d.PDF == nil || w == nil {
		return AnnotStructLang{ActualTextExcused: Unknown, Lang: ChainLangUnknown, LangWhy: WhyMissing}, nil
	}
	idx, err := d.getAnnotStructIndex(ctx)
	if err != nil {
		return AnnotStructLang{}, err
	}
	var elements []*Element
	listed := Absent
	shared := false
	suspect := false
	if w.Ref != nil {
		elements = idx.objrByRef[*w.Ref]
		shared = idx.sharedOBJR[*w.Ref]
		suspect = idx.elemByRef[*w.Ref] != nil || idx.tree.suspectRefs[*w.Ref] || idx.tree.openSuspectRef
		switch {
		case shared:
			listed = Unknown
		case len(elements) > 0:
			listed = Present
		case idx.treeHasLoses:
			listed = Unknown
		}
	}
	return d.resolveStructLang(ctx, idx, w.Ref, listed, elements, shared, suspect, w.StructParentState, w.StructParent, w.StructParentWhy)
}

func (d *Document) resolveStructLang(
	ctx context.Context,
	idx *annotStructIndex,
	ref *pdf.Ref,
	listed State,
	elements []*Element,
	sharedOBJR bool,
	suspectRef bool,
	spState State,
	sp int64,
	spWhy string,
) (AnnotStructLang, error) {
	if err := ctx.Err(); err != nil {
		return AnnotStructLang{}, err
	}
	if sharedOBJR {
		return AnnotStructLang{
			ActualTextExcused: Unknown,
			ActualTextWhy:     "structure-reference-ambiguous",
			Lang:              ChainLangUnknown,
			LangWhy:           "structure-reference-ambiguous",
		}, nil
	}

	var reached []*Element
	reached = append(reached, elements...)
	var unreached []value

	if spState == Unknown {
		why := cmp.Or(spWhy, "structure-incomplete")
		return AnnotStructLang{
			ActualTextExcused: Unknown,
			ActualTextWhy:     why,
			Lang:              ChainLangUnknown,
			LangWhy:           why,
		}, nil
	}
	if spState == Present {
		pt, err := d.loadStructParentTree(ctx, idx)
		if err != nil {
			return AnnotStructLang{}, err
		}
		entry, found := pt.entries[sp]
		switch {
		case found && entry.state == Unknown:
			return AnnotStructLang{
				ActualTextExcused: Unknown,
				ActualTextWhy:     "structure-incomplete",
				Lang:              ChainLangUnknown,
				LangWhy:           "structure-incomplete",
			}, nil
		case !found && pt.unreadable:
			return AnnotStructLang{
				ActualTextExcused: Unknown,
				ActualTextWhy:     "structure-incomplete",
				Lang:              ChainLangUnknown,
				LangWhy:           "structure-incomplete",
			}, nil
		case found && entry.state == Present:
			if entry.val.ref != nil {
				if e := idx.elemByRef[*entry.val.ref]; e != nil {
					if !slices.Contains(reached, e) {
						reached = append(reached, e)
					}
				} else {
					unreached = append(unreached, entry.val)
				}
			} else {
				unreached = append(unreached, entry.val)
			}
		}
	}

	// If no OBJR listed the annotation and the structure tree lost elements, an
	// unread element in the lost branch could hold this annotation with Lang or
	// ActualText.
	if len(elements) == 0 && (listed == Unknown || (ref != nil && idx.treeHasLoses)) {
		return AnnotStructLang{
			ActualTextExcused: Unknown,
			ActualTextWhy:     "structure-incomplete",
			Lang:              ChainLangUnknown,
			LangWhy:           "structure-incomplete",
		}, nil
	}

	if len(reached) == 0 && len(unreached) == 0 {
		if suspectRef {
			return AnnotStructLang{
				ActualTextExcused: Unknown,
				ActualTextWhy:     "structure-reference-ambiguous",
				Lang:              ChainLangUnknown,
				LangWhy:           "structure-reference-ambiguous",
			}, nil
		}
		return AnnotStructLang{
			ActualTextExcused: Absent,
			Lang:              ChainLangNone,
		}, nil
	}

	var out AnnotStructLang
	have := false
	merge := func(next AnnotStructLang) {
		if !have {
			out, have = next, true
			return
		}
		if out.ActualTextExcused != next.ActualTextExcused {
			out.ActualTextExcused = Unknown
			out.ActualTextWhy = "structure-reference-ambiguous"
		} else if out.ActualTextExcused == Unknown {
			out.ActualTextWhy = cmp.Or(out.ActualTextWhy, next.ActualTextWhy)
		}
		if out.Lang != next.Lang {
			out.Lang = ChainLangUnknown
			out.LangWhy = "structure-reference-ambiguous"
		} else if out.Lang == ChainLangUnknown {
			out.LangWhy = cmp.Or(out.LangWhy, next.LangWhy)
		}
	}

	for _, e := range reached {
		merge(idx.evalReached(e))
	}
	if len(unreached) > 0 {
		if cached, ok := idx.unreachedSPCache[sp]; ok {
			merge(cached)
		} else {
			src := &source{ctx: ctx, doc: d.PDF}
			tr := &treeReader{
				source:  src,
				strings: idx.strings,
				roles:   roleMap{source: src, entries: idx.tree.roleEntries, why: idx.tree.roleWhy, targets: idx.roleTargets},
			}
			for _, v := range unreached {
				ev, err := idx.evalUnreached(tr, v)
				if err != nil {
					// Discard the index so partial RoleMap/string caches from a
					// cancelled read can never poison subsequent calls.
					d.annotStructIndex = nil
					return AnnotStructLang{}, err
				}
				idx.unreachedSPCache[sp] = ev
				merge(ev)
			}
		}
	}
	return out, nil
}

func (idx *annotStructIndex) evalReached(e0 *Element) AnnotStructLang {
	if cached, ok := idx.elemCache[e0]; ok {
		return cached
	}
	res := AnnotStructLang{ActualTextExcused: Absent, Lang: ChainLangNone}

	// 1. ActualText excusal: only a reached, non-Private, known-type element
	// visited by the ActualText rule with non-empty replacement text excuses
	// the annotation (ISO 32000-1, 14.9.4). Empty or blank ActualText excuses
	// nothing.
	for p := e0; p != nil; p = p.Parent {
		if p.inPrivate() {
			if p.ListedAgain() {
				res.ActualTextExcused = Unknown
				res.ActualTextWhy = "structure-reference-ambiguous"
				break
			}
			continue
		}
		at := HasNonBlankText(p.ActualText)
		if p.TypeUnknown() || p.Hidden() {
			if at != Absent {
				res.ActualTextExcused = Unknown
				res.ActualTextWhy = cmp.Or(p.ActualText.Why, "language-unknown")
			}
			if p.ListedAgain() {
				res.ActualTextExcused = Unknown
				res.ActualTextWhy = "structure-reference-ambiguous"
				break
			}
			continue
		}
		switch at {
		case Present:
			res.ActualTextExcused = Present
			res.ActualTextWhy = ""
		case Unknown:
			res.ActualTextExcused = Unknown
			res.ActualTextWhy = cmp.Or(p.ActualText.Why, "language-unknown")
		}
		if res.ActualTextExcused == Present {
			break
		}
		if p.ListedAgain() {
			res.ActualTextExcused = Unknown
			res.ActualTextWhy = "structure-reference-ambiguous"
			break
		}
	}

	// 2. Nearest Lang from e0 outward. Empty/blank Lang blocks outer inheritance.
	for i, p := 0, e0; p != nil; i, p = i+1, p.Parent {
		switch EntryLang(p.Lang) {
		case LangUnknown:
			res.Lang = ChainLangUnknown
			res.LangWhy = cmp.Or(p.Lang.Why, "language-unknown")
			goto done
		case LangEmpty:
			if p.Hidden() || p.Type == "Private" || p.TypeUnknown() {
				res.Lang = ChainLangUnknown
				res.LangWhy = "language-unknown"
				goto done
			}
			res.Lang = ChainLangEmpty
			goto done
		case LangDeclared:
			if p.Hidden() || p.Type == "Private" || p.TypeUnknown() {
				res.Lang = ChainLangUnknown
				res.LangWhy = "language-unknown"
				goto done
			}
			if i == 0 {
				res.Lang = ChainLangOwn
			} else {
				res.Lang = ChainLangOuter
			}
			goto done
		case LangAbsent:
			if p.ListedAgain() {
				res.Lang = ChainLangUnknown
				res.LangWhy = "structure-reference-ambiguous"
				goto done
			}
		}
	}

done:
	idx.elemCache[e0] = res
	return res
}

func (idx *annotStructIndex) evalUnreached(tr *treeReader, start value) (AnnotStructLang, error) {
	if start.ref != nil {
		if cached, ok := idx.unreachedCache[*start.ref]; ok {
			return cached, nil
		}
	}
	res := AnnotStructLang{ActualTextExcused: Absent, Lang: ChainLangNone}
	foundLang := ChainLangNone
	foundLangWhy := ""
	langDecided := false
	ancestorPrivateOrUnknown := false
	chainInvalid := false
	chainInvalidWhy := ""
	visited := map[pdf.Ref]bool{}
	cur := start
	completed := false

	for i := 0; i < maxDepth; i++ {
		if err := tr.stopped(); err != nil {
			return AnnotStructLang{}, err
		}
		if i > 0 && cur.ref != nil {
			if e := idx.elemByRef[*cur.ref]; e != nil {
				if e.Hidden() || e.Type == "Private" || e.TypeUnknown() {
					ancestorPrivateOrUnknown = true
				}
				for p := e; p != nil; p = p.Parent {
					if p.ListedAgain() {
						ancestorPrivateOrUnknown = true
						break
					}
				}
				parent := idx.evalReached(e)
				if parent.ActualTextExcused == Present {
					res.ActualTextExcused = Present
					res.ActualTextWhy = ""
				} else if res.ActualTextExcused == Absent && parent.ActualTextExcused == Unknown {
					res.ActualTextExcused = Unknown
					res.ActualTextWhy = parent.ActualTextWhy
				}
				if !langDecided {
					switch parent.Lang {
					case ChainLangOwn, ChainLangOuter:
						foundLang = ChainLangOuter
					default:
						foundLang = parent.Lang
						foundLangWhy = parent.LangWhy
					}
					langDecided = true
				}
				completed = true
				break
			}
		}
		if cur.ref != nil {
			if visited[*cur.ref] {
				chainInvalid = true
				chainInvalidWhy = "structure-incomplete"
				completed = true
				break
			}
			visited[*cur.ref] = true
		}

		d := tr.newDict(cur)
		// Validate that the entry is a structure element (Type absent or StructElem).
		typ, typWhy := tr.get(d, "Type", "name")
		if err := tr.stopped(); err != nil {
			return AnnotStructLang{}, err
		}
		if typWhy != "" || (typ.Kind != "" && typ.Name != "StructElem") {
			chainInvalid = true
			chainInvalidWhy = "structure-incomplete"
			completed = true
			break
		}

		// Resolve /S through the document's RoleMap to detect Private or unknown types.
		nodePrivateOrUnknown := false
		s, sWhy := tr.get(d, "S", "name")
		if err := tr.stopped(); err != nil {
			return AnnotStructLang{}, err
		}
		switch {
		case sWhy != "", s.Kind == "", len(s.Name) > maxName:
			nodePrivateOrUnknown = true
		default:
			stdType, typeWhy := tr.roles.resolve(s.Name)
			if err := tr.stopped(); err != nil {
				return AnnotStructLang{}, err
			}
			if stdType == "Private" || (typeWhy != "" && typeWhy != NotMapped && typeWhy != RoleMapLoop) {
				nodePrivateOrUnknown = true
			}
		}
		if nodePrivateOrUnknown {
			ancestorPrivateOrUnknown = true
		}

		// Unreached ActualText excuses nothing unless the structure tree walk lost
		// elements and might have visited this element through the lost branch.
		if !nodePrivateOrUnknown && idx.treeHasLoses && res.ActualTextExcused == Absent {
			if at := HasNonBlankText(tr.stringEntry(d, "ActualText", true)); at != Absent {
				res.ActualTextExcused = Unknown
				res.ActualTextWhy = "structure-incomplete"
			}
		}
		if !langDecided {
			lang := tr.stringEntry(d, "Lang", true)
			switch EntryLang(lang) {
			case LangUnknown:
				foundLang = ChainLangUnknown
				foundLangWhy = cmp.Or(lang.Why, "language-unknown")
				langDecided = true
			case LangEmpty:
				if nodePrivateOrUnknown {
					foundLang = ChainLangUnknown
					foundLangWhy = "language-unknown"
				} else {
					foundLang = ChainLangEmpty
				}
				langDecided = true
			case LangDeclared:
				if nodePrivateOrUnknown {
					foundLang = ChainLangUnknown
					foundLangWhy = "language-unknown"
				} else if i == 0 {
					foundLang = ChainLangOwn
				} else {
					foundLang = ChainLangOuter
				}
				langDecided = true
			}
		}

		p, pWhy := tr.get(d, "P", "dictionary")
		if err := tr.stopped(); err != nil {
			return AnnotStructLang{}, err
		}
		if pWhy != "" || p.Kind == "" {
			chainInvalid = true
			chainInvalidWhy = "structure-incomplete"
			completed = true
			break
		}
		pt, ptWhy := tr.get(tr.newDict(p), "Type", "name")
		if err := tr.stopped(); err != nil {
			return AnnotStructLang{}, err
		}
		switch {
		case ptWhy != "":
			chainInvalid = true
			chainInvalidWhy = "structure-incomplete"
			completed = true
		case pt.Name == "StructTreeRoot":
			if idx.tree.rootRef != nil && (p.ref == nil || *p.ref != *idx.tree.rootRef) {
				chainInvalid = true
				chainInvalidWhy = "structure-incomplete"
			}
			completed = true
		case pt.Kind == "", pt.Name == "StructElem":
			cur = p
			continue
		default:
			chainInvalid = true
			chainInvalidWhy = "structure-incomplete"
			completed = true
		}
		if completed {
			break
		}
	}

	if err := tr.stopped(); err != nil {
		return AnnotStructLang{}, err
	}
	if !completed {
		chainInvalid = true
		chainInvalidWhy = WhyDepthLimit
	}
	switch {
	case chainInvalid:
		if res.ActualTextExcused != Present {
			res.ActualTextExcused = Unknown
			res.ActualTextWhy = cmp.Or(chainInvalidWhy, "structure-incomplete")
		}
		res.Lang = ChainLangUnknown
		res.LangWhy = cmp.Or(chainInvalidWhy, "structure-incomplete")
	case ancestorPrivateOrUnknown && (foundLang == ChainLangOwn || foundLang == ChainLangOuter || foundLang == ChainLangEmpty):
		res.Lang = ChainLangUnknown
		res.LangWhy = "language-unknown"
	default:
		res.Lang = foundLang
		res.LangWhy = foundLangWhy
	}
	if start.ref != nil {
		idx.unreachedCache[*start.ref] = res
	}
	return res, nil
}

// FormFieldProblem describes an unreadable root, array, or entry encountered
// while walking Catalog /AcroForm /Fields.
type FormFieldProblem struct {
	Code    string
	Message string
	Why     string
}

// FormFieldNode is one dictionary reachable from Catalog /AcroForm /Fields
// (ISO 32000-1, 12.7.2). It may be a field, a widget annotation, or a merged
// field and widget.
type FormFieldNode struct {
	Ref               *pdf.Ref
	TU                Entry
	Subtype           string
	SubtypeWhy        string
	Kids              []*FormFieldNode
	KidsWhy           string
	StructParentState State
	StructParent      int64
	StructParentWhy   string

	name string // /T used solely for opaque rule.Identity hashing, never emitted
	n    int
	twin bool
}

// FormFields holds the form field graph under Catalog /AcroForm /Fields.
type FormFields struct {
	// State is Absent when AcroForm or Fields is absent/null/empty, Present when
	// at least one field node was found, or Unknown when Catalog, AcroForm, or
	// Fields could not be read.
	State    State
	Why      string
	Problems []FormFieldProblem
	// Roots are the top-level field nodes listed in AcroForm /Fields.
	Roots []*FormFieldNode
	// Nodes are all distinct field nodes in discovery order.
	Nodes []*FormFieldNode
}

// FormFields reads the interactive form field graph from Catalog /AcroForm /Fields
// (ISO 32000-1, 12.7.2). The result is cached on first successful read; a
// cancellation or deadline returns an error without caching.
func (d *Document) FormFields(ctx context.Context) (*FormFields, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if d == nil || d.PDF == nil {
		return &FormFields{State: Unknown, Why: WhyMissing}, nil
	}
	if d.formFields != nil {
		return d.formFields, nil
	}
	res, err := readFormFields(ctx, d.PDF)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d.formFields = res
	return res, nil
}

func readFormFields(ctx context.Context, doc *pdf.Document) (*FormFields, error) {
	if doc == nil || doc.CatalogRef == nil {
		return &FormFields{
			State: Unknown,
			Why:   WhyMissing,
			Problems: []FormFieldProblem{{
				Code:    "catalog-unresolved",
				Message: "The document catalog is missing or could not be read, so uacheck could not check form field descriptions.",
				Why:     WhyMissing,
			}},
		}, nil
	}
	src := &source{ctx: ctx, doc: doc}
	if why := src.catalogNamed(); why != "" {
		if err := src.stopped(); err != nil {
			return nil, err
		}
		return &FormFields{
			State: Unknown,
			Why:   why,
			Problems: []FormFieldProblem{{
				Code:    "catalog-unreadable",
				Message: "The file trailer has duplicate or unreadable catalog entries, so uacheck could not check form field descriptions.",
				Why:     why,
			}},
		}, nil
	}
	catalog, catWhy := src.resolve(reference(*doc.CatalogRef), "dictionary")
	if err := src.stopped(); err != nil {
		return nil, err
	}
	if catWhy != "" || catalog.Kind == "" {
		why := cmp.Or(catWhy, WhyMissing)
		return &FormFields{
			State: Unknown,
			Why:   why,
			Problems: []FormFieldProblem{{
				Code:    "catalog-unreadable",
				Message: "The document catalog could not be read, so uacheck could not check form field descriptions.",
				Why:     why,
			}},
		}, nil
	}

	form, formWhy := src.get(src.newDict(catalog), "AcroForm", "dictionary")
	if err := src.stopped(); err != nil {
		return nil, err
	}
	if formWhy != "" {
		return &FormFields{
			State: Unknown,
			Why:   formWhy,
			Problems: []FormFieldProblem{{
				Code:    "acroform-unreadable",
				Message: "The document's AcroForm entry could not be read as a dictionary, so uacheck could not check form field descriptions.",
				Why:     formWhy,
			}},
		}, nil
	}
	if form.Kind == "" {
		return &FormFields{State: Absent}, nil
	}

	fields, fieldsWhy := src.get(src.newDict(form), "Fields", "array")
	if err := src.stopped(); err != nil {
		return nil, err
	}
	if fieldsWhy != "" {
		return &FormFields{
			State: Unknown,
			Why:   fieldsWhy,
			Problems: []FormFieldProblem{{
				Code:    "fields-unreadable",
				Message: "The AcroForm Fields entry could not be read as an array, so uacheck could not check form field descriptions.",
				Why:     fieldsWhy,
			}},
		}, nil
	}
	if fields.Kind == "" || len(fields.Array) == 0 {
		return &FormFields{State: Absent}, nil
	}

	tr := &treeReader{source: src, strings: map[stringKey]Entry{}}
	out := &FormFields{State: Present}
	seen := map[pdf.Ref]*FormFieldNode{}
	problemCodes := map[string]bool{}
	addProblem := func(code, message, why string) {
		if !problemCodes[code] {
			problemCodes[code] = true
			out.Problems = append(out.Problems, FormFieldProblem{Code: code, Message: message, Why: why})
		}
	}

	type workList struct {
		parent *FormFieldNode
		kids   []pdf.SyntaxValue
		idx    int
		depth  int
	}
	var stack []workList
	queued := 0
	hitLimit := func(parent *FormFieldNode) {
		addProblem(WhyNodeLimit, "The form has more fields than uacheck reads, so some form field descriptions were not checked.", WhyNodeLimit)
		if parent != nil {
			parent.KidsWhy = cmp.Or(parent.KidsWhy, WhyNodeLimit)
		}
		for _, rem := range stack {
			if rem.parent != nil && rem.idx < len(rem.kids) {
				rem.parent.KidsWhy = cmp.Or(rem.parent.KidsWhy, WhyNodeLimit)
			}
		}
		stack = nil
	}
	if len(fields.Array) > maxNodes {
		hitLimit(nil)
	} else {
		queued = len(fields.Array)
		stack = append(stack, workList{kids: fields.Array})
	}

	for len(stack) > 0 && src.stopped() == nil {
		top := &stack[len(stack)-1]
		if top.idx >= len(top.kids) {
			stack = stack[:len(stack)-1]
			continue
		}
		parent := top.parent
		raw := top.kids[top.idx]
		depth := top.depth
		top.idx++
		if top.idx >= len(top.kids) {
			stack = stack[:len(stack)-1]
		}

		v, why := src.resolve(raw, "dictionary")
		if err := src.stopped(); err != nil {
			return nil, err
		}
		if why != "" {
			if parent != nil {
				parent.KidsWhy = cmp.Or(parent.KidsWhy, why)
			} else {
				addProblem("field-unreadable", "An entry in AcroForm Fields could not be read as a field dictionary, so uacheck could not check every form field.", why)
			}
			continue
		}
		if v.Kind == "" {
			continue
		}
		if v.ref != nil {
			if existing := seen[*v.ref]; existing != nil {
				if parent != nil {
					if len(parent.Kids) == 0 || parent.Kids[len(parent.Kids)-1] != existing {
						parent.Kids = append(parent.Kids, existing)
					}
				} else {
					out.Roots = append(out.Roots, existing)
				}
				continue
			}
		}

		nd := src.newDict(v)
		node := &FormFieldNode{
			Ref: cloneRef(v.ref),
			TU:  tr.stringEntry(nd, "TU", true),
		}
		if node.TU.State != Absent {
			if name := tr.stringEntry(nd, "T", true); name.State == Present && len(name.Value) <= 1000 {
				node.name = name.Value
			}
		}
		subtype, subtypeWhy := src.get(nd, "Subtype", "name")
		if subtypeWhy != "" {
			node.SubtypeWhy = subtypeWhy
		} else {
			node.Subtype = subtype.Name
		}
		if node.Subtype == "Widget" {
			sp, spWhy := src.get(nd, "StructParent", "integer")
			switch {
			case spWhy != "":
				node.StructParentState, node.StructParentWhy = Unknown, spWhy
			case sp.Kind == "":
				node.StructParentState = Absent
			default:
				node.StructParentState, node.StructParent = Present, *sp.Integer
			}
		}

		if v.ref != nil {
			seen[*v.ref] = node
		}
		out.Nodes = append(out.Nodes, node)
		if parent != nil {
			parent.Kids = append(parent.Kids, node)
		} else {
			out.Roots = append(out.Roots, node)
		}

		kids, kidsWhy := src.get(nd, "Kids", "array")
		if kidsWhy != "" {
			node.KidsWhy = kidsWhy
			continue
		}
		if len(kids.Array) == 0 {
			continue
		}
		if depth >= maxDepth {
			node.KidsWhy = cmp.Or(node.KidsWhy, WhyDepthLimit)
			continue
		}
		if queued+len(kids.Array) > maxNodes {
			hitLimit(node)
			break
		}
		queued += len(kids.Array)
		stack = append(stack, workList{parent: node, kids: kids.Array, depth: depth + 1})
	}
	if err := src.stopped(); err != nil {
		return nil, err
	}

	// Assign stable 1-based ordinals per field name so every distinct node in
	// AcroForm /Fields has a unique rule.Identity.
	last := map[string]*FormFieldNode{}
	for _, node := range out.Nodes {
		node.n = 1
		if before := last[node.name]; before != nil {
			node.n, node.twin, before.twin = before.n+1, true, true
		}
		last[node.name] = node
	}
	if len(out.Nodes) == 0 && len(out.Problems) == 0 {
		out.State = Absent
	}
	return out, nil
}

// FormFieldTarget identifies a finding about one form field node, using the
// page location of its decisive widget when that widget appears on a page and
// keeping a unique identity per FormFieldNode.
type FormFieldTarget struct {
	Doc    *Document
	Field  *FormFieldNode
	Widget *FormFieldNode
}

var _ rule.Target = FormFieldTarget{}

// Locate returns the finding's document/annotation location and stable identity.
func (t FormFieldTarget) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	if err := ctx.Err(); err != nil {
		return rule.Location{}, rule.Identity{}, err
	}
	id := rule.Identity{Type: "form-field", N: 1, MayMove: true}
	if t.Field != nil {
		id = rule.Identity{
			Type:    "form-field",
			Content: t.Field.name,
			N:       max(1, t.Field.n),
			MayMove: t.Field.twin || t.Field.name == "",
		}
	}
	var annotRef *pdf.Ref
	if t.Widget != nil {
		annotRef = t.Widget.Ref
	} else if t.Field != nil {
		annotRef = t.Field.Ref
	}
	if t.Doc != nil && annotRef != nil {
		a, err := t.Doc.annotForRef(ctx, *annotRef)
		if err != nil {
			return rule.Location{}, rule.Identity{}, err
		}
		if a != nil {
			l, _, err := a.Locate(ctx)
			if err != nil {
				return rule.Location{}, rule.Identity{}, err
			}
			return l, id, nil
		}
	}
	var obj string
	if t.Field != nil && t.Field.Ref != nil && t.Field.Ref.Object > 0 && t.Field.Ref.Generation >= 0 && t.Field.Ref.Generation <= maxGeneration {
		obj = objectName(*t.Field.Ref)
	} else if t.Widget != nil && t.Widget.Ref != nil && t.Widget.Ref.Object > 0 && t.Widget.Ref.Generation >= 0 && t.Widget.Ref.Generation <= maxGeneration {
		obj = objectName(*t.Widget.Ref)
	}
	return rule.Location{On: rule.OnDocument, Object: obj}, id, nil
}

func (d *Document) annotForRef(ctx context.Context, ref pdf.Ref) (*Annot, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if d == nil || d.PDF == nil {
		return nil, nil
	}
	if d.annotByRef == nil {
		annots, err := d.Annotations(ctx)
		if err != nil {
			return nil, err
		}
		index := make(map[pdf.Ref]*Annot, len(annots))
		for _, a := range annots {
			if a.ref == nil {
				continue
			}
			if prev, exists := index[*a.ref]; !exists || (prev.Exempt == Present && a.Exempt != Present) {
				index[*a.ref] = a
			}
		}
		d.annotByRef = index
	}
	return d.annotByRef[ref], nil
}

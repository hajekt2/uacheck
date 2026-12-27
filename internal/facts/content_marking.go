package facts

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"ua1.dev/uacheck/internal/pdf"
)

const (
	// maxMarkingSteps bounds the total content-scanning steps across one document
	// for content-marking facts.
	maxMarkingSteps = 64 << 20
	// maxMarkingBytes bounds cumulative decoded bytes across page and Form XObject
	// content streams for one document.
	maxMarkingBytes = 256 << 20
	// maxMarkingInlineBytes bounds cumulative scanned/decoded inline-image bytes
	// across one document so repeated raw or zero-output Flate inline images
	// cannot spin indefinitely while legitimate repeated logos stay decided.
	maxMarkingInlineBytes = 512 << 20
	// maxMarkingFormCalls bounds Form XObject invocations across one document so
	// exponential Form DAGs cannot hang checking.
	maxMarkingFormCalls = 500_000
	// maxMarkingFormDepth bounds recursive Form XObject nesting.
	maxMarkingFormDepth = 64
	// maxMarkingStackDepth bounds nested BMC/BDC sequences.
	maxMarkingStackDepth = 256
	// maxMarkingGroups caps stored failure groups per rule; counts remain exact.
	maxMarkingGroups = 10_000
	// maxMarkingGaps caps stored undecided gaps per rule; overflow is counted.
	maxMarkingGaps = 100
)

// Content-marking gap reasons (kebab-case for Finding.Code).
const (
	WhyPageTreeIncomplete       = "page-tree-incomplete"
	WhyContentDecodeUnavailable = "content-decode-unavailable"
	WhyFormCycle                = "form-cycle"
	WhyMarkedUnclosed           = "marked-unclosed"
	WhyMarkedUnderflow          = "marked-underflow"
	WhyInlineImageUnreadable    = "inline-image-unreadable"
	WhyXObjectUnsupported       = "xobject-subtype-unsupported"
)

// ContentLeafKind identifies the kind of paintable PDF content operator.
type ContentLeafKind string

const (
	ContentLeafText        ContentLeafKind = "text"
	ContentLeafPath        ContentLeafKind = "path"
	ContentLeafImage       ContentLeafKind = "image"
	ContentLeafInlineImage ContentLeafKind = "inline-image"
	ContentLeafShading     ContentLeafKind = "shading"
)

// UntaggedContent groups untagged, non-artifact content leaves on one page
// (and optional Form XObject) of one leaf kind.
type UntaggedContent struct {
	Page        int
	FormRef     *pdf.Ref
	FormOrdinal int // 1-based distinct Form index on Page, 0 for page stream
	Kind        ContentLeafKind
	Count       int
}

// ArtifactInTagged groups Artifact marked-content sequences that sit inside
// tagged content or are themselves associated with a structure element.
type ArtifactInTagged struct {
	Page           int
	FormRef        *pdf.Ref
	FormOrdinal    int
	OwnerElemRef   *pdf.Ref
	OwnerMCID      *int // non-nil when enclosed by an MCID sequence in the page stream
	InForm         bool
	SelfAssociated bool // the Artifact BDC itself has an associated MCID
	Count          int
}

// TaggedInArtifact groups tagged marked-content sequences or OBJR-tagged
// XObjects that sit inside an Artifact sequence or are themselves marked
// Artifact.
type TaggedInArtifact struct {
	Page         int
	FormRef      *pdf.Ref
	FormOrdinal  int
	ElemRef      *pdf.Ref
	MCID         *int // non-nil when this tagged sequence is in the page stream
	XObjectRef   *pdf.Ref
	InForm       bool
	IsXObject    bool // tagged whole XObject (StructParent) invoked inside Artifact
	SelfArtifact bool // the tagged BDC itself has tag /Artifact
	Count        int
}

// ContentMarkingGap records a place where content-marking facts could not be
// established completely.
type ContentMarkingGap struct {
	Page  int // 0 for document-level gaps
	Why   string
	Later int // additional later pages skipped for the same reason
}

// ContentMarking holds cached content-marking facts for ISO 14289-1:2014 7.1
// (Matterhorn 01-003, 01-004, 01-005).
type ContentMarking struct {
	// content-tagged-or-artifact (01-005)
	LeavesPassed     int
	LeavesFailed     int
	Untagged         []UntaggedContent
	UntaggedDropped  int
	UntaggedGaps     []ContentMarkingGap
	UntaggedGapDrops int

	// tagged-content-not-artifact (01-003)
	ArtifactsPassed          int
	ArtifactsFailed          int
	ArtifactsInTagged        []ArtifactInTagged
	ArtifactsInTaggedDropped int
	ArtifactInTaggedGaps     []ContentMarkingGap
	ArtifactInTaggedGapDrops int

	// artifact-content-not-tagged (01-004)
	TaggedPassed             int
	TaggedFailed             int
	TaggedInArtifact         []TaggedInArtifact
	TaggedInArtifactDropped  int
	TaggedInArtifactGaps     []ContentMarkingGap
	TaggedInArtifactGapDrops int

	// Both are for UnlistedText. Unlisted has the sequences that let content pass because the
	// parent tree names an element for them, while no element is known to list them, and why that
	// is not certain. Repeated has those that an element lists and that are there again.
	unlisted map[markedLeaf]string
	repeated map[markedLeaf]bool

	forms   formMarks   // for FormUses
	choices *choices    // for FormUses
	parents parentIndex // for the content of appearances, which is not in the counts above
}

// ContentMarking extracts and caches content-marking facts across all pages
// and invoked Form XObjects. On context cancellation or deadline expiry it
// returns the error without caching partial results.
func (d *Document) ContentMarking(ctx context.Context) (*ContentMarking, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if d == nil || d.PDF == nil {
		return &ContentMarking{
			UntaggedGaps:         []ContentMarkingGap{{Why: WhyUnreadable}},
			ArtifactInTaggedGaps: []ContentMarkingGap{{Why: WhyUnreadable}},
			TaggedInArtifactGaps: []ContentMarkingGap{{Why: WhyUnreadable}},
		}, nil
	}
	if d.contentMarking != nil {
		return d.contentMarking, nil
	}
	tree, err := d.Tree(ctx)
	if err != nil {
		return nil, err
	}
	out, err := readContentMarking(ctx, d.PDF, tree.contentListing())
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d.contentMarking = out
	return out, nil
}

// pdfContentOperators lists the 73 standard PDF 1.7 content stream operators
// (ISO 32000-1:2008, Table 51).
var pdfContentOperators = map[string]bool{
	"q": true, "Q": true, "cm": true, "w": true, "J": true, "j": true, "M": true, "d": true, "ri": true, "i": true, "gs": true,
	"m": true, "l": true, "c": true, "v": true, "y": true, "h": true, "re": true,
	"S": true, "s": true, "f": true, "F": true, "f*": true, "B": true, "B*": true, "b": true, "b*": true, "n": true,
	"W": true, "W*": true,
	"BT": true, "ET": true,
	"Tc": true, "Tw": true, "Tz": true, "TL": true, "Tf": true, "Tr": true, "Ts": true,
	"Td": true, "TD": true, "Tm": true, "T*": true,
	"Tj": true, "TJ": true, "'": true, "\"": true,
	"d0": true, "d1": true,
	"CS": true, "cs": true, "SC": true, "SCN": true, "sc": true, "scn": true,
	"G": true, "g": true, "RG": true, "rg": true, "K": true, "k": true,
	"sh": true,
	"BI": true, "ID": true, "EI": true,
	"Do": true,
	"MP": true, "DP": true, "BMC": true, "BDC": true, "EMC": true,
	"BX": true, "EX": true,
}

type mcFrame struct {
	isArtifact bool
	mcid       *int // set when BDC has integer MCID in page stream
	inForm     bool
	stream     pdf.Ref // the form that has the sequence, or that the frame stands for as a whole
	assoc      State
	assocWhy   string
	elemRef    *pdf.Ref
	// The MCID, also of a sequence in a form. NumberWhy is the reason when that is not known and
	// assoc does not say so.
	number    int
	numbered  bool
	numberWhy string
}

type cachedFormStream struct {
	data []byte
	why  string
}

type parentTreeEntry struct {
	raw pdf.SyntaxValue
	why string
}

type structAssoc struct {
	state   State
	elemRef *pdf.Ref
	why     string
}

type mcidLookupKey struct {
	holder pdf.Ref
	mcid   int
}

type untaggedGroupKey struct {
	page    int
	formRef pdf.Ref
	kind    ContentLeafKind
}

type artifactInTaggedGroupKey struct {
	page           int
	formRef        pdf.Ref
	ownerElem      pdf.Ref
	hasOwnerMCID   bool
	ownerMCID      int
	selfAssociated bool
}

type taggedInArtifactGroupKey struct {
	page         int
	formRef      pdf.Ref
	elemRef      pdf.Ref
	hasMCID      bool
	mcid         int
	xobjRef      pdf.Ref
	isXObject    bool
	selfArtifact bool
}

type markingGapKey struct {
	page int
	why  string
}

// parentIndex is the structure and ParentTree resolution state.
type parentIndex struct {
	rootState       State
	rootWhy         string
	rootRef         *pdf.Ref
	parentTreeState State
	parentTreeWhy   string
	parentEntries   map[int64]parentTreeEntry
	parentCut       bool
	parentCutWhy    string
}

type contentMarkingReader struct {
	*source
	out *ContentMarking

	steps        int
	decodedBytes int64
	inlineBytes  int64
	formCalls    int
	budgetHit    bool

	parentIndex
	links   *structureLinks // only for the content of appearances
	listing *contentListing // only for the content of pages
	// What all contents that the reader reads share. Without choices nobody asks for them.
	choices   *choices
	looseLeft *int

	// Caches
	reachesRootCache        map[pdf.Ref]structAssoc
	structParents           map[pdf.Ref]parentKey
	structParentsWhy        map[pdf.Ref]string
	parentArrays            map[int64]cachedParentArray
	mcidCache               map[mcidLookupKey]structAssoc
	objAssocCache           map[pdf.Ref]structAssoc
	streams                 map[pdf.Ref]cachedFormStream
	formResources           map[pdf.Ref]cachedResources
	pageFormOrdinals        map[pdf.Ref]int
	pageNextFormOrd         int
	activeForms             map[pdf.Ref]bool
	untaggedIdx             map[untaggedGroupKey]int
	artifactIdx             map[artifactInTaggedGroupKey]int
	taggedIdx               map[taggedInArtifactGroupKey]int
	pageDroppedUntagged     map[untaggedGroupKey]struct{}
	pageDroppedArtifact     map[artifactInTaggedGroupKey]struct{}
	pageDroppedTagged       map[taggedInArtifactGroupKey]struct{}
	untaggedGapIdx          map[markingGapKey]int
	artifactGapIdx          map[markingGapKey]int
	taggedGapIdx            map[markingGapKey]int
	pageDroppedUntaggedGaps map[markingGapKey]struct{}
	pageDroppedArtifactGaps map[markingGapKey]struct{}
	pageDroppedTaggedGaps   map[markingGapKey]struct{}
}

type cachedParentArray struct {
	items []pdf.SyntaxValue
	kind  string
	why   string
}

type cachedResources struct {
	ofPage bool // and not of the stream itself
	id     resourcesID
	dict   dict
	why    string
}

func newContentMarkingReader(ctx context.Context, doc *pdf.Document, steps int) *contentMarkingReader {
	r := &contentMarkingReader{
		source:           &source{ctx: ctx, doc: doc},
		steps:            steps,
		parentIndex:      parentIndex{parentEntries: map[int64]parentTreeEntry{}},
		reachesRootCache: map[pdf.Ref]structAssoc{},
		structParents:    map[pdf.Ref]parentKey{},
		structParentsWhy: map[pdf.Ref]string{},
		parentArrays:     map[int64]cachedParentArray{},
		mcidCache:        map[mcidLookupKey]structAssoc{},
		objAssocCache:    map[pdf.Ref]structAssoc{},
		streams:          map[pdf.Ref]cachedFormStream{},
		formResources:    map[pdf.Ref]cachedResources{},
		activeForms:      map[pdf.Ref]bool{},
		choices:          &choices{noted: map[choiceKey]bool{}, left: maxChoices},
		looseLeft:        new(int),
	}
	*r.looseLeft = maxFormMCIDs
	return r.again()
}

// again returns a reader that starts with an empty result. It shares what this one knows about
// the objects of the document, and begins with what is left of its limits.
func (r *contentMarkingReader) again() *contentMarkingReader {
	next := *r
	next.out = &ContentMarking{}
	next.pageFormOrdinals, next.pageNextFormOrd = map[pdf.Ref]int{}, 0
	next.untaggedIdx, next.artifactIdx, next.taggedIdx = map[untaggedGroupKey]int{}, map[artifactInTaggedGroupKey]int{}, map[taggedInArtifactGroupKey]int{}
	next.untaggedGapIdx, next.artifactGapIdx, next.taggedGapIdx = map[markingGapKey]int{}, map[markingGapKey]int{}, map[markingGapKey]int{}
	next.startPage()
	return &next
}

// startPage forgets which findings were dropped on another page.
func (r *contentMarkingReader) startPage() {
	r.pageDroppedUntagged, r.pageDroppedArtifact, r.pageDroppedTagged = nil, nil, nil
	r.pageDroppedUntaggedGaps, r.pageDroppedArtifactGaps, r.pageDroppedTaggedGaps = nil, nil, nil
}

func readContentMarking(ctx context.Context, doc *pdf.Document, listing *contentListing) (*ContentMarking, error) {
	r := newContentMarkingReader(ctx, doc, maxMarkingSteps)
	r.listing, r.out.unlisted, r.out.repeated = listing, map[markedLeaf]string{}, map[markedLeaf]bool{}

	if !r.pageTreeComplete() {
		if err := r.stopped(); err != nil {
			return nil, err
		}
		r.addGapAll(0, WhyPageTreeIncomplete, 0)
	}
	if doc.CatalogRef == nil {
		r.rootState, r.rootWhy = Unknown, WhyUnreadable
	} else {
		r.loadParentTree()
	}
	r.out.parents, r.out.choices = r.parentIndex, r.choices
	if err := r.stopped(); err != nil {
		return nil, err
	}

	for i, page := range doc.Pages {
		if err := r.stopped(); err != nil {
			return nil, err
		}
		pageNum := i + 1
		if r.budgetHit {
			r.addGapAll(pageNum, WhyContentLimit, len(doc.Pages)-i-1)
			break
		}
		r.pageFormOrdinals = map[pdf.Ref]int{}
		r.pageNextFormOrd = 0
		r.startPage()
		r.walkPage(pageNum, page.ObjectRef)
	}
	if err := r.stopped(); err != nil {
		return nil, err
	}
	return r.out, nil
}

// pageTreeComplete verifies that the catalog /Pages root, every visited
// /Pages node in doc.PageNodes, and every leaf in doc.Pages form an
// unambiguous, complete page tree without duplicate keys, mistyped nodes,
// count mismatches, unvisited kids, or leaf /Kids entries (ISO 32000-1, 7.7.3).
func (r *contentMarkingReader) pageTreeComplete() bool {
	if r.doc == nil || r.doc.PageCountMismatch || r.doc.CatalogRef == nil {
		return false
	}
	catalog, why := r.resolve(pdf.SyntaxValue{Kind: "reference", Ref: r.doc.CatalogRef}, "dictionary")
	if why != "" || catalog.Kind == "" {
		return false
	}
	pagesRoot, why := r.get(r.newDict(catalog), "Pages", "dictionary")
	if why != "" || pagesRoot.Kind == "" {
		return false
	}
	rootCount, why := r.get(r.newDict(pagesRoot), "Count", "integer")
	if why != "" || rootCount.Integer == nil || *rootCount.Integer != int64(len(r.doc.Pages)) {
		return false
	}

	knownNodes := make(map[pdf.Ref]bool, len(r.doc.PageNodes)+1)
	if pagesRoot.ref != nil {
		knownNodes[*pagesRoot.ref] = true
	}
	for _, ref := range r.doc.PageNodes {
		knownNodes[ref] = true
	}
	knownPages := make(map[pdf.Ref]bool, len(r.doc.Pages))
	for _, p := range r.doc.Pages {
		knownPages[p.ObjectRef] = true
	}

	checkNode := func(v value) bool {
		d := r.newDict(v)
		typ, tWhy := r.get(d, "Type", "name")
		if tWhy != "" || typ.Name != "Pages" {
			return false
		}
		cnt, cWhy := r.get(d, "Count", "integer")
		if cWhy != "" || cnt.Integer == nil || *cnt.Integer < 0 {
			return false
		}
		kids, kWhy := r.get(d, "Kids", "array")
		if kWhy != "" || kids.Kind == "" {
			return false
		}
		for _, rawKid := range kids.Array {
			if r.stopped() != nil {
				return false
			}
			kv, kvWhy := r.resolve(rawKid, "dictionary")
			if kvWhy != "" || kv.Kind == "" || kv.ref == nil {
				return false
			}
			if !knownNodes[*kv.ref] && !knownPages[*kv.ref] {
				return false
			}
		}
		return true
	}

	if !checkNode(pagesRoot) {
		return false
	}
	for _, ref := range r.doc.PageNodes {
		if r.stopped() != nil {
			return false
		}
		if pagesRoot.ref != nil && ref == *pagesRoot.ref {
			continue
		}
		nv, nWhy := r.resolve(reference(ref), "dictionary")
		if nWhy != "" || nv.Kind == "" || !checkNode(nv) {
			return false
		}
	}

	for _, p := range r.doc.Pages {
		if r.stopped() != nil {
			return false
		}
		pv, pWhy := r.resolve(reference(p.ObjectRef), "dictionary")
		if pWhy != "" || pv.Kind == "" {
			return false
		}
		pd := r.newDict(pv)
		typ, tWhy := r.get(pd, "Type", "name")
		if tWhy != "" || typ.Name != "Page" {
			return false
		}
		if kidsVal, kWhy := r.get(pd, "Kids"); kWhy != "" || kidsVal.Kind != "" {
			return false
		}
	}
	return true
}

func (r *contentMarkingReader) loadParentTree() {
	catalog, reason := r.resolve(pdf.SyntaxValue{Kind: "reference", Ref: r.doc.CatalogRef}, "dictionary")
	if reason != "" {
		r.rootState, r.rootWhy = Unknown, reason
		return
	}
	rootVal, reason := r.get(r.newDict(catalog), "StructTreeRoot", "dictionary")
	switch {
	case reason != "":
		r.rootState, r.rootWhy = Unknown, reason
		return
	case rootVal.Kind == "":
		r.rootState = Absent
		r.parentTreeState = Absent
		return
	}
	r.rootState = Present
	r.rootRef = cloneMarkingRef(rootVal.ref)

	rootDict := r.newDict(rootVal)
	ptVal, reason := r.get(rootDict, "ParentTree", "dictionary")
	switch {
	case reason != "":
		r.parentTreeState, r.parentTreeWhy = Unknown, reason
		return
	case ptVal.Kind == "":
		r.parentTreeState = Absent
		return
	}
	r.parentTreeState = Present
	r.walkParentTreeNodes(ptVal)
}

func (r *contentMarkingReader) walkParentTreeNodes(root value) {
	type nodeFrame struct {
		raw   pdf.SyntaxValue
		depth int
	}
	stack := []nodeFrame{{raw: root.SyntaxValue, depth: 0}}
	if root.ref != nil {
		stack[0].raw = reference(*root.ref)
	}
	seen := map[pdf.Ref]bool{}
	nodes := 0

	noteIncomplete := func(why string) {
		if !r.parentCut {
			r.parentCut = true
			r.parentCutWhy = why
		}
	}

	for len(stack) > 0 && r.stopped() == nil {
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if f.depth > maxDepth {
			noteIncomplete(WhyDepthLimit)
			continue
		}
		node, why := r.resolve(f.raw, "dictionary")
		if why != "" {
			noteIncomplete(why)
			continue
		}
		if node.Kind == "" {
			continue
		}
		if node.ref != nil {
			if seen[*node.ref] {
				continue
			}
			seen[*node.ref] = true
		}
		d := r.newDict(node)
		kids, kidsWhy := r.get(d, "Kids", "array")
		nums, numsWhy := r.get(d, "Nums", "array")
		if kidsWhy != "" {
			noteIncomplete(kidsWhy)
		}
		if numsWhy != "" {
			noteIncomplete(numsWhy)
		}
		nodes += 1 + len(kids.Array) + len(nums.Array)
		if nodes > maxNodes {
			noteIncomplete(WhyNodeLimit)
			return
		}
		for i := len(kids.Array) - 1; i >= 0; i-- {
			stack = append(stack, nodeFrame{raw: kids.Array[i], depth: f.depth + 1})
		}
		if len(nums.Array)%2 != 0 {
			noteIncomplete(WhyWrongType)
		}
		for i := 0; i+1 < len(nums.Array); i += 2 {
			kVal, kWhy := r.resolve(nums.Array[i], "integer")
			if kWhy != "" || kVal.Kind == "" || kVal.Integer == nil {
				noteIncomplete(cmp.Or(kWhy, WhyWrongType))
				continue
			}
			key := *kVal.Integer
			valRaw := nums.Array[i+1]
			if existing, dup := r.parentEntries[key]; dup {
				if existing.why == "" && !sameSyntaxRefOrScalar(existing.raw, valRaw) {
					r.parentEntries[key] = parentTreeEntry{why: WhyDuplicateKey}
				}
				continue
			}
			r.parentEntries[key] = parentTreeEntry{raw: valRaw}
		}
	}
}

func sameSyntaxRefOrScalar(a, b pdf.SyntaxValue) bool {
	if a.Kind != b.Kind {
		return false
	}
	if a.Kind == "reference" && a.Ref != nil && b.Ref != nil {
		return *a.Ref == *b.Ref
	}
	return false
}

func (r *contentMarkingReader) holderStructParents(ref pdf.Ref, d dict) (parentKey, string) {
	if k, ok := r.structParents[ref]; ok {
		return k, r.structParentsWhy[ref]
	}
	v, why := r.get(d, "StructParents", "integer")
	var k parentKey
	switch {
	case why != "":
		r.structParentsWhy[ref] = why
	case v.Kind == "":
		k = parentKey{none: true}
	case v.Integer != nil:
		k = parentKey{key: *v.Integer, known: true}
	default:
		r.structParentsWhy[ref] = WhyWrongType
	}
	r.structParents[ref] = k
	return k, r.structParentsWhy[ref]
}

func (r *contentMarkingReader) lookupMCID(holderRef pdf.Ref, holderDict dict, mcid int) structAssoc {
	if r.rootState == Absent || r.parentTreeState == Absent {
		return structAssoc{state: Absent}
	}
	if mcid < 0 {
		return structAssoc{state: Unknown, why: WhyBadMCID}
	}
	ck := mcidLookupKey{holder: holderRef, mcid: mcid}
	if cached, ok := r.mcidCache[ck]; ok {
		return cached
	}
	res := r.resolveMCID(holderRef, holderDict, mcid)
	if r.stopped() == nil {
		r.mcidCache[ck] = res
	}
	return res
}

func (r *contentMarkingReader) resolveMCID(holderRef pdf.Ref, holderDict dict, mcid int) structAssoc {
	sp, why := r.holderStructParents(holderRef, holderDict)
	if why != "" {
		return structAssoc{state: Unknown, why: why}
	}
	if sp.none {
		return structAssoc{state: Absent}
	}
	if r.rootState == Unknown {
		return structAssoc{state: Unknown, why: r.rootWhy}
	}
	if r.parentTreeState == Unknown {
		return structAssoc{state: Unknown, why: r.parentTreeWhy}
	}
	arr, ok := r.parentArrays[sp.key]
	if !ok {
		entry, found := r.parentEntries[sp.key]
		if !found {
			if r.parentCut {
				return structAssoc{state: Unknown, why: r.parentCutWhy}
			}
			return structAssoc{state: Absent}
		}
		if entry.why != "" {
			arr = cachedParentArray{why: entry.why}
		} else {
			v, vWhy := r.resolve(entry.raw)
			if vWhy != "" {
				arr = cachedParentArray{why: vWhy}
			} else {
				arr = cachedParentArray{items: v.Array, kind: v.Kind}
			}
		}
		if r.stopped() == nil {
			r.parentArrays[sp.key] = arr
		}
	}
	if arr.why != "" {
		return structAssoc{state: Unknown, why: arr.why}
	}
	if arr.kind != "array" {
		return structAssoc{state: Absent}
	}
	if mcid >= len(arr.items) {
		return structAssoc{state: Absent}
	}
	return r.resolveParentTarget(arr.items[mcid])
}

func (r *contentMarkingReader) lookupObject(objRef pdf.Ref, objDict dict) structAssoc {
	if r.rootState == Absent || r.parentTreeState == Absent {
		return structAssoc{state: Absent}
	}
	if cached, ok := r.objAssocCache[objRef]; ok {
		return cached
	}
	res := r.resolveObject(objDict)
	if r.stopped() == nil {
		r.objAssocCache[objRef] = res
	}
	return res
}

func (r *contentMarkingReader) resolveObject(objDict dict) structAssoc {
	sp, why := r.get(objDict, "StructParent", "integer")
	if why != "" {
		return structAssoc{state: Unknown, why: why}
	}
	if sp.Kind == "" || sp.Integer == nil {
		return structAssoc{state: Absent}
	}
	if r.rootState == Unknown {
		return structAssoc{state: Unknown, why: r.rootWhy}
	}
	if r.parentTreeState == Unknown {
		return structAssoc{state: Unknown, why: r.parentTreeWhy}
	}
	entry, found := r.parentEntries[*sp.Integer]
	if !found {
		if r.parentCut {
			return structAssoc{state: Unknown, why: r.parentCutWhy}
		}
		return structAssoc{state: Absent}
	}
	if entry.why != "" {
		return structAssoc{state: Unknown, why: entry.why}
	}
	return r.resolveParentTarget(entry.raw)
}

func (r *contentMarkingReader) resolveParentTarget(raw pdf.SyntaxValue) structAssoc {
	v, why := r.resolve(raw)
	if why != "" {
		return structAssoc{state: Unknown, why: why}
	}
	if v.Kind != "dictionary" {
		return structAssoc{state: Absent}
	}
	if v.ref != nil {
		if cached, ok := r.reachesRootCache[*v.ref]; ok {
			return cached
		}
	}
	res := r.elementReachesRoot(v)
	if v.ref != nil && r.stopped() == nil && res.why != WhyDepthLimit && res.why != WhyContentLimit {
		r.reachesRootCache[*v.ref] = res
	}
	return res
}

// elementReachesRoot verifies that elem is a structure element (not a
// StructTreeRoot itself) whose /P ancestor chain reaches the document's
// StructTreeRoot (ISO 32000-1:2008, 14.7.2 & 14.7.4.4).
func (r *contentMarkingReader) elementReachesRoot(elem value) structAssoc {
	if elem.ref != nil && r.rootRef != nil && *elem.ref == *r.rootRef {
		return structAssoc{state: Absent}
	}
	elemRef := cloneMarkingRef(elem.ref)
	d := r.newDict(elem)
	if t, tWhy := r.get(d, "Type", "name"); tWhy != "" {
		return structAssoc{state: Unknown, why: tWhy}
	} else if t.Kind != "" && t.Name != "StructElem" {
		return structAssoc{state: Absent}
	}

	seen := map[pdf.Ref]bool{}
	var visited []pdf.Ref
	if elem.ref != nil {
		seen[*elem.ref] = true
		visited = append(visited, *elem.ref)
	}
	cacheResult := func(res structAssoc) structAssoc {
		if r.stopped() == nil && res.why != WhyDepthLimit && res.why != WhyContentLimit {
			for _, ref := range visited {
				if res.state == Present {
					refCopy := ref
					r.reachesRootCache[ref] = structAssoc{state: Present, elemRef: &refCopy}
				} else {
					r.reachesRootCache[ref] = structAssoc{state: res.state, why: res.why}
				}
			}
		}
		return res
	}

	cur := d
	for range maxDepth {
		if r.stopped() != nil {
			return structAssoc{state: Unknown, why: WhyUnreadable}
		}
		if r.steps--; r.steps <= 0 {
			r.budgetHit = true
			return structAssoc{state: Unknown, why: WhyContentLimit}
		}
		p, pWhy := r.get(cur, "P", "dictionary")
		if pWhy != "" {
			return cacheResult(structAssoc{state: Unknown, why: pWhy})
		}
		if p.Kind == "" {
			return cacheResult(structAssoc{state: Absent})
		}
		if p.ref != nil {
			if r.rootRef != nil && *p.ref == *r.rootRef {
				return cacheResult(structAssoc{state: Present, elemRef: elemRef})
			}
			if seen[*p.ref] {
				return cacheResult(structAssoc{state: Absent})
			}
			if cached, ok := r.reachesRootCache[*p.ref]; ok {
				if cached.state == Present {
					return cacheResult(structAssoc{state: Present, elemRef: elemRef})
				}
				return cacheResult(structAssoc{state: cached.state, why: cached.why})
			}
			seen[*p.ref] = true
		}
		pd := r.newDict(p)
		pt, ptWhy := r.get(pd, "Type", "name")
		if ptWhy != "" {
			if p.ref != nil && r.stopped() == nil {
				r.reachesRootCache[*p.ref] = structAssoc{state: Unknown, why: ptWhy}
			}
			return cacheResult(structAssoc{state: Unknown, why: ptWhy})
		}
		if r.rootRef == nil && pt.Name == "StructTreeRoot" {
			return cacheResult(structAssoc{state: Present, elemRef: elemRef})
		}
		if pt.Kind != "" && pt.Name != "StructElem" {
			if p.ref != nil && r.stopped() == nil {
				r.reachesRootCache[*p.ref] = structAssoc{state: Absent}
			}
			return cacheResult(structAssoc{state: Absent})
		}
		if p.ref != nil {
			visited = append(visited, *p.ref)
		}
		cur = pd
	}
	return structAssoc{state: Unknown, why: WhyDepthLimit}
}

func (r *contentMarkingReader) walkPage(pageNum int, pageRef pdf.Ref) {
	pageVal, why := r.resolve(reference(pageRef), "dictionary")
	if why != "" || pageVal.Kind == "" {
		r.addGapAll(pageNum, cmp.Or(why, WhyUnreadable), 0)
		return
	}
	pageDict := r.newDict(pageVal)
	contents, cWhy := r.get(pageDict, "Contents", "stream", "array")
	if cWhy != "" {
		r.addGapAll(pageNum, cWhy, 0)
		return
	}
	if contents.Kind == "" {
		return // empty page (ISO 32000-1 Table 30: Contents is optional)
	}
	data, streamWhy := r.readPageContents(contents)
	if streamWhy != "" {
		r.addGapAll(pageNum, streamWhy, 0)
		return
	}
	if len(data) == 0 {
		return
	}

	resVal, resWhy := r.resourcesOf(pageRef, pdf.Ref{})
	pageRes := cachedResources{ofPage: true, id: idOf(resVal), dict: r.newDict(resVal), why: resWhy}
	var stack []mcFrame
	r.scanStream(pageNum, pageRef, pageDict, nil, 0, pageRes, pageRes, data, &stack, 0)
}

func (r *contentMarkingReader) readPageContents(contents value) ([]byte, string) {
	if contents.Kind == "stream" {
		if contents.ref == nil {
			return nil, WhyUnreadable
		}
		return r.decodeStream(*contents.ref)
	}
	if len(contents.Array) == 0 {
		return nil, ""
	}
	if len(contents.Array) == 1 {
		v, why := r.resolve(contents.Array[0], "stream")
		if why != "" || v.Kind == "" || v.ref == nil {
			return nil, cmp.Or(why, WhyWrongType)
		}
		return r.decodeStream(*v.ref)
	}
	var buf bytes.Buffer
	for i, raw := range contents.Array {
		if r.stopped() != nil {
			return nil, WhyUnreadable
		}
		v, why := r.resolve(raw, "stream")
		if why != "" || v.Kind == "" || v.ref == nil {
			return nil, cmp.Or(why, WhyWrongType)
		}
		part, pWhy := r.decodeStream(*v.ref)
		if pWhy != "" {
			return nil, pWhy
		}
		if i > 0 {
			// Stream boundaries act as token whitespace (ISO 32000-1, 7.8.2).
			buf.WriteByte('\n')
		}
		buf.Write(part)
	}
	return buf.Bytes(), ""
}

func (r *contentMarkingReader) decodeStream(ref pdf.Ref) ([]byte, string) {
	if r.decodedBytes >= maxMarkingBytes || r.steps <= 0 {
		r.budgetHit = true
		return nil, WhyContentLimit
	}
	if cached, ok := r.streams[ref]; ok {
		if cached.why != "" {
			return nil, cached.why
		}
		r.decodedBytes += int64(len(cached.data))
		r.steps -= 1 + len(cached.data)/1024
		if r.decodedBytes > maxMarkingBytes || r.steps <= 0 {
			r.budgetHit = true
			return nil, WhyContentLimit
		}
		return cached.data, ""
	}
	data, known, err := r.doc.ContentStreamBytes(r.ctx, ref)
	r.note(err)
	if r.stopped() != nil {
		return nil, WhyUnreadable
	}
	if err != nil || !known {
		r.streams[ref] = cachedFormStream{why: WhyContentDecodeUnavailable}
		return nil, WhyContentDecodeUnavailable
	}
	r.streams[ref] = cachedFormStream{data: data}
	r.decodedBytes += int64(len(data))
	r.steps -= 1 + len(data)/1024
	if r.decodedBytes > maxMarkingBytes || r.steps <= 0 {
		r.budgetHit = true
		return nil, WhyContentLimit
	}
	return data, ""
}

func (r *contentMarkingReader) getFormStream(ref pdf.Ref) ([]byte, string) {
	return r.decodeStream(ref)
}

func (r *contentMarkingReader) getFormResources(pageRef, formRef pdf.Ref, formDict dict, pageRes cachedResources) cachedResources {
	if cached, ok := r.formResources[formRef]; ok {
		return cached
	}
	resVal, why := r.get(formDict, "Resources", "dictionary")
	var out cachedResources
	switch {
	case why != "":
		out = cachedResources{why: why}
	case resVal.Kind == "":
		// Form without Resources inherits page resources (ISO 32000-1, 7.8.3).
		out = pageRes
	default:
		out = cachedResources{id: idOf(resVal), dict: r.newDict(resVal)}
	}
	// Only cache when the form owns its own Resources; inherited ones depend on page.
	if resVal.Kind != "" && r.stopped() == nil {
		r.formResources[formRef] = out
	}
	return out
}

func (r *contentMarkingReader) scanStream(
	pageNum int,
	pageRef pdf.Ref,
	holderDict dict,
	formRef *pdf.Ref,
	formOrd int,
	res cachedResources,
	pageRes cachedResources,
	data []byte,
	stack *[]mcFrame,
	formDepth int,
) {
	holderRef := pageRef
	if formRef != nil {
		holderRef = *formRef
	}
	baseDepth := len(*stack)
	defer func() {
		if len(*stack) > baseDepth {
			*stack = (*stack)[:baseDepth]
		}
	}()

	scanner := pdf.NewContentScanner(data, &r.steps)
	inText := false
	inPath := false
	inlineState := 0 // 0=none, 1=after BI, 2=after ID
	compatDepth := 0
	var form pdf.Ref
	if formRef != nil {
		form = *formRef
	}
	numbers := map[int]bool{}

	for r.stopped() == nil && !r.budgetHit {
		op, operands, more, err := scanner.Next()
		r.steps -= scanner.Values()
		if err != nil {
			if errors.Is(err, pdf.ErrContentBudget) || r.steps <= 0 {
				r.budgetHit = true
				r.addGapAll(pageNum, WhyContentLimit, 0)
			} else {
				r.addGapAll(pageNum, WhyContentInvalid, 0)
			}
			return
		}
		if !more {
			break
		}
		if r.steps <= 0 {
			r.budgetHit = true
			r.addGapAll(pageNum, WhyContentLimit, 0)
			return
		}

		if inlineState != 0 {
			switch {
			case inlineState == 1 && op == "ID":
				ok, limitHit := r.scanInlineImageData(scanner, operands)
				if !ok {
					if limitHit {
						r.budgetHit = true
						r.addGapAll(pageNum, WhyContentLimit, 0)
					} else {
						r.addGapAll(pageNum, WhyInlineImageUnreadable, 0)
					}
					return
				}
				inlineState = 2
				continue
			case inlineState == 2 && op == "EI" && len(operands) == 0:
				inlineState = 0
				r.checkLeaf(pageNum, formRef, formOrd, ContentLeafInlineImage, *stack)
				continue
			default:
				r.addGapAll(pageNum, WhyContentInvalid, 0)
				return
			}
		}

		if !pdfContentOperators[op] {
			if compatDepth > 0 {
				continue
			}
			r.addGapAll(pageNum, WhyContentInvalid, 0)
			return
		}

		switch op {
		case "BX":
			if len(operands) != 0 {
				r.addGapAll(pageNum, WhyContentInvalid, 0)
				return
			}
			compatDepth++
		case "EX":
			if len(operands) != 0 || compatDepth == 0 {
				r.addGapAll(pageNum, WhyContentInvalid, 0)
				return
			}
			compatDepth--

		case "BT":
			if len(operands) != 0 || inText {
				r.addGapAll(pageNum, WhyContentInvalid, 0)
				return
			}
			inText = true
		case "ET":
			if len(operands) != 0 || !inText {
				r.addGapAll(pageNum, WhyContentInvalid, 0)
				return
			}
			inText = false

		case "m", "re":
			if !validPathConstruct(op, operands) {
				r.addGapAll(pageNum, WhyContentInvalid, 0)
				return
			}
			inPath = true
		case "l", "c", "v", "y":
			if !inPath || !validPathConstruct(op, operands) {
				r.addGapAll(pageNum, WhyContentInvalid, 0)
				return
			}
		case "h", "W", "W*":
			if !validPathConstruct(op, operands) {
				r.addGapAll(pageNum, WhyContentInvalid, 0)
				return
			}
		case "n":
			if len(operands) != 0 {
				r.addGapAll(pageNum, WhyContentInvalid, 0)
				return
			}
			inPath = false
		case "S", "s", "f", "F", "f*", "B", "B*", "b", "b*":
			if len(operands) != 0 {
				r.addGapAll(pageNum, WhyContentInvalid, 0)
				return
			}
			if inPath {
				inPath = false
				r.checkLeaf(pageNum, formRef, formOrd, ContentLeafPath, *stack)
			}

		case "Tj", "'", "\"", "TJ":
			if !inText {
				r.addGapAll(pageNum, WhyContentInvalid, 0)
				return
			}
			hasBytes, ok := textShowHasBytes(op, operands)
			if !ok {
				r.addGapAll(pageNum, WhyContentInvalid, 0)
				return
			}
			if hasBytes {
				r.checkLeaf(pageNum, formRef, formOrd, ContentLeafText, *stack)
			}

		case "sh":
			if len(operands) != 1 || operands[0].Kind != "name" {
				r.addGapAll(pageNum, WhyContentInvalid, 0)
				return
			}
			r.checkLeaf(pageNum, formRef, formOrd, ContentLeafShading, *stack)

		case "BI":
			if len(operands) != 0 {
				r.addGapAll(pageNum, WhyContentInvalid, 0)
				return
			}
			inlineState = 1

		case "ID", "EI":
			r.addGapAll(pageNum, WhyContentInvalid, 0)
			return

		case "gs":
			r.choose(pageNum, "ExtGState", res, operands, 0)
		case "Tf":
			r.choose(pageNum, "Font", res, operands, 0)
		case "SCN", "scn":
			r.choose(pageNum, "Pattern", res, operands, len(operands)-1)

		case "Do":
			if len(operands) != 1 || operands[0].Kind != "name" {
				r.addGapAll(pageNum, WhyContentInvalid, 0)
				return
			}
			r.invokeXObject(pageNum, pageRef, formRef, formOrd, res, pageRes, operands[0].Name, stack, formDepth)

		case "BMC":
			if len(operands) != 1 || operands[0].Kind != "name" {
				r.addGapAll(pageNum, WhyContentInvalid, 0)
				return
			}
			if len(*stack) >= maxMarkingStackDepth {
				r.addGapAll(pageNum, WhyDepthLimit, 0)
				return
			}
			frame := mcFrame{
				isArtifact: operands[0].Name == "Artifact",
				inForm:     formRef != nil,
				assoc:      Absent,
			}
			*stack = append(*stack, frame)
			r.checkMarkedStart(pageNum, formRef, formOrd, *stack)

		case "BDC":
			if len(operands) != 2 || operands[0].Kind != "name" || (operands[1].Kind != "dictionary" && operands[1].Kind != "name") {
				r.addGapAll(pageNum, WhyContentInvalid, 0)
				return
			}
			if len(*stack) >= maxMarkingStackDepth {
				r.addGapAll(pageNum, WhyDepthLimit, 0)
				return
			}
			if operands[1].Kind == "name" {
				r.out.forms.lookUp(res)
			}
			frame := r.makeBDCFrame(holderRef, holderDict, formRef != nil, res, operands[0].Name, operands[1])
			if formRef != nil {
				r.links.mark(*formRef, &frame)
				r.out.forms.mark(*formRef, frame, r.looseLeft)
			}
			frame.stream = form
			if leaf := (markedLeaf{pageNum, form, frame.number}); frame.numbered && r.listing.has(leaf) {
				if numbers[frame.number] {
					r.out.repeated[leaf] = true
				}
				numbers[frame.number] = true
			}
			*stack = append(*stack, frame)
			r.checkMarkedStart(pageNum, formRef, formOrd, *stack)

		case "EMC":
			if len(operands) != 0 {
				r.addGapAll(pageNum, WhyContentInvalid, 0)
				return
			}
			if len(*stack) <= baseDepth {
				r.addGapAll(pageNum, WhyMarkedUnderflow, 0)
				return
			}
			*stack = (*stack)[:len(*stack)-1]
		}
	}

	if r.stopped() != nil {
		return
	}
	if r.budgetHit {
		r.addGapAll(pageNum, WhyContentLimit, 0)
		return
	}
	if inlineState != 0 {
		r.addGapAll(pageNum, WhyInlineImageUnreadable, 0)
		return
	}
	if len(*stack) > baseDepth {
		r.addMarkingGaps(pageNum, WhyMarkedUnclosed, 0) // everything was read
	}
}

func validPathConstruct(op string, operands []pdf.SyntaxValue) bool {
	need := 0
	switch op {
	case "h", "W", "W*":
		need = 0
	case "m", "l":
		need = 2
	case "re", "v", "y":
		need = 4
	case "c":
		need = 6
	}
	if len(operands) != need {
		return false
	}
	for _, v := range operands {
		if v.Kind != "integer" && v.Kind != "real" {
			return false
		}
	}
	return true
}

func textShowHasBytes(op string, operands []pdf.SyntaxValue) (hasBytes, ok bool) {
	switch op {
	case "Tj", "'":
		if len(operands) != 1 || operands[0].Kind != "string" {
			return false, false
		}
		return len(operands[0].Bytes) > 0, true
	case "\"":
		if len(operands) != 3 ||
			(operands[0].Kind != "integer" && operands[0].Kind != "real") ||
			(operands[1].Kind != "integer" && operands[1].Kind != "real") ||
			operands[2].Kind != "string" {
			return false, false
		}
		return len(operands[2].Bytes) > 0, true
	case "TJ":
		if len(operands) != 1 || operands[0].Kind != "array" {
			return false, false
		}
		for _, item := range operands[0].Array {
			switch item.Kind {
			case "string":
				if len(item.Bytes) > 0 {
					hasBytes = true
				}
			case "integer", "real":
			default:
				return false, false
			}
		}
		return hasBytes, true
	}
	return false, false
}

func (r *contentMarkingReader) scanInlineImageData(scanner *pdf.ContentScanner, operands []pdf.SyntaxValue) (ok, limitHit bool) {
	if len(operands)%2 != 0 {
		return false, false
	}
	entries := make(map[string]pdf.SyntaxValue, len(operands)/2)
	for i := 0; i < len(operands); i += 2 {
		if operands[i].Kind != "name" {
			return false, false
		}
		if _, dup := entries[operands[i].Name]; dup {
			return false, false
		}
		entries[operands[i].Name] = operands[i+1]
	}
	if r.inlineBytes >= maxMarkingInlineBytes {
		return false, true
	}
	rem := maxMarkingBytes - r.decodedBytes
	if rem < 0 {
		rem = 0
	}
	before := rem
	scanner.SetDecodeBudget(&rem)
	encoded, err := scanner.SkipInlineImageData(entries)
	decoded := before - rem
	if decoded > 0 {
		r.decodedBytes += decoded
		r.steps -= int((decoded + 1023) / 1024)
	}
	charged := int64(encoded)
	if decoded > charged {
		charged = decoded
	}
	if charged > 0 {
		r.inlineBytes += charged
		if encoded > 0 {
			r.steps -= int((int64(encoded) + 1023) / 1024)
		}
	}
	if err != nil {
		if errors.Is(err, pdf.ErrContentBudget) || r.decodedBytes > maxMarkingBytes || r.inlineBytes > maxMarkingInlineBytes || r.steps <= 0 {
			return false, true
		}
		return false, false
	}
	if r.decodedBytes > maxMarkingBytes || r.inlineBytes > maxMarkingInlineBytes || r.steps <= 0 {
		return false, true
	}
	return true, false
}

func (r *contentMarkingReader) makeBDCFrame(
	holderRef pdf.Ref,
	holderDict dict,
	inForm bool,
	res cachedResources,
	tag string,
	propOperand pdf.SyntaxValue,
) mcFrame {
	frame := mcFrame{
		isArtifact: tag == "Artifact",
		inForm:     inForm,
		assoc:      Absent,
	}
	// When the document has no structure tree or ParentTree, no marked-content
	// sequence can be associated with a structure element.
	if r.rootState == Absent || r.parentTreeState == Absent {
		if inForm && r.rootState != Absent { // an element can still list it
			frame.number, frame.numbered, frame.numberWhy = r.markNumber(res, propOperand)
		}
		return frame
	}
	var propDict dict
	if propOperand.Kind == "dictionary" {
		propDict = r.newDict(value{SyntaxValue: propOperand})
	} else {
		if res.why != "" {
			frame.assoc, frame.assocWhy = Unknown, res.why
			return frame
		}
		propsVal, pWhy := r.get(res.dict, "Properties", "dictionary")
		if pWhy != "" {
			frame.assoc, frame.assocWhy = Unknown, pWhy
			return frame
		}
		if propsVal.Kind == "" {
			frame.assoc, frame.assocWhy = Unknown, WhyPartUnreadable
			return frame
		}
		entryVal, eWhy := r.get(r.newDict(propsVal), propOperand.Name, "dictionary")
		if eWhy != "" || entryVal.Kind == "" {
			frame.assoc, frame.assocWhy = Unknown, cmp.Or(eWhy, WhyPartUnreadable)
			return frame
		}
		propDict = r.newDict(entryVal)
	}

	mcidVal, mWhy := r.get(propDict, "MCID", "integer")
	if mWhy != "" {
		frame.assoc, frame.assocWhy = Unknown, mWhy
		return frame
	}
	if mcidVal.Kind == "" || mcidVal.Integer == nil {
		return frame // no MCID -> unassociated
	}
	if *mcidVal.Integer < 0 || int64(int(*mcidVal.Integer)) != *mcidVal.Integer {
		frame.assoc, frame.assocWhy = Unknown, WhyBadMCID
		return frame
	}
	mcid := int(*mcidVal.Integer)
	frame.number, frame.numbered = mcid, true
	if !inForm {
		frame.mcid = &mcid
	}
	assoc := r.lookupMCID(holderRef, holderDict, mcid)
	frame.assoc = assoc.state
	frame.assocWhy = assoc.why
	frame.elemRef = assoc.elemRef
	return frame
}

// markNumber returns the MCID in a property list.
func (r *contentMarkingReader) markNumber(res cachedResources, properties pdf.SyntaxValue) (number int, numbered bool, why string) {
	list := value{SyntaxValue: properties}
	if properties.Kind != "dictionary" {
		if res.why != "" {
			return 0, false, res.why
		}
		named, why := r.get(res.dict, "Properties", "dictionary")
		if why == "" {
			list, why = r.get(r.newDict(named), properties.Name, "dictionary")
		}
		if why != "" || list.Kind == "" {
			return 0, false, cmp.Or(why, WhyPartUnreadable)
		}
	}
	mcid, why := r.get(r.newDict(list), "MCID", "integer")
	switch {
	case why != "" || mcid.Integer == nil:
		return 0, false, why
	case *mcid.Integer < 0 || int64(int(*mcid.Integer)) != *mcid.Integer:
		return 0, false, WhyBadMCID
	}
	return int(*mcid.Integer), true, ""
}

func (r *contentMarkingReader) invokeXObject(
	pageNum int,
	pageRef pdf.Ref,
	curFormRef *pdf.Ref,
	curFormOrd int,
	res cachedResources,
	pageRes cachedResources,
	name string,
	stack *[]mcFrame,
	formDepth int,
) {
	r.out.forms.lookUp(res)
	if res.why != "" {
		r.addGapAll(pageNum, res.why, 0)
		return
	}
	xobjsVal, xWhy := r.get(res.dict, "XObject", "dictionary")
	if xWhy != "" || xobjsVal.Kind == "" {
		r.addGapAll(pageNum, cmp.Or(xWhy, WhyPartUnreadable), 0)
		return
	}
	xobjVal, vWhy := r.get(r.newDict(xobjsVal), name, "stream")
	if vWhy != "" || xobjVal.Kind == "" || xobjVal.ref == nil {
		r.addGapAll(pageNum, cmp.Or(vWhy, WhyPartUnreadable), 0)
		return
	}
	xobjRef := *xobjVal.ref
	xobjDict := r.newDict(xobjVal)
	subtype, sWhy := r.get(xobjDict, "Subtype", "name")
	if sWhy != "" || subtype.Kind == "" {
		r.addGapAll(pageNum, cmp.Or(sWhy, WhyWrongType), 0)
		return
	}
	switch subtype.Name {
	case "Image":
		objAssoc := r.links.object(xobjRef, r.lookupObject(xobjRef, xobjDict))
		hasArt, _, _, _, _ := stackOwners(*stack)
		switch objAssoc.state {
		case Present:
			// Image XObject is tagged as a whole via StructParent (ISO 32000-1 Table 89 & 14.7.4.4).
			r.out.LeavesPassed++
			if hasArt {
				r.recordTaggedInArtifact(TaggedInArtifact{
					Page:        pageNum,
					FormRef:     cloneMarkingRef(curFormRef),
					FormOrdinal: curFormOrd,
					ElemRef:     cloneMarkingRef(objAssoc.elemRef),
					XObjectRef:  cloneMarkingRef(&xobjRef),
					InForm:      curFormRef != nil,
					IsXObject:   true,
				})
			} else {
				r.out.TaggedPassed++
				r.checkListed(pageNum, append(slices.Clip(*stack), mcFrame{assoc: Present, stream: xobjRef}))
			}
		case Unknown:
			// Inside an Artifact it still passes 01-005; otherwise 01-005 is undecided
			// unless an outer tagged sequence already covers the image.
			// For 01-004, an unreadable StructParent leaves structure association
			// unknown regardless of Artifact context (matching checkMarkedStart).
			r.addTaggedGap(pageNum, objAssoc.why, 0)
			if hasArt {
				r.out.LeavesPassed++
			} else {
				_, hasTag, _, _, _ := stackOwners(*stack)
				if hasTag {
					r.out.LeavesPassed++
				} else {
					r.addUntaggedGap(pageNum, objAssoc.why, 0)
				}
			}
		default:
			r.checkLeaf(pageNum, curFormRef, curFormOrd, ContentLeafImage, *stack)
		}

	case "Form":
		if r.activeForms[xobjRef] {
			r.addGapAll(pageNum, WhyFormCycle, 0)
			return
		}
		if formDepth >= maxMarkingFormDepth {
			r.addGapAll(pageNum, WhyDepthLimit, 0)
			return
		}
		if r.formCalls++; r.formCalls > maxMarkingFormCalls {
			r.budgetHit = true
			r.addGapAll(pageNum, WhyContentLimit, 0)
			return
		}
		r.out.forms.painted(xobjRef, pageNum)
		data, fWhy := r.getFormStream(xobjRef)
		if fWhy != "" {
			r.addGapAll(pageNum, fWhy, 0)
			return
		}

		ord, known := r.pageFormOrdinals[xobjRef]
		if !known {
			r.pageNextFormOrd++
			ord = r.pageNextFormOrd
			r.pageFormOrdinals[xobjRef] = ord
		}

		// If the Form XObject itself is referenced as a whole via StructParent
		// (ISO 32000-1 14.7.4.3 & 14.7.4.4), push a tagged owner frame for its body.
		objAssoc := r.links.object(xobjRef, r.lookupObject(xobjRef, xobjDict))
		pushed := false
		if objAssoc.state == Present {
			hasArt, _, _, _, _ := stackOwners(*stack)
			if hasArt {
				r.recordTaggedInArtifact(TaggedInArtifact{
					Page:        pageNum,
					FormRef:     cloneMarkingRef(curFormRef),
					FormOrdinal: curFormOrd,
					ElemRef:     cloneMarkingRef(objAssoc.elemRef),
					XObjectRef:  cloneMarkingRef(&xobjRef),
					InForm:      curFormRef != nil,
					IsXObject:   true,
				})
			} else {
				r.out.TaggedPassed++
			}
			*stack = append(*stack, mcFrame{
				inForm:  true,
				stream:  xobjRef,
				assoc:   Present,
				elemRef: objAssoc.elemRef,
			})
			pushed = true
		} else if objAssoc.state == Unknown {
			r.addTaggedGap(pageNum, objAssoc.why, 0)
			*stack = append(*stack, mcFrame{
				inForm:   true,
				assoc:    Unknown,
				assocWhy: objAssoc.why,
			})
			pushed = true
		}

		r.activeForms[xobjRef] = true
		childRes := r.getFormResources(pageRef, xobjRef, xobjDict, pageRes)
		r.scanStream(pageNum, pageRef, xobjDict, &xobjRef, ord, childRes, pageRes, data, stack, formDepth+1)
		delete(r.activeForms, xobjRef)
		if pushed {
			*stack = (*stack)[:len(*stack)-1]
		}

	default:
		r.addMarkingGaps(pageNum, WhyXObjectUnsupported, 0) // it is no form
	}
}

// stackOwners inspects the open marked-content stack. It reports whether an
// Artifact sequence is open, whether a tagged sequence is open (returning its
// innermost tagged frame for location attribution), and whether an unknown
// association could make the stack tagged.
func stackOwners(stack []mcFrame) (hasArtifact, hasTagged bool, owner *mcFrame, hasUnknownTagged bool, unknownWhy string) {
	for i := range stack {
		f := &stack[i]
		if f.isArtifact {
			hasArtifact = true
		}
		switch f.assoc {
		case Present:
			hasTagged = true
			owner = f
		case Unknown:
			if !hasUnknownTagged {
				hasUnknownTagged = true
				unknownWhy = f.assocWhy
			}
		}
	}
	return hasArtifact, hasTagged, owner, hasUnknownTagged, unknownWhy
}

// checkListed is for content that the parent tree gives to an element. It notes what no element
// lists. The last frame is that of the innermost element.
func (r *contentMarkingReader) checkListed(pageNum int, stack []mcFrame) {
	if r.listing == nil {
		return
	}
	state, why := r.listing.lists(pageNum, stack)
	if state == Present {
		return
	}
	_, _, owner, _, _ := stackOwners(stack)
	if !owner.numbered {
		r.addUntaggedGap(pageNum, cmp.Or(why, WhyUnlistedObject), 0)
		return
	}
	leaf := markedLeaf{pageNum, owner.stream, owner.number}
	if before, ok := r.out.unlisted[leaf]; !ok || before != "" {
		r.out.unlisted[leaf] = why
	}
}

func (r *contentMarkingReader) checkLeaf(pageNum int, formRef *pdf.Ref, formOrd int, kind ContentLeafKind, stack []mcFrame) {
	hasArt, hasTag, _, hasUnknownTag, unknownWhy := stackOwners(stack)
	if hasArt || hasTag {
		r.out.LeavesPassed++
		if !hasArt {
			r.checkListed(pageNum, stack)
		}
		return
	}
	if hasUnknownTag {
		r.addUntaggedGap(pageNum, cmp.Or(unknownWhy, WhyUnreadable), 0)
		return
	}
	r.out.LeavesFailed++
	var fref pdf.Ref
	if formRef != nil {
		fref = *formRef
	}
	key := untaggedGroupKey{page: pageNum, formRef: fref, kind: kind}
	if idx, ok := r.untaggedIdx[key]; ok {
		r.out.Untagged[idx].Count++
		return
	}
	if len(r.out.Untagged) >= maxMarkingGroups {
		if r.pageDroppedUntagged == nil {
			r.pageDroppedUntagged = map[untaggedGroupKey]struct{}{}
		}
		if _, seen := r.pageDroppedUntagged[key]; !seen {
			if len(r.pageDroppedUntagged) < maxMarkingGroups {
				r.pageDroppedUntagged[key] = struct{}{}
			}
			r.out.UntaggedDropped++
		}
		return
	}
	r.untaggedIdx[key] = len(r.out.Untagged)
	r.out.Untagged = append(r.out.Untagged, UntaggedContent{
		Page:        pageNum,
		FormRef:     cloneMarkingRef(formRef),
		FormOrdinal: formOrd,
		Kind:        kind,
		Count:       1,
	})
}

func (r *contentMarkingReader) checkMarkedStart(pageNum int, formRef *pdf.Ref, formOrd int, stack []mcFrame) {
	top := &stack[len(stack)-1]
	hasArt, hasTag, owner, hasUnknownTag, unknownWhy := stackOwners(stack)

	// Rule 01-003: tagged-content-not-artifact (only evaluated for Artifact markers).
	if top.isArtifact {
		switch {
		case hasTag:
			selfAssoc := top.assoc == Present
			var ownerElem *pdf.Ref
			var ownerMCID *int
			if owner != nil {
				ownerElem = cloneMarkingRef(owner.elemRef)
				ownerMCID = cloneIntPtr(owner.mcid)
			}
			r.recordArtifactInTagged(ArtifactInTagged{
				Page:           pageNum,
				FormRef:        cloneMarkingRef(formRef),
				FormOrdinal:    formOrd,
				OwnerElemRef:   ownerElem,
				OwnerMCID:      ownerMCID,
				InForm:         formRef != nil,
				SelfAssociated: selfAssoc,
			})
		case hasUnknownTag:
			r.addArtifactGap(pageNum, cmp.Or(unknownWhy, WhyUnreadable), 0)
		default:
			r.out.ArtifactsPassed++
		}
	}

	// Rule 01-004: artifact-content-not-tagged (only evaluated for tagged/unknown markers).
	switch top.assoc {
	case Present:
		if hasArt {
			r.recordTaggedInArtifact(TaggedInArtifact{
				Page:         pageNum,
				FormRef:      cloneMarkingRef(formRef),
				FormOrdinal:  formOrd,
				ElemRef:      cloneMarkingRef(top.elemRef),
				MCID:         cloneIntPtr(top.mcid),
				InForm:       formRef != nil,
				SelfArtifact: top.isArtifact,
			})
		} else {
			r.out.TaggedPassed++
		}
	case Unknown:
		r.addTaggedGap(pageNum, cmp.Or(top.assocWhy, WhyUnreadable), 0)
	}
}

func (r *contentMarkingReader) recordArtifactInTagged(item ArtifactInTagged) {
	r.out.ArtifactsFailed++
	var fref, oref pdf.Ref
	if item.FormRef != nil {
		fref = *item.FormRef
	}
	if item.OwnerElemRef != nil {
		oref = *item.OwnerElemRef
	}
	key := artifactInTaggedGroupKey{
		page:           item.Page,
		formRef:        fref,
		ownerElem:      oref,
		hasOwnerMCID:   item.OwnerMCID != nil,
		selfAssociated: item.SelfAssociated,
	}
	if item.OwnerMCID != nil {
		key.ownerMCID = *item.OwnerMCID
	}
	if idx, ok := r.artifactIdx[key]; ok {
		r.out.ArtifactsInTagged[idx].Count++
		return
	}
	if len(r.out.ArtifactsInTagged) >= maxMarkingGroups {
		if r.pageDroppedArtifact == nil {
			r.pageDroppedArtifact = map[artifactInTaggedGroupKey]struct{}{}
		}
		if _, seen := r.pageDroppedArtifact[key]; !seen {
			if len(r.pageDroppedArtifact) < maxMarkingGroups {
				r.pageDroppedArtifact[key] = struct{}{}
			}
			r.out.ArtifactsInTaggedDropped++
		}
		return
	}
	item.Count = 1
	r.artifactIdx[key] = len(r.out.ArtifactsInTagged)
	r.out.ArtifactsInTagged = append(r.out.ArtifactsInTagged, item)
}

func (r *contentMarkingReader) recordTaggedInArtifact(item TaggedInArtifact) {
	r.out.TaggedFailed++
	var fref, eref, xref pdf.Ref
	if item.FormRef != nil {
		fref = *item.FormRef
	}
	if item.ElemRef != nil {
		eref = *item.ElemRef
	}
	if item.XObjectRef != nil {
		xref = *item.XObjectRef
	}
	key := taggedInArtifactGroupKey{
		page:         item.Page,
		formRef:      fref,
		elemRef:      eref,
		hasMCID:      item.MCID != nil,
		xobjRef:      xref,
		isXObject:    item.IsXObject,
		selfArtifact: item.SelfArtifact,
	}
	if item.MCID != nil {
		key.mcid = *item.MCID
	}
	if idx, ok := r.taggedIdx[key]; ok {
		r.out.TaggedInArtifact[idx].Count++
		return
	}
	if len(r.out.TaggedInArtifact) >= maxMarkingGroups {
		if r.pageDroppedTagged == nil {
			r.pageDroppedTagged = map[taggedInArtifactGroupKey]struct{}{}
		}
		if _, seen := r.pageDroppedTagged[key]; !seen {
			if len(r.pageDroppedTagged) < maxMarkingGroups {
				r.pageDroppedTagged[key] = struct{}{}
			}
			r.out.TaggedInArtifactDropped++
		}
		return
	}
	item.Count = 1
	r.taggedIdx[key] = len(r.out.TaggedInArtifact)
	r.out.TaggedInArtifact = append(r.out.TaggedInArtifact, item)
}

// addGapAll is for content that was not read, so that it may also paint more forms.
func (r *contentMarkingReader) addGapAll(page int, why string, later int) {
	r.addMarkingGaps(page, why, later)
	r.out.forms.gap(page, why, later)
}

func (r *contentMarkingReader) addMarkingGaps(page int, why string, later int) {
	r.addUntaggedGap(page, why, later)
	r.addArtifactGap(page, why, later)
	r.addTaggedGap(page, why, later)
}

func (r *contentMarkingReader) addUntaggedGap(page int, why string, later int) {
	addMarkingGap(&r.out.UntaggedGaps, &r.out.UntaggedGapDrops, r.untaggedGapIdx, &r.pageDroppedUntaggedGaps, page, why, later)
}

func (r *contentMarkingReader) addArtifactGap(page int, why string, later int) {
	addMarkingGap(&r.out.ArtifactInTaggedGaps, &r.out.ArtifactInTaggedGapDrops, r.artifactGapIdx, &r.pageDroppedArtifactGaps, page, why, later)
}

func (r *contentMarkingReader) addTaggedGap(page int, why string, later int) {
	addMarkingGap(&r.out.TaggedInArtifactGaps, &r.out.TaggedInArtifactGapDrops, r.taggedGapIdx, &r.pageDroppedTaggedGaps, page, why, later)
}

func addMarkingGap(
	list *[]ContentMarkingGap,
	drops *int,
	idx map[markingGapKey]int,
	dropped *map[markingGapKey]struct{},
	page int,
	why string,
	later int,
) {
	if why == "" {
		why = WhyUnreadable
	}
	k := markingGapKey{page: page, why: why}
	if i, exists := idx[k]; exists {
		if later > (*list)[i].Later {
			(*list)[i].Later = later
		}
		return
	}
	if len(*list) >= maxMarkingGaps {
		if *dropped == nil {
			*dropped = map[markingGapKey]struct{}{}
		}
		if _, seen := (*dropped)[k]; !seen {
			if len(*dropped) < maxMarkingGroups {
				(*dropped)[k] = struct{}{}
			}
			*drops++
		}
		return
	}
	idx[k] = len(*list)
	*list = append(*list, ContentMarkingGap{Page: page, Why: why, Later: later})
}

func cloneMarkingRef(ref *pdf.Ref) *pdf.Ref {
	if ref == nil {
		return nil
	}
	cp := *ref
	return &cp
}

func cloneIntPtr(v *int) *int {
	if v == nil {
		return nil
	}
	cp := *v
	return &cp
}

// ObjectName formats a PDF indirect object reference when its generation is
// within the PDF 1.7 limit (ISO 32000-1, Annex C). Otherwise it returns "".
func ObjectName(ref *pdf.Ref) string {
	if ref == nil || ref.Object < 1 || ref.Generation < 0 || ref.Generation > maxGeneration {
		return ""
	}
	return fmt.Sprintf("%d %d R", ref.Object, ref.Generation)
}

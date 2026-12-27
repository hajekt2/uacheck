package facts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/rule"
)

var (
	_ rule.Target = (*FormXObject)(nil)
	_ rule.Target = ReferenceXObjectGap{}
)

const (
	// maxRefXObjectNodes bounds the total objects, dictionary entries, and array
	// elements visited while scanning reachable Form XObjects in one document.
	// Sized for large documents (for example 10,000 pages with annotations) while
	// still bounding worst-case cyclic graphs well under a second.
	maxRefXObjectNodes = 2_000_000
	// maxRefXObjectDepth bounds recursive nesting across Resources, Form XObjects,
	// Patterns, Type 3 Fonts, ExtGStates, Parent chains, AcroForm Fields, 3D/media
	// structures, and Names trees.
	maxRefXObjectDepth = 64

	// Reference XObject-specific gap reasons (kebab-case), complementing tree.go reasons.
	WhyRefXObjectPageTreeIncomplete = "page-tree-incomplete"
	WhyRefXObjectParentCycle        = "parent-cycle"
	WhyRefXObjectSubtypeMissing     = "xobject-subtype-missing"
	WhyRefXObjectPatternTypeInvalid = "pattern-type-invalid"
	WhyRefXObjectFontSubtypeMissing = "font-subtype-missing"
	WhyRefXObjectSMaskMissingG      = "smask-group-missing"
)

// RefXObjectRefState describes the state of the Ref entry on a Form XObject
// stream dictionary (ISO 32000-1:2008, 8.10.2 Table 95 and 8.10.4).
type RefXObjectRefState int

const (
	RefXObjectRefUnknown RefXObjectRefState = iota
	RefXObjectRefAbsent
	RefXObjectRefNull
	RefXObjectRefPresent
)

// FormXObjectOrigin names the document container from which a Form XObject was
// first reached.
type FormXObjectOrigin string

const (
	FormOriginPageXObject      FormXObjectOrigin = "page-xobject"
	FormOriginFormXObject      FormXObjectOrigin = "nested-form-xobject"
	FormOriginAnnotationAP     FormXObjectOrigin = "annotation-appearance"
	FormOriginAnnotationMK     FormXObjectOrigin = "annotation-icon"
	FormOriginAnnotationRO     FormXObjectOrigin = "annotation-redaction-overlay"
	FormOrigin3DViewOverlay    FormXObjectOrigin = "3d-view-overlay"
	FormOriginMediaClipData    FormXObjectOrigin = "media-clip-data"
	FormOriginPatternXObject   FormXObjectOrigin = "tiling-pattern-xobject"
	FormOriginType3FontXObject FormXObjectOrigin = "type3-font-xobject"
	FormOriginSoftMask         FormXObjectOrigin = "soft-mask-group"
	FormOriginAcroFormDR       FormXObjectOrigin = "acroform-default-resources"
	FormOriginAcroFormFieldAP  FormXObjectOrigin = "acroform-field-appearance"
	FormOriginAcroFormFieldMK  FormXObjectOrigin = "acroform-field-icon"
	FormOriginNamesAP          FormXObjectOrigin = "names-appearance"
	FormOriginNamesTemplate    FormXObjectOrigin = "names-template"
)

// FormXObject is one distinct reachable Form XObject stream dictionary.
// It implements rule.Target. External file paths or IDs inside Ref are never
// read or retained.
type FormXObject struct {
	// Page is the 1-based first page where this Form XObject is reachable, or 0
	// if it is only reachable from off-page document-level containers.
	Page int
	// Origin describes how this Form XObject was first reached.
	Origin FormXObjectOrigin
	// RefState is the resolved state of the Ref entry on this Form XObject.
	RefState RefXObjectRefState
	// RefValueKind is the resolved PDF value kind when RefState == RefXObjectRefPresent
	// (for example "dictionary", or another kind when malformed).
	RefValueKind string
	// RefWhy is the kebab-case reason when RefState == RefXObjectRefUnknown.
	RefWhy string

	ref       *pdf.Ref
	idContent string
	idN       int
	idMayMove bool
}

type depthOwner struct {
	memo *visitMemo
	ref  pdf.Ref
}

// ReferenceXObjectGap records an uncertainty encountered while traversing
// reachable resource or appearance containers that could hide Form XObjects or
// obscure their Ref entries. It implements rule.Target.
type ReferenceXObjectGap struct {
	// Page is the 1-based page where the problem was encountered, or 0 for
	// document-level problems.
	Page int
	// Entry names the PDF dictionary entry or container involved (such as
	// "Catalog", "Pages", "Page", "Parent", "Resources", "XObject", "Subtype",
	// "Annots", "AP", "MK", "RO", "3DD", "3DV", "3DView", "VA", "A", "AA",
	// "Rendition", "Renditions", "MediaClip", "Pattern", "Font", "ExtGState",
	// "SMask", "AcroForm", "Names", "Templates").
	Entry string
	// Why is a kebab-case reason code.
	Why string
	// ValueKind is the unexpected PDF value kind when Why == WhyWrongType.
	ValueKind string

	ref         *pdf.Ref
	idContent   string
	idN         int
	depthOwners []depthOwner
}

// ReferenceXObjects holds every distinct reachable Form XObject and any
// traversal uncertainties discovered by inspecting stream and resource
// dictionaries without decoding stream payloads.
type ReferenceXObjects struct {
	Forms     []*FormXObject
	Gaps      []ReferenceXObjectGap
	Truncated bool

	clips []*MediaClip // for MediaClips, which follow the same containers
}

type refXObjectLimits struct {
	maxNodes int
	maxDepth int
}

func defaultRefXObjectLimits() refXObjectLimits {
	return refXObjectLimits{
		maxNodes: maxRefXObjectNodes,
		maxDepth: maxRefXObjectDepth,
	}
}

// walkDepth tracks whether a recursive traversal hit maxDepth inside its
// reachable subtree (blocking full completion) and whether a direct (non-indirect)
// descendant hit maxDepth before crossing an indirect object boundary (blocking
// withdrawal of depth-limit gaps owned by the enclosing indirect object).
type walkDepth struct {
	subtree bool
	direct  bool
}

func (d *walkDepth) add(c walkDepth) {
	if c.subtree {
		d.subtree = true
	}
	if c.direct {
		d.direct = true
	}
}

// visitMemo deduplicates indirect container visits without depth-poisoning.
//
// Once an indirect container finishes without hitting maxDepth anywhere in its
// reachable subtree (or truncation), completed[ref] is marked true so any later
// visit at any depth skips in O(1).
//
// Independently, directExpanded[ref] is marked true once the container finishes
// its own direct subtree (every direct descendant up to the next indirect object
// boundary) without hitting maxDepth or truncation. Any indirect child that hits
// maxDepth records its own gap under its own ref, so directExpanded[ref] safely
// withdraws stale depth-limit gaps owned by ref even when ref belongs to a
// reference cycle.
//
// While active on the recursion stack or after a depth-limited visit,
// bestDepth[ref] records the shallowest depth entered so far: revisiting an
// active ancestor or revisiting at depth >= bestDepth[ref] returns immediately
// in O(1) with subtree=true (preserving shallower re-entry if another branch on
// the ancestor was cut off), while a later visit at depth < bestDepth[ref]
// re-explores at the shallower depth.
type visitMemo struct {
	completed      map[pdf.Ref]bool
	directExpanded map[pdf.Ref]bool
	active         map[pdf.Ref]bool
	bestDepth      map[pdf.Ref]int
}

func newVisitMemo() visitMemo {
	return visitMemo{
		completed:      map[pdf.Ref]bool{},
		directExpanded: map[pdf.Ref]bool{},
		active:         map[pdf.Ref]bool{},
		bestDepth:      map[pdf.Ref]int{},
	}
}

func (m *visitMemo) enter(ref *pdf.Ref, depth int) (proceed bool, skipped walkDepth) {
	if ref == nil {
		return true, walkDepth{}
	}
	if m.completed[*ref] {
		return false, walkDepth{}
	}
	if m.active[*ref] {
		return false, walkDepth{subtree: true}
	}
	if prev, ok := m.bestDepth[*ref]; ok && depth >= prev {
		return false, walkDepth{subtree: true}
	}
	m.bestDepth[*ref] = depth
	m.active[*ref] = true
	return true, walkDepth{}
}

func (m *visitMemo) finish(ref *pdf.Ref, res walkDepth, stoppedOrTruncated bool) {
	if ref == nil {
		return
	}
	delete(m.active, *ref)
	if stoppedOrTruncated {
		return
	}
	if !res.direct {
		m.directExpanded[*ref] = true
	}
	if !res.subtree {
		m.completed[*ref] = true
	}
}

// ReferenceXObjects inspects all reachable Form XObject stream dictionaries and
// caches the result on the document. Stream payloads are never decoded. A
// canceled or timed-out call returns that error and caches nothing so a later
// call with a live context succeeds cleanly.
func (d *Document) ReferenceXObjects(ctx context.Context) (*ReferenceXObjects, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if d == nil {
		res := &ReferenceXObjects{
			Gaps: []ReferenceXObjectGap{{
				Entry:     "Catalog",
				Why:       WhyMissing,
				idContent: "document:Catalog:object-missing",
				idN:       1,
			}},
		}
		return res, nil
	}
	if d.refXObjects != nil {
		return d.refXObjects, nil
	}
	res, err := readReferenceXObjects(ctx, d, defaultRefXObjectLimits())
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d.refXObjects = res
	return res, nil
}

type refXObjectReader struct {
	ctx    context.Context
	doc    *pdf.Document
	src    *source
	limits refXObjectLimits

	nodes               int
	truncated           bool
	rootPagesRef        *pdf.Ref
	expectedParent      map[pdf.Ref]pdf.Ref
	parentTreeDisagrees bool

	out          *ReferenceXObjects
	seenGaps     map[refXObjectGapKey]bool
	activeOwners []depthOwner

	inheritedListingRes  map[pdf.Ref]bool
	inheritedDeclaredRes map[pdf.Ref]bool
	recordedForms        map[pdf.Ref]bool
	visitedFormRes       visitMemo
	visitedResources     visitMemo
	visitedXObjDicts     visitMemo
	visitedPatDicts      visitMemo
	visitedFontDicts     visitMemo
	visitedGSDicts       visitMemo
	visitedPatterns      visitMemo
	visitedFonts         visitMemo
	visitedGS            visitMemo
	visitedSMasks        visitMemo
	visitedAnnots        visitMemo
	visitedFields        visitMemo
	visitedAPs           visitMemo
	visitedAPSubs        visitMemo
	visitedMKs           visitMemo
	visited3DD           visitMemo
	visited3DViews       visitMemo
	visitedAA            visitMemo
	visitedPresSteps     visitMemo
	visitedActions       visitMemo
	visitedRenditions    visitMemo
	visitedMediaClips    visitMemo
	visitedAPNameNodes   visitMemo
	visitedTplNameNodes  visitMemo
	visitedRendNameNodes visitMemo
	visitedTemplates     visitMemo

	clips mediaClipReader
}

type refXObjectGapKey struct {
	page      int
	entry     string
	why       string
	valueKind string
	hasRef    bool
	ref       pdf.Ref
	ownerMemo *visitMemo
}

type refEntryState int

const (
	refEntryUnknown refEntryState = iota
	refEntryAbsent
	refEntryNull
	refEntryPresent
)

type refLookup struct {
	state     refEntryState
	val       value
	why       string
	valueKind string
	ref       *pdf.Ref
}

func readReferenceXObjects(ctx context.Context, d *Document, lim refXObjectLimits) (*ReferenceXObjects, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if d == nil || d.PDF == nil || d.PDF.CatalogRef == nil {
		out := &ReferenceXObjects{}
		out.Gaps = append(out.Gaps, ReferenceXObjectGap{
			Entry:     "Catalog",
			Why:       WhyMissing,
			idContent: "document:Catalog:object-missing",
			idN:       1,
		})
		return out, nil
	}
	r := &refXObjectReader{
		ctx:                  ctx,
		doc:                  d.PDF,
		src:                  &source{ctx: ctx, doc: d.PDF},
		limits:               lim,
		expectedParent:       map[pdf.Ref]pdf.Ref{},
		out:                  &ReferenceXObjects{},
		seenGaps:             map[refXObjectGapKey]bool{},
		inheritedListingRes:  map[pdf.Ref]bool{},
		inheritedDeclaredRes: map[pdf.Ref]bool{},
		recordedForms:        map[pdf.Ref]bool{},
		visitedFormRes:       newVisitMemo(),
		visitedResources:     newVisitMemo(),
		visitedXObjDicts:     newVisitMemo(),
		visitedPatDicts:      newVisitMemo(),
		visitedFontDicts:     newVisitMemo(),
		visitedGSDicts:       newVisitMemo(),
		visitedPatterns:      newVisitMemo(),
		visitedFonts:         newVisitMemo(),
		visitedGS:            newVisitMemo(),
		visitedSMasks:        newVisitMemo(),
		visitedAnnots:        newVisitMemo(),
		visitedFields:        newVisitMemo(),
		visitedAPs:           newVisitMemo(),
		visitedAPSubs:        newVisitMemo(),
		visitedMKs:           newVisitMemo(),
		visited3DD:           newVisitMemo(),
		visited3DViews:       newVisitMemo(),
		visitedAA:            newVisitMemo(),
		visitedPresSteps:     newVisitMemo(),
		visitedActions:       newVisitMemo(),
		visitedRenditions:    newVisitMemo(),
		visitedMediaClips:    newVisitMemo(),
		visitedAPNameNodes:   newVisitMemo(),
		visitedTplNameNodes:  newVisitMemo(),
		visitedRendNameNodes: newVisitMemo(),
		visitedTemplates:     newVisitMemo(),
		clips:                newMediaClipReader(),
	}

	catalog, why := r.resolveValue(reference(*d.PDF.CatalogRef), "dictionary")
	if err := r.stopped(); err != nil {
		return nil, err
	}
	if why != "" || catalog.Kind != "dictionary" {
		if why == "" {
			why = WhyMissing
		}
		r.addGap(0, "Catalog", why, catalog.Kind, cloneRef(catalog.ref), "catalog")
		r.finalizeIdentities()
		return r.out, nil
	}

	catDict := r.src.newDict(catalog)
	r.checkPageTree(catDict, cloneRef(catalog.ref))
	if err := r.stopped(); err != nil {
		return nil, err
	}

	// Walk pages in document order first so every Form XObject reachable from a
	// page records the first page on which it appears.
	for i, page := range d.PDF.Pages {
		if err := r.stopped(); err != nil {
			return nil, err
		}
		if r.truncated {
			break
		}
		r.walkPage(i+1, page.ObjectRef)
	}
	if err := r.stopped(); err != nil {
		return nil, err
	}

	// Walk document-level off-page containers last so objects also reachable on a
	// page already carry their first page number.
	if !r.truncated {
		r.walkAcroForm(catDict, cloneRef(catalog.ref))
	}
	if err := r.stopped(); err != nil {
		return nil, err
	}
	if !r.truncated {
		r.walkNames(catDict, cloneRef(catalog.ref))
	}
	if err := r.stopped(); err != nil {
		return nil, err
	}
	if !r.truncated {
		r.walkCatalogOpenAction(catDict, cloneRef(catalog.ref))
	}
	if err := r.stopped(); err != nil {
		return nil, err
	}
	if !r.truncated {
		r.walkAdditionalActions(0, catDict, cloneRef(catalog.ref), derivePath("catalog", "aa", ""), 0)
	}
	if err := r.stopped(); err != nil {
		return nil, err
	}
	if !r.truncated {
		r.walkOutlines(catDict, cloneRef(catalog.ref))
	}
	if err := r.stopped(); err != nil {
		return nil, err
	}

	if r.truncated {
		r.addGap(0, "Document", WhyNodeLimit, "", nil, "node-limit")
	}
	r.out.Truncated = r.truncated
	r.finalizeIdentities()
	return r.out, nil
}

func (r *refXObjectReader) stopped() error {
	if err := r.src.stopped(); err != nil {
		return err
	}
	return r.ctx.Err()
}

func (r *refXObjectReader) step() string {
	if r.truncated {
		return WhyNodeLimit
	}
	r.nodes++
	if r.limits.maxNodes >= 0 && r.nodes > r.limits.maxNodes {
		r.truncated = true
		return WhyNodeLimit
	}
	return ""
}

func (r *refXObjectReader) pushOwner(memo *visitMemo, ref *pdf.Ref) func() {
	if ref == nil {
		return func() {}
	}
	r.activeOwners = append(r.activeOwners, depthOwner{memo: memo, ref: *ref})
	return func() {
		r.activeOwners = r.activeOwners[:len(r.activeOwners)-1]
	}
}

func (r *refXObjectReader) resolveValue(raw pdf.SyntaxValue, kinds ...string) (value, string) {
	if reason := r.step(); reason != "" {
		return value{}, reason
	}
	v, why := r.src.follow(raw, r.step)
	if why != "" {
		return v, why
	}
	if v.Kind == "" {
		return v, ""
	}
	if len(kinds) > 0 && !slices.Contains(kinds, v.Kind) {
		return v, WhyWrongType
	}
	return v, ""
}

func (r *refXObjectReader) lookup(d dict, key string, wantKinds ...string) refLookup {
	if reason := r.step(); reason != "" {
		return refLookup{state: refEntryUnknown, why: reason}
	}
	if d.duplicates[key] {
		return refLookup{state: refEntryUnknown, why: WhyDuplicateKey}
	}
	raw, exists := d.entries[key]
	if !exists || raw.Kind == "" {
		return refLookup{state: refEntryAbsent}
	}
	v, why := r.src.follow(raw, r.step)
	ref := cloneRef(v.ref)
	if why != "" {
		return refLookup{state: refEntryUnknown, why: why, ref: ref}
	}
	if v.Kind == "" {
		return refLookup{state: refEntryNull, ref: ref}
	}
	if len(wantKinds) > 0 && !slices.Contains(wantKinds, v.Kind) {
		return refLookup{state: refEntryUnknown, why: WhyWrongType, valueKind: v.Kind, ref: ref}
	}
	return refLookup{state: refEntryPresent, val: v, valueKind: v.Kind, ref: ref}
}

// derivePath folds a parent path token, structural tag, and optional resource
// or trigger name into a fixed-size 32-character hex token. Hashing once per
// hop prevents O(depth * len(name)) copying on long PDF resource names while
// remaining deterministic across object renumbering.
func derivePath(parent, tag, name string) string {
	h := sha256.New()
	h.Write([]byte(parent))
	h.Write([]byte{0})
	h.Write([]byte(tag))
	if name != "" {
		h.Write([]byte{0})
		h.Write([]byte(name))
	}
	var sum [sha256.Size]byte
	h.Sum(sum[:0])
	return hex.EncodeToString(sum[:16])
}

func (r *refXObjectReader) finishWalk(memo *visitMemo, ref *pdf.Ref, res walkDepth) walkDepth {
	memo.finish(ref, res, r.truncated || r.stopped() != nil)
	if ref != nil {
		res.direct = false
	}
	return res
}

func (r *refXObjectReader) hitDepthLimit(page int, entry string, selfMemo *visitMemo, selfRef *pdf.Ref, pathHint string) walkDepth {
	r.addDepthGap(page, entry, selfMemo, selfRef, pathHint)
	return walkDepth{subtree: true, direct: selfRef == nil}
}

func (r *refXObjectReader) addGap(page int, entry, why, valueKind string, ref *pdf.Ref, pathHint string) {
	r.addGapWithOwners(page, entry, why, valueKind, ref, pathHint, nil)
}

// addDepthGap records a depth-limit gap owned either by the cut-off indirect
// object itself (selfMemo, selfRef) or, when the cut-off object is direct
// (selfRef == nil), by its innermost enclosing indirect container. If that
// owner later completes its own direct subtree cleanly at a shallower depth,
// the stale depth-limit gap is withdrawn.
func (r *refXObjectReader) addDepthGap(page int, entry string, selfMemo *visitMemo, selfRef *pdf.Ref, pathHint string) {
	var owners []depthOwner
	gapRef := cloneRef(selfRef)
	if selfMemo != nil && selfRef != nil {
		owners = []depthOwner{{memo: selfMemo, ref: *selfRef}}
	} else if len(r.activeOwners) > 0 {
		last := r.activeOwners[len(r.activeOwners)-1]
		owners = []depthOwner{last}
		if gapRef == nil {
			refCopy := last.ref
			gapRef = &refCopy
		}
	}
	r.addGapWithOwners(page, entry, WhyDepthLimit, "", gapRef, pathHint, owners)
}

func (r *refXObjectReader) addGapWithOwners(page int, entry, why, valueKind string, ref *pdf.Ref, pathHint string, owners []depthOwner) {
	if why == "" {
		return
	}
	if why == WhyNodeLimit {
		r.truncated = true
		page, entry, valueKind, ref, pathHint, owners = 0, "Document", WhyNodeLimit, nil, "node-limit", nil
	}
	key := refXObjectGapKey{page: page, entry: entry, why: why, valueKind: valueKind}
	if ref != nil {
		key.hasRef, key.ref = true, *ref
	}
	if len(owners) > 0 {
		key.ownerMemo = owners[0].memo
	}
	if r.seenGaps[key] {
		return
	}
	r.seenGaps[key] = true
	scope := "document"
	if page > 0 {
		scope = "page:" + strconv.Itoa(page)
	}
	content := scope + ":" + entry + ":" + why
	if pathHint != "" {
		sum := sha256.Sum256([]byte(pathHint))
		content += ":" + hex.EncodeToString(sum[:8])
	}
	r.out.Gaps = append(r.out.Gaps, ReferenceXObjectGap{
		Page:        page,
		Entry:       entry,
		Why:         why,
		ValueKind:   valueKind,
		ref:         cloneRef(ref),
		idContent:   content,
		depthOwners: owners,
	})
}

func (r *refXObjectReader) checkPageTree(catDict dict, catalogRef *pdf.Ref) {
	pagesEntry := r.lookup(catDict, "Pages", "dictionary")
	if r.stopped() != nil {
		return
	}
	switch pagesEntry.state {
	case refEntryAbsent, refEntryNull:
		r.addGap(0, "Pages", WhyRefXObjectPageTreeIncomplete, "", firstNonNilRef(pagesEntry.ref, catalogRef), "catalog-pages-missing")
		return
	case refEntryUnknown:
		r.addGap(0, "Pages", pagesEntry.why, pagesEntry.valueKind, firstNonNilRef(pagesEntry.ref, catalogRef), "catalog-pages")
		return
	}
	r.rootPagesRef = cloneRef(pagesEntry.ref)

	rootDict := r.src.newDict(pagesEntry.val)
	countEntry := r.lookup(rootDict, "Count", "integer")
	if r.stopped() != nil {
		return
	}
	incomplete := r.doc.PageCountMismatch
	switch countEntry.state {
	case refEntryAbsent, refEntryNull:
		incomplete = true
	case refEntryUnknown:
		r.addGap(0, "Pages", countEntry.why, countEntry.valueKind, firstNonNilRef(countEntry.ref, r.rootPagesRef), "pages-root-count")
	case refEntryPresent:
		if countEntry.val.Integer == nil || *countEntry.val.Integer != int64(len(r.doc.Pages)) {
			incomplete = true
		}
	}

	// ISO 32000-1 Table 29: the root node of the page tree shall omit /Parent.
	rootParent := r.lookup(rootDict, "Parent")
	if r.stopped() != nil {
		return
	}
	switch rootParent.state {
	case refEntryUnknown:
		r.parentTreeDisagrees = true
		r.addGap(0, "Pages", rootParent.why, rootParent.valueKind, firstNonNilRef(rootParent.ref, r.rootPagesRef), "pages-root-parent")
	case refEntryPresent:
		r.parentTreeDisagrees = true
		r.addGap(0, "Pages", WhyRefXObjectPageTreeIncomplete, "", firstNonNilRef(r.rootPagesRef, rootParent.ref), "pages-root-has-parent")
	}

	knownNodes := make(map[pdf.Ref]bool, len(r.doc.Pages)+len(r.doc.PageNodes))
	for _, p := range r.doc.Pages {
		knownNodes[p.ObjectRef] = true
	}
	for _, nodeRef := range r.doc.PageNodes {
		knownNodes[nodeRef] = true
	}
	if r.rootPagesRef != nil && !knownNodes[*r.rootPagesRef] {
		incomplete = true
	}

	type resolvedNode struct {
		ref  pdf.Ref
		dict dict
	}
	resolvedNodes := make([]resolvedNode, 0, len(r.doc.PageNodes))

	for _, nodeRef := range r.doc.PageNodes {
		if r.stopped() != nil || r.truncated {
			return
		}
		node, why := r.resolveValue(reference(nodeRef), "dictionary")
		if r.stopped() != nil {
			return
		}
		if why != "" || node.Kind != "dictionary" {
			if why == "" {
				why = WhyRefXObjectPageTreeIncomplete
			}
			r.addGap(0, "Pages", why, node.Kind, cloneRef(&nodeRef), "pages-node")
			continue
		}
		nd := r.src.newDict(node)
		resolvedNodes = append(resolvedNodes, resolvedNode{ref: nodeRef, dict: nd})
		for _, key := range []string{"Type", "Count", "Kids", "Parent"} {
			if nd.duplicates[key] {
				r.parentTreeDisagrees = true
				r.addGap(0, "Pages", WhyDuplicateKey, "", cloneRef(&nodeRef), "pages-node-dup-"+key)
			}
		}
		if c := r.lookup(nd, "Count", "integer"); c.state == refEntryUnknown {
			r.addGap(0, "Pages", c.why, c.valueKind, firstNonNilRef(c.ref, &nodeRef), "pages-node-count")
		}
		k := r.lookup(nd, "Kids", "array")
		if r.stopped() != nil {
			return
		}
		switch k.state {
		case refEntryAbsent, refEntryNull:
			incomplete = true
		case refEntryUnknown:
			r.addGap(0, "Pages", k.why, k.valueKind, firstNonNilRef(k.ref, &nodeRef), "pages-node-kids")
		case refEntryPresent:
			for kidIdx, kid := range k.val.Array {
				if r.stopped() != nil || r.truncated {
					return
				}
				kidVal, kidWhy := r.resolveValue(kid, "dictionary")
				if r.stopped() != nil {
					return
				}
				if kidWhy != "" {
					r.addGap(0, "Pages", kidWhy, kidVal.Kind, firstNonNilRef(kidVal.ref, &nodeRef), fmt.Sprintf("pages-node-kid-%d", kidIdx))
					continue
				}
				if kidVal.Kind != "dictionary" || kidVal.ref == nil || !knownNodes[*kidVal.ref] {
					r.addGap(0, "Pages", WhyRefXObjectPageTreeIncomplete, kidVal.Kind, firstNonNilRef(kidVal.ref, &nodeRef), fmt.Sprintf("pages-node-kid-unvisited-%d", kidIdx))
					continue
				}
				if _, dup := r.expectedParent[*kidVal.ref]; dup {
					r.parentTreeDisagrees = true
					r.addGap(0, "Pages", WhyRefXObjectPageTreeIncomplete, "", cloneRef(kidVal.ref), fmt.Sprintf("pages-node-kid-dup-%d", kidIdx))
					continue
				}
				r.expectedParent[*kidVal.ref] = nodeRef
			}
		}
	}

	// Verify every intermediate /Pages node's /Parent matches the exact indirect
	// listing node recorded in expectedParent (ISO 32000-1 Table 29).
	for _, rn := range resolvedNodes {
		if r.stopped() != nil || r.truncated {
			return
		}
		if r.rootPagesRef != nil && rn.ref == *r.rootPagesRef {
			continue
		}
		wantParent, listed := r.expectedParent[rn.ref]
		if !listed {
			r.parentTreeDisagrees = true
			r.addGap(0, "Pages", WhyRefXObjectPageTreeIncomplete, "", cloneRef(&rn.ref), "pages-node-unlisted")
			continue
		}
		p := r.lookup(rn.dict, "Parent", "dictionary")
		if r.stopped() != nil {
			return
		}
		switch p.state {
		case refEntryAbsent, refEntryNull:
			r.parentTreeDisagrees = true
			r.addGap(0, "Pages", WhyRefXObjectPageTreeIncomplete, "", cloneRef(&rn.ref), "pages-node-parent-missing")
		case refEntryUnknown:
			r.parentTreeDisagrees = true
			r.addGap(0, "Pages", p.why, p.valueKind, firstNonNilRef(p.ref, &rn.ref), "pages-node-parent")
		case refEntryPresent:
			if p.ref == nil || *p.ref != wantParent {
				r.parentTreeDisagrees = true
				r.addGap(0, "Pages", WhyRefXObjectPageTreeIncomplete, "", firstNonNilRef(p.ref, &rn.ref), "pages-node-parent-mismatch")
			}
		}
	}

	if incomplete {
		r.addGap(0, "Pages", WhyRefXObjectPageTreeIncomplete, "", r.rootPagesRef, "pages-count-mismatch")
	}
}

func (r *refXObjectReader) walkPage(pageNum int, pageRef pdf.Ref) {
	pageVal, why := r.resolveValue(reference(pageRef), "dictionary")
	if r.stopped() != nil {
		return
	}
	if why != "" || pageVal.Kind != "dictionary" {
		if why == "" {
			why = WhyMissing
		}
		r.addGap(pageNum, "Page", why, pageVal.Kind, cloneRef(&pageRef), "page")
		return
	}
	pageDict := r.src.newDict(pageVal)

	// Verify the page-tree leaf declares a single /Type /Page and carries no /Kids
	// subtree (a duplicate /Type such as /Type /Pages /Type /Page can otherwise
	// hide an unvisited /Kids subtree from doc.Pages).
	typeEntry := r.lookup(pageDict, "Type", "name")
	if r.stopped() != nil {
		return
	}
	switch typeEntry.state {
	case refEntryAbsent, refEntryNull:
		r.addGap(pageNum, "Page", WhyRefXObjectPageTreeIncomplete, "", cloneRef(&pageRef), "page-type-missing")
	case refEntryUnknown:
		r.addGap(pageNum, "Page", typeEntry.why, typeEntry.valueKind, firstNonNilRef(typeEntry.ref, &pageRef), "page-type")
	case refEntryPresent:
		if typeEntry.val.Name != "Page" {
			r.addGap(pageNum, "Page", WhyRefXObjectPageTreeIncomplete, "", firstNonNilRef(typeEntry.ref, &pageRef), "page-type-invalid")
		}
	}
	if r.stopped() != nil || r.truncated {
		return
	}

	kidsEntry := r.lookup(pageDict, "Kids")
	if r.stopped() != nil {
		return
	}
	switch kidsEntry.state {
	case refEntryUnknown:
		r.addGap(pageNum, "Page", kidsEntry.why, kidsEntry.valueKind, firstNonNilRef(kidsEntry.ref, &pageRef), "page-kids")
	case refEntryPresent:
		r.addGap(pageNum, "Page", WhyRefXObjectPageTreeIncomplete, "", firstNonNilRef(kidsEntry.ref, &pageRef), "page-has-kids")
	}
	if r.stopped() != nil || r.truncated {
		return
	}

	// Verify the page's /Parent matches the exact indirect /Pages node that listed
	// it in /Kids (ISO 32000-1 Table 30).
	parentDisagrees := false
	wantParent, hasExpected := r.expectedParent[pageRef]
	parentEntry := r.lookup(pageDict, "Parent", "dictionary")
	if r.stopped() != nil {
		return
	}
	switch parentEntry.state {
	case refEntryAbsent, refEntryNull:
		parentDisagrees = true
		r.addGap(pageNum, "Parent", WhyRefXObjectPageTreeIncomplete, "", cloneRef(&pageRef), "page-parent-missing")
	case refEntryUnknown:
		parentDisagrees = true
		r.addGap(pageNum, "Parent", parentEntry.why, parentEntry.valueKind, firstNonNilRef(parentEntry.ref, &pageRef), "page-parent")
	case refEntryPresent:
		if parentEntry.ref == nil || !hasExpected || *parentEntry.ref != wantParent {
			parentDisagrees = true
			if parentEntry.ref == nil || (hasExpected && *parentEntry.ref != wantParent) {
				r.addGap(pageNum, "Parent", WhyRefXObjectPageTreeIncomplete, "", firstNonNilRef(parentEntry.ref, &pageRef), "page-parent-mismatch")
			}
		}
	}
	if r.stopped() != nil || r.truncated {
		return
	}

	resEntry := r.lookup(pageDict, "Resources", "dictionary")
	if r.stopped() != nil {
		return
	}
	switch resEntry.state {
	case refEntryPresent:
		r.walkResources(pageNum, resEntry.val, FormOriginPageXObject, "page", 0)
	case refEntryUnknown:
		r.addGap(pageNum, "Resources", resEntry.why, resEntry.valueKind, firstNonNilRef(resEntry.ref, &pageRef), "page-resources")
	case refEntryAbsent, refEntryNull:
		r.walkInheritedResources(pageNum, pageDict, cloneRef(&pageRef), parentDisagrees || r.parentTreeDisagrees)
	}
	if r.stopped() != nil || r.truncated {
		return
	}

	annotsEntry := r.lookup(pageDict, "Annots", "array")
	if r.stopped() != nil {
		return
	}
	switch annotsEntry.state {
	case refEntryPresent:
		for idx, item := range annotsEntry.val.Array {
			if r.stopped() != nil || r.truncated {
				return
			}
			r.walkAnnotation(pageNum, item, false, idx, 0)
		}
	case refEntryUnknown:
		r.addGap(pageNum, "Annots", annotsEntry.why, annotsEntry.valueKind, firstNonNilRef(annotsEntry.ref, &pageRef), "page-annots")
	}
	if r.stopped() != nil || r.truncated {
		return
	}

	// Page additional-actions dictionary (ISO 32000-1 Table 195).
	r.walkAdditionalActions(pageNum, pageDict, cloneRef(&pageRef), derivePath("page", "aa", ""), 0)
	if r.stopped() != nil || r.truncated {
		return
	}

	// Page navigation nodes (ISO 32000-1 Tables 30 & 163).
	r.walkPresSteps(pageNum, pageDict, cloneRef(&pageRef), derivePath("page", "pressteps", ""), 0)
}

// walkInheritedResources resolves inherited /Resources along the listing
// ancestor chain (expectedParent) so a page whose /Parent disagrees with the
// listing /Pages node still inspects the listing node's /Resources and preserves
// any proven Reference XObject failure. When the page tree's /Parent pointers
// disagree with the listing chain, the declared /Parent chain is walked too so
// cycles or Reference XObjects reachable along either chain are never missed.
func (r *refXObjectReader) walkInheritedResources(pageNum int, pageDict dict, pageRef *pdf.Ref, walkDeclaredToo bool) {
	if pageRef != nil {
		r.walkListingInheritedResources(pageNum, *pageRef)
	}
	if r.stopped() != nil || r.truncated {
		return
	}
	if walkDeclaredToo || pageRef == nil {
		r.walkDeclaredInheritedResources(pageNum, pageDict, pageRef)
	}
}

func (r *refXObjectReader) walkListingInheritedResources(pageNum int, pageRef pdf.Ref) {
	chainSeen := map[pdf.Ref]bool{pageRef: true}
	var chainNodes []pdf.Ref
	markChain := func() {
		if r.truncated {
			return
		}
		for _, ref := range chainNodes {
			r.inheritedListingRes[ref] = true
		}
	}

	cur := pageRef
	for depth := 0; depth < r.limits.maxDepth; depth++ {
		if r.stopped() != nil || r.truncated {
			return
		}
		parentRef, ok := r.expectedParent[cur]
		if !ok {
			markChain()
			return
		}
		if chainSeen[parentRef] {
			r.addGap(pageNum, "Parent", WhyRefXObjectParentCycle, "", cloneRef(&parentRef), "listing-parent-cycle")
			markChain()
			return
		}
		if r.inheritedListingRes[parentRef] {
			markChain()
			return
		}
		chainSeen[parentRef] = true
		chainNodes = append(chainNodes, parentRef)

		parentVal, why := r.resolveValue(reference(parentRef), "dictionary")
		if r.stopped() != nil {
			return
		}
		if why != "" || parentVal.Kind != "dictionary" {
			if why == "" {
				why = WhyRefXObjectPageTreeIncomplete
			}
			r.addGap(pageNum, "Parent", why, parentVal.Kind, cloneRef(&parentRef), "listing-parent")
			markChain()
			return
		}
		parentDict := r.src.newDict(parentVal)
		resEntry := r.lookup(parentDict, "Resources", "dictionary")
		if r.stopped() != nil {
			return
		}
		switch resEntry.state {
		case refEntryPresent:
			r.walkResources(pageNum, resEntry.val, FormOriginPageXObject, "inherited", 0)
			markChain()
			return
		case refEntryUnknown:
			r.addGap(pageNum, "Resources", resEntry.why, resEntry.valueKind, firstNonNilRef(resEntry.ref, &parentRef), "inherited-resources")
			markChain()
			return
		case refEntryAbsent, refEntryNull:
			cur = parentRef
		}
	}
	r.addGap(pageNum, "Parent", WhyDepthLimit, "", cloneRef(&cur), "listing-parent-depth")
}

func (r *refXObjectReader) walkDeclaredInheritedResources(pageNum int, pageDict dict, pageRef *pdf.Ref) {
	chainSeen := map[pdf.Ref]bool{}
	if pageRef != nil {
		chainSeen[*pageRef] = true
	}
	var chainNodes []pdf.Ref
	markChain := func() {
		if r.truncated {
			return
		}
		for _, ref := range chainNodes {
			r.inheritedDeclaredRes[ref] = true
		}
	}

	curDict := pageDict
	curRef := pageRef
	for depth := 0; depth < r.limits.maxDepth; depth++ {
		if r.stopped() != nil || r.truncated {
			return
		}
		parentEntry := r.lookup(curDict, "Parent", "dictionary")
		if r.stopped() != nil {
			return
		}
		switch parentEntry.state {
		case refEntryAbsent, refEntryNull:
			markChain()
			return
		case refEntryUnknown:
			r.addGap(pageNum, "Parent", parentEntry.why, parentEntry.valueKind, firstNonNilRef(parentEntry.ref, curRef), "declared-parent")
			markChain()
			return
		}

		parentRef := parentEntry.ref
		if parentRef != nil {
			if chainSeen[*parentRef] {
				r.addGap(pageNum, "Parent", WhyRefXObjectParentCycle, "", parentRef, "parent-cycle")
				markChain()
				return
			}
			if r.inheritedDeclaredRes[*parentRef] {
				markChain()
				return
			}
			chainSeen[*parentRef] = true
			chainNodes = append(chainNodes, *parentRef)
		}

		parentDict := r.src.newDict(parentEntry.val)
		resEntry := r.lookup(parentDict, "Resources", "dictionary")
		if r.stopped() != nil {
			return
		}
		switch resEntry.state {
		case refEntryPresent:
			r.walkResources(pageNum, resEntry.val, FormOriginPageXObject, "inherited", 0)
			markChain()
			return
		case refEntryUnknown:
			r.addGap(pageNum, "Resources", resEntry.why, resEntry.valueKind, firstNonNilRef(resEntry.ref, parentRef), "declared-inherited-resources")
			markChain()
			return
		case refEntryAbsent, refEntryNull:
			curDict = parentDict
			curRef = parentRef
		}
	}
	r.addGap(pageNum, "Parent", WhyDepthLimit, "", curRef, "declared-parent-depth")
}

func (r *refXObjectReader) walkAnnotation(pageNum int, raw pdf.SyntaxValue, fromAcroForm bool, slotIdx, depth int) (res walkDepth) {
	entryName := "Annots"
	if fromAcroForm {
		entryName = "Fields"
	}
	if depth >= r.limits.maxDepth {
		return r.hitDepthLimit(pageNum, entryName, nil, nil, fmt.Sprintf("%s-depth-%d", entryName, slotIdx))
	}
	annotVal, why := r.resolveValue(raw, "dictionary")
	if r.stopped() != nil {
		return walkDepth{}
	}
	if why != "" {
		r.addGap(pageNum, entryName, why, annotVal.Kind, cloneRef(annotVal.ref), fmt.Sprintf("%s-slot-%d", entryName, slotIdx))
		return walkDepth{}
	}
	if annotVal.Kind == "" {
		return walkDepth{}
	}

	annotDict := r.src.newDict(annotVal)
	if proceed, skipped := r.visitedAnnots.enter(annotVal.ref, depth); proceed {
		res.add(r.walkAnnotationBody(pageNum, annotVal, annotDict, fromAcroForm, depth))
		if r.stopped() != nil || r.truncated {
			return res
		}
	} else {
		res.add(skipped)
	}

	if fromAcroForm {
		if proceed, skipped := r.visitedFields.enter(annotVal.ref, depth); proceed {
			res.add(r.walkFieldBody(pageNum, annotVal, annotDict, depth))
		} else {
			res.add(skipped)
		}
	}
	return res
}

func (r *refXObjectReader) walkAnnotationBody(pageNum int, annotVal value, annotDict dict, fromAcroForm bool, depth int) (res walkDepth) {
	pop := r.pushOwner(&r.visitedAnnots, annotVal.ref)
	outer := r.clips.annotation
	r.clips.annotation = annotVal.ref
	defer func() {
		r.clips.annotation = outer
		pop()
		res = r.finishWalk(&r.visitedAnnots, annotVal.ref, res)
	}()

	// 1. AP (Appearance dictionary, ISO 32000-1 Table 168).
	apEntry := r.lookup(annotDict, "AP", "dictionary")
	if r.stopped() != nil {
		return res
	}
	switch apEntry.state {
	case refEntryPresent:
		res.add(r.walkAP(pageNum, apEntry.val, fromAcroForm, depth+1))
	case refEntryUnknown:
		r.addGap(pageNum, "AP", apEntry.why, apEntry.valueKind, firstNonNilRef(apEntry.ref, annotVal.ref), "annot-ap")
	}
	if r.stopped() != nil || r.truncated {
		return res
	}

	// 2. MK (Appearance characteristics dictionary I/RI/IX, Table 189).
	mkEntry := r.lookup(annotDict, "MK", "dictionary")
	if r.stopped() != nil {
		return res
	}
	switch mkEntry.state {
	case refEntryPresent:
		res.add(r.walkMK(pageNum, mkEntry.val, fromAcroForm, depth+1))
	case refEntryUnknown:
		r.addGap(pageNum, "MK", mkEntry.why, mkEntry.valueKind, firstNonNilRef(mkEntry.ref, annotVal.ref), "annot-mk")
	}
	if r.stopped() != nil || r.truncated {
		return res
	}

	// 3. RO (Redaction annotation overlay Form XObject, Table 192).
	roEntry := r.lookup(annotDict, "RO", "stream")
	if r.stopped() != nil {
		return res
	}
	switch roEntry.state {
	case refEntryPresent:
		res.add(r.visitFormXObject(pageNum, roEntry.val, FormOriginAnnotationRO, derivePath("annot", "ro", ""), depth+1))
	case refEntryUnknown:
		r.addGap(pageNum, "RO", roEntry.why, roEntry.valueKind, firstNonNilRef(roEntry.ref, annotVal.ref), "annot-ro")
	}
	if r.stopped() != nil || r.truncated {
		return res
	}

	// 4. 3DV (3D view dictionary with /O overlay, Table 298 & Table 304).
	v3dEntry := r.lookup(annotDict, "3DV", "dictionary", "integer", "string", "name")
	if r.stopped() != nil {
		return res
	}
	switch v3dEntry.state {
	case refEntryPresent:
		if v3dEntry.val.Kind == "dictionary" {
			res.add(r.walk3DView(pageNum, v3dEntry.val, derivePath("annot", "3dv", ""), depth+1))
		}
	case refEntryUnknown:
		r.addGap(pageNum, "3DV", v3dEntry.why, v3dEntry.valueKind, firstNonNilRef(v3dEntry.ref, annotVal.ref), "annot-3dv")
	}
	if r.stopped() != nil || r.truncated {
		return res
	}

	// 5. 3DD (3D stream or 3D reference dictionary -> /VA -> /O overlay, Tables 298, 300, 304).
	d3dEntry := r.lookup(annotDict, "3DD", "stream", "dictionary")
	if r.stopped() != nil {
		return res
	}
	switch d3dEntry.state {
	case refEntryPresent:
		res.add(r.walk3DArtwork(pageNum, d3dEntry.val, derivePath("annot", "3dd", ""), depth+1))
	case refEntryUnknown:
		r.addGap(pageNum, "3DD", d3dEntry.why, d3dEntry.valueKind, firstNonNilRef(d3dEntry.ref, annotVal.ref), "annot-3dd")
	}
	if r.stopped() != nil || r.truncated {
		return res
	}

	// 6. A (Action dictionary -> Rendition /R or GoTo3DView /V, Tables 164, 214, 216, 274).
	aEntry := r.lookup(annotDict, "A", "dictionary")
	if r.stopped() != nil {
		return res
	}
	switch aEntry.state {
	case refEntryPresent:
		res.add(r.walkAction(pageNum, aEntry.val, derivePath("annot", "a", ""), depth+1))
	case refEntryUnknown:
		r.addGap(pageNum, "A", aEntry.why, aEntry.valueKind, firstNonNilRef(aEntry.ref, annotVal.ref), "annot-a")
	}
	if r.stopped() != nil || r.truncated {
		return res
	}

	// 7. AA (Additional-Actions trigger dictionary, Table 164 & Table 194).
	res.add(r.walkAdditionalActions(pageNum, annotDict, annotVal.ref, derivePath("annot", "aa", ""), depth))
	return res
}

func (r *refXObjectReader) walkFieldBody(pageNum int, annotVal value, annotDict dict, depth int) (res walkDepth) {
	pop := r.pushOwner(&r.visitedFields, annotVal.ref)
	defer func() {
		pop()
		res = r.finishWalk(&r.visitedFields, annotVal.ref, res)
	}()

	drEntry := r.lookup(annotDict, "DR", "dictionary")
	if r.stopped() != nil {
		return res
	}
	switch drEntry.state {
	case refEntryPresent:
		res.add(r.walkResources(pageNum, drEntry.val, FormOriginAcroFormDR, derivePath("field", "dr", ""), depth+1))
	case refEntryUnknown:
		r.addGap(pageNum, "DR", drEntry.why, drEntry.valueKind, firstNonNilRef(drEntry.ref, annotVal.ref), "field-dr")
	}
	if r.stopped() != nil || r.truncated {
		return res
	}

	kidsEntry := r.lookup(annotDict, "Kids", "array")
	if r.stopped() != nil {
		return res
	}
	switch kidsEntry.state {
	case refEntryPresent:
		for kidIdx, kid := range kidsEntry.val.Array {
			if r.stopped() != nil || r.truncated {
				return res
			}
			res.add(r.walkAnnotation(pageNum, kid, true, kidIdx, depth+1))
		}
	case refEntryUnknown:
		r.addGap(pageNum, "Fields", kidsEntry.why, kidsEntry.valueKind, firstNonNilRef(kidsEntry.ref, annotVal.ref), "field-kids")
	}
	return res
}

// walkAdditionalActions inspects an /AA additional-actions trigger dictionary
// on an annotation (Table 194), page (Table 195), template page, or catalog
// (Table 197), routing each trigger action through walkAction.
func (r *refXObjectReader) walkAdditionalActions(pageNum int, holder dict, parentRef *pdf.Ref, pathPrefix string, depth int) (res walkDepth) {
	aaEntry := r.lookup(holder, "AA", "dictionary")
	if r.stopped() != nil {
		return walkDepth{}
	}
	switch aaEntry.state {
	case refEntryAbsent, refEntryNull:
		return walkDepth{}
	case refEntryUnknown:
		r.addGap(pageNum, "AA", aaEntry.why, aaEntry.valueKind, firstNonNilRef(aaEntry.ref, parentRef), derivePath(pathPrefix, "aa", ""))
		return walkDepth{}
	}
	if depth >= r.limits.maxDepth {
		return r.hitDepthLimit(pageNum, "AA", &r.visitedAA, aaEntry.ref, derivePath(pathPrefix, "aa-depth", ""))
	}
	proceed, skipped := r.visitedAA.enter(aaEntry.ref, depth)
	if !proceed {
		return skipped
	}
	pop := r.pushOwner(&r.visitedAA, aaEntry.ref)
	defer func() {
		pop()
		res = r.finishWalk(&r.visitedAA, aaEntry.ref, res)
	}()

	aaDict := r.src.newDict(aaEntry.val)
	for _, trigName := range slices.Sorted(maps.Keys(aaEntry.val.Dict)) {
		if r.stopped() != nil || r.truncated {
			return res
		}
		trig := r.lookup(aaDict, trigName, "dictionary")
		if r.stopped() != nil {
			return res
		}
		trigPath := derivePath(pathPrefix, "aa", trigName)
		switch trig.state {
		case refEntryPresent:
			res.add(r.walkAction(pageNum, trig.val, trigPath, depth+1))
		case refEntryUnknown:
			r.addGap(pageNum, "AA", trig.why, trig.valueKind, firstNonNilRef(trig.ref, aaEntry.ref, parentRef), trigPath)
		}
	}
	return res
}

// walkCatalogOpenAction inspects Catalog /OpenAction (ISO 32000-1 Table 28).
// Per Table 28, /OpenAction may be either an action dictionary or a destination
// array; destination arrays are ignored without recording a gap.
func (r *refXObjectReader) walkCatalogOpenAction(catDict dict, catalogRef *pdf.Ref) {
	openEntry := r.lookup(catDict, "OpenAction", "dictionary", "array")
	if r.stopped() != nil {
		return
	}
	switch openEntry.state {
	case refEntryAbsent, refEntryNull:
		return
	case refEntryUnknown:
		r.addGap(0, "OpenAction", openEntry.why, openEntry.valueKind, firstNonNilRef(openEntry.ref, catalogRef), "catalog-openaction")
	case refEntryPresent:
		if openEntry.val.Kind == "dictionary" {
			r.walkAction(0, openEntry.val, derivePath("catalog", "openaction", ""), 0)
		}
	}
}

// walkOutlines iteratively walks Catalog /Outlines (ISO 32000-1 Tables 28, 152,
// and 153) to inspect each outline item's /A action dictionary. Outline /Title
// strings are never read or retained.
func (r *refXObjectReader) walkOutlines(catDict dict, catalogRef *pdf.Ref) {
	outlinesEntry := r.lookup(catDict, "Outlines", "dictionary")
	if r.stopped() != nil {
		return
	}
	switch outlinesEntry.state {
	case refEntryAbsent, refEntryNull:
		return
	case refEntryUnknown:
		r.addGap(0, "Outlines", outlinesEntry.why, outlinesEntry.valueKind, firstNonNilRef(outlinesEntry.ref, catalogRef), "catalog-outlines")
		return
	}

	rootDict := r.src.newDict(outlinesEntry.val)
	firstEntry := r.lookup(rootDict, "First", "dictionary")
	if r.stopped() != nil {
		return
	}
	switch firstEntry.state {
	case refEntryAbsent, refEntryNull:
		return
	case refEntryUnknown:
		r.addGap(0, "Outlines", firstEntry.why, firstEntry.valueKind, firstNonNilRef(firstEntry.ref, outlinesEntry.ref), "outlines-first")
		return
	}

	type outlineFrame struct {
		val value
		idx int
	}
	seen := map[pdf.Ref]bool{}
	stack := []outlineFrame{{val: firstEntry.val, idx: 0}}
	nextIdx := 1
	for len(stack) > 0 {
		if r.stopped() != nil || r.truncated {
			return
		}
		frame := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if frame.val.ref != nil {
			if seen[*frame.val.ref] {
				continue
			}
			seen[*frame.val.ref] = true
		}

		itemDict := r.src.newDict(frame.val)
		itemPath := derivePath("outlines", "item", strconv.Itoa(frame.idx))

		// Inspect /A action dictionary (Table 153); never read /Title.
		aEntry := r.lookup(itemDict, "A", "dictionary")
		if r.stopped() != nil {
			return
		}
		switch aEntry.state {
		case refEntryPresent:
			r.walkAction(0, aEntry.val, derivePath(itemPath, "a", ""), 0)
		case refEntryUnknown:
			r.addGap(0, "A", aEntry.why, aEntry.valueKind, firstNonNilRef(aEntry.ref, frame.val.ref), derivePath(itemPath, "a", ""))
		}
		if r.stopped() != nil || r.truncated {
			return
		}

		// Push /Next first, then /First, for deterministic pre-order traversal.
		nextEntry := r.lookup(itemDict, "Next", "dictionary")
		if r.stopped() != nil {
			return
		}
		switch nextEntry.state {
		case refEntryPresent:
			if nextEntry.ref == nil || !seen[*nextEntry.ref] {
				stack = append(stack, outlineFrame{val: nextEntry.val, idx: nextIdx})
				nextIdx++
			}
		case refEntryUnknown:
			r.addGap(0, "Outlines", nextEntry.why, nextEntry.valueKind, firstNonNilRef(nextEntry.ref, frame.val.ref), derivePath(itemPath, "next", ""))
		}
		if r.stopped() != nil || r.truncated {
			return
		}

		childEntry := r.lookup(itemDict, "First", "dictionary")
		if r.stopped() != nil {
			return
		}
		switch childEntry.state {
		case refEntryPresent:
			if childEntry.ref == nil || !seen[*childEntry.ref] {
				stack = append(stack, outlineFrame{val: childEntry.val, idx: nextIdx})
				nextIdx++
			}
		case refEntryUnknown:
			r.addGap(0, "Outlines", childEntry.why, childEntry.valueKind, firstNonNilRef(childEntry.ref, frame.val.ref), derivePath(itemPath, "first", ""))
		}
	}
}

// walkPresSteps iteratively walks a page or template /PresSteps navigation node
// list (ISO 32000-1 Tables 30 & 163), following /Next and /Prev links and
// routing /NA and /PA action dictionaries through walkAction. Indirect nodes
// are memoized on the reader so many pages sharing one navigation list execute
// in O(pages + nodes) without depth-poisoning shallower visits.
func (r *refXObjectReader) walkPresSteps(pageNum int, holder dict, parentRef *pdf.Ref, pathPrefix string, depth int) (res walkDepth) {
	firstEntry := r.lookup(holder, "PresSteps", "dictionary")
	if r.stopped() != nil {
		return walkDepth{}
	}
	switch firstEntry.state {
	case refEntryAbsent, refEntryNull:
		return walkDepth{}
	case refEntryUnknown:
		r.addGap(pageNum, "PresSteps", firstEntry.why, firstEntry.valueKind, firstNonNilRef(firstEntry.ref, parentRef), derivePath(pathPrefix, "root", ""))
		return walkDepth{}
	}

	type navFrame struct {
		val value
		idx int
	}
	seen := map[pdf.Ref]bool{}
	var visitedRefs []pdf.Ref
	stack := []navFrame{{val: firstEntry.val, idx: 0}}
	nextIdx := 1
	for len(stack) > 0 {
		if r.stopped() != nil || r.truncated {
			return res
		}
		frame := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if frame.val.ref != nil {
			ref := *frame.val.ref
			if seen[ref] {
				continue
			}
			seen[ref] = true
			if r.visitedPresSteps.completed[ref] {
				continue
			}
			if prev, ok := r.visitedPresSteps.bestDepth[ref]; ok && depth >= prev {
				// Navigation nodes are not pushed as depth-gap owners, so an
				// uncompleted skip must propagate direct=true to prevent the
				// enclosing container from withdrawing its own depth-limit gap.
				res.add(walkDepth{subtree: true, direct: true})
				continue
			}
			r.visitedPresSteps.bestDepth[ref] = depth
			visitedRefs = append(visitedRefs, ref)
		}

		navDict := r.src.newDict(frame.val)
		nodePath := derivePath(pathPrefix, "nav", strconv.Itoa(frame.idx))

		for _, actKey := range []string{"NA", "PA"} {
			if r.stopped() != nil || r.truncated {
				return res
			}
			actEntry := r.lookup(navDict, actKey, "dictionary")
			if r.stopped() != nil {
				return res
			}
			actPath := derivePath(nodePath, actKey, "")
			switch actEntry.state {
			case refEntryPresent:
				res.add(r.walkAction(pageNum, actEntry.val, actPath, depth+1))
			case refEntryUnknown:
				r.addGap(pageNum, "PresSteps", actEntry.why, actEntry.valueKind, firstNonNilRef(actEntry.ref, frame.val.ref), actPath)
			}
		}
		if r.stopped() != nil || r.truncated {
			return res
		}

		// Push /Prev then /Next so forward navigation order is visited first.
		for _, linkKey := range []string{"Prev", "Next"} {
			if r.stopped() != nil || r.truncated {
				return res
			}
			linkEntry := r.lookup(navDict, linkKey, "dictionary")
			if r.stopped() != nil {
				return res
			}
			switch linkEntry.state {
			case refEntryPresent:
				if linkEntry.ref == nil || !seen[*linkEntry.ref] {
					stack = append(stack, navFrame{val: linkEntry.val, idx: nextIdx})
					nextIdx++
				}
			case refEntryUnknown:
				r.addGap(pageNum, "PresSteps", linkEntry.why, linkEntry.valueKind, firstNonNilRef(linkEntry.ref, frame.val.ref), derivePath(nodePath, linkKey, ""))
			}
		}
	}
	if !r.truncated && r.stopped() == nil && !res.subtree {
		for _, ref := range visitedRefs {
			r.visitedPresSteps.completed[ref] = true
		}
	}
	return res
}

func (r *refXObjectReader) walk3DArtwork(pageNum int, artVal value, pathPrefix string, depth int) (res walkDepth) {
	if depth >= r.limits.maxDepth {
		return r.hitDepthLimit(pageNum, "3DD", &r.visited3DD, artVal.ref, derivePath(pathPrefix, "depth", ""))
	}
	proceed, skipped := r.visited3DD.enter(artVal.ref, depth)
	if !proceed {
		return skipped
	}
	pop := r.pushOwner(&r.visited3DD, artVal.ref)
	defer func() {
		pop()
		res = r.finishWalk(&r.visited3DD, artVal.ref, res)
	}()
	artDict := r.src.newDict(artVal)

	if artVal.Kind == "dictionary" {
		// 3D reference dictionary (ISO 32000-1, 13.6.3.3): points to the 3D stream via /3DD.
		inner := r.lookup(artDict, "3DD", "stream", "dictionary")
		if r.stopped() != nil {
			return res
		}
		innerPath := derivePath(pathPrefix, "3dd", "")
		switch inner.state {
		case refEntryPresent:
			res.add(r.walk3DArtwork(pageNum, inner.val, innerPath, depth+1))
		case refEntryUnknown:
			r.addGap(pageNum, "3DD", inner.why, inner.valueKind, firstNonNilRef(inner.ref, artVal.ref), innerPath)
		}
		return res
	}

	// 3D stream (ISO 32000-1 Table 300): /VA array of 3D view dictionaries.
	vaEntry := r.lookup(artDict, "VA", "array")
	if r.stopped() != nil {
		return res
	}
	switch vaEntry.state {
	case refEntryPresent:
		for idx, item := range vaEntry.val.Array {
			if r.stopped() != nil || r.truncated {
				return res
			}
			viewVal, why := r.resolveValue(item, "dictionary")
			if r.stopped() != nil {
				return res
			}
			itemPath := derivePath(pathPrefix, "va", strconv.Itoa(idx))
			if why != "" {
				r.addGap(pageNum, "VA", why, viewVal.Kind, firstNonNilRef(viewVal.ref, vaEntry.ref, artVal.ref), itemPath)
				continue
			}
			if viewVal.Kind == "dictionary" {
				res.add(r.walk3DView(pageNum, viewVal, itemPath, depth+1))
			}
		}
	case refEntryUnknown:
		r.addGap(pageNum, "VA", vaEntry.why, vaEntry.valueKind, firstNonNilRef(vaEntry.ref, artVal.ref), derivePath(pathPrefix, "va", ""))
	}
	if r.stopped() != nil || r.truncated {
		return res
	}

	// 3D stream (ISO 32000-1 Table 300): /DV default view may be a 3D view
	// dictionary, integer, text string, or name; only dictionary carries /O.
	dvEntry := r.lookup(artDict, "DV", "dictionary", "integer", "string", "name")
	if r.stopped() != nil {
		return res
	}
	dvPath := derivePath(pathPrefix, "dv", "")
	switch dvEntry.state {
	case refEntryPresent:
		if dvEntry.val.Kind == "dictionary" {
			res.add(r.walk3DView(pageNum, dvEntry.val, dvPath, depth+1))
		}
	case refEntryUnknown:
		r.addGap(pageNum, "DV", dvEntry.why, dvEntry.valueKind, firstNonNilRef(dvEntry.ref, artVal.ref), dvPath)
	}
	return res
}

func (r *refXObjectReader) walk3DView(pageNum int, viewVal value, pathPrefix string, depth int) (res walkDepth) {
	if depth >= r.limits.maxDepth {
		return r.hitDepthLimit(pageNum, "3DView", &r.visited3DViews, viewVal.ref, derivePath(pathPrefix, "depth", ""))
	}
	proceed, skipped := r.visited3DViews.enter(viewVal.ref, depth)
	if !proceed {
		return skipped
	}
	pop := r.pushOwner(&r.visited3DViews, viewVal.ref)
	defer func() {
		pop()
		res = r.finishWalk(&r.visited3DViews, viewVal.ref, res)
	}()
	viewDict := r.src.newDict(viewVal)

	// ISO 32000-1 Table 304: /O is an optional Form XObject overlay.
	oEntry := r.lookup(viewDict, "O", "stream")
	if r.stopped() != nil {
		return res
	}
	oPath := derivePath(pathPrefix, "o", "")
	switch oEntry.state {
	case refEntryPresent:
		res.add(r.visitFormXObject(pageNum, oEntry.val, FormOrigin3DViewOverlay, oPath, depth+1))
	case refEntryUnknown:
		r.addGap(pageNum, "3DView", oEntry.why, oEntry.valueKind, firstNonNilRef(oEntry.ref, viewVal.ref), oPath)
	}
	return res
}

func (r *refXObjectReader) walkAction(pageNum int, actVal value, pathPrefix string, depth int) (res walkDepth) {
	if depth >= r.limits.maxDepth {
		return r.hitDepthLimit(pageNum, "A", &r.visitedActions, actVal.ref, derivePath(pathPrefix, "depth", ""))
	}
	proceed, skipped := r.visitedActions.enter(actVal.ref, depth)
	if !proceed {
		return skipped
	}
	pop := r.pushOwner(&r.visitedActions, actVal.ref)
	defer func() {
		pop()
		res = r.finishWalk(&r.visitedActions, actVal.ref, res)
	}()
	actDict := r.src.newDict(actVal)

	// ISO 32000-1 Table 193: /S is required on every action dictionary.
	sEntry := r.lookup(actDict, "S", "name")
	if r.stopped() != nil {
		return res
	}
	switch sEntry.state {
	case refEntryAbsent, refEntryNull:
		r.addGap(pageNum, "A", WhyUnreadable, "", cloneRef(actVal.ref), derivePath(pathPrefix, "s-missing", ""))
	case refEntryUnknown:
		r.addGap(pageNum, "A", sEntry.why, sEntry.valueKind, firstNonNilRef(sEntry.ref, actVal.ref), derivePath(pathPrefix, "s", ""))
	case refEntryPresent:
		switch sEntry.val.Name {
		case "Rendition":
			// ISO 32000-1 Table 214: /R is the rendition dictionary.
			rEntry := r.lookup(actDict, "R", "dictionary")
			if r.stopped() != nil {
				return res
			}
			rPath := derivePath(pathPrefix, "r", "")
			switch rEntry.state {
			case refEntryPresent:
				res.add(r.walkRendition(pageNum, rEntry.val, rPath, depth+1))
			case refEntryUnknown:
				r.addGap(pageNum, "Rendition", rEntry.why, rEntry.valueKind, firstNonNilRef(rEntry.ref, actVal.ref), rPath)
			}
		case "GoTo3DView":
			// ISO 32000-1 Table 216: /V may be a 3D view dictionary with /O overlay.
			vEntry := r.lookup(actDict, "V", "dictionary", "integer", "string", "name")
			if r.stopped() != nil {
				return res
			}
			vPath := derivePath(pathPrefix, "v", "")
			switch vEntry.state {
			case refEntryPresent:
				if vEntry.val.Kind == "dictionary" {
					res.add(r.walk3DView(pageNum, vEntry.val, vPath, depth+1))
				}
			case refEntryUnknown:
				r.addGap(pageNum, "3DView", vEntry.why, vEntry.valueKind, firstNonNilRef(vEntry.ref, actVal.ref), vPath)
			}
		}
	}
	if r.stopped() != nil || r.truncated {
		return res
	}

	// ISO 32000-1 Table 193: /Next may be an action dictionary or an array of actions.
	nextEntry := r.lookup(actDict, "Next", "dictionary", "array")
	if r.stopped() != nil {
		return res
	}
	switch nextEntry.state {
	case refEntryPresent:
		if nextEntry.val.Kind == "dictionary" {
			res.add(r.walkAction(pageNum, nextEntry.val, derivePath(pathPrefix, "next", ""), depth+1))
		} else {
			for idx, item := range nextEntry.val.Array {
				if r.stopped() != nil || r.truncated {
					return res
				}
				child, why := r.resolveValue(item, "dictionary")
				if r.stopped() != nil {
					return res
				}
				itemPath := derivePath(pathPrefix, "next", strconv.Itoa(idx))
				if why != "" {
					r.addGap(pageNum, "A", why, child.Kind, firstNonNilRef(child.ref, nextEntry.ref, actVal.ref), itemPath)
					continue
				}
				if child.Kind == "dictionary" {
					res.add(r.walkAction(pageNum, child, itemPath, depth+1))
				}
			}
		}
	case refEntryUnknown:
		r.addGap(pageNum, "A", nextEntry.why, nextEntry.valueKind, firstNonNilRef(nextEntry.ref, actVal.ref), derivePath(pathPrefix, "next", ""))
	}
	return res
}

func (r *refXObjectReader) walkRendition(pageNum int, rendVal value, pathPrefix string, depth int) (res walkDepth) {
	if depth >= r.limits.maxDepth {
		return r.hitDepthLimit(pageNum, "Rendition", &r.visitedRenditions, rendVal.ref, derivePath(pathPrefix, "depth", ""))
	}
	proceed, skipped := r.visitedRenditions.enter(rendVal.ref, depth)
	if !proceed {
		return skipped
	}
	pop := r.pushOwner(&r.visitedRenditions, rendVal.ref)
	defer func() {
		pop()
		res = r.finishWalk(&r.visitedRenditions, rendVal.ref, res)
	}()
	rendDict := r.src.newDict(rendVal)

	sEntry := r.lookup(rendDict, "S", "name")
	if r.stopped() != nil {
		return res
	}
	switch sEntry.state {
	case refEntryAbsent, refEntryNull:
		r.addGap(pageNum, "Rendition", WhyUnreadable, "", cloneRef(rendVal.ref), derivePath(pathPrefix, "s-missing", ""))
	case refEntryUnknown:
		r.addGap(pageNum, "Rendition", sEntry.why, sEntry.valueKind, firstNonNilRef(sEntry.ref, rendVal.ref), derivePath(pathPrefix, "s", ""))
	case refEntryPresent:
		switch sEntry.val.Name {
		case "MR": // Media Rendition (Table 271)
			cEntry := r.lookup(rendDict, "C", "dictionary")
			if r.stopped() != nil {
				return res
			}
			cPath := derivePath(pathPrefix, "c", "")
			switch cEntry.state {
			case refEntryPresent:
				res.add(r.walkMediaClip(pageNum, cEntry.val, cPath, depth+1))
			case refEntryUnknown:
				r.addGap(pageNum, "MediaClip", cEntry.why, cEntry.valueKind, firstNonNilRef(cEntry.ref, rendVal.ref), cPath)
			}
		case "SR": // Selector Rendition (Table 272)
			rEntry := r.lookup(rendDict, "R", "array")
			if r.stopped() != nil {
				return res
			}
			switch rEntry.state {
			case refEntryPresent:
				for idx, item := range rEntry.val.Array {
					if r.stopped() != nil || r.truncated {
						return res
					}
					child, why := r.resolveValue(item, "dictionary")
					if r.stopped() != nil {
						return res
					}
					itemPath := derivePath(pathPrefix, "r", strconv.Itoa(idx))
					if why != "" {
						r.addGap(pageNum, "Rendition", why, child.Kind, firstNonNilRef(child.ref, rEntry.ref, rendVal.ref), itemPath)
						continue
					}
					if child.Kind == "dictionary" {
						res.add(r.walkRendition(pageNum, child, itemPath, depth+1))
					}
				}
			case refEntryUnknown:
				r.addGap(pageNum, "Rendition", rEntry.why, rEntry.valueKind, firstNonNilRef(rEntry.ref, rendVal.ref), derivePath(pathPrefix, "r", ""))
			}
		}
	}
	return res
}

func (r *refXObjectReader) walkMediaClip(pageNum int, clipVal value, pathPrefix string, depth int) (res walkDepth) {
	if depth >= r.limits.maxDepth {
		return r.hitDepthLimit(pageNum, "MediaClip", &r.visitedMediaClips, clipVal.ref, derivePath(pathPrefix, "depth", ""))
	}
	proceed, skipped := r.visitedMediaClips.enter(clipVal.ref, depth)
	if !proceed {
		return skipped
	}
	pop := r.pushOwner(&r.visitedMediaClips, clipVal.ref)
	defer func() {
		pop()
		res = r.finishWalk(&r.visitedMediaClips, clipVal.ref, res)
	}()
	clipDict := r.src.newDict(clipVal)

	sEntry := r.lookup(clipDict, "S", "name")
	if r.stopped() != nil {
		return res
	}
	switch sEntry.state {
	case refEntryAbsent, refEntryNull:
		r.addGap(pageNum, "MediaClip", WhyUnreadable, "", cloneRef(clipVal.ref), derivePath(pathPrefix, "s-missing", ""))
	case refEntryUnknown:
		r.addGap(pageNum, "MediaClip", sEntry.why, sEntry.valueKind, firstNonNilRef(sEntry.ref, clipVal.ref), derivePath(pathPrefix, "s", ""))
	case refEntryPresent:
		dPath := derivePath(pathPrefix, "d", "")
		switch sEntry.val.Name {
		case "MCD": // Media Clip Data (Table 274): /D is a file specification (dict/string) or Form XObject stream.
			dEntry := r.lookup(clipDict, "D", "stream", "dictionary", "string")
			if r.stopped() != nil {
				return res
			}
			switch dEntry.state {
			case refEntryPresent:
				if dEntry.val.Kind == "stream" {
					res.add(r.visitFormXObject(pageNum, dEntry.val, FormOriginMediaClipData, dPath, depth+1))
				}
			case refEntryUnknown:
				r.addGap(pageNum, "MediaClip", dEntry.why, dEntry.valueKind, firstNonNilRef(dEntry.ref, clipVal.ref), dPath)
			}
			r.noteMediaClip(pageNum, clipVal, clipDict, dEntry, pathPrefix)
		case "MCS": // Media Clip Section (Table 277): /D is the next-level media clip dictionary.
			dEntry := r.lookup(clipDict, "D", "dictionary")
			if r.stopped() != nil {
				return res
			}
			switch dEntry.state {
			case refEntryPresent:
				res.add(r.walkMediaClip(pageNum, dEntry.val, dPath, depth+1))
			case refEntryUnknown:
				r.addGap(pageNum, "MediaClip", dEntry.why, dEntry.valueKind, firstNonNilRef(dEntry.ref, clipVal.ref), dPath)
			}
		}
	}
	return res
}

func (r *refXObjectReader) walkAP(pageNum int, apVal value, fromAcroForm bool, depth int) (res walkDepth) {
	if depth >= r.limits.maxDepth {
		return r.hitDepthLimit(pageNum, "AP", &r.visitedAPs, apVal.ref, "ap-depth")
	}
	proceed, skipped := r.visitedAPs.enter(apVal.ref, depth)
	if !proceed {
		return skipped
	}
	pop := r.pushOwner(&r.visitedAPs, apVal.ref)
	defer func() {
		pop()
		res = r.finishWalk(&r.visitedAPs, apVal.ref, res)
	}()
	origin := FormOriginAnnotationAP
	if fromAcroForm {
		origin = FormOriginAcroFormFieldAP
	}
	apDict := r.src.newDict(apVal)
	for _, key := range []string{"N", "R", "D"} {
		if r.stopped() != nil || r.truncated {
			return res
		}
		entry := r.lookup(apDict, key, "stream", "dictionary")
		if r.stopped() != nil {
			return res
		}
		switch entry.state {
		case refEntryAbsent, refEntryNull:
			continue
		case refEntryUnknown:
			r.addGap(pageNum, "AP", entry.why, entry.valueKind, firstNonNilRef(entry.ref, apVal.ref), derivePath("ap", key, ""))
		case refEntryPresent:
			if entry.val.Kind == "stream" {
				res.add(r.visitFormXObject(pageNum, entry.val, origin, derivePath("ap", key, ""), depth+1))
				continue
			}
			res.add(r.walkAPSubdict(pageNum, entry.val, apVal.ref, key, origin, depth))
		}
	}
	return res
}

func (r *refXObjectReader) walkAPSubdict(pageNum int, subVal value, apRef *pdf.Ref, key string, origin FormXObjectOrigin, depth int) (res walkDepth) {
	proceed, skipped := r.visitedAPSubs.enter(subVal.ref, depth)
	if !proceed {
		return skipped
	}
	pop := r.pushOwner(&r.visitedAPSubs, subVal.ref)
	defer func() {
		pop()
		res = r.finishWalk(&r.visitedAPSubs, subVal.ref, res)
	}()
	subDict := r.src.newDict(subVal)
	for _, stateName := range slices.Sorted(maps.Keys(subVal.Dict)) {
		if r.stopped() != nil || r.truncated {
			return res
		}
		stateEntry := r.lookup(subDict, stateName, "stream")
		if r.stopped() != nil {
			return res
		}
		statePath := derivePath("ap", key, stateName)
		switch stateEntry.state {
		case refEntryAbsent, refEntryNull:
			continue
		case refEntryUnknown:
			r.addGap(pageNum, "AP", stateEntry.why, stateEntry.valueKind, firstNonNilRef(stateEntry.ref, subVal.ref, apRef), statePath)
		case refEntryPresent:
			res.add(r.visitFormXObject(pageNum, stateEntry.val, origin, statePath, depth+1))
		}
	}
	return res
}

func (r *refXObjectReader) walkMK(pageNum int, mkVal value, fromAcroForm bool, depth int) (res walkDepth) {
	if depth >= r.limits.maxDepth {
		return r.hitDepthLimit(pageNum, "MK", &r.visitedMKs, mkVal.ref, "mk-depth")
	}
	proceed, skipped := r.visitedMKs.enter(mkVal.ref, depth)
	if !proceed {
		return skipped
	}
	pop := r.pushOwner(&r.visitedMKs, mkVal.ref)
	defer func() {
		pop()
		res = r.finishWalk(&r.visitedMKs, mkVal.ref, res)
	}()
	origin := FormOriginAnnotationMK
	if fromAcroForm {
		origin = FormOriginAcroFormFieldMK
	}
	mkDict := r.src.newDict(mkVal)
	for _, key := range []string{"I", "RI", "IX"} {
		if r.stopped() != nil || r.truncated {
			return res
		}
		entry := r.lookup(mkDict, key, "stream")
		if r.stopped() != nil {
			return res
		}
		keyPath := derivePath("mk", key, "")
		switch entry.state {
		case refEntryAbsent, refEntryNull:
			continue
		case refEntryUnknown:
			r.addGap(pageNum, "MK", entry.why, entry.valueKind, firstNonNilRef(entry.ref, mkVal.ref), keyPath)
		case refEntryPresent:
			streamDict := r.src.newDict(entry.val)
			sub := r.lookup(streamDict, "Subtype", "name")
			if r.stopped() != nil {
				return res
			}
			switch sub.state {
			case refEntryUnknown:
				r.addGap(pageNum, "Subtype", sub.why, sub.valueKind, firstNonNilRef(sub.ref, entry.ref), derivePath(keyPath, "subtype", ""))
			case refEntryPresent:
				if sub.val.Name == "Form" {
					res.add(r.visitFormXObject(pageNum, entry.val, origin, keyPath, depth+1))
				}
			case refEntryAbsent, refEntryNull:
				// ISO 32000-1 Table 189 defines MK I/RI/IX as form XObjects.
				res.add(r.visitFormXObject(pageNum, entry.val, origin, keyPath, depth+1))
			}
		}
	}
	return res
}

func (r *refXObjectReader) walkAcroForm(catDict dict, catalogRef *pdf.Ref) {
	afEntry := r.lookup(catDict, "AcroForm", "dictionary")
	if r.stopped() != nil {
		return
	}
	switch afEntry.state {
	case refEntryAbsent, refEntryNull:
		return
	case refEntryUnknown:
		r.addGap(0, "AcroForm", afEntry.why, afEntry.valueKind, firstNonNilRef(afEntry.ref, catalogRef), "acroform")
		return
	}
	afDict := r.src.newDict(afEntry.val)
	drEntry := r.lookup(afDict, "DR", "dictionary")
	if r.stopped() != nil {
		return
	}
	switch drEntry.state {
	case refEntryPresent:
		r.walkResources(0, drEntry.val, FormOriginAcroFormDR, "acroform-dr", 0)
	case refEntryUnknown:
		r.addGap(0, "DR", drEntry.why, drEntry.valueKind, firstNonNilRef(drEntry.ref, afEntry.ref), "acroform-dr")
	}
	if r.stopped() != nil || r.truncated {
		return
	}

	fieldsEntry := r.lookup(afDict, "Fields", "array")
	if r.stopped() != nil {
		return
	}
	switch fieldsEntry.state {
	case refEntryPresent:
		for idx, item := range fieldsEntry.val.Array {
			if r.stopped() != nil || r.truncated {
				return
			}
			r.walkAnnotation(0, item, true, idx, 0)
		}
	case refEntryUnknown:
		r.addGap(0, "Fields", fieldsEntry.why, fieldsEntry.valueKind, firstNonNilRef(fieldsEntry.ref, afEntry.ref), "acroform-fields")
	}
}

func (r *refXObjectReader) walkNames(catDict dict, catalogRef *pdf.Ref) {
	namesEntry := r.lookup(catDict, "Names", "dictionary")
	if r.stopped() != nil {
		return
	}
	switch namesEntry.state {
	case refEntryAbsent, refEntryNull:
		return
	case refEntryUnknown:
		r.addGap(0, "Names", namesEntry.why, namesEntry.valueKind, firstNonNilRef(namesEntry.ref, catalogRef), "catalog-names")
		return
	}
	namesDict := r.src.newDict(namesEntry.val)

	// 1. Names /AP (ISO 32000-1 Table 31 & 12.5.5): name tree of appearance streams.
	apTreeEntry := r.lookup(namesDict, "AP", "dictionary")
	if r.stopped() != nil {
		return
	}
	switch apTreeEntry.state {
	case refEntryUnknown:
		r.addGap(0, "Names", apTreeEntry.why, apTreeEntry.valueKind, firstNonNilRef(apTreeEntry.ref, namesEntry.ref), "names-ap")
	case refEntryPresent:
		r.walkNamesTreeNode(apTreeEntry.val, &r.visitedAPNameNodes, "Names", "names-ap", "stream", func(val value, depth int) walkDepth {
			return r.visitFormXObject(0, val, FormOriginNamesAP, derivePath("names", "ap", ""), depth)
		}, 0)
	}
	if r.stopped() != nil || r.truncated {
		return
	}

	// 2. Names /Templates (ISO 32000-1 Table 31 & 12.7.6): name tree of invisible template pages.
	tplTreeEntry := r.lookup(namesDict, "Templates", "dictionary")
	if r.stopped() != nil {
		return
	}
	switch tplTreeEntry.state {
	case refEntryUnknown:
		r.addGap(0, "Templates", tplTreeEntry.why, tplTreeEntry.valueKind, firstNonNilRef(tplTreeEntry.ref, namesEntry.ref), "names-templates")
	case refEntryPresent:
		r.walkNamesTreeNode(tplTreeEntry.val, &r.visitedTplNameNodes, "Templates", "names-templates", "dictionary", r.walkTemplatePage, 0)
	}
	if r.stopped() != nil || r.truncated {
		return
	}

	// 3. Names /Renditions (ISO 32000-1 Table 31 & 13.2.3): name tree of rendition objects.
	rendTreeEntry := r.lookup(namesDict, "Renditions", "dictionary")
	if r.stopped() != nil {
		return
	}
	switch rendTreeEntry.state {
	case refEntryUnknown:
		r.addGap(0, "Renditions", rendTreeEntry.why, rendTreeEntry.valueKind, firstNonNilRef(rendTreeEntry.ref, namesEntry.ref), "names-renditions")
	case refEntryPresent:
		r.walkNamesTreeNode(rendTreeEntry.val, &r.visitedRendNameNodes, "Renditions", "names-renditions", "dictionary", func(val value, depth int) walkDepth {
			return r.walkRendition(0, val, derivePath("names", "renditions", ""), depth)
		}, 0)
	}
}

func (r *refXObjectReader) walkNamesTreeNode(
	node value,
	memo *visitMemo,
	entryName, pathPrefix, valueKind string,
	visit func(val value, depth int) walkDepth,
	depth int,
) (res walkDepth) {
	if depth >= r.limits.maxDepth {
		return r.hitDepthLimit(0, entryName, memo, node.ref, derivePath(pathPrefix, "depth", ""))
	}
	proceed, skipped := memo.enter(node.ref, depth)
	if !proceed {
		return skipped
	}
	pop := r.pushOwner(memo, node.ref)
	defer func() {
		pop()
		res = r.finishWalk(memo, node.ref, res)
	}()
	d := r.src.newDict(node)

	namesArr := r.lookup(d, "Names", "array")
	if r.stopped() != nil {
		return res
	}
	switch namesArr.state {
	case refEntryUnknown:
		r.addGap(0, entryName, namesArr.why, namesArr.valueKind, firstNonNilRef(namesArr.ref, node.ref), derivePath(pathPrefix, "entries", ""))
	case refEntryPresent:
		if len(namesArr.val.Array)%2 != 0 {
			r.addGap(0, entryName, WhyUnreadable, "", firstNonNilRef(namesArr.ref, node.ref), derivePath(pathPrefix, "odd", ""))
		}
		for i := 1; i < len(namesArr.val.Array); i += 2 {
			if r.stopped() != nil || r.truncated {
				return res
			}
			// Validate the key at i-1 resolves to a PDF string without reading or retaining its text/bytes.
			keyVal, keyWhy := r.resolveValue(namesArr.val.Array[i-1], "string")
			if r.stopped() != nil {
				return res
			}
			if keyWhy != "" {
				r.addGap(0, entryName, keyWhy, keyVal.Kind, firstNonNilRef(keyVal.ref, namesArr.ref, node.ref), derivePath(pathPrefix, "key", strconv.Itoa(i/2)))
			} else if keyVal.Kind != "string" {
				r.addGap(0, entryName, WhyWrongType, "null", firstNonNilRef(keyVal.ref, namesArr.ref, node.ref), derivePath(pathPrefix, "key", strconv.Itoa(i/2)))
			}
			val, why := r.resolveValue(namesArr.val.Array[i], valueKind)
			if r.stopped() != nil {
				return res
			}
			if why != "" {
				r.addGap(0, entryName, why, val.Kind, cloneRef(val.ref), derivePath(pathPrefix, "item", strconv.Itoa(i/2)))
				continue
			}
			if val.Kind == valueKind {
				res.add(visit(val, depth+1))
			}
		}
	}
	if r.stopped() != nil || r.truncated {
		return res
	}

	kidsArr := r.lookup(d, "Kids", "array")
	if r.stopped() != nil {
		return res
	}
	switch kidsArr.state {
	case refEntryUnknown:
		r.addGap(0, entryName, kidsArr.why, kidsArr.valueKind, firstNonNilRef(kidsArr.ref, node.ref), derivePath(pathPrefix, "kids", ""))
	case refEntryPresent:
		for idx, kid := range kidsArr.val.Array {
			if r.stopped() != nil || r.truncated {
				return res
			}
			kidVal, why := r.resolveValue(kid, "dictionary")
			if r.stopped() != nil {
				return res
			}
			if why != "" {
				r.addGap(0, entryName, why, kidVal.Kind, cloneRef(kidVal.ref), derivePath(pathPrefix, "kid", strconv.Itoa(idx)))
				continue
			}
			if kidVal.Kind == "dictionary" {
				res.add(r.walkNamesTreeNode(kidVal, memo, entryName, pathPrefix, valueKind, visit, depth+1))
			}
		}
	}
	return res
}

// walkTemplatePage inspects an invisible template page dictionary referenced
// from Catalog /Names /Templates (ISO 32000-1 Table 31 & 12.7.6). Template
// pages have no Parent entry, so only direct Resources, Annots, AA, and
// PresSteps are inspected.
func (r *refXObjectReader) walkTemplatePage(tplVal value, depth int) (res walkDepth) {
	if depth >= r.limits.maxDepth {
		return r.hitDepthLimit(0, "Templates", &r.visitedTemplates, tplVal.ref, "names-template-depth")
	}
	proceed, skipped := r.visitedTemplates.enter(tplVal.ref, depth)
	if !proceed {
		return skipped
	}
	pop := r.pushOwner(&r.visitedTemplates, tplVal.ref)
	defer func() {
		pop()
		res = r.finishWalk(&r.visitedTemplates, tplVal.ref, res)
	}()
	tplDict := r.src.newDict(tplVal)

	resEntry := r.lookup(tplDict, "Resources", "dictionary")
	if r.stopped() != nil {
		return res
	}
	switch resEntry.state {
	case refEntryPresent:
		res.add(r.walkResources(0, resEntry.val, FormOriginNamesTemplate, derivePath("names", "template", ""), depth+1))
	case refEntryUnknown:
		r.addGap(0, "Resources", resEntry.why, resEntry.valueKind, firstNonNilRef(resEntry.ref, tplVal.ref), "names-template-resources")
	}
	if r.stopped() != nil || r.truncated {
		return res
	}

	annotsEntry := r.lookup(tplDict, "Annots", "array")
	if r.stopped() != nil {
		return res
	}
	switch annotsEntry.state {
	case refEntryPresent:
		for idx, item := range annotsEntry.val.Array {
			if r.stopped() != nil || r.truncated {
				return res
			}
			res.add(r.walkAnnotation(0, item, false, idx, depth+1))
		}
	case refEntryUnknown:
		r.addGap(0, "Annots", annotsEntry.why, annotsEntry.valueKind, firstNonNilRef(annotsEntry.ref, tplVal.ref), "names-template-annots")
	}
	if r.stopped() != nil || r.truncated {
		return res
	}

	res.add(r.walkAdditionalActions(0, tplDict, tplVal.ref, derivePath("names", "template-aa", ""), depth+1))
	if r.stopped() != nil || r.truncated {
		return res
	}

	res.add(r.walkPresSteps(0, tplDict, tplVal.ref, derivePath("names", "template-pressteps", ""), depth+1))
	return res
}

func (r *refXObjectReader) walkResources(pageNum int, resVal value, xobjOrigin FormXObjectOrigin, pathPrefix string, depth int) (res walkDepth) {
	if depth >= r.limits.maxDepth {
		return r.hitDepthLimit(pageNum, "Resources", &r.visitedResources, resVal.ref, derivePath(pathPrefix, "res-depth", ""))
	}
	proceed, skipped := r.visitedResources.enter(resVal.ref, depth)
	if !proceed {
		return skipped
	}
	pop := r.pushOwner(&r.visitedResources, resVal.ref)
	defer func() {
		pop()
		res = r.finishWalk(&r.visitedResources, resVal.ref, res)
	}()
	resDict := r.src.newDict(resVal)

	// 1. XObject subdictionary (ISO 32000-1, 7.8.3 Table 33 & 8.8).
	xobjEntry := r.lookup(resDict, "XObject", "dictionary")
	if r.stopped() != nil {
		return res
	}
	switch xobjEntry.state {
	case refEntryUnknown:
		r.addGap(pageNum, "XObject", xobjEntry.why, xobjEntry.valueKind, firstNonNilRef(xobjEntry.ref, resVal.ref), derivePath(pathPrefix, "xobject", ""))
	case refEntryPresent:
		res.add(r.walkXObjectDict(pageNum, xobjEntry.val, xobjOrigin, pathPrefix, depth+1))
	}
	if r.stopped() != nil || r.truncated {
		return res
	}

	// 2. Pattern subdictionary (ISO 32000-1, 8.7 Tables 75 & 76).
	patEntry := r.lookup(resDict, "Pattern", "dictionary")
	if r.stopped() != nil {
		return res
	}
	switch patEntry.state {
	case refEntryUnknown:
		r.addGap(pageNum, "Pattern", patEntry.why, patEntry.valueKind, firstNonNilRef(patEntry.ref, resVal.ref), derivePath(pathPrefix, "pattern", ""))
	case refEntryPresent:
		res.add(r.walkPatternDict(pageNum, patEntry.val, pathPrefix, depth+1))
	}
	if r.stopped() != nil || r.truncated {
		return res
	}

	// 3. Font subdictionary — Type 3 fonts carry Resources (ISO 32000-1, 9.6.5 Table 112).
	fontEntry := r.lookup(resDict, "Font", "dictionary")
	if r.stopped() != nil {
		return res
	}
	switch fontEntry.state {
	case refEntryUnknown:
		r.addGap(pageNum, "Font", fontEntry.why, fontEntry.valueKind, firstNonNilRef(fontEntry.ref, resVal.ref), derivePath(pathPrefix, "font", ""))
	case refEntryPresent:
		res.add(r.walkFontDict(pageNum, fontEntry.val, pathPrefix, depth+1))
	}
	if r.stopped() != nil || r.truncated {
		return res
	}

	// 4. ExtGState subdictionary — SMask G and Font (Table 58 & Table 144).
	gsEntry := r.lookup(resDict, "ExtGState", "dictionary")
	if r.stopped() != nil {
		return res
	}
	switch gsEntry.state {
	case refEntryUnknown:
		r.addGap(pageNum, "ExtGState", gsEntry.why, gsEntry.valueKind, firstNonNilRef(gsEntry.ref, resVal.ref), derivePath(pathPrefix, "extgstate", ""))
	case refEntryPresent:
		res.add(r.walkExtGStateDict(pageNum, gsEntry.val, pathPrefix, depth+1))
	}
	return res
}

func (r *refXObjectReader) walkXObjectDict(pageNum int, dictVal value, origin FormXObjectOrigin, pathPrefix string, depth int) (res walkDepth) {
	proceed, skipped := r.visitedXObjDicts.enter(dictVal.ref, depth)
	if !proceed {
		return skipped
	}
	pop := r.pushOwner(&r.visitedXObjDicts, dictVal.ref)
	defer func() {
		pop()
		res = r.finishWalk(&r.visitedXObjDicts, dictVal.ref, res)
	}()
	d := r.src.newDict(dictVal)
	for _, name := range slices.Sorted(maps.Keys(dictVal.Dict)) {
		if r.stopped() != nil || r.truncated {
			return res
		}
		entry := r.lookup(d, name, "stream")
		if r.stopped() != nil {
			return res
		}
		slotPath := derivePath(pathPrefix, "xobject", name)
		switch entry.state {
		case refEntryAbsent, refEntryNull:
			continue
		case refEntryUnknown:
			r.addGap(pageNum, "XObject", entry.why, entry.valueKind, firstNonNilRef(entry.ref, dictVal.ref), slotPath)
		case refEntryPresent:
			streamDict := r.src.newDict(entry.val)
			sub := r.lookup(streamDict, "Subtype", "name")
			if r.stopped() != nil {
				return res
			}
			switch sub.state {
			case refEntryAbsent, refEntryNull:
				r.addGap(pageNum, "Subtype", WhyRefXObjectSubtypeMissing, "", firstNonNilRef(entry.ref, dictVal.ref), derivePath(slotPath, "subtype", ""))
			case refEntryUnknown:
				r.addGap(pageNum, "Subtype", sub.why, sub.valueKind, firstNonNilRef(sub.ref, entry.ref, dictVal.ref), derivePath(slotPath, "subtype", ""))
			case refEntryPresent:
				if sub.val.Name == "Form" {
					res.add(r.visitFormXObject(pageNum, entry.val, origin, slotPath, depth))
				}
			}
		}
	}
	return res
}

func (r *refXObjectReader) walkPatternDict(pageNum int, dictVal value, pathPrefix string, depth int) (res walkDepth) {
	proceed, skipped := r.visitedPatDicts.enter(dictVal.ref, depth)
	if !proceed {
		return skipped
	}
	pop := r.pushOwner(&r.visitedPatDicts, dictVal.ref)
	defer func() {
		pop()
		res = r.finishWalk(&r.visitedPatDicts, dictVal.ref, res)
	}()
	d := r.src.newDict(dictVal)
	for _, name := range slices.Sorted(maps.Keys(dictVal.Dict)) {
		if r.stopped() != nil || r.truncated {
			return res
		}
		entry := r.lookup(d, name, "stream", "dictionary")
		if r.stopped() != nil {
			return res
		}
		patPath := derivePath(pathPrefix, "pattern", name)
		switch entry.state {
		case refEntryAbsent, refEntryNull:
			continue
		case refEntryUnknown:
			r.addGap(pageNum, "Pattern", entry.why, entry.valueKind, firstNonNilRef(entry.ref, dictVal.ref), patPath)
		case refEntryPresent:
			res.add(r.walkPattern(pageNum, entry.val, dictVal.ref, patPath, depth))
		}
	}
	return res
}

func (r *refXObjectReader) walkPattern(pageNum int, patVal value, dictRef *pdf.Ref, patPath string, depth int) (res walkDepth) {
	proceed, skipped := r.visitedPatterns.enter(patVal.ref, depth)
	if !proceed {
		return skipped
	}
	pop := r.pushOwner(&r.visitedPatterns, patVal.ref)
	defer func() {
		pop()
		res = r.finishWalk(&r.visitedPatterns, patVal.ref, res)
	}()
	pDict := r.src.newDict(patVal)
	pt := r.lookup(pDict, "PatternType", "integer")
	if r.stopped() != nil {
		return res
	}
	switch pt.state {
	case refEntryAbsent, refEntryNull:
		r.addGap(pageNum, "Pattern", WhyRefXObjectPatternTypeInvalid, "", firstNonNilRef(patVal.ref, dictRef), derivePath(patPath, "type", ""))
	case refEntryUnknown:
		r.addGap(pageNum, "Pattern", pt.why, pt.valueKind, firstNonNilRef(pt.ref, patVal.ref, dictRef), derivePath(patPath, "type", ""))
	case refEntryPresent:
		if pt.val.Integer == nil {
			r.addGap(pageNum, "Pattern", WhyRefXObjectPatternTypeInvalid, "", firstNonNilRef(patVal.ref, dictRef), derivePath(patPath, "type", ""))
			return res
		}
		switch *pt.val.Integer {
		case 1: // Type 1 Tiling Pattern (stream, Table 75)
			if patVal.Kind != "stream" {
				r.addGap(pageNum, "Pattern", WhyWrongType, patVal.Kind, firstNonNilRef(patVal.ref, dictRef), derivePath(patPath, "stream", ""))
				return res
			}
			patRes := r.lookup(pDict, "Resources", "dictionary")
			if r.stopped() != nil {
				return res
			}
			switch patRes.state {
			case refEntryPresent:
				res.add(r.walkResources(pageNum, patRes.val, FormOriginPatternXObject, patPath, depth))
			case refEntryUnknown:
				r.addGap(pageNum, "Resources", patRes.why, patRes.valueKind, firstNonNilRef(patRes.ref, patVal.ref), derivePath(patPath, "res", ""))
			}
		case 2: // Type 2 Shading Pattern (dictionary, Table 76)
			gs := r.lookup(pDict, "ExtGState", "dictionary")
			if r.stopped() != nil {
				return res
			}
			gsPath := derivePath(patPath, "gs", "")
			switch gs.state {
			case refEntryPresent:
				res.add(r.walkExtGState(pageNum, gs.val, gsPath, depth))
			case refEntryUnknown:
				r.addGap(pageNum, "ExtGState", gs.why, gs.valueKind, firstNonNilRef(gs.ref, patVal.ref), gsPath)
			}
		default:
			r.addGap(pageNum, "Pattern", WhyRefXObjectPatternTypeInvalid, "", firstNonNilRef(patVal.ref, dictRef), derivePath(patPath, "type", ""))
		}
	}
	return res
}

func (r *refXObjectReader) walkFontDict(pageNum int, dictVal value, pathPrefix string, depth int) (res walkDepth) {
	proceed, skipped := r.visitedFontDicts.enter(dictVal.ref, depth)
	if !proceed {
		return skipped
	}
	pop := r.pushOwner(&r.visitedFontDicts, dictVal.ref)
	defer func() {
		pop()
		res = r.finishWalk(&r.visitedFontDicts, dictVal.ref, res)
	}()
	d := r.src.newDict(dictVal)
	for _, name := range slices.Sorted(maps.Keys(dictVal.Dict)) {
		if r.stopped() != nil || r.truncated {
			return res
		}
		entry := r.lookup(d, name, "dictionary")
		if r.stopped() != nil {
			return res
		}
		fontPath := derivePath(pathPrefix, "font", name)
		switch entry.state {
		case refEntryAbsent, refEntryNull:
			continue
		case refEntryUnknown:
			r.addGap(pageNum, "Font", entry.why, entry.valueKind, firstNonNilRef(entry.ref, dictVal.ref), fontPath)
		case refEntryPresent:
			res.add(r.walkFont(pageNum, entry.val, dictVal.ref, fontPath, depth))
		}
	}
	return res
}

func (r *refXObjectReader) walkFont(pageNum int, fontVal value, parentRef *pdf.Ref, pathPrefix string, depth int) (res walkDepth) {
	if depth >= r.limits.maxDepth {
		// Pass fontVal.ref (never parentRef) so a direct font dictionary's depth
		// gap is owned by its enclosing indirect container, never attributed to
		// parentRef inside visitedFonts.
		return r.hitDepthLimit(pageNum, "Font", &r.visitedFonts, fontVal.ref, derivePath(pathPrefix, "depth", ""))
	}
	proceed, skipped := r.visitedFonts.enter(fontVal.ref, depth)
	if !proceed {
		return skipped
	}
	pop := r.pushOwner(&r.visitedFonts, fontVal.ref)
	defer func() {
		pop()
		res = r.finishWalk(&r.visitedFonts, fontVal.ref, res)
	}()
	fDict := r.src.newDict(fontVal)
	sub := r.lookup(fDict, "Subtype", "name")
	if r.stopped() != nil {
		return res
	}
	switch sub.state {
	case refEntryAbsent, refEntryNull:
		r.addGap(pageNum, "Font", WhyRefXObjectFontSubtypeMissing, "", firstNonNilRef(fontVal.ref, parentRef), derivePath(pathPrefix, "subtype", ""))
	case refEntryUnknown:
		r.addGap(pageNum, "Font", sub.why, sub.valueKind, firstNonNilRef(sub.ref, fontVal.ref, parentRef), derivePath(pathPrefix, "subtype", ""))
	case refEntryPresent:
		if sub.val.Name == "Type3" {
			fontRes := r.lookup(fDict, "Resources", "dictionary")
			if r.stopped() != nil {
				return res
			}
			switch fontRes.state {
			case refEntryPresent:
				res.add(r.walkResources(pageNum, fontRes.val, FormOriginType3FontXObject, pathPrefix, depth))
			case refEntryUnknown:
				r.addGap(pageNum, "Resources", fontRes.why, fontRes.valueKind, firstNonNilRef(fontRes.ref, fontVal.ref, parentRef), derivePath(pathPrefix, "res", ""))
			}
		}
	}
	return res
}

func (r *refXObjectReader) walkExtGStateDict(pageNum int, dictVal value, pathPrefix string, depth int) (res walkDepth) {
	proceed, skipped := r.visitedGSDicts.enter(dictVal.ref, depth)
	if !proceed {
		return skipped
	}
	pop := r.pushOwner(&r.visitedGSDicts, dictVal.ref)
	defer func() {
		pop()
		res = r.finishWalk(&r.visitedGSDicts, dictVal.ref, res)
	}()
	d := r.src.newDict(dictVal)
	for _, name := range slices.Sorted(maps.Keys(dictVal.Dict)) {
		if r.stopped() != nil || r.truncated {
			return res
		}
		entry := r.lookup(d, name, "dictionary")
		if r.stopped() != nil {
			return res
		}
		gsPath := derivePath(pathPrefix, "gs", name)
		switch entry.state {
		case refEntryAbsent, refEntryNull:
			continue
		case refEntryUnknown:
			r.addGap(pageNum, "ExtGState", entry.why, entry.valueKind, firstNonNilRef(entry.ref, dictVal.ref), gsPath)
		case refEntryPresent:
			res.add(r.walkExtGState(pageNum, entry.val, gsPath, depth))
		}
	}
	return res
}

func (r *refXObjectReader) walkExtGState(pageNum int, gsVal value, pathPrefix string, depth int) (res walkDepth) {
	if depth >= r.limits.maxDepth {
		return r.hitDepthLimit(pageNum, "ExtGState", &r.visitedGS, gsVal.ref, derivePath(pathPrefix, "depth", ""))
	}
	proceed, skipped := r.visitedGS.enter(gsVal.ref, depth)
	if !proceed {
		return skipped
	}
	pop := r.pushOwner(&r.visitedGS, gsVal.ref)
	defer func() {
		pop()
		res = r.finishWalk(&r.visitedGS, gsVal.ref, res)
	}()
	gsDict := r.src.newDict(gsVal)

	// 1. SMask (ISO 32000-1 Table 58 & Table 144): /None or a soft-mask dictionary with G stream.
	smask := r.lookup(gsDict, "SMask", "dictionary", "name")
	if r.stopped() != nil {
		return res
	}
	smaskPath := derivePath(pathPrefix, "smask", "")
	switch smask.state {
	case refEntryUnknown:
		r.addGap(pageNum, "SMask", smask.why, smask.valueKind, firstNonNilRef(smask.ref, gsVal.ref), smaskPath)
	case refEntryPresent:
		if smask.val.Kind == "name" {
			// ISO 32000-1 Table 58: /None is the only valid name for SMask.
			if smask.val.Name != "None" {
				r.addGap(pageNum, "SMask", WhyWrongType, "name", firstNonNilRef(smask.ref, gsVal.ref), derivePath(smaskPath, "name", ""))
			}
		} else {
			res.add(r.walkSMask(pageNum, smask.val, gsVal.ref, smaskPath, depth))
		}
	}
	if r.stopped() != nil || r.truncated {
		return res
	}

	// 2. Font (ISO 32000-1 Table 58): [font size] array where font may be a Type 3 font with Resources.
	fontEntry := r.lookup(gsDict, "Font", "array")
	if r.stopped() != nil {
		return res
	}
	fontPath := derivePath(pathPrefix, "font", "")
	switch fontEntry.state {
	case refEntryUnknown:
		r.addGap(pageNum, "Font", fontEntry.why, fontEntry.valueKind, firstNonNilRef(fontEntry.ref, gsVal.ref), fontPath)
	case refEntryPresent:
		arr := fontEntry.val.Array
		if len(arr) == 0 {
			r.addGap(pageNum, "Font", WhyWrongType, "array", firstNonNilRef(fontEntry.ref, gsVal.ref), derivePath(fontPath, "empty", ""))
		} else {
			if len(arr) != 2 {
				r.addGap(pageNum, "Font", WhyWrongType, "array", firstNonNilRef(fontEntry.ref, gsVal.ref), derivePath(fontPath, "len", ""))
			}
			fontVal, fontWhy := r.resolveValue(arr[0], "dictionary")
			if r.stopped() != nil {
				return res
			}
			if fontWhy != "" {
				r.addGap(pageNum, "Font", fontWhy, fontVal.Kind, firstNonNilRef(fontVal.ref, fontEntry.ref, gsVal.ref), derivePath(fontPath, "0", ""))
			} else if fontVal.Kind != "dictionary" {
				r.addGap(pageNum, "Font", WhyWrongType, "null", firstNonNilRef(fontVal.ref, fontEntry.ref, gsVal.ref), derivePath(fontPath, "0", ""))
			} else {
				res.add(r.walkFont(pageNum, fontVal, firstNonNilRef(fontEntry.ref, gsVal.ref), fontPath, depth+1))
			}
		}
	}
	return res
}

func (r *refXObjectReader) walkSMask(pageNum int, smVal value, gsRef *pdf.Ref, smaskPath string, depth int) (res walkDepth) {
	proceed, skipped := r.visitedSMasks.enter(smVal.ref, depth)
	if !proceed {
		return skipped
	}
	pop := r.pushOwner(&r.visitedSMasks, smVal.ref)
	defer func() {
		pop()
		res = r.finishWalk(&r.visitedSMasks, smVal.ref, res)
	}()
	smDict := r.src.newDict(smVal)
	gEntry := r.lookup(smDict, "G", "stream")
	if r.stopped() != nil {
		return res
	}
	gPath := derivePath(smaskPath, "G", "")
	switch gEntry.state {
	case refEntryAbsent, refEntryNull:
		r.addGap(pageNum, "SMask", WhyRefXObjectSMaskMissingG, "", firstNonNilRef(smVal.ref, gsRef), gPath)
	case refEntryUnknown:
		r.addGap(pageNum, "SMask", gEntry.why, gEntry.valueKind, firstNonNilRef(gEntry.ref, smVal.ref, gsRef), gPath)
	case refEntryPresent:
		res.add(r.visitFormXObject(pageNum, gEntry.val, FormOriginSoftMask, smaskPath, depth+1))
	}
	return res
}

func (r *refXObjectReader) visitFormXObject(pageNum int, streamVal value, origin FormXObjectOrigin, slotPath string, depth int) (res walkDepth) {
	if depth > r.limits.maxDepth {
		return r.hitDepthLimit(pageNum, "XObject", &r.visitedFormRes, streamVal.ref, derivePath(slotPath, "depth", ""))
	}
	streamDict := r.src.newDict(streamVal)

	// Record each distinct indirect Form XObject at most once so pass/fail counts
	// are never duplicated even if nested Resources are later re-entered shallower.
	if streamVal.ref == nil || !r.recordedForms[*streamVal.ref] {
		if streamVal.ref != nil {
			r.recordedForms[*streamVal.ref] = true
		}
		// Inspect /Ref without reading any external file path or ID from its value.
		refLookup := r.lookup(streamDict, "Ref")
		if r.stopped() != nil {
			return walkDepth{}
		}
		idContent := r.formIdentityContent(origin, slotPath, streamDict)
		if r.stopped() != nil {
			return walkDepth{}
		}
		form := &FormXObject{
			Page:      pageNum,
			Origin:    origin,
			ref:       cloneRef(streamVal.ref),
			idContent: idContent,
		}
		switch refLookup.state {
		case refEntryAbsent:
			form.RefState = RefXObjectRefAbsent
		case refEntryNull:
			form.RefState = RefXObjectRefNull
		case refEntryPresent:
			form.RefState = RefXObjectRefPresent
			form.RefValueKind = refLookup.valueKind
		case refEntryUnknown:
			form.RefState = RefXObjectRefUnknown
			form.RefWhy = refLookup.why
		}
		r.out.Forms = append(r.out.Forms, form)
	}

	// Recursively walk nested Resources on this Form XObject (ISO 32000-1, Table 95),
	// using visitMemo so a depth-limited visit does not poison a shallower revisit.
	proceed, skipped := r.visitedFormRes.enter(streamVal.ref, depth)
	if !proceed {
		return skipped
	}
	pop := r.pushOwner(&r.visitedFormRes, streamVal.ref)
	defer func() {
		pop()
		res = r.finishWalk(&r.visitedFormRes, streamVal.ref, res)
	}()
	nestedRes := r.lookup(streamDict, "Resources", "dictionary")
	if r.stopped() != nil {
		return res
	}
	switch nestedRes.state {
	case refEntryPresent:
		res.add(r.walkResources(pageNum, nestedRes.val, FormOriginFormXObject, slotPath, depth+1))
	case refEntryUnknown:
		r.addGap(pageNum, "Resources", nestedRes.why, nestedRes.valueKind, firstNonNilRef(nestedRes.ref, streamVal.ref), derivePath(slotPath, "res", ""))
	}
	return res
}

// formIdentityContent derives a stable, non-private fingerprint for a Form
// XObject from its reach origin, resource/slot path, and numeric geometry
// (BBox and Matrix). It never depends on PDF object numbers and never reads Ref.
func (r *refXObjectReader) formIdentityContent(origin FormXObjectOrigin, slotPath string, d dict) string {
	var b strings.Builder
	b.WriteString(string(origin))
	b.WriteByte('|')
	b.WriteString(slotPath)
	b.WriteByte('|')
	writeNumericArray(&b, r.src, d, "BBox")
	b.WriteByte('|')
	writeNumericArray(&b, r.src, d, "Matrix")
	sum := sha256.Sum256([]byte(b.String()))
	return string(origin) + ":" + hex.EncodeToString(sum[:16])
}

func writeNumericArray(b *strings.Builder, src *source, d dict, key string) {
	if d.duplicates[key] {
		return
	}
	raw, ok := d.entries[key]
	if !ok || raw.Kind == "" {
		return
	}
	v, why := src.resolve(raw, "array")
	if why != "" || v.Kind != "array" || len(v.Array) > 6 {
		return
	}
	for i, item := range v.Array {
		if i > 0 {
			b.WriteByte(',')
		}
		num, why := src.resolve(item, "integer", "real")
		if why != "" {
			b.WriteByte('?')
			continue
		}
		if num.Kind == "integer" && num.Integer != nil {
			b.WriteString(strconv.FormatInt(*num.Integer, 10))
		} else if num.Kind == "real" {
			b.WriteString(strconv.FormatFloat(num.Number, 'g', 6, 64))
		}
	}
}

func (r *refXObjectReader) finalizeIdentities() {
	// Withdraw stale depth-limit gaps whose cut-off indirect object (or enclosing
	// indirect owner for a direct cut-off object) subsequently completed its own
	// direct subtree cleanly at a shallower depth.
	if len(r.out.Gaps) > 0 {
		r.out.Gaps = slices.DeleteFunc(r.out.Gaps, func(g ReferenceXObjectGap) bool {
			if g.Why != WhyDepthLimit || len(g.depthOwners) == 0 {
				return false
			}
			for _, owner := range g.depthOwners {
				if owner.memo.directExpanded[owner.ref] {
					return true
				}
			}
			return false
		})
	}

	hasHidden := r.truncated || len(r.out.Gaps) > 0
	type formGroup struct {
		onPage  bool
		content string
	}
	counts := make(map[formGroup]int, len(r.out.Forms))
	for _, f := range r.out.Forms {
		counts[formGroup{onPage: f.Page > 0, content: f.idContent}]++
	}
	numberMediaClips(r.out.clips, hasHidden)
	seen := make(map[formGroup]int, len(counts))
	for _, f := range r.out.Forms {
		g := formGroup{onPage: f.Page > 0, content: f.idContent}
		seen[g]++
		f.idN = seen[g]
		f.idMayMove = hasHidden || counts[g] > 1
	}

	type gapGroup struct {
		onPage  bool
		why     string
		content string
	}
	gapSeen := make(map[gapGroup]int, len(r.out.Gaps))
	for i := range r.out.Gaps {
		g := &r.out.Gaps[i]
		k := gapGroup{onPage: g.Page > 0, why: g.Why, content: g.idContent}
		gapSeen[k]++
		g.idN = gapSeen[k]
	}
}

// Locate identifies a Form XObject by its first reachable page (or document
// level if only reachable off-page) and optional indirect object reference.
func (f *FormXObject) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	if err := ctx.Err(); err != nil {
		return rule.Location{}, rule.Identity{}, err
	}
	loc := rule.Location{On: rule.OnDocument, Object: refXObjectObjectName(f.ref)}
	if f.Page > 0 {
		loc.On = rule.OnPage
		loc.Page = f.Page
	}
	return loc, rule.Identity{
		Type:    "form-xobject",
		Content: f.idContent,
		N:       max(f.idN, 1),
		MayMove: f.idMayMove,
	}, nil
}

// Locate identifies a traversal gap by its page (or document level) and
// optional indirect object reference.
func (g ReferenceXObjectGap) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	if err := ctx.Err(); err != nil {
		return rule.Location{}, rule.Identity{}, err
	}
	loc := rule.Location{On: rule.OnDocument, Object: refXObjectObjectName(g.ref)}
	if g.Page > 0 {
		loc.On = rule.OnPage
		loc.Page = g.Page
	}
	return loc, rule.Identity{
		Type:    "reference-xobject-gap",
		Content: g.idContent,
		N:       max(g.idN, 1),
		MayMove: true,
	}, nil
}

func refXObjectObjectName(ref *pdf.Ref) string {
	if ref != nil && ref.Object > 0 && ref.Generation >= 0 && ref.Generation <= maxGeneration {
		return objectName(*ref)
	}
	return ""
}

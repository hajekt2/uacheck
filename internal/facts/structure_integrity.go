package facts

import (
	"context"
	"strings"
	"unicode/utf8"

	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/rule"
)

const (
	// maxIntegrityNodes bounds the number of /K kid slots inspected in one
	// structure tree.
	maxIntegrityNodes = maxNodes
	// maxIntegrityDepth bounds element nesting depth in the structure tree.
	maxIntegrityDepth = maxDepth
	// maxParentTreeNodes bounds the total ParentTree nodes, Kids, and Nums
	// entries inspected for one document.
	maxParentTreeNodes = maxNodes
	// maxParentTreeDepth bounds /Kids nesting depth in the ParentTree number
	// tree. It exceeds typical real-world depths while still bounding pathological
	// chains.
	maxParentTreeDepth = 512

	// WhyParentTreeLimit is set when the ParentTree exceeds inspection bounds.
	WhyParentTreeLimit = "parent-tree-limit"
	// WhyParentTreeDepthLimit is set when the ParentTree /Kids exceeds maxParentTreeDepth.
	WhyParentTreeDepthLimit = "parent-tree-depth-limit"
)

// parentTreeSlotLimit bounds the cumulative number of distinct ParentTree array
// slots LookupSlot resolves for one document. It is a variable so unit tests
// can exercise the limit without allocating half a million slots.
var parentTreeSlotLimit = maxParentTreeNodes

// annotIndexEntryLimit bounds the total number of /Annots entries inspected
// across all pages when building the annotation-to-page index. It is a variable
// so unit tests can exercise the budget without allocating half a million items.
var annotIndexEntryLimit = maxNodes

// StructureIntegrity holds the structural integrity facts of a document's
// structure tree and ParentTree (ISO 32000-1:2008, 14.7.2, 14.7.4, 7.9.7).
// It is computed once per document and cached on Document.
type StructureIntegrity struct {
	CatalogUnknown bool
	CatalogRef     *pdf.Ref
	CatalogWhy     string

	RootState       State
	RootWhy         string
	RootKind        string
	RootRef         *pdf.Ref
	RootDirect      bool
	RootTypeState   State
	RootType        string
	RootTypeWhy     string
	RootTypeKind    string
	RootKWhy        string
	RootKKind       string
	RootBadKids     []*IntegrityBadKid
	RootTruncated   bool
	RootTruncateWhy string

	// Elements holds every unique structure element dictionary reached from
	// StructTreeRoot in document order.
	Elements []*IntegrityElement
	// ParentLinks holds every parent -> child structure element edge in
	// document order, including shared-child and cyclic edges.
	ParentLinks []*IntegrityParentLink
	// Gaps records unreadable or truncated branches that may hide elements,
	// parent links, or content items.
	Gaps []*IntegrityGap

	ParentTree           IntegrityParentTree
	PageTreeIncomplete   bool
	AnnotIndexIncomplete bool

	pagesByRef              map[pdf.Ref]int
	annotPages              map[pdf.Ref][]int
	unreadAnnotPages        map[int]bool
	annotIndexTruncatedFrom int

	doc        *Document
	treeByRef  map[pdf.Ref]*Element
	treeLoaded bool
}

// AnnotPageIncomplete reports whether the annotation index for the given
// 1-based page number could not be read completely (for example because that
// page's dictionary or /Annots entry was unreadable or duplicated, or because
// the annotation index hit its entry budget at or before that page).
func (si *StructureIntegrity) AnnotPageIncomplete(pageNum int) bool {
	if pageNum <= 0 {
		return si.AnnotIndexIncomplete
	}
	if si.annotIndexTruncatedFrom > 0 && pageNum >= si.annotIndexTruncatedFrom {
		return true
	}
	return si.unreadAnnotPages[pageNum]
}

// IntegrityGap records a branch whose contents could not be fully read.
type IntegrityGap struct {
	Element *IntegrityElement // nil for StructTreeRoot
	Reason  string
	// HidesElements is true when unread or truncated kids could include
	// structure elements.
	HidesElements bool
	// HidesContent is true when unread or truncated kids could include MCR,
	// numeric MCID, or OBJR content items.
	HidesContent bool
}

// IntegrityBadKid records an invalid or unreadable kid entry in /K.
type IntegrityBadKid struct {
	Owner    *IntegrityElement // nil for StructTreeRoot
	KidIndex int
	Ref      *pdf.Ref
	// Kind is the PDF syntax kind when resolved (e.g. "integer", "string",
	// "stream", "dictionary", "array").
	Kind string
	// DictType is the /Type name when Kind == "dictionary" and /Type is a name.
	DictType string
	// DictTypeKind is the /Type syntax kind when /Type has a wrong type.
	DictTypeKind string
	// Why is set for unreadable, missing, duplicate-key, or cycle cases;
	// empty for provably invalid kid types.
	Why string
}

// IntegrityElement holds the structural dictionary facts of one structure
// element (ISO 32000-1:2008, Table 323).
type IntegrityElement struct {
	Index          int // 1-based document order index
	Ref            *pdf.Ref
	Direct         bool
	Parent         *IntegrityElement // first parent that listed it; nil for top-level
	Depth          int
	ElementID      string
	Page           int // 1-based page number from own /Pg, or 0
	siblingOrdinal int // 1-based ordinal among siblings with the same SName
	pathRunes      int // rune length of full StructPath; > rule.MaxStructPath omits path

	// S entry (Required, PDF name).
	SState State
	SName  string
	SWhy   string
	SKind  string

	// Type entry (Optional; if present must be /StructElem).
	TypeState State
	TypeName  string
	TypeWhy   string
	TypeKind  string

	// P entry (Required; indirect reference to parent dictionary).
	PState  State
	PRef    *pdf.Ref
	PDirect bool
	PWhy    string
	PKind   string

	// Pg entry (Optional; indirect reference to page dictionary; required if
	// the element has integer MCID kids).
	PgState  State
	PgRef    *pdf.Ref
	PgPage   int
	PgIsPage bool
	PgDirect bool
	PgWhy    string
	PgKind   string

	// K entry issues on this element itself.
	KWhy  string
	KKind string

	BadKids      []*IntegrityBadKid
	NumericMCIDs []*IntegrityNumericMCID
	MCRKids      []*IntegrityMCR
	OBJRKids     []*IntegrityOBJR

	parentLinksSeen int
	si              *StructureIntegrity
}

// IntegrityParentLink records one parent -> child edge in the structure tree.
type IntegrityParentLink struct {
	Parent               *IntegrityElement // nil for StructTreeRoot
	ExpectedParentRef    *pdf.Ref
	ExpectedParentDirect bool
	Child                *IntegrityElement
	KidIndex             int
	ChildOrdinal         int // 1-based ordinal among links targeting Child
	IsCycle              bool
	IsShared             bool
	IsDuplicateInParent  bool
}

// IntegrityNumericMCID is an integer marked-content identifier in an element's /K.
type IntegrityNumericMCID struct {
	Owner     *IntegrityElement
	KidIndex  int
	MCID      int64
	ValidMCID bool
}

// IntegrityMCR is a marked-content reference dictionary in an element's /K
// (ISO 32000-1:2008, Table 324).
type IntegrityMCR struct {
	Owner    *IntegrityElement
	KidIndex int
	Ref      *pdf.Ref

	TypeState State
	TypeName  string
	TypeWhy   string
	TypeKind  string

	MCIDState State
	MCID      int64
	MCIDValid bool
	MCIDWhy   string
	MCIDKind  string

	PgState  State
	PgRef    *pdf.Ref
	PgPage   int
	PgIsPage bool
	PgDirect bool
	PgWhy    string
	PgKind   string

	StmState  State
	StmRef    *pdf.Ref
	StmDirect bool
	StmWhy    string
	StmKind   string
}

// OBJRTargetClass classifies the object referenced by an OBJR dictionary's /Obj.
type OBJRTargetClass int

const (
	OBJRTargetOther OBJRTargetClass = iota
	OBJRTargetAnnotation
	OBJRTargetXObject
)

// IntegrityOBJR is an object reference dictionary in an element's /K
// (ISO 32000-1:2008, Table 325).
type IntegrityOBJR struct {
	Owner    *IntegrityElement
	KidIndex int
	Ref      *pdf.Ref

	TypeState State
	TypeName  string
	TypeWhy   string
	TypeKind  string

	ObjState  State
	ObjRef    *pdf.Ref
	ObjDirect bool
	ObjKind   string
	ObjWhy    string

	PgState  State
	PgRef    *pdf.Ref
	PgPage   int
	PgIsPage bool
	PgDirect bool
	PgWhy    string
	PgKind   string

	TargetClass            OBJRTargetClass
	TargetClassUnknown     bool
	TargetClassWhy         string
	TargetStructParent     *ParentKeyInfo
	TargetHasStructParents bool
	AnnotPages             []int
}

// ParentKeyInfo holds a resolved /StructParents or /StructParent integer key on
// a page, content stream, or referenced object.
type ParentKeyInfo struct {
	State State
	Key   int64
	Why   string
	Kind  string
	Ref   *pdf.Ref
	Page  int // 1-based page number when owner is a document page
}

// ParentTreeIssueKind classifies a structural defect or unread gap inside the
// ParentTree number tree (ISO 32000-1:2008, 7.9.7).
type ParentTreeIssueKind int

const (
	ParentTreeIssueCycle ParentTreeIssueKind = iota + 1
	ParentTreeIssueSharedKid
	ParentTreeIssueKidsWrongType
	ParentTreeIssueKidWrongType
	ParentTreeIssueNumsWrongType
	ParentTreeIssueNumsOddLength
	ParentTreeIssueKeyWrongType
	ParentTreeIssueDuplicateKey
	ParentTreeIssueKeysNotAscending
	ParentTreeIssueUndecided
)

// ParentTreeIssue records one structural defect or unread gap inside ParentTree.
type ParentTreeIssue struct {
	Kind      ParentTreeIssueKind
	Why       string
	ValueKind string
	NodeRef   *pdf.Ref
	Key       int64
	HasKey    bool
	PrevKey   int64
	HasPrev   bool
}

// ParentTreeEntry is one resolved entry stored under an integer key in ParentTree.
type ParentTreeEntry struct {
	Key       int64
	Duplicate bool
	State     State
	Why       string
	Kind      string
	Ref       *pdf.Ref
	Direct    bool
	ArrayLen  int

	raw      pdf.SyntaxValue
	arrayRaw []pdf.SyntaxValue
	slots    *parentTreeArraySlots
	resolved bool
}

type parentTreeArraySlots struct {
	resolved map[int]ParentTreeSlot
}

// ParentTreeSlot is one resolved element of a ParentTree array entry.
type ParentTreeSlot struct {
	State  State
	Why    string
	Kind   string
	Ref    *pdf.Ref
	Direct bool
}

// IntegrityParentTree holds the parsed ParentTree number tree and cached
// StructParents keys for pages and content streams.
type IntegrityParentTree struct {
	State           State
	Ref             *pdf.Ref
	Why             string
	Kind            string
	HasContentItems bool
	NodesVisited    int
	Truncated       bool
	TruncateWhy     string
	Incomplete      bool // true when unreadable/truncated branches could hide keys
	Issues          []ParentTreeIssue
	Entries         map[int64]*ParentTreeEntry

	PageStructParents   map[pdf.Ref]*ParentKeyInfo
	StreamStructParents map[pdf.Ref]*ParentKeyInfo

	doc             *pdf.Document
	generations     map[int]int
	arraySlotCaches map[pdf.Ref]*parentTreeArraySlots
	slotsResolved   int
}

// LookupEntry resolves and caches the ParentTree entry for key. Array slots are
// resolved lazily by LookupSlot so sparse or null-padded page arrays only pay
// for MCIDs actually referenced by structure elements. A canceled context
// returns an error without mutating or poisoning the cached entry.
func (pt *IntegrityParentTree) LookupEntry(ctx context.Context, key int64) (*ParentTreeEntry, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	entry, ok := pt.Entries[key]
	if !ok {
		return nil, false, nil
	}
	if entry.resolved || entry.Duplicate {
		return entry, true, nil
	}
	if pt.doc == nil {
		return &ParentTreeEntry{Key: key, State: Unknown, Why: WhyMissing}, true, nil
	}

	src := &source{ctx: ctx, doc: pt.doc, generations: pt.generations}
	resolved := ParentTreeEntry{Key: entry.Key, raw: entry.raw}
	var newArrayRef *pdf.Ref
	var newArrayCache *parentTreeArraySlots

	v, why := src.resolve(entry.raw)
	if err := src.stopped(); err != nil {
		return nil, false, err
	}
	switch {
	case why != "":
		resolved.State, resolved.Why = Unknown, why
	case v.Kind == "":
		resolved.State = Absent
	case v.Kind == "array":
		resolved.State, resolved.Kind = Present, "array"
		resolved.Ref = cloneRef(v.ref)
		resolved.Direct = v.ref == nil
		resolved.ArrayLen = len(v.Array)
		resolved.arrayRaw = v.Array
		if v.ref != nil {
			if cached, hit := pt.arraySlotCaches[*v.ref]; hit {
				resolved.slots = cached
			} else {
				newArrayRef = cloneRef(v.ref)
				newArrayCache = &parentTreeArraySlots{}
				resolved.slots = newArrayCache
			}
		} else {
			resolved.slots = &parentTreeArraySlots{}
		}
	default:
		resolved.State, resolved.Kind = Present, v.Kind
		resolved.Ref = cloneRef(v.ref)
		resolved.Direct = v.ref == nil
	}

	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if pt.generations == nil && src.generations != nil {
		pt.generations = src.generations
	}
	if newArrayRef != nil {
		if pt.arraySlotCaches == nil {
			pt.arraySlotCaches = map[pdf.Ref]*parentTreeArraySlots{}
		}
		pt.arraySlotCaches[*newArrayRef] = newArrayCache
	}
	resolved.resolved = true
	*entry = resolved
	return entry, true, nil
}

// LookupSlot resolves and caches one slot of a resolved ParentTree array entry.
// Shared indirect arrays share a single slot cache by reference, and total
// distinct slots resolved across all lookups are bounded by parentTreeSlotLimit.
// A canceled context returns an error without mutating or poisoning the cache.
func (pt *IntegrityParentTree) LookupSlot(ctx context.Context, entry *ParentTreeEntry, index int) (ParentTreeSlot, bool, error) {
	if err := ctx.Err(); err != nil {
		return ParentTreeSlot{}, false, err
	}
	if entry == nil || entry.State != Present || entry.Kind != "array" || index < 0 || index >= entry.ArrayLen {
		return ParentTreeSlot{}, false, nil
	}
	if entry.slots != nil {
		if cached, hit := entry.slots.resolved[index]; hit {
			return cached, true, nil
		}
	}
	if pt.slotsResolved >= parentTreeSlotLimit {
		return ParentTreeSlot{State: Unknown, Why: WhyParentTreeLimit}, true, nil
	}
	if pt.doc == nil {
		return ParentTreeSlot{State: Unknown, Why: WhyMissing}, true, nil
	}

	src := &source{ctx: ctx, doc: pt.doc, generations: pt.generations}
	sv, swhy := src.resolve(entry.arrayRaw[index])
	if err := src.stopped(); err != nil {
		return ParentTreeSlot{}, false, err
	}
	slot := ParentTreeSlot{Kind: sv.Kind, Ref: cloneRef(sv.ref)}
	switch {
	case swhy != "":
		slot.State, slot.Why = Unknown, swhy
	case sv.Kind == "":
		slot.State = Absent
	default:
		slot.State = Present
		slot.Direct = sv.ref == nil
	}
	if err := ctx.Err(); err != nil {
		return ParentTreeSlot{}, false, err
	}
	if pt.generations == nil && src.generations != nil {
		pt.generations = src.generations
	}
	if entry.slots == nil {
		entry.slots = &parentTreeArraySlots{}
	}
	if entry.slots.resolved == nil {
		entry.slots.resolved = map[int]ParentTreeSlot{}
	}
	entry.slots.resolved[index] = slot
	pt.slotsResolved++
	return slot, true, nil
}

// StructureIntegrity returns the document's cached structure-tree and
// ParentTree integrity facts, computed once on first use. A canceled context
// returns an error without caching partial facts.
func (d *Document) StructureIntegrity(ctx context.Context) (*StructureIntegrity, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if d == nil || d.PDF == nil {
		return &StructureIntegrity{CatalogUnknown: true, RootState: Unknown, RootWhy: WhyMissing}, nil
	}
	if d.structureIntegrity != nil {
		return d.structureIntegrity, nil
	}
	si, err := buildStructureIntegrity(ctx, d)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d.structureIntegrity = si
	return si, nil
}

func buildStructureIntegrity(ctx context.Context, d *Document) (*StructureIntegrity, error) {
	src := &source{ctx: ctx, doc: d.PDF}
	si := &StructureIntegrity{
		doc:        d,
		pagesByRef: make(map[pdf.Ref]int, len(d.PDF.Pages)),
		ParentTree: IntegrityParentTree{
			Entries:             map[int64]*ParentTreeEntry{},
			PageStructParents:   map[pdf.Ref]*ParentKeyInfo{},
			StreamStructParents: map[pdf.Ref]*ParentKeyInfo{},
			doc:                 d.PDF,
		},
	}
	for i, page := range d.PDF.Pages {
		si.pagesByRef[page.ObjectRef] = i + 1
	}

	if d.PDF.CatalogRef == nil {
		si.CatalogUnknown = true
		si.CatalogWhy = WhyMissing
		si.RootState = Unknown
		si.RootWhy = WhyMissing
		return si, nil
	}

	catalog, why := src.resolve(reference(*d.PDF.CatalogRef), "dictionary")
	if err := src.stopped(); err != nil {
		return nil, err
	}
	switch {
	case why == "" && catalog.Kind == "":
		why = WhyMissing
	case why == WhyWrongType:
		why = WhyUnreadable
	}
	if why != "" {
		si.CatalogUnknown = true
		si.CatalogRef = cloneRef(catalog.ref)
		si.CatalogWhy = why
		si.RootState = Unknown
		si.RootWhy = why
		return si, nil
	}

	catDict := src.newDict(catalog)
	rootVal, why := src.get(catDict, "StructTreeRoot")
	if err := src.stopped(); err != nil {
		return nil, err
	}
	switch {
	case why != "":
		si.RootState = Unknown
		si.RootWhy = why
		si.RootRef = cloneRef(rootVal.ref)
		return si, nil
	case rootVal.Kind == "":
		si.RootState = Absent
		return si, nil
	case rootVal.Kind != "dictionary":
		si.RootState = Unknown
		si.RootWhy = WhyWrongType
		si.RootKind = rootVal.Kind
		si.RootRef = cloneRef(rootVal.ref)
		return si, nil
	}

	si.RootState = Present
	si.RootRef = cloneRef(rootVal.ref)
	si.RootDirect = rootVal.ref == nil
	rootDict := src.newDict(rootVal)

	// Check StructTreeRoot /Type (Table 322: Required, /StructTreeRoot).
	rt, rtWhy := src.get(rootDict, "Type")
	if err := src.stopped(); err != nil {
		return nil, err
	}
	switch {
	case rtWhy != "":
		si.RootTypeState, si.RootTypeWhy = Unknown, rtWhy
	case rt.Kind == "":
		si.RootTypeState = Absent
	case rt.Kind == "name":
		si.RootTypeState, si.RootType = Present, rt.Name
	default:
		si.RootTypeState, si.RootTypeWhy, si.RootTypeKind = Unknown, WhyWrongType, rt.Kind
	}

	b := &integrityBuilder{
		source:           src,
		si:               si,
		catDict:          catDict,
		elemByRef:        map[pdf.Ref]*IntegrityElement{},
		onPathElem:       map[pdf.Ref]bool{},
		onPathArr:        map[pdf.Ref]bool{},
		siblingCnts:      map[*IntegrityElement]map[string]int{},
		escapedNameRunes: map[string]int{},
	}

	b.walkStructure(rootDict)
	if err := src.stopped(); err != nil {
		return nil, err
	}

	b.readParentTree(rootDict)
	if err := src.stopped(); err != nil {
		return nil, err
	}

	b.populateContentTargets()
	if err := src.stopped(); err != nil {
		return nil, err
	}

	si.ParentTree.generations = src.generations
	return si, nil
}

type integrityFrame struct {
	owner      *IntegrityElement // nil for StructTreeRoot
	depth      int
	kids       []pdf.SyntaxValue
	kidOffset  int
	nextIndex  int
	arrRef     *pdf.Ref
	elemRef    *pdf.Ref
	closesElem bool
	seenKids   map[pdf.Ref]bool // element refs already seen directly under this owner
}

type integrityBuilder struct {
	*source
	si               *StructureIntegrity
	catDict          dict
	elemByRef        map[pdf.Ref]*IntegrityElement
	onPathElem       map[pdf.Ref]bool
	onPathArr        map[pdf.Ref]bool
	siblingCnts      map[*IntegrityElement]map[string]int
	escapedNameRunes map[string]int
	nodes            int
	stack            []integrityFrame
	annotBuilt       bool
}

func (b *integrityBuilder) walkStructure(rootDict dict) {
	if b.si.RootRef != nil {
		b.onPathElem[*b.si.RootRef] = true
	}
	b.pushK(nil, 0, rootDict, nil)
	for len(b.stack) > 0 && b.stopped() == nil {
		f := &b.stack[len(b.stack)-1]
		if f.nextIndex >= len(f.kids) {
			b.popFrame()
			continue
		}
		if b.nodes >= maxIntegrityNodes {
			if f.owner == nil {
				b.si.RootTruncated = true
				b.si.RootTruncateWhy = WhyNodeLimit
			}
			b.si.Gaps = append(b.si.Gaps, &IntegrityGap{
				Element:       f.owner,
				Reason:        WhyNodeLimit,
				HidesElements: true,
				HidesContent:  true,
			})
			f.nextIndex = len(f.kids)
			continue
		}
		kidIndex := f.kidOffset + f.nextIndex
		rawKid := f.kids[f.nextIndex]
		f.nextIndex++
		b.nodes++
		b.visitKid(f, kidIndex, rawKid)
	}
	if b.si.RootRef != nil {
		delete(b.onPathElem, *b.si.RootRef)
	}
}

func (b *integrityBuilder) popFrame() {
	f := b.stack[len(b.stack)-1]
	b.stack = b.stack[:len(b.stack)-1]
	if f.arrRef != nil {
		delete(b.onPathArr, *f.arrRef)
	}
	if f.closesElem && f.elemRef != nil {
		delete(b.onPathElem, *f.elemRef)
	}
}

func (b *integrityBuilder) pushK(owner *IntegrityElement, depth int, d dict, elemRef *pdf.Ref) {
	kVal, kWhy := b.get(d, "K")
	if b.stopped() != nil {
		return
	}
	if kWhy != "" {
		if owner == nil {
			b.si.RootKWhy = kWhy
		} else {
			owner.KWhy = kWhy
		}
		b.si.Gaps = append(b.si.Gaps, &IntegrityGap{
			Element:       owner,
			Reason:        kWhy,
			HidesElements: true,
			HidesContent:  true,
		})
		if elemRef != nil {
			delete(b.onPathElem, *elemRef)
		}
		return
	}
	if kVal.Kind == "" {
		if elemRef != nil {
			delete(b.onPathElem, *elemRef)
		}
		return
	}
	if depth > maxIntegrityDepth {
		if owner == nil {
			b.si.RootTruncated = true
			b.si.RootTruncateWhy = WhyDepthLimit
		}
		b.si.Gaps = append(b.si.Gaps, &IntegrityGap{
			Element:       owner,
			Reason:        WhyDepthLimit,
			HidesElements: true,
			HidesContent:  true,
		})
		if elemRef != nil {
			delete(b.onPathElem, *elemRef)
		}
		return
	}
	if kVal.Kind == "array" {
		if kVal.ref != nil {
			if b.onPathArr[*kVal.ref] {
				b.addBadKid(owner, &IntegrityBadKid{Owner: owner, KidIndex: 0, Ref: cloneRef(kVal.ref), Kind: "array", Why: WhyKidLoop})
				b.si.Gaps = append(b.si.Gaps, &IntegrityGap{
					Element:       owner,
					Reason:        WhyKidLoop,
					HidesElements: true,
					HidesContent:  true,
				})
				if elemRef != nil {
					delete(b.onPathElem, *elemRef)
				}
				return
			}
			b.onPathArr[*kVal.ref] = true
		}
		b.stack = append(b.stack, integrityFrame{
			owner:      owner,
			depth:      depth,
			kids:       kVal.Array,
			arrRef:     cloneRef(kVal.ref),
			elemRef:    elemRef,
			closesElem: true,
			seenKids:   map[pdf.Ref]bool{},
		})
		return
	}
	b.stack = append(b.stack, integrityFrame{
		owner:      owner,
		depth:      depth,
		kids:       []pdf.SyntaxValue{d.entries["K"]},
		elemRef:    elemRef,
		closesElem: true,
		seenKids:   map[pdf.Ref]bool{},
	})
}

func (b *integrityBuilder) addBadKid(owner *IntegrityElement, bk *IntegrityBadKid) {
	if owner == nil {
		b.si.RootBadKids = append(b.si.RootBadKids, bk)
	} else {
		owner.BadKids = append(owner.BadKids, bk)
	}
}

func (b *integrityBuilder) visitKid(f *integrityFrame, kidIndex int, raw pdf.SyntaxValue) {
	v, why := b.resolve(raw)
	if b.stopped() != nil {
		return
	}
	if why != "" {
		b.addBadKid(f.owner, &IntegrityBadKid{Owner: f.owner, KidIndex: kidIndex, Ref: cloneRef(v.ref), Why: why})
		b.si.Gaps = append(b.si.Gaps, &IntegrityGap{
			Element:       f.owner,
			Reason:        why,
			HidesElements: true,
			HidesContent:  true,
		})
		return
	}
	if v.Kind == "" {
		// Null entry in /K: treat as absent per ISO 32000-1, 7.3.7.
		return
	}
	if f.owner == nil {
		// StructTreeRoot /K may contain only structure elements (Table 322).
		if v.Kind == "array" {
			// Nested array under /K is not allowed by Table 322 and may hide
			// structure elements or content items inside it.
			b.addBadKid(nil, &IntegrityBadKid{Owner: nil, KidIndex: kidIndex, Ref: cloneRef(v.ref), Kind: "array"})
			b.si.Gaps = append(b.si.Gaps, &IntegrityGap{
				Element:       nil,
				Reason:        "nested-k-array",
				HidesElements: true,
				HidesContent:  true,
			})
			return
		}
		if v.Kind != "dictionary" {
			b.addBadKid(nil, &IntegrityBadKid{Owner: nil, KidIndex: kidIndex, Ref: cloneRef(v.ref), Kind: v.Kind})
			return
		}
		kd := b.newDict(v)
		tv, tWhy := b.get(kd, "Type")
		if b.stopped() != nil {
			return
		}
		if tWhy == "" && tv.Kind == "name" && (tv.Name == "MCR" || tv.Name == "OBJR") {
			b.addBadKid(nil, &IntegrityBadKid{Owner: nil, KidIndex: kidIndex, Ref: cloneRef(v.ref), Kind: "dictionary", DictType: tv.Name})
			if hasRawKey(kd, "K") || hasRawKey(kd, "S") || hasRawKey(kd, "P") {
				b.si.Gaps = append(b.si.Gaps, &IntegrityGap{
					Element:       nil,
					Reason:        "invalid-kid-subtree",
					HidesElements: true,
					HidesContent:  true,
				})
			}
			return
		}
		b.visitElementKid(f, kidIndex, kd, cloneRef(v.ref))
		return
	}

	switch v.Kind {
	case "integer":
		if v.Integer == nil {
			b.addBadKid(f.owner, &IntegrityBadKid{Owner: f.owner, KidIndex: kidIndex, Ref: cloneRef(v.ref), Kind: "integer"})
			return
		}
		mcid := *v.Integer
		valid := mcid >= 0 && int64(int(mcid)) == mcid
		f.owner.NumericMCIDs = append(f.owner.NumericMCIDs, &IntegrityNumericMCID{
			Owner:     f.owner,
			KidIndex:  kidIndex,
			MCID:      mcid,
			ValidMCID: valid,
		})
		b.si.ParentTree.HasContentItems = true
	case "array":
		// Nested array inside /K is outside Table 323. Report as invalid kid,
		// do not loop on self-referencing arrays, and record a gap unless the
		// repeated array is the current frame's own /K array.
		bk := &IntegrityBadKid{Owner: f.owner, KidIndex: kidIndex, Ref: cloneRef(v.ref), Kind: "array"}
		sameFrameArr := v.ref != nil && f.arrRef != nil && *v.ref == *f.arrRef
		if v.ref != nil && b.onPathArr[*v.ref] {
			bk.Why = WhyKidLoop
		}
		if !sameFrameArr {
			reason := "nested-k-array"
			if bk.Why == WhyKidLoop {
				reason = WhyKidLoop
			}
			b.si.Gaps = append(b.si.Gaps, &IntegrityGap{
				Element:       f.owner,
				Reason:        reason,
				HidesElements: true,
				HidesContent:  true,
			})
		}
		b.addBadKid(f.owner, bk)
	case "dictionary":
		b.visitDictKid(f, kidIndex, b.newDict(v), cloneRef(v.ref))
	default:
		b.addBadKid(f.owner, &IntegrityBadKid{Owner: f.owner, KidIndex: kidIndex, Ref: cloneRef(v.ref), Kind: v.Kind})
	}
}

func hasRawKey(d dict, key string) bool {
	_, ok := d.entries[key]
	return ok
}

func (b *integrityBuilder) visitDictKid(f *integrityFrame, kidIndex int, kd dict, ref *pdf.Ref) {
	tv, tWhy := b.get(kd, "Type")
	if b.stopped() != nil {
		return
	}
	if tWhy != "" {
		b.addBadKid(f.owner, &IntegrityBadKid{Owner: f.owner, KidIndex: kidIndex, Ref: ref, Kind: "dictionary", Why: tWhy})
		b.si.Gaps = append(b.si.Gaps, &IntegrityGap{
			Element:       f.owner,
			Reason:        tWhy,
			HidesElements: true,
			HidesContent:  true,
		})
		return
	}

	hasS := hasRawKey(kd, "S")
	hasMCID := hasRawKey(kd, "MCID")
	hasStm := hasRawKey(kd, "Stm") || hasRawKey(kd, "StmOwn")
	hasObj := hasRawKey(kd, "Obj")

	switch {
	case tv.Kind == "name" && tv.Name == "StructElem":
		b.visitElementKid(f, kidIndex, kd, ref)
	case tv.Kind == "name" && tv.Name == "MCR":
		b.visitMCRKid(f.owner, kidIndex, kd, ref, Present, tv.Name, "", "")
	case tv.Kind == "name" && tv.Name == "OBJR":
		b.visitOBJRKid(f.owner, kidIndex, kd, ref, Present, tv.Name, "", "")
	case tv.Kind == "name":
		// Wrong /Type name: classify by signature keys if unambiguous.
		switch {
		case hasS:
			b.visitElementKid(f, kidIndex, kd, ref)
		case (hasMCID || hasStm) && !hasObj:
			b.visitMCRKid(f.owner, kidIndex, kd, ref, Present, tv.Name, "", "")
		case hasObj && !hasMCID:
			b.visitOBJRKid(f.owner, kidIndex, kd, ref, Present, tv.Name, "", "")
		default:
			b.addBadKid(f.owner, &IntegrityBadKid{Owner: f.owner, KidIndex: kidIndex, Ref: ref, Kind: "dictionary", DictType: tv.Name})
			if hasRawKey(kd, "K") || hasRawKey(kd, "P") || hasMCID || hasStm || hasObj {
				b.si.Gaps = append(b.si.Gaps, &IntegrityGap{
					Element:       f.owner,
					Reason:        "invalid-kid-subtree",
					HidesElements: true,
					HidesContent:  true,
				})
			}
		}
	case tv.Kind == "":
		// Absent or null /Type: Table 323 makes /Type optional on StructElem,
		// while Tables 324 and 325 require /Type on MCR and OBJR.
		switch {
		case (hasMCID || hasStm) && !hasS && !hasObj:
			b.visitMCRKid(f.owner, kidIndex, kd, ref, Absent, "", "", "")
		case hasObj && !hasS && !hasMCID:
			b.visitOBJRKid(f.owner, kidIndex, kd, ref, Absent, "", "", "")
		default:
			b.visitElementKid(f, kidIndex, kd, ref)
		}
	default:
		// Wrong-type /Type (e.g. integer).
		switch {
		case hasS:
			b.visitElementKid(f, kidIndex, kd, ref)
		case (hasMCID || hasStm) && !hasObj:
			b.visitMCRKid(f.owner, kidIndex, kd, ref, Unknown, "", WhyWrongType, tv.Kind)
		case hasObj && !hasMCID:
			b.visitOBJRKid(f.owner, kidIndex, kd, ref, Unknown, "", WhyWrongType, tv.Kind)
		default:
			b.addBadKid(f.owner, &IntegrityBadKid{Owner: f.owner, KidIndex: kidIndex, Ref: ref, Kind: "dictionary", DictTypeKind: tv.Kind})
			if hasRawKey(kd, "K") || hasRawKey(kd, "P") || hasMCID || hasStm || hasObj {
				b.si.Gaps = append(b.si.Gaps, &IntegrityGap{
					Element:       f.owner,
					Reason:        "invalid-kid-subtree",
					HidesElements: true,
					HidesContent:  true,
				})
			}
		}
	}
}

func (b *integrityBuilder) visitElementKid(f *integrityFrame, kidIndex int, kd dict, ref *pdf.Ref) {
	expectedParentRef := b.si.RootRef
	expectedParentDirect := b.si.RootDirect
	if f.owner != nil {
		expectedParentRef = f.owner.Ref
		expectedParentDirect = f.owner.Direct
	}

	if ref != nil {
		// Check if ref is StructTreeRoot itself (a direct cycle back to root).
		if b.si.RootRef != nil && *ref == *b.si.RootRef {
			b.addBadKid(f.owner, &IntegrityBadKid{Owner: f.owner, KidIndex: kidIndex, Ref: ref, Kind: "dictionary", Why: WhyKidLoop})
			return
		}
		if existing, seen := b.elemByRef[*ref]; seen {
			isCycle := b.onPathElem[*ref]
			isDup := f.seenKids[*ref]
			f.seenKids[*ref] = true
			existing.parentLinksSeen++
			b.si.ParentLinks = append(b.si.ParentLinks, &IntegrityParentLink{
				Parent:               f.owner,
				ExpectedParentRef:    expectedParentRef,
				ExpectedParentDirect: expectedParentDirect,
				Child:                existing,
				KidIndex:             kidIndex,
				ChildOrdinal:         existing.parentLinksSeen,
				IsCycle:              isCycle,
				IsShared:             !isCycle && existing.Parent != f.owner,
				IsDuplicateInParent:  isDup,
			})
			if isCycle {
				b.addBadKid(f.owner, &IntegrityBadKid{Owner: f.owner, KidIndex: kidIndex, Ref: ref, Kind: "dictionary", Why: WhyKidLoop})
			}
			return
		}
		f.seenKids[*ref] = true
	}

	elem := &IntegrityElement{
		Index:           len(b.si.Elements) + 1,
		Ref:             ref,
		Direct:          ref == nil,
		Parent:          f.owner,
		Depth:           f.depth,
		parentLinksSeen: 1,
		si:              b.si,
	}

	// Read /S (Required, name).
	sv, sWhy := b.get(kd, "S")
	if b.stopped() != nil {
		return
	}
	switch {
	case sWhy != "":
		elem.SState, elem.SWhy = Unknown, sWhy
	case sv.Kind == "":
		elem.SState = Absent
	case sv.Kind == "name":
		if len(sv.Name) > maxName {
			elem.SState, elem.SName, elem.SWhy = Unknown, sv.Name[:maxName], WhyLongName
		} else {
			elem.SState, elem.SName = Present, sv.Name
		}
	default:
		elem.SState, elem.SWhy, elem.SKind = Unknown, WhyWrongType, sv.Kind
	}

	// Read /Type (Optional, name /StructElem).
	tv, tWhy := b.get(kd, "Type")
	if b.stopped() != nil {
		return
	}
	switch {
	case tWhy != "":
		elem.TypeState, elem.TypeWhy = Unknown, tWhy
	case tv.Kind == "":
		elem.TypeState = Absent
	case tv.Kind == "name":
		elem.TypeState, elem.TypeName = Present, tv.Name
	default:
		elem.TypeState, elem.TypeWhy, elem.TypeKind = Unknown, WhyWrongType, tv.Kind
	}

	// Read /P (Required, indirect reference to parent dictionary).
	pv, pWhy := b.get(kd, "P")
	if b.stopped() != nil {
		return
	}
	switch {
	case pWhy != "":
		elem.PState, elem.PWhy = Unknown, pWhy
	case pv.Kind == "":
		elem.PState = Absent
	case pv.Kind == "dictionary":
		elem.PState = Present
		elem.PRef = cloneRef(pv.ref)
		elem.PDirect = pv.ref == nil
	default:
		elem.PState, elem.PWhy, elem.PKind = Unknown, WhyWrongType, pv.Kind
	}

	// Read /Pg (Optional, indirect reference to page dictionary).
	elem.PgState, elem.PgRef, elem.PgPage, elem.PgIsPage, elem.PgDirect, elem.PgWhy, elem.PgKind = b.readPageEntry(kd)
	if b.stopped() != nil {
		return
	}
	elem.Page = elem.PgPage

	// Read /ID (Optional byte string for location display).
	idVal, idWhy := b.get(kd, "ID", "string")
	if b.stopped() != nil {
		return
	}
	if idWhy == "" && idVal.Kind == "string" {
		elem.ElementID = elementID(Entry{State: Present, Value: string(idVal.Bytes)})
	}

	// Compute bounded StructPath for fallback location.
	b.assignStructPath(elem)

	b.si.Elements = append(b.si.Elements, elem)
	if ref != nil {
		b.elemByRef[*ref] = elem
		b.onPathElem[*ref] = true
	}
	b.si.ParentLinks = append(b.si.ParentLinks, &IntegrityParentLink{
		Parent:               f.owner,
		ExpectedParentRef:    expectedParentRef,
		ExpectedParentDirect: expectedParentDirect,
		Child:                elem,
		KidIndex:             kidIndex,
		ChildOrdinal:         1,
	})

	b.pushK(elem, f.depth+1, kd, ref)
}

func (b *integrityBuilder) assignStructPath(elem *IntegrityElement) {
	name := elem.SName
	counts := b.siblingCnts[elem.Parent]
	if counts == nil {
		counts = map[string]int{}
		b.siblingCnts[elem.Parent] = counts
	}
	counts[name]++
	elem.siblingOrdinal = counts[name]
	nameRunes, ok := b.escapedNameRunes[name]
	if !ok {
		nameRunes = utf8.RuneCountInString(rule.EscapeName(name))
		b.escapedNameRunes[name] = nameRunes
	}
	length := nameRunes + 3 + decimalDigits(elem.siblingOrdinal) // "/<escaped>[<ordinal>]"
	if elem.Parent != nil {
		length += elem.Parent.pathRunes
	}
	elem.pathRunes = length
}

func decimalDigits(n int) int {
	if n < 10 {
		return 1
	}
	d := 0
	for n > 0 {
		d++
		n /= 10
	}
	return d
}

// StructPath returns the element's bounded structural path (e.g.
// "/Document[1]/P[2]"), materialized lazily, or "" if the path exceeds
// rule.MaxStructPath runes.
func (e *IntegrityElement) StructPath() string {
	if e == nil || e.pathRunes <= 0 || e.pathRunes > rule.MaxStructPath {
		return ""
	}
	var chain []*IntegrityElement
	for cur := e; cur != nil; cur = cur.Parent {
		chain = append(chain, cur)
	}
	var b strings.Builder
	b.Grow(e.pathRunes)
	for i := len(chain) - 1; i >= 0; i-- {
		cur := chain[i]
		b.WriteString(rule.StructPathStep(cur.SName, cur.siblingOrdinal))
	}
	return b.String()
}

func (b *integrityBuilder) readPageEntry(d dict) (state State, ref *pdf.Ref, pageNum int, isPage, direct bool, why, kind string) {
	pv, pWhy := b.get(d, "Pg")
	if b.stopped() != nil {
		return Unknown, nil, 0, false, false, "", ""
	}
	switch {
	case pWhy != "":
		return Unknown, cloneRef(pv.ref), 0, false, false, pWhy, ""
	case pv.Kind == "":
		return Absent, nil, 0, false, false, "", ""
	case pv.Kind != "dictionary":
		return Unknown, cloneRef(pv.ref), 0, false, false, WhyWrongType, pv.Kind
	}
	if pv.ref == nil {
		return Present, nil, 0, false, true, "", "dictionary"
	}
	ref = cloneRef(pv.ref)
	if num, ok := b.si.pagesByRef[*ref]; ok {
		return Present, ref, num, true, false, "", "dictionary"
	}
	pd := b.newDict(pv)
	tv, tWhy := b.get(pd, "Type")
	if b.stopped() != nil {
		return Unknown, ref, 0, false, false, "", ""
	}
	if tWhy != "" {
		return Unknown, ref, 0, false, false, tWhy, ""
	}
	if tv.Kind == "name" && tv.Name == "Page" {
		return Present, ref, 0, true, false, "", "dictionary"
	}
	return Present, ref, 0, false, false, "", "dictionary"
}

func (b *integrityBuilder) visitMCRKid(owner *IntegrityElement, kidIndex int, kd dict, ref *pdf.Ref, typeState State, typeName, typeWhy, typeKind string) {
	if hasRawKey(kd, "K") {
		b.si.Gaps = append(b.si.Gaps, &IntegrityGap{
			Element:       owner,
			Reason:        "invalid-kid-subtree",
			HidesElements: true,
			HidesContent:  true,
		})
	}
	mcr := &IntegrityMCR{
		Owner:     owner,
		KidIndex:  kidIndex,
		Ref:       ref,
		TypeState: typeState,
		TypeName:  typeName,
		TypeWhy:   typeWhy,
		TypeKind:  typeKind,
	}

	mv, mWhy := b.get(kd, "MCID")
	if b.stopped() != nil {
		return
	}
	switch {
	case mWhy != "":
		mcr.MCIDState, mcr.MCIDWhy = Unknown, mWhy
	case mv.Kind == "":
		mcr.MCIDState = Absent
	case mv.Kind == "integer" && mv.Integer != nil:
		mcr.MCIDState = Present
		mcr.MCID = *mv.Integer
		mcr.MCIDValid = mcr.MCID >= 0 && int64(int(mcr.MCID)) == mcr.MCID
	default:
		mcr.MCIDState, mcr.MCIDWhy, mcr.MCIDKind = Unknown, WhyWrongType, mv.Kind
	}

	mcr.PgState, mcr.PgRef, mcr.PgPage, mcr.PgIsPage, mcr.PgDirect, mcr.PgWhy, mcr.PgKind = b.readPageEntry(kd)
	if b.stopped() != nil {
		return
	}

	sv, sWhy := b.get(kd, "Stm")
	if b.stopped() != nil {
		return
	}
	switch {
	case sWhy != "":
		mcr.StmState, mcr.StmWhy = Unknown, sWhy
	case sv.Kind == "":
		mcr.StmState = Absent
	case sv.Kind == "stream":
		mcr.StmState = Present
		mcr.StmRef = cloneRef(sv.ref)
		mcr.StmDirect = sv.ref == nil
	default:
		mcr.StmState, mcr.StmWhy, mcr.StmKind = Unknown, WhyWrongType, sv.Kind
	}

	owner.MCRKids = append(owner.MCRKids, mcr)
	b.si.ParentTree.HasContentItems = true
}

func (b *integrityBuilder) visitOBJRKid(owner *IntegrityElement, kidIndex int, kd dict, ref *pdf.Ref, typeState State, typeName, typeWhy, typeKind string) {
	if hasRawKey(kd, "K") {
		b.si.Gaps = append(b.si.Gaps, &IntegrityGap{
			Element:       owner,
			Reason:        "invalid-kid-subtree",
			HidesElements: true,
			HidesContent:  true,
		})
	}
	objr := &IntegrityOBJR{
		Owner:     owner,
		KidIndex:  kidIndex,
		Ref:       ref,
		TypeState: typeState,
		TypeName:  typeName,
		TypeWhy:   typeWhy,
		TypeKind:  typeKind,
	}

	ov, oWhy := b.get(kd, "Obj")
	if b.stopped() != nil {
		return
	}
	switch {
	case oWhy != "":
		objr.ObjState, objr.ObjWhy, objr.ObjRef = Unknown, oWhy, cloneRef(ov.ref)
	case ov.Kind == "":
		objr.ObjState = Absent
	default:
		objr.ObjState = Present
		objr.ObjRef = cloneRef(ov.ref)
		objr.ObjDirect = ov.ref == nil
		objr.ObjKind = ov.Kind
	}

	objr.PgState, objr.PgRef, objr.PgPage, objr.PgIsPage, objr.PgDirect, objr.PgWhy, objr.PgKind = b.readPageEntry(kd)
	if b.stopped() != nil {
		return
	}

	owner.OBJRKids = append(owner.OBJRKids, objr)
	b.si.ParentTree.HasContentItems = true
}

// readParentTree walks the StructTreeRoot /ParentTree number tree (ISO 32000-1,
// 7.9.7) iteratively within explicit node and depth budgets.
func (b *integrityBuilder) readParentTree(rootDict dict) {
	pt := &b.si.ParentTree
	ptVal, ptWhy := b.get(rootDict, "ParentTree")
	if b.stopped() != nil {
		return
	}
	switch {
	case ptWhy != "":
		pt.State, pt.Why, pt.Ref = Unknown, ptWhy, cloneRef(ptVal.ref)
		pt.Incomplete = true
		return
	case ptVal.Kind == "":
		pt.State = Absent
		return
	case ptVal.Kind != "dictionary":
		pt.State, pt.Why, pt.Kind, pt.Ref = Unknown, WhyWrongType, ptVal.Kind, cloneRef(ptVal.ref)
		pt.Incomplete = true
		return
	}

	pt.State = Present
	pt.Ref = cloneRef(ptVal.ref)

	type ptFrame struct {
		node    value
		depth   int
		kids    []pdf.SyntaxValue
		nextKid int
		ref     *pdf.Ref
		entered bool
	}

	visited := map[pdf.Ref]bool{}
	onPath := map[pdf.Ref]bool{}
	stack := []ptFrame{{node: ptVal, depth: 0, ref: cloneRef(ptVal.ref)}}
	if ptVal.ref != nil {
		visited[*ptVal.ref] = true
		onPath[*ptVal.ref] = true
	}
	var prevKey int64
	hasPrevKey := false

	for len(stack) > 0 && b.stopped() == nil {
		f := &stack[len(stack)-1]
		if !f.entered {
			f.entered = true
			pt.NodesVisited++
			if pt.NodesVisited > maxParentTreeNodes {
				pt.Truncated = true
				pt.TruncateWhy = WhyParentTreeLimit
				pt.Incomplete = true
				return
			}
			nd := b.newDict(f.node)

			kidsVal, kidsWhy := b.get(nd, "Kids")
			if b.stopped() != nil {
				return
			}
			switch {
			case kidsWhy != "":
				pt.Incomplete = true
				pt.Issues = append(pt.Issues, ParentTreeIssue{Kind: ParentTreeIssueUndecided, Why: kidsWhy, NodeRef: f.ref})
			case kidsVal.Kind == "":
			case kidsVal.Kind != "array":
				pt.Incomplete = true
				pt.Issues = append(pt.Issues, ParentTreeIssue{Kind: ParentTreeIssueKidsWrongType, ValueKind: kidsVal.Kind, NodeRef: f.ref})
			default:
				f.kids = kidsVal.Array
			}

			numsVal, numsWhy := b.get(nd, "Nums")
			if b.stopped() != nil {
				return
			}
			switch {
			case numsWhy != "":
				pt.Incomplete = true
				pt.Issues = append(pt.Issues, ParentTreeIssue{Kind: ParentTreeIssueUndecided, Why: numsWhy, NodeRef: f.ref})
			case numsVal.Kind == "":
			case numsVal.Kind != "array":
				pt.Incomplete = true
				pt.Issues = append(pt.Issues, ParentTreeIssue{Kind: ParentTreeIssueNumsWrongType, ValueKind: numsVal.Kind, NodeRef: f.ref})
			default:
				b.readParentTreeNums(pt, f.ref, numsVal.Array, &prevKey, &hasPrevKey)
				if b.stopped() != nil || pt.Truncated {
					return
				}
			}
		}

		if f.nextKid >= len(f.kids) {
			if f.ref != nil {
				delete(onPath, *f.ref)
			}
			stack = stack[:len(stack)-1]
			continue
		}

		rawKid := f.kids[f.nextKid]
		f.nextKid++
		pt.NodesVisited++
		if pt.NodesVisited > maxParentTreeNodes {
			pt.Truncated = true
			pt.TruncateWhy = WhyParentTreeLimit
			pt.Incomplete = true
			return
		}

		kv, kWhy := b.resolve(rawKid)
		if b.stopped() != nil {
			return
		}
		if kWhy != "" {
			pt.Incomplete = true
			pt.Issues = append(pt.Issues, ParentTreeIssue{Kind: ParentTreeIssueUndecided, Why: kWhy, NodeRef: cloneRef(kv.ref)})
			continue
		}
		if kv.Kind == "" {
			continue
		}
		if kv.Kind != "dictionary" {
			pt.Incomplete = true
			pt.Issues = append(pt.Issues, ParentTreeIssue{Kind: ParentTreeIssueKidWrongType, ValueKind: kv.Kind, NodeRef: cloneRef(kv.ref)})
			continue
		}
		if kv.ref != nil {
			if onPath[*kv.ref] {
				pt.Incomplete = true
				pt.Issues = append(pt.Issues, ParentTreeIssue{Kind: ParentTreeIssueCycle, NodeRef: cloneRef(kv.ref)})
				continue
			}
			if visited[*kv.ref] {
				pt.Incomplete = true
				pt.Issues = append(pt.Issues, ParentTreeIssue{Kind: ParentTreeIssueSharedKid, NodeRef: cloneRef(kv.ref)})
				continue
			}
			visited[*kv.ref] = true
		}
		if f.depth+1 > maxParentTreeDepth {
			pt.Truncated = true
			pt.TruncateWhy = WhyParentTreeDepthLimit
			pt.Incomplete = true
			return
		}
		if kv.ref != nil {
			onPath[*kv.ref] = true
		}
		stack = append(stack, ptFrame{node: kv, depth: f.depth + 1, ref: cloneRef(kv.ref)})
	}
}

func (b *integrityBuilder) readParentTreeNums(pt *IntegrityParentTree, nodeRef *pdf.Ref, nums []pdf.SyntaxValue, prev *int64, hasPrev *bool) {
	if len(nums)%2 != 0 {
		pt.Issues = append(pt.Issues, ParentTreeIssue{Kind: ParentTreeIssueNumsOddLength, NodeRef: nodeRef})
	}
	for i := 0; i+1 < len(nums); i += 2 {
		pt.NodesVisited++
		if pt.NodesVisited > maxParentTreeNodes {
			pt.Truncated = true
			pt.TruncateWhy = WhyParentTreeLimit
			pt.Incomplete = true
			return
		}
		kv, kWhy := b.resolve(nums[i])
		if b.stopped() != nil {
			return
		}
		if kWhy != "" {
			pt.Incomplete = true
			pt.Issues = append(pt.Issues, ParentTreeIssue{Kind: ParentTreeIssueUndecided, Why: kWhy, NodeRef: nodeRef})
			continue
		}
		if kv.Kind != "integer" || kv.Integer == nil {
			valKind := kv.Kind
			if valKind == "" {
				valKind = "null"
			}
			pt.Incomplete = true
			pt.Issues = append(pt.Issues, ParentTreeIssue{Kind: ParentTreeIssueKeyWrongType, ValueKind: valKind, NodeRef: nodeRef})
			continue
		}
		key := *kv.Integer
		if existing, dup := pt.Entries[key]; dup {
			if !existing.Duplicate {
				existing.Duplicate = true
				pt.Issues = append(pt.Issues, ParentTreeIssue{
					Kind:    ParentTreeIssueDuplicateKey,
					NodeRef: nodeRef,
					Key:     key,
					HasKey:  true,
				})
			}
		} else {
			if *hasPrev && key < *prev {
				pt.Issues = append(pt.Issues, ParentTreeIssue{
					Kind:    ParentTreeIssueKeysNotAscending,
					NodeRef: nodeRef,
					Key:     key,
					HasKey:  true,
					PrevKey: *prev,
					HasPrev: true,
				})
			}
			pt.Entries[key] = &ParentTreeEntry{
				Key: key,
				raw: nums[i+1],
			}
		}
		*prev, *hasPrev = key, true
	}
}

// populateContentTargets reads StructParents on referenced pages/streams and
// StructParent on referenced OBJR objects, caching each object read once.
func (b *integrityBuilder) populateContentTargets() {
	for _, elem := range b.si.Elements {
		if b.stopped() != nil {
			return
		}
		if len(elem.NumericMCIDs) > 0 && elem.PgState == Present && elem.PgRef != nil && elem.PgIsPage {
			b.ensurePageStructParents(*elem.PgRef, elem.PgPage)
			if b.stopped() != nil {
				return
			}
		}
		for _, mcr := range elem.MCRKids {
			if b.stopped() != nil {
				return
			}
			switch {
			case mcr.StmState == Present && mcr.StmRef != nil:
				b.ensureStreamStructParents(*mcr.StmRef)
			case mcr.StmState == Absent:
				pgRef, pgNum, pgIsPage := effectiveMCRPage(elem, mcr)
				if pgRef != nil && pgIsPage {
					b.ensurePageStructParents(*pgRef, pgNum)
				}
			}
			if b.stopped() != nil {
				return
			}
		}
		for _, objr := range elem.OBJRKids {
			if b.stopped() != nil {
				return
			}
			if objr.ObjState == Present && objr.ObjRef != nil && !objr.ObjDirect {
				b.populateOBJRTarget(objr)
				if b.stopped() != nil {
					return
				}
			}
		}
	}
}

func effectiveMCRPage(owner *IntegrityElement, mcr *IntegrityMCR) (*pdf.Ref, int, bool) {
	if mcr.PgState == Present {
		return mcr.PgRef, mcr.PgPage, mcr.PgIsPage
	}
	if mcr.PgState == Absent && owner != nil && owner.PgState == Present {
		return owner.PgRef, owner.PgPage, owner.PgIsPage
	}
	return nil, 0, false
}

func (b *integrityBuilder) ensurePageStructParents(ref pdf.Ref, pageNum int) *ParentKeyInfo {
	if info, ok := b.si.ParentTree.PageStructParents[ref]; ok {
		return info
	}
	info := b.readParentKey(ref, "StructParents", pageNum)
	b.si.ParentTree.PageStructParents[ref] = info
	return info
}

func (b *integrityBuilder) ensureStreamStructParents(ref pdf.Ref) *ParentKeyInfo {
	if info, ok := b.si.ParentTree.StreamStructParents[ref]; ok {
		return info
	}
	info := b.readParentKey(ref, "StructParents", 0)
	b.si.ParentTree.StreamStructParents[ref] = info
	return info
}

func (b *integrityBuilder) readParentKey(ref pdf.Ref, key string, pageNum int) *ParentKeyInfo {
	info := &ParentKeyInfo{Ref: cloneRef(&ref), Page: pageNum}
	v, why := b.resolve(reference(ref), "dictionary", "stream")
	if b.stopped() != nil {
		return info
	}
	if why != "" {
		info.State, info.Why = Unknown, why
		return info
	}
	if v.Kind == "" {
		info.State = Absent
		return info
	}
	d := b.newDict(v)
	kv, kWhy := b.get(d, key)
	if b.stopped() != nil {
		return info
	}
	switch {
	case kWhy != "":
		info.State, info.Why = Unknown, kWhy
	case kv.Kind == "":
		info.State = Absent
	case kv.Kind == "integer" && kv.Integer != nil:
		info.State, info.Key = Present, *kv.Integer
	default:
		info.State, info.Why, info.Kind = Unknown, WhyWrongType, kv.Kind
	}
	return info
}

func (b *integrityBuilder) populateOBJRTarget(objr *IntegrityOBJR) {
	ref := *objr.ObjRef
	v, why := b.resolve(reference(ref))
	if b.stopped() != nil {
		return
	}
	if why != "" || (v.Kind != "dictionary" && v.Kind != "stream") {
		return
	}
	b.buildAnnotPageIndex()
	if b.stopped() != nil {
		return
	}
	if pages, ok := b.si.annotPages[ref]; ok {
		objr.AnnotPages = pages
	}

	d := b.newDict(v)
	if v.Kind == "stream" {
		objr.TargetClass = OBJRTargetXObject
	} else {
		tv, tWhy := b.get(d, "Type")
		if b.stopped() != nil {
			return
		}
		switch {
		case len(objr.AnnotPages) > 0:
			objr.TargetClass = OBJRTargetAnnotation
		case tWhy != "":
			objr.TargetClassUnknown = true
			objr.TargetClassWhy = tWhy
		case tv.Kind == "name" && tv.Name == "Annot":
			objr.TargetClass = OBJRTargetAnnotation
		case tv.Kind == "":
			sv, sWhy := b.get(d, "Subtype")
			if b.stopped() != nil {
				return
			}
			if sWhy != "" {
				objr.TargetClassUnknown = true
				objr.TargetClassWhy = sWhy
			} else if sv.Kind == "name" && hasRawKey(d, "Rect") {
				objr.TargetClass = OBJRTargetAnnotation
			}
		}
	}

	// Read /StructParent on the target object.
	spInfo := &ParentKeyInfo{Ref: cloneRef(&ref)}
	kv, kWhy := b.get(d, "StructParent")
	if b.stopped() != nil {
		return
	}
	switch {
	case kWhy != "":
		spInfo.State, spInfo.Why = Unknown, kWhy
	case kv.Kind == "":
		spInfo.State = Absent
	case kv.Kind == "integer" && kv.Integer != nil:
		spInfo.State, spInfo.Key = Present, *kv.Integer
	default:
		spInfo.State, spInfo.Why, spInfo.Kind = Unknown, WhyWrongType, kv.Kind
	}
	objr.TargetStructParent = spInfo

	if spVal, spWhy := b.get(d, "StructParents"); b.stopped() == nil && spWhy == "" && spVal.Kind == "integer" {
		objr.TargetHasStructParents = true
	}
}

func (b *integrityBuilder) buildAnnotPageIndex() {
	if b.annotBuilt {
		return
	}
	b.annotBuilt = true
	b.si.annotPages = map[pdf.Ref][]int{}
	if b.doc.PageCountMismatch {
		b.si.AnnotIndexIncomplete = true
	} else {
		pagesVal, pagesWhy := b.get(b.catDict, "Pages", "dictionary")
		if b.stopped() != nil {
			return
		}
		if pagesWhy != "" || pagesVal.Kind == "" {
			b.si.AnnotIndexIncomplete = true
		} else {
			rootPagesDict := b.newDict(pagesVal)
			cntVal, cntWhy := b.get(rootPagesDict, "Count", "integer")
			if b.stopped() != nil {
				return
			}
			if cntWhy != "" || cntVal.Integer == nil || *cntVal.Integer != int64(len(b.doc.Pages)) {
				b.si.AnnotIndexIncomplete = true
			}
		}
	}
	for _, ref := range b.doc.PageNodes {
		if b.stopped() != nil {
			return
		}
		if b.si.AnnotIndexIncomplete {
			break
		}
		node, why := b.resolve(reference(ref), "dictionary")
		if b.stopped() != nil {
			return
		}
		if why != "" || node.Kind == "" {
			b.si.AnnotIndexIncomplete = true
			break
		}
		nd := b.newDict(node)
		tv, tWhy := b.get(nd, "Type", "name")
		if b.stopped() != nil {
			return
		}
		kv, kWhy := b.get(nd, "Kids", "array")
		if b.stopped() != nil {
			return
		}
		cv, cWhy := b.get(nd, "Count", "integer")
		if b.stopped() != nil {
			return
		}
		if tWhy != "" || tv.Name != "Pages" || kWhy != "" || kv.Kind != "array" || cWhy != "" || cv.Integer == nil {
			b.si.AnnotIndexIncomplete = true
			break
		}
	}
	if b.si.AnnotIndexIncomplete {
		b.si.PageTreeIncomplete = true
	}
	markUnreadPage := func(pageNum int) {
		b.si.AnnotIndexIncomplete = true
		if b.si.unreadAnnotPages == nil {
			b.si.unreadAnnotPages = map[int]bool{}
		}
		b.si.unreadAnnotPages[pageNum] = true
	}
	annotEntries := 0
	for i, page := range b.doc.Pages {
		if b.stopped() != nil {
			return
		}
		pageNum := i + 1
		pv, why := b.resolve(reference(page.ObjectRef), "dictionary")
		if b.stopped() != nil {
			return
		}
		if why != "" {
			b.si.PageTreeIncomplete = true
			markUnreadPage(pageNum)
			continue
		}
		if pv.Kind == "" {
			b.si.PageTreeIncomplete = true
			markUnreadPage(pageNum)
			continue
		}
		pd := b.newDict(pv)
		tv, tWhy := b.get(pd, "Type", "name")
		if b.stopped() != nil {
			return
		}
		if tWhy != "" || tv.Name != "Page" || pd.duplicates["Kids"] {
			b.si.PageTreeIncomplete = true
			b.si.AnnotIndexIncomplete = true
		}
		av, aWhy := b.get(pd, "Annots", "array")
		if b.stopped() != nil {
			return
		}
		if aWhy != "" {
			markUnreadPage(pageNum)
			continue
		}
		if av.Kind != "array" {
			continue
		}
		for _, item := range av.Array {
			if b.stopped() != nil {
				return
			}
			annotEntries++
			if annotEntries > annotIndexEntryLimit {
				b.si.AnnotIndexIncomplete = true
				b.si.annotIndexTruncatedFrom = pageNum
				return
			}
			target, itemWhy := b.resolve(item, "dictionary")
			if b.stopped() != nil {
				return
			}
			if itemWhy != "" {
				markUnreadPage(pageNum)
				continue
			}
			if target.Kind == "" || target.ref == nil {
				continue
			}
			pages := b.si.annotPages[*target.ref]
			if len(pages) == 0 || pages[len(pages)-1] != pageNum {
				b.si.annotPages[*target.ref] = append(pages, pageNum)
			}
		}
	}
}

// ---- rule.Target implementations ----

func (si *StructureIntegrity) treeElementByRef(ctx context.Context, ref pdf.Ref) (*Element, error) {
	if !si.treeLoaded {
		si.treeLoaded = true
		if si.doc != nil {
			tree, err := si.doc.Tree(ctx)
			if err != nil {
				si.treeLoaded = false
				return nil, err
			}
			si.treeByRef = make(map[pdf.Ref]*Element, len(tree.Elements))
			for _, e := range tree.Elements {
				if e.Ref != nil {
					si.treeByRef[*e.Ref] = e
				}
			}
		}
	}
	return si.treeByRef[ref], nil
}

// ContainerTarget returns a rule.Target for the Catalog, StructTreeRoot, or ParentTree.
func (si *StructureIntegrity) ContainerTarget(kind, discriminator string, ref *pdf.Ref, n int) rule.Target {
	return integrityDocTarget{kind: kind, discriminator: discriminator, ref: cloneRef(ref), n: max(1, n)}
}

// PageTarget returns a rule.Target for a page-level finding (e.g. missing StructParents).
func (si *StructureIntegrity) PageTarget(pageNum int, ref *pdf.Ref, discriminator string, n int) rule.Target {
	return integrityPageTarget{page: pageNum, ref: cloneRef(ref), discriminator: discriminator, n: max(1, n)}
}

// StreamTarget returns a rule.Target for a content-stream finding (e.g. Form XObject missing StructParents).
func (si *StructureIntegrity) StreamTarget(pageNum int, ref *pdf.Ref, discriminator string, n int) rule.Target {
	return integrityStreamTarget{page: pageNum, ref: cloneRef(ref), discriminator: discriminator, n: max(1, n)}
}

// ElementTarget returns a rule.Target for an element (or a specific kid/edge of it).
func (e *IntegrityElement) Target(discriminator string) rule.Target {
	return integrityElemTarget{si: e.si, elem: e, discriminator: discriminator}
}

// KidTarget returns a rule.Target for a content kid of this element, optionally
// recording its page and MCID in Location.
func (e *IntegrityElement) KidTarget(discriminator string, page int, mcid int, hasMCID bool) rule.Target {
	return integrityElemTarget{si: e.si, elem: e, discriminator: discriminator, page: page, mcid: mcid, hasMCID: hasMCID}
}

type integrityDocTarget struct {
	kind          string
	discriminator string
	ref           *pdf.Ref
	n             int
}

func isPositionalDiscriminator(d string) bool {
	return strings.HasPrefix(d, "issue:") || strings.HasPrefix(d, "gap:") || strings.HasPrefix(d, "kid:")
}

func (t integrityDocTarget) Locate(context.Context) (rule.Location, rule.Identity, error) {
	loc := rule.Location{On: rule.OnDocument, Object: ObjectLabel(t.ref)}
	mayMove := t.discriminator == "" || isPositionalDiscriminator(t.discriminator)
	return loc, rule.Identity{Type: t.kind, Content: t.discriminator, N: t.n, MayMove: mayMove}, nil
}

type integrityPageTarget struct {
	page          int
	ref           *pdf.Ref
	discriminator string
	n             int
}

func (t integrityPageTarget) Locate(context.Context) (rule.Location, rule.Identity, error) {
	loc := rule.Location{On: rule.OnPage, Page: t.page, Object: ObjectLabel(t.ref)}
	if t.page == 0 {
		loc.On = rule.OnDocument
	}
	n := t.page
	if n < 1 {
		n = t.n
	}
	return loc, rule.Identity{Type: "page", Content: t.discriminator, N: n, MayMove: true}, nil
}

type integrityStreamTarget struct {
	page          int
	ref           *pdf.Ref
	discriminator string
	n             int
}

func (t integrityStreamTarget) Locate(context.Context) (rule.Location, rule.Identity, error) {
	loc := rule.Location{On: rule.OnDocument, Object: ObjectLabel(t.ref)}
	if t.page > 0 {
		loc.On, loc.Page = rule.OnPage, t.page
	}
	return loc, rule.Identity{Type: "content-stream", Content: t.discriminator, N: t.n, MayMove: true}, nil
}

type integrityElemTarget struct {
	si            *StructureIntegrity
	elem          *IntegrityElement
	discriminator string
	page          int
	mcid          int
	hasMCID       bool
}

func (t integrityElemTarget) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	if err := ctx.Err(); err != nil {
		return rule.Location{}, rule.Identity{}, err
	}
	if t.elem == nil {
		return rule.Location{On: rule.OnDocument}, rule.Identity{
			Type:    "structure-root",
			Content: t.discriminator,
			N:       1,
			MayMove: true,
		}, nil
	}
	if t.elem.Ref != nil && t.si != nil {
		treeElem, err := t.si.treeElementByRef(ctx, *t.elem.Ref)
		if err != nil {
			return rule.Location{}, rule.Identity{}, err
		}
		if treeElem != nil {
			loc, id, err := treeElem.LocateAlone(ctx)
			if err != nil {
				return rule.Location{}, rule.Identity{}, err
			}
			if loc.Object != "" && ObjectLabel(t.elem.Ref) == "" {
				loc.Object = ""
				setPlace(&loc)
			}
			if t.page > 0 {
				loc.Page = t.page
				if t.hasMCID {
					loc.MCIDs = []int{t.mcid}
				}
			}
			if t.discriminator != "" {
				id.Content = id.Content + "|" + t.discriminator
				if strings.HasPrefix(t.discriminator, "gap:") {
					id.MayMove = true
				}
			}
			return loc, id, nil
		}
	}

	structPath := t.elem.StructPath()
	loc := rule.Location{
		On:         rule.OnElement,
		Page:       t.elem.Page,
		StructPath: structPath,
		ElementID:  t.elem.ElementID,
		Object:     ObjectLabel(t.elem.Ref),
	}
	if t.page > 0 {
		loc.Page = t.page
		if t.hasMCID {
			loc.MCIDs = []int{t.mcid}
		}
	}
	setPlace(&loc)
	content := structPath
	if t.discriminator != "" {
		content = content + "|" + t.discriminator
	}
	return loc, rule.Identity{
		Type:    t.elem.SName,
		Content: content,
		N:       max(1, t.elem.Index),
		MayMove: true,
	}, nil
}

// EffectivePage returns the 1-based page number for an MCR kid, falling back to
// its owning structure element's /Pg.
func (m *IntegrityMCR) EffectivePage() (*pdf.Ref, int, bool, State, bool, string, string) {
	if m.PgState != Absent {
		return m.PgRef, m.PgPage, m.PgIsPage, m.PgState, m.PgDirect, m.PgWhy, m.PgKind
	}
	if m.Owner != nil {
		return m.Owner.PgRef, m.Owner.PgPage, m.Owner.PgIsPage, m.Owner.PgState, m.Owner.PgDirect, m.Owner.PgWhy, m.Owner.PgKind
	}
	return nil, 0, false, Absent, false, "", ""
}

// EffectivePage returns the effective /Pg entry for an OBJR kid, falling back
// to its owning structure element's /Pg when the OBJR itself has no /Pg.
func (o *IntegrityOBJR) EffectivePage() (*pdf.Ref, int, bool, State, bool, string, string) {
	if o.PgState != Absent {
		return o.PgRef, o.PgPage, o.PgIsPage, o.PgState, o.PgDirect, o.PgWhy, o.PgKind
	}
	if o.Owner != nil {
		return o.Owner.PgRef, o.Owner.PgPage, o.Owner.PgIsPage, o.Owner.PgState, o.Owner.PgDirect, o.Owner.PgWhy, o.Owner.PgKind
	}
	return nil, 0, false, Absent, false, "", ""
}

// EffectivePageNumber returns the best 1-based page number known for an OBJR kid.
func (o *IntegrityOBJR) EffectivePageNumber() int {
	if o.PgPage > 0 {
		return o.PgPage
	}
	if o.Owner != nil && o.Owner.PgPage > 0 {
		return o.Owner.PgPage
	}
	if len(o.AnnotPages) > 0 {
		return o.AnnotPages[0]
	}
	return 0
}

// ObjectLabel formats a valid PDF indirect reference as "N G R", or "" if nil
// or outside valid PDF object/generation bounds.
func ObjectLabel(ref *pdf.Ref) string {
	if ref == nil || ref.Object <= 0 || ref.Generation < 0 || ref.Generation > maxGeneration {
		return ""
	}
	return objectName(*ref)
}

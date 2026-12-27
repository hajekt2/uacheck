package facts

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/rule"
)

var (
	_ rule.Target = (*EmbeddedFileSpec)(nil)
	_ rule.Target = EmbeddedFileGap{}
)

const (
	// maxEmbeddedFileWalkNodes bounds how many containers and references are
	// expanded in one traversal of a document.
	maxEmbeddedFileWalkNodes = 200_000
	// maxEmbeddedFileTreeDepth bounds nesting depth of the EmbeddedFiles name
	// tree so maliciously nested direct Kids dictionaries cannot exhaust memory.
	maxEmbeddedFileTreeDepth = 256
	// maxEmbeddedFileNameBytes bounds cumulative raw UF text string bytes
	// decoded across one traversal.
	maxEmbeddedFileNameBytes = 4 << 20
	// maxEmbeddedFileHashBytes bounds cumulative bytes hashed for optional
	// finding identities (tree keys, F strings, and decoded UF strings),
	// separate from the UF decoding budget.
	maxEmbeddedFileHashBytes = 4 << 20

	// WhyEmbeddedFileWalkLimit is set when the traversal exceeds its node budget.
	WhyEmbeddedFileWalkLimit = "walk-limit"
	// WhyEmbeddedFileTreeDepth is set when the EmbeddedFiles name tree exceeds
	// its nesting depth limit.
	WhyEmbeddedFileTreeDepth = "tree-depth-limit"
	// WhyEmbeddedFileNameLimit is set on EmbeddedFileName.Why when decoding a UF
	// text string would exceed the cumulative raw byte budget.
	WhyEmbeddedFileNameLimit = "name-read-limit"
	// WhyEmbeddedFileNoStream is set when an EmbeddedFiles tree entry or an
	// untyped FileAttachment file specification has an EF dictionary containing
	// no embedded file stream.
	WhyEmbeddedFileNoStream = "ef-no-stream"
	// WhyEmbeddedFileStreamWrongType is set when an EF stream of an explicit
	// file specification has a /Type name other than /EmbeddedFile (ISO
	// 32000-1, Table 45).
	WhyEmbeddedFileStreamWrongType = "ef-stream-wrong-type"
	// WhyEmbeddedFileStreamTypeWrongType is set when an EF stream has a /Type
	// entry whose value is not a PDF name.
	WhyEmbeddedFileStreamTypeWrongType = "ef-stream-type-wrong-type"
	// WhyEmbeddedFileStreamTypeDuplicateKey is set when an EF stream contains
	// more than one /Type entry.
	WhyEmbeddedFileStreamTypeDuplicateKey = "ef-stream-type-duplicate-key"
	// WhyEmbeddedFileStreamTypeUnresolved is set when an EF stream's /Type
	// entry refers to a missing object.
	WhyEmbeddedFileStreamTypeUnresolved = "ef-stream-type-unresolved"
	// WhyEmbeddedFileStreamTypeUnreadable is set when an EF stream's /Type
	// entry cannot be read.
	WhyEmbeddedFileStreamTypeUnreadable = "ef-stream-type-unreadable"
	// WhyEmbeddedFileDictTypeWrongType is set when an EF dictionary has a
	// /Type entry whose value is not a PDF name.
	WhyEmbeddedFileDictTypeWrongType = "ef-dict-type-wrong-type"
	// WhyEmbeddedFileDictTypeDuplicateKey is set when an EF dictionary
	// contains more than one /Type entry.
	WhyEmbeddedFileDictTypeDuplicateKey = "ef-dict-type-duplicate-key"
	// WhyEmbeddedFileDictTypeUnresolved is set when an EF dictionary's /Type
	// entry refers to a missing object.
	WhyEmbeddedFileDictTypeUnresolved = "ef-dict-type-unresolved"
	// WhyEmbeddedFileDictTypeUnreadable is set when an EF dictionary's /Type
	// entry cannot be read.
	WhyEmbeddedFileDictTypeUnreadable = "ef-dict-type-unreadable"
	// WhyEmbeddedFileUntypedAmbiguous is set when an untyped dictionary outside
	// known filespec containers and resource maps holds an EF dictionary with an
	// untyped stream and no other Table 44 file specification keys.
	WhyEmbeddedFileUntypedAmbiguous = "untyped-ef-ambiguous"
	// WhyEmbeddedFileContextConflict is set when a dictionary carries
	// contradictory embedded-file context or Type evidence (such as both a
	// /Resources subdictionary and an /AF entry or /Type /EmbeddedFile stream,
	// or /AF or a /Type /EmbeddedFile stream contradicting a non-Filespec /Type
	// on the specification or a /Type entry inside /EF).
	WhyEmbeddedFileContextConflict = "ef-context-conflict"
	// WhyEmbeddedFileTreeCycle is set when EmbeddedFiles Kids form a cycle.
	WhyEmbeddedFileTreeCycle = "tree-cycle"
	// WhyEmbeddedFileNamesMalformed is set when a name tree Names array has an
	// odd number of elements.
	WhyEmbeddedFileNamesMalformed = "names-malformed"
	// WhyEmbeddedFilePageTreeIncomplete is set when the PDF page tree count did
	// not match the pages read.
	WhyEmbeddedFilePageTreeIncomplete = "page-tree-incomplete"
)

// EmbeddedFileState distinguishes an entry that is absent, null (or a
// proven-undefined indirect reference per ISO 32000-1, 7.3.10), present with
// its expected kind, or unknown (wrong type, duplicate key, missing in a
// damaged file, unreadable, undecodable, or over budget).
type EmbeddedFileState int

const (
	EmbeddedFileUnknown EmbeddedFileState = iota
	EmbeddedFileAbsent
	EmbeddedFileNull
	EmbeddedFilePresent
)

// EmbeddedFileOrigin records where an embedded file specification was first
// discovered during traversal.
type EmbeddedFileOrigin string

const (
	EmbeddedFileOriginTree           EmbeddedFileOrigin = "embedded-files-tree"
	EmbeddedFileOriginFileAttachment EmbeddedFileOrigin = "file-attachment"
	EmbeddedFileOriginOther          EmbeddedFileOrigin = "filespec"
)

// EmbeddedFileGapScope names the document structure where an embedded-file
// traversal gap prevented complete verification.
type EmbeddedFileGapScope string

const (
	GapCatalog          EmbeddedFileGapScope = "catalog"
	GapNames            EmbeddedFileGapScope = "names"
	GapEmbeddedFiles    EmbeddedFileGapScope = "embedded-files"
	GapTreeNode         EmbeddedFileGapScope = "tree-node"
	GapTreeKids         EmbeddedFileGapScope = "tree-kids"
	GapTreeNames        EmbeddedFileGapScope = "tree-names"
	GapTreeKid          EmbeddedFileGapScope = "tree-kid"
	GapTreeEntry        EmbeddedFileGapScope = "tree-entry"
	GapTreeCycle        EmbeddedFileGapScope = "tree-cycle"
	GapPageTree         EmbeddedFileGapScope = "page-tree"
	GapPage             EmbeddedFileGapScope = "page"
	GapPageAnnots       EmbeddedFileGapScope = "page-annots"
	GapAnnot            EmbeddedFileGapScope = "annot"
	GapAnnotSubtype     EmbeddedFileGapScope = "annot-subtype"
	GapFileAttachmentFS EmbeddedFileGapScope = "file-attachment-fs"
	GapGraph            EmbeddedFileGapScope = "graph"
	GapWalkLimit        EmbeddedFileGapScope = "walk-limit"
)

// EmbeddedFiles holds the reachable embedded file specifications of a document
// and any traversal gaps encountered while looking for them (ISO 14289-1, 7.11
// and 7.18.7; ISO 32000-1, 7.7.4, 7.9.6, 7.11.3 Table 44, 7.11.4, 12.5.6.15).
type EmbeddedFiles struct {
	Specs []*EmbeddedFileSpec
	Gaps  []EmbeddedFileGap
}

// EmbeddedFileName describes the F (string, ISO 32000-1 7.11.2) or UF (text
// string, ISO 32000-1 7.9.2.2) entry of a file specification dictionary. Raw
// filename text is never retained.
type EmbeddedFileName struct {
	State     EmbeddedFileState
	NonEmpty  bool
	Why       string
	ValueKind string

	digest string
}

// EmbeddedFileSpec is one distinct embedded file specification dictionary. It
// implements rule.Target.
type EmbeddedFileSpec struct {
	Origin EmbeddedFileOrigin

	InTree           bool
	InFileAttachment bool
	InOther          bool
	Repeated         bool
	// Pages lists distinct 1-based page numbers of FileAttachment annotations
	// that reference this file specification, in page order.
	Pages []int

	Typed bool

	// EFUnknown is true when EF (or its stream entries, or Type alongside EF)
	// could not be verified as embedding a file.
	EFUnknown   bool
	EFState     EmbeddedFileState
	EFWhy       string
	EFValueKind string

	// NamesChecked is true when F and UF were inspected for this specification.
	// When combined with EFUnknown, proven F/UF failures are reported alongside
	// the EF uncertainty, while valid names stay undecided rather than passing.
	NamesChecked bool

	// EFEntryDuplicate is true when a verified embedded file specification's
	// EF dictionary also contains a repeated stream key whose dropped value
	// could not be inspected.
	EFEntryDuplicate bool

	// TypeUnknown is true when an ambiguous dictionary's Type entry could not
	// be resolved to a single name, preventing applicability from being decided.
	TypeUnknown   bool
	TypeWhy       string
	TypeValueKind string

	F  EmbeddedFileName
	UF EmbeddedFileName

	ref           *pdf.Ref
	annotRef      *pdf.Ref
	treeKeyDigest string
	idContent     string
	idN           int
	idMayMove     bool
}

// Object returns the indirect reference of the file specification dictionary,
// or "" if it is written directly.
func (s *EmbeddedFileSpec) Object() string { return embeddedFileObjectName(s.ref) }

// AnnotObject returns the indirect reference of the first FileAttachment
// annotation referencing this specification, or "" when none or direct.
func (s *EmbeddedFileSpec) AnnotObject() string { return embeddedFileObjectName(s.annotRef) }

// EmbeddedFileGap records an unresolved, malformed, cyclic, or budget-limited
// part of the document that prevented checking all embedded files. It
// implements rule.Target.
type EmbeddedFileGap struct {
	Scope     EmbeddedFileGapScope
	State     EmbeddedFileState
	Why       string
	ValueKind string
	Page      int
	Slot      int
	Count     int

	ref       *pdf.Ref
	keyDigest string
	idContent string
	idN       int
	idMayMove bool
}

// EmbeddedFiles collects all reachable embedded file specifications and
// traversal gaps without reading the structure tree or decoding stream
// payloads. Each call runs independently; the only error is cancellation or
// deadline.
func (d *Document) EmbeddedFiles(ctx context.Context) (*EmbeddedFiles, error) {
	return readEmbeddedFiles(ctx, d, maxEmbeddedFileWalkNodes, maxEmbeddedFileNameBytes, maxEmbeddedFileHashBytes)
}

func readEmbeddedFiles(ctx context.Context, d *Document, maxNodes, maxNameBytes, maxHashBytes int) (*EmbeddedFiles, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := &EmbeddedFiles{}
	if d == nil || d.PDF == nil || d.PDF.CatalogRef == nil {
		out.Gaps = append(out.Gaps, EmbeddedFileGap{Scope: GapCatalog, Why: WhyMissing, Slot: -1})
		assignEmbeddedFileIdentities(out)
		return out, nil
	}

	w := &embeddedFileWalker{
		ctx:                 ctx,
		src:                 &source{ctx: ctx, doc: d.PDF},
		doc:                 d.PDF,
		out:                 out,
		maxNodes:            maxNodes,
		nameBudget:          maxNameBytes,
		hashBudget:          maxHashBytes,
		rawHashCache:        map[pdf.Ref]string{},
		ufHashCache:         map[pdf.Ref]string{},
		seenSpecs:           map[pdf.Ref]*EmbeddedFileSpec{},
		seenDirectSpecs:     map[*string]*EmbeddedFileSpec{},
		seenNonEmbeddedFS:   map[pdf.Ref]bool{},
		expandedDicts:       map[pdf.Ref]bool{},
		expandedDirectDicts: map[*string]bool{},
		seenTreeNodes:       map[pdf.Ref]bool{},
		seenRoles:           map[pdf.Ref]graphRoleMask{},
		seenDirectRoles:     map[*string]graphRoleMask{},
		candidates:          map[candKey]*graphCandidate{},
		recordedBadRefs:     map[badRefKey]bool{},
		handledAnnotRefs:    map[pdf.Ref]bool{},
		handledAnnotPtrs:    map[*string]bool{},
		skipPageAnnots:      map[pdf.Ref]bool{},
	}

	catalog, reason := w.src.resolve(reference(*d.PDF.CatalogRef))
	if err := w.src.stopped(); err != nil {
		return nil, err
	}
	if reason != "" || catalog.Kind != "dictionary" {
		gap := EmbeddedFileGap{Scope: GapCatalog, Why: reason, Slot: -1, ref: cloneRef(catalog.ref)}
		if reason == "" {
			if catalog.Kind == "" {
				gap.Why = WhyMissing
			} else {
				gap.Why, gap.ValueKind = WhyWrongType, catalog.Kind
			}
		}
		out.Gaps = append(out.Gaps, gap)
		assignEmbeddedFileIdentities(out)
		return out, nil
	}

	// Phase 1: EmbeddedFiles name tree (ISO 32000-1, 7.7.4 and 7.9.6).
	if err := w.walkEmbeddedFilesTree(catalog); err != nil {
		return nil, err
	}
	// Phase 2: Page FileAttachment annotations (ISO 32000-1, 12.5.6.15).
	if err := w.walkFileAttachments(); err != nil {
		return nil, err
	}
	// Phase 3: Remaining reachable object graph from the catalog (ISO 32000-1,
	// 7.11.4.1), bounded and without decoding stream payloads.
	if err := w.walkCatalogGraph(catalog); err != nil {
		return nil, err
	}
	if err := w.src.stopped(); err != nil {
		return nil, err
	}

	var graphGapCount int
	var graphGapWhy string
	var graphGapRef *pdf.Ref
	for _, g := range w.pendingGraphGaps {
		if g.ref != nil && w.recordedBadRefs[badRefKey{ref: *g.ref, why: g.why}] {
			continue
		}
		graphGapCount += g.count
		if graphGapWhy == "" {
			graphGapWhy = g.why
			graphGapRef = cloneRef(g.ref)
		}
	}
	if graphGapCount > 0 {
		out.Gaps = append(out.Gaps, EmbeddedFileGap{
			Scope: GapGraph,
			Why:   graphGapWhy,
			Slot:  -1,
			Count: graphGapCount,
			ref:   graphGapRef,
		})
	}
	if w.walkTruncated {
		out.Gaps = append(out.Gaps, EmbeddedFileGap{
			Scope: GapWalkLimit,
			Why:   WhyEmbeddedFileWalkLimit,
			Slot:  -1,
		})
	}

	assignEmbeddedFileIdentities(out)
	return out, nil
}

type embeddedFileWalker struct {
	ctx        context.Context
	src        *source
	doc        *pdf.Document
	out        *EmbeddedFiles
	maxNodes   int
	walkNodes  int
	nameBudget int
	hashBudget int

	walkTruncated bool

	rawHashCache        map[pdf.Ref]string
	ufHashCache         map[pdf.Ref]string
	seenSpecs           map[pdf.Ref]*EmbeddedFileSpec
	seenDirectSpecs     map[*string]*EmbeddedFileSpec
	seenNonEmbeddedFS   map[pdf.Ref]bool
	expandedDicts       map[pdf.Ref]bool
	expandedDirectDicts map[*string]bool
	seenTreeNodes       map[pdf.Ref]bool
	seenRoles           map[pdf.Ref]graphRoleMask
	seenDirectRoles     map[*string]graphRoleMask
	candidates          map[candKey]*graphCandidate
	candidateOrder      []candKey
	recordedBadRefs     map[badRefKey]bool

	skipCatalogNames bool
	namesDictRef     *pdf.Ref
	namesDictPtr     *string

	handledAnnotRefs map[pdf.Ref]bool
	handledAnnotPtrs map[*string]bool
	skipPageAnnots   map[pdf.Ref]bool

	extraRoots []graphItem

	pendingGraphGaps []pendingGraphGap
	seenGraphGapRefs map[badRefKey]int
}

type badRefKey struct {
	ref pdf.Ref
	why string
}

type pendingGraphGap struct {
	why   string
	ref   *pdf.Ref
	count int
}

type graphRoleMask uint8

const (
	roleGeneral graphRoleMask = 1 << iota
	roleResources
	roleResourceMap
	roleAF
	roleAFEntry
)

type graphItem struct {
	val       pdf.SyntaxValue
	role      graphRoleMask
	isUpgrade bool
}

type candKey struct {
	hasRef bool
	ref    pdf.Ref
	ptr    *string
}

type graphCandidate struct {
	val   value
	roles graphRoleMask
	hits  int
}

func (w *embeddedFileWalker) takeNode() bool {
	if w.maxNodes >= 0 && w.walkNodes >= w.maxNodes {
		w.walkTruncated = true
		return false
	}
	w.walkNodes++
	return true
}

func (w *embeddedFileWalker) canQueue(pending int) bool {
	if w.maxNodes >= 0 && w.walkNodes+pending >= w.maxNodes {
		w.walkTruncated = true
		return false
	}
	return true
}

func (w *embeddedFileWalker) hashOptionalBytes(raw []byte, ref *pdf.Ref) string {
	if len(raw) == 0 {
		return ""
	}
	if ref != nil {
		if cached, ok := w.rawHashCache[*ref]; ok {
			return cached
		}
	}
	if w.hashBudget >= 0 && len(raw) > w.hashBudget {
		return ""
	}
	if w.hashBudget >= 0 {
		w.hashBudget -= len(raw)
	}
	digest := hashBytes(raw)
	if ref != nil {
		w.rawHashCache[*ref] = digest
	}
	return digest
}

func (w *embeddedFileWalker) hashOptionalUF(text string, ref *pdf.Ref) string {
	if text == "" {
		return ""
	}
	if ref != nil {
		if cached, ok := w.ufHashCache[*ref]; ok {
			return cached
		}
	}
	if w.hashBudget >= 0 && len(text) > w.hashBudget {
		return ""
	}
	if w.hashBudget >= 0 {
		w.hashBudget -= len(text)
	}
	digest := hashBytes([]byte(text))
	if ref != nil {
		w.ufHashCache[*ref] = digest
	}
	return digest
}

func (w *embeddedFileWalker) recordBadRef(ref *pdf.Ref, why string) {
	if ref == nil || (why != WhyMissing && why != WhyUnreadable) {
		return
	}
	w.recordedBadRefs[badRefKey{ref: *ref, why: why}] = true
}

func (w *embeddedFileWalker) noteGraphGap(why string, ref *pdf.Ref) {
	if ref != nil {
		key := badRefKey{ref: *ref, why: why}
		if w.recordedBadRefs[key] {
			return
		}
		if w.seenGraphGapRefs == nil {
			w.seenGraphGapRefs = map[badRefKey]int{}
		}
		if idx, ok := w.seenGraphGapRefs[key]; ok {
			w.pendingGraphGaps[idx].count++
			return
		}
		w.seenGraphGapRefs[key] = len(w.pendingGraphGaps)
		w.pendingGraphGaps = append(w.pendingGraphGaps, pendingGraphGap{why: why, ref: cloneRef(ref), count: 1})
		return
	}
	w.pendingGraphGaps = append(w.pendingGraphGaps, pendingGraphGap{why: why, count: 1})
}

type embeddedFileEntry struct {
	state     EmbeddedFileState
	val       value
	why       string
	valueKind string
	ref       *pdf.Ref
}

func lookupEmbeddedFile(src *source, d dict, key, wantKind string) embeddedFileEntry {
	if d.duplicates[key] {
		return embeddedFileEntry{state: EmbeddedFileUnknown, why: WhyDuplicateKey}
	}
	raw, exists := d.entries[key]
	if !exists || raw.Kind == "" {
		return embeddedFileEntry{state: EmbeddedFileAbsent}
	}
	v, why := src.resolve(raw)
	ref := cloneRef(v.ref)
	if ref == nil && raw.Kind == "reference" && raw.Ref != nil {
		ref = cloneRef(raw.Ref)
	}
	if why != "" {
		return embeddedFileEntry{state: EmbeddedFileUnknown, why: why, ref: ref}
	}
	if v.Kind == "" {
		return embeddedFileEntry{state: EmbeddedFileNull, ref: ref}
	}
	if wantKind != "" {
		if v.Kind != wantKind {
			return embeddedFileEntry{state: EmbeddedFileUnknown, why: WhyWrongType, valueKind: v.Kind, ref: ref}
		}
		return embeddedFileEntry{state: EmbeddedFilePresent, val: v, ref: ref}
	}
	return embeddedFileEntry{state: EmbeddedFilePresent, val: v, valueKind: v.Kind, ref: ref}
}

// walkEmbeddedFilesTree traverses Catalog /Names /EmbeddedFiles iteratively.
func (w *embeddedFileWalker) walkEmbeddedFilesTree(catalog value) error {
	namesEntry := lookupEmbeddedFile(w.src, w.src.newDict(catalog), "Names", "dictionary")
	if err := w.src.stopped(); err != nil {
		return err
	}
	switch namesEntry.state {
	case EmbeddedFileAbsent, EmbeddedFileNull:
		return nil
	case EmbeddedFileUnknown:
		if namesEntry.why == WhyMissing || namesEntry.why == WhyUnreadable {
			w.skipCatalogNames = true
			w.recordBadRef(namesEntry.ref, namesEntry.why)
		}
		w.out.Gaps = append(w.out.Gaps, EmbeddedFileGap{
			Scope:     GapNames,
			Why:       namesEntry.why,
			ValueKind: namesEntry.valueKind,
			Slot:      -1,
			ref:       namesEntry.ref,
		})
		return nil
	}

	namesVal := namesEntry.val
	markEmbeddedFilesHandled := func() {
		w.namesDictRef = cloneRef(namesVal.ref)
		if len(namesVal.Keys) > 0 {
			w.namesDictPtr = &namesVal.Keys[0]
		}
	}

	efEntry := lookupEmbeddedFile(w.src, w.src.newDict(namesVal), "EmbeddedFiles", "dictionary")
	if err := w.src.stopped(); err != nil {
		return err
	}
	switch efEntry.state {
	case EmbeddedFileAbsent, EmbeddedFileNull:
		return nil
	case EmbeddedFileUnknown:
		if efEntry.why == WhyMissing || efEntry.why == WhyUnreadable {
			markEmbeddedFilesHandled()
			w.recordBadRef(efEntry.ref, efEntry.why)
		}
		w.out.Gaps = append(w.out.Gaps, EmbeddedFileGap{
			Scope:     GapEmbeddedFiles,
			Why:       efEntry.why,
			ValueKind: efEntry.valueKind,
			Slot:      -1,
			ref:       efEntry.ref,
		})
		return nil
	}
	markEmbeddedFilesHandled()

	type treeFrame struct {
		val     value
		isRoot  bool
		depth   int
		exiting bool
	}
	inStack := map[pdf.Ref]bool{}
	stack := []treeFrame{{val: efEntry.val, isRoot: true, depth: 0}}
	if efEntry.val.ref != nil {
		w.seenTreeNodes[*efEntry.val.ref] = true
	}

	for len(stack) > 0 {
		if err := w.ctx.Err(); err != nil {
			return err
		}
		frame := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if frame.exiting {
			if frame.val.ref != nil {
				delete(inStack, *frame.val.ref)
			}
			continue
		}
		if !w.takeNode() {
			return nil
		}
		if frame.val.ref != nil {
			inStack[*frame.val.ref] = true
			stack = append(stack, treeFrame{val: frame.val, exiting: true})
		}

		nd := w.src.newDict(frame.val)
		kidsEntry := lookupEmbeddedFile(w.src, nd, "Kids", "array")
		if err := w.src.stopped(); err != nil {
			return err
		}
		namesArrEntry := lookupEmbeddedFile(w.src, nd, "Names", "array")
		if err := w.src.stopped(); err != nil {
			return err
		}

		if kidsEntry.state == EmbeddedFileUnknown {
			w.recordBadRef(kidsEntry.ref, kidsEntry.why)
			w.out.Gaps = append(w.out.Gaps, EmbeddedFileGap{
				Scope:     GapTreeKids,
				Why:       kidsEntry.why,
				ValueKind: kidsEntry.valueKind,
				Slot:      -1,
				ref:       firstRef(kidsEntry.ref, frame.val.ref),
			})
		} else if kidsEntry.state == EmbeddedFileNull && namesArrEntry.state != EmbeddedFilePresent {
			w.out.Gaps = append(w.out.Gaps, EmbeddedFileGap{
				Scope: GapTreeKids,
				State: EmbeddedFileNull,
				Why:   WhyMissing,
				Slot:  -1,
				ref:   firstRef(kidsEntry.ref, frame.val.ref),
			})
		}

		if namesArrEntry.state == EmbeddedFileUnknown {
			w.recordBadRef(namesArrEntry.ref, namesArrEntry.why)
			w.out.Gaps = append(w.out.Gaps, EmbeddedFileGap{
				Scope:     GapTreeNames,
				Why:       namesArrEntry.why,
				ValueKind: namesArrEntry.valueKind,
				Slot:      -1,
				ref:       firstRef(namesArrEntry.ref, frame.val.ref),
			})
		} else if namesArrEntry.state == EmbeddedFileNull && kidsEntry.state != EmbeddedFilePresent {
			w.out.Gaps = append(w.out.Gaps, EmbeddedFileGap{
				Scope: GapTreeNames,
				State: EmbeddedFileNull,
				Why:   WhyMissing,
				Slot:  -1,
				ref:   firstRef(namesArrEntry.ref, frame.val.ref),
			})
		}

		if !frame.isRoot && kidsEntry.state == EmbeddedFileAbsent && namesArrEntry.state == EmbeddedFileAbsent {
			w.out.Gaps = append(w.out.Gaps, EmbeddedFileGap{
				Scope: GapTreeNode,
				Why:   WhyMissing,
				Slot:  -1,
				ref:   cloneRef(frame.val.ref),
			})
		}

		// Record the tree node itself if it carries an EF entry (e.g. a
		// Filespec placed directly as an EmbeddedFiles root or kid node), then
		// queue extra entries (such as /AF) and any readable wrong-type or
		// duplicated Kids/Names containers for Phase 3 traversal.
		w.recordCandidate(frame.val, roleGeneral, true)
		skipKids := kidsEntry.state != EmbeddedFileUnknown || kidsEntry.why == WhyMissing || kidsEntry.why == WhyUnreadable
		skipNames := namesArrEntry.state != EmbeddedFileUnknown || namesArrEntry.why == WhyMissing || namesArrEntry.why == WhyUnreadable
		w.queueDictChildren(frame.val, skipKids, skipNames)

		if namesArrEntry.state == EmbeddedFilePresent {
			arr := namesArrEntry.val.Array
			if len(arr)%2 != 0 {
				w.out.Gaps = append(w.out.Gaps, EmbeddedFileGap{
					Scope: GapTreeNames,
					Why:   WhyEmbeddedFileNamesMalformed,
					Slot:  -1,
					ref:   firstRef(namesArrEntry.ref, frame.val.ref),
				})
				w.queueExtraRoot(arr[len(arr)-1], roleGeneral)
			}
			for i := 0; i+1 < len(arr); i += 2 {
				if err := w.ctx.Err(); err != nil {
					return err
				}
				if !w.takeNode() {
					return nil
				}
				slot := i / 2
				keyDigest := ""
				keyVal, keyWhy := w.src.resolve(arr[i])
				if err := w.src.stopped(); err != nil {
					return err
				}
				if keyWhy != "" {
					w.noteGraphGap(keyWhy, firstRef(keyVal.ref, arr[i].Ref))
				} else if keyVal.Kind == "string" {
					keyDigest = w.hashOptionalBytes(keyVal.Bytes, keyVal.ref)
				} else if isTraversable(keyVal.SyntaxValue) {
					w.queueExtraRoot(arr[i], roleGeneral)
				}

				entryVal, entryWhy := w.src.resolve(arr[i+1])
				if err := w.src.stopped(); err != nil {
					return err
				}
				if entryWhy != "" {
					badRef := entryVal.ref
					if badRef == nil && arr[i+1].Kind == "reference" && arr[i+1].Ref != nil {
						badRef = arr[i+1].Ref
					}
					w.recordBadRef(badRef, entryWhy)
					w.out.Gaps = append(w.out.Gaps, EmbeddedFileGap{
						Scope:     GapTreeEntry,
						Why:       entryWhy,
						Slot:      slot,
						ref:       cloneRef(badRef),
						keyDigest: keyDigest,
					})
					continue
				}
				if entryVal.Kind == "" {
					w.out.Gaps = append(w.out.Gaps, EmbeddedFileGap{
						Scope:     GapTreeEntry,
						State:     EmbeddedFileNull,
						Why:       WhyMissing,
						Slot:      slot,
						ref:       cloneRef(entryVal.ref),
						keyDigest: keyDigest,
					})
					continue
				}
				if entryVal.Kind != "dictionary" {
					w.out.Gaps = append(w.out.Gaps, EmbeddedFileGap{
						Scope:     GapTreeEntry,
						Why:       WhyWrongType,
						ValueKind: entryVal.Kind,
						Slot:      slot,
						ref:       cloneRef(entryVal.ref),
						keyDigest: keyDigest,
					})
					w.queueExtraRoot(arr[i+1], roleGeneral)
					continue
				}

				alreadySeen, err := w.inspectFilespec(entryVal, EmbeddedFileOriginTree, 0, nil, keyDigest, 0, false)
				if err != nil {
					return err
				}
				if !alreadySeen {
					if entryVal.ref != nil {
						w.seenRoles[*entryVal.ref] |= roleGeneral
					} else if len(entryVal.Keys) > 0 {
						w.seenDirectRoles[&entryVal.Keys[0]] |= roleGeneral
					}
					// Queue children of this tree entry for Phase 3 so nested
					// references inside the dictionary and its EF stream remain reachable.
					w.queueDictChildren(entryVal, false, false)
				}
			}
		}

		if kidsEntry.state == EmbeddedFilePresent {
			kids := kidsEntry.val.Array
			// Push children in reverse order so left-to-right tree order is preserved.
			var toPush []treeFrame
			for kidIdx, rawKid := range kids {
				if err := w.ctx.Err(); err != nil {
					return err
				}
				if !w.canQueue(len(toPush)) || !w.takeNode() {
					return nil
				}
				if frame.depth+1 > maxEmbeddedFileTreeDepth {
					w.out.Gaps = append(w.out.Gaps, EmbeddedFileGap{
						Scope: GapTreeKid,
						Why:   WhyEmbeddedFileTreeDepth,
						Slot:  kidIdx,
						ref:   cloneRef(frame.val.ref),
					})
					continue
				}
				if rawKid.Kind == "reference" && rawKid.Ref != nil {
					if inStack[*rawKid.Ref] {
						w.out.Gaps = append(w.out.Gaps, EmbeddedFileGap{
							Scope: GapTreeCycle,
							Why:   WhyEmbeddedFileTreeCycle,
							Slot:  kidIdx,
							ref:   cloneRef(rawKid.Ref),
						})
						continue
					}
					if w.seenTreeNodes[*rawKid.Ref] {
						// Aliased Kids reference to an already-walked subtree.
						continue
					}
				}
				kidVal, kidWhy := w.src.resolve(rawKid)
				if err := w.src.stopped(); err != nil {
					return err
				}
				if kidWhy != "" {
					badRef := kidVal.ref
					if badRef == nil && rawKid.Kind == "reference" && rawKid.Ref != nil {
						badRef = rawKid.Ref
					}
					w.recordBadRef(badRef, kidWhy)
					w.out.Gaps = append(w.out.Gaps, EmbeddedFileGap{
						Scope: GapTreeKid,
						Why:   kidWhy,
						Slot:  kidIdx,
						ref:   cloneRef(badRef),
					})
					continue
				}
				if kidVal.Kind == "" {
					// A null or undefined entry in Kids means a lost child node.
					w.out.Gaps = append(w.out.Gaps, EmbeddedFileGap{
						Scope: GapTreeKid,
						State: EmbeddedFileNull,
						Why:   WhyMissing,
						Slot:  kidIdx,
						ref:   cloneRef(kidVal.ref),
					})
					continue
				}
				if kidVal.Kind != "dictionary" {
					w.out.Gaps = append(w.out.Gaps, EmbeddedFileGap{
						Scope:     GapTreeKid,
						Why:       WhyWrongType,
						ValueKind: kidVal.Kind,
						Slot:      kidIdx,
						ref:       cloneRef(kidVal.ref),
					})
					w.queueExtraRoot(rawKid, roleGeneral)
					continue
				}
				if kidVal.ref != nil {
					if inStack[*kidVal.ref] {
						w.out.Gaps = append(w.out.Gaps, EmbeddedFileGap{
							Scope: GapTreeCycle,
							Why:   WhyEmbeddedFileTreeCycle,
							Slot:  kidIdx,
							ref:   cloneRef(kidVal.ref),
						})
						continue
					}
					if w.seenTreeNodes[*kidVal.ref] {
						continue
					}
					w.seenTreeNodes[*kidVal.ref] = true
				}
				toPush = append(toPush, treeFrame{val: kidVal, isRoot: false, depth: frame.depth + 1})
			}
			for i := len(toPush) - 1; i >= 0; i-- {
				stack = append(stack, toPush[i])
			}
		}
	}
	return nil
}

// walkFileAttachments walks d.PDF.Pages /Annots looking for FileAttachment
// annotations (ISO 32000-1, 12.5.6.15; ISO 14289-1, 7.18.7) without reading
// the structure tree.
func (w *embeddedFileWalker) walkFileAttachments() error {
	if w.doc.PageCountMismatch {
		w.out.Gaps = append(w.out.Gaps, EmbeddedFileGap{
			Scope: GapPageTree,
			Why:   WhyEmbeddedFilePageTreeIncomplete,
			Slot:  -1,
		})
	}
	seenAnnots := map[pdf.Ref]bool{}
	for i, page := range w.doc.Pages {
		if err := w.ctx.Err(); err != nil {
			return err
		}
		if !w.takeNode() {
			return nil
		}
		pageNum := i + 1
		pageVal, pageWhy := w.src.resolve(reference(page.ObjectRef))
		if err := w.src.stopped(); err != nil {
			return err
		}
		if pageWhy != "" || pageVal.Kind != "dictionary" {
			why := pageWhy
			valueKind := ""
			badRef := pageVal.ref
			if why == "" {
				if pageVal.Kind == "" {
					why = WhyMissing
				} else {
					why, valueKind = WhyWrongType, pageVal.Kind
				}
			} else {
				if badRef == nil {
					r := page.ObjectRef
					badRef = &r
				}
				w.recordBadRef(badRef, pageWhy)
			}
			w.out.Gaps = append(w.out.Gaps, EmbeddedFileGap{
				Scope:     GapPage,
				Why:       why,
				ValueKind: valueKind,
				Page:      pageNum,
				Slot:      -1,
				ref:       cloneRef(badRef),
			})
			continue
		}

		annotsEntry := lookupEmbeddedFile(w.src, w.src.newDict(pageVal), "Annots", "array")
		if err := w.src.stopped(); err != nil {
			return err
		}
		switch annotsEntry.state {
		case EmbeddedFileAbsent, EmbeddedFileNull:
			continue
		case EmbeddedFileUnknown:
			if annotsEntry.why == WhyMissing || annotsEntry.why == WhyUnreadable {
				if pageVal.ref != nil {
					w.skipPageAnnots[*pageVal.ref] = true
				}
				w.recordBadRef(annotsEntry.ref, annotsEntry.why)
			}
			w.out.Gaps = append(w.out.Gaps, EmbeddedFileGap{
				Scope:     GapPageAnnots,
				Why:       annotsEntry.why,
				ValueKind: annotsEntry.valueKind,
				Page:      pageNum,
				Slot:      -1,
				ref:       firstRef(annotsEntry.ref, pageVal.ref),
			})
			continue
		}

		for annotIdx, rawAnnot := range annotsEntry.val.Array {
			if err := w.ctx.Err(); err != nil {
				return err
			}
			if !w.takeNode() {
				return nil
			}
			annotVal, annotWhy := w.src.resolve(rawAnnot)
			if err := w.src.stopped(); err != nil {
				return err
			}
			if annotWhy != "" {
				badRef := annotVal.ref
				if badRef == nil && rawAnnot.Kind == "reference" && rawAnnot.Ref != nil {
					badRef = rawAnnot.Ref
				}
				w.recordBadRef(badRef, annotWhy)
				w.out.Gaps = append(w.out.Gaps, EmbeddedFileGap{
					Scope: GapAnnot,
					Why:   annotWhy,
					Page:  pageNum,
					Slot:  annotIdx,
					ref:   cloneRef(badRef),
				})
				continue
			}
			if annotVal.Kind == "" {
				continue
			}
			if annotVal.Kind != "dictionary" {
				w.out.Gaps = append(w.out.Gaps, EmbeddedFileGap{
					Scope:     GapAnnot,
					Why:       WhyWrongType,
					ValueKind: annotVal.Kind,
					Page:      pageNum,
					Slot:      annotIdx,
					ref:       cloneRef(annotVal.ref),
				})
				continue
			}
			if annotVal.ref != nil {
				if seenAnnots[*annotVal.ref] {
					continue
				}
				seenAnnots[*annotVal.ref] = true
			}

			annotDict := w.src.newDict(annotVal)
			subtypeEntry := lookupEmbeddedFile(w.src, annotDict, "Subtype", "name")
			if err := w.src.stopped(); err != nil {
				return err
			}
			if subtypeEntry.state == EmbeddedFileUnknown {
				w.recordBadRef(subtypeEntry.ref, subtypeEntry.why)
				w.out.Gaps = append(w.out.Gaps, EmbeddedFileGap{
					Scope:     GapAnnotSubtype,
					Why:       subtypeEntry.why,
					ValueKind: subtypeEntry.valueKind,
					Page:      pageNum,
					Slot:      annotIdx,
					ref:       cloneRef(annotVal.ref),
				})
				continue
			}
			if subtypeEntry.state != EmbeddedFilePresent || subtypeEntry.val.Name != "FileAttachment" {
				continue
			}

			markAnnotFSHandled := func() {
				if annotVal.ref != nil {
					w.handledAnnotRefs[*annotVal.ref] = true
				} else if len(annotVal.Keys) > 0 {
					w.handledAnnotPtrs[&annotVal.Keys[0]] = true
				}
			}

			fsEntry := lookupEmbeddedFile(w.src, annotDict, "FS", "")
			if err := w.src.stopped(); err != nil {
				return err
			}
			switch fsEntry.state {
			case EmbeddedFileAbsent:
				w.out.Gaps = append(w.out.Gaps, EmbeddedFileGap{
					Scope: GapFileAttachmentFS,
					State: EmbeddedFileAbsent,
					Why:   WhyMissing,
					Page:  pageNum,
					Slot:  annotIdx,
					ref:   cloneRef(annotVal.ref),
				})
			case EmbeddedFileNull:
				w.out.Gaps = append(w.out.Gaps, EmbeddedFileGap{
					Scope: GapFileAttachmentFS,
					State: EmbeddedFileNull,
					Why:   WhyMissing,
					Page:  pageNum,
					Slot:  annotIdx,
					ref:   cloneRef(annotVal.ref),
				})
			case EmbeddedFileUnknown:
				if fsEntry.why == WhyMissing || fsEntry.why == WhyUnreadable {
					markAnnotFSHandled()
					w.recordBadRef(fsEntry.ref, fsEntry.why)
				}
				w.out.Gaps = append(w.out.Gaps, EmbeddedFileGap{
					Scope:     GapFileAttachmentFS,
					Why:       fsEntry.why,
					ValueKind: fsEntry.valueKind,
					Page:      pageNum,
					Slot:      annotIdx,
					ref:       cloneRef(annotVal.ref),
				})
			case EmbeddedFilePresent:
				switch fsEntry.val.Kind {
				case "string":
					// A file specification string refers to an external file and
					// cannot carry an EF dictionary (ISO 32000-1, 7.11.2, 7.11.4.1).
				case "dictionary":
					markAnnotFSHandled()
					if fsEntry.val.ref != nil && w.seenNonEmbeddedFS[*fsEntry.val.ref] {
						continue
					}
					alreadySeen, err := w.inspectFilespec(fsEntry.val, EmbeddedFileOriginFileAttachment, pageNum, annotVal.ref, "", 0, false)
					if err != nil {
						return err
					}
					if !alreadySeen {
						if fsEntry.val.ref != nil {
							if w.seenSpecs[*fsEntry.val.ref] == nil {
								w.seenNonEmbeddedFS[*fsEntry.val.ref] = true
							}
							w.seenRoles[*fsEntry.val.ref] |= roleGeneral
						} else if len(fsEntry.val.Keys) > 0 {
							w.seenDirectRoles[&fsEntry.val.Keys[0]] |= roleGeneral
						}
						w.queueDictChildren(fsEntry.val, false, false)
					}
				default:
					w.out.Gaps = append(w.out.Gaps, EmbeddedFileGap{
						Scope:     GapFileAttachmentFS,
						Why:       WhyWrongType,
						ValueKind: fsEntry.val.Kind,
						Page:      pageNum,
						Slot:      annotIdx,
						ref:       cloneRef(annotVal.ref),
					})
				}
			}
		}
	}
	return nil
}

// walkCatalogGraph walks remaining reachable containers from the catalog in
// deterministic order without decoding stream payloads. It propagates role
// evidence across shared indirect and direct containers before judging
// candidate dictionaries, so dictionary key order and alias path length never
// change the outcome.
func (w *embeddedFileWalker) walkCatalogGraph(catalog value) error {
	if w.doc.CatalogRef != nil {
		w.seenRoles[*w.doc.CatalogRef] |= roleGeneral
	}
	if w.src.newDict(catalog).duplicates["AF"] {
		w.noteGraphGap(WhyDuplicateKey, catalog.ref)
	}
	w.recordCandidate(catalog, roleGeneral, true)

	var queue []graphItem
	// Seed with catalog children first (skipping Names if Phase 1 already
	// reported a Names gap).
	w.enqueueDictChildren(&queue, 0, catalog, roleGeneral, false, w.skipCatalogNames)
	// Also seed with any non-filespec children of EmbeddedFiles tree entries
	// and FileAttachment FS dictionaries inspected in Phases 1 and 2.
	for _, root := range w.extraRoots {
		if !w.enqueueItem(&queue, 0, root) {
			break
		}
	}

	for head := 0; head < len(queue); head++ {
		if err := w.ctx.Err(); err != nil {
			return err
		}
		if !w.takeNode() {
			break
		}
		item := queue[head]
		queue[head] = graphItem{} // allow GC of traversed values
		raw := item.val

		var prevRawRoles graphRoleMask
		if raw.Kind == "reference" && raw.Ref != nil {
			if spec, ok := w.seenSpecs[*raw.Ref]; ok {
				spec.InOther = true
				if !item.isUpgrade {
					spec.Repeated = true
				}
			}
			prevRawRoles = w.seenRoles[*raw.Ref]
			newRawRoles := item.role &^ prevRawRoles
			if newRawRoles == 0 {
				if !item.isUpgrade {
					if cand, ok := w.candidates[candKey{hasRef: true, ref: *raw.Ref}]; ok {
						cand.hits++
					}
				}
				continue
			}
			w.seenRoles[*raw.Ref] = prevRawRoles | newRawRoles
		}

		v, why := w.src.resolve(raw)
		if err := w.src.stopped(); err != nil {
			return err
		}
		if why != "" {
			badRef := v.ref
			if badRef == nil && raw.Kind == "reference" && raw.Ref != nil {
				badRef = raw.Ref
			}
			w.noteGraphGap(why, badRef)
			continue
		}

		// Determine previous and newly added roles on the resolved object itself.
		var prevRoles, newRoles graphRoleMask
		if v.ref != nil {
			sameRef := raw.Kind == "reference" && raw.Ref != nil && *raw.Ref == *v.ref
			if !sameRef {
				if spec, ok := w.seenSpecs[*v.ref]; ok {
					spec.InOther = true
					if !item.isUpgrade {
						spec.Repeated = true
					}
				}
				prevRoles = w.seenRoles[*v.ref]
				newRoles = item.role &^ prevRoles
				if newRoles == 0 {
					if !item.isUpgrade {
						if cand, ok := w.candidates[candKey{hasRef: true, ref: *v.ref}]; ok {
							cand.hits++
						}
					}
					continue
				}
				w.seenRoles[*v.ref] = prevRoles | newRoles
			} else {
				prevRoles = prevRawRoles
				newRoles = item.role &^ prevRawRoles
			}
		} else if v.Kind == "dictionary" && len(v.Keys) > 0 {
			ptr := &v.Keys[0]
			if spec, ok := w.seenDirectSpecs[ptr]; ok {
				spec.InOther = true
				if !item.isUpgrade {
					spec.Repeated = true
				}
			}
			prevRoles = w.seenDirectRoles[ptr]
			newRoles = item.role &^ prevRoles
			if newRoles == 0 {
				continue
			}
			w.seenDirectRoles[ptr] = prevRoles | newRoles
		} else {
			newRoles = item.role
		}

		switch v.Kind {
		case "dictionary":
			firstVisit := prevRoles == 0
			if firstVisit {
				// If a dictionary duplicates AF (associated files), the dropped
				// entry could hold an embedded file specification.
				d := w.src.newDict(v)
				if d.duplicates["AF"] {
					w.noteGraphGap(WhyDuplicateKey, v.ref)
				}
			}
			alreadyRecordedSpec := (v.ref != nil && w.seenSpecs[*v.ref] != nil) ||
				(v.ref == nil && len(v.Keys) > 0 && w.seenDirectSpecs[&v.Keys[0]] != nil)
			if !alreadyRecordedSpec {
				w.recordCandidate(v, newRoles, !item.isUpgrade)
			}
			if firstVisit {
				w.enqueueDictChildren(&queue, head+1, v, newRoles, false, false)
			} else if newRoles&roleResources != 0 {
				// Propagate resource-map role to Table 33 subdictionaries when an
				// already-visited dictionary later gains the /Resources role.
				w.enqueueResourceMapChildren(&queue, head+1, v)
			}
		case "stream":
			if prevRoles == 0 {
				// Never decode stream payloads; only follow dictionary entries of
				// the stream dictionary (for example, /AF or nested /Resources on a
				// form XObject).
				d := w.src.newDict(v)
				if d.duplicates["AF"] {
					w.noteGraphGap(WhyDuplicateKey, v.ref)
				}
				w.enqueueDictChildren(&queue, head+1, v, roleGeneral, false, false)
			}
		case "array":
			firstVisit := prevRoles == 0
			if firstVisit {
				elemRole := roleGeneral
				if newRoles&roleAF != 0 {
					elemRole |= roleAFEntry
				}
				for _, elem := range v.Array {
					if !w.enqueueItem(&queue, head+1, graphItem{val: elem, role: elemRole}) {
						break
					}
				}
			} else if newRoles&roleAF != 0 {
				// Propagate /AF element role when an already-visited indirect
				// array later gains the /AF role.
				for _, elem := range v.Array {
					if !w.enqueueItem(&queue, head+1, graphItem{val: elem, role: roleAFEntry, isUpgrade: true}) {
						break
					}
				}
			}
		}
	}

	// Judge all Phase 3 dictionary candidates once all reachable roles have
	// converged, in deterministic discovery order.
	for _, key := range w.candidateOrder {
		if err := w.ctx.Err(); err != nil {
			return err
		}
		cand := w.candidates[key]
		if cand.val.ref != nil && w.seenSpecs[*cand.val.ref] != nil {
			continue
		}
		if cand.val.ref == nil && len(cand.val.Keys) > 0 && w.seenDirectSpecs[&cand.val.Keys[0]] != nil {
			continue
		}
		if _, err := w.inspectFilespec(cand.val, EmbeddedFileOriginOther, 0, nil, "", cand.roles, cand.hits > 1); err != nil {
			return err
		}
	}
	return nil
}

func (w *embeddedFileWalker) recordCandidate(v value, roles graphRoleMask, countHit bool) {
	if v.ref == nil && len(v.Keys) == 0 {
		return
	}
	d := w.src.newDict(v)
	_, hasEF := d.entries["EF"]
	if !hasEF && !d.duplicates["EF"] {
		return
	}
	var key candKey
	if v.ref != nil {
		key = candKey{hasRef: true, ref: *v.ref}
	} else {
		key = candKey{ptr: &v.Keys[0]}
	}
	cand, ok := w.candidates[key]
	if !ok {
		cand = &graphCandidate{val: v}
		w.candidates[key] = cand
		w.candidateOrder = append(w.candidateOrder, key)
	}
	cand.roles |= roles
	if countHit {
		cand.hits++
	}
}

func (w *embeddedFileWalker) queueExtraRoot(raw pdf.SyntaxValue, role graphRoleMask) {
	if !isTraversable(raw) {
		return
	}
	if raw.Kind == "unverified" || raw.Kind == "invalid" {
		w.noteGraphGap(WhyUnreadable, nil)
		return
	}
	if !w.canQueue(len(w.extraRoots)) {
		return
	}
	w.extraRoots = append(w.extraRoots, graphItem{val: raw, role: role})
}

func (w *embeddedFileWalker) queueDictChildren(v value, skipKids, skipNames bool) {
	if v.ref != nil {
		if w.expandedDicts[*v.ref] {
			return
		}
		w.expandedDicts[*v.ref] = true
	} else if len(v.Keys) > 0 {
		ptr := &v.Keys[0]
		if w.expandedDirectDicts[ptr] {
			return
		}
		w.expandedDirectDicts[ptr] = true
	}
	d := w.src.newDict(v)
	if d.duplicates["AF"] {
		w.noteGraphGap(WhyDuplicateKey, v.ref)
	}
	seenKeys := make(map[string]bool, len(v.Keys))
	for _, key := range v.Keys {
		if seenKeys[key] {
			continue
		}
		seenKeys[key] = true
		if skipKids && key == "Kids" {
			continue
		}
		if skipNames && key == "Names" {
			continue
		}
		w.queueExtraRoot(v.Dict[key], childRoleForKey(roleGeneral, key))
	}
}

func (w *embeddedFileWalker) enqueueDictChildren(queue *[]graphItem, head int, v value, parentRoles graphRoleMask, isUpgrade, skipNames bool) {
	isNamesDict := (w.namesDictRef != nil && v.ref != nil && *w.namesDictRef == *v.ref) ||
		(w.namesDictPtr != nil && len(v.Keys) > 0 && &v.Keys[0] == w.namesDictPtr)
	skipFS := (v.ref != nil && w.handledAnnotRefs[*v.ref]) ||
		(v.ref == nil && len(v.Keys) > 0 && w.handledAnnotPtrs[&v.Keys[0]])
	skipAnnots := v.ref != nil && w.skipPageAnnots[*v.ref]

	seenKeys := make(map[string]bool, len(v.Keys))
	for _, key := range v.Keys {
		if seenKeys[key] {
			continue
		}
		seenKeys[key] = true
		if skipNames && key == "Names" {
			continue
		}
		if isNamesDict && key == "EmbeddedFiles" {
			continue
		}
		if skipFS && key == "FS" {
			continue
		}
		if skipAnnots && key == "Annots" {
			continue
		}
		if !w.enqueueItem(queue, head, graphItem{val: v.Dict[key], role: childRoleForKey(parentRoles, key), isUpgrade: isUpgrade}) {
			return
		}
	}
}

func (w *embeddedFileWalker) enqueueResourceMapChildren(queue *[]graphItem, head int, v value) {
	seenKeys := make(map[string]bool, len(v.Keys))
	for _, key := range v.Keys {
		if seenKeys[key] || !isResourceMapKey(key) {
			continue
		}
		seenKeys[key] = true
		if !w.enqueueItem(queue, head, graphItem{val: v.Dict[key], role: roleResourceMap, isUpgrade: true}) {
			return
		}
	}
}

func isResourceMapKey(key string) bool {
	switch key {
	case "ExtGState", "ColorSpace", "Pattern", "Shading", "XObject", "Font", "Properties":
		return true
	}
	return false
}

func childRoleForKey(parentRoles graphRoleMask, key string) graphRoleMask {
	var r graphRoleMask
	if parentRoles&roleResources != 0 && isResourceMapKey(key) {
		r |= roleResourceMap
	}
	switch key {
	case "Resources":
		r |= roleResources
	case "AF":
		r |= roleAF
	}
	if r == 0 {
		return roleGeneral
	}
	return r
}

func (w *embeddedFileWalker) enqueueItem(queue *[]graphItem, head int, item graphItem) bool {
	switch item.val.Kind {
	case "reference":
		if item.isUpgrade && item.val.Ref != nil && (item.role&^w.seenRoles[*item.val.Ref]) == 0 {
			return true
		}
		if !w.canQueue(len(*queue) - head) {
			return false
		}
		*queue = append(*queue, item)
	case "dictionary", "stream", "array":
		if !w.canQueue(len(*queue) - head) {
			return false
		}
		*queue = append(*queue, item)
	case "unverified", "invalid":
		w.noteGraphGap(WhyUnreadable, nil)
	}
	return true
}

func isTraversable(v pdf.SyntaxValue) bool {
	switch v.Kind {
	case "reference", "dictionary", "stream", "array", "unverified", "invalid":
		return true
	}
	return false
}

var (
	efStreamKeys      = []string{"F", "UF", "DOS", "Mac", "Unix"}
	filespecOtherKeys = []string{"F", "UF", "FS", "DOS", "Mac", "Unix", "RF", "Desc", "ID", "V", "CI"}
)

func hasFilespecKeys(d dict) bool {
	for _, k := range filespecOtherKeys {
		if _, ok := d.entries[k]; ok || d.duplicates[k] {
			return true
		}
	}
	return false
}

// inspectFilespec classifies a dictionary as an embedded file specification,
// an unrelated dictionary, or an embedded-file uncertainty, and reads its F
// and UF entries when it embeds a file. It returns true when the indirect
// dictionary was already recorded earlier.
func (w *embeddedFileWalker) inspectFilespec(v value, origin EmbeddedFileOrigin, page int, annotRef *pdf.Ref, treeKeyDigest string, roles graphRoleMask, repeated bool) (bool, error) {
	inTree := origin == EmbeddedFileOriginTree
	inAnnot := origin == EmbeddedFileOriginFileAttachment
	inAF := (roles & (roleAF | roleAFEntry)) != 0
	inResourceMap := (roles & roleResourceMap) != 0

	var prev *EmbeddedFileSpec
	if v.ref != nil {
		prev = w.seenSpecs[*v.ref]
	} else if len(v.Keys) > 0 {
		prev = w.seenDirectSpecs[&v.Keys[0]]
	}
	if prev != nil {
		prev.Repeated = true
		switch origin {
		case EmbeddedFileOriginTree:
			prev.InTree = true
		case EmbeddedFileOriginFileAttachment:
			prev.InFileAttachment = true
			// walkFileAttachments visits pages in strictly ascending order.
			if page > 0 && (len(prev.Pages) == 0 || prev.Pages[len(prev.Pages)-1] != page) {
				prev.Pages = append(prev.Pages, page)
			}
		default:
			prev.InOther = true
		}
		return true, nil
	}

	d := w.src.newDict(v)
	typeEntry := lookupEmbeddedFile(w.src, d, "Type", "name")
	if err := w.src.stopped(); err != nil {
		return false, err
	}
	isFilespecType := typeEntry.state == EmbeddedFilePresent && typeEntry.val.Name == "Filespec"
	isOtherType := typeEntry.state == EmbeddedFilePresent && typeEntry.val.Name != "Filespec"
	typeUnknown := typeEntry.state == EmbeddedFileUnknown

	// When the catalog walk is truncated, an unvisited edge could still add a
	// /Resources subdictionary or /AF role to an untyped Phase 3 candidate.
	// Avoid unproven pass or fail judgments from partial role context; the
	// walk-limit gap already reports the incomplete traversal as undecided.
	if w.walkTruncated && !inTree && !inAnnot && !isFilespecType {
		return false, nil
	}

	efEntry := lookupEmbeddedFile(w.src, d, "EF", "")
	if err := w.src.stopped(); err != nil {
		return false, err
	}

	makeSpec := func() *EmbeddedFileSpec {
		spec := &EmbeddedFileSpec{
			Origin:           origin,
			InTree:           inTree,
			InFileAttachment: inAnnot,
			InOther:          origin == EmbeddedFileOriginOther,
			Repeated:         repeated,
			Typed:            isFilespecType,
			ref:              cloneRef(v.ref),
			annotRef:         cloneRef(annotRef),
			treeKeyDigest:    treeKeyDigest,
		}
		if page > 0 {
			spec.Pages = []int{page}
		}
		if v.ref != nil {
			w.seenSpecs[*v.ref] = spec
		} else if len(v.Keys) > 0 {
			w.seenDirectSpecs[&v.Keys[0]] = spec
		}
		w.out.Specs = append(w.out.Specs, spec)
		return spec
	}

	switch efEntry.state {
	case EmbeddedFileAbsent:
		if inTree {
			spec := makeSpec()
			spec.EFUnknown = true
			spec.EFState = EmbeddedFileAbsent
			spec.EFWhy = WhyMissing
		}
		return false, nil
	case EmbeddedFileNull:
		if inTree {
			spec := makeSpec()
			spec.EFUnknown = true
			spec.EFState = EmbeddedFileNull
			spec.EFWhy = WhyMissing
		}
		return false, nil
	case EmbeddedFileUnknown:
		if !inTree && !inAnnot && !isFilespecType && (inResourceMap || isOtherType) {
			if inAF {
				spec := makeSpec()
				spec.EFUnknown = true
				spec.EFState = EmbeddedFilePresent
				spec.EFWhy = WhyEmbeddedFileContextConflict
			} else if efEntry.why == WhyDuplicateKey {
				spec := makeSpec()
				spec.EFUnknown = true
				spec.EFState = EmbeddedFileUnknown
				spec.EFWhy = WhyDuplicateKey
			}
			return false, nil
		}
		if inTree || inAnnot || isFilespecType || inAF || efEntry.why == WhyDuplicateKey {
			w.recordBadRef(efEntry.ref, efEntry.why)
			spec := makeSpec()
			spec.EFUnknown = true
			spec.EFState = EmbeddedFileUnknown
			spec.EFWhy = efEntry.why
			spec.EFValueKind = efEntry.valueKind
		}
		return false, nil
	}

	// efEntry.state == EmbeddedFilePresent
	if efEntry.val.Kind != "dictionary" {
		if !inTree && !inAnnot && !inAF && typeUnknown && typeEntry.why == WhyDuplicateKey {
			spec := makeSpec()
			spec.EFUnknown = true
			spec.TypeUnknown = true
			spec.TypeWhy = WhyDuplicateKey
			return false, nil
		}
		if !inTree && !inAnnot && !isFilespecType && (inResourceMap || isOtherType) {
			if inAF {
				spec := makeSpec()
				spec.EFUnknown = true
				spec.EFState = EmbeddedFilePresent
				spec.EFWhy = WhyEmbeddedFileContextConflict
			}
			return false, nil
		}
		if inTree || inAnnot || isFilespecType || inAF {
			spec := makeSpec()
			spec.EFUnknown = true
			spec.EFState = EmbeddedFileUnknown
			spec.EFWhy = WhyWrongType
			spec.EFValueKind = efEntry.val.Kind
		}
		return false, nil
	}

	efDict := w.src.newDict(efEntry.val)
	efTypePresent := false
	efTypeUnknown := false
	var efType embeddedFileEntry
	if !inTree && !inAnnot && !isFilespecType {
		// An EF dictionary per Table 44 has no /Type entry. A dictionary under
		// /EF that carries a PDF /Type (for example /Type /Font or /Type
		// /ExtGState) is an unrelated dictionary, unless contradictory evidence
		// (/AF or a /Type /EmbeddedFile stream) is present.
		efType = lookupEmbeddedFile(w.src, efDict, "Type", "name")
		if err := w.src.stopped(); err != nil {
			return false, err
		}
		efTypePresent = efType.state == EmbeddedFilePresent
		efTypeUnknown = efType.state == EmbeddedFileUnknown
	}

	hasValidStream := false
	hasTypedEmbeddedStream := false
	hasOtherTypeStream := false
	hasEFDuplicate := false
	hasEFStreamTypeDuplicate := false
	efEntryWhy := ""
	efWrongTypeKind := ""
	var efEntryRef *pdf.Ref
	streamTypeWhy := ""
	streamTypeKind := ""
	var streamTypeRef *pdf.Ref
	for _, key := range efStreamKeys {
		e := lookupEmbeddedFile(w.src, efDict, key, "")
		if err := w.src.stopped(); err != nil {
			return false, err
		}
		switch e.state {
		case EmbeddedFilePresent:
			if e.val.Kind == "stream" {
				// ISO 32000-1, 7.11.4 Table 45: Type on an embedded file stream
				// is optional; if present, it shall be EmbeddedFile.
				stType := lookupEmbeddedFile(w.src, w.src.newDict(e.val), "Type", "name")
				if err := w.src.stopped(); err != nil {
					return false, err
				}
				switch stType.state {
				case EmbeddedFileAbsent, EmbeddedFileNull:
					hasValidStream = true
				case EmbeddedFilePresent:
					if stType.val.Name == "EmbeddedFile" {
						hasValidStream = true
						hasTypedEmbeddedStream = true
					} else {
						hasOtherTypeStream = true
					}
				case EmbeddedFileUnknown:
					if stType.why == WhyDuplicateKey {
						hasEFStreamTypeDuplicate = true
					}
					if streamTypeWhy == "" {
						streamTypeWhy = stType.why
						streamTypeKind = stType.valueKind
						streamTypeRef = stType.ref
					}
				}
			} else if efWrongTypeKind == "" {
				efWrongTypeKind = e.val.Kind
			}
		case EmbeddedFileUnknown:
			if e.why == WhyDuplicateKey {
				hasEFDuplicate = true
			}
			if efEntryWhy == "" {
				efEntryWhy = e.why
				efEntryRef = e.ref
			}
		}
	}

	// Combine role evidence for untyped dictionaries outside EmbeddedFiles and
	// FileAttachment /FS:
	// - A /Resources subdictionary (ISO 32000-1, 7.8.3 Table 33) outweighs
	//   incidental generic references, unless it ALSO carries affirmative
	//   filespec evidence (/AF or a stream positively typed /EmbeddedFile),
	//   which is a genuine context conflict -> named undecided.
	if !inTree && !inAnnot && !isFilespecType && inResourceMap {
		if inAF || hasTypedEmbeddedStream {
			spec := makeSpec()
			spec.EFUnknown = true
			spec.EFState = EmbeddedFilePresent
			spec.EFWhy = WhyEmbeddedFileContextConflict
		} else if hasEFDuplicate {
			spec := makeSpec()
			spec.EFUnknown = true
			spec.EFState = EmbeddedFilePresent
			spec.EFWhy = WhyDuplicateKey
		} else if hasEFStreamTypeDuplicate {
			spec := makeSpec()
			spec.EFUnknown = true
			spec.EFState = EmbeddedFilePresent
			spec.EFWhy = WhyEmbeddedFileStreamTypeDuplicateKey
		} else if typeUnknown && typeEntry.why == WhyDuplicateKey {
			spec := makeSpec()
			spec.EFUnknown = true
			spec.TypeUnknown = true
			spec.TypeWhy = WhyDuplicateKey
		}
		return false, nil
	}

	// Outside EmbeddedFiles and FileAttachment /FS, a dictionary declaring a
	// non-Filespec /Type (or an EF dictionary declaring a /Type) is not a file
	// specification, unless /AF or a stream explicitly typed /EmbeddedFile
	// contradicts that /Type -> named undecided rather than silently clearing.
	hasContradictoryEF := hasTypedEmbeddedStream ||
		(inAF && (hasValidStream || efEntryWhy != "" || streamTypeWhy != "" || efWrongTypeKind != "" || hasOtherTypeStream))
	if !inTree && !inAnnot && isOtherType {
		if hasContradictoryEF {
			spec := makeSpec()
			spec.EFUnknown = true
			spec.EFState = EmbeddedFilePresent
			spec.EFWhy = WhyEmbeddedFileContextConflict
		} else if hasEFDuplicate {
			spec := makeSpec()
			spec.EFUnknown = true
			spec.EFState = EmbeddedFilePresent
			spec.EFWhy = WhyDuplicateKey
		} else if hasEFStreamTypeDuplicate {
			spec := makeSpec()
			spec.EFUnknown = true
			spec.EFState = EmbeddedFilePresent
			spec.EFWhy = WhyEmbeddedFileStreamTypeDuplicateKey
		}
		return false, nil
	}
	if !inTree && !inAnnot && !isFilespecType && efTypePresent {
		if hasContradictoryEF {
			spec := makeSpec()
			spec.EFUnknown = true
			spec.EFState = EmbeddedFilePresent
			spec.EFWhy = WhyEmbeddedFileContextConflict
		} else if hasEFDuplicate {
			spec := makeSpec()
			spec.EFUnknown = true
			spec.EFState = EmbeddedFilePresent
			spec.EFWhy = WhyDuplicateKey
		} else if hasEFStreamTypeDuplicate {
			spec := makeSpec()
			spec.EFUnknown = true
			spec.EFState = EmbeddedFilePresent
			spec.EFWhy = WhyEmbeddedFileStreamTypeDuplicateKey
		} else if typeUnknown && typeEntry.why == WhyDuplicateKey {
			spec := makeSpec()
			spec.EFUnknown = true
			spec.TypeUnknown = true
			spec.TypeWhy = WhyDuplicateKey
		}
		return false, nil
	}

	// Outside EmbeddedFiles and FileAttachment /FS, an uncertain /Type entry
	// (duplicate, wrong type, missing, or unreadable) prevents deciding whether
	// this dictionary is a file specification or another PDF object type.
	if !inTree && !inAnnot && typeUnknown {
		w.recordBadRef(typeEntry.ref, typeEntry.why)
		spec := makeSpec()
		spec.EFUnknown = true
		spec.TypeUnknown = true
		spec.TypeWhy = typeEntry.why
		spec.TypeValueKind = typeEntry.valueKind
		return false, nil
	}

	// Similarly, if an untyped dictionary's EF dictionary has an uncertain
	// /Type entry alongside candidate embedded file content, do not guess.
	if !inTree && !inAnnot && !isFilespecType && efTypeUnknown && (hasValidStream || inAF || efEntryWhy != "" || streamTypeWhy != "") {
		w.recordBadRef(efType.ref, efType.why)
		spec := makeSpec()
		spec.EFUnknown = true
		spec.EFState = EmbeddedFilePresent
		spec.EFWhy = efDictTypeWhy(efType.why)
		spec.EFValueKind = efType.valueKind
		return false, nil
	}

	efUnknownWhy := ""
	efUnknownKind := ""
	if !hasValidStream {
		switch {
		case inTree, inAnnot && !isFilespecType:
			// ISO 14289-1 7.11/7.18.7 and ISO 32000-1 Tables 44 and 184: an
			// EmbeddedFiles entry or an untyped FileAttachment /FS dictionary
			// with a genuinely empty EF dictionary does not prove an embedded
			// file. When EF carries an entry or stream-type defect instead,
			// still read F and UF so proven missing-name failures are retained
			// alongside the EF uncertainty.
			switch {
			case efEntryWhy != "":
				w.recordBadRef(efEntryRef, efEntryWhy)
				efUnknownWhy = efEntryWhy
			case streamTypeWhy != "":
				w.recordBadRef(streamTypeRef, streamTypeWhy)
				efUnknownWhy = efStreamTypeWhy(streamTypeWhy)
				efUnknownKind = streamTypeKind
			case efWrongTypeKind != "":
				efUnknownWhy = WhyWrongType
				efUnknownKind = efWrongTypeKind
			case hasOtherTypeStream:
				efUnknownWhy = WhyEmbeddedFileStreamWrongType
			default:
				spec := makeSpec()
				spec.EFUnknown = true
				spec.EFState = EmbeddedFilePresent
				spec.EFWhy = WhyEmbeddedFileNoStream
				return false, nil
			}
		case isFilespecType:
			switch {
			case efEntryWhy != "":
				w.recordBadRef(efEntryRef, efEntryWhy)
				efUnknownWhy = efEntryWhy
			case streamTypeWhy != "":
				w.recordBadRef(streamTypeRef, streamTypeWhy)
				efUnknownWhy = efStreamTypeWhy(streamTypeWhy)
				efUnknownKind = streamTypeKind
			case efWrongTypeKind != "":
				efUnknownWhy = WhyWrongType
				efUnknownKind = efWrongTypeKind
			case hasOtherTypeStream:
				efUnknownWhy = WhyEmbeddedFileStreamWrongType
			}
			// Typed /Type /Filespec outside EmbeddedFiles: fall through to
			// inspect F and UF (preserving both established empty-EF vectors
			// and proven missing-name failures alongside EF uncertainty).
		case inAF:
			if efEntryWhy != "" {
				w.recordBadRef(efEntryRef, efEntryWhy)
				spec := makeSpec()
				spec.EFUnknown = true
				spec.EFState = EmbeddedFilePresent
				spec.EFWhy = efEntryWhy
				return false, nil
			}
			if streamTypeWhy != "" {
				w.recordBadRef(streamTypeRef, streamTypeWhy)
				spec := makeSpec()
				spec.EFUnknown = true
				spec.EFState = EmbeddedFilePresent
				spec.EFWhy = efStreamTypeWhy(streamTypeWhy)
				spec.EFValueKind = streamTypeKind
				return false, nil
			}
			if efWrongTypeKind != "" {
				spec := makeSpec()
				spec.EFUnknown = true
				spec.EFState = EmbeddedFilePresent
				spec.EFWhy = WhyWrongType
				spec.EFValueKind = efWrongTypeKind
				return false, nil
			}
			if hasOtherTypeStream {
				spec := makeSpec()
				spec.EFUnknown = true
				spec.EFState = EmbeddedFilePresent
				spec.EFWhy = WhyEmbeddedFileStreamWrongType
				return false, nil
			}
			return false, nil
		default:
			if streamTypeWhy != "" {
				w.recordBadRef(streamTypeRef, streamTypeWhy)
				spec := makeSpec()
				spec.EFUnknown = true
				spec.EFState = EmbeddedFilePresent
				spec.EFWhy = efStreamTypeWhy(streamTypeWhy)
				spec.EFValueKind = streamTypeKind
				return false, nil
			}
			if efEntryWhy != "" {
				w.recordBadRef(efEntryRef, efEntryWhy)
				spec := makeSpec()
				spec.EFUnknown = true
				spec.EFState = EmbeddedFilePresent
				spec.EFWhy = efEntryWhy
				return false, nil
			}
			if hasEFDuplicate {
				spec := makeSpec()
				spec.EFUnknown = true
				spec.EFState = EmbeddedFilePresent
				spec.EFWhy = WhyDuplicateKey
				return false, nil
			}
			// Either only positively non-EmbeddedFile streams (such as XObject)
			// or no stream at all on an untyped dictionary: not an embedded file.
			return false, nil
		}
	}

	// An untyped dictionary outside EmbeddedFiles, FileAttachment /FS, and /AF
	// that has only an untyped stream in EF and no other Table 44 filespec keys
	// has unresolved applicability: report named undecided rather than guessing.
	if !inTree && !inAnnot && !isFilespecType && !inAF && !hasTypedEmbeddedStream && !hasFilespecKeys(d) {
		spec := makeSpec()
		spec.EFUnknown = true
		spec.EFState = EmbeddedFilePresent
		spec.EFWhy = WhyEmbeddedFileUntypedAmbiguous
		return false, nil
	}

	spec := makeSpec()
	spec.EFState = EmbeddedFilePresent
	spec.NamesChecked = true
	if efUnknownWhy != "" {
		spec.EFUnknown = true
		spec.EFWhy = efUnknownWhy
		spec.EFValueKind = efUnknownKind
		spec.EFEntryDuplicate = hasEFDuplicate && efUnknownWhy != WhyDuplicateKey
	} else {
		spec.EFEntryDuplicate = hasEFDuplicate
	}

	// F entry: file specification string (ISO 32000-1, 7.11.2, Table 44).
	// It is a string (not a PDF text string), so non-empty raw bytes suffice
	// without PDFDocEncoding or UTF-16BE decoding. Optional identity hashing
	// uses its own bounded budget and never blocks non-emptiness checks.
	fEntry := lookupEmbeddedFile(w.src, d, "F", "string")
	if err := w.src.stopped(); err != nil {
		return false, err
	}
	spec.F = EmbeddedFileName{
		State:     fEntry.state,
		Why:       fEntry.why,
		ValueKind: fEntry.valueKind,
	}
	if fEntry.state == EmbeddedFileUnknown {
		w.recordBadRef(fEntry.ref, fEntry.why)
	}
	if fEntry.state == EmbeddedFilePresent {
		raw := fEntry.val.Bytes
		if len(raw) > 0 {
			spec.F.NonEmpty = true
			spec.F.digest = w.hashOptionalBytes(raw, fEntry.ref)
		}
	}

	// UF entry: Unicode text string (ISO 32000-1, 7.9.2.2, Table 44).
	ufEntry := lookupEmbeddedFile(w.src, d, "UF", "string")
	if err := w.src.stopped(); err != nil {
		return false, err
	}
	spec.UF = EmbeddedFileName{
		State:     ufEntry.state,
		Why:       ufEntry.why,
		ValueKind: ufEntry.valueKind,
	}
	if ufEntry.state == EmbeddedFileUnknown {
		w.recordBadRef(ufEntry.ref, ufEntry.why)
	}
	if ufEntry.state == EmbeddedFilePresent {
		raw := ufEntry.val.Bytes
		if w.nameBudget >= 0 && len(raw) > w.nameBudget {
			spec.UF = EmbeddedFileName{State: EmbeddedFileUnknown, Why: WhyEmbeddedFileNameLimit}
		} else {
			if w.nameBudget >= 0 {
				w.nameBudget -= len(raw)
			}
			text, ok := decodeEmbeddedFileTextString(raw)
			if !ok {
				spec.UF = EmbeddedFileName{State: EmbeddedFileUnknown, Why: WhyBadText}
			} else if text != "" {
				spec.UF.NonEmpty = true
				spec.UF.digest = w.hashOptionalUF(text, ufEntry.ref)
			}
		}
	}
	return false, nil
}

// decodeEmbeddedFileTextString decodes a UF text string per ISO 14289-1:2014
// 6.2 and ISO 32000-1:2008 7.9.2.2 (UTF-16BE with leading FE FF BOM, or
// PDFDocEncoding per Table D.2). EF BB BF is not a UTF-8 BOM in PDF 1.7 and
// represents three PDFDocEncoding characters.
func decodeEmbeddedFileTextString(raw []byte) (string, bool) {
	if bytes.HasPrefix(raw, []byte{0xef, 0xbb, 0xbf}) {
		var b strings.Builder
		b.Grow(len(raw))
		for _, ch := range raw {
			r, ok := pdf.PDFDocRune(ch)
			if !ok {
				return "", false
			}
			b.WriteRune(r)
		}
		return b.String(), true
	}
	decoded, err := pdf.DecodeTextString(raw)
	if err != nil {
		return "", false
	}
	return decoded.Text, true
}

func hashBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:16])
}

func assignEmbeddedFileIdentities(ef *EmbeddedFiles) {
	anyGap := len(ef.Gaps) > 0
	specCounts := map[string]int{}
	for _, spec := range ef.Specs {
		content, stable := embeddedFileSpecIdentityContent(spec)
		spec.idContent = content
		specCounts[content]++
		if !stable {
			spec.idMayMove = true
		}
	}
	specSeen := map[string]int{}
	for _, spec := range ef.Specs {
		specSeen[spec.idContent]++
		spec.idN = specSeen[spec.idContent]
		if specCounts[spec.idContent] > 1 || anyGap {
			spec.idMayMove = true
		}
	}

	gapCounts := map[string]int{}
	for i := range ef.Gaps {
		g := &ef.Gaps[i]
		g.idContent = embeddedFileGapIdentityContent(g)
		gapCounts[g.idContent]++
	}
	gapSeen := map[string]int{}
	for i := range ef.Gaps {
		g := &ef.Gaps[i]
		gapSeen[g.idContent]++
		g.idN = gapSeen[g.idContent]
		g.idMayMove = gapCounts[g.idContent] > 1 || g.Slot >= 0 || g.Scope == GapGraph
	}
}

func embeddedFileSpecIdentityContent(s *EmbeddedFileSpec) (content string, stable bool) {
	if s.treeKeyDigest != "" {
		return "tree:" + s.treeKeyDigest, true
	}
	if s.UF.digest != "" {
		return "uf:" + s.UF.digest, true
	}
	if s.F.digest != "" {
		return "f:" + s.F.digest, true
	}
	if s.Origin == EmbeddedFileOriginFileAttachment && len(s.Pages) == 1 && s.Pages[0] > 0 {
		return fmt.Sprintf("attachment:p%d", s.Pages[0]), false
	}
	if s.Origin != "" {
		return string(s.Origin), false
	}
	return string(EmbeddedFileOriginOther), false
}

func embeddedFileGapIdentityContent(g *EmbeddedFileGap) string {
	switch {
	case g.keyDigest != "":
		return fmt.Sprintf("%s:%s", g.Scope, g.keyDigest)
	case g.Page > 0:
		return fmt.Sprintf("%s:p%d", g.Scope, g.Page)
	default:
		return string(g.Scope)
	}
}

// Locate identifies one embedded file specification without exposing raw
// filenames or inventing page numbers.
func (s *EmbeddedFileSpec) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	if err := ctx.Err(); err != nil {
		return rule.Location{}, rule.Identity{}, err
	}
	loc := rule.Location{On: rule.OnDocument, Object: embeddedFileObjectName(s.ref)}
	if s.Origin == EmbeddedFileOriginFileAttachment && !s.InTree && !s.InOther && len(s.Pages) == 1 && s.Pages[0] > 0 {
		obj := embeddedFileObjectName(s.ref)
		if obj == "" {
			obj = embeddedFileObjectName(s.annotRef)
		}
		loc = rule.Location{On: rule.OnAnnotation, Page: s.Pages[0], Object: obj}
	}
	n := max(s.idN, 1)
	content := s.idContent
	if content == "" {
		content, _ = embeddedFileSpecIdentityContent(s)
	}
	return loc, rule.Identity{
		Type:    "embedded-file",
		Content: content,
		N:       n,
		MayMove: s.idMayMove,
	}, nil
}

// Locate identifies an embedded-file traversal gap at its truthful document,
// page, or annotation location.
func (g EmbeddedFileGap) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	if err := ctx.Err(); err != nil {
		return rule.Location{}, rule.Identity{}, err
	}
	obj := embeddedFileObjectName(g.ref)
	var loc rule.Location
	switch g.Scope {
	case GapAnnotSubtype, GapFileAttachmentFS:
		if g.Page > 0 {
			loc = rule.Location{On: rule.OnAnnotation, Page: g.Page, Object: obj}
		} else {
			loc = rule.Location{On: rule.OnDocument, Object: obj}
		}
	case GapPage, GapPageAnnots, GapAnnot:
		if g.Page > 0 {
			loc = rule.Location{On: rule.OnPage, Page: g.Page, Object: obj}
		} else {
			loc = rule.Location{On: rule.OnDocument, Object: obj}
		}
	default:
		loc = rule.Location{On: rule.OnDocument, Object: obj}
	}
	n := max(g.idN, 1)
	content := g.idContent
	if content == "" {
		content = embeddedFileGapIdentityContent(&g)
	}
	return loc, rule.Identity{
		Type:    "embedded-file-gap",
		Content: content,
		N:       n,
		MayMove: g.idMayMove,
	}, nil
}

func embeddedFileObjectName(ref *pdf.Ref) string {
	if ref != nil && ref.Object > 0 && ref.Generation >= 0 && ref.Generation <= maxGeneration {
		return objectName(*ref)
	}
	return ""
}

func firstRef(a, b *pdf.Ref) *pdf.Ref {
	if a != nil {
		return cloneRef(a)
	}
	return cloneRef(b)
}

func efDictTypeWhy(why string) string {
	switch why {
	case WhyWrongType:
		return WhyEmbeddedFileDictTypeWrongType
	case WhyDuplicateKey:
		return WhyEmbeddedFileDictTypeDuplicateKey
	case WhyMissing:
		return WhyEmbeddedFileDictTypeUnresolved
	default:
		return WhyEmbeddedFileDictTypeUnreadable
	}
}

func efStreamTypeWhy(why string) string {
	switch why {
	case WhyWrongType:
		return WhyEmbeddedFileStreamTypeWrongType
	case WhyDuplicateKey:
		return WhyEmbeddedFileStreamTypeDuplicateKey
	case WhyMissing:
		return WhyEmbeddedFileStreamTypeUnresolved
	default:
		return WhyEmbeddedFileStreamTypeUnreadable
	}
}

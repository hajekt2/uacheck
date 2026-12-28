package facts

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/rule"
)

const (
	// maxContentLangSteps bounds the total content-scanning steps across a document.
	maxContentLangSteps = maxContentSteps
	// maxContentLangFormDepth bounds Form XObject nesting depth.
	maxContentLangFormDepth = 64
	// maxContentLangMarkDepth bounds marked-content nesting depth.
	maxContentLangMarkDepth = 256
	// maxContentLangChainDepth bounds /P parent-chain walks in ParentTree lookups.
	maxContentLangChainDepth = 256
	// maxContentLangStreamOutcomes bounds cached stream decode entries.
	maxContentLangStreamOutcomes = 65_536
	// maxContentLangSmallFormRecords defines small Form summaries that are
	// always eligible for caching (up to maxContentLangFormCacheEntries) even
	// after the large-summary record budget is full, preventing starvation of
	// small Forms and Form DAGs.
	maxContentLangSmallFormRecords = 64
	// streamDecodeStepCost and streamDecodeMinBytes ensure empty, tiny or
	// failed stream decodes always spend work and byte budgets.
	streamDecodeStepCost = 64
	streamDecodeMinBytes = 64
	// formReplayItemStepCost charges each replayed text group or marked record
	// against stepsLeft to reflect map-merge work per replay.
	formReplayItemStepCost = 16
)

// MaxContentLangCount bounds per-rule saturated item counts so they remain
// exact integers in JSON / IEEE-754 float64 even when summed across all rules.
var MaxContentLangCount = func() int {
	if uint64(math.MaxInt) > 1<<40 {
		return 1 << 40
	}
	return math.MaxInt >> 8
}()

// These limits are vars only so tests can exercise budget exhaustion and cache
// eviction deterministically without large synthetic fixtures.
var (
	// maxContentLangIssues bounds stored failure or undecided findings per rule.
	// Counts remain exact beyond this cap.
	maxContentLangIssues = 10_000
	// maxContentLangDecodedBytes bounds cumulative decoded stream and inline-image
	// bytes across one document.
	maxContentLangDecodedBytes = pdf.DefaultLimits().Bytes
	// maxContentLangParentTreeEntries bounds total ParentTree array elements
	// resolved lazily across pages and Form XObjects in one document.
	maxContentLangParentTreeEntries = 5_000_000
	// maxContentLangParentTreeCache bounds how many ParentTree arrays stay
	// cached simultaneously to keep peak memory proportional to active holders.
	maxContentLangParentTreeCache = 32
	// maxContentLangFormCacheRecords bounds total text groups and marked
	// records retained across large memoized Form XObject summaries in one
	// document.
	maxContentLangFormCacheRecords = 100_000
	// maxContentLangFormCacheEntries bounds total entries in formCache,
	// including small summaries cached after formCacheRecords is full.
	maxContentLangFormCacheEntries = 65_536
)

func satAdd(a, b int) int {
	if b <= 0 {
		return a
	}
	if a >= MaxContentLangCount || b >= MaxContentLangCount-a {
		return MaxContentLangCount
	}
	return a + b
}

// Content-language specific unknown reasons (kebab-case).
const (
	WhyContentUnreadable    = "page-content-unreadable"
	WhyFormXObjectCycle     = "form-xobject-cycle"
	WhyFormUnreadable       = "form-xobject-unreadable"
	WhyPropertiesUnreadable = "marked-properties-unreadable"
	WhyStructureIncomplete  = "structure-incomplete"
	WhyParentMissing        = "parent-missing"
)

// LangScope is one resolved /Lang entry state. No raw text is retained.
type LangScope struct {
	State     LangState
	Why       string
	ValueKind string
}

// langTagInfo holds the RFC 3066 / ISO 32000-1 14.9.2.2 syntax classification
// of one /Lang entry without retaining its raw text.
type langTagInfo struct {
	State     TagState
	Problem   string
	Bytes     int
	Why       string
	ValueKind string
}

// TextEntryState classifies an /ActualText, /Alt, or /E entry.
type TextEntryState int

const (
	TextEntryAbsent TextEntryState = iota
	// TextEntryEmpty means a readable empty PDF text string ("", <FEFF>) is
	// present. It is still judged under actualtext-declares-language,
	// alternative-text-declares-language, and expansion-text-declares-language,
	// but an empty /ActualText does not replace or excuse enclosed content
	// (ISO 32000-1, 14.9.4).
	TextEntryEmpty
	// TextEntryPresent means a readable non-empty PDF text string is present.
	TextEntryPresent
	TextEntryUnknown
)

// TextEntry is one resolved /ActualText, /Alt, or /E entry state. No raw text is retained.
type TextEntry struct {
	State     TextEntryState
	Why       string
	ValueKind string
}

// ContentLangIssueKind classifies a failure or undecided item so the rule layer
// can produce crisp, rule-specific messages without leaking raw document text.
type ContentLangIssueKind int

const (
	// Failure kinds.
	CLFailLanguageMissing ContentLangIssueKind = iota + 1
	CLFailLanguageEmptyCatalog
	CLFailLanguageEmptyScope
	CLFailLangMalformed

	// Undecided kinds.
	CLUndecidedCatalog
	CLUndecidedCatalogLang
	CLUndecidedScopeLang
	CLUndecidedLangSyntax
	CLUndecidedEntry
	CLUndecidedActualTextUnknown
	CLUndecidedActualTextReachability
	CLUndecidedPageTree
	CLUndecidedPageContent
	CLUndecidedTreeGap
	CLUndecidedUnknownTypeBranch
	CLUndecidedParentTree
	CLUndecidedSharedElement
)

// ContentLangIssue is one failure or undecided fact observed for a content-language rule.
type ContentLangIssue struct {
	Kind      ContentLangIssueKind
	Code      string
	Why       string
	ValueKind string
	Target    rule.Target
	Facts     map[string]any
}

// ContentLangRuleFacts holds the exact counts and bounded issues for one of the
// four content-language rules.
type ContentLangRuleFacts struct {
	Passed              int
	Failed              int
	Failures            []ContentLangIssue
	DroppedFailures     int
	Undecided           []ContentLangIssue
	DroppedUndecided    int
	CatalogLangAffected int
}

func (r *ContentLangRuleFacts) addFailure(issue ContentLangIssue) {
	if len(r.Failures) < maxContentLangIssues {
		r.Failures = append(r.Failures, issue)
	} else {
		r.DroppedFailures = satAdd(r.DroppedFailures, 1)
	}
}

func (r *ContentLangRuleFacts) addUndecided(issue ContentLangIssue) {
	if len(r.Undecided) < maxContentLangIssues {
		r.Undecided = append(r.Undecided, issue)
	} else {
		r.DroppedUndecided = satAdd(r.DroppedUndecided, 1)
	}
}

// ContentLanguage holds the shared facts for the four ISO 14289-1:2014 7.2
// content-language conformance rules (Matterhorn 11-001 and 11-002).
// No raw PDF text from /Lang, /ActualText, /Alt, /E, or page text runs is retained.
type ContentLanguage struct {
	CatalogUnknown   bool
	CatalogWhy       string
	CatalogValueKind string
	CatalogTarget    rule.Target
	CatalogLang      LangScope

	PageTreeIncomplete bool
	PageTreeWhy        string

	TextRuns   ContentLangRuleFacts
	ActualText ContentLangRuleFacts
	AltText    ContentLangRuleFacts
	Expansion  ContentLangRuleFacts
	// LangSyntax holds well-formedness results for /Lang entries on visited
	// structure elements and marked-content property lists (ISO 14289-1, 7.2;
	// ISO 32000-1, 14.9.2.2).
	LangSyntax ContentLangRuleFacts
}

// ContentLanguage computes and caches the content-language facts for d.
// The only returned error is context cancellation or deadline, and nothing is
// cached on cancellation.
func (d *Document) ContentLanguage(ctx context.Context) (*ContentLanguage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if d == nil || d.PDF == nil {
		cl := &ContentLanguage{
			CatalogUnknown:     true,
			CatalogWhy:         WhyMissing,
			CatalogTarget:      contentLangDocTarget{kind: "catalog"},
			CatalogLang:        LangScope{State: LangUnknown, Why: WhyMissing},
			PageTreeIncomplete: true,
			PageTreeWhy:        WhyMissing,
		}
		issue := ContentLangIssue{
			Kind:   CLUndecidedCatalog,
			Code:   "catalog-unresolved",
			Why:    WhyMissing,
			Target: cl.CatalogTarget,
			Facts:  map[string]any{"entry": "Catalog"},
		}
		cl.TextRuns.addUndecided(issue)
		cl.ActualText.addUndecided(issue)
		cl.AltText.addUndecided(issue)
		cl.Expansion.addUndecided(issue)
		cl.LangSyntax.addUndecided(issue)
		return cl, nil
	}
	if d.contentLanguage != nil {
		return d.contentLanguage, nil
	}
	cl, err := readContentLanguage(ctx, d)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d.contentLanguage = cl
	return cl, nil
}

func readContentLanguage(ctx context.Context, d *Document) (*ContentLanguage, error) {
	out, _, err := readContentLanguageWithReader(ctx, d)
	return out, err
}

func readContentLanguageWithReader(ctx context.Context, d *Document) (*ContentLanguage, *contentLangReader, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	catLang, err := d.CatalogLanguage(ctx)
	if err != nil {
		return nil, nil, err
	}
	tree, err := d.Tree(ctx)
	if err != nil {
		return nil, nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}

	src := &source{ctx: ctx, doc: d.PDF}
	out := &ContentLanguage{
		CatalogUnknown:   catLang.CatalogUnknown,
		CatalogWhy:       catLang.Why,
		CatalogValueKind: catLang.ValueKind,
		CatalogTarget:    catLang,
	}
	out.CatalogLang, err = resolveCatalogLangScope(src, catLang)
	if err != nil {
		return nil, nil, err
	}

	// Validate page-tree completeness so malformed or ambiguous page trees never
	// produce a false pass or not_applicable.
	out.PageTreeIncomplete, out.PageTreeWhy, err = validateContentLangPageTree(src, out.CatalogUnknown, out.CatalogWhy)
	if err != nil {
		return nil, nil, err
	}

	r := newContentLangReader(ctx, d, src, tree, out)
	if err := r.analyzeStructure(); err != nil {
		return nil, nil, err
	}
	if err := r.scanPages(); err != nil {
		return nil, nil, err
	}
	if err := src.stopped(); err != nil {
		return nil, nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	r.finalize()
	return out, r, nil
}

// resolveCatalogLangScope derives the content-language scope from CatalogLanguage
// without retaining text. For TagMalformed entries whose bytes are decodable,
// it inspects only whether the decoded string is whitespace-only vs non-blank.
func resolveCatalogLangScope(src *source, cat *CatalogLanguage) (LangScope, error) {
	if cat.CatalogUnknown {
		return LangScope{State: LangUnknown, Why: cat.Why, ValueKind: cat.ValueKind}, nil
	}
	switch cat.State {
	case TagAbsent:
		return LangScope{State: LangAbsent}, nil
	case TagEmpty:
		return LangScope{State: LangEmpty}, nil
	case TagWellFormed:
		return LangScope{State: LangDeclared}, nil
	case TagUnknown:
		return LangScope{State: LangUnknown, Why: cat.Why, ValueKind: cat.ValueKind}, nil
	case TagMalformed:
		if cat.Problem == TagNotDecodable {
			return LangScope{State: LangUnknown, Why: WhyBadText}, nil
		}
		// Syntax validation belongs to document-language-well-formed; here we only
		// distinguish whitespace-only vs non-blank readable strings.
		if src.doc == nil || src.doc.CatalogRef == nil {
			return LangScope{State: LangUnknown, Why: WhyMissing}, nil
		}
		catalog, why := src.resolve(reference(*src.doc.CatalogRef), "dictionary")
		if err := src.stopped(); err != nil {
			return LangScope{}, err
		}
		if why != "" || catalog.Kind != "dictionary" {
			return LangScope{State: LangUnknown, Why: WhyUnreadable}, nil
		}
		entry := lookupOutlineEntry(src, src.newDict(catalog), "Lang", "string")
		if err := src.stopped(); err != nil {
			return LangScope{}, err
		}
		if entry.state != OutlineEntryPresent {
			return LangScope{State: LangUnknown, Why: entry.why, ValueKind: entry.valueKind}, nil
		}
		return classifyLangBytes(entry.val.Bytes), nil
	}
	return LangScope{State: LangUnknown, Why: WhyUnreadable}, nil
}

// classifyLangBytes classifies raw PDF string bytes of a /Lang entry.
func classifyLangBytes(raw []byte) LangScope {
	if len(raw) > maxOutlineLangBytes {
		return LangScope{State: LangUnknown, Why: WhyOutlineLangLimit}
	}
	if bytes.HasPrefix(raw, []byte{0xfe, 0xff}) {
		decoded, err := pdf.DecodeTextString(raw)
		switch {
		case err != nil:
			return LangScope{State: LangUnknown, Why: WhyBadText}
		case len(decoded.Languages) > 0:
			return LangScope{State: LangUnknown, Why: WhyOutlineLangEscape}
		case isAllOutlineWhiteSpace(strings.TrimRight(decoded.Text, "\x00")):
			return LangScope{State: LangEmpty}
		default:
			return LangScope{State: LangDeclared}
		}
	}
	// ISO 32000-1 7.9.2.2: single-byte text strings use PDFDocEncoding.
	// Real producers occasionally emit C-style trailing NUL bytes (e.g.
	// "EN-US\x00"); syntax validation belongs to document-language-well-formed,
	// whereas language-presence checks only whether a non-blank string is set.
	trimmed := bytes.TrimRight(raw, "\x00")
	hasNonSpace := false
	for _, b := range trimmed {
		if b == 0x00 {
			continue
		}
		if r, ok := pdf.PDFDocRune(b); ok {
			if !isOutlineWhiteSpace(r) {
				hasNonSpace = true
			}
			continue
		}
		// Undefined non-NUL single-byte code point: non-blank (malformed syntax
		// is reported by language-tag syntax rules, not as an undecodable crash).
		hasNonSpace = true
	}
	if !hasNonSpace {
		return LangScope{State: LangEmpty}
	}
	return LangScope{State: LangDeclared}
}

// classifyTextEntryBytes checks whether raw PDF string bytes form a readable
// text string for /ActualText, /Alt, or /E. Empty strings ("" or <FEFF>) are
// classified as TextEntryEmpty so they are still judged for language presence
// without excusing enclosed text runs, /Alt, or inner /ActualText.
// Inline UTF-16BE language escapes are not interpreted as language declarations.
func classifyTextEntryBytes(raw []byte) TextEntry {
	if bytes.HasPrefix(raw, []byte{0xfe, 0xff}) {
		if len(raw)%2 != 0 {
			return TextEntry{State: TextEntryUnknown, Why: WhyBadText}
		}
		if len(raw) == 2 {
			return TextEntry{State: TextEntryEmpty}
		}
		for pos := 2; pos < len(raw); pos += 2 {
			u := binary.BigEndian.Uint16(raw[pos:])
			if u >= 0xdc00 && u <= 0xdfff {
				return TextEntry{State: TextEntryUnknown, Why: WhyBadText}
			}
			if u >= 0xd800 && u <= 0xdbff {
				if pos+2 >= len(raw) {
					return TextEntry{State: TextEntryUnknown, Why: WhyBadText}
				}
				low := binary.BigEndian.Uint16(raw[pos+2:])
				if low < 0xdc00 || low > 0xdfff {
					return TextEntry{State: TextEntryUnknown, Why: WhyBadText}
				}
				pos += 2
			}
		}
		return TextEntry{State: TextEntryPresent}
	}
	if len(raw) == 0 {
		return TextEntry{State: TextEntryEmpty}
	}
	return TextEntry{State: TextEntryPresent}
}

// validateContentLangPageTree checks that the page tree is unambiguous and that
// every leaf referenced by PageNodes matches d.PDF.Pages.
func validateContentLangPageTree(src *source, catalogUnknown bool, catalogWhy string) (bool, string, error) {
	if catalogUnknown {
		return true, catalogWhy, nil
	}
	if src.doc.PageCountMismatch {
		return true, WhyPageTreeIncomplete, nil
	}
	catalog, why := src.resolve(reference(*src.doc.CatalogRef), "dictionary")
	if err := src.stopped(); err != nil {
		return false, "", err
	}
	if why != "" || catalog.Kind != "dictionary" {
		if why == "" {
			why = WhyUnreadable
		}
		return true, why, nil
	}
	pagesRoot, why := src.get(src.newDict(catalog), "Pages", "dictionary")
	if err := src.stopped(); err != nil {
		return false, "", err
	}
	if why != "" {
		return true, why, nil
	}
	if pagesRoot.Kind != "dictionary" || pagesRoot.ref == nil {
		return true, WhyPageTreeIncomplete, nil
	}
	rootDict := src.newDict(pagesRoot)
	rootCount, countWhy := src.get(rootDict, "Count", "integer")
	if err := src.stopped(); err != nil {
		return false, "", err
	}
	if countWhy != "" {
		return true, countWhy, nil
	}
	if rootCount.Integer == nil || *rootCount.Integer != int64(len(src.doc.Pages)) {
		return true, WhyPageTreeIncomplete, nil
	}
	if len(src.doc.PageNodes) == 0 || src.doc.PageNodes[0] != *pagesRoot.ref {
		return true, WhyPageTreeIncomplete, nil
	}

	nodeSet := make(map[pdf.Ref]bool, len(src.doc.PageNodes))
	for _, ref := range src.doc.PageNodes {
		nodeSet[ref] = true
	}
	pageSet := make(map[pdf.Ref]bool, len(src.doc.Pages))
	for _, p := range src.doc.Pages {
		pageSet[p.ObjectRef] = true
	}

	seenLeaves := make(map[pdf.Ref]bool, len(src.doc.Pages))
	leafCount := 0
	for _, ref := range src.doc.PageNodes {
		if err := src.ctx.Err(); err != nil {
			return false, "", err
		}
		node, nodeWhy := src.resolve(reference(ref), "dictionary")
		if err := src.stopped(); err != nil {
			return false, "", err
		}
		if nodeWhy != "" || node.Kind != "dictionary" {
			if nodeWhy == "" {
				nodeWhy = WhyPageTreeIncomplete
			}
			return true, nodeWhy, nil
		}
		d := src.newDict(node)
		if _, typeWhy := src.get(d, "Type", "name"); typeWhy != "" {
			return true, typeWhy, nil
		}
		if cnt, cntWhy := src.get(d, "Count", "integer"); cntWhy != "" || cnt.Integer == nil {
			if cntWhy == "" {
				cntWhy = WhyPageTreeIncomplete
			}
			return true, cntWhy, nil
		}
		kids, kidsWhy := src.get(d, "Kids", "array")
		if err := src.stopped(); err != nil {
			return false, "", err
		}
		if kidsWhy != "" || kids.Kind != "array" {
			if kidsWhy == "" {
				kidsWhy = WhyPageTreeIncomplete
			}
			return true, kidsWhy, nil
		}
		for _, kid := range kids.Array {
			if kid.Kind != "reference" || kid.Ref == nil {
				return true, WhyPageTreeIncomplete, nil
			}
			kref := *kid.Ref
			if nodeSet[kref] {
				continue
			}
			if !pageSet[kref] || seenLeaves[kref] {
				return true, WhyPageTreeIncomplete, nil
			}
			seenLeaves[kref] = true
			leafCount++
		}
	}
	if leafCount != len(src.doc.Pages) {
		return true, WhyPageTreeIncomplete, nil
	}
	return false, "", nil
}

// --- Reader state & caches ---

type contentLangReader struct {
	ctx  context.Context
	doc  *Document
	src  *source
	tree *Tree
	out  *ContentLanguage

	rootRef *pdf.Ref

	// Tree analysis indices.
	visitedRefs             map[pdf.Ref]*Element
	privateRefs             map[pdf.Ref]bool
	unknownTypeHidden       map[pdf.Ref]bool
	treeHasLosesGap         bool
	structTreeUnusable      bool
	structTreeUnusWhy       string
	treeGaps                []*Gap
	unknownTypeBranches     []*Element
	unknownTypeLangBranches []*Element

	// Indirect string / entry / properties / XObject caches (avoid repeated work).
	langCache    map[pdf.Ref]LangScope
	langTagCache map[pdf.Ref]langTagInfo
	entryCache   map[pdf.Ref]TextEntry
	propCache    map[pdf.Ref]propDictFacts

	// ParentTree & /P chain caches.
	parentTreeLoaded      bool
	parentTreeUnsure      bool
	parentTreeWhy         string
	parentTreeRaw         map[int64]pdf.SyntaxValue
	parentTreeDup         map[int64]bool
	parentTreeSlots       map[int64]clParentTreeEntry
	parentTreeArrayBudget int
	chainCache            map[pdf.Ref]elemChain

	// Content stream & Form XObject budgets & caches.
	stepsLeft             int
	decodedBytesLeft      int64
	decodedBytesExhausted bool
	streamCache           map[pdf.Ref]cachedStream
	streamDecodeCount     int
	xobjCache             map[pdf.Ref]xobjMeta
	formCache             map[formCacheKey]*formSummary
	formCacheRecords      int
	activeForms           map[pdf.Ref]bool

	// Deduplication maps for text-run groups and page undecided state.
	textRunGroups      map[textRunGroupKey]*textRunGroup
	textRunOrder       []textRunGroupKey
	textRunFailGroups  int
	textRunUndecGroups int
	pageUndecided      map[int]bool
}

type cachedStream struct {
	data []byte
	why  string
}

type propDictFacts struct {
	ownLang    LangScope
	ownLangTag langTagInfo
	ownAct     TextEntry
	ownAlt     TextEntry
	ownExp     TextEntry
	hasMCID    bool
	mcid       int64
	mcidWhy    string
	mcidKind   string
}

type clParentTreeEntry struct {
	hasArray bool
	array    []pdf.SyntaxValue
	hasWhole bool
	whole    pdf.SyntaxValue
	why      string
}

type elemChain struct {
	associated bool
	unknown    bool
	why        string
	valueKind  string
	lang       LangScope
	actualText TextEntry
	element    *Element // visited *Element if associated element is visited
}

type xobjMeta struct {
	kind             string // "Image", "Form", "PS", or ""
	why              string
	valueKind        string
	hasOwnResources  bool
	ownResources     value
	resourcesWhy     string
	hasStructParents bool
	structParents    int64
	structParentsWhy string
	hasStructParent  bool
	structParent     int64
	structParentWhy  string
	stream           pdf.SyntaxValue
}

type formCacheKey struct {
	formRef    pdf.Ref
	pageResKey int // 0 when form has its own resources; 1-based page number when inheriting page resources
	outerLang  LangScope
	outerAct   TextEntry
}

type formTextGroup struct {
	isFail         bool
	kind           ContentLangIssueKind
	code           string
	why            string
	valueKind      string
	elem           *Element
	formRef        *pdf.Ref
	mcids          []int
	mcidsTruncated bool
	mcidSeen       map[int]bool
	runs           int
}

type formMarkedRecord struct {
	ruleKind  int // 1=ActualText, 2=Alt, 3=Expansion, 4=LangSyntax
	isFail    bool
	kind      ContentLangIssueKind
	code      string
	why       string
	valueKind string
	bytes     int
	elem      *Element
	formRef   *pdf.Ref
	mcid      *int
	tag       string
	ordinal   int
	entryName string
}

type formMarkedKey struct {
	ruleKind int
	formRef  pdf.Ref
	ordinal  int
	isFail   bool
	code     string
}

type formSummary struct {
	textPassed, textFailed, textCatAffected int
	actPassed, actFailed, actCatAffected    int
	altPassed, altFailed, altCatAffected    int
	expPassed, expFailed, expCatAffected    int
	langPassed, langFailed                  int
	actStoredFail, actStoredUndec           int
	altStoredFail, altStoredUndec           int
	expStoredFail, expStoredUndec           int
	langStoredFail, langStoredUndec         int
	actDroppedFail, actDroppedUndec         int
	altDroppedFail, altDroppedUndec         int
	expDroppedFail, expDroppedUndec         int
	langDroppedFail, langDroppedUndec       int
	textGroups                              []formTextGroup
	markedRecords                           []formMarkedRecord
	undecidedWhy                            string
	undecidedCode                           string
	undecidedKind                           ContentLangIssueKind
	undecidedValueKind                      string
	undecidedForm                           *pdf.Ref
	usedPageRes                             bool
}

// textRunGroupKey merges text-run issues on one page/element/form sharing the
// same code (including empty catalog and empty scope Lang under "language-empty"
// so finding identities remain unique per page target).
type textRunGroupKey struct {
	page    int
	elemIdx int // -1 if untagged or unvisited
	formRef pdf.Ref
	isFail  bool
	code    string
}

type textRunGroup struct {
	isFail         bool
	kind           ContentLangIssueKind
	code           string
	why            string
	valueKind      string
	page           int
	elem           *Element
	formRef        *pdf.Ref
	mcids          []int
	mcidsTruncated bool
	mcidSeen       map[int]bool
	runs           int
}

func newContentLangReader(ctx context.Context, d *Document, src *source, tree *Tree, out *ContentLanguage) *contentLangReader {
	r := &contentLangReader{
		ctx:                   ctx,
		doc:                   d,
		src:                   src,
		tree:                  tree,
		out:                   out,
		visitedRefs:           make(map[pdf.Ref]*Element, len(tree.Elements)),
		privateRefs:           map[pdf.Ref]bool{},
		unknownTypeHidden:     map[pdf.Ref]bool{},
		langCache:             map[pdf.Ref]LangScope{},
		langTagCache:          map[pdf.Ref]langTagInfo{},
		entryCache:            map[pdf.Ref]TextEntry{},
		propCache:             map[pdf.Ref]propDictFacts{},
		parentTreeArrayBudget: maxContentLangParentTreeEntries,
		chainCache:            map[pdf.Ref]elemChain{},
		stepsLeft:             maxContentLangSteps,
		decodedBytesLeft:      maxContentLangDecodedBytes,
		streamCache:           map[pdf.Ref]cachedStream{},
		xobjCache:             map[pdf.Ref]xobjMeta{},
		formCache:             map[formCacheKey]*formSummary{},
		activeForms:           map[pdf.Ref]bool{},
		textRunGroups:         map[textRunGroupKey]*textRunGroup{},
		pageUndecided:         map[int]bool{},
	}
	if d.PDF.CatalogRef != nil && !out.CatalogUnknown {
		if cat, why := src.resolve(reference(*d.PDF.CatalogRef), "dictionary"); why == "" && cat.Kind == "dictionary" {
			if rootVal, rootWhy := src.get(src.newDict(cat), "StructTreeRoot", "dictionary"); rootWhy == "" && rootVal.Kind == "dictionary" {
				r.rootRef = cloneRef(rootVal.ref)
			}
		}
	}
	return r
}

// --- Entry readers (indirect-aware & cached) ---

func (r *contentLangReader) readLangEntry(d dict) LangScope {
	scope, _ := r.readLangEntryAndTag(d)
	return scope
}

func (r *contentLangReader) readLangEntryAndTag(d dict) (LangScope, langTagInfo) {
	raw, present := d.entries["Lang"]
	if d.duplicates["Lang"] {
		return LangScope{State: LangUnknown, Why: WhyDuplicateKey}, langTagInfo{State: TagUnknown, Why: WhyDuplicateKey}
	}
	if !present {
		return LangScope{State: LangAbsent}, langTagInfo{State: TagAbsent}
	}
	v, why := r.src.resolve(raw)
	if why != "" {
		return LangScope{State: LangUnknown, Why: why}, langTagInfo{State: TagUnknown, Why: why}
	}
	if v.Kind == "" {
		return LangScope{State: LangAbsent}, langTagInfo{State: TagAbsent}
	}
	if v.Kind != "string" {
		return LangScope{State: LangUnknown, Why: WhyWrongType, ValueKind: v.Kind}, langTagInfo{State: TagUnknown, Why: WhyWrongType, ValueKind: v.Kind}
	}
	var scope LangScope
	var tag langTagInfo
	if v.ref != nil {
		if cached, ok := r.langCache[*v.ref]; ok {
			scope = cached
		} else {
			scope = classifyLangBytes(v.Bytes)
			r.langCache[*v.ref] = scope
		}
		if cachedTag, ok := r.langTagCache[*v.ref]; ok {
			tag = cachedTag
		} else {
			tag = classifyLangTag(v.Bytes)
			r.langTagCache[*v.ref] = tag
		}
		return scope, tag
	}
	return classifyLangBytes(v.Bytes), classifyLangTag(v.Bytes)
}

func classifyLangTag(raw []byte) langTagInfo {
	c := classifyLanguage(raw)
	return langTagInfo{
		State:     c.State,
		Problem:   c.Problem,
		Bytes:     c.Bytes,
		Why:       c.Why,
		ValueKind: c.ValueKind,
	}
}

func (r *contentLangReader) readTextEntry(d dict, key string) TextEntry {
	raw, present := d.entries[key]
	if d.duplicates[key] {
		return TextEntry{State: TextEntryUnknown, Why: WhyDuplicateKey}
	}
	if !present {
		return TextEntry{State: TextEntryAbsent}
	}
	v, why := r.src.resolve(raw)
	if why != "" {
		return TextEntry{State: TextEntryUnknown, Why: why}
	}
	if v.Kind == "" {
		return TextEntry{State: TextEntryAbsent}
	}
	if v.Kind != "string" {
		return TextEntry{State: TextEntryUnknown, Why: WhyWrongType, ValueKind: v.Kind}
	}
	if v.ref != nil {
		if cached, ok := r.entryCache[*v.ref]; ok {
			return cached
		}
		res := classifyTextEntryBytes(v.Bytes)
		r.entryCache[*v.ref] = res
		return res
	}
	return classifyTextEntryBytes(v.Bytes)
}

// --- Step 1: Structure Tree Analysis ---

func (r *contentLangReader) analyzeStructure() error {
	t := r.tree
	if t.State == Unknown {
		r.treeHasLosesGap = true
		r.structTreeUnusable = true
		if g := t.Gap(); g != nil {
			r.structTreeUnusWhy = g.Reason
		} else {
			r.structTreeUnusWhy = WhyUnreadable
		}
		return nil
	}
	if t.State == Absent {
		return nil
	}

	for _, g := range t.Gaps() {
		if g.Element != nil && (g.Element.Type == "Private" || g.Element.Hidden()) {
			continue
		}
		if g.Loses {
			r.treeHasLosesGap = true
			r.treeGaps = append(r.treeGaps, g)
		}
	}

	n := len(t.Elements)
	inPrivate := make([]bool, n)
	belowUnknownType := make([]bool, n)
	structLang := make([]LangScope, n)
	structAct := make([]TextEntry, n)
	unknownTypeReported := map[*Element]bool{}
	unknownTypeLangReported := map[*Element]bool{}

	for i, e := range t.Elements {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		if e.Parent != nil {
			p := e.Parent.index
			inPrivate[i] = inPrivate[p] || e.Parent.Type == "Private"
			belowUnknownType[i] = !inPrivate[i] && (belowUnknownType[p] || e.Parent.TypeUnknown())
		}
		if inPrivate[i] {
			if e.Ref != nil {
				r.privateRefs[*e.Ref] = true
			}
			continue
		}
		if belowUnknownType[i] {
			if e.Ref != nil {
				r.unknownTypeHidden[*e.Ref] = true
			}
			// Find the nearest ancestor of unknown type and note if this hidden
			// branch carries any ActualText, Alt, E, or Lang.
			ownAct := r.readTextEntry(e.entries, "ActualText")
			ownAlt := r.readTextEntry(e.entries, "Alt")
			ownExp := r.readTextEntry(e.entries, "E")
			_, ownLangTag := r.readLangEntryAndTag(e.entries)
			if err := r.src.stopped(); err != nil {
				return err
			}
			if ownAct.State != TextEntryAbsent || ownAlt.State != TextEntryAbsent || ownExp.State != TextEntryAbsent || ownLangTag.State != TagAbsent {
				anc := e.Parent
				for anc != nil && !anc.TypeUnknown() {
					anc = anc.Parent
				}
				if anc != nil {
					if (ownAct.State != TextEntryAbsent || ownAlt.State != TextEntryAbsent || ownExp.State != TextEntryAbsent) && !unknownTypeReported[anc] {
						unknownTypeReported[anc] = true
						r.unknownTypeBranches = append(r.unknownTypeBranches, anc)
					}
					if ownLangTag.State != TagAbsent && !unknownTypeLangReported[anc] {
						unknownTypeLangReported[anc] = true
						r.unknownTypeLangBranches = append(r.unknownTypeLangBranches, anc)
					}
				}
			}
			continue
		}

		// Visited structure element.
		if e.Ref != nil {
			r.visitedRefs[*e.Ref] = e
		}

		ownLang, ownLangTag := r.readLangEntryAndTag(e.entries)
		ownAct := r.readTextEntry(e.entries, "ActualText")
		ownAlt := r.readTextEntry(e.entries, "Alt")
		ownExp := r.readTextEntry(e.entries, "E")
		if err := r.src.stopped(); err != nil {
			return err
		}

		if e.Type != "Private" {
			r.judgeStructLangTag(e, ownLangTag)
		}

		// Resolve inherited language for e.
		if ownLang.State != LangAbsent {
			structLang[i] = ownLang
		} else if e.ListedAgain() {
			structLang[i] = LangScope{State: LangUnknown, Why: WhySharedKid}
		} else if e.Parent != nil {
			structLang[i] = structLang[e.Parent.index]
		} else {
			structLang[i] = LangScope{State: LangAbsent}
		}

		// Enclosing ActualText BEFORE applying e's own ActualText.
		outerAct := TextEntry{State: TextEntryAbsent}
		if e.Parent != nil {
			outerAct = structAct[e.Parent.index]
		}
		if e.ListedAgain() {
			outerAct = TextEntry{State: TextEntryUnknown, Why: WhySharedKid}
		}
		structAct[i] = combineActualText(outerAct, ownAct)

		// Judge e's own ActualText, Alt, and E.
		r.judgeStructEntry(&r.out.ActualText, "ActualText", e, ownAct, outerAct, structLang[i], true)
		r.judgeStructEntry(&r.out.AltText, "Alt", e, ownAlt, outerAct, structLang[i], true)
		r.judgeStructEntry(&r.out.Expansion, "E", e, ownExp, TextEntry{State: TextEntryAbsent}, structLang[i], false)
	}
	return nil
}

func (r *contentLangReader) judgeStructLangTag(e *Element, tag langTagInfo) {
	switch tag.State {
	case TagAbsent:
		return
	case TagEmpty, TagWellFormed:
		r.out.LangSyntax.Passed++
	case TagMalformed:
		r.out.LangSyntax.Failed++
		r.out.LangSyntax.addFailure(ContentLangIssue{
			Kind:   CLFailLangMalformed,
			Code:   "language-not-a-tag",
			Why:    tag.Problem,
			Target: e,
			Facts: map[string]any{
				"problem": tag.Problem,
				"bytes":   tag.Bytes,
				"source":  "structure-element",
			},
		})
	default:
		f := map[string]any{"entry": "Lang", "source": "structure-element"}
		if tag.ValueKind != "" {
			f["value_kind"] = tag.ValueKind
		}
		r.out.LangSyntax.addUndecided(ContentLangIssue{
			Kind:      CLUndecidedLangSyntax,
			Code:      langUnknownCode(tag.Why),
			Why:       tag.Why,
			ValueKind: tag.ValueKind,
			Target:    e,
			Facts:     f,
		})
	}
}

func combineActualText(outer, own TextEntry) TextEntry {
	if outer.State == TextEntryPresent || own.State == TextEntryPresent {
		return TextEntry{State: TextEntryPresent}
	}
	if outer.State == TextEntryUnknown {
		return outer
	}
	if own.State == TextEntryUnknown {
		return own
	}
	return TextEntry{State: TextEntryAbsent}
}

func (r *contentLangReader) judgeStructEntry(rf *ContentLangRuleFacts, entryName string, e *Element, own TextEntry, outerAct TextEntry, scopeLang LangScope, excusable bool) {
	switch own.State {
	case TextEntryAbsent:
		return
	case TextEntryUnknown:
		facts := map[string]any{"entry": entryName, "source": "structure-element"}
		if own.ValueKind != "" {
			facts["value_kind"] = own.ValueKind
		}
		rf.addUndecided(ContentLangIssue{
			Kind:      CLUndecidedEntry,
			Code:      entryUnknownCode(entryName, own.Why),
			Why:       own.Why,
			ValueKind: own.ValueKind,
			Target:    e,
			Facts:     facts,
		})
		return
	}

	if excusable {
		switch outerAct.State {
		case TextEntryPresent:
			return
		case TextEntryUnknown:
			kind := CLUndecidedActualTextUnknown
			code := "enclosing-actualtext-unresolved"
			if outerAct.Why == WhySharedKid {
				kind = CLUndecidedSharedElement
				code = WhySharedKid
			}
			rf.addUndecided(ContentLangIssue{
				Kind:      kind,
				Code:      code,
				Why:       outerAct.Why,
				ValueKind: outerAct.ValueKind,
				Target:    e,
				Facts:     map[string]any{"entry": entryName, "source": "structure-element"},
			})
			return
		}
	}

	r.judgeLanguage(rf, entryName, "structure-element", e, scopeLang, nil)
}

// judgeLanguage judges one item against scopeLang falling back to CatalogLang.
func (r *contentLangReader) judgeLanguage(rf *ContentLangRuleFacts, entryName, sourceKind string, target rule.Target, scopeLang LangScope, extraFacts map[string]any) {
	mkFacts := func() map[string]any {
		f := map[string]any{"source": sourceKind}
		if entryName != "" {
			f["entry"] = entryName
		}
		for k, v := range extraFacts {
			f[k] = v
		}
		return f
	}
	switch scopeLang.State {
	case LangDeclared:
		rf.Passed++
		return
	case LangEmpty:
		rf.Failed++
		rf.addFailure(ContentLangIssue{
			Kind:   CLFailLanguageEmptyScope,
			Code:   "language-empty",
			Target: target,
			Facts:  mkFacts(),
		})
		return
	case LangUnknown:
		kind := CLUndecidedScopeLang
		code := langUnknownCode(scopeLang.Why)
		if scopeLang.Why == WhySharedKid {
			kind = CLUndecidedSharedElement
			code = WhySharedKid
		}
		f := mkFacts()
		if scopeLang.ValueKind != "" {
			f["value_kind"] = scopeLang.ValueKind
		}
		rf.addUndecided(ContentLangIssue{
			Kind:      kind,
			Code:      code,
			Why:       scopeLang.Why,
			ValueKind: scopeLang.ValueKind,
			Target:    target,
			Facts:     f,
		})
		return
	}

	// scopeLang.State == LangAbsent -> fall back to CatalogLang.
	switch r.out.CatalogLang.State {
	case LangDeclared:
		rf.Passed++
	case LangEmpty:
		rf.Failed++
		rf.addFailure(ContentLangIssue{
			Kind:   CLFailLanguageEmptyCatalog,
			Code:   "language-empty",
			Target: target,
			Facts:  mkFacts(),
		})
	case LangAbsent:
		rf.Failed++
		rf.addFailure(ContentLangIssue{
			Kind:   CLFailLanguageMissing,
			Code:   "language-missing",
			Target: target,
			Facts:  mkFacts(),
		})
	case LangUnknown:
		rf.CatalogLangAffected++
	}
}

// --- Step 2: Lazy ParentTree & /P Chain Resolver ---

func (r *contentLangReader) loadParentTree() {
	if r.parentTreeLoaded {
		return
	}
	r.parentTreeLoaded = true
	r.parentTreeRaw = map[int64]pdf.SyntaxValue{}
	r.parentTreeDup = map[int64]bool{}
	r.parentTreeSlots = map[int64]clParentTreeEntry{}
	if r.tree.State == Absent {
		return
	}
	if r.out.CatalogUnknown {
		r.parentTreeUnsure, r.parentTreeWhy = true, r.out.CatalogWhy
		return
	}
	if r.structTreeUnusable {
		r.parentTreeUnsure, r.parentTreeWhy = true, r.structTreeUnusWhy
		return
	}
	catalog, why := r.src.resolve(reference(*r.doc.PDF.CatalogRef), "dictionary")
	if why != "" || catalog.Kind != "dictionary" {
		r.parentTreeUnsure, r.parentTreeWhy = true, nonEmpty(why, WhyUnreadable)
		return
	}
	root, why := r.src.get(r.src.newDict(catalog), "StructTreeRoot", "dictionary")
	if why != "" {
		r.parentTreeUnsure, r.parentTreeWhy = true, why
		return
	}
	if root.Kind == "" {
		return
	}
	rootDict := r.src.newDict(root)
	if rootDict.duplicates["ParentTree"] {
		r.parentTreeUnsure, r.parentTreeWhy = true, WhyDuplicateKey
		return
	}
	rawPT, present := rootDict.entries["ParentTree"]
	if !present {
		return
	}
	ptVal, ptWhy := r.src.resolve(rawPT)
	if ptWhy != "" {
		r.parentTreeUnsure, r.parentTreeWhy = true, ptWhy
		return
	}
	if ptVal.Kind == "" {
		return
	}
	if ptVal.Kind != "dictionary" {
		r.parentTreeUnsure, r.parentTreeWhy = true, WhyWrongType
		return
	}

	nodes := []pdf.SyntaxValue{rawPT}
	seen := map[pdf.Ref]bool{}
	count := 0
	for len(nodes) > 0 && r.src.stopped() == nil {
		cur := nodes[len(nodes)-1]
		nodes = nodes[:len(nodes)-1]
		node, nodeWhy := r.src.resolve(cur, "dictionary")
		if nodeWhy != "" {
			r.parentTreeUnsure, r.parentTreeWhy = true, nodeWhy
			continue
		}
		if node.Kind == "" {
			continue
		}
		if node.ref != nil {
			if seen[*node.ref] {
				r.parentTreeUnsure, r.parentTreeWhy = true, WhyKidLoop
				continue
			}
			seen[*node.ref] = true
		}
		d := r.src.newDict(node)
		kids, kidsWhy := r.src.get(d, "Kids", "array")
		nums, numsWhy := r.src.get(d, "Nums", "array")
		if kidsWhy != "" {
			r.parentTreeUnsure, r.parentTreeWhy = true, kidsWhy
		}
		if numsWhy != "" {
			r.parentTreeUnsure, r.parentTreeWhy = true, numsWhy
		}
		if count += 1 + len(kids.Array) + len(nums.Array); count > maxNodes {
			r.parentTreeUnsure, r.parentTreeWhy = true, WhyNodeLimit
			return
		}
		nodes = append(nodes, kids.Array...)
		if len(nums.Array)%2 != 0 {
			r.parentTreeUnsure, r.parentTreeWhy = true, WhyParentTreeUnreadable
		}
		for i := 0; i+1 < len(nums.Array); i += 2 {
			keyVal, keyWhy := r.src.resolve(nums.Array[i], "integer")
			if keyWhy != "" || keyVal.Integer == nil {
				r.parentTreeUnsure, r.parentTreeWhy = true, nonEmpty(keyWhy, WhyWrongType)
				continue
			}
			k := *keyVal.Integer
			if _, exists := r.parentTreeRaw[k]; exists {
				r.parentTreeDup[k] = true
			} else {
				r.parentTreeRaw[k] = nums.Array[i+1]
			}
		}
	}
}

// resolveParentTreeSlot lazily resolves the ParentTree value for one
// StructParents/StructParent key, keeping at most maxContentLangParentTreeCache
// arrays resident and charging resolved array sizes against parentTreeArrayBudget.
func (r *contentLangReader) resolveParentTreeSlot(key int64) (clParentTreeEntry, bool) {
	if r.parentTreeDup[key] {
		return clParentTreeEntry{why: WhyDuplicateKey}, true
	}
	if slot, ok := r.parentTreeSlots[key]; ok {
		return slot, true
	}
	valRaw, found := r.parentTreeRaw[key]
	if !found {
		return clParentTreeEntry{}, false
	}
	if len(r.parentTreeSlots) >= maxContentLangParentTreeCache {
		clear(r.parentTreeSlots)
	}
	val, valWhy := r.src.resolve(valRaw)
	if r.src.stopped() != nil {
		return clParentTreeEntry{why: WhyUnreadable}, true
	}
	var entry clParentTreeEntry
	if valWhy != "" {
		entry = clParentTreeEntry{why: valWhy}
	} else {
		switch val.Kind {
		case "array":
			if len(val.Array) > r.parentTreeArrayBudget {
				entry = clParentTreeEntry{why: WhyNodeLimit}
			} else {
				r.parentTreeArrayBudget -= len(val.Array)
				entry = clParentTreeEntry{hasArray: true, array: val.Array}
			}
		case "dictionary":
			entry = clParentTreeEntry{hasWhole: true, whole: valRaw}
		case "":
			// null -> unassociated
		default:
			// Non-array/non-dict entry (e.g. integer) -> unassociated for MCIDs.
		}
	}
	r.parentTreeSlots[key] = entry
	return entry, true
}

func (r *contentLangReader) lookupMCIDChain(hasOwnerKey bool, ownerKey int64, ownerKeyWhy string, mcid int64) elemChain {
	if ownerKeyWhy != "" {
		return elemChain{unknown: true, why: ownerKeyWhy}
	}
	if !hasOwnerKey {
		return elemChain{associated: false}
	}
	r.loadParentTree()
	if r.src.stopped() != nil {
		return elemChain{unknown: true, why: WhyUnreadable}
	}
	slot, found := r.resolveParentTreeSlot(ownerKey)
	if !found {
		if r.parentTreeUnsure {
			return elemChain{unknown: true, why: r.parentTreeWhy}
		}
		return elemChain{associated: false}
	}
	if slot.why != "" {
		return elemChain{unknown: true, why: slot.why}
	}
	if !slot.hasArray || mcid < 0 || int(mcid) >= len(slot.array) {
		return elemChain{associated: false}
	}
	return r.resolveElementChain(slot.array[mcid])
}

func (r *contentLangReader) lookupWholeObjectChain(hasKey bool, key int64, keyWhy string) elemChain {
	if keyWhy != "" {
		return elemChain{unknown: true, why: keyWhy}
	}
	if !hasKey {
		return elemChain{associated: false}
	}
	r.loadParentTree()
	if r.src.stopped() != nil {
		return elemChain{unknown: true, why: WhyUnreadable}
	}
	slot, found := r.resolveParentTreeSlot(key)
	if !found {
		if r.parentTreeUnsure {
			return elemChain{unknown: true, why: r.parentTreeWhy}
		}
		return elemChain{associated: false}
	}
	if slot.why != "" {
		return elemChain{unknown: true, why: slot.why}
	}
	if !slot.hasWhole {
		return elemChain{associated: false}
	}
	return r.resolveElementChain(slot.whole)
}

// resolveElementChain walks a structure element's /P chain outward to
// StructTreeRoot, memoizing results per pdf.Ref and guarding against cycles.
func (r *contentLangReader) resolveElementChain(raw pdf.SyntaxValue) elemChain {
	if raw.Kind == "reference" && raw.Ref != nil {
		if cached, ok := r.chainCache[*raw.Ref]; ok {
			return cached
		}
	}
	first, why := r.src.resolve(raw)
	if why != "" {
		return elemChain{unknown: true, why: why}
	}
	if first.Kind == "" {
		return elemChain{associated: false}
	}
	if first.Kind != "dictionary" {
		return elemChain{unknown: true, why: WhyWrongType, valueKind: first.Kind}
	}
	if r.isStructRoot(first) {
		return elemChain{associated: false}
	}

	var steps []chainStep
	seen := map[pdf.Ref]bool{}
	cur := first
	var tailUnknown bool
	var tailWhy string
	var tailValueKind string

	for depth := 0; ; depth++ {
		if depth >= maxContentLangChainDepth {
			tailUnknown, tailWhy = true, WhyDepthLimit
			break
		}
		if cur.ref != nil {
			if cached, ok := r.chainCache[*cur.ref]; ok {
				if !cached.associated && !cached.unknown {
					if anyVisitedStep(steps) {
						tailUnknown, tailWhy = true, WhyParentMissing
						break
					}
					res := elemChain{associated: false}
					r.memoizeChain(steps, res)
					return res
				}
				// Combine steps collected so far with cached suffix.
				res := r.combineChainSteps(steps, cached)
				r.memoizeChain(steps, res)
				return res
			}
			if seen[*cur.ref] {
				tailUnknown, tailWhy = true, WhyKidLoop
				break
			}
			seen[*cur.ref] = true
		}

		d := r.src.newDict(cur)
		ownLang := r.readLangEntry(d)
		ownAct := r.readTextEntry(d, "ActualText")
		if r.src.stopped() != nil {
			return elemChain{unknown: true, why: WhyUnreadable}
		}

		var elem *Element
		visited := false
		inPriv := false
		unkHid := false
		if cur.ref != nil {
			if e, ok := r.visitedRefs[*cur.ref]; ok {
				elem = e
				visited = true
			} else if r.privateRefs[*cur.ref] {
				inPriv = true
			} else if r.unknownTypeHidden[*cur.ref] {
				unkHid = true
			}
		}
		steps = append(steps, chainStep{
			ref:     cloneRef(cur.ref),
			elem:    elem,
			ownLang: ownLang,
			ownAct:  ownAct,
			visited: visited,
			inPriv:  inPriv,
			unkHid:  unkHid,
		})

		parent, pWhy := r.src.get(d, "P", "dictionary")
		if r.src.stopped() != nil {
			return elemChain{unknown: true, why: WhyUnreadable}
		}
		if pWhy != "" {
			tailUnknown, tailWhy = true, pWhy
			break
		}
		if parent.Kind == "" {
			// If this dictionary is a visited structure element reached from
			// StructTreeRoot, keep it associated so its own /Lang (such as
			// empty /Lang ()) is never discarded; walk up via elem.Parent when
			// available, or stop at root when elem.Parent == nil.
			if elem != nil {
				if elem.Parent == nil {
					break
				}
				if elem.Parent.Ref != nil {
					pVal, pResolveWhy := r.src.resolve(reference(*elem.Parent.Ref), "dictionary")
					if r.src.stopped() != nil {
						return elemChain{unknown: true, why: WhyUnreadable}
					}
					if pResolveWhy != "" || pVal.Kind != "dictionary" {
						tailUnknown, tailWhy = true, WhyParentMissing
						break
					}
					cur = pVal
					continue
				}
				tailUnknown, tailWhy = true, WhyParentMissing
				break
			}
			if anyVisitedStep(steps) {
				tailUnknown, tailWhy = true, WhyParentMissing
				break
			}
			// An unvisited ParentTree dictionary whose /P chain does not reach
			// StructTreeRoot is detached from the structure hierarchy
			// (ISO 32000-1, 14.7.2 Table 323) and does not associate content.
			res := elemChain{associated: false}
			r.memoizeChain(steps, res)
			return res
		}
		if r.isStructRoot(parent) {
			break
		}
		cur = parent
	}

	base := elemChain{
		associated: true,
		unknown:    tailUnknown,
		why:        tailWhy,
		valueKind:  tailValueKind,
	}
	res := r.combineChainSteps(steps, base)
	// Only memoize cycle-free chains (tailWhy != WhyKidLoop).
	if tailWhy != WhyKidLoop {
		r.memoizeChain(steps, res)
	}
	return res
}

type chainStep struct {
	ref     *pdf.Ref
	elem    *Element
	ownLang LangScope
	ownAct  TextEntry
	visited bool
	inPriv  bool
	unkHid  bool
}

func (r *contentLangReader) combineChainSteps(steps []chainStep, base elemChain) elemChain {
	res := base
	res.associated = true
	if len(steps) > 0 {
		res.element = steps[0].elem
	}

	// Build from outermost step inward so nearest element wins for Lang and
	// visited ActualText propagates cleanly.
	lang := base.lang
	act := base.actualText
	if base.unknown {
		if lang.State == LangAbsent {
			lang = LangScope{State: LangUnknown, Why: base.why, ValueKind: base.valueKind}
		}
		if act.State == TextEntryAbsent {
			act = TextEntry{State: TextEntryUnknown, Why: base.why, ValueKind: base.valueKind}
		}
	}
	for i := len(steps) - 1; i >= 0; i-- {
		s := steps[i]
		if s.ownLang.State != LangAbsent {
			lang = s.ownLang
		} else if s.elem != nil && s.elem.ListedAgain() {
			lang = LangScope{State: LangUnknown, Why: WhySharedKid}
		}
		if s.elem != nil && s.elem.ListedAgain() {
			// Element is listed under multiple parents, so inherited ActualText
			// from /P's single parent cannot reliably excuse or omit excusal.
			act = TextEntry{State: TextEntryUnknown, Why: WhySharedKid}
		}
		// ActualText excusal: only visited elements with non-empty ActualText
		// excuse content. Unreached / Private elements excuse nothing; if the
		// tree walk is incomplete (or element is under unknown-type ancestor),
		// reachability cannot be ruled out -> ActualText becomes Unknown.
		if s.ownAct.State == TextEntryPresent || s.ownAct.State == TextEntryUnknown {
			switch {
			case s.visited:
				act = combineActualText(act, s.ownAct)
			case s.inPriv:
				// Below Private: never visited, excuses nothing.
			case s.ref == nil:
				// Direct dictionary in ParentTree cannot be a referenced kid of StructTreeRoot.
				// Excuses nothing.
			case r.treeHasLosesGap || s.unkHid:
				// Tree walk was incomplete or ancestor type is unknown; cannot rule out reachability.
				if act.State != TextEntryPresent {
					act = TextEntry{State: TextEntryUnknown, Why: WhyStructureIncomplete}
				}
			default:
				// Tree walk was complete and element was not visited: excuses nothing.
			}
		}
	}
	res.lang = lang
	res.actualText = act
	res.unknown = false // Tail errors are already folded into lang / actualText where needed.
	return res
}

func anyVisitedStep(steps []chainStep) bool {
	for _, s := range steps {
		if s.visited {
			return true
		}
	}
	return false
}

func (r *contentLangReader) memoizeChain(steps []chainStep, full elemChain) {
	if len(steps) > 0 && steps[0].ref != nil {
		r.chainCache[*steps[0].ref] = full
	}
}

func (r *contentLangReader) isStructRoot(v value) bool {
	if r.rootRef != nil && v.ref != nil && *v.ref == *r.rootRef {
		return true
	}
	d := r.src.newDict(v)
	t, why := r.src.get(d, "Type", "name")
	return why == "" && t.Name == "StructTreeRoot"
}

// --- Step 3: Page & Form XObject Content Scanner ---

func (r *contentLangReader) scanPages() error {
	for i, page := range r.doc.PDF.Pages {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		pageNum := i + 1
		if err := r.scanPage(pageNum, page.ObjectRef); err != nil {
			return err
		}
	}
	return nil
}

func (r *contentLangReader) scanPage(pageNum int, pageRef pdf.Ref) error {
	pageVal, pageWhy := r.src.resolve(reference(pageRef), "dictionary")
	if err := r.src.stopped(); err != nil {
		return err
	}
	if pageWhy != "" || pageVal.Kind != "dictionary" {
		r.recordPageUndecided(pageNum, "page-unreadable", nonEmpty(pageWhy, WhyUnreadable), "", nil)
		return nil
	}
	pageDict := r.src.newDict(pageVal)

	// Read page /StructParents.
	hasSP, spVal, spWhy := r.readIntEntry(pageDict, "StructParents")
	if err := r.src.stopped(); err != nil {
		return err
	}

	// Resolve inherited page /Resources.
	pageRes, pageResWhy := r.resolvePageResources(pageRef)
	if err := r.src.stopped(); err != nil {
		return err
	}

	// Resolve page /Contents.
	data, hasContent, contentWhy, err := r.readPageContents(pageDict)
	if err != nil {
		return err
	}
	if contentWhy != "" {
		r.recordPageUndecided(pageNum, contentCodeForWhy(contentWhy), contentWhy, "", nil)
		return nil
	}
	if !hasContent {
		return nil
	}

	pageSummary := &formSummary{}
	sc := &streamContext{
		r:                r,
		pageNum:          pageNum,
		pageRes:          pageRes,
		pageResWhy:       pageResWhy,
		holderRes:        pageRes,
		holderResWhy:     pageResWhy,
		hasStructParents: hasSP,
		structParents:    spVal,
		structParentsWhy: spWhy,
		summary:          pageSummary,
		summaryMap:       map[formTextGroupKey]int{},
		markedMap:        map[formMarkedKey]struct{}{},
	}
	if err := sc.scan(data); err != nil {
		return err
	}
	if pageSummary.undecidedCode != "" {
		// When a page (or a Form XObject it invokes) has invalid or unreadable
		// content, do not commit partial counts from that page; record it as
		// undecided while keeping proven results from sound pages.
		r.recordPageUndecided(pageNum, pageSummary.undecidedCode, pageSummary.undecidedWhy, pageSummary.undecidedValueKind, pageSummary.undecidedForm)
		return nil
	}
	r.commitPageSummary(pageNum, pageSummary)
	return nil
}

func (r *contentLangReader) readIntEntry(d dict, key string) (bool, int64, string) {
	if d.duplicates[key] {
		return false, 0, WhyDuplicateKey
	}
	raw, present := d.entries[key]
	if !present {
		return false, 0, ""
	}
	v, why := r.src.resolve(raw)
	if why != "" {
		return false, 0, why
	}
	if v.Kind == "" {
		return false, 0, ""
	}
	if v.Kind != "integer" || v.Integer == nil {
		return false, 0, WhyWrongType
	}
	if *v.Integer < 0 {
		return false, 0, WhyWrongType
	}
	return true, *v.Integer, ""
}

func (r *contentLangReader) resolvePageResources(pageRef pdf.Ref) (value, string) {
	seen := map[pdf.Ref]bool{}
	owner := pageRef
	for range maxDepth {
		if seen[owner] {
			return value{}, WhyKidLoop
		}
		seen[owner] = true
		v, why := r.src.resolve(reference(owner), "dictionary")
		if why != "" {
			return value{}, why
		}
		d := r.src.newDict(v)
		res, resWhy := r.src.get(d, "Resources", "dictionary")
		if resWhy != "" {
			return value{}, resWhy
		}
		if res.Kind == "dictionary" {
			return res, ""
		}
		parent, pWhy := r.src.get(d, "Parent", "dictionary")
		if pWhy != "" {
			return value{}, pWhy
		}
		if parent.ref == nil {
			return value{}, ""
		}
		owner = *parent.ref
	}
	return value{}, WhyDepthLimit
}

func (r *contentLangReader) readPageContents(pageDict dict) ([]byte, bool, string, error) {
	if pageDict.duplicates["Contents"] {
		return nil, false, WhyDuplicateKey, nil
	}
	raw, present := pageDict.entries["Contents"]
	if !present {
		return nil, false, "", nil
	}
	v, why := r.src.resolve(raw)
	if err := r.src.stopped(); err != nil {
		return nil, false, "", err
	}
	if why != "" {
		return nil, false, why, nil
	}
	if v.Kind == "" {
		return nil, false, "", nil
	}
	switch v.Kind {
	case "stream":
		if v.ref == nil {
			return nil, false, WhyContentUnreadable, nil
		}
		b, why, err := r.decodeStream(*v.ref, v)
		if err != nil || why != "" {
			return nil, false, why, err
		}
		return b, len(b) > 0, "", nil
	case "array":
		if len(v.Array) == 0 {
			return nil, false, "", nil
		}
		var out []byte
		for _, item := range v.Array {
			if err := r.ctx.Err(); err != nil {
				return nil, false, "", err
			}
			if r.stepsLeft <= 0 || r.decodedBytesExhausted || r.decodedBytesLeft <= 0 {
				r.decodedBytesExhausted = true
				return nil, false, WhyContentLimit, nil
			}
			if item.Kind == "reference" && item.Ref != nil {
				if _, cached := r.streamCache[*item.Ref]; cached {
					part, partWhy, err := r.decodeStream(*item.Ref, value{})
					if err != nil || partWhy != "" {
						return nil, false, partWhy, err
					}
					if len(part) > 0 {
						out = append(out, part...)
						out = append(out, '\n')
					}
					continue
				}
			}
			sv, itemWhy := r.src.resolve(item)
			if err := r.src.stopped(); err != nil {
				return nil, false, "", err
			}
			if itemWhy != "" {
				return nil, false, itemWhy, nil
			}
			if sv.Kind != "stream" || sv.ref == nil {
				return nil, false, WhyWrongType, nil
			}
			part, partWhy, err := r.decodeStream(*sv.ref, sv)
			if err != nil || partWhy != "" {
				return nil, false, partWhy, err
			}
			if len(part) > 0 {
				out = append(out, part...)
				out = append(out, '\n')
			}
		}
		return out, len(out) > 0, "", nil
	default:
		return nil, false, WhyWrongType, nil
	}
}

func (r *contentLangReader) rawStreamLength(v value) int64 {
	if v.Kind != "stream" {
		return 0
	}
	raw, ok := v.Dict["Length"]
	if !ok {
		return 0
	}
	lv, why := r.src.resolve(raw)
	if why != "" || lv.Kind != "integer" || lv.Integer == nil || *lv.Integer < 0 {
		return 0
	}
	return *lv.Integer
}

func (r *contentLangReader) decodeStream(ref pdf.Ref, v value) ([]byte, string, error) {
	if r.stepsLeft <= streamDecodeStepCost || r.decodedBytesExhausted || r.decodedBytesLeft <= 0 {
		if r.stepsLeft <= streamDecodeStepCost {
			r.stepsLeft = 0
		}
		r.decodedBytesExhausted = true
		return nil, WhyContentLimit, nil
	}
	r.stepsLeft -= streamDecodeStepCost

	if cached, ok := r.streamCache[ref]; ok {
		cost := max(int64(streamDecodeMinBytes), int64(len(cached.data)))
		if cost > r.decodedBytesLeft {
			r.decodedBytesExhausted = true
			return nil, WhyContentLimit, nil
		}
		r.decodedBytesLeft -= cost
		if cached.why != "" {
			return nil, cached.why, nil
		}
		return cached.data, "", nil
	}

	rawLen := r.rawStreamLength(v)
	if err := r.src.stopped(); err != nil {
		return nil, "", err
	}

	r.streamDecodeCount++
	data, known, err := r.doc.PDF.ContentStreamBytes(r.ctx, ref)
	if err != nil {
		if ctxErr := r.ctx.Err(); ctxErr != nil {
			return nil, "", ctxErr
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, "", err
		}
		cost := max(int64(streamDecodeMinBytes), rawLen)
		if cost >= r.decodedBytesLeft {
			r.decodedBytesLeft = 0
			r.decodedBytesExhausted = true
		} else {
			r.decodedBytesLeft -= cost
		}
		if len(r.streamCache) < maxContentLangStreamOutcomes {
			r.streamCache[ref] = cachedStream{why: WhyContentUnreadable}
		}
		return nil, WhyContentUnreadable, nil
	}
	if !known {
		cost := max(int64(streamDecodeMinBytes), rawLen)
		if cost >= r.decodedBytesLeft {
			r.decodedBytesLeft = 0
			r.decodedBytesExhausted = true
		} else {
			r.decodedBytesLeft -= cost
		}
		if len(r.streamCache) < maxContentLangStreamOutcomes {
			r.streamCache[ref] = cachedStream{why: WhyContentUnreadable}
		}
		return nil, WhyContentUnreadable, nil
	}
	cost := max(int64(streamDecodeMinBytes), rawLen, int64(len(data)))
	if cost > r.decodedBytesLeft {
		r.decodedBytesExhausted = true
		return nil, WhyContentLimit, nil
	}
	r.decodedBytesLeft -= cost
	if len(r.streamCache) < maxContentLangStreamOutcomes {
		r.streamCache[ref] = cachedStream{data: data}
	}
	return data, "", nil
}

// --- Per-stream operator scanner ---

type clMCFrame struct {
	pushedLang bool
	pushedAct  bool
	pushedElem bool
	pushedMCID bool
}

type streamContext struct {
	r                *contentLangReader
	pageNum          int
	formRef          *pdf.Ref // nil for page content
	depth            int
	pageRes          value
	pageResWhy       string
	holderRes        value
	holderResWhy     string
	hasStructParents bool
	structParents    int64
	structParentsWhy string

	// Stacks maintained across BMC/BDC/EMC.
	langStack []LangScope
	actStack  []TextEntry
	elemStack []*Element
	mcidStack []int
	mcStack   []clMCFrame

	// Results are accumulated into summary (for both pages and memoized Form
	// XObjects) and committed only when the stream scans cleanly.
	summary           *formSummary
	summaryMap        map[formTextGroupKey]int
	markedMap         map[formMarkedKey]struct{}
	replayedSummaries map[*formSummary]bool
	hitCycleOrDepth   bool
	usedPageRes       bool
	markedOrdinal     int
}

// formTextGroupKey mirrors textRunGroupKey within a single page or Form summary.
type formTextGroupKey struct {
	isFail  bool
	elemIdx int
	formRef pdf.Ref
	code    string
}

func (sc *streamContext) currentLang() LangScope {
	if n := len(sc.langStack); n > 0 {
		return sc.langStack[n-1]
	}
	return LangScope{State: LangAbsent}
}

func (sc *streamContext) currentAct() TextEntry {
	if n := len(sc.actStack); n > 0 {
		return sc.actStack[n-1]
	}
	return TextEntry{State: TextEntryAbsent}
}

func (sc *streamContext) currentElem() *Element {
	if n := len(sc.elemStack); n > 0 {
		return sc.elemStack[n-1]
	}
	return nil
}

func (sc *streamContext) currentMCID() (int, bool) {
	if n := len(sc.mcidStack); n > 0 {
		return sc.mcidStack[n-1], true
	}
	return 0, false
}

// ISO 32000-1, 8.2, Figure 9 graphics-object states.
const (
	gfxPage uint8 = 1 << iota
	gfxText
	gfxImage
	gfxPath
	gfxClip
)

func (sc *streamContext) scan(data []byte) error {
	scanner := pdf.NewContentScanner(data, &sc.r.stepsLeft)
	state := gfxPage
	compatDepth := 0
	expectEI := false

	for {
		if err := sc.r.ctx.Err(); err != nil {
			return err
		}
		op, operands, ok, err := scanner.NextFlat()
		sc.r.stepsLeft -= scanner.Values()
		if err != nil {
			if errors.Is(err, pdf.ErrContentBudget) || sc.r.stepsLeft <= 0 {
				sc.recordUndecided(WhyContentLimit, WhyContentLimit, "")
			} else {
				sc.recordUndecided(WhyContentInvalid, WhyContentInvalid, "")
			}
			return nil
		}
		if !ok {
			if len(sc.mcStack) > 0 || state != gfxPage || compatDepth > 0 || expectEI {
				sc.recordUndecided(WhyContentInvalid, WhyContentInvalid, "")
			}
			return nil
		}

		if expectEI {
			if op != "EI" || len(operands) != 0 {
				sc.recordUndecided(WhyContentInvalid, WhyContentInvalid, "")
				return nil
			}
			expectEI = false
			state = gfxPage
			continue
		}
		if state == gfxImage {
			if op != "ID" || len(operands)%2 != 0 {
				sc.recordUndecided(WhyContentInvalid, WhyContentInvalid, "")
				return nil
			}
			entries := make(map[string]pdf.SyntaxValue, len(operands)/2)
			for i := 0; i+1 < len(operands); i += 2 {
				if operands[i].Kind != pdf.KindName {
					sc.recordUndecided(WhyContentInvalid, WhyContentInvalid, "")
					return nil
				}
				entries[scanner.Name(operands[i])] = scanner.SyntaxValue(operands[i+1])
			}
			img, imgErr := scanner.InlineImageData(entries)
			if imgErr != nil {
				if errors.Is(imgErr, pdf.ErrContentBudget) || sc.r.stepsLeft <= 0 {
					sc.recordUndecided(WhyContentLimit, WhyContentLimit, "")
				} else {
					sc.recordUndecided(WhyContentUnreadable, WhyContentUnreadable, "")
				}
				return nil
			}
			if sc.r.decodedBytesExhausted || int64(len(img)) > sc.r.decodedBytesLeft {
				sc.r.decodedBytesExhausted = true
				sc.recordUndecided(WhyContentLimit, WhyContentLimit, "")
				return nil
			}
			sc.r.decodedBytesLeft -= int64(len(img))
			expectEI = true
			continue
		}

		spec, known := knownContentOperators[op]
		if !known {
			if compatDepth > 0 {
				continue
			}
			sc.recordUndecided(WhyContentInvalid, WhyContentInvalid, "")
			return nil
		}
		if spec.states != 0 && state&spec.states == 0 {
			sc.recordUndecided(WhyContentInvalid, WhyContentInvalid, "")
			return nil
		}
		if !validOperatorArgs(spec.args, scanner, operands, op) {
			sc.recordUndecided(WhyContentInvalid, WhyContentInvalid, "")
			return nil
		}

		switch op {
		case "BI":
			state = gfxImage
		case "ID", "EI":
			sc.recordUndecided(WhyContentInvalid, WhyContentInvalid, "")
			return nil
		case "BX":
			compatDepth++
		case "EX":
			if compatDepth == 0 {
				sc.recordUndecided(WhyContentInvalid, WhyContentInvalid, "")
				return nil
			}
			compatDepth--
		case "BT":
			state = gfxText
		case "ET":
			state = gfxPage
		case "m", "re":
			state = gfxPath
		case "W", "W*":
			if state == gfxPath {
				state = gfxClip
			}
		case "S", "s", "f", "F", "f*", "B", "B*", "b", "b*", "n":
			state = gfxPage
		case "BMC":
			if len(sc.mcStack) >= maxContentLangMarkDepth {
				sc.recordUndecided(WhyDepthLimit, WhyDepthLimit, "")
				return nil
			}
			sc.mcStack = append(sc.mcStack, clMCFrame{})
		case "DP":
			stop, err := sc.handleDP(scanner.Name(operands[0]), scanner, operands[1])
			if err != nil {
				return err
			}
			if stop {
				return nil
			}
		case "BDC":
			if len(sc.mcStack) >= maxContentLangMarkDepth {
				sc.recordUndecided(WhyDepthLimit, WhyDepthLimit, "")
				return nil
			}
			stop, err := sc.handleBDC(scanner.Name(operands[0]), scanner, operands[1])
			if err != nil {
				return err
			}
			if stop {
				return nil
			}
		case "EMC":
			if len(sc.mcStack) == 0 {
				sc.recordUndecided(WhyContentInvalid, WhyContentInvalid, "")
				return nil
			}
			top := sc.mcStack[len(sc.mcStack)-1]
			sc.mcStack = sc.mcStack[:len(sc.mcStack)-1]
			if top.pushedLang {
				sc.langStack = sc.langStack[:len(sc.langStack)-1]
			}
			if top.pushedAct {
				sc.actStack = sc.actStack[:len(sc.actStack)-1]
			}
			if top.pushedElem {
				sc.elemStack = sc.elemStack[:len(sc.elemStack)-1]
			}
			if top.pushedMCID {
				sc.mcidStack = sc.mcidStack[:len(sc.mcidStack)-1]
			}
		case "Tj", "'":
			if len(scanner.Bytes(operands[0])) > 0 {
				sc.judgeTextRuns(1)
			}
		case "\"":
			if len(scanner.Bytes(operands[2])) > 0 {
				sc.judgeTextRuns(1)
			}
		case "TJ":
			if n := countTJRuns(scanner, scanner.Items(operands[0])); n > 0 {
				sc.judgeTextRuns(n)
			}
		case "Do":
			if err := sc.handleDo(scanner.Name(operands[0])); err != nil {
				return err
			}
			if sc.summary.undecidedCode != "" {
				return nil
			}
		}
	}
}

func (sc *streamContext) handleBDC(tag string, scanner *pdf.ContentScanner, propOperand pdf.ContentValue) (stop bool, err error) {
	props, why := sc.resolvePropertiesFlat(scanner, propOperand)
	if err := sc.r.src.stopped(); err != nil {
		return true, err
	}
	if why != "" {
		sc.recordUndecided(WhyPropertiesUnreadable, why, "")
		return true, nil
	}

	isSpan := tag == "Span"
	enclosingAct := sc.currentAct()

	// Resolve MCID association if present.
	var chain elemChain
	if props.mcidWhy != "" {
		chain = elemChain{unknown: true, why: props.mcidWhy, valueKind: props.mcidKind}
	} else if props.hasMCID {
		chain = sc.r.lookupMCIDChain(sc.hasStructParents, sc.structParents, sc.structParentsWhy, props.mcid)
		if err := sc.r.src.stopped(); err != nil {
			return true, err
		}
	}

	// Determine language scope push (ISO 32000-1, 14.9.2.3):
	// 1. Span's own /Lang takes precedence (even if empty or unknown).
	// 2. Else if MCID-associated, push associated element's /Lang chain
	//    (even if LangAbsent, blocking any outer untagged Span's /Lang!).
	// 3. Else if MCID association itself is unknown, push LangUnknown.
	// 4. Else inherit enclosing scope (push nothing).
	var pushLang LangScope
	shouldPushLang := false
	switch {
	case isSpan && props.ownLang.State != LangAbsent:
		pushLang, shouldPushLang = props.ownLang, true
	case chain.unknown:
		pushLang, shouldPushLang = LangScope{State: LangUnknown, Why: chain.why, ValueKind: chain.valueKind}, true
	case chain.associated:
		pushLang, shouldPushLang = chain.lang, true
	}

	effectiveLang := sc.currentLang()
	if shouldPushLang {
		effectiveLang = pushLang
	}

	// Determine ActualText push for content INSIDE this BDC (after checking this
	// BDC's own ActualText / Alt / E against enclosingAct + chainAct).
	var ownSpanAct TextEntry
	if isSpan {
		ownSpanAct = props.ownAct
	}
	var chainAct TextEntry
	if chain.unknown {
		chainAct = TextEntry{State: TextEntryUnknown, Why: chain.why, ValueKind: chain.valueKind}
	} else if chain.associated {
		chainAct = chain.actualText
	}
	// Enclosing ActualText for this Span's own /ActualText and /Alt includes
	// outer enclosingAct and any enclosing structure element's /ActualText
	// resolved via /MCID (chainAct), but not this Span's own /ActualText.
	entryEnclosingAct := combineActualText(enclosingAct, chainAct)
	nextAct := combineActualText(entryEnclosingAct, ownSpanAct)
	shouldPushAct := nextAct != enclosingAct

	// Determine element/MCID for locations.
	var curElem *Element
	if chain.associated && chain.element != nil {
		curElem = chain.element
	} else {
		curElem = sc.currentElem()
	}

	// Judge this BDC's own ActualText, Alt, and E entries on Span sequences
	// (ISO 32000-1, 14.9.3-14.9.5), and any /Lang entry's tag syntax
	// (ISO 32000-1, 14.9.2.2).
	var mcidPtr *int
	if props.hasMCID && sc.formRef == nil && int64(int(props.mcid)) == props.mcid {
		m := int(props.mcid)
		mcidPtr = &m
	}
	hasSpanEntries := isSpan && (props.ownAct.State != TextEntryAbsent || props.ownAlt.State != TextEntryAbsent || props.ownExp.State != TextEntryAbsent)
	hasLangTag := props.ownLangTag.State != TagAbsent
	if hasSpanEntries || hasLangTag {
		sc.markedOrdinal++
		ord := sc.markedOrdinal
		if hasSpanEntries {
			sc.judgeMarkedEntry(1, "ActualText", tag, curElem, mcidPtr, ord, props.ownAct, entryEnclosingAct, effectiveLang, true)
			sc.judgeMarkedEntry(2, "Alt", tag, curElem, mcidPtr, ord, props.ownAlt, entryEnclosingAct, effectiveLang, true)
			sc.judgeMarkedEntry(3, "E", tag, curElem, mcidPtr, ord, props.ownExp, TextEntry{State: TextEntryAbsent}, effectiveLang, false)
		}
		if hasLangTag {
			sc.judgeMarkedLangTag(tag, curElem, mcidPtr, ord, props.ownLangTag)
		}
	}

	frame := clMCFrame{
		pushedLang: shouldPushLang,
		pushedAct:  shouldPushAct,
		pushedElem: chain.associated && chain.element != nil,
		pushedMCID: mcidPtr != nil,
	}
	if frame.pushedLang {
		sc.langStack = append(sc.langStack, pushLang)
	}
	if frame.pushedAct {
		sc.actStack = append(sc.actStack, nextAct)
	}
	if frame.pushedElem {
		sc.elemStack = append(sc.elemStack, chain.element)
	}
	if frame.pushedMCID {
		sc.mcidStack = append(sc.mcidStack, *mcidPtr)
	}
	sc.mcStack = append(sc.mcStack, frame)
	return false, nil
}

func (sc *streamContext) handleDP(tag string, scanner *pdf.ContentScanner, propOperand pdf.ContentValue) (stop bool, err error) {
	props, why := sc.resolvePropertiesFlat(scanner, propOperand)
	if err := sc.r.src.stopped(); err != nil {
		return true, err
	}
	if why != "" {
		sc.markedOrdinal++
		sc.addMarkedRecord(formMarkedRecord{
			ruleKind:  4,
			isFail:    false,
			kind:      CLUndecidedLangSyntax,
			code:      WhyPropertiesUnreadable,
			why:       why,
			elem:      sc.currentElem(),
			formRef:   cloneRef(sc.formRef),
			tag:       rule.EscapeName(tag),
			ordinal:   sc.markedOrdinal,
			entryName: "Lang",
		})
		return false, nil
	}
	if props.ownLangTag.State == TagAbsent {
		return false, nil
	}
	var mcidPtr *int
	if props.hasMCID && sc.formRef == nil && int64(int(props.mcid)) == props.mcid {
		m := int(props.mcid)
		mcidPtr = &m
	}
	sc.markedOrdinal++
	sc.judgeMarkedLangTag(tag, sc.currentElem(), mcidPtr, sc.markedOrdinal, props.ownLangTag)
	return false, nil
}

func (sc *streamContext) judgeMarkedLangTag(mcTag string, elem *Element, mcid *int, ordinal int, tag langTagInfo) {
	switch tag.State {
	case TagAbsent:
		return
	case TagEmpty, TagWellFormed:
		sc.summary.langPassed = satAdd(sc.summary.langPassed, 1)
	case TagMalformed:
		sc.summary.langFailed = satAdd(sc.summary.langFailed, 1)
		sc.addMarkedRecord(formMarkedRecord{
			ruleKind:  4,
			isFail:    true,
			kind:      CLFailLangMalformed,
			code:      "language-not-a-tag",
			why:       tag.Problem,
			bytes:     tag.Bytes,
			elem:      elem,
			formRef:   cloneRef(sc.formRef),
			mcid:      mcid,
			tag:       rule.EscapeName(mcTag),
			ordinal:   ordinal,
			entryName: "Lang",
		})
	default:
		sc.addMarkedRecord(formMarkedRecord{
			ruleKind:  4,
			isFail:    false,
			kind:      CLUndecidedLangSyntax,
			code:      langUnknownCode(tag.Why),
			why:       tag.Why,
			valueKind: tag.ValueKind,
			elem:      elem,
			formRef:   cloneRef(sc.formRef),
			mcid:      mcid,
			tag:       rule.EscapeName(mcTag),
			ordinal:   ordinal,
			entryName: "Lang",
		})
	}
}

func (sc *streamContext) resolvePropertiesFlat(scanner *pdf.ContentScanner, operand pdf.ContentValue) (propDictFacts, string) {
	if operand.Kind == pdf.KindDict {
		items := scanner.Items(operand)
		if len(items) == 0 {
			return propDictFacts{
				ownLang:    LangScope{State: LangAbsent},
				ownLangTag: langTagInfo{State: TagAbsent},
				ownAct:     TextEntry{State: TextEntryAbsent},
				ownAlt:     TextEntry{State: TextEntryAbsent},
				ownExp:     TextEntry{State: TextEntryAbsent},
			}, ""
		}
		if len(items) == 2 && string(scanner.Bytes(items[0])) == "MCID" && items[1].Kind == pdf.KindInt && items[1].Int() >= 0 {
			return propDictFacts{
				ownLang:    LangScope{State: LangAbsent},
				ownLangTag: langTagInfo{State: TagAbsent},
				ownAct:     TextEntry{State: TextEntryAbsent},
				ownAlt:     TextEntry{State: TextEntryAbsent},
				ownExp:     TextEntry{State: TextEntryAbsent},
				hasMCID:    true,
				mcid:       items[1].Int(),
			}, ""
		}
		return sc.r.parsePropDict(value{SyntaxValue: scanner.SyntaxValue(operand)}), ""
	}
	return sc.resolveProperties(scanner.SyntaxValue(operand))
}

func (sc *streamContext) resolveProperties(operand pdf.SyntaxValue) (propDictFacts, string) {
	if operand.Kind == "dictionary" {
		return sc.r.parsePropDict(value{SyntaxValue: operand}), ""
	}
	// Named property list in holder's /Resources /Properties.
	if sc.holderResWhy != "" {
		return propDictFacts{}, sc.holderResWhy
	}
	if sc.holderRes.Kind != "dictionary" {
		return propDictFacts{}, WhyPropertiesUnreadable
	}
	propsMap, why := sc.r.src.get(sc.r.src.newDict(sc.holderRes), "Properties", "dictionary")
	if why != "" || propsMap.Kind != "dictionary" {
		return propDictFacts{}, nonEmpty(why, WhyPropertiesUnreadable)
	}
	pd := sc.r.src.newDict(propsMap)
	if pd.duplicates[operand.Name] {
		return propDictFacts{}, WhyDuplicateKey
	}
	raw, present := pd.entries[operand.Name]
	if !present {
		return propDictFacts{}, WhyMissing
	}
	v, vWhy := sc.r.src.resolve(raw, "dictionary")
	if vWhy != "" || v.Kind != "dictionary" {
		return propDictFacts{}, nonEmpty(vWhy, WhyPropertiesUnreadable)
	}
	if v.ref != nil {
		if cached, ok := sc.r.propCache[*v.ref]; ok {
			return cached, ""
		}
		parsed := sc.r.parsePropDict(v)
		if sc.r.src.stopped() == nil {
			sc.r.propCache[*v.ref] = parsed
		}
		return parsed, ""
	}
	return sc.r.parsePropDict(v), ""
}

func (r *contentLangReader) parsePropDict(v value) propDictFacts {
	d := r.src.newDict(v)
	ownLang, ownLangTag := r.readLangEntryAndTag(d)
	out := propDictFacts{
		ownLang:    ownLang,
		ownLangTag: ownLangTag,
		ownAct:     r.readTextEntry(d, "ActualText"),
		ownAlt:     r.readTextEntry(d, "Alt"),
		ownExp:     r.readTextEntry(d, "E"),
	}
	if d.duplicates["MCID"] {
		out.mcidWhy = WhyDuplicateKey
		return out
	}
	raw, present := d.entries["MCID"]
	if !present {
		return out
	}
	mv, why := r.src.resolve(raw)
	if why != "" {
		out.mcidWhy = why
		return out
	}
	if mv.Kind == "" {
		return out
	}
	if mv.Kind != "integer" || mv.Integer == nil || *mv.Integer < 0 {
		out.mcidWhy = WhyBadMCID
		out.mcidKind = mv.Kind
		return out
	}
	out.hasMCID = true
	out.mcid = *mv.Integer
	return out
}

func (sc *streamContext) addMarkedRecord(m formMarkedRecord) {
	var fref pdf.Ref
	if m.formRef != nil {
		fref = *m.formRef
	}
	k := formMarkedKey{
		ruleKind: m.ruleKind,
		formRef:  fref,
		ordinal:  m.ordinal,
		isFail:   m.isFail,
		code:     m.code,
	}
	if _, exists := sc.markedMap[k]; exists {
		return
	}
	var stored, dropped *int
	switch m.ruleKind {
	case 1:
		if m.isFail {
			stored, dropped = &sc.summary.actStoredFail, &sc.summary.actDroppedFail
		} else {
			stored, dropped = &sc.summary.actStoredUndec, &sc.summary.actDroppedUndec
		}
	case 2:
		if m.isFail {
			stored, dropped = &sc.summary.altStoredFail, &sc.summary.altDroppedFail
		} else {
			stored, dropped = &sc.summary.altStoredUndec, &sc.summary.altDroppedUndec
		}
	case 3:
		if m.isFail {
			stored, dropped = &sc.summary.expStoredFail, &sc.summary.expDroppedFail
		} else {
			stored, dropped = &sc.summary.expStoredUndec, &sc.summary.expDroppedUndec
		}
	case 4:
		if m.isFail {
			stored, dropped = &sc.summary.langStoredFail, &sc.summary.langDroppedFail
		} else {
			stored, dropped = &sc.summary.langStoredUndec, &sc.summary.langDroppedUndec
		}
	}
	if *stored >= maxContentLangIssues {
		*dropped = satAdd(*dropped, 1)
		return
	}
	sc.markedMap[k] = struct{}{}
	*stored++
	sc.summary.markedRecords = append(sc.summary.markedRecords, m)
}

func (sc *streamContext) judgeMarkedEntry(ruleKind int, entryName, tag string, elem *Element, mcid *int, ordinal int, own TextEntry, enclosingAct TextEntry, scopeLang LangScope, excusable bool) {
	if own.State == TextEntryAbsent {
		return
	}
	escapedTag := rule.EscapeName(tag)

	emit := func(isFail bool, kind ContentLangIssueKind, code, why, valueKind string) {
		switch ruleKind {
		case 1:
			if isFail {
				sc.summary.actFailed = satAdd(sc.summary.actFailed, 1)
			}
		case 2:
			if isFail {
				sc.summary.altFailed = satAdd(sc.summary.altFailed, 1)
			}
		case 3:
			if isFail {
				sc.summary.expFailed = satAdd(sc.summary.expFailed, 1)
			}
		}
		sc.addMarkedRecord(formMarkedRecord{
			ruleKind:  ruleKind,
			isFail:    isFail,
			kind:      kind,
			code:      code,
			why:       why,
			valueKind: valueKind,
			elem:      elem,
			formRef:   cloneRef(sc.formRef),
			mcid:      mcid,
			tag:       escapedTag,
			ordinal:   ordinal,
			entryName: entryName,
		})
	}

	pass := func() {
		switch ruleKind {
		case 1:
			sc.summary.actPassed = satAdd(sc.summary.actPassed, 1)
		case 2:
			sc.summary.altPassed = satAdd(sc.summary.altPassed, 1)
		case 3:
			sc.summary.expPassed = satAdd(sc.summary.expPassed, 1)
		}
	}

	catAffected := func() {
		switch ruleKind {
		case 1:
			sc.summary.actCatAffected = satAdd(sc.summary.actCatAffected, 1)
		case 2:
			sc.summary.altCatAffected = satAdd(sc.summary.altCatAffected, 1)
		case 3:
			sc.summary.expCatAffected = satAdd(sc.summary.expCatAffected, 1)
		}
	}

	if own.State == TextEntryUnknown {
		emit(false, CLUndecidedEntry, entryUnknownCode(entryName, own.Why), own.Why, own.ValueKind)
		return
	}
	if excusable {
		switch enclosingAct.State {
		case TextEntryPresent:
			return
		case TextEntryUnknown:
			kind := CLUndecidedActualTextUnknown
			code := "enclosing-actualtext-unresolved"
			switch enclosingAct.Why {
			case WhyStructureIncomplete:
				kind = CLUndecidedActualTextReachability
				code = WhyStructureIncomplete
			case WhySharedKid:
				kind = CLUndecidedSharedElement
				code = WhySharedKid
			case WhyKidLoop, WhyDepthLimit, WhyParentMissing, WhyNodeLimit:
				kind = CLUndecidedScopeLang
				code = enclosingAct.Why
			}
			emit(false, kind, code, enclosingAct.Why, enclosingAct.ValueKind)
			return
		}
	}
	switch scopeLang.State {
	case LangDeclared:
		pass()
	case LangEmpty:
		emit(true, CLFailLanguageEmptyScope, "language-empty", "", "")
	case LangUnknown:
		kind := CLUndecidedScopeLang
		code := langUnknownCode(scopeLang.Why)
		if scopeLang.Why == WhySharedKid {
			kind = CLUndecidedSharedElement
			code = WhySharedKid
		}
		emit(false, kind, code, scopeLang.Why, scopeLang.ValueKind)
	case LangAbsent:
		switch sc.r.out.CatalogLang.State {
		case LangDeclared:
			pass()
		case LangEmpty:
			emit(true, CLFailLanguageEmptyCatalog, "language-empty", "", "")
		case LangAbsent:
			emit(true, CLFailLanguageMissing, "language-missing", "", "")
		case LangUnknown:
			catAffected()
		}
	}
}

func (sc *streamContext) judgeTextRuns(count int) {
	act := sc.currentAct()
	switch act.State {
	case TextEntryPresent:
		return
	case TextEntryUnknown:
		kind := CLUndecidedActualTextUnknown
		code := "enclosing-actualtext-unresolved"
		switch act.Why {
		case WhyStructureIncomplete:
			kind = CLUndecidedActualTextReachability
			code = WhyStructureIncomplete
		case WhySharedKid:
			kind = CLUndecidedSharedElement
			code = WhySharedKid
		case WhyKidLoop, WhyDepthLimit, WhyParentMissing, WhyNodeLimit:
			kind = CLUndecidedScopeLang
			code = act.Why
		}
		sc.recordTextRun(false, kind, code, act.Why, act.ValueKind, count)
		return
	}

	scopeLang := sc.currentLang()
	switch scopeLang.State {
	case LangDeclared:
		sc.recordTextPass(count)
	case LangEmpty:
		sc.recordTextRun(true, CLFailLanguageEmptyScope, "language-empty", "", "", count)
	case LangUnknown:
		kind := CLUndecidedScopeLang
		code := langUnknownCode(scopeLang.Why)
		if scopeLang.Why == WhySharedKid {
			kind = CLUndecidedSharedElement
			code = WhySharedKid
		}
		sc.recordTextRun(false, kind, code, scopeLang.Why, scopeLang.ValueKind, count)
	case LangAbsent:
		switch sc.r.out.CatalogLang.State {
		case LangDeclared:
			sc.recordTextPass(count)
		case LangEmpty:
			sc.recordTextRun(true, CLFailLanguageEmptyCatalog, "language-empty", "", "", count)
		case LangAbsent:
			sc.recordTextRun(true, CLFailLanguageMissing, "language-missing", "", "", count)
		case LangUnknown:
			sc.recordTextCatAffected(count)
		}
	}
}

func (sc *streamContext) recordTextPass(count int) {
	sc.summary.textPassed = satAdd(sc.summary.textPassed, count)
}

func (sc *streamContext) recordTextCatAffected(count int) {
	sc.summary.textCatAffected = satAdd(sc.summary.textCatAffected, count)
}

func (sc *streamContext) recordTextRun(isFail bool, kind ContentLangIssueKind, code, why, valueKind string, count int) {
	elem := sc.currentElem()
	elemIdx := -1
	if elem != nil {
		elemIdx = elem.index
	}
	var formRef pdf.Ref
	if sc.formRef != nil {
		formRef = *sc.formRef
	}
	var mcidPtr *int
	if sc.formRef == nil {
		if m, ok := sc.currentMCID(); ok {
			mcidPtr = &m
		}
	}
	if isFail {
		sc.summary.textFailed = satAdd(sc.summary.textFailed, count)
	}
	k := formTextGroupKey{isFail: isFail, elemIdx: elemIdx, formRef: formRef, code: code}
	if idx, exists := sc.summaryMap[k]; exists {
		g := &sc.summary.textGroups[idx]
		g.runs = satAdd(g.runs, count)
		if mcidPtr != nil && sc.formRef == nil && !g.mcidSeen[*mcidPtr] {
			if g.mcidSeen == nil {
				g.mcidSeen = map[int]bool{}
			}
			g.mcidSeen[*mcidPtr] = true
			if len(g.mcids) < rule.MaxMCIDs {
				g.mcids = append(g.mcids, *mcidPtr)
			} else {
				g.mcidsTruncated = true
			}
		}
		return
	}
	sc.summaryMap[k] = len(sc.summary.textGroups)
	g := formTextGroup{
		isFail:    isFail,
		kind:      kind,
		code:      code,
		why:       why,
		valueKind: valueKind,
		elem:      elem,
		formRef:   cloneRef(sc.formRef),
		runs:      count,
	}
	if mcidPtr != nil && sc.formRef == nil {
		g.mcidSeen = map[int]bool{*mcidPtr: true}
		g.mcids = []int{*mcidPtr}
	}
	sc.summary.textGroups = append(sc.summary.textGroups, g)
}

func (r *contentLangReader) addTextRunGroup(pageNum int, elem *Element, formRef *pdf.Ref, mcid *int, isFail bool, kind ContentLangIssueKind, code, why, valueKind string, runs int) {
	elemIdx := -1
	if elem != nil {
		elemIdx = elem.index
	}
	var fref pdf.Ref
	if formRef != nil {
		fref = *formRef
	}
	k := textRunGroupKey{page: pageNum, elemIdx: elemIdx, formRef: fref, isFail: isFail, code: code}
	if g, exists := r.textRunGroups[k]; exists {
		g.runs = satAdd(g.runs, runs)
		if mcid != nil && formRef == nil && !g.mcidSeen[*mcid] {
			g.mcidSeen[*mcid] = true
			if len(g.mcids) < rule.MaxMCIDs {
				g.mcids = append(g.mcids, *mcid)
			} else {
				g.mcidsTruncated = true
			}
		}
		return
	}
	if isFail {
		if r.textRunFailGroups >= maxContentLangIssues {
			r.out.TextRuns.DroppedFailures = satAdd(r.out.TextRuns.DroppedFailures, 1)
			return
		}
		r.textRunFailGroups++
	} else {
		if r.textRunUndecGroups >= maxContentLangIssues {
			r.out.TextRuns.DroppedUndecided = satAdd(r.out.TextRuns.DroppedUndecided, 1)
			return
		}
		r.textRunUndecGroups++
	}
	g := &textRunGroup{
		isFail:    isFail,
		kind:      kind,
		code:      code,
		why:       why,
		valueKind: valueKind,
		page:      pageNum,
		elem:      elem,
		formRef:   cloneRef(formRef),
		runs:      runs,
	}
	if mcid != nil && formRef == nil {
		g.mcidSeen = map[int]bool{*mcid: true}
		g.mcids = []int{*mcid}
	}
	r.textRunGroups[k] = g
	r.textRunOrder = append(r.textRunOrder, k)
}

func (sc *streamContext) recordUndecided(code, why, valueKind string) {
	if sc.summary.undecidedCode == "" {
		sc.summary.undecidedCode = code
		sc.summary.undecidedWhy = why
		sc.summary.undecidedKind = CLUndecidedPageContent
		sc.summary.undecidedValueKind = valueKind
		sc.summary.undecidedForm = cloneRef(sc.formRef)
	}
}

func (r *contentLangReader) recordPageUndecided(pageNum int, code, why, valueKind string, formRef *pdf.Ref) {
	if r.pageUndecided[pageNum] {
		return
	}
	r.pageUndecided[pageNum] = true
	f := map[string]any{"page": pageNum}
	if formRef != nil && formRef.Generation <= maxGeneration {
		f["form"] = objectName(*formRef)
	}
	if valueKind != "" {
		f["value_kind"] = valueKind
	}
	issue := ContentLangIssue{
		Kind:      CLUndecidedPageContent,
		Code:      code,
		Why:       why,
		ValueKind: valueKind,
		Target:    rule.PageTarget(pageNum),
		Facts:     f,
	}
	// An unreadable or invalid page could contain text runs or marked-content
	// ActualText, Alt, E, or Lang, so all rules note the unchecked page.
	r.out.TextRuns.addUndecided(issue)
	r.out.ActualText.addUndecided(issue)
	r.out.AltText.addUndecided(issue)
	r.out.Expansion.addUndecided(issue)
	r.out.LangSyntax.addUndecided(issue)
}

// --- Form XObject invocation & memoization ---

func (sc *streamContext) handleDo(name string) error {
	if sc.holderResWhy != "" {
		sc.recordUndecided(WhyFormUnreadable, sc.holderResWhy, "")
		return nil
	}
	if sc.holderRes.Kind != "dictionary" {
		sc.recordUndecided(WhyFormUnreadable, WhyMissing, "")
		return nil
	}
	xobjs, why := sc.r.src.get(sc.r.src.newDict(sc.holderRes), "XObject", "dictionary")
	if err := sc.r.src.stopped(); err != nil {
		return err
	}
	if why != "" || xobjs.Kind != "dictionary" {
		sc.recordUndecided(WhyFormUnreadable, nonEmpty(why, WhyMissing), "")
		return nil
	}
	xd := sc.r.src.newDict(xobjs)
	if xd.duplicates[name] {
		sc.recordUndecided(WhyFormUnreadable, WhyDuplicateKey, "")
		return nil
	}
	raw, present := xd.entries[name]
	if !present {
		sc.recordUndecided(WhyFormUnreadable, WhyMissing, "")
		return nil
	}
	objVal, objWhy := sc.r.src.resolve(raw)
	if err := sc.r.src.stopped(); err != nil {
		return err
	}
	if objWhy != "" || objVal.Kind != "stream" || objVal.ref == nil {
		sc.recordUndecided(WhyFormUnreadable, nonEmpty(objWhy, WhyWrongType), objVal.Kind)
		return nil
	}
	formRef := *objVal.ref
	meta := sc.r.loadXObjMeta(formRef, objVal)
	if err := sc.r.src.stopped(); err != nil {
		return err
	}
	if meta.why != "" {
		sc.recordUndecided(WhyFormUnreadable, meta.why, meta.valueKind)
		return nil
	}
	switch meta.kind {
	case "Image":
		return nil
	case "Form":
	default:
		sc.recordUndecided(WhyFormUnreadable, WhyWrongType, meta.kind)
		return nil
	}

	if sc.r.activeForms[formRef] {
		sc.hitCycleOrDepth = true
		sc.recordUndecided(WhyFormXObjectCycle, WhyFormXObjectCycle, "")
		return nil
	}
	if sc.depth >= maxContentLangFormDepth {
		sc.hitCycleOrDepth = true
		sc.recordUndecided(WhyDepthLimit, WhyDepthLimit, "")
		return nil
	}

	// Build memoization keys: a form may only be cached under pageResKey == 0
	// when neither it nor any transitively invoked child form depends on the
	// calling page's /Resources.
	outerLang := sc.currentLang()
	outerAct := sc.currentAct()
	baseKey := formCacheKey{
		formRef:   formRef,
		outerLang: outerLang,
		outerAct:  outerAct,
	}
	if meta.hasOwnResources {
		if cached, ok := sc.r.formCache[baseKey]; ok {
			sc.replayFormSummary(cached)
			return nil
		}
	}
	pageKey := baseKey
	pageKey.pageResKey = sc.pageNum
	if cached, ok := sc.r.formCache[pageKey]; ok {
		if cached.usedPageRes {
			sc.usedPageRes = true
		}
		sc.replayFormSummary(cached)
		return nil
	}

	// Decode the Form XObject stream.
	data, decWhy, err := sc.r.decodeStream(formRef, objVal)
	if err != nil {
		return err
	}
	if decWhy != "" {
		sc.recordUndecided(contentCodeForWhy(decWhy), decWhy, "")
		return nil
	}

	sc.r.activeForms[formRef] = true
	defer delete(sc.r.activeForms, formRef)

	formRes := sc.pageRes
	formResWhy := sc.pageResWhy
	childUsesPageRes := false
	if meta.resourcesWhy != "" {
		formRes, formResWhy = value{}, meta.resourcesWhy
	} else if meta.hasOwnResources {
		formRes, formResWhy = meta.ownResources, ""
	} else {
		childUsesPageRes = true
	}

	// Seed the Form's stacks with the enclosing context, plus any whole-form
	// StructParent association on the Form XObject itself.
	fSummary := &formSummary{}
	child := &streamContext{
		r:                sc.r,
		pageNum:          sc.pageNum,
		formRef:          &formRef,
		depth:            sc.depth + 1,
		pageRes:          sc.pageRes,
		pageResWhy:       sc.pageResWhy,
		holderRes:        formRes,
		holderResWhy:     formResWhy,
		hasStructParents: meta.hasStructParents,
		structParents:    meta.structParents,
		structParentsWhy: meta.structParentsWhy,
		summary:          fSummary,
		summaryMap:       map[formTextGroupKey]int{},
		markedMap:        map[formMarkedKey]struct{}{},
		usedPageRes:      childUsesPageRes,
	}
	if outerLang.State != LangAbsent {
		child.langStack = []LangScope{outerLang}
	}
	if outerAct.State != TextEntryAbsent {
		child.actStack = []TextEntry{outerAct}
	}
	// Leave child.elemStack empty so memoized summaries stay caller-independent;
	// replayFormSummary fills in sc.currentElem() when g.elem == nil.

	// Whole-form StructParent (ISO 32000-1, 14.7.4.4).
	if meta.structParentWhy != "" || meta.hasStructParent {
		fChain := sc.r.lookupWholeObjectChain(meta.hasStructParent, meta.structParent, meta.structParentWhy)
		if err := sc.r.src.stopped(); err != nil {
			return err
		}
		if fChain.unknown {
			child.langStack = append(child.langStack, LangScope{State: LangUnknown, Why: fChain.why, ValueKind: fChain.valueKind})
			combined := combineActualText(child.currentAct(), TextEntry{State: TextEntryUnknown, Why: fChain.why, ValueKind: fChain.valueKind})
			if combined != child.currentAct() {
				child.actStack = append(child.actStack, combined)
			}
		} else if fChain.associated {
			child.langStack = append(child.langStack, fChain.lang)
			combined := combineActualText(child.currentAct(), fChain.actualText)
			if combined != child.currentAct() {
				child.actStack = append(child.actStack, combined)
			}
			if fChain.element != nil {
				child.elemStack = append(child.elemStack, fChain.element)
			}
		}
	}

	if err := child.scan(data); err != nil {
		return err
	}
	fSummary.usedPageRes = child.usedPageRes
	if child.usedPageRes {
		sc.usedPageRes = true
	}
	if child.hitCycleOrDepth {
		sc.hitCycleOrDepth = true
	} else {
		records := len(fSummary.textGroups) + len(fSummary.markedRecords)
		summarySize := 1 + records
		canCache := len(sc.r.formCache) < maxContentLangFormCacheEntries &&
			(records <= maxContentLangSmallFormRecords || sc.r.formCacheRecords+summarySize <= maxContentLangFormCacheRecords)
		if canCache {
			storeKey := baseKey
			if child.usedPageRes {
				storeKey = pageKey
			}
			sc.r.formCache[storeKey] = fSummary
			sc.r.formCacheRecords += summarySize
		}
	}
	sc.replayFormSummary(fSummary)
	return nil
}

func (sc *streamContext) replayFormSummary(s *formSummary) {
	items := len(s.textGroups) + len(s.markedRecords)
	cost := 1 + items
	if formReplayItemStepCost > 1 && items > 0 {
		if items > (math.MaxInt-1)/formReplayItemStepCost {
			cost = math.MaxInt
		} else {
			cost = 1 + formReplayItemStepCost*items
		}
	}
	if sc.r.stepsLeft <= cost {
		sc.r.stepsLeft = 0
		sc.hitCycleOrDepth = true
		sc.recordUndecided(WhyContentLimit, WhyContentLimit, "")
		return
	}
	sc.r.stepsLeft -= cost

	alreadyReplayed := sc.replayedSummaries[s]
	if !alreadyReplayed {
		if sc.replayedSummaries == nil {
			sc.replayedSummaries = map[*formSummary]bool{}
		}
		sc.replayedSummaries[s] = true
	}

	sc.summary.textPassed = satAdd(sc.summary.textPassed, s.textPassed)
	sc.summary.textFailed = satAdd(sc.summary.textFailed, s.textFailed)
	sc.summary.textCatAffected = satAdd(sc.summary.textCatAffected, s.textCatAffected)
	sc.summary.actPassed = satAdd(sc.summary.actPassed, s.actPassed)
	sc.summary.actFailed = satAdd(sc.summary.actFailed, s.actFailed)
	sc.summary.actCatAffected = satAdd(sc.summary.actCatAffected, s.actCatAffected)
	sc.summary.altPassed = satAdd(sc.summary.altPassed, s.altPassed)
	sc.summary.altFailed = satAdd(sc.summary.altFailed, s.altFailed)
	sc.summary.altCatAffected = satAdd(sc.summary.altCatAffected, s.altCatAffected)
	sc.summary.expPassed = satAdd(sc.summary.expPassed, s.expPassed)
	sc.summary.expFailed = satAdd(sc.summary.expFailed, s.expFailed)
	sc.summary.expCatAffected = satAdd(sc.summary.expCatAffected, s.expCatAffected)
	sc.summary.langPassed = satAdd(sc.summary.langPassed, s.langPassed)
	sc.summary.langFailed = satAdd(sc.summary.langFailed, s.langFailed)
	if !alreadyReplayed {
		sc.summary.actDroppedFail = satAdd(sc.summary.actDroppedFail, s.actDroppedFail)
		sc.summary.actDroppedUndec = satAdd(sc.summary.actDroppedUndec, s.actDroppedUndec)
		sc.summary.altDroppedFail = satAdd(sc.summary.altDroppedFail, s.altDroppedFail)
		sc.summary.altDroppedUndec = satAdd(sc.summary.altDroppedUndec, s.altDroppedUndec)
		sc.summary.expDroppedFail = satAdd(sc.summary.expDroppedFail, s.expDroppedFail)
		sc.summary.expDroppedUndec = satAdd(sc.summary.expDroppedUndec, s.expDroppedUndec)
		sc.summary.langDroppedFail = satAdd(sc.summary.langDroppedFail, s.langDroppedFail)
		sc.summary.langDroppedUndec = satAdd(sc.summary.langDroppedUndec, s.langDroppedUndec)
	}
	for _, g := range s.textGroups {
		elem := g.elem
		if elem == nil {
			elem = sc.currentElem()
		}
		elemIdx := -1
		if elem != nil {
			elemIdx = elem.index
		}
		var fref pdf.Ref
		if g.formRef != nil {
			fref = *g.formRef
		}
		k := formTextGroupKey{isFail: g.isFail, elemIdx: elemIdx, formRef: fref, code: g.code}
		if idx, ok := sc.summaryMap[k]; ok {
			sc.summary.textGroups[idx].runs = satAdd(sc.summary.textGroups[idx].runs, g.runs)
		} else {
			sc.summaryMap[k] = len(sc.summary.textGroups)
			cp := g
			cp.elem = elem
			sc.summary.textGroups = append(sc.summary.textGroups, cp)
		}
	}
	if !alreadyReplayed {
		for _, m := range s.markedRecords {
			cp := m
			if cp.elem == nil {
				cp.elem = sc.currentElem()
			}
			sc.addMarkedRecord(cp)
		}
	}
	if s.undecidedCode != "" && sc.summary.undecidedCode == "" {
		sc.summary.undecidedCode = s.undecidedCode
		sc.summary.undecidedWhy = s.undecidedWhy
		sc.summary.undecidedKind = s.undecidedKind
		sc.summary.undecidedValueKind = s.undecidedValueKind
		sc.summary.undecidedForm = cloneRef(s.undecidedForm)
	}
}

func (r *contentLangReader) commitPageSummary(pageNum int, s *formSummary) {
	r.out.TextRuns.Passed = satAdd(r.out.TextRuns.Passed, s.textPassed)
	r.out.TextRuns.Failed = satAdd(r.out.TextRuns.Failed, s.textFailed)
	r.out.TextRuns.CatalogLangAffected = satAdd(r.out.TextRuns.CatalogLangAffected, s.textCatAffected)
	r.out.ActualText.Passed = satAdd(r.out.ActualText.Passed, s.actPassed)
	r.out.ActualText.Failed = satAdd(r.out.ActualText.Failed, s.actFailed)
	r.out.ActualText.CatalogLangAffected = satAdd(r.out.ActualText.CatalogLangAffected, s.actCatAffected)
	r.out.ActualText.DroppedFailures = satAdd(r.out.ActualText.DroppedFailures, s.actDroppedFail)
	r.out.ActualText.DroppedUndecided = satAdd(r.out.ActualText.DroppedUndecided, s.actDroppedUndec)
	r.out.AltText.Passed = satAdd(r.out.AltText.Passed, s.altPassed)
	r.out.AltText.Failed = satAdd(r.out.AltText.Failed, s.altFailed)
	r.out.AltText.CatalogLangAffected = satAdd(r.out.AltText.CatalogLangAffected, s.altCatAffected)
	r.out.AltText.DroppedFailures = satAdd(r.out.AltText.DroppedFailures, s.altDroppedFail)
	r.out.AltText.DroppedUndecided = satAdd(r.out.AltText.DroppedUndecided, s.altDroppedUndec)
	r.out.Expansion.Passed = satAdd(r.out.Expansion.Passed, s.expPassed)
	r.out.Expansion.Failed = satAdd(r.out.Expansion.Failed, s.expFailed)
	r.out.Expansion.CatalogLangAffected = satAdd(r.out.Expansion.CatalogLangAffected, s.expCatAffected)
	r.out.Expansion.DroppedFailures = satAdd(r.out.Expansion.DroppedFailures, s.expDroppedFail)
	r.out.Expansion.DroppedUndecided = satAdd(r.out.Expansion.DroppedUndecided, s.expDroppedUndec)
	r.out.LangSyntax.Passed = satAdd(r.out.LangSyntax.Passed, s.langPassed)
	r.out.LangSyntax.Failed = satAdd(r.out.LangSyntax.Failed, s.langFailed)
	r.out.LangSyntax.DroppedFailures = satAdd(r.out.LangSyntax.DroppedFailures, s.langDroppedFail)
	r.out.LangSyntax.DroppedUndecided = satAdd(r.out.LangSyntax.DroppedUndecided, s.langDroppedUndec)

	for _, g := range s.textGroups {
		r.addTextRunGroupWithMCIDs(pageNum, g.elem, g.formRef, g.mcids, g.mcidsTruncated, g.isFail, g.kind, g.code, g.why, g.valueKind, g.runs)
	}
	for _, m := range s.markedRecords {
		rf := r.ruleFacts(m.ruleKind)
		var f map[string]any
		if m.kind == CLFailLangMalformed {
			f = map[string]any{
				"problem": m.why,
				"bytes":   m.bytes,
				"source":  "marked-content",
				"tag":     m.tag,
				"page":    pageNum,
			}
		} else {
			f = map[string]any{
				"entry":  m.entryName,
				"source": "marked-content",
				"tag":    m.tag,
				"page":   pageNum,
			}
		}
		if m.formRef != nil && m.formRef.Generation <= maxGeneration {
			f["form"] = objectName(*m.formRef)
		} else if m.mcid != nil {
			f["mcid"] = *m.mcid
		}
		if m.valueKind != "" {
			f["value_kind"] = m.valueKind
		}
		target := &markedContentTarget{
			page:    pageNum,
			elem:    m.elem,
			formRef: cloneRef(m.formRef),
			mcid:    m.mcid,
			kind:    m.entryName,
			ordinal: m.ordinal,
		}
		issue := ContentLangIssue{
			Kind:      m.kind,
			Code:      m.code,
			Why:       m.why,
			ValueKind: m.valueKind,
			Target:    target,
			Facts:     f,
		}
		if m.isFail {
			rf.addFailure(issue)
		} else {
			rf.addUndecided(issue)
		}
	}
}

func (r *contentLangReader) addTextRunGroupWithMCIDs(pageNum int, elem *Element, formRef *pdf.Ref, mcids []int, truncated bool, isFail bool, kind ContentLangIssueKind, code, why, valueKind string, runs int) {
	if len(mcids) == 0 {
		r.addTextRunGroup(pageNum, elem, formRef, nil, isFail, kind, code, why, valueKind, runs)
		return
	}
	first := mcids[0]
	r.addTextRunGroup(pageNum, elem, formRef, &first, isFail, kind, code, why, valueKind, runs)
	elemIdx := -1
	if elem != nil {
		elemIdx = elem.index
	}
	var fref pdf.Ref
	if formRef != nil {
		fref = *formRef
	}
	g := r.textRunGroups[textRunGroupKey{page: pageNum, elemIdx: elemIdx, formRef: fref, isFail: isFail, code: code}]
	if g != nil && formRef == nil {
		for _, m := range mcids[1:] {
			if !g.mcidSeen[m] {
				g.mcidSeen[m] = true
				if len(g.mcids) < rule.MaxMCIDs {
					g.mcids = append(g.mcids, m)
				} else {
					g.mcidsTruncated = true
				}
			}
		}
		if truncated {
			g.mcidsTruncated = true
		}
	}
}

func (r *contentLangReader) loadXObjMeta(ref pdf.Ref, v value) xobjMeta {
	if cached, ok := r.xobjCache[ref]; ok {
		return cached
	}
	d := r.src.newDict(v)
	var m xobjMeta
	sub, why := r.src.get(d, "Subtype", "name")
	if why != "" {
		m.why = why
	} else if sub.Kind == "" {
		m.why = WhyNoType
	} else {
		m.kind = sub.Name
	}
	if m.why == "" && m.kind == "Form" {
		res, resWhy := r.src.get(d, "Resources", "dictionary")
		if resWhy != "" {
			m.resourcesWhy = resWhy
		} else if res.Kind == "dictionary" {
			m.hasOwnResources = true
			m.ownResources = res
		}
		m.hasStructParents, m.structParents, m.structParentsWhy = r.readIntEntry(d, "StructParents")
		m.hasStructParent, m.structParent, m.structParentWhy = r.readIntEntry(d, "StructParent")
		m.stream = v.SyntaxValue
	}
	if r.src.stopped() == nil {
		r.xobjCache[ref] = m
	}
	return m
}

func (r *contentLangReader) ruleFacts(ruleKind int) *ContentLangRuleFacts {
	switch ruleKind {
	case 1:
		return &r.out.ActualText
	case 2:
		return &r.out.AltText
	case 3:
		return &r.out.Expansion
	default:
		return &r.out.LangSyntax
	}
}

// --- Finalization: materialize text-run groups, tree gaps, page-tree gaps, and catalog-lang issues ---

func (r *contentLangReader) finalize() {
	// Materialize grouped text-run findings.
	for _, k := range r.textRunOrder {
		g := r.textRunGroups[k]
		f := map[string]any{
			"page":      g.page,
			"text_runs": g.runs,
		}
		if g.formRef != nil && g.formRef.Generation <= maxGeneration {
			f["form"] = objectName(*g.formRef)
		}
		if g.valueKind != "" {
			f["value_kind"] = g.valueKind
		}
		target := &textRunTarget{
			page:           g.page,
			elem:           g.elem,
			formRef:        g.formRef,
			mcids:          g.mcids,
			mcidsTruncated: g.mcidsTruncated,
		}
		issue := ContentLangIssue{
			Kind:      g.kind,
			Code:      g.code,
			Why:       g.why,
			ValueKind: g.valueKind,
			Target:    target,
			Facts:     f,
		}
		if g.isFail {
			r.out.TextRuns.addFailure(issue)
		} else {
			r.out.TextRuns.addUndecided(issue)
		}
	}

	// Page-tree incompleteness affects all four rules (missing pages could hold
	// text runs or marked-content ActualText/Alt/E).
	if r.out.PageTreeIncomplete {
		issue := ContentLangIssue{
			Kind:   CLUndecidedPageTree,
			Code:   pageTreeCode(r.out.PageTreeWhy),
			Why:    r.out.PageTreeWhy,
			Target: contentLangDocTarget{kind: "page-tree"},
			Facts:  map[string]any{"entry": "Pages"},
		}
		r.out.TextRuns.addUndecided(issue)
		r.out.ActualText.addUndecided(issue)
		r.out.AltText.addUndecided(issue)
		r.out.Expansion.addUndecided(issue)
		r.out.LangSyntax.addUndecided(issue)
	}

	// Structure-tree usability / Loses gaps affect the structure-attribute rules.
	if r.structTreeUnusable {
		issue := ContentLangIssue{
			Kind:   CLUndecidedTreeGap,
			Code:   "structure-tree-unresolved",
			Why:    r.structTreeUnusWhy,
			Target: contentLangDocTarget{kind: "struct-tree-root"},
			Facts:  map[string]any{"entry": "StructTreeRoot"},
		}
		r.out.ActualText.addUndecided(issue)
		r.out.AltText.addUndecided(issue)
		r.out.Expansion.addUndecided(issue)
		r.out.LangSyntax.addUndecided(issue)
	}
	type treeGapKey struct {
		elem   *Element
		reason string
	}
	seenGaps := map[treeGapKey]bool{}
	for _, g := range r.treeGaps {
		gk := treeGapKey{elem: g.Element, reason: g.Reason}
		if seenGaps[gk] {
			continue
		}
		seenGaps[gk] = true
		var target rule.Target = contentLangDocTarget{kind: "struct-tree-gap:" + g.Reason}
		if g.Element != nil {
			target = &treeGapElementTarget{elem: g.Element, reason: g.Reason}
		}
		issue := ContentLangIssue{
			Kind:   CLUndecidedTreeGap,
			Code:   g.Reason,
			Why:    g.Reason,
			Target: target,
		}
		r.out.ActualText.addUndecided(issue)
		r.out.AltText.addUndecided(issue)
		r.out.Expansion.addUndecided(issue)
		r.out.LangSyntax.addUndecided(issue)
	}
	for _, anc := range r.unknownTypeBranches {
		issue := ContentLangIssue{
			Kind:   CLUndecidedUnknownTypeBranch,
			Code:   "element-type-unknown",
			Why:    anc.TypeWhy,
			Target: anc,
			Facts:  map[string]any{"reason": nonEmpty(anc.TypeWhy, WhyNoType)},
		}
		r.out.ActualText.addUndecided(issue)
		r.out.AltText.addUndecided(issue)
		r.out.Expansion.addUndecided(issue)
	}
	for _, anc := range r.unknownTypeLangBranches {
		issue := ContentLangIssue{
			Kind:   CLUndecidedUnknownTypeBranch,
			Code:   "element-type-unknown",
			Why:    anc.TypeWhy,
			Target: anc,
			Facts:  map[string]any{"reason": nonEmpty(anc.TypeWhy, WhyNoType)},
		}
		r.out.LangSyntax.addUndecided(issue)
	}

	// Catalog /Lang unknown affects any rule with items that fell back to Catalog /Lang.
	for _, rf := range []*ContentLangRuleFacts{&r.out.TextRuns, &r.out.ActualText, &r.out.AltText, &r.out.Expansion} {
		if rf.CatalogLangAffected > 0 {
			f := map[string]any{
				"entry":          "Lang",
				"affected_items": rf.CatalogLangAffected,
			}
			kind := CLUndecidedCatalogLang
			code := catalogLangUnknownCode(r.out.CatalogLang.Why)
			why := r.out.CatalogLang.Why
			valKind := r.out.CatalogLang.ValueKind
			if r.out.CatalogUnknown {
				kind = CLUndecidedCatalog
				f["entry"] = "Catalog"
				code = catalogUnknownCode(r.out.CatalogWhy)
				why = r.out.CatalogWhy
				valKind = r.out.CatalogValueKind
			}
			if valKind != "" {
				f["value_kind"] = valKind
			}
			rf.addUndecided(ContentLangIssue{
				Kind:      kind,
				Code:      code,
				Why:       why,
				ValueKind: valKind,
				Target:    r.out.CatalogTarget,
				Facts:     f,
			})
		}
	}
}

// --- Targets (guaranteed unique identities, zero raw user text) ---

type contentLangDocTarget struct {
	kind string
}

func (t contentLangDocTarget) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	if err := ctx.Err(); err != nil {
		return rule.Location{}, rule.Identity{}, err
	}
	return rule.Location{On: rule.OnDocument}, rule.Identity{Type: "content-language", Content: t.kind, N: 1}, nil
}

// treeGapElementTarget wraps a structure element for structure-tree gap
// findings so their identities never collide with per-entry findings on the
// same element (e.g. a shared element that also has a Loses kid-shared gap).
type treeGapElementTarget struct {
	elem   *Element
	reason string
}

func (t *treeGapElementTarget) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	l, id, err := t.elem.Locate(ctx)
	if err != nil {
		return rule.Location{}, rule.Identity{}, err
	}
	id.Type = "tree-gap:" + id.Type
	id.Content = t.reason + ":" + id.Content
	return l, id, nil
}

type textRunTarget struct {
	page           int
	elem           *Element
	formRef        *pdf.Ref
	mcids          []int
	mcidsTruncated bool
}

func (t *textRunTarget) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	if err := ctx.Err(); err != nil {
		return rule.Location{}, rule.Identity{}, err
	}
	formKey := ""
	if t.formRef != nil {
		formKey = fmt.Sprintf("f%d-%d", t.formRef.Object, t.formRef.Generation)
	}
	if t.elem != nil {
		l, id, err := t.elem.LocateAlone(ctx)
		if err != nil {
			return rule.Location{}, rule.Identity{}, err
		}
		l.Page = t.page
		if t.formRef == nil && len(t.mcids) > 0 {
			l.MCIDs = slices.Clone(t.mcids)
			l.MCIDsTruncated = t.mcidsTruncated
		} else {
			l.MCIDs, l.MCIDsTruncated = nil, false
		}
		setPlace(&l)
		return l, rule.Identity{
			Type:    "text-run-elem:" + id.Type,
			Content: fmt.Sprintf("p%d:%s:%s", t.page, formKey, id.Content),
			N:       id.N,
			MayMove: true,
		}, nil
	}
	l := rule.Location{On: rule.OnPage, Page: t.page}
	if t.formRef != nil && t.formRef.Generation <= maxGeneration {
		l.Object = objectName(*t.formRef)
	} else if len(t.mcids) > 0 {
		l.MCIDs = slices.Clone(t.mcids)
		l.MCIDsTruncated = t.mcidsTruncated
	}
	return l, rule.Identity{
		Type:    "text-run-page",
		Content: formKey,
		N:       t.page,
		MayMove: true,
	}, nil
}

type markedContentTarget struct {
	page    int
	elem    *Element
	formRef *pdf.Ref
	mcid    *int
	kind    string
	ordinal int
}

func (t *markedContentTarget) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	if err := ctx.Err(); err != nil {
		return rule.Location{}, rule.Identity{}, err
	}
	formKey := ""
	if t.formRef != nil {
		formKey = fmt.Sprintf("f%d-%d", t.formRef.Object, t.formRef.Generation)
	}
	if t.elem != nil {
		l, id, err := t.elem.LocateAlone(ctx)
		if err != nil {
			return rule.Location{}, rule.Identity{}, err
		}
		l.Page = t.page
		if t.formRef == nil && t.mcid != nil && *t.mcid >= 0 {
			l.MCIDs = []int{*t.mcid}
		} else {
			l.MCIDs, l.MCIDsTruncated = nil, false
		}
		setPlace(&l)
		return l, rule.Identity{
			Type:    "marked-" + t.kind + ":" + id.Type,
			Content: fmt.Sprintf("p%d:%s:%s", t.page, formKey, id.Content),
			N:       max(1, t.ordinal),
			MayMove: true,
		}, nil
	}
	l := rule.Location{On: rule.OnPage, Page: t.page}
	if t.formRef != nil && t.formRef.Generation <= maxGeneration {
		l.Object = objectName(*t.formRef)
	} else if t.mcid != nil && *t.mcid >= 0 {
		l.MCIDs = []int{*t.mcid}
	}
	return l, rule.Identity{
		Type:    "marked-" + t.kind,
		Content: fmt.Sprintf("p%d:%s", t.page, formKey),
		N:       max(1, t.ordinal),
		MayMove: true,
	}, nil
}

// --- Operator table & helpers ---

type contentOperatorSpec struct {
	states uint8
	args   string
}

const (
	gfxPageOrText   = gfxPage | gfxText
	gfxPageOrPath   = gfxPage | gfxPath
	gfxAnyPathPaint = gfxPage | gfxPath | gfxClip
)

var knownContentOperators = map[string]contentOperatorSpec{
	// Special graphics state.
	"q":  {gfxPageOrPath, ""},
	"Q":  {gfxPage, ""},
	"cm": {gfxPage, "nnnnnn"},
	// General graphics state.
	"w":  {gfxPageOrText | gfxPath, "n"},
	"J":  {gfxPageOrText, "i"},
	"j":  {gfxPageOrText, "i"},
	"M":  {gfxPageOrText, "n"},
	"d":  {gfxPageOrText, "an"},
	"ri": {gfxPageOrText, "/"},
	"i":  {gfxPageOrText, "n"},
	"gs": {gfxPageOrText, "/"},
	// Path construction.
	"m":  {gfxPageOrPath, "nn"},
	"re": {gfxPageOrPath, "nnnn"},
	"l":  {gfxPath, "nn"},
	"c":  {gfxPath, "nnnnnn"},
	"v":  {gfxPath, "nnnn"},
	"y":  {gfxPath, "nnnn"},
	"h":  {gfxPageOrPath, ""},
	// Clipping paths.
	"W":  {gfxPageOrPath, ""},
	"W*": {gfxPageOrPath, ""},
	// Path painting (empty-path paints on gfxPage are no-ops).
	"S":  {gfxAnyPathPaint, ""},
	"s":  {gfxAnyPathPaint, ""},
	"f":  {gfxAnyPathPaint, ""},
	"F":  {gfxAnyPathPaint, ""},
	"f*": {gfxAnyPathPaint, ""},
	"B":  {gfxAnyPathPaint, ""},
	"B*": {gfxAnyPathPaint, ""},
	"b":  {gfxAnyPathPaint, ""},
	"b*": {gfxAnyPathPaint, ""},
	"n":  {0, ""},
	// Text objects, state, positioning, showing.
	"BT": {gfxPage, ""},
	"ET": {gfxText, ""},
	"Tc": {gfxPageOrText, "n"},
	"Tw": {gfxPageOrText, "n"},
	"Tz": {gfxPageOrText, "n"},
	"TL": {gfxPageOrText, "n"},
	"Tf": {gfxPageOrText, "/n"},
	"Tr": {gfxPageOrText, "i"},
	"Ts": {gfxPageOrText, "n"},
	"Td": {gfxText, "nn"},
	"TD": {gfxText, "nn"},
	"Tm": {gfxText, "nnnnnn"},
	"T*": {gfxText, ""},
	"Tj": {gfxText, "s"},
	"TJ": {gfxText, "a"},
	"'":  {gfxText, "s"},
	"\"": {gfxText, "nns"},
	// Color, shading, XObjects.
	"CS":  {gfxPageOrText, "/"},
	"cs":  {gfxPageOrText, "/"},
	"SC":  {gfxPageOrText, "*"},
	"SCN": {gfxPageOrText, "*"},
	"sc":  {gfxPageOrText, "*"},
	"scn": {gfxPageOrText, "*"},
	"G":   {gfxPageOrText, "n"},
	"g":   {gfxPageOrText, "n"},
	"RG":  {gfxPageOrText, "nnn"},
	"rg":  {gfxPageOrText, "nnn"},
	"K":   {gfxPageOrText, "nnnn"},
	"k":   {gfxPageOrText, "nnnn"},
	"sh":  {gfxPage, "/"},
	"Do":  {gfxPage, "/"},
	// Marked content.
	"MP":  {gfxPageOrText, "/"},
	"DP":  {gfxPageOrText, "/p"},
	"BMC": {gfxPageOrText, "/"},
	"BDC": {gfxPageOrText, "/p"},
	"EMC": {gfxPageOrText, ""},
	// Compatibility.
	"BX": {0, ""},
	"EX": {0, ""},
	// Type 3 font glyph metrics.
	"d0": {gfxPage, "nn"},
	"d1": {gfxPage, "nnnnnn"},
	// Inline image.
	"BI": {gfxPage, ""},
	"ID": {gfxImage, ""},
	"EI": {gfxImage, ""},
}

func validOperatorArgs(signature string, scanner *pdf.ContentScanner, args []pdf.ContentValue, op string) bool {
	if signature == "*" {
		for i, v := range args {
			if !v.IsNumber() && !(v.Kind == pdf.KindName && i == len(args)-1 && (op == "SCN" || op == "scn")) {
				return false
			}
		}
		return true
	}
	if len(signature) != len(args) {
		return false
	}
	for i := 0; i < len(signature); i++ {
		kind := args[i].Kind
		switch signature[i] {
		case 'n':
			if kind != pdf.KindInt && kind != pdf.KindReal {
				return false
			}
		case 'i':
			if kind != pdf.KindInt {
				return false
			}
		case 's':
			if kind != pdf.KindString {
				return false
			}
		case '/':
			if kind != pdf.KindName {
				return false
			}
		case 'a':
			if kind != pdf.KindArray {
				return false
			}
		case 'p':
			if kind != pdf.KindDict && kind != pdf.KindName {
				return false
			}
		default:
			return false
		}
	}
	if op == "TJ" || op == "d" {
		for _, v := range scanner.Items(args[0]) {
			if !v.IsNumber() && !(op == "TJ" && v.Kind == pdf.KindString) {
				return false
			}
		}
	}
	return true
}

// countTJRuns counts distinct non-empty text runs in a TJ array, merging
// adjacent strings with no intervening numeric adjustment.
func countTJRuns(scanner *pdf.ContentScanner, items []pdf.ContentValue) int {
	runs := 0
	inRun := false
	hasBytes := false
	for _, v := range items {
		if v.Kind == pdf.KindString {
			inRun = true
			if len(scanner.Bytes(v)) > 0 {
				hasBytes = true
			}
			continue
		}
		if inRun {
			if hasBytes {
				runs++
			}
			inRun = false
			hasBytes = false
		}
	}
	if inRun && hasBytes {
		runs++
	}
	return runs
}

func nonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func entryUnknownCode(entryName, why string) string {
	prefix := "entry"
	switch entryName {
	case "ActualText":
		prefix = "actualtext"
	case "Alt":
		prefix = "alt"
	case "E":
		prefix = "expansion"
	}
	switch why {
	case WhyWrongType:
		return prefix + "-wrong-type"
	case WhyDuplicateKey:
		return prefix + "-duplicate-key"
	case WhyMissing:
		return prefix + "-unresolved"
	case WhyBadText:
		return prefix + "-undecodable"
	default:
		return prefix + "-unreadable"
	}
}

func langUnknownCode(why string) string {
	switch why {
	case WhyWrongType:
		return "lang-wrong-type"
	case WhyDuplicateKey:
		return "lang-duplicate-key"
	case WhyMissing:
		return "lang-unresolved"
	case WhyBadText:
		return "lang-undecodable"
	case WhyOutlineLangEscape:
		return "lang-escape"
	case WhyOutlineLangLimit:
		return "lang-read-limit"
	case WhyBadMCID:
		return WhyBadMCID
	case WhyParentMissing:
		return WhyParentMissing
	case WhyKidLoop:
		return WhyKidLoop
	case WhySharedKid:
		return WhySharedKid
	case WhyDepthLimit:
		return WhyDepthLimit
	case WhyNodeLimit:
		return WhyNodeLimit
	default:
		return "lang-unreadable"
	}
}

func catalogLangUnknownCode(why string) string {
	switch why {
	case WhyWrongType:
		return "catalog-lang-wrong-type"
	case WhyDuplicateKey:
		return "catalog-lang-duplicate-key"
	case WhyMissing:
		return "catalog-lang-unresolved"
	case WhyBadText:
		return "catalog-lang-undecodable"
	case WhyOutlineLangEscape:
		return "catalog-lang-escape"
	case WhyOutlineLangLimit:
		return "catalog-lang-read-limit"
	default:
		return "catalog-lang-unreadable"
	}
}

func catalogUnknownCode(why string) string {
	switch why {
	case WhyDuplicateKey:
		return "catalog-duplicate-key"
	case WhyWrongType:
		return "catalog-wrong-type"
	case WhyMissing:
		return "catalog-unresolved"
	default:
		return "catalog-unreadable"
	}
}

func pageTreeCode(why string) string {
	switch why {
	case WhyDuplicateKey:
		return "page-tree-duplicate-key"
	case WhyWrongType:
		return "page-tree-wrong-type"
	case WhyMissing:
		return "page-tree-unresolved"
	default:
		return WhyPageTreeIncomplete
	}
}

func contentCodeForWhy(why string) string {
	switch why {
	case WhyContentLimit:
		return WhyContentLimit
	case WhyContentInvalid:
		return WhyContentInvalid
	case WhyDuplicateKey:
		return "page-contents-duplicate-key"
	case WhyWrongType:
		return "page-contents-wrong-type"
	case WhyMissing:
		return "page-contents-unresolved"
	default:
		return WhyContentUnreadable
	}
}

package facts

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"strconv"
	"strings"
	"unicode/utf16"

	"golang.org/x/text/language"

	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/rule"
)

var (
	_ rule.Target = (*OutlineItem)(nil)
	_ rule.Target = OutlineBranchProblem{}
)

const (
	// maxOutlineItems bounds how many outline items are inspected in one traversal.
	maxOutlineItems = 10_000
	// maxOutlineDepth bounds nesting depth along First links in one traversal.
	maxOutlineDepth = 256
	// maxOutlineTitleBytes bounds cumulative raw Title string bytes decoded across
	// one traversal, charged per visited item including shared indirect Title strings.
	maxOutlineTitleBytes = 4 << 20
	// maxOutlineLangBytes bounds raw Catalog Lang string bytes decoded.
	maxOutlineLangBytes = 64 << 10

	// Outline-specific unknown reasons (kebab-case).
	WhyOutlineCycle                 = "outline-cycle"
	WhyOutlineAlias                 = "outline-alias"
	WhyOutlineMissingFirst          = "outline-missing-first"
	WhyOutlineLastMismatch          = "outline-last-mismatch"
	WhyOutlineDepthLimit            = "outline-depth-limit"
	WhyOutlineItemLimit             = "outline-item-limit"
	WhyOutlineTitleLimit            = "title-read-limit"
	WhyOutlineLangLimit             = "lang-read-limit"
	WhyOutlineLangEscape            = "lang-escape-in-lang"
	WhyOutlineTitleEscapeInvalid    = "title-language-escape-invalid"
	WhyOutlineTitleLangUnrecognized = "title-language-code-unrecognized"
)

// OutlineEntryState distinguishes an entry that is absent, null (or a
// proven-undefined indirect reference per ISO 32000-1, 7.3.10), present with
// its expected PDF object type, or unknown (wrong type, duplicate key,
// unresolved, unreadable, undecodable, or over budget).
type OutlineEntryState int

const (
	OutlineEntryUnknown OutlineEntryState = iota
	OutlineEntryAbsent
	OutlineEntryNull
	OutlineEntryPresent
)

// CatalogLangState describes the document catalog's Lang entry (ISO 32000-1,
// 14.9.2). Syntax and ISO 639 membership are not validated here.
type CatalogLangState int

const (
	CatalogLangUnknown CatalogLangState = iota
	CatalogLangAbsent
	CatalogLangNull
	CatalogLangEmpty
	CatalogLangBlank
	CatalogLangDeclared
)

// CatalogLang is the document catalog Lang fact read for outline language
// inheritance. Decoded text is not retained.
type CatalogLang struct {
	State     CatalogLangState
	Why       string
	ValueKind string

	ref *pdf.Ref
}

// OutlineTitle describes an outline item's Title entry (ISO 32000-1, Table 153
// and 7.9.2.2). Decoded text is not retained to bound memory and avoid leaking
// private document text.
type OutlineTitle struct {
	State     OutlineEntryState
	Why       string
	ValueKind string

	// Blank is true when State == OutlineEntryPresent and the decoded title has
	// no non-whitespace Unicode characters (empty or whitespace-only).
	Blank bool
	// EscapeCount is the number of valid UTF-16BE language escape sequences
	// (ISO 32000-1, 7.9.2.2) in the title.
	EscapeCount int
	// CoveredByInlineLang is true when State == OutlineEntryPresent, !Blank,
	// EscapeCount > 0, and no non-whitespace rune precedes the first language
	// escape sequence.
	CoveredByInlineLang bool
	// HasUnescapedPrefix is true when State == OutlineEntryPresent, !Blank,
	// EscapeCount > 0, and at least one non-whitespace rune precedes the first
	// language escape sequence.
	HasUnescapedPrefix bool
}

// OutlineItem is one visited outline item dictionary (ISO 32000-1, 12.3.3,
// Table 153). It implements rule.Target.
type OutlineItem struct {
	// Path is the 1-based hierarchical position in pre-order (e.g. "1", "1.2").
	Path string
	// Depth is the 1-based nesting depth (1 for top-level items).
	Depth int
	Title OutlineTitle

	ref       *pdf.Ref
	idContent string
	idN       int
	idMayMove bool
}

// OutlineBranchProblem records a local traversal failure on a First or Next
// link (cycle, alias, unreadable/missing/wrong-type/duplicate link, or depth
// limit). It implements rule.Target.
type OutlineBranchProblem struct {
	// ParentPath is "root" for the outline dictionary's First link, or the
	// 1-based item path for an outline item's First or Next link.
	ParentPath string
	// Link is "First" or "Next".
	Link       string
	Why        string
	ValueKind  string
	DepthLimit int

	ref *pdf.Ref
}

// Outline holds the catalog Lang default and the document outline items
// reachable via First/Next traversal (ISO 32000-1, 12.3.3 and 14.9.2).
type Outline struct {
	// CatalogUnknown is true when the document catalog itself could not be read
	// as a dictionary.
	CatalogUnknown bool
	// State is the state of the Catalog Outlines entry.
	State     OutlineEntryState
	Why       string
	ValueKind string

	// Lang is the Catalog Lang entry read for bookmark language inheritance.
	Lang CatalogLang

	// Items lists visited outline items in pre-order, respecting closed subtrees
	// (Count <= 0) and sibling order, up to the item traversal bound.
	Items []*OutlineItem
	// BranchProblems lists local branch traversal problems encountered.
	BranchProblems []OutlineBranchProblem
	// ItemsTruncated is true when traversal hit the item count bound.
	ItemsTruncated bool
	// ItemLimit is the bound applied when ItemsTruncated is true.
	ItemLimit int

	catalogRef  *pdf.Ref
	outlinesRef *pdf.Ref
}

type outlineLimits struct {
	maxItems      int
	maxDepth      int
	maxTitleBytes int
	maxLangBytes  int
}

func defaultOutlineLimits() outlineLimits {
	return outlineLimits{
		maxItems:      maxOutlineItems,
		maxDepth:      maxOutlineDepth,
		maxTitleBytes: maxOutlineTitleBytes,
		maxLangBytes:  maxOutlineLangBytes,
	}
}

// Outline reads the document catalog's Outlines hierarchy and catalog Lang
// entry without walking the structure tree or pages. The only error is a
// context cancellation or deadline.
func (d *Document) Outline(ctx context.Context) (*Outline, error) {
	return readOutline(ctx, d, defaultOutlineLimits())
}

func readOutline(ctx context.Context, d *Document, lim outlineLimits) (*Outline, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if d == nil || d.PDF == nil || d.PDF.CatalogRef == nil {
		return &Outline{CatalogUnknown: true, State: OutlineEntryUnknown, Why: WhyMissing}, nil
	}
	src := &source{ctx: ctx, doc: d.PDF}
	catalog, reason := src.resolve(reference(*d.PDF.CatalogRef))
	if err := src.stopped(); err != nil {
		return nil, err
	}
	if reason != "" || catalog.Kind != "dictionary" {
		out := &Outline{
			CatalogUnknown: true,
			State:          OutlineEntryUnknown,
			Why:            reason,
			catalogRef:     cloneRef(catalog.ref),
		}
		if reason == "" {
			if catalog.Kind == "" {
				out.Why = WhyMissing
			} else {
				out.Why, out.ValueKind = WhyWrongType, catalog.Kind
			}
		}
		return out, nil
	}

	catalogRef := cloneRef(catalog.ref)
	catDict := src.newDict(catalog)

	outlinesEntry := lookupOutlineEntry(src, catDict, "Outlines", "dictionary")
	if err := src.stopped(); err != nil {
		return nil, err
	}
	if outlinesEntry.state != OutlineEntryPresent {
		return &Outline{
			State:       outlinesEntry.state,
			Why:         outlinesEntry.why,
			ValueKind:   outlinesEntry.valueKind,
			catalogRef:  catalogRef,
			outlinesRef: outlinesEntry.ref,
		}, nil
	}

	out := &Outline{
		State:       OutlineEntryPresent,
		catalogRef:  catalogRef,
		outlinesRef: outlinesEntry.ref,
	}

	// Look up the root's First link before reading Lang so an empty outline list
	// does no unnecessary work, while still checking Last and Count for
	// affirmative evidence of unvisited top-level items (ISO 32000-1, Table 152).
	outlinesDict := src.newDict(outlinesEntry.val)
	rootContainerRef := firstNonNilRef(outlinesEntry.ref, catalogRef)
	firstEntry := lookupOutlineEntry(src, outlinesDict, "First", "dictionary")
	if err := src.stopped(); err != nil {
		return nil, err
	}
	switch firstEntry.state {
	case OutlineEntryAbsent, OutlineEntryNull:
		prob, err := checkAbsentFirstEvidence(src, outlinesDict, "root", rootContainerRef)
		if err != nil {
			return nil, err
		}
		if prob != nil {
			out.BranchProblems = append(out.BranchProblems, *prob)
		}
		return out, nil
	case OutlineEntryUnknown:
		out.BranchProblems = append(out.BranchProblems, OutlineBranchProblem{
			ParentPath: "root",
			Link:       "First",
			Why:        firstEntry.why,
			ValueKind:  firstEntry.valueKind,
			ref:        firstNonNilRef(firstEntry.ref, outlinesEntry.ref, catalogRef),
		})
		return out, nil
	}

	visited := map[pdf.Ref]int{}
	onStack := map[pdf.Ref]bool{}
	nextOrdinal := 0
	if outlinesEntry.ref != nil {
		// Ordinal 0 marks the root Outlines container itself, never a visited item.
		visited[*outlinesEntry.ref] = 0
		onStack[*outlinesEntry.ref] = true
	}
	if firstEntry.ref != nil && onStack[*firstEntry.ref] {
		out.BranchProblems = append(out.BranchProblems, OutlineBranchProblem{
			ParentPath: "root",
			Link:       "First",
			Why:        WhyOutlineCycle,
			ref:        cloneRef(firstEntry.ref),
		})
		return out, nil
	}

	lang, err := readOutlineCatalogLang(src, catDict, lim.maxLangBytes)
	if err != nil {
		return nil, err
	}
	out.Lang = lang

	type frame struct {
		val           value
		item          *OutlineItem
		path          string
		parentPath    string
		siblingIdx    int
		depth         int
		startOrdinal  int
		childDone     bool
		levelRefs     []pdf.Ref
		containerDict dict
		containerPath string
		containerRef  *pdf.Ref
	}

	popFrame := func(stack []frame) []frame {
		top := &stack[len(stack)-1]
		for _, r := range top.levelRefs {
			delete(onStack, r)
		}
		return stack[:len(stack)-1]
	}

	titleBudget := lim.maxTitleBytes
	stack := []frame{{
		val:           firstEntry.val,
		siblingIdx:    1,
		depth:         1,
		startOrdinal:  0,
		containerDict: outlinesDict,
		containerPath: "root",
		containerRef:  rootContainerRef,
	}}

walk:
	for len(stack) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		top := &stack[len(stack)-1]

		if top.item == nil {
			if lim.maxItems >= 0 && len(out.Items) >= lim.maxItems {
				out.ItemsTruncated = true
				out.ItemLimit = lim.maxItems
				break walk
			}
			nextOrdinal++
			if top.val.ref != nil {
				ref := *top.val.ref
				visited[ref] = nextOrdinal
				onStack[ref] = true
				top.levelRefs = append(top.levelRefs, ref)
			}
			if top.parentPath == "" {
				top.path = strconv.Itoa(top.siblingIdx)
			} else {
				top.path = top.parentPath + "." + strconv.Itoa(top.siblingIdx)
			}
			item, err := readOutlineItem(src, top.val, top.path, top.depth, &titleBudget)
			if err != nil {
				return nil, err
			}
			top.item = item
			out.Items = append(out.Items, item)
		}

		itemDict := src.newDict(top.val)
		if !top.childDone {
			top.childDone = true
			child := lookupOutlineEntry(src, itemDict, "First", "dictionary")
			if err := src.stopped(); err != nil {
				return nil, err
			}
			switch child.state {
			case OutlineEntryAbsent, OutlineEntryNull:
				// No First child: check Last and nonzero Count (including negative
				// Count on closed items) for affirmative evidence of unvisited children.
				prob, err := checkAbsentFirstEvidence(src, itemDict, top.path, firstNonNilRef(top.val.ref, outlinesEntry.ref))
				if err != nil {
					return nil, err
				}
				if prob != nil {
					out.BranchProblems = append(out.BranchProblems, *prob)
				}
			case OutlineEntryUnknown:
				out.BranchProblems = append(out.BranchProblems, OutlineBranchProblem{
					ParentPath: top.path,
					Link:       "First",
					Why:        child.why,
					ValueKind:  child.valueKind,
					ref:        firstNonNilRef(child.ref, top.val.ref, outlinesEntry.ref),
				})
			case OutlineEntryPresent:
				if child.ref != nil {
					if onStack[*child.ref] {
						out.BranchProblems = append(out.BranchProblems, OutlineBranchProblem{
							ParentPath: top.path,
							Link:       "First",
							Why:        WhyOutlineCycle,
							ref:        cloneRef(child.ref),
						})
						continue
					}
					if _, seen := visited[*child.ref]; seen {
						out.BranchProblems = append(out.BranchProblems, OutlineBranchProblem{
							ParentPath: top.path,
							Link:       "First",
							Why:        WhyOutlineAlias,
							ref:        cloneRef(child.ref),
						})
						continue
					}
				}
				if lim.maxDepth > 0 && top.depth >= lim.maxDepth {
					out.BranchProblems = append(out.BranchProblems, OutlineBranchProblem{
						ParentPath: top.path,
						Link:       "First",
						Why:        WhyOutlineDepthLimit,
						DepthLimit: lim.maxDepth,
						ref:        firstNonNilRef(child.ref, top.val.ref, outlinesEntry.ref),
					})
					continue
				}
				if lim.maxItems >= 0 && len(out.Items) >= lim.maxItems {
					out.ItemsTruncated = true
					out.ItemLimit = lim.maxItems
					break walk
				}
				stack = append(stack, frame{
					val:           child.val,
					parentPath:    top.path,
					siblingIdx:    1,
					depth:         top.depth + 1,
					startOrdinal:  nextOrdinal,
					containerDict: itemDict,
					containerPath: top.path,
					containerRef:  firstNonNilRef(top.val.ref, outlinesEntry.ref),
				})
				continue
			}
		}

		next := lookupOutlineEntry(src, itemDict, "Next", "dictionary")
		if err := src.stopped(); err != nil {
			return nil, err
		}
		switch next.state {
		case OutlineEntryAbsent, OutlineEntryNull:
			// Normal end of this sibling list: check container's Last against this
			// container's visited subtree without double-counting broken Next chains.
			prob, err := checkLastMatchesTerminal(src, top.containerDict, top.containerPath, top.containerRef, top.val.ref, visited, top.startOrdinal)
			if err != nil {
				return nil, err
			}
			if prob != nil {
				out.BranchProblems = append(out.BranchProblems, *prob)
			}
			stack = popFrame(stack)
		case OutlineEntryUnknown:
			out.BranchProblems = append(out.BranchProblems, OutlineBranchProblem{
				ParentPath: top.path,
				Link:       "Next",
				Why:        next.why,
				ValueKind:  next.valueKind,
				ref:        firstNonNilRef(next.ref, top.val.ref, outlinesEntry.ref),
			})
			stack = popFrame(stack)
		case OutlineEntryPresent:
			if next.ref != nil {
				if onStack[*next.ref] {
					out.BranchProblems = append(out.BranchProblems, OutlineBranchProblem{
						ParentPath: top.path,
						Link:       "Next",
						Why:        WhyOutlineCycle,
						ref:        cloneRef(next.ref),
					})
					stack = popFrame(stack)
					continue
				}
				if _, seen := visited[*next.ref]; seen {
					out.BranchProblems = append(out.BranchProblems, OutlineBranchProblem{
						ParentPath: top.path,
						Link:       "Next",
						Why:        WhyOutlineAlias,
						ref:        cloneRef(next.ref),
					})
					stack = popFrame(stack)
					continue
				}
			}
			if lim.maxItems >= 0 && len(out.Items) >= lim.maxItems {
				out.ItemsTruncated = true
				out.ItemLimit = lim.maxItems
				break walk
			}
			// Advance the sibling chain in place so flat sibling lists never grow the stack.
			top.val = next.val
			top.item = nil
			top.siblingIdx++
			top.childDone = false
		}
	}

	hiddenItems := out.ItemsTruncated || len(out.BranchProblems) > 0
	if err := assignOutlineItemIdentities(ctx, out.Items, hiddenItems); err != nil {
		return nil, err
	}
	return out, nil
}

type outlineEntry struct {
	state     OutlineEntryState
	val       value
	why       string
	valueKind string
	ref       *pdf.Ref
}

func lookupOutlineEntry(src *source, d dict, key, wantKind string) outlineEntry {
	if d.duplicates[key] {
		return outlineEntry{state: OutlineEntryUnknown, why: WhyDuplicateKey}
	}
	raw, exists := d.entries[key]
	if !exists || raw.Kind == "" {
		return outlineEntry{state: OutlineEntryAbsent}
	}
	v, why := src.resolve(raw)
	ref := cloneRef(v.ref)
	if why != "" {
		return outlineEntry{state: OutlineEntryUnknown, why: why, ref: ref}
	}
	if v.Kind == "" {
		return outlineEntry{state: OutlineEntryNull, ref: ref}
	}
	if wantKind != "" && v.Kind != wantKind {
		return outlineEntry{state: OutlineEntryUnknown, why: WhyWrongType, valueKind: v.Kind, ref: ref}
	}
	return outlineEntry{state: OutlineEntryPresent, val: v, valueKind: v.Kind, ref: ref}
}

func readOutlineCatalogLang(src *source, catDict dict, maxLangBytes int) (CatalogLang, error) {
	entry := lookupOutlineEntry(src, catDict, "Lang", "string")
	if err := src.stopped(); err != nil {
		return CatalogLang{}, err
	}
	switch entry.state {
	case OutlineEntryAbsent:
		return CatalogLang{State: CatalogLangAbsent}, nil
	case OutlineEntryNull:
		return CatalogLang{State: CatalogLangNull, ref: entry.ref}, nil
	case OutlineEntryUnknown:
		return CatalogLang{State: CatalogLangUnknown, Why: entry.why, ValueKind: entry.valueKind, ref: entry.ref}, nil
	}
	raw := entry.val.Bytes
	if maxLangBytes >= 0 && len(raw) > maxLangBytes {
		return CatalogLang{State: CatalogLangUnknown, Why: WhyOutlineLangLimit, ref: entry.ref}, nil
	}
	decoded := decodeOutlineTextString(raw)
	switch {
	case decoded.invalidEscape || decoded.badText:
		return CatalogLang{State: CatalogLangUnknown, Why: WhyBadText, ref: entry.ref}, nil
	case decoded.unrecognizedLang || decoded.escapeCount > 0:
		// ISO 32000-1 does not establish whether Catalog /Lang itself may carry an
		// inline language escape sequence, so leave it undecided.
		return CatalogLang{State: CatalogLangUnknown, Why: WhyOutlineLangEscape, ref: entry.ref}, nil
	case decoded.text == "":
		return CatalogLang{State: CatalogLangEmpty, ref: entry.ref}, nil
	case isAllOutlineWhiteSpace(decoded.text):
		return CatalogLang{State: CatalogLangBlank, ref: entry.ref}, nil
	default:
		return CatalogLang{State: CatalogLangDeclared, ref: entry.ref}, nil
	}
}

// checkAbsentFirstEvidence checks Last and Count in a container dictionary
// whose First entry is absent or null (ISO 32000-1, Tables 152 and 153).
// Absent, null/proven-undefined, or zero Count give no evidence of unvisited
// items.
func checkAbsentFirstEvidence(src *source, d dict, parentPath string, containerRef *pdf.Ref) (*OutlineBranchProblem, error) {
	last := lookupOutlineEntry(src, d, "Last", "dictionary")
	if err := src.stopped(); err != nil {
		return nil, err
	}
	switch last.state {
	case OutlineEntryPresent:
		return &OutlineBranchProblem{
			ParentPath: parentPath,
			Link:       "First",
			Why:        WhyOutlineMissingFirst,
			ref:        firstNonNilRef(last.ref, containerRef),
		}, nil
	case OutlineEntryUnknown:
		return &OutlineBranchProblem{
			ParentPath: parentPath,
			Link:       "Last",
			Why:        last.why,
			ValueKind:  last.valueKind,
			ref:        firstNonNilRef(last.ref, containerRef),
		}, nil
	}

	count := lookupOutlineEntry(src, d, "Count", "integer")
	if err := src.stopped(); err != nil {
		return nil, err
	}
	switch count.state {
	case OutlineEntryPresent:
		if count.val.Integer != nil && *count.val.Integer != 0 {
			return &OutlineBranchProblem{
				ParentPath: parentPath,
				Link:       "First",
				Why:        WhyOutlineMissingFirst,
				ref:        cloneRef(containerRef),
			}, nil
		}
	case OutlineEntryUnknown:
		return &OutlineBranchProblem{
			ParentPath: parentPath,
			Link:       "Count",
			Why:        count.why,
			ValueKind:  count.valueKind,
			ref:        firstNonNilRef(count.ref, containerRef),
		}, nil
	}
	return nil, nil
}

// checkLastMatchesTerminal verifies that a container's Last entry, when
// present, refers to an indirect outline item already traversed within this
// container's proper First/Next subtree (either the final immediate sibling or
// an already-visited descendant or earlier sibling of this container). Absent
// or null-equivalent Last is not penalized when a forward list is established.
// References to the outline root, the container itself, an ancestor, another
// branch, an unvisited item, or a direct dictionary remain undecided.
func checkLastMatchesTerminal(src *source, containerDict dict, containerPath string, containerRef, terminalRef *pdf.Ref, visited map[pdf.Ref]int, startOrdinal int) (*OutlineBranchProblem, error) {
	last := lookupOutlineEntry(src, containerDict, "Last", "dictionary")
	if err := src.stopped(); err != nil {
		return nil, err
	}
	switch last.state {
	case OutlineEntryAbsent, OutlineEntryNull:
		return nil, nil
	case OutlineEntryUnknown:
		return &OutlineBranchProblem{
			ParentPath: containerPath,
			Link:       "Last",
			Why:        last.why,
			ValueKind:  last.valueKind,
			ref:        firstNonNilRef(last.ref, containerRef),
		}, nil
	case OutlineEntryPresent:
		if last.ref != nil {
			if terminalRef != nil && *last.ref == *terminalRef {
				return nil, nil
			}
			if ord, seen := visited[*last.ref]; seen && ord > startOrdinal {
				return nil, nil
			}
		}
		return &OutlineBranchProblem{
			ParentPath: containerPath,
			Link:       "Last",
			Why:        WhyOutlineLastMismatch,
			ref:        firstNonNilRef(last.ref, terminalRef, containerRef),
		}, nil
	}
	return nil, nil
}

func readOutlineItem(src *source, v value, path string, depth int, titleBudget *int) (*OutlineItem, error) {
	item := &OutlineItem{
		Path:      path,
		Depth:     depth,
		ref:       cloneRef(v.ref),
		idContent: "item",
	}
	d := src.newDict(v)
	titleEntry := lookupOutlineEntry(src, d, "Title", "string")
	if err := src.stopped(); err != nil {
		return nil, err
	}
	item.Title = OutlineTitle{
		State:     titleEntry.state,
		Why:       titleEntry.why,
		ValueKind: titleEntry.valueKind,
	}
	if titleEntry.state != OutlineEntryPresent {
		return item, nil
	}

	raw := titleEntry.val.Bytes
	if *titleBudget >= 0 && len(raw) > *titleBudget {
		item.Title = OutlineTitle{State: OutlineEntryUnknown, Why: WhyOutlineTitleLimit}
		return item, nil
	}
	if *titleBudget >= 0 {
		*titleBudget -= len(raw)
	}

	decoded := decodeOutlineTextString(raw)
	switch {
	case decoded.invalidEscape:
		item.Title = OutlineTitle{State: OutlineEntryUnknown, Why: WhyOutlineTitleEscapeInvalid}
		return item, nil
	case decoded.badText:
		item.Title = OutlineTitle{State: OutlineEntryUnknown, Why: WhyBadText}
		return item, nil
	case decoded.unrecognizedLang:
		item.Title = OutlineTitle{State: OutlineEntryUnknown, Why: WhyOutlineTitleLangUnrecognized}
		return item, nil
	}

	nonSpace := false
	nonSpaceBeforeEscape := false
	runeIdx := 0
	for _, r := range decoded.text {
		if !isOutlineWhiteSpace(r) {
			nonSpace = true
			if decoded.escapeCount > 0 && runeIdx < decoded.firstEscapeOffset {
				nonSpaceBeforeEscape = true
			}
		}
		runeIdx++
	}
	item.Title.Blank = !nonSpace
	item.Title.EscapeCount = decoded.escapeCount
	if nonSpace && decoded.escapeCount > 0 {
		if nonSpaceBeforeEscape {
			item.Title.HasUnescapedPrefix = true
		} else {
			item.Title.CoveredByInlineLang = true
		}
	}
	if decoded.text != "" {
		sum := sha256.Sum256([]byte(decoded.text))
		item.idContent = "title:" + hex.EncodeToString(sum[:16])
	}
	return item, nil
}

type decodedOutlineText struct {
	text              string
	escapeCount       int
	firstEscapeOffset int
	invalidEscape     bool
	unrecognizedLang  bool
	badText           bool
}

// decodeOutlineTextString decodes a PDF 1.7 text string per ISO 14289-1:2014 6.2
// and ISO 32000-1:2008 7.9.2.2: UTF-16BE with a leading FE FF byte-order mark
// (including inline U+001B language escape sequences) or PDFDocEncoding per
// Table D.2. Unlike PDF 2.0, EF BB BF is not a UTF-8 BOM here.
func decodeOutlineTextString(raw []byte) decodedOutlineText {
	if bytes.HasPrefix(raw, []byte{0xfe, 0xff}) {
		return decodeOutlineUTF16BE(raw)
	}
	runes := make([]rune, 0, len(raw))
	for _, ch := range raw {
		r, ok := pdf.PDFDocRune(ch)
		if !ok {
			return decodedOutlineText{badText: true}
		}
		runes = append(runes, r)
	}
	return decodedOutlineText{text: string(runes), firstEscapeOffset: -1}
}

func decodeOutlineUTF16BE(raw []byte) decodedOutlineText {
	runes := make([]rune, 0, (len(raw)-2)/2)
	escapeCount := 0
	firstEscapeOffset := -1
	unrecognizedLang := false
	pos := 2
	for pos < len(raw) {
		if len(raw)-pos < 2 {
			return decodedOutlineText{badText: true}
		}
		u := binary.BigEndian.Uint16(raw[pos:])
		pos += 2
		if u == 0x001b {
			// ISO 32000-1 7.9.2.2: U+001B, 2-byte ASCII ISO 639 code, optional
			// 2-byte ASCII ISO 3166 country code, closing U+001B.
			end := pos
			for end < len(raw) && isOutlineASCIILetter(raw[end]) && end-pos < 5 {
				end++
			}
			n := end - pos
			if (n != 2 && n != 4) || !bytes.HasPrefix(raw[end:], []byte{0x00, 0x1b}) {
				return decodedOutlineText{invalidEscape: true}
			}
			langCode := string(raw[pos : pos+2])
			countryCode := ""
			if n == 4 {
				countryCode = string(raw[pos+2 : end])
			}
			if !validOutlineInlineLang(langCode) || (countryCode != "" && !validOutlineInlineCountry(countryCode)) {
				unrecognizedLang = true
			}
			if firstEscapeOffset < 0 {
				firstEscapeOffset = len(runes)
			}
			escapeCount++
			pos = end + 2
			continue
		}
		if u >= 0xdc00 && u <= 0xdfff {
			return decodedOutlineText{badText: true}
		}
		if u >= 0xd800 && u <= 0xdbff {
			if len(raw)-pos < 2 {
				return decodedOutlineText{badText: true}
			}
			low := binary.BigEndian.Uint16(raw[pos:])
			if low < 0xdc00 || low > 0xdfff {
				return decodedOutlineText{badText: true}
			}
			runes = append(runes, utf16.DecodeRune(rune(u), rune(low)))
			pos += 2
			continue
		}
		runes = append(runes, rune(u))
	}
	if unrecognizedLang {
		return decodedOutlineText{unrecognizedLang: true}
	}
	return decodedOutlineText{
		text:              string(runes),
		escapeCount:       escapeCount,
		firstEscapeOffset: firstEscapeOffset,
	}
}

// validOutlineInlineLang reports whether code is a verifiable current 2-letter
// ISO 639-1 language code using golang.org/x/text/language (case-insensitive).
// Historical codes that DeprecatedBase leaves unmapped (bh, sh) are left
// undecided rather than treated as proven declarations.
func validOutlineInlineLang(code string) bool {
	lower := strings.ToLower(code)
	switch lower {
	case "bh", "sh":
		return false
	}
	if _, err := language.ParseBase(lower); err != nil {
		return false
	}
	tag, err := language.DeprecatedBase.Parse(lower)
	if err != nil {
		return false
	}
	base, _ := tag.Base()
	return base.String() == lower
}

// validOutlineInlineCountry reports whether code is a verifiable assigned
// 2-letter ISO 3166-1 country code using golang.org/x/text/language
// (case-insensitive). Exceptionally reserved or formerly assigned CLDR codes
// that x/text keeps self-canonical with non-ZZZ ISO3 are left undecided rather
// than treated as proven ISO 3166-1 country assignments.
func validOutlineInlineCountry(code string) bool {
	upper := strings.ToUpper(code)
	switch upper {
	case "AC", "AN", "CP", "CS", "DG", "FQ", "NT", "PC", "SU", "TA", "YU":
		return false
	}
	region, err := language.ParseRegion(upper)
	if err != nil {
		return false
	}
	return !region.IsPrivateUse() && region.IsCountry() && !region.IsGroup() &&
		region.Canonicalize() == region && region.ISO3() != "ZZZ"
}

func isOutlineASCIILetter(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

// isOutlineWhiteSpace matches the 25 Unicode whitespace code points
// (SpaceSeparator, LineSeparator, ParagraphSeparator, TAB, LF, VT, FF, CR, NEL).
func isOutlineWhiteSpace(r rune) bool {
	switch r {
	case '\u0009', '\u000a', '\u000b', '\u000c', '\u000d', '\u0020',
		'\u0085', '\u00a0', '\u1680',
		'\u2000', '\u2001', '\u2002', '\u2003', '\u2004', '\u2005',
		'\u2006', '\u2007', '\u2008', '\u2009', '\u200a',
		'\u2028', '\u2029', '\u202f', '\u205f', '\u3000':
		return true
	}
	return false
}

func isAllOutlineWhiteSpace(s string) bool {
	for _, r := range s {
		if !isOutlineWhiteSpace(r) {
			return false
		}
	}
	return true
}

func assignOutlineItemIdentities(ctx context.Context, items []*OutlineItem, hiddenItems bool) error {
	counts := make(map[string]int, len(items))
	anyTitleUnknown := hiddenItems
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return err
		}
		counts[item.idContent]++
		if item.Title.State == OutlineEntryUnknown && item.Title.Why != WhyWrongType {
			anyTitleUnknown = true
		}
	}
	seen := make(map[string]int, len(items))
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return err
		}
		seen[item.idContent]++
		item.idN = seen[item.idContent]
		item.idMayMove = item.idContent == "item" || counts[item.idContent] > 1 || anyTitleUnknown
	}
	return nil
}

// Locate identifies one outline item at the document level without relying on
// object numbers for its finding ID.
func (i *OutlineItem) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	if err := ctx.Err(); err != nil {
		return rule.Location{}, rule.Identity{}, err
	}
	content := i.idContent
	if content == "" {
		content = "item"
	}
	return rule.Location{
			On:     rule.OnDocument,
			Object: outlineObjectName(i.ref),
		}, rule.Identity{
			Type:    "outline-item",
			Content: content,
			N:       max(i.idN, 1),
			MayMove: i.idMayMove,
		}, nil
}

// Locate identifies a local outline branch traversal problem at the document level.
func (p OutlineBranchProblem) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	if err := ctx.Err(); err != nil {
		return rule.Location{}, rule.Identity{}, err
	}
	return rule.Location{
			On:     rule.OnDocument,
			Object: outlineObjectName(p.ref),
		}, rule.Identity{
			Type:    "outline-branch",
			Content: p.ParentPath + ":" + p.Link,
			N:       1,
			MayMove: true,
		}, nil
}

// RootTarget returns a document-level target for Catalog or Outlines root findings.
func (o *Outline) RootTarget() rule.Target {
	if o.CatalogUnknown {
		return outlineContainerTarget{
			ref:      o.catalogRef,
			identity: rule.Identity{Type: string(rule.OnDocument), N: 1},
		}
	}
	return outlineContainerTarget{
		ref:      firstNonNilRef(o.outlinesRef, o.catalogRef),
		identity: rule.Identity{Type: "outline-root", Content: "outlines", N: 1},
	}
}

// LangTarget returns a document-level target for Catalog Lang uncertainty findings.
func (o *Outline) LangTarget() rule.Target {
	return outlineContainerTarget{
		ref:      firstNonNilRef(o.Lang.ref, o.catalogRef),
		identity: rule.Identity{Type: "catalog-lang", Content: "lang", N: 1},
	}
}

// ItemsLimitTarget returns a document-level target when outline traversal hit
// the item count limit.
func (o *Outline) ItemsLimitTarget() rule.Target {
	return outlineContainerTarget{
		ref:      firstNonNilRef(o.outlinesRef, o.catalogRef),
		identity: rule.Identity{Type: "outline-root", Content: "items-limit", N: 1, MayMove: true},
	}
}

type outlineContainerTarget struct {
	ref      *pdf.Ref
	identity rule.Identity
}

func (t outlineContainerTarget) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	if err := ctx.Err(); err != nil {
		return rule.Location{}, rule.Identity{}, err
	}
	return rule.Location{On: rule.OnDocument, Object: outlineObjectName(t.ref)}, t.identity, nil
}

func outlineObjectName(ref *pdf.Ref) string {
	if ref != nil && ref.Object > 0 && ref.Generation >= 0 && ref.Generation <= maxGeneration {
		return objectName(*ref)
	}
	return ""
}

func firstNonNilRef(refs ...*pdf.Ref) *pdf.Ref {
	for _, ref := range refs {
		if ref != nil {
			return ref
		}
	}
	return nil
}

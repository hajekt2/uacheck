package pdf

import (
	"sync"
	"time"
)

// Limits bounds one in-memory parse. Timeout is cooperative, not an OS watchdog
// or an RSS limit. Callers handling hostile batches still need process isolation.
type Limits struct {
	Timeout time.Duration
	Bytes   int64
	Pages   int
	Nodes   int
	// Objects bounds the cross-reference object and entry count of a document.
	// When zero, Nodes is used.
	Objects int
	Depth   int
}

func (l Limits) maxObjects() int {
	if l.Objects > 0 {
		return l.Objects
	}
	return l.Nodes
}

// DefaultLimits serves large but ordinary files. Pages is a measured value: a file
// of 10,000 pages with little text is checked in about 13 s. With much text on each
// page, a file of more than about 5,000 can reach the time limit of a check, 60 s.
// Every page costs about as much memory as its objects do. Objects limits a file
// to 300,000 cross-reference objects so large tagged documents (120,000+ structure
// elements) are checked cleanly within worker memory caps while Nodes keeps
// per-walk budgets bounded.
func DefaultLimits() Limits {
	return Limits{Timeout: 30 * time.Second, Bytes: 64 << 20, Pages: 10000, Nodes: 100000, Objects: 300000, Depth: 64}
}

// Ref identifies an object in this document only. It is not a cross-parser ID.
type Ref struct {
	Object     int `json:"object"`
	Generation int `json:"generation"`
}

type Page struct {
	Index     int `json:"index"`
	ObjectRef Ref `json:"object_ref"`
}

// ObjectSource describes the parser-selected xref entry, not a complete revision
// history. Free entries and compressed-object positions remain distinguishable.
type ObjectSource struct {
	Object      int    `json:"object"`
	Generation  *int   `json:"generation"`
	Offset      *int64 `json:"offset"`
	Free        bool   `json:"free"`
	Stream      *int   `json:"object_stream"`
	StreamIndex *int   `json:"object_stream_index"`
}

// Replacement records syntax the fork replaced. No validation severity or
// applicability is assigned to the affected slot.
type Replacement struct {
	Object  int      `json:"object"`
	Offset  int64    `json:"offset"`
	Path    []string `json:"path"`
	Kind    string   `json:"kind"`
	Trailer bool     `json:"consulted_trailer"`
}

type SaturatedSource struct {
	Object int   `json:"object"`
	Offset int64 `json:"offset"`
}

type Provenance struct {
	Replacements         []Replacement     `json:"replacements"`
	Saturated            []SaturatedSource `json:"saturated"`
	SaturatedTrailerKeys []string          `json:"saturated_trailer_keys"`
	// The retained fork records selected versions and consulted keys, not all
	// recovery operations or effective-trailer/revision lineage.
	RevisionLineageKnown  bool   `json:"revision_lineage_known"`
	RevisionLineageReason string `json:"revision_lineage_reason"`
}

// Document is a read-only syntax/source snapshot, not an accessibility model.
// It has no resolved roles, inherited languages or occurrence applicability.
// ObjectBytes returns owned copies; do not use one document concurrently.
type Document struct {
	CatalogRef         *Ref            `json:"catalog_ref"`
	InfoRef            *Ref            `json:"info_ref"`
	EncryptRef         *Ref            `json:"encrypt_ref"`
	Pages              []Page          `json:"pages"`
	Objects            []ObjectSource  `json:"objects"`
	Provenance         Provenance      `json:"provenance"`
	Facts              EffectiveFacts  `json:"facts"`
	Structure          *StructureFacts `json:"structure,omitempty"`
	structureSyntax    *StructureFacts
	contentReads       map[contentReadKey]*ContentFacts
	Content            *ContentFacts       `json:"content,omitempty"`
	ContentObservation *ContentObservation `json:"content_observation,omitempty"`
	Navigation         *NavigationFacts    `json:"navigation,omitempty"`
	reader             *walker
	// pageTreeRefs holds the references the bounded page-tree walk and the trailer
	// /Root read through the parser instead of through the syntax readers.
	pageTreeRefs     []Ref
	trailerInfo      *objectRawNode
	trailerInfoKnown bool
	trailers         []objectRawNode

	// These cache pointers are initialized by Read and shared by Document copies.
	syntaxCache             *syntaxObjectCache
	objectStreamPrologCache *objectStreamPrologCache
	decoded                 *decodedStreams
	content                 *keptContent
	sources                 map[int]ObjectSource // the Objects by their number, for readSources
	// refusedStreams has the largest byte limit at which a stream could not be
	// decoded, so that a stream used in many places is not tried in each of them.
	// refusedLimitStreams records those refusals caused by a byte limit.
	// They live as long as the document; only a successful VerifyNoRepair empties them.
	refusedStreams      map[Ref]int64
	refusedLimitStreams map[Ref]int64

	// PageCountMismatch is set when a node of the page tree has no Kids, or its Count
	// is not the number of pages read below it. Pages may then be missing.
	PageCountMismatch bool `json:"-"`
	// PageNodes are the /Pages nodes of the page tree, for a consumer that needs their
	// entries as written: the parser keeps only one of two equal keys.
	PageNodes []Ref `json:"-"`
}

// syntaxObjectCache holds each parsed value and deterministic parse error. Callers
// share its stored storage and must not edit a value they receive (see SyntaxObject).
type syntaxObjectCache struct {
	mu     sync.Mutex
	values map[Ref]syntaxCacheEntry
	// largeSpent is the part of maxLargeSyntaxWork this document has used.
	largeSpent int
	// graphSpent is the part of maxGraphSyntaxWork this document has used.
	graphSpent int
}

type syntaxCacheEntry struct {
	value SyntaxValue
	err   error
	// cost is what a graph reader pays for the value. It is known only when verified is
	// set: the identity of the object is proven and it was read without an error.
	cost     readCost
	verified bool
}

// objectStreamPrologCache avoids decoding the same object-stream header repeatedly.
type objectStreamPrologCache struct {
	mu     sync.Mutex
	values map[int][]byte
	slots  map[int][]prologSlot
}

// prologSlot is an entry in the prolog of an object stream.
type prologSlot struct {
	object int      // or -1 when it is no number
	cost   readCost // of reading the prolog up to and with it
}

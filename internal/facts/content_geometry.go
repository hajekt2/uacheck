package facts

import (
	"cmp"
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/unicode/norm"

	"ua1.dev/uacheck/internal/pdf"
)

const (
	// maxGeoSteps bounds total content-reader and operator-scanner work for one
	// document's geometry projection.
	maxGeoSteps = 64 << 20
	// maxGeoText bounds total decoded characters retained across one document.
	maxGeoText = 16 << 20
	// maxGeoItemsPerPage bounds painted items kept on a single page.
	maxGeoItemsPerPage = 200_000
	// maxGeoSequencesPerPage bounds marked-content sequences kept on a single page.
	maxGeoSequencesPerPage = 100_000
	// maxGeoFormDepth bounds nested Form XObject recursion depth.
	maxGeoFormDepth = 32
	// maxGeoWideWidths bounds CIDFont /W range expansion per font.
	maxGeoWideWidths = 4 * 65_536
	// maxGeoParentNodes bounds ParentTree nodes and entries visited.
	maxGeoParentNodes = 500_000
	// maxGeoParentHops bounds /P ancestor hops when resolving owning elements.
	maxGeoParentHops = 256
	// maxGeoPageAncestors bounds /Parent hops when inheriting page attributes.
	maxGeoPageAncestors = 64
	// bodyMarginFraction is the top and bottom page-height fraction reserved for
	// running headers and footers when checking artifacted body text. It is uacheck's own
	// quality heuristic, not a value from a standard.
	bodyMarginFraction = 0.15
)

// Content geometry uncertainty reasons (kebab-case).
// WhyPageTreeIncomplete is declared in content_marking.go.
const (
	WhyPageMissing          = "page-missing"
	WhyPageBoxMissing       = "page-box-missing"
	WhyPageBoxInvalid       = "page-box-invalid"
	WhyPageContentUnread    = "page-content-unreadable"
	WhyPageContentLimit     = "page-content-limit"
	WhyFormRecursion        = "form-xobject-cycle"
	WhyFormDepthLimit       = "form-depth-limit"
	WhyFontMetricsMissing   = "font-metrics-unavailable"
	WhyVerticalWriting      = "vertical-writing-unsupported"
	WhyTextBoxInvalid       = "text-box-invalid"
	WhyPathBoxInvalid       = "path-box-invalid"
	WhyImageBoxInvalid      = "image-box-invalid"
	WhyParentTreeUnreadable = "parent-tree-unreadable"
	WhyOwnerCycle           = "owner-parent-cycle"
	WhyOwnerUnreadable      = "owner-unreadable"
	WhyLayoutBBoxInvalid    = "layout-bbox-invalid"
)

// Rect is an axis-aligned rectangle in PDF user space with X0 <= X1 and Y0 <= Y1.
type Rect struct {
	X0, Y0, X1, Y1 float64
}

// Width returns the horizontal extent of r.
func (r Rect) Width() float64 { return r.X1 - r.X0 }

// Height returns the vertical extent of r.
func (r Rect) Height() float64 { return r.Y1 - r.Y0 }

// BBox returns r in rule.Location.BBox coordinate order [x0, y0, x1, y1].
func (r Rect) BBox() [4]float64 { return [4]float64{r.X0, r.Y0, r.X1, r.Y1} }

// Overlaps reports whether r and other strictly overlap on both axes.
// Touching only along an edge does not overlap; a zero-area rectangle strictly
// inside another does overlap.
func (r Rect) Overlaps(other Rect) bool {
	return r.X1 > other.X0 && r.X0 < other.X1 && r.Y1 > other.Y0 && r.Y0 < other.Y1
}

// Union returns the smallest axis-aligned rectangle containing both r and other.
func (r Rect) Union(other Rect) Rect {
	return Rect{
		X0: min(r.X0, other.X0),
		Y0: min(r.Y0, other.Y0),
		X1: max(r.X1, other.X1),
		Y1: max(r.Y1, other.Y1),
	}
}

// BodyArea returns the body region of a page box by insetting the top and bottom
// edges by 15% of the page box height.
func (r Rect) BodyArea() Rect {
	inset := bodyMarginFraction * (r.Y1 - r.Y0)
	return Rect{X0: r.X0, Y0: r.Y0 + inset, X1: r.X1, Y1: r.Y1 - inset}
}

// ContentItemKind identifies the kind of painted item in a marked-content sequence.
type ContentItemKind int

const (
	ItemTextRun ContentItemKind = iota
	ItemPath
	ItemImage
	ItemShading
	ItemNestedSequence
)

// PaintedItem is one painted object or nested marked-content sequence inside a
// MarkedSequence.
type PaintedItem struct {
	Kind   ContentItemKind
	Page   int      // 1-based page number
	Stream *pdf.Ref // nil for page content stream, non-nil for Form XObject stream
	Index  int      // 1-based item index on Page

	Box    *Rect
	BoxWhy string

	Text    string
	TextWhy string
	// TextDoubtful says that the page may show other letters or digits than Text.
	TextDoubtful     bool
	HasReadableNonWS bool
	HasNonWS         bool
	// Clipped says that a clipping path hides more than half of a text run, or may do so.
	Clipped bool

	// Font, Size and Baseline say how a text run looks. Size is the font size in the user
	// space of the page, after all scaling, and Baseline the height of its line there.
	// All three are unset for text that is invisible, turned, mirrored or in a Type 3 font,
	// and when they are not known.
	Font     *FontFace
	Size     float64
	Baseline float64
	// color tells the colours of text apart. See geoGraphicsState.setColor.
	color uint32

	Nested *MarkedSequence
}

// MarkedSequence is one marked-content sequence (BMC/BDC .. EMC) on a page or
// inside a Form XObject painted on that page.
type MarkedSequence struct {
	Page          int      // 1-based page number
	Stream        *pdf.Ref // nil for page content stream, non-nil for Form XObject stream
	SeqIndex      int      // 1-based unique index on Page
	Tag           string
	Artifact      bool
	UnderArtifact bool
	HasMCID       bool
	MCID          int
	MCIDWhy       string

	StreamOwnerKey    *int64
	StreamOwnerKeyWhy string

	Alt             Entry
	ActualText      Entry
	altTextID       uint64
	actualTextID    uint64
	actualTextNonWS bool
	// lang is the primary language subtag of Lang, and empty when that is no language tag. It only
	// counts on a Span (ISO 32000-1, 14.9.2).
	lang *string

	Parent *MarkedSequence
	Items  []PaintedItem
	Closed bool
	// ItemsWhy is the reason why something that is painted in it is not among the items.
	ItemsWhy string

	// Folded properties across the whole sequence (including nested sequences).
	Box                    *Rect
	BoxWhy                 string
	CollectionText         string
	CollectionTextWhy      string
	MarkedText             string
	MarkedTextWhy          string
	MarkedTextID           uint64
	MarkedHasReadableNonWS bool
	HasVisualNonText       bool

	// Own properties excluding nested MCID-bearing sequences with distinct owners.
	OwnBox              *Rect
	OwnBoxWhy           string
	OwnText             string
	OwnTextWhy          string
	OwnHasNonWS         bool
	OwnHasVisualNonText bool

	// Owning structure element resolved via ParentTree (populated for non-artifact
	// MCID-bearing sequences).
	Owner        *Element
	OwnerRef     *pdf.Ref
	OwnerState   State
	OwnerInLink  State
	OwnerLinkWhy string
	OwnerWhy     string
}

// HasEnclosingMCID reports whether seq is nested inside an ancestor non-Artifact
// marked-content sequence that carries an MCID.
func (s *MarkedSequence) HasEnclosingMCID() bool {
	if s == nil {
		return false
	}
	for p := s.Parent; p != nil; p = p.Parent {
		if p.HasMCID && !p.UnderArtifact {
			return true
		}
	}
	return false
}

// HasSameOwnerEnclosingMCID reports whether s has the same resolved ParentTree
// owner as its nearest enclosing non-Artifact MCID sequence whose owner is not
// Absent (ignoring intervening plain non-MCID spans and unowned MCID sequences).
// Both finalizeSequence (when deciding whether to fold) and quality rules (when
// deciding whether to skip an already-folded inner sequence) use this exact
// predicate so folding and skipping always agree.
func (s *MarkedSequence) HasSameOwnerEnclosingMCID() bool {
	if s == nil || !s.HasMCID || s.OwnerState != Present {
		return false
	}
	for p := s.Parent; p != nil; p = p.Parent {
		if p.UnderArtifact {
			return false
		}
		if !p.HasMCID || p.OwnerState == Absent {
			continue
		}
		return sameSequenceOwner(p, s)
	}
	return false
}

func sameSequenceOwner(parent, child *MarkedSequence) bool {
	if parent == nil || child == nil || parent.OwnerState != Present || child.OwnerState != Present {
		return false
	}
	if parent.Owner != nil && child.Owner != nil {
		return parent.Owner == child.Owner
	}
	if parent.OwnerRef != nil && child.OwnerRef != nil {
		return *parent.OwnerRef == *child.OwnerRef
	}
	return false
}

// PageGeometry holds the visible page box and marked-content sequences for one page.
type PageGeometry struct {
	Page       int     // 1-based page number
	Ref        pdf.Ref // page object reference
	MediaBox   *Rect
	CropBox    *Rect
	VisibleBox *Rect
	BoxWhy     string
	// Turned says whether Rotate shows the page turned (ISO 32000-1, Table 30).
	Turned State

	StructParents    *int64
	StructParentsWhy string

	Sequences           []*MarkedSequence
	ContentWhy          string
	UnknownFormOwnerWhy string
	Truncated           bool
}

type geoAnnotRect struct {
	rect *Rect
	why  string
}

// ContentGeometry holds cached page boxes, marked-content geometry, decoded text,
// and structure ownership facts for one document.
type ContentGeometry struct {
	Pages         []*PageGeometry
	PageTreeWhy   string
	ParentTreeWhy string
	BudgetHit     bool

	seqByKey      map[geoMCIDKey][]*MarkedSequence
	ownerFormSeqs map[geoOwnerMCIDKey][]*MarkedSequence
	xobjectBoxes  map[geoXObjectKey]Rect
	annotRects    map[pdf.Ref]geoAnnotRect
	elemByRef     map[pdf.Ref]*Element
	pageByRef     map[pdf.Ref]int
	// mcidBoxes keeps what ElementBox merged, because any number of content items
	// may name the same sequences.
	mcidBoxes map[geoElementMCIDKey]geoMergedBox
	pdf       *pdf.Document
}

type geoElementMCIDKey struct {
	page   int
	stream pdf.Ref
	mcid   int
	// owner is set for sequences in a form that are found by their owner only.
	owner *Element
}

type geoMergedBox struct {
	box *Rect
	why string
}

type geoMCIDKey struct {
	page   int
	stream pdf.Ref
	mcid   int
}

type geoOwnerMCIDKey struct {
	page  int
	owner *Element
	mcid  int
}

type geoXObjectKey struct {
	page int
	ref  pdf.Ref
}

// ContentGeometry reads and caches page boxes, marked-content geometry, decoded
// text, and ParentTree ownership for d. It returns an error only on context
// cancellation or deadline, and never caches an interrupted result.
func (d *Document) ContentGeometry(ctx context.Context) (*ContentGeometry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if d == nil || d.PDF == nil {
		return &ContentGeometry{PageTreeWhy: WhyPageTreeIncomplete}, nil
	}
	if d.contentGeometry != nil {
		return d.contentGeometry, nil
	}
	tree, err := d.Tree(ctx)
	if err != nil {
		return nil, err
	}
	// Nearly every document needs the text of its elements too, and that has the same pages
	// to read. So this reads both.
	d.ExpectContentGeometry()
	if len(tree.contents) > 0 {
		if _, err := tree.located(ctx); err != nil {
			return nil, err
		}
		if d.contentGeometry != nil {
			return d.contentGeometry, nil
		}
	}
	g, err := buildContentGeometry(ctx, d.PDF, tree)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d.contentGeometry = g
	return g, nil
}

// Page returns the PageGeometry for 1-based page number p, or nil if out of range.
func (g *ContentGeometry) Page(p int) *PageGeometry {
	if g == nil || p < 1 || p > len(g.Pages) {
		return nil
	}
	return g.Pages[p-1]
}

// SequencesFor returns all marked-content sequences matching (page, stream, mcid)
// in document order.
func (g *ContentGeometry) SequencesFor(page int, stream *pdf.Ref, mcid int) []*MarkedSequence {
	if g == nil {
		return nil
	}
	var st pdf.Ref
	if stream != nil {
		st = *stream
	}
	return g.seqByKey[geoMCIDKey{page: page, stream: st, mcid: mcid}]
}

// OwnedFormSequencesFor returns marked-content sequences inside Form XObjects
// on 1-based page p with the given MCID whose ParentTree owner resolves to owner.
func (g *ContentGeometry) OwnedFormSequencesFor(page int, owner *Element, mcid int) []*MarkedSequence {
	if g == nil || owner == nil || page < 1 {
		return nil
	}
	return g.ownerFormSeqs[geoOwnerMCIDKey{page: page, owner: owner, mcid: mcid}]
}

// annotRect lazily resolves and caches an annotation object's /Rect by reference.
// It uses the caller's ctx, returns a reason when /Rect is missing or unreadable,
// and never caches a result when ctx is cancelled.
func (g *ContentGeometry) annotRect(ctx context.Context, ref pdf.Ref) (*Rect, string, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if g == nil {
		return nil, "", nil
	}
	if cached, ok := g.annotRects[ref]; ok {
		return cached.rect, cached.why, nil
	}
	if g.pdf == nil {
		return nil, WhyUnreadable, nil
	}
	src := &source{ctx: ctx, doc: g.pdf}
	finish := func(res geoAnnotRect) (*Rect, string, error) {
		if err := src.stopped(); err != nil {
			return nil, "", err
		}
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		g.annotRects[ref] = res
		return res.rect, res.why, nil
	}
	av, rWhy := src.resolve(reference(ref), "dictionary")
	if rWhy != "" || av.Kind != "dictionary" {
		return finish(geoAnnotRect{why: cmp.Or(rWhy, WhyUnreadable)})
	}
	rectVal, rectWhy := src.get(src.newDict(av), "Rect", "array")
	if rectWhy != "" {
		return finish(geoAnnotRect{why: rectWhy})
	}
	if rectVal.Kind != "array" {
		return finish(geoAnnotRect{why: WhyUnreadable})
	}
	r, ok := readRectArray(src, rectVal.Array)
	if !ok {
		return finish(geoAnnotRect{why: WhyUnreadable})
	}
	return finish(geoAnnotRect{rect: &r})
}

// ElementFirstPage returns the 1-based first page associated with e (via its own
// content items, its Pg entry, or its non-Private descendants), or 0 if none.
func (g *ContentGeometry) ElementFirstPage(e *Element) int {
	if g == nil || e == nil {
		return 0
	}
	seen := map[*Element]bool{}
	return g.elementFirstPage(e, seen)
}

func (g *ContentGeometry) elementFirstPage(e *Element, seen map[*Element]bool) int {
	if e == nil || seen[e] {
		return 0
	}
	seen[e] = true
	for _, c := range e.Content {
		if c.Page != 0 {
			return c.Page
		}
	}
	if e.page != 0 {
		return e.page
	}
	for _, child := range e.Children {
		if child.Type == "Private" {
			continue
		}
		if p := g.elementFirstPage(child, seen); p != 0 {
			return p
		}
	}
	return 0
}

// ElementBox returns the bounding box of structure element e on 1-based page p in
// PDF user space by unioning its marked-content sequences, painted XObject
// references, annotation rectangles, and non-Private child elements on page p.
// If e has no painted box on page p but declares a Layout /BBox attribute, that
// rectangle is returned when valid, and WhyLayoutBBoxInvalid when it is not an
// array of four numbers (ISO 32000-1, Table 344). Returns (nil, "", nil) when e
// has no box on page p, and returns an error only on context cancellation or
// deadline.
func (g *ContentGeometry) ElementBox(ctx context.Context, e *Element, page int) (*Rect, string, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if g == nil || e == nil || page < 1 || page > len(g.Pages) {
		return nil, "", nil
	}
	pg := g.Pages[page-1]
	seen := map[*Element]bool{}
	box, why, err := g.elementBoxWalk(ctx, e, page, pg, seen)
	if err != nil {
		return nil, "", err
	}
	if why != "" || box != nil {
		return box, why, nil
	}
	// Fall back to explicit Layout /BBox attribute only when e is associated with page.
	if !g.elementOnPage(e, page) {
		return nil, "", nil
	}
	attr := e.Attribute("Layout", "BBox")
	switch attr.State {
	case Present:
		rect, ok := rectFromSyntaxValue(attr.Value)
		if !ok {
			return nil, WhyLayoutBBoxInvalid, nil
		}
		return &rect, "", nil
	case Unknown:
		return nil, cmp.Or(attr.Why, WhyUnreadable), nil
	}
	return nil, "", nil
}

// elementOnPage reports whether e is associated with 1-based page p via its own
// content items, its /Pg entry, or any non-Private descendant.
func (g *ContentGeometry) elementOnPage(e *Element, page int) bool {
	if g == nil || e == nil || page < 1 {
		return false
	}
	return g.elementOnPageWalk(e, page, map[*Element]bool{})
}

func (g *ContentGeometry) elementOnPageWalk(e *Element, page int, seen map[*Element]bool) bool {
	if e == nil || seen[e] {
		return false
	}
	seen[e] = true
	if e.page == page {
		return true
	}
	for _, c := range e.Content {
		if c.Page == page {
			return true
		}
	}
	for _, child := range e.Children {
		if child.Type == "Private" {
			continue
		}
		if g.elementOnPageWalk(child, page, seen) {
			return true
		}
	}
	return false
}

func (g *ContentGeometry) elementBoxWalk(ctx context.Context, e *Element, page int, pg *PageGeometry, seen map[*Element]bool) (*Rect, string, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if e == nil || seen[e] {
		return nil, "", nil
	}
	seen[e] = true
	var box *Rect
	merge := func(r *Rect) {
		if r == nil {
			return
		}
		if box == nil {
			cp := *r
			box = &cp
			return
		}
		u := box.Union(*r)
		box = &u
	}
	for _, c := range e.Content {
		if c.Page != page {
			continue
		}
		own, why, _, err := g.contentBox(ctx, c, pg)
		if err != nil {
			return nil, "", err
		}
		if why != "" {
			return nil, why, nil
		}
		merge(own)
	}
	for _, child := range e.Children {
		if child.Type == "Private" {
			continue
		}
		childBox, why, err := g.elementBoxWalk(ctx, child, page, pg, seen)
		if err != nil {
			return nil, "", err
		}
		if why != "" {
			return nil, why, nil
		}
		merge(childBox)
	}
	return box, "", nil
}

// contentBox is the area of one content item on its page pg, or the reason why that is not
// known. Found says whether the page has the content at all.
func (g *ContentGeometry) contentBox(ctx context.Context, c *Content, pg *PageGeometry) (box *Rect, why string, found bool, err error) {
	unread := ""
	if pg.ContentWhy != "" || pg.Truncated {
		unread = cmp.Or(pg.ContentWhy, WhyPageContentLimit)
	}
	switch {
	case c.Kind == MarkedContent:
		key := geoElementMCIDKey{page: c.Page, mcid: c.MCID}
		if c.Stream != nil {
			key.stream = *c.Stream
		}
		seqs := g.SequencesFor(c.Page, c.Stream, c.MCID)
		if len(seqs) == 0 {
			seqs, key = g.OwnedFormSequencesFor(c.Page, c.element, c.MCID), geoElementMCIDKey{page: c.Page, mcid: c.MCID, owner: c.element}
		}
		if len(seqs) == 0 {
			return nil, unread, false, nil
		}
		merged := g.mergedBox(key, seqs)
		return merged.box, merged.why, true, nil
	case c.Object == nil:
	case c.Kind == XObject:
		r, ok := g.xobjectBoxes[geoXObjectKey{page: c.Page, ref: *c.Object}]
		if !ok {
			return nil, unread, false, nil
		}
		return &r, "", true, nil
	case c.Kind == Annotation:
		r, why, err := g.annotRect(ctx, *c.Object)
		return r, why, true, err
	}
	return nil, "", false, nil
}

// mergedBox is the area of all seqs, or the first reason why one is not known.
func (g *ContentGeometry) mergedBox(key geoElementMCIDKey, seqs []*MarkedSequence) geoMergedBox {
	if known, ok := g.mcidBoxes[key]; ok {
		return known
	}
	var out geoMergedBox
	for _, seq := range seqs {
		if seq.BoxWhy != "" {
			out = geoMergedBox{why: seq.BoxWhy}
			break
		}
		if seq.Box == nil {
			continue
		}
		box := *seq.Box
		if out.box != nil {
			box = out.box.Union(box)
		}
		out.box = &box
	}
	g.mcidBoxes[key] = out
	return out
}

// ExpectContentGeometry says that ContentGeometry will be asked for. The first reader of the
// texts of the elements then reads the geometry along. Without this call it reads only the
// pages that have elements.
func (d *Document) ExpectContentGeometry() {
	if d != nil {
		d.expectGeometry = true
	}
}

// buildContentGeometry builds ContentGeometry for doc.
func buildContentGeometry(ctx context.Context, doc *pdf.Document, tree *Tree) (*ContentGeometry, error) {
	reader, err := newGeoReader(ctx, doc, tree)
	if err != nil {
		return nil, err
	}
	pages := reader.batches(doc.Pages)
	if err := readTogether(ctx, doc, pages); err != nil {
		return nil, err
	}
	return reader.finish(pages.pages)
}

// newGeoReader reads what the geometry needs besides the content of the pages.
func newGeoReader(ctx context.Context, doc *pdf.Document, tree *Tree) (*geoReader, error) {
	src := &source{ctx: ctx, doc: doc}
	g := &ContentGeometry{
		Pages:         make([]*PageGeometry, len(doc.Pages)),
		seqByKey:      map[geoMCIDKey][]*MarkedSequence{},
		ownerFormSeqs: map[geoOwnerMCIDKey][]*MarkedSequence{},
		xobjectBoxes:  map[geoXObjectKey]Rect{},
		annotRects:    map[pdf.Ref]geoAnnotRect{},
		mcidBoxes:     map[geoElementMCIDKey]geoMergedBox{},
		elemByRef:     make(map[pdf.Ref]*Element, len(tree.Elements)),
		pageByRef:     make(map[pdf.Ref]int, len(doc.Pages)),
		pdf:           doc,
	}
	for _, e := range tree.Elements {
		if e.Ref != nil {
			g.elemByRef[*e.Ref] = e
		}
	}
	for i, p := range doc.Pages {
		g.pageByRef[p.ObjectRef] = i + 1
	}

	// Verify page-tree completeness so malformed/truncated page trees yield undecided.
	g.PageTreeWhy = checkPageTreeCompleteness(src, doc)
	if err := src.stopped(); err != nil {
		return nil, err
	}

	// Read page boxes, StructParents, and annotation rects for each page.
	for i, page := range doc.Pages {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		pg := readPageGeometryMeta(src, page)
		g.Pages[i] = pg
		if err := src.stopped(); err != nil {
			return nil, err
		}
	}

	// Read ParentTree once for owning-element resolution.
	pt := readGeoParentTree(src, tree, g.elemByRef)
	if err := src.stopped(); err != nil {
		return nil, err
	}
	g.ParentTreeWhy = pt.why

	return &geoReader{
		source:            src,
		g:                 g,
		pt:                pt,
		steps:             pdf.ContentSteps{Left: maxGeoSteps},
		fonts:             map[geoFontKey]*geoFont{},
		cidMetrics:        map[pdf.Ref]*geoCIDMetrics{},
		cidWidths:         map[pdf.Ref]geoWidthTable{},
		xobjects:          map[pdf.Ref]pdf.Ref{},
		resources:         map[pdf.Ref]dict{},
		resCache:          map[pdf.Ref]geoCachedResources{},
		propCache:         map[geoPropKey]geoMarkedProps{},
		strings:           map[stringKey]geoStringEntry{},
		formStructParents: map[pdf.Ref]geoFormStructParents{},
	}, nil
}

// checkPageTreeCompleteness verifies that the Catalog and /Pages tree are readable
// and did not suffer a count mismatch or missing Kids.
func checkPageTreeCompleteness(src *source, doc *pdf.Document) string {
	if doc == nil {
		return WhyPageTreeIncomplete
	}
	if doc.PageCountMismatch {
		return WhyPageTreeIncomplete
	}
	if doc.CatalogRef == nil {
		return WhyPageTreeIncomplete
	}
	cat, why := src.resolve(reference(*doc.CatalogRef), "dictionary")
	if why != "" || cat.Kind == "" {
		return cmp.Or(why, WhyPageTreeIncomplete)
	}
	pages, why := src.get(src.newDict(cat), "Pages", "dictionary")
	if why != "" || pages.Kind == "" {
		return cmp.Or(why, WhyPageTreeIncomplete)
	}
	// Check duplicate keys on visited /Pages nodes.
	for _, nodeRef := range doc.PageNodes {
		node, nWhy := src.resolve(reference(nodeRef), "dictionary")
		if nWhy != "" || node.Kind == "" {
			return cmp.Or(nWhy, WhyPageTreeIncomplete)
		}
		nd := src.newDict(node)
		if nd.duplicates["Kids"] || nd.duplicates["Count"] {
			return WhyDuplicateKey
		}
	}
	return ""
}

// readPageGeometryMeta reads MediaBox, CropBox, VisibleBox, and StructParents
// for one page. Annotation /Rect values are resolved lazily on demand in ElementBox.
func readPageGeometryMeta(src *source, page pdf.Page) *PageGeometry {
	pg := &PageGeometry{Page: page.Index + 1, Ref: page.ObjectRef}
	v, why := src.resolve(reference(page.ObjectRef), "dictionary")
	if why != "" || v.Kind == "" {
		pg.BoxWhy = cmp.Or(why, WhyUnreadable)
		pg.StructParentsWhy = pg.BoxWhy
		return pg
	}
	d := src.newDict(v)

	// StructParents on the page dictionary.
	sp, spWhy := src.get(d, "StructParents", "integer")
	if spWhy != "" {
		pg.StructParentsWhy = spWhy
	} else if sp.Integer != nil {
		val := *sp.Integer
		pg.StructParents = &val
	}

	pg.Turned = readTurned(src, v)

	// Read inheritable MediaBox and CropBox along the /Parent chain.
	media, mediaFound, mediaWhy := readInheritedRect(src, v, "MediaBox")
	crop, cropFound, cropWhy := readInheritedRect(src, v, "CropBox")

	switch {
	case mediaWhy != "":
		pg.BoxWhy = mediaWhy
	case !mediaFound:
		pg.BoxWhy = WhyPageBoxMissing
	case cropWhy != "":
		pg.MediaBox = &media
		pg.BoxWhy = cropWhy
	default:
		pg.MediaBox = &media
		visible := media
		if cropFound {
			pg.CropBox = &crop
			// ISO 32000-1, 14.11.2.1: CropBox is clipped to MediaBox.
			visible = Rect{
				X0: max(crop.X0, media.X0),
				Y0: max(crop.Y0, media.Y0),
				X1: min(crop.X1, media.X1),
				Y1: min(crop.Y1, media.Y1),
			}
		}
		if visible.X0 >= visible.X1 || visible.Y0 >= visible.Y1 {
			pg.BoxWhy = WhyPageBoxInvalid
		} else {
			pg.VisibleBox = &visible
		}
	}

	return pg
}

// readInheritedRect reads a 4-number PDF rectangle entry from page or its /Parent chain.
func readInheritedRect(src *source, start value, key string) (Rect, bool, string) {
	seen := map[pdf.Ref]bool{}
	cur := start
	for range maxGeoPageAncestors {
		if cur.ref != nil {
			if seen[*cur.ref] {
				return Rect{}, false, WhyUnreadable
			}
			seen[*cur.ref] = true
		}
		d := src.newDict(cur)
		entry, why := src.get(d, key, "array")
		if why != "" {
			return Rect{}, false, why
		}
		if entry.Kind == "array" {
			r, ok := readRectArray(src, entry.Array)
			if !ok {
				return Rect{}, false, WhyPageBoxInvalid
			}
			return r, true, ""
		}
		parent, pWhy := src.get(d, "Parent", "dictionary")
		if pWhy != "" {
			return Rect{}, false, pWhy
		}
		if parent.Kind == "" {
			return Rect{}, false, ""
		}
		cur = parent
	}
	return Rect{}, false, WhyDepthLimit
}

// readTurned looks for Rotate on the page or its /Parent chain. A whole turn is none.
func readTurned(src *source, page value) State {
	for range maxGeoPageAncestors {
		d := src.newDict(page)
		rotate, why := src.get(d, "Rotate", "integer")
		switch {
		case why != "":
			return Unknown
		case rotate.Integer != nil && *rotate.Integer%360 != 0:
			return Present
		case rotate.Integer != nil:
			return Absent
		}
		if page, why = src.get(d, "Parent", "dictionary"); why != "" {
			return Unknown
		}
		if page.Kind == "" {
			return Absent
		}
	}
	return Unknown
}

// readRectArray resolves 4 finite numbers and normalizes to X0 <= X1, Y0 <= Y1.
func readRectArray(src *source, items []pdf.SyntaxValue) (Rect, bool) {
	if len(items) != 4 {
		return Rect{}, false
	}
	var nums [4]float64
	for i, raw := range items {
		v, why := src.resolve(raw)
		if why != "" {
			return Rect{}, false
		}
		n, ok := syntaxNumber(v.SyntaxValue)
		if !ok || math.IsNaN(n) || math.IsInf(n, 0) {
			return Rect{}, false
		}
		nums[i] = n
	}
	return Rect{
		X0: min(nums[0], nums[2]),
		Y0: min(nums[1], nums[3]),
		X1: max(nums[0], nums[2]),
		Y1: max(nums[1], nums[3]),
	}, true
}

// rectFromSyntaxValue converts an already-resolved 4-number SyntaxValue array into a Rect.
func rectFromSyntaxValue(v pdf.SyntaxValue) (Rect, bool) {
	if v.Kind != "array" || len(v.Array) != 4 {
		return Rect{}, false
	}
	var nums [4]float64
	for i, item := range v.Array {
		n, ok := syntaxNumber(item)
		if !ok || math.IsNaN(n) || math.IsInf(n, 0) {
			return Rect{}, false
		}
		nums[i] = n
	}
	return Rect{
		X0: min(nums[0], nums[2]),
		Y0: min(nums[1], nums[3]),
		X1: max(nums[0], nums[2]),
		Y1: max(nums[1], nums[3]),
	}, true
}

func syntaxNumber(v pdf.SyntaxValue) (float64, bool) {
	switch v.Kind {
	case "integer":
		if v.Integer == nil {
			return 0, false
		}
		return float64(*v.Integer), true
	case "real":
		return v.Number, true
	}
	return 0, false
}

// --- ParentTree and Owning-Element Resolution ---

type geoParentKey struct {
	ownerKey int64
	mcid     int
}

type geoParentTarget struct {
	ref    *pdf.Ref
	direct *pdf.SyntaxValue
	why    string
}

type geoOwnerLinkResult struct {
	state State
	why   string
}

type geoOwnerValid struct {
	ownerRef *pdf.Ref
	state    State
	why      string
}

type geoParentTree struct {
	*source
	roles           roleMap
	elemByRef       map[pdf.Ref]*Element
	absent          bool
	why             string
	keyWhy          map[int64]string
	entries         map[geoParentKey]geoParentTarget
	rootRef         *pdf.Ref
	linkCache       map[pdf.Ref]geoOwnerLinkResult
	ownerValidCache map[pdf.Ref]geoOwnerValid
}

func readGeoParentTree(src *source, tree *Tree, elemByRef map[pdf.Ref]*Element) *geoParentTree {
	pt := &geoParentTree{
		source:          src,
		elemByRef:       elemByRef,
		keyWhy:          map[int64]string{},
		entries:         map[geoParentKey]geoParentTarget{},
		linkCache:       map[pdf.Ref]geoOwnerLinkResult{},
		ownerValidCache: map[pdf.Ref]geoOwnerValid{},
	}
	if tree.State == Absent {
		pt.absent = true
		return pt
	}
	if src.doc.CatalogRef == nil {
		pt.why = WhyParentTreeUnreadable
		return pt
	}
	cat, why := src.resolve(reference(*src.doc.CatalogRef), "dictionary")
	if why != "" || cat.Kind == "" {
		pt.why = cmp.Or(why, WhyParentTreeUnreadable)
		return pt
	}
	root, why := src.get(src.newDict(cat), "StructTreeRoot", "dictionary")
	if why != "" {
		pt.why = why
		return pt
	}
	if root.Kind == "" {
		pt.absent = true
		return pt
	}
	pt.rootRef = root.ref
	rootDict := src.newDict(root)
	pt.roles = newRoleMap(src, rootDict)
	if rootDict.duplicates["ParentTree"] {
		pt.why = WhyDuplicateKey
		return pt
	}
	rawPT, present := rootDict.entries["ParentTree"]
	if !present {
		pt.absent = true
		return pt
	}
	resolvedPT, why := src.resolve(rawPT, "dictionary")
	if why != "" {
		pt.why = why
		return pt
	}
	if resolvedPT.Kind == "" {
		pt.absent = true
		return pt
	}
	pt.walkNumberTree(rawPT)
	return pt
}

func (pt *geoParentTree) walkNumberTree(top pdf.SyntaxValue) {
	stack := []pdf.SyntaxValue{top}
	seen := map[pdf.Ref]bool{}
	count := 0
	for len(stack) > 0 && pt.stopped() == nil {
		raw := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		node, why := pt.resolve(raw, "dictionary")
		if why != "" {
			pt.why = cmp.Or(pt.why, why)
			continue
		}
		if node.Kind == "" {
			continue
		}
		if node.ref != nil {
			if seen[*node.ref] {
				pt.why = cmp.Or(pt.why, WhyParentTreeUnreadable)
				continue
			}
			seen[*node.ref] = true
		}
		d := pt.newDict(node)
		kids, kidsWhy := pt.get(d, "Kids", "array")
		nums, numsWhy := pt.get(d, "Nums", "array")
		if kidsWhy != "" {
			pt.why = cmp.Or(pt.why, kidsWhy)
		}
		if numsWhy != "" {
			pt.why = cmp.Or(pt.why, numsWhy)
		}
		count += 1 + len(kids.Array) + len(nums.Array)
		if count > maxGeoParentNodes {
			pt.why = cmp.Or(pt.why, WhyNodeLimit)
			return
		}
		for i := len(kids.Array) - 1; i >= 0; i-- {
			stack = append(stack, kids.Array[i])
		}
		if len(nums.Array)%2 != 0 {
			pt.why = cmp.Or(pt.why, WhyParentTreeUnreadable)
		}
		for i := 0; i+1 < len(nums.Array); i += 2 {
			kVal, kWhy := pt.resolve(nums.Array[i], "integer")
			if kWhy != "" || kVal.Integer == nil {
				pt.why = cmp.Or(pt.why, cmp.Or(kWhy, WhyParentTreeUnreadable))
				continue
			}
			key := *kVal.Integer
			entryVal, eWhy := pt.resolve(nums.Array[i+1], "array", "dictionary")
			if eWhy != "" {
				pt.keyWhy[key] = eWhy
				continue
			}
			if entryVal.Kind != "array" {
				// Dictionary entries are for StructParent (single object), not MCID arrays.
				continue
			}
			count += len(entryVal.Array)
			if count > maxGeoParentNodes {
				pt.why = cmp.Or(pt.why, WhyNodeLimit)
				return
			}
			for mcid, item := range entryVal.Array {
				pk := geoParentKey{ownerKey: key, mcid: mcid}
				var target geoParentTarget
				switch item.Kind {
				case "reference":
					if item.Ref != nil {
						r := *item.Ref
						target.ref = &r
					}
				case "dictionary":
					cp := item
					target.direct = &cp
				case "", "null":
					continue
				default:
					target.why = WhyWrongType
				}
				if prev, dup := pt.entries[pk]; dup {
					if prev.ref == nil || target.ref == nil || *prev.ref != *target.ref {
						target.why = WhyConflict
					}
				}
				pt.entries[pk] = target
			}
		}
	}
}

// resolveOwner fills Owner, OwnerState, OwnerInLink, OwnerLinkWhy, and OwnerWhy for seq.
func (pt *geoParentTree) resolveOwner(seq *MarkedSequence) {
	if !seq.HasMCID || seq.UnderArtifact {
		return
	}
	if seq.StreamOwnerKeyWhy != "" {
		seq.OwnerState = Unknown
		seq.OwnerWhy = seq.StreamOwnerKeyWhy
		seq.OwnerInLink = Unknown
		seq.OwnerLinkWhy = seq.StreamOwnerKeyWhy
		return
	}
	if seq.StreamOwnerKey == nil {
		// No StructParents on this page/form -> ParentTree cannot associate this MCID.
		seq.OwnerState = Absent
		seq.OwnerInLink = Absent
		return
	}
	if pt.why != "" {
		seq.OwnerState = Unknown
		seq.OwnerWhy = pt.why
		seq.OwnerInLink = Unknown
		seq.OwnerLinkWhy = pt.why
		return
	}
	if pt.absent {
		seq.OwnerState = Absent
		seq.OwnerInLink = Absent
		return
	}
	if kWhy, bad := pt.keyWhy[*seq.StreamOwnerKey]; bad {
		seq.OwnerState = Unknown
		seq.OwnerWhy = kWhy
		seq.OwnerInLink = Unknown
		seq.OwnerLinkWhy = kWhy
		return
	}
	target, found := pt.entries[geoParentKey{ownerKey: *seq.StreamOwnerKey, mcid: seq.MCID}]
	if !found {
		seq.OwnerState = Absent
		seq.OwnerInLink = Absent
		return
	}
	if target.why != "" {
		seq.OwnerState = Unknown
		seq.OwnerWhy = target.why
		seq.OwnerInLink = Unknown
		seq.OwnerLinkWhy = target.why
		return
	}
	if target.ref != nil {
		valid := pt.validateOwnerTarget(reference(*target.ref), target.ref)
		if valid.state != Present {
			seq.OwnerState = Unknown
			seq.OwnerWhy = valid.why
			seq.OwnerInLink = Unknown
			seq.OwnerLinkWhy = valid.why
			return
		}
		seq.OwnerState = Present
		seq.OwnerRef = valid.ownerRef
		if valid.ownerRef != nil {
			seq.Owner = pt.elemByRef[*valid.ownerRef]
		}
		res := pt.hasLinkAncestor(reference(*target.ref), target.ref)
		seq.OwnerInLink = res.state
		seq.OwnerLinkWhy = res.why
		return
	}
	if target.direct != nil {
		valid := pt.validateOwnerTarget(*target.direct, nil)
		if valid.state != Present {
			seq.OwnerState = Unknown
			seq.OwnerWhy = valid.why
			seq.OwnerInLink = Unknown
			seq.OwnerLinkWhy = valid.why
			return
		}
		seq.OwnerState = Present
		res := pt.hasLinkAncestor(*target.direct, nil)
		seq.OwnerInLink = res.state
		seq.OwnerLinkWhy = res.why
		return
	}
	seq.OwnerState = Absent
	seq.OwnerInLink = Absent
}

// validateOwnerTarget checks that a ParentTree target resolves to a real
// structure element dictionary (not object 0, a missing object, or a non-element
// object such as a Page).
func (pt *geoParentTree) validateOwnerTarget(raw pdf.SyntaxValue, ref *pdf.Ref) geoOwnerValid {
	if ref != nil {
		if ref.Object <= 0 {
			return geoOwnerValid{state: Unknown, why: WhyOwnerUnreadable}
		}
		if cached, ok := pt.ownerValidCache[*ref]; ok {
			return cached
		}
		if pt.elemByRef[*ref] != nil {
			cp := *ref
			res := geoOwnerValid{ownerRef: &cp, state: Present}
			pt.ownerValidCache[*ref] = res
			return res
		}
	}
	v, rWhy := pt.resolve(raw, "dictionary")
	if rWhy != "" || v.Kind != "dictionary" {
		res := geoOwnerValid{state: Unknown, why: WhyOwnerUnreadable}
		if ref != nil {
			pt.ownerValidCache[*ref] = res
		}
		return res
	}
	ownerRef := ref
	if v.ref != nil {
		cp := *v.ref
		ownerRef = &cp
		if pt.elemByRef[cp] != nil {
			res := geoOwnerValid{ownerRef: ownerRef, state: Present}
			if ref != nil {
				pt.ownerValidCache[*ref] = res
			}
			pt.ownerValidCache[cp] = res
			return res
		}
	}
	d := pt.newDict(v)
	typeVal, typeWhy := pt.get(d, "Type", "name")
	if typeWhy != "" || (typeVal.Kind == "name" && typeVal.Name != "StructElem") {
		res := geoOwnerValid{state: Unknown, why: WhyOwnerUnreadable}
		if ref != nil {
			pt.ownerValidCache[*ref] = res
		}
		return res
	}
	sVal, sWhy := pt.get(d, "S", "name")
	if sWhy != "" || sVal.Kind != "name" {
		res := geoOwnerValid{state: Unknown, why: WhyOwnerUnreadable}
		if ref != nil {
			pt.ownerValidCache[*ref] = res
		}
		return res
	}
	res := geoOwnerValid{ownerRef: ownerRef, state: Present}
	if ref != nil {
		pt.ownerValidCache[*ref] = res
	}
	return res
}

// hasLinkAncestor walks the structure element's raw /P chain up to StructTreeRoot
// to determine whether the element or any ancestor has resolved standard role "Link".
// Results are propagated in reverse along the visited chain so an unknown role on a
// child never poisons a clean ancestor, and shared cyclic or broken chains cache in O(1).
func (pt *geoParentTree) hasLinkAncestor(start pdf.SyntaxValue, startRef *pdf.Ref) geoOwnerLinkResult {
	if startRef != nil {
		if cached, ok := pt.linkCache[*startRef]; ok {
			return cached
		}
	}
	type linkStep struct {
		ref     *pdf.Ref
		roleWhy string
	}
	seen := map[pdf.Ref]bool{}
	var steps []linkStep
	curRaw := start
	curRef := startRef

	// propagate walks visited nodes from highest ancestor back down to start,
	// caching exact per-node outcomes (skipping interior nodes on depth limit).
	propagate := func(tail geoOwnerLinkResult, cacheAll bool) geoOwnerLinkResult {
		cur := tail
		for i := len(steps) - 1; i >= 0; i-- {
			st := steps[i]
			if cur.state != Present && st.roleWhy != "" && cur.state != Unknown {
				cur = geoOwnerLinkResult{state: Unknown, why: st.roleWhy}
			}
			if st.ref != nil && (cacheAll || i == 0) {
				pt.linkCache[*st.ref] = cur
			}
		}
		return cur
	}

	for range maxGeoParentHops {
		if curRef != nil {
			if cached, ok := pt.linkCache[*curRef]; ok {
				return propagate(cached, true)
			}
			if seen[*curRef] {
				return propagate(geoOwnerLinkResult{state: Unknown, why: WhyOwnerCycle}, true)
			}
			seen[*curRef] = true
		}

		v, why := pt.resolve(curRaw, "dictionary")
		if why != "" {
			if curRef != nil {
				steps = append(steps, linkStep{ref: curRef})
			}
			return propagate(geoOwnerLinkResult{state: Unknown, why: cmp.Or(why, WhyOwnerUnreadable)}, true)
		}
		if v.Kind == "" {
			return propagate(geoOwnerLinkResult{state: Absent}, true)
		}
		nodeRef := curRef
		if nodeRef == nil && v.ref != nil {
			cp := *v.ref
			nodeRef = &cp
			if cached, ok := pt.linkCache[cp]; ok {
				return propagate(cached, true)
			}
			if seen[cp] {
				return propagate(geoOwnerLinkResult{state: Unknown, why: WhyOwnerCycle}, true)
			}
			seen[cp] = true
		}
		if nodeRef != nil && pt.rootRef != nil && *nodeRef == *pt.rootRef {
			return propagate(geoOwnerLinkResult{state: Absent}, true)
		}

		d := pt.newDict(v)
		typeVal, typeWhy := pt.get(d, "Type", "name")
		if typeWhy != "" {
			steps = append(steps, linkStep{ref: nodeRef})
			return propagate(geoOwnerLinkResult{state: Unknown, why: typeWhy}, true)
		}
		if typeVal.Name == "StructTreeRoot" {
			return propagate(geoOwnerLinkResult{state: Absent}, true)
		}

		// Determine standard role of this element.
		role, roleWhy := pt.elementRole(nodeRef, d)
		if role == "Link" {
			steps = append(steps, linkStep{ref: nodeRef})
			return propagate(geoOwnerLinkResult{state: Present}, true)
		}
		var stepRoleWhy string
		if roleWhy != "" && roleWhy != NotMapped && roleWhy != RoleMapLoop {
			stepRoleWhy = roleWhy
		}
		steps = append(steps, linkStep{ref: nodeRef, roleWhy: stepRoleWhy})

		// Follow /P parent entry.
		if d.duplicates["P"] {
			return propagate(geoOwnerLinkResult{state: Unknown, why: WhyDuplicateKey}, true)
		}
		rawP, hasP := d.entries["P"]
		if !hasP {
			return propagate(geoOwnerLinkResult{state: Absent}, true)
		}
		var nextRef *pdf.Ref
		if rawP.Kind == "reference" && rawP.Ref != nil {
			r := *rawP.Ref
			nextRef = &r
		}
		pVal, pWhy := pt.resolve(rawP, "dictionary")
		if pWhy != "" {
			return propagate(geoOwnerLinkResult{state: Unknown, why: pWhy}, true)
		}
		if pVal.Kind != "dictionary" {
			return propagate(geoOwnerLinkResult{state: Absent}, true)
		}
		if pVal.ref != nil {
			r := *pVal.ref
			nextRef = &r
		}
		curRaw = pVal.SyntaxValue
		curRef = nextRef
	}
	return propagate(geoOwnerLinkResult{state: Unknown, why: WhyDepthLimit}, false)
}

func (pt *geoParentTree) elementRole(ref *pdf.Ref, d dict) (string, string) {
	if ref != nil {
		if e, ok := pt.elemByRef[*ref]; ok {
			return e.Type, e.TypeWhy
		}
	}
	s, why := pt.get(d, "S", "name")
	if why != "" {
		return "", why
	}
	if s.Kind == "" {
		return "", WhyNoType
	}
	if len(s.Name) > maxName {
		return "", WhyLongName
	}
	return pt.roles.resolve(s.Name)
}

// --- Matrix and Graphics/Text State ---

type geoMatrix [6]float64

func geoIdentity() geoMatrix { return geoMatrix{1, 0, 0, 1, 0, 0} }

// geoMatrixMul multiplies row-vector affine matrices m * n (point meets m first, then n).
func geoMatrixMul(m, n geoMatrix) geoMatrix {
	return geoMatrix{
		m[0]*n[0] + m[1]*n[2],
		m[0]*n[1] + m[1]*n[3],
		m[2]*n[0] + m[3]*n[2],
		m[2]*n[1] + m[3]*n[3],
		m[4]*n[0] + m[5]*n[2] + n[4],
		m[4]*n[1] + m[5]*n[3] + n[5],
	}
}

func geoMatrixPoint(m geoMatrix, x, y float64) (float64, float64) {
	return m[0]*x + m[2]*y + m[4], m[1]*x + m[3]*y + m[5]
}

func geoRectFromPoints(points [][2]float64, m geoMatrix) (Rect, bool) {
	if len(points) == 0 {
		return Rect{}, false
	}
	x0, y0 := geoMatrixPoint(m, points[0][0], points[0][1])
	x1, y1 := x0, y0
	for _, pt := range points[1:] {
		x, y := geoMatrixPoint(m, pt[0], pt[1])
		x0 = min(x0, x)
		y0 = min(y0, y)
		x1 = max(x1, x)
		y1 = max(y1, y)
	}
	if !allFinite(x0, y0, x1, y1) {
		return Rect{}, false
	}
	return Rect{X0: x0, Y0: y0, X1: x1, Y1: y1}, true
}

func allFinite(vals ...float64) bool {
	for _, v := range vals {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}

type geoGraphicsState struct {
	ctm       geoMatrix
	lineWidth float64
	fontSize  float64
	charSpace float64
	wordSpace float64
	hScale    float64
	leading   float64
	rise      float64
	clip      Rect // where the clipping path surely shows everything
	color     uint32
	// space is the name of the colour space for color, empty when an operator names it.
	space string
}

func initialGeoGraphicsState() geoGraphicsState {
	return geoGraphicsState{
		ctm:       geoIdentity(),
		lineWidth: 1.0,
		hScale:    100.0,
		clip:      Rect{math.Inf(-1), math.Inf(-1), math.Inf(1), math.Inf(1)},
	}
}

// clipTo narrows the clipping path to a rectangle that stands upright on the page. Of any other
// path, given as no rectangle, it is not known what it shows.
func (s *geoGraphicsState) clipTo(rectangle [][2]float64) {
	box, ok := geoRectFromPoints(rectangle, s.ctm)
	if !ok || !(s.ctm[1] == 0 && s.ctm[2] == 0 || s.ctm[0] == 0 && s.ctm[3] == 0) {
		s.clip = Rect{}
		return
	}
	s.clip = s.clip.common(box)
}

func (r Rect) common(other Rect) Rect {
	return Rect{max(r.X0, other.X0), max(r.Y0, other.Y0), min(r.X1, other.X1), min(r.Y1, other.Y1)}
}

func (r Rect) corners() [][2]float64 {
	return [][2]float64{{r.X0, r.Y0}, {r.X1, r.Y0}, {r.X1, r.Y1}, {r.X0, r.Y1}}
}

// mostlyShows reports whether the clipping path shows half of the box or more each way.
func (s *geoGraphicsState) mostlyShows(box Rect) bool {
	shown := box.common(s.clip)
	return shown.Width() >= box.Width()/2 && shown.Height() >= box.Height()/2
}

// --- Font Metrics & Simple-Font Decoding ---

type geoFontKey struct {
	ref  pdf.Ref
	idx  int // fallback index in ContentFacts.Fonts.Resources when font dict is direct
	page pdf.Ref
}

type geoFont struct {
	subtype      string
	cid          bool
	type3        bool
	vertical     bool
	ascent       float64
	descent      float64
	metricsKnown bool
	metricsWhy   string
	advances     map[uint32]float64
	firstChar    int
	lastChar     int
	hasWidths    bool
	defaultWidth float64
	missingWidth float64
	nominalWidth float64 // used for unembedded standard-14 fonts lacking /Widths
	type3ScaleX  float64

	// Simple-font encoding fallback when ToUnicode does not supply Unicode.
	encodingTable *[256]rune
	encodingName  string
	// ownCharacters says that the font has characters of its own (the Symbolic flag in ISO 32000-1,
	// Table 123), so the name of its encoding proves little.
	ownCharacters bool

	face *FontFace // nil when it is not known, and for a Type 3 font
}

func (f *geoFont) codeAdvance(code uint32, cid *int64) float64 {
	if f.cid {
		key := code
		if cid != nil && *cid >= 0 && *cid <= 65535 {
			key = uint32(*cid)
		}
		if w, ok := f.advances[key]; ok {
			return w
		}
		return f.defaultWidth
	}
	if f.hasWidths {
		if w, ok := f.advances[code]; ok {
			return w
		}
		return f.missingWidth
	}
	if f.nominalWidth > 0 {
		if code == 32 && f.nominalWidth != 0.6 {
			return 0.278
		}
		return f.nominalWidth
	}
	return f.missingWidth
}

// standard14Metrics holds the vertical metrics (ascent and descent as fractions of
// the font size) and a nominal horizontal advance of the standard 14 fonts, for
// unembedded fonts without a FontDescriptor or Widths. Ascent and descent are the
// upper and lower edge of FontBBox in Adobe's Core 14 AFM files; the notice of
// those files is in docs/adobe-core14-afm-license.md.
type standard14Metric struct {
	ascent, descent, nominal float64
}

var standard14Metrics = map[string]standard14Metric{
	"Helvetica":             {0.931, -0.225, 0.556},
	"Helvetica-Oblique":     {0.931, -0.225, 0.556},
	"Helvetica-Bold":        {0.962, -0.228, 0.556},
	"Helvetica-BoldOblique": {0.962, -0.228, 0.556},
	"Courier":               {0.805, -0.250, 0.600},
	"Courier-Bold":          {0.801, -0.250, 0.600},
	"Courier-BoldOblique":   {0.801, -0.250, 0.600},
	"Courier-Oblique":       {0.805, -0.250, 0.600},
	"Times-Roman":           {0.898, -0.218, 0.500},
	"Times-Italic":          {0.883, -0.217, 0.500},
	"Times-Bold":            {0.935, -0.218, 0.500},
	"Times-BoldItalic":      {0.921, -0.218, 0.500},
	"Symbol":                {1.010, -0.293, 0.549},
	"ZapfDingbats":          {0.820, -0.143, 0.788},
}

// --- Content Scanner ---

type geoCachedResources struct {
	val value
	why string
}

type geoPropKey struct {
	stream pdf.Ref
	name   string
}

type geoMarkedProps struct {
	alt             Entry
	actualText      Entry
	lang            *string
	altTextID       uint64
	actualTextID    uint64
	actualTextNonWS bool
}

type geoStringEntry struct {
	entry            Entry
	hasReadableNonWS bool
	textID           uint64
}

type geoCIDMetrics struct {
	ascent       float64
	descent      float64
	metricsKnown bool
	metricsWhy   string
	defaultWidth float64
	missingWidth float64
	advances     map[uint32]float64
}

type geoWidthTable struct {
	advances map[uint32]float64
	why      string
}

type geoFormStructParents struct {
	key *int64
	why string
}

type geoReader struct {
	*source
	g                 *ContentGeometry
	pt                *geoParentTree
	steps             pdf.ContentSteps
	content           *pdf.ContentFacts
	next              int
	ends              map[string]pdf.ContentDiagnostic
	fonts             map[geoFontKey]*geoFont
	cidMetrics        map[pdf.Ref]*geoCIDMetrics
	cidWidths         map[pdf.Ref]geoWidthTable
	xobjects          map[pdf.Ref]pdf.Ref
	resources         map[pdf.Ref]dict
	resCache          map[pdf.Ref]geoCachedResources
	propCache         map[geoPropKey]geoMarkedProps
	strings           map[stringKey]geoStringEntry
	nextTextID        uint64
	formStructParents map[pdf.Ref]geoFormStructParents
	pageItems         int
	totalText         int
}

func (r *geoReader) batches(pages []pdf.Page) *pageBatches {
	return newPageBatches(pages, &r.steps, func(batch []pdf.Page, content *pdf.ContentFacts, early bool) {
		r.content, r.next = content, 0
		r.ends = map[string]pdf.ContentDiagnostic{}
		for _, diag := range content.Diagnostics {
			if _, known := r.ends[diag.Path]; !known && diag.Position != nil {
				r.ends[diag.Path] = diag
			}
		}
		for _, page := range batch {
			pg := r.g.Pages[page.Index]
			if r.next >= len(content.Contexts) || content.Contexts[r.next].Page != page.ObjectRef {
				if early {
					pg.ContentWhy = WhyPageContentLimit
					pg.Truncated = true
				}
				continue
			}
			r.resources = map[pdf.Ref]dict{}
			r.resCache = map[pdf.Ref]geoCachedResources{}
			r.propCache = map[geoPropKey]geoMarkedProps{}
			r.pageItems = 0
			state := initialGeoGraphicsState()
			var open []*MarkedSequence
			active := map[pdf.Ref]bool{}
			itemCounter := 0
			r.scanContext(pg, state, &open, 0, active, &itemCounter, nil)
			if early && pg.ContentWhy == "" {
				pg.ContentWhy = WhyPageContentLimit
				pg.Truncated = true
			}
			// Finalize any still-open sequences (unclosed marked content).
			for len(open) > 0 && r.stopped() == nil {
				top := open[len(open)-1]
				open = open[:len(open)-1]
				r.finalizeSequence(top)
				if len(open) > 0 {
					r.appendNested(open[len(open)-1], top)
				}
			}
		}
	})
}

// finish returns the geometry. Leftover has the pages for which no steps were left.
func (r *geoReader) finish(leftover []pdf.Page) (*ContentGeometry, error) {
	if err := r.stopped(); err != nil {
		return nil, err
	}
	if len(leftover) > 0 {
		r.g.BudgetHit = true
		for _, page := range leftover {
			pg := r.g.Pages[page.Index]
			if pg.ContentWhy == "" {
				pg.ContentWhy = WhyPageContentLimit
			}
			pg.Truncated = true
		}
	}
	return r.g, nil
}

func (r *geoReader) scanContext(
	pg *PageGeometry,
	state geoGraphicsState,
	open *[]*MarkedSequence,
	depth int,
	active map[pdf.Ref]bool,
	itemCounter *int,
	formBoxOut *Rect,
) bool {
	c := &r.content.Contexts[r.next]
	r.next++

	baseOpenDepth := len(*open)
	data, ok := r.contextStreams(c)
	if !ok {
		pg.ContentWhy = cmp.Or(pg.ContentWhy, WhyPageContentUnread)
		r.skipChildForms(c)
		return false
	}

	var streamRef *pdf.Ref
	var streamKey pdf.Ref
	ownerKey, ownerKeyWhy := pg.StructParents, pg.StructParentsWhy
	if c.Form != nil {
		cp := *c.Form
		streamRef = &cp
		streamKey = cp
		ownerKey, ownerKeyWhy = r.readFormStructParents(cp)
	}

	var formHasBox bool
	var formBox Rect
	recordFormBox := func(b *Rect) {
		if b == nil {
			return
		}
		if !formHasBox {
			formBox = *b
			formHasBox = true
		} else {
			formBox = formBox.Union(*b)
		}
	}

	scanner := pdf.NewContentScanner(data, &r.steps.Left)
	var gStack []geoGraphicsState
	tm, tlm := geoIdentity(), geoIdentity()
	var curPath [][2]float64
	pathParts, clips := 0, false // of the current path
	endPath := func() {
		if clips {
			if pathParts != 1 || len(curPath) != 4 { // only one "re" gives these
				curPath = nil
			}
			state.clipTo(curPath)
		}
		curPath, pathParts, clips = curPath[:0], 0, false
	}
	var laterTextBoxWhy string

	markedIdx, textIdx, imageIdx := 0, 0, 0
	complete := c.Complete
	if !complete {
		pg.ContentWhy = cmp.Or(pg.ContentWhy, r.contextDiagnosticReason(c))
	}

scanLoop:
	for r.stopped() == nil {
		op, operands, more, err := scanner.NextFlat()
		r.steps.Left -= scanner.Values()
		if err != nil {
			if errors.Is(err, pdf.ErrContentBudget) {
				pg.ContentWhy = cmp.Or(pg.ContentWhy, WhyPageContentLimit)
				pg.Truncated = true
				r.g.BudgetHit = true
			} else {
				pg.ContentWhy = cmp.Or(pg.ContentWhy, WhyPageContentUnread)
			}
			complete = false
			break
		}
		if !more {
			break
		}

		switch op {
		case "q":
			gStack = append(gStack, state)
		case "Q":
			if len(gStack) == 0 {
				pg.ContentWhy = cmp.Or(pg.ContentWhy, WhyPageContentUnread)
				complete = false
				continue
			}
			state = gStack[len(gStack)-1]
			gStack = gStack[:len(gStack)-1]
		case "cm":
			if m, ok := sixFlatNumbers(operands); ok {
				state.ctm = geoMatrixMul(m, state.ctm)
			}
		case "w":
			if len(operands) == 1 && operands[0].IsNumber() {
				if v := operands[0].Number(); allFinite(v) && v >= 0 {
					state.lineWidth = v
				}
			}
		case "gs":
			if len(operands) == 1 && operands[0].Kind == pdf.KindName {
				r.applyExtGState(c, streamKey, scanner.Name(operands[0]), &state)
			}
		case "g", "rg", "k", "cs", "sc", "scn":
			state.setColor(op, operands, scanner)
		case "BT":
			tm, tlm = geoIdentity(), geoIdentity()
			laterTextBoxWhy = ""
		case "ET":
			laterTextBoxWhy = ""
		case "Tf":
			if len(operands) == 2 && operands[1].IsNumber() {
				if sz := operands[1].Number(); allFinite(sz) {
					state.fontSize = sz
				}
			}
		case "Tc":
			if len(operands) == 1 && operands[0].IsNumber() {
				if v := operands[0].Number(); allFinite(v) {
					state.charSpace = v
				}
			}
		case "Tw":
			if len(operands) == 1 && operands[0].IsNumber() {
				if v := operands[0].Number(); allFinite(v) {
					state.wordSpace = v
				}
			}
		case "Tz":
			if len(operands) == 1 && operands[0].IsNumber() {
				if v := operands[0].Number(); allFinite(v) {
					state.hScale = v
				}
			}
		case "TL":
			if len(operands) == 1 && operands[0].IsNumber() {
				if v := operands[0].Number(); allFinite(v) {
					state.leading = v
				}
			}
		case "Ts":
			if len(operands) == 1 && operands[0].IsNumber() {
				if v := operands[0].Number(); allFinite(v) {
					state.rise = v
				}
			}
		case "Tm":
			if m, ok := sixFlatNumbers(operands); ok {
				tm, tlm = m, m
				laterTextBoxWhy = ""
			}
		case "Td", "TD":
			if len(operands) == 2 && operands[0].IsNumber() && operands[1].IsNumber() {
				tx, ty := operands[0].Number(), operands[1].Number()
				if allFinite(tx, ty) {
					if op == "TD" {
						state.leading = -ty
					}
					tlm = geoMatrixMul(geoMatrix{1, 0, 0, 1, tx, ty}, tlm)
					tm = tlm
					laterTextBoxWhy = ""
				}
			}
		case "T*":
			tlm = geoMatrixMul(geoMatrix{1, 0, 0, 1, 0, -state.leading}, tlm)
			tm = tlm
			laterTextBoxWhy = ""

		case "BMC", "BDC":
			if markedIdx >= len(c.Marked) {
				pg.ContentWhy = cmp.Or(pg.ContentWhy, WhyPageContentUnread)
				complete = false
				break scanLoop
			}
			span := c.Marked[markedIdx]
			markedIdx++

			if len(pg.Sequences) >= maxGeoSequencesPerPage {
				pg.Truncated = true
				pg.ContentWhy = cmp.Or(pg.ContentWhy, WhyPageContentLimit)
				complete = false
				break scanLoop
			}
			var parent *MarkedSequence
			if len(*open) > 0 {
				parent = (*open)[len(*open)-1]
			}
			tag := string(span.Tag)
			seq := &MarkedSequence{
				Page:              pg.Page,
				Stream:            streamRef,
				SeqIndex:          len(pg.Sequences) + 1,
				Tag:               tag,
				Artifact:          span.Artifact || tag == "Artifact",
				UnderArtifact:     span.Artifact || tag == "Artifact" || (parent != nil && parent.UnderArtifact),
				StreamOwnerKey:    ownerKey,
				StreamOwnerKeyWhy: ownerKeyWhy,
				Parent:            parent,
				Alt:               Entry{State: Absent},
				ActualText:        Entry{State: Absent},
			}
			if span.MCID != nil {
				if *span.MCID < 0 || int64(int(*span.MCID)) != *span.MCID {
					seq.MCIDWhy = WhyBadMCID
				} else {
					seq.HasMCID = true
					seq.MCID = int(*span.MCID)
				}
			} else if span.MCIDSource.State != "absent" && span.MCIDSource.State != "null" && span.MCIDSource.State != "" {
				seq.MCIDWhy = WhyBadMCID
			}
			if op == "BDC" && len(operands) >= 2 {
				r.readMarkedPropertiesFlat(c, streamKey, scanner, operands[1], seq)
			}
			r.pt.resolveOwner(seq)
			pg.Sequences = append(pg.Sequences, seq)
			if seq.HasMCID {
				k := geoMCIDKey{page: pg.Page, stream: streamKey, mcid: seq.MCID}
				r.g.seqByKey[k] = append(r.g.seqByKey[k], seq)
				if seq.Stream != nil && !seq.UnderArtifact {
					if seq.Owner != nil {
						ok := geoOwnerMCIDKey{page: pg.Page, owner: seq.Owner, mcid: seq.MCID}
						r.g.ownerFormSeqs[ok] = append(r.g.ownerFormSeqs[ok], seq)
					} else if seq.OwnerState == Unknown && pg.UnknownFormOwnerWhy == "" {
						pg.UnknownFormOwnerWhy = cmp.Or(seq.OwnerWhy, WhyOwnerUnreadable)
					}
				}
			}
			*open = append(*open, seq)

		case "EMC":
			if len(*open) <= baseOpenDepth {
				pg.ContentWhy = cmp.Or(pg.ContentWhy, WhyPageContentUnread)
				complete = false
				break scanLoop
			}
			closed := (*open)[len(*open)-1]
			*open = (*open)[:len(*open)-1]
			closed.Closed = true
			r.finalizeSequence(closed)
			recordFormBox(closed.Box)
			if len(*open) > 0 {
				r.appendNested((*open)[len(*open)-1], closed)
			}

		case "Tj", "TJ", "'", "\"":
			if textIdx >= len(c.Text) {
				pg.ContentWhy = cmp.Or(pg.ContentWhy, WhyPageContentUnread)
				complete = false
				break scanLoop
			}
			span := c.Text[textIdx]
			textIdx++

			if op == "\"" && len(operands) == 3 {
				if operands[0].IsNumber() {
					if aw := operands[0].Number(); allFinite(aw) {
						state.wordSpace = aw
					}
				}
				if operands[1].IsNumber() {
					if ac := operands[1].Number(); allFinite(ac) {
						state.charSpace = ac
					}
				}
			}
			if op == "'" || op == "\"" {
				tlm = geoMatrixMul(geoMatrix{1, 0, 0, 1, 0, -state.leading}, tlm)
				tm = tlm
				laterTextBoxWhy = ""
			}
			if span.Font.Size != nil && allFinite(*span.Font.Size) {
				state.fontSize = *span.Font.Size
			}
			shownAt := tm
			item, newTm, boxWhy := r.processTextShow(pg, streamRef, c, span, op, scanner, operands, state, tm, laterTextBoxWhy, itemCounter)
			tm = newTm
			if boxWhy != "" && laterTextBoxWhy == "" {
				laterTextBoxWhy = boxWhy
			}
			if item != nil {
				item.Clipped = item.Box != nil && !state.mostlyShows(*item.Box)
				item.color = state.color
				r.addTextStyle(item, c.Page, span, geoMatrixMul(shownAt, state.ctm))
				recordFormBox(item.Box)
				if len(*open) > 0 {
					r.appendItem(pg, (*open)[len(*open)-1], *item)
				}
			}
			// The mode is not known after a Q without its q.
			if mode := span.RenderingMode.Value; mode == nil || mode.Integer == nil || *mode.Integer >= 4 {
				state.clip = Rect{} // the text joins the clipping path (ISO 32000-1, 9.3.6)
			}

		case "m", "l":
			pathParts++
			if len(operands) == 2 && operands[0].IsNumber() && operands[1].IsNumber() {
				x, y := operands[0].Number(), operands[1].Number()
				if allFinite(x, y) {
					curPath = append(curPath, [2]float64{x, y})
				}
			}
		case "c":
			pathParts++
			if len(operands) == 6 {
				for i := 0; i < 6; i += 2 {
					if operands[i].IsNumber() && operands[i+1].IsNumber() {
						x, y := operands[i].Number(), operands[i+1].Number()
						if allFinite(x, y) {
							curPath = append(curPath, [2]float64{x, y})
						}
					}
				}
			}
		case "v", "y":
			pathParts++
			if len(operands) == 4 {
				for i := 0; i < 4; i += 2 {
					if operands[i].IsNumber() && operands[i+1].IsNumber() {
						x, y := operands[i].Number(), operands[i+1].Number()
						if allFinite(x, y) {
							curPath = append(curPath, [2]float64{x, y})
						}
					}
				}
			}
		case "re":
			pathParts++
			if len(operands) == 4 && operands[0].IsNumber() && operands[1].IsNumber() && operands[2].IsNumber() && operands[3].IsNumber() {
				x, y, w, h := operands[0].Number(), operands[1].Number(), operands[2].Number(), operands[3].Number()
				if allFinite(x, y, w, h) {
					curPath = append(curPath, [2]float64{x, y}, [2]float64{x + w, y}, [2]float64{x + w, y + h}, [2]float64{x, y + h})
				}
			}
		case "h":
		case "W", "W*":
			clips = true // once the path ends
		case "n":
			endPath()
		case "S", "s", "f", "F", "f*", "B", "B*", "b", "b*":
			// Empty-path paint (e.g. "f s", "re f h") is a harmless no-op.
			if len(curPath) > 0 {
				item := r.paintPath(pg, streamRef, op, curPath, state, itemCounter)
				recordFormBox(item.Box)
				if len(*open) > 0 {
					r.appendItem(pg, (*open)[len(*open)-1], item)
				}
			}
			endPath()
		case "sh":
			// Shading paints within the current clipping path or shading BBox.
			if len(*open) > 0 {
				*itemCounter++
				item := PaintedItem{
					Kind:   ItemShading,
					Page:   pg.Page,
					Stream: streamRef,
					Index:  *itemCounter,
				}
				if len(operands) == 1 && operands[0].Kind == pdf.KindName {
					if box := r.shadingBox(c, streamKey, scanner.Name(operands[0]), state.ctm); box != nil {
						item.Box = box
						recordFormBox(box)
					}
				}
				r.appendItem(pg, (*open)[len(*open)-1], item)
			}
		case "ID":
			if imageIdx >= c.InlineImages {
				pg.ContentWhy = cmp.Or(pg.ContentWhy, WhyPageContentUnread)
				complete = false
				break scanLoop
			}
			imageIdx++
			entries := map[string]pdf.SyntaxValue{}
			for i := 0; i+1 < len(operands); i += 2 {
				if operands[i].Kind == pdf.KindName {
					entries[scanner.Name(operands[i])] = scanner.SyntaxValue(operands[i+1])
				}
			}
			if _, err := scanner.InlineImageData(entries); err != nil {
				pg.ContentWhy = cmp.Or(pg.ContentWhy, WhyPageContentUnread)
				complete = false
				break scanLoop
			}
		case "EI":
			item := r.paintUnitImage(pg, streamRef, state.ctm, itemCounter)
			recordFormBox(item.Box)
			if len(*open) > 0 {
				r.appendItem(pg, (*open)[len(*open)-1], item)
			}
		case "Do":
			if len(operands) != 1 || operands[0].Kind != pdf.KindName {
				pg.ContentWhy = cmp.Or(pg.ContentWhy, WhyPageContentUnread)
				complete = false
				break scanLoop
			}
			if !r.handleDo(pg, c, streamKey, streamRef, scanner.Name(operands[0]), state, open, depth, active, itemCounter, recordFormBox) && len(*open) > 0 {
				top := (*open)[len(*open)-1]
				top.ItemsWhy = cmp.Or(top.ItemsWhy, pg.ContentWhy, WhyPageContentUnread)
			}
		}
	}

	// Close any sequences opened inside this form that were not closed before form end.
	if len(*open) > baseOpenDepth && c.Form != nil {
		pg.ContentWhy = cmp.Or(pg.ContentWhy, WhyPageContentUnread)
		complete = false
		for len(*open) > baseOpenDepth {
			top := (*open)[len(*open)-1]
			*open = (*open)[:len(*open)-1]
			r.finalizeSequence(top)
			recordFormBox(top.Box)
			if len(*open) > 0 {
				r.appendNested((*open)[len(*open)-1], top)
			}
		}
	}

	r.skipChildForms(c)
	if formBoxOut != nil && formHasBox {
		*formBoxOut = formBox
	}
	return complete
}

func (r *geoReader) skipChildForms(c *pdf.ContentContext) {
	prefix := c.Path + "/forms/"
	for r.next < len(r.content.Contexts) && strings.HasPrefix(r.content.Contexts[r.next].Path, prefix) {
		r.next++
	}
}

func (r *geoReader) contextStreams(c *pdf.ContentContext) ([]byte, bool) {
	end := r.ends[c.Path].Position
	if c.Complete {
		end = nil
	} else if end == nil {
		return nil, false
	}
	if c.Form != nil && len(c.Streams) == 0 {
		return nil, false
	}
	var data []byte
	for i, s := range c.Streams {
		if s.Start < 0 || s.Length < 0 || s.Start+s.Length > len(c.Data) {
			return nil, false
		}
		part := c.Data[s.Start : s.Start+s.Length]
		if end != nil && i == end.Segment {
			return append(data, part[:min(end.Offset, len(part))]...), true
		}
		data = append(append(data, part...), '\n')
	}
	return data, true
}

func (r *geoReader) contextDiagnosticReason(c *pdf.ContentContext) string {
	for _, d := range r.content.Diagnostics {
		if d.Path == c.Path || strings.HasPrefix(d.Path, c.Path+"/") {
			switch {
			case strings.Contains(d.Code, "limit"):
				return WhyPageContentLimit
			case strings.Contains(d.Code, "cycle") || strings.Contains(d.Code, "recursion"):
				return WhyFormRecursion
			}
		}
	}
	return WhyPageContentUnread
}

func (r *geoReader) appendItem(pg *PageGeometry, seq *MarkedSequence, item PaintedItem) {
	if r.pageItems >= maxGeoItemsPerPage {
		pg.Truncated = true
		pg.ContentWhy = cmp.Or(pg.ContentWhy, WhyPageContentLimit)
		seq.ItemsWhy = cmp.Or(seq.ItemsWhy, WhyPageContentLimit)
		return
	}
	r.pageItems++
	seq.Items = append(seq.Items, item)
}

func (r *geoReader) appendNested(parent, child *MarkedSequence) {
	parent.Items = append(parent.Items, PaintedItem{
		Kind:   ItemNestedSequence,
		Page:   child.Page,
		Stream: child.Stream,
		Box:    child.Box,
		BoxWhy: child.BoxWhy,
		Nested: child,
	})
}

// handleDo paints an XObject. It reports false when it could not read all of its content.
func (r *geoReader) handleDo(
	pg *PageGeometry,
	c *pdf.ContentContext,
	streamKey pdf.Ref,
	streamRef *pdf.Ref,
	name string,
	state geoGraphicsState,
	open *[]*MarkedSequence,
	depth int,
	active map[pdf.Ref]bool,
	itemCounter *int,
	recordFormBox func(*Rect),
) bool {
	objRef := r.resolveXObjectRef(c, streamKey, name)
	if objRef == (pdf.Ref{}) {
		pg.ContentWhy = cmp.Or(pg.ContentWhy, WhyPageContentUnread)
		return false
	}
	v, why := r.resolve(reference(objRef), "stream")
	if why != "" || v.Kind != "stream" {
		pg.ContentWhy = cmp.Or(pg.ContentWhy, cmp.Or(why, WhyPageContentUnread))
		return false
	}
	d := r.newDict(v)
	subtype, stWhy := r.get(d, "Subtype", "name")
	if stWhy != "" || subtype.Kind != "name" {
		pg.ContentWhy = cmp.Or(pg.ContentWhy, cmp.Or(stWhy, WhyPageContentUnread))
		return false
	}

	switch subtype.Name {
	case "Image":
		item := r.paintUnitImage(pg, streamRef, state.ctm, itemCounter)
		if item.Box != nil {
			r.recordXObjectBox(pg.Page, objRef, *item.Box)
			recordFormBox(item.Box)
		}
		if len(*open) > 0 {
			r.appendItem(pg, (*open)[len(*open)-1], item)
		}
	case "Form":
		// Check if PageContent emitted a child context for this Form XObject.
		hasChildCtx := r.next < len(r.content.Contexts) &&
			r.content.Contexts[r.next].Form != nil &&
			*r.content.Contexts[r.next].Form == objRef &&
			strings.HasPrefix(r.content.Contexts[r.next].Path, c.Path+"/forms/")
		if active[objRef] {
			pg.ContentWhy = cmp.Or(pg.ContentWhy, WhyFormRecursion)
			if hasChildCtx {
				skipped := &r.content.Contexts[r.next]
				r.next++
				r.skipChildForms(skipped)
			}
			return false
		}
		if depth >= maxGeoFormDepth {
			pg.ContentWhy = cmp.Or(pg.ContentWhy, WhyFormDepthLimit)
			if hasChildCtx {
				skipped := &r.content.Contexts[r.next]
				r.next++
				r.skipChildForms(skipped)
			}
			return false
		}
		if !hasChildCtx {
			pg.ContentWhy = cmp.Or(pg.ContentWhy, WhyPageContentUnread)
			return false
		}
		formMatrix := geoIdentity()
		if matVal, mWhy := r.get(d, "Matrix", "array"); mWhy != "" {
			pg.ContentWhy = cmp.Or(pg.ContentWhy, mWhy)
		} else if matVal.Kind == "array" {
			if m, ok := sixNumbersResolved(r.source, matVal.Array); ok {
				formMatrix = m
			} else {
				pg.ContentWhy = cmp.Or(pg.ContentWhy, WhyWrongType)
			}
		}
		// ISO 32000-1, 8.10.1: save graphics state around Do and concatenate Form Matrix with CTM.
		formState := state
		formState.ctm = geoMatrixMul(formMatrix, state.ctm)
		bbox, _ := r.get(d, "BBox", "array")
		area, hasArea := readRectArray(r.source, bbox.Array)
		if hasArea {
			formState.clipTo(area.corners())
		} else {
			formState.clipTo(nil)
		}
		active[objRef] = true
		var subBox Rect
		subBox.X0 = math.NaN()
		complete := r.scanContext(pg, formState, open, depth+1, active, itemCounter, &subBox)
		delete(active, objRef)
		if !math.IsNaN(subBox.X0) {
			r.recordXObjectBox(pg.Page, objRef, subBox)
			recordFormBox(&subBox)
		} else if hasArea {
			if transformed, ok := geoRectFromPoints(area.corners(), formState.ctm); ok {
				r.recordXObjectBox(pg.Page, objRef, transformed)
			}
		}
		return complete
	}
	return true
}

func (r *geoReader) recordXObjectBox(page int, ref pdf.Ref, box Rect) {
	k := geoXObjectKey{page: page, ref: ref}
	if prev, ok := r.g.xobjectBoxes[k]; ok {
		r.g.xobjectBoxes[k] = prev.Union(box)
	} else {
		r.g.xobjectBoxes[k] = box
	}
}

func (r *geoReader) readFormStructParents(ref pdf.Ref) (*int64, string) {
	if cached, ok := r.formStructParents[ref]; ok {
		return cached.key, cached.why
	}
	v, why := r.resolve(reference(ref), "stream")
	if why != "" || v.Kind != "stream" {
		res := geoFormStructParents{why: cmp.Or(why, WhyUnreadable)}
		r.formStructParents[ref] = res
		return res.key, res.why
	}
	sp, spWhy := r.get(r.newDict(v), "StructParents", "integer")
	if spWhy != "" {
		res := geoFormStructParents{why: spWhy}
		r.formStructParents[ref] = res
		return res.key, res.why
	}
	var res geoFormStructParents
	if sp.Integer != nil {
		val := *sp.Integer
		res.key = &val
	}
	r.formStructParents[ref] = res
	return res.key, res.why
}

func (r *geoReader) cachedResourcesOf(page, streamKey pdf.Ref) (value, string) {
	if cached, ok := r.resCache[streamKey]; ok {
		return cached.val, cached.why
	}
	res, why := r.resourcesOf(page, streamKey)
	r.resCache[streamKey] = geoCachedResources{val: res, why: why}
	return res, why
}

func (r *geoReader) resolveXObjectRef(c *pdf.ContentContext, streamKey pdf.Ref, name string) pdf.Ref {
	xobjs := r.xobjectDict(c, streamKey)
	raw := xobjs.entries[name]
	if raw.Ref == nil || xobjs.duplicates[name] {
		return pdf.Ref{}
	}
	if cached, ok := r.xobjects[*raw.Ref]; ok {
		return cached
	}
	var resolved pdf.Ref
	if v, why := r.resolve(raw, "stream"); why == "" && v.Kind == "stream" && v.ref != nil {
		resolved = *v.ref
	}
	r.xobjects[*raw.Ref] = resolved
	return resolved
}

func (r *geoReader) xobjectDict(c *pdf.ContentContext, streamKey pdf.Ref) dict {
	if cached, ok := r.resources[streamKey]; ok {
		return cached
	}
	res, _ := r.cachedResourcesOf(c.Page, streamKey)
	xo, _ := r.get(r.newDict(res), "XObject", "dictionary")
	d := r.newDict(xo)
	r.resources[streamKey] = d
	return d
}

func (r *geoReader) applyExtGState(c *pdf.ContentContext, streamKey pdf.Ref, name string, state *geoGraphicsState) {
	res, why := r.cachedResourcesOf(c.Page, streamKey)
	if why != "" || res.Kind != "dictionary" {
		return
	}
	gsDict, why := r.get(r.newDict(res), "ExtGState", "dictionary")
	if why != "" || gsDict.Kind != "dictionary" {
		return
	}
	gs, why := r.get(r.newDict(gsDict), name, "dictionary")
	if why != "" || gs.Kind != "dictionary" {
		return
	}
	d := r.newDict(gs)
	if lw, lwWhy := r.get(d, "LW"); lwWhy == "" {
		if v, ok := syntaxNumber(lw.SyntaxValue); ok && allFinite(v) && v >= 0 {
			state.lineWidth = v
		}
	}
	if fontArr, fWhy := r.get(d, "Font", "array"); fWhy == "" && len(fontArr.Array) == 2 {
		if szVal, sWhy := r.resolve(fontArr.Array[1]); sWhy == "" {
			if sz, ok := syntaxNumber(szVal.SyntaxValue); ok && allFinite(sz) {
				state.fontSize = sz
			}
		}
	}
}

func (r *geoReader) shadingBox(c *pdf.ContentContext, streamKey pdf.Ref, name string, ctm geoMatrix) *Rect {
	res, why := r.cachedResourcesOf(c.Page, streamKey)
	if why != "" || res.Kind != "dictionary" {
		return nil
	}
	shDict, why := r.get(r.newDict(res), "Shading", "dictionary")
	if why != "" || shDict.Kind != "dictionary" {
		return nil
	}
	sh, why := r.get(r.newDict(shDict), name, "dictionary", "stream")
	if why != "" || (sh.Kind != "dictionary" && sh.Kind != "stream") {
		return nil
	}
	bboxVal, why := r.get(r.newDict(sh), "BBox", "array")
	if why != "" || bboxVal.Kind != "array" {
		return nil
	}
	rect, ok := readRectArray(r.source, bboxVal.Array)
	if !ok {
		return nil
	}
	box, ok := geoRectFromPoints([][2]float64{
		{rect.X0, rect.Y0}, {rect.X1, rect.Y0}, {rect.X1, rect.Y1}, {rect.X0, rect.Y1},
	}, ctm)
	if !ok {
		return nil
	}
	return &box
}

func (r *geoReader) readMarkedPropertiesFlat(c *pdf.ContentContext, streamKey pdf.Ref, scanner *pdf.ContentScanner, propOperand pdf.ContentValue, seq *MarkedSequence) {
	switch propOperand.Kind {
	case pdf.KindDict:
		_, hasAlt := scanner.DictEntry(propOperand, "Alt")
		_, hasAct := scanner.DictEntry(propOperand, "ActualText")
		_, hasLang := scanner.DictEntry(propOperand, "Lang")
		if !hasAlt && !hasAct && !hasLang {
			return
		}
		r.readMarkedProperties(c, streamKey, scanner.SyntaxValue(propOperand), seq)
	case pdf.KindName:
		r.readMarkedProperties(c, streamKey, scanner.SyntaxValue(propOperand), seq)
	}
}

func (r *geoReader) readMarkedProperties(c *pdf.ContentContext, streamKey pdf.Ref, propOperand pdf.SyntaxValue, seq *MarkedSequence) {
	switch propOperand.Kind {
	case "dictionary":
		d := r.newDict(value{SyntaxValue: propOperand})
		alt := r.decodeStringEntry(d, "Alt")
		act := r.decodeStringEntry(d, "ActualText")
		seq.Alt, seq.altTextID = alt.entry, alt.textID
		seq.ActualText, seq.actualTextID, seq.actualTextNonWS = act.entry, act.textID, act.hasReadableNonWS
		seq.lang = r.markedLanguage(d)
	case "name":
		pk := geoPropKey{stream: streamKey, name: propOperand.Name}
		if cached, ok := r.propCache[pk]; ok {
			seq.Alt, seq.altTextID = cached.alt, cached.altTextID
			seq.ActualText, seq.actualTextID, seq.actualTextNonWS = cached.actualText, cached.actualTextID, cached.actualTextNonWS
			seq.lang = cached.lang
			return
		}
		res, rWhy := r.cachedResourcesOf(c.Page, streamKey)
		if rWhy != "" || res.Kind != "dictionary" {
			return
		}
		props, pWhy := r.get(r.newDict(res), "Properties", "dictionary")
		if pWhy != "" || props.Kind != "dictionary" {
			return
		}
		propVal, why := r.get(r.newDict(props), propOperand.Name, "dictionary")
		if why != "" || propVal.Kind != "dictionary" {
			return
		}
		d := r.newDict(propVal)
		alt := r.decodeStringEntry(d, "Alt")
		act := r.decodeStringEntry(d, "ActualText")
		mp := geoMarkedProps{
			alt:             alt.entry,
			actualText:      act.entry,
			altTextID:       alt.textID,
			actualTextID:    act.textID,
			actualTextNonWS: act.hasReadableNonWS,
			lang:            r.markedLanguage(d),
		}
		r.propCache[pk] = mp
		seq.Alt, seq.altTextID = mp.alt, mp.altTextID
		seq.ActualText, seq.actualTextID, seq.actualTextNonWS = mp.actualText, mp.actualTextID, mp.actualTextNonWS
		seq.lang = mp.lang
	}
}

// markedLanguage reads a Lang entry. It keeps a few letters, so it does not count as text that was
// read, and classifyLanguage has a limit of its own.
func (r *geoReader) markedLanguage(d dict) *string {
	v, why := r.get(d, "Lang", "string")
	if why == "" && v.Kind == "" {
		return nil
	}
	primary := ""
	if why == "" {
		primary = strings.Clone(classifyLanguage(v.Bytes).Primary)
	}
	return &primary
}

func (r *geoReader) decodeStringEntry(d dict, key string) geoStringEntry {
	v, why := r.get(d, key, "string")
	switch {
	case why != "":
		return geoStringEntry{entry: Entry{Why: why}}
	case v.Kind == "":
		return geoStringEntry{entry: Entry{State: Absent}}
	}
	var sk stringKey
	cache := false
	switch {
	case v.ref != nil:
		sk, cache = stringKey{ref: *v.ref, text: true}, true
	case len(v.Bytes) > 0:
		sk, cache = stringKey{ptr: &v.Bytes[0], n: len(v.Bytes), text: true}, true
	}
	if cache {
		if known, ok := r.strings[sk]; ok {
			return known
		}
	}
	if r.totalText >= maxGeoText || len(v.Bytes) > maxGeoText-r.totalText {
		r.g.BudgetHit = true
		return geoStringEntry{entry: Entry{State: Unknown, Why: WhyPageContentLimit}}
	}
	entry := Entry{State: Present}
	decoded, err := pdf.DecodeTextString(v.Bytes)
	if err != nil {
		entry.Value = decodeDamaged(v.Bytes)
		entry.Why = WhyBadText
	} else {
		entry.Value = strings.ReplaceAll(decoded.Text, "\u0000", "")
	}
	entry.Readable = strings.ContainsFunc(entry.Value, readable)
	r.totalText += len(entry.Value)
	r.nextTextID++
	res := geoStringEntry{
		entry:            entry,
		hasReadableNonWS: entry.Readable || hasGeoReadableNonWS(entry.Value),
		textID:           r.nextTextID,
	}
	if cache {
		r.strings[sk] = res
	}
	return res
}

func hasGeoReadableNonWS(s string) bool {
	for _, r := range s {
		if r != utf8.RuneError && !unicode.IsSpace(r) {
			return true
		}
	}
	return false
}

func hasGeoNonWS(s string) bool {
	for _, r := range s {
		if !unicode.IsSpace(r) {
			return true
		}
	}
	return false
}

func (r *geoReader) paintPath(pg *PageGeometry, streamRef *pdf.Ref, op string, points [][2]float64, state geoGraphicsState, itemCounter *int) PaintedItem {
	*itemCounter++
	item := PaintedItem{
		Kind:   ItemPath,
		Page:   pg.Page,
		Stream: streamRef,
		Index:  *itemCounter,
	}
	x0, y0 := points[0][0], points[0][1]
	x1, y1 := x0, y0
	for _, pt := range points[1:] {
		x0 = min(x0, pt[0])
		y0 = min(y0, pt[1])
		x1 = max(x1, pt[0])
		y1 = max(y1, pt[1])
	}
	switch op {
	case "S", "s", "B", "b", "B*", "b*":
		half := state.lineWidth / 2
		x0 -= half
		y0 -= half
		x1 += half
		y1 += half
	}
	box, ok := geoRectFromPoints([][2]float64{{x0, y0}, {x1, y0}, {x1, y1}, {x0, y1}}, state.ctm)
	if !ok {
		item.BoxWhy = WhyPathBoxInvalid
		return item
	}
	item.Box = &box
	return item
}

func (r *geoReader) paintUnitImage(pg *PageGeometry, streamRef *pdf.Ref, ctm geoMatrix, itemCounter *int) PaintedItem {
	*itemCounter++
	item := PaintedItem{
		Kind:   ItemImage,
		Page:   pg.Page,
		Stream: streamRef,
		Index:  *itemCounter,
	}
	box, ok := geoRectFromPoints([][2]float64{{0, 0}, {1, 0}, {1, 1}, {0, 1}}, ctm)
	if !ok {
		item.BoxWhy = WhyImageBoxInvalid
		return item
	}
	item.Box = &box
	return item
}

// processTextShow decodes text and computes the bounding box in page user space
// for one Tj, TJ, ', or " operator. Adjacent strings inside TJ are paired 1-to-1
// with span.Strings while kerning adjustments advance the text matrix accurately.
func (r *geoReader) processTextShow(
	pg *PageGeometry,
	streamRef *pdf.Ref,
	c *pdf.ContentContext,
	span pdf.TextSpan,
	op string,
	scanner *pdf.ContentScanner,
	operands []pdf.ContentValue,
	state geoGraphicsState,
	tm geoMatrix,
	laterBoxWhy string,
	itemCounter *int,
) (*PaintedItem, geoMatrix, string) {
	// Resolve font facts.
	var font *geoFont
	var fontWhy string
	if span.Font.Resource != nil && *span.Font.Resource < len(r.content.Fonts.Resources) {
		font, fontWhy = r.loadFont(c.Page, *span.Font.Resource)
	} else {
		fontWhy = WhyFontMetricsMissing
	}

	// Build segments matching span.Strings 1-to-1.
	type tjSegment struct {
		codes      pdf.TextCodes
		preAdjust  float64
		postAdjust float64
	}
	var segments []tjSegment
	trailingAdjust := 0.0
	if op == "TJ" && len(operands) == 1 && operands[0].Kind == pdf.KindArray {
		// As the content reader does: adjacent strings merge into one segment; numbers between them adjust Tm.
		strIdx := 0
		pending := 0.0
		inString := false
		flush := func(post float64) {
			if strIdx < len(span.Strings) {
				segments = append(segments, tjSegment{
					codes:      span.Strings[strIdx],
					preAdjust:  pending,
					postAdjust: post,
				})
				strIdx++
			}
			pending = 0
			inString = false
		}
		for _, el := range scanner.Items(operands[0]) {
			switch el.Kind {
			case pdf.KindString:
				inString = true
			case pdf.KindInt, pdf.KindReal:
				adj := el.Number()
				if !allFinite(adj) {
					adj = 0
				}
				if inString {
					flush(adj)
				} else {
					pending += adj
				}
			}
		}
		if inString {
			flush(0)
		} else if pending != 0 {
			// Save trailing kerning adjustment to apply to Tm after all queued
			// string segments have been positioned.
			trailingAdjust = pending
		}
	} else if len(span.Strings) > 0 {
		segments = append(segments, tjSegment{codes: span.Strings[0]})
	}

	var textBuf strings.Builder
	var textWhy string
	doubtful := false
	var unionBox *Rect
	boxWhy := laterBoxWhy
	if fontWhy != "" && boxWhy == "" {
		boxWhy = fontWhy
	}
	if font != nil && font.vertical && boxWhy == "" {
		boxWhy = WhyVerticalWriting
	}
	if font != nil && !font.metricsKnown && boxWhy == "" {
		boxWhy = cmp.Or(font.metricsWhy, WhyFontMetricsMissing)
	}

	hasCodes := false
	for _, seg := range segments {
		if seg.preAdjust != 0 {
			move := -seg.preAdjust / 1000.0 * state.fontSize * state.hScale / 100.0
			tm = geoMatrixMul(geoMatrix{1, 0, 0, 1, move, 0}, tm)
		}
		if !seg.codes.Complete {
			if textWhy == "" {
				textWhy = WhyBadText
			}
			if boxWhy == "" {
				boxWhy = WhyBadText
			}
		}
		if len(seg.codes.Codes) > 0 {
			hasCodes = true
		}

		// Decode text for this segment.
		for _, code := range seg.codes.Codes {
			if r.totalText >= maxGeoText {
				textWhy = WhyPageContentLimit
				r.g.BudgetHit = true
				break
			}
			s, ok := decodeCode(font, code)
			if !ok {
				if textWhy == "" {
					textWhy = WhyBadText
				}
				continue
			}
			doubtful = doubtful || font.showsOther(code, s)
			if s != "" {
				r.totalText += len(s)
				textBuf.WriteString(s)
			}
		}

		// Compute bounding box and advance for this segment.
		if len(seg.codes.Codes) > 0 {
			if font != nil && font.metricsKnown && !font.vertical && boxWhy == "" {
				advSum := 0.0
				spaces := 0
				nonFinalSpaces := 0
				for i, code := range seg.codes.Codes {
					val := codeBytesToUint32(code.Bytes)
					advSum += font.codeAdvance(val, code.CID)
					if len(code.Bytes) == 1 && code.Bytes[0] == 32 {
						spaces++
						if i != len(seg.codes.Codes)-1 {
							nonFinalSpaces++
						}
					}
				}
				n := len(seg.codes.Codes)
				runWidth := 0.0
				if state.fontSize != 0 {
					runWidth = (advSum*state.fontSize + float64(n-1)*state.charSpace + float64(nonFinalSpaces)*state.wordSpace) / state.fontSize
				}
				sizeMat := geoMatrix{state.fontSize * state.hScale / 100.0, 0, 0, state.fontSize, 0, state.rise}
				runMat := geoMatrixMul(geoMatrixMul(sizeMat, tm), state.ctm)
				b, ok := geoRectFromPoints([][2]float64{
					{0, font.descent},
					{runWidth, font.descent},
					{runWidth, font.ascent},
					{0, font.ascent},
				}, runMat)
				if !ok {
					boxWhy = WhyTextBoxInvalid
				} else if unionBox == nil {
					unionBox = &b
				} else {
					u := unionBox.Union(b)
					unionBox = &u
				}
				advance := ((advSum-seg.postAdjust/1000.0)*state.fontSize + float64(n)*state.charSpace + float64(spaces)*state.wordSpace) * state.hScale / 100.0
				tm = geoMatrixMul(geoMatrix{1, 0, 0, 1, advance, 0}, tm)
			} else {
				// Keep moving Tm when metrics are missing, and poison later boxes in this BT..ET.
				if boxWhy == "" {
					boxWhy = WhyFontMetricsMissing
				}
				fallbackAdv := (float64(len(seg.codes.Codes))*0.5 - seg.postAdjust/1000.0) * state.fontSize * state.hScale / 100.0
				tm = geoMatrixMul(geoMatrix{1, 0, 0, 1, fallbackAdv, 0}, tm)
			}
		} else if seg.postAdjust != 0 {
			move := -seg.postAdjust / 1000.0 * state.fontSize * state.hScale / 100.0
			tm = geoMatrixMul(geoMatrix{1, 0, 0, 1, move, 0}, tm)
		}
	}

	if trailingAdjust != 0 {
		move := -trailingAdjust / 1000.0 * state.fontSize * state.hScale / 100.0
		tm = geoMatrixMul(geoMatrix{1, 0, 0, 1, move, 0}, tm)
	}

	if !hasCodes && textWhy == "" {
		return nil, tm, ""
	}
	*itemCounter++
	textStr := textBuf.String()
	item := &PaintedItem{
		Kind:             ItemTextRun,
		Page:             pg.Page,
		Stream:           streamRef,
		Index:            *itemCounter,
		Box:              unionBox,
		BoxWhy:           boxWhy,
		Text:             textStr,
		TextWhy:          textWhy,
		TextDoubtful:     doubtful,
		HasReadableNonWS: hasGeoReadableNonWS(textStr),
		HasNonWS:         hasGeoNonWS(textStr),
	}
	if item.BoxWhy != "" {
		item.Box = nil
	}
	return item, tm, boxWhy
}

// geoTextAccum accumulates sequence text without allocating for single-piece
// sequences, and charges multi-piece concatenations against maxGeoText so
// repeated nested copies stay bounded in time and memory.
type geoTextAccum struct {
	first   string
	firstID uint64
	hasText bool
	multi   bool
	buf     strings.Builder
	why     string
}

func (a *geoTextAccum) add(r *geoReader, s string, id uint64) {
	if s == "" {
		return
	}
	if !a.hasText {
		a.first = s
		a.firstID = id
		a.hasText = true
		return
	}
	if !a.multi {
		a.multi = true
		a.firstID = 0
		if !a.writeBounded(r, a.first) {
			return
		}
	}
	a.writeBounded(r, s)
}

func (a *geoTextAccum) writeBounded(r *geoReader, s string) bool {
	if r.totalText >= maxGeoText {
		if a.why == "" {
			a.why = WhyPageContentLimit
		}
		r.g.BudgetHit = true
		return false
	}
	avail := maxGeoText - r.totalText
	if len(s) <= avail {
		a.buf.WriteString(s)
		r.totalText += len(s)
		return true
	}
	// Trim to UTF-8 rune boundary within remaining budget.
	cut := avail
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	if cut > 0 {
		a.buf.WriteString(s[:cut])
	}
	r.totalText = maxGeoText
	if a.why == "" {
		a.why = WhyPageContentLimit
	}
	r.g.BudgetHit = true
	return false
}

func (a *geoTextAccum) value() string {
	if !a.hasText {
		return ""
	}
	if !a.multi {
		return a.first
	}
	return a.buf.String()
}

// finalizeSequence folds child items into MarkedSequence's Box, CollectionText,
// MarkedText, HasVisualNonText, and own-content equivalents.
func (r *geoReader) finalizeSequence(seq *MarkedSequence) {
	if r.stopped() != nil {
		return
	}
	var box *Rect
	var boxWhy string
	var colText geoTextAccum
	var colWhy string
	var colReadableNonWS bool
	var colNonWS bool
	var hasVisual bool
	var hasIncludedNested bool

	mergeRect := func(dst **Rect, src *Rect) {
		if src == nil {
			return
		}
		if *dst == nil {
			cp := *src
			*dst = &cp
		} else {
			u := (*dst).Union(*src)
			*dst = &u
		}
	}

	for _, item := range seq.Items {
		if r.stopped() != nil {
			return
		}
		switch item.Kind {
		case ItemTextRun:
			if item.BoxWhy != "" && boxWhy == "" {
				boxWhy = item.BoxWhy
			}
			if boxWhy == "" {
				mergeRect(&box, item.Box)
			}
			if item.TextWhy != "" && colWhy == "" {
				colWhy = item.TextWhy
			}
			colText.add(r, item.Text, 0)
			if item.HasReadableNonWS {
				colReadableNonWS = true
			}
			if item.HasNonWS {
				colNonWS = true
			}

		case ItemPath, ItemImage, ItemShading:
			hasVisual = true
			if item.BoxWhy != "" && boxWhy == "" {
				boxWhy = item.BoxWhy
			}
			if boxWhy == "" {
				mergeRect(&box, item.Box)
			}

		case ItemNestedSequence:
			child := item.Nested
			if child == nil || child.Artifact {
				continue
			}
			// Exclude a nested MCID sequence only when ParentTree gives it its own
			// distinct structure owner. Same-owner nested MCID sequences fold into
			// the parent, unowned MCID sequences fold into the parent, and unknown
			// ownership propagates undecided.
			if child.HasMCID {
				switch child.OwnerState {
				case Present:
					if !child.HasSameOwnerEnclosingMCID() {
						continue
					}
				case Unknown:
					why := cmp.Or(child.OwnerWhy, WhyOwnerUnreadable)
					if boxWhy == "" {
						boxWhy = why
					}
					if colWhy == "" {
						colWhy = why
					}
					continue
				}
			} else if child.MCIDWhy != "" {
				if boxWhy == "" {
					boxWhy = child.MCIDWhy
				}
				if colWhy == "" {
					colWhy = child.MCIDWhy
				}
				continue
			}

			hasIncludedNested = true
			if child.BoxWhy != "" && boxWhy == "" {
				boxWhy = child.BoxWhy
			}
			if boxWhy == "" {
				mergeRect(&box, child.Box)
			}
			if child.CollectionTextWhy != "" && colWhy == "" {
				colWhy = child.CollectionTextWhy
			}
			colText.add(r, child.CollectionText, 0)
			if child.OwnHasNonWS {
				colNonWS = true
			}
			if child.HasVisualNonText {
				hasVisual = true
			}
		}
	}

	if colWhy == "" {
		colWhy = colText.why
	}
	if boxWhy != "" {
		box = nil
	}
	seq.Box, seq.BoxWhy = box, boxWhy
	seq.CollectionText, seq.CollectionTextWhy = colText.value(), colWhy
	seq.HasVisualNonText = hasVisual
	seq.OwnBox, seq.OwnBoxWhy = box, boxWhy
	seq.OwnText, seq.OwnTextWhy = seq.CollectionText, seq.CollectionTextWhy
	seq.OwnHasNonWS = colNonWS
	seq.OwnHasVisualNonText = hasVisual

	// Compute MarkedText: readable /Alt > undecodable/unknown /Alt > readable /ActualText >
	// undecodable/unknown /ActualText > explicit empty /ActualText > descendant text.
	// Empty or whitespace-only /Alt counts as absent and does not hide visible text.
	switch {
	case seq.Alt.Readable:
		seq.MarkedText = seq.Alt.Value
		seq.MarkedTextID = seq.altTextID
		seq.MarkedHasReadableNonWS = true
	case seq.Alt.Why != "":
		seq.MarkedTextWhy = seq.Alt.Why
	case seq.ActualText.Readable:
		seq.MarkedText = seq.ActualText.Value
		seq.MarkedTextID = seq.actualTextID
		seq.MarkedHasReadableNonWS = true
	case seq.ActualText.Why != "":
		seq.MarkedTextWhy = seq.ActualText.Why
	case seq.ActualText.State == Present:
		seq.MarkedText = seq.ActualText.Value
		seq.MarkedTextID = seq.actualTextID
		seq.MarkedHasReadableNonWS = seq.actualTextNonWS
	case !hasIncludedNested:
		seq.MarkedText, seq.MarkedTextWhy = seq.CollectionText, seq.CollectionTextWhy
		seq.MarkedHasReadableNonWS = colReadableNonWS
	default:
		var markedText geoTextAccum
		var markedWhy string
		var markedReadableNonWS bool
		for _, item := range seq.Items {
			if r.stopped() != nil {
				return
			}
			switch item.Kind {
			case ItemTextRun:
				if item.TextWhy != "" && markedWhy == "" {
					markedWhy = item.TextWhy
				}
				markedText.add(r, item.Text, 0)
				if item.HasReadableNonWS {
					markedReadableNonWS = true
				}
			case ItemNestedSequence:
				child := item.Nested
				if child == nil || child.Artifact {
					continue
				}
				if child.HasMCID {
					switch child.OwnerState {
					case Present:
						if !child.HasSameOwnerEnclosingMCID() {
							continue
						}
					case Unknown:
						if markedWhy == "" {
							markedWhy = cmp.Or(child.OwnerWhy, WhyOwnerUnreadable)
						}
						continue
					}
				} else if child.MCIDWhy != "" {
					if markedWhy == "" {
						markedWhy = child.MCIDWhy
					}
					continue
				}
				if child.MarkedTextWhy != "" && markedWhy == "" {
					markedWhy = child.MarkedTextWhy
				}
				markedText.add(r, child.MarkedText, child.MarkedTextID)
				if child.MarkedHasReadableNonWS {
					markedReadableNonWS = true
				}
			}
		}
		if markedWhy == "" {
			markedWhy = markedText.why
		}
		seq.MarkedText, seq.MarkedTextWhy = markedText.value(), markedWhy
		seq.MarkedTextID = markedText.firstID
		seq.MarkedHasReadableNonWS = markedReadableNonWS
	}
}

// --- Font Loading & Decoding Helpers ---

func (r *geoReader) loadFont(pageRef pdf.Ref, resourceIdx int) (*geoFont, string) {
	res := &r.content.Fonts.Resources[resourceIdx]
	var key geoFontKey
	var fontVal value
	var why string
	if len(res.Slot.References) > 0 {
		ref := res.Slot.References[0].Ref
		key = geoFontKey{ref: ref}
		if cached, ok := r.fonts[key]; ok {
			return cached, ""
		}
		fontVal, why = r.resolve(reference(ref), "dictionary")
	} else {
		key = geoFontKey{idx: resourceIdx + 1, page: pageRef}
		if cached, ok := r.fonts[key]; ok {
			return cached, ""
		}
		if res.Slot.Value != nil {
			fontVal = value{SyntaxValue: graphToSyntax(*res.Slot.Value)}
		} else {
			why = WhyFontMetricsMissing
		}
	}
	if why != "" || fontVal.Kind != "dictionary" {
		return nil, cmp.Or(why, WhyFontMetricsMissing)
	}
	f := r.parseFont(fontVal, res)
	r.fonts[key] = f
	return f, ""
}

func (r *geoReader) parseFont(fontVal value, res *pdf.FontResource) *geoFont {
	d := r.newDict(fontVal)
	f := &geoFont{advances: map[uint32]float64{}}
	subtypeVal, stWhy := r.get(d, "Subtype", "name")
	if stWhy != "" || subtypeVal.Kind != "name" {
		f.metricsWhy = WhyFontMetricsMissing
		return f
	}
	f.subtype = subtypeVal.Name
	f.cid = f.subtype == "Type0"
	f.type3 = f.subtype == "Type3"
	f.face = r.readFontFace(d, f.subtype)

	// Set simple-font encoding fallback table.
	if !f.cid {
		r.loadSimpleEncoding(f, d)
	}

	// Type3 fonts use FontMatrix + FontBBox + FirstChar/Widths.
	if f.type3 {
		r.loadType3Metrics(f, d)
		return f
	}

	// Composite Type0 fonts.
	if f.cid {
		r.loadType0Metrics(f, d, res)
		return f
	}

	// Simple fonts (Type1, TrueType, MMType1).
	r.loadSimpleMetrics(f, d)
	return f
}

func (r *geoReader) loadSimpleEncoding(f *geoFont, d dict) {
	encVal, why := r.get(d, "Encoding")
	if why == "" {
		var name string
		switch encVal.Kind {
		case "name":
			name = encVal.Name
		case "dictionary":
			if base, bWhy := r.get(r.newDict(encVal), "BaseEncoding", "name"); bWhy == "" && base.Kind == "name" {
				name = base.Name
			}
		}
		if name != "" {
			f.encodingName = name
			f.encodingTable = simpleEncodingTable(name)
			return
		}
	}
	// Standard Latin Type1 fonts without /Encoding default to StandardEncoding.
	if f.subtype == "Type1" {
		if base, bWhy := r.get(d, "BaseFont", "name"); bWhy == "" {
			if _, ok := standard14Metrics[base.Name]; ok && base.Name != "Symbol" && base.Name != "ZapfDingbats" {
				f.encodingName = "StandardEncoding"
				f.encodingTable = simpleEncodingTable("StandardEncoding")
			}
		}
	}
}

func (r *geoReader) loadSimpleMetrics(f *geoFont, d dict) {
	desc, descWhy := r.get(d, "FontDescriptor", "dictionary")
	if descWhy == "" && desc.Kind == "dictionary" {
		dd := r.newDict(desc)
		r.readDescriptorMetrics(f, dd)
		flags, why := r.get(dd, "Flags", "integer")
		f.ownCharacters = why == "" && flags.Integer != nil && *flags.Integer&(1<<2) != 0
	} else {
		// Unembedded standard-14 Type1 font fallback.
		if f.subtype == "Type1" {
			if base, bWhy := r.get(d, "BaseFont", "name"); bWhy == "" {
				if m, ok := standard14Metrics[base.Name]; ok {
					f.ascent = m.ascent
					f.descent = m.descent
					f.nominalWidth = m.nominal
					f.metricsKnown = true
					f.ownCharacters = base.Name == "Symbol" || base.Name == "ZapfDingbats"
				}
			}
		}
		if !f.metricsKnown {
			f.metricsWhy = cmp.Or(descWhy, WhyFontMetricsMissing)
			return
		}
	}

	// Read /FirstChar and /Widths when present.
	widthsVal, wWhy := r.get(d, "Widths", "array")
	if wWhy == "" && widthsVal.Kind == "array" {
		first := 0
		if fc, fcWhy := r.get(d, "FirstChar", "integer"); fcWhy == "" && fc.Integer != nil {
			first = int(*fc.Integer)
		}
		f.firstChar = first
		f.lastChar = first + len(widthsVal.Array) - 1
		f.hasWidths = true
		for i, raw := range widthsVal.Array {
			el, elWhy := r.resolve(raw)
			if elWhy != "" {
				f.metricsKnown = false
				f.metricsWhy = elWhy
				return
			}
			n, ok := syntaxNumber(el.SyntaxValue)
			if !ok || !allFinite(n) {
				f.metricsKnown = false
				f.metricsWhy = WhyFontMetricsMissing
				return
			}
			code := first + i
			if code >= 0 && code <= 255 {
				f.advances[uint32(code)] = n / 1000.0
			}
		}
	} else if f.nominalWidth == 0 {
		// Non-standard simple font without /Widths cannot produce accurate widths.
		f.metricsKnown = false
		f.metricsWhy = cmp.Or(wWhy, WhyFontMetricsMissing)
	}
}

func (r *geoReader) loadType0Metrics(f *geoFont, d dict, res *pdf.FontResource) {
	// Check writing mode (vertical CMaps end with -V or declare WMode 1).
	if enc, eWhy := r.get(d, "Encoding"); eWhy == "" {
		if enc.Kind == "name" && strings.HasSuffix(enc.Name, "-V") {
			f.vertical = true
			f.metricsWhy = WhyVerticalWriting
			return
		}
		if enc.Kind == "stream" {
			if wm, wWhy := r.get(r.newDict(enc), "WMode", "integer"); wWhy == "" && wm.Integer != nil && *wm.Integer == 1 {
				f.vertical = true
				f.metricsWhy = WhyVerticalWriting
				return
			}
		}
	}
	descArr, dWhy := r.get(d, "DescendantFonts", "array")
	if dWhy != "" || len(descArr.Array) == 0 {
		f.metricsWhy = cmp.Or(dWhy, WhyFontMetricsMissing)
		return
	}
	descendant, cWhy := r.resolve(descArr.Array[0], "dictionary")
	if cWhy != "" || descendant.Kind != "dictionary" {
		f.metricsWhy = cmp.Or(cWhy, WhyFontMetricsMissing)
		return
	}
	if descendant.ref != nil {
		if cached, ok := r.cidMetrics[*descendant.ref]; ok {
			f.ascent = cached.ascent
			f.descent = cached.descent
			f.metricsKnown = cached.metricsKnown
			f.metricsWhy = cached.metricsWhy
			f.defaultWidth = cached.defaultWidth
			f.missingWidth = cached.missingWidth
			f.advances = cached.advances
			return
		}
	}

	cm := &geoCIDMetrics{defaultWidth: 1.0}
	cd := r.newDict(descendant)
	fd, fdWhy := r.get(cd, "FontDescriptor", "dictionary")
	if fdWhy != "" || fd.Kind != "dictionary" {
		cm.metricsWhy = cmp.Or(fdWhy, WhyFontMetricsMissing)
		r.applyAndCacheCIDMetrics(f, descendant.ref, cm)
		return
	}
	var tmpFont geoFont
	r.readDescriptorMetrics(&tmpFont, r.newDict(fd))
	cm.ascent = tmpFont.ascent
	cm.descent = tmpFont.descent
	cm.missingWidth = tmpFont.missingWidth
	cm.metricsKnown = tmpFont.metricsKnown
	cm.metricsWhy = tmpFont.metricsWhy
	if !cm.metricsKnown {
		r.applyAndCacheCIDMetrics(f, descendant.ref, cm)
		return
	}

	// Default width /DW (ISO 32000-1 Table 117: default 1000).
	if dw, dwWhy := r.get(cd, "DW"); dwWhy == "" && dw.Kind != "" {
		if n, ok := syntaxNumber(dw.SyntaxValue); ok && allFinite(n) {
			cm.defaultWidth = n / 1000.0
		}
	}

	// Widths array /W: [c [w1 w2 ...]] or [c_first c_last w], cached by indirect /W ref too.
	wVal, wWhy := r.get(cd, "W", "array")
	if wWhy != "" {
		cm.metricsKnown = false
		cm.metricsWhy = wWhy
		r.applyAndCacheCIDMetrics(f, descendant.ref, cm)
		return
	}
	if wVal.Kind == "array" {
		wt := r.parseCIDWidthTable(wVal)
		if wt.why != "" {
			cm.metricsKnown = false
			cm.metricsWhy = wt.why
		} else {
			cm.advances = wt.advances
		}
	}
	r.applyAndCacheCIDMetrics(f, descendant.ref, cm)
	_ = res
}

func (r *geoReader) applyAndCacheCIDMetrics(f *geoFont, descRef *pdf.Ref, cm *geoCIDMetrics) {
	if descRef != nil {
		r.cidMetrics[*descRef] = cm
	}
	f.ascent = cm.ascent
	f.descent = cm.descent
	f.metricsKnown = cm.metricsKnown
	f.metricsWhy = cm.metricsWhy
	f.defaultWidth = cm.defaultWidth
	f.missingWidth = cm.missingWidth
	if cm.advances != nil {
		f.advances = cm.advances
	}
}

func (r *geoReader) parseCIDWidthTable(wVal value) geoWidthTable {
	if wVal.ref != nil {
		if cached, ok := r.cidWidths[*wVal.ref]; ok {
			return cached
		}
	}
	advances := map[uint32]float64{}
	written := 0
	finish := func(wt geoWidthTable) geoWidthTable {
		if wVal.ref != nil {
			r.cidWidths[*wVal.ref] = wt
		}
		return wt
	}
	for i := 0; i < len(wVal.Array); {
		if i+1 >= len(wVal.Array) {
			return finish(geoWidthTable{why: WhyFontMetricsMissing})
		}
		firstVal, fWhy := r.resolve(wVal.Array[i])
		firstNum, ok := syntaxNumber(firstVal.SyntaxValue)
		if fWhy != "" || !ok || !allFinite(firstNum) {
			return finish(geoWidthTable{why: WhyFontMetricsMissing})
		}
		first := int(math.Trunc(firstNum))
		nextVal, nWhy := r.resolve(wVal.Array[i+1])
		if nWhy != "" {
			return finish(geoWidthTable{why: nWhy})
		}
		if nextVal.Kind == "array" {
			for j, rawW := range nextVal.Array {
				wv, wvWhy := r.resolve(rawW)
				wn, ok := syntaxNumber(wv.SyntaxValue)
				if wvWhy != "" || !ok || !allFinite(wn) {
					return finish(geoWidthTable{why: WhyFontMetricsMissing})
				}
				cid := first + j
				if cid >= 0 && cid <= 65535 {
					advances[uint32(cid)] = wn / 1000.0
				}
				written++
				if written > maxGeoWideWidths {
					return finish(geoWidthTable{why: WhyPageContentLimit})
				}
			}
			i += 2
			continue
		}
		if i+2 >= len(wVal.Array) {
			return finish(geoWidthTable{why: WhyFontMetricsMissing})
		}
		lastNum, okL := syntaxNumber(nextVal.SyntaxValue)
		wv, wvWhy := r.resolve(wVal.Array[i+2])
		wn, okW := syntaxNumber(wv.SyntaxValue)
		if wvWhy != "" || !okL || !okW || !allFinite(lastNum, wn) {
			return finish(geoWidthTable{why: WhyFontMetricsMissing})
		}
		lo := max(first, 0)
		hi := min(int(math.Trunc(lastNum)), 65535)
		if hi >= lo {
			written += hi - lo + 1
			if written > maxGeoWideWidths {
				return finish(geoWidthTable{why: WhyPageContentLimit})
			}
			adv := wn / 1000.0
			for cid := lo; cid <= hi; cid++ {
				advances[uint32(cid)] = adv
			}
		}
		i += 3
	}
	return finish(geoWidthTable{advances: advances})
}

func (r *geoReader) loadType3Metrics(f *geoFont, d dict) {
	mat := geoMatrix{0.001, 0, 0, 0.001, 0, 0}
	if mVal, mWhy := r.get(d, "FontMatrix", "array"); mWhy == "" && mVal.Kind == "array" {
		if m, ok := sixNumbersResolved(r.source, mVal.Array); ok {
			mat = m
		}
	}
	f.type3ScaleX = mat[0]
	// Vertical bounds from FontBBox transformed by FontMatrix.
	if bboxVal, bWhy := r.get(d, "FontBBox", "array"); bWhy == "" && bboxVal.Kind == "array" {
		if rect, ok := readRectArray(r.source, bboxVal.Array); ok {
			if box, ok := geoRectFromPoints([][2]float64{
				{rect.X0, rect.Y0}, {rect.X1, rect.Y0}, {rect.X1, rect.Y1}, {rect.X0, rect.Y1},
			}, mat); ok && box.Y1 > box.Y0 {
				f.ascent = box.Y1
				f.descent = box.Y0
				f.metricsKnown = true
			}
		}
	}
	if !f.metricsKnown {
		f.ascent = 0.8
		f.descent = -0.2
		f.metricsKnown = true
	}
	if widthsVal, wWhy := r.get(d, "Widths", "array"); wWhy == "" && widthsVal.Kind == "array" {
		first := 0
		if fc, fcWhy := r.get(d, "FirstChar", "integer"); fcWhy == "" && fc.Integer != nil {
			first = int(*fc.Integer)
		}
		f.hasWidths = true
		for i, raw := range widthsVal.Array {
			el, elWhy := r.resolve(raw)
			if elWhy != "" {
				f.metricsKnown = false
				f.metricsWhy = elWhy
				return
			}
			n, ok := syntaxNumber(el.SyntaxValue)
			if !ok || !allFinite(n) {
				f.metricsKnown = false
				f.metricsWhy = WhyFontMetricsMissing
				return
			}
			code := first + i
			if code >= 0 && code <= 255 {
				f.advances[uint32(code)] = n * mat[0]
			}
		}
	} else {
		f.metricsKnown = false
		f.metricsWhy = cmp.Or(wWhy, WhyFontMetricsMissing)
	}
}

func (r *geoReader) readDescriptorMetrics(f *geoFont, dd dict) {
	if mw, mwWhy := r.get(dd, "MissingWidth"); mwWhy == "" && mw.Kind != "" {
		if n, ok := syntaxNumber(mw.SyntaxValue); ok && allFinite(n) {
			f.missingWidth = n / 1000.0
		}
	}
	var asc, desc float64
	var hasAsc, hasDesc bool
	if av, aWhy := r.get(dd, "Ascent"); aWhy == "" && av.Kind != "" {
		if n, ok := syntaxNumber(av.SyntaxValue); ok && allFinite(n) {
			asc, hasAsc = n/1000.0, true
		}
	}
	if dv, dWhy := r.get(dd, "Descent"); dWhy == "" && dv.Kind != "" {
		if n, ok := syntaxNumber(dv.SyntaxValue); ok && allFinite(n) {
			desc, hasDesc = n/1000.0, true
		}
	}
	if hasAsc && hasDesc && (math.Abs(asc) >= 1e-7 || math.Abs(desc) >= 1e-7) {
		if desc > 0 && asc > 0 {
			desc = -desc
		}
		f.ascent, f.descent, f.metricsKnown = asc, desc, true
		return
	}
	// Fall back to /FontBBox when Ascent/Descent are absent or zero.
	if bb, bWhy := r.get(dd, "FontBBox", "array"); bWhy == "" && bb.Kind == "array" {
		if rect, ok := readRectArray(r.source, bb.Array); ok && rect.Y1 > rect.Y0 {
			f.ascent = rect.Y1 / 1000.0
			f.descent = rect.Y0 / 1000.0
			f.metricsKnown = true
			return
		}
	}
	f.metricsWhy = WhyFontMetricsMissing
}

func decodeCode(font *geoFont, code pdf.TextCode) (string, bool) {
	if code.Unicode != nil {
		return strings.ReplaceAll(*code.Unicode, "\u0000", ""), true
	}
	if len(code.GlyphName) > 0 {
		if s, ok := decodeGlyphName(string(code.GlyphName)); ok {
			return s, true
		}
		return "", false
	}
	if font != nil && !font.cid && font.encodingTable != nil && len(code.Bytes) == 1 {
		r := font.encodingTable[code.Bytes[0]]
		if r >= 0 {
			return string(r), true
		}
		return "", false
	}
	return "", false
}

// showsOther reports whether the glyph of a code may be another one than its text says. A composite
// font names its glyphs nowhere else, and neither does a simple font without an encoding.
func (f *geoFont) showsOther(code pdf.TextCode, text string) bool {
	switch {
	case code.Unicode != nil && text == "": // the map gives no character for a glyph
		return true
	case f == nil || f.cid:
		return false
	case code.Unicode == nil:
		return f.ownCharacters && len(code.GlyphName) == 0
	}
	code.Unicode = nil
	name, known := decodeCode(f, code)
	if !known || name == text || f.ownCharacters && len(code.GlyphName) == 0 && hasGeoNonWS(text) { // the map is all that is known
		return false
	}
	name, text = norm.NFKD.String(name), norm.NFKD.String(text)
	return name != text && strings.ContainsFunc(name+text, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) })
}

func codeBytesToUint32(b []byte) uint32 {
	var v uint32
	for _, c := range b {
		v = v<<8 | uint32(c)
	}
	return v
}

func sixFlatNumbers(operands []pdf.ContentValue) (geoMatrix, bool) {
	if len(operands) != 6 {
		return geoMatrix{}, false
	}
	var m geoMatrix
	for i, op := range operands {
		if !op.IsNumber() {
			return geoMatrix{}, false
		}
		n := op.Number()
		if !allFinite(n) {
			return geoMatrix{}, false
		}
		m[i] = n
	}
	return m, true
}

func sixNumbersResolved(src *source, items []pdf.SyntaxValue) (geoMatrix, bool) {
	if len(items) != 6 {
		return geoMatrix{}, false
	}
	var m geoMatrix
	for i, raw := range items {
		v, why := src.resolve(raw)
		if why != "" {
			return geoMatrix{}, false
		}
		n, ok := syntaxNumber(v.SyntaxValue)
		if !ok || !allFinite(n) {
			return geoMatrix{}, false
		}
		m[i] = n
	}
	return m, true
}

// graphToSyntax converts a pdf.GraphValue back to a minimal pdf.SyntaxValue for
// direct (non-indirect) font dictionaries.
func graphToSyntax(gv pdf.GraphValue) pdf.SyntaxValue {
	sv := pdf.SyntaxValue{
		Kind:      gv.Kind,
		Name:      string(gv.Name),
		Bytes:     gv.Bytes,
		Integer:   gv.Integer,
		Duplicate: gv.Duplicate,
	}
	if gv.Real != nil {
		sv.Number = *gv.Real
	}
	if gv.Ref != nil {
		cp := *gv.Ref
		sv.Ref = &cp
	}
	if len(gv.Array) > 0 {
		sv.Array = make([]pdf.SyntaxValue, len(gv.Array))
		for i, el := range gv.Array {
			sv.Array[i] = graphToSyntax(el)
		}
	}
	if len(gv.Entries) > 0 {
		sv.Dict = make(map[string]pdf.SyntaxValue, len(gv.Entries))
		sv.Keys = make([]string, 0, len(gv.Entries))
		for _, entry := range gv.Entries {
			k := string(entry.Name)
			sv.Keys = append(sv.Keys, k)
			sv.Dict[k] = graphToSyntax(entry.Value)
		}
	}
	return sv
}

// --- Standard Simple-Font Encoding Tables (ISO 32000-1, Annex D.2) ---

var (
	winAnsiGeoTable  = buildWinAnsiGeoTable()
	macRomanGeoTable = buildMacRomanGeoTable()
	standardGeoTable = [256]rune{
		-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1,
		-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1,
		32, 33, 34, 35, 36, 37, 38, 8217, 40, 41, 42, 43, 44, 45, 46, 47,
		48, 49, 50, 51, 52, 53, 54, 55, 56, 57, 58, 59, 60, 61, 62, 63,
		64, 65, 66, 67, 68, 69, 70, 71, 72, 73, 74, 75, 76, 77, 78, 79,
		80, 81, 82, 83, 84, 85, 86, 87, 88, 89, 90, 91, 92, 93, 94, 95,
		8216, 97, 98, 99, 100, 101, 102, 103, 104, 105, 106, 107, 108, 109, 110, 111,
		112, 113, 114, 115, 116, 117, 118, 119, 120, 121, 122, 123, 124, 125, 126, -1,
		-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1,
		-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1,
		-1, 161, 162, 163, 8260, 165, 402, 167, 164, 39, 8220, 171, 8249, 8250, 64257, 64258,
		-1, 8211, 8224, 8225, 183, -1, 182, 8226, 8218, 8222, 8221, 187, 8230, 8240, -1, 191,
		-1, 96, 180, 710, 732, 175, 728, 729, 168, -1, 730, 184, -1, 733, 731, 711,
		8212, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1,
		-1, 198, -1, 170, -1, -1, -1, -1, 321, 216, 338, 186, -1, -1, -1, -1,
		-1, 230, -1, -1, -1, 305, -1, -1, 322, 248, 339, 223, -1, -1, -1, -1,
	}
)

func buildWinAnsiGeoTable() [256]rune {
	var t [256]rune
	for i := range 256 {
		if i < 32 {
			t[i] = -1
			continue
		}
		if i == 160 {
			t[i] = ' ' // ISO 32000-1 Annex D.2 note 1: nbspace / space
			continue
		}
		if i == 173 {
			t[i] = '\u00AD' // soft hyphen
			continue
		}
		r := charmap.Windows1252.DecodeByte(byte(i))
		if i == 0x7f || r == unicode.ReplacementChar {
			t[i] = '\u2022' // ISO 32000-1 Annex D.2 note 3
		} else {
			t[i] = r
		}
	}
	return t
}

func buildMacRomanGeoTable() [256]rune {
	var t [256]rune
	for i := range 256 {
		if i < 32 || i == 127 {
			t[i] = -1
			continue
		}
		r := charmap.Macintosh.DecodeByte(byte(i))
		if r == unicode.ReplacementChar {
			t[i] = -1
		} else {
			t[i] = r
		}
	}
	return t
}

func simpleEncodingTable(name string) *[256]rune {
	switch name {
	case "WinAnsiEncoding":
		return &winAnsiGeoTable
	case "MacRomanEncoding":
		return &macRomanGeoTable
	case "StandardEncoding":
		return &standardGeoTable
	}
	return nil
}

// decodeGlyphName resolves common Adobe Glyph List names and uniXXXX / uXXXXX names.
func decodeGlyphName(name string) (string, bool) {
	if name == "" || name == ".notdef" {
		return "", false
	}
	// Strip glyph variants after first dot (e.g. "a.sc").
	if base, _, cut := strings.Cut(name, "."); cut && base != "" {
		name = base
	}
	if len(name) == 1 && ((name[0] >= 'A' && name[0] <= 'Z') || (name[0] >= 'a' && name[0] <= 'z')) {
		return name, true
	}
	if s, ok := commonGlyphNames[name]; ok {
		return s, true
	}
	// uniXXXX (4-hex-digit multiples, BMP).
	if strings.HasPrefix(name, "uni") && len(name) >= 7 && (len(name)-3)%4 == 0 {
		var b strings.Builder
		for i := 3; i < len(name); i += 4 {
			v, err := strconv.ParseUint(name[i:i+4], 16, 32)
			if err != nil || !utf8.ValidRune(rune(v)) {
				return "", false
			}
			b.WriteRune(rune(v))
		}
		return b.String(), true
	}
	// uXXXX..uXXXXXX (4-6 hex digits).
	if len(name) >= 5 && len(name) <= 7 && name[0] == 'u' {
		if v, err := strconv.ParseUint(name[1:], 16, 32); err == nil && utf8.ValidRune(rune(v)) {
			return string(rune(v)), true
		}
	}
	return "", false
}

var commonGlyphNames = map[string]string{
	"space": " ", "nbspace": "\u00A0",
	"exclam": "!", "quotedbl": "\"", "numbersign": "#", "dollar": "$",
	"percent": "%", "ampersand": "&", "quotesingle": "'", "parenleft": "(",
	"parenright": ")", "asterisk": "*", "plus": "+", "comma": ",",
	"hyphen": "-", "minus": "-", "period": ".", "slash": "/",
	"zero": "0", "one": "1", "two": "2", "three": "3", "four": "4",
	"five": "5", "six": "6", "seven": "7", "eight": "8", "nine": "9",
	"colon": ":", "semicolon": ";", "less": "<", "equal": "=",
	"greater": ">", "question": "?", "at": "@",
	"bracketleft": "[", "backslash": "\\", "bracketright": "]",
	"asciicircum": "^", "underscore": "_", "grave": "`",
	"braceleft": "{", "bar": "|", "braceright": "}", "asciitilde": "~",
	"endash": "\u2013", "emdash": "\u2014", "bullet": "\u2022",
	"ellipsis": "\u2026", "quoteleft": "\u2018", "quoteright": "\u2019",
	"quotedblleft": "\u201C", "quotedblright": "\u201D",
	"fi": "fi", "fl": "fl", "ff": "ff", "ffi": "ffi", "ffl": "ffl",
}

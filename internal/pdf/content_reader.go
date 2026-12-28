package pdf

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
)

type contentReader struct {
	g *graphReader
	// imageFlate is the shared Flate reader every inline-image extent read of
	// this scan resets, so one 32 KiB history buffer serves every image.
	imageFlate inlineFlate
	f          *ContentFacts
	limits     ContentLimits
	bytes      int64
	events     int
	fonts      *fontReader
	trace      bool
	// traceOperands is false for a walk that keeps operator names only. The
	// nodes a converted operand spends are charged against the same budget the
	// walk itself spends, so a caller that reads no operand asks for names and
	// lets that budget reach the documents whose untraced facts are complete.
	traceOperands bool
	keepData      bool
	captureData   bool
	ctxData       [][]byte
	ctxDataBytes  int
	ctxDataLost   bool
	fontsOnly     bool
	glyphs        map[glyphUse]bool // of the current page or stream
	named, forms  int               // resources that were looked up by name, and forms painted
	stores        []*operandStore   // that no content uses now; a form is read within another
	spans         []TextSpan        // of the contents that are being read, the inner ones last
	mcidInts      []int64           // slabs for inline << /MCID N >> marked-content spans
	mcidValues    []GraphValue
	mcidEntries   []GraphEntry
}

func (c *contentReader) takeStore() *operandStore {
	n := len(c.stores)
	if n == 0 {
		return &operandStore{}
	}
	store := c.stores[n-1]
	c.stores = c.stores[:n-1]
	return store
}

type contentResources struct {
	value  SyntaxValue
	slot   GraphSlot
	ofPage bool // not those of a form
}

// contentReadKey names one shared read. A document's own limits fix the depth,
// work and byte budgets, so the event budget and the trace are all that differ.
type contentReadKey struct {
	events int
	trace  contentTrace
}

// sharedContent reads the document's content under its own limits once per event
// budget and trace. Every later caller gets the same facts, so callers must not
// modify them. The facts keep their Complete flag and diagnostics: a read that a
// budget stopped is only shared with callers that asked for that budget. A failed
// or cancelled read is returned and never kept, and VerifyNoRepair drops every
// kept read together with the parser graph it came from. Facts linked to a
// structure other than the document's shared one are read again. A nil structure
// is passed on, so contentSyntax reads it inside the read's one time budget.
func (d *Document) sharedContent(ctx context.Context, structure *StructureFacts, events int, trace contentTrace) (*ContentFacts, error) {
	if err := metadataContext(ctx); err != nil {
		return nil, err
	}
	key := contentReadKey{events: events, trace: trace}
	if facts := d.contentReads[key]; facts != nil && (structure == nil || structure == d.structureSyntax) {
		return facts, nil
	}
	limits := ContentLimits{Depth: d.reader.limits.Depth, Events: events, Work: d.reader.limits.Nodes, Bytes: d.reader.limits.Bytes}
	facts, err := d.contentSyntax(ctx, structure, limits, trace, nil)
	if err != nil {
		return nil, err
	}
	if structure == nil || structure == d.structureSyntax {
		if d.contentReads == nil {
			d.contentReads = map[contentReadKey]*ContentFacts{}
		}
		d.contentReads[key] = facts
	}
	return facts, nil
}

// ContentSyntax observes invoked page/Form content without changing Read or
// check admission. Structure must belong to this same document. Nil requests the
// document's shared structure observation for bidirectional linkage. The result
// is shared and read-only (see sharedContent).
func (d *Document) ContentSyntax(ctx context.Context, structure *StructureFacts) (*ContentFacts, error) {
	if err := d.effectiveMetadataReaderAvailable(); err != nil {
		return nil, err
	}
	return d.sharedContent(ctx, structure, min(10000, d.reader.limits.Nodes), contentTraceOff)
}

// ContentSyntaxWithLimits always performs a fresh read under the caller's limits.
func (d *Document) ContentSyntaxWithLimits(ctx context.Context, structure *StructureFacts, limits ContentLimits) (*ContentFacts, error) {
	return d.contentSyntax(ctx, structure, limits, contentTraceOff, nil)
}

// PageContent reads the content of some pages without looking at the structure
// tree, and keeps the decoded streams. It takes the steps that it needs from those
// of the caller. When there are too few, the result says Stopped.
func (d *Document) PageContent(ctx context.Context, pages []Page, steps *ContentSteps) (*ContentFacts, error) {
	return d.somePages(ctx, pages, &pagesRead{steps: steps})
}

// PageContentFor is PageContent for several readers of the same pages. Each has steps of
// its own and pays all that the read costs, so that it gets what it would get alone. They
// share a result where that is certain, so they must not modify it.
func (d *Document) PageContentFor(ctx context.Context, pages []Page, readers ...*ContentSteps) ([]*ContentFacts, error) {
	results := make([]*ContentFacts, len(readers))
	cost := 0
	for i, steps := range readers {
		// What a refused stream costs depends on what the reader has paid for before, and
		// where a read stops on the steps that are left.
		if i > 0 && !results[0].Stopped && len(readers[0].refused) == 0 && steps.Left >= cost {
			results[i] = results[0]
			steps.Left -= cost
			continue
		}
		before := steps.Left
		content, err := d.PageContent(ctx, pages, steps)
		if err != nil {
			return nil, err
		}
		if results[i] = content; i == 0 {
			cost = before - steps.Left
		}
	}
	return results, nil
}

// PageFonts reads with which font and rendering mode the content of some pages shows
// text, and which programs these fonts have. When streams is not nil, it reads those of
// each page instead of its content, such as the appearances of annotations. Each is read
// like a form XObject, but with a new graphics state. The steps are as in PageContent.
//
// The texts have a length but no codes, the fonts only Subtype, BaseFont and their
// descriptors. The glyphs of Type 3 fonts that a text shows are contexts like the forms in
// it, once for each page or stream; those without text can be missing. Marked content is
// only looked at for the notes, so mistakes in it do not end the content.
//
// When notes is not nil, the fonts have the codes that the texts show with them.
func (d *Document) PageFonts(ctx context.Context, pages []Page, streams map[Ref][]Ref, steps *ContentSteps, notes *TextNotes) (*ContentFacts, error) {
	return d.somePages(ctx, pages, &pagesRead{steps: steps, streams: streams, fontsOnly: true, notes: notes})
}

// pagesRead is what PageContent and PageFonts ask for.
type pagesRead struct {
	steps       *ContentSteps
	streams     map[Ref][]Ref
	fontsOnly   bool
	notes       *TextNotes
	captureFull bool
}

// FullPageContentCached reports whether a full-document pre-link content read is
// cached and ready to serve PageContent over all pages without re-parsing.
func (d *Document) FullPageContentCached() bool {
	return d != nil && d.decoded.getFullPageContent() != nil
}

func (d *Document) somePages(ctx context.Context, pages []Page, read *pagesRead) (*ContentFacts, error) {
	if err := d.effectiveMetadataReaderAvailable(); err != nil {
		return nil, err
	}
	part := *d // shares the caches
	part.Pages = pages
	if !read.fontsOnly && read.streams == nil && len(pages) == len(d.Pages) && slices.Equal(pages, d.Pages) {
		read.captureFull = true
	}
	limits := ContentLimits{Depth: d.reader.limits.Depth, Events: d.reader.limits.Nodes, Work: d.reader.limits.Nodes, Bytes: d.reader.limits.Bytes}
	return part.contentSyntax(ctx, &StructureFacts{}, limits, contentTraceOff, read)
}

// ContentSyntaxWithTrace observes the same content facts and retains the typed
// operator trace of every content context. A caller that has to decide an
// operator the span facts do not keep asks for it; the trace charges its own
// events and marks the observation incomplete when its budget runs out. Typed
// operands are large, so this read is not kept.
func (d *Document) ContentSyntaxWithTrace(ctx context.Context, structure *StructureFacts) (*ContentFacts, error) {
	if err := d.effectiveMetadataReaderAvailable(); err != nil {
		return nil, err
	}
	return d.contentSyntax(ctx, structure, ContentLimits{Depth: d.reader.limits.Depth, Events: d.reader.limits.Nodes, Work: d.reader.limits.Nodes, Bytes: d.reader.limits.Bytes}, contentTraceFull, nil)
}

// ContentSyntaxOperatorState observes the same content facts as
// ContentSyntaxWithoutTrace and keeps each content context's operator names in
// the order the walk reads them. A caller that decides from operator order
// reads no operand, and a converted operand charges the walk's node budget for the same operator again.
// This walk therefore keeps names and spans only, so documents whose untraced
// facts complete also keep their operator order inside the same ceiling. The
// result is shared and read-only (see sharedContent).
func (d *Document) ContentSyntaxOperatorState(ctx context.Context, structure *StructureFacts) (*ContentFacts, error) {
	if err := d.effectiveMetadataReaderAvailable(); err != nil {
		return nil, err
	}
	return d.sharedContent(ctx, structure, d.reader.limits.Nodes, contentTraceNames)
}

// ContentSyntaxWithoutTrace observes the same content facts as
// ContentSyntaxWithTrace without retaining the operator trace. The trace charges
// an event per operator, so keeping the same event ceiling gives a caller that
// does not read the trace the same ceiling at a smaller cost. The result is
// shared and read-only (see sharedContent).
func (d *Document) ContentSyntaxWithoutTrace(ctx context.Context, structure *StructureFacts) (*ContentFacts, error) {
	if err := d.effectiveMetadataReaderAvailable(); err != nil {
		return nil, err
	}
	return d.sharedContent(ctx, structure, d.reader.limits.Nodes, contentTraceOff)
}

// contentTrace selects what a content walk retains for its operator trace.
type contentTrace int

const (
	// contentTraceOff keeps no operator trace; the span facts are unchanged.
	contentTraceOff contentTrace = iota
	// contentTraceFull keeps each operator's typed operands.
	contentTraceFull
	// contentTraceNames keeps each operator's name and span, not its operands.
	contentTraceNames
)

// contentSyntax reads all pages for the shared observations, for which read is nil.
func (d *Document) contentSyntax(ctx context.Context, structure *StructureFacts, limits ContentLimits, trace contentTrace, read *pagesRead) (*ContentFacts, error) {
	if err := metadataContext(ctx); err != nil {
		return nil, err
	}
	if err := d.effectiveMetadataReaderAvailable(); err != nil {
		return nil, err
	}
	if limits.Depth <= 0 || limits.Depth > d.reader.limits.Depth || limits.Events <= 0 || limits.Events > d.reader.limits.Nodes || limits.Work <= 0 || limits.Work > d.reader.limits.Nodes || limits.Bytes <= 0 || limits.Bytes > d.reader.limits.Bytes {
		return nil, fmt.Errorf("invalid content limits")
	}
	ctx, cancel := context.WithTimeout(ctx, d.reader.limits.Timeout)
	defer cancel()
	if structure == nil {
		var err error
		structure, err = d.StructureSyntax(ctx)
		if err != nil {
			return nil, err
		}
	}
	defaultLimits := ContentLimits{Depth: d.reader.limits.Depth, Events: d.reader.limits.Nodes, Work: d.reader.limits.Nodes, Bytes: d.reader.limits.Bytes}
	if trace == contentTraceOff && limits == defaultLimits {
		if base := d.decoded.getFullPageContent(); base != nil {
			if read == nil {
				if reused, ok := d.linkCachedPageContent(ctx, structure, limits, base, nil, false); ok {
					if err := ctx.Err(); err != nil {
						return nil, err
					}
					return reused, nil
				}
			} else if read.captureFull && len(read.steps.refused) == 0 && read.steps.Left >= base.stepsUsed+base.finishSteps {
				if reused, ok := d.linkCachedPageContent(ctx, structure, limits, base, read.steps, true); ok {
					if err := ctx.Err(); err != nil {
						return nil, err
					}
					return reused, nil
				}
			}
		}
	}
	keepData := read != nil && !read.fontsOnly
	captureFull := (read == nil || read.captureFull) && trace == contentTraceOff && limits == defaultLimits
	if read == nil {
		read = &pagesRead{steps: &ContentSteps{Left: defaultContentSteps}}
	}
	beforeSteps := read.steps.Left
	beforeRefused := len(read.steps.refused)
	work := &contentWork{steps: read.steps}
	g := &graphReader{w: *d.reader, cache: map[Ref]SyntaxValue{}, identities: map[Ref]bool{}, sources: map[int]ObjectSource{}, facts: &StructureFacts{Complete: true}}
	g.w.ctx, g.w.nodes, g.w.work = ctx, 0, work
	g.w.limits.Depth, g.w.limits.Nodes = limits.Depth, limits.Work
	c := &contentReader{g: g, limits: limits, trace: trace != contentTraceOff, traceOperands: trace == contentTraceFull, keepData: keepData, captureData: captureFull, fontsOnly: read.fontsOnly, f: &ContentFacts{Complete: true, Parsed: true, Contexts: []ContentContext{}, Links: []ContentLink{}, Diagnostics: []ContentDiagnostic{}}}
	if c.trace {
		c.f.Schema = "content-2"
	}
	g.readSources(d.Objects)
	// Font work has separate limits for nodes and bytes. A refused font must not
	// hide later operators or change existing structure/content linkage. Only the
	// steps are shared: when they are used up, fonts and content both stop.
	fg := &graphReader{w: *d.reader, cache: map[Ref]SyntaxValue{}, identities: map[Ref]bool{}, sources: g.sources, facts: &StructureFacts{Complete: true}}
	fg.w.ctx, fg.w.nodes, fg.w.work = ctx, 0, work
	fg.w.limits.Depth, fg.w.limits.Nodes, fg.w.limits.Bytes = limits.Depth, limits.Work, limits.Bytes
	if read.fontsOnly {
		// The widths of a font can be many nodes of its dictionary, and there is no text
		// that needs memory for each character.
		fg.w.limits.Nodes *= 8
	}
	c.fonts = &fontReader{g: fg, programsOnly: read.fontsOnly, notes: read.notes, f: &FontFacts{Complete: true, Resources: []FontResource{}, Pages: []PageFontCounts{}, Diagnostics: []GraphDiagnostic{}}, seen: map[string]int{}, mapWork: fontMapWorkFactor * min(limits.Work, math.MaxInt/fontMapWorkFactor)}
	c.f.Fonts = c.fonts.f
	for _, page := range d.Pages {
		if !g.charge(0) {
			break
		}
		c.glyphs = nil
		path := fmt.Sprintf("pages/%d", page.Index)
		slot, v := g.slot(SyntaxValue{Kind: "reference", Ref: &page.ObjectRef}, path, "dictionary", 0, true)
		if slot.State != "present" {
			c.diag("page_source_unavailable", path, nil)
			continue
		}
		resources, rs := c.pageResources(v, path)
		pageResources := contentResources{value: resources, slot: rs, ofPage: true}
		if read.streams != nil {
			for i, ref := range read.streams[page.ObjectRef] {
				if g.err != nil {
					break
				}
				c.glyphs = nil
				c.fonts.startPage(page.Index+1, &ref)
				raw, path := SyntaxValue{Kind: "reference", Ref: &ref}, fmt.Sprintf("%s/streams/%d", path, i)
				_, stream := g.slot(raw, path, "stream", 0, true)
				c.context(page.ObjectRef, &ref, nil, raw, stream, c.formResources(stream, path, pageResources), pageResources, path, 0, map[Ref]bool{}, TextFont{State: "unset"}, renderingMode(0))
			}
			continue
		}
		c.fonts.startPage(page.Index+1, nil)
		c.context(page.ObjectRef, nil, nil, v.Dict["Contents"], v, pageResources, pageResources, path, 0, map[Ref]bool{}, TextFont{State: "unset"}, renderingMode(0))
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if g.err == nil {
		g.err = work.stopped // the fonts of the last page may have reached the limit
	}
	if g.err != nil {
		code := "content_source_unavailable"
		if strings.Contains(g.err.Error(), "depth") {
			code = "content_depth_limit"
		} else if strings.Contains(g.err.Error(), "byte") {
			code = "content_byte_limit"
		} else if strings.Contains(g.err.Error(), "limit") {
			code = "content_work_limit"
		}
		c.diag(code, "content", nil)
	}
	for _, diagnostic := range g.facts.Diagnostics {
		c.f.Parsed = false
		c.diag("source_"+diagnostic.Code, diagnostic.Path, nil)
	}
	if c.trace {
		for i := range c.f.Contexts {
			c.f.Contexts[i].Operators.Complete = c.f.Contexts[i].Complete && g.err == nil
		}
		complete := c.f.Complete && c.f.Parsed
		c.f.OperatorsComplete = &complete
	}
	var snapshot *cachedPageContent
	if captureFull && !c.ctxDataLost &&
		g.err == nil && fg.err == nil && work.stopped == nil && beforeRefused == 0 && len(read.steps.refused) == 0 {
		stepsUsed := beforeSteps - read.steps.Left
		if stepsUsed <= defaultContentSteps {
			snapshot = &cachedPageContent{
				diags:     slices.Clone(c.f.Diagnostics),
				complete:  c.f.Complete,
				parsed:    c.f.Parsed,
				gNodes:    g.w.nodes,
				events:    c.events,
				stepsUsed: stepsUsed,
				diagBytes: work.diagnostics,
				workBytes: work.bytes,
			}
		}
	}
	c.link(structure)
	afterLinkSteps := read.steps.Left
	afterLinkDiagBytes := work.diagnostics
	c.fonts.finish(c.f, d.Pages)
	finishSteps := afterLinkSteps - read.steps.Left
	finishDiagBytes := work.diagnostics - afterLinkDiagBytes
	if work.stopped != nil {
		c.f.Stopped, c.f.Parsed, c.f.Complete, c.f.Fonts.Complete = true, false, false, false
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if snapshot != nil && g.err == nil && fg.err == nil && work.stopped == nil && len(read.steps.refused) == 0 && snapshot.stepsUsed+finishSteps <= defaultContentSteps {
		snapshot.finishSteps = finishSteps
		snapshot.finishDiagBytes = finishDiagBytes
		snapshot.contexts = slices.Clone(c.f.Contexts)
		snapshot.data = c.ctxData
		snapshot.fonts = c.f.Fonts
		d.decoded.setFullPageContent(snapshot)
	}
	return c.f, nil
}

func (d *Document) linkCachedPageContent(ctx context.Context, structure *StructureFacts, limits ContentLimits, base *cachedPageContent, callerSteps *ContentSteps, keepData bool) (*ContentFacts, bool) {
	steps := callerSteps
	var savedLeft int
	if steps == nil {
		steps = &ContentSteps{Left: defaultContentSteps - base.stepsUsed}
	} else {
		savedLeft = steps.Left
		steps.Left -= base.stepsUsed
	}
	work := &contentWork{
		steps:       steps,
		diagnostics: base.diagBytes,
		bytes:       base.workBytes,
	}
	g := &graphReader{w: *d.reader, facts: &StructureFacts{Complete: true}}
	g.w.ctx, g.w.nodes, g.w.work = ctx, base.gNodes, work
	g.w.limits.Depth, g.w.limits.Nodes = limits.Depth, limits.Work
	contexts := slices.Clone(base.contexts)
	for i := range contexts {
		if keepData && i < len(base.data) {
			contexts[i].Data = base.data[i]
		} else {
			contexts[i].Data = nil
		}
	}
	c := &contentReader{
		g:      g,
		limits: limits,
		events: base.events,
		f: &ContentFacts{
			Complete:    base.complete,
			Parsed:      base.parsed,
			Contexts:    contexts,
			Links:       []ContentLink{},
			Diagnostics: slices.Clone(base.diags),
			Fonts:       base.fonts,
		},
	}
	c.link(structure)
	if base.finishSteps > 0 {
		_ = g.w.spend(base.finishSteps)
	}
	if work.diagnostics += base.finishDiagBytes; work.diagnostics > maxDiagnosticBytes && work.stopped == nil {
		work.stopped = limitError("diagnostics limit exceeded")
	}
	if g.err != nil || work.stopped != nil {
		if callerSteps != nil {
			callerSteps.Left = savedLeft
		}
		return nil, false
	}
	return c.f, true
}

func (c *contentReader) diag(code, path string, pos *ContentPosition) {
	c.g.w.noteDiagnostic(path)
	c.f.Complete = false
	c.f.Diagnostics = append(c.f.Diagnostics, ContentDiagnostic{Code: code, Path: path, Position: copyPointer(pos)})
}

func (c *contentReader) event() bool {
	if c.g.err != nil {
		return false
	}
	if c.events >= c.limits.Events {
		c.g.err = fmt.Errorf("content event limit")
		return false
	}
	c.events++
	return c.g.spend(stepsPerEvent)
}

func (c *contentReader) pageResources(v SyntaxValue, path string) (SyntaxValue, GraphSlot) {
	seen := map[Ref]bool{}
	for depth := 0; c.g.charge(depth); depth++ {
		if raw, ok := v.Dict["Resources"]; ok {
			s, r := c.g.slot(raw, path+"/Resources", "dictionary", depth, true)
			if s.State != "null" {
				return r, s
			}
		}
		raw := v.Dict["Parent"]
		if raw.Kind == "" {
			return SyntaxValue{}, GraphSlot{State: "absent"}
		}
		if raw.Ref != nil {
			if seen[*raw.Ref] {
				c.diag("resource_parent_cycle", path, nil)
				return SyntaxValue{}, GraphSlot{State: "unverified"}
			}
			seen[*raw.Ref] = true
		}
		s, parent := c.g.slot(raw, path+"/Parent", "dictionary", depth, true)
		if s.State != "present" {
			return SyntaxValue{}, GraphSlot{State: "unverified"}
		}
		v = parent
		path += "/Parent"
	}
	return SyntaxValue{}, GraphSlot{State: "unverified"}
}

// formResources returns the resources of a form XObject. Older forms without any use
// those of the page, also when another form that has some paints them (ISO 32000-1,
// 7.8.3).
func (c *contentReader) formResources(form SyntaxValue, path string, page contentResources) contentResources {
	if raw, ok := form.Dict["Resources"]; ok {
		if slot, value := c.g.slot(raw, path+"/Resources", "dictionary", 0, true); slot.State != "null" {
			return contentResources{value: value, slot: slot}
		}
	}
	return page
}

func (c *contentReader) context(page Ref, form *Ref, at *ContentPosition, raw, owner SyntaxValue, resources, pageResources contentResources, path string, depth int, active map[Ref]bool, font TextFont, mode GraphSlot) {
	if !c.g.charge(depth) || !c.event() {
		return
	}
	if form != nil {
		if active[*form] {
			c.f.Parsed = false
			c.diag("form_cycle", path, at)
			return
		}
		active[*form] = true
		defer delete(active, *form)
	}
	parentKey := c.g.field(owner, "StructParents", path, "integer", 0)
	i := len(c.f.Contexts)
	c.f.Contexts = append(c.f.Contexts, ContentContext{Path: path, Page: page, Form: copyPointer(form), InvokedAt: copyPointer(at), StructParents: parentKey, Resources: resources.slot, PageResources: form != nil && resources.ofPage, Complete: true, Streams: []ContentStream{}, Marked: []MarkedSpan{}, Text: []TextSpan{}})
	if c.captureData && !c.ctxDataLost {
		c.ctxData = append(c.ctxData, nil)
	}
	if c.trace {
		c.f.Contexts[i].Operators = &OperatorTrace{Complete: true, Operators: []ContentOperator{}}
	}
	c.f.Contexts[i].FontResources, c.f.Contexts[i].Fonts = c.fonts.bindings(resources, path)
	data := []byte{}
	slot, v := c.g.slot(raw, path+"/Contents", "stream,array", 0, true)
	if slot.State == "absent" || slot.State == "null" {
		if form != nil {
			c.contextDiag(i, "form_stream_missing", nil)
		}
		return
	}
	if slot.State != "present" {
		c.contextDiag(i, "contents_type_invalid", nil)
		return
	}
	if v.Kind == "array" {
		for j, member := range v.Array {
			if !c.appendStream(i, member, fmt.Sprintf("%s/Contents[%d]", path, j), &data) {
				return
			}
		}
	} else if !c.appendStream(i, raw, path+"/Contents", &data) {
		return
	}
	p := contentParser{c: c, index: i, resources: resources, pageResources: pageResources, depth: depth, active: active, font: font, renderingMode: mode, outer: c.fonts.outer}
	if c.keepData {
		c.f.Contexts[i].Data = data
	}
	if c.captureData && !c.ctxDataLost {
		if len(data) > maxKeptStreams-c.ctxDataBytes {
			c.ctxData, c.ctxDataLost = nil, true
		} else {
			c.ctxDataBytes += len(data)
			c.ctxData[i] = data
		}
	}
	p.l = contentLexer{data: data, charge: c.g.charge, maxRetained: c.limits.Work, acceptG: c.g, store: c.takeStore()}
	for _, stream := range c.f.Contexts[i].Streams {
		p.l.ends = append(p.l.ends, stream.Start+stream.Length)
	}
	spans := len(c.spans)
	p.parse()
	c.f.Contexts[i].Text = append(c.f.Contexts[i].Text, c.spans[spans:]...)
	clear(c.spans[spans:])
	c.spans = c.spans[:spans]
	c.stores = append(c.stores, p.l.store)
	c.fonts.misnested = c.fonts.misnested || len(p.marks) > 0
}

func renderingMode(value int64) GraphSlot {
	return GraphSlot{State: "present", Form: "direct", Value: &GraphValue{Kind: "integer", Integer: &value}}
}

func (c *contentReader) contextDiag(i int, code string, pos *ContentPosition) {
	c.f.Contexts[i].Complete = false
	c.f.Parsed = false
	c.diag(code, c.f.Contexts[i].Path, pos)
}

func (c *contentReader) appendStream(i int, raw SyntaxValue, path string, data *[]byte) bool {
	if !c.event() {
		c.contextDiag(i, "content_limit", nil)
		return false
	}
	s, v := c.g.slot(raw, path, "stream", 0, true)
	ref := slotRef(s)
	c.f.Contexts[i].Streams = append(c.f.Contexts[i].Streams, ContentStream{Path: path, Slot: s, Start: len(*data)})
	if s.State != "present" || ref == nil {
		c.contextDiag(i, "content_stream_unverified", nil)
		return false
	}
	w := &c.g.w
	remaining := c.limits.Bytes - c.bytes
	if remaining <= 0 {
		c.contextDiag(i, "content_byte_limit", nil)
		return false
	}
	previous := w.limits.Bytes
	w.limits.Bytes = remaining
	b, known, err := w.contentStreamBytes(*ref, v)
	w.limits.Bytes = previous
	if err != nil || !known {
		c.contextDiag(i, "content_decode_unavailable", nil)
		return false
	}
	c.bytes += int64(len(b))
	c.g.spend(len(b) / contentBytesPerStep)
	c.f.Contexts[i].Streams[len(c.f.Contexts[i].Streams)-1].Length = len(b)
	if len(*data) == 0 && len(b) > 0 {
		*data = b[:len(b):len(b)]
	} else {
		*data = append(*data, b...)
	}
	return true
}

func (c *contentReader) resource(resources SyntaxValue, category, name, path string) (GraphSlot, SyntaxValue) {
	c.named++
	f, v := c.g.slot(resources.Dict[category], path+"/"+category, "dictionary", 0, true)
	if f.State != "present" {
		return f, SyntaxValue{}
	}
	return c.g.slot(v.Dict[name], fmt.Sprintf("%s/%s/%x", path, category, []byte(name)), "", 0, true)
}

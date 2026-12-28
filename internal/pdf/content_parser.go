package pdf

import (
	"errors"
	"fmt"
	"sort"
	"unicode/utf8"
)

type contentParser struct {
	c                  *contentReader
	l                  contentLexer
	index, depth       int
	resources          contentResources
	pageResources      contentResources
	active             map[Ref]bool
	stack              []int
	marked             []int // a copy of stack for the texts, or nil after a change
	text               bool
	textDepth          int
	compat             int
	font               TextFont
	renderingMode      GraphSlot
	fontStack          []graphicsState
	fontOverflow       int
	fontBeforeOverflow TextFont
	modeBeforeOverflow GraphSlot
	marks              []TextReplacement // of the open marked-content sequences, for PageFonts
	outer              TextReplacement   // around this content
}

type graphicsState struct {
	font          TextFont
	renderingMode GraphSlot
}

// Fixed operators use n (number), i (integer), s (string), / (name), a
// (array), p (property dictionary/name). Variable color operators use *.
var contentSignatures = map[string]string{
	"q": "", "Q": "", "cm": "nnnnnn", "w": "n", "J": "i", "j": "i", "M": "n", "d": "an", "ri": "/", "i": "n", "gs": "/",
	"m": "nn", "l": "nn", "c": "nnnnnn", "v": "nnnn", "y": "nnnn", "h": "", "re": "nnnn", "S": "", "s": "", "f": "", "F": "", "f*": "", "B": "", "B*": "", "b": "", "b*": "", "n": "", "W": "", "W*": "",
	"BT": "", "ET": "", "Tc": "n", "Tw": "n", "Tz": "n", "TL": "n", "Tf": "/n", "Tr": "i", "Ts": "n", "Td": "nn", "TD": "nn", "Tm": "nnnnnn", "T*": "", "Tj": "s", "TJ": "a", "'": "s", "\"": "nns",
	"CS": "/", "cs": "/", "SC": "*", "SCN": "*", "sc": "*", "scn": "*", "G": "n", "g": "n", "RG": "nnn", "rg": "nnn", "K": "nnnn", "k": "nnnn", "sh": "/", "Do": "/",
	"MP": "/", "DP": "/p", "BMC": "/", "BDC": "/p", "EMC": "", "BX": "", "EX": "", "d0": "nn", "d1": "nnnnnn", "BI": "",
}

// operatorNames has the operators by their own spelling, so that reading one of them needs
// no memory.
var operatorNames = func() map[string]string {
	names := map[string]string{"ID": "ID", "EI": "EI"}
	for name := range contentSignatures {
		names[name] = name
	}
	return names
}()

func operatorName(word []byte) string {
	if name, known := operatorNames[string(word)]; known {
		return name
	}
	return string(word)
}

func (p *contentParser) position(offset int) ContentPosition {
	streams := p.c.f.Contexts[p.index].Streams
	if len(streams) == 1 {
		s := streams[0]
		if r := slotRef(s.Slot); r != nil {
			if offset < s.Start+s.Length {
				return ContentPosition{Stream: *r, Offset: offset - s.Start, Segment: 0}
			}
			return ContentPosition{Stream: *r, Offset: s.Length, Segment: 0}
		}
		return ContentPosition{}
	}
	i := sort.Search(len(streams), func(i int) bool { return offset < streams[i].Start+streams[i].Length })
	if i < len(streams) {
		if r := slotRef(streams[i].Slot); r != nil {
			return ContentPosition{Stream: *r, Offset: offset - streams[i].Start, Segment: i}
		}
	}
	if len(streams) > 0 {
		s := streams[len(streams)-1]
		if r := slotRef(s.Slot); r != nil {
			return ContentPosition{Stream: *r, Offset: s.Length, Segment: len(streams) - 1}
		}
	}
	return ContentPosition{}
}

func (p *contentParser) fail(code string, offset int) {
	// A work stop can interrupt a word or operand. Its prefix is not evidence
	// that the source token was malformed.
	if p.c.g.err != nil {
		code = "content_limit"
	}
	pos := p.position(offset)
	p.c.contextDiag(p.index, code, &pos)
}

// failSlot is fail for a value that was read into the slot.
func (p *contentParser) failSlot(slot GraphSlot, code string, offset int) {
	p.fail(code, offset)
	// After a stop, fail has named the limit instead.
	if slot.State == "unverified" && p.c.g.err == nil {
		p.c.f.Diagnostics[len(p.c.f.Diagnostics)-1].Unresolved = true
	}
}

func (p *contentParser) endPosition(offset int) ContentPosition {
	streams := p.c.f.Contexts[p.index].Streams
	if len(streams) == 1 {
		s := streams[0]
		if offset > s.Start && offset <= s.Start+s.Length {
			if ref := slotRef(s.Slot); ref != nil {
				return ContentPosition{Stream: *ref, Offset: offset - s.Start, Segment: 0}
			}
		}
		return p.position(offset)
	}
	i := sort.Search(len(streams), func(i int) bool { return offset <= streams[i].Start+streams[i].Length })
	if i < len(streams) && offset > streams[i].Start {
		if ref := slotRef(streams[i].Slot); ref != nil {
			return ContentPosition{Stream: *ref, Offset: offset - streams[i].Start, Segment: i}
		}
	}
	return p.position(offset)
}

func (p *contentParser) parse() {
	store := p.l.store
	store.next()
	start := 0
	for p.l.space() && p.l.pos < len(p.l.data) && p.c.g.err == nil {
		at := p.l.pos
		if len(store.operands) == 0 {
			start = at
		}
		if contentOperand(p.l.data[at]) {
			if err := p.l.operand(); err != nil {
				p.fail(err.Error(), at)
				return
			}
			continue
		}
		op := operatorName(p.l.token())
		if op == "true" || op == "false" || op == "null" {
			p.l.pos = at
			if err := p.l.operand(); err != nil {
				p.fail(err.Error(), at)
				return
			}
			continue
		}
		operands := store.operands
		if !p.c.g.spend(1) {
			p.fail("content_limit", at)
			return
		}
		signature, known := contentSignatures[op]
		if !known {
			if p.compat > 0 && op != "" {
				if !p.record(op, operands, start, false) {
					return
				}
				store.next()
				p.l.retained = 0
				continue
			}
			p.fail("unknown_operator", at)
			return
		}
		if !contentArguments(signature, store, operands, op) {
			p.fail("operator_operands_invalid", at)
			return
		}
		if !p.record(op, operands, start, true) {
			return
		}
		if !p.operator(op, operands, start) {
			return
		}
		store.next()
		p.l.retained = 0
	}
	if p.c.g.err != nil {
		p.fail("content_limit", p.l.pos)
		return
	}
	if len(store.operands) > 0 {
		p.fail("trailing_operands", p.l.pos)
	}
	if len(p.stack) > 0 {
		p.fail("marked_unclosed", p.l.pos)
	}
	if p.text {
		p.fail("text_unclosed", p.l.pos)
	}
	if p.compat > 0 {
		p.fail("compatibility_unclosed", p.l.pos)
	}
	p.c.f.Contexts[p.index].SaveUnclosed = len(p.fontStack) > 0 || p.fontOverflow > 0
}

func contentArguments(signature string, store *operandStore, args []ContentValue, op string) bool {
	if signature == "*" {
		for i, v := range args {
			if !v.IsNumber() && !(v.Kind == KindName && i == len(args)-1 && (op == "SCN" || op == "scn")) {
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
			if kind != KindInt && kind != KindReal {
				return false
			}
		case 'i':
			if kind != KindInt {
				return false
			}
		case 's':
			if kind != KindString {
				return false
			}
		case '/':
			if kind != KindName {
				return false
			}
		case 'a':
			if kind != KindArray {
				return false
			}
		case 'p':
			if kind != KindDict && kind != KindName {
				return false
			}
		default:
			return false
		}
	}
	if op == "TJ" || op == "d" {
		for _, v := range store.Items(args[0]) {
			if !v.IsNumber() && !(op == "TJ" && v.Kind == KindString) {
				return false
			}
		}
	}
	return true
}

func (p *contentParser) operator(op string, args []ContentValue, start int) bool {
	s := p.l.store
	switch op {
	case "Tf":
		p.font = p.c.fonts.selectFont(p.c.f.Contexts[p.index], s.Name(args[0]), args[1].Number())
	case "Tr":
		p.renderingMode = p.mode(args[0])
	case "q":
		if p.fontOverflow > 0 {
			p.fontOverflow++
			p.font = TextFont{State: "unverified"}
			p.renderingMode = GraphSlot{State: "unverified"}
		} else if len(p.fontStack) >= p.c.limits.Depth {
			p.fontOverflow, p.fontBeforeOverflow, p.modeBeforeOverflow = 1, p.font, p.renderingMode
			p.font = TextFont{State: "unverified"}
			p.renderingMode = GraphSlot{State: "unverified"}
			p.c.fonts.diagnostic("font_graphics_depth_limit", p.c.f.Contexts[p.index].Path)
		} else {
			p.fontStack = append(p.fontStack, graphicsState{font: p.font, renderingMode: p.renderingMode})
		}
	case "Q":
		if p.fontOverflow > 0 {
			p.fontOverflow--
			p.font = TextFont{State: "unverified"}
			p.renderingMode = GraphSlot{State: "unverified"}
			if p.fontOverflow == 0 {
				p.font = p.fontBeforeOverflow
				p.renderingMode = p.modeBeforeOverflow
			}
		} else if len(p.fontStack) == 0 {
			p.c.f.Contexts[p.index].RestoreUnmatched = true
			p.font = TextFont{State: "unverified"}
			p.renderingMode = GraphSlot{State: "unverified"}
			p.c.fonts.diagnostic("font_graphics_underflow", p.c.f.Contexts[p.index].Path)
		} else {
			state := p.fontStack[len(p.fontStack)-1]
			p.font, p.renderingMode = state.font, state.renderingMode
			p.fontStack = p.fontStack[:len(p.fontStack)-1]
		}
	case "gs":
		p.font = p.c.fonts.graphicsFont(p.resources, p.c.f.Contexts[p.index].Path, s.Name(args[0]), p.font)
	case "BMC", "BDC":
		if p.c.fontsOnly {
			p.mark(op, args)
			return true
		}
		if len(p.stack) >= p.c.limits.Depth {
			p.fail("marked_depth_limit", start)
			return false
		}
		if !p.c.event() {
			return false
		}
		tagBytes := s.Bytes(args[0])
		m := MarkedSpan{Tag: p.c.g.copyBytes(tagBytes), Start: p.position(start), Properties: GraphSlot{State: "absent"}, MCIDSource: GraphSlot{State: "absent"}, Artifact: string(tagBytes) == "Artifact", ArtifactType: GraphSlot{State: "absent"}, ArtifactSubtype: GraphSlot{State: "absent"}}
		if len(p.stack) > 0 {
			m.Parent = copyPointer(&p.stack[len(p.stack)-1])
		}
		if op == "BDC" {
			if args[1].Kind == KindDict {
				if items := s.Items(args[1]); len(items) == 2 && string(s.Bytes(items[0])) == "MCID" && items[1].Kind == KindInt && items[1].Int() >= 0 {
					if p.c.fastInlineMCID(&m, items[1].Int()) {
						ctx := &p.c.f.Contexts[p.index]
						p.stack, p.marked = append(p.stack, len(ctx.Marked)), nil
						ctx.Marked = append(ctx.Marked, m)
						return true
					}
				}
			}
			var properties SyntaxValue
			if args[1].Kind == KindName {
				propName := s.Name(args[1])
				m.PropertyName = p.c.g.copyBytes(s.Bytes(args[1]))
				m.Properties, properties = p.c.resource(p.resources.value, "Properties", propName, p.c.f.Contexts[p.index].Path)
			} else {
				m.Properties, properties = p.c.g.slot(s.SyntaxValue(args[1]), "content/properties", "dictionary", 0, true)
			}
			if m.Properties.State != "present" || properties.Kind != "dictionary" || properties.Duplicate {
				p.failSlot(m.Properties, "marked_properties_invalid", start)
				return false
			}
			if !p.c.readProperties(&m, properties) {
				p.failSlot(m.MCIDSource, "mcid_invalid", start)
				return false
			}
		}
		ctx := &p.c.f.Contexts[p.index]
		p.stack, p.marked = append(p.stack, len(ctx.Marked)), nil
		ctx.Marked = append(ctx.Marked, m)
	case "EMC":
		if p.c.fontsOnly {
			p.mark(op, args)
			return true
		}
		if len(p.stack) == 0 {
			p.fail("marked_underflow", start)
			return false
		}
		if p.text && len(p.stack) == p.textDepth {
			p.fail("marked_text_crossing", start)
			return false
		}
		end := p.endPosition(p.l.pos)
		p.c.f.Contexts[p.index].Marked[p.stack[len(p.stack)-1]].End = &end
		p.stack, p.marked = p.stack[:len(p.stack)-1], nil
	case "BT":
		if p.text {
			p.fail("text_nested", start)
			return false
		}
		p.text = true
		p.textDepth = len(p.stack)
	case "ET":
		if !p.text {
			p.fail("text_underflow", start)
			return false
		}
		if len(p.stack) != p.textDepth {
			p.fail("marked_text_crossing", start)
			return false
		}
		p.text = false
	case "Tj", "TJ", "'", "\"":
		if !p.text {
			p.fail("text_show_outside_object", start)
			return false
		}
		if !p.c.event() {
			return false
		}
		ctx := &p.c.f.Contexts[p.index]
		p.c.fonts.replaced = p.replacement()
		p.c.fonts.render = renderVisibility(p.renderingMode)
		strings := p.c.fonts.text(p.font, op, s, args)
		if p.marked == nil {
			p.marked = append(make([]int, 0, len(p.stack)), p.stack...)
		}
		pos := p.position(start)
		p.c.spans = append(p.c.spans, TextSpan{Operator: op, Start: pos, End: p.endPosition(p.l.pos), Marked: p.marked, Font: p.font, RenderingMode: p.renderingMode, Strings: strings})
		if len(p.stack) > 0 {
			ctx.TextInside++
		} else {
			ctx.TextOutside++
		}
		if p.c.fontsOnly && !p.glyphs(args[len(args)-1], pos) {
			return false
		}
	case "Do":
		if !p.form(s.Name(args[0]), p.position(start)) {
			return false
		}
	case "BI":
		if err := p.inlineImage(); err != nil {
			if p.c.fontsOnly && errors.Is(err, errInlineExtent) && p.c.g.err == nil && p.endsWithImage() {
				return false // there is nothing more to find
			}
			p.fail(err.Error(), start)
			return false
		}
		p.c.f.Contexts[p.index].InlineImages++
	case "BX":
		p.compat++
	case "EX":
		if p.compat == 0 {
			p.fail("compatibility_underflow", start)
			return false
		}
		p.compat--
	}
	return true
}

// readProperties fills in a span from its property list. It returns false when the MCID is invalid.
func (c *contentReader) readProperties(m *MarkedSpan, properties SyntaxValue) bool {
	value := c.g.value(properties, 0)
	m.Properties.Value = &value
	m.MCIDSource = c.g.field(properties, "MCID", "content/properties", "integer", 0)
	// Null dictionary entries behave as absent (ISO 32000-1 7.3.9).
	// Keep MCIDSource unchanged so the snapshot retains the source state.
	if m.MCIDSource.State != "absent" && m.MCIDSource.State != "null" {
		mcid := integerSlot(m.MCIDSource)
		if mcid == nil || *mcid < 0 {
			return false
		}
		m.MCID = copyPointer(mcid)
	}
	m.ArtifactType = c.g.field(properties, "Type", "content/properties", "name", 0)
	m.ArtifactSubtype = c.g.field(properties, "Subtype", "content/properties", "name", 0)
	return true
}

var mcidKeyBytes = []byte("MCID")

const mcidSlabBlock = 256

// fastInlineMCID fills in the span of a BDC with the usual << /MCID N >>. It charges what
// graphReader.slot and readProperties charge for it: four nodes, steps and bytes. It returns
// false, and charges nothing, when they are not left.
func (c *contentReader) fastInlineMCID(m *MarkedSpan, n int64) bool {
	g := c.g
	if g.err != nil || g.w.ctx.Err() != nil || g.w.limits.Depth < 1 || g.w.nodes+4 > g.w.limits.Nodes || 4 > g.w.limits.Bytes-g.copiedBytes {
		return false
	}
	if g.w.work != nil && (g.w.work.stopped != nil || g.w.work.steps.Left < 4) {
		return false
	}
	g.w.nodes += 4
	_ = g.w.spend(4)
	g.copiedBytes += 4
	if len(c.mcidInts) == cap(c.mcidInts) {
		c.mcidInts = make([]int64, 0, mcidSlabBlock)
	}
	c.mcidInts = append(c.mcidInts, n)
	ip := &c.mcidInts[len(c.mcidInts)-1]
	if len(c.mcidEntries) == cap(c.mcidEntries) {
		c.mcidEntries = make([]GraphEntry, 0, mcidSlabBlock)
	}
	ei := len(c.mcidEntries)
	c.mcidEntries = append(c.mcidEntries, GraphEntry{Name: mcidKeyBytes, Value: GraphValue{Kind: "integer", Integer: ip}})
	entries := c.mcidEntries[ei : ei+1 : ei+1]
	if cap(c.mcidValues)-len(c.mcidValues) < 2 {
		c.mcidValues = make([]GraphValue, 0, 2*mcidSlabBlock)
	}
	vi := len(c.mcidValues)
	c.mcidValues = append(c.mcidValues, GraphValue{Kind: "dictionary", Entries: entries}, GraphValue{Kind: "integer", Integer: ip})
	m.Properties = GraphSlot{State: "present", Form: "direct", Value: &c.mcidValues[vi]}
	m.MCIDSource = GraphSlot{State: "present", Form: "direct", Value: &c.mcidValues[vi+1]}
	m.MCID = ip
	return true
}

func (p *contentParser) form(name string, at ContentPosition) bool {
	ctx := p.c.f.Contexts[p.index]
	f, v := p.c.resource(p.resources.value, "XObject", name, ctx.Path)
	ref := slotRef(f)
	if f.State != "present" || v.Kind != "stream" || ref == nil {
		p.failSlot(f, "xobject_unavailable", p.l.pos)
		return false
	}
	s, subtype := p.c.g.slot(v.Dict["Subtype"], ctx.Path+"/XObject/Subtype", "name", 0)
	if s.State != "present" {
		p.failSlot(s, "xobject_subtype_invalid", p.l.pos)
		return false
	}
	if subtype.Name == "Image" {
		return true
	}
	if subtype.Name != "Form" {
		p.fail("xobject_subtype_unsupported", p.l.pos)
		return false
	}
	p.c.forms++
	resources := p.c.formResources(v, ctx.Path+"/Form", p.pageResources)
	path := fmt.Sprintf("%s/forms/%d@%d:%d", ctx.Path, len(p.c.f.Contexts), at.Stream.Object, at.Offset)
	p.inside(*ref, false, func() {
		p.c.context(ctx.Page, ref, &at, SyntaxValue{Kind: "reference", Ref: ref}, v, resources, p.pageResources, path, p.depth+1, p.active, p.font, p.renderingMode)
	})
	return p.c.g.err == nil
}

func (p *contentParser) mode(v ContentValue) GraphSlot {
	if !p.c.g.charge(0) {
		return GraphSlot{State: "unverified"}
	}
	n := v.Int()
	value := GraphValue{Kind: "integer", Integer: &n}
	return GraphSlot{State: "present", Form: "direct", Value: &value}
}

// Recording has its own event charge. A truncated record is never appended.
func (p *contentParser) record(op string, args []ContentValue, start int, known bool) bool {
	if !p.c.trace {
		return true
	}
	// JSON strings cannot preserve invalid UTF-8 keyword bytes. Keep an
	// incomplete prefix instead of publishing a replacement operator spelling.
	if !known && !utf8.ValidString(op) {
		p.fail("operator_name_invalid", start)
		return false
	}
	if !p.c.event() {
		p.fail("content_limit", start)
		return false
	}
	r := ContentOperator{Operator: op, Known: known, Start: p.position(start), End: p.endPosition(p.l.pos), Operands: []GraphValue{}}
	if p.c.traceOperands {
		s := p.l.store
		for _, a := range args {
			r.Operands = append(r.Operands, p.c.g.value(s.SyntaxValue(a), 0))
		}
	}
	if p.c.g.err != nil {
		p.fail("content_limit", start)
		return false
	}
	trace := p.c.f.Contexts[p.index].Operators
	trace.Operators = append(trace.Operators, r)
	return true
}

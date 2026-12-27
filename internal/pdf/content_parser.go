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
		if !contentArguments(signature, operands, op) {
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

func contentArguments(signature string, args []SyntaxValue, op string) bool {
	if signature == "*" {
		for i, v := range args {
			if v.Kind != "integer" && v.Kind != "real" && !(v.Kind == "name" && i == len(args)-1 && (op == "SCN" || op == "scn")) {
				return false
			}
		}
		return true
	}
	if len(signature) != len(args) {
		return false
	}
	for i, s := range signature {
		kind := args[i].Kind
		if !(s == 'n' && (kind == "integer" || kind == "real") || s == 'i' && kind == "integer" || s == 's' && kind == "string" || s == '/' && kind == "name" || s == 'a' && kind == "array" || s == 'p' && (kind == "dictionary" || kind == "name")) {
			return false
		}
	}
	if op == "TJ" || op == "d" {
		for _, v := range args[0].Array {
			if v.Kind != "integer" && v.Kind != "real" && !(op == "TJ" && v.Kind == "string") {
				return false
			}
		}
	}
	return true
}

func (p *contentParser) operator(op string, args []SyntaxValue, start int) bool {
	pos := p.position(start)
	switch op {
	case "Tf":
		p.font = p.c.fonts.selectFont(p.c.f.Contexts[p.index], args[0].Name, fontNumber(args[1]))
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
		p.font = p.c.fonts.graphicsFont(p.resources, p.c.f.Contexts[p.index].Path, args[0].Name, p.font)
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
		m := MarkedSpan{Tag: p.c.g.copyBytes([]byte(args[0].Name)), Start: pos, Properties: GraphSlot{State: "absent"}, MCIDSource: GraphSlot{State: "absent"}, Artifact: args[0].Name == "Artifact", ArtifactType: GraphSlot{State: "absent"}, ArtifactSubtype: GraphSlot{State: "absent"}}
		if len(p.stack) > 0 {
			m.Parent = copyPointer(&p.stack[len(p.stack)-1])
		}
		if op == "BDC" {
			raw := args[1]
			var properties SyntaxValue
			if raw.Kind == "name" {
				m.PropertyName = p.c.g.copyBytes([]byte(raw.Name))
				m.Properties, properties = p.c.resource(p.resources.value, "Properties", raw.Name, p.c.f.Contexts[p.index].Path)
			} else {
				m.Properties, properties = p.c.g.slot(raw, "content/properties", "dictionary", 0, true)
			}
			if m.Properties.State != "present" || properties.Kind != "dictionary" || properties.Duplicate {
				p.failSlot(m.Properties, "marked_properties_invalid", start)
				return false
			}
			value := p.c.g.value(properties, 0)
			m.Properties.Value = &value
			m.MCIDSource = p.c.g.field(properties, "MCID", "content/properties", "integer", 0)
			// Null dictionary entries behave as absent (ISO 32000-1 7.3.9).
			// Keep MCIDSource unchanged so the snapshot retains the source state.
			if m.MCIDSource.State != "absent" && m.MCIDSource.State != "null" {
				mcid := integerSlot(m.MCIDSource)
				if mcid == nil || *mcid < 0 {
					p.failSlot(m.MCIDSource, "mcid_invalid", start)
					return false
				}
				m.MCID = copyPointer(mcid)
			}
			m.ArtifactType = p.c.g.field(properties, "Type", "content/properties", "name", 0)
			m.ArtifactSubtype = p.c.g.field(properties, "Subtype", "content/properties", "name", 0)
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
		strings := p.c.fonts.text(p.font, op, args)
		if p.marked == nil {
			p.marked = append(make([]int, 0, len(p.stack)), p.stack...)
		}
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
		if !p.form(args[0].Name, pos) {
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

func (p *contentParser) mode(v SyntaxValue) GraphSlot {
	slot := GraphSlot{State: "present", Form: "direct"}
	value := p.c.g.value(v, 0)
	if p.c.g.err != nil {
		return GraphSlot{State: "unverified"}
	}
	slot.Value = &value
	return slot
}

// Recording has its own event charge. A truncated record is never appended.
func (p *contentParser) record(op string, args []SyntaxValue, start int, known bool) bool {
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
		for _, a := range args {
			r.Operands = append(r.Operands, p.c.g.value(a, 0))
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

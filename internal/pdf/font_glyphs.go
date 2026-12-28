package pdf

import (
	"bytes"
	"fmt"
)

// type3Glyphs says how a Type 3 font draws its glyphs (ISO 32000-1, 9.6.5).
type type3Glyphs struct {
	id        string            // of the font, see provenGlyph
	resources *contentResources // nil when they are those of the page
	streams   map[string]SyntaxValue
	// allStreams says that a name without a stream shows nothing. Otherwise that is not
	// known.
	allStreams bool
}

func (f *fontReader) type3Glyphs(font SyntaxValue, id, path string) *type3Glyphs {
	absent := func(s GraphSlot) bool { return s.State == "absent" || s.State == "null" }
	t := &type3Glyphs{id: id}
	if slot, resources := f.g.slot(font.Dict["Resources"], path+"/Resources", "dictionary", 0, true); !absent(slot) {
		t.resources = &contentResources{value: resources, slot: slot}
	}
	slot, streams := f.g.slot(font.Dict["CharProcs"], path+"/CharProcs", "dictionary", 0, true)
	t.allStreams = absent(slot) || slot.State == "present" && !streams.Duplicate
	if t.allStreams {
		t.streams = streams.Dict
	}
	return t
}

// useless says whether nothing in the resources can lead to a font.
func (r *contentResources) useless() bool {
	if r.slot.State != "present" || r.value.Duplicate {
		return false
	}
	for _, key := range []string{"Font", "ExtGState", "XObject"} {
		if kind := r.value.Dict[key].Kind; kind != "" && kind != "null" {
			return false
		}
	}
	return true
}

// glyphUse is a glyph of a font in a text rendering mode, which the texts in it inherit.
type glyphUse struct {
	font, code int // unknownGlyph for the code
	mode       int64
}

const unknownGlyph = -1

// glyphs reads those that a text shows as if they were forms: the graphics state and the
// limits are the same. It returns false when a limit is reached. In mode 3 a Type 3 font
// shows nothing (ISO 32000-1, 9.3.6), whatever its glyphs do.
func (p *contentParser) glyphs(text ContentValue, at ContentPosition) bool {
	if p.font.State != "present" || p.font.Resource == nil {
		return true
	}
	use := glyphUse{font: *p.font.Resource, mode: -1}
	decoder := p.c.fonts.decoders[use.font]
	font := decoder.glyphs
	if font == nil || font.resources != nil && font.resources.useless() {
		return true
	}
	if mode := integerSlot(p.renderingMode); mode != nil && *mode >= 0 && *mode <= 7 {
		use.mode = *mode
	}
	if use.mode == 3 {
		return true
	}
	resources, id := p.pageResources, ""
	if font.resources != nil { // the references in them are the same for all pages
		resources, id = *font.resources, font.id
	}
	store := p.l.store
	var single [1]ContentValue
	strings := single[:]
	single[0] = text
	if text.Kind == KindArray {
		strings = store.Items(text)
	}
	for _, s := range strings {
		if s.Kind != KindString {
			continue
		}
		for _, code := range store.Bytes(s) {
			use.code = int(code)
			if p.c.glyphs[use] {
				continue
			}
			if p.c.glyphs == nil {
				p.c.glyphs = map[glyphUse]bool{}
			}
			p.c.glyphs[use] = true
			if !p.c.g.spend(stepsPerGlyph) {
				return false
			}
			name, named := decoder.differences[uint32(code)]
			stream, found := font.streams[string(name)]
			if named && !found && font.allStreams {
				continue // this code shows nothing
			}
			if !named || use.mode < 0 { // it may be invisible, also when it sets a mode itself
				stream = SyntaxValue{}
			}
			if ref := stream.Ref; ref != nil && (p.c.proven(provenGlyph{stream: *ref}) || id != "" && p.c.proven(provenGlyph{*ref, id})) {
				continue
			}
			if !p.glyph(use, stream, resources, id, at) {
				return false
			}
		}
	}
	return true
}

// provenGlyph is a glyph that was read to the end and shows no text and no form. When it
// names a resource, that is true for one font only, which has resources of its own.
type provenGlyph struct {
	stream Ref
	font   string // empty when it is true for all fonts
}

func (c *contentReader) proven(g provenGlyph) bool { return c.g.w.work.steps.proven[g] }

// glyph takes an empty stream when it is not known, and the id of a font with resources of
// its own.
func (p *contentParser) glyph(use glyphUse, raw SyntaxValue, resources contentResources, id string, at ContentPosition) bool {
	c, page := p.c, p.c.f.Contexts[p.index].Page
	path := fmt.Sprintf("%s/glyphs/%d", p.c.f.Contexts[p.index].Path, len(c.glyphs))
	slot, stream := c.g.slot(raw, path, "stream", 0, true)
	if slot.State == "null" {
		return true
	}
	ref, i := presentRef(slot), len(c.f.Contexts)
	if ref == nil {
		use.code = unknownGlyph
		if c.glyphs[use] || !c.event() {
			return c.g.err == nil
		}
		c.glyphs[use] = true
		unknown := ContentContext{Path: path, Page: page, InvokedAt: &at, Resources: resources.slot, PageResources: resources.ofPage, Glyph: true, GlyphsUnknown: true, Complete: true}
		unknown.FontResources, unknown.Fonts = c.fonts.bindings(resources, path)
		c.f.Contexts = append(c.f.Contexts, unknown)
		if state := resources.slot.State; state != "absent" && state != "null" && (state != "present" || resources.value.Duplicate || resources.value.Dict["XObject"].Kind != "" || resources.value.Dict["ExtGState"].Kind != "") {
			c.contextDiag(i, "glyph_unavailable", nil) // it may use other fonts too
		}
		return c.g.err == nil
	}
	named, forms := c.named, c.forms
	p.inside(*ref, true, func() {
		c.context(page, ref, &at, raw, stream, resources, p.pageResources, path, p.depth+1, p.active, p.font, p.renderingMode)
	})
	if c.g.err != nil || i == len(c.f.Contexts) {
		return c.g.err == nil
	}
	glyph := &c.f.Contexts[i]
	glyph.Glyph = true
	if !glyph.Complete || len(glyph.Text) > 0 || c.forms > forms {
		return true
	}
	if c.named == named {
		id = ""
	} else if id == "" { // on another page the name can stand for a form
		return true
	}
	steps := c.g.w.work.steps
	if steps.proven == nil {
		steps.proven = map[provenGlyph]bool{}
	}
	steps.proven[provenGlyph{*raw.Ref, id}] = true
	c.f.Contexts = c.f.Contexts[:i] // a font can have many of them
	return true
}

// endsWithImage says whether nothing after an inline image, whose length is not known, can
// show a text or form. The parser is at the data of the image, which certainly goes on to
// the first EI. When there is none in the same stream, or a limit is reached, the answer is
// no. A stream ends a word (ISO 32000-1, 7.8.2).
func (p *contentParser) endsWithImage() bool {
	image, start := true, p.l.pos
	for _, end := range p.l.ends[p.l.segment:] {
		word := start
		for i := start; i <= end; i++ {
			if (i-start)%searchedAtOnce == 0 {
				next := min(searchedAtOnce, end-i)
				if !p.c.g.charge(0) || !p.c.g.spend(next/contentBytesPerStep) {
					return false
				}
			}
			if i < end && !rawPDFDelimiter(p.l.data[i]) {
				continue
			}
			switch w := p.l.data[word:i]; {
			case image:
				image = !bytes.HasSuffix(w, []byte("EI"))
			case len(w) > 2:
			case string(w) == "Tj", string(w) == "TJ", string(w) == "'", string(w) == "\"", string(w) == "Do":
				return false
			}
			word = i + 1
		}
		if image {
			return false
		}
		start = end
	}
	return true
}

// searchedAtOnce is how many bytes are searched before the limits are looked at again.
const searchedAtOnce = 1 << 16

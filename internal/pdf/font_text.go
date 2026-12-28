package pdf

import (
	"fmt"
	"slices"
	"sort"
)

var (
	emptyTextCodes      = []TextCode{}
	emptyTextCodesSlice = []TextCodes{}
)

func fontNumber(v SyntaxValue) float64 {
	if v.Integer != nil {
		return float64(*v.Integer)
	}
	return v.Number
}

func (f *fontReader) selectFont(ctx ContentContext, name string, size float64) TextFont {
	r := TextFont{State: "absent", Name: f.g.copyBytes([]byte(name)), Size: &size}
	i := sort.Search(len(ctx.Fonts), func(i int) bool { return string(ctx.Fonts[i].Name) >= name }) // fontBindings sorts them
	if i < len(ctx.Fonts) && string(ctx.Fonts[i].Name) == name {
		r.State, r.Resource = ctx.Fonts[i].Slot.State, copyPointer(&ctx.Fonts[i].Resource)
		return r
	}
	if f.g.err != nil || ctx.FontResources.State != "present" && ctx.FontResources.State != "absent" && ctx.FontResources.State != "null" {
		r.State = "unverified"
	}
	f.diagnostic("text_font_unavailable", ctx.Path)
	return r
}

func (f *fontReader) graphicsFont(resources contentResources, path, name string, current TextFont) TextFont {
	p := fmt.Sprintf("%s/ExtGState/%x", path, []byte(name))
	s, states := f.g.slot(resources.value.Dict["ExtGState"], path+"/ExtGState", "dictionary", 0, true)
	if s.State != "present" {
		f.diagnostic("font_graphics_state_unavailable", p)
		return TextFont{State: "unverified"}
	}
	s, state := f.g.slot(states.Dict[name], p, "dictionary", 0, true)
	if s.State != "present" || state.Duplicate {
		f.diagnostic("font_graphics_state_unavailable", p)
		return TextFont{State: "unverified"}
	}
	s, font := f.g.slot(state.Dict["Font"], p+"/Font", "array", 0, true)
	if s.State == "absent" || s.State == "null" {
		return current
	}
	if s.State != "present" || len(font.Array) != 2 {
		f.diagnostic("font_graphics_state_invalid", p)
		return TextFont{State: "unverified"}
	}
	sizeSlot, size := f.g.slot(font.Array[1], p+"/Font[1]", "integer,real", 0)
	slot, v := f.g.slot(font.Array[0], p+"/Font[0]", "dictionary", 0, true)
	if sizeSlot.State != "present" || slot.State != "present" {
		f.diagnostic("font_graphics_state_invalid", p)
		return TextFont{State: "unverified"}
	}
	index := f.add(slot, v, p+"/Font[0]", 0)
	n := fontNumber(size)
	return TextFont{State: "present", Resource: &index, Size: &n, Origin: "gs"}
}

// text decodes the strings that an operator shows.
func (f *fontReader) text(font TextFont, op string, store *operandStore, args []ContentValue) []TextCodes {
	last := args[len(args)-1]
	switch {
	case op == "TJ":
		items := store.Items(last)
		f.tjTmp = f.tjTmp[:0]
		f.joinTJStrings(store, items, func(text []byte) { f.tjTmp = append(f.tjTmp, f.decode(font, text)) })
		return f.allocTextCodes(f.tjTmp)
	case last.Kind == KindString:
		tc := f.decode(font, store.Bytes(last))
		if len(f.textCodesBuf) == cap(f.textCodesBuf) {
			f.textCodesBuf = make([]TextCodes, 0, textCodesBlock)
		}
		i := len(f.textCodesBuf)
		f.textCodesBuf = append(f.textCodesBuf, tc)
		return f.textCodesBuf[i : i+1 : i+1]
	}
	return emptyTextCodesSlice
}

func (f *fontReader) allocTextCodes(src []TextCodes) []TextCodes {
	n := len(src)
	if n == 0 {
		return emptyTextCodesSlice
	}
	if n > textCodesBlock/2 {
		return slices.Clone(src)
	}
	if cap(f.textCodesBuf)-len(f.textCodesBuf) < n {
		f.textCodesBuf = make([]TextCodes, 0, textCodesBlock)
	}
	start := len(f.textCodesBuf)
	f.textCodesBuf = append(f.textCodesBuf, src...)
	return f.textCodesBuf[start : start+n : start+n]
}

func (f *fontReader) allocCodeBytes(data []byte) []byte {
	n := len(data)
	if n == 0 {
		return nil
	}
	if n > codeByteBlock/2 {
		return append([]byte(nil), data...)
	}
	if cap(f.codeBytes)-len(f.codeBytes) < n {
		f.codeBytes = make([]byte, 0, codeByteBlock)
	}
	start := len(f.codeBytes)
	f.codeBytes = append(f.codeBytes, data...)
	return f.codeBytes[start : start+n : start+n]
}

func (f *fontReader) allocCodes(src []TextCode) []TextCode {
	n := len(src)
	if n == 0 {
		return emptyTextCodes
	}
	if n > codeSliceBlock/2 {
		return slices.Clone(src)
	}
	if cap(f.codeBuf)-len(f.codeBuf) < n {
		f.codeBuf = make([]TextCode, 0, codeSliceBlock)
	}
	start := len(f.codeBuf)
	f.codeBuf = append(f.codeBuf, src...)
	return f.codeBuf[start : start+n : start+n]
}

// joinTJStrings joins the strings of a TJ array that no number separates. TJ shows each
// string in turn and moves the text position at a number (ISO 32000-1, Table 109), so
// such strings show as one, and a multiple-byte code can cross the join. An item that is
// neither a string nor a number is not allowed there; it is ignored. The text that show
// gets is only valid during the call.
func (f *fontReader) joinTJStrings(store *operandStore, array []ContentValue, show func(text []byte)) {
	var text []byte
	strings := 0 // in the text
	for _, v := range array {
		switch v.Kind {
		case KindString:
			b := store.Bytes(v)
			switch strings {
			case 0:
				text = b
			case 1:
				f.joined = append(append(f.joined[:0], text...), b...)
				text = f.joined
			default:
				f.joined = append(f.joined, b...)
				text = f.joined
			}
			strings++
		case KindInt, KindReal:
			if strings > 0 {
				show(text)
			}
			strings = 0
		}
	}
	if strings > 0 {
		show(text)
	}
}

// maxTextCodes bounds the codes one document's text decodes. It is separate from
// maxCMapMappings: a CMap holds mapping rows, and one row can decode one code, so
// a document with more codes than mapping rows still decodes every code.
const maxTextCodes = 1 << 24

func (f *fontReader) decode(font TextFont, data []byte) TextCodes {
	r := TextCodes{ByteLength: len(data), Codes: emptyTextCodes, Complete: true}
	if len(data) == 0 || f.programsOnly {
		if len(data) > 0 {
			f.note(font, data)
		}
		return r
	}
	if font.State != "present" || font.Resource == nil || !f.decoders[*font.Resource].usable {
		r.Complete, r.Reason = false, "font_unavailable"
		return r
	}
	index := *font.Resource
	d := &f.decoders[index]
	composite := d.subtype == "Type0"
	// The codes share one copy of the string, which each pays for as if it had its own.
	var own []byte
	f.decodeTmp = f.decodeTmp[:0]
	for offset := 0; offset < len(data); {
		if f.codes >= maxTextCodes || !f.g.charge(0) {
			r.Complete, r.Reason = false, "font_code_limit"
			break
		}
		code := cmapCode{value: uint32(data[offset]), width: 1}
		if composite {
			if d.encoding == nil {
				r.Complete, r.Reason = false, "encoding_cmap_unavailable"
				break
			}
			f.g.spend(len(d.encoding.spaces) / 16) // each is compared
			var known bool
			code, known = d.encoding.next(data[offset:])
			if !known {
				r.Complete, r.Reason = false, "encoding_code_invalid_or_truncated"
				break
			}
		}
		f.codes++
		value := TextCode{Offset: offset, Mapping: "none"}
		if f.g.claimBytes(code.width) {
			if own == nil {
				own = f.allocCodeBytes(data)
			}
			value.Bytes = own[offset : offset+code.width : offset+code.width]
		}
		if d.differences != nil {
			if name, known := d.differences[code.value]; known && f.g.claimBytes(len(name)) {
				value.GlyphName = name
			}
		}
		if composite {
			if d.encoding.cids == nil { // Identity-H and Identity-V only.
				value.CID = f.cid(int64(code.value))
			} else if cid, ok := d.encoding.cids[code]; ok {
				value.CID = f.cid(cid)
			}
		}
		if d.unicode != nil {
			// The numeric value of the code finds the mapping, for simple and Type 0
			// fonts, without a look at the codespace ranges.
			text, known := d.unicode.resolveValue(code.value)
			if known {
				value.Unicode, value.Mapping = f.unicodeText(text), "to_unicode"
			}
		}
		if f.g.err != nil {
			r.Complete, r.Reason = false, "font_byte_or_work_limit"
			break
		}
		f.decodeTmp = append(f.decodeTmp, value)
		f.f.Resources[index].UsedCodes++
		if value.Unicode != nil {
			f.f.Resources[index].MappedCodes++
		}
		offset += code.width
	}
	if len(f.decodeTmp) > 0 {
		r.Codes = f.allocCodes(f.decodeTmp)
	}
	if !r.Complete {
		f.f.Resources[index].UsageComplete = false
	}
	return r
}

const (
	// textBlock is how many CIDs or texts get their memory together.
	textBlock      = 512
	codeByteBlock  = 4096
	codeSliceBlock = 512
	textCodesBlock = 256
)

func (f *fontReader) cid(cid int64) *int64 {
	if len(f.cids) == cap(f.cids) {
		f.cids = make([]int64, 0, textBlock)
	}
	f.cids = append(f.cids, cid)
	return &f.cids[len(f.cids)-1]
}

func (f *fontReader) unicodeText(text string) *string {
	if len(f.texts) == cap(f.texts) {
		f.texts = make([]string, 0, textBlock)
	}
	f.texts = append(f.texts, text)
	return &f.texts[len(f.texts)-1]
}

func (f *fontReader) finish(content *ContentFacts, pages []Page) {
	f.finishNotes()
	unknownUsage := false
	for _, diagnostic := range f.g.facts.Diagnostics {
		f.diagnostic("font_source_"+diagnostic.Code, diagnostic.Path)
	}
	if f.g.err != nil {
		f.diagnostic("font_work_or_byte_limit", "fonts")
	}
	byPage := map[Ref]int{}
	for _, page := range pages {
		byPage[page.ObjectRef] = len(f.f.Pages)
		f.f.Pages = append(f.f.Pages, PageFontCounts{Page: page.ObjectRef, Complete: content.Parsed && f.g.err == nil})
	}
	for _, ctx := range content.Contexts {
		page := &f.f.Pages[byPage[ctx.Page]]
		page.Complete = page.Complete && ctx.Complete
		for _, span := range ctx.Text {
			page.Operators++
			for _, text := range span.Strings {
				if !text.Complete && (span.Font.State != "present" || span.Font.Resource == nil) {
					unknownUsage = true
				}
				page.Complete = page.Complete && text.Complete
				page.UndecodedBytes += text.ByteLength
				for _, code := range text.Codes {
					page.Codes++
					page.UndecodedBytes -= len(code.Bytes)
					if code.Unicode != nil {
						page.MappedCodes++
					} else {
						page.UnmappedCodes++
					}
				}
			}
		}
	}
	for i := range f.f.Resources {
		r := &f.f.Resources[i]
		// An unresolved selected font can refer to a previously observed font.
		// Its bytes cannot certify any resource's complete used-code coverage.
		r.UsageComplete = r.UsageComplete && content.Parsed && f.g.err == nil && !unknownUsage
		if r.UsageComplete && r.UsedCodes > 0 {
			complete := r.MappedCodes == r.UsedCodes
			r.UnicodeComplete = &complete
		}
		if r.ToUnicode.State == "parsed" && r.MappedCodes < r.UsedCodes {
			f.g.w.noteDiagnostic(r.Path)
			f.f.Diagnostics = append(f.f.Diagnostics, GraphDiagnostic{Code: "to_unicode_partial_for_used_codes", Path: r.Path})
		}
	}
	for _, page := range f.f.Pages {
		f.f.Complete = f.f.Complete && page.Complete
	}
}

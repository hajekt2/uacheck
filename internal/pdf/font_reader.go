package pdf

import (
	"crypto/sha256"
	"fmt"
	"math"
)

type fontDecoder struct {
	subtype     string
	encoding    *decodedCMap
	unicode     *decodedCMap
	usable      bool
	differences map[uint32][]byte
	glyphs      *type3Glyphs // for PageFonts
}

type fontReader struct {
	g            *graphReader
	f            *FontFacts
	seen         map[string]int
	decoders     []fontDecoder
	bytes        int64
	codes        int
	programsOnly bool    // see PageFonts
	joined       []byte  // memory to join the strings of a TJ array
	cids         []int64 // blocks for the CIDs and texts of codes, see cid
	texts        []string
	codeBytes    []byte
	codeBuf      []TextCode
	textCodesBuf []TextCodes
	decodeTmp    []TextCode
	tjTmp        []TextCodes
	// mapWork is the work that remains for all embedded maps of this read.
	mapWork int
	// The others are for the notes, see font_shown.go: where the next text is, what is
	// around the content that is read next, and whether marked content was not nested.
	notes           *TextNotes
	page            int
	replaced, outer TextReplacement
	render          TextVisibility
	misnested       bool
}

func (f *fontReader) diagnostic(code, path string) {
	f.g.w.noteDiagnostic(path)
	f.f.Complete = false
	f.f.Diagnostics = append(f.f.Diagnostics, GraphDiagnostic{Code: code, Path: path})
}

func (f *fontReader) bindings(resources contentResources, path string) (GraphSlot, []FontBinding) {
	bindings := []FontBinding{}
	if resources.slot.State != "present" || resources.value.Duplicate {
		if resources.slot.State != "absent" && resources.slot.State != "null" {
			f.diagnostic("font_resources_unavailable", path)
		}
		state := "unverified"
		if resources.slot.State == "absent" || resources.slot.State == "null" {
			state = "absent"
		}
		return GraphSlot{State: state}, bindings
	}
	slot, dict := f.g.slot(resources.value.Dict["Font"], path+"/Font", "dictionary", 0, true)
	return f.fontBindings(slot, dict, path+"/Font", 0)
}

func (f *fontReader) fontBindings(slot GraphSlot, dict SyntaxValue, path string, depth int) (GraphSlot, []FontBinding) {
	bindings := []FontBinding{}
	if slot.State != "present" || dict.Duplicate {
		if slot.State != "absent" && slot.State != "null" {
			f.diagnostic("font_resources_unavailable", path)
		}
		if dict.Duplicate {
			slot.State = "unverified"
		}
		return slot, bindings
	}
	for _, name := range sortedSyntaxKeys(dict.Dict) {
		if !f.g.charge(depth) {
			break
		}
		fontPath := fmt.Sprintf("%s/%x", path, []byte(name))
		s, v := f.g.slot(dict.Dict[name], fontPath, "dictionary", 0, true)
		index := f.add(s, v, fontPath, depth)
		copied := f.g.copyBytes([]byte(name))
		if copied == nil { // a limit; selectFont needs every name
			break
		}
		bindings = append(bindings, FontBinding{Name: copied, Slot: s, Resource: index})
	}
	if f.g.err != nil {
		slot.State = "unverified"
	}
	return slot, bindings
}

func (f *fontReader) add(slot GraphSlot, value SyntaxValue, path string, depth int) int {
	key := "path:" + path
	if ref := presentRef(slot); ref != nil {
		key = fmt.Sprintf("ref:%d:%d", ref.Object, ref.Generation)
	}
	if index, ok := f.seen[key]; ok {
		return index
	}
	index := len(f.f.Resources)
	f.seen[key] = index
	// Reserve the table entry before descending into Type3 resources. A
	// self-referential font then resolves to this finite index.
	f.f.Resources = append(f.f.Resources, FontResource{})
	f.decoders = append(f.decoders, fontDecoder{})
	font, decoder := f.font(slot, value, path, depth)
	f.f.Resources[index] = font
	f.decoders[index] = decoder
	return index
}

func (f *fontReader) font(slot GraphSlot, v SyntaxValue, path string, depth int) (FontResource, fontDecoder) {
	start := len(f.f.Diagnostics) + len(f.g.facts.Diagnostics)
	r := FontResource{Path: path, Slot: slot, Fields: map[string]GraphSlot{}, Descendants: []FontDescendant{}, Embedded: "unknown", UsageComplete: true}
	d := fontDecoder{}
	if f.programsOnly && presentRef(slot) == nil {
		r.Digest = f.digest(v)
	}
	if slot.State != "present" || v.Duplicate {
		// A duplicate dictionary is not usable as a font, but its Type3
		// resource slot remains a useful source fact when the subtype is clear.
		if slot.State == "present" && v.Dict["Subtype"].Kind == "name" && v.Dict["Subtype"].Name == "Type3" {
			r.Type3 = f.type3Resources(v.Dict["Resources"], path+"/Resources", depth)
		}
		r.ToUnicode = CMapFacts{Slot: GraphSlot{State: "unverified"}, State: "unverified", CodeSpaces: []CodeSpace{}, Diagnostics: []string{}}
		r.Encoding = FontEncoding{Slot: GraphSlot{State: "unverified"}, BaseEncoding: GraphSlot{State: "unverified"}, Differences: GraphSlot{State: "unverified"}, Entries: []FontDifference{}}
		r.Descriptor = FontDescriptor{Slot: GraphSlot{State: "unverified"}, Flags: GraphSlot{State: "unverified"}, Programs: []FontProgram{}}
		f.diagnostic("font_dictionary_unavailable", path)
		return r, d
	}
	fields := map[string]string{"Type": "name", "Subtype": "name", "BaseFont": "name", "FirstChar": "integer", "LastChar": "integer", "Widths": "array", "DescendantFonts": "array"}
	childFields := map[string]string{"Subtype": "name", "BaseFont": "name", "CIDSystemInfo": "dictionary", "CIDToGIDMap": "name,stream", "DW": "integer", "W": "array"}
	if f.programsOnly { // the others can be long
		r.Dictionary = v
		fields = map[string]string{"Subtype": "name", "BaseFont": "name", "DescendantFonts": "array"}
		childFields = map[string]string{"Subtype": "name"}
	}
	r.Fields = f.g.fields(v, path, 0, fields)
	d.subtype = nameSlot(r.Fields["Subtype"])
	switch d.subtype {
	case "Type1", "MMType1", "TrueType", "Type3", "Type0":
		d.usable = true
	default:
		f.diagnostic("font_subtype_unsupported", path)
	}
	if d.subtype == "Type3" && !f.programsOnly {
		r.Type3 = f.type3Resources(v.Dict["Resources"], path+"/Resources", depth)
	}
	if base := r.Fields["BaseFont"]; base.State == "present" {
		standard := d.subtype == "Type1" && standard14(nameSlot(base))
		r.Standard14 = &standard
	}
	if !f.programsOnly || d.subtype == "Type3" {
		r.Encoding, d.encoding = f.encoding(v.Dict["Encoding"], path+"/Encoding", d.subtype == "Type0")
	}
	if r.Encoding.Complete && d.subtype != "Type0" && len(r.Encoding.Entries) > 0 {
		d.differences = make(map[uint32][]byte, len(r.Encoding.Entries))
		for _, entry := range r.Encoding.Entries {
			d.differences[uint32(entry.Code)] = entry.Name
		}
	}
	if f.programsOnly && d.subtype == "Type3" {
		id := r.Digest
		if ref := presentRef(slot); ref != nil {
			id = fmt.Sprint(*ref)
		}
		d.glyphs = f.type3Glyphs(v, id, path)
	}
	r.Descriptor = f.descriptor(v.Dict["FontDescriptor"], path+"/FontDescriptor")
	if d.subtype == "Type0" {
		_, descendants := f.g.slot(v.Dict["DescendantFonts"], path+"/DescendantFonts", "array", 0, true)
		if descendants.Kind != "array" || len(descendants.Array) != 1 {
			f.diagnostic("font_descendants_invalid", path)
		}
		for i, raw := range descendants.Array {
			if !f.g.charge(0) {
				break
			}
			p := fmt.Sprintf("%s/DescendantFonts[%d]", path, i)
			s, child := f.g.slot(raw, p, "dictionary", 0, true)
			c := FontDescendant{Slot: s, CIDSystemInfo: map[string]GraphSlot{}}
			c.Fields = f.g.fields(child, p, 0, childFields)
			if s.State != "present" || child.Duplicate {
				f.diagnostic("font_descendant_unavailable", p)
			}
			if !f.programsOnly {
				info, dict := f.g.slot(child.Dict["CIDSystemInfo"], p+"/CIDSystemInfo", "dictionary", 0, true)
				if info.State == "present" {
					c.CIDSystemInfo = f.g.fields(dict, p+"/CIDSystemInfo", 0, map[string]string{"Registry": "string", "Ordering": "string", "Supplement": "integer"})
				}
			}
			c.Descriptor = f.descriptor(child.Dict["FontDescriptor"], p+"/FontDescriptor")
			r.Descendants = append(r.Descendants, c)
		}
	}
	if f.programsOnly {
		return r, d
	}
	// The CMap of a Type 0 font is read with the tolerant syntax of parseCMap; the
	// CMap of a simple font is read strictly.
	r.ToUnicode, d.unicode = f.cmap(v.Dict["ToUnicode"], path+"/ToUnicode", true, d.subtype == "Type0")
	// ISO 32000-1, 9.10.3 asks for codespace ranges in the ToUnicode CMap that are
	// consistent with the font's encoding. This reader does not judge that. It keeps the
	// map and finds a mapping by the numeric value of the code.
	if d.unicode != nil && !d.usable {
		d.unicode = nil
		r.ToUnicode.State, r.ToUnicode.Mappings = "refused", 0
		r.ToUnicode.CodeSpaces = []CodeSpace{}
		r.ToUnicode.Diagnostics = []string{"cmap_font_codespace_incompatible_or_unavailable"}
		f.diagnostic(r.ToUnicode.Diagnostics[0], path+"/ToUnicode")
	}
	descriptors := []FontDescriptor{r.Descriptor}
	if d.subtype == "Type0" {
		descriptors = nil
		for _, child := range r.Descendants {
			descriptors = append(descriptors, child.Descriptor)
		}
	}
	r.Embedded = embeddedState(descriptors)
	if d.subtype == "Type3" {
		r.Embedded = "not_applicable"
	}
	r.Complete = f.g.err == nil && start == len(f.f.Diagnostics)+len(f.g.facts.Diagnostics)
	return r, d
}

// digest does not follow references. The steps limit it, because the same dictionary can
// belong to many pages.
func (f *fontReader) digest(v SyntaxValue) string {
	h := sha256.New()
	var write func(v SyntaxValue)
	write = func(v SyntaxValue) {
		if !f.g.spend(1 + (len(v.Name)+len(v.Bytes))/contentBytesPerStep) {
			return
		}
		fmt.Fprintf(h, "%s %d %q %x %t %d %d ", v.Kind, math.Float64bits(v.Number), v.Name, v.Bytes, v.Boolean, len(v.Array), len(v.Dict))
		if v.Ref != nil {
			fmt.Fprintf(h, "%d %d ", v.Ref.Object, v.Ref.Generation)
		}
		if v.Integer != nil {
			fmt.Fprintf(h, "%d ", *v.Integer)
		}
		for _, item := range v.Array {
			write(item)
		}
		for _, key := range sortedSyntaxKeys(v.Dict) {
			fmt.Fprintf(h, "%q ", key)
			write(v.Dict[key])
		}
	}
	if write(v); f.g.err != nil {
		return ""
	}
	return string(h.Sum(nil))
}

func (f *fontReader) type3Resources(raw SyntaxValue, path string, depth int) *Type3FontResources {
	t := &Type3FontResources{Resources: GraphSlot{State: "absent"}, FontResources: GraphSlot{State: "absent"}, Fonts: []FontBinding{}}
	slot, resources := f.g.slot(raw, path, "dictionary", 0, true)
	t.Resources = slot
	if slot.State == "absent" || slot.State == "null" {
		return t
	}
	if slot.State != "present" || resources.Duplicate {
		t.FontResources = GraphSlot{State: "unverified"}
		f.diagnostic("font_resources_unavailable", path)
		return t
	}
	fontSlot, fontDict := f.g.slot(resources.Dict["Font"], path+"/Font", "dictionary", 0, true)
	t.FontResources, t.Fonts = f.fontBindings(fontSlot, fontDict, path+"/Font", depth+1)
	return t
}

func nameSlot(slot GraphSlot) string {
	if slot.State == "present" && slot.Value != nil && slot.Value.Kind == "name" {
		return string(slot.Value.Name)
	}
	return ""
}

func standard14(name string) bool {
	switch name {
	case "Times-Roman", "Times-Bold", "Times-Italic", "Times-BoldItalic", "Helvetica", "Helvetica-Bold", "Helvetica-Oblique", "Helvetica-BoldOblique", "Courier", "Courier-Bold", "Courier-Oblique", "Courier-BoldOblique", "Symbol", "ZapfDingbats":
		return true
	}
	return false
}

func (f *fontReader) descriptor(raw SyntaxValue, path string) FontDescriptor {
	s, v := f.g.slot(raw, path, "dictionary", 0, true)
	d := FontDescriptor{Slot: s, Flags: GraphSlot{State: "unverified"}, Programs: []FontProgram{}}
	programState := "unverified"
	if s.State == "absent" || s.State == "null" {
		d.Flags.State = "absent"
		programState = "absent"
	}
	for _, key := range []string{"FontFile", "FontFile2", "FontFile3"} {
		d.Programs = append(d.Programs, FontProgram{Kind: key, Slot: GraphSlot{State: programState}, Fields: map[string]GraphSlot{}})
	}
	if s.State != "present" {
		return d
	}
	d.Flags = f.g.field(v, "Flags", path, "integer", 0)
	for i, key := range []string{"FontFile", "FontFile2", "FontFile3"} {
		p := path + "/" + key
		slot, program := f.g.slot(v.Dict[key], p, "stream", 0, true)
		fields := map[string]GraphSlot{}
		if slot.State == "present" {
			fields = f.g.fields(program, p, 0, map[string]string{"Length": "integer", "Length1": "integer", "Length2": "integer", "Length3": "integer", "Subtype": "name"})
		}
		d.Programs[i] = FontProgram{Kind: key, Slot: slot, Fields: fields}
	}
	return d
}

func embeddedState(descriptors []FontDescriptor) string {
	if len(descriptors) == 0 {
		return "unknown"
	}
	state := "absent"
	for _, d := range descriptors {
		if d.Slot.State != "present" && d.Slot.State != "absent" && d.Slot.State != "null" {
			state = "unknown"
		}
		for _, p := range d.Programs {
			if p.Slot.State == "present" && presentRef(p.Slot) != nil {
				return "present"
			}
			if p.Slot.State != "absent" && p.Slot.State != "null" {
				state = "unknown"
			}
		}
	}
	return state
}

func (f *fontReader) encoding(raw SyntaxValue, path string, composite bool) (FontEncoding, *decodedCMap) {
	s, v := f.g.slot(raw, path, "name,dictionary,stream", 0, true)
	r := FontEncoding{Slot: s, BaseEncoding: GraphSlot{State: "absent"}, Differences: GraphSlot{State: "absent"}, Entries: []FontDifference{}, Complete: true}
	if composite {
		cmap, decoded := f.cmap(raw, path, false, composite)
		r.CMap = &cmap
		r.Complete = cmap.State == "parsed" || cmap.State == "identity"
		return r, decoded
	}
	if s.State == "absent" || s.State == "null" || v.Kind == "name" {
		return r, nil
	}
	if s.State != "present" || v.Kind != "dictionary" || v.Duplicate {
		r.Complete = false
		f.diagnostic("font_encoding_invalid", path)
		return r, nil
	}
	r.BaseEncoding = f.g.field(v, "BaseEncoding", path, "name", 0)
	var differences SyntaxValue
	r.Differences, differences = f.g.slot(v.Dict["Differences"], path+"/Differences", "array", 0)
	if r.Differences.State == "absent" || r.Differences.State == "null" {
		return r, nil
	}
	code := -1
	seen := map[int]bool{}
	for _, item := range differences.Array {
		if !f.g.charge(0) {
			break
		}
		if item.Kind == "integer" && item.Integer != nil && *item.Integer >= 0 && *item.Integer <= 255 {
			code = int(*item.Integer)
		} else if item.Kind == "name" && code >= 0 && code <= 255 && !seen[code] {
			r.Entries = append(r.Entries, FontDifference{Code: code, Name: f.g.copyBytes([]byte(item.Name))})
			seen[code] = true
			code++
		} else {
			r.Complete = false
			break
		}
	}
	if r.Differences.State != "present" || f.g.err != nil || !r.Complete {
		r.Complete = false
		f.diagnostic("font_differences_invalid", path)
	}
	return r, nil
}

func (f *fontReader) cmap(raw SyntaxValue, path string, unicode, tolerant bool) (CMapFacts, *decodedCMap) {
	s, v := f.g.slot(raw, path, "stream,name", 0, true)
	r := CMapFacts{Slot: s, State: s.State, CodeSpaces: []CodeSpace{}, Diagnostics: []string{}}
	if s.State != "present" {
		if s.State != "absent" && s.State != "null" {
			f.diagnostic("cmap_source_unavailable", path)
		}
		return r, nil
	}
	if v.Kind == "name" {
		r.Name, r.State = f.g.copyBytes([]byte(v.Name)), "predefined"
		if !unicode && (v.Name == "Identity-H" || v.Name == "Identity-V") {
			r.State = "identity"
			r.CodeSpaces = []CodeSpace{{Low: []byte{0, 0}, High: []byte{255, 255}}}
			return r, &decodedCMap{spaces: r.CodeSpaces}
		}
		f.diagnostic("cmap_predefined_unavailable", path)
		return r, nil
	}
	ref := presentRef(s)
	if ref == nil || v.Dict["UseCMap"].Kind != "" && v.Dict["UseCMap"].Kind != "null" {
		r.State, r.Diagnostics = "unsupported", []string{"cmap_inheritance_or_identity_unsupported"}
		f.diagnostic(r.Diagnostics[0], path)
		return r, nil
	}
	if err := f.cmapStreamMetadata(v, path, unicode); err != nil {
		r.State, r.Diagnostics = "refused", []string{err.Error()}
		f.diagnostic(err.Error(), path)
		return r, nil
	}
	w := &f.g.w
	previous := w.limits.Bytes
	w.limits.Bytes = min(int64(maxCMapBytes), previous-f.bytes)
	if w.limits.Bytes <= 0 {
		w.limits.Bytes = previous
		r.State, r.Diagnostics = "unavailable", []string{"cmap_byte_limit"}
		f.diagnostic(r.Diagnostics[0], path)
		return r, nil
	}
	b, known, err := w.contentStreamBytes(*ref, v)
	w.limits.Bytes = previous
	f.bytes += int64(len(b))
	if err != nil || !known {
		r.State, r.Diagnostics = "unavailable", []string{"cmap_decode_unavailable"}
		f.diagnostic(r.Diagnostics[0], path)
		return r, nil
	}
	budget := cmapBudget{ctx: w.ctx, depth: w.limits.Depth, work: min(f.mapWork, len(b)+2*maxCMapMappings)}
	m, err := budget.parse(b, unicode, tolerant)
	f.mapWork -= budget.spent
	f.g.spend(stepsPerMapUnit * budget.spent)
	if budget.stopped == "cmap_work_limit" && f.mapWork == 0 {
		// The maps before this one used up the total, so this map is not at fault.
		r.State, r.Diagnostics = "unavailable", []string{"cmap_total_work_limit"}
		f.diagnostic(r.Diagnostics[0], path)
		return r, nil
	}
	if err != nil {
		r.State, r.Diagnostics = "refused", []string{err.Error()}
		f.diagnostic(err.Error(), path)
		return r, nil
	}
	r.State, r.CodeSpaces, r.Mappings = "parsed", m.spaces, len(m.unicode)+len(m.cids)
	return r, m
}

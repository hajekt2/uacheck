package facts

import (
	"cmp"
	"container/heap"
	"context"
	"encoding/binary"
	"errors"
	"maps"
	"math"
	"slices"
	"sync"

	"ua1.dev/uacheck/internal/fontprog"
	"ua1.dev/uacheck/internal/pdf"
)

// Resource limits for font program reading across one document.
const (
	maxFontProgramTotalBytes = 128 << 20 // cumulative decoded stream bytes per document
	maxCIDSetBytes           = 64 << 10  // 65,536 CIDs need 8,192 bytes
	maxCIDToGIDMapBytes      = 256 << 10 // 65,536 CIDs * 2 bytes = 131,072 bytes
	maxCharSetBytes          = 1 << 20   // 1 MiB CharSet string
	maxFontProgramSteps      = 16 << 20  // step budget for Widths, W, Differences, CharSet, Encoding CMap
	maxCharSetNameBytes      = 127       // PostScript / PDF name limit

	// MaxFontProgramSteps is the shared work step budget for font program rules.
	MaxFontProgramSteps = maxFontProgramSteps
)

// Named reasons when a font program or font metric fact cannot be established.
const (
	WhyProgramMalformed         = "font-program-malformed"
	WhyProgramUnsupported       = "font-program-unsupported"
	WhyProgramLimit             = "font-program-limit"
	WhyProgramUnreadable        = "font-program-unreadable"
	WhyMultiplePrograms         = "multiple-font-programs"
	WhyCharSetMalformed         = "charset-malformed"
	WhyCharSetLimit             = "charset-limit"
	WhyCIDSetLimit              = "cidset-limit"
	WhyCIDToGIDMapInvalid       = "cidtogidmap-invalid"
	WhyCIDToGIDMapLimit         = "cidtogidmap-limit"
	WhyWidthsInvalid            = "font-widths-invalid"
	WhyWidthsLimit              = "font-widths-limit"
	WhyVerticalFontMetrics      = "vertical-writing-mode-unsupported"
	WhyCMapUnreadable           = "encoding-cmap-unreadable"
	WhyCMapPredefined           = "encoding-cmap-predefined"
	WhyTrueTypeCMapMissing      = "truetype-cmap-missing"
	WhyTrueTypeOtherCMap        = "truetype-other-cmap"
	WhyTrueTypeCFFProgram       = "truetype-cff-program"
	WhyTrueTypeEncodingMissing  = "truetype-encoding-missing"
	WhySymbolicEncodingConflict = "symbolic-truetype-encoding-conflict"
	WhyGlyphUnicodeUnknown      = "glyph-unicode-unknown"
	WhyGlyphMissing             = "glyph-missing-from-program"
	WhyFontMatrixMissing        = "font-matrix-missing"
	WhyEncodingLimit            = "encoding-limit"
)

// ShownCode is one character code shown with a font, with its usage and rendering state.
type ShownCode struct {
	Value uint32
	Width uint8
	// Used is Present when shown in certainly painted content, Unknown when only in
	// perhaps-painted content (patterns or soft masks).
	Used     State
	UsedPage int
	// Rendered is Present when shown in certainly painted content in a rendering mode
	// other than 3, Unknown when the mode or painting is unknown, Absent when only
	// shown in rendering mode 3.
	Rendered     State
	RenderedPage int
}

// CIDWidthRange is one horizontal width specification from a CIDFont's W array
// (ISO 32000-1, 9.7.4.3).
type CIDWidthRange struct {
	First, Last int64
	Widths      []float64 // non-nil for format c [w1 w2 ...]
	Uniform     float64   // used when Widths is nil (format cfirst clast w)
}

// TrueTypeCMap describes one cmap subtable directory entry of an embedded
// TrueType or OpenType font program.
type TrueTypeCMap struct {
	Platform    uint16
	Encoding    uint16
	FormatValid bool
}

// GlyphResolution is the result of mapping one character code to a glyph of a font.
type GlyphResolution struct {
	// Known is true when the mapping was resolved without hitting an unread or
	// unsupported construct.
	Known bool
	Why   string
	// IsNotdef is true when the code maps to .notdef (explicitly or because the
	// glyph is absent from the font program).
	IsNotdef bool
	// Missing is true when the code named or indexed a glyph that does not exist in
	// the embedded font program.
	Missing bool
	CID     uint16
	GID     uint32
	Name    string
}

// CIDBitset stores required and allowed CID membership for all 65,536 CIDs
// in PDF CIDSet bit order (bit 7 of byte 0 is CID 0).
type CIDBitset struct {
	Req     [8192]byte
	Allowed [8192]byte
}

func (b *CIDBitset) setReq(cid uint16) {
	b.Req[cid/8] |= 0x80 >> (cid % 8)
}

func (b *CIDBitset) setAllowed(cid uint16) {
	b.Allowed[cid/8] |= 0x80 >> (cid % 8)
}

// FontProgramInfo holds the decoded font program, descriptor subset sets, widths,
// encoding, and shown codes for one font.
type FontProgramInfo struct {
	DescriptorState  State
	DescriptorWhy    string
	DescriptorObject string

	ProgramKind   string
	ProgramState  State
	ProgramWhy    string
	ProgramObject string
	SFNT          *fontprog.SFNT
	CFF           *fontprog.CFF
	Type1         *fontprog.Type1

	// CharSet (Type 1 / MMType1 font descriptors, ISO 32000-1 Table 122).
	CharSetState State
	CharSetWhy   string
	CharSetNames []string
	CharSetSet   map[string]bool

	// CIDSet (CIDFont descriptors, ISO 32000-1 Table 124).
	CIDSetState  State
	CIDSetWhy    string
	CIDSetBytes  []byte
	CIDSetObject string

	// CIDToGIDMap (CIDFontType2, ISO 32000-1 Table 117).
	CIDToGIDMapKind  string // "identity", "stream", "invalid", "unknown"
	CIDToGIDMapBytes []byte
	CIDToGIDMapWhy   string

	// Horizontal widths (ISO 32000-1, 9.6.2, 9.6.3, 9.7.4.3).
	WidthsState  State
	WidthsWhy    string
	HasWidths    bool
	FirstChar    int64
	LastChar     int64
	Widths       []float64
	MissingWidth float64
	DW           float64
	wTable       *cidWidthTable

	// Simple font encoding (Type1, MMType1, TrueType, Type3).
	SimpleEncodingState State
	SimpleEncodingWhy   string
	EncodingDict        bool
	HasBaseEncoding     bool
	BaseEncoding        string
	HasDifferences      bool
	Differences         map[uint32]string
	DifferencesWhy      string

	// Composite font Encoding CMap and writing mode.
	EncodingCMapIdentity bool
	EncodingCMap         *pdf.EncodingCMap
	EncodingCMapWhy      string
	WMode                int64
	WModeKnown           bool
	WModeWhy             string

	// Shown codes and unread-text markers.
	Codes              []ShownCode
	UnreadUsed         State
	UnreadUsedPage     int
	UnreadUsedWhy      string
	UnreadRendered     State
	UnreadRenderedPage int
	UnreadRenderedWhy  string

	prog           *cachedProgram
	charSet        *cachedCharSet
	cidSetRef      pdf.Ref
	cidToGIDMapRef pdf.Ref
}

// CharSetCacheKey returns a comparable key identifying the shared (program, CharSet)
// pair when both come from cached objects so repeated fonts skip re-comparison.
func (info *FontProgramInfo) CharSetCacheKey() (any, bool) {
	if info == nil || info.prog == nil || info.charSet == nil {
		return nil, false
	}
	type key struct {
		p *cachedProgram
		c *cachedCharSet
	}
	return key{info.prog, info.charSet}, true
}

// CIDSetCacheKey returns a comparable key identifying the shared (program, subtype,
// CIDToGIDMap, CIDSet) tuple when cached so repeated fonts skip re-comparison.
func (info *FontProgramInfo) CIDSetCacheKey(cidSubtype string) (any, bool) {
	if info == nil || info.prog == nil || info.cidSetRef.Object == 0 {
		return nil, false
	}
	type key struct {
		p       *cachedProgram
		subtype string
		mapKind string
		mapRef  pdf.Ref
		setRef  pdf.Ref
	}
	return key{info.prog, cidSubtype, info.CIDToGIDMapKind, info.cidToGIDMapRef, info.cidSetRef}, true
}

// FontPrograms reads shared font-program, subset-set, width, and encoding facts once
// per document. The error is that of a cancellation or deadline stop.
func (d *Document) FontPrograms(ctx context.Context) (map[*Font]*FontProgramInfo, error) {
	if d.fontPrograms != nil {
		return d.fontPrograms, ctx.Err()
	}
	out, err := d.readFontPrograms(ctx, maxFontProgramTotalBytes, maxFontProgramSteps)
	if err != nil {
		return nil, err
	}
	d.fontPrograms = out
	return out, nil
}

func (d *Document) readFontPrograms(ctx context.Context, byteBudget int64, stepBudget int) (map[*Font]*FontProgramInfo, error) {
	fonts, err := d.Fonts(ctx)
	if err != nil {
		return nil, err
	}
	r := &fontProgramReader{
		source:        &source{ctx: ctx, doc: d.PDF},
		bytesLeft:     byteBudget,
		steps:         pdf.ContentSteps{Left: stepBudget},
		sfnts:         map[pdf.Ref]*cachedSFNT{},
		programs:      map[programCacheKey]*cachedProgram{},
		charSets:      map[pdf.Ref]*cachedCharSet{},
		cidSets:       map[pdf.Ref]cachedFontStream{},
		cidToGIDMaps:  map[pdf.Ref]cachedFontStream{},
		encodingCMaps: map[pdf.Ref]cachedEncodingCMap{},
		wArrays:       map[pdf.Ref]*cachedWArray{},
		simpleWidths:  map[pdf.Ref]*cachedSimpleWidths{},
		differences:   map[pdf.Ref]*cachedDifferences{},
	}
	out := make(map[*Font]*FontProgramInfo, len(fonts.List))
	for _, f := range fonts.List {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if f.Used == Absent {
			continue
		}
		out[f] = r.readFont(f)
		if err := r.stopped(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

type programCacheKey struct {
	ref      pdf.Ref
	kind     string
	needsCFF bool
}

type cachedSFNT struct {
	sfnt      *fontprog.SFNT
	why       string
	postMu    sync.Mutex
	postDone  bool
	postNames map[string]uint32
	postWhy   string
}

type programCIDKey struct {
	subtype string
	mapKind string
	mapRef  pdf.Ref
}

type cachedProgramCIDs struct {
	bits *CIDBitset
	why  string
}

type cachedProgram struct {
	sfntEntry    *cachedSFNT
	sfnt         *fontprog.SFNT
	cff          *fontprog.CFF
	type1        *fontprog.Type1
	why          string
	glyphNames   func() ([]string, map[string]bool, string)
	cidBitsetsMu sync.Mutex
	cidBitsets   map[programCIDKey]*cachedProgramCIDs
}

type cachedCharSet struct {
	names []string
	set   map[string]bool
	why   string
}

type cachedFontStream struct {
	bytes []byte
	why   string
}

type cachedEncodingCMap struct {
	cmap *pdf.EncodingCMap
	why  string
}

type cachedWArray struct {
	table *cidWidthTable
	why   string
}

type cachedSimpleWidths struct {
	widths []float64
	why    string
}

type cachedDifferences struct {
	diffs map[uint32]string
	why   string
}

type fontProgramReader struct {
	*source
	bytesLeft     int64
	steps         pdf.ContentSteps
	sfnts         map[pdf.Ref]*cachedSFNT
	programs      map[programCacheKey]*cachedProgram
	charSets      map[pdf.Ref]*cachedCharSet
	cidSets       map[pdf.Ref]cachedFontStream
	cidToGIDMaps  map[pdf.Ref]cachedFontStream
	encodingCMaps map[pdf.Ref]cachedEncodingCMap
	wArrays       map[pdf.Ref]*cachedWArray
	simpleWidths  map[pdf.Ref]*cachedSimpleWidths
	differences   map[pdf.Ref]*cachedDifferences
}

func (r *fontProgramReader) readFont(f *Font) *FontProgramInfo {
	info := &FontProgramInfo{DW: 1000}
	r.readShownCodes(info, f)
	if f.dictionary.Kind == "" || f.Subtype == "" {
		info.DescriptorState = Unknown
		info.DescriptorWhy = cmp.Or(f.Why, WhyUnreadable)
		info.ProgramState = Unknown
		info.ProgramWhy = cmp.Or(f.Why, WhyUnreadable)
		return info
	}
	fontDict := r.newDict(value{SyntaxValue: f.dictionary})
	switch f.Subtype {
	case "Type3":
		info.ProgramState = Present
		r.readSimpleEncoding(info, fontDict)
		return info
	case "Type0":
		r.readCompositeFont(info, f, fontDict)
		return info
	case "Type1", "MMType1", "TrueType":
		r.readSimpleFont(info, f, fontDict)
		return info
	default:
		info.DescriptorState = Unknown
		info.DescriptorWhy = WhyNoType
		info.ProgramState = Unknown
		info.ProgramWhy = WhyNoType
		return info
	}
}

func (r *fontProgramReader) readShownCodes(info *FontProgramInfo, f *Font) {
	all := map[pdf.CharCode]bool{}
	for _, m := range []map[pdf.CharCode]pdf.FirstPages{f.shown.certain.Codes, f.shown.perhaps.Codes} {
		for code := range m {
			all[code] = true
		}
	}
	byValue := func(a, b pdf.CharCode) int {
		return cmp.Or(cmp.Compare(a.Value, b.Value), cmp.Compare(a.Width, b.Width))
	}
	codes := make([]ShownCode, 0, len(all))
	for _, code := range slices.SortedFunc(maps.Keys(all), byValue) {
		used, usedPage := codeUsed(f.shown.certain.Codes[code], f.shown.perhaps.Codes[code])
		rend, rendPage := codeRendered(f.shown.certain.Rendered[code], f.shown.perhaps.Rendered[code])
		codes = append(codes, ShownCode{
			Value:        code.Value,
			Width:        code.Width,
			Used:         used,
			UsedPage:     usedPage,
			Rendered:     rend,
			RenderedPage: rendPage,
		})
	}
	info.Codes = codes
	info.UnreadUsed, info.UnreadUsedPage = codeUsed(f.shown.certain.Unread, f.shown.perhaps.Unread)
	if info.UnreadUsed != Absent {
		info.UnreadUsedWhy = WhyCodesUnread
		if info.UnreadUsed == Unknown {
			info.UnreadUsedWhy = WhyFontUse
		}
	}
	info.UnreadRendered, info.UnreadRenderedPage = codeRendered(f.shown.certain.RenderedUnread, f.shown.perhaps.RenderedUnread)
	if info.UnreadRendered != Absent {
		info.UnreadRenderedWhy = WhyCodesUnread
		if info.UnreadRendered == Unknown {
			info.UnreadRenderedWhy = WhyFontUse
		}
	}
}

func firstNonZero(pages ...int) int {
	found := 0
	for _, p := range pages {
		if found == 0 || p != 0 && p < found {
			found = p
		}
	}
	return found
}

func codeUsed(certain, perhaps pdf.FirstPages) (State, int) {
	if p := firstNonZero(certain[:]...); p != 0 {
		return Present, p
	}
	if p := firstNonZero(perhaps[:]...); p != 0 {
		return Unknown, p
	}
	return Absent, 0
}

func codeRendered(certain, perhaps [2]int) (State, int) {
	if certain[0] != 0 {
		return Present, certain[0]
	}
	if p := firstNonZero(certain[1], perhaps[0], perhaps[1]); p != 0 {
		return Unknown, p
	}
	return Absent, 0
}

func (r *fontProgramReader) readSimpleFont(info *FontProgramInfo, f *Font, fontDict dict) {
	r.readSimpleEncoding(info, fontDict)
	descVal, descWhy := r.readDescriptor(info, fontDict, f.Subtype)
	if descWhy == "" && info.DescriptorState == Present {
		descDict := r.newDict(descVal)
		if f.Subtype == "Type1" || f.Subtype == "MMType1" {
			r.readCharSet(info, descDict)
		}
		if f.Rendered != Absent {
			r.readSimpleWidths(info, fontDict, descDict)
		}
	} else if f.Rendered != Absent {
		if descWhy != "" {
			info.WidthsState, info.WidthsWhy = Unknown, descWhy
		} else {
			r.readSimpleWidths(info, fontDict, dict{})
		}
	}
}

func (r *fontProgramReader) readCompositeFont(info *FontProgramInfo, f *Font, fontDict dict) {
	r.readCompositeCMap(info, f, fontDict)
	cid := f.CIDFont()
	if cid == nil || cid.State == Absent {
		info.DescriptorState = Absent
		info.ProgramState, info.ProgramWhy = Absent, WhyNoDescendant
		return
	}
	if cid.State == Unknown {
		info.DescriptorState, info.DescriptorWhy = Unknown, cid.Why
		info.ProgramState, info.ProgramWhy = Unknown, cid.Why
		return
	}
	subtype := cid.Subtype.Name
	if subtype != "CIDFontType0" && subtype != "CIDFontType2" {
		why := cmp.Or(cid.Subtype.Why, WhyNoType)
		info.DescriptorState, info.DescriptorWhy = Unknown, why
		info.ProgramState, info.ProgramWhy = Unknown, why
		return
	}
	list, why := r.get(fontDict, "DescendantFonts", "array")
	if why != "" || len(list.Array) != 1 {
		why = cmp.Or(why, WhyUnreadable)
		info.DescriptorState, info.DescriptorWhy = Unknown, why
		info.ProgramState, info.ProgramWhy = Unknown, why
		return
	}
	childVal, why := r.resolve(list.Array[0], "dictionary")
	if why != "" || childVal.Kind != "dictionary" {
		why = cmp.Or(why, WhyUnreadable)
		info.DescriptorState, info.DescriptorWhy = Unknown, why
		info.ProgramState, info.ProgramWhy = Unknown, why
		return
	}
	cidDict := r.newDict(childVal)
	if subtype == "CIDFontType2" {
		r.readCIDToGIDMap(info, cidDict)
	}
	descVal, descWhy := r.readDescriptor(info, cidDict, subtype)
	if descWhy == "" && info.DescriptorState == Present {
		r.readCIDSet(info, r.newDict(descVal))
	}
	if f.Rendered != Absent {
		r.readCompositeWidths(info, cidDict)
	}
}

func (r *fontProgramReader) readDescriptor(info *FontProgramInfo, parent dict, subtype string) (value, string) {
	v, why := r.get(parent, "FontDescriptor")
	switch {
	case why != "":
		info.DescriptorState, info.DescriptorWhy = Unknown, why
		info.ProgramState, info.ProgramWhy = Unknown, why
		return value{}, why
	case v.Kind == "":
		info.DescriptorState = Absent
		info.ProgramState, info.ProgramWhy = Absent, WhyNoDescriptor
		return value{}, ""
	case v.Kind != "dictionary":
		info.DescriptorState, info.DescriptorWhy = Absent, ""
		info.ProgramState, info.ProgramWhy = Absent, WhyNoDescriptor
		return value{}, ""
	}
	info.DescriptorState = Present
	if v.ref != nil && v.ref.Generation <= maxGeneration {
		info.DescriptorObject = objectName(*v.ref)
	}
	r.readProgramStream(info, r.newDict(v), subtype)
	return v, ""
}

func (r *fontProgramReader) readProgramStream(info *FontProgramInfo, desc dict, subtype string) {
	allowed := programs[subtype]
	if allowed == nil {
		info.ProgramState, info.ProgramWhy = Unknown, WhyNoType
		return
	}
	type candidate struct {
		ref  pdf.Ref
		kind string
	}
	var found []candidate
	state, why := Absent, WhyNoProgram
	for _, key := range []string{"FontFile", "FontFile2", "FontFile3"} {
		v, errWhy := r.get(desc, key)
		switch {
		case errWhy != "":
			state, why = Unknown, errWhy
			continue
		case v.Kind == "":
			continue
		case v.Kind != "stream" || v.ref == nil:
			// ISO 32000-1: non-stream in FontFile* is ignored or wrong entry.
			if state == Absent {
				why = WhyOtherProgram
			}
			continue
		}
		format := key
		if key == "FontFile3" {
			sub, subWhy := r.get(r.newDict(v), "Subtype")
			switch {
			case subWhy != "":
				state, why = Unknown, subWhy
				continue
			case sub.Kind == "":
				state, why = Unknown, WhyNoProgramType
				continue
			case sub.Kind != "name":
				state, why = Unknown, WhyUnreadable
				continue
			}
			format = sub.Name
		}
		if slices.Contains(allowed, format) {
			found = append(found, candidate{ref: *v.ref, kind: format})
		} else if state == Absent {
			why = WhyOtherProgram
		}
	}
	switch {
	case len(found) > 1:
		info.ProgramState, info.ProgramWhy = Unknown, WhyMultiplePrograms
		return
	case len(found) == 0:
		info.ProgramState, info.ProgramWhy = state, why
		return
	case state == Unknown:
		// Another FontFile* entry was unreadable, so we cannot rule out a duplicate.
		info.ProgramState, info.ProgramWhy = Unknown, why
		return
	}
	c := found[0]
	info.ProgramKind = c.kind
	if c.ref.Generation <= maxGeneration {
		info.ProgramObject = objectName(c.ref)
	}
	prog := r.decodeProgram(c.ref, c.kind, subtype)
	if prog.why != "" {
		info.ProgramState, info.ProgramWhy = Unknown, prog.why
		return
	}
	info.ProgramState = Present
	info.prog = prog
	info.SFNT = prog.sfnt
	info.CFF = prog.cff
	info.Type1 = prog.type1
}

func (r *fontProgramReader) decodeSFNT(ref pdf.Ref) *cachedSFNT {
	if cached, ok := r.sfnts[ref]; ok {
		return cached
	}
	data, why := r.decodeBoundedStream(ref, fontprog.MaxProgramBytes, WhyProgramLimit, WhyProgramUnreadable)
	if why != "" {
		entry := &cachedSFNT{why: why}
		r.sfnts[ref] = entry
		return entry
	}
	sfnt, err := fontprog.ParseSFNT(data)
	entry := &cachedSFNT{}
	if err != nil {
		entry.why = fontprogReason(err, WhyProgramMalformed)
	} else {
		entry.sfnt = sfnt
	}
	r.sfnts[ref] = entry
	return entry
}

func (r *fontProgramReader) decodeProgram(ref pdf.Ref, kind, subtype string) *cachedProgram {
	needsCFF := kind == "OpenType" && (subtype == "Type1" || subtype == "MMType1" || subtype == "CIDFontType0")
	key := programCacheKey{ref: ref, kind: kind, needsCFF: needsCFF}
	if cached, ok := r.programs[key]; ok {
		return cached
	}
	p := &cachedProgram{}
	switch kind {
	case "FontFile":
		data, why := r.decodeBoundedStream(ref, fontprog.MaxProgramBytes, WhyProgramLimit, WhyProgramUnreadable)
		if why != "" {
			p.why = why
		} else {
			t1, err := fontprog.ParseType1(data)
			if err != nil {
				p.why = fontprogReason(err, WhyProgramMalformed)
			} else {
				p.type1 = t1
			}
		}
	case "Type1C", "CIDFontType0C":
		data, why := r.decodeBoundedStream(ref, fontprog.MaxProgramBytes, WhyProgramLimit, WhyProgramUnreadable)
		if why != "" {
			p.why = why
		} else {
			cff, err := fontprog.ParseCFF(data)
			if err != nil {
				p.why = fontprogReason(err, WhyProgramMalformed)
			} else {
				p.cff = cff
			}
		}
	case "FontFile2", "OpenType":
		base := r.decodeSFNT(ref)
		if base.why != "" {
			p.why = base.why
		} else {
			p.sfntEntry = base
			p.sfnt = base.sfnt
			if needsCFF {
				cff, err := base.sfnt.CFF()
				if err != nil {
					p.why = fontprogReason(err, WhyProgramMalformed)
				} else {
					p.cff = cff
				}
			}
		}
	default:
		p.why = WhyProgramUnsupported
	}
	if p.why == "" {
		p.glyphNames = initProgramGlyphNames(p)
	}
	r.programs[key] = p
	return p
}

func initProgramGlyphNames(p *cachedProgram) func() ([]string, map[string]bool, string) {
	type res struct {
		names []string
		set   map[string]bool
		why   string
	}
	once := sync.OnceValue(func() res {
		var names []string
		var err error
		switch {
		case p.type1 != nil:
			names, err = p.type1.GlyphNames()
		case p.cff != nil:
			if p.cff.IsCID() {
				return res{why: WhyProgramMalformed}
			}
			names, err = p.cff.GlyphNames()
		default:
			return res{why: WhyProgramUnreadable}
		}
		if err != nil {
			return res{why: fontprogReason(err, WhyProgramMalformed)}
		}
		set := make(map[string]bool, len(names))
		for _, name := range names {
			if name != fontprog.NotdefName {
				set[name] = true
			}
		}
		return res{names: names, set: set}
	})
	return func() ([]string, map[string]bool, string) {
		r := once()
		return r.names, r.set, r.why
	}
}

const minFailedDecodeByteCharge = 4096

func (r *fontProgramReader) decodeBoundedStream(ref pdf.Ref, perStreamMax int64, limitWhy, unreadWhy string) ([]byte, string) {
	if r.bytesLeft <= 0 || r.steps.Left <= 0 {
		return nil, limitWhy
	}
	capBytes := min(perStreamMax, r.bytesLeft)
	stepsBefore := r.steps.Left
	data, known, err := r.doc.StreamBytesWithSteps(r.ctx, ref, capBytes, &r.steps)
	r.note(err)
	if !known {
		if (err != nil && isStreamLimitError(err)) || r.steps.Left <= 0 {
			r.bytesLeft = max(0, r.bytesLeft-capBytes)
			return nil, limitWhy
		}
		stepsUsed := max(0, stepsBefore-r.steps.Left)
		byteCharge := min(capBytes, max(int64(stepsUsed)*32, minFailedDecodeByteCharge))
		r.bytesLeft = max(0, r.bytesLeft-byteCharge)
		if r.steps.Left -= 100; r.steps.Left <= 0 {
			r.steps.Left = 0
			return nil, limitWhy
		}
		return nil, unreadWhy
	}
	r.bytesLeft -= int64(len(data))
	return data, ""
}

func isStreamLimitError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, pdf.ErrStreamLimit) || errors.Is(err, pdf.ErrContentBudget) {
		return true
	}
	msg := err.Error()
	return msg == "physical_stream_decode_limit" || msg == "raw object byte limit exceeded"
}

func fontprogReason(err error, absentWhy string) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, fontprog.ErrLimit):
		return WhyProgramLimit
	case errors.Is(err, fontprog.ErrUnsupported):
		return WhyProgramUnsupported
	case errors.Is(err, fontprog.ErrMalformed):
		return WhyProgramMalformed
	case errors.Is(err, fontprog.ErrAbsent):
		return absentWhy
	}
	return WhyProgramUnreadable
}

func (r *fontProgramReader) readCharSet(info *FontProgramInfo, desc dict) {
	v, why := r.get(desc, "CharSet")
	switch {
	case why != "":
		info.CharSetState, info.CharSetWhy = Unknown, why
		return
	case v.Kind == "":
		info.CharSetState = Absent
		return
	case v.Kind != "string":
		info.CharSetState, info.CharSetWhy = Unknown, WhyWrongType
		return
	}
	if v.ref != nil {
		if cached, ok := r.charSets[*v.ref]; ok {
			if cached.why != "" {
				info.CharSetState, info.CharSetWhy = Unknown, cached.why
				return
			}
			info.CharSetState = Present
			info.CharSetNames = cached.names
			info.CharSetSet = cached.set
			info.charSet = cached
			return
		}
	}
	names, set, parseWhy := parseCharSetBounded(v.Bytes, &r.steps)
	cached := &cachedCharSet{names: names, set: set, why: parseWhy}
	if v.ref != nil {
		r.charSets[*v.ref] = cached
	}
	if parseWhy != "" {
		info.CharSetState, info.CharSetWhy = Unknown, parseWhy
		return
	}
	info.CharSetState = Present
	info.CharSetNames = names
	info.CharSetSet = set
	info.charSet = cached
}

// ParseCharSet parses a PDF FontDescriptor CharSet string (ISO 32000-1, Table 122
// and 7.3.5) into its deduplicated glyph names in order of appearance.
func ParseCharSet(data []byte) ([]string, string) {
	names, _, why := parseCharSetBounded(data, nil)
	return names, why
}

func parseCharSetBounded(data []byte, steps *pdf.ContentSteps) ([]string, map[string]bool, string) {
	if len(data) > maxCharSetBytes {
		return nil, nil, WhyCharSetLimit
	}
	if steps != nil {
		cost := len(data)/4 + 1
		if steps.Left -= cost; steps.Left < 0 {
			steps.Left = 0
			return nil, nil, WhyCharSetLimit
		}
	}
	var names []string
	seen := map[string]bool{}
	set := map[string]bool{}
	i := 0
	for {
		for i < len(data) && isPDFSpace(data[i]) {
			i++
		}
		if i == len(data) {
			return names, set, ""
		}
		if data[i] != '/' {
			return nil, nil, WhyCharSetMalformed
		}
		i++
		var buf []byte
		for i < len(data) && !isPDFSpace(data[i]) && !isPDFDelimiter(data[i]) {
			if data[i] == '#' {
				if i+2 >= len(data) {
					return nil, nil, WhyCharSetMalformed
				}
				hi, ok1 := hexNibble(data[i+1])
				lo, ok2 := hexNibble(data[i+2])
				if !ok1 || !ok2 {
					return nil, nil, WhyCharSetMalformed
				}
				buf = append(buf, hi<<4|lo)
				i += 3
			} else {
				buf = append(buf, data[i])
				i++
			}
			if len(buf) > maxCharSetNameBytes {
				return nil, nil, WhyCharSetLimit
			}
		}
		if len(buf) == 0 {
			return nil, nil, WhyCharSetMalformed
		}
		if steps != nil {
			if steps.Left--; steps.Left < 0 {
				steps.Left = 0
				return nil, nil, WhyCharSetLimit
			}
		}
		name := string(buf)
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
			if name != fontprog.NotdefName {
				set[name] = true
			}
		}
	}
}

func isPDFSpace(b byte) bool {
	return b == 0x00 || b == '\t' || b == '\n' || b == '\f' || b == '\r' || b == ' '
}

func isPDFDelimiter(b byte) bool {
	switch b {
	case '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	}
	return false
}

func hexNibble(b byte) (byte, bool) {
	switch {
	case b >= '0' && b <= '9':
		return b - '0', true
	case b >= 'a' && b <= 'f':
		return b - 'a' + 10, true
	case b >= 'A' && b <= 'F':
		return b - 'A' + 10, true
	}
	return 0, false
}

func (r *fontProgramReader) readCIDSet(info *FontProgramInfo, desc dict) {
	v, why := r.get(desc, "CIDSet")
	switch {
	case why != "":
		info.CIDSetState, info.CIDSetWhy = Unknown, why
		return
	case v.Kind == "":
		info.CIDSetState = Absent
		return
	case v.Kind != "stream" || v.ref == nil:
		info.CIDSetState, info.CIDSetWhy = Unknown, WhyWrongType
		return
	}
	if v.ref.Generation <= maxGeneration {
		info.CIDSetObject = objectName(*v.ref)
	}
	info.cidSetRef = *v.ref
	cached, ok := r.cidSets[*v.ref]
	if !ok {
		data, streamWhy := r.decodeBoundedStream(*v.ref, maxCIDSetBytes, WhyCIDSetLimit, WhyUnreadable)
		cached = cachedFontStream{bytes: data, why: streamWhy}
		r.cidSets[*v.ref] = cached
	}
	if cached.why != "" {
		info.CIDSetState, info.CIDSetWhy = Unknown, cached.why
		return
	}
	info.CIDSetState = Present
	info.CIDSetBytes = cached.bytes
}

func (r *fontProgramReader) readCIDToGIDMap(info *FontProgramInfo, cidDict dict) {
	v, why := r.get(cidDict, "CIDToGIDMap")
	switch {
	case why != "":
		info.CIDToGIDMapKind, info.CIDToGIDMapWhy = "unknown", why
		return
	case v.Kind == "", v.Kind == "name" && v.Name == "Identity":
		info.CIDToGIDMapKind = "identity"
		return
	case v.Kind != "stream" || v.ref == nil:
		info.CIDToGIDMapKind, info.CIDToGIDMapWhy = "invalid", WhyCIDToGIDMapInvalid
		return
	}
	info.cidToGIDMapRef = *v.ref
	cached, ok := r.cidToGIDMaps[*v.ref]
	if !ok {
		data, streamWhy := r.decodeBoundedStream(*v.ref, maxCIDToGIDMapBytes, WhyCIDToGIDMapLimit, WhyUnreadable)
		if streamWhy == "" && len(data)%2 != 0 {
			streamWhy = WhyCIDToGIDMapInvalid
		}
		cached = cachedFontStream{bytes: data, why: streamWhy}
		r.cidToGIDMaps[*v.ref] = cached
	}
	if cached.why != "" {
		info.CIDToGIDMapKind, info.CIDToGIDMapWhy = "unknown", cached.why
		return
	}
	info.CIDToGIDMapKind = "stream"
	info.CIDToGIDMapBytes = cached.bytes
}

func (r *fontProgramReader) readSimpleWidths(info *FontProgramInfo, fontDict, descDict dict) {
	if descDict.entries != nil {
		mw, why := r.get(descDict, "MissingWidth")
		if why != "" {
			info.WidthsState, info.WidthsWhy = Unknown, why
			return
		}
		if mw.Kind != "" {
			num, ok := pdfNumber(mw)
			if !ok {
				info.WidthsState, info.WidthsWhy = Unknown, WhyWidthsInvalid
				return
			}
			info.MissingWidth = num
		}
	}
	first, firstWhy := r.get(fontDict, "FirstChar")
	last, lastWhy := r.get(fontDict, "LastChar")
	widthsVal, widthsWhy := r.get(fontDict, "Widths")
	if why := cmp.Or(firstWhy, lastWhy, widthsWhy); why != "" {
		info.WidthsState, info.WidthsWhy = Unknown, why
		return
	}
	if widthsVal.Kind == "" {
		// No Widths array: every code uses MissingWidth (default 0).
		info.WidthsState = Present
		return
	}
	if widthsVal.Kind != "array" || first.Kind != "integer" || first.Integer == nil || last.Kind != "integer" || last.Integer == nil {
		info.WidthsState, info.WidthsWhy = Unknown, WhyWidthsInvalid
		return
	}
	if *first.Integer < 0 || *last.Integer < *first.Integer || *last.Integer > 255 {
		info.WidthsState, info.WidthsWhy = Unknown, WhyWidthsInvalid
		return
	}
	info.FirstChar = *first.Integer
	info.LastChar = *last.Integer
	if widthsVal.ref != nil {
		if cached, ok := r.simpleWidths[*widthsVal.ref]; ok {
			if cached.why != "" {
				info.WidthsState, info.WidthsWhy = Unknown, cached.why
				return
			}
			info.HasWidths = true
			info.Widths = cached.widths
			info.WidthsState = Present
			return
		}
	}
	widths := make([]float64, 0, len(widthsVal.Array))
	for _, raw := range widthsVal.Array {
		if r.steps.Left--; r.steps.Left < 0 {
			r.steps.Left = 0
			if widthsVal.ref != nil {
				r.simpleWidths[*widthsVal.ref] = &cachedSimpleWidths{why: WhyWidthsLimit}
			}
			info.WidthsState, info.WidthsWhy = Unknown, WhyWidthsLimit
			return
		}
		item, why := r.resolve(raw)
		if why != "" {
			if widthsVal.ref != nil {
				r.simpleWidths[*widthsVal.ref] = &cachedSimpleWidths{why: why}
			}
			info.WidthsState, info.WidthsWhy = Unknown, why
			return
		}
		num, ok := pdfNumber(item)
		if !ok {
			if widthsVal.ref != nil {
				r.simpleWidths[*widthsVal.ref] = &cachedSimpleWidths{why: WhyWidthsInvalid}
			}
			info.WidthsState, info.WidthsWhy = Unknown, WhyWidthsInvalid
			return
		}
		widths = append(widths, num)
	}
	if widthsVal.ref != nil {
		r.simpleWidths[*widthsVal.ref] = &cachedSimpleWidths{widths: widths}
	}
	info.HasWidths = true
	info.Widths = widths
	info.WidthsState = Present
}

func (r *fontProgramReader) readCompositeWidths(info *FontProgramInfo, cidDict dict) {
	dwVal, dwWhy := r.get(cidDict, "DW")
	if dwWhy != "" {
		info.WidthsState, info.WidthsWhy = Unknown, dwWhy
		return
	}
	if dwVal.Kind != "" {
		num, ok := pdfNumber(dwVal)
		if !ok {
			info.WidthsState, info.WidthsWhy = Unknown, WhyWidthsInvalid
			return
		}
		info.DW = num
	}
	wVal, wWhy := r.get(cidDict, "W")
	if wWhy != "" {
		info.WidthsState, info.WidthsWhy = Unknown, wWhy
		return
	}
	if wVal.Kind == "" {
		info.WidthsState = Present
		return
	}
	if wVal.Kind != "array" {
		info.WidthsState, info.WidthsWhy = Unknown, WhyWidthsInvalid
		return
	}
	if wVal.ref != nil {
		if cached, ok := r.wArrays[*wVal.ref]; ok {
			if cached.why != "" {
				info.WidthsState, info.WidthsWhy = Unknown, cached.why
				return
			}
			info.wTable = cached.table
			info.WidthsState = Present
			return
		}
	}
	table, parseWhy := r.parseWArray(wVal.Array)
	if wVal.ref != nil {
		r.wArrays[*wVal.ref] = &cachedWArray{table: table, why: parseWhy}
	}
	if parseWhy != "" {
		info.WidthsState, info.WidthsWhy = Unknown, parseWhy
		return
	}
	info.wTable = table
	info.WidthsState = Present
}

func (r *fontProgramReader) parseWArray(arr []pdf.SyntaxValue) (*cidWidthTable, string) {
	var raw []CIDWidthRange
	for i := 0; i < len(arr); {
		if r.steps.Left--; r.steps.Left < 0 {
			r.steps.Left = 0
			return nil, WhyWidthsLimit
		}
		firstVal, why := r.resolve(arr[i])
		if why != "" {
			return nil, why
		}
		if firstVal.Kind != "integer" || firstVal.Integer == nil || *firstVal.Integer < 0 || *firstVal.Integer > 65535 {
			return nil, WhyWidthsInvalid
		}
		cFirst := *firstVal.Integer
		i++
		if i >= len(arr) {
			return nil, WhyWidthsInvalid
		}
		secondVal, why := r.resolve(arr[i])
		if why != "" {
			return nil, why
		}
		switch secondVal.Kind {
		case "array":
			i++
			ws := make([]float64, 0, len(secondVal.Array))
			for _, rawW := range secondVal.Array {
				if r.steps.Left--; r.steps.Left < 0 {
					r.steps.Left = 0
					return nil, WhyWidthsLimit
				}
				wv, why := r.resolve(rawW)
				if why != "" {
					return nil, why
				}
				num, ok := pdfNumber(wv)
				if !ok {
					return nil, WhyWidthsInvalid
				}
				ws = append(ws, num)
			}
			if limit := int(65536 - cFirst); len(ws) > limit {
				ws = ws[:limit]
			}
			if len(ws) > 0 {
				raw = append(raw, CIDWidthRange{First: cFirst, Last: cFirst + int64(len(ws)) - 1, Widths: ws})
			}
		case "integer":
			if secondVal.Integer == nil || *secondVal.Integer < cFirst || *secondVal.Integer > 65535 || i+1 >= len(arr) {
				return nil, WhyWidthsInvalid
			}
			cLast := *secondVal.Integer
			wItem, why := r.resolve(arr[i+1])
			if why != "" {
				return nil, why
			}
			num, ok := pdfNumber(wItem)
			if !ok {
				return nil, WhyWidthsInvalid
			}
			raw = append(raw, CIDWidthRange{First: cFirst, Last: cLast, Uniform: num})
			i += 2
		default:
			return nil, WhyWidthsInvalid
		}
	}
	return buildCIDWidthTable(raw, &r.steps)
}

type cidWidthInterval struct {
	First, Last uint16
	Widths      []float64 // nil for uniform; len == Last-First+1 when non-nil
	Uniform     float64
}

// cidWidthTable stores disjoint, sorted CID width intervals preserving
// last-entry-wins precedence (ISO 32000-1, 9.7.4.3) for O(log K) lookup.
type cidWidthTable struct {
	intervals []cidWidthInterval
}

func (t *cidWidthTable) lookup(cid uint16) (float64, bool) {
	if t == nil || len(t.intervals) == 0 {
		return 0, false
	}
	lo, hi := 0, len(t.intervals)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if t.intervals[mid].Last < cid {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if lo < len(t.intervals) && t.intervals[lo].First <= cid {
		iv := t.intervals[lo]
		if iv.Widths != nil {
			return iv.Widths[cid-iv.First], true
		}
		return iv.Uniform, true
	}
	return 0, false
}

type widthEvent struct {
	pos int
	idx int
	end bool
}

type intMaxHeap []int

func (h intMaxHeap) Len() int           { return len(h) }
func (h intMaxHeap) Less(i, j int) bool { return h[i] > h[j] }
func (h intMaxHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *intMaxHeap) Push(x any)        { *h = append(*h, x.(int)) }
func (h *intMaxHeap) Pop() any {
	old := *h
	n := len(old)
	v := old[n-1]
	*h = old[:n-1]
	return v
}

func buildCIDWidthTable(raw []CIDWidthRange, steps *pdf.ContentSteps) (*cidWidthTable, string) {
	if len(raw) == 0 {
		return &cidWidthTable{}, ""
	}
	if steps != nil {
		if steps.Left -= len(raw); steps.Left < 0 {
			steps.Left = 0
			return nil, WhyWidthsLimit
		}
	}
	events := make([]widthEvent, 0, 2*len(raw))
	for idx, wr := range raw {
		events = append(events,
			widthEvent{pos: int(wr.First), idx: idx, end: false},
			widthEvent{pos: int(wr.Last) + 1, idx: idx, end: true},
		)
	}
	slices.SortFunc(events, func(a, b widthEvent) int {
		return cmp.Compare(a.pos, b.pos)
	})
	active := make(intMaxHeap, 0, 16)
	ended := make([]bool, len(raw))
	var intervals []cidWidthInterval
	for i := 0; i < len(events); {
		pos := events[i].pos
		for i < len(events) && events[i].pos == pos {
			ev := events[i]
			if ev.end {
				ended[ev.idx] = true
			} else {
				heap.Push(&active, ev.idx)
			}
			i++
		}
		for len(active) > 0 && ended[active[0]] {
			heap.Pop(&active)
		}
		if len(active) == 0 || i >= len(events) {
			continue
		}
		nextPos := events[i].pos
		if nextPos <= pos {
			continue
		}
		if steps != nil {
			if steps.Left--; steps.Left < 0 {
				steps.Left = 0
				return nil, WhyWidthsLimit
			}
		}
		w := raw[active[0]]
		segFirst, segLast := uint16(pos), uint16(nextPos-1)
		if w.Widths != nil {
			sub := w.Widths[int64(segFirst)-w.First : int64(segLast)-w.First+1]
			intervals = append(intervals, cidWidthInterval{First: segFirst, Last: segLast, Widths: sub})
		} else if n := len(intervals); n > 0 && intervals[n-1].Widths == nil && intervals[n-1].Uniform == w.Uniform && int(intervals[n-1].Last)+1 == int(segFirst) {
			intervals[n-1].Last = segLast
		} else {
			intervals = append(intervals, cidWidthInterval{First: segFirst, Last: segLast, Uniform: w.Uniform})
		}
	}
	return &cidWidthTable{intervals: intervals}, ""
}

func pdfNumber(v value) (float64, bool) {
	switch v.Kind {
	case "integer":
		if v.Integer == nil {
			return 0, false
		}
		return float64(*v.Integer), true
	case "real":
		if math.IsNaN(v.Number) || math.IsInf(v.Number, 0) {
			return 0, false
		}
		return v.Number, true
	}
	return 0, false
}

func (r *fontProgramReader) readSimpleEncoding(info *FontProgramInfo, fontDict dict) {
	v, why := r.get(fontDict, "Encoding")
	switch {
	case why != "":
		info.SimpleEncodingState, info.SimpleEncodingWhy = Unknown, why
		return
	case v.Kind == "":
		info.SimpleEncodingState = Absent
		return
	case v.Kind == "name":
		info.SimpleEncodingState = Present
		info.HasBaseEncoding = true
		info.BaseEncoding = v.Name
		return
	case v.Kind != "dictionary":
		info.SimpleEncodingState, info.SimpleEncodingWhy = Unknown, WhyUnknownEncoding
		return
	}
	info.SimpleEncodingState = Present
	info.EncodingDict = true
	d := r.newDict(v)
	base, baseWhy := r.get(d, "BaseEncoding")
	switch {
	case baseWhy != "":
		info.SimpleEncodingState, info.SimpleEncodingWhy = Unknown, baseWhy
	case base.Kind == "name":
		info.HasBaseEncoding = true
		info.BaseEncoding = base.Name
	case base.Kind != "":
		info.SimpleEncodingState, info.SimpleEncodingWhy = Unknown, WhyUnknownEncoding
	}
	diffVal, diffWhy := r.get(d, "Differences")
	switch {
	case diffWhy != "":
		info.DifferencesWhy = diffWhy
		return
	case diffVal.Kind == "":
		return
	case diffVal.Kind != "array":
		info.DifferencesWhy = WhyUnknownEncoding
		return
	}
	info.HasDifferences = true
	if diffVal.ref != nil {
		if cached, ok := r.differences[*diffVal.ref]; ok {
			info.Differences = cached.diffs
			info.DifferencesWhy = cached.why
			return
		}
	}
	diffs := map[uint32]string{}
	code := int64(-1)
	for _, raw := range diffVal.Array {
		if r.steps.Left--; r.steps.Left < 0 {
			r.steps.Left = 0
			if diffVal.ref != nil {
				r.differences[*diffVal.ref] = &cachedDifferences{why: WhyEncodingLimit}
			}
			info.DifferencesWhy = WhyEncodingLimit
			return
		}
		item, itemWhy := r.resolve(raw, "integer", "name")
		switch {
		case itemWhy != "":
			if diffVal.ref != nil {
				r.differences[*diffVal.ref] = &cachedDifferences{why: itemWhy}
			}
			info.DifferencesWhy = itemWhy
			return
		case item.Kind == "integer" && item.Integer != nil && *item.Integer >= 0 && *item.Integer <= 255:
			code = *item.Integer
		case item.Kind == "name" && code >= 0 && code <= 255:
			if before, seen := diffs[uint32(code)]; seen && before != item.Name {
				if diffVal.ref != nil {
					r.differences[*diffVal.ref] = &cachedDifferences{why: WhyConflict}
				}
				info.DifferencesWhy = WhyConflict
				return
			}
			diffs[uint32(code)] = item.Name
			code++
		default:
			if diffVal.ref != nil {
				r.differences[*diffVal.ref] = &cachedDifferences{why: WhyUnknownEncoding}
			}
			info.DifferencesWhy = WhyUnknownEncoding
			return
		}
	}
	if diffVal.ref != nil {
		r.differences[*diffVal.ref] = &cachedDifferences{diffs: diffs}
	}
	info.Differences = diffs
}

func (r *fontProgramReader) readCompositeCMap(info *FontProgramInfo, f *Font, fontDict dict) {
	list, _ := f.CMaps()
	if len(list) == 0 {
		info.EncodingCMapWhy = WhyCMapUnreadable
		info.WModeWhy = WhyCMapUnreadable
		return
	}
	c := list[0]
	switch c.Kind {
	case CMapNamed:
		switch c.Name {
		case "Identity-H":
			info.EncodingCMapIdentity = true
			info.WMode, info.WModeKnown = 0, true
		case "Identity-V":
			info.EncodingCMapIdentity = true
			info.WMode, info.WModeKnown = 1, true
		default:
			info.EncodingCMapWhy = WhyCMapPredefined
			if len(c.Name) > 0 && c.Name[len(c.Name)-1] == 'V' {
				info.WMode, info.WModeKnown = 1, true
			} else if len(c.Name) > 0 && c.Name[len(c.Name)-1] == 'H' {
				info.WMode, info.WModeKnown = 0, true
			} else {
				info.WModeWhy = WhyCMapPredefined
			}
		}
		return
	case CMapStream:
		// Determine WMode from CMap dict and stream data.
		dictWMode, dictKnown := int64(0), false
		if c.WMode.State == Absent {
			dictKnown = true
		} else if c.WMode.State == Present && c.WMode.Value != nil {
			dictWMode, dictKnown = *c.WMode.Value, true
		}
		dataWMode, dataKnown := int64(0), false
		if c.File != nil && c.File.WModeKnown {
			if c.File.WMode != nil {
				dataWMode = *c.File.WMode
			}
			dataKnown = true
		}
		switch {
		case dictKnown && dataKnown && dictWMode == dataWMode:
			info.WMode, info.WModeKnown = dictWMode, true
		case dictKnown && dictWMode == 1 || dataKnown && dataWMode == 1:
			info.WMode, info.WModeKnown = 1, true
		default:
			info.WModeWhy = cmp.Or(c.WMode.Why, c.FileWhy, WhyCMapUnreadable)
		}
		// Require a clean self-contained CMap stream (no UseCMap / usecmap / foreign ops).
		if c.External || c.Base != nil || c.File == nil || !c.File.Complete || !c.File.UsesKnown || len(c.File.Uses) > 0 {
			info.EncodingCMapWhy = cmp.Or(c.FileWhy, WhyCMapUnreadable)
			return
		}
		v, why := r.get(fontDict, "Encoding")
		if why != "" || v.Kind != "stream" || v.ref == nil {
			info.EncodingCMapWhy = cmp.Or(why, WhyCMapUnreadable)
			return
		}
		cached, ok := r.encodingCMaps[*v.ref]
		if !ok {
			if r.steps.Left <= 0 {
				cached = cachedEncodingCMap{why: WhyCMapLimit}
			} else {
				m, known, err := r.doc.EncodingCMap(r.ctx, *v.ref, &r.steps)
				r.note(err)
				if known {
					cached = cachedEncodingCMap{cmap: m}
				} else if r.steps.Left <= 0 {
					cached = cachedEncodingCMap{why: WhyCMapLimit}
				} else {
					cached = cachedEncodingCMap{why: WhyCMapUnreadable}
				}
			}
			r.encodingCMaps[*v.ref] = cached
		}
		info.EncodingCMap = cached.cmap
		info.EncodingCMapWhy = cached.why
	default:
		info.EncodingCMapWhy = cmp.Or(c.Why, WhyCMapUnreadable)
		info.WModeWhy = cmp.Or(c.Why, WhyCMapUnreadable)
	}
}

// PDFWidth returns the horizontal advance width declared in the PDF font dictionary
// (in 1/1000 text space units) for the given shown code and (for Type0) CID.
func (info *FontProgramInfo) PDFWidth(f *Font, code ShownCode, cid uint16) (float64, string) {
	if info.WidthsState != Present {
		return 0, cmp.Or(info.WidthsWhy, WhyWidthsInvalid)
	}
	if f.Subtype == "Type0" {
		if w, ok := info.wTable.lookup(cid); ok {
			return w, ""
		}
		return info.DW, ""
	}
	if info.HasWidths {
		c := int64(code.Value)
		if c >= info.FirstChar && c <= info.LastChar {
			idx := int(c - info.FirstChar)
			if idx < len(info.Widths) {
				return info.Widths[idx], ""
			}
		}
	}
	return info.MissingWidth, ""
}

// ResolveGlyph resolves one shown character code to its glyph in the font,
// charging any lazy SFNT post-table scan to stepsLeft when non-nil and honoring
// ctx cancellation.
func (info *FontProgramInfo) ResolveGlyph(ctx context.Context, f *Font, code ShownCode, stepsLeft *int) (GlyphResolution, error) {
	switch f.Subtype {
	case "Type3":
		return info.resolveType3Glyph(code), nil
	case "Type1", "MMType1":
		return info.resolveType1Glyph(f, code), nil
	case "TrueType":
		return info.resolveTrueTypeGlyph(ctx, f, code, stepsLeft)
	case "Type0":
		return info.resolveCompositeGlyph(f, code), nil
	}
	return GlyphResolution{Why: WhyNoType}, nil
}

func (info *FontProgramInfo) resolveType3Glyph(code ShownCode) GlyphResolution {
	if code.Width != 1 || code.Value > 255 {
		return GlyphResolution{Why: WhyUnknownEncoding}
	}
	if info.DifferencesWhy != "" {
		return GlyphResolution{Why: info.DifferencesWhy}
	}
	if name, ok := info.Differences[code.Value]; ok {
		return GlyphResolution{Known: true, IsNotdef: name == fontprog.NotdefName, Name: name}
	}
	if info.SimpleEncodingState == Unknown {
		return GlyphResolution{Why: info.SimpleEncodingWhy}
	}
	if info.HasBaseEncoding {
		table, ok := pdfEncodingNames(info.BaseEncoding)
		if !ok {
			return GlyphResolution{Why: WhyUnknownEncoding}
		}
		name := table[code.Value]
		return GlyphResolution{Known: true, IsNotdef: name == fontprog.NotdefName, Name: name}
	}
	// Type 3 with no BaseEncoding and code not in Differences maps to .notdef.
	return GlyphResolution{Known: true, IsNotdef: true, Name: fontprog.NotdefName}
}

func (info *FontProgramInfo) resolveType1Glyph(f *Font, code ShownCode) GlyphResolution {
	if code.Width != 1 || code.Value > 255 {
		return GlyphResolution{Why: WhyUnknownEncoding}
	}
	name, why := info.resolveType1Name(f, byte(code.Value))
	if why != "" {
		return GlyphResolution{Why: why}
	}
	if name == fontprog.NotdefName {
		return GlyphResolution{Known: true, IsNotdef: true, Name: fontprog.NotdefName}
	}
	if f.Program == Absent {
		if slices.Contains(latinFonts, f.name) && fontprog.IsStandardLatin(name) {
			return GlyphResolution{Known: true, IsNotdef: false, Name: name}
		}
		if f.name == "Symbol" && inSymbolFont(name) {
			return GlyphResolution{Known: true, IsNotdef: false, Name: name}
		}
		return GlyphResolution{Why: cmp.Or(f.Why, WhyNoProgram)}
	}
	if info.ProgramState != Present {
		return GlyphResolution{Why: cmp.Or(info.ProgramWhy, WhyProgramUnreadable)}
	}
	if info.Type1 != nil {
		has, err := info.Type1.HasGlyph(name)
		if err != nil {
			return GlyphResolution{Why: fontprogReason(err, WhyProgramMalformed)}
		}
		if !has {
			return GlyphResolution{Known: true, IsNotdef: true, Missing: true, Name: name}
		}
		return GlyphResolution{Known: true, IsNotdef: false, Name: name}
	}
	if info.CFF != nil {
		if info.CFF.IsCID() {
			return GlyphResolution{Why: WhyProgramMalformed}
		}
		gid, err := info.CFF.GIDForName(name)
		if errors.Is(err, fontprog.ErrAbsent) {
			return GlyphResolution{Known: true, IsNotdef: true, Missing: true, Name: name}
		}
		if err != nil {
			return GlyphResolution{Why: fontprogReason(err, WhyProgramMalformed)}
		}
		return GlyphResolution{Known: true, IsNotdef: gid == 0, GID: gid, Name: name}
	}
	return GlyphResolution{Why: WhyProgramUnreadable}
}

func (info *FontProgramInfo) resolveType1Name(f *Font, code byte) (string, string) {
	if info.DifferencesWhy != "" {
		return "", info.DifferencesWhy
	}
	if name, ok := info.Differences[uint32(code)]; ok {
		return name, ""
	}
	if info.SimpleEncodingState == Unknown {
		return "", info.SimpleEncodingWhy
	}
	if info.HasBaseEncoding {
		table, ok := pdfEncodingNames(info.BaseEncoding)
		if !ok {
			return "", WhyUnknownEncoding
		}
		return table[code], ""
	}
	// No BaseEncoding: use the font program's built-in encoding (ISO 32000-1, 9.6.6.2).
	if info.Type1 != nil {
		enc, err := info.Type1.BuiltinEncoding()
		if err != nil {
			return "", fontprogReason(err, WhyBuiltIn)
		}
		return enc[code], ""
	}
	if info.CFF != nil {
		enc, err := info.CFF.BuiltinEncoding()
		if err != nil {
			return "", fontprogReason(err, WhyBuiltIn)
		}
		return enc[code], ""
	}
	if f.Program == Absent && slices.Contains(latinFonts, f.name) {
		return standardEncodingNames[code], ""
	}
	return "", cmp.Or(info.ProgramWhy, WhyBuiltIn)
}

func (info *FontProgramInfo) resolveTrueTypeGlyph(ctx context.Context, f *Font, code ShownCode, stepsLeft *int) (GlyphResolution, error) {
	if code.Width != 1 || code.Value > 255 {
		return GlyphResolution{Why: WhyUnknownEncoding}, nil
	}
	if f.Symbolic == Unknown {
		return GlyphResolution{Why: cmp.Or(f.SymbolicWhy, WhyUnreadable)}, nil
	}
	if f.Symbolic == Absent {
		return info.resolveNonSymbolicTrueType(ctx, f, byte(code.Value), stepsLeft)
	}
	return info.resolveSymbolicTrueType(f, byte(code.Value)), nil
}

// TrueTypeCMaps returns the cmap subtable directory entries of an embedded
// TrueType or OpenType font program, or a named reason when the program or
// cmap directory cannot be read. An absent or empty cmap table returns an empty
// slice and an empty reason.
func (info *FontProgramInfo) TrueTypeCMaps() ([]TrueTypeCMap, string) {
	if info == nil || info.ProgramState != Present || info.SFNT == nil {
		if info != nil && info.ProgramWhy != "" {
			return nil, info.ProgramWhy
		}
		return nil, WhyProgramUnreadable
	}
	cmaps, err := info.SFNT.CMap()
	if errors.Is(err, fontprog.ErrAbsent) {
		return nil, ""
	}
	if err != nil {
		return nil, fontprogReason(err, WhyProgramMalformed)
	}
	out := make([]TrueTypeCMap, len(cmaps))
	for i, sub := range cmaps {
		out[i] = TrueTypeCMap{
			Platform:    sub.Platform,
			Encoding:    sub.Encoding,
			FormatValid: sub.Validate() == nil,
		}
	}
	return out, ""
}

// CheckSFNTGlyphOutline checks that gid is backed by valid outline table bounds
// (loca/glyf for TrueType or CFF CharStrings for OTTO), returning a named reason
// when the outline tables are missing, truncated, or out of bounds.
func (info *FontProgramInfo) CheckSFNTGlyphOutline(gid uint32) string {
	if info == nil || info.SFNT == nil {
		return ""
	}
	err := info.SFNT.CheckGlyphOutline(gid)
	if err == nil {
		return ""
	}
	return fontprogReason(err, WhyGlyphMissing)
}

// LookupNonSymbolicTrueTypeCMap maps one character code of a non-symbolic
// TrueType font through its (3,1) Microsoft Unicode or (1,0) Macintosh Roman
// cmap subtable (ISO 32000-1, 9.6.6.4; ISO 14289-1, 7.21.6), without falling
// back to the post table. Per Matterhorn 31-018, (3,1) is tried first and (1,0)
// is also tried when (3,1) does not map the glyph; if neither finds the glyph
// and another Unicode cmap (Platform 0 other than (0,5), or (3,10)) is present,
// the lookup returns undecided rather than failing.
func (info *FontProgramInfo) LookupNonSymbolicTrueTypeCMap(code ShownCode) GlyphResolution {
	if code.Width != 1 || code.Value > 255 {
		return GlyphResolution{Why: WhyUnknownEncoding}
	}
	name, why := info.resolveNonSymbolicTrueTypeName(byte(code.Value))
	if why != "" {
		return GlyphResolution{Why: why}
	}
	if name == fontprog.NotdefName {
		return GlyphResolution{Known: true, IsNotdef: true, GID: 0, Name: fontprog.NotdefName}
	}
	if info.ProgramState != Present || info.SFNT == nil {
		return GlyphResolution{Why: cmp.Or(info.ProgramWhy, WhyProgramUnreadable)}
	}
	cmaps, err := info.SFNT.CMap()
	if errors.Is(err, fontprog.ErrAbsent) {
		return GlyphResolution{Why: WhyTrueTypeCMapMissing}
	}
	if err != nil {
		return GlyphResolution{Why: fontprogReason(err, WhyProgramMalformed)}
	}
	var cmap31, cmap10 *fontprog.CMapSubtable
	hasOtherUnicode := false
	for _, sub := range cmaps {
		switch {
		case sub.Platform == 3 && sub.Encoding == 1 && cmap31 == nil:
			cmap31 = sub
		case sub.Platform == 1 && sub.Encoding == 0 && cmap10 == nil:
			cmap10 = sub
		case (sub.Platform == 0 && sub.Encoding != 5) || (sub.Platform == 3 && sub.Encoding == 10):
			hasOtherUnicode = true
		}
	}
	if cmap31 == nil && cmap10 == nil {
		return GlyphResolution{Why: WhyTrueTypeCMapMissing}
	}
	var errWhy string
	if cmap31 != nil {
		if r, ok := glyphNameToUnicode(name); ok {
			gid, gerr := cmap31.Glyph(uint32(r))
			if gerr != nil {
				errWhy = fontprogReason(gerr, WhyProgramMalformed)
			} else {
				if gid == 0 {
					if alt, hasAlt := unicodeCanonicalAlt(name); hasAlt {
						gid, gerr = cmap31.Glyph(uint32(alt))
						if gerr != nil {
							errWhy = fontprogReason(gerr, WhyProgramMalformed)
						}
					}
				}
				if gid != 0 {
					return info.finishSFNTGlyph(gid, 0, name)
				}
			}
		} else if inGlyphList(name) {
			errWhy = WhyGlyphUnicodeUnknown
		} else if verr := cmap31.Validate(); verr != nil {
			errWhy = fontprogReason(verr, WhyProgramMalformed)
		}
	}
	if cmap10 != nil {
		if macCode, ok := macOSRomanByName[name]; ok {
			gid, gerr := cmap10.Glyph(uint32(macCode))
			if gerr != nil {
				errWhy = cmp.Or(errWhy, fontprogReason(gerr, WhyProgramMalformed))
			} else if gid != 0 {
				return info.finishSFNTGlyph(gid, 0, name)
			}
		} else if verr := cmap10.Validate(); verr != nil {
			errWhy = cmp.Or(errWhy, fontprogReason(verr, WhyProgramMalformed))
		}
	}
	if errWhy != "" {
		return GlyphResolution{Why: errWhy}
	}
	if hasOtherUnicode {
		return GlyphResolution{Why: WhyTrueTypeOtherCMap}
	}
	return GlyphResolution{Known: true, IsNotdef: true, Missing: true, GID: 0, Name: name}
}

func (info *FontProgramInfo) resolveNonSymbolicTrueType(ctx context.Context, f *Font, code byte, stepsLeft *int) (GlyphResolution, error) {
	name, why := info.resolveNonSymbolicTrueTypeName(code)
	if why != "" {
		return GlyphResolution{Why: why}, nil
	}
	if name == fontprog.NotdefName {
		return GlyphResolution{Known: true, IsNotdef: true, GID: 0, Name: fontprog.NotdefName}, nil
	}
	if f.Program == Absent {
		return GlyphResolution{Why: cmp.Or(f.Why, WhyNoProgram)}, nil
	}
	if info.ProgramState != Present || info.SFNT == nil {
		return GlyphResolution{Why: cmp.Or(info.ProgramWhy, WhyProgramUnreadable)}, nil
	}
	cmaps, err := info.SFNT.CMap()
	if err != nil && !errors.Is(err, fontprog.ErrAbsent) {
		return GlyphResolution{Why: fontprogReason(err, WhyTrueTypeCMapMissing)}, nil
	}
	var cmap31, cmap10 *fontprog.CMapSubtable
	for _, sub := range cmaps {
		if sub.Platform == 3 && sub.Encoding == 1 && cmap31 == nil {
			cmap31 = sub
		} else if sub.Platform == 1 && sub.Encoding == 0 && cmap10 == nil {
			cmap10 = sub
		}
	}
	var gid uint32
	switch {
	case cmap31 != nil:
		r, ok := glyphNameToUnicode(name)
		if ok {
			gid, err = cmap31.Glyph(uint32(r))
			if err != nil {
				return GlyphResolution{Why: fontprogReason(err, WhyProgramMalformed)}, nil
			}
			if gid == 0 {
				if alt, hasAlt := unicodeCanonicalAlt(name); hasAlt {
					gid, err = cmap31.Glyph(uint32(alt))
					if err != nil {
						return GlyphResolution{Why: fontprogReason(err, WhyProgramMalformed)}, nil
					}
				}
			}
		}
		if gid == 0 {
			postGID, foundPost, postWhy, ctxErr := info.lookupPostName(ctx, name, stepsLeft)
			if ctxErr != nil {
				return GlyphResolution{}, ctxErr
			}
			if postWhy != "" {
				return GlyphResolution{Why: postWhy}, nil
			}
			if foundPost {
				gid = postGID
			} else if !ok && inGlyphList(name) {
				return GlyphResolution{Why: WhyGlyphUnicodeUnknown}, nil
			}
		}
	case cmap10 != nil:
		// ISO 32000-1, 9.6.6.4 and Table 115: look up the glyph name in Mac OS
		// Roman encoding (not PDF MacRomanEncoding) to obtain the (1,0) code.
		if macCode, ok := macOSRomanByName[name]; ok {
			gid, err = cmap10.Glyph(uint32(macCode))
			if err != nil {
				return GlyphResolution{Why: fontprogReason(err, WhyProgramMalformed)}, nil
			}
		}
		if gid == 0 {
			postGID, foundPost, postWhy, ctxErr := info.lookupPostName(ctx, name, stepsLeft)
			if ctxErr != nil {
				return GlyphResolution{}, ctxErr
			}
			if postWhy != "" {
				return GlyphResolution{Why: postWhy}, nil
			}
			if foundPost {
				gid = postGID
			}
		}
	default:
		postGID, foundPost, postWhy, ctxErr := info.lookupPostName(ctx, name, stepsLeft)
		if ctxErr != nil {
			return GlyphResolution{}, ctxErr
		}
		if postWhy != "" {
			return GlyphResolution{Why: postWhy}, nil
		}
		if !foundPost {
			return GlyphResolution{Why: WhyTrueTypeCMapMissing}, nil
		}
		gid = postGID
	}
	return info.finishSFNTGlyph(gid, 0, name), nil
}

// unicodeCanonicalAlt returns the canonical Unicode equivalent for AGL names
// whose primary AGL code point is a compatibility/math symbol that some TrueType
// fonts map only at the Greek letter code point.
func unicodeCanonicalAlt(name string) (rune, bool) {
	switch name {
	case "Delta":
		return 0x0394, true
	case "Omega":
		return 0x03A9, true
	case "mu":
		return 0x03BC, true
	}
	return 0, false
}

func (info *FontProgramInfo) resolveNonSymbolicTrueTypeName(code byte) (string, string) {
	if info.DifferencesWhy != "" {
		return "", info.DifferencesWhy
	}
	if name, ok := info.Differences[uint32(code)]; ok {
		return name, ""
	}
	if info.SimpleEncodingState == Unknown {
		return "", info.SimpleEncodingWhy
	}
	if info.SimpleEncodingState == Absent {
		// ISO 32000-1, 9.6.6.4 does not specify a normative fallback for a
		// non-symbolic TrueType font without an Encoding entry (and ISO 14289-1
		// 7.21.6 requires one); do not guess StandardEncoding.
		return "", WhyTrueTypeEncodingMissing
	}
	if info.HasBaseEncoding {
		table, ok := pdfEncodingNames(info.BaseEncoding)
		if !ok {
			return "", WhyUnknownEncoding
		}
		name := table[code]
		if name == fontprog.NotdefName && info.EncodingDict {
			// ISO 32000-1, 9.6.6.4: undefined entries in an Encoding dictionary are
			// filled using StandardEncoding.
			return standardEncodingNames[code], ""
		}
		return name, ""
	}
	// ISO 32000-1, 9.6.6.4: Encoding dictionary without BaseEncoding fills
	// undefined entries using StandardEncoding.
	return standardEncodingNames[code], ""
}

func (info *FontProgramInfo) resolveSymbolicTrueType(f *Font, code byte) GlyphResolution {
	if info.SimpleEncodingState == Unknown {
		return GlyphResolution{Why: cmp.Or(info.SimpleEncodingWhy, WhyUnknownEncoding)}
	}
	if info.SimpleEncodingState == Present {
		// ISO 32000-1, 9.6.6.4 and ISO 14289-1, 7.21.6 forbid an Encoding entry on
		// a symbolic TrueType font; viewers disagree on whether to honor it.
		return GlyphResolution{Why: WhySymbolicEncodingConflict}
	}
	if f.Program == Absent {
		return GlyphResolution{Why: cmp.Or(f.Why, WhyNoProgram)}
	}
	if info.ProgramState != Present || info.SFNT == nil {
		return GlyphResolution{Why: cmp.Or(info.ProgramWhy, WhyProgramUnreadable)}
	}
	cmaps, err := info.SFNT.CMap()
	if err != nil {
		return GlyphResolution{Why: fontprogReason(err, WhyTrueTypeCMapMissing)}
	}
	if len(cmaps) == 0 {
		return GlyphResolution{Why: WhyTrueTypeCMapMissing}
	}
	var cmap30, cmap10 *fontprog.CMapSubtable
	for _, sub := range cmaps {
		if sub.Platform == 3 && sub.Encoding == 0 && cmap30 == nil {
			cmap30 = sub
		} else if sub.Platform == 1 && sub.Encoding == 0 && cmap10 == nil {
			cmap10 = sub
		}
	}
	var gid uint32
	switch {
	case cmap30 != nil:
		// ISO 32000-1, 9.6.6.4: (3,0) ranges are 0x0000, 0xF000, 0xF100, 0xF200.
		for _, base := range []uint32{0xF000, 0x0000, 0xF100, 0xF200} {
			g, err := cmap30.Glyph(base | uint32(code))
			if err != nil {
				return GlyphResolution{Why: fontprogReason(err, WhyProgramMalformed)}
			}
			if g != 0 {
				gid = g
				break
			}
		}
	case cmap10 != nil:
		g, err := cmap10.Glyph(uint32(code))
		if err != nil {
			return GlyphResolution{Why: fontprogReason(err, WhyProgramMalformed)}
		}
		gid = g
	default:
		// ISO 32000-1, 9.6.6.4 defines symbolic TrueType lookup only via (3,0) or
		// (1,0); do not guess raw byte lookups against a (3,1) Unicode cmap.
		return GlyphResolution{Why: WhyTrueTypeCMapMissing}
	}
	return info.finishSFNTGlyph(gid, 0, "")
}

func (info *FontProgramInfo) resolveCompositeGlyph(f *Font, code ShownCode) GlyphResolution {
	var cid uint16
	switch {
	case info.EncodingCMapIdentity:
		if code.Width != 2 || code.Value > 0xFFFF {
			return GlyphResolution{Why: WhyCMapUnreadable}
		}
		cid = uint16(code.Value)
	case info.EncodingCMap != nil:
		c, found := info.EncodingCMap.CID(pdf.CharCode{Value: code.Value, Width: code.Width})
		if !found {
			return GlyphResolution{Why: WhyCMapUnreadable}
		}
		cid = c
	default:
		return GlyphResolution{Why: cmp.Or(info.EncodingCMapWhy, WhyCMapUnreadable)}
	}
	if cid == 0 {
		return GlyphResolution{Known: true, IsNotdef: true, CID: 0, GID: 0}
	}
	if f.Program == Absent {
		return GlyphResolution{Why: cmp.Or(f.Why, WhyNoProgram)}
	}
	if info.ProgramState != Present {
		return GlyphResolution{Why: cmp.Or(info.ProgramWhy, WhyProgramUnreadable)}
	}
	cidFont := f.CIDFont()
	if cidFont == nil || cidFont.State != Present {
		return GlyphResolution{Why: WhyUnreadable}
	}
	switch cidFont.Subtype.Name {
	case "CIDFontType0":
		if info.CFF == nil {
			return GlyphResolution{Why: WhyProgramUnreadable}
		}
		if info.CFF.IsCID() {
			gid, err := info.CFF.GIDForCID(cid)
			if errors.Is(err, fontprog.ErrAbsent) {
				return GlyphResolution{Known: true, IsNotdef: true, Missing: true, CID: cid}
			}
			if err != nil {
				return GlyphResolution{Why: fontprogReason(err, WhyProgramMalformed)}
			}
			return GlyphResolution{Known: true, IsNotdef: gid == 0, CID: cid, GID: gid}
		}
		// Name-keyed CFF in a CIDFont: CIDs are glyph indices (ISO 32000-1, 9.7.4.2).
		gid := uint32(cid)
		if !info.CFF.HasGlyph(gid) {
			return GlyphResolution{Known: true, IsNotdef: true, Missing: true, CID: cid, GID: gid}
		}
		return GlyphResolution{Known: true, IsNotdef: gid == 0, CID: cid, GID: gid}
	case "CIDFontType2":
		if info.SFNT == nil {
			return GlyphResolution{Why: WhyProgramUnreadable}
		}
		var gid uint32
		switch info.CIDToGIDMapKind {
		case "identity":
			gid = uint32(cid)
		case "stream":
			if off := 2 * int(cid); off+1 < len(info.CIDToGIDMapBytes) {
				gid = uint32(binary.BigEndian.Uint16(info.CIDToGIDMapBytes[off:]))
			}
		default:
			return GlyphResolution{Why: cmp.Or(info.CIDToGIDMapWhy, WhyCIDToGIDMapInvalid)}
		}
		return info.finishSFNTGlyph(gid, cid, "")
	}
	return GlyphResolution{Why: WhyNoType}
}

func (info *FontProgramInfo) finishSFNTGlyph(gid uint32, cid uint16, name string) GlyphResolution {
	has, err := info.SFNT.HasGlyph(gid)
	if err != nil {
		return GlyphResolution{Why: fontprogReason(err, WhyProgramMalformed)}
	}
	if !has {
		return GlyphResolution{Known: true, IsNotdef: true, Missing: true, CID: cid, GID: gid, Name: name}
	}
	return GlyphResolution{Known: true, IsNotdef: gid == 0, CID: cid, GID: gid, Name: name}
}

const postGlyphStepCost = 8

func (info *FontProgramInfo) lookupPostName(ctx context.Context, name string, stepsLeft *int) (uint32, bool, string, error) {
	if info.prog == nil || info.prog.sfntEntry == nil || info.prog.sfntEntry.sfnt == nil {
		return 0, false, "", nil
	}
	entry := info.prog.sfntEntry
	entry.postMu.Lock()
	if !entry.postDone {
		byName, why, err := readSFNTPostNames(ctx, entry.sfnt, stepsLeft)
		if err != nil {
			entry.postMu.Unlock()
			return 0, false, "", err
		}
		if why == WhyProgramLimit {
			// Do not permanently poison the shared entry when only this caller's
			// budget ran out; subsequent lookups in the same caller see stepsLeft<=0.
			entry.postMu.Unlock()
			return 0, false, why, nil
		}
		entry.postNames = byName
		entry.postWhy = why
		entry.postDone = true
	}
	byName, why := entry.postNames, entry.postWhy
	entry.postMu.Unlock()
	if why != "" {
		return 0, false, why, nil
	}
	gid, ok := byName[name]
	return gid, ok, "", nil
}

func readSFNTPostNames(ctx context.Context, sfnt *fontprog.SFNT, stepsLeft *int) (map[string]uint32, string, error) {
	count, err := sfnt.GlyphCount()
	if err != nil {
		return nil, fontprogReason(err, WhyProgramMalformed), nil
	}
	var byName map[string]uint32
	for gid := uint32(0); gid < uint32(count); gid++ {
		if gid&255 == 0 {
			if ctx != nil {
				if err := ctx.Err(); err != nil {
					return nil, "", err
				}
			}
		}
		if stepsLeft != nil {
			if *stepsLeft -= postGlyphStepCost; *stepsLeft < 0 {
				*stepsLeft = 0
				return nil, WhyProgramLimit, nil
			}
		}
		name, err := sfnt.GlyphName(gid)
		if errors.Is(err, fontprog.ErrAbsent) {
			// In post formats 1, 2, and 3, the first absent glyph means no later
			// glyph has a post entry either (format 1 ends at 257, format 2 ends
			// at numberOfGlyphs, format 3 has none).
			break
		}
		if err != nil {
			// A broken or unsupported post table does not prevent cmap lookups that
			// already succeeded; only report when post fallback was actually needed.
			return nil, fontprogReason(err, WhyProgramMalformed), nil
		}
		if byName == nil {
			byName = make(map[string]uint32)
		}
		if _, exists := byName[name]; !exists {
			byName[name] = gid
		}
	}
	return byName, "", nil
}

// ProgramWidth1000 returns the horizontal advance width (in 1/1000 text space units)
// of a resolved glyph from the embedded font program.
func (info *FontProgramInfo) ProgramWidth1000(g GlyphResolution) (float64, string) {
	if !g.Known {
		return 0, cmp.Or(g.Why, WhyProgramUnreadable)
	}
	if g.Missing {
		return 0, WhyGlyphMissing
	}
	if info.SFNT != nil {
		w, err := info.SFNT.Width1000(g.GID)
		if err != nil {
			return 0, fontprogReason(err, WhyGlyphMissing)
		}
		return w, ""
	}
	if info.CFF != nil {
		w, err := info.CFF.Width1000(g.GID)
		if err != nil {
			return 0, fontprogReason(err, WhyGlyphMissing)
		}
		return w, ""
	}
	if info.Type1 != nil {
		w, err := info.Type1.Width1000(g.Name)
		if err != nil {
			if errors.Is(err, fontprog.ErrAbsent) {
				if _, merr := info.Type1.FontMatrix(); errors.Is(merr, fontprog.ErrAbsent) {
					return 0, WhyFontMatrixMissing
				}
				return 0, WhyGlyphMissing
			}
			return 0, fontprogReason(err, WhyGlyphMissing)
		}
		return w, ""
	}
	return 0, cmp.Or(info.ProgramWhy, WhyProgramUnreadable)
}

// ProgramGlyphNames returns the glyph names defined in an embedded Type 1 or CFF
// font program, or a named reason when unreadable.
func (info *FontProgramInfo) ProgramGlyphNames() ([]string, string) {
	if info.ProgramState != Present || info.prog == nil || info.prog.glyphNames == nil {
		return nil, cmp.Or(info.ProgramWhy, WhyProgramUnreadable)
	}
	names, _, why := info.prog.glyphNames()
	return names, why
}

// ProgramGlyphNameSet returns the cached set of non-.notdef glyph names defined in
// an embedded Type 1 or CFF font program. Callers must not mutate the returned map.
func (info *FontProgramInfo) ProgramGlyphNameSet() (map[string]bool, string) {
	if info.ProgramState != Present || info.prog == nil || info.prog.glyphNames == nil {
		return nil, cmp.Or(info.ProgramWhy, WhyProgramUnreadable)
	}
	_, set, why := info.prog.glyphNames()
	return set, why
}

// ProgramCIDBitset returns the cached required and allowed CID bitsets of an
// embedded CIDFont program in PDF CIDSet bit order (bit 7 of byte 0 is CID 0):
//   - Req: every non-zero CID that maps to a glyph in the program (must be set in CIDSet);
//   - Allowed: every CID that may validly be set in CIDSet (includes CID 0 and, for a
//     CIDFontType2 with a CIDToGIDMap stream, CIDs within the map that point to GID 0).
func (info *FontProgramInfo) ProgramCIDBitset(cidSubtype string) (*CIDBitset, string) {
	if info.ProgramState != Present || info.prog == nil {
		return nil, cmp.Or(info.ProgramWhy, WhyProgramUnreadable)
	}
	key := programCIDKey{
		subtype: cidSubtype,
		mapKind: info.CIDToGIDMapKind,
		mapRef:  info.cidToGIDMapRef,
	}
	canCache := cidSubtype != "CIDFontType2" || info.CIDToGIDMapKind == "identity" || info.cidToGIDMapRef.Object != 0
	if canCache {
		info.prog.cidBitsetsMu.Lock()
		if cached, ok := info.prog.cidBitsets[key]; ok {
			info.prog.cidBitsetsMu.Unlock()
			return cached.bits, cached.why
		}
		info.prog.cidBitsetsMu.Unlock()
	}
	bits, why := info.computeProgramCIDBitset(cidSubtype)
	if canCache {
		info.prog.cidBitsetsMu.Lock()
		if info.prog.cidBitsets == nil {
			info.prog.cidBitsets = map[programCIDKey]*cachedProgramCIDs{}
		}
		info.prog.cidBitsets[key] = &cachedProgramCIDs{bits: bits, why: why}
		info.prog.cidBitsetsMu.Unlock()
	}
	return bits, why
}

func (info *FontProgramInfo) computeProgramCIDBitset(cidSubtype string) (*CIDBitset, string) {
	switch cidSubtype {
	case "CIDFontType0":
		if info.CFF == nil {
			return nil, WhyProgramUnreadable
		}
		bits := &CIDBitset{}
		if info.CFF.IsCID() {
			cids, err := info.CFF.CIDs()
			if err != nil {
				return nil, fontprogReason(err, WhyProgramMalformed)
			}
			bits.setAllowed(0)
			for _, c := range cids {
				bits.setAllowed(c)
				if c != 0 {
					bits.setReq(c)
				}
			}
			return bits, ""
		}
		count := info.CFF.GlyphCount()
		if count > 65536 {
			return nil, WhyProgramMalformed
		}
		if count > 0 {
			bits.setAllowed(0)
		}
		for cid := 1; cid < count; cid++ {
			bits.setReq(uint16(cid))
			bits.setAllowed(uint16(cid))
		}
		return bits, ""
	case "CIDFontType2":
		if info.SFNT == nil {
			return nil, WhyProgramUnreadable
		}
		count, err := info.SFNT.GlyphCount()
		if err != nil {
			return nil, fontprogReason(err, WhyProgramMalformed)
		}
		bits := &CIDBitset{}
		switch info.CIDToGIDMapKind {
		case "identity":
			limit := min(count, 65536)
			if limit > 0 {
				bits.setAllowed(0)
			}
			for cid := 1; cid < limit; cid++ {
				bits.setReq(uint16(cid))
				bits.setAllowed(uint16(cid))
			}
			return bits, ""
		case "stream":
			if count > 0 {
				bits.setAllowed(0)
			}
			n := min(len(info.CIDToGIDMapBytes)/2, 65536)
			for cid := 1; cid < n; cid++ {
				gid := int(binary.BigEndian.Uint16(info.CIDToGIDMapBytes[2*cid:]))
				if gid < count {
					bits.setAllowed(uint16(cid))
					if gid > 0 {
						bits.setReq(uint16(cid))
					}
				}
			}
			return bits, ""
		default:
			return nil, cmp.Or(info.CIDToGIDMapWhy, WhyCIDToGIDMapInvalid)
		}
	}
	return nil, WhyNoType
}

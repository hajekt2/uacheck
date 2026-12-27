package contrast

import (
	"math"
	"slices"
	"strings"

	"ua1.dev/uacheck/internal/pdf"
)

type fontKey struct {
	holder *contentHolder
	name   string
}

type fontFacts struct {
	cid           bool
	type3         bool
	advances      map[uint32]float64
	defaultWidth  float64
	missingWidth  float64
	ascent        float64
	descent       float64
	metricsKnown  bool
	bold          bool
	source        [256]int32
	sourceKnown   bool
	sourceGap     string
	widthsPresent bool
	widthsCount   int
}

func (f *fontFacts) codeAdvance(code uint32) float64 {
	if f == nil {
		return 0
	}
	if value, ok := f.advances[code]; ok {
		return value
	}
	if f.cid {
		return f.defaultWidth
	}
	return f.missingWidth
}

func (f *fontFacts) advanceKnown(code uint32) bool {
	if f == nil || !f.widthsPresent {
		return true
	}
	return int(code) < f.widthsCount
}

func (f *fontFacts) alternativeText(code pdf.TextCode) (string, bool) {
	if f == nil || f.cid || f.type3 || !f.sourceKnown || f.sourceGap != "" {
		return "", false
	}
	value := codeValue(code.Bytes)
	if value >= 256 || f.source[value] < 0 {
		return "\uFFFD", true
	}
	return string(rune(f.source[value])), true
}

func codeValue(data []byte) int {
	value := 0
	for _, b := range data {
		value = value<<8 | int(b)
	}
	return value
}

func (w *walker) font(holder *contentHolder, name string) (*fontFacts, string) {
	if name == "" {
		return nil, "font"
	}
	key := fontKey{holder: holder, name: name}
	if facts, ok := w.fonts[key]; ok {
		return facts, ""
	}
	raw, value, found, err := w.rawResource(holder, "Font", name)
	if err != nil || !found || value.Kind != "dictionary" {
		return nil, "font"
	}
	facts, gap := w.readFont(value)
	if gap != "" {
		return nil, gap
	}
	w.readFontSource(facts, raw)
	w.fonts[key] = facts
	return facts, ""
}

func fontSourcesFrom(fonts *pdf.FontFacts) map[pdf.Ref]*pdf.FontResource {
	sources := map[pdf.Ref]*pdf.FontResource{}
	if fonts == nil {
		return sources
	}
	for i := range fonts.Resources {
		resource := &fonts.Resources[i]
		if len(resource.Slot.References) == 0 {
			continue
		}
		sources[resource.Slot.References[0].Ref] = resource
	}
	return sources
}

func (w *walker) readFontSource(facts *fontFacts, raw pdf.SyntaxValue) {
	if raw.Kind != "reference" || raw.Ref == nil || w.sources == nil {
		return
	}
	resource, ok := w.sources[*raw.Ref]
	if !ok || resource == nil {
		return
	}
	if gap := fontSourceGap(resource); gap != "" {
		facts.sourceGap = gap
		return
	}
	table, _ := alternativeEncodingTable(*resource)
	facts.source, facts.sourceKnown = table, true
}

func hasGlyphNameDifferences(res pdf.FontResource) bool {
	slot := res.Encoding.Slot
	if slot.State != "present" || slot.Value == nil || slot.Value.Kind != "dictionary" {
		return false
	}
	return res.Encoding.Differences.State == "present"
}

func alternativeEncodingTable(res pdf.FontResource) ([256]int32, bool) {
	slot := res.Encoding.Slot
	if slot.State != "present" || slot.Value == nil {
		return [256]int32{}, false
	}
	name := ""
	switch slot.Value.Kind {
	case "name":
		name = string(slot.Value.Name)
	case "dictionary":
		base := res.Encoding.BaseEncoding
		if base.State != "present" || base.Value == nil || base.Value.Kind != "name" {
			return [256]int32{}, false
		}
		name = string(base.Value.Name)
	default:
		return [256]int32{}, false
	}
	return encodingTableByName(name)
}

func fontSourceGap(resource *pdf.FontResource) string {
	switch resource.ToUnicode.State {
	case "parsed", "absent", "null":
	default:
		return "unparsed-tounicode-entry"
	}
	if hasGlyphNameDifferences(*resource) {
		return "simple-font-glyph-table"
	}
	if _, read := alternativeEncodingTable(*resource); !read {
		return "simple-font-source"
	}
	return ""
}

func fontSourceDecides(resource *pdf.FontResource) bool {
	return fontSourceGap(resource) == ""
}

func contentLimitReached(content *pdf.ContentFacts) bool {
	return slices.ContainsFunc(content.Diagnostics, func(d pdf.ContentDiagnostic) bool {
		return strings.HasSuffix(d.Code, "_limit")
	})
}

func simpleSourceUsed(content *pdf.ContentFacts) bool {
	if content == nil || content.Fonts == nil {
		return false
	}
	decodeReads := map[int]bool{}
	for _, context := range content.Contexts {
		for _, span := range context.Text {
			if span.Font.State != "present" || span.Font.Resource == nil {
				continue
			}
			for _, codes := range span.Strings {
				for _, code := range codes.Codes {
					if code.Unicode == nil {
						decodeReads[*span.Font.Resource] = true
					}
				}
			}
		}
	}
	for index := range content.Fonts.Resources {
		if !decodeReads[index] {
			continue
		}
		if fontSourceDecides(&content.Fonts.Resources[index]) {
			return true
		}
	}
	return false
}

var fontProgramKeys = []string{"FontFile", "FontFile2", "FontFile3"}

func (w *walker) hasFontProgram(descriptor pdf.SyntaxValue) bool {
	for _, key := range fontProgramKeys {
		if _, present, err := w.r.entry(descriptor, key, "font-program"); err == nil && present {
			return true
		}
	}
	return false
}

func (w *walker) readFont(font pdf.SyntaxValue) (*fontFacts, string) {
	facts := &fontFacts{advances: map[uint32]float64{}}
	subtype, present, err := w.r.entry(font, "Subtype", "font-subtype")
	if err != nil {
		return nil, "font-subtype"
	}
	if !present || subtype.Kind != "name" {
		return nil, "font-subtype"
	}
	bold, err := w.bold(font, subtype.Name)
	if err != nil {
		return nil, "font-bold"
	}
	facts.bold = bold
	facts.type3 = subtype.Name == "Type3"
	descriptor, gap := w.fontDescriptor(font, subtype.Name)
	if gap != "" {
		if builtin, ok := w.standardFont(font, subtype.Name); ok {
			facts.ascent, facts.descent = builtin.top, builtin.bottom
			facts.metricsKnown = true
			if gap := w.builtinWidths(font, builtin, facts); gap != "" {
				return nil, gap
			}
			return facts, ""
		}
		return nil, gap
	}
	if descriptor != nil {
		ascent, ok := w.numberEntry(*descriptor, "Ascent")
		if !ok {
			return nil, "font-ascent"
		}
		descent, ok := w.numberEntry(*descriptor, "Descent")
		if !ok {
			return nil, "font-descent"
		}
		facts.ascent, facts.descent = ascent/1000, descent/1000
		// ISO 32000-1 Table 122 defines Descent as negative, below the baseline.
		// Some embedded font descriptors record the magnitude as a positive number;
		// when a font program is embedded, normalize positive Descent to negative
		// so the glyph box includes the descender region below the baseline.
		if facts.descent > 0 && w.hasFontProgram(*descriptor) {
			facts.descent = -facts.descent
		}
		if math.Abs(facts.ascent) < 1e-7 || math.Abs(facts.descent) < 1e-7 {
			return nil, "font-box"
		}
		facts.metricsKnown = true
		facts.missingWidth = w.missingWidth(*descriptor)
	}
	if subtype.Name == "Type0" {
		facts.cid = true
		encoding, present, err := w.r.entry(font, "Encoding", "font-encoding")
		if err != nil || !present || (encoding.Kind != "name" && encoding.Kind != "stream") {
			return nil, "font-encoding-missing"
		}
		if encoding.Kind == "stream" {
			return nil, "font-cmap"
		}
		if encoding.Name == "Identity-V" {
			return nil, "vertical-writing"
		}
		if encoding.Name != "Identity-H" {
			return nil, "font-cmap"
		}
		descendant, gap := w.descendantFont(font)
		if gap != "" {
			return nil, gap
		}
		facts.defaultWidth = 1000
		if dw, ok := w.numberEntry(descendant, "DW"); ok {
			facts.defaultWidth = dw
		}
		facts.defaultWidth /= 1000
		if gap := w.wideWidths(descendant, facts.advances); gap != "" {
			return nil, gap
		}
		return facts, ""
	}
	first, ok := w.numberEntry(font, "FirstChar")
	if !ok {
		return nil, "font-widths"
	}
	widths, present, err := w.r.entry(font, "Widths", "font-widths")
	if err != nil || !present || widths.Kind != "array" {
		return nil, "font-widths"
	}
	for i, element := range widths.Array {
		if !isSyntaxNumber(element) {
			return nil, "font-widths"
		}
		facts.advances[uint32(int(first)+i)] = syntaxNumber(element) / 1000
	}
	return facts, ""
}

func (w *walker) builtinWidths(font pdf.SyntaxValue, builtin standardFont, facts *fontFacts) string {
	widths, present, err := w.r.entry(font, "Widths", "font-widths")
	if err != nil {
		return "font-widths"
	}
	if !present {
		for code, thousandths := range builtin.advances {
			facts.advances[uint32(code)] = float64(thousandths) / 1000
		}
		return ""
	}
	if widths.Kind != "array" {
		return "font-widths"
	}
	facts.widthsPresent = true
	facts.widthsCount = len(widths.Array)
	for i, element := range widths.Array {
		if i >= builtinCodeCount {
			break
		}
		if !isSyntaxNumber(element) {
			return "font-widths"
		}
		facts.advances[uint32(i)] = syntaxNumber(element) / 1000
	}
	if facts.widthsCount > builtinCodeCount {
		facts.widthsCount = builtinCodeCount
	}
	return ""
}

func (w *walker) descendantFont(font pdf.SyntaxValue) (pdf.SyntaxValue, string) {
	descendants, present, err := w.r.entry(font, "DescendantFonts", "descendant-fonts")
	if err != nil || !present || descendants.Kind != "array" || len(descendants.Array) == 0 {
		return pdf.SyntaxValue{}, "descendant-fonts"
	}
	descendant, err := w.r.value(descendants.Array[0])
	if err != nil || descendant.Kind != "dictionary" {
		return pdf.SyntaxValue{}, "descendant-fonts"
	}
	return descendant, ""
}

func (w *walker) fontDescriptor(font pdf.SyntaxValue, subtype string) (*pdf.SyntaxValue, string) {
	target := font
	if subtype == "Type0" {
		descendant, gap := w.descendantFont(font)
		if gap != "" {
			return nil, gap
		}
		target = descendant
	}
	descriptor, present, err := w.r.entry(target, "FontDescriptor", "font-descriptor")
	if err != nil {
		return nil, "font-descriptor"
	}
	if !present || descriptor.Kind != "dictionary" {
		return nil, "font-descriptor"
	}
	return &descriptor, ""
}

func (w *walker) numberEntry(dict pdf.SyntaxValue, key string) (float64, bool) {
	value, present, err := w.r.entry(dict, key, "number")
	if err != nil || !present || !isSyntaxNumber(value) {
		return 0, false
	}
	return syntaxNumber(value), true
}

func (w *walker) missingWidth(descriptor pdf.SyntaxValue) float64 {
	value, present, err := w.r.entry(descriptor, "MissingWidth", "missing-width")
	if err != nil || !present || !isSyntaxNumber(value) {
		return 0
	}
	return syntaxNumber(value) / 1000
}

const (
	lastCID       = 65_535
	maxWideWidths = 4 * (lastCID + 1)
)

func (w *walker) wideWidths(descendant pdf.SyntaxValue, advances map[uint32]float64) string {
	value, present, err := w.r.entry(descendant, "W", "font-widths")
	if err != nil {
		return "font-widths"
	}
	if !present {
		return ""
	}
	if value.Kind != "array" {
		return "font-widths"
	}
	set := func(code float64, advance float64) {
		if code >= 0 && code <= lastCID {
			advances[uint32(code)] = advance
		}
	}
	written := 0.0
	for i := 0; i < len(value.Array); {
		if i+1 >= len(value.Array) || !isSyntaxNumber(value.Array[i]) {
			return "font-widths"
		}
		first := math.Trunc(syntaxNumber(value.Array[i]))
		next := value.Array[i+1]
		if next.Kind == "array" {
			for j, element := range next.Array {
				if !isSyntaxNumber(element) {
					return "font-widths"
				}
				set(first+float64(j), syntaxNumber(element)/1000)
			}
			i += 2
			continue
		}
		if i+2 >= len(value.Array) || !isSyntaxNumber(next) || !isSyntaxNumber(value.Array[i+2]) {
			return "font-widths"
		}
		first, last := max(first, 0), min(math.Trunc(syntaxNumber(next)), lastCID)
		if written += max(last-first+1, 0); written > maxWideWidths {
			return "font-widths"
		}
		advance := syntaxNumber(value.Array[i+2]) / 1000
		for code := first; code <= last; code++ {
			set(code, advance)
		}
		i += 3
	}
	return ""
}

func (w *walker) bold(font pdf.SyntaxValue, subtype string) (bool, error) {
	switch subtype {
	case "TrueType", "Type3", "Type1":
		descriptor, ok, err := w.dictEntry(font, "FontDescriptor")
		if err != nil {
			return false, err
		}
		if !ok {
			return w.nameTest(font)
		}
		return w.descriptorTest(descriptor)
	case "Type0":
		descendant, gap := w.descendantFont(font)
		if gap != "" {
			return false, nil
		}
		descriptor, ok, err := w.dictEntry(descendant, "FontDescriptor")
		if err != nil {
			return false, err
		}
		if !ok {
			return false, nil
		}
		return w.descriptorTest(descriptor)
	}
	return false, nil
}

func (w *walker) dictEntry(dict pdf.SyntaxValue, key string) (pdf.SyntaxValue, bool, error) {
	value, present, err := w.r.entry(dict, key, key)
	if err != nil || !present || value.Kind != "dictionary" {
		return pdf.SyntaxValue{}, false, err
	}
	return value, true, nil
}

func (w *walker) descriptorTest(descriptor pdf.SyntaxValue) (bool, error) {
	weight, present, err := w.r.entry(descriptor, "FontWeight", "font-weight")
	if err != nil {
		return false, err
	}
	if present && isSyntaxNumber(weight) {
		value := syntaxNumber(weight)
		if math.IsNaN(value) {
			return false, nil
		}
		return value >= 700, nil
	}
	name, present, err := w.r.entry(descriptor, "FontName", "font-name")
	if err != nil {
		return false, err
	}
	if present && name.Kind == "name" {
		return boldName(name.Name), nil
	}
	return false, nil
}

func (w *walker) nameTest(font pdf.SyntaxValue) (bool, error) {
	name, present, err := w.r.entry(font, "BaseFont", "base-font")
	if err != nil {
		return false, err
	}
	if !present || name.Kind != "name" {
		return false, nil
	}
	return boldName(name.Name), nil
}

func boldName(name string) bool {
	text := strings.ToUpper(name)
	if first := strings.Index(text, "+"); first >= 0 {
		rest := text[first+1:]
		if second := strings.Index(rest, "+"); second >= 0 {
			rest = rest[:second]
		}
		text = rest
	}
	return strings.Contains(text, "BOLD") || strings.Contains(text, "HEAVY")
}

// Colour space resolution and conversion.

type colourSpaceKind string

const (
	spaceDeviceGray colourSpaceKind = "DeviceGray"
	spaceDeviceRGB  colourSpaceKind = "DeviceRGB"
	spaceDeviceCMYK colourSpaceKind = "DeviceCMYK"
	spacePattern    colourSpaceKind = "Pattern"
	spaceCalGray    colourSpaceKind = "CalGray"
	spaceCalRGB     colourSpaceKind = "CalRGB"
	spaceICCBased   colourSpaceKind = "ICCBased"
	spaceIndexed    colourSpaceKind = "Indexed"
)

type colourSpace struct {
	kind       colourSpaceKind
	components int
	low, high  []float64
	alternate  *colourSpace
	base       *colourSpace
	lookup     []byte
	gamma      [3]float64 // the first one for CalGray
	toLinear   matrix3    // from CalRGB after gamma to linear sRGB
}

func deviceColourSpace(name string) (*colourSpace, bool) {
	switch name {
	case "DeviceGray":
		return &colourSpace{kind: spaceDeviceGray, components: 1}, true
	case "DeviceRGB":
		return &colourSpace{kind: spaceDeviceRGB, components: 3}, true
	case "DeviceCMYK":
		return &colourSpace{kind: spaceDeviceCMYK, components: 4}, true
	case "Pattern":
		return &colourSpace{kind: spacePattern, components: 1}, true
	}
	return nil, false
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func narrowSingle(v float64) float64 {
	return float64(float32(v))
}

var cmykCorners = [8][3]float64{
	{1.0, 1.0, 1.0},       // 000
	{0.9961, 1.0, 0.0},    // 001
	{0.9137, 0.0, 0.5412}, // 010
	{0.9882, 0.0, 0.0667}, // 011
	{0.0, 0.6196, 0.7804}, // 100
	{0.0, 0.5176, 0.2118}, // 101
	{0.0, 0.0, 0.4863},    // 110
	{0.0, 0.0, 0.0},       // 111
}

func (s *colourSpace) convert(components []float64) ([3]float64, bool) {
	var out [3]float64
	if s == nil {
		return out, false
	}
	switch s.kind {
	case spaceDeviceGray:
		if len(components) < 1 {
			return out, false
		}
		g := clamp01(components[0])
		return [3]float64{g, g, g}, true
	case spaceDeviceRGB:
		if len(components) < 3 {
			return out, false
		}
		return [3]float64{clamp01(components[0]), clamp01(components[1]), clamp01(components[2])}, true
	case spaceDeviceCMYK:
		if len(components) < 4 {
			return out, false
		}
		k := clamp01(components[3])
		c, m, y := clamp01(components[0])+k, clamp01(components[1])+k, clamp01(components[2])+k
		c, m, y = math.Min(c, 1), math.Min(m, 1), math.Min(y, 1)
		for i := 0; i < 8; i++ {
			wc, wm, wy := 1.0, 1.0, 1.0
			if i&4 != 0 {
				wc = c
			} else {
				wc = 1 - c
			}
			if i&2 != 0 {
				wm = m
			} else {
				wm = 1 - m
			}
			if i&1 != 0 {
				wy = y
			} else {
				wy = 1 - y
			}
			weight := wc * wm * wy
			for channel := 0; channel < 3; channel++ {
				out[channel] += weight * cmykCorners[i][channel]
			}
		}
		for channel := 0; channel < 3; channel++ {
			out[channel] = narrowSingle(out[channel])
		}
		return out, true
	case spacePattern:
		return [3]float64{}, true
	case spaceCalGray:
		if len(components) < 1 {
			return out, false
		}
		// The colour is the white point times A^Gamma (ISO 32000-1, 8.6.5.2), so it is
		// a gray of that luminance under any light.
		v := encodeChannel(math.Pow(clamp01(components[0]), s.gamma[0]))
		return [3]float64{v, v, v}, true
	case spaceCalRGB:
		if len(components) < 3 {
			return out, false
		}
		// ISO 32000-1, 8.6.5.3.
		linear := s.toLinear.apply([3]float64{
			math.Pow(clamp01(components[0]), s.gamma[0]),
			math.Pow(clamp01(components[1]), s.gamma[1]),
			math.Pow(clamp01(components[2]), s.gamma[2]),
		})
		for i, channel := range linear {
			out[i] = encodeChannel(channel)
		}
		return out, true
	case spaceICCBased:
		if len(components) != s.components {
			return out, false
		}
		normalised := make([]float64, len(components))
		for i, component := range components {
			low, high := 0.0, 1.0
			if i < len(s.low) {
				low = s.low[i]
			}
			if i < len(s.high) {
				high = s.high[i]
			}
			normalised[i] = (component - low) / (high - low)
		}
		if s.alternate != nil {
			return s.alternate.convert(normalised)
		}
		switch len(normalised) - 1 {
		case 0:
			return (&colourSpace{kind: spaceDeviceGray}).convert(normalised)
		case 2:
			return (&colourSpace{kind: spaceDeviceRGB}).convert(normalised)
		case 3:
			return (&colourSpace{kind: spaceDeviceCMYK}).convert(normalised)
		}
		return out, false
	case spaceIndexed:
		if len(components) < 1 || s.base == nil || !isFinite(components[0]) || components[0] < 0 {
			return out, false
		}
		n := s.base.components
		if n <= 0 || components[0] >= float64(len(s.lookup)/n) {
			return out, false
		}
		index := int(components[0])
		if index < 0 || index >= len(s.lookup)/n {
			return out, false
		}
		baseComponents := make([]float64, n)
		for i := 0; i < n; i++ {
			baseComponents[i] = float64(s.lookup[index*n+i]) / 255.0
		}
		return s.base.convert(baseComponents)
	}
	return out, false
}

func refuseChannel(colour [3]float64) bool {
	for _, channel := range colour {
		if math.IsNaN(channel) || math.IsInf(channel, 0) || channel < 0 || channel > 1 {
			return true
		}
	}
	return false
}

func (w *walker) resolveColourSpaceName(holder *contentHolder, name string) (*colourSpace, string) {
	if space, ok := deviceColourSpace(name); ok {
		return space, ""
	}
	_, value, found, err := w.rawResource(holder, "ColorSpace", name)
	if err != nil || !found {
		return nil, "colour-space"
	}
	return w.resolveSpace(holder, value)
}

func (w *walker) resolveSpace(holder *contentHolder, value pdf.SyntaxValue) (*colourSpace, string) {
	switch value.Kind {
	case "name":
		if space, ok := deviceColourSpace(value.Name); ok {
			return space, ""
		}
		_, alias, found, err := w.rawResource(holder, "ColorSpace", value.Name)
		if err != nil || !found {
			return nil, "colour-space"
		}
		return w.resolveSpace(holder, alias)
	case "stream":
		return w.iccSpace(holder, value)
	case "array":
		if len(value.Array) == 0 || value.Array[0].Kind != "name" {
			return nil, "colour-space"
		}
		switch value.Array[0].Name {
		case "ICCBased":
			if len(value.Array) != 2 {
				return nil, "colour-space"
			}
			stream, err := w.r.value(value.Array[1])
			if err != nil || stream.Kind != "stream" {
				return nil, "colour-space"
			}
			return w.iccSpace(holder, stream)
		case "Indexed":
			return w.indexedSpace(holder, value)
		case "CalGray":
			return w.calGraySpace(value)
		case "CalRGB":
			return w.calRGBSpace(value)
		case "Lab", "Separation", "DeviceN":
			return nil, "colour-space"
		case "Pattern":
			space, _ := deviceColourSpace("Pattern")
			return space, ""
		}
	}
	return nil, "colour-space"
}

func (w *walker) iccSpace(holder *contentHolder, stream pdf.SyntaxValue) (*colourSpace, string) {
	n, ok := w.numberEntry(stream, "N")
	if !ok || n != 1 && n != 3 && n != 4 {
		return nil, "colour-space"
	}
	space := &colourSpace{kind: spaceICCBased, components: int(n)}
	space.low = make([]float64, int(n))
	space.high = make([]float64, int(n))
	for i := range space.low {
		space.low[i], space.high[i] = 0, 1
	}
	if value, present, err := w.r.entry(stream, "Range", "icc-range"); err == nil && present {
		if value.Kind != "array" || len(value.Array) != 2*int(n) {
			return nil, "colour-space"
		}
		for i := 0; i < int(n); i++ {
			if !isSyntaxNumber(value.Array[2*i]) || !isSyntaxNumber(value.Array[2*i+1]) {
				return nil, "colour-space"
			}
			space.low[i], space.high[i] = syntaxNumber(value.Array[2*i]), syntaxNumber(value.Array[2*i+1])
		}
	} else if err != nil {
		return nil, "colour-space"
	}
	if value, present, err := w.r.entry(stream, "Alternate", "icc-alternate"); err == nil && present {
		alternate, gap := w.resolveSpace(holder, value)
		if gap != "" {
			return nil, gap
		}
		space.alternate = alternate
	} else if err != nil {
		return nil, "colour-space"
	}
	return space, ""
}

func (w *walker) indexedSpace(holder *contentHolder, value pdf.SyntaxValue) (*colourSpace, string) {
	if len(value.Array) != 4 {
		return nil, "colour-space"
	}
	base, gap := w.resolveSpace(holder, value.Array[1])
	if gap != "" {
		return nil, gap
	}
	hival, err := w.r.value(value.Array[2])
	if err != nil || !isSyntaxNumber(hival) {
		return nil, "colour-space"
	}
	lookup, err := w.lookupBytes(value.Array[3])
	if err != nil {
		return nil, "colour-space"
	}
	return &colourSpace{kind: spaceIndexed, components: 1, base: base, lookup: lookup}, ""
}

func (w *walker) lookupBytes(value pdf.SyntaxValue) ([]byte, error) {
	if value.Kind == "string" {
		return value.Bytes, nil
	}
	if value.Kind == "reference" || value.Kind == "stream" {
		return w.r.streamData(value, "indexed-lookup")
	}
	return nil, readGap("indexed-lookup")
}

func (w *walker) calGraySpace(value pdf.SyntaxValue) (*colourSpace, string) {
	dict, _, ok := w.calDictionary(value)
	if !ok {
		return nil, "colour-space"
	}
	gamma, ok := w.calNumbers(dict, "Gamma", []float64{1})
	if !ok || gamma[0] <= 0 {
		return nil, "colour-space"
	}
	return &colourSpace{kind: spaceCalGray, components: 1, gamma: [3]float64{gamma[0]}}, ""
}

func (w *walker) calRGBSpace(value pdf.SyntaxValue) (*colourSpace, string) {
	dict, whitePoint, ok := w.calDictionary(value)
	if !ok {
		return nil, "colour-space"
	}
	gamma, ok := w.calNumbers(dict, "Gamma", []float64{1, 1, 1})
	if !ok || slices.Min(gamma) <= 0 {
		return nil, "colour-space"
	}
	matrix, ok := w.calNumbers(dict, "Matrix", []float64{1, 0, 0, 0, 1, 0, 0, 0, 1})
	if !ok {
		return nil, "colour-space"
	}
	adaptation, ok := adaptationToD65(whitePoint)
	if !ok {
		return nil, "colour-space"
	}
	space := &colourSpace{kind: spaceCalRGB, components: 3, gamma: [3]float64(gamma)}
	// Matrix has the X, Y and Z of one component after the other.
	toXYZ := matrix3{
		{matrix[0], matrix[3], matrix[6]},
		{matrix[1], matrix[4], matrix[7]},
		{matrix[2], matrix[5], matrix[8]},
	}
	space.toLinear = xyzToLinear.times(adaptation).times(toXYZ)
	return space, ""
}

// calDictionary returns the dictionary of a CalGray or CalRGB space and its white
// point. WhitePoint is required: X and Z are positive, and Y is 1. BlackPoint is
// optional and not negative (ISO 32000-1, Tables 63 and 64). It only guides how colours
// are fitted to a device, which the standard leaves open, so one that is not zero leaves
// the colour open too.
func (w *walker) calDictionary(value pdf.SyntaxValue) (dict pdf.SyntaxValue, whitePoint [3]float64, ok bool) {
	if len(value.Array) != 2 {
		return dict, whitePoint, false
	}
	dict, err := w.r.value(value.Array[1])
	if err != nil || dict.Kind != "dictionary" {
		return dict, whitePoint, false
	}
	white, ok := w.calNumbers(dict, "WhitePoint", []float64{0, 0, 0})
	if !ok || white[0] <= 0 || white[1] != 1 || white[2] <= 0 {
		return dict, whitePoint, false
	}
	black, ok := w.calNumbers(dict, "BlackPoint", []float64{0, 0, 0})
	if !ok || black[0] != 0 || black[1] != 0 || black[2] != 0 {
		return dict, whitePoint, false
	}
	return dict, [3]float64(white), true
}

// calNumbers reads as many numbers as absent has: one on its own, more in an array. A
// null entry is as good as none (ISO 32000-1, 7.3.7). Any other value is no answer.
func (w *walker) calNumbers(dict pdf.SyntaxValue, key string, absent []float64) ([]float64, bool) {
	raw, present := dict.Dict[key]
	if !present {
		return absent, true
	}
	value, err := w.r.value(raw)
	if err != nil {
		return nil, false
	}
	if value.Kind == "null" {
		return absent, true
	}
	members := []pdf.SyntaxValue{value}
	if len(absent) > 1 {
		if value.Kind != "array" || len(value.Array) != len(absent) {
			return nil, false
		}
		members = value.Array
	}
	numbers := make([]float64, len(members))
	for i, member := range members {
		number, err := w.r.value(member)
		if err != nil || !isSyntaxNumber(number) || !isFinite(syntaxNumber(number)) {
			return nil, false
		}
		numbers[i] = syntaxNumber(number)
	}
	return numbers, true
}

type matrix3 [3][3]float64

func (m matrix3) apply(v [3]float64) [3]float64 {
	var out [3]float64
	for i, row := range m {
		out[i] = float64(row[0]*v[0]) + float64(row[1]*v[1]) + float64(row[2]*v[2])
	}
	return out
}

func (m matrix3) times(n matrix3) matrix3 {
	var out matrix3
	for column := range 3 {
		v := m.apply([3]float64{n[0][column], n[1][column], n[2][column]})
		for row := range 3 {
			out[row][column] = v[row]
		}
	}
	return out
}

var (
	// whiteD65 is the white point of sRGB, and xyzToLinear leads from there to its
	// channels before their transfer function (IEC 61966-2-1).
	whiteD65    = [3]float64{0.95047, 1, 1.08883}
	xyzToLinear = matrix3{
		{3.2404542, -1.5371385, -0.4985314},
		{-0.9692660, 1.8760108, 0.0415560},
		{0.0556434, -0.2040259, 1.0572252},
	}
	// toCones is the Bradford matrix, with which ICC profiles adapt colours from one
	// white point to another.
	toCones = matrix3{
		{0.8951, 0.2664, -0.1614},
		{-0.7502, 1.7135, 0.0367},
		{0.0389, -0.0685, 1.0296},
	}
	fromCones = matrix3{
		{0.9869929, -0.1470543, 0.1599627},
		{0.4323053, 0.5183603, 0.0492912},
		{-0.0085287, 0.0400428, 0.9684867},
	}
)

// adaptationToD65 returns the matrix that takes colours seen under whitePoint to those
// that look the same under D65. There is none for a point that no light can have.
func adaptationToD65(whitePoint [3]float64) (matrix3, bool) {
	from, to := toCones.apply(whitePoint), toCones.apply(whiteD65)
	var scale matrix3
	for i := range 3 {
		if from[i] <= 0 {
			return matrix3{}, false
		}
		scale[i][i] = to[i] / from[i]
	}
	return fromCones.times(scale).times(toCones), true
}

// gamutTolerance is how far a linear channel can lie outside sRGB for no other reason
// than that producers round the numbers of a colour space.
const gamutTolerance = 0.005

// encodeChannel is the inverse of linearChannel. A channel outside sRGB stays outside,
// so refuseChannel sees it.
func encodeChannel(linear float64) float64 {
	if linear >= -gamutTolerance && linear <= 1+gamutTolerance {
		linear = clamp01(linear)
	}
	if linear > linearSwitch/linearSlope {
		return linearScale*math.Pow(linear, 1/linearExponent) - linearOffset
	}
	return linear * linearSlope
}

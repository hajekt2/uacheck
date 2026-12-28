package contrast

import (
	"slices"

	"ua1.dev/uacheck/internal/pdf"
)

// Scanned documents often place recognised text behind a full-page image.
// Nobody sees that text, so an opaque, unclipped, unrotated image covering the
// visible page hides every text run drawn before it.

// pageMarginPoints is how much of the visible page, in points, an image or clip
// may miss at each edge when UserUnit is 1.
const pageMarginPoints = 0.5

var opaqueFilters = []string{
	"ASCIIHexDecode", "ASCII85Decode", "LZWDecode", "FlateDecode", "RunLengthDecode",
	"CCITTFaxDecode", "JBIG2Decode", "DCTDecode", "JPXDecode",
}

func (w *walker) hidesPage(image pdf.SyntaxValue, state textState, marked []markedSlot) bool {
	optional := slices.ContainsFunc(marked, func(slot markedSlot) bool { return slot.optional })
	m := state.ctm
	if state.seeThrough || optional || m[1] != 0 || m[2] != 0 {
		return false
	}
	area, ok := boundingRect(transformedCorners([4][2]float64{{0, 0}, {1, 0}, {1, 1}, {0, 1}}, m))
	if !ok || !w.coversPage(*area) {
		return false
	}
	for _, key := range []string{"SMask", "Mask", "SMaskInData", "OC", "Alternates"} {
		if _, present := image.Dict[key]; present {
			return false
		}
	}
	if mask, present, err := w.r.entry(image, "ImageMask", "image-mask"); err != nil || present && (mask.Kind != "boolean" || mask.Boolean) {
		return false
	}
	filters, present, err := w.r.entry(image, "Filter", "image-filter")
	if err != nil {
		return false
	}
	jpeg2000 := false
	if present {
		names := filters.Array
		if filters.Kind == "name" {
			names = []pdf.SyntaxValue{filters}
		}
		for _, name := range names {
			if !slices.Contains(opaqueFilters, name.Name) {
				return false
			}
			jpeg2000 = jpeg2000 || name.Name == "JPXDecode"
		}
	}
	space, present, err := w.r.entry(image, "ColorSpace", "image-colour-space")
	if err != nil || present && !w.paintsOver(space) || !present && !jpeg2000 {
		return false
	}
	width, _, werr := w.r.entry(image, "Width", "image-width")
	height, _, herr := w.r.entry(image, "Height", "image-height")
	return werr == nil && herr == nil && syntaxNumber(width) > 0 && syntaxNumber(height) > 0 &&
		!oversizedImage(syntaxNumber(width), syntaxNumber(height), pageDiagonal(w.page))
}

func (w *walker) coversPage(area rect) bool {
	return area.left-w.page.left <= w.margin && area.top-w.page.top <= w.margin &&
		w.page.right-area.right <= w.margin && w.page.bottom-area.bottom <= w.margin
}

func (r *pageReader) readPageMargin(page pdf.SyntaxValue) float64 {
	unit, present, err := r.entry(page, "UserUnit", "user-unit")
	if err != nil || present && (!isSyntaxNumber(unit) || syntaxNumber(unit) != 1) {
		return 0
	}
	return pageMarginPoints
}

type pathState struct {
	parts     int
	rectangle *rect
}

func (p *pathState) add(operator string, operands []pdf.ContentValue, m matrix) {
	p.parts++
	p.rectangle = nil
	if operator != "re" || p.parts > 1 || len(operands) != 4 || m[1] != 0 || m[2] != 0 {
		return
	}
	x, y, width, height := operands[0].Number(), operands[1].Number(), operands[2].Number(), operands[3].Number()
	p.rectangle, _ = boundingRect(transformedCorners([4][2]float64{{x, y}, {x + width, y}, {x + width, y + height}, {x, y + height}}, m))
}

func (w *walker) clipsPage(path pathState) bool {
	return path.rectangle == nil || !w.coversPage(*path.rectangle)
}

func (w *walker) paintsOver(space pdf.SyntaxValue) bool {
	if space.Kind == "name" {
		return slices.Contains([]string{"DeviceGray", "DeviceRGB", "DeviceCMYK"}, space.Name)
	}
	if space.Kind != "array" || len(space.Array) == 0 {
		return false
	}
	family, err := w.r.value(space.Array[0])
	if err != nil {
		return false
	}
	if len(space.Array) == 1 {
		return family.Kind == "name" && w.paintsOver(family)
	}
	second, err := w.r.value(space.Array[1])
	if err != nil {
		return false
	}
	paints := func(name pdf.SyntaxValue) bool { return name.Kind == "name" && name.Name != "None" }
	switch family.Name {
	case "ICCBased":
		return second.Kind == "stream"
	case "CalGray", "CalRGB", "Lab":
		return second.Kind == "dictionary"
	case "Indexed":
		return w.paintsOver(second)
	case "Separation":
		return paints(second)
	case "DeviceN":
		return len(second.Array) > 0 && !slices.ContainsFunc(second.Array, func(name pdf.SyntaxValue) bool { return !paints(name) })
	}
	return false
}

func (w *walker) seeThroughState(holder *contentHolder, scanner *pdf.ContentScanner, operands []pdf.ContentValue) (parameters pdf.SyntaxValue, seeThrough bool) {
	if len(operands) != 1 || operands[0].Kind != pdf.KindName {
		return pdf.SyntaxValue{}, true
	}
	_, dict, found, err := w.rawResource(holder, "ExtGState", scanner.Name(operands[0]))
	if err != nil || !found || dict.Kind != "dictionary" {
		return pdf.SyntaxValue{}, true
	}
	off := func(v pdf.SyntaxValue) bool { return v.Kind == "boolean" && !v.Boolean }
	for _, entry := range []struct {
		key      string
		harmless func(pdf.SyntaxValue) bool
	}{
		{"OP", off},
		{"op", off},
		{"ca", func(v pdf.SyntaxValue) bool { return isSyntaxNumber(v) && syntaxNumber(v) == 1 }},
		{"SMask", func(v pdf.SyntaxValue) bool { return v.Kind == "name" && v.Name == "None" }},
		{"BM", func(v pdf.SyntaxValue) bool {
			return v.Kind == "name" && (v.Name == "Normal" || v.Name == "Compatible")
		}},
	} {
		if value, present, err := w.r.entry(dict, entry.key, "graphics-state"); err != nil || present && !entry.harmless(value) {
			return dict, true
		}
	}
	return dict, false
}

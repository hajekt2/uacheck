package contrast

import (
	"math"
	"slices"

	"ua1.dev/uacheck/internal/pdf"
)

// Starting the renderer costs more than all other work on a small file. A page
// that draws nothing but text is plain white once its text is removed, so the
// contrast check knows that image without invoking the renderer. Every doubt
// answers false and falls back to rendering the page.

// marklessOperators are content operators that leave no mark on a page once
// text is removed: graphics, text and colour state, text showing, marked
// content, and paths that end without painting ("n").
var marklessOperators = map[string]bool{
	"q": true, "Q": true, "cm": true, "gs": true,
	"w": true, "J": true, "j": true, "M": true, "i": true, "ri": true,
	"g": true, "G": true, "rg": true, "RG": true, "k": true, "K": true,
	"cs": true, "CS": true, "sc": true, "SC": true, "scn": true, "SCN": true,
	"BT": true, "ET": true, "Tc": true, "Tw": true, "Tz": true, "TL": true,
	"Tf": true, "Tr": true, "Ts": true, "Td": true, "TD": true, "Tm": true,
	"T*": true, "Tj": true, "TJ": true, "'": true, "\"": true,
	"BMC": true, "BDC": true, "EMC": true, "MP": true, "DP": true,
	"m": true, "l": true, "c": true, "v": true, "y": true, "h": true,
	"re": true, "W": true, "W*": true, "n": true,
}

const (
	blankMaxPixels  = 16_000_000
	blankMaxFile    = 16 << 20
	blankMaxContent = 1 << 20
)

// blankBitmap is the white image of a page that draws only text.
type blankBitmap struct{ width, height int }

func (b blankBitmap) Width() int                          { return b.width }
func (b blankBitmap) Height() int                         { return b.height }
func (blankBitmap) RGB(int, int) (red, green, blue uint8) { return 0xff, 0xff, 0xff }

// blankPageBitmap returns the image the renderer makes at one pixel per point
// of an unrotated page whose content uses marklessOperators only. It returns
// false when the renderer could draw an annotation, when the page boxes do not
// settle the image size, or when the image is large.
func (r *pageReader) blankPageBitmap(page pdf.SyntaxValue, chain []pdf.SyntaxValue, boxes pageBoxes) (blankBitmap, bool) {
	if !r.fileNamesPlainOK() || !namesPlain(chain...) || !r.contentNamesPlain(page) || !r.annotationsLeaveNoMark(page) {
		return blankBitmap{}, false
	}
	box, media := boxes.preferred, boxes.mediaChain
	if media == nil {
		return blankBitmap{}, false
	}
	if box[0] < media[0] || box[1] < media[1] || box[2] > media[2] || box[3] > media[3] {
		return blankBitmap{}, false
	}
	width, ok := pixelExtent(box[0], box[2])
	if !ok {
		return blankBitmap{}, false
	}
	height, ok := pixelExtent(box[1], box[3])
	if !ok {
		return blankBitmap{}, false
	}
	return blankBitmap{width: width, height: height}, width*height <= blankMaxPixels
}

func flatNamesPlain(scanner *pdf.ContentScanner, values []pdf.ContentValue) bool {
	for _, value := range values {
		switch value.Kind {
		case pdf.KindName:
			if !plainNameBytes(scanner.Bytes(value)) {
				return false
			}
		case pdf.KindArray, pdf.KindDict:
			if !flatNamesPlain(scanner, scanner.Items(value)) {
				return false
			}
		}
	}
	return true
}

func plainNameBytes(name []byte) bool {
	if len(name) > 255/3 {
		return false
	}
	for _, b := range name {
		if (b < '0' || b > '9') && (b < 'A' || b > 'Z') && (b < 'a' || b > 'z') && b != '_' && b != '.' && b != '-' && b != ' ' {
			return false
		}
	}
	return true
}

func namesPlain(values ...pdf.SyntaxValue) bool {
	for _, value := range values {
		if value.Duplicate || value.Kind == "invalid" || value.Kind == "name" && !plainName(value.Name) || !namesPlain(value.Array...) {
			return false
		}
		for key, member := range value.Dict {
			if !plainName(key) || !namesPlain(member) {
				return false
			}
		}
	}
	return true
}

// plainName reports whether the renderer reads the name as it is. It cuts off names above
// 255 characters, and each character can be written with three.
func plainName(name string) bool {
	if len(name) > 255/3 {
		return false
	}
	for i := 0; i < len(name); i++ {
		b := name[i]
		if (b < '0' || b > '9') && (b < 'A' || b > 'Z') && (b < 'a' || b > 'z') && b != '_' && b != '.' && b != '-' && b != ' ' {
			return false
		}
	}
	return true
}

func (r *pageReader) fileNamesPlainOK() bool {
	if r.fileNamesPlain == nil {
		plain := r.readFileNamesPlain()
		r.fileNamesPlain = &plain
	}
	return *r.fileNamesPlain
}

func (r *pageReader) readFileNamesPlain() bool {
	trailers, err := r.doc.SyntaxTrailers(r.ctx)
	if err != nil || !r.doc.Facts.XRefChainComplete || !namesPlain(trailers...) {
		return false
	}
	for _, trailer := range trailers {
		if _, encrypted := trailer.Dict["Encrypt"]; encrypted {
			return false
		}
	}
	for _, ref := range r.doc.PageTreeReferences() {
		node, err := r.value(pdf.SyntaxValue{Kind: "reference", Ref: &ref})
		if err != nil || !namesPlain(node) {
			return false
		}
	}
	seen := map[int]bool{}
	for _, object := range r.doc.Objects {
		if object.Stream == nil || seen[*object.Stream] {
			continue
		}
		seen[*object.Stream] = true
		if !r.streamNamesPlain(pdf.SyntaxValue{Kind: "reference", Ref: &pdf.Ref{Object: *object.Stream}}) {
			return false
		}
	}
	return true
}

func (r *pageReader) contentNamesPlain(page pdf.SyntaxValue) bool {
	contents, err := r.value(page.Dict["Contents"])
	if err != nil {
		return false
	}
	if contents.Kind != "array" {
		return r.streamNamesPlain(page.Dict["Contents"])
	}
	return !slices.ContainsFunc(contents.Array, func(stream pdf.SyntaxValue) bool { return !r.streamNamesPlain(stream) })
}

func (r *pageReader) streamNamesPlain(raw pdf.SyntaxValue) bool {
	stream, err := r.value(raw)
	_, parameters := stream.Dict["DecodeParms"]
	return err == nil && !parameters && namesPlain(stream)
}

func (r *pageReader) annotationsLeaveNoMark(page pdf.SyntaxValue) bool {
	raw, present := page.Dict["Annots"]
	if !present {
		return true
	}
	annotations, err := r.value(raw)
	if err != nil || annotations.Kind != "array" {
		return false
	}
	for _, member := range annotations.Array {
		annotation, err := r.value(member)
		if err != nil || annotation.Kind != "dictionary" || !namesPlain(annotation) {
			return false
		}
		if _, appearance := annotation.Dict["AP"]; appearance || annotation.Dict["Subtype"].Name != "Link" {
			return false
		}
	}
	return true
}

func pixelExtent(low, high float64) (int, bool) {
	const largest, margin = 14400, 0.01
	if !(low < high) || low < -largest || high > largest {
		return 0, false
	}
	length := high - low
	whole := low == math.Trunc(low) && high == math.Trunc(high)
	if !whole && math.Abs(length-math.Round(length)) < margin {
		return 0, false
	}
	return int(math.Ceil(length)), true
}

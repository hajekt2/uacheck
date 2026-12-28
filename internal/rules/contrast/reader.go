package contrast

import (
	"context"
	"errors"
	"fmt"
	"math"

	"ua1.dev/uacheck/internal/pdf"
)

// contentScanLimit bounds the content tokens scanned per page or form stream.
const contentScanLimit = 10 * 100_000

// rect is an axis-aligned rectangle in PDF user space (left <= right,
// top <= bottom when normalized by boundingRect/visiblePage).
type rect struct {
	left   float64
	top    float64
	right  float64
	bottom float64
}

// rectOverlaps reports whether two rectangles strictly overlap in both axes.
// Shared edges do not overlap.
func rectOverlaps(a, b *rect) (overlaps, ok bool) {
	if b == nil {
		return false, true
	}
	if a == nil {
		return false, false
	}
	gt := func(x, y float64) bool { return x > y || math.IsNaN(x) || math.IsNaN(y) }
	lt := func(x, y float64) bool { return x < y || math.IsNaN(x) || math.IsNaN(y) }
	return gt(a.right, b.left) && lt(a.left, b.right) && gt(a.bottom, b.top) && lt(a.top, b.bottom), true
}

// pageBoxes holds the effective crop/media boxes of a page.
type pageBoxes struct {
	known      bool
	preferred  *[4]float64
	mediaChain *[4]float64
}

// visiblePage returns the visible area of a page: the crop box clipped to the
// media box, normalizing reversed corners.
func visiblePage(boxes pageBoxes) (rect, bool) {
	if !boxes.known || boxes.preferred == nil || boxes.mediaChain == nil {
		return rect{}, false
	}
	crop, media := *boxes.preferred, *boxes.mediaChain
	page := rect{
		left:   max(min(crop[0], crop[2]), min(media[0], media[2])),
		top:    max(min(crop[1], crop[3]), min(media[1], media[3])),
		right:  min(max(crop[0], crop[2]), max(media[0], media[2])),
		bottom: min(max(crop[1], crop[3]), max(media[1], media[3])),
	}
	return page, page.left < page.right && page.top < page.bottom
}

// contentHolder holds one page or form content stream together with its
// resources dictionary.
type contentHolder struct {
	label           string
	resources       *pdf.SyntaxValue
	absentResources string
	data            []byte
}

type readGapError struct {
	reason string
}

func (e readGapError) Error() string { return e.reason }

func readGap(format string, args ...any) error {
	return readGapError{reason: fmt.Sprintf(format, args...)}
}

// pageReader resolves PDF syntax objects and content streams for contrast
// evaluation with bounded lookup and decoded-byte budgets.
type pageReader struct {
	ctx            context.Context
	doc            *pdf.Document
	cache          map[pdf.Ref]pdf.SyntaxValue
	budget         int
	decodedBudget  int64
	decoded        map[pdf.Ref][]byte
	fileNamesPlain *bool
	fontSources    map[pdf.Ref]*pdf.FontResource
	// misread means that the renderer can read a number of a page or a resource as another one.
	misread bool
	// simpleSource means that a glyph whose sites do not all agree leaves its page undecided.
	simpleSource bool
}

func newPageReader(ctx context.Context, doc *pdf.Document) *pageReader {
	return &pageReader{
		ctx:           ctx,
		doc:           doc,
		cache:         map[pdf.Ref]pdf.SyntaxValue{},
		budget:        pdf.DefaultLimits().Nodes,
		decodedBudget: pdf.DefaultLimits().Bytes,
		decoded:       map[pdf.Ref][]byte{},
	}
}

func (r *pageReader) resolveSyntax(v pdf.SyntaxValue) (pdf.SyntaxValue, error) {
	seen := map[pdf.Ref]bool{}
	for v.Kind == "reference" && v.Ref != nil {
		if seen[*v.Ref] {
			return pdf.SyntaxValue{}, errors.New("cyclic value reference")
		}
		seen[*v.Ref] = true
		ref := *v.Ref
		cached, ok := r.cache[ref]
		if !ok {
			var err error
			cached, err = r.doc.SyntaxObject(r.ctx, ref)
			if err != nil {
				return pdf.SyntaxValue{}, err
			}
			r.cache[ref] = cached
		}
		v = cached
	}
	if err := r.ctx.Err(); err != nil {
		return pdf.SyntaxValue{}, err
	}
	if v.Kind == "unverified" || v.Kind == "invalid" || v.Duplicate {
		return pdf.SyntaxValue{}, errors.New("unavailable syntax fact")
	}
	return v, nil
}

func (r *pageReader) value(v pdf.SyntaxValue) (pdf.SyntaxValue, error) {
	if r.budget <= 0 {
		return pdf.SyntaxValue{}, readGap("work-limit")
	}
	r.budget--
	resolved, err := r.resolveSyntax(v)
	if err != nil {
		if ctxErr := r.ctx.Err(); ctxErr != nil {
			return pdf.SyntaxValue{}, ctxErr
		}
		return pdf.SyntaxValue{}, readGap("syntax-unavailable")
	}
	r.misread = r.misread || isSyntaxNumber(resolved) && !fits(resolved)
	return resolved, nil
}

func (r *pageReader) entry(dict pdf.SyntaxValue, key, what string) (value pdf.SyntaxValue, present bool, err error) {
	raw, present := dict.Dict[key]
	if !present {
		return pdf.SyntaxValue{}, false, nil
	}
	value, err = r.value(raw)
	if err != nil {
		return pdf.SyntaxValue{}, false, err
	}
	if value.Kind == "null" {
		return pdf.SyntaxValue{}, false, readGap("%s-null", what)
	}
	return value, true, nil
}

func (r *pageReader) ancestors(page pdf.SyntaxValue) ([]pdf.SyntaxValue, error) {
	var chain []pdf.SyntaxValue
	seen := map[pdf.Ref]bool{}
	current := page
	for {
		raw, present := current.Dict["Parent"]
		if !present {
			return chain, nil
		}
		if raw.Kind == "reference" && raw.Ref != nil {
			if seen[*raw.Ref] {
				return nil, readGap("parent-cycle")
			}
			seen[*raw.Ref] = true
		}
		parent, err := r.value(raw)
		if err != nil {
			return nil, err
		}
		if parent.Kind != "dictionary" {
			return nil, readGap("parent-not-dictionary")
		}
		chain = append(chain, parent)
		current = parent
	}
}

func (r *pageReader) inherited(page pdf.SyntaxValue, chain []pdf.SyntaxValue, key, what string) (pdf.SyntaxValue, bool, error) {
	for _, dict := range append([]pdf.SyntaxValue{page}, chain...) {
		value, present, err := r.entry(dict, key, what)
		if err != nil || present {
			return value, present, err
		}
	}
	return pdf.SyntaxValue{}, false, nil
}

func (r *pageReader) boxValue(value pdf.SyntaxValue) (*[4]float64, error) {
	if value.Kind != "array" || len(value.Array) != 4 {
		return nil, readGap("page-box-form")
	}
	var box [4]float64
	for i, member := range value.Array {
		number, err := r.value(member)
		if err != nil {
			return nil, err
		}
		switch {
		case number.Kind == "integer" && number.Integer != nil:
			box[i] = float64(*number.Integer)
		case number.Kind == "real":
			box[i] = number.Number
		default:
			return nil, readGap("page-box-form")
		}
	}
	return &box, nil
}

func (r *pageReader) pageBoxes(page pdf.SyntaxValue) (pageBoxes, error) {
	chain, err := r.ancestors(page)
	if err != nil {
		return pageBoxes{}, err
	}
	read := func(key string) (*[4]float64, error) {
		value, present, err := r.inherited(page, chain, key, "page-box")
		if err != nil || !present {
			return nil, err
		}
		return r.boxValue(value)
	}
	crop, err := read("CropBox")
	if err != nil {
		return pageBoxes{}, err
	}
	media, err := read("MediaBox")
	if err != nil {
		return pageBoxes{}, err
	}
	preferred := crop
	if preferred == nil {
		preferred = media
	}
	return pageBoxes{known: true, preferred: preferred, mediaChain: media}, nil
}

func (r *pageReader) pageHolder(label string, page pdf.SyntaxValue) (*contentHolder, error) {
	holder := &contentHolder{label: label}
	chain, err := r.ancestors(page)
	if err != nil {
		return nil, err
	}
	resources, present, err := r.inherited(page, chain, "Resources", "resources")
	if err != nil {
		return nil, err
	}
	if present {
		if resources.Kind != "dictionary" {
			return nil, readGap("resources-not-dictionary")
		}
		holder.resources = &resources
	} else {
		holder.absentResources = "resources-absent"
	}
	raw, present := page.Dict["Contents"]
	if !present {
		return nil, readGap("contents-absent")
	}
	if holder.data, err = r.pageContents(raw); err != nil {
		return nil, err
	}
	return holder, nil
}

func (r *pageReader) pageContents(raw pdf.SyntaxValue) ([]byte, error) {
	value, err := r.value(raw)
	if err != nil {
		return nil, err
	}
	switch value.Kind {
	case "null":
		return nil, readGap("contents-absent")
	case "array":
		combined := []byte{}
		for _, item := range value.Array {
			element, err := r.value(item)
			if err != nil {
				return nil, err
			}
			if element.Kind != "stream" || item.Kind != "reference" || item.Ref == nil {
				return nil, readGap("contents-array-item-not-stream")
			}
			data, err := r.decodeStream(*item.Ref, "contents")
			if err != nil {
				return nil, err
			}
			combined = append(append(combined, data...), 0x20)
		}
		return combined, nil
	}
	return r.streamData(raw, "contents")
}

func (r *pageReader) streamData(raw pdf.SyntaxValue, what string) ([]byte, error) {
	value, err := r.value(raw)
	if err != nil {
		return nil, err
	}
	if value.Kind != "stream" || raw.Kind != "reference" || raw.Ref == nil {
		return nil, readGap("%s-not-stream", what)
	}
	return r.decodeStream(*raw.Ref, what)
}

func (r *pageReader) decodeStream(ref pdf.Ref, what string) ([]byte, error) {
	if r.decodedBudget <= 0 {
		return nil, readGap("work-limit")
	}
	data, cached := r.decoded[ref]
	if !cached {
		decoded, ok, err := r.doc.ContentStreamBytes(r.ctx, ref)
		if ctxErr := r.ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if err != nil || !ok {
			return nil, readGap("%s-stream-unavailable", what)
		}
		data = decoded
	}
	if int64(len(data)) > r.decodedBudget {
		r.decodedBudget = 0
		return nil, readGap("work-limit")
	}
	if !cached {
		r.decoded[ref] = data
	}
	r.decodedBudget -= int64(len(data))
	return data, nil
}

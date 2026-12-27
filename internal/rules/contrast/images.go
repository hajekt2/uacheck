package contrast

import (
	"maps"
	"math"
	"slices"

	"ua1.dev/uacheck/internal/pdf"
)

// The rasterizer silently omits images that exceed its internal dimension or
// row-scaling buffer limits. Detecting those images prevents comparing text
// against a missing background.
const (
	maxImageSide   = 131_071
	maxScaleBuffer = 1 << 31
)

type imageSearch struct {
	r       *pageReader
	longest float64
	seen    map[pdf.Ref]bool
	found   bool
}

func oversizedImage(width, height, diagonal float64) bool {
	return width > maxImageSide || height > maxImageSide || height*diagonal*4 >= maxScaleBuffer
}

func pageDiagonal(page rect) float64 {
	return math.Hypot(page.right-page.left, page.bottom-page.top)
}

func (r *pageReader) imageGap(page pdf.SyntaxValue, chain []pdf.SyntaxValue, box rect) string {
	search := &imageSearch{r: r, longest: pageDiagonal(box), seen: map[pdf.Ref]bool{}}
	if resources, present, err := r.inherited(page, chain, "Resources", "resources"); err == nil && present {
		search.resources(resources)
	}
	for _, annotation := range search.value(page.Dict["Annots"]).Array {
		appearance := search.value(search.value(annotation).Dict["AP"])
		normal := search.value(appearance.Dict["N"])
		search.stream(normal)
		for _, name := range slices.Sorted(maps.Keys(normal.Dict)) {
			search.object(normal.Dict[name])
		}
	}
	switch {
	case search.found:
		return "image-too-large"
	case r.budget <= 0:
		return "work-limit"
	}
	return ""
}

func (s *imageSearch) value(raw pdf.SyntaxValue) pdf.SyntaxValue {
	if raw.Kind == "" {
		return raw
	}
	value, err := s.r.value(raw)
	if err != nil {
		return pdf.SyntaxValue{}
	}
	return value
}

func (s *imageSearch) object(raw pdf.SyntaxValue) {
	if raw.Kind != "reference" || raw.Ref == nil || s.seen[*raw.Ref] || s.found {
		return
	}
	s.seen[*raw.Ref] = true
	s.stream(s.value(raw))
}

func (s *imageSearch) stream(stream pdf.SyntaxValue) {
	if stream.Kind != "stream" {
		return
	}
	if s.value(stream.Dict["Subtype"]).Name == "Image" {
		width, height := syntaxNumber(s.value(stream.Dict["Width"])), syntaxNumber(s.value(stream.Dict["Height"]))
		s.found = s.found || oversizedImage(width, height, s.longest)
		s.object(stream.Dict["SMask"])
		s.object(stream.Dict["Mask"])
		return
	}
	s.resources(s.value(stream.Dict["Resources"]))
}

func (s *imageSearch) resources(resources pdf.SyntaxValue) {
	for _, category := range []string{"XObject", "Pattern"} {
		entries := s.value(resources.Dict[category]).Dict
		for _, name := range slices.Sorted(maps.Keys(entries)) {
			s.object(entries[name])
		}
	}
	states := s.value(resources.Dict["ExtGState"]).Dict
	for _, name := range slices.Sorted(maps.Keys(states)) {
		s.object(s.value(s.value(states[name]).Dict["SMask"]).Dict["G"])
	}
}

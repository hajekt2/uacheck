package facts

import (
	"cmp"
	"math"

	"ua1.dev/uacheck/internal/pdf"
)

// WhyClipped is the reason when a clipping path may hide a text, or a part of it.
const WhyClipped = "text-clipped"

// geoClip is an area on the page that has everything the clipping path lets through. Unless why is
// empty, the path may hide a part of the area too.
type geoClip struct {
	box Rect
	why string
}

func pageClip(pg *PageGeometry) geoClip {
	if pg.VisibleBox == nil {
		return geoClip{Rect{math.Inf(-1), math.Inf(-1), math.Inf(1), math.Inf(1)}, cmp.Or(pg.BoxWhy, WhyUnreadable)}
	}
	return geoClip{box: *pg.VisibleBox}
}

func (r Rect) corners() [][2]float64 {
	return [][2]float64{{r.X0, r.Y0}, {r.X1, r.Y0}, {r.X1, r.Y1}, {r.X0, r.Y1}}
}

// to narrows the area to a path. Unsure says that its points do not tell its shape.
func (c geoClip) to(path [][2]float64, unsure bool, m geoMatrix) geoClip {
	box, ok := geoRectFromPoints(path, m)
	if !ok {
		c.why = WhyClipped
		return c
	}
	if unsure || !isRectangle(path, box, m) {
		c.why = WhyClipped
	}
	c.box = Rect{max(c.box.X0, box.X0), max(c.box.Y0, box.Y0), min(c.box.X1, box.X1), min(c.box.Y1, box.Y1)}
	return c
}

// isRectangle reports whether the points go around box, along its sides.
func isRectangle(path [][2]float64, box Rect, m geoMatrix) bool {
	const same = 0.01 // points of the page, for what the calculation loses
	if len(path) == 5 && path[4] == path[0] {
		path = path[:4]
	}
	if len(path) != 4 {
		return false
	}
	var right, top [4]bool
	for i, p := range path {
		x, y := geoMatrixPoint(m, p[0], p[1])
		right[i], top[i] = x-box.X0 > same, y-box.Y0 > same
		if right[i] && box.X1-x > same || top[i] && box.Y1-y > same {
			return false
		}
	}
	return right[0] != right[2] && top[0] != top[2] && right[1] != right[3] && top[1] != top[3]
}

// showText fills Shown of a text run. It reports whether the text becomes a part of the clipping
// path.
func (r *geoReader) showText(item *PaintedItem, page pdf.Ref, span pdf.TextSpan, clip geoClip) bool {
	item.Shown = rendered(span.RenderingMode, Present)
	if item.Shown != Present {
		item.ShownWhy = WhyUnreadable
		return false
	}
	mode := *span.RenderingMode.Value.Integer
	// The other modes have no effect on a Type 3 font (ISO 32000-1, 9.3.6).
	if span.Font.Resource != nil && *span.Font.Resource < len(r.content.Fonts.Resources) {
		if font, _ := r.loadFont(page, *span.Font.Resource); font != nil && font.type3 {
			mode = 0
		}
	}
	switch box := item.Box; {
	case mode == 7, box != nil && !box.Overlaps(clip.box):
		item.Shown = Absent
	case box == nil:
		item.Shown, item.ShownWhy = Unknown, cmp.Or(item.BoxWhy, WhyUnreadable)
	default:
		x, y := (box.X0+box.X1)/2, (box.Y0+box.Y1)/2
		// A box is a little larger than the glyphs, so its edge alone may show none.
		inside := x >= clip.box.X0 && x <= clip.box.X1 && y >= clip.box.Y0 && y <= clip.box.Y1
		if clip.why != "" || !inside {
			item.Shown, item.ShownWhy = Unknown, cmp.Or(clip.why, WhyClipped)
		}
	}
	return mode >= 4
}

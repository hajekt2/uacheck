package contrast

import (
	"context"
	"math"

	"ua1.dev/uacheck/internal/pdf"
)

// Starting the renderer costs about as much as all other work on a small file, and most
// pages have only lines, boxes and pictures beside their text. The walk over the content
// notes where each of them can leave a mark. A backdrop is the image that follows from
// this: white where nothing paints, the colour of a plain box well inside it, and doubt
// everywhere else. The page is drawn when a pixel in doubt can change an answer.
//
// This relies on how the renderer rounds and clips. Each assumption has a case of
// TestBackdropEqualsRenderedPage, which has to pass with a new version of the renderer:
//
//   - paintMargin, lineMargin and the reach of a line in finish: "mixed"
//   - a clip can be left out for an object that fits into it (newBackdrop): "inside a clip"
//   - a clip without an area can paint nothing (finish): "clip without an area"
//   - the pixels of a box (wholePixels), and a flat box as a line (filledRange): "boxes under a scale"
//   - numbers above 32 bits are read as others (fits): "large numbers"
//   - numbers and names above 255 characters are cut off (fits, plainName): "long numbers and page entries"
//   - matrices are multiplied in single precision, in the order of transform: "chains of matrices"
//   - roundingError at the largest page coordinates: "far from the origin"
//   - the rounding of colours (setFill): "mixed"

const (
	// maxPaints bounds the areas noted for a page, and maxPaintedCells the work to put
	// them into its backdrop. A page above them is drawn.
	maxPaints       = 1 << 15
	maxPaintedCells = 1 << 26
	// maxSaved is how deep the content can save its state.
	maxSaved = 1 << 10
	// The renderer can paint this far, in pixels, outside the exact area: more for fills and
	// images, which it can move to whole pixels or draw as a line, than for lines.
	paintMargin = 1
	lineMargin  = 0.1
	// The renderer uses single precision. Up to maxCoordinate its positions are exact to
	// roundingError, in pixels.
	maxCoordinate = 2e4
	roundingError = 0.01
)

// everywhere is larger than any page that has a backdrop: pixelExtent allows no page box
// that is farther from the origin than 14400.
var everywhere = rect{left: -maxCoordinate, top: -maxCoordinate, right: maxCoordinate, bottom: maxCoordinate}

func (a rect) intersect(b rect) rect {
	return rect{left: max(a.left, b.left), top: max(a.top, b.top), right: min(a.right, b.right), bottom: min(a.bottom, b.bottom)}
}

func (a rect) union(b rect) rect {
	return rect{left: min(a.left, b.left), top: min(a.top, b.top), right: max(a.right, b.right), bottom: max(a.bottom, b.bottom)}
}

func (a rect) grow(by float64) rect {
	return rect{left: a.left - by, top: a.top - by, right: a.right + by, bottom: a.bottom + by}
}

// paint is one area that the content can paint, and the clip that holds for it.
type paint struct {
	area, clip rect
	margin     float64
	// box means that the renderer fills whole pixels.
	box bool
	// known means that the pixels well inside have the colour.
	known  bool
	colour [3]uint8
}

// paintState is the part of the graphics state that decides where and how a path paints.
type paintState struct {
	// ctm is the matrix as the renderer has it, in single precision.
	ctm [6]float32
	// Nothing paints outside clip. exact means that everything inside it can.
	clip             rect
	exact            bool
	lineWidth, miter float64
	// mixed means that a colour can be changed by what is below it or by a function.
	mixed bool
	// colour is the fill colour, when known. pattern means that it is none.
	colour         [3]uint8
	known, pattern bool
}

func initialPaintState() *paintState {
	return &paintState{ctm: [6]float32{1, 0, 0, 1, 0, 0}, clip: everywhere, exact: true, lineWidth: 1, miter: 10, known: true}
}

// setFill notes a fill colour of DeviceGray or DeviceRGB. Any other one is not known,
// because only the renderer knows how it converts it.
func (s *paintState) setFill(components ...pdf.ContentValue) {
	s.pattern = false
	s.known = len(components) == 1 || len(components) == 3
	for i := range s.colour {
		if !s.known {
			return
		}
		value := clamp01(components[i%len(components)].Number()) * channelMax
		level := math.Round(value)
		s.colour[i] = uint8(level)
		// The renderer rounds in single precision.
		s.known = math.Abs(value-level) < 0.499
	}
}

// setParameters applies an ExtGState dictionary. It reports false when that can change
// what a line covers in a way that is not known.
func (s *paintState) setParameters(dict pdf.SyntaxValue) bool {
	if !namesPlain(dict) {
		return false
	}
	for key, value := range dict.Dict {
		switch key {
		case "Type", "OP", "op", "OPM", "ca", "CA", "BM", "SMask", "AIS", "SA", "SM", "FL", "RI", "LC", "LJ", "D", "Font":
		case "LW", "ML":
			if !isSyntaxNumber(value) || !fits(value) {
				return false
			}
			if key == "LW" {
				s.lineWidth = syntaxNumber(value)
			} else {
				s.miter = syntaxNumber(value)
			}
		default:
			s.mixed = true
		}
	}
	return true
}

// outline is the path under construction: the bounds of its parts and of their edges.
type outline struct {
	parts, edges   []rect
	start, current [2]float64
	// open means that the last part can get more edges.
	open bool
	// joined means that two edges can meet at a sharp angle.
	joined bool
	// box means that the path is one upright rectangle.
	box bool
}

func (o *outline) reset() {
	*o = outline{parts: o.parts[:0], edges: o.edges[:0]}
}

func (o *outline) edge(points ...[2]float64) {
	area := rect{left: o.current[0], top: o.current[1], right: o.current[0], bottom: o.current[1]}
	for _, p := range points {
		area = area.union(rect{left: p[0], top: p[1], right: p[0], bottom: p[1]})
	}
	o.edges = append(o.edges, area)
	o.parts[len(o.parts)-1] = o.parts[len(o.parts)-1].union(area)
	o.current = points[len(points)-1]
}

// backdropNotes collects the paints of a page. lost means that they are not all known.
type backdropNotes struct {
	paints []paint
	path   outline
	lost   bool
}

func (n *backdropNotes) add(p paint) {
	if n.lost {
		return
	}
	if len(n.paints) >= maxPaints {
		n.lost, n.paints = true, nil
		return
	}
	n.paints = append(n.paints, p)
}

// save returns the state for the content after a q operator, or in a form. depth is the
// number of states that are saved.
func (n *backdropNotes) save(s *paintState, depth int) *paintState {
	if depth > maxSaved {
		n.lost, n.paints = true, nil
	}
	if n.lost {
		return s
	}
	next := *s
	return &next
}

// fits reports whether the renderer reads the number as it is. It keeps the low 32 bits of
// a larger whole number, or none of them, and cuts off a number with too many characters.
func fits(number pdf.SyntaxValue) bool {
	return !number.Long && math.Abs(syntaxNumber(number)) < math.MaxInt32
}

func fitsFlat(number pdf.ContentValue) bool {
	return !number.Long && math.Abs(number.Number()) < math.MaxInt32
}

// flatNumbers looks at the flat operands of an operator.
func (n *backdropNotes) flatNumbers(operands []pdf.ContentValue) {
	for _, operand := range operands {
		n.lost = n.lost || operand.IsNumber() && !fitsFlat(operand)
	}
}

// numbers looks at the operands of an operator.
func (n *backdropNotes) numbers(operands []pdf.SyntaxValue) {
	for _, operand := range operands {
		n.lost = n.lost || isSyntaxNumber(operand) && !fits(operand)
	}
}

// transform follows a new matrix in single precision, in the order of the renderer. exact
// is the product so far. Large and small factors that cancel out make the two differ.
func (n *backdropNotes) transform(s *paintState, m, exact matrix) {
	if n.lost {
		return
	}
	var f [6]float32
	for i := range m {
		f[i] = float32(m[i])
	}
	c := s.ctm
	// The conversions keep a processor from skipping the rounding of a product.
	sum := func(a, b, c, d float32) float32 { return float32(a*b) + float32(c*d) }
	s.ctm = [6]float32{
		sum(f[0], c[0], f[1], c[2]), sum(f[0], c[1], f[1], c[3]),
		sum(f[2], c[0], f[3], c[2]), sum(f[2], c[1], f[3], c[3]),
		sum(f[4], c[0], f[5], c[2]) + c[4], sum(f[4], c[1], f[5], c[3]) + c[5],
	}
	// This is for the width of lines. The method point looks at the places.
	size := max(math.Abs(exact[0]), math.Abs(exact[1]), math.Abs(exact[2]), math.Abs(exact[3]))
	for i := range 4 {
		n.lost = n.lost || !(math.Abs(float64(s.ctm[i])-exact[i]) <= size/1000)
	}
}

// point moves a point to the page. The backdrop is lost when it is too far away, or when
// the matrix of the renderer moves it to another place.
func (n *backdropNotes) point(s *paintState, m matrix, x, y float64) [2]float64 {
	far := func(v float64) bool { return !(math.Abs(v) <= maxCoordinate) }
	if far(m[0]*x) || far(m[1]*x) || far(m[2]*y) || far(m[3]*y) || far(m[4]) || far(m[5]) {
		n.lost = true
		return [2]float64{}
	}
	px, py := matrixPoint(m, x, y)
	var single matrix
	for i, v := range s.ctm {
		single[i] = float64(v)
	}
	sx, sy := matrixPoint(single, x, y)
	if !(math.Hypot(px-sx, py-sy) <= roundingError/4) {
		n.lost = true
	}
	return [2]float64{px, py}
}

// construct adds a path operator, whose operands are numbers.
func (n *backdropNotes) construct(operator string, operands []pdf.ContentValue, s *paintState, m matrix) {
	if n.lost {
		return
	}
	o := &n.path
	if len(o.edges)+4 > maxPaints || len(o.parts) >= maxPaints {
		n.lost = true
		return
	}
	at := func(i int) [2]float64 {
		return n.point(s, m, operands[i].Number(), operands[i+1].Number())
	}
	begin := func(p [2]float64) {
		o.parts = append(o.parts, rect{left: p[0], top: p[1], right: p[0], bottom: p[1]})
		o.start, o.current, o.open = p, p, false
	}
	first := len(o.parts) == 0
	if operator != "re" {
		o.box = false
	}
	switch operator {
	case "re":
		x, y, w, h := operands[0].Number(), operands[1].Number(), operands[2].Number(), operands[3].Number()
		begin(n.point(s, m, x, y))
		o.edge(n.point(s, m, x+w, y))
		o.edge(n.point(s, m, x+w, y+h))
		o.edge(n.point(s, m, x, y+h))
		o.edge(o.start)
		o.box, o.joined = first && upright(m), o.joined || !upright(m)
	case "m":
		begin(at(0))
	case "l":
		o.joined = o.joined || o.open
		o.edge(at(0))
		o.open = true
	case "c":
		o.joined = true
		o.edge(at(0), at(2), at(4))
	case "v", "y":
		o.joined = true
		o.edge(at(0), at(2))
	case "h":
		o.joined = true
		o.edge(o.start)
	}
}

// upright reports whether horizontal and vertical lines stay so.
func upright(m matrix) bool { return m[1] == 0 && m[2] == 0 || m[0] == 0 && m[3] == 0 }

// finish ends the path with a painting operator, and with a clip if there was one.
func (n *backdropNotes) finish(operator string, s *paintState, m matrix, optional, clip bool) {
	o := &n.path
	defer o.reset()
	if n.lost {
		return
	}
	switch operator {
	case "f", "F", "f*", "B", "B*", "b", "b*":
		// A pattern is painted through a clip, and with a line the edges are soft.
		box := o.box && !s.mixed && !s.pattern && operator[0] != 'B' && operator[0] != 'b'
		known := o.box && !s.mixed && s.known && s.exact && !optional
		for _, part := range o.parts {
			n.add(paint{area: part, clip: s.clip, margin: paintMargin, box: box, known: known, colour: s.colour})
		}
	}
	switch operator {
	case "S", "s", "B", "B*", "b", "b*":
		if operator == "s" || operator == "b" || operator == "b*" {
			o.joined = true
			o.edge(o.start)
		}
		// The renderer draws a thin line one pixel wide.
		across, along := math.Hypot(m[0], m[1]), math.Hypot(m[2], m[3])
		scale := max(across, along)
		if !upright(m) {
			scale = math.Hypot(across, along)
		}
		reach := max(math.Abs(s.lineWidth), 2/(across+along)) * scale / 2
		if o.joined {
			reach *= max(math.Abs(s.miter), math.Sqrt2)
		}
		// A pen that is much wider in one direction draws spikes at the corners.
		distorted := math.Abs(m[0]*m[3]-m[1]*m[2]) < max(across, along)*max(across, along)/4
		if distorted || !(reach <= maxCoordinate) {
			n.lost = true
			return
		}
		for _, edge := range o.edges {
			margin, reach := lineMargin, reach
			if width, height := edge.right-edge.left, edge.bottom-edge.top; max(width, height) < roundingError {
				margin++ // A line without length is drawn one pixel long.
			} else if min(width, height) > 0 || !upright(m) {
				reach *= math.Sqrt2 // for the corners of its ends
			}
			n.add(paint{area: edge.grow(reach), clip: s.clip.grow(reach), margin: margin})
		}
	}
	if !clip {
		return
	}
	s.exact = s.exact && o.box
	area := o.parts[0]
	for _, part := range o.parts[1:] {
		area = area.union(part)
	}
	// What the renderer does with a clip that has no edges is not known.
	if len(o.edges) > 0 {
		s.clip = s.clip.intersect(area)
	}
	// The renderer paints nothing through some clips without an area.
	s.exact = s.exact && min(s.clip.right-s.clip.left, s.clip.bottom-s.clip.top) >= 1
}

// image notes the unit square, where images are drawn.
func (n *backdropNotes) image(s *paintState, m matrix) {
	if n.lost {
		return
	}
	corners := [4][2]float64{n.point(s, m, 0, 0), n.point(s, m, 1, 0), n.point(s, m, 1, 1), n.point(s, m, 0, 1)}
	if area, ok := boundingRect(corners); ok {
		n.add(paint{area: *area, clip: s.clip, margin: paintMargin})
	}
}

// backdrop is an image with one cell for each pixel, which has the index of its colour.
type backdrop struct {
	width, height int
	cells         []uint8
	colours       [][3]uint8
}

// doubt is the index of a pixel that only the renderer knows.
const doubt = 1

func (b *backdrop) Width() int  { return b.width }
func (b *backdrop) Height() int { return b.height }

func (b *backdrop) RGB(x, y int) (red, green, blue uint8) {
	c := b.colours[b.cells[y*b.width+x]]
	return c[0], c[1], c[2]
}

// newBackdrop puts the paints into an image of the visible page box, in their order. It
// returns nil when that is too much work or takes too long.
func newBackdrop(ctx context.Context, paints []paint, box rect, size blankBitmap) *backdrop {
	b := &backdrop{
		width: size.width, height: size.height,
		cells:   make([]uint8, size.width*size.height),
		colours: [][3]uint8{{0xff, 0xff, 0xff}, doubt: {}},
	}
	scaleX, scaleY := float64(size.width)/(box.right-box.left), float64(size.height)/(box.bottom-box.top)
	pixels := func(area rect) rect {
		return rect{
			left: (area.left - box.left) * scaleX, right: (area.right - box.left) * scaleX,
			top: (box.bottom - area.bottom) * scaleY, bottom: (box.bottom - area.top) * scaleY,
		}
	}
	left := maxPaintedCells
	fill := func(a cellRect, index uint8) bool {
		a = a.intersect(cellRect{right: size.width, bottom: size.height})
		if a.left >= a.right || a.top >= a.bottom {
			return true
		}
		if left -= (a.right - a.left) * (a.bottom - a.top); left < 0 {
			return false
		}
		first := b.cells[a.top*size.width+a.left:][:a.right-a.left]
		for x := range first {
			first[x] = index
		}
		for y := a.top + 1; y < a.bottom; y++ {
			copy(b.cells[y*size.width+a.left:], first)
		}
		return true
	}
	for _, p := range paints {
		if ctx.Err() != nil {
			return nil
		}
		area, clip := pixels(p.area), pixels(p.clip)
		all, sure := cellsTouched(area.grow(p.margin)), cellsTouched(area.grow(-p.margin-1))
		if p.box {
			all, sure = cellsFilled(area)
		}
		// The renderer leaves out a rectangular clip when the object fits into it, so what it
		// paints outside the object can also be outside the clip.
		if !fill(all.intersect(cellsTouched(clip.grow(p.margin))), doubt) {
			return nil
		}
		if !p.known {
			continue
		}
		if index, ok := b.index(p.colour); ok && !fill(sure.intersect(cellsTouched(clip.grow(-roundingError))), index) {
			return nil
		}
	}
	return b
}

// cellRect is a rectangle of pixels, without those at right and at bottom.
type cellRect struct{ left, top, right, bottom int }

func (a cellRect) intersect(b cellRect) cellRect {
	return cellRect{left: max(a.left, b.left), top: max(a.top, b.top), right: min(a.right, b.right), bottom: min(a.bottom, b.bottom)}
}

// cellsTouched returns the pixels that an area is in. The renderer clips to these.
func cellsTouched(a rect) cellRect {
	return cellRect{left: int(math.Floor(a.left)), top: int(math.Floor(a.top)), right: int(math.Ceil(a.right)), bottom: int(math.Ceil(a.bottom))}
}

// cellsFilled returns the pixels that the renderer can fill for a box, and those that it
// fills in any case.
func cellsFilled(a rect) (all, sure cellRect) {
	all.left, all.right, sure.left, sure.right = filledRange(a.left, a.right)
	all.top, all.bottom, sure.top, sure.bottom = filledRange(a.top, a.bottom)
	return all, sure
}

func filledRange(low, high float64) (first, end, sureFirst, sureEnd int) {
	if high-low < 2*roundingError { // It can be drawn as a line instead.
		return int(math.Floor(low)) - paintMargin, int(math.Ceil(high)) + paintMargin, 0, 0
	}
	first, end, sureFirst, sureEnd = math.MaxInt, math.MinInt, math.MinInt, math.MaxInt
	for _, off := range [][2]float64{{-1, -1}, {-1, 1}, {1, -1}, {1, 1}} {
		low, high := low+off[0]*roundingError, high+off[1]*roundingError
		from, to := wholePixels(low, high, high-low+roundingError)
		first, end = min(first, from), max(end, to)
		// The length can round to a pixel less than the ends do.
		from, to = wholePixels(low, high, high-low-roundingError)
		sureFirst, sureEnd = max(sureFirst, from), min(sureEnd, to)
	}
	return first, end, sureFirst, sureEnd
}

// wholePixels is the rule of the renderer for the sides of a box: as many pixels as the
// length rounded up, at the end that has more of the box.
func wholePixels(low, high, length float64) (first, end int) {
	from, to := math.Floor(low), math.Ceil(high)
	if to-from >= max(math.Ceil(length), 1)+1 {
		if low-from > to-high {
			from++
		} else {
			to--
		}
	}
	return int(from), int(to)
}

// index returns the index of a colour, and false when there is none left.
func (b *backdrop) index(colour [3]uint8) (uint8, bool) {
	for i, c := range b.colours {
		if c == colour && i != doubt {
			return uint8(i), true
		}
	}
	if len(b.colours) > math.MaxUint8 {
		return 0, false
	}
	b.colours = append(b.colours, colour)
	return uint8(len(b.colours) - 1), true
}

// decides reports whether the answer for the runs is the same whatever the pixels in
// doubt are. A glyph that passes when they all fail is one that passes. With strict, a
// glyph also needs to know whether all its pixels agree.
func (b *backdrop) decides(runs []pdfRun, origin pageOrigin, strict bool) bool {
	for _, run := range runs {
		text := newTextContrast(run.colour, requiredRatio(run.effective, run.bold))
		for _, glyph := range run.glyphs {
			if isNullOrWhitespace(glyph.text) {
				continue
			}
			doubts := b.doubts(glyph.box, origin)
			if doubts == [9]bool{} {
				continue
			}
			sample, ok := sampleSites(b, glyph.box, origin, text)
			if strict || !ok {
				return false
			}
			for i := range doubts {
				if doubts[i] {
					sample.sites[i] = new(false)
				}
			}
			if !proportionContinues(sample.sites[:]) {
				return false
			}
		}
	}
	return true
}

func (b *backdrop) doubts(box deviceBox, origin pageOrigin) (doubts [9]bool) {
	for i, site := range buildSampleGrid(box, origin, b.height) {
		column, row, retained := samplePixel(site.X, site.Y, b.width, b.height)
		doubts[i] = retained && b.cells[row*b.width+column] == doubt
	}
	return doubts
}

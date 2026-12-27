package contrast

import (
	"fmt"
	"math"
	"sync"

	"ua1.dev/uacheck/internal/raster"
)

// bitmap is a page raster in top-down RGB byte order.
type bitmap interface {
	Width() int
	Height() int
	RGB(x, y int) (red, green, blue uint8)
}

type rasterBitmap struct{ bitmap raster.Bitmap }

func (b rasterBitmap) Width() int  { return b.bitmap.Width }
func (b rasterBitmap) Height() int { return b.bitmap.Height }

func (b rasterBitmap) RGB(x, y int) (red, green, blue uint8) {
	at := (y*b.bitmap.Width + x) * 3
	return b.bitmap.RGB[at], b.bitmap.RGB[at+1], b.bitmap.RGB[at+2]
}

// deviceBox is a glyph bounding box in page coordinates.
type deviceBox struct {
	X, Y, Width, Height float64
}

// pageOrigin is the lower-left origin of the visible page box.
type pageOrigin struct {
	Left, Bottom float64
}

const (
	boldSizeBoundary    = 14.0
	regularSizeBoundary = 18.0

	// WCAG 2.1 SC 1.4.3 sets contrast ratios of 4.5:1 for normal text and 3:1 for large text.
	largeTextRatio   = 3.0
	regularTextRatio = 4.5

	// uacheck's quality heuristic accepts a glyph when at least half of the
	// retained sample weight meets its WCAG contrast ratio.
	proportionFloor = 0.5

	linearSwitch   = 0.03928
	linearOffset   = 0.055
	linearScale    = 1.055
	linearExponent = 2.4
	linearSlope    = 12.92

	weightRed   = 0.2126
	weightGreen = 0.7152
	weightBlue  = 0.0722

	contrastOffset = 0.05
	channelMax     = 255.0
)

// The outer product of [1, 2, 1] with itself gives more weight to the glyph
// centre, where the background is less likely to belong to a neighbour.
var siteWeights = [9]int{1, 2, 1, 2, 4, 2, 1, 2, 1}

// sampleSite is one point in bitmap space with its weight.
type sampleSite struct {
	X, Y   float64
	Weight int
}

// glyphSample holds the nine site pass/fail results for one glyph together with
// the lowest contrast ratio observed across its retained sites.
type glyphSample struct {
	sites      [9]*bool
	worstRatio float64
	worstBg    [3]uint8
	hasWorst   bool
}

// requiredRatio returns 3.0 for large text (>= 18pt, or >= 14pt bold) and 4.5
// otherwise.
func requiredRatio(size float64, bold bool) float64 {
	boundary := regularSizeBoundary
	if bold {
		boundary = boldSizeBoundary
	}
	if size >= boundary {
		return largeTextRatio
	}
	return regularTextRatio
}

// buildSampleGrid computes the nine sampling sites for box on a page with the
// given origin and bitmap height.
func buildSampleGrid(box deviceBox, origin pageOrigin, bitmapHeight int) [9]sampleSite {
	centreX, centreY := box.X+box.Width/2, box.Y+box.Height/2
	baseX := centreX + (-origin.Left)
	baseY := float64(bitmapHeight) - (centreY + (-origin.Bottom))
	quarterX, quarterY := box.Width/4, box.Height/4
	var sites [9]sampleSite
	for index, weight := range siteWeights {
		sites[index] = sampleSite{
			X:      baseX + float64(index%3-1)*quarterX,
			Y:      baseY - float64(index/3-1)*quarterY,
			Weight: weight,
		}
	}
	return sites
}

func linearChannel(channel float64) float64 {
	if channel > linearSwitch {
		return math.Pow((channel+linearOffset)/linearScale, linearExponent)
	}
	return channel / linearSlope
}

func luminance(red, green, blue float64) float64 {
	return float64(weightRed*linearChannel(red)) +
		float64(weightGreen*linearChannel(green)) +
		float64(weightBlue*linearChannel(blue))
}

// pixelChannels has linearChannel of every value that a channel of a pixel can have.
var pixelChannels = sync.OnceValue(func() *[256]float64 {
	var table [256]float64
	for value := range table {
		table[value] = linearChannel(float64(value) / channelMax)
	}
	return &table
})

func pixelLuminance(pixel [3]uint8) float64 {
	table := pixelChannels()
	return float64(weightRed*table[pixel[0]]) +
		float64(weightGreen*table[pixel[1]]) +
		float64(weightBlue*table[pixel[2]])
}

func contrastRatio(pixel [3]uint8, text [3]float64) float64 {
	return luminanceRatio(pixelLuminance(pixel), luminance(text[0], text[1], text[2]))
}

func luminanceRatio(lighter, darker float64) float64 {
	if lighter < darker {
		lighter, darker = darker, lighter
	}
	return (lighter + contrastOffset) / (darker + contrastOffset)
}

func samplePixel(x, y float64, width, height int) (column, row int, retained bool) {
	if !isFinite(x, y) || width <= 0 || height <= 0 ||
		x < 0 || x >= float64(width) || y < 0 || y >= float64(height) {
		return 0, 0, false
	}
	column, row = int(x), int(y)
	if column < 0 || column >= width || row < 0 || row >= height {
		return 0, 0, false
	}
	return column, row, true
}

func isFinite(values ...float64) bool {
	for _, value := range values {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return false
		}
	}
	return true
}

// textContrast compares the pixels below a text with its colour. It keeps the last ratio,
// because most texts have only one background.
type textContrast struct {
	colour    [3]float64
	luminance float64
	required  float64
	compared  bool
	pixel     [3]uint8
	ratio     float64
}

func newTextContrast(colour [3]float64, required float64) *textContrast {
	return &textContrast{colour: colour, luminance: luminance(colour[0], colour[1], colour[2]), required: required}
}

func (t *textContrast) with(pixel [3]uint8) float64 {
	if !t.compared || t.pixel != pixel {
		t.compared, t.pixel, t.ratio = true, pixel, luminanceRatio(pixelLuminance(pixel), t.luminance)
	}
	return t.ratio
}

// The results of a site, which are shared because there are nine for each glyph.
var siteMeets, siteFails = new(true), new(false)

// sampleSites samples the nine grid sites of one glyph box over bm. It returns
// ok=false when any coordinate, colour channel, or computed ratio is non-finite.
func sampleSites(
	bm bitmap,
	box deviceBox,
	origin pageOrigin,
	text *textContrast,
) (glyphSample, bool) {
	if !isFinite(box.X, box.Y, box.Width, box.Height, origin.Left, origin.Bottom,
		text.colour[0], text.colour[1], text.colour[2], text.required) {
		return glyphSample{}, false
	}
	width, height := bm.Width(), bm.Height()
	sites := buildSampleGrid(box, origin, height)
	for _, site := range sites {
		if !isFinite(site.X, site.Y) {
			return glyphSample{}, false
		}
	}
	var out glyphSample
	for index, site := range sites {
		column, row, retained := samplePixel(site.X, site.Y, width, height)
		if !retained {
			continue
		}
		red, green, blue := bm.RGB(column, row)
		pixel := [3]uint8{red, green, blue}
		ratio := text.with(pixel)
		if !isFinite(ratio) {
			return glyphSample{}, false
		}
		out.sites[index] = siteFails
		if ratio >= text.required {
			out.sites[index] = siteMeets
		}
		if !out.hasWorst || ratio < out.worstRatio {
			out.worstRatio = ratio
			out.worstBg = pixel
			out.hasWorst = true
		}
	}
	return out, true
}

// proportionContinues decides whether a glyph meets the contrast threshold
// across its sampled sites.
func proportionContinues(cells []*bool) bool {
	totalWeight := 0
	kept := 0
	for index, cell := range cells {
		if cell == nil {
			continue
		}
		totalWeight += siteWeights[index]
		if *cell {
			kept += siteWeights[index]
		}
	}
	if totalWeight == 0 {
		return true
	}
	return float64(kept)/float64(totalWeight) >= proportionFloor
}

// proportionMarginal reports whether any non-whitespace glyph has both passing
// and failing sites across its nine-point sample grid.
func proportionMarginal(glyphs []pdfGlyph, samples []glyphSample) bool {
	for i, glyph := range glyphs {
		if isNullOrWhitespace(glyph.text) || i >= len(samples) {
			continue
		}
		passing, failing := 0, 0
		for _, keeps := range samples[i].sites {
			if keeps == nil {
				continue
			}
			if *keeps {
				passing++
			} else {
				failing++
			}
		}
		if passing > 0 && failing > 0 {
			return true
		}
	}
	return false
}

func rgbHex(r, g, b uint8) string {
	return fmt.Sprintf("#%02x%02x%02x", r, g, b)
}

func round2(v float64) float64 {
	if !isFinite(v) {
		return v
	}
	r := math.Round(v*100) / 100
	if !isFinite(r) {
		return v
	}
	return r
}

// roundRatioDown rounds a failing contrast ratio to two decimal places without
// rounding up to or past required.
func roundRatioDown(ratio, required float64) float64 {
	if !isFinite(ratio) {
		return 1
	}
	rounded := round2(ratio)
	if isFinite(required) && ratio < required && rounded >= required {
		rounded = math.Floor(ratio*100) / 100
		if rounded >= required {
			rounded = round2(required - 0.01)
		}
	}
	if rounded < 1 {
		return 1
	}
	return rounded
}

// formatRatio formats a contrast ratio with one decimal place when the
// hundredths digit is zero, and two decimal places otherwise.
func formatRatio(v float64) string {
	if !isFinite(v) {
		return "1.0"
	}
	rounded := round2(v)
	if math.Abs(rounded*10-math.Round(rounded*10)) < 1e-9 {
		return fmt.Sprintf("%.1f", rounded)
	}
	return fmt.Sprintf("%.2f", rounded)
}

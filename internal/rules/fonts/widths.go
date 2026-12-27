package fonts

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"math"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// widthTolerance is the ISO 14289-1:2014 7.21.5 / Matterhorn 31-016 threshold
// (1 unit in 1/1000 text space), with a tiny epsilon so exact 1.0 differences
// do not trigger from binary floating-point rounding.
const widthTolerance = 1.0 + 1e-9

// GlyphWidths implements ISO 14289-1:2014, 7.21.5 (Matterhorn 31-016):
// for every embedded font used for rendering (text rendering mode other than 3),
// the glyph width declared in the PDF font dictionary agrees with the width in
// the embedded font program within 1/1000 unit of text space.
func GlyphWidths(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "font-glyph-widths-match", rules.Alone, func(*facts.Element) bool { return false })
	if err != nil {
		return rule.Result{}, err
	}
	fonts, err := doc.Fonts(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	progs, err := doc.FontPrograms(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	stepsLeft := facts.MaxFontProgramSteps
	for _, f := range fonts.List {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		if f.Rendered == facts.Absent || f.Subtype == "Type3" {
			continue
		}
		var a widthAnswer
		switch {
		case f.Subtype == "":
			a = widthAnswer{answer: answer{rule.OutcomeUndecided, cmp.Or(f.Why, facts.WhyUnreadable), "uacheck could not read this font, so it could not compare its glyph widths with the font program.", nil}}
		case f.Program == facts.Absent:
			continue // 7.21.5 applies to embedded fonts; fonts-embedded reports non-embedded ones
		default:
			a, err = judgeWidths(ctx, f, progs[f], &stepsLeft)
			if err != nil {
				return rule.Result{}, err
			}
		}
		emitRenderedAnswer(c, f, a)
	}
	addGaps(c, fonts.Gaps, func(why string) bool { return why != facts.WhyInvisibleFontUnresolved })
	return c.Decided()
}

type widthAnswer struct {
	answer
	page int
}

type widthMismatch struct {
	code      facts.ShownCode
	pdfWidth  float64
	progWidth float64
	diff      float64
	page      int
}

func judgeWidths(ctx context.Context, f *facts.Font, info *facts.FontProgramInfo, stepsLeft *int) (widthAnswer, error) {
	undecided := func(code, msg string, page int, vals map[string]any) widthAnswer {
		return widthAnswer{answer: answer{rule.OutcomeUndecided, code, msg, vals}, page: page}
	}
	if f.Program == facts.Unknown || info == nil || info.ProgramState != facts.Present {
		why := cmp.Or(f.Why, facts.WhyProgramUnreadable)
		if info != nil && info.ProgramWhy != "" {
			why = info.ProgramWhy
		}
		return undecided(why, programUnreadMessage("font", why), 0, nil), nil
	}
	if f.Subtype == "Type0" {
		if !info.WModeKnown {
			why := cmp.Or(info.WModeWhy, facts.WhyCMapUnreadable)
			return undecided(why, "uacheck could not determine the writing mode of this composite font, so it did not compare its glyph widths.", 0, nil), nil
		}
		if info.WMode == 1 {
			return undecided(facts.WhyVerticalFontMetrics, "This composite font uses vertical writing mode, whose vertical glyph metrics (DW2 and W2) uacheck does not compare.", 0, nil), nil
		}
	}
	if info.WidthsState != facts.Present {
		why := cmp.Or(info.WidthsWhy, facts.WhyWidthsInvalid)
		msg := "The glyph width entries in the PDF dictionary of this font could not be read or are invalid."
		if why == facts.WhyWidthsLimit {
			msg = "The glyph width arrays of the fonts in this document exceed the limit that uacheck reads."
		}
		return undecided(why, msg, 0, nil), nil
	}

	var firstDefinite, firstUncertain *widthMismatch
	definiteCount, uncertainCount := 0, 0
	var undecidedCode, undecidedMsg string
	undecidedPage := 0
	var undecidedVals map[string]any

	for i, code := range info.Codes {
		if i&1023 == 0 {
			if err := ctx.Err(); err != nil {
				return widthAnswer{}, err
			}
		}
		if code.Rendered == facts.Absent {
			continue
		}
		if *stepsLeft--; *stepsLeft < 0 {
			*stepsLeft = 0
			return undecided(facts.WhyWidthsLimit, "Comparing glyph widths across the fonts in this document exceeded the resource limit that uacheck reads.", code.RenderedPage, nil), nil
		}
		g, err := info.ResolveGlyph(ctx, f, code, stepsLeft)
		if err != nil {
			return widthAnswer{}, err
		}
		if !g.Known {
			if undecidedCode == "" {
				undecidedCode = cmp.Or(g.Why, facts.WhyProgramUnreadable)
				undecidedMsg = glyphWidthUndecidedMessage(undecidedCode)
				undecidedPage = code.RenderedPage
				undecidedVals = map[string]any{"code": formatCharCode(code)}
			}
			continue
		}
		progWidth, pWhy := info.ProgramWidth1000(g)
		if pWhy != "" {
			if undecidedCode == "" {
				undecidedCode = pWhy
				undecidedMsg = glyphWidthUndecidedMessage(pWhy)
				undecidedPage = code.RenderedPage
				undecidedVals = map[string]any{"code": formatCharCode(code)}
			}
			continue
		}
		pdfWidth, wWhy := info.PDFWidth(f, code, g.CID)
		if wWhy != "" {
			if undecidedCode == "" {
				undecidedCode = wWhy
				undecidedMsg = glyphWidthUndecidedMessage(wWhy)
				undecidedPage = code.RenderedPage
				undecidedVals = map[string]any{"code": formatCharCode(code)}
			}
			continue
		}
		if diff := math.Abs(pdfWidth - progWidth); diff > widthTolerance {
			m := &widthMismatch{code: code, pdfWidth: pdfWidth, progWidth: progWidth, diff: diff, page: code.RenderedPage}
			if code.Rendered == facts.Present {
				definiteCount++
				if firstDefinite == nil {
					firstDefinite = m
				}
			} else {
				uncertainCount++
				if firstUncertain == nil {
					firstUncertain = m
				}
			}
		}
	}

	if firstDefinite != nil {
		return widthAnswer{
			answer: answer{
				outcome: rule.OutcomeFail,
				code:    "glyph-width-mismatch",
				message: "At least one rendered glyph of this embedded font has a width in the PDF font dictionary that differs from the embedded font program by more than 1/1000 unit.",
				values:  mismatchValues(firstDefinite, definiteCount),
			},
			page: firstDefinite.page,
		}, nil
	}
	if firstUncertain != nil {
		return undecided(
			facts.WhyFontUse,
			"A glyph of this embedded font has a width in the PDF font dictionary that differs from the embedded font program by more than 1/1000 unit, but uacheck does not know whether a page or annotation renders it visibly.",
			firstUncertain.page,
			mismatchValues(firstUncertain, uncertainCount),
		), nil
	}
	if undecidedCode != "" {
		return undecided(undecidedCode, undecidedMsg, undecidedPage, undecidedVals), nil
	}
	if info.UnreadRendered != facts.Absent {
		msg := "uacheck could not separate all rendered character codes of this font, so it could not check all glyph widths."
		if info.UnreadRenderedWhy == facts.WhyFontUse {
			msg = "Glyphs of a Type 3 font or an unverified drawing may render other text with this font, so uacheck could not check all glyph widths."
		}
		return undecided(info.UnreadRenderedWhy, msg, info.UnreadRenderedPage, nil), nil
	}
	return widthAnswer{answer: answer{outcome: rule.OutcomePass}}, nil
}

func mismatchValues(m *widthMismatch, count int) map[string]any {
	return map[string]any{
		"code":           formatCharCode(m.code),
		"pdf_width":      roundMetric(m.pdfWidth),
		"program_width":  roundMetric(m.progWidth),
		"difference":     roundMetric(m.diff),
		"mismatch_count": count,
	}
}

func roundMetric(v float64) float64 {
	return math.Round(v*1000) / 1000
}

func formatCharCode(c facts.ShownCode) string {
	return fmt.Sprintf("0x%0*x", 2*int(c.Width), c.Value)
}

func glyphWidthUndecidedMessage(why string) string {
	switch why {
	case facts.WhyProgramUnsupported:
		return "A rendered glyph of this embedded font uses a font program feature that uacheck does not read, so its width could not be verified."
	case facts.WhyProgramMalformed:
		return "The embedded font program is malformed for a rendered glyph, so its width could not be verified."
	case facts.WhyProgramLimit:
		return "Reading the embedded font program for a rendered glyph exceeded uacheck's resource limit."
	case facts.WhyGlyphMissing:
		return "A rendered glyph is absent from the embedded font program, so its width could not be compared."
	case facts.WhyFontMatrixMissing:
		return "The embedded Type 1 font program has no FontMatrix, so glyph widths could not be scaled to text space."
	case facts.WhyCMapPredefined:
		return "This composite font uses a predefined CMap other than Identity-H or Identity-V, whose code-to-CID mapping uacheck does not carry."
	case facts.WhyCMapUnreadable, facts.WhyCMapLimit:
		return "The Encoding CMap of this composite font could not be read, so glyph widths could not be verified."
	case facts.WhyCIDToGIDMapInvalid, facts.WhyCIDToGIDMapLimit:
		return "The CIDToGIDMap of this TrueType CIDFont could not be read or is invalid, so glyph widths could not be verified."
	case facts.WhyTrueTypeCMapMissing:
		return "The embedded TrueType font program has no usable cmap subtable for this font's encoding, so glyph widths could not be verified."
	case facts.WhyTrueTypeEncodingMissing:
		return "This non-symbolic TrueType font has no Encoding entry, so ISO 32000-1 does not define how to map its character codes to glyphs for width comparison."
	case facts.WhySymbolicEncodingConflict:
		return "This symbolic TrueType font declares an Encoding entry, which contradicts ISO 32000-1 9.6.6.4, so glyph widths could not be verified."
	case facts.WhyGlyphUnicodeUnknown:
		return "A rendered glyph name is in the Adobe Glyph List, but uacheck does not carry its Unicode value for TrueType cmap lookup."
	default:
		return "uacheck could not resolve a rendered glyph in the embedded font program, so its width could not be verified."
	}
}

func emitRenderedAnswer(c *rules.Check, f *facts.Font, a widthAnswer) {
	if a.outcome == "" {
		return
	}
	if a.outcome == rule.OutcomePass {
		c.Pass()
		return
	}
	var target rule.Target = f
	if a.page != 0 {
		target = f.OnPage(a.page)
	}
	switch a.outcome {
	case rule.OutcomeUndecided:
		c.Undecided(target, a.code, a.message)
	default:
		c.Fail(target, a.code, a.message)
	}
	values := map[string]any{"font_type": rule.EscapeName(f.Subtype), "pages": f.Pages[:min(len(f.Pages), 10)], "page_count": len(f.Pages)}
	maps.Copy(values, a.values)
	c.Observed(values)
}

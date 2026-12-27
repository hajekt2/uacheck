package fonts

import (
	"cmp"
	"context"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/fontprog"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

const maxReportedMissingCodes = 10

// UsedGlyphs implements ISO 14289-1:2014, 7.21.4.1 (Matterhorn 31-011):
// every embedded font used for visible text (text rendering mode other than 3),
// except Type 3 fonts, defines a glyph in its embedded font program for every
// character code rendered with it.
func UsedGlyphs(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "embedded-font-contains-used-glyphs", rules.Alone, func(*facts.Element) bool { return false })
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
			a = widthAnswer{answer: answer{rule.OutcomeUndecided, cmp.Or(f.Why, facts.WhyUnreadable), "uacheck could not read this font, so it could not check whether its embedded font program contains all rendered glyphs.", nil}}
		case f.Program == facts.Absent:
			continue // 7.21.4.1: fonts-embedded reports non-embedded fonts
		default:
			a, err = judgeUsedGlyphs(ctx, f, progs[f], &stepsLeft)
			if err != nil {
				return rule.Result{}, err
			}
		}
		emitRenderedAnswer(c, f, a)
	}
	addGaps(c, fonts.Gaps, func(why string) bool { return why != facts.WhyInvisibleFontUnresolved })
	return c.Decided()
}

func judgeUsedGlyphs(ctx context.Context, f *facts.Font, info *facts.FontProgramInfo, stepsLeft *int) (widthAnswer, error) {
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

	var definiteSample, uncertainSample []facts.ShownCode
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
			return undecided(facts.WhyProgramLimit, "Checking rendered glyphs across the embedded fonts in this document exceeded the resource limit that uacheck reads.", code.RenderedPage, nil), nil
		}
		g, err := info.ResolveGlyph(ctx, f, code, stepsLeft)
		if err != nil {
			return widthAnswer{}, err
		}
		if !g.Known {
			if undecidedCode == "" {
				undecidedCode = cmp.Or(g.Why, facts.WhyProgramUnreadable)
				undecidedMsg = usedGlyphUndecidedMessage(undecidedCode)
				undecidedPage = code.RenderedPage
				undecidedVals = map[string]any{"code": formatCharCode(code)}
			}
			continue
		}
		if isGlyphMissing(f, g) {
			if code.Rendered == facts.Present {
				definiteCount++
				if len(definiteSample) < maxReportedMissingCodes {
					definiteSample = append(definiteSample, code)
				}
			} else {
				uncertainCount++
				if len(uncertainSample) < maxReportedMissingCodes {
					uncertainSample = append(uncertainSample, code)
				}
			}
			continue
		}
		// For SFNT programs (TrueType / CIDFontType2 / OpenType), also verify
		// that the resolved glyph has valid loca/glyf (or CFF) outline bounds,
		// not merely gid < maxp.numGlyphs.
		if info.SFNT != nil && !g.IsNotdef {
			if oWhy := info.CheckSFNTGlyphOutline(g.GID); oWhy != "" {
				if undecidedCode == "" {
					undecidedCode = oWhy
					undecidedMsg = usedGlyphUndecidedMessage(oWhy)
					undecidedPage = code.RenderedPage
					undecidedVals = map[string]any{"code": formatCharCode(code)}
				}
			}
		}
	}

	if definiteCount > 0 {
		return widthAnswer{
			answer: answer{
				outcome: rule.OutcomeFail,
				code:    "glyph-missing-from-program",
				message: "At least one glyph used for visible text is missing from the embedded font program.",
				values:  shownCodeValues(definiteSample, definiteCount),
			},
			page: definiteSample[0].RenderedPage,
		}, nil
	}
	if uncertainCount > 0 {
		return undecided(
			facts.WhyFontUse,
			"A glyph referenced in a pattern, soft mask, or unverified drawing is missing from this embedded font program, and uacheck does not know whether a page or annotation renders it visibly.",
			uncertainSample[0].RenderedPage,
			shownCodeValues(uncertainSample, uncertainCount),
		), nil
	}
	if undecidedCode != "" {
		return undecided(undecidedCode, undecidedMsg, undecidedPage, undecidedVals), nil
	}
	if info.UnreadRendered != facts.Absent {
		msg := "uacheck could not separate all rendered character codes of this font, so it could not check whether all rendered glyphs exist in the embedded font program."
		if info.UnreadRenderedWhy == facts.WhyFontUse {
			msg = "Glyphs of a Type 3 font or an unverified drawing may render other text with this font, so uacheck could not check whether all rendered glyphs exist in the embedded font program."
		}
		return undecided(info.UnreadRenderedWhy, msg, info.UnreadRenderedPage, nil), nil
	}
	return widthAnswer{answer: answer{outcome: rule.OutcomePass}}, nil
}

// isGlyphMissing reports whether a resolved glyph is absent from the embedded font
// program (as opposed to an explicit reference to .notdef or CID 0, which 7.21.8
// no-notdef-glyph-referenced reports).
func isGlyphMissing(f *facts.Font, g facts.GlyphResolution) bool {
	if g.Missing {
		return true
	}
	if !g.IsNotdef {
		return false
	}
	switch f.Subtype {
	case "Type1", "MMType1":
		// ResolveGlyph sets Missing=true whenever a non-.notdef name is absent;
		// IsNotdef without Missing is an explicit .notdef encoding entry.
		return false
	case "Type0":
		// Explicit CID 0 is .notdef; a non-zero CID mapping to GID 0 (or past the
		// end of CIDToGIDMap) has no glyph in the embedded font program.
		return g.CID != 0
	case "TrueType":
		if f.Symbolic == facts.Absent {
			// Explicit .notdef in Encoding is 7.21.8; any other glyph name that
			// resolved to GID 0 is absent from the embedded font program.
			return g.Name != "" && g.Name != fontprog.NotdefName
		}
		// Symbolic TrueType code unmapped (GID 0) in cmap.
		return true
	}
	return false
}

func usedGlyphUndecidedMessage(why string) string {
	switch why {
	case facts.WhyProgramUnsupported:
		return "A rendered glyph of this embedded font uses a font program feature that uacheck does not read, so its presence could not be verified."
	case facts.WhyProgramMalformed:
		return "The embedded font program is malformed for a rendered glyph, so its presence could not be verified."
	case facts.WhyProgramLimit:
		return "Reading the embedded font program for a rendered glyph exceeded uacheck's resource limit."
	case facts.WhyCMapPredefined:
		return "This composite font uses a predefined CMap other than Identity-H or Identity-V, whose code-to-CID mapping uacheck does not carry."
	case facts.WhyCMapUnreadable, facts.WhyCMapLimit:
		return "The Encoding CMap of this composite font could not be read, so rendered glyph presence could not be verified."
	case facts.WhyCIDToGIDMapInvalid, facts.WhyCIDToGIDMapLimit:
		return "The CIDToGIDMap of this TrueType CIDFont could not be read or is invalid, so rendered glyph presence could not be verified."
	case facts.WhyTrueTypeCMapMissing:
		return "The embedded TrueType font program has no usable cmap subtable for this font's encoding, so rendered glyph presence could not be verified."
	case facts.WhyTrueTypeEncodingMissing:
		return "This non-symbolic TrueType font has no Encoding entry, so ISO 32000-1 does not define how to map its character codes to glyphs."
	case facts.WhySymbolicEncodingConflict:
		return "This symbolic TrueType font declares an Encoding entry, which contradicts ISO 32000-1 9.6.6.4, so rendered glyph presence could not be verified."
	case facts.WhyGlyphUnicodeUnknown:
		return "A rendered glyph name is in the Adobe Glyph List, but uacheck does not carry its Unicode value for TrueType cmap lookup."
	default:
		return "uacheck could not resolve a rendered glyph in the embedded font program, so its presence could not be verified."
	}
}

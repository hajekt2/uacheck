package fonts

import (
	"cmp"
	"context"
	"maps"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

const maxReportedNotdefCodes = 10

// NoNotdefGlyph implements ISO 14289-1:2014, 7.21.8 (Matterhorn 31-030):
// no text-showing operator in any content stream, regardless of text rendering mode,
// references the .notdef glyph.
func NoNotdefGlyph(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "no-notdef-glyph-referenced", rules.Alone, func(*facts.Element) bool { return false })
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
		if f.Used == facts.Absent {
			continue
		}
		a := notdefAnswer{answer: answer{rule.OutcomeUndecided, cmp.Or(f.Why, facts.WhyUnreadable), "uacheck could not read this font, so it does not know whether its text references the .notdef glyph.", nil}}
		if f.Subtype != "" && progs[f] != nil {
			a, err = judgeNotdef(ctx, f, progs[f], &stepsLeft)
			if err != nil {
				return rule.Result{}, err
			}
		}
		target := f.InAnyMode()
		if a.page != 0 {
			target = f.OnPage(a.page)
		}
		switch a.outcome {
		case rule.OutcomePass:
			c.Pass()
			continue
		case rule.OutcomeUndecided:
			c.Undecided(target, a.code, a.message)
		default:
			c.Fail(target, a.code, a.message)
		}
		values := map[string]any{"pages": f.UsedOn[:min(len(f.UsedOn), 10)], "page_count": len(f.UsedOn)}
		if f.Rendered == facts.Absent {
			values["only_invisible_text"] = true
		}
		maps.Copy(values, a.values)
		c.Observed(values)
	}
	addGaps(c, fonts.Gaps, func(string) bool { return true })
	return c.Decided()
}

type notdefAnswer struct {
	answer
	page int
}

func judgeNotdef(ctx context.Context, f *facts.Font, info *facts.FontProgramInfo, stepsLeft *int) (notdefAnswer, error) {
	var definiteSample, uncertainSample []facts.ShownCode
	definiteCount, uncertainCount := 0, 0
	var undecidedCode, undecidedMsg string
	undecidedPage := 0
	var undecidedVals map[string]any

	for i, code := range info.Codes {
		if i&1023 == 0 {
			if err := ctx.Err(); err != nil {
				return notdefAnswer{}, err
			}
		}
		if *stepsLeft--; *stepsLeft < 0 {
			*stepsLeft = 0
			return notdefAnswer{
				answer: answer{
					outcome: rule.OutcomeUndecided,
					code:    facts.WhyProgramLimit,
					message: "Checking .notdef glyph references across the fonts in this document exceeded the resource limit that uacheck reads.",
				},
				page: code.UsedPage,
			}, nil
		}
		g, err := info.ResolveGlyph(ctx, f, code, stepsLeft)
		if err != nil {
			return notdefAnswer{}, err
		}
		if !g.Known {
			if undecidedCode == "" {
				undecidedCode = cmp.Or(g.Why, facts.WhyProgramUnreadable)
				undecidedMsg = notdefUndecidedMessage(undecidedCode)
				undecidedPage = code.UsedPage
				undecidedVals = map[string]any{"code": formatCharCode(code)}
			}
			continue
		}
		if g.IsNotdef {
			if code.Used == facts.Present {
				definiteCount++
				if len(definiteSample) < maxReportedNotdefCodes {
					definiteSample = append(definiteSample, code)
				}
			} else {
				uncertainCount++
				if len(uncertainSample) < maxReportedNotdefCodes {
					uncertainSample = append(uncertainSample, code)
				}
			}
		}
	}

	if definiteCount > 0 {
		return notdefAnswer{
			answer: answer{
				outcome: rule.OutcomeFail,
				code:    "notdef-glyph-referenced",
				message: "Text shown with this font references the .notdef glyph (or a glyph absent from the font program), which ISO 14289-1 7.21.8 forbids regardless of text rendering mode.",
				values:  shownCodeValues(definiteSample, definiteCount),
			},
			page: definiteSample[0].UsedPage,
		}, nil
	}
	if uncertainCount > 0 {
		return notdefAnswer{
			answer: answer{
				outcome: rule.OutcomeUndecided,
				code:    facts.WhyFontUse,
				message: "Text in a pattern, soft mask, or unverified drawing references the .notdef glyph with this font, and uacheck does not know whether a page or annotation paints it.",
				values:  shownCodeValues(uncertainSample, uncertainCount),
			},
			page: uncertainSample[0].UsedPage,
		}, nil
	}
	if undecidedCode != "" {
		return notdefAnswer{
			answer: answer{
				outcome: rule.OutcomeUndecided,
				code:    undecidedCode,
				message: undecidedMsg,
				values:  undecidedVals,
			},
			page: undecidedPage,
		}, nil
	}
	if info.UnreadUsed != facts.Absent {
		msg := "uacheck could not separate all character codes of text in this font, so it does not know whether any code references the .notdef glyph."
		if info.UnreadUsedWhy == facts.WhyFontUse {
			msg = "Glyphs of a Type 3 font may show other text with this font, so uacheck does not know whether any code references the .notdef glyph."
		}
		return notdefAnswer{
			answer: answer{
				outcome: rule.OutcomeUndecided,
				code:    info.UnreadUsedWhy,
				message: msg,
			},
			page: info.UnreadUsedPage,
		}, nil
	}
	return notdefAnswer{answer: answer{outcome: rule.OutcomePass}}, nil
}

func shownCodeValues(sample []facts.ShownCode, total int) map[string]any {
	first := make([]string, 0, len(sample))
	for _, c := range sample {
		first = append(first, formatCharCode(c))
	}
	return map[string]any{"codes": first, "code_count": total}
}

func notdefUndecidedMessage(why string) string {
	switch why {
	case facts.WhyNoProgram, facts.WhyNoDescriptor, facts.WhyNoDescendant, facts.WhyOtherProgram:
		return "This font is not embedded, so uacheck cannot check whether all referenced character codes resolve to glyphs other than .notdef."
	case facts.WhyProgramUnsupported:
		return "The embedded font program uses a format feature that uacheck does not read, so .notdef references could not be checked."
	case facts.WhyProgramMalformed:
		return "The embedded font program is malformed, so .notdef references could not be checked."
	case facts.WhyProgramLimit:
		return "The embedded font program exceeds the size or resource limit that uacheck reads, so .notdef references could not be checked."
	case facts.WhyCMapPredefined:
		return "This composite font uses a predefined CMap other than Identity-H or Identity-V, whose code-to-CID mapping uacheck does not carry."
	case facts.WhyCMapUnreadable, facts.WhyCMapLimit:
		return "The Encoding CMap of this composite font could not be read, so .notdef references could not be checked."
	case facts.WhyCIDToGIDMapInvalid, facts.WhyCIDToGIDMapLimit:
		return "The CIDToGIDMap of this TrueType CIDFont could not be read or is invalid, so .notdef references could not be checked."
	case facts.WhyTrueTypeCMapMissing:
		return "The embedded TrueType font program has no usable cmap subtable for this font's encoding, so .notdef references could not be checked."
	case facts.WhyTrueTypeEncodingMissing:
		return "This non-symbolic TrueType font has no Encoding entry, so ISO 32000-1 does not define how to map its character codes to glyphs."
	case facts.WhySymbolicEncodingConflict:
		return "This symbolic TrueType font declares an Encoding entry, which contradicts ISO 32000-1 9.6.6.4, so .notdef references could not be checked."
	case facts.WhyGlyphUnicodeUnknown:
		return "A referenced glyph name is in the Adobe Glyph List, but uacheck does not carry its Unicode value for TrueType cmap lookup."
	default:
		return "uacheck could not resolve a referenced character code to its glyph, so .notdef references could not be checked."
	}
}

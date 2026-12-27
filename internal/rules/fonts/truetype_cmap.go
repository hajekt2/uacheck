package fonts

import (
	"cmp"
	"context"
	"fmt"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/fontprog"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

const maxReportedCMaps = 10

// NonSymbolicCMap implements ISO 14289-1:2014, 7.21.6 (Matterhorn 31-017):
// every embedded non-symbolic TrueType font used for visible text contains at
// least one non-symbolic cmap subtable: (3,1) Microsoft Unicode or (1,0)
// Macintosh Roman.
func NonSymbolicCMap(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "non-symbolic-truetype-has-non-symbolic-cmap", rules.Alone, func(*facts.Element) bool { return false })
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
	for _, f := range fonts.List {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		if f.Rendered == facts.Absent {
			continue
		}
		var a widthAnswer
		switch {
		case f.Subtype == "":
			a = widthAnswer{answer: answer{rule.OutcomeUndecided, cmp.Or(f.Why, facts.WhyUnreadable), "uacheck could not read the type of this font, so it does not know whether it is a TrueType font.", nil}}
		case f.Subtype != "TrueType":
			continue
		case f.Symbolic == facts.Present:
			continue
		case f.Program == facts.Absent:
			continue // fonts-embedded reports non-embedded fonts
		default:
			a = judgeNonSymbolicCMap(f, progs[f])
		}
		emitRenderedAnswer(c, f, a)
	}
	addGaps(c, fonts.Gaps, func(why string) bool { return why != facts.WhyInvisibleFontUnresolved })
	return c.Decided()
}

const ottoDeclaredTrueTypeMsg = "This font declares Subtype TrueType, but its embedded OpenType program contains PostScript outlines rather than TrueType outlines, so TrueType cmap rules could not be decided."

func judgeNonSymbolicCMap(f *facts.Font, info *facts.FontProgramInfo) widthAnswer {
	if f.Program == facts.Unknown || info == nil || info.ProgramState != facts.Present || info.SFNT == nil {
		why := cmp.Or(f.Why, facts.WhyProgramUnreadable)
		if info != nil && info.ProgramWhy != "" {
			why = info.ProgramWhy
		}
		return widthAnswer{answer: answer{rule.OutcomeUndecided, why, programUnreadMessage("TrueType font", why), nil}}
	}
	if info.SFNT.IsOTTO() {
		return widthAnswer{answer: answer{rule.OutcomeUndecided, facts.WhyTrueTypeCFFProgram, ottoDeclaredTrueTypeMsg, nil}}
	}
	cmaps, why := info.TrueTypeCMaps()
	if why != "" {
		return widthAnswer{answer: answer{rule.OutcomeUndecided, why, programUnreadMessage("TrueType font", why), nil}}
	}
	hasInvalidMatch := false
	hasOtherNonSymbol := false
	hasMalformedOther := false
	for _, cm := range cmaps {
		switch {
		case (cm.Platform == 3 && cm.Encoding == 1) || (cm.Platform == 1 && cm.Encoding == 0):
			if cm.FormatValid {
				return widthAnswer{answer: answer{outcome: rule.OutcomePass}}
			}
			hasInvalidMatch = true
		case (cm.Platform == 3 && cm.Encoding == 0) || (cm.Platform == 0 && cm.Encoding == 5):
			// (3,0) is Microsoft Symbol; (0,5) is Unicode Variation Sequences only.
		default:
			// Platform 0 Unicode, (3,10) Microsoft full Unicode, or other platform/
			// encoding cmaps such as (1,1)/(3,2): ISO 32000-1 9.6.6.4 names only
			// (3,1) and (1,0), so do not guess pass or fail.
			if cm.FormatValid {
				hasOtherNonSymbol = true
			} else {
				hasMalformedOther = true
			}
		}
	}
	if hasInvalidMatch || hasMalformedOther {
		return widthAnswer{answer: answer{rule.OutcomeUndecided, facts.WhyProgramMalformed, "A cmap subtable of this TrueType font is truncated or malformed.", cmapValues(cmaps)}}
	}
	if hasOtherNonSymbol {
		return widthAnswer{answer: answer{rule.OutcomeUndecided, facts.WhyTrueTypeOtherCMap, "The embedded program of this non-symbolic TrueType font has neither Microsoft Unicode (3,1) nor Macintosh Roman (1,0), and ISO 32000-1 9.6.6.4 does not settle whether its other cmap subtables count as non-symbolic.", cmapValues(cmaps)}}
	}
	if f.Symbolic == facts.Unknown {
		return widthAnswer{answer: answer{rule.OutcomeUndecided, f.SymbolicWhy, "The embedded program of this TrueType font has neither a (3,1) nor a (1,0) cmap subtable, and uacheck does not know whether the font is symbolic, because " + unclear[f.SymbolicWhy] + ".", cmapValues(cmaps)}}
	}
	if f.Rendered == facts.Unknown {
		return widthAnswer{answer: answer{rule.OutcomeUndecided, facts.WhyFontUse, "The embedded program of this non-symbolic TrueType font has neither a Microsoft Unicode (3,1) nor a Macintosh Roman (1,0) cmap subtable, and uacheck does not know whether a page or annotation renders it visibly.", cmapValues(cmaps)}}
	}
	return widthAnswer{answer: answer{
		outcome: rule.OutcomeFail,
		code:    "non-symbolic-cmap-missing",
		message: "The embedded program of this non-symbolic TrueType font has neither a Microsoft Unicode (3,1) nor a Macintosh Roman (1,0) cmap subtable.",
		values:  cmapValues(cmaps),
	}}
}

// NonSymbolicGlyphLookup implements ISO 14289-1:2014, 7.21.6 (Matterhorn 31-018):
// every glyph of an embedded non-symbolic TrueType font used for visible text
// must be found through its (3,1) or (1,0) cmap subtable, without relying on the
// post table.
func NonSymbolicGlyphLookup(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "non-symbolic-truetype-glyphs-in-cmap", rules.Alone, func(*facts.Element) bool { return false })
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
		if f.Rendered == facts.Absent {
			continue
		}
		var a widthAnswer
		switch {
		case f.Subtype == "":
			a = widthAnswer{answer: answer{rule.OutcomeUndecided, cmp.Or(f.Why, facts.WhyUnreadable), "uacheck could not read the type of this font, so it does not know whether it is a TrueType font.", nil}}
		case f.Subtype != "TrueType":
			continue
		case f.Symbolic == facts.Present:
			continue
		case f.Program == facts.Absent:
			continue // fonts-embedded reports non-embedded fonts
		default:
			a, err = judgeNonSymbolicGlyphLookup(ctx, f, progs[f], &stepsLeft)
			if err != nil {
				return rule.Result{}, err
			}
		}
		emitRenderedAnswer(c, f, a)
	}
	addGaps(c, fonts.Gaps, func(why string) bool { return why != facts.WhyInvisibleFontUnresolved })
	return c.Decided()
}

func judgeNonSymbolicGlyphLookup(ctx context.Context, f *facts.Font, info *facts.FontProgramInfo, stepsLeft *int) (widthAnswer, error) {
	undecided := func(code, msg string, page int, vals map[string]any) widthAnswer {
		return widthAnswer{answer: answer{rule.OutcomeUndecided, code, msg, vals}, page: page}
	}
	if f.Symbolic == facts.Unknown {
		return undecided(f.SymbolicWhy, "uacheck does not know whether this TrueType font is non-symbolic, because "+unclear[f.SymbolicWhy]+".", 0, nil), nil
	}
	if f.Program == facts.Unknown || info == nil || info.ProgramState != facts.Present || info.SFNT == nil {
		why := cmp.Or(f.Why, facts.WhyProgramUnreadable)
		if info != nil && info.ProgramWhy != "" {
			why = info.ProgramWhy
		}
		return undecided(why, programUnreadMessage("TrueType font", why), 0, nil), nil
	}
	if info.SFNT.IsOTTO() {
		return undecided(facts.WhyTrueTypeCFFProgram, ottoDeclaredTrueTypeMsg, 0, nil), nil
	}
	// If the font has no (3,1) or (1,0) cmap at all, return undecided here so
	// non-symbolic-truetype-has-non-symbolic-cmap (31-017) reports the missing cmap.
	cmaps, why := info.TrueTypeCMaps()
	if why != "" {
		return undecided(why, programUnreadMessage("TrueType font", why), 0, nil), nil
	}
	hasNonSymbolic := false
	for _, cm := range cmaps {
		if (cm.Platform == 3 && cm.Encoding == 1) || (cm.Platform == 1 && cm.Encoding == 0) {
			hasNonSymbolic = true
			break
		}
	}
	if !hasNonSymbolic {
		return undecided(facts.WhyTrueTypeCMapMissing, "The embedded TrueType font program has neither a (3,1) nor a (1,0) cmap subtable, so uacheck cannot look up rendered glyphs through a non-symbolic cmap.", 0, cmapValues(cmaps)), nil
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
			return undecided(facts.WhyProgramLimit, "Checking TrueType cmap glyph lookups across the fonts in this document exceeded the resource limit that uacheck reads.", code.RenderedPage, nil), nil
		}
		g := info.LookupNonSymbolicTrueTypeCMap(code)
		if !g.Known {
			if undecidedCode == "" {
				undecidedCode = cmp.Or(g.Why, facts.WhyProgramUnreadable)
				undecidedMsg = cmapLookupUndecidedMessage(undecidedCode)
				undecidedPage = code.RenderedPage
				undecidedVals = map[string]any{"code": formatCharCode(code)}
			}
			continue
		}
		if g.Name == fontprog.NotdefName {
			// Explicit .notdef in Encoding is reported by 7.21.8 (31-030).
			continue
		}
		if g.Missing || g.IsNotdef {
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
		}
	}

	if definiteCount > 0 {
		return widthAnswer{
			answer: answer{
				outcome: rule.OutcomeFail,
				code:    "glyph-not-in-cmap",
				message: "At least one glyph of this non-symbolic TrueType font used for visible text cannot be found through its cmap subtable.",
				values:  shownCodeValues(definiteSample, definiteCount),
			},
			page: definiteSample[0].RenderedPage,
		}, nil
	}
	if uncertainCount > 0 {
		return undecided(
			facts.WhyFontUse,
			"A glyph of this non-symbolic TrueType font used in a pattern, soft mask, or unverified drawing cannot be found through its cmap subtable, and uacheck does not know whether a page or annotation renders it visibly.",
			uncertainSample[0].RenderedPage,
			shownCodeValues(uncertainSample, uncertainCount),
		), nil
	}
	if undecidedCode != "" {
		return undecided(undecidedCode, undecidedMsg, undecidedPage, undecidedVals), nil
	}
	if info.UnreadRendered != facts.Absent {
		msg := "uacheck could not separate all rendered character codes of this TrueType font, so it could not verify all cmap glyph lookups."
		if info.UnreadRenderedWhy == facts.WhyFontUse {
			msg = "Glyphs of a Type 3 font or an unverified drawing may render other text with this TrueType font, so uacheck could not verify all cmap glyph lookups."
		}
		return undecided(info.UnreadRenderedWhy, msg, info.UnreadRenderedPage, nil), nil
	}
	return widthAnswer{answer: answer{outcome: rule.OutcomePass}}, nil
}

// DifferencesUnicodeCMap implements ISO 14289-1:2014, 7.21.6 (Matterhorn 31-023):
// an embedded non-symbolic TrueType font whose Encoding dictionary contains a
// Differences array must contain a Microsoft Unicode (3,1) cmap subtable.
func DifferencesUnicodeCMap(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "non-symbolic-truetype-differences-unicode-cmap", rules.Alone, func(*facts.Element) bool { return false })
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
	for _, f := range fonts.List {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		if f.Used == facts.Absent {
			continue
		}
		var a answer
		switch f.Subtype {
		case "":
			a = answer{rule.OutcomeUndecided, cmp.Or(f.Why, facts.WhyUnreadable), "uacheck could not read the type of this font, so it does not know whether it is a TrueType font.", nil}
		case "TrueType":
			a = judgeDifferencesUnicodeCMap(f, progs[f])
		}
		emitFontAnswer(c, f, a, 0)
	}
	addGaps(c, fonts.Gaps, func(string) bool { return true })
	return c.Decided()
}

func judgeDifferencesUnicodeCMap(f *facts.Font, info *facts.FontProgramInfo) answer {
	e := f.Encoding
	switch {
	case f.Symbolic == facts.Present:
		return answer{}
	case e.Differences == facts.Unknown:
		return answer{rule.OutcomeUndecided, cmp.Or(e.NamesWhy, e.Why, facts.WhyUnreadable), unreadEncoding, nil}
	case info != nil && info.SimpleEncodingState == facts.Unknown:
		return answer{rule.OutcomeUndecided, cmp.Or(info.SimpleEncodingWhy, facts.WhyUnknownEncoding), unreadEncoding, nil}
	case e.Differences == facts.Absent:
		if info != nil && info.DifferencesWhy != "" {
			return answer{rule.OutcomeUndecided, info.DifferencesWhy, unreadEncoding, nil}
		}
		return answer{}
	case f.Program == facts.Absent:
		return answer{} // not embedded; fonts-embedded reports non-embedded visible fonts
	}
	if f.Program == facts.Unknown || info == nil || info.ProgramState != facts.Present || info.SFNT == nil {
		why := cmp.Or(f.Why, facts.WhyProgramUnreadable)
		if info != nil && info.ProgramWhy != "" {
			why = info.ProgramWhy
		}
		return answer{rule.OutcomeUndecided, why, programUnreadMessage("TrueType font", why), nil}
	}
	if info.SFNT.IsOTTO() {
		return answer{rule.OutcomeUndecided, facts.WhyTrueTypeCFFProgram, ottoDeclaredTrueTypeMsg, nil}
	}
	cmaps, why := info.TrueTypeCMaps()
	if why != "" {
		return answer{rule.OutcomeUndecided, why, programUnreadMessage("TrueType font", why), nil}
	}
	hasInvalid31 := false
	for _, cm := range cmaps {
		if cm.Platform == 3 && cm.Encoding == 1 {
			if cm.FormatValid {
				return answer{outcome: rule.OutcomePass}
			}
			hasInvalid31 = true
		}
	}
	if hasInvalid31 {
		return answer{rule.OutcomeUndecided, facts.WhyProgramMalformed, "The Microsoft Unicode (3,1) cmap subtable of this TrueType font is truncated or malformed.", cmapValues(cmaps)}
	}
	msg := "The Encoding of this TrueType font contains a Differences array, but its embedded font program has no Microsoft Unicode (3,1) cmap subtable."
	if f.Symbolic == facts.Unknown {
		msg += " That is wrong for a non-symbolic font, and a symbolic font may have no Encoding at all." + repairs(f)
	}
	return answer{
		outcome: rule.OutcomeFail,
		code:    "unicode-cmap-missing",
		message: msg,
		values:  cmapValues(cmaps),
	}
}

// SymbolicCMap implements ISO 14289-1:2014, 7.21.6 (Matterhorn 31-025):
// an embedded symbolic TrueType font contains at least one cmap subtable.
func SymbolicCMap(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "symbolic-truetype-has-cmap", rules.Alone, func(*facts.Element) bool { return false })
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
	for _, f := range fonts.List {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		if f.Used == facts.Absent {
			continue
		}
		var a answer
		switch f.Subtype {
		case "":
			a = answer{rule.OutcomeUndecided, cmp.Or(f.Why, facts.WhyUnreadable), "uacheck could not read the type of this font, so it does not know whether it is a TrueType font.", nil}
		case "TrueType":
			a = judgeSymbolicCMap(f, progs[f])
		}
		emitFontAnswer(c, f, a, 0)
	}
	addGaps(c, fonts.Gaps, func(string) bool { return true })
	return c.Decided()
}

func judgeSymbolicCMap(f *facts.Font, info *facts.FontProgramInfo) answer {
	if f.Symbolic == facts.Absent || f.Program == facts.Absent {
		return answer{}
	}
	if f.Program == facts.Unknown || info == nil || info.ProgramState != facts.Present || info.SFNT == nil {
		why := cmp.Or(f.Why, facts.WhyProgramUnreadable)
		if info != nil && info.ProgramWhy != "" {
			why = info.ProgramWhy
		}
		return answer{rule.OutcomeUndecided, why, programUnreadMessage("TrueType font", why), nil}
	}
	if info.SFNT.IsOTTO() {
		return answer{rule.OutcomeUndecided, facts.WhyTrueTypeCFFProgram, ottoDeclaredTrueTypeMsg, nil}
	}
	cmaps, why := info.TrueTypeCMaps()
	if why != "" {
		return answer{rule.OutcomeUndecided, why, programUnreadMessage("TrueType font", why), nil}
	}
	if len(cmaps) == 0 {
		if f.Symbolic == facts.Unknown {
			return answer{rule.OutcomeUndecided, f.SymbolicWhy, "The embedded program of this TrueType font contains no cmap subtable, and uacheck does not know whether the font is symbolic, because " + unclear[f.SymbolicWhy] + ".", nil}
		}
		return answer{
			outcome: rule.OutcomeFail,
			code:    "symbolic-cmap-missing",
			message: "The embedded program of this symbolic TrueType font contains no cmap subtable.",
		}
	}
	for _, cm := range cmaps {
		if cm.FormatValid {
			return answer{outcome: rule.OutcomePass}
		}
	}
	return answer{rule.OutcomeUndecided, facts.WhyProgramMalformed, "Every cmap subtable of this symbolic TrueType font is truncated or malformed.", cmapValues(cmaps)}
}

// SymbolicSymbolCMap implements ISO 14289-1:2014, 7.21.6 (Matterhorn 31-026):
// when an embedded symbolic TrueType font has more than one cmap subtable, at
// least one of them must be a Microsoft Symbol (3,0) subtable.
func SymbolicSymbolCMap(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "symbolic-truetype-has-symbol-cmap", rules.Alone, func(*facts.Element) bool { return false })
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
	for _, f := range fonts.List {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		if f.Used == facts.Absent {
			continue
		}
		var a answer
		switch f.Subtype {
		case "":
			a = answer{rule.OutcomeUndecided, cmp.Or(f.Why, facts.WhyUnreadable), "uacheck could not read the type of this font, so it does not know whether it is a TrueType font.", nil}
		case "TrueType":
			a = judgeSymbolicSymbolCMap(f, progs[f])
		}
		emitFontAnswer(c, f, a, 0)
	}
	addGaps(c, fonts.Gaps, func(string) bool { return true })
	return c.Decided()
}

func judgeSymbolicSymbolCMap(f *facts.Font, info *facts.FontProgramInfo) answer {
	if f.Symbolic == facts.Absent || f.Program == facts.Absent {
		return answer{}
	}
	if f.Program == facts.Unknown || info == nil || info.ProgramState != facts.Present || info.SFNT == nil {
		why := cmp.Or(f.Why, facts.WhyProgramUnreadable)
		if info != nil && info.ProgramWhy != "" {
			why = info.ProgramWhy
		}
		return answer{rule.OutcomeUndecided, why, programUnreadMessage("TrueType font", why), nil}
	}
	if info.SFNT.IsOTTO() {
		return answer{rule.OutcomeUndecided, facts.WhyTrueTypeCFFProgram, ottoDeclaredTrueTypeMsg, nil}
	}
	cmaps, why := info.TrueTypeCMaps()
	if why != "" {
		return answer{rule.OutcomeUndecided, why, programUnreadMessage("TrueType font", why), nil}
	}
	switch len(cmaps) {
	case 0:
		return answer{} // left to symbolic-truetype-has-cmap (31-025)
	case 1:
		if cmaps[0].FormatValid {
			return answer{outcome: rule.OutcomePass}
		}
		return answer{rule.OutcomeUndecided, facts.WhyProgramMalformed, "The cmap subtable of this symbolic TrueType font is truncated or malformed.", cmapValues(cmaps)}
	}
	hasInvalid := false
	for _, cm := range cmaps {
		if cm.Platform == 3 && cm.Encoding == 0 {
			if cm.FormatValid {
				return answer{outcome: rule.OutcomePass}
			}
			hasInvalid = true
		} else if !cm.FormatValid {
			hasInvalid = true
		}
	}
	if hasInvalid {
		return answer{rule.OutcomeUndecided, facts.WhyProgramMalformed, "A cmap subtable of this symbolic TrueType font is truncated or malformed.", cmapValues(cmaps)}
	}
	if f.Symbolic == facts.Unknown {
		return answer{rule.OutcomeUndecided, f.SymbolicWhy, "The embedded program of this TrueType font has more than one cmap subtable without a Microsoft Symbol (3,0) subtable, and uacheck does not know whether the font is symbolic, because " + unclear[f.SymbolicWhy] + ".", cmapValues(cmaps)}
	}
	return answer{
		outcome: rule.OutcomeFail,
		code:    "symbol-cmap-missing",
		message: "The embedded program of this symbolic TrueType font has more than one cmap subtable, but none of them is a Microsoft Symbol (3,0) subtable.",
		values:  cmapValues(cmaps),
	}
}

func cmapValues(cmaps []facts.TrueTypeCMap) map[string]any {
	list := make([]string, 0, min(len(cmaps), maxReportedCMaps))
	for _, cm := range cmaps[:min(len(cmaps), maxReportedCMaps)] {
		list = append(list, fmt.Sprintf("(%d,%d)", cm.Platform, cm.Encoding))
	}
	return map[string]any{
		"cmaps":      list,
		"cmap_count": len(cmaps),
	}
}

func cmapLookupUndecidedMessage(why string) string {
	switch why {
	case facts.WhyProgramUnsupported:
		return "The cmap subtable of this non-symbolic TrueType font uses a format that uacheck does not read, so rendered glyph lookups could not be verified."
	case facts.WhyProgramMalformed:
		return "The cmap subtable of this non-symbolic TrueType font is malformed, so rendered glyph lookups could not be verified."
	case facts.WhyProgramLimit:
		return "Reading the embedded TrueType font program exceeded uacheck's resource limit."
	case facts.WhyTrueTypeEncodingMissing:
		return "This non-symbolic TrueType font has no Encoding entry, so ISO 32000-1 does not define how to map its character codes through the cmap."
	case facts.WhyTrueTypeCMapMissing:
		return "The embedded TrueType font program has no non-symbolic cmap subtable, so rendered glyph lookups could not be verified."
	case facts.WhyTrueTypeOtherCMap:
		return "A rendered glyph was not found in the (3,1) or (1,0) cmap subtable, and this TrueType font also carries another Unicode cmap subtable (such as Platform 0 or (3,10)) that ISO 32000-1 9.6.6.4 does not name."
	case facts.WhyGlyphUnicodeUnknown:
		return "A rendered glyph name is in the Adobe Glyph List, but uacheck does not carry its Unicode value for TrueType (3,1) cmap lookup."
	default:
		return "uacheck could not look up a rendered glyph through the cmap of this non-symbolic TrueType font."
	}
}

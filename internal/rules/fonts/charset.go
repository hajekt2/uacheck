package fonts

import (
	"cmp"
	"context"
	"maps"
	"slices"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/fontprog"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

const maxReportedGlyphNames = 10

// SubsetCharSet implements ISO 14289-1:2014, 7.21.4.2 (Matterhorn 31-012, 31-013):
// when the FontDescriptor of an embedded Type 1 or MMType1 font contains a CharSet
// string, it lists all glyph names present in the embedded font program (excluding
// .notdef) and no glyph names absent from the program.
func SubsetCharSet(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "font-subset-charset-matches", rules.Alone, func(*facts.Element) bool { return false })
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
	cache := map[any]answer{}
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
			a = answer{rule.OutcomeUndecided, cmp.Or(f.Why, facts.WhyUnreadable), "uacheck could not read the type of this font, so it does not know whether it is an embedded Type 1 font with a CharSet.", nil}
		case "Type1", "MMType1":
			a, err = judgeCharSet(ctx, f, progs[f], &stepsLeft, cache)
			if err != nil {
				return rule.Result{}, err
			}
		}
		emitFontAnswer(c, f, a, 0)
	}
	addGaps(c, fonts.Gaps, func(string) bool { return true })
	return c.Decided()
}

func judgeCharSet(ctx context.Context, f *facts.Font, info *facts.FontProgramInfo, stepsLeft *int, cache map[any]answer) (answer, error) {
	if f.Program == facts.Absent {
		return answer{}, nil
	}
	if info == nil || info.DescriptorState == facts.Unknown {
		why := facts.WhyUnreadable
		if info != nil && info.DescriptorWhy != "" {
			why = info.DescriptorWhy
		}
		return answer{rule.OutcomeUndecided, why, "The FontDescriptor of this Type 1 font could not be read, so uacheck does not know whether it has a CharSet.", nil}, nil
	}
	if info.CharSetState == facts.Absent {
		return answer{}, nil
	}
	values := map[string]any{}
	if info.DescriptorObject != "" {
		values["descriptor_object"] = info.DescriptorObject
	}
	if info.CharSetState == facts.Unknown {
		return answer{rule.OutcomeUndecided, cmp.Or(info.CharSetWhy, facts.WhyCharSetMalformed), charSetUnreadMessage(info.CharSetWhy), values}, nil
	}
	if info.ProgramState != facts.Present {
		why := cmp.Or(info.ProgramWhy, f.Why, facts.WhyProgramUnreadable)
		return answer{rule.OutcomeUndecided, why, programUnreadMessage("Type 1 font", why), values}, nil
	}
	if key, ok := info.CharSetCacheKey(); ok {
		if cached, hit := cache[key]; hit {
			return withDescriptorObject(cached, info.DescriptorObject), nil
		}
	}
	progSet, why := info.ProgramGlyphNameSet()
	if why != "" {
		return answer{rule.OutcomeUndecided, why, programUnreadMessage("Type 1 font", why), values}, nil
	}
	charSet := info.CharSetSet
	if charSet == nil {
		charSet = make(map[string]bool, len(info.CharSetNames))
		for _, name := range info.CharSetNames {
			if name != fontprog.NotdefName {
				charSet[name] = true
			}
		}
	}
	if *stepsLeft -= len(progSet) + len(charSet) + 1; *stepsLeft < 0 {
		*stepsLeft = 0
		return answer{rule.OutcomeUndecided, facts.WhyCharSetLimit, charSetUnreadMessage(facts.WhyCharSetLimit), values}, nil
	}
	var missing, extra []string
	iter := 0
	for name := range progSet {
		if iter++; iter&1023 == 0 {
			if err := ctx.Err(); err != nil {
				return answer{}, err
			}
		}
		if !charSet[name] {
			missing = append(missing, name)
		}
	}
	for name := range charSet {
		if iter++; iter&1023 == 0 {
			if err := ctx.Err(); err != nil {
				return answer{}, err
			}
		}
		if !progSet[name] {
			extra = append(extra, name)
		}
	}
	var res answer
	if len(missing) == 0 && len(extra) == 0 {
		res = answer{outcome: rule.OutcomePass}
	} else {
		slices.Sort(missing)
		slices.Sort(extra)
		sharedVals := map[string]any{}
		if len(missing) > 0 {
			sharedVals["missing_glyph_count"] = len(missing)
			if names := escapedSample(missing, maxReportedGlyphNames); names != nil {
				sharedVals["missing_glyphs"] = names
			}
		}
		if len(extra) > 0 {
			sharedVals["extra_glyph_count"] = len(extra)
			if names := escapedSample(extra, maxReportedGlyphNames); names != nil {
				sharedVals["extra_glyphs"] = names
			}
		}
		switch {
		case len(missing) > 0 && len(extra) > 0:
			res = answer{rule.OutcomeFail, "charset-glyphs-mismatch", "The CharSet string in the FontDescriptor of this embedded Type 1 font leaves out glyphs present in the font program and also lists glyphs that the font program lacks.", sharedVals}
		case len(missing) > 0:
			res = answer{rule.OutcomeFail, "charset-glyphs-missing", "The CharSet string in the FontDescriptor of this embedded Type 1 font leaves out glyphs that are present in the font program.", sharedVals}
		default:
			res = answer{rule.OutcomeFail, "charset-glyphs-extra", "The CharSet string in the FontDescriptor of this embedded Type 1 font lists glyphs that are not present in the font program.", sharedVals}
		}
	}
	if key, ok := info.CharSetCacheKey(); ok {
		cache[key] = res
	}
	return withDescriptorObject(res, info.DescriptorObject), nil
}

func withDescriptorObject(a answer, descriptorObject string) answer {
	if a.outcome == "" || a.outcome == rule.OutcomePass || descriptorObject == "" {
		return a
	}
	vals := make(map[string]any, len(a.values)+1)
	vals["descriptor_object"] = descriptorObject
	maps.Copy(vals, a.values)
	a.values = vals
	return a
}

func charSetUnreadMessage(why string) string {
	switch why {
	case facts.WhyCharSetLimit:
		return "The CharSet string of this embedded Type 1 font exceeds the size or name length limit that uacheck reads."
	case facts.WhyCharSetMalformed:
		return "The CharSet string of this embedded Type 1 font is not a valid list of PDF glyph names."
	default:
		return "The CharSet entry of this embedded Type 1 font could not be read."
	}
}

func programUnreadMessage(kind, why string) string {
	switch why {
	case facts.WhyProgramLimit:
		return "The embedded font program of this " + kind + " exceeds the size or resource limit that uacheck reads."
	case facts.WhyProgramUnsupported:
		return "The embedded font program of this " + kind + " uses a format feature that uacheck does not read."
	case facts.WhyProgramMalformed:
		return "The embedded font program of this " + kind + " is malformed and could not be read."
	case facts.WhyMultiplePrograms:
		return "The FontDescriptor of this " + kind + " has more than one embedded font program entry, so uacheck does not know which one counts."
	default:
		return "The embedded font program of this " + kind + " could not be read."
	}
}

func escapedSample(names []string, limit int) []string {
	var out []string
	for _, name := range names[:min(len(names), limit)] {
		if len(name) <= rule.MaxFont {
			out = append(out, rule.EscapeName(name))
		}
	}
	return out
}

func emitFontAnswer(c *rules.Check, f *facts.Font, a answer, page int) {
	if a.outcome == "" {
		return
	}
	if a.outcome == rule.OutcomePass {
		c.Pass()
		return
	}
	target := f.InAnyMode()
	if page != 0 {
		target = f.OnPage(page)
	}
	switch {
	case a.outcome == rule.OutcomeUndecided:
		c.Undecided(target, a.code, a.message)
	case f.Used == facts.Unknown:
		c.Undecided(target, facts.WhyFontUse, a.message+" uacheck does not know whether a page or annotation has text with it.")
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

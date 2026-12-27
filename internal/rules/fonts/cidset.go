package fonts

import (
	"cmp"
	"context"
	"maps"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

const maxReportedCIDs = 10

// SubsetCIDSet implements ISO 14289-1:2014, 7.21.4.2 (Matterhorn 31-014, 31-015):
// when the FontDescriptor of an embedded CIDFont contains a CIDSet stream, its bits
// identify all CIDs present in the embedded font program and no CIDs absent from it.
func SubsetCIDSet(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "font-subset-cidset-matches", rules.Alone, func(*facts.Element) bool { return false })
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
			a = answer{rule.OutcomeUndecided, cmp.Or(f.Why, facts.WhyUnreadable), "uacheck could not read the type of this font, so it does not know whether it is an embedded composite font with a CIDSet.", nil}
		case "Type0":
			a = judgeCIDSet(f, progs[f], &stepsLeft, cache)
		}
		emitFontAnswer(c, f, a, 0)
	}
	addGaps(c, fonts.Gaps, func(string) bool { return true })
	return c.Decided()
}

func judgeCIDSet(f *facts.Font, info *facts.FontProgramInfo, stepsLeft *int, cache map[any]answer) answer {
	cid := f.CIDFont()
	if cid == nil || cid.State == facts.Absent {
		return answer{}
	}
	if cid.State == facts.Unknown {
		return answer{rule.OutcomeUndecided, cid.Why, unreadCIDFont, nil}
	}
	values := map[string]any{}
	if cid.Object != "" {
		values["cid_font_object"] = cid.Object
	}
	subtype := cid.Subtype.Name
	if subtype != "CIDFontType0" && subtype != "CIDFontType2" {
		return answer{rule.OutcomeUndecided, cmp.Or(cid.Subtype.Why, facts.WhyNoType), "The descendant of this composite font has no Subtype that says it is a CIDFont (CIDFontType0 or CIDFontType2), so uacheck cannot check its CIDSet.", values}
	}
	if f.Program == facts.Absent {
		return answer{}
	}
	if info == nil || info.DescriptorState == facts.Unknown {
		why := facts.WhyUnreadable
		if info != nil && info.DescriptorWhy != "" {
			why = info.DescriptorWhy
		}
		return answer{rule.OutcomeUndecided, why, "The FontDescriptor of this CIDFont could not be read, so uacheck does not know whether it has a CIDSet.", values}
	}
	if info.CIDSetState == facts.Absent {
		return answer{}
	}
	if info.CIDSetObject != "" {
		values["cidset_object"] = info.CIDSetObject
	}
	if info.CIDSetState == facts.Unknown {
		msg := "The CIDSet stream of this embedded CIDFont could not be read."
		if info.CIDSetWhy == facts.WhyCIDSetLimit {
			msg = "The CIDSet stream of this embedded CIDFont exceeds the size limit that uacheck reads."
		}
		return answer{rule.OutcomeUndecided, cmp.Or(info.CIDSetWhy, facts.WhyUnreadable), msg, values}
	}
	if info.ProgramState != facts.Present {
		why := cmp.Or(info.ProgramWhy, f.Why, facts.WhyProgramUnreadable)
		return answer{rule.OutcomeUndecided, why, programUnreadMessage("CIDFont", why), values}
	}
	if key, ok := info.CIDSetCacheKey(subtype); ok {
		if cached, hit := cache[key]; hit {
			return withCIDSetObjects(cached, cid.Object, info.CIDSetObject)
		}
	}
	bits, why := info.ProgramCIDBitset(subtype)
	if why != "" {
		msg := programUnreadMessage("CIDFont", why)
		if why == facts.WhyCIDToGIDMapInvalid || why == facts.WhyCIDToGIDMapLimit || why == info.CIDToGIDMapWhy && info.CIDToGIDMapWhy != "" {
			msg = "The CIDToGIDMap of this embedded TrueType CIDFont could not be read or is invalid, so uacheck cannot determine which CIDs are present in the font program."
		}
		return answer{rule.OutcomeUndecided, why, msg, values}
	}
	if *stepsLeft -= max(len(bits.Req), len(info.CIDSetBytes)); *stepsLeft < 0 {
		*stepsLeft = 0
		return answer{rule.OutcomeUndecided, facts.WhyCIDSetLimit, "Comparing the CIDSet streams of this document exceeds the resource limit that uacheck reads.", values}
	}
	var missingSample, extraSample []int
	missingCount, extraCount := 0, 0
	for byteIdx := range len(bits.Req) {
		var b byte
		if byteIdx < len(info.CIDSetBytes) {
			b = info.CIDSetBytes[byteIdx]
		}
		if miss := bits.Req[byteIdx] &^ b; miss != 0 {
			for bit := range 8 {
				if miss&(0x80>>bit) != 0 {
					missingCount++
					if len(missingSample) < maxReportedCIDs {
						missingSample = append(missingSample, byteIdx*8+bit)
					}
				}
			}
		}
		if extra := b &^ bits.Allowed[byteIdx]; extra != 0 {
			for bit := range 8 {
				if extra&(0x80>>bit) != 0 {
					extraCount++
					if len(extraSample) < maxReportedCIDs {
						extraSample = append(extraSample, byteIdx*8+bit)
					}
				}
			}
		}
	}
	for byteIdx := len(bits.Req); byteIdx < len(info.CIDSetBytes); byteIdx++ {
		b := info.CIDSetBytes[byteIdx]
		if b == 0 {
			continue
		}
		for bit := range 8 {
			if b&(0x80>>bit) != 0 {
				extraCount++
				if len(extraSample) < maxReportedCIDs {
					extraSample = append(extraSample, byteIdx*8+bit)
				}
			}
		}
	}
	var res answer
	if missingCount == 0 && extraCount == 0 {
		res = answer{outcome: rule.OutcomePass}
	} else {
		sharedVals := map[string]any{}
		if missingCount > 0 {
			sharedVals["missing_cid_count"] = missingCount
			sharedVals["missing_cids"] = missingSample
		}
		if extraCount > 0 {
			sharedVals["extra_cid_count"] = extraCount
			sharedVals["extra_cids"] = extraSample
		}
		switch {
		case missingCount > 0 && extraCount > 0:
			res = answer{rule.OutcomeFail, "cidset-cids-mismatch", "The CIDSet stream in the FontDescriptor of this embedded CIDFont leaves out CIDs present in the font program and also sets bits for CIDs that the font program lacks.", sharedVals}
		case missingCount > 0:
			res = answer{rule.OutcomeFail, "cidset-cids-missing", "The CIDSet stream in the FontDescriptor of this embedded CIDFont leaves out CIDs that are present in the font program.", sharedVals}
		default:
			res = answer{rule.OutcomeFail, "cidset-cids-extra", "The CIDSet stream in the FontDescriptor of this embedded CIDFont sets bits for CIDs that are not present in the font program.", sharedVals}
		}
	}
	if key, ok := info.CIDSetCacheKey(subtype); ok {
		cache[key] = res
	}
	return withCIDSetObjects(res, cid.Object, info.CIDSetObject)
}

func withCIDSetObjects(a answer, cidObject, cidSetObject string) answer {
	if a.outcome == "" || a.outcome == rule.OutcomePass {
		return a
	}
	if cidObject == "" && cidSetObject == "" {
		return a
	}
	vals := make(map[string]any, len(a.values)+2)
	if cidObject != "" {
		vals["cid_font_object"] = cidObject
	}
	if cidSetObject != "" {
		vals["cidset_object"] = cidSetObject
	}
	maps.Copy(vals, a.values)
	a.values = vals
	return a
}

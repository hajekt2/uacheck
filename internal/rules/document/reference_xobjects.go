package document

import (
	"context"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
)

// NoReferenceXObjects implements ISO 14289-1:2014, clause 7.20 (Matterhorn
// 30-001): reference XObjects (ISO 32000-1:2008, 8.10.4), defined as Form
// XObjects containing a Ref entry in their form dictionary, shall not be used
// in conforming PDF/UA files.
func NoReferenceXObjects(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	const id = "no-reference-xobjects"
	if err := ctx.Err(); err != nil {
		return rule.Result{}, err
	}
	info, err := doc.ReferenceXObjects(ctx)
	if err != nil {
		return rule.Result{}, err
	}

	res := rule.Result{RuleID: id}

	for _, form := range info.Forms {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		observed := map[string]any{"origin": string(form.Origin)}
		switch form.RefState {
		case facts.RefXObjectRefAbsent, facts.RefXObjectRefNull:
			// ISO 32000-1:2008, 7.3.7, 7.3.9 and 7.3.10: a null Ref entry or a
			// proven-undefined indirect Ref reference is equivalent to omitting Ref.
			res.Counts.Passed++
		case facts.RefXObjectRefPresent:
			res.Counts.Failed++
			if form.RefValueKind == "dictionary" {
				observed["ref_kind"] = "dictionary"
				res.Findings = append(res.Findings, rule.Finding{
					RuleID:  id,
					Outcome: rule.OutcomeFail,
					Code:    "reference-xobject-present",
					Message: "This form XObject contains a Ref entry, making it a reference XObject that imports content from another PDF file (ISO 14289-1, 7.20; ISO 32000-1, 8.10.4). Place the referenced content directly in this file and remove the Ref entry.",
					Facts:   observed,
					Target:  form,
				})
			} else {
				observed["value_kind"] = form.RefValueKind
				res.Findings = append(res.Findings, rule.Finding{
					RuleID:  id,
					Outcome: rule.OutcomeFail,
					Code:    "reference-xobject-malformed-ref",
					Message: "This form XObject contains a non-null Ref entry with an unexpected value type; reference XObjects are not allowed in PDF/UA-1 (ISO 14289-1, 7.20; ISO 32000-1, 8.10.4). Remove the Ref entry from the form XObject dictionary.",
					Facts:   observed,
					Target:  form,
				})
			}
		case facts.RefXObjectRefUnknown:
			code, msg := refXObjectUnknownRef(form.RefWhy)
			res.Findings = append(res.Findings, rule.Finding{
				RuleID:  id,
				Outcome: rule.OutcomeUndecided,
				Code:    code,
				Message: msg,
				Facts:   observed,
				Target:  form,
			})
		}
	}

	for _, gap := range info.Gaps {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		code, msg, observed := refXObjectGapFinding(gap)
		res.Findings = append(res.Findings, rule.Finding{
			RuleID:  id,
			Outcome: rule.OutcomeUndecided,
			Code:    code,
			Message: msg,
			Facts:   observed,
			Target:  gap,
		})
	}

	switch {
	case res.Counts.Failed > 0:
		res.Outcome = rule.OutcomeFail
	case len(res.Findings) > 0:
		res.Outcome = rule.OutcomeUndecided
	case res.Counts.Passed > 0:
		res.Outcome = rule.OutcomePass
	default:
		res.Outcome = rule.OutcomeNotApplicable
	}
	return res, nil
}

func refXObjectUnknownRef(why string) (code, message string) {
	switch why {
	case facts.WhyDuplicateKey:
		return "ref-duplicate-key", "This form XObject dictionary contains more than one Ref entry, so uacheck cannot determine whether it is a reference XObject. Remove every Ref entry from the form XObject dictionary."
	case facts.WhyMissing:
		return "ref-unresolved", "The Ref entry of this form XObject refers to a missing object whose absence is not proven, so uacheck cannot determine whether it is null or a reference dictionary."
	case facts.WhyNodeLimit:
		return facts.WhyNodeLimit, "uacheck reached its object traversal limit while inspecting the Ref entry of this form XObject, so it could not decide whether this form is a reference XObject."
	default:
		return "ref-unreadable", "The Ref entry of this form XObject could not be read, so uacheck cannot determine whether it is a reference XObject."
	}
}

func refXObjectGapFinding(gap facts.ReferenceXObjectGap) (code, message string, observed map[string]any) {
	observed = map[string]any{"entry": gap.Entry}
	if gap.ValueKind != "" {
		observed["value_kind"] = gap.ValueKind
	}
	switch gap.Why {
	case facts.WhyRefXObjectPageTreeIncomplete:
		return gap.Why, "The document page tree is incomplete or inconsistent, so uacheck cannot confirm that every page's form XObjects were inspected.", observed
	case facts.WhyRefXObjectParentCycle:
		return gap.Why, "A page Parent chain forms a cycle while looking for inherited Resources, so uacheck cannot determine whether inherited resources contain reference XObjects.", observed
	case facts.WhyRefXObjectSubtypeMissing:
		return gap.Why, "An XObject stream dictionary omits the required Subtype entry, so uacheck cannot determine whether it is a form XObject.", observed
	case facts.WhyRefXObjectPatternTypeInvalid:
		return gap.Why, "A Pattern entry omits or carries an invalid PatternType, so uacheck cannot determine whether it is a tiling or shading pattern containing form XObjects.", observed
	case facts.WhyRefXObjectFontSubtypeMissing:
		return gap.Why, "A Font dictionary omits the required Subtype entry, so uacheck cannot determine whether it is a Type 3 font with Resources containing form XObjects.", observed
	case facts.WhyRefXObjectSMaskMissingG:
		return gap.Why, "An ExtGState soft-mask dictionary omits the required G transparency group stream, so uacheck cannot verify whether it is a reference XObject.", observed
	case facts.WhyDuplicateKey:
		return facts.WhyDuplicateKey, refXObjectArticle(gap.Entry) + gap.Entry + " dictionary entry appears more than once, so uacheck cannot determine which value a reader uses or whether it reaches a reference XObject.", observed
	case facts.WhyWrongType:
		return facts.WhyWrongType, refXObjectArticle(gap.Entry) + gap.Entry + " entry has an unexpected PDF object type, so uacheck could not inspect it for reference XObjects.", observed
	case facts.WhyMissing:
		return facts.WhyMissing, refXObjectArticle(gap.Entry) + gap.Entry + " entry refers to a missing object, so uacheck could not inspect it for reference XObjects.", observed
	case facts.WhyDepthLimit:
		return facts.WhyDepthLimit, "Nested " + gap.Entry + " structures exceeded uacheck's traversal depth limit, so deeper form XObjects could not be inspected.", observed
	case facts.WhyNodeLimit:
		return facts.WhyNodeLimit, "Reachable resource and appearance structures exceeded uacheck's object traversal limit, so remaining form XObjects could not be inspected.", observed
	default:
		return facts.WhyUnreadable, refXObjectArticle(gap.Entry) + gap.Entry + " object could not be read, so uacheck could not inspect it for reference XObjects.", observed
	}
}

func refXObjectArticle(entry string) string {
	switch entry {
	case "A", "AA", "AcroForm", "Annots", "AP", "ExtGState", "OpenAction", "Outlines", "RO", "XObject":
		return "An "
	default:
		return "A "
	}
}

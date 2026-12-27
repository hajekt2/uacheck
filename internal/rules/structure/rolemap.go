// Package structure checks logical structure rules, starting with RoleMap
// conformance (ISO 14289-1:2014, 7.1 and 7.4.3; ISO 32000-1:2008, 14.7 and
// 14.8.4).
package structure

import (
	"context"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
)

const (
	ruleStandardNotRemapped = "standard-roles-not-remapped"
	ruleRoleMapNoLoop       = "role-map-no-loop"
	ruleCustomReachesStd    = "custom-roles-reach-standard-type"

	// maxDoubts limits undecided findings per rule, matching internal/rules.
	maxDoubts = 100
	// maxFactNameBytes caps the length of escaped names stored in Finding.Facts
	// so hostile overlong names cannot bloat reports.
	maxFactNameBytes = 127
)

// StandardRolesNotRemapped checks ISO 14289-1:2014, 7.1 (Matterhorn 02-004):
// standard structure types defined in ISO 32000-1:2008, 14.8.4 shall not be
// remapped in the structure tree root RoleMap dictionary.
func StandardRolesNotRemapped(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	rm, err := doc.RoleMap(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	out := roleMapOutcome{result: rule.Result{RuleID: ruleStandardNotRemapped}}
	if rm.State == facts.Unknown {
		out.reportContainerUnknown(rm, "whether any standard structure type is remapped")
		return out.finish(), nil
	}
	if rm.State == facts.Absent {
		return out.finish(), nil
	}
	for _, entry := range rm.Entries {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		if !facts.IsStandardStructureType(entry.Source) {
			out.pass()
			continue
		}
		if entry.State == facts.Unknown && entry.Why != facts.WhyLongName {
			out.reportEntryUnknown(entry, entry.Why, "whether this RoleMap entry remaps a standard structure type")
			continue
		}
		observed := map[string]any{"source": entry.Source}
		if entry.State == facts.Present {
			setNameFact(observed, "target", entry.Target)
		}
		msg := "The RoleMap remaps the standard structure type " + entry.Source + ". Remove this entry from the RoleMap so that standard structure types keep their defined meaning."
		if entry.Source == entry.Target {
			msg = "The RoleMap maps the standard structure type " + entry.Source + " to itself. Remove this entry from the RoleMap so that standard structure types are not remapped."
		}
		out.fail(entry, "standard-role-remapped", msg, observed)
	}
	if rm.Truncated {
		out.reportRoleMapLimit(rm, "whether remaining RoleMap entries remap a standard structure type")
	}
	return out.finish(), nil
}

// RoleMapNoLoop checks ISO 14289-1:2014, 7.1 (Matterhorn 02-003): no RoleMap
// entry may form or lead into a circular chain of mappings (ISO 32000-1:2008,
// 14.7.3).
func RoleMapNoLoop(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	rm, err := doc.RoleMap(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	out := roleMapOutcome{result: rule.Result{RuleID: ruleRoleMapNoLoop}}
	if rm.State == facts.Unknown {
		out.reportContainerUnknown(rm, "whether the RoleMap contains a circular mapping")
		return out.finish(), nil
	}
	if rm.State == facts.Absent {
		return out.finish(), nil
	}
	for _, entry := range rm.Entries {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		switch entry.LoopState {
		case facts.RoleMapNoLoop:
			out.pass()
		case facts.RoleMapInLoop:
			observed := entryFacts(entry)
			setNameFact(observed, "cycle_entry", entry.LoopEntry)
			if entry.Source == entry.Target {
				out.fail(entry, "role-map-self-loop", loopSelfMessage(entry), observed)
			} else {
				out.fail(entry, "role-map-loop", loopCycleMessage(entry), observed)
			}
		case facts.RoleMapTailToLoop:
			observed := entryFacts(entry)
			setNameFact(observed, "cycle_entry", entry.LoopEntry)
			out.fail(entry, "role-map-leads-to-loop", loopTailMessage(entry), observed)
		default:
			why := entry.LoopWhy
			if why == "" {
				why = entry.Why
			}
			if entry.State == facts.Unknown {
				out.reportEntryUnknown(entry, why, "whether this RoleMap entry forms or enters a circular mapping")
			} else {
				out.reportChainUnknown(entry, why, "whether following this RoleMap entry forms a circular mapping")
			}
		}
	}
	if rm.Truncated {
		out.reportRoleMapLimit(rm, "whether remaining RoleMap entries form a circular mapping")
	}
	return out.finish(), nil
}

// CustomRolesReachStandardType checks ISO 14289-1:2014, 7.1 and 7.4.3
// (Matterhorn 02-001): every non-standard structure type used in the structure
// tree (outside Private subtrees) and every RoleMap entry's target chain shall
// terminate at one of the 49 standard structure types of ISO 32000-1:2008,
// 14.8.4. Numbered headings above H6 (H7+) are non-standard types under
// ISO 14289-1, 7.1 NOTE 3 and 7.4.3 and must be mapped in RoleMap.
func CustomRolesReachStandardType(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	rm, err := doc.RoleMap(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	out := roleMapOutcome{result: rule.Result{RuleID: ruleCustomReachesStd}}
	if rm.State == facts.Unknown {
		out.reportContainerUnknown(rm, "whether custom structure types map to standard structure types")
		return out.finish(), nil
	}
	if !rm.RootPresent {
		return out.finish(), nil
	}

	if rm.State == facts.Present {
		for _, entry := range rm.Entries {
			if err := ctx.Err(); err != nil {
				return rule.Result{}, err
			}
			switch entry.StandardState {
			case facts.RoleMapReachesStandard:
				out.pass()
			case facts.RoleMapUnmappedEndpoint:
				observed := entryFacts(entry)
				setNameFact(observed, "endpoint", entry.StandardEndpoint)
				out.fail(entry, "role-map-target-not-standard", unmappedEntryMessage(entry), observed)
			case facts.RoleMapCyclesCustom:
				observed := entryFacts(entry)
				setNameFact(observed, "cycle_entry", entry.StandardEndpoint)
				out.fail(entry, "role-map-cycle-no-standard-type", cycleEntryMessage(entry), observed)
			default:
				why := entry.StandardWhy
				if why == "" {
					why = entry.Why
				}
				if entry.State == facts.Unknown {
					out.reportEntryUnknown(entry, why, "whether this RoleMap entry reaches a standard structure type")
				} else {
					out.reportChainUnknown(entry, why, "whether following this RoleMap entry reaches a standard structure type")
				}
			}
		}
		if rm.Truncated {
			out.reportRoleMapLimit(rm, "whether remaining RoleMap entries or custom structure types reach a standard structure type")
		}
	}

	tree, err := doc.Tree(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	reportedElement := map[*facts.Element]bool{}
	for _, e := range tree.Elements {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		if e.Hidden() {
			continue
		}
		srcName, srcWhy := e.SourceType()
		if srcWhy != "" {
			reportedElement[e] = true
			out.undecided(e, srcWhy, elementSourceTypeUnknownMessage(srcWhy), nil)
			continue
		}
		state, _, endpoint, why := rm.ResolveStandard(srcName)
		switch state {
		case facts.RoleMapReachesStandard:
			out.pass()
		case facts.RoleMapUnmappedEndpoint:
			observed := map[string]any{}
			setNameFact(observed, "source", srcName)
			switch {
			case endpoint == srcName && facts.IsDeepHeadingType(srcName):
				out.fail(e, "deep-heading-not-mapped", "This element uses a heading level above H6, which is not a standard ISO 32000-1 structure type and has no RoleMap entry. Keep the heading tag and add a RoleMap entry mapping it to H6 (the closest standard heading type); PDF/UA readers keep its heading level.", observed)
			case endpoint == srcName:
				out.fail(e, "custom-role-not-mapped", "This element uses a non-standard structure type that has no RoleMap entry. Add a RoleMap entry mapping it to its closest functionally equivalent standard structure type, or replace the element's tag with that standard type.", observed)
			case facts.IsDeepHeadingType(endpoint):
				setNameFact(observed, "endpoint", endpoint)
				out.fail(e, "custom-role-ends-at-deep-heading", "This element's custom structure type maps through the RoleMap to a heading level above H6 that is not mapped further to a standard ISO 32000-1 structure type. Keep the heading tag and add a RoleMap entry mapping that heading tag to H6 (the closest standard heading type); PDF/UA readers keep its heading level.", observed)
			case facts.IsDeepHeadingType(srcName):
				setNameFact(observed, "endpoint", endpoint)
				out.fail(e, "custom-role-chain-unmapped", "This element uses a heading level above H6 whose RoleMap chain ends at an unmapped non-standard structure type. Keep the heading tag and map it in the RoleMap to H6 (the closest standard heading type); PDF/UA readers keep its heading level.", observed)
			default:
				setNameFact(observed, "endpoint", endpoint)
				out.fail(e, "custom-role-chain-unmapped", "This element's custom structure type maps through the RoleMap to another non-standard structure type that has no RoleMap entry. Complete the RoleMap chain so that it ends at the closest functionally equivalent standard structure type, or map this type to one directly.", observed)
			}
		case facts.RoleMapCyclesCustom:
			observed := map[string]any{}
			setNameFact(observed, "source", srcName)
			setNameFact(observed, "cycle_entry", endpoint)
			msg := "This element's custom structure type leads into a circular RoleMap chain and never reaches a standard structure type. Map this custom type in the RoleMap to its closest functionally equivalent standard structure type, or replace the element's tag with that standard type."
			if facts.IsDeepHeadingType(srcName) {
				msg = "This element uses a heading level above H6 whose RoleMap chain is circular and never reaches a standard structure type. Keep the heading tag and map it in the RoleMap to H6 (the closest standard heading type); PDF/UA readers keep its heading level."
			}
			out.fail(e, "custom-role-cycles", msg, observed)
		default:
			reportedElement[e] = true
			observed := map[string]any{}
			setNameFact(observed, "source", srcName)
			out.undecided(e, why, elementRoleMapUnknownMessage(why), observed)
		}
	}
	for _, gap := range tree.Gaps() {
		e := gap.Element
		if e != nil && (reportedElement[e] || e.Type == "Private" || e.Hidden()) {
			continue
		}
		if !gap.Loses {
			continue
		}
		target := rule.DocumentTarget()
		if e != nil {
			target = e
		}
		out.undecided(target, gap.Reason, "The structure tree is not completely known here, so there may be elements whose structure types uacheck did not check.", nil)
	}
	if err := tree.Err(); err != nil {
		return rule.Result{}, err
	}
	return out.finish(), nil
}

type roleMapOutcome struct {
	result rule.Result
	doubts int
}

func (o *roleMapOutcome) pass() { o.result.Counts.Passed++ }

func (o *roleMapOutcome) fail(target rule.Target, code, message string, observed map[string]any) {
	o.result.Counts.Failed++
	o.result.Findings = append(o.result.Findings, rule.Finding{
		RuleID:  o.result.RuleID,
		Outcome: rule.OutcomeFail,
		Code:    code,
		Message: message,
		Facts:   observed,
		Target:  target,
	})
}

func (o *roleMapOutcome) undecided(target rule.Target, code, message string, observed map[string]any) {
	if o.doubts == maxDoubts {
		o.result.Drop(rule.OutcomeUndecided, 1)
		return
	}
	o.doubts++
	o.result.Findings = append(o.result.Findings, rule.Finding{
		RuleID:  o.result.RuleID,
		Outcome: rule.OutcomeUndecided,
		Code:    code,
		Message: message,
		Facts:   observed,
		Target:  target,
	})
}

func (o *roleMapOutcome) finish() rule.Result {
	r := o.result
	switch {
	case r.Counts.Failed > 0:
		r.Outcome = rule.OutcomeFail
	case len(r.Findings) > 0 || r.Dropped[rule.OutcomeUndecided] > 0:
		r.Outcome = rule.OutcomeUndecided
	case r.Counts.Passed > 0:
		r.Outcome = rule.OutcomePass
	default:
		r.Outcome = rule.OutcomeNotApplicable
	}
	return r
}

func (o *roleMapOutcome) reportContainerUnknown(rm *facts.RoleMap, concern string) {
	var subject string
	var entry string
	switch {
	case rm.CatalogUnknown:
		subject, entry = "the document catalog", "Catalog"
	case rm.RootUnknown:
		subject, entry = "the catalog StructTreeRoot entry", "StructTreeRoot"
	default:
		subject, entry = "the StructTreeRoot RoleMap entry", "RoleMap"
	}
	observed := map[string]any{"entry": entry}
	var cause string
	switch rm.Why {
	case facts.WhyMissing:
		cause = "A reference names an object that uacheck could not find."
	case facts.WhyWrongType:
		cause = "The value is not a dictionary."
	case facts.WhyDuplicateKey:
		cause = "The dictionary contains more than one " + entry + " entry."
	default:
		cause = "The object may be unreadable, or references may loop or exceed the limit of 32 in a row."
	}
	o.undecided(rm.ContainerTarget(), rm.Why, "uacheck could not read "+subject+", so it could not determine "+concern+". "+cause, observed)
}

func (o *roleMapOutcome) reportRoleMapLimit(rm *facts.RoleMap, concern string) {
	o.undecided(rm.ContainerTarget(), facts.WhyRoleMapLimit, "The RoleMap dictionary has more entries than uacheck inspects, so uacheck could not determine "+concern+".", map[string]any{
		"entry":           "RoleMap",
		"checked_entries": len(rm.Entries),
		"total_entries":   rm.TotalEntries,
	})
}

func (o *roleMapOutcome) reportEntryUnknown(entry *facts.RoleMapEntry, why, concern string) {
	observed := entryFacts(entry)
	var cause string
	switch why {
	case facts.WhyDuplicateKey:
		cause = "This key appears more than once in the RoleMap dictionary, so its effective target is ambiguous."
	case facts.WhyWrongType:
		cause = "Its RoleMap value is not a PDF name."
	case facts.WhyMissing:
		cause = "Its RoleMap value refers to a missing object."
	case facts.WhyLongName:
		cause = "A name in this RoleMap entry exceeds uacheck's 127-byte name length limit (ISO 32000-1, Annex C.1)."
	default:
		cause = "Its RoleMap value could not be read."
	}
	o.undecided(entry, why, cause+" uacheck could not determine "+concern+".", observed)
}

func (o *roleMapOutcome) reportChainUnknown(entry *facts.RoleMapEntry, why, concern string) {
	observed := entryFacts(entry)
	var cause string
	switch why {
	case facts.WhyRoleMapLimit:
		cause = "Following this RoleMap entry leaves the inspected portion of the RoleMap dictionary."
	case facts.WhyDuplicateKey:
		cause = "Following this RoleMap entry reaches a duplicated key in the RoleMap dictionary."
	case facts.WhyWrongType:
		cause = "Following this RoleMap entry reaches a RoleMap entry whose value is not a PDF name."
	case facts.WhyMissing:
		cause = "Following this RoleMap entry reaches a RoleMap entry that refers to a missing object."
	case facts.WhyLongName:
		cause = "Following this RoleMap entry reaches a name longer than uacheck's 127-byte name length limit (ISO 32000-1, Annex C.1)."
	default:
		cause = "Following this RoleMap entry reaches an unreadable RoleMap entry."
	}
	o.undecided(entry, why, cause+" uacheck could not determine "+concern+".", observed)
}

func elementSourceTypeUnknownMessage(why string) string {
	switch why {
	case facts.WhyNoType:
		return "This structure element has no S entry, so uacheck could not determine whether its structure type is standard or mapped to a standard type."
	case facts.WhyWrongType:
		return "This structure element's S entry is not a PDF name, so uacheck could not determine whether its structure type is standard or mapped to a standard type."
	case facts.WhyDuplicateKey:
		return "This structure element contains more than one S entry, so uacheck could not determine its effective structure type."
	case facts.WhyMissing:
		return "This structure element's S entry refers to a missing object, so uacheck could not determine its structure type."
	case facts.WhyLongName:
		return "This structure element's S entry exceeds uacheck's 127-byte name length limit (ISO 32000-1, Annex C.1), so uacheck could not determine whether it maps to a standard type."
	default:
		return "This structure element's S entry could not be read, so uacheck could not determine whether its structure type is standard or mapped to a standard type."
	}
}

func loopSelfMessage(entry *facts.RoleMapEntry) string {
	switch {
	case facts.IsStandardStructureType(entry.Source):
		return "This RoleMap entry maps the standard structure type " + entry.Source + " to itself, forming a circular mapping prohibited by PDF/UA-1. Remove this entry from the RoleMap so that standard structure types are not remapped."
	case facts.IsDeepHeadingType(entry.Source):
		return "This RoleMap entry maps a heading level above H6 to itself, forming a circular mapping prohibited by PDF/UA-1. Keep the heading tag and map it to H6 (the closest standard heading type), or remove this entry only if no structure element or other RoleMap entry uses it."
	default:
		return "This RoleMap entry maps a custom structure type to itself, forming a circular mapping prohibited by PDF/UA-1. Map it to its closest functionally equivalent standard structure type, or remove this entry only if no structure element or other RoleMap entry uses it."
	}
}

func loopCycleMessage(entry *facts.RoleMapEntry) string {
	switch {
	case facts.IsStandardStructureType(entry.Source):
		return "This RoleMap entry remaps the standard structure type " + entry.Source + " as part of a circular chain of mappings prohibited by PDF/UA-1. Remove this entry from the RoleMap so that standard structure types are not remapped."
	case entry.LoopHasStandard:
		return "This RoleMap entry is part of a circular chain of mappings involving a remapped standard structure type. Remove the prohibited remapping of any standard structure type in the chain so that custom types stop at a standard structure type."
	case facts.IsDeepHeadingType(entry.Source):
		return "This RoleMap entry maps a heading level above H6 as part of a circular chain of mappings prohibited by PDF/UA-1. Keep the heading tag and map it to H6 (the closest standard heading type), or remove this entry only if no structure element or other RoleMap entry uses it."
	default:
		return "This RoleMap entry is part of a circular chain of mappings prohibited by PDF/UA-1. Map this custom type to its closest functionally equivalent standard structure type, or remove this entry only if no structure element or other RoleMap entry uses it."
	}
}

func loopTailMessage(entry *facts.RoleMapEntry) string {
	switch {
	case facts.IsStandardStructureType(entry.Source):
		return "This RoleMap entry remaps the standard structure type " + entry.Source + " into a circular chain of mappings prohibited by PDF/UA-1. Remove this entry from the RoleMap so that standard structure types are not remapped."
	case entry.LoopHasStandard:
		return "Following this RoleMap entry enters a circular chain of mappings involving a remapped standard structure type. Remove the prohibited remapping of any standard structure type in the chain so that custom types stop at a standard structure type."
	case facts.IsDeepHeadingType(entry.Source):
		return "Following this RoleMap entry for a heading level above H6 enters a circular chain of mappings prohibited by PDF/UA-1. Keep the heading tag and map it to H6 (the closest standard heading type), or remove this entry only if no structure element or other RoleMap entry uses it."
	default:
		return "Following this RoleMap entry enters a circular chain of mappings prohibited by PDF/UA-1. Map the custom types in the cycle to their closest functionally equivalent standard structure type, or remove entries only if no structure element or other RoleMap entry uses them."
	}
}

func unmappedEntryMessage(entry *facts.RoleMapEntry) string {
	switch {
	case facts.IsStandardStructureType(entry.Source):
		return "This RoleMap entry remaps the standard structure type " + entry.Source + " to a non-standard structure type that does not reach a standard type. Remove this entry from the RoleMap so that standard structure types are not remapped."
	case facts.IsDeepHeadingType(entry.StandardEndpoint):
		return "This RoleMap entry ends at a heading level above H6, which is not a standard ISO 32000-1 structure type and is not mapped further. Keep the heading tag and add a RoleMap entry mapping that heading tag to H6 (the closest standard heading type); PDF/UA readers keep its heading level."
	case facts.IsDeepHeadingType(entry.Source):
		return "This RoleMap entry maps a heading level above H6 to a non-standard structure type that does not reach a standard type. Keep the heading tag and map it to H6 (the closest standard heading type); PDF/UA readers keep its heading level."
	case entry.Target == entry.StandardEndpoint:
		return "This RoleMap entry maps a custom structure type to a non-standard structure type that has no RoleMap entry. Map it directly to its closest functionally equivalent standard structure type, add a RoleMap entry for its target, or remove this entry only if no structure element or other RoleMap entry uses it."
	default:
		return "Following this RoleMap entry ends at a non-standard structure type that has no RoleMap entry. Add a RoleMap entry mapping that endpoint to its closest functionally equivalent standard structure type, map this entry to one directly, or remove entries only if no structure element or other RoleMap entry uses them."
	}
}

func cycleEntryMessage(entry *facts.RoleMapEntry) string {
	switch {
	case facts.IsStandardStructureType(entry.Source):
		return "This RoleMap entry remaps the standard structure type " + entry.Source + " into a circular chain of non-standard structure types that never reaches a standard type. Remove this entry from the RoleMap so that standard structure types are not remapped."
	case facts.IsDeepHeadingType(entry.Source):
		return "Following this RoleMap entry for a heading level above H6 loops among non-standard structure types and never reaches a standard type. Keep the heading tag and map it to H6 (the closest standard heading type), or remove this entry only if no structure element or other RoleMap entry uses it."
	default:
		return "Following this RoleMap entry loops among non-standard structure types and never reaches a standard structure type. Break the cycle by mapping the custom type to its closest functionally equivalent standard structure type, or remove this entry only if no structure element or other RoleMap entry uses it."
	}
}

func elementRoleMapUnknownMessage(why string) string {
	if why == facts.WhyRoleMapLimit {
		return "The RoleMap dictionary exceeded uacheck's entry limit, so uacheck could not confirm whether this element's custom structure type maps to a standard type."
	}
	return "Following this element's custom structure type in the RoleMap reached an unreadable or ambiguous entry, so uacheck could not determine whether it maps to a standard structure type."
}

func entryFacts(entry *facts.RoleMapEntry) map[string]any {
	observed := map[string]any{}
	setNameFact(observed, "source", entry.Source)
	if entry.State == facts.Present {
		setNameFact(observed, "target", entry.Target)
	}
	return observed
}

func setNameFact(observed map[string]any, key, name string) {
	if len(name) <= maxFactNameBytes {
		observed[key] = rule.EscapeName(name)
		return
	}
	observed[key+"_length"] = len(name)
	observed[key+"_prefix"] = rule.EscapeName(name[:64])
}

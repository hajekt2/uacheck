package document

import (
	"context"
	"fmt"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
)

// OptionalContentConfigurationName implements ISO 14289-1, 7.10 (Matterhorn
// 20-001 and 20-002): when the catalog OCProperties dictionary contains a
// Configs entry with at least one optional content configuration dictionary,
// every optional content configuration dictionary in the document, including
// the default configuration dictionary (D), shall contain a Name entry whose
// value is a non-empty text string (ISO 32000-1, 8.11.4.3 Table 101).
func OptionalContentConfigurationName(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	oc, err := doc.OptionalContent(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	out := optionalContentOutcome{result: rule.Result{RuleID: "optional-content-configuration-name"}}

	switch oc.State {
	case facts.OptionalContentAbsent, facts.OptionalContentNull:
		return out.finish(), nil
	case facts.OptionalContentUnknown:
		optionalContentReportRootUnknown(&out, oc, "whether optional content configuration dictionaries require names")
		return out.finish(), nil
	}

	switch oc.ConfigsState {
	case facts.OptionalContentAbsent, facts.OptionalContentNull:
		return out.finish(), nil
	case facts.OptionalContentUnknown:
		optionalContentReportEntryUnknown(&out, oc.ConfigsTarget(), "configs", "The OCProperties Configs entry", "The OCProperties dictionary", "Configs", "an array", oc.ConfigsWhy, oc.ConfigsValueKind, "determine whether the document has additional optional content configurations that require names", map[string]any{"entry": "Configs"})
		return out.finish(), nil
	}
	if oc.ConfigsTotal == 0 {
		return out.finish(), nil
	}

	if !oc.HasAlternateConfig {
		// Configs is non-empty, but no inspected entry resolved to a configuration
		// dictionary, so applicability under ISO 14289-1, 7.10 is unknown.
		for _, slot := range oc.Configs {
			if err := ctx.Err(); err != nil {
				return rule.Result{}, err
			}
			optionalContentReportSlotUnknown(&out, slot, "whether Configs contains an optional content configuration dictionary")
		}
		if oc.ConfigsTruncated {
			optionalContentReportConfigsLimit(&out, oc, "whether later entries in Configs contain an optional content configuration dictionary")
		}
		return out.finish(), nil
	}

	if oc.Default.State == facts.OptionalContentPresent {
		optionalContentJudgeName(&out, oc.Default.Config)
	} else {
		optionalContentReportSlotUnknown(&out, oc.Default, "the Name entry of the default optional content configuration")
	}
	if err := optionalContentJudgeConfigs(ctx, &out, oc, optionalContentJudgeName, "the Name entry of this optional content configuration", "the Name entries of the remaining optional content configurations"); err != nil {
		return rule.Result{}, err
	}
	return out.finish(), nil
}

// OptionalContentDeclaresNoUsageState implements ISO 14289-1, 7.10 (Matterhorn
// 20-003): the AS key shall not appear in any optional content configuration
// dictionary (ISO 32000-1, 8.11.4.3 Table 101), including the default
// configuration dictionary (D) even when there are no additional configurations.
func OptionalContentDeclaresNoUsageState(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	oc, err := doc.OptionalContent(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	out := optionalContentOutcome{result: rule.Result{RuleID: "optional-content-declares-no-usage-state"}}

	switch oc.State {
	case facts.OptionalContentAbsent, facts.OptionalContentNull:
		return out.finish(), nil
	case facts.OptionalContentUnknown:
		optionalContentReportRootUnknown(&out, oc, "whether optional content configuration dictionaries contain an AS entry")
		return out.finish(), nil
	}

	if oc.Default.State == facts.OptionalContentPresent {
		optionalContentJudgeAS(&out, oc.Default.Config)
	} else {
		optionalContentReportSlotUnknown(&out, oc.Default, "whether the default optional content configuration contains an AS entry")
	}

	switch oc.ConfigsState {
	case facts.OptionalContentAbsent, facts.OptionalContentNull:
	case facts.OptionalContentUnknown:
		optionalContentReportEntryUnknown(&out, oc.ConfigsTarget(), "configs", "The OCProperties Configs entry", "The OCProperties dictionary", "Configs", "an array", oc.ConfigsWhy, oc.ConfigsValueKind, "determine whether additional optional content configurations in Configs contain an AS entry", map[string]any{"entry": "Configs"})
	case facts.OptionalContentPresent:
		if err := optionalContentJudgeConfigs(ctx, &out, oc, optionalContentJudgeAS, "whether this Configs entry contains an AS entry", "whether the remaining optional content configurations in Configs contain an AS entry"); err != nil {
			return rule.Result{}, err
		}
	}
	return out.finish(), nil
}

func optionalContentJudgeConfigs(ctx context.Context, out *optionalContentOutcome, oc *facts.OptionalContent, judge func(*optionalContentOutcome, *facts.OptionalContentConfig), slotConcern, limitConcern string) error {
	for _, slot := range oc.Configs {
		if err := ctx.Err(); err != nil {
			return err
		}
		if slot.State == facts.OptionalContentPresent {
			if slot.Repeated {
				continue
			}
			judge(out, slot.Config)
		} else {
			optionalContentReportSlotUnknown(out, slot, slotConcern)
		}
	}
	if oc.ConfigsTruncated {
		optionalContentReportConfigsLimit(out, oc, limitConcern)
	}
	return nil
}

type optionalContentOutcome struct {
	result rule.Result
}

func (o *optionalContentOutcome) pass() { o.result.Counts.Passed++ }

func (o *optionalContentOutcome) fail(target rule.Target, code, message string, observed map[string]any) {
	o.result.Counts.Failed++
	o.add(rule.OutcomeFail, target, code, message, observed)
}

func (o *optionalContentOutcome) undecided(target rule.Target, code, message string, observed map[string]any) {
	o.add(rule.OutcomeUndecided, target, code, message, observed)
}

func (o *optionalContentOutcome) add(outcome rule.Outcome, target rule.Target, code, message string, observed map[string]any) {
	o.result.Findings = append(o.result.Findings, rule.Finding{
		RuleID:  o.result.RuleID,
		Outcome: outcome,
		Code:    code,
		Message: message,
		Facts:   observed,
		Target:  target,
	})
}

func (o *optionalContentOutcome) finish() rule.Result {
	r := o.result
	switch {
	case r.Counts.Failed > 0:
		r.Outcome = rule.OutcomeFail
	case r.Counts.Warned > 0:
		r.Outcome = rule.OutcomeWarn
	case len(r.Findings) > 0:
		r.Outcome = rule.OutcomeUndecided
	case r.Counts.Passed > 0:
		r.Outcome = rule.OutcomePass
	default:
		r.Outcome = rule.OutcomeNotApplicable
	}
	return r
}

func optionalContentJudgeName(out *optionalContentOutcome, cfg *facts.OptionalContentConfig) {
	subject, lower := optionalContentConfigSubject(cfg)
	observed := optionalContentConfigFacts(cfg)
	switch cfg.Name.State {
	case facts.OptionalContentPresent:
		if cfg.Name.NonEmpty {
			out.pass()
			return
		}
		out.fail(cfg, "name-empty", subject+" has an empty Name entry. Set Name to a non-empty text string that describes this layer configuration.", observed)
	case facts.OptionalContentAbsent:
		out.fail(cfg, "name-missing", subject+" has no Name entry. Add a non-empty text string Name entry that describes this layer configuration.", observed)
	case facts.OptionalContentNull:
		observed["null"] = true
		out.fail(cfg, "name-null", subject+" has a null Name entry, which is treated as absent. Replace it with a non-empty text string that describes this layer configuration.", observed)
	case facts.OptionalContentUnknown:
		switch cfg.Name.Why {
		case facts.WhyWrongType:
			observed["value_kind"] = cfg.Name.ValueKind
			out.fail(cfg, "name-wrong-type", subject+" has a Name entry that is not a text string. Replace it with a non-empty text string that describes this layer configuration.", observed)
		case facts.WhyDuplicateKey:
			out.undecided(cfg, "name-duplicate-key", subject+" contains more than one Name entry, so uacheck cannot determine which Name a reader uses. Keep a single non-empty text string Name entry.", observed)
		case facts.WhyMissing:
			out.undecided(cfg, "name-unresolved", "The Name entry of "+lower+" refers to a missing object, so uacheck could not read it.", observed)
		case facts.WhyBadText:
			out.undecided(cfg, "name-undecodable", "The Name entry of "+lower+" is not a valid PDF text string, so uacheck could not verify whether it is non-empty.", observed)
		case facts.WhyOptionalContentNameLimit:
			out.undecided(cfg, facts.WhyOptionalContentNameLimit, "The Name entry of "+lower+" exceeds uacheck's cumulative Name byte limit, so uacheck skipped decoding it.", observed)
		default:
			out.undecided(cfg, "name-unreadable", "The Name entry of "+lower+" could not be read.", observed)
		}
	}
}

func optionalContentJudgeAS(out *optionalContentOutcome, cfg *facts.OptionalContentConfig) {
	subject, lower := optionalContentConfigSubject(cfg)
	observed := optionalContentConfigFacts(cfg)
	switch cfg.AS.State {
	case facts.OptionalContentAbsent, facts.OptionalContentNull:
		// ISO 32000-1, 7.3.7 and 7.3.9: a null dictionary entry is equivalent to omitting the entry.
		out.pass()
	case facts.OptionalContentPresent:
		if cfg.AS.ValueKind == "array" {
			out.fail(cfg, "usage-state-present", subject+" contains an AS entry, which allows readers to change layer visibility automatically. Remove the AS entry from this configuration dictionary.", observed)
			return
		}
		observed["value_kind"] = cfg.AS.ValueKind
		out.fail(cfg, "usage-state-malformed", subject+" contains an AS entry with an unexpected value type; the AS key is prohibited in optional content configuration dictionaries. Remove the AS entry from this configuration dictionary.", observed)
	case facts.OptionalContentUnknown:
		switch cfg.AS.Why {
		case facts.WhyDuplicateKey:
			out.undecided(cfg, "usage-state-duplicate-key", subject+" contains more than one AS entry, so uacheck cannot determine its effective value. Remove every AS entry from this configuration dictionary.", observed)
		case facts.WhyMissing:
			out.undecided(cfg, "usage-state-unresolved", "The AS entry of "+lower+" refers to a missing object, so uacheck could not determine whether it is null or present.", observed)
		default:
			out.undecided(cfg, "usage-state-unreadable", "The AS entry of "+lower+" could not be read, so uacheck could not determine whether it is null or present.", observed)
		}
	}
}

func optionalContentReportRootUnknown(out *optionalContentOutcome, oc *facts.OptionalContent, concern string) {
	target := oc.PropertiesTarget()
	if oc.CatalogUnknown {
		optionalContentReportEntryUnknown(out, target, "catalog", "The document catalog", "", "", "a dictionary", oc.Why, oc.ValueKind, "determine "+concern, map[string]any{"entry": "Catalog"})
		return
	}
	optionalContentReportEntryUnknown(out, target, "ocproperties", "The catalog OCProperties entry", "The document catalog", "OCProperties", "a dictionary", oc.Why, oc.ValueKind, "determine "+concern, map[string]any{"entry": "OCProperties"})
}

func optionalContentReportSlotUnknown(out *optionalContentOutcome, slot facts.OptionalContentSlot, concern string) {
	if slot.Default {
		observed := map[string]any{"slot": "D"}
		switch slot.State {
		case facts.OptionalContentAbsent:
			out.undecided(slot, "default-configuration-missing", "The OCProperties dictionary omits the required default configuration (D), so uacheck could not check "+concern+".", observed)
		case facts.OptionalContentNull:
			observed["null"] = true
			out.undecided(slot, "default-configuration-null", "The OCProperties D entry is null instead of a configuration dictionary, so uacheck could not check "+concern+".", observed)
		default:
			optionalContentReportEntryUnknown(out, slot, "default-configuration", "The OCProperties D entry", "The OCProperties dictionary", "D", "a dictionary", slot.Why, slot.ValueKind, "check "+concern, observed)
		}
		return
	}

	observed := map[string]any{
		"slot":         fmt.Sprintf("Configs[%d]", slot.Index),
		"config_index": slot.Index,
	}
	if slot.State == facts.OptionalContentNull {
		observed["null"] = true
		out.undecided(slot, "config-entry-null", "An entry in OCProperties Configs is null instead of a configuration dictionary, so uacheck could not check "+concern+".", observed)
		return
	}
	optionalContentReportEntryUnknown(out, slot, "config-entry", "An entry in OCProperties Configs", "", "", "a dictionary", slot.Why, slot.ValueKind, "check "+concern, observed)
}

func optionalContentReportEntryUnknown(out *optionalContentOutcome, target rule.Target, codePrefix, subject, container, key, wantType, why, valueKind, action string, observed map[string]any) {
	switch why {
	case facts.WhyWrongType:
		observed["value_kind"] = valueKind
		out.undecided(target, codePrefix+"-wrong-type", subject+" is not "+wantType+", so uacheck could not "+action+".", observed)
	case facts.WhyDuplicateKey:
		out.undecided(target, codePrefix+"-duplicate-key", container+" contains more than one "+key+" entry, so uacheck could not "+action+".", observed)
	case facts.WhyMissing:
		if codePrefix == "catalog" {
			out.undecided(target, "catalog-unresolved", subject+" is missing or unresolved, so uacheck could not "+action+".", observed)
			return
		}
		out.undecided(target, codePrefix+"-unresolved", subject+" refers to a missing object, so uacheck could not "+action+".", observed)
	default:
		out.undecided(target, codePrefix+"-unreadable", subject+" could not be read, so uacheck could not "+action+".", observed)
	}
}

func optionalContentReportConfigsLimit(out *optionalContentOutcome, oc *facts.OptionalContent, concern string) {
	out.undecided(oc.ConfigsTarget(), "configs-limit", "The OCProperties Configs array has more entries than uacheck inspects, so uacheck could not check "+concern+".", map[string]any{
		"entry":           "Configs",
		"checked_entries": len(oc.Configs),
		"total_entries":   oc.ConfigsTotal,
	})
}

func optionalContentConfigSubject(cfg *facts.OptionalContentConfig) (upper, lower string) {
	if cfg.Default {
		if len(cfg.AlsoInConfigs) > 0 {
			return "The default optional content configuration (D), which is also referenced in Configs,", "the default optional content configuration (D), which is also referenced in Configs,"
		}
		return "The default optional content configuration (D)", "the default optional content configuration (D)"
	}
	if len(cfg.AlsoInConfigs) > 0 {
		return "This additional optional content configuration in Configs, which is referenced more than once,", "this additional optional content configuration in Configs, which is referenced more than once,"
	}
	return "This additional optional content configuration in Configs", "this additional optional content configuration in Configs"
}

func optionalContentConfigFacts(cfg *facts.OptionalContentConfig) map[string]any {
	observed := map[string]any{}
	if cfg.Default {
		observed["slot"] = "D"
	} else {
		observed["slot"] = fmt.Sprintf("Configs[%d]", cfg.Index)
		observed["config_index"] = cfg.Index
	}
	if len(cfg.AlsoInConfigs) > 0 {
		observed["repeated"] = true
		also := make([]string, len(cfg.AlsoInConfigs))
		for i, idx := range cfg.AlsoInConfigs {
			also[i] = fmt.Sprintf("Configs[%d]", idx)
		}
		observed["also_at"] = also
	}
	return observed
}

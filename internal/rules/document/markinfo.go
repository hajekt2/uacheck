// Package document checks what a file says about itself as a whole.
package document

import (
	"context"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
)

// MarkedTagged checks that the file is tagged PDF: ISO 14289-1, 7.1, has real
// content tagged as in ISO 32000-1, 14.8, and 6.2 keeps the requirements of
// ISO 32000-1: by its 14.8.1 a tagged document has a mark information dictionary
// with Marked set to true and a StructTreeRoot dictionary in the catalog.
func MarkedTagged(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	const id = "document-marked-tagged"
	info, err := doc.MarkInfo(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	const advice = " Export the file again as tagged PDF, or tag its content with a tagging tool, which then sets Marked to true. Setting the entry alone does not tag anything or make the content accessible."
	switch flag := info.Marked; {
	case info.NoCatalog:
		return undecided(id, info, flag.Why, "Marked"), nil
	case flag.Why == "" && !info.Present:
		return failed(id, "mark-info-missing", "The document catalog has no MarkInfo dictionary, so the file does not say that it is tagged."+advice), nil
	case flag.Why == "" && !flag.Set:
		return failed(id, "marked-missing", "The MarkInfo dictionary has no Marked entry, so the file does not say that it is tagged."+advice), nil
	case flag.Why == "" && !flag.Value:
		return failed(id, "marked-false", "The MarkInfo dictionary has Marked set to false, so the file says that it is not tagged."+advice), nil
	case info.StructTreeRoot == facts.Absent:
		return failed(id, "struct-tree-root-missing", "The document catalog has no StructTreeRoot dictionary, so the file has no logical structure tree. Export the file again as tagged PDF, or tag its content with a tagging tool."), nil
	case flag.Why != "":
		return undecided(id, info, flag.Why, "Marked"), nil
	case info.StructTreeRoot == facts.Unknown:
		return undecidedStructTreeRoot(id, info.StructTreeRootWhy), nil
	}
	return passed(id), nil
}

// NoSuspects checks that the file does not flag its own tagging as suspect: the
// Suspects entry is not true, and it is false when absent (ISO 14289-1, 7.1;
// Matterhorn 08-003; ISO 32000-1, Table 321).
func NoSuspects(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	const id = "no-suspect-content-flagged"
	info, err := doc.MarkInfo(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	switch flag := info.Suspects; {
	case flag.Why != "":
		return undecided(id, info, flag.Why, "Suspects"), nil
	case flag.Value:
		return failed(id, "suspects-true", "The MarkInfo dictionary has Suspects set to true: the tool that made the file was not sure that its tagging is right. Check and correct the tags and the reading order, then set Suspects to false or remove it. Changing the entry alone does not fix the content."), nil
	}
	return passed(id), nil
}

func passed(id string) rule.Result {
	return rule.Result{RuleID: id, Outcome: rule.OutcomePass, Counts: rule.Counts{Passed: 1}}
}

func failed(id, code, message string) rule.Result {
	return found(id, rule.OutcomeFail, rule.Counts{Failed: 1}, code, message)
}

// undecided does not speak of an absent entry: that one is decided. A limit of
// uacheck can be the cause, so the message does not call the file damaged.
func undecided(id string, info facts.MarkInfo, why, key string) rule.Result {
	const chain = "References may form a loop or exceed the limit of 32 in a row."
	what := "the " + key + " entry of the MarkInfo dictionary. "
	var cause string
	switch {
	case info.NoCatalog:
		what = "the document catalog, so it does not know what the file says in " + what
		if why == facts.WhyMissing {
			cause = "uacheck could not find the catalog object or found a null value."
		} else {
			cause = "The catalog may not be a dictionary, may be unreadable or may exceed a reader limit. " + chain
		}
	case why == facts.WhyMissing:
		cause = "A reference to the dictionary or the entry names an object that uacheck did not find."
	case why == facts.WhyWrongType:
		cause = "The MarkInfo value is not a dictionary, or the " + key + " value is not true or false."
	case why == facts.WhyDuplicateKey:
		cause = "The MarkInfo key or the " + key + " key is listed more than once."
	default:
		cause = "The object may be unreadable or exceed a reader limit. " + chain
	}
	return found(id, rule.OutcomeUndecided, rule.Counts{}, why, "uacheck could not read "+what+cause+" Export the file again, or correct this with a PDF tool.")
}

func undecidedStructTreeRoot(id, why string) rule.Result {
	const chain = "References may form a loop or exceed the limit of 32 in a row."
	var cause string
	switch why {
	case facts.WhyMissing:
		cause = "A reference to StructTreeRoot names an object that uacheck did not find."
	case facts.WhyWrongType:
		cause = "The StructTreeRoot value is not a dictionary."
	case facts.WhyDuplicateKey:
		cause = "The StructTreeRoot key is listed more than once."
	default:
		cause = "The object may be unreadable or exceed a reader limit. " + chain
	}
	return found(id, rule.OutcomeUndecided, rule.Counts{}, why, "uacheck could not read the StructTreeRoot entry of the document catalog. "+cause+" Export the file again, or correct this with a PDF tool.")
}

func found(id string, outcome rule.Outcome, counts rule.Counts, code, message string) rule.Result {
	return rule.Result{RuleID: id, Outcome: outcome, Counts: counts, Findings: []rule.Finding{{Outcome: outcome, Code: code, Message: message, Target: rule.DocumentTarget()}}}
}

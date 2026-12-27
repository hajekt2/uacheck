package text

import (
	"context"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
)

// TextRunsLanguage implements ISO 14289-1:2014, 7.2 (Matterhorn 11-001): every
// text run drawn on a page (including inside invoked Form XObjects and
// artifacts) shall have a determinable natural language via the nearest
// applicable Lang entry, unless replaced by an enclosing ActualText.
func TextRunsLanguage(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	return runContentLanguageRule(ctx, doc, "text-runs-declare-their-language", contentLangSubject{
		singular: "text drawn on this page",
		entry:    "",
		selectRF: func(cl *facts.ContentLanguage) *facts.ContentLangRuleFacts { return &cl.TextRuns },
	})
}

// ActualTextLanguage implements ISO 14289-1:2014, 7.2 (Matterhorn 11-002):
// every ActualText value on a visited structure element or marked-content
// property list shall have a determinable natural language via the nearest
// applicable Lang entry, unless replaced by an outer ActualText.
func ActualTextLanguage(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	return runContentLanguageRule(ctx, doc, "actualtext-declares-language", contentLangSubject{
		singular: "ActualText value",
		entry:    "ActualText",
		selectRF: func(cl *facts.ContentLanguage) *facts.ContentLangRuleFacts { return &cl.ActualText },
	})
}

// AlternativeTextLanguage implements ISO 14289-1:2014, 7.2 (Matterhorn 11-002):
// every Alt value on a visited structure element or marked-content property
// list shall have a determinable natural language via the nearest applicable
// Lang entry, unless replaced by an enclosing ActualText.
func AlternativeTextLanguage(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	return runContentLanguageRule(ctx, doc, "alternative-text-declares-language", contentLangSubject{
		singular: "alternative text (Alt) value",
		entry:    "Alt",
		selectRF: func(cl *facts.ContentLanguage) *facts.ContentLangRuleFacts { return &cl.AltText },
	})
}

// ExpansionTextLanguage implements ISO 14289-1:2014, 7.2 (Matterhorn 11-002):
// every expansion text (E) value on a visited structure element or
// marked-content property list shall have a determinable natural language via
// the nearest applicable Lang entry. ActualText does not excuse E.
func ExpansionTextLanguage(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	return runContentLanguageRule(ctx, doc, "expansion-text-declares-language", contentLangSubject{
		singular: "expansion text (E) value",
		entry:    "E",
		selectRF: func(cl *facts.ContentLanguage) *facts.ContentLangRuleFacts { return &cl.Expansion },
	})
}

type contentLangSubject struct {
	singular string
	entry    string
	selectRF func(*facts.ContentLanguage) *facts.ContentLangRuleFacts
}

func runContentLanguageRule(ctx context.Context, doc *facts.Document, ruleID string, subj contentLangSubject) (rule.Result, error) {
	cl, err := doc.ContentLanguage(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	rf := subj.selectRF(cl)
	res := rule.Result{
		RuleID: ruleID,
		Counts: rule.Counts{
			Passed: rf.Passed,
			Failed: rf.Failed,
		},
	}
	for _, issue := range rf.Failures {
		res.Findings = append(res.Findings, rule.Finding{
			RuleID:  ruleID,
			Outcome: rule.OutcomeFail,
			Code:    issue.Code,
			Message: contentLangMessage(subj, issue),
			Facts:   issue.Facts,
			Target:  issue.Target,
		})
	}
	for _, issue := range rf.Undecided {
		res.Findings = append(res.Findings, rule.Finding{
			RuleID:  ruleID,
			Outcome: rule.OutcomeUndecided,
			Code:    issue.Code,
			Message: contentLangMessage(subj, issue),
			Facts:   issue.Facts,
			Target:  issue.Target,
		})
	}
	if rf.DroppedFailures > 0 {
		res.Drop(rule.OutcomeFail, rf.DroppedFailures)
	}
	if rf.DroppedUndecided > 0 {
		res.Drop(rule.OutcomeUndecided, rf.DroppedUndecided)
	}
	switch {
	case res.Counts.Failed > 0:
		res.Outcome = rule.OutcomeFail
	case len(res.Findings) > 0 || rf.DroppedUndecided > 0:
		res.Outcome = rule.OutcomeUndecided
	case res.Counts.Passed > 0:
		res.Outcome = rule.OutcomePass
	default:
		res.Outcome = rule.OutcomeNotApplicable
	}
	return res, nil
}

func contentLangMessage(subj contentLangSubject, issue facts.ContentLangIssue) string {
	switch issue.Kind {
	case facts.CLFailLanguageMissing:
		if subj.entry == "" {
			return "Text drawn here has no declared natural language: neither an enclosing tag nor the document catalog declares Lang. Declare the document language in the catalog, or set Lang on the enclosing structure element or Span."
		}
		return "This " + subj.singular + " has no declared natural language: neither the enclosing tag nor the document catalog declares Lang. Declare the document language in the catalog, or set Lang on the element or Span that carries " + subj.entry + "."

	case facts.CLFailLanguageEmptyCatalog:
		if subj.entry == "" {
			return "Text drawn here has no declared natural language because the document catalog Lang entry is empty or white space and no enclosing tag declares Lang. Set the catalog Lang entry to a language tag such as 'en' or 'en-GB', or set Lang on the enclosing tag."
		}
		return "This " + subj.singular + " has no declared natural language because the document catalog Lang entry is empty or white space and no enclosing tag declares Lang. Set the catalog Lang entry to a language tag such as 'en' or 'en-GB', or set Lang on the element or Span that carries " + subj.entry + "."

	case facts.CLFailLanguageEmptyScope:
		if subj.entry == "" {
			return "Text drawn here has no declared natural language because the nearest enclosing Lang entry is empty or white space, which declares the language unknown and blocks inheritance from outer tags and the document catalog. Replace that empty Lang entry with a language tag or remove it so the outer language applies."
		}
		return "This " + subj.singular + " has no declared natural language because the nearest applicable Lang entry is empty or white space, which declares the language unknown and blocks inheritance from outer tags and the document catalog. Replace that empty Lang entry with a language tag or remove it so the outer language applies."

	case facts.CLUndecidedCatalog:
		switch issue.Why {
		case facts.WhyDuplicateKey:
			return "The file trailer lists Root, Encrypt or a cross-reference key more than once, so uacheck cannot tell which document catalog or language applies. Export the file again."
		case facts.WhyWrongType:
			return "The document catalog is not a dictionary, so uacheck could not read the document language. Export the file again."
		case facts.WhyMissing:
			return "The document catalog is missing or unresolved, so uacheck could not read the document language. Export the file again."
		default:
			return "The document catalog could not be read, so uacheck could not determine the inherited document language. Export the file again."
		}

	case facts.CLUndecidedCatalogLang:
		switch issue.Why {
		case facts.WhyWrongType:
			return "The document catalog Lang entry is not a text string, so uacheck cannot determine the inherited language for " + subj.singular + ". Replace the catalog Lang entry with a text string such as 'en' or 'en-GB'."
		case facts.WhyDuplicateKey:
			return "The document catalog has more than one Lang entry, so uacheck cannot tell which default language applies to " + subj.singular + ". Keep a single catalog Lang entry."
		case facts.WhyMissing:
			return "The document catalog Lang entry refers to a missing object, so uacheck could not determine the inherited language for " + subj.singular + "."
		case facts.WhyOutlineLangEscape:
			return "The document catalog Lang entry contains a Unicode language escape sequence, so uacheck does not decide what inherited language applies to " + subj.singular + ". Write the catalog Lang entry as a plain language tag."
		case facts.WhyOutlineLangLimit:
			return "The document catalog Lang entry exceeds uacheck's byte limit, so uacheck could not determine the inherited language for " + subj.singular + "."
		case facts.WhyBadText:
			return "The document catalog Lang entry is not a valid PDF text string, so uacheck could not determine the inherited language for " + subj.singular + ". Replace it with a valid text string such as 'en' or 'en-GB'."
		default:
			return "The document catalog Lang entry could not be read, so uacheck could not determine the inherited language for " + subj.singular + "."
		}

	case facts.CLUndecidedScopeLang:
		switch issue.Why {
		case facts.WhyWrongType:
			return "An enclosing Lang entry is not a text string, so uacheck cannot determine the language of " + subj.singular + ". Replace that Lang entry with a text string such as 'en' or 'en-GB'."
		case facts.WhyDuplicateKey:
			return "An enclosing dictionary contains more than one Lang entry, so uacheck cannot determine which language applies to " + subj.singular + ". Keep a single Lang entry."
		case facts.WhyMissing:
			return "An enclosing Lang entry or parent structure reference refers to a missing object, so uacheck could not determine the language of " + subj.singular + "."
		case facts.WhyOutlineLangEscape:
			return "An enclosing Lang entry contains a Unicode language escape sequence, so uacheck does not decide the language of " + subj.singular + ". Write Lang as a plain language tag."
		case facts.WhyOutlineLangLimit:
			return "An enclosing Lang entry exceeds uacheck's byte limit, so uacheck could not determine the language of " + subj.singular + "."
		case facts.WhyBadText:
			return "An enclosing Lang entry is not a valid PDF text string, so uacheck could not determine the language of " + subj.singular + ". Replace it with a valid text string such as 'en' or 'en-GB'."
		case facts.WhyBadMCID:
			return "A marked-content sequence has an invalid MCID, so uacheck could not look up its structure element or language."
		case facts.WhyParentMissing:
			return "An associated structure element is missing its required P (parent) entry, so uacheck could not trace its inherited language."
		case facts.WhyKidLoop:
			return "A structure parent chain forms a cycle, so uacheck could not trace the inherited language."
		case facts.WhyDepthLimit:
			return "A structure parent chain exceeds uacheck's nesting depth limit, so uacheck could not trace the inherited language."
		case facts.WhyNodeLimit:
			return "The structure parent tree exceeds uacheck's node limit, so uacheck could not resolve the enclosing element's language."
		default:
			return "An enclosing Lang entry or structure link could not be read, so uacheck could not determine the language of " + subj.singular + "."
		}

	case facts.CLUndecidedEntry:
		switch issue.Why {
		case facts.WhyWrongType:
			return "The " + subj.entry + " entry here is not a text string, so uacheck cannot decide whether it carries text that needs a language. Replace it with a PDF text string or remove it."
		case facts.WhyDuplicateKey:
			return "This dictionary contains more than one " + subj.entry + " entry, so uacheck cannot tell which value a reader uses. Keep a single " + subj.entry + " entry."
		case facts.WhyMissing:
			return "The " + subj.entry + " entry refers to a missing object, so uacheck could not read it."
		case facts.WhyBadText:
			return "The " + subj.entry + " entry is not a valid PDF text string, so uacheck could not decide this rule for it."
		default:
			return "The " + subj.entry + " entry could not be read, so uacheck could not decide this rule for it."
		}

	case facts.CLUndecidedActualTextUnknown:
		return "An enclosing ActualText entry could not be read or verified, so uacheck cannot tell whether it replaces " + subj.singular + "."

	case facts.CLUndecidedActualTextReachability:
		return "An associated structure element carries ActualText, but the structure tree walk was incomplete, so uacheck cannot establish whether that ActualText is visited and replaces " + subj.singular + "."

	case facts.CLUndecidedSharedElement:
		return "This structure element is listed in more than one place in the structure tree, so uacheck cannot determine which parent's Lang or ActualText applies."

	case facts.CLUndecidedPageTree:
		switch issue.Why {
		case facts.WhyDuplicateKey:
			return "The page tree or catalog Pages entry has a duplicate key, so uacheck cannot confirm that every page was checked."
		case facts.WhyWrongType:
			return "The catalog Pages entry or a page-tree node has the wrong type, so uacheck cannot confirm that every page was checked."
		case facts.WhyMissing:
			return "The catalog Pages entry or a page-tree node is missing or unresolved, so uacheck cannot confirm that every page was checked."
		default:
			return "The page tree is incomplete or its page counts do not match the pages read, so uacheck cannot confirm that every page was checked."
		}

	case facts.CLUndecidedPageContent:
		switch issue.Why {
		case facts.WhyContentLimit:
			return "Reading the content of this page reached uacheck's work or byte limit, so the remaining content on this page was not checked."
		case facts.WhyContentInvalid:
			return "The content stream of this page has invalid syntax or unbalanced operators, so the remaining content on this page was not checked."
		case facts.WhyFormXObjectCycle:
			return "A Form XObject referenced on this page invokes itself in a cycle, so uacheck could not finish checking its content."
		case facts.WhyDepthLimit:
			return "Nested Form XObjects or marked-content sequences on this page exceed uacheck's depth limit, so the remaining content was not checked."
		case facts.WhyDuplicateKey:
			return "A content, resource or property dictionary on this page contains a duplicate key, so the remaining content on this page was not checked."
		case facts.WhyPropertiesUnreadable:
			return "A marked-content property dictionary on this page could not be resolved, so the remaining content on this page was not checked."
		case facts.WhyFormUnreadable:
			return "An XObject referenced on this page could not be read, so its content was not checked."
		default:
			return "The content of this page could not be read completely, so uacheck could not check all of its content."
		}

	case facts.CLUndecidedTreeGap:
		return "The structure tree is not completely known here, so there may be elements with " + subj.entry + " that uacheck could not check."

	case facts.CLUndecidedUnknownTypeBranch:
		return "The structure type of this element could not be determined, so uacheck cannot tell whether it is Private and whether " + subj.entry + " values below it apply."

	default:
		return "uacheck could not establish all required facts for " + subj.singular + ", so this rule was not decided."
	}
}

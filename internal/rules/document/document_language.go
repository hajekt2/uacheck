package document

import (
	"context"
	"slices"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
)

// LanguageWellFormed checks that every Lang entry in the document catalog, on a
// visited structure element, or in a marked-content property list is a language
// identifier: the empty string or a well-formed language tag (ISO 14289-1, 7.2;
// Matterhorn 11-001; ISO 32000-1, 14.9.2.2). Whether the language exists is not
// checked. A missing entry is for the rules that look at text.
func LanguageWellFormed(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	const id = "document-language-well-formed"
	lang, err := doc.CatalogLanguage(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	if lang.CatalogUnknown {
		return languageUndecided(id, lang), nil
	}
	res := rule.Result{RuleID: id}
	switch lang.State {
	case facts.TagAbsent:
	case facts.TagEmpty, facts.TagWellFormed:
		res.Counts.Passed++
	case facts.TagMalformed:
		res.Counts.Failed++
		res.Findings = append(res.Findings, rule.Finding{
			RuleID:  id,
			Outcome: rule.OutcomeFail,
			Code:    "language-not-a-tag",
			Message: "The catalog Lang entry is not a language tag: " + languageProblem(lang.Problem) + ". Write it as a tag such as 'en' or 'en-GB', with hyphens and no spaces.",
			Facts:   map[string]any{"problem": lang.Problem, "bytes": lang.Bytes},
			Target:  lang,
		})
	default:
		res.Findings = append(res.Findings, languageUndecided(id, lang).Findings...)
	}

	cl, err := doc.ContentLanguage(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	rf := &cl.LangSyntax
	res.Counts.Passed += rf.Passed
	res.Counts.Failed += rf.Failed
	for _, issue := range rf.Failures {
		res.Findings = append(res.Findings, rule.Finding{
			RuleID:  id,
			Outcome: rule.OutcomeFail,
			Code:    issue.Code,
			Message: langSyntaxMessage(issue),
			Facts:   issue.Facts,
			Target:  issue.Target,
		})
	}
	for _, issue := range rf.Undecided {
		res.Findings = append(res.Findings, rule.Finding{
			RuleID:  id,
			Outcome: rule.OutcomeUndecided,
			Code:    issue.Code,
			Message: langSyntaxMessage(issue),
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

// LanguageKnown advises when the catalog Lang entry names no language that
// ISO 639 lists, so that a screen reader may have no voice for it. An empty entry
// is a legal way to say that the language is unknown, and names no code to check.
func LanguageKnown(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	const id = "document-language-names-known-language"
	lang, err := doc.CatalogLanguage(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	warn := func(code, message string, observed map[string]any) rule.Result {
		return languageFinding(id, lang, rule.OutcomeWarn, rule.Counts{Warned: 1}, code, message, observed)
	}
	switch lang.State {
	case facts.TagAbsent:
		return rule.Result{RuleID: id, Outcome: rule.OutcomeNotApplicable}, nil
	case facts.TagEmpty:
		return passed(id), nil
	case facts.TagMalformed:
		return warn("language-not-a-tag", "The catalog Lang entry is not a language tag, so a screen reader cannot take a language from it. Write it as a tag such as 'en' or 'en-GB'; the same change answers document-language-well-formed.",
			map[string]any{"problem": lang.Problem}), nil
	case facts.TagWellFormed:
	default:
		return languageUndecided(id, lang), nil
	}

	observed := map[string]any{"primary_subtag": lang.Primary}
	switch {
	case knownLanguageCode(lang.Primary):
		return passed(id), nil
	case lang.Primary == "i" && lang.HasSubtags:
		return warn("language-tag-registered-form", "The catalog Lang entry starts with 'i-', an older form of registered tags that is no longer recommended. Use the ISO 639 code of the language.", observed), nil
	case lang.Primary == "x" && lang.HasSubtags:
		return warn("language-private-use", "The catalog Lang entry is a private use tag, which a screen reader cannot be expected to know. Use the ISO 639 code of the language, such as 'en' or 'nb'.", observed), nil
	}
	return warn("language-code-unknown", "The catalog Lang entry starts with '"+lang.Primary+"', which is not an ISO 639-1, ISO 639-2/T or ISO 639-3 code. Use the code of the document language, such as 'en' or 'nb'.", observed), nil
}

// knownLanguageCode reports whether a lower case primary subtag is listed: two
// letters in ISO 639-1, three in ISO 639-2/T or ISO 639-3.
func knownLanguageCode(code string) bool {
	listed := func(set []string) bool {
		_, ok := slices.BinarySearch(set, code)
		return ok
	}
	switch len(code) {
	case 2:
		return listed(iso6391Codes)
	case 3:
		return listed(iso6392TCodes) || listed(iso6393Codes)
	}
	return false
}

func languageProblem(problem string) string {
	switch problem {
	case facts.TagNotDecodable:
		return "its bytes are not a valid text string"
	case facts.TagNotASCII:
		return "it has a character outside ASCII"
	case facts.TagWhiteSpace:
		return "it has white space"
	case facts.TagUnderscore:
		return "it uses an underscore instead of a hyphen"
	case facts.TagEmptySubtag:
		return "a hyphen stands at the start or end, or two hyphens stand together"
	case facts.TagLongSubtag:
		return "a part between hyphens has more than eight characters"
	case facts.TagPrimaryDigits:
		return "the part before the first hyphen has a digit"
	}
	return "it has a character other than a letter, digit or hyphen"
}

func languageFinding(id string, lang *facts.CatalogLanguage, outcome rule.Outcome, counts rule.Counts, code, message string, observed map[string]any) rule.Result {
	return rule.Result{RuleID: id, Outcome: outcome, Counts: counts, Findings: []rule.Finding{{RuleID: id, Outcome: outcome, Code: code, Message: message, Facts: observed, Target: lang}}}
}

func languageUndecided(id string, lang *facts.CatalogLanguage) rule.Result {
	observed := map[string]any{"entry": "Lang"}
	code, message := "", ""
	if lang.CatalogUnknown {
		observed["entry"] = "Catalog"
		switch lang.Why {
		case facts.WhyDuplicateKey:
			code, message = "catalog-duplicate-key", "The file trailer lists Root, Encrypt or a cross-reference key more than once, so uacheck cannot tell which document catalog or language a reader takes from the file. Export the file again."
		case facts.WhyWrongType:
			code, message = "catalog-wrong-type", "The document catalog is not a dictionary, so uacheck could not read the document language. Export the file again."
		case facts.WhyMissing:
			code, message = "catalog-unresolved", "The document catalog is missing or unresolved, so uacheck could not read the document language. Export the file again."
		default:
			code, message = "catalog-unreadable", "The document catalog could not be read, so uacheck could not read the document language. Export the file again."
		}
	} else {
		switch lang.Why {
		case facts.WhyWrongType:
			code, message = "catalog-lang-wrong-type", "The catalog Lang entry is not a text string, so uacheck does not decide this rule. Replace it with a text string such as 'en' or 'en-GB'."
		case facts.WhyDuplicateKey:
			code, message = "catalog-lang-duplicate-key", "The document catalog has more than one Lang entry, so uacheck cannot tell which one a reader uses. Keep one."
		case facts.WhyMissing:
			code, message = "catalog-lang-unresolved", "The catalog Lang entry refers to a missing object, so uacheck could not read it. Write the entry again."
		case facts.WhyOutlineLangEscape:
			code, message = "catalog-lang-escape", "The catalog Lang entry contains a Unicode language escape sequence, so uacheck does not decide this rule. Write the entry as a plain language tag."
		case facts.WhyOutlineLangLimit:
			code, message = "catalog-lang-read-limit", "The catalog Lang entry exceeds uacheck's byte limit, so uacheck did not read it. Write it as a language tag such as 'en' or 'en-GB'."
		default:
			code, message = "catalog-lang-unreadable", "The catalog Lang entry could not be read. Write the entry again or export the file again."
		}
	}
	if lang.ValueKind != "" {
		observed["value_kind"] = lang.ValueKind
	}
	return languageFinding(id, lang, rule.OutcomeUndecided, rule.Counts{}, code, message, observed)
}

func langSyntaxMessage(issue facts.ContentLangIssue) string {
	where := "this structure element"
	if src, _ := issue.Facts["source"].(string); src == "marked-content" {
		where = "this marked-content sequence"
	}
	switch issue.Kind {
	case facts.CLFailLangMalformed:
		return "The Lang entry on " + where + " is not a language tag: " + languageProblem(issue.Why) + ". Write it as a tag such as 'en' or 'en-GB', with hyphens and no spaces."
	case facts.CLUndecidedLangSyntax:
		switch issue.Why {
		case facts.WhyWrongType:
			return "The Lang entry on " + where + " is not a text string, so uacheck does not decide this rule. Replace it with a text string such as 'en' or 'en-GB'."
		case facts.WhyDuplicateKey:
			return "The dictionary on " + where + " has more than one Lang entry, so uacheck cannot tell which one a reader uses. Keep one."
		case facts.WhyMissing:
			return "The Lang entry on " + where + " refers to a missing object, so uacheck could not read it. Write the entry again."
		case facts.WhyOutlineLangEscape:
			return "The Lang entry on " + where + " contains a Unicode language escape sequence, so uacheck does not decide this rule. Write the entry as a plain language tag."
		case facts.WhyOutlineLangLimit:
			return "The Lang entry on " + where + " exceeds uacheck's byte limit, so uacheck did not read it. Write it as a language tag such as 'en' or 'en-GB'."
		default:
			return "The Lang entry on " + where + " could not be read. Write the entry again or export the file again."
		}
	case facts.CLUndecidedPageTree:
		return "The page tree is incomplete or could not be read, so uacheck could not check every marked-content Lang entry."
	case facts.CLUndecidedPageContent:
		return "The content of this page could not be read completely, so uacheck could not check every marked-content Lang entry."
	case facts.CLUndecidedTreeGap:
		return "The structure tree is not completely known here, so there may be structure elements with Lang entries that uacheck could not check."
	case facts.CLUndecidedUnknownTypeBranch:
		return "The structure type of this element could not be determined, so uacheck cannot tell whether it is Private and whether Lang entries below it apply."
	default:
		return "uacheck could not check every Lang entry, so this rule was not decided."
	}
}

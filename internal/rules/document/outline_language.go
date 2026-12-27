package document

import (
	"context"
	"fmt"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
)

// OutlineLanguage implements ISO 14289-1:2014, 7.2 (Matterhorn 11-003): the
// natural language of every bookmark (outline item) title shall be
// determinable, either from the document catalog Lang entry (ISO 32000-1,
// 14.9.2) or from UTF-16BE inline language escape sequences (ISO 32000-1,
// 7.9.2.2). Document language syntax and ISO 639 membership belong to other
// rules.
func OutlineLanguage(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	outline, err := doc.Outline(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	out := outlineOutcome{result: rule.Result{RuleID: "outline-text-declares-language"}}

	switch outline.State {
	case facts.OutlineEntryAbsent, facts.OutlineEntryNull:
		return out.finish(), nil
	case facts.OutlineEntryUnknown:
		outlineReportRootUnknown(&out, outline)
		return out.finish(), nil
	}

	affectedByUnknownLang := 0
	for _, item := range outline.Items {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		if outlineJudgeItem(&out, item, outline.Lang) {
			affectedByUnknownLang++
		}
	}

	if affectedByUnknownLang > 0 {
		outlineReportCatalogLangUnknown(&out, outline, affectedByUnknownLang)
	}

	for _, prob := range outline.BranchProblems {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		outlineReportBranchProblem(&out, prob)
	}

	if outline.ItemsTruncated {
		out.undecided(
			outline.ItemsLimitTarget(),
			facts.WhyOutlineItemLimit,
			fmt.Sprintf("The document outline has more than %d bookmarks, so uacheck could not check the remaining bookmarks.", outline.ItemLimit),
			map[string]any{
				"checked_items": len(outline.Items),
				"item_limit":    outline.ItemLimit,
			},
		)
	}

	return out.finish(), nil
}

type outlineOutcome struct {
	result rule.Result
}

func (o *outlineOutcome) pass() { o.result.Counts.Passed++ }

func (o *outlineOutcome) fail(target rule.Target, code, message string, observed map[string]any) {
	o.result.Counts.Failed++
	o.add(rule.OutcomeFail, target, code, message, observed)
}

func (o *outlineOutcome) undecided(target rule.Target, code, message string, observed map[string]any) {
	o.add(rule.OutcomeUndecided, target, code, message, observed)
}

func (o *outlineOutcome) add(outcome rule.Outcome, target rule.Target, code, message string, observed map[string]any) {
	o.result.Findings = append(o.result.Findings, rule.Finding{
		RuleID:  o.result.RuleID,
		Outcome: outcome,
		Code:    code,
		Message: message,
		Facts:   observed,
		Target:  target,
	})
}

func (o *outlineOutcome) finish() rule.Result {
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

// outlineJudgeItem judges one outline item and reports whether its verdict
// depended on an unknown catalog Lang entry.
func outlineJudgeItem(out *outlineOutcome, item *facts.OutlineItem, lang facts.CatalogLang) bool {
	observed := map[string]any{
		"outline_path": item.Path,
		"depth":        item.Depth,
	}
	title := item.Title
	switch title.State {
	case facts.OutlineEntryAbsent:
		out.undecided(item, "title-missing", "This bookmark omits the required Title entry, so uacheck cannot determine its text or language. Add a PDF text string Title entry.", observed)
		return false
	case facts.OutlineEntryNull:
		observed["null_equivalent"] = true
		out.undecided(item, "title-null", "This bookmark's Title entry is null or refers to an undefined object (treated as absent), so uacheck cannot determine its text or language. Replace the written Title entry in place with a PDF text string.", observed)
		return false
	case facts.OutlineEntryUnknown:
		outlineReportTitleUnknown(out, item, observed)
		return false
	}

	if title.Blank {
		// Empty or whitespace-only title contains no natural-language text.
		return false
	}
	if title.CoveredByInlineLang {
		// All non-whitespace title text is covered by valid UTF-16BE inline
		// language escape sequences, overriding any catalog Lang entry.
		out.pass()
		return false
	}

	switch lang.State {
	case facts.CatalogLangDeclared:
		out.pass()
		return false
	case facts.CatalogLangUnknown:
		return true
	}

	if title.HasUnescapedPrefix {
		observed["inline_language_escapes"] = title.EscapeCount
		switch lang.State {
		case facts.CatalogLangNull:
			observed["catalog_lang_null_equivalent"] = true
			out.fail(item, "title-language-partial", "Opening text of this bookmark title precedes its first Unicode language escape, and the catalog Lang entry is null or refers to an undefined object (treated as absent). Replace the written catalog Lang entry in place with a language tag such as 'en' or 'en-GB', or add a UTF-16BE language escape before the opening text.", observed)
		case facts.CatalogLangEmpty:
			observed["catalog_lang_empty"] = true
			out.fail(item, "title-language-partial", "Opening text of this bookmark title precedes its first Unicode language escape, and the catalog Lang entry is empty. Replace the written catalog Lang entry in place with a language tag such as 'en' or 'en-GB', or add a UTF-16BE language escape before the opening text.", observed)
		case facts.CatalogLangBlank:
			observed["catalog_lang_blank"] = true
			out.fail(item, "title-language-partial", "Opening text of this bookmark title precedes its first Unicode language escape, and the catalog Lang entry contains only white space. Replace the written catalog Lang entry in place with a language tag such as 'en' or 'en-GB', or add a UTF-16BE language escape before the opening text.", observed)
		default:
			out.fail(item, "title-language-partial", "Opening text of this bookmark title precedes its first Unicode language escape, and the catalog has no Lang entry. Add a catalog Lang entry for the document language, or add a UTF-16BE language escape before the opening text.", observed)
		}
		return false
	}

	switch lang.State {
	case facts.CatalogLangNull:
		observed["null_equivalent"] = true
		out.fail(item, "language-null", "This bookmark title has no declared language because the catalog Lang entry is null or refers to an undefined object (treated as absent) and Title has no Unicode language escape. Replace the written catalog Lang entry in place with a language tag such as 'en' or 'en-GB', or declare the language in a UTF-16BE Title string.", observed)
	case facts.CatalogLangEmpty:
		out.fail(item, "language-empty", "This bookmark title has no declared language because the catalog Lang entry is empty (indicating an unknown language) and Title has no Unicode language escape. Replace the written catalog Lang entry in place with a language tag such as 'en' or 'en-GB', or declare the language in a UTF-16BE Title string.", observed)
	case facts.CatalogLangBlank:
		out.fail(item, "language-blank", "This bookmark title has no declared language because the catalog Lang entry contains only white space and Title has no Unicode language escape. Replace the written catalog Lang entry in place with a language tag such as 'en' or 'en-GB', or declare the language in a UTF-16BE Title string.", observed)
	default:
		out.fail(item, "language-missing", "This bookmark title has no declared language because the catalog has no Lang entry and Title has no Unicode language escape. Add a catalog Lang entry for the document language, or declare the language in a UTF-16BE Title string.", observed)
	}
	return false
}

func outlineReportTitleUnknown(out *outlineOutcome, item *facts.OutlineItem, observed map[string]any) {
	switch item.Title.Why {
	case facts.WhyWrongType:
		observed["value_kind"] = item.Title.ValueKind
		out.undecided(item, "title-wrong-type", "This bookmark's Title entry is not a text string, so uacheck cannot determine its natural language. Replace the Title entry with a PDF text string.", observed)
	case facts.WhyDuplicateKey:
		out.undecided(item, "title-duplicate-key", "This bookmark contains more than one Title entry, so uacheck cannot determine which title a reader uses. Keep a single Title text string.", observed)
	case facts.WhyMissing:
		out.undecided(item, "title-unresolved", "This bookmark's Title entry refers to a missing object, so uacheck could not read it.", observed)
	case facts.WhyOutlineTitleEscapeInvalid:
		out.undecided(item, facts.WhyOutlineTitleEscapeInvalid, "This bookmark's Unicode Title has a malformed or unterminated language escape, so uacheck cannot establish its inline override. Write each UTF-16BE escape as U+001B, a 2-letter ISO 639 code (and optional 2-letter ISO 3166 country code) in ASCII, and U+001B.", observed)
	case facts.WhyOutlineTitleLangUnrecognized:
		out.undecided(item, facts.WhyOutlineTitleLangUnrecognized, "uacheck cannot verify a language or country code in this bookmark's Unicode Title escape sequence, so it does not establish an inline language override. Use a current 2-letter ISO 639-1 language code and optional 2-letter ISO 3166-1 country code (for example 'en' or 'enUS').", observed)
	case facts.WhyBadText:
		out.undecided(item, "title-undecodable", "This bookmark's Title entry is not a valid PDF text string, so uacheck could not verify its natural language.", observed)
	case facts.WhyOutlineTitleLimit:
		out.undecided(item, facts.WhyOutlineTitleLimit, "This bookmark's Title entry exceeds uacheck's cumulative bookmark title byte limit, so uacheck skipped decoding it.", observed)
	default:
		out.undecided(item, "title-unreadable", "This bookmark's Title entry could not be read.", observed)
	}
}

func outlineReportRootUnknown(out *outlineOutcome, outline *facts.Outline) {
	target := outline.RootTarget()
	if outline.CatalogUnknown {
		observed := map[string]any{"entry": "Catalog"}
		switch outline.Why {
		case facts.WhyWrongType:
			observed["value_kind"] = outline.ValueKind
			out.undecided(target, "catalog-wrong-type", "The document catalog is not a dictionary, so uacheck could not determine whether the document has bookmarks.", observed)
		case facts.WhyDuplicateKey:
			out.undecided(target, "catalog-duplicate-key", "The document catalog has a duplicate entry, so uacheck could not determine whether the document has bookmarks.", observed)
		case facts.WhyMissing:
			out.undecided(target, "catalog-unresolved", "The document catalog is missing or unresolved, so uacheck could not determine whether the document has bookmarks.", observed)
		default:
			out.undecided(target, "catalog-unreadable", "The document catalog could not be read, so uacheck could not determine whether the document has bookmarks.", observed)
		}
		return
	}

	observed := map[string]any{"entry": "Outlines"}
	switch outline.Why {
	case facts.WhyWrongType:
		observed["value_kind"] = outline.ValueKind
		out.undecided(target, "outlines-wrong-type", "The catalog Outlines entry is not a dictionary, so uacheck could not read the document's bookmarks. Repair Outlines to refer to the outline dictionary while preserving bookmark order and destinations.", observed)
	case facts.WhyDuplicateKey:
		out.undecided(target, "outlines-duplicate-key", "The document catalog contains more than one Outlines entry, so uacheck could not determine which outline hierarchy a reader uses. Keep a single Outlines entry.", observed)
	case facts.WhyMissing:
		out.undecided(target, "outlines-unresolved", "The catalog Outlines entry refers to a missing object, so uacheck could not read the document's bookmarks.", observed)
	default:
		out.undecided(target, "outlines-unreadable", "The catalog Outlines entry could not be read, so uacheck could not read the document's bookmarks.", observed)
	}
}

func outlineReportCatalogLangUnknown(out *outlineOutcome, outline *facts.Outline, affected int) {
	target := outline.LangTarget()
	observed := map[string]any{
		"entry":              "Lang",
		"affected_bookmarks": affected,
	}
	switch outline.Lang.Why {
	case facts.WhyWrongType:
		observed["value_kind"] = outline.Lang.ValueKind
		out.undecided(target, "catalog-lang-wrong-type", "The document catalog Lang entry is not a text string, so uacheck cannot determine the inherited natural language of bookmarks without an inline language override. Replace the catalog Lang entry with a text string language tag such as 'en' or 'en-GB'.", observed)
	case facts.WhyDuplicateKey:
		out.undecided(target, "catalog-lang-duplicate-key", "The document catalog contains more than one Lang entry, so uacheck cannot determine which default language applies to bookmarks. Keep a single catalog Lang text string.", observed)
	case facts.WhyMissing:
		out.undecided(target, "catalog-lang-unresolved", "The document catalog Lang entry refers to a missing object, so uacheck could not determine the inherited natural language of bookmarks.", observed)
	case facts.WhyOutlineLangEscape:
		out.undecided(target, "catalog-lang-escape", "The document catalog Lang entry contains a Unicode language escape sequence, so uacheck does not decide what inherited language applies to bookmarks. Write the catalog Lang entry as a plain language tag without escape sequences.", observed)
	case facts.WhyBadText:
		out.undecided(target, "catalog-lang-undecodable", "The document catalog Lang entry is not a valid PDF text string, so uacheck could not determine the inherited natural language of bookmarks. Replace it with a valid text string language tag such as 'en' or 'en-GB'.", observed)
	case facts.WhyOutlineLangLimit:
		out.undecided(target, "catalog-lang-read-limit", "The document catalog Lang entry exceeds uacheck's byte limit, so uacheck could not determine the inherited natural language of bookmarks.", observed)
	default:
		out.undecided(target, "catalog-lang-unreadable", "The document catalog Lang entry could not be read, so uacheck could not determine the inherited natural language of bookmarks.", observed)
	}
}

func outlineReportBranchProblem(out *outlineOutcome, prob facts.OutlineBranchProblem) {
	observed := map[string]any{
		"outline_path": prob.ParentPath,
		"link":         prob.Link,
	}
	switch prob.Why {
	case facts.WhyOutlineCycle:
		out.undecided(prob, facts.WhyOutlineCycle, "A bookmark "+prob.Link+" link forms a cycle in the outline hierarchy, so uacheck could not traverse every bookmark. Repair First, Next, Prev, and Last links into a tree while preserving reading order and destinations.", observed)
	case facts.WhyOutlineAlias:
		out.undecided(prob, facts.WhyOutlineAlias, "A bookmark "+prob.Link+" link points to an outline item already visited in another branch, so uacheck did not traverse it again. Give each bookmark its own outline item dictionary while preserving reading order and destinations.", observed)
	case facts.WhyOutlineMissingFirst:
		out.undecided(prob, facts.WhyOutlineMissingFirst, "This outline container indicates bookmarks via Last or Count, but First is absent, null, or refers to an undefined object, so uacheck could not traverse them. Restore or replace First in place and repair the First/Next chain in reading order without dropping bookmarks or destinations.", observed)
	case facts.WhyOutlineLastMismatch:
		out.undecided(prob, facts.WhyOutlineLastMismatch, "The Last entry does not refer to a bookmark visited within this container's First/Next subtree, so bookmarks may be unvisited or linked out of scope. Repair the Next and Last links in reading order without dropping bookmarks or destinations.", observed)
	case facts.WhyOutlineDepthLimit:
		observed["depth_limit"] = prob.DepthLimit
		out.undecided(prob, facts.WhyOutlineDepthLimit, fmt.Sprintf("The outline hierarchy exceeds uacheck's maximum nesting depth of %d, so deeper bookmarks in this branch were not checked.", prob.DepthLimit), observed)
	case facts.WhyWrongType:
		observed["value_kind"] = prob.ValueKind
		out.undecided(prob, "outline-branch-wrong-type", "An outline "+prob.Link+" entry has the wrong type, so uacheck could not verify that branch. Repair "+prob.Link+" in place while preserving bookmark order and destinations.", observed)
	case facts.WhyDuplicateKey:
		out.undecided(prob, "outline-branch-duplicate-key", "An outline dictionary contains more than one "+prob.Link+" entry, so uacheck could not verify that branch. Keep the single intended "+prob.Link+" entry while preserving bookmark order and destinations.", observed)
	case facts.WhyMissing:
		out.undecided(prob, "outline-branch-unresolved", "An outline "+prob.Link+" entry refers to a missing object, so uacheck could not verify that branch.", observed)
	default:
		out.undecided(prob, "outline-branch-unreadable", "An outline "+prob.Link+" entry could not be read, so uacheck could not verify that branch.", observed)
	}
}

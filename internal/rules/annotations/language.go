package annotations

import (
	"cmp"
	"context"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
)

const textDeclaresLanguageID = "annotation-text-declares-language"

// TextDeclaresLanguage implements ISO 14289-1:2014, 7.2 (Matterhorn 11-004):
// the Contents text of every visible annotation must have a declared natural
// language, from the nearest Lang entry on a structure element holding the
// annotation or an ancestor, or else from the document catalog Lang entry
// (ISO 32000-1, 14.9.2). A nearer empty or blank Lang entry blocks outer
// inheritance. Annotations covered by a reached, non-Private structure element
// with ActualText are excused.
func TextDeclaresLanguage(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	if err := ctx.Err(); err != nil {
		return rule.Result{}, err
	}
	res := rule.Result{RuleID: textDeclaresLanguageID}
	add := func(outcome rule.Outcome, target rule.Target, code, message string) {
		if outcome == rule.OutcomeFail {
			res.Counts.Failed++
		}
		res.Findings = append(res.Findings, rule.Finding{
			RuleID:  textDeclaresLanguageID,
			Outcome: outcome,
			Code:    code,
			Message: message,
			Target:  target,
		})
	}
	finish := func() rule.Result {
		switch {
		case res.Counts.Failed > 0:
			res.Outcome = rule.OutcomeFail
		case res.Counts.Warned > 0:
			res.Outcome = rule.OutcomeWarn
		case len(res.Findings) > 0:
			res.Outcome = rule.OutcomeUndecided
		case res.Counts.Passed > 0:
			res.Outcome = rule.OutcomePass
		default:
			res.Outcome = rule.OutcomeNotApplicable
		}
		return res
	}

	if doc == nil || doc.PDF == nil {
		add(rule.OutcomeUndecided, rule.DocumentTarget(), "catalog-unresolved", "The document could not be read, so uacheck could not check annotation text languages.")
		return finish(), nil
	}

	list, err := doc.Annotations(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	incomplete, err := doc.PageTreeIncomplete(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	if incomplete {
		add(rule.OutcomeUndecided, rule.DocumentTarget(), "page-tree-incomplete", "The document's page tree is incomplete or could not be read, so uacheck could not check annotations on every page.")
	}

	var catLang *facts.CatalogLanguage
	var catLangLoaded bool
	affectedByCatalogLang := false
	loadCatLang := func() (*facts.CatalogLanguage, error) {
		if !catLangLoaded {
			var err error
			catLang, err = doc.CatalogLanguage(ctx)
			if err != nil {
				return nil, err
			}
			catLangLoaded = true
		}
		return catLang, nil
	}

	for _, a := range list {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		if a.Exempt == facts.Present {
			continue
		}
		if a.Subtype == "" {
			add(rule.OutcomeUndecided, a, cmp.Or(a.Why, facts.WhyNoType), "An annotation of this page, or the list of them, could not be read or has no type, so uacheck does not know whether this rule applies.")
			continue
		}

		switch facts.HasNonBlankText(a.Contents) {
		case facts.Absent:
			continue
		case facts.Unknown:
			if a.Exempt == facts.Unknown {
				add(rule.OutcomeUndecided, a, "visibility-unknown", "uacheck could not determine whether this annotation is exempt, because it could not read whether it is hidden or outside the page. If it is not, uacheck could not read its Contents entry.")
			} else {
				add(rule.OutcomeUndecided, a, "contents-unknown", "The Contents entry of this annotation could not be read or decoded, so uacheck could not determine whether it needs a declared language.")
			}
			continue
		}

		st, err := doc.AnnotStructLang(ctx, a)
		if err != nil {
			return rule.Result{}, err
		}

		if st.ActualTextExcused == facts.Present {
			continue
		}

		switch st.Lang {
		case facts.ChainLangOwn, facts.ChainLangOuter:
			res.Counts.Passed++
		case facts.ChainLangEmpty:
			if st.ActualTextExcused == facts.Unknown {
				add(rule.OutcomeUndecided, a, cmp.Or(st.ActualTextWhy, "language-unknown"), "uacheck could not determine whether a reached structure element with ActualText replaces this annotation.")
			} else if a.Exempt == facts.Unknown {
				add(rule.OutcomeUndecided, a, "visibility-unknown", "uacheck could not determine whether this annotation is exempt, because it could not read whether it is hidden or outside the page. If it is not, uacheck did not find that it meets the rule.")
			} else {
				add(rule.OutcomeFail, a, "language-empty", "The nearest Lang entry for this annotation is empty, so its Contents text has no declared language.")
			}
		case facts.ChainLangUnknown:
			add(rule.OutcomeUndecided, a, cmp.Or(st.LangWhy, st.ActualTextWhy, "language-unknown"), "uacheck could not determine the structure element or Lang entry that applies to this annotation.")
		case facts.ChainLangNone:
			cl, err := loadCatLang()
			if err != nil {
				return rule.Result{}, err
			}
			switch cl.Declared() {
			case facts.Present:
				res.Counts.Passed++
			case facts.Unknown:
				affectedByCatalogLang = true
			case facts.Absent:
				if st.ActualTextExcused == facts.Unknown {
					add(rule.OutcomeUndecided, a, cmp.Or(st.ActualTextWhy, "language-unknown"), "uacheck could not determine whether a reached structure element with ActualText replaces this annotation.")
				} else if a.Exempt == facts.Unknown {
					add(rule.OutcomeUndecided, a, "visibility-unknown", "uacheck could not determine whether this annotation is exempt, because it could not read whether it is hidden or outside the page. If it is not, uacheck did not find that it meets the rule.")
				} else if cl.EmptyOrBlank() {
					add(rule.OutcomeFail, a, "language-empty", "The document catalog Lang entry is empty, so the Contents text of this annotation has no declared language.")
				} else {
					add(rule.OutcomeFail, a, "language-missing", "The Contents text of this annotation has no declared language. Declare the document language, or set Lang on the structure element that holds the annotation.")
				}
			}
		}
	}

	if affectedByCatalogLang && catLang != nil {
		code, msg := catalogLangUndecided(catLang)
		add(rule.OutcomeUndecided, catLang, code, msg)
	}

	return finish(), nil
}

func catalogLangUndecided(cl *facts.CatalogLanguage) (code, message string) {
	if cl.CatalogUnknown {
		switch cl.Why {
		case facts.WhyDuplicateKey:
			return "catalog-duplicate-key", "The file trailer lists Root, Encrypt or a cross-reference key more than once, so uacheck could not determine the document language for annotation text."
		case facts.WhyWrongType:
			return "catalog-wrong-type", "The document catalog is not a dictionary, so uacheck could not read the document language for annotation text."
		case facts.WhyMissing:
			return "catalog-unresolved", "The document catalog is missing or unresolved, so uacheck could not read the document language for annotation text."
		default:
			return "catalog-unreadable", "The document catalog could not be read, so uacheck could not read the document language for annotation text."
		}
	}
	if cl.State == facts.TagMalformed && (cl.Problem == facts.TagNotDecodable || cl.DeclaredWhy() == facts.WhyBadText) {
		return "catalog-lang-undecodable", "The document catalog Lang entry is not a valid text string, so uacheck could not determine the inherited language for annotation text."
	}
	switch cl.DeclaredWhy() {
	case facts.WhyWrongType:
		return "catalog-lang-wrong-type", "The document catalog Lang entry is not a text string, so uacheck could not determine the inherited language for annotation text."
	case facts.WhyDuplicateKey:
		return "catalog-lang-duplicate-key", "The document catalog has more than one Lang entry, so uacheck could not determine the inherited language for annotation text."
	case facts.WhyMissing:
		return "catalog-lang-unresolved", "The document catalog Lang entry refers to a missing object, so uacheck could not determine the inherited language for annotation text."
	case facts.WhyOutlineLangEscape:
		return "catalog-lang-escape", "The document catalog Lang entry contains a Unicode language escape sequence, so uacheck could not determine the inherited language for annotation text."
	case facts.WhyOutlineLangLimit:
		return "catalog-lang-read-limit", "The document catalog Lang entry exceeds uacheck's byte limit, so uacheck could not determine the inherited language for annotation text."
	default:
		return "catalog-lang-unreadable", "The document catalog Lang entry could not be read, so uacheck could not determine the inherited language for annotation text."
	}
}

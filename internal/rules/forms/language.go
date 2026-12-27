package forms

import (
	"cmp"
	"context"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
)

const (
	fieldTextDeclaresLanguageID = "form-field-text-declares-language"
	codeLangOnlyFurtherOut      = "description-language-only-further-out"
	msgLangOnlyFurtherOut       = "A form field description has a language only from a tag around the element that holds its widget. uacheck cannot tell whether that language is meant for the description, so this rule was not decided."
)

// FieldTextDeclaresLanguage implements ISO 14289-1:2014, 7.2 (Matterhorn 11-005)
// and ISO 32000-1, 14.9.2–14.9.3: the description (TU) of every form field must
// have a declared natural language, from the document catalog Lang entry or from
// the structure element directly holding each widget of the field. A nearer empty
// or blank Lang entry blocks outer inheritance. When a widget has no catalog Lang
// and no Lang on its own holding element, getting Lang only from an ancestor
// further out, the rule emits undecided (description-language-only-further-out).
func FieldTextDeclaresLanguage(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	if err := ctx.Err(); err != nil {
		return rule.Result{}, err
	}
	res := rule.Result{RuleID: fieldTextDeclaresLanguageID}
	add := func(outcome rule.Outcome, target rule.Target, code, message string) {
		if outcome == rule.OutcomeFail {
			res.Counts.Failed++
		}
		res.Findings = append(res.Findings, rule.Finding{
			RuleID:  fieldTextDeclaresLanguageID,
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
		add(rule.OutcomeUndecided, rule.DocumentTarget(), "catalog-unresolved", "The document could not be read, so uacheck could not check form field descriptions.")
		return finish(), nil
	}

	ff, err := doc.FormFields(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	for _, prob := range ff.Problems {
		add(rule.OutcomeUndecided, rule.DocumentTarget(), prob.Code, prob.Message)
	}
	if ff.State != facts.Present || len(ff.Nodes) == 0 {
		return finish(), nil
	}

	// Fast path: if no form field node carries a non-blank or unreadable TU entry
	// and no node had unreadable Kids, there is nothing to check against the
	// structure tree or catalog language.
	hasCandidate := false
	for _, n := range ff.Nodes {
		if facts.HasNonBlankText(n.TU) != facts.Absent || n.KidsWhy != "" {
			hasCandidate = true
			break
		}
	}
	if !hasCandidate {
		return finish(), nil
	}

	catLang, err := doc.CatalogLanguage(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	docLang := catLang.Declared()

	type placeSummary struct {
		hasWidget           bool
		failWidget          *facts.FormFieldNode
		failCode            string
		failEmptyOnElem     bool
		unknownWidget       *facts.FormFieldNode
		unknownCode         string
		unknownMsg          string
		needsCatalogUnknown bool
		outerWidget         *facts.FormFieldNode
	}

	mergeSummary := func(dst, src *placeSummary) {
		if src == nil {
			return
		}
		dst.hasWidget = dst.hasWidget || src.hasWidget
		if dst.failWidget == nil && src.failWidget != nil {
			dst.failWidget = src.failWidget
			dst.failCode = src.failCode
			dst.failEmptyOnElem = src.failEmptyOnElem
		}
		if dst.unknownWidget == nil && src.unknownWidget != nil {
			dst.unknownWidget = src.unknownWidget
			dst.unknownCode = src.unknownCode
			dst.unknownMsg = src.unknownMsg
		}
		dst.needsCatalogUnknown = dst.needsCatalogUnknown || src.needsCatalogUnknown
		if dst.outerWidget == nil && src.outerWidget != nil {
			dst.outerWidget = src.outerWidget
		}
	}

	// Post-order traversal over the AcroForm /Fields graph so each field combines
	// the widget places at and below it in O(N + E), handling cycles safely.
	visitState := make(map[*facts.FormFieldNode]uint8, len(ff.Nodes))
	summaries := make(map[*facts.FormFieldNode]*placeSummary, len(ff.Nodes))
	stack := make([]*facts.FormFieldNode, 0, len(ff.Roots))
	for i := len(ff.Roots) - 1; i >= 0; i-- {
		stack = append(stack, ff.Roots[i])
	}

	affectedByCatalogLang := false

	for len(stack) > 0 {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		n := stack[len(stack)-1]
		switch visitState[n] {
		case 0:
			visitState[n] = 1
			for i := len(n.Kids) - 1; i >= 0; i-- {
				kid := n.Kids[i]
				if visitState[kid] == 0 {
					stack = append(stack, kid)
				}
			}
		case 2:
			stack = stack[:len(stack)-1]
		case 1:
			stack = stack[:len(stack)-1]
			visitState[n] = 2

			s := &placeSummary{}
			for _, kid := range n.Kids {
				if kid == n {
					continue
				}
				switch visitState[kid] {
				case 2:
					mergeSummary(s, summaries[kid])
				case 1:
					if s.unknownWidget == nil {
						s.unknownWidget = n
						s.unknownCode = facts.WhyKidLoop
						s.unknownMsg = "A form field hierarchy contains a cycle in Kids, so uacheck could not check every widget of this field."
					}
				}
			}
			if n.KidsWhy != "" && s.unknownWidget == nil {
				s.unknownWidget = n
				s.unknownCode = cmp.Or(n.KidsWhy, "field-unreadable")
				s.unknownMsg = "A child entry of this form field could not be read, so uacheck could not check every widget of the field."
			}
			if n.SubtypeWhy != "" {
				if s.unknownWidget == nil {
					s.unknownWidget = n
					s.unknownCode = "subtype-unknown"
					s.unknownMsg = "The Subtype entry of this form field node could not be read, so uacheck could not determine whether it is a widget."
				}
			} else if n.Subtype == "Widget" {
				s.hasWidget = true
				st, err := doc.FormWidgetStructLang(ctx, n)
				if err != nil {
					return rule.Result{}, err
				}
				switch st.Lang {
				case facts.ChainLangOwn:
					// Language declared directly on the widget's holding element.
				case facts.ChainLangEmpty:
					if s.failWidget == nil {
						s.failWidget = n
						s.failCode = "language-empty"
						s.failEmptyOnElem = true
					}
				case facts.ChainLangOuter:
					switch docLang {
					case facts.Present:
						// Catalog language covers the description independently of surrounding text.
					case facts.Absent:
						if s.outerWidget == nil {
							s.outerWidget = n
						}
					case facts.Unknown:
						s.needsCatalogUnknown = true
					}
				case facts.ChainLangUnknown:
					if s.unknownWidget == nil {
						s.unknownWidget = n
						s.unknownCode = cmp.Or(st.LangWhy, "language-unknown")
						s.unknownMsg = "uacheck could not determine the structure element or Lang entry that applies to this form widget."
					}
				case facts.ChainLangNone:
					switch docLang {
					case facts.Present:
					case facts.Absent:
						if s.failWidget == nil {
							s.failWidget = n
							if catLang.EmptyOrBlank() {
								s.failCode = "language-empty"
							} else {
								s.failCode = "language-missing"
							}
						}
					case facts.Unknown:
						s.needsCatalogUnknown = true
					}
				}
			}
			summaries[n] = s

			switch facts.HasNonBlankText(n.TU) {
			case facts.Absent:
				if n.KidsWhy != "" {
					add(rule.OutcomeUndecided, facts.FormFieldTarget{Doc: doc, Field: n}, cmp.Or(n.KidsWhy, "field-unreadable"), "A child entry of this form field could not be read, so uacheck could not check every descendant form field or widget.")
				}
				continue
			case facts.Unknown:
				add(rule.OutcomeUndecided, facts.FormFieldTarget{Doc: doc, Field: n}, "description-unknown", "The description (TU) entry of this form field could not be read or decoded, so uacheck could not determine whether it needs a declared language.")
				continue
			}

			switch {
			case s.failWidget != nil:
				target := facts.FormFieldTarget{Doc: doc, Field: n, Widget: s.failWidget}
				switch {
				case s.failCode == "language-empty" && s.failEmptyOnElem:
					add(rule.OutcomeFail, target, "language-empty", "The nearest Lang entry for a widget of this form field is empty, so its description (TU) has no declared language.")
				case s.failCode == "language-empty":
					add(rule.OutcomeFail, target, "language-empty", "The document catalog Lang entry is empty, so the description (TU) of this form field has no declared language.")
				default:
					add(rule.OutcomeFail, target, "language-missing", "The description (TU) of this form field has no declared language. Declare the document language, or set Lang on the Form element that holds the field.")
				}
			case s.unknownWidget != nil:
				add(rule.OutcomeUndecided, facts.FormFieldTarget{Doc: doc, Field: n, Widget: s.unknownWidget}, s.unknownCode, s.unknownMsg)
			case s.needsCatalogUnknown:
				affectedByCatalogLang = true
			case s.outerWidget != nil:
				add(rule.OutcomeUndecided, facts.FormFieldTarget{Doc: doc, Field: n, Widget: s.outerWidget}, codeLangOnlyFurtherOut, msgLangOnlyFurtherOut)
			case s.hasWidget:
				res.Counts.Passed++
			default:
				// A field without any widget has only the document catalog language.
				switch docLang {
				case facts.Present:
					res.Counts.Passed++
				case facts.Unknown:
					affectedByCatalogLang = true
				case facts.Absent:
					target := facts.FormFieldTarget{Doc: doc, Field: n}
					if catLang.EmptyOrBlank() {
						add(rule.OutcomeFail, target, "language-empty", "The document catalog Lang entry is empty, so the description (TU) of this form field has no declared language.")
					} else {
						add(rule.OutcomeFail, target, "language-missing", "The description (TU) of this form field has no declared language. Declare the document language, or set Lang on the Form element that holds the field.")
					}
				}
			}
		}
	}

	if affectedByCatalogLang && catLang != nil {
		code, msg := formCatalogLangUndecided(catLang)
		add(rule.OutcomeUndecided, catLang, code, msg)
	}

	return finish(), nil
}

func formCatalogLangUndecided(cl *facts.CatalogLanguage) (code, message string) {
	if cl.CatalogUnknown {
		switch cl.Why {
		case facts.WhyDuplicateKey:
			return "catalog-duplicate-key", "The file trailer lists Root, Encrypt or a cross-reference key more than once, so uacheck could not determine the document language for form field descriptions."
		case facts.WhyWrongType:
			return "catalog-wrong-type", "The document catalog is not a dictionary, so uacheck could not read the document language for form field descriptions."
		case facts.WhyMissing:
			return "catalog-unresolved", "The document catalog is missing or unresolved, so uacheck could not read the document language for form field descriptions."
		default:
			return "catalog-unreadable", "The document catalog could not be read, so uacheck could not read the document language for form field descriptions."
		}
	}
	if cl.State == facts.TagMalformed && (cl.Problem == facts.TagNotDecodable || cl.DeclaredWhy() == facts.WhyBadText) {
		return "catalog-lang-undecodable", "The document catalog Lang entry is not a valid text string, so uacheck could not determine the inherited language for form field descriptions."
	}
	switch cl.DeclaredWhy() {
	case facts.WhyWrongType:
		return "catalog-lang-wrong-type", "The document catalog Lang entry is not a text string, so uacheck could not determine the inherited language for form field descriptions."
	case facts.WhyDuplicateKey:
		return "catalog-lang-duplicate-key", "The document catalog has more than one Lang entry, so uacheck could not determine the inherited language for form field descriptions."
	case facts.WhyMissing:
		return "catalog-lang-unresolved", "The document catalog Lang entry refers to a missing object, so uacheck could not determine the inherited language for form field descriptions."
	case facts.WhyOutlineLangEscape:
		return "catalog-lang-escape", "The document catalog Lang entry contains a Unicode language escape sequence, so uacheck could not determine the inherited language for form field descriptions."
	case facts.WhyOutlineLangLimit:
		return "catalog-lang-read-limit", "The document catalog Lang entry exceeds uacheck's byte limit, so uacheck could not determine the inherited language for form field descriptions."
	default:
		return "catalog-lang-unreadable", "The document catalog Lang entry could not be read, so uacheck could not determine the inherited language for form field descriptions."
	}
}

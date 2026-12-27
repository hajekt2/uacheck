// Package figures checks figures, formulas and alternative text.
package figures

import (
	"context"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// AlternativeText implements ISO 14289-1, 7.3: a figure needs an alternative
// representation (Alt) or replacement text (ActualText).
func AlternativeText(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "figure-alternative-text", rules.Alone, rules.OfType("Figure"))
	if err != nil {
		return rule.Result{}, err
	}
	for _, e := range c.Elements {
		alt, actual := rules.Text(e.Alt), rules.Text(e.ActualText)
		switch {
		case alt == facts.Present, actual == facts.Present:
			c.Pass()
		case alt == facts.Unknown, actual == facts.Unknown:
			c.Undecided(e, "alternative-text-unreadable", "The alternative text (Alt) or replacement text (ActualText) of this figure could not be read.")
		case e.Alt.State == facts.Present, e.ActualText.State == facts.Present:
			c.Fail(e, "alternative-text-empty", "The alternative text (Alt) or replacement text (ActualText) of this figure is empty.")
		default:
			c.Fail(e, "alternative-text-missing", "This figure has no alternative text (Alt) and no replacement text (ActualText).")
		}
	}
	return c.Done()
}

// FormulaAlternativeText implements ISO 14289-1, 7.7: a formula needs an Alt
// entry. Unlike 7.3, the clause does not accept replacement text instead.
func FormulaAlternativeText(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "formula-alternative-text", rules.Alone, rules.OfType("Formula"))
	if err != nil {
		return rule.Result{}, err
	}
	for _, e := range c.Elements {
		switch alt := rules.Text(e.Alt); {
		case alt == facts.Present:
			c.Pass()
		case alt == facts.Unknown:
			c.Undecided(e, "alternative-text-unreadable", "The alternative text (Alt) of this formula could not be read.")
		case e.Alt.State == facts.Present:
			c.Fail(e, "alternative-text-empty", "The alternative text (Alt) of this formula is empty.")
		case rules.Text(e.ActualText) == facts.Present:
			c.Fail(e, "alternative-text-missing", "This formula has replacement text (ActualText) but no alternative text (Alt).")
		default:
			c.Fail(e, "alternative-text-missing", "This formula has no alternative text (Alt).")
		}
	}
	return c.Done()
}

// AlternativeTextNotPath warns about alternative text that an authoring tool
// made from the name of the image file. It says nothing about the image.
func AlternativeTextNotPath(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "alternative-text-not-path", rules.Alone, nil)
	if err != nil {
		return rule.Result{}, err
	}
	for _, e := range c.Elements {
		switch alt := rules.Text(e.Alt); {
		case alt == facts.Unknown:
			c.Undecided(e, "alternative-text-unreadable", "The alternative text (Alt) of this element could not be read.")
		case alt == facts.Absent:
		case rules.IsPathOrFileName(e.Alt.Value):
			c.Warn(e, "alternative-text-is-path", "The alternative text (Alt) of this element looks like a file name or path.")
		default:
			c.Pass()
		}
	}
	return c.Done()
}

// holdsText selects the types that hold text to be read. Annot is not one of
// them: there the alternative text describes the annotation (ISO 14289-1, 7.18.1).
func holdsText(e *facts.Element) bool { return e.IsHeading() || textTypes(e) }

var textTypes = rules.OfType("P", "Lbl", "Span", "Quote", "Note", "Reference", "BibEntry", "Code")

// TextWithoutAlternative warns about alternative text on an element that shows
// text. Assistive technology reads it instead of the real text.
func TextWithoutAlternative(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "text-elements-carry-no-alternative-text", rules.Alone, holdsText)
	if err != nil {
		return rule.Result{}, err
	}
	for _, e := range c.Elements {
		alt := rules.Text(e.Alt)
		if alt == facts.Absent {
			continue
		}
		text, err := e.HasText(ctx)
		switch {
		case err != nil:
			return rule.Result{}, err
		case text == facts.Absent:
			c.Pass()
		case text == facts.Unknown:
			c.Undecided(e, "element-text-unreadable", "This element has alternative text (Alt), but its content could not be read, so uacheck does not know whether it holds text.")
		case alt == facts.Unknown:
			c.Undecided(e, "alternative-text-unreadable", "The alternative text (Alt) of this element could not be read.")
		default:
			c.Warn(e, "alternative-text-hides-text", "This element holds text and also has alternative text (Alt), which is read instead of the text.")
		}
	}
	return c.Done()
}

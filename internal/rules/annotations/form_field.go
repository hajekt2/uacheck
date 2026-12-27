package annotations

import (
	"context"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// FormFieldDescription implements ISO 14289-1, 7.18.1 for form fields, with ISO
// 32000-1, 14.9.3: a field has a description (TU), or each of its visible widgets is in
// an element with alternative text (Alt). A field without a visible widget needs none.
func FormFieldDescription(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	list, err := doc.Annotations(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	c, err := rules.Start(ctx, doc, "form-field-alternative-description", rules.Alone, noElement)
	if err != nil {
		return rule.Result{}, err
	}
	if doc.FormCut {
		c.Undecided(rule.DocumentTarget(), facts.WhyNodeLimit, "The form has more fields than uacheck reads, so it is not certain to which field each widget belongs.")
	}
	// The widget that decides about a field: one without a description, or else one
	// that is not known, or else any.
	type decisive struct {
		widget          *facts.Annot
		tu, description facts.State
	}
	fields := map[*facts.Field]*decisive{}
	var order []*decisive
	alts := map[*facts.Element]facts.State{} // many widgets may be in one element
	alt := func(e *facts.Element) facts.State {
		if _, known := alts[e]; !known {
			alts[e] = rules.Text(e.Alt)
		}
		return alts[e]
	}
	for _, a := range list {
		if a.Exempt == facts.Present || unreadable(c, a) || a.Field == nil {
			continue
		}
		f := fields[a.Field]
		if f == nil {
			f = &decisive{widget: a, tu: rules.Text(a.Field.TU), description: facts.Present}
			if f.tu == facts.Absent && a.Field.Nameless {
				f.tu = facts.Unknown
			}
			fields[a.Field], order = f, append(order, f)
		}
		description := describe(a, f.tu, inElement(a, alt))
		if f.description == facts.Present || f.description == facts.Unknown && description == facts.Absent {
			f.widget, f.description = a, description
		}
	}
	for _, f := range order {
		a := f.widget
		switch {
		case f.description == facts.Present:
			c.Pass()
		case f.description == facts.Unknown && a.Exempt == facts.Unknown:
			perhapsExempt(c, a)
		case f.description == facts.Unknown:
			c.Undecided(a, "description-unknown", "uacheck could not determine whether a description (TU), or alternative text (Alt) in the structure tree, belongs to this form field and describes it.")
		case a.Field.TU.State == facts.Present:
			c.Fail(a, "description-empty", "The description (TU) of this form field is empty, and no alternative text (Alt) in the structure tree describes it.")
		default:
			c.Fail(a, "description-missing", "This form field has no description (TU), and no alternative text (Alt) in the structure tree describes it.")
		}
	}
	return c.Decided()
}

// describe says whether a widget has a description, from what is known of its TU and
// Alt. For one without, that is Unknown when the widget may be exempt.
func describe(a *facts.Annot, tu, alt facts.State) facts.State {
	switch {
	case tu == facts.Present, alt == facts.Present:
		return facts.Present
	case tu == facts.Unknown, alt == facts.Unknown, a.Exempt == facts.Unknown:
		return facts.Unknown
	}
	return facts.Absent
}

package document

import (
	"context"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// FormContentUsedOnce implements ISO 14289-1, 7.20, for form XObjects with marked content of their
// own (Matterhorn 30-002). The clause wants the content of forms in structure elements as ISO
// 32000-1 says. There, 14.7.4.2 has two ways: an element has the place that paints the form, or
// elements have marked content in the form. Only the first is allowed for a form that is painted
// with multiple invocations of the Do operator.
//
// So a marked content identifier (MCID) that belongs to no element does not matter. It is often
// left over from a page that became a form. Whether an element has the content is known from the
// parent tree or from the element itself.
//
// A form inside another one is painted each time that the outer one is. For an annotation there is
// no Do operator that paints its appearance, and only one of its appearances is shown at a time.
// Where a form is used more than once only when these count, the clause leaves open what that
// means, and the rule is undecided.
//
// A tiling pattern, a glyph of a Type 3 font or a soft mask can be painted any number of times,
// and is chosen without a proof that it is painted at all. So a form with content of an element is
// undecided in one of them, unless it fails by its other places.
func FormContentUsedOnce(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	uses, err := doc.FormUses(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	c, err := rules.Start(ctx, doc, "no-reused-mcid-form-xobjects", rules.Alone, func(*facts.Element) bool { return false })
	if err != nil {
		return rule.Result{}, err
	}
	const repair = " Show a copy of the form in each further place, with its own tags, or remove the marked content identifiers from the form and tag each place that shows it."
	for _, form := range uses.List {
		switch {
		case form.Linked == facts.Absent, form.Shown < 2 && !form.Repeats:
			c.Pass()
			continue
		case form.Linked == facts.Unknown:
			c.Undecided(form, form.Why, "This form XObject is or may be used more than once. uacheck could not read whether a structure element has marked content in it, which is allowed only for a form that is used once.")
		case form.Painted > 1:
			c.Fail(form, "tagged-form-reused", "This form XObject is shown more than once, and it has marked content of its own that belongs to structure elements. So nothing says which of the places these elements are about."+repair)
		case form.Repeats:
			c.Undecided(form, "tagged-form-in-pattern", "This form XObject has marked content of its own that belongs to structure elements, and a tiling pattern, a glyph of a Type 3 font or a soft mask uses it. These can be painted any number of times, so the form may be shown more than once."+repair)
		default:
			c.Undecided(form, "tagged-form-in-appearances", "This form XObject has marked content of its own that belongs to structure elements, and it is used more than once when the appearances of annotations count. The standard does not say clearly whether they do."+repair)
		}
		values := map[string]any{"times_shown": form.Shown, "times_painted": form.Painted}
		if form.Repeats {
			values["in_pattern_glyph_or_mask"] = true
		}
		c.Observed(values)
	}
	for _, gap := range uses.Gaps {
		target := rule.DocumentTarget()
		if gap.Page > 0 {
			target = rule.PageTarget(gap.Page)
		}
		message := "uacheck could not read all content here, so it may show a form XObject again that has marked content of structure elements."
		values := map[string]any{}
		if gap.Later > 0 {
			message += " The same is true for later pages."
			values["later_pages"] = gap.Later
		}
		c.Undecided(target, gap.Why, message)
		c.Observed(values)
	}
	result, err := c.Decided()
	if uses.Dropped > 0 {
		result.Drop(rule.OutcomeUndecided, uses.Dropped)
	}
	return result, err
}

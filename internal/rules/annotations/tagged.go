package annotations

import (
	"context"
	"slices"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// TaggedAnnot implements ISO 14289-1, 7.18.1 for every annotation that no other clause
// is about. A pop-up is exempt, a TrapNet annotation is not permitted at all (7.18.2),
// and a printer's mark must not be tagged (7.18.8).
func TaggedAnnot(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	others := []string{"Link", "Widget", "Popup", "TrapNet", "PrinterMark"}
	return tagged(ctx, doc, "annotation-tagged-annot", "Annot", func(subtype string) bool { return !slices.Contains(others, subtype) })
}

// TaggedLink implements ISO 14289-1, 7.18.5.
func TaggedLink(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	return tagged(ctx, doc, "link-annotation-tagged-link", "Link", func(subtype string) bool { return subtype == "Link" })
}

// TaggedForm implements ISO 14289-1, 7.18.4.
func TaggedForm(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	return tagged(ctx, doc, "widget-annotation-tagged-form", "Form", func(subtype string) bool { return subtype == "Widget" })
}

// tagged checks that the annotations with some subtypes are in an element of one type.
func tagged(ctx context.Context, doc *facts.Document, id, typeName string, about func(subtype string) bool) (rule.Result, error) {
	list, err := doc.Annotations(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	c, err := rules.Start(ctx, doc, id, rules.Alone, noElement)
	if err != nil {
		return rule.Result{}, err
	}
	for _, a := range list {
		if a.Exempt == facts.Present || a.Subtype != "" && !about(a.Subtype) {
			continue
		}
		right := inElement(a, func(e *facts.Element) facts.State {
			if e.Type == typeName {
				return facts.Present
			}
			return facts.Absent
		})
		switch {
		case unreadable(c, a):
		case right == facts.Present:
			c.Pass()
		case a.Exempt == facts.Unknown:
			perhapsExempt(c, a)
		case right == facts.Unknown && a.Elements == nil:
			c.Undecided(a, "structure-incomplete", "No structure element lists this annotation, but a part of the structure tree could not be read.")
		case right == facts.Unknown:
			c.Undecided(a, "element-unknown", "The structure tree has this annotation, but uacheck cannot tell which type of element it belongs to.")
		case a.Elements == nil:
			c.Fail(a, "annotation-not-in-structure", "No structure element lists this annotation, so it is not in the structure tree. A StructParent entry in the annotation is not enough.")
		default:
			c.Fail(a, "annotation-in-other-element", "The structure element that lists this annotation is not of type "+typeName+".")
		}
	}
	return c.Decided()
}

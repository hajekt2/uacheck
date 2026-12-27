package annotations

import (
	"context"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// PrinterMarkNotTagged implements ISO 14289-1, 7.18.8 (Matterhorn 28-017):
// printer's mark annotations are artifacts and shall not be included in the
// structure tree. Hidden and off-page PrinterMark annotations are not exempt,
// and inclusion inside Private, NonStruct or Hidden elements still fails.
func PrinterMarkNotTagged(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	list, err := doc.Annotations(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	incomplete, err := doc.PageTreeIncomplete(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	c, err := rules.Start(ctx, doc, "printermark-annotation-not-tagged", rules.Alone, noElement)
	if err != nil {
		return rule.Result{}, err
	}
	if incomplete {
		c.Undecided(rule.DocumentTarget(), "page-tree-incomplete", "The document's page tree is incomplete or could not be read, so uacheck could not check annotations on every page.")
	}
	for _, a := range list {
		if a.Duplicate || unreadable(c, a) || a.Subtype != "PrinterMark" {
			continue
		}
		switch a.InStructureTree() {
		case facts.Present:
			c.Fail(a, "printermark-in-structure", "This PrinterMark annotation is listed in the structure tree. Printer's mark annotations are artifacts and must not be included in the structure tree.")
		case facts.Unknown:
			c.Undecided(a, "structure-incomplete", "No structure element lists this PrinterMark annotation, but a part of the structure tree could not be read.")
		default:
			if a.SuspectStructureRef() {
				c.Undecided(a, "structure-reference-ambiguous", "A malformed entry in the structure tree may refer to this PrinterMark annotation, so uacheck cannot confirm that it is excluded from the structure tree.")
				continue
			}
			ptState, ptCode, err := doc.PrinterMarkParentTree(ctx, a)
			if err != nil {
				return rule.Result{}, err
			}
			switch ptState {
			case facts.Absent:
				c.Pass()
			case facts.Present:
				c.Undecided(a, ptCode, "This PrinterMark annotation is not listed by an object reference (OBJR) in the structure tree, but its StructParent entry maps to an entry in ParentTree.")
			default:
				c.Undecided(a, ptCode, "This PrinterMark annotation has a StructParent entry or ParentTree link that could not be read reliably.")
			}
		}
	}
	return c.Decided()
}

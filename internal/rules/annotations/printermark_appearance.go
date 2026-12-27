package annotations

import (
	"context"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// PrinterMarkAppearance implements ISO 14289-1, 7.18.8 (Matterhorn 28-018) for the appearance
// streams of printer's mark annotations.
//
// The clause says that these annotations "shall be considered Incidental Artifacts", which ISO
// 32000-1, 14.8.2.2.3, sets apart from content that is explicitly marked as an artifact. The
// clause asks for such a mark only where a writer puts printer's marks in the file as standard
// PDF content. The protocol asks for it in the appearance stream too. So:
//
//   - Content that is marked as Artifact meets every reading.
//   - Content that a structure element has breaks the clause, and also 7.1: an artifact shall not
//     be tagged in the structure tree.
//   - Content that is only unmarked is undecided, because the standard does not clearly ask for
//     the mark there.
//
// Hidden annotations and those outside the page are not exempt, as in PrinterMarkNotTagged. An
// annotation without an appearance has nothing to mark.
func PrinterMarkAppearance(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	list, err := doc.Annotations(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	incomplete, err := doc.PageTreeIncomplete(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	marks, err := doc.PrinterMarkContent(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	c, err := rules.Start(ctx, doc, "printermark-appearance-is-artifact", rules.Alone, noElement)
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
		mark := marks[a]
		switch {
		case mark.Linked > 0:
			c.Fail(a, "appearance-in-structure", "The appearance of this PrinterMark annotation has content that belongs to a structure element. A printer's mark is an artifact and must not be in the structure tree. Remove its content from the structure tree and mark it as Artifact.")
		case mark.Why != "":
			c.Undecided(a, mark.Why, "uacheck could not read the whole appearance of this PrinterMark annotation, so it does not know whether all of it is marked as Artifact.")
		case mark.Unmarked > 0:
			c.Undecided(a, "artifact-mark-missing", "The appearance of this PrinterMark annotation has content that is not marked as Artifact. ISO 14289-1, 7.18.8, counts the annotation as an artifact without that, but it does not say clearly whether its appearance needs the mark too. To be safe, mark all content of the appearance as Artifact.")
		case mark.Streams > 0:
			c.Pass()
			continue
		default:
			continue
		}
		c.Observed(map[string]any{"items": mark.Items, "unmarked_items": mark.Unmarked, "structure_items": mark.Linked})
	}
	return c.Decided()
}

package facts

import (
	"cmp"
	"context"

	"ua1.dev/uacheck/internal/pdf"
)

// MarkContent says how the appearance of a printer's mark is marked. That is all content of its
// appearance streams, also in the forms that these paint.
type MarkContent struct {
	// Streams is the number of appearance streams, and Items that of the texts, paths, images
	// and shadings that they paint.
	Streams, Items int
	// Linked are the parts that a structure element has, by the parent tree or by its own K. Unmarked are the items that are
	// neither in such a part nor in an Artifact sequence.
	Linked, Unmarked int
	// Why is the reason when there may be more of either.
	Why string
}

// PrinterMarkContent reads the appearances of all PrinterMark annotations on first use, apart
// from Duplicate ones. The error is that of a stop, which leaves nothing behind.
func (d *Document) PrinterMarkContent(ctx context.Context) (map[*Annot]MarkContent, error) {
	annotations, err := d.Annotations(ctx)
	if err != nil {
		return nil, err
	}
	if d == nil || d.PDF == nil || d.printerMarks != nil {
		return d.printerMarks, nil
	}
	marks, err := d.readPrinterMarks(ctx, annotations, maxAppearanceSteps)
	if err != nil {
		return nil, err
	}
	d.printerMarks = marks
	return marks, nil
}

func (d *Document) readPrinterMarks(ctx context.Context, annotations []*Annot, steps int) (map[*Annot]MarkContent, error) {
	marks := map[*Annot]MarkContent{}
	pages, first := map[*Annot][]int{}, map[pdf.Ref]*Annot{} // each page that lists a mark
	for _, a := range annotations {
		if a.Subtype != "PrinterMark" {
			continue
		}
		one := a
		if a.Duplicate && a.ref != nil {
			one = first[*a.ref]
		} else if a.ref != nil {
			first[*a.ref] = a
		}
		pages[one] = append(append(pages[one], a.Page), a.Again...)
	}
	var r *appearanceReader
	for _, a := range annotations {
		if a.Subtype != "PrinterMark" || a.Duplicate {
			continue
		}
		if r == nil {
			content, err := d.ContentMarking(ctx) // for the parent tree
			if err != nil {
				return nil, err
			}
			tree, err := d.Tree(ctx) // for the content that elements list
			if err != nil {
				return nil, err
			}
			r = newAppearanceReader(ctx, d.PDF, content, tree, steps)
			r.choices = nil // patterns, glyphs and soft masks have no marks of their own here
		}
		content := MarkContent{Why: a.AppearanceWhy}
		for _, stream := range eachOnce(a.Appearance) {
			// What it looks up in the resources of the page can differ. The most of each counts.
			var items, linked, unmarked int
			var before *ContentMarking
			for i, page := range pages[a] {
				if r.stopped() != nil {
					break
				}
				found := r.read(page, stream)
				if found == before {
					continue
				}
				before = found
				items = max(items, found.LeavesPassed+found.LeavesFailed)
				linked = max(linked, found.TaggedPassed+found.TaggedFailed)
				unmarked = max(unmarked, found.LeavesFailed)
				for _, gaps := range [][]ContentMarkingGap{found.UntaggedGaps, found.TaggedInArtifactGaps} {
					if content.Why == "" && len(gaps) > 0 {
						content.Why = gaps[0].Why
					}
				}
				if found.sameOnEachPage() {
					break
				}
				if r.budgetHit && i < len(pages[a])-1 {
					content.Why = cmp.Or(content.Why, WhyContentLimit)
					break
				}
			}
			content.Streams++
			content.Items, content.Linked, content.Unmarked = content.Items+items, content.Linked+linked, content.Unmarked+unmarked
		}
		marks[a] = content
	}
	if r != nil {
		if err := r.stopped(); err != nil {
			return nil, err
		}
	}
	return marks, ctx.Err()
}

package quality

import (
	"context"
	"fmt"
	"slices"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
)

const (
	// columnShare is how much of the narrower of two texts has to be above or below the wider
	// one for both to stand in one column. Columns beside each other share nothing, and a
	// heading or an indented item shares all or most of its width with the text around it.
	columnShare = 0.5
	// wordLetters is from how many letters on a text counts. Marks of notes, bullets, numbers
	// and signs that no letter is known for stand where the layout wants them.
	wordLetters = 2
	// maxPassed is how many blocks uacheck compares with one that is out of order. It bounds the work
	// on a page, and is more than a page of text has.
	maxPassed = 100
)

// BlocksReadTopDown compares the order in which text blocks are read with their places on the
// page. It reports where reading goes from one block straight to one that stands above it in the
// same column. Columns, sidebars and anything else that stands beside the text do not do that.
func BlocksReadTopDown(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	res := rule.Result{RuleID: "blocks-read-top-down"}
	geo, pages, err := readingPages(ctx, doc, &res)
	if err != nil {
		return rule.Result{}, err
	}
	for _, p := range pages {
		blocks := withoutMargins(p.Blocks, geo.Page(p.Page))
		known, unknown := 0, false
		for _, b := range blocks {
			if placeKnown(b) {
				known++
			}
			unknown = unknown || b.Unknown
		}
		if known < 2 {
			continue
		}
		jumps := 0
		for i := 0; i+1 < len(blocks); i++ {
			if err := ctx.Err(); err != nil {
				return rule.Result{}, err
			}
			lower, upper := blocks[i], blocks[i+1]
			if !blockAbove(upper, lower) {
				continue
			}
			jumps++
			// Either the lower block is read too early or the upper one too late. It is more likely the
			// one that is out of order with more of the blocks on the other side.
			after, before := 1, 1
			for after < maxPassed && i+after+1 < len(blocks) && blockAbove(blocks[i+after+1], lower) {
				after++
			}
			for before < maxPassed && i-before >= 0 && blockAbove(upper, blocks[i-before]) {
				before++
			}
			if after >= before {
				warnOrder(&res, lower, upper, after, "read-too-early", "This %s is read too early: it stands below the %s read just after it, in the same column. Check the order.")
			} else {
				warnOrder(&res, upper, lower, before, "read-too-late", "This %s is read too late: it stands above the %s read just before it, in the same column. Check the order.")
			}
			if after >= before {
				i += after - 1 // what is read next belongs to the same disturbed place
			}
		}
		if jumps == 0 && !unknown {
			res.Counts.Passed++
		}
	}
	return finishQuality(&res), nil
}

func warnOrder(res *rule.Result, b, next *facts.TextBlock, others int, code, message string) {
	what := next.Element.Type
	if others > 1 {
		what = fmt.Sprintf("%d text blocks", others)
	}
	res.Counts.Warned++
	res.Findings = append(res.Findings, rule.Finding{
		RuleID: res.RuleID, Outcome: rule.OutcomeWarn, Code: code, Message: fmt.Sprintf(message, b.Element.Type, what),
		Facts:  map[string]any{"text_blocks": others},
		Target: elementRegionTarget{elem: b.Element, page: b.Page, seqIndex: 1, bbox: b.Box.BBox()},
	})
}

// placeKnown reports whether the place of a block can be compared: it has a word, and all of its
// text stands together at a known place.
func placeKnown(b *facts.TextBlock) bool {
	return !b.Unknown && !b.Split && b.Letters >= wordLetters
}

// blockAbove reports whether a stands completely above b in the same column.
func blockAbove(a, b *facts.TextBlock) bool {
	return placeKnown(a) && placeKnown(b) &&
		a.Bottom > b.Top && !facts.OnOneLine(a.Bottom, b.Top, a.Size, b.Size) && oneColumn(a.Box, b.Box)
}

func oneColumn(a, b facts.Rect) bool {
	return min(a.X1, b.X1)-max(a.X0, b.X0) >= columnShare*min(a.Width(), b.Width())
}

// withoutMargins leaves out what stands in the bottom margin and is read before all text of the
// body, and what stands in the top margin and is read after all of it. These are page footers and
// headers: many programs write them in this order, and they have no better place in the text. A
// block stands in a margin when its middle does.
func withoutMargins(blocks []*facts.TextBlock, page *facts.PageGeometry) []*facts.TextBlock {
	if page == nil || page.VisibleBox == nil {
		return nil
	}
	body := page.VisibleBox.BodyArea()
	footer := func(b *facts.TextBlock) bool { return (b.Top+b.Bottom)/2 < body.Y0 }
	header := func(b *facts.TextBlock) bool { return (b.Top+b.Bottom)/2 > body.Y1 }
	first, last := -1, -1
	for i, b := range blocks {
		if !footer(b) && !header(b) {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	if first < 0 {
		return blocks
	}
	var kept []*facts.TextBlock
	for i, b := range blocks {
		if i < first && footer(b) || i > last && header(b) {
			continue
		}
		kept = append(kept, b)
	}
	return kept
}

// LinesReadTopDown compares the order in which the text inside one block is read with its place on
// the page. It reports text that goes back up in the same column, or back to the left in one line.
func LinesReadTopDown(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	res := rule.Result{RuleID: "lines-read-top-down"}
	_, pages, err := readingPages(ctx, doc, &res)
	if err != nil {
		return rule.Result{}, err
	}
	for _, p := range pages {
		for _, b := range p.Blocks {
			if err := ctx.Err(); err != nil {
				return rule.Result{}, err
			}
			var lines []facts.TextLine
			for _, l := range b.Lines {
				if l.Letters >= wordLetters {
					lines = append(lines, l)
				}
			}
			// Text that is read instead of what the page shows has no order on the page.
			if b.Unknown || b.Replaced || len(lines) < 2 {
				continue
			}
			first, jumps := 0, 0
			for i := 1; i < len(lines); i++ {
				if goesBack(lines[i-1], lines[i]) {
					if jumps++; jumps == 1 {
						first = i
					}
				}
			}
			if jumps == 0 {
				res.Counts.Passed++
				continue
			}
			res.Counts.Warned++
			res.Findings = append(res.Findings, rule.Finding{
				RuleID: res.RuleID, Outcome: rule.OutcomeWarn, Code: "text-read-backwards",
				Message: fmt.Sprintf("The text inside this %s is not read in the order in which it stands on the page: a part of it is read too late, after text that stands below it or to its right. Put the content of the element into the order of the lines.", b.Element.Type),
				Facts:   map[string]any{"pieces": len(lines), "jumps_back": jumps},
				Target:  elementRegionTarget{elem: b.Element, page: b.Page, seqIndex: 1, bbox: lines[first].Box.BBox()},
			})
		}
	}
	return finishQuality(&res), nil
}

func goesBack(from, to facts.TextLine) bool {
	if facts.OnOneLine(from.Baseline, to.Baseline, from.Size, to.Size) {
		return to.First.X1 <= from.Last.X0
	}
	return to.Baseline > from.Baseline && oneColumn(from.Box, to.Box)
}

// readingPages returns the pages that can be compared, and adds what could not be read to the
// result.
func readingPages(ctx context.Context, doc *facts.Document, res *rule.Result) (*facts.ContentGeometry, []facts.ReadingPage, error) {
	pages, err := doc.ReadingPages(ctx)
	if err != nil {
		return nil, nil, err
	}
	geo, err := doc.ContentGeometry(ctx)
	if err != nil {
		return nil, nil, err
	}
	tree, err := doc.Tree(ctx)
	if err != nil {
		return nil, nil, err
	}
	var doubts doubtTracker
	if geo.PageTreeWhy != "" {
		doubts.addDoc(res, geo.PageTreeWhy, "The page tree is incomplete or unreadable, so uacheck could not compare the reading order with the layout of every page.")
	}
	for _, gap := range tree.Gaps() {
		if gap.Loses {
			doubts.addDoc(res, gap.Reason, "Part of the structure tree could not be read, so uacheck does not know the whole reading order.")
		}
	}
	for _, p := range pages {
		if p.Page == 0 {
			doubts.addDoc(res, p.Why, "The structure tree refers to content on a page that is not known, so uacheck could not compare its reading order with the layout.")
			continue
		}
		if slices.ContainsFunc(p.Blocks, func(b *facts.TextBlock) bool { return b.Clipped }) {
			doubts.addPage(res, p.Page, "text-clipped", "A clipping path may hide some of the text on this page, so uacheck could not compare the place of that text with the reading order.")
		}
		if p.Why != "" {
			doubts.addPage(res, p.Page, p.Why, "The content of this page could not be fully read, so uacheck could not compare the reading order with the layout.")
		}
	}
	return geo, pages, nil
}

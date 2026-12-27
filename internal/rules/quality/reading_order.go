package quality

import (
	"cmp"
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
	if err := pagesReadInOrder(ctx, &res, geo, pages); err != nil {
		return rule.Result{}, err
	}
	return finishQuality(&res), nil
}

// pagesReadInOrder reports where the text of a column goes on with a block on an earlier page. Both
// blocks have to be part of a column.
// Tables are passed over: a row that goes on on the next page leads back for its next cell. So is
// what has no place in the text: a page header or footer, and a box or sidebar, which is known by
// having no other text of its page close above or below it. Pages that are wider than high are
// passed over too: on the sheet of a folded leaflet, the back stands beside the cover.
func pagesReadInOrder(ctx context.Context, res *rule.Result, geo *facts.ContentGeometry, pages []facts.ReadingPage) error {
	var blocks []*facts.TextBlock
	for _, p := range pages {
		if g := geo.Page(p.Page); g != nil && g.VisibleBox != nil && g.VisibleBox.Width() <= g.VisibleBox.Height() {
			body := g.VisibleBox.BodyArea()
			for _, b := range p.Blocks {
				if middle := (b.Top + b.Bottom) / 2; !b.Continued && !b.Table && !b.Unknown && b.Letters >= wordLetters && middle >= body.Y0 && middle <= body.Y1 {
					blocks = append(blocks, b)
				}
			}
		}
	}
	byPage := map[int][]*facts.TextBlock{}
	for _, b := range blocks {
		byPage[b.Page] = append(byPage[b.Page], b)
	}
	columns := map[int]*pageColumns{}
	inColumn := func(b *facts.TextBlock) bool {
		if columns[b.Page] == nil {
			columns[b.Page] = newPageColumns(byPage[b.Page])
		}
		return columns[b.Page].continues(b)
	}
	slices.SortFunc(blocks, func(a, b *facts.TextBlock) int { return cmp.Compare(a.Order, b.Order) })
	for i := 1; i < len(blocks); i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		later, b := blocks[i-1], blocks[i]
		if b.Page >= later.Page || !inColumn(b) || !inColumn(later) {
			continue
		}
		res.Counts.Warned++
		res.Findings = append(res.Findings, rule.Finding{
			RuleID: res.RuleID, Outcome: rule.OutcomeWarn, Code: "read-after-later-page",
			Message: fmt.Sprintf("This %s on page %d is read too late: it comes after text (%s) that starts on page %d. Check the order.", b.Element.Type, b.Page, later.Element.Type, later.Page),
			Facts:   map[string]any{"later_page": later.Page},
			Target:  elementRegionTarget{elem: b.Element, page: b.Page, seqIndex: 1, bbox: b.Box.BBox()},
		})
	}
	return nil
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

// closeLines is how far apart the last line of one block and the first line of the next are at most
// when the two follow each other in a column, in font sizes: an empty line between them.
const closeLines = 3

// pageColumns finds the blocks of one page that follow each other.
type pageColumns struct {
	byTop, byBottom []*facts.TextBlock // from the bottom of the page up
}

func newPageColumns(blocks []*facts.TextBlock) *pageColumns {
	c := pageColumns{byTop: slices.Clone(blocks), byBottom: slices.Clone(blocks)}
	slices.SortStableFunc(c.byTop, func(a, b *facts.TextBlock) int { return cmp.Compare(a.Top, b.Top) })
	slices.SortStableFunc(c.byBottom, func(a, b *facts.TextBlock) int { return cmp.Compare(a.Bottom, b.Bottom) })
	return &c
}

// continues reports whether another block ends close above b or begins close below it, in the same
// column. It looks at no more than maxPassed of them on each side.
func (c *pageColumns) continues(b *facts.TextBlock) bool {
	near := closeLines * b.Size
	above, _ := slices.BinarySearchFunc(c.byBottom, b.Top, func(a *facts.TextBlock, y float64) int { return cmp.Compare(a.Bottom, y) })
	for _, a := range c.byBottom[above:min(above+maxPassed, len(c.byBottom))] {
		if a.Bottom > b.Top+near {
			break
		}
		if a != b && oneColumn(a.Box, b.Box) {
			return true
		}
	}
	below, _ := slices.BinarySearchFunc(c.byTop, b.Bottom-near, func(a *facts.TextBlock, y float64) int { return cmp.Compare(a.Top, y) })
	for _, a := range c.byTop[below:min(below+maxPassed, len(c.byTop))] {
		if a.Top >= b.Bottom {
			break
		}
		if a != b && oneColumn(a.Box, b.Box) {
			return true
		}
	}
	return false
}

// LinesReadTopDown compares the order in which the text inside one element is read with its place
// on the page. It reports text that goes back up in the same column or back to the left in one
// line, and a line that is left in the middle and finished later.
func LinesReadTopDown(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	res := rule.Result{RuleID: "lines-read-top-down"}
	_, pages, err := readingPages(ctx, doc, &res)
	if err != nil {
		return rule.Result{}, err
	}
	for _, p := range pages {
		for _, b := range p.Parts {
			if err := ctx.Err(); err != nil {
				return rule.Result{}, err
			}
			var lines []facts.TextLine
			for _, l := range b.Lines {
				if l.Letters+l.Digits >= wordLetters {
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
			what := "a part of it is read too late, after text that stands below it or to its right"
			if jumps == 0 {
				if first = interrupted(lines); first == 0 {
					res.Counts.Passed++
					continue
				}
				jumps = 1
				what = "the first half of a line is read, then text from other lines, and only then the rest of the line"
			}
			res.Counts.Warned++
			res.Findings = append(res.Findings, rule.Finding{
				RuleID: res.RuleID, Outcome: rule.OutcomeWarn, Code: "text-read-backwards",
				Message: fmt.Sprintf("The text inside this %s is not read in the order in which it stands on the page: %s. Put the content of the element into the order of the lines.", b.Element.Type, what),
				Facts:   map[string]any{"pieces": len(lines), "jumps_back": jumps},
				Target:  elementRegionTarget{elem: b.Element, page: b.Page, seqIndex: 1, bbox: lines[first].Box.BBox()},
			})
		}
	}
	return finishQuality(&res), nil
}

func goesBack(from, to facts.TextLine) bool {
	if facts.OnOneLine(from.Baseline, to.Baseline, from.Size, to.Size) {
		return facts.LeftOf(to.First, from.Last, to.Size)
	}
	return to.Baseline > from.Baseline && oneColumn(from.Box, to.Box)
}

const (
	// touching is the widest gap between two words of one line, as a share of the font size. A
	// space has a quarter of it, and justified text up to twice as much. Columns are further apart.
	touching = 0.6
	// sameLine is how far the baselines of one line are apart at most, as a share of the font size.
	sameLine = 0.1
)

// interrupted returns the first piece that goes on right where another one ends in the same line,
// although other text is read between the two. It returns 0 when there is none.
func interrupted(lines []facts.TextLine) int {
	if len(lines) < 3 {
		return 0
	}
	order := make([]int, len(lines))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int {
		return cmp.Or(cmp.Compare(lines[b].Baseline, lines[a].Baseline), cmp.Compare(lines[a].Box.X0, lines[b].Box.X0))
	})
	found := 0
	for from := 0; from < len(order); {
		to := from + 1
		for to < len(order) && lines[order[from]].Baseline-lines[order[to]].Baseline <= sameLine*lines[order[from]].Size {
			to++
		}
		row := order[from:to]
		slices.SortStableFunc(row, func(a, b int) int { return cmp.Compare(lines[a].Box.X0, lines[b].Box.X0) })
		for i := 1; i < len(row); i++ {
			left, right := lines[row[i-1]], lines[row[i]]
			size := min(left.Size, right.Size)
			gap := right.Box.X0 - left.Box.X1
			if row[i] > row[i-1]+1 && gap >= -size/4 && gap <= touching*size && (found == 0 || row[i] < found) {
				found = row[i]
			}
		}
		from = to
	}
	return found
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
	clipped := func(b *facts.TextBlock) bool { return b.Clipped }
	for _, p := range pages {
		if p.Page == 0 {
			doubts.addDoc(res, p.Why, "The structure tree refers to content on a page that is not known, so uacheck could not compare its reading order with the layout.")
			continue
		}
		if slices.ContainsFunc(p.Blocks, clipped) || slices.ContainsFunc(p.Parts, clipped) {
			doubts.addPage(res, p.Page, "text-clipped", "A clipping path may hide some of the text on this page, so uacheck could not compare the place of that text with the reading order.")
		}
		if p.Why != "" {
			doubts.addPage(res, p.Page, p.Why, "The content of this page could not be fully read, so uacheck could not compare the reading order with the layout.")
		}
	}
	return geo, pages, nil
}

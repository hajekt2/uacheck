package quality

import (
	"context"
	"fmt"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
)

// TableCellsReadInOrder compares the order in which the cells of a table are read with their places
// on the page. It reports a cell that stands completely to the left of the one read just before it
// in the same row, and a row that stands completely above the one read just before it.
func TableCellsReadInOrder(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	res := rule.Result{RuleID: "table-cells-read-in-order"}
	_, pages, err := readingPages(ctx, doc, &res)
	if err != nil {
		return rule.Result{}, err
	}
	direction := tableDirections{table: map[*facts.Element]*facts.Element{}, other: map[*facts.Element]bool{}}
	for _, p := range pages {
		for _, list := range [][]*facts.TextBlock{p.Cells, p.Parts} { // captions too
			for _, b := range list {
				if b.FromRight {
					direction.set(b.Element)
				}
			}
		}
	}
	begun := map[*facts.Element]bool{} // rows with text on an earlier page
	for _, p := range pages {
		var rows []*cellRow
		byRow := map[*facts.Element]*cellRow{}
		for _, c := range p.Cells {
			if err := ctx.Err(); err != nil {
				return rule.Result{}, err
			}
			e := c.Element.Parent
			if e == nil || e.Type != "TR" || direction.unlike(e) {
				continue
			}
			row := byRow[e]
			if row == nil {
				row = &cellRow{text: &facts.TextBlock{Element: e, Page: p.Page, Box: c.Box, Size: c.Size, Top: c.Top, Bottom: c.Bottom, Letters: wordLetters}}
				byRow[e] = row
				rows = append(rows, row)
			}
			row.add(c)
		}
		last := map[*facts.Element]*cellRow{} // of each table
		for _, row := range rows {
			e := row.text.Element
			back, first := row.back, row.first
			if row.toValue != nil && !row.headedFromRight() {
				back, first = back+1, row.toValue
			}
			if back > 0 {
				f := cellFinding(first, "cell-read-too-late", fmt.Sprintf("This %s is read too late: it stands to the left of the cell read just before it in the same row. Put the cells into the order of the columns, and each one into its own row.", first.Element.Type))
				f.Facts = map[string]any{"jumps_back": back}
				res.Findings = append(res.Findings, f)
			}
			table := tableOf(e)
			before := last[table]
			last[table] = row
			// A row goes on below the header row that is repeated at the top of the next page.
			compared := table != nil && before != nil && !before.text.Unknown && !row.text.Unknown && !begun[before.text.Element] && !begun[e]
			above := compared && blockAbove(row.text, before.text)
			if above {
				res.Findings = append(res.Findings, cellFinding(row.text, "row-read-too-late", "This row is read too late: it stands above the row read just before it. Put the rows into the order of the page."))
			}
			switch {
			case back > 0 || above:
				res.Counts.Warned++
			case !row.text.Unknown && (compared || row.compared):
				res.Counts.Passed++
			}
		}
		for _, row := range rows {
			begun[row.text.Element] = true
		}
	}
	return finishQuality(&res), nil
}

// cellRow is what is on one page of a row.
type cellRow struct {
	text        *facts.TextBlock // all cells together
	start, last *facts.TextBlock // the cell that is read first, and the one before the next
	right       float64          // where the cells after the first one end
	toValue     *facts.TextBlock // the first value, when it stands to the left of a header cell that is read first
	compared    bool             // two cells
	back        int              // how many cells stand to the left of the one before
	first       *facts.TextBlock // the first of these
}

func (r *cellRow) add(c *facts.TextBlock) {
	if c.Unknown {
		r.text.Unknown, r.last = true, nil
		return
	}
	r.text.Box, r.text.Size = r.text.Box.Union(c.Box), max(r.text.Size, c.Size)
	r.text.Top, r.text.Bottom = max(r.text.Top, c.Top), min(r.text.Bottom, c.Bottom)
	switch r.last {
	case nil:
	case r.start:
		r.right = c.Box.X1
	default:
		r.right = max(r.right, c.Box.X1)
	}
	if r.start == nil {
		r.start = c
	}
	if r.last != nil {
		r.compared = true
		if facts.LeftOf(c.Box, r.last.Box, c.Size) {
			if r.last == r.start && r.start.Element.Type == "TH" && c.Element.Type != "TH" {
				r.toValue = c
			} else if r.back++; r.back == 1 {
				r.first = c
			}
		}
	}
	r.last = c
}

// headedFromRight reports whether the cell that is read first is at the right end of the row. The step
// from a header cell there to the first value is a good one: the header is heard before the values.
func (r *cellRow) headedFromRight() bool {
	return r.right <= r.start.Box.X0+r.start.Size/4
}

// tableDirections finds the tables whose columns may go another way than from left to right.
type tableDirections struct {
	table map[*facts.Element]*facts.Element // around an element
	other map[*facts.Element]bool           // for a table and everything else that was asked about
}

// set says that some text in an element is written from right to left.
func (d *tableDirections) set(e *facts.Element) {
	var path []*facts.Element
	for ; e != nil && e.Type != "Table"; e = e.Parent {
		if table, known := d.table[e]; known {
			e = table
			break
		}
		path = append(path, e)
	}
	for _, below := range path {
		d.table[below] = e
	}
	if e != nil {
		d.other[e] = true
	}
}

// unlike reports whether an element, or something around it, has text or a declared writing mode
// (ISO 32000-1, Table 344) that does not go from left to right.
func (d *tableDirections) unlike(e *facts.Element) bool {
	var path []*facts.Element
	other := false
	for ; e != nil; e = e.Parent {
		known := false
		if other, known = d.other[e]; known {
			break
		}
		path = append(path, e)
		mode := e.Attribute("Layout", "WritingMode")
		if other = mode.State == facts.Unknown || mode.State == facts.Present && mode.Value.Name != "LrTb"; other {
			break
		}
	}
	for _, below := range path {
		d.other[below] = other
	}
	return other
}

func cellFinding(b *facts.TextBlock, code, message string) rule.Finding {
	return rule.Finding{
		RuleID: "table-cells-read-in-order", Outcome: rule.OutcomeWarn, Code: code, Message: message,
		Target: elementRegionTarget{elem: b.Element, page: b.Page, seqIndex: 1, bbox: b.Box.BBox()},
	}
}

// tableOf returns the table of a row, which may be in a THead, TBody or TFoot.
func tableOf(row *facts.Element) *facts.Element {
	if row == nil || row.Parent == nil || row.Parent.Type == "Table" {
		return parent(row)
	}
	return row.Parent.Parent
}

func parent(e *facts.Element) *facts.Element {
	if e == nil {
		return nil
	}
	return e.Parent
}

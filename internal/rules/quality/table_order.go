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
	begun := map[*facts.Element]bool{} // rows with text on an earlier page
	for _, p := range pages {
		// A table with text that is written from right to left may have its columns in that order too.
		fromRight := map[*facts.Element]bool{}
		for _, c := range p.Cells {
			if c.FromRight {
				fromRight[tableOf(c.Element.Parent)] = true
			}
		}
		last := map[*facts.Element]*facts.TextBlock{} // the cell of each row that is read last
		var rows []*facts.TextBlock                   // the text of each row
		byRow := map[*facts.Element]*facts.TextBlock{}
		back, first := map[*facts.Element]int{}, map[*facts.Element]*facts.TextBlock{} // the cells that lead back to the left
		for _, c := range p.Cells {
			if err := ctx.Err(); err != nil {
				return rule.Result{}, err
			}
			row := c.Element.Parent
			if row == nil || row.Type != "TR" || fromRight[tableOf(row)] {
				continue
			}
			sum := byRow[row]
			if sum == nil {
				sum = &facts.TextBlock{Element: row, Page: p.Page, Box: c.Box, Size: c.Size, Top: c.Top, Bottom: c.Bottom, Letters: wordLetters}
				byRow[row] = sum
				rows = append(rows, sum)
			}
			if c.Unknown {
				sum.Unknown, last[row] = true, nil
				continue
			}
			sum.Box, sum.Size = sum.Box.Union(c.Box), max(sum.Size, c.Size)
			sum.Top, sum.Bottom = max(sum.Top, c.Top), min(sum.Bottom, c.Bottom)
			if before := last[row]; before != nil && facts.LeftOf(c.Box, before.Box, c.Size) {
				if back[row]++; back[row] == 1 {
					first[row] = c
				}
			}
			last[row] = c
		}
		for _, row := range rows {
			if back[row.Element] == 0 {
				res.Counts.Passed++
				continue
			}
			c := first[row.Element]
			f := cellFinding(c, "cell-read-too-late", fmt.Sprintf("This %s is read too late: it stands to the left of the cell read just before it in the same row. Put the cells into the order of the columns, and each one into its own row.", c.Element.Type))
			f.Facts = map[string]any{"jumps_back": back[row.Element]}
			res.Counts.Warned++
			res.Findings = append(res.Findings, f)
		}
		for i := 1; i < len(rows); i++ {
			before, row := rows[i-1], rows[i]
			// A row goes on below the header row that is repeated at the top of the next page.
			if table := tableOf(row.Element); table == nil || table != tableOf(before.Element) || before.Unknown || row.Unknown || begun[before.Element] || begun[row.Element] {
				continue
			}
			if blockAbove(row, before) {
				res.Counts.Warned++
				res.Findings = append(res.Findings, cellFinding(row, "row-read-too-late", "This row is read too late: it stands above the row read just before it. Put the rows into the order of the page."))
			}
		}
		for _, row := range rows {
			begun[row.Element] = true
		}
	}
	return finishQuality(&res), nil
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

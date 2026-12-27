package tables

import (
	"context"
	"fmt"
	"math"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// grid has the rows and cells of one table, without those of a table in a cell.
// Whatever stands between them only groups here, also a Div that has no place in
// a table: the rules in placement.go report it. A cell can so be in no row.
type grid struct {
	headers, data []*facts.Element
	rows          []gridRow
	known         bool // no row or cell is missing
	whole         bool // the same, but one may be listed twice in one place
}

type gridRow struct {
	tr    *facts.Element
	cells []*facts.Element
}

func gridOf(table *facts.Element) *grid {
	g := &grid{known: true, whole: true}
	g.read(table, -1)
	return g
}

// read adds what is in e. The cells belong to the row with the number in, or to none
// when that is negative. A row or cell that is listed twice is in the grid once, and it is not
// known what the second place means. So the grid is not known either.
func (g *grid) read(e *facts.Element, in int) {
	g.known, g.whole = g.known && e.ChildrenKnown(), g.whole && e.HasEveryChild()
	for _, kid := range e.Children {
		switch {
		case kid.TypeUnknown():
			g.known, g.whole = false, false
		case kid.Type == "Table" || kid.Type == "Private":
		case kid.Type == "TR":
			g.rows = append(g.rows, gridRow{tr: kid})
			g.read(kid, len(g.rows)-1)
		case kid.Type == "TH" || kid.Type == "TD":
			if kid.Type == "TH" {
				g.headers = append(g.headers, kid)
			} else {
				g.data = append(g.data, kid)
			}
			if in >= 0 {
				g.rows[in].cells = append(g.rows[in].cells, kid)
			}
		default:
			g.read(kid, in)
		}
	}
}

const (
	codeUnknown    = "table-cells-unknown"
	messageUnknown = "The structure tree does not say for certain which rows and cells this table has, for example because it lists one of them more than once."
)

// HeaderAndDataCells warns about a table without header cells or without data
// cells. ISO 14289-1, 7.5 only recommends headers.
func HeaderAndDataCells(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "table-header-and-data-cells", rules.Alone, rules.OfType("Table"))
	if err != nil {
		return rule.Result{}, err
	}
	for _, e := range c.Elements {
		switch g := gridOf(e); {
		case len(g.headers) > 0 && len(g.data) > 0:
			c.Pass()
		case !g.known:
			c.Undecided(e, codeUnknown, messageUnknown)
		case len(g.headers) > 0:
			c.Warn(e, "no-data-cells", "This table has header cells (TH) but no data cells (TD).")
		case len(g.data) > 0:
			c.Warn(e, "no-header-cells", "This table has no header cells (TH).")
		default:
			c.Warn(e, "no-cells", "This table has no cells (TH, TD).")
		}
	}
	return c.Done()
}

// RegularRows warns about rows that do not cover as many columns as the first one,
// and about cells that go on below the last row. No clause forbids that, but a
// reader cannot tell what belongs together.
func RegularRows(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "table-rows-regular", rules.Alone, rules.OfType("Table"))
	if err != nil {
		return rule.Result{}, err
	}
	for _, e := range c.Elements {
		g := gridOf(e)
		if !g.known {
			c.Undecided(e, codeUnknown, messageUnknown)
			continue
		}
		if len(g.rows) > 0 {
			regular(c, g)
		}
	}
	return c.Done()
}

// regular counts the columns of each row. It never spreads a cell over the columns
// and rows that it covers, so the size of a span costs nothing. The sums cannot
// overflow: a tree has far fewer than 2^32 cells.
func regular(c *rules.Check, g *grid) {
	// By how many columns the cells from above cover more than in the row before.
	above := make([]int64, len(g.rows)+1)
	widths := make([]int64, len(g.rows))
	var below []*facts.Element
	var covered int64
	for i, row := range g.rows {
		covered += above[i]
		widths[i] = covered
		for _, cell := range row.cells {
			columns, columnsKnown := span(cell, "ColSpan")
			rows, rowsKnown := span(cell, "RowSpan")
			if !columnsKnown || !rowsKnown {
				c.Undecided(cell, "span-unknown", "The ColSpan or RowSpan of this cell is not a positive whole number, or could not be read. So uacheck does not know how many columns the rows of this table cover.")
				return
			}
			widths[i] += columns
			above[i+1] += columns
			if end := int64(i) + rows; end <= int64(len(g.rows)) {
				above[end] -= columns
			} else {
				below = append(below, cell)
			}
		}
	}
	for _, cell := range below {
		c.Warn(cell, "cell-below-last-row", "The RowSpan of this cell covers more rows than the table has from here on.")
	}
	even := len(below) == 0
	for i, row := range g.rows {
		if widths[i] != widths[0] {
			columns := fmt.Sprintf("%d columns", widths[i])
			if widths[i] == 1 {
				columns = "1 column"
			}
			c.Warn(row.tr, "row-width-differs", fmt.Sprintf("This row covers %s, the first row covers %d.", columns, widths[0]))
			even = false
		}
	}
	if even {
		c.Pass()
	}
}

// span returns a number of rows or columns that a cell covers. The default is one
// (ISO 32000-1, Table 349), and no integer of a PDF is larger than 2^31-1 (Annex C).
func span(cell *facts.Element, name string) (count int64, known bool) {
	a := cell.Attribute("Table", name)
	switch {
	case a.State == facts.Absent:
		return 1, true
	case a.State == facts.Unknown || a.Value.Integer == nil || *a.Value.Integer < 1 || *a.Value.Integer > math.MaxInt32:
		return 0, false
	}
	return *a.Value.Integer, true
}

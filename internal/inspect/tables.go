package inspect

import (
	"cmp"
	"maps"
	"math"
	"slices"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
)

// maxHeaders is the most header cells that one cell lists, and the most IDs of a Headers
// attribute that are followed.
const maxHeaders = 20

// maxID is the longest ID in bytes that is compared. Any number of elements can have the
// same very long one.
const maxID = 4096

// Reasons why a data cell has no header cell.
const (
	whyNoHeaders     = "table-has-no-header-cells"
	whyNoScope       = "header-cells-without-scope"
	whyNoHeaderHere  = "no-header-cell-applies"
	whyUnknownID     = "id-not-found"
	whyLongID        = "id-too-long"
	whySharedID      = "id-not-unique"
	whyNotHeader     = "id-of-no-header-cell"
	whyOtherTable    = "header-cell-of-another-table"
	whyBadHeaders    = "headers-not-ids"
	whySpan          = "span-unknown"
	whyCellsUnknown  = "table-cells-unknown"
	whyRowless       = "cell-in-no-row"
	whyCellsOverlap  = "cells-overlap"
	whyManyHeaders   = "too-many-headers"
	whyScopeUnusable = "scope-not-allowed"
	whyTableLimit    = "table-limit"
)

func init() {
	for why, message := range map[string]string{
		whyNoHeaders:     "The table has no header cells (TH).",
		whyNoScope:       "There are header cells in the row before this cell or in the column above it, but none has a usable Scope, and the cell has no Headers. So the file does not say that they apply.",
		whyNoHeaderHere:  "The cell has no Headers, and no header cell in its row or column applies to it by its Scope.",
		whyUnknownID:     "An ID in the Headers attribute is that of no element whose ID could be read.",
		whyLongID:        "An ID is longer than uacheck compares.",
		whySharedID:      "Several elements have an ID that is in the Headers attribute.",
		whyNotHeader:     "An ID in the Headers attribute is that of an element that is no header cell (TH).",
		whyOtherTable:    "An ID in the Headers attribute is that of a header cell outside this table.",
		whyBadHeaders:    "The Headers attribute is not an array of IDs.",
		whySpan:          "The RowSpan or ColSpan is not a positive whole number or could not be read. The position counts it as 1.",
		whyCellsUnknown:  "The structure tree does not say for certain which rows and cells the table has, so the positions and links may be wrong.",
		whyRowless:       "The cell is in no row (TR), so it has no position.",
		whyCellsOverlap:  "The cell covers a place that a cell from a row above covers too.",
		whyManyHeaders:   "The Headers attribute leads to more header cells than are followed here.",
		whyScopeUnusable: "The Scope is none of Row, Column and Both.",
		whyTableLimit:    "The table has more spans, header cells or IDs than uacheck compares, so some positions and header cells are not known, and the counts leave out the data cells without a known answer.",
	} {
		reasons[why] = message
	}
}

// grid has the rows and cells of a table as the rules for tables read them: without those of
// a table in a cell, and whatever else stands between them only groups.
type grid struct {
	rows    []gridRow
	loose   []*gridCell
	cells   []*gridCell // all of them, in document order
	of      map[*facts.Element]*gridCell
	known   bool
	columns int64

	headers bool // there are any
	// ByRow and byColumn are the header cells with that Scope. The others are those without a
	// usable one, by column and by row.
	byRow, byColumn, unscoped, unscopedRows headerIndex

	// Steps are left to find header cells, see maxHeaderSteps, and whySteps to say why there
	// are none.
	steps, whySteps int
}

// maxHeaderSteps bounds the comparisons that find the header cells of one table. In a normal
// one, a cell is compared with the few header cells of its own row and columns. maxSpanSteps
// does the same for the cells of earlier rows that reach into a row.
const (
	maxHeaderSteps = 50_000_000
	maxSpanSteps   = 50_000_000
)

// headerIndex finds header cells by where they begin.
type headerIndex struct {
	at      map[int64][]*gridCell // by row or by column, each list in document order
	starts  []int64               // the keys in order, once covering was called
	longest int64                 // the most rows or columns that one covers
}

func (x *headerIndex) add(c *gridCell, from, size int64) {
	if x.at == nil {
		x.at = map[int64][]*gridCell{}
	}
	x.at[from] = append(x.at[from], c)
	x.longest = max(x.longest, size)
}

// covering calls visit for each header cell that can cover one of the rows or columns, and
// for some that do not. It is false when no steps are left.
func (x *headerIndex) covering(steps *int, from, size int64, visit func(*gridCell)) bool {
	if x.starts == nil {
		x.starts = slices.Sorted(maps.Keys(x.at))
	}
	first, _ := slices.BinarySearch(x.starts, from-x.longest+1)
	for _, start := range x.starts[first:] {
		if start >= from+size {
			break
		}
		if *steps -= 1 + len(x.at[start]); *steps < 0 {
			return false
		}
		for _, h := range x.at[start] {
			visit(h)
		}
	}
	return true
}

type gridRow struct {
	tr    *facts.Element
	group string
	cells []*gridCell
}

type gridCell struct {
	e *facts.Element
	// Row and column are from 0. Row is -1 for a cell in no row, and for one that was not
	// placed because the table has too many spans.
	row, column   int64
	rows, columns int64
	overlaps      bool
	spanUnknown   bool
	unplaced      bool
	scope         string // of a header cell: Row, Column, Both, none or not-allowed
}

func (b *builder) grid(table *facts.Element) *grid {
	g := &grid{known: true, of: map[*facts.Element]*gridCell{}, steps: maxHeaderSteps, whySteps: maxHeaderSteps}
	g.read(table, -1, "")
	g.place()
	for _, c := range g.cells {
		if c.e.Type != "TH" {
			continue
		}
		c.scope = "none"
		if a := c.e.Attribute("Table", "Scope"); a.State == facts.Present {
			c.scope = "not-allowed"
			if a.Value.Kind == "name" && slices.Contains([]string{"Row", "Column", "Both"}, a.Value.Name) {
				c.scope = a.Value.Name
			}
		}
		g.headers = true
		if c.row < 0 {
			continue
		}
		byRow, byColumn := c.scope == "Row" || c.scope == "Both", c.scope == "Column" || c.scope == "Both"
		if byRow {
			g.byRow.add(c, c.row, c.rows)
		}
		if byColumn {
			g.byColumn.add(c, c.column, c.columns)
		}
		if !byRow && !byColumn {
			g.unscoped.add(c, c.column, c.columns)
			g.unscopedRows.add(c, c.row, c.rows)
		}
	}
	return g
}

func (g *grid) read(e *facts.Element, row int, group string) {
	g.known = g.known && e.ChildrenKnown()
	for _, kid := range e.Children {
		switch {
		case kid.TypeUnknown():
			g.known = false
		case kid.Type == "Table" || kid.Type == "Private":
		case kid.Type == "TR":
			g.rows = append(g.rows, gridRow{tr: kid, group: group})
			g.read(kid, len(g.rows)-1, group)
		case kid.Type == "TH" || kid.Type == "TD":
			c := &gridCell{e: kid, row: int64(row)}
			g.cells, g.of[kid] = append(g.cells, c), c
			if row >= 0 {
				g.rows[row].cells = append(g.rows[row].cells, c)
			} else {
				g.loose = append(g.loose, c)
			}
		case kid.Type == "THead" || kid.Type == "TBody" || kid.Type == "TFoot":
			g.read(kid, row, kid.Type)
		default:
			g.read(kid, row, group)
		}
	}
}

// place gives each cell its first free column. The size of a span costs nothing, because
// what cells cover below their row is a list of ranges.
func (g *grid) place() {
	type covered struct {
		from, to int64 // columns
		until    int64 // the first row that is free again
	}
	var above []covered // in the order of the columns
	steps := maxSpanSteps
	for i, row := range g.rows {
		if steps -= len(above); steps < 0 {
			for _, c := range row.cells {
				c.row, c.unplaced = -1, true
			}
			continue
		}
		row0 := int64(i)
		above = slices.DeleteFunc(above, func(c covered) bool { return c.until <= row0 })
		column, next := int64(0), 0
		var below []covered
		for _, c := range row.cells {
			c.rows, c.columns, c.spanUnknown = 1, 1, false
			for _, s := range []struct {
				name string
				to   *int64
			}{{"RowSpan", &c.rows}, {"ColSpan", &c.columns}} {
				switch a := c.e.Attribute("Table", s.name); {
				case a.State == facts.Absent:
				case a.State == facts.Present && a.Value.Integer != nil && *a.Value.Integer >= 1 && *a.Value.Integer <= math.MaxInt32:
					*s.to = *a.Value.Integer
				default:
					c.spanUnknown = true
				}
			}
			for next < len(above) && above[next].from <= column {
				column, next = max(column, above[next].to), next+1
			}
			c.column = column
			column += c.columns
			c.overlaps = next < len(above) && above[next].from < column
			g.columns = max(g.columns, column)
			if c.rows > 1 {
				below = append(below, covered{c.column, column, row0 + c.rows})
			}
		}
		if len(below) > 0 {
			above = append(above, below...)
			slices.SortFunc(above, func(a, b covered) int { return cmp.Compare(a.from, b.from) })
		}
	}
}

func overlap(a, sizeA, b, sizeB int64) bool { return a < b+sizeB && b < a+sizeA }

func (b *builder) showTables() error {
	b.out.Tables = []Table{}
	on := b.onPage()
	for _, e := range b.tree.Elements {
		if e.Type != "Table" || e.Hidden() || on != nil && !on[e.Index()] {
			continue
		}
		b.out.Total++
		if b.full() {
			b.out.Truncated = true
			continue
		}
		table, err := b.table(e, nil)
		if err != nil {
			return err
		}
		b.out.Tables = append(b.out.Tables, table)
	}
	b.out.Shown = len(b.out.Tables)
	return nil
}

// within reports whether an element is another one or below it.
func within(e, around *facts.Element) bool {
	for e != nil && e != around {
		e = e.Parent
	}
	return e != nil
}

// table shows a table. With only, it lists just the rows and cells that are in that element,
// and with a page in the request just those on that page. The positions, header cells and
// counts are always those of the whole table.
func (b *builder) table(e *facts.Element, only *facts.Element) (Table, error) {
	base, err := b.element(e)
	if err != nil {
		return Table{}, err
	}
	g := b.grid(e)
	out := Table{Node: base.Node, Interpreted: InterpretedTable{base.Interpreted, Grid{Rows: len(g.rows), Columns: int(min(g.columns, math.MaxInt32))}}, Rows: []Row{}}
	gaps := gapList(out.Unavailable)
	if !g.known {
		gaps.add("cells", whyCellsUnknown)
	}
	if _, err := b.admit(out); err != nil {
		return Table{}, err
	}
	t := &tableLister{b, g, &out, only, b.onPage()}
	for _, r := range g.rows {
		if err := t.row(r); err != nil {
			return Table{}, err
		}
	}
	for _, c := range g.loose {
		if err := t.cell(c, t.belongs(c.e), &out.Loose); err != nil {
			return Table{}, err
		}
	}
	if g.steps < 0 || slices.ContainsFunc(g.cells, func(c *gridCell) bool { return c.unplaced }) {
		gaps.add("cells", whyTableLimit)
	}
	out.Unavailable = gaps
	return out, nil
}

// tableLister fills in the rows and cells of a table, as far as there is room.
type tableLister struct {
	b    *builder
	g    *grid
	out  *Table
	only *facts.Element // or nil
	on   []bool         // see onPage
}

// belongs reports whether an element is asked for.
func (t *tableLister) belongs(e *facts.Element) bool {
	return (t.only == nil || within(e, t.only)) && (t.on == nil || t.on[e.Index()])
}

// room admits something that is asked for, and notes when it does not fit.
func (t *tableLister) room(member any) (bool, error) {
	ok, err := t.b.admit(member)
	t.out.Interpreted.Grid.Truncated = t.out.Interpreted.Grid.Truncated || !ok
	return ok, err
}

func (t *tableLister) row(r gridRow) (err error) {
	row := Row{Index: r.tr.Index() + 1, Interpreted: InterpretedRow{r.group}, Cells: []Cell{}}
	wanted := t.belongs(r.tr) || slices.ContainsFunc(r.cells, func(c *gridCell) bool { return t.belongs(c.e) })
	if wanted {
		if !t.b.full() {
			if row.StructPath, err = t.b.path(r.tr); err != nil {
				return err
			}
		}
		if wanted, err = t.room(row); err != nil {
			return err
		}
	}
	for _, c := range r.cells {
		// Nothing says which page a cell is on that has neither content nor Pg. It goes with
		// its row.
		here := t.belongs(c.e) || t.on != nil && t.on[r.tr.Index()] && nowhere(c.e) && (t.only == nil || within(c.e, t.only))
		if err := t.cell(c, wanted && here, &row.Cells); err != nil {
			return err
		}
	}
	if wanted {
		t.out.Rows = append(t.out.Rows, row)
	}
	return nil
}

// cell counts a cell and lists one that is wanted.
func (t *tableLister) cell(c *gridCell, wanted bool, list *[]Cell) error {
	b, g, grid := t.b, t.g, &t.out.Interpreted.Grid
	if err := b.ctx.Err(); err != nil {
		return err
	}
	var headers []linkedHeader
	var total int
	var gaps gapList
	if c.e.Type == "TH" {
		grid.Headers++
	} else {
		grid.Data++
	}
	if wanted || c.e.Type != "TH" {
		headers, total, gaps = b.headers(g, c, wanted)
	}
	switch {
	case c.e.Type == "TH":
	case total > 0:
		grid.Linked++
	case g.steps >= 0 && !c.unplaced:
		grid.Unlinked++
	}
	if !wanted {
		return nil
	}
	if b.full() {
		_, err := t.room(nil)
		return err
	}
	one, err := b.cell(c, headers, total, gaps)
	if err != nil {
		return err
	}
	ok, err := t.room(one)
	if ok {
		*list = append(*list, one)
	}
	return err
}

// nowhere reports whether nothing says which page an element is on.
func nowhere(e *facts.Element) bool {
	from, to := e.ContentRange()
	return from == to && e.NamedPage() == 0
}

func (b *builder) cell(c *gridCell, headers []linkedHeader, total int, gaps gapList) (Cell, error) {
	base, err := b.elementWith(c.e, true)
	if err != nil {
		return Cell{}, err
	}
	out := Cell{Node: base.Node, Interpreted: InterpretedCell{InterpretedElement: base.Interpreted}}
	read := &out.Interpreted
	if c.row >= 0 {
		read.Position = Position{Row: int(c.row) + 1, Column: c.column + 1, Rows: c.rows, Columns: c.columns}
	} else if c.unplaced {
		gaps.add("position", whyTableLimit)
	} else {
		gaps.add("position", whyRowless)
	}
	if c.spanUnknown {
		gaps.add("position", whySpan)
	}
	if c.overlaps {
		gaps.add("position", whyCellsOverlap)
	}
	if c.scope == "not-allowed" {
		gaps.add("scope", whyScopeUnusable)
	}
	out.Unavailable = append(out.Unavailable, gaps...)
	for _, h := range headers[:min(len(headers), maxHeaders)] {
		path, err := b.path(h.cell.e)
		if err != nil {
			return Cell{}, err
		}
		quote, err := b.quote(h.cell.e, true, rule.MaxLocationText)
		if err != nil {
			return Cell{}, err
		}
		read.Headers = append(read.Headers, Header{Index: h.cell.e.Index() + 1, StructPath: path, Via: h.via, Text: b.quoted(quote)})
	}
	if total > len(read.Headers) {
		// When headers were resolved via Headers attributes and more than maxHeaders
		// (20) direct or indirect header references exist, headers() stops early and
		// records too-many-headers, so HeadersTotal is a lower bound rather than an
		// exact count.
		read.HeadersTotal = total
	}
	return out, nil
}

type linkedHeader struct {
	cell *gridCell
	via  string
}

// headers finds the header cells of a cell. The Headers attribute says which they are, and
// what heads one of these heads the cell too (ISO 32000-1, Table 349). So an ID that leads
// nowhere in one of these is a gap of the cell as well. Traversal of Headers references stops
// once more than maxHeaders (20) header cells are found (recording too-many-headers), so the
// returned total (surfaced as headers_total) is a lower bound when more than 20 direct or
// indirect header references exist. Without that attribute, a header cell with a Scope of
// Row or Both applies to the cells after it in its rows, and one with Column or Both to those
// below it in its columns. For another header cell only the first way counts here. The reason
// why there are none is only given on request.
func (b *builder) headers(g *grid, c *gridCell, reason bool) (list []linkedHeader, total int, gaps gapList) {
	list, more := b.named(g, c, "headers", &gaps)
	if len(list) > 0 || len(gaps) > 0 || more || c.e.Type == "TH" {
		seen := map[*gridCell]bool{c: true}
		for _, h := range list {
			seen[h.cell] = true
		}
		for i := 0; i < len(list) && len(list) <= maxHeaders && g.steps >= 0; i++ {
			next, cut := b.named(g, list[i].cell, "headers-of-header", &gaps)
			more = more || cut
			for _, h := range next {
				if seen[h.cell] {
					continue
				}
				if seen[h.cell], list = true, append(list, h); len(list) > maxHeaders {
					more = true
					break
				}
			}
		}
		switch {
		case g.steps < 0:
			gaps.add("headers", whyTableLimit)
		case more:
			gaps.add("headers", whyManyHeaders)
		}
		return list, len(list), gaps
	}
	list = g.scoped(c, &gaps)
	if len(list) == 0 && len(gaps) == 0 && reason {
		gaps.add("headers", g.whyNone(c))
	}
	return list, len(list), gaps
}

// scoped finds the header cells that apply to a cell by their Scope.
func (g *grid) scoped(c *gridCell, gaps *gapList) (list []linkedHeader) {
	if c.unplaced {
		gaps.add("headers", whyTableLimit)
	}
	if c.row < 0 {
		return nil
	}
	done := g.byColumn.covering(&g.steps, c.column, c.columns, func(h *gridCell) {
		if h.row+h.rows <= c.row && overlap(h.column, h.columns, c.column, c.columns) {
			list = append(list, linkedHeader{h, "scope-column"})
		}
	})
	inDocumentOrder(list)
	columns := len(list)
	done = done && g.byRow.covering(&g.steps, c.row, c.rows, func(h *gridCell) {
		if h.column+h.columns <= c.column && overlap(h.row, h.rows, c.row, c.rows) {
			list = append(list, linkedHeader{h, "scope-row"})
		}
	})
	inDocumentOrder(list[columns:])
	if !done {
		gaps.add("headers", whyTableLimit)
	}
	return list
}

func inDocumentOrder(list []linkedHeader) {
	slices.SortFunc(list, func(a, b linkedHeader) int { return cmp.Compare(a.cell.e.Index(), b.cell.e.Index()) })
}

func (g *grid) whyNone(c *gridCell) string {
	if !g.headers {
		return whyNoHeaders
	}
	found := false
	if c.row >= 0 {
		done := g.unscoped.covering(&g.whySteps, c.column, c.columns, func(h *gridCell) {
			found = found || h.row < c.row && overlap(h.column, h.columns, c.column, c.columns)
		})
		done = done && g.unscopedRows.covering(&g.whySteps, c.row, c.rows, func(h *gridCell) {
			found = found || h.column < c.column && overlap(h.row, h.rows, c.row, c.rows)
		})
		if !found && !done {
			return whyTableLimit
		}
	}
	if found {
		return whyNoScope
	}
	return whyNoHeaderHere
}

// named follows the Headers attribute of one cell. More says that it has more IDs than
// that.
func (b *builder) named(g *grid, c *gridCell, via string, gaps *gapList) (list []linkedHeader, more bool) {
	note := func(why string) { gaps.add("headers", why) }
	a := c.e.Attribute("Table", "Headers")
	switch {
	case a.State == facts.Unknown:
		note(a.Why)
		return nil, false
	case a.State == facts.Absent:
		return nil, false
	case a.Value.Kind != "array":
		note(whyBadHeaders)
		return nil, false
	}
	seen := map[*gridCell]bool{}
	for i, id := range a.Value.Array {
		if g.steps--; i == maxValues || len(list) > maxHeaders || g.steps < 0 {
			return list, true
		}
		if id.Kind != "string" {
			note(whyBadHeaders)
			continue
		}
		if len(id.Bytes) > maxID {
			note(whyLongID)
			continue
		}
		e, known := b.elementsByID()[string(id.Bytes)]
		switch {
		case !known:
			note(whyUnknownID)
		case e == nil:
			note(whySharedID)
		case e.Type != "TH":
			note(whyNotHeader)
		case g.of[e] == nil:
			note(whyOtherTable)
		case !seen[g.of[e]]:
			seen[g.of[e]] = true
			list = append(list, linkedHeader{g.of[e], via})
		}
	}
	return list, false
}

// elementsByID has nil for an ID that several elements have.
func (b *builder) elementsByID() map[string]*facts.Element {
	if b.byID == nil {
		b.byID = map[string]*facts.Element{}
		for _, e := range b.tree.Elements {
			id := e.ID.Value
			if e.ID.State != facts.Present || len(id) > maxID {
				continue
			}
			if _, twice := b.byID[id]; twice {
				e = nil
			}
			b.byID[id] = e
		}
	}
	return b.byID
}

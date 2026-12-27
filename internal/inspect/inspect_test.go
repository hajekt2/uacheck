package inspect

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/report"
	"ua1.dev/uacheck/internal/rule"
)

func open(t *testing.T, data []byte) *facts.Document {
	t.Helper()
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func view(t *testing.T, data []byte, request Request) *Result {
	t.Helper()
	r, err := Build(t.Context(), open(t, data), request, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.SchemaVersion != "uacheck-inspect-1" || r.View != request.View && request.View != "" || r.Notice == "" || r.Unavailable == nil {
		t.Errorf("incomplete result %+v", r)
	}
	return r
}

func text(t *testing.T, r *Result) string {
	t.Helper()
	var out bytes.Buffer
	if err := r.WriteText(&out); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// mark is one line of tagged text.
func mark(tag string, mcid, y int, text string) string {
	return fmt.Sprintf("/%s << /MCID %d >> BDC BT /F 12 Tf 10 %d Td (%s) Tj ET EMC ", tag, mcid, y, text)
}

func whys(gaps []Gap) string {
	var out []string
	for _, g := range gaps {
		out = append(out, g.What+":"+g.Why)
	}
	return strings.Join(out, " ")
}

func TestTree(t *testing.T) {
	data := pdftest.Tagged("/RoleMap << /Title /H1 /Odd /Strange >> /K << /S /Document /Lang (nb) /K ["+
		"<< /S /Title /ID (t1) /Pg 5 0 R /K 0 >> "+
		"<< /S /P /Lang (de) /K [<< /S /Span /Pg 5 0 R /K 1 >> << /S /Span /Pg 7 0 R /K 0 >>] >> "+
		"<< /S /Odd /Pg 7 0 R /K 1 >> "+
		"<< /S /Figure /Pg 5 0 R /K 44 /Alt () /A << /O /Layout /BBox [30 40 10 20] >> >> "+
		"<< /S /Div /Pg 7 0 R >> "+
		"<< /S /P /Pg 5 0 R /K 2 /Alt 7 >>"+
		"] >>", []string{mark("Title", 0, 150, "Heading") + mark("Span", 1, 120, "eins") + "/P << /MCID 2 >> BDC EMC", mark("Span", 0, 150, "zwei") + mark("Odd", 1, 120, "odd")})
	r := view(t, data, Request{})
	if r.View != ViewTree || r.Total != 9 || r.Shown != 9 || r.Truncated {
		t.Fatalf("%+v", r)
	}
	document, title, p, eins, odd, figure, div, bad := r.Tree[0], r.Tree[1], r.Tree[2], r.Tree[3], r.Tree[5], r.Tree[6], r.Tree[7], r.Tree[8]
	if document.StructPath != "/Document[1]" || document.Depth != 1 || document.Parent != 0 || *document.Observed.Lang != "nb" || document.Interpreted.Page != 1 || document.Interpreted.Text != nil {
		t.Errorf("document %+v", document)
	}
	if o, i := title.Observed, title.Interpreted; o.S != "Title" || o.RoleMap != "H1" || *o.ID != "t1" || o.Pg != 1 || fmt.Sprint(o.Content) != "[MCID 0 on page 1]" ||
		i.Role != "H1" || i.HeadingLevel != 1 || i.Page != 1 || i.Region == nil || i.Text.Value != "Heading" || *i.Language != (Language{Value: "nb", From: "ancestor", StructPath: "/Document[1]"}) ||
		title.Parent != 1 || title.Depth != 2 || title.Index != 2 {
		t.Errorf("title %+v", title)
	}
	if p.Observed.Pg != 0 || p.Interpreted.Language.From != "element" || eins.Interpreted.Language.StructPath != "/Document[1]/P[1]" || eins.Interpreted.Text.Value != "eins" {
		t.Errorf("paragraph %+v with %+v", p, eins)
	}
	if odd.Interpreted.Role != "" || odd.Interpreted.RoleWhy != facts.NotMapped || odd.Observed.RoleMap != "Strange" || !strings.Contains(whys(odd.Unavailable), "role:"+facts.NotMapped) {
		t.Errorf("no role: %+v", odd)
	}
	if figure.Observed.BBox == nil || *figure.Observed.BBox != (Box{10, 20, 30, 40}) || !figure.Observed.Alt.Blank || figure.Interpreted.Region != nil || whys(figure.Unavailable) != "content:"+facts.WhyNotOnPage || figure.Unavailable[0].Message == "" {
		t.Errorf("figure %+v", figure)
	}
	if whys(div.Unavailable) != "content:element-empty" {
		t.Errorf("empty element %+v", div)
	}
	if len(bad.Observed.Unread) != 1 || bad.Observed.Unread[0] != (Unread{"Alt", facts.WhyWrongType}) || whys(bad.Unavailable) != "content:"+facts.WhyNothingPainted {
		t.Errorf("damaged element %+v", bad)
	}

	// Page 2 has the elements with content there and those around them, and the empty one
	// that names it.
	var paths []string
	page := view(t, data, Request{Page: 2})
	for _, e := range page.Tree {
		paths = append(paths, e.StructPath)
	}
	if got := strings.Join(paths, " "); got != "/Document[1] /Document[1]/P[1] /Document[1]/P[1]/Span[2] /Document[1]/Odd[1] /Document[1]/Div[1]" || page.Total != 5 {
		t.Errorf("page 2 has %s", got)
	}
	var missing *PageError
	if _, err := Build(t.Context(), open(t, data), Request{Page: 3}, nil); !errors.As(err, &missing) || missing.Pages != 2 {
		t.Errorf("page 3: %v", err)
	}
	if out := text(t, r); !strings.Contains(out, "\n  /Document[1]/Title[1] observed: S Title; RoleMap H1; ID t1; Pg page 1; MCID 0\n    interpreted: role H1; heading level 1; page 1; region ") {
		t.Error(out)
	}
}

func TestReadingOrder(t *testing.T) {
	data := pdftest.Tagged("/ParentTree << /Nums [0 [null null]] >> /K << /S /Document /K ["+
		"<< /S /P /Pg 5 0 R /K [1 << /S /Span /Pg 5 0 R /K 2 >> 3] >> "+
		"<< /S /P /Pg 5 0 R /K [0 55] >> "+
		"<< /S /P /K 6 >>"+
		"] >>", []string{
		mark("P", 0, 180, "last") + mark("P", 1, 160, "a") + mark("Span", 2, 140, "b") + mark("P", 3, 120, "c") +
			"/Artifact BMC " + mark("P", 8, 20, "in it") + "EMC " + mark("P", 9, 100, "lost") + "BT /F 12 Tf 10 60 Td (untagged) Tj ET",
		"BT /F 12 Tf 10 60 Td (page two) Tj ET"})
	r := view(t, data, Request{View: ViewOrder})
	if len(r.Order) != 3 || r.Order[0].Page != 1 || r.Order[1].Page != 2 || r.Order[2].Page != 0 {
		t.Fatalf("%+v", r.Order)
	}
	first := r.Order[0]
	var got []string
	for i, item := range first.Items {
		if item.Interpreted.Order != i+1 {
			t.Errorf("item %d has the order %d", i+1, item.Interpreted.Order)
		}
		var says string
		if item.Interpreted.Text != nil {
			says = item.Interpreted.Text.Value
		}
		got = append(got, fmt.Sprintf("%s %v painted %d %q", item.StructPath, item.Observed.MCIDs, item.Observed.Painted, says))
	}
	want := []string{
		`/Document[1]/P[1] [1] painted 2 "a"`, `/Document[1]/P[1]/Span[1] [2] painted 3 "b"`, `/Document[1]/P[1] [3] painted 4 "c"`, `/Document[1]/P[2] [0 55] painted 1 "last"`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	if last := first.Items[3]; last.Interpreted.Region != nil || whys(last.Unavailable) != "content:"+facts.WhyNotOnPage {
		t.Errorf("half of it is not on the page: %+v", last)
	}
	if first.Items[0].Interpreted.Region == nil || first.Items[0].Interpreted.Role != "P" {
		t.Errorf("%+v", first.Items[0])
	}
	if len(first.Artifacts) != 1 || first.Artifacts[0].Interpreted.Text == nil || len(first.NotInTree) != 1 || *first.NotInTree[0].Observed.MCID != 9 || first.NotInTree[0].Interpreted.Text.Value != "lost" ||
		len(first.Untagged) != 1 || first.Untagged[0].Count == 0 {
		t.Errorf("content that is not in the tree: %+v", first)
	}
	if len(r.Order[1].Items) != 0 || len(r.Order[1].Untagged) != 1 {
		t.Errorf("page 2: %+v", r.Order[1])
	}
	if nowhere := r.Order[2].Items; len(nowhere) != 1 || whys(nowhere[0].Unavailable) != "content:"+facts.WhyNoPage {
		t.Errorf("no page: %+v", nowhere)
	}
	if r.Total != 7 || r.Shown != 7 {
		t.Errorf("%d of %d items", r.Shown, r.Total)
	}
	if one := view(t, data, Request{View: ViewOrder, Page: 2}); len(one.Order) != 1 || one.Order[0].Page != 2 || one.Total != 0 {
		t.Errorf("only page 2: %+v", one.Order)
	}
	out := text(t, r)
	for _, part := range []string{"\nPAGE 1\n  1. /Document[1]/P[1] observed: S P; MCID 1 on page 1; painted as number 2", "\n  Artifact, observed: ", "\n  Marked content that no element lists, observed: ", "\n  Neither tagged nor an artifact", "\nCONTENT WITHOUT A KNOWN PAGE\n"} {
		if !strings.Contains(out, part) {
			t.Errorf("no %q in\n%s", part, out)
		}
	}
}

func TestTables(t *testing.T) {
	cell := func(kind string, mcid int, entries string) string {
		return fmt.Sprintf("<< /S /%s /Pg 5 0 R /K %d %s >> ", kind, mcid, entries)
	}
	scope := func(value string) string { return "/A << /O /Table /Scope /" + value + " >>" }
	row := func(cells ...string) string { return "<< /S /TR /K [" + strings.Join(cells, "") + "] >> " }
	var content strings.Builder
	for i := range 30 {
		content.WriteString(mark("TD", i, 190-6*i, fmt.Sprintf("c%d", i)))
	}
	table := func(rows ...string) *Result {
		t.Helper()
		r := view(t, pdftest.Tagged("/K << /S /Table /K ["+strings.Join(rows, "")+"] >>", []string{content.String()}), Request{View: ViewTables})
		if len(r.Tables) != 1 || r.Total != 1 || r.Shown != 1 {
			t.Fatalf("%d tables", len(r.Tables))
		}
		return r
	}
	links := func(r *Result) string {
		var out []string
		for _, row := range r.Tables[0].Rows {
			for _, c := range row.Cells {
				if c.Observed.S != "TD" && len(c.Interpreted.Headers) == 0 && len(c.Unavailable) == 0 {
					continue
				}
				var heads []string
				for _, h := range c.Interpreted.Headers {
					heads = append(heads, h.Via+"="+h.Text.Value)
				}
				out = append(out, fmt.Sprintf("%d,%d %s %s", c.Interpreted.Position.Row, c.Interpreted.Position.Column, strings.Join(heads, " "), whys(c.Unavailable)))
			}
		}
		return strings.Join(out, "|")
	}
	for _, tt := range []struct {
		name string
		rows []string
		want string
	}{
		{"scope", []string{row(cell("TH", 0, scope("Column")), cell("TH", 1, scope("Column"))), row(cell("TH", 2, scope("Row")), cell("TD", 3, ""))},
			"2,2 scope-column=c1 scope-row=c2 "},
		{"both", []string{row(cell("TH", 0, scope("Both")), cell("TD", 1, "")), row(cell("TD", 2, ""), cell("TD", 3, ""))},
			"1,2 scope-row=c0 |2,1 scope-column=c0 |2,2  headers:no-header-cell-applies"},
		{"no scope", []string{row(cell("TH", 0, "")), row(cell("TD", 1, ""))}, "2,1  headers:header-cells-without-scope"},
		{"no headers", []string{row(cell("TD", 0, ""))}, "1,1  headers:table-has-no-header-cells"},
		{"spans", []string{
			row(cell("TH", 0, "/A << /O /Table /Scope /Row /RowSpan 2 >>"), cell("TH", 1, "/A << /O /Table /Scope /Column /ColSpan 2 >>")),
			row(cell("TD", 2, ""), cell("TD", 3, "")), row(cell("TD", 4, ""))},
			"2,2 scope-column=c1 scope-row=c0 |2,3 scope-column=c1 scope-row=c0 |3,1  headers:no-header-cell-applies"},
		{"IDs", []string{row(cell("TH", 0, "/ID (a)"), cell("TH", 1, "/ID (b) /A << /O /Table /Headers [(a)] >>")), row(cell("TD", 2, "/A << /O /Table /Headers [(b)] >>"))},
			"1,2 headers=c0 |2,1 headers=c1 headers-of-header=c0 "},
		{"IDs of a header cell, one missing", []string{
			row(cell("TH", 0, "/ID (a)"), cell("TH", 1, "/ID (b) /A << /O /Table /Headers [(x) (a) (y)] >>"), cell("TH", 2, "/ID (c) /A << /O /Table /Headers [(b)] >>")),
			row(cell("TD", 3, "/A << /O /Table /Headers [(b)] >>"), cell("TD", 4, "/A << /O /Table /Headers [(c)] >>"), cell("TD", 5, "/A << /O /Table /Headers [(a)] >>"))},
			"1,2 headers=c0 headers:id-not-found|1,3 headers=c1 headers-of-header=c0 headers:id-not-found|" +
				"2,1 headers=c1 headers-of-header=c0 headers:id-not-found|2,2 headers=c2 headers-of-header=c1 headers-of-header=c0 headers:id-not-found|2,3 headers=c0 "},
		{"IDs of a header cell, too many", []string{
			row(cell("TH", 0, "/ID (a)"), cell("TH", 1, "/ID (b) /A << /O /Table /Headers ["+strings.Repeat("(a) ", maxValues+1)+"] >>")),
			row(cell("TD", 2, "/A << /O /Table /Headers [(b)] >>"))},
			"1,2 headers=c0 headers:too-many-headers|2,1 headers=c1 headers-of-header=c0 headers:too-many-headers"},
		{"wrong IDs", []string{row(cell("TH", 0, "/ID (a)"), cell("TH", 1, "/ID (a)"), cell("TD", 2, "/ID (d)")), row(cell("TD", 3, "/A << /O /Table /Headers [(a) (d) (x) 7] >>"))},
			"1,3  headers:header-cells-without-scope|2,1  headers:id-not-unique headers:id-of-no-header-cell headers:id-not-found headers:headers-not-ids"},
		{"not above or before", []string{row(cell("TD", 0, ""), cell("TD", 1, ""), cell("TD", 2, "")), row(cell("TD", 3, ""), cell("TH", 4, scope("Row")), cell("TD", 5, "")),
			row(cell("TD", 6, ""), cell("TH", 7, scope("Column")), cell("TD", 8, "")), row(cell("TD", 9, ""), cell("TD", 10, ""), cell("TD", 11, ""))},
			"1,1  headers:no-header-cell-applies|1,2  headers:no-header-cell-applies|1,3  headers:no-header-cell-applies|2,1  headers:no-header-cell-applies|2,3 scope-row=c4 |" +
				"3,1  headers:no-header-cell-applies|3,3  headers:no-header-cell-applies|4,1  headers:no-header-cell-applies|4,2 scope-column=c7 |4,3  headers:no-header-cell-applies"},
		{"header cells in order", []string{row(cell("TH", 0, "/A << /O /Table /Scope /Column /ColSpan 2 >>")), row(cell("TH", 1, scope("Column")), cell("TH", 2, scope("Column"))), row(cell("TD", 3, "/A << /O /Table /ColSpan 2 >>"))},
			"3,1 scope-column=c0 scope-column=c1 scope-column=c2 "},
		{"header cells in the order of the rows", []string{row(cell("TD", 0, ""), cell("TH", 1, scope("Column"))), row(cell("TH", 2, scope("Column"))), row(cell("TD", 3, "/A << /O /Table /ColSpan 2 >>"))},
			"1,1  headers:no-header-cell-applies|3,1 scope-column=c1 scope-column=c2 "},
		{"bad values", []string{row(cell("TH", 0, scope("Up")), cell("TD", 1, "/A << /O /Table /ColSpan -1 >>"))},
			"1,1  scope:scope-not-allowed|1,2  headers:header-cells-without-scope position:span-unknown"},
	} {
		r := table(tt.rows...)
		if got := links(r); got != tt.want {
			t.Errorf("%s: %s", tt.name, got)
		}
		text(t, r)
	}
}

// A table in a cell is one of its own, and a cell has the text of what is in it. A cell
// that is in no row has no position.
func TestTableInTable(t *testing.T) {
	data := pdftest.Tagged("/K << /S /Table /K [<< /S /THead /K << /S /TR /K << /S /TH /Pg 5 0 R /K 0 /A << /O /Table /Scope /Column >> >> >> >> "+
		"<< /S /TR /K << /S /TD /K [<< /S /P /Pg 5 0 R /K 1 >> << /S /Table /K << /S /TR /K << /S /TD /Pg 5 0 R /K 2 >> >> >>] >> >> "+
		"<< /S /TD /Pg 5 0 R /K 3 >>] >>", []string{mark("TH", 0, 180, "head") + mark("P", 1, 160, "outer") + mark("TD", 2, 140, "inner") + mark("TD", 3, 120, "loose")})
	r := view(t, data, Request{View: ViewTables})
	if len(r.Tables) != 2 {
		t.Fatalf("%d tables", len(r.Tables))
	}
	outer, inner := r.Tables[0], r.Tables[1]
	if outer.Interpreted.Grid.Rows != 2 || outer.Interpreted.Grid.Columns != 1 || outer.Interpreted.Grid.Headers != 1 || outer.Interpreted.Grid.Data != 2 || outer.Rows[0].Interpreted.Group != "THead" ||
		len(outer.Rows[1].Cells) != 1 || !strings.HasPrefix(outer.Rows[1].Cells[0].Interpreted.Text.Value, "outer") || outer.Rows[1].Cells[0].Interpreted.Region == nil {
		t.Errorf("outer %+v", outer)
	}
	if len(outer.Loose) != 1 || outer.Loose[0].Interpreted.Position != (Position{}) || !strings.Contains(whys(outer.Loose[0].Unavailable), "position:cell-in-no-row") {
		t.Errorf("loose %+v", outer.Loose)
	}
	if inner.Interpreted.Grid.Data != 1 || inner.Rows[0].Cells[0].Interpreted.Text.Value != "inner" {
		t.Errorf("inner %+v", inner)
	}
	if out := text(t, r); !strings.Contains(out, "\n  cells in no row\n") {
		t.Error(out)
	}
}

// A cell that names one header cell has the many header cells of that one too. It lists some of
// them, with their number, and says that there may be more.
func TestTooManyHeadersOfHeader(t *testing.T) {
	var heads, ids strings.Builder
	for i := range maxHeaders + 5 {
		fmt.Fprintf(&heads, "<< /S /TH /ID (h%d) >> ", i)
		fmt.Fprintf(&ids, "(h%d) ", i)
	}
	r := view(t, pdftest.Tagged("/K << /S /Table /K [<< /S /TR /K ["+heads.String()+"<< /S /TH /ID (top) /A << /O /Table /Headers ["+ids.String()+"] >> >>] >> "+
		"<< /S /TR /K << /S /TD /A << /O /Table /Headers [(top)] >> >> >>] >>", []string{""}), Request{View: ViewTables})
	c := r.Tables[0].Rows[1].Cells[0]
	if n := c.Interpreted; len(n.Headers) != maxHeaders || n.Headers[0].Via != "headers" || n.Headers[1].Via != "headers-of-header" || n.HeadersTotal <= maxHeaders || strings.Count(whys(c.Unavailable), "headers:too-many-headers") != 1 {
		t.Errorf("%d headers of %d, %s", len(n.Headers), n.HeadersTotal, whys(c.Unavailable))
	}
}

// An ID can be that of a header cell in another table, which heads nothing here.
func TestHeaderOfAnotherTable(t *testing.T) {
	r := view(t, pdftest.Tagged("/K [<< /S /Table /K << /S /TR /K << /S /TH /ID (h) >> >> >> << /S /Table /K << /S /TR /K << /S /TD /A << /O /Table /Headers [(h)] >> >> >> >>]", []string{""}), Request{View: ViewTables})
	if c := r.Tables[1].Rows[0].Cells[0]; len(c.Interpreted.Headers) != 0 || !strings.Contains(whys(c.Unavailable), "headers:header-cell-of-another-table") {
		t.Errorf("%+v", c)
	}
}

func TestFigures(t *testing.T) {
	data := pdftest.Tagged("/K [<< /S /Figure /Pg 5 0 R /K [0 << /S /Span /Pg 7 0 R /K 0 >>] /Alt (A map) >> "+
		"<< /S /Formula /ActualText (x) >> << /S /Figure /Pg 5 0 R /K 9 >> << /S /P /Pg 5 0 R /K 1 >>]",
		[]string{"/Figure << /MCID 0 >> BDC 10 20 30 40 re f EMC " + mark("P", 1, 100, "p"), mark("Span", 0, 100, "label")})
	r := view(t, data, Request{View: ViewFigures})
	if r.Total != 3 || len(r.Figures) != 3 {
		t.Fatalf("%+v", r.Figures)
	}
	a, formula, lost := r.Figures[0], r.Figures[1], r.Figures[2]
	if a.Observed.Alt.Value != "A map" || a.Interpreted.Region == nil || *a.Interpreted.Region != (Box{10, 20, 40, 60}) || a.Content.Interpreted.State != "linked" || !slices.Equal(a.Content.Interpreted.Pages, []int{1, 2}) || len(a.Content.Items) != 2 {
		t.Errorf("%+v", a)
	}
	if formula.Observed.ActualText.Value != "x" || formula.Content.Interpreted.State != "unavailable" || whys(formula.Content.Unavailable) != "content:element-has-no-content" {
		t.Errorf("%+v", formula)
	}
	if lost.Interpreted.Region != nil || lost.Content.Interpreted.State != "unavailable" || whys(lost.Content.Unavailable) != "content:"+facts.WhyNotOnPage {
		t.Errorf("%+v", lost)
	}
	if two := view(t, data, Request{View: ViewFigures, Page: 2}); two.Total != 1 {
		t.Errorf("%d figures on page 2", two.Total)
	}
	text(t, r)
}

func TestFonts(t *testing.T) {
	const cmap = "/CIDInit /ProcSet findresource begin 12 dict begin begincmap /CMapName /Test def /CMapType 2 def\n" +
		"1 begincodespacerange <00> <FF> endcodespacerange\n" +
		"4 beginbfchar <41> <0041> <42> <E001> <43> <FFFD> <44> <0000> endbfchar\nendcmap CMapName currentdict /CMap defineresource pop end end"
	page := func(font string) string {
		return "/MediaBox [0 0 200 200] /Contents 5 0 R /Resources << /Font << /F " + font + " >> >>"
	}
	data := pdftest.Annotated("/K << /S /P /Pg 4 0 R /K 0 >>", []string{page("6 0 R")},
		pdftest.Stream("", mark("P", 0, 100, "ABCDE")),
		"<< /Type /Font /Subtype /TrueType /BaseFont /ABCDEF+My#20Font /FirstChar 65 /LastChar 69 /Widths [500 500 500 500 500] /ToUnicode 7 0 R /FontDescriptor 8 0 R /Encoding << /Differences [69 /g77] >> >>",
		pdftest.Stream("", cmap),
		"<< /Type /FontDescriptor /FontName /ABCDEF+My#20Font /Flags 4 /Ascent 800 /Descent -200 >>")
	r := view(t, data, Request{View: ViewFonts})
	if len(r.Fonts) != 1 {
		t.Fatalf("%+v", r)
	}
	f := r.Fonts[0]
	if o := f.Observed; o.BaseFont != "ABCDEF+My Font" || o.Subtype != "TrueType" || o.Embedded != "no" || o.Object != "6 0 R" || o.Symbolic != "yes" ||
		o.Encoding.Kind != "dictionary" || !o.Encoding.Differences || o.ToUnicode.Kind != "stream" || o.ToUnicode.Object != "7 0 R" {
		t.Errorf("observed %+v", o)
	}
	i := f.Interpreted
	if i.Used != "yes" || i.Visible != "yes" || !slices.Equal(i.Pages, []int{1}) || i.Codes != 5 || i.ByToUnicode != 4 {
		t.Errorf("interpreted %+v", i)
	}
	problems := map[string]string{}
	for _, p := range i.Problems {
		problems[p.Problem] = strings.Join(p.Codes, " ")
		if p.Count != 1 || p.FirstPage != 1 || p.Message == "" {
			t.Errorf("%+v", p)
		}
	}
	if problems["private-use"] != "0x42" || problems["replacement-character"] != "0x43" || problems["no-character"] != "0x44" || problems["unmapped"]+problems["unknown"] != "0x45" {
		t.Errorf("problems %v", problems)
	}
	if hidden := view(t, data, Request{View: ViewFonts, NoText: true}); hidden.Fonts[0].Interpreted.Problems[0].Codes != nil || hidden.Fonts[0].Interpreted.Problems[0].Omitted != "no-text" {
		t.Errorf("%+v", hidden.Fonts[0])
	}
	if out := text(t, r); !strings.Contains(out, "font ABCDEF+My Font observed: Subtype TrueType; ") || !strings.Contains(out, "interpreted: private-use, 1 code, first on page 1: 0x42. ") {
		t.Error(out)
	}
}

// The text of a Private element is not to be interpreted, so no view shows it.
func TestPrivate(t *testing.T) {
	data := pdftest.Tagged("/K << /S /Document /K [<< /S /Private /Pg 5 0 R /K [0 << /S /Table /K << /S /TR /K << /S /TH /Pg 5 0 R /K 1 /Alt (SECRET) >> >> >> << /S /Figure /Pg 5 0 R /K 2 /Alt (SECRET) >>] >> "+
		"<< /S /P /Pg 5 0 R /K 3 >>] >>", []string{mark("P", 0, 180, "SECRET") + mark("P", 1, 160, "SECRET") + mark("P", 2, 140, "SECRET") + mark("P", 3, 120, "public")})
	for _, v := range Views[:5] {
		r := view(t, data, Request{View: View(v)})
		out, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(out)+text(t, r), "SECRET") {
			t.Errorf("%s shows private text\n%s", v, out)
		}
		if (v == "tree" || v == "reading-order") && (!strings.Contains(string(out), "public") || !strings.Contains(string(out), `"private":true`)) {
			t.Errorf("%s\n%s", v, out)
		}
	}
}

// Without a structure tree, each view but the one of fonts says that this is the reason.
func TestNoTree(t *testing.T) {
	data := pdftest.Serialize([]string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R >>", pdftest.Stream("", "10 10 20 20 re f")})
	for _, v := range Views[:5] {
		r := view(t, data, Request{View: View(v)})
		if got := whys(r.Unavailable); (got == "structure-tree:structure-tree-absent") != (v != "fonts") {
			t.Errorf("%s: %s", v, got)
		}
		if out := text(t, r); (v != "fonts") != strings.Contains(out, "\nunavailable: structure-tree (structure-tree-absent): The document has no structure tree") {
			t.Error(out)
		}
	}
}

// A view lists a bounded number of elements and says how many there are.
func TestLimits(t *testing.T) {
	const groups, each = 130, 100
	var objects []string
	var kids strings.Builder
	for i := range groups {
		fmt.Fprintf(&kids, "%d 0 R ", 7+i)
		objects = append(objects, "<< /S /Table /K ["+strings.Repeat("<< /S /TR /K << /S /TD >> >> ", each)+"] >>")
	}
	doc := open(t, pdftest.Tagged("/K ["+kids.String()+"]", []string{""}, objects...))
	r, err := Build(t.Context(), doc, Request{}, nil)
	if err != nil || r.Total != groups*(1+2*each) || r.Shown != MaxItems || len(r.Tree) != MaxItems || !r.Truncated {
		t.Fatalf("%v, %d of %d", err, r.Shown, r.Total)
	}
	if out := text(t, r); !strings.HasSuffix(out, "Shortened: 10000 of 26130 elements shown, or not all of one of them. -page N shows one page.\n") {
		t.Error(out[len(out)-300:])
	}
	r, err = Build(t.Context(), doc, Request{View: ViewTables}, nil)
	if err != nil || r.Total != groups || r.Shown >= groups || !r.Truncated {
		t.Fatalf("%v, %d of %d", err, r.Shown, r.Total)
	}
	items := 0
	for _, table := range r.Tables {
		items += 1 + table.Interpreted.Grid.Data
	}
	if items > MaxItems+2*each {
		t.Errorf("%d items", items)
	}

	// Long texts end a list too.
	b := &builder{items: MaxItems, bytes: 100, out: &Result{}}
	if ok, err := b.admit(strings.Repeat("a", 50)); !ok || err != nil {
		t.Errorf("room for the first: %t, %v", ok, err)
	}
	if ok, _ := b.admit(strings.Repeat("a", 60)); ok || !b.full() || !b.out.Truncated {
		t.Error("no end")
	}
}

func TestCancelled(t *testing.T) {
	doc := open(t, pdftest.Tagged("/K << /S /P /Pg 5 0 R /K 0 >>", []string{mark("P", 0, 100, "a")}))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, v := range Views[:5] {
		if r, err := Build(ctx, doc, Request{View: View(v)}, nil); r != nil || !errors.Is(err, context.Canceled) {
			t.Errorf("%s: %v, %v", v, r, err)
		}
	}
}

// Whatever is damaged, each view gives the same valid answer twice and never fails.
func TestDamaged(t *testing.T) {
	good := pdftest.Tagged("/RoleMap << /T /P >> /ParentTree << /Nums [0 [null]] >> /K << /S /Document /K [<< /S /T /Pg 5 0 R /K [0 1] /ID (a) >> "+
		"<< /S /Table /K [<< /S /TR /K [<< /S /TH /Pg 5 0 R /K 2 /ID (h) /A << /O /Table /Scope /Row /RowSpan 2 >> >> << /S /TD /Pg 5 0 R /K 3 /A << /O /Table /Headers [(h)] >> >>] >>] >> "+
		"<< /S /Figure /Pg 5 0 R /K 4 /Alt (alt) /A << /O /Layout /BBox [1 2 3 4] >> >>] >>",
		[]string{mark("P", 0, 180, "one") + mark("P", 1, 160, "two") + mark("TH", 2, 140, "head") + mark("TD", 3, 120, "data") + "/Figure << /MCID 4 >> BDC 1 1 5 5 re f EMC"})
	random := rand.New(rand.NewPCG(1, 2))
	read := 0
	for range 800 {
		data := slices.Clone(good)
		for range 1 + random.IntN(4) {
			data[random.IntN(len(data))] = []byte("0123456789/<>[]() RZ\x00")[random.IntN(21)]
		}
		doc, err := facts.Open(t.Context(), data)
		if err != nil {
			continue
		}
		read++
		for _, v := range Views[:5] {
			r, err := Build(t.Context(), doc, Request{View: View(v)}, nil)
			if err != nil {
				t.Fatalf("%s: %v\n%q", v, err, data)
			}
			again, err := Build(t.Context(), doc, Request{View: View(v)}, nil)
			if err != nil {
				t.Fatal(err)
			}
			a, errA := json.Marshal(r)
			b, errB := json.Marshal(again)
			if errA != nil || errB != nil || !bytes.Equal(a, b) {
				t.Fatalf("%s: %v %v\n%s\n%s", v, errA, errB, a, b)
			}
			text(t, r)
		}
	}
	if read < 100 {
		t.Errorf("only %d files could be read", read)
	}
}

// A finding of any kind has an element or a reason, and never one that fits by chance.
func TestTrace(t *testing.T) {
	doc := open(t, pdftest.Tagged("/K << /S /Document /K [<< /S /P /Pg 5 0 R /K 0 >> << /S /Table /K << /S /TR /K [<< /S /TD /Pg 5 0 R /K 1 >> << /S /TD /Pg 5 0 R /K 2 >>] >> >>] >>",
		[]string{mark("P", 0, 100, "a") + mark("TD", 1, 80, "b") + mark("TD", 2, 60, "c") + "/Artifact BMC BT /F 12 Tf 100 10 Td (foot) Tj ET EMC"}))
	trace := func(l rule.Location, facts map[string]any) *Trace {
		t.Helper()
		f := rule.Finding{ID: "0123456789ab", RuleID: "note-id", Outcome: rule.OutcomeFail, Location: l, Facts: facts}
		about := &About{Finding: &f, Shown: report.Shown{ID: f.ID, Found: true, Verdict: rule.VerdictFail, Finding: &f, Guidance: &report.Guidance{}}}
		r, err := Build(t.Context(), doc, Request{Finding: f.ID}, about)
		if err != nil {
			t.Fatal(err)
		}
		if out := text(t, r); !strings.Contains(out, "\nSTRUCTURE: ") {
			t.Error(out)
		}
		return r.Finding
	}
	for _, tt := range []struct {
		l    rule.Location
		path string
		why  string
	}{
		{rule.Location{On: rule.OnDocument}, "", "finding-about-document"},
		{rule.Location{On: rule.OnPage, Page: 1}, "", "finding-about-page"},
		{rule.Location{On: rule.OnFont, Font: "F"}, "", "finding-about-font"},
		{rule.Location{On: rule.OnUnknown, Why: "object-unreadable"}, "", "object-unreadable"},
		{rule.Location{On: rule.OnAnnotation, Page: 1}, "", "annotation-not-in-tree"},
		{rule.Location{On: rule.OnElement, StructPath: "/Document[1]/P[2]"}, "", "element-not-in-tree"},
		{rule.Location{On: rule.OnElement, StructPath: "/Document[1]/P[1]"}, "/Document[1]/P[1]", ""},
		{rule.Location{On: rule.OnPage, Page: 1, MCIDs: []int{7}}, "", "marked-content-not-in-tree"},
		{rule.Location{On: rule.OnPage, Page: 1, BBox: &Box{100, 8, 124, 20}}, "", "artifact-at-place"},
		{rule.Location{On: rule.OnPage, Page: 1, BBox: &Box{150, 150, 160, 160}}, "", "no-tagged-text-at-place"},
	} {
		s := trace(tt.l, nil).Structure
		if s.Why != tt.why || (tt.path == "") != (s.Element == nil) || s.Element != nil && s.Element.StructPath != tt.path || (tt.why == "") != (s.State == "linked") || tt.why != "" && s.Message == "" {
			t.Errorf("%+v: %+v", tt.l, s)
		}
	}
	// Of the table around a cell, only that cell is listed, and all of it for the table.
	cell := trace(rule.Location{On: rule.OnElement, StructPath: "/Document[1]/Table[1]/TR[1]/TD[2]"}, nil)
	if table := cell.Table; table == nil || table.Interpreted.Grid.Data != 2 || len(table.Rows) != 1 || len(table.Rows[0].Cells) != 1 || table.Rows[0].Cells[0].Interpreted.Text.Value != "c" || len(cell.Structure.Before) != 1 || len(cell.Structure.Ancestors) != 3 {
		t.Errorf("cell: %+v", cell)
	}
	if table := trace(rule.Location{On: rule.OnElement, StructPath: "/Document[1]/Table[1]"}, nil).Table; table == nil || len(table.Rows[0].Cells) != 2 {
		t.Errorf("table: %+v", table)
	}
}

// An annotation leads to the element that lists it.
func TestTraceAnnotation(t *testing.T) {
	doc := open(t, pdftest.Annotated("/K << /S /Link /K << /Type /OBJR /Pg 4 0 R /Obj 5 0 R >> >>", []string{"/MediaBox [0 0 200 200] /Annots [5 0 R 6 0 R]"},
		"<< /Type /Annot /Subtype /Link /Rect [10 10 50 20] >>", "<< /Type /Annot /Subtype /Link /Rect [10 50 50 60] >>"))
	for object, want := range map[string]string{"5 0 R": "linked /Link[1]", "6 0 R": "unavailable "} {
		f := rule.Finding{ID: "0123456789ab", RuleID: "note-id", Outcome: rule.OutcomeFail, Location: rule.Location{On: rule.OnAnnotation, Page: 1, Object: object}}
		r, err := Build(t.Context(), doc, Request{Finding: f.ID}, &About{Finding: &f, Shown: report.Shown{ID: f.ID, Found: true, Finding: &f, Guidance: &report.Guidance{}}})
		if err != nil {
			t.Fatal(err)
		}
		s, path := r.Finding.Structure, ""
		if s.Element != nil {
			path = s.Element.StructPath
			if box := r.Finding.Content.Items[0].Observed.BBox; box == nil || *box != (Box{10, 10, 50, 20}) {
				t.Errorf("area %v", box)
			}
		}
		if got := s.State + " " + path; got != want {
			t.Errorf("%s: %s", object, got)
		}
	}
}

func trace(t *testing.T, doc *facts.Document, l rule.Location) *Result {
	t.Helper()
	f := rule.Finding{ID: "0123456789ab", RuleID: "note-id", Outcome: rule.OutcomeFail, Location: l}
	r, err := Build(t.Context(), doc, Request{Finding: f.ID}, &About{Finding: &f, Shown: report.Shown{ID: f.ID, Found: true, Verdict: rule.VerdictFail, Finding: &f, Guidance: &report.Guidance{}}})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func elementPath(s *StructureLink) string {
	if s.Element == nil {
		return ""
	}
	return s.Element.StructPath
}

// A finding can name marked content and no element, such as when the parent tree has no entry
// for it. When the structure tree lists that content, the finding leads to the element.
func TestTraceMarkedContent(t *testing.T) {
	const tree = "/K << /S /Document /K [<< /S /H1 /Pg 5 0 R /K 0 >> << /S /P /Pg 5 0 R /K 1 >>] >>"
	content := mark("H1", 0, 150, "Heading") + mark("P", 1, 120, "Body") + mark("P", 2, 90, "Lost") + "/Artifact << /MCID 3 >> BDC BT /F 12 Tf 10 60 Td (Foot) Tj ET EMC"
	page := func(entry string) string {
		return "<< /Type /Page /Parent 2 0 R /Contents 6 0 R /Resources << /Font << /F 4 0 R >> >> " + entry + " >>"
	}
	build := func(parentTree, entry string) *facts.Document {
		return open(t, pdftest.Serialize([]string{"<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /StructTreeRoot 3 0 R >>",
			"<< /Type /Pages /Kids [5 0 R] /Count 1 /MediaBox [0 0 200 200] >>", "<< /Type /StructTreeRoot " + parentTree + tree + " >>",
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>", page(entry), pdftest.Stream("", content),
			"<< /Type /StructElem /S /H1 /P 3 0 R /Pg 5 0 R /K 0 >>"}))
	}
	at := func(mcids ...int) rule.Location { return rule.Location{On: rule.OnPage, Page: 1, MCIDs: mcids} }
	for _, tt := range []struct {
		name, parentTree, entry string
		l                       rule.Location
		want                    string // state, why, element, others
		outside                 int
	}{
		{"no parent tree", "", "", at(0), "linked marked-content-not-in-parent-tree /Document[1]/H1[1] []", 0},
		{"null entries", "/ParentTree << /Nums [0 [null null]] >> ", "/StructParents 0", at(1), "linked marked-content-not-in-parent-tree /Document[1]/P[1] []", 0},
		{"damaged entries", "/ParentTree << /Nums [0 7] >> ", "/StructParents 0", at(0, 1), "linked marked-content-not-in-parent-tree /Document[1]/H1[1] [/Document[1]/P[1]]", 0},
		{"some not listed", "", "", at(0, 2), "linked marked-content-not-in-parent-tree /Document[1]/H1[1] []", 1},
		{"not listed", "", "", at(2), "unavailable marked-content-not-in-tree  []", 1},
		{"artifact", "", "", at(3), "unavailable artifact-at-place  []", 1},
		{"not on the page", "", "", at(9), "unavailable marked-content-not-in-tree  []", 0},
	} {
		r := trace(t, build(tt.parentTree, tt.entry), tt.l)
		s := r.Finding.Structure
		if got := fmt.Sprintf("%s %s %s %v", s.State, s.Why, elementPath(s), s.Candidates); got != tt.want || s.Message == "" || len(r.Finding.Content.Outside) != tt.outside {
			t.Errorf("%s: %s, %d sequences that no element lists", tt.name, got, len(r.Finding.Content.Outside))
		}
		out := text(t, r)
		if strings.Contains(out, "Marked content that no element lists") != (tt.outside > 0 && tt.name != "artifact") || strings.Contains(out, "\n    Artifact, observed") != (tt.name == "artifact") {
			t.Errorf("%s:\n%s", tt.name, out)
		}
	}

	// With a parent tree that agrees, there is nothing more to say.
	doc := open(t, pdftest.Serialize([]string{"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 3 0 R >>", "<< /Type /Pages /Kids [5 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
		"<< /Type /StructTreeRoot /K 7 0 R /ParentTree << /Nums [0 [7 0 R]] >> >>", "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		page("/StructParents 0"), pdftest.Stream("", content), "<< /Type /StructElem /S /H1 /P 3 0 R /Pg 5 0 R /K 0 >>"}))
	if s := trace(t, doc, at(0)).Finding.Structure; s.State != "linked" || s.Why != "marked-content-in-tree" || elementPath(s) != "/H1[1]" {
		t.Errorf("%+v", s)
	}
}

// Marked content in a form XObject counts on its own. A finding that names only the form can
// be about anything in it, so the element is no more than a match.
func TestTraceFormContent(t *testing.T) {
	build := func(kids string) *facts.Document {
		return open(t, pdftest.Annotated("/K << /S /Document /K ["+kids+"] >>", []string{"/MediaBox [0 0 200 200] /Contents 5 0 R /Resources << /Font << /F 7 0 R >> /XObject << /X 6 0 R >> >>"},
			pdftest.Stream("", mark("P", 0, 20, "On the page")+"/X Do"),
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 200 200] /Resources << /Font << /F 7 0 R >> >>", mark("H1", 0, 150, "In the form")+mark("P", 1, 120, "More")),
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>"))
	}
	const onPage = "<< /S /P /Pg 4 0 R /K 0 >> "
	inForm := func(s string, mcid int) string {
		return fmt.Sprintf("<< /S /%s /Pg 4 0 R /K << /Type /MCR /Pg 4 0 R /Stm 6 0 R /MCID %d >> >> ", s, mcid)
	}
	form := rule.Location{On: rule.OnPage, Page: 1, Object: "6 0 R"}
	both := form
	both.MCIDs = []int{0}
	for _, tt := range []struct {
		name, kids string
		l          rule.Location
		want       string
		outside    int
	}{
		{"form", onPage + inForm("H1", 0) + inForm("P", 1), form, "matched-by-form content-in-same-form /Document[1]/H1[1] [/Document[1]/P[2]]", 0},
		{"a part of it", onPage + inForm("P", 1), form, "matched-by-form content-in-same-form /Document[1]/P[2] []", 1},
		{"nothing of it", onPage, form, "unavailable marked-content-not-in-tree  []", 2},
		{"as a whole", onPage + "<< /S /Figure /K << /Type /OBJR /Pg 4 0 R /Obj 6 0 R >> >>", form, "matched-by-form content-in-same-form /Document[1]/Figure[1] []", 0},
		{"marked content in it", onPage + inForm("H1", 0), both, "linked marked-content-not-in-parent-tree /Document[1]/H1[1] []", 0},
		{"not the one on the page", onPage, both, "unavailable marked-content-not-in-tree  []", 1},
		{"another object", onPage, rule.Location{On: rule.OnPage, Page: 1, Object: "5 0 R"}, "unavailable finding-about-page  []", 0},
	} {
		r := trace(t, build(tt.kids), tt.l)
		s := r.Finding.Structure
		if got := fmt.Sprintf("%s %s %s %v", s.State, s.Why, elementPath(s), s.Candidates); got != tt.want || s.Message == "" || len(r.Finding.Content.Outside) != tt.outside {
			t.Errorf("%s: %s, %d sequences that no element lists", tt.name, got, len(r.Finding.Content.Outside))
		}
	}
}

// A form without marked content of its own belongs to the sequence that paints it.
func TestTraceFormInSequence(t *testing.T) {
	doc := open(t, pdftest.Annotated("/K << /S /Document /K [<< /S /P /Pg 4 0 R /K 0 >> << /S /Figure /Pg 4 0 R /K 1 >>] >>",
		[]string{"/MediaBox [0 0 200 200] /Contents 5 0 R /Resources << /Font << /F 7 0 R >> /XObject << /X 6 0 R >> >>"},
		pdftest.Stream("", mark("P", 0, 20, "On the page")+"/Figure << /MCID 1 >> BDC /X Do EMC"),
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 200 200] /Resources << /Font << /F 7 0 R >> >>", "BT /F 12 Tf 10 150 Td (In the form) Tj ET"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>"))
	r := trace(t, doc, rule.Location{On: rule.OnPage, Page: 1, Object: "6 0 R"})
	s := r.Finding.Structure
	if got := fmt.Sprintf("%s %s %s %v", s.State, s.Why, elementPath(s), s.Candidates); got != "matched-by-form content-in-same-form /Document[1]/Figure[1] []" || len(r.Finding.Content.Outside) != 0 {
		t.Errorf("%s, %d sequences that no element lists", got, len(r.Finding.Content.Outside))
	}
}

// Of the text in an area, the run whose own area is most like it wins, not the first one or
// a small one inside.
func TestTraceArea(t *testing.T) {
	line := func(tag string, mcid, size, x, y int, text string) string {
		return fmt.Sprintf("/%s << /MCID %d >> BDC BT /F %d Tf %d %d Td (%s) Tj ET EMC ", tag, mcid, size, x, y, text)
	}
	page := func(content string, kids string) *facts.Document {
		return open(t, pdftest.Annotated("/K << /S /Document /K ["+kids+"] >>", []string{"/MediaBox [0 0 600 600] /Contents 5 0 R /Resources << /Font << /F 6 0 R >> >>"},
			pdftest.Stream("", content),
			"<< /Type /Font /Subtype /Type1 /BaseFont /Sample /FirstChar 32 /LastChar 126 /Widths ["+strings.Repeat("500 ", 95)+"] /FontDescriptor 7 0 R /Encoding /WinAnsiEncoding >>",
			"<< /Type /FontDescriptor /FontName /Sample /Flags 32 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 >>"))
	}
	kid := func(s string, mcid int) string { return fmt.Sprintf("<< /S /%s /Pg 4 0 R /K %d >> ", s, mcid) }
	area := func(box Box) rule.Location { return rule.Location{On: rule.OnPage, Page: 1, BBox: &box} }
	// Every character is half as wide as the size, and a line is as high as that.
	heading := Box{100, 495.2, 220, 519.2}
	small, large := line("Span", 0, 4, 110, 504, "note"), line("H1", 1, 24, 100, 500, "Headline 1")
	watermark := line("P", 2, 200, 0, 480, "DRAFT")
	for _, tt := range []struct {
		name, content, kids string
		l                   rule.Location
		want                string
	}{
		{"small run first", small + large, kid("Span", 0) + kid("H1", 1), area(heading), "matched-by-area text-in-same-area /Document[1]/H1[1] [/Document[1]/Span[1]]"},
		{"large run around", watermark + large, kid("P", 2) + kid("H1", 1), area(heading), "matched-by-area text-in-same-area /Document[1]/H1[1] [/Document[1]/P[1]]"},
		{"in the order of fit", small + watermark + large, kid("Span", 0) + kid("P", 2) + kid("H1", 1), area(heading), "matched-by-area text-in-same-area /Document[1]/H1[1] [/Document[1]/P[1] /Document[1]/Span[1]]"},
		{"part of a line", small + large, kid("Span", 0) + kid("H1", 1), area(Box{100, 495.2, 160, 519.2}), "matched-by-area text-in-same-area /Document[1]/H1[1] [/Document[1]/Span[1]]"},
		{"only the small run is tagged", small + "BT /F 24 Tf 100 500 Td (Headline 1) Tj ET", kid("Span", 0), area(heading), "unavailable only-small-part-tagged  [/Document[1]/Span[1]]"},
		{"small artifact", "/Artifact BMC BT /F 4 Tf 110 504 Td (note) Tj ET EMC BT /F 24 Tf 100 500 Td (Headline 1) Tj ET", "", area(heading), "unavailable no-tagged-text-at-place  []"},
		{"a little more than half", large, kid("H1", 1), area(Box{162, 495.2, 278, 519.2}), "matched-by-area text-in-same-area /Document[1]/H1[1] []"},
		{"a little less than half", large, kid("H1", 1), area(Box{170, 495.2, 290, 519.2}), "unavailable no-tagged-text-at-place  []"},
		{"several lines", line("P", 0, 12, 100, 500, "First line") + line("P", 1, 12, 100, 486, "Other line"), "<< /S /P /Pg 4 0 R /K [0 1] >>", area(Box{100, 483.6, 160, 509.6}), "matched-by-area text-in-same-area /Document[1]/P[1] []"},
	} {
		s := trace(t, page(tt.content, tt.kids), tt.l).Finding.Structure
		if got := fmt.Sprintf("%s %s %s %v", s.State, s.Why, elementPath(s), s.Candidates); got != tt.want || s.Message == "" || s.CandidatesTotal != 0 {
			t.Errorf("%s: %s", tt.name, got)
		}
	}

	// More candidates than are listed are counted.
	content, kids := large, kid("H1", 1)
	for i := 2; i < 7; i++ {
		content, kids = content+line("P", i, 24+i, 100, 500, "Headline 1"), kids+kid("P", i)
	}
	r := trace(t, page(content, kids), area(heading))
	if s := r.Finding.Structure; elementPath(s) != "/Document[1]/H1[1]" || fmt.Sprint(s.Candidates) != "[/Document[1]/P[1] /Document[1]/P[2] /Document[1]/P[3]]" || s.CandidatesTotal != 5 || !r.Truncated {
		t.Errorf("%+v", s)
	}
	if out := text(t, r); !strings.Contains(out, "\n  at the same place too: /Document[1]/P[1], /Document[1]/P[2], /Document[1]/P[3] and more, 5 in all\n") {
		t.Error(out)
	}
}

// A line that is painted in several parts, as kerned text is, counts as one: no part covers
// half of the area, but all of them together do.
func TestTraceAreaOfKernedText(t *testing.T) {
	// The font is 12 high and each character 6 wide, so each word is 30 wide.
	const words = "/P << /MCID 0 >> BDC BT /F 12 Tf 10 100 Td (Three) Tj 36 0 Td (short) Tj 36 0 Td (words) Tj ET EMC"
	doc := open(t, pdftest.Annotated("/K << /S /P /Pg 4 0 R /K 0 >>", []string{"/MediaBox [0 0 200 200] /Contents 5 0 R /Resources << /Font << /F 6 0 R >> >>"},
		pdftest.Stream("", words),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Sample /FirstChar 32 /LastChar 126 /Widths ["+strings.Repeat("500 ", 95)+"] /FontDescriptor 7 0 R /Encoding /WinAnsiEncoding >>",
		"<< /Type /FontDescriptor /FontName /Sample /Flags 32 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 >>"))
	line := Box{10, 97.6, 112, 109.6}
	s := trace(t, doc, rule.Location{On: rule.OnPage, Page: 1, BBox: &line}).Finding.Structure
	if s.State != "matched-by-area" || elementPath(s) != "/P[1]" {
		t.Errorf("%s %s %s", s.State, s.Why, elementPath(s))
	}
}

// Rows without cells count too, so any number of them ends the list in good order.
func TestEmptyRows(t *testing.T) {
	var kids []string
	var objects []string
	for i := range 240 {
		kids = append(kids, fmt.Sprintf("%d 0 R", 7+i))
		objects = append(objects, "<< /S /TBody /K ["+strings.Repeat("<< /S /TR >> ", 100)+"] >>")
	}
	doc := open(t, pdftest.Tagged("/K [<< /S /Table /K ["+strings.Join(kids[:120], " ")+"] >> << /S /Table /K ["+strings.Join(kids[120:], " ")+"] >>]", []string{""}, objects...))
	r, err := Build(t.Context(), doc, Request{View: ViewTables}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.Total != 2 || r.Shown != 1 || !r.Truncated || len(r.Tables[0].Rows) != MaxItems-1 || r.Tables[0].Interpreted.Grid != (Grid{Rows: 12_000, Truncated: true}) {
		t.Errorf("%d of %d tables, %d rows, %+v", r.Shown, r.Total, len(r.Tables[0].Rows), r.Tables[0].Interpreted.Grid)
	}
	if out := text(t, r); !strings.Contains(out, ", but not all rows and cells are listed\n") || !strings.Contains(out, "\nShortened: 1 of 2 tables shown") {
		t.Error(out[:1000])
	}
}

// With a page, a table lists what is on that page. Its positions, header cells and counts are
// those of the whole table, also when the pages before have more rows than a view lists.
func TestTablePage(t *testing.T) {
	const rows = 11_000
	var kids strings.Builder
	var objects []string
	for i := range rows / 100 {
		fmt.Fprintf(&kids, "%d 0 R ", 9+i)
		objects = append(objects, "<< /S /TBody /K ["+strings.Repeat("<< /S /TR /K << /S /TD /Pg 5 0 R >> >> ", 100)+"] >>")
	}
	data := pdftest.Tagged("/K << /S /Table /K [<< /S /TR /K [<< /S /TH /Pg 5 0 R /K 0 /A << /O /Table /Scope /Column >> >>] >> "+kids.String()+
		"<< /S /TR >> << /S /TR /Pg 7 0 R >> << /S /TR /K [<< /S /TD /K [<< /S /P /Pg 5 0 R /K 1 >> << /S /P /Pg 7 0 R /K 0 >>] >> << /S /TD >> << /S /TD /Pg 5 0 R /K 2 >>] >> << /S /TD /Pg 7 0 R /K 1 >> << /S /TD /Pg 5 0 R /K 3 >>] >>",
		[]string{mark("TH", 0, 180, "Head") + mark("P", 1, 20, "begins") + mark("TD", 2, 40, "first page") + mark("TD", 3, 60, "loose"), mark("P", 0, 180, "ends") + mark("TD", 1, 150, "loose too")}, objects...)
	doc := open(t, data)
	r, err := Build(t.Context(), doc, Request{View: ViewTables, Page: 2}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Tables) != 1 || r.Truncated {
		t.Fatalf("%d tables, truncated %t", len(r.Tables), r.Truncated)
	}
	table := r.Tables[0]
	if g := table.Interpreted.Grid; g != (Grid{Rows: rows + 4, Columns: 3, Headers: 1, Data: rows + 5, Linked: rows + 1, Unlinked: 4}) {
		t.Errorf("grid %+v", g)
	}
	if len(table.Rows) != 2 || len(table.Rows[0].Cells) != 0 || len(table.Rows[1].Cells) != 2 || len(table.Loose) != 1 || table.Loose[0].Interpreted.Text.Value != "loose too" {
		t.Fatalf("rows %+v, loose %+v", table.Rows, table.Loose)
	}
	split := table.Rows[1].Cells[0].Interpreted
	if split.Position != (Position{rows + 4, 1, 1, 1}) || len(split.Headers) != 1 || split.Headers[0].Text.Value != "Head" || split.Page != 2 || split.Region == nil || split.Region[1] < 150 {
		t.Errorf("cell on two pages %+v", split)
	}
	first, err := Build(t.Context(), doc, Request{View: ViewTables, Page: 1}, nil)
	if err != nil || !first.Truncated || len(first.Tables) != 1 || first.Tables[0].Interpreted.Grid.Rows != rows+4 {
		t.Errorf("page 1: %v, %+v", err, first.Tables[0].Interpreted.Grid)
	}
}

// A table can be made so that every cell has to be compared with every row before it. The
// answer then says what it leaves open, and the counts do not guess.
func TestTableLimit(t *testing.T) {
	build := func(row string) Table {
		t.Helper()
		var kids strings.Builder
		var objects []string
		for i := range 120 {
			fmt.Fprintf(&kids, "%d 0 R ", 7+i)
			objects = append(objects, "<< /S /TBody /K ["+strings.Repeat(row, 100)+"] >>")
		}
		return view(t, pdftest.Tagged("/K << /S /Table /K ["+kids.String()+"] >>", []string{""}, objects...), Request{View: ViewTables}).Tables[0]
	}
	spans := build("<< /S /TR /K << /S /TD /A << /O /Table /RowSpan 99999 >> >> >> ")
	if g := spans.Interpreted.Grid; whys(spans.Unavailable) != "cells:table-limit" || g.Rows != 12_000 || g.Data != 12_000 || g.Unlinked == 0 || g.Unlinked >= g.Data || g.Linked != 0 {
		t.Errorf("%s, %+v", whys(spans.Unavailable), g)
	}
	heads := build("<< /S /TR /K << /S /TH /A << /O /Table /Scope /Column >> >> >> << /S /TR /K << /S /TD >> >> ")
	if g := heads.Interpreted.Grid; whys(heads.Unavailable) != "cells:table-limit" || g.Headers != 12_000 || g.Data != 12_000 || g.Linked == 0 || g.Linked >= g.Data || g.Unlinked != 0 {
		t.Errorf("%s, %+v", whys(heads.Unavailable), g)
	}
}

func TestFigurePage(t *testing.T) {
	data := pdftest.Tagged("/K << /S /Figure /K [<< /S /Span /Pg 5 0 R /K 0 >> << /S /Span /Pg 7 0 R /K 0 >>] >>",
		[]string{mark("Span", 0, 180, "one"), mark("Span", 0, 50, "two")})
	for _, n := range []int{0, 1, 2} {
		f := view(t, data, Request{View: ViewFigures, Page: n}).Figures[0]
		want, page := []int{n}, n
		if n == 0 {
			want, page = []int{1, 2}, 1
		}
		if !slices.Equal(f.Content.Interpreted.Pages, want) || len(f.Content.Items) != len(want) || f.Content.Items[0].Observed.Page != page || f.Interpreted.Page != page ||
			(f.Interpreted.Region[1] < 100) != (n == 2) {
			t.Errorf("page %d: %+v", n, f)
		}
	}
}

// What uacheck works out is under interpreted, so that nobody takes it for an entry of the
// file, such as the header cells of a cell for its Headers.
func TestInterpretedJSON(t *testing.T) {
	data := pdftest.Tagged("/K [<< /S /Table /K << /S /THead /K << /S /TR /K [<< /S /TH /ID (a) /Pg 5 0 R /K 0 >> << /S /TD /Pg 5 0 R /K 1 /A << /O /Table /Headers [(a)] >> >>] >> >> >> << /S /Figure /Pg 5 0 R /K 2 >>]",
		[]string{mark("TH", 0, 180, "a") + mark("TD", 1, 160, "b") + mark("Figure", 2, 140, "c")})
	parts := func(value any, path ...any) any {
		t.Helper()
		for _, step := range path {
			switch at := value.(type) {
			case map[string]any:
				value = at[step.(string)]
			case []any:
				value = at[step.(int)]
			default:
				t.Fatalf("%v is not in the JSON", path)
			}
		}
		return value
	}
	read := func(v View) (out map[string]any) {
		t.Helper()
		data, err := json.Marshal(view(t, data, Request{View: v}))
		if err == nil {
			err = json.Unmarshal(data, &out)
		}
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	keys := func(value any) string {
		var out []string
		for key := range value.(map[string]any) {
			out = append(out, key)
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	table := parts(read(ViewTables), "tables", 0)
	figure := parts(read(ViewFigures), "figures", 0)
	for _, tt := range []struct {
		name  string
		value any
		want  string
	}{
		{"table", table, "depth index interpreted observed rows struct_path"},
		{"row", parts(table, "rows", 0), "cells index interpreted struct_path"},
		{"interpreted row", parts(table, "rows", 0, "interpreted"), "group"},
		{"cell", parts(table, "rows", 0, "cells", 1), "depth index interpreted observed parent struct_path"},
		{"interpreted cell", parts(table, "rows", 0, "cells", 1, "interpreted"), "headers language page position region role text"},
		{"content", parts(figure, "content"), "interpreted items"},
		{"interpreted content", parts(figure, "content", "interpreted"), "pages state"},
	} {
		if got := keys(tt.value); got != tt.want {
			t.Errorf("%s has %s", tt.name, got)
		}
	}
	if grid, ok := parts(table, "interpreted", "grid").(map[string]any); !ok || grid["rows"] != 1.0 {
		t.Errorf("grid %v", grid)
	}
	if a := parts(table, "rows", 0, "cells", 1, "observed", "attributes", 0); parts(a, "name") != "Headers" {
		t.Errorf("observed %v", a)
	}
}

// The parent tree can say something else than the structure tree, and a part of the content
// can be missing on the page.
func TestContentStates(t *testing.T) {
	content := mark("P", 0, 180, "a") + mark("P", 1, 160, "b") + mark("P", 2, 140, "c") + "/Artifact BMC " + mark("P", 3, 120, "d") + "EMC"
	doc := open(t, pdftest.Serialize([]string{"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 3 0 R >>", "<< /Type /Pages /Kids [5 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
		"<< /Type /StructTreeRoot /K [7 0 R 8 0 R] /ParentTree << /Nums [0 [7 0 R 8 0 R null 7 0 R]] >> >>", "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		"<< /Type /Page /Parent 2 0 R /Contents 6 0 R /StructParents 0 /Resources << /Font << /F 4 0 R >> >> >>", pdftest.Stream("", content),
		"<< /Type /StructElem /S /Figure /P 3 0 R /Pg 5 0 R /K [0 << /S /Span /Pg 5 0 R /K 1 >> << /S /Quote /Pg 5 0 R /K 2 >> << /S /Code /Pg 5 0 R /K 3 >> << /S /Em /Pg 5 0 R /K 44 >>] >>",
		"<< /Type /StructElem /S /P /P 3 0 R >>"}))
	r, err := Build(t.Context(), doc, Request{View: ViewFigures}, nil)
	if err != nil {
		t.Fatal(err)
	}
	link := r.Figures[0].Content
	var states []string
	for _, item := range link.Items {
		states = append(states, item.Interpreted.ParentTree)
	}
	if want := []string{"agrees", "another-element", "no-entry", "not-used-in-artifact", ""}; !slices.Equal(states, want) {
		t.Errorf("parent tree %q", states)
	}
	if link.Interpreted.State != "partly-linked" || whys(link.Unavailable) != "content:"+facts.WhyNotOnPage {
		t.Errorf("%+v", link)
	}
	out := text(t, r)
	for _, part := range []string{"page content: partly linked on page 1\n", "parent tree: another element", "parent tree: no entry", "parent tree: not used in artifact"} {
		if !strings.Contains(out, part) {
			t.Errorf("no %q in\n%s", part, out)
		}
	}
	if strings.Contains(out, "agrees") {
		t.Error(out)
	}
}

// A finding about a font shows that font, and the view of a page only the fonts on it.
func TestFontOfFinding(t *testing.T) {
	doc := open(t, pdftest.Annotated("", []string{"/MediaBox [0 0 200 200] /Contents 6 0 R /Resources << /Font << /F 8 0 R >> >>", "/MediaBox [0 0 200 200] /Contents 7 0 R /Resources << /Font << /F 9 0 R >> >>"},
		pdftest.Stream("", "BT /F 12 Tf 10 10 Td (a) Tj ET"), pdftest.Stream("", "BT /F 12 Tf 10 10 Td (b) Tj ET"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>", "<< /Type /Font /Subtype /Type1 /BaseFont /Courier >>"))
	for page, want := range map[int]string{0: "[Helvetica Courier]", 1: "[Helvetica]", 2: "[Courier]"} {
		r, err := Build(t.Context(), doc, Request{View: ViewFonts, Page: page}, nil)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, f := range r.Fonts {
			names = append(names, f.Observed.BaseFont)
		}
		if got := fmt.Sprint(names); got != want || r.Total != len(names) {
			t.Errorf("page %d: %s of %d", page, got, r.Total)
		}
	}
	fonts, err := doc.Fonts(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(fonts.List, func(f *facts.Font) bool { return f.Name() == "Courier" })
	f := rule.Finding{ID: "0123456789ab", RuleID: "fonts-embedded", Outcome: rule.OutcomeFail, Location: rule.Location{On: rule.OnFont, Font: "Courier"}, Target: fonts.List[i]}
	r, err := Build(t.Context(), doc, Request{Finding: f.ID}, &About{Finding: &f, Shown: report.Shown{ID: f.ID, Found: true, Finding: &f, Guidance: &report.Guidance{}}})
	if err != nil {
		t.Fatal(err)
	}
	if font := r.Finding.Font; font == nil || font.Observed.BaseFont != "Courier" || font.Observed.Embedded != "no" || !slices.Equal(font.Interpreted.Pages, []int{2}) {
		t.Errorf("%+v", font)
	}
	if out := text(t, r); !strings.Contains(out, "\nFONT\n  font Courier observed: ") {
		t.Error(out)
	}
}

// A string that is no text says so, and one that is cut through a character does not.
func TestAttributeText(t *testing.T) {
	summary := func(value string) *Result {
		t.Helper()
		return view(t, pdftest.Tagged("/K << /S /Table /A << /O /Table /Summary "+value+" >> >>", []string{""}), Request{View: ViewTables})
	}
	bad := summary("<FEFFD800>")
	if a := bad.Tables[0].Observed.Attributes[0]; a.Value != nil || a.Why != facts.WhyBadText {
		t.Errorf("%+v", a)
	}
	if out := text(t, bad); !strings.Contains(out, "Summary a string that is not readable (text-undecodable)") {
		t.Error(out)
	}
	for name, long := range map[string]string{"UTF-16": "<FEFF" + strings.Repeat("D83DDE00", 3000) + ">", "UTF-8": "<EFBBBF" + strings.Repeat("F09F9880", 3000) + ">"} {
		a := summary(long).Tables[0].Observed.Attributes[0]
		if value, _ := a.Value.(string); a.Why != "" || !a.Truncated || value != strings.Repeat("\U0001F600", maxString) {
			t.Errorf("%s: %+v", name, a)
		}
	}
	if a := view(t, pdftest.Tagged("/K << /S /Private /K << /S /Form /A << /O /PrintField /Desc (SECRET) >> >> >>", []string{""}), Request{}).Tree[1].Observed.Attributes[0]; a.Value != nil || a.Omitted != "private-element" {
		t.Errorf("private: %+v", a)
	}
}

// Every reason that the text of a font can have is explained.
func TestFontReasons(t *testing.T) {
	for _, why := range []string{facts.WhyFontUse, facts.WhyReplacement, facts.WhyCodesUnread, facts.WhyMapPart, facts.WhyOutsideSpace, facts.WhyMapLimit, facts.WhyBuiltIn, facts.WhyUnknownEncoding, facts.WhyMethod} {
		if gapOf("codes", why).Message == "" {
			t.Errorf("no message for %s", why)
		}
	}
	// A composite font without a readable Encoding: nothing separates the codes.
	r := view(t, pdftest.Annotated("", []string{"/MediaBox [0 0 200 200] /Contents 5 0 R /Resources << /Font << /F 6 0 R >> >>"},
		pdftest.Stream("", "BT /F 12 Tf 10 10 Td (ab) Tj ET"), "<< /Type /Font /Subtype /Type0 /BaseFont /A /Encoding /No-Such-CMap /DescendantFonts [<< /Type /Font /Subtype /CIDFontType2 /BaseFont /A >>] >>"), Request{View: ViewFonts})
	i := slices.IndexFunc(r.Fonts[0].Unavailable, func(g Gap) bool { return g.Why == facts.WhyCodesUnread })
	if i < 0 || r.Fonts[0].Unavailable[i].Message == "" {
		t.Errorf("%+v", r.Fonts[0].Unavailable)
	}
}

func TestComplete(t *testing.T) {
	for _, tt := range []struct {
		in   Request
		view View
	}{
		{Request{}, ViewTree}, {Request{Finding: "abc"}, ViewFinding}, {Request{View: ViewFinding, Finding: "abc", Rule: "r"}, ViewFinding}, {Request{View: ViewFonts, Page: 2}, ViewFonts},
	} {
		if err := tt.in.Complete(); err != nil || tt.in.View != tt.view {
			t.Errorf("%+v: %v", tt.in, err)
		}
	}
	for _, r := range []Request{{View: "x"}, {View: ViewTree, Finding: "abc"}, {View: ViewFinding}, {Rule: "r"}, {Page: -1}, {Finding: "abc", Page: 1}, {Finding: "0123456789abc"}, {Finding: "ABC"}} {
		if r.Complete() == nil {
			t.Errorf("%+v was accepted", r)
		}
	}
}

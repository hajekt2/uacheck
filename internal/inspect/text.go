package inspect

import (
	"fmt"
	"io"
	"strings"

	"ua1.dev/uacheck/internal/report"
	"ua1.dev/uacheck/internal/rule"
)

// maxIndent is the most levels that a line is moved to the right. The path has them all.
const maxIndent = 20

// page collects lines. Every line is made safe as a whole, so no text from the document can
// break out of it or send commands to a terminal.
type page struct{ text strings.Builder }

func (p *page) line(indent int, format string, args ...any) {
	p.text.WriteString(strings.Repeat("  ", min(indent, maxIndent)))
	p.text.WriteString(report.Printable(fmt.Sprintf(format, args...)))
	p.text.WriteByte('\n')
}

func (p *page) gaps(indent int, gaps []Gap) {
	for _, g := range gaps {
		p.line(indent, "unavailable: %s", g)
	}
}

func orNothing(parts []string) string {
	if len(parts) == 0 {
		return "nothing"
	}
	return strings.Join(parts, "; ")
}

func (g Gap) String() string {
	s := g.What
	if g.Page > 0 {
		s += fmt.Sprintf(" on page %d", g.Page)
	}
	if g.StructPath != "" {
		s += " at " + g.StructPath
	}
	if s += " (" + g.Why; g.Count > 1 {
		s += fmt.Sprintf(", %d times", g.Count)
	}
	s += ")"
	if g.Message != "" {
		s += ": " + g.Message
	}
	return s
}

// members names what a view lists, one and many.
var members = map[View][2]string{
	ViewTree: {"element", "elements"}, ViewOrder: {"item", "items"}, ViewTables: {"table", "tables"},
	ViewFigures: {"figure", "figures"}, ViewFonts: {"font", "fonts"}, ViewFinding: {"finding", "findings"},
}

// WriteText writes the result for a person to read.
func (r *Result) WriteText(w io.Writer) error {
	var p page
	of := ""
	if r.Page > 0 {
		of = fmt.Sprintf(" of page %d", r.Page)
	}
	noun := members[r.View][1]
	if r.Total == 1 {
		noun = members[r.View][0]
	}
	p.line(0, "%s: %s%s: %d %s", r.Input.Path, r.View, of, r.Total, noun)
	p.line(0, "%s", r.Notice)
	if r.TextOmitted {
		p.line(0, "Text from the document is left out (-no-text).")
	}
	p.gaps(0, r.Unavailable)
	if r.UnavailableTotal > len(r.Unavailable) {
		p.line(0, "unavailable: %d more", r.UnavailableTotal-len(r.Unavailable))
	}
	p.line(0, "")
	for _, e := range r.Tree {
		// Below an element, its language goes without saying.
		if l := e.Interpreted.Language; e.Depth > 1 && (l.From == "ancestor" || l.From == "document" || l.From == "none") {
			e.Interpreted.Language = nil
		}
		p.element(e.Depth-1, e)
	}
	for _, one := range r.Order {
		p.order(one)
	}
	for _, t := range r.Tables {
		p.table(0, t)
	}
	for _, f := range r.Figures {
		p.figure(0, f)
	}
	for _, f := range r.Fonts {
		p.font(0, f)
	}
	if r.Finding != nil {
		p.finding(r.Finding)
	}
	if r.Truncated && r.View != ViewFinding {
		p.line(0, "Shortened: %d of %d %s shown, or not all of one of them. -page N shows one page.", r.Shown, r.Total, noun)
	} else if r.Truncated {
		p.line(0, "Shortened: not all neighbours, candidates, rows or cells are shown.")
	}
	_, err := io.WriteString(w, p.text.String())
	return err
}

func (p *page) element(indent int, e Element) {
	p.node(indent, e.Node, e.Interpreted.parts())
}

func (p *page) node(indent int, n Node, interpreted list) {
	p.line(indent, "%s observed: %s", address(n.StructPath, n.Index), orNothing(n.Observed.parts()))
	p.line(indent+1, "interpreted: %s", orNothing(interpreted))
	p.gaps(indent+1, n.Unavailable)
}

// address is the path of an element, or its number when that is too long.
func address(path string, index int) string {
	if path == "" {
		return fmt.Sprintf("element %d", index)
	}
	return path
}

// list collects the parts of a line that are not empty.
type list []string

func (l *list) add(format string, args ...any) { *l = append(*l, fmt.Sprintf(format, args...)) }

func (l *list) text(name string, t *Text) {
	if t != nil {
		l.add("%s %s", name, t)
	}
}

func (l *list) box(name string, b *Box) {
	if b != nil {
		l.add("%s %s", name, strings.Trim(fmt.Sprint(*b), "[]"))
	}
}

func (l *list) value(name, value string) {
	if value != "" {
		l.add("%s %s", name, value)
	}
}

func (t *Text) String() string {
	var notes list
	s := `"` + t.Value
	if t.Truncated {
		s += "..."
	}
	s += `"`
	switch {
	case t.Omitted != "":
		s = "left out"
		notes.add("%s", t.Omitted)
	case t.Value == "" && t.Incomplete:
		s = "not readable"
	case t.Blank:
		notes.add("nothing to read in it")
	}
	if t.Incomplete && t.Value != "" {
		notes.add("not all of it could be read")
	}
	if len(notes) > 0 {
		s += " (" + strings.Join(notes, ", ") + ")"
	}
	return s
}

func (o ObservedElement) parts() list {
	var l list
	l.value("S", o.S)
	l.value("RoleMap", o.RoleMap)
	l.value("object", o.Object)
	if o.ID != nil {
		l.add("ID %s", *o.ID)
	}
	if o.Pg > 0 {
		l.add("Pg page %d", o.Pg)
	}
	if o.Lang != nil {
		l.add("Lang %q", *o.Lang)
	}
	l.text("Alt", o.Alt)
	l.text("ActualText", o.ActualText)
	l.text("E", o.E)
	l.box("BBox", o.BBox)
	for _, a := range o.Attributes {
		l.add("%s", a)
	}
	for _, c := range o.Content {
		if c.Page == o.Pg {
			c.Page = 0 // it is there already
		}
		l.add("%s", c)
	}
	if o.ContentTotal > 0 {
		l.add("and more, %d content items in all", o.ContentTotal)
	}
	for _, u := range o.Unread {
		l.add("%s not known (%s)", u.Entry, u.Why)
	}
	return l
}

func (a Attribute) String() string {
	var value string
	switch v := a.Value.(type) {
	case []any:
		value = strings.Trim(fmt.Sprint(v), "[]")
	case nil:
		value = "a " + a.Kind
	default:
		value = fmt.Sprint(v)
	}
	if a.Truncated {
		value += "..."
	}
	if a.Why != "" {
		value += " that is not readable (" + a.Why + ")"
	}
	if a.Omitted != "" {
		value = "left out (" + a.Omitted + ")"
	}
	return a.Name + " " + value
}

func (c ObservedContent) String() string {
	s := strings.ReplaceAll(c.Kind, "-", " ")
	if len(c.MCIDs) > 0 {
		s = "MCID " + numbers(c.MCIDs)
	}
	if c.Object != "" {
		s += " " + c.Object
	}
	if c.Stream != "" {
		s += " in stream " + c.Stream
	}
	if c.Page > 0 {
		s += fmt.Sprintf(" on page %d", c.Page)
	}
	return s
}

func count(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s", n, noun)
}

func numbers(n []int) string { return strings.Trim(fmt.Sprint(n), "[]") }

func (i InterpretedElement) parts() list {
	var l list
	switch {
	case i.Role != "":
		l.add("role %s", i.Role)
	case i.RoleWhy != "":
		l.add("no role (%s)", i.RoleWhy)
	}
	if i.HeadingLevel > 0 {
		l.add("heading level %d", i.HeadingLevel)
	}
	if i.Private {
		l.add("private, not to be interpreted")
	}
	if i.Page > 0 {
		l.add("page %d", i.Page)
	}
	if i.Language != nil {
		l.add("%s", i.Language)
	}
	l.box("region", i.Region)
	l.text("text", i.Text)
	return l
}

func (l *Language) String() string {
	var s string
	switch {
	case l.From == "none":
		return "no language"
	case l.Value != "":
		s = "language " + l.Value
	default:
		s = "language not known (" + l.Why + ")"
	}
	switch l.From {
	case "ancestor":
		s += " from " + l.StructPath
	case "document":
		s += " from the document"
	}
	return s
}

func (p *page) order(one Page) {
	if one.Page > 0 {
		p.line(0, "PAGE %d", one.Page)
	} else {
		p.line(0, "CONTENT WITHOUT A KNOWN PAGE")
	}
	p.gaps(1, one.Unavailable)
	p.items(1, one.Items)
	p.outside(1, "Artifact", one.Artifacts)
	p.outside(1, "Marked content that no element lists", one.NotInTree)
	for _, u := range one.Untagged {
		where := ""
		if u.Object != "" {
			where = " in form " + u.Object
		}
		p.line(1, "Neither tagged nor an artifact%s: %s of kind %s", where, count(u.Count, "item"), u.Kind)
	}
}

func (p *page) items(indent int, items []Item) {
	for _, i := range items {
		place := address(i.StructPath, i.Element)
		var seen, read list
		seen.value("S", i.Observed.S)
		seen.add("%s", i.Observed.ObservedContent)
		if i.Observed.Painted > 0 {
			seen.add("painted as number %d, tag %s", i.Observed.Painted, i.Observed.Tag)
		}
		seen.box("Rect", i.Observed.BBox)
		read.value("role", i.Interpreted.Role)
		if i.Interpreted.Private {
			read.add("private, not to be interpreted")
		}
		read.box("region", i.Interpreted.Region)
		if back := i.Interpreted.ParentTree; back != "" && back != "agrees" {
			read.add("parent tree: %s", strings.ReplaceAll(back, "-", " "))
		}
		read.text("text", i.Interpreted.Text)
		p.line(indent, "%d. %s observed: %s", i.Interpreted.Order, place, orNothing(seen))
		p.line(indent+2, "interpreted: %s", orNothing(read))
		p.gaps(indent+2, i.Unavailable)
	}
}

func (p *page) outside(indent int, title string, sequences []Outside) {
	for _, o := range sequences {
		var seen, read list
		seen.value("tag", o.Observed.Tag)
		if o.Observed.MCID != nil {
			seen.add("MCID %d", *o.Observed.MCID)
		}
		seen.value("in stream", o.Observed.Stream)
		seen.add("painted as number %d", o.Observed.Painted)
		read.box("region", o.Interpreted.Region)
		read.value("the parent tree leads to", o.Interpreted.ParentTree)
		read.text("text", o.Interpreted.Text)
		p.line(indent, "%s, observed: %s", title, orNothing(seen))
		p.line(indent+2, "interpreted: %s", orNothing(read))
		p.gaps(indent+2, o.Unavailable)
	}
}

func (p *page) table(indent int, t Table) {
	p.node(indent, t.Node, t.Interpreted.parts())
	g := t.Interpreted.Grid
	more := ""
	if g.Truncated {
		more = ", but not all rows and cells are listed"
	}
	p.line(indent+1, "interpreted: %s and %s; %s and %s, %d with a header cell and %d without%s",
		count(g.Rows, "row"), count(g.Columns, "column"), count(g.Headers, "header cell"), count(g.Data, "data cell"), g.Linked, g.Unlinked, more)
	for _, r := range t.Rows {
		group := ""
		if r.Interpreted.Group != "" {
			group = " in " + r.Interpreted.Group
		}
		p.line(indent+1, "row %s%s", address(r.StructPath, r.Index), group)
		p.cells(indent+2, r.Cells)
	}
	if len(t.Loose) > 0 {
		p.line(indent+1, "cells in no row")
		p.cells(indent+2, t.Loose)
	}
}

func (p *page) cells(indent int, cells []Cell) {
	for _, c := range cells {
		read := c.Interpreted.parts()
		if at := c.Interpreted.Position; at.Row > 0 {
			read.add("row %d, column %d", at.Row, at.Column)
			if at.Rows > 1 || at.Columns > 1 {
				read.add("%d rows by %d columns", at.Rows, at.Columns)
			}
		}
		for _, h := range c.Interpreted.Headers {
			place := address(h.StructPath, h.Index)
			if h.Text != nil {
				place += " " + h.Text.String()
			}
			read.add("header %s by %s", place, h.Via)
		}
		if total := c.Interpreted.HeadersTotal; total > 0 {
			read.add("%d headers in all", total)
		}
		p.node(indent, c.Node, read)
	}
}

func (p *page) figure(indent int, f Figure) {
	p.element(indent, f.Element)
	p.link(indent+1, f.Content)
}

func (p *page) link(indent int, c ContentLink) {
	pages := ""
	if on := c.Interpreted.Pages; len(on) > 0 {
		pages = " on page " + strings.ReplaceAll(numbers(on), " ", ", ")
	}
	p.line(indent, "page content: %s%s", strings.ReplaceAll(c.Interpreted.State, "-", " "), pages)
	p.items(indent+1, c.Items)
	if c.Total > 0 {
		p.line(indent+1, "%d items in all", c.Total)
	}
	for _, o := range c.Outside {
		title := "Marked content that no element lists"
		if o.Interpreted.Artifact {
			title = "Artifact"
		}
		p.outside(indent+1, title, []Outside{o})
	}
	p.gaps(indent+1, c.Unavailable)
}

func (p *page) font(indent int, f Font) {
	o, i := f.Observed, f.Interpreted
	title := o.BaseFont
	if title == "" {
		title = "without a name"
	}
	var seen, read list
	seen.value("Subtype", o.Subtype)
	seen.value("object", o.Object)
	seen.add("embedded: %s", withWhy(o.Embedded, o.EmbeddedWhy))
	seen.value("symbolic:", o.Symbolic)
	encoding := withWhy(o.Encoding.Kind, o.Encoding.Why)
	for _, part := range []string{o.Encoding.Name, o.Encoding.Object} {
		if part != "" {
			encoding += " " + part
		}
	}
	if o.Encoding.Differences {
		encoding += " with Differences"
	}
	seen.add("Encoding: %s", encoding)
	seen.add("ToUnicode: %s", strings.TrimSpace(withWhy(o.ToUnicode.Kind, o.ToUnicode.Why)+" "+o.ToUnicode.Name+o.ToUnicode.Object))
	if d := o.Descendant; d != nil {
		seen.add("descendant %s", strings.Join(strings.Fields(d.Subtype+" "+d.Object+" "+d.Collection), " "))
	}
	read.add("used: %s", i.Used)
	read.add("visible: %s", i.Visible)
	if i.PageCount > 0 {
		more := ""
		if i.PageCount > len(i.Pages) {
			more = fmt.Sprintf(" and more, %d in all", i.PageCount)
		}
		read.add("%s %s%s", strings.TrimLeft(count(len(i.Pages), "page"), "0123456789 "), numbers(i.Pages), more)
	}
	read.add("%s, %d with a character by ToUnicode and %d by the encoding", count(i.Codes, "character code"), i.ByToUnicode, i.ByEncoding)
	p.line(indent, "font %s observed: %s", title, orNothing(seen))
	p.line(indent+1, "interpreted: %s", orNothing(read))
	for _, c := range i.Problems {
		codes := strings.Join(c.Codes, " ")
		if c.Omitted != "" {
			codes = "codes left out (" + c.Omitted + ")"
		} else if c.Count > len(c.Codes) {
			codes += " ..."
		}
		p.line(indent+1, "interpreted: %s, %s, first on page %d: %s. %s", withWhy(c.Problem, c.Why), count(c.Count, "code"), c.FirstPage, codes, c.Message)
	}
	p.gaps(indent+1, f.Unavailable)
}

func withWhy(s, why string) string {
	if why == "" {
		return s
	}
	return s + " (" + why + ")"
}

func (p *page) finding(t *Trace) {
	i := t.Interpreted
	if !t.Found {
		p.line(0, "NOT FOUND: %s", t.ID)
		p.line(1, "%s", i.Message)
		return
	}
	f := i.Finding
	p.line(0, "FINDING %s (interpreted)", t.ID)
	title := i.Title
	if i.Clause != "" {
		title += " (" + i.Clause + ")"
	}
	p.line(1, "%s [%s]", title, f.RuleID)
	p.line(1, "%s, %s: %s", f.Outcome, f.Code, f.Message)
	p.line(1, "place: %s", place(f.Location))
	if len(f.Facts) > 0 {
		var facts strings.Builder
		_ = report.WriteJSON(&facts, f.Facts)
		p.line(1, "evidence: %s", strings.TrimSpace(facts.String()))
	}
	if i.FactsOmitted {
		p.line(1, "evidence: left out (%s)", omittedNoText)
	}
	p.line(1, "Fix: %s", i.Remediation)
	if i.Message != "" {
		p.line(1, "Note: %s", i.Message)
	}
	if s := t.Structure; s != nil {
		p.line(0, "")
		p.line(0, "STRUCTURE: %s", strings.ReplaceAll(s.State, "-", " "))
		if s.Why != "" {
			p.line(1, "%s", Gap{What: "link", Why: s.Why, Message: s.Message})
		}
		if len(s.Candidates) > 0 {
			more := ""
			if s.CandidatesTotal > 0 {
				more = fmt.Sprintf(" and more, %d in all", s.CandidatesTotal)
			}
			p.line(1, "at the same place too: %s%s", strings.Join(s.Candidates, ", "), more)
		}
		for _, part := range []struct {
			title string
			list  []Element
		}{{"ancestor", s.Ancestors}, {"sibling before", s.Before}, {"THIS ELEMENT", one(s.Element)}, {"child", s.Children}, {"sibling after", s.After}} {
			for _, e := range part.list {
				p.line(1, "%s", part.title)
				p.element(2, e)
			}
		}
		if s.ChildrenTotal > 0 {
			p.line(1, "%d children in all", s.ChildrenTotal)
		}
	}
	if t.Content != nil {
		p.line(0, "")
		p.line(0, "CONTENT")
		p.link(1, *t.Content)
	}
	if t.Table != nil {
		p.line(0, "")
		p.line(0, "TABLE AROUND IT")
		p.table(1, *t.Table)
	}
	if t.Figure != nil {
		p.line(0, "")
		p.line(0, "FIGURE AROUND IT")
		p.figure(1, *t.Figure)
	}
	if t.Font != nil {
		p.line(0, "")
		p.line(0, "FONT")
		p.font(1, *t.Font)
	}
	if c := t.Contrast; c != nil {
		p.line(0, "")
		p.line(0, "CONTRAST")
		var read list
		for _, part := range []struct {
			name  string
			value any
		}{{"ratio", c.Interpreted.Ratio}, {"required", c.Interpreted.Required}, {"foreground", c.Interpreted.Foreground}, {"background", c.Interpreted.Background},
			{"font size", c.Interpreted.FontSize}, {"large text", c.Interpreted.LargeText}} {
			if part.value != nil {
				read.add("%s %v", part.name, part.value)
			}
		}
		read.box("region", c.Interpreted.Region)
		if len(read) > 0 {
			p.line(1, "interpreted: %s", strings.Join(read, "; "))
		}
		p.gaps(1, c.Unavailable)
	}
}

func one(e *Element) []Element {
	if e == nil {
		return nil
	}
	return []Element{*e}
}

func place(l rule.Location) string {
	var parts list
	parts.add("%s", l.On)
	parts.value("why", l.Why)
	parts.value("font", l.Font)
	if l.Page > 0 {
		parts.add("page %d", l.Page)
	}
	parts.value("path", l.StructPath)
	parts.value("ID", l.ElementID)
	parts.value("object", l.Object)
	if len(l.MCIDs) > 0 {
		parts.add("MCID %s", numbers(l.MCIDs))
	}
	parts.box("box", l.BBox)
	if l.Text != "" {
		parts.add("text %q", l.Text)
	}
	if l.Under != "" {
		parts.add("under %q", l.Under)
	}
	return strings.Join(parts, "; ")
}

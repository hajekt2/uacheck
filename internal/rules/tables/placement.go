// Package tables checks how tables are built and whether their cells find their
// headers.
package tables

import (
	"context"
	"slices"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// The rules in this file follow ISO 32000-1, Table 337, which ISO 14289-1, 7.2 and
// 7.5 refer to. A table holds either rows or an optional THead, one or more TBody
// and an optional TFoot, in this order, and may start or end with a caption. Row
// groups hold rows, and rows hold cells. These types and Caption are judged by the
// rules for their own type wherever they are. The rule for a container judges what
// else is in it, and the quality rules for those types leave that to it. The rules
// for ruby and warichu judge their elements wherever they are.

// Table judges where a table is and what is directly in it.
var Table = place("table-element-placement", "Table", func(p *placement, e, parent *facts.Element) bool {
	switch {
	case parent == nil:
		p.Warn(e, "element-at-top-level", "This table is at the top of the structure tree, not in a document, part or section.")
	case rules.HoldsOnlyParts(parent):
		p.Fail(e, "parent-not-suitable", "The parent of this table is another table, a row, a row group, a list, a table of contents, ruby or warichu. It may only contain its own parts.")
	case rules.HoldsLine(parent):
		p.Warn(e, "table-in-line", "The parent of this table contains a line of text.")
	default:
		return true
	}
	return false
})

// TableHead, TableBody and TableFoot judge the row groups.
var (
	TableHead = rowGroup("thead-element-placement", "THead")
	TableBody = rowGroup("tbody-element-placement", "TBody")
	TableFoot = rowGroup("tfoot-element-placement", "TFoot")
)

func rowGroup(id, name string) ruleFunc {
	return place(id, name, func(p *placement, e, parent *facts.Element) bool {
		if parent == nil || parent.Type != "Table" {
			p.Fail(e, "not-in-table", "This row group is not directly in a table.")
			return false
		}
		if name == "TBody" { // there may be many, and a THead or TFoot in the wrong place has the finding
			return true
		}
		switch f := p.familyOf(parent, true); {
		case f.before(e, name):
			p.Fail(e, "second-of-its-kind", "This table has another THead or TFoot before this one. It may have only one of each.")
		case name == "THead" && f.before(e, "TR", "TBody"):
			p.Fail(e, "head-not-first", "This THead comes after rows or a TBody of its table. Only a caption may come before it.")
		case name == "TFoot" && f.after(e, "TR", "TBody"):
			p.Fail(e, "foot-not-last", "This TFoot comes before rows or a TBody of its table. Only a caption may come after it.")
		case !f.known:
		case !f.has("TBody", "TR") && !(name == "TFoot" && f.has("THead")): // loose rows, or the THead, have the finding
			p.Fail(e, "no-table-body", "This table has a THead or TFoot but no TBody. The rows between head and foot have to be in one.")
		default:
			return true
		}
		return false
	})
}

// Row judges where a row is and what is directly in it.
var Row = place("tr-element-placement", "TR", func(p *placement, e, parent *facts.Element) bool {
	switch {
	case parent == nil || !holdsRows(parent):
		p.Fail(e, "not-in-table", "This row (TR) is not directly in a table or in a THead, TBody or TFoot.")
	case parent.Type != "Table":
		return true
	default:
		f := p.familyOf(parent, false)
		if !f.has("THead", "TBody", "TFoot") {
			return f.known
		}
		p.Fail(e, "row-beside-row-groups", "This row (TR) is directly in a table that also has a THead, TBody or TFoot. Then every row has to be in one of these.")
	}
	return false
})

// HeaderCell and DataCell judge where the cells are.
var (
	HeaderCell = cell("th-element-placement", "TH")
	DataCell   = cell("td-element-placement", "TD")
)

func cell(id, name string) ruleFunc {
	return place(id, name, func(p *placement, e, parent *facts.Element) bool {
		if parent == nil || parent.Type != "TR" {
			p.Fail(e, "not-in-row", "This cell is not directly in a table row (TR).")
			return false
		}
		return true
	})
}

// Caption judges where a caption is. Lists and tables of contents have their
// caption first (ISO 32000-1, Tables 333 and 336).
var Caption = place("caption-element-placement", "Caption", func(p *placement, e, parent *facts.Element) bool {
	switch {
	case parent == nil:
		p.Warn(e, "element-at-top-level", "This caption is at the top of the structure tree, so it does not say what it belongs to.")
	case parent.Type == "Table" || parent.Type == "L" || parent.Type == "TOC":
		switch f := p.familyOf(parent, true); {
		case f.before(e, "Caption"):
			p.Fail(e, "second-caption", "This table, list or table of contents has another caption before this one. It may have only one.")
		case f.before(e, other) && parent.Type != "Table":
			p.Fail(e, "caption-not-first", "This caption is not the first child of its list or table of contents.")
		case f.before(e, other) && f.after(e, other):
			p.Fail(e, "caption-not-first-or-last", "This caption is neither the first nor the last child of its table.")
		default:
			return f.known
		}
	case rules.HoldsOnlyParts(parent):
		p.Fail(e, "parent-not-suitable", "The parent of this caption is a table row, a row group, ruby or warichu. A caption belongs directly to a table, a list or a table of contents.")
	case rules.HoldsLine(parent):
		p.Warn(e, "caption-in-line", "The parent of this caption contains a line of text.")
	default:
		return true
	}
	return false
})

var (
	holdsRows = rules.OfType("Table", "THead", "TBody", "TFoot")
	// tablePart selects the types with a rule of their own in this file.
	tablePart = rules.OfType("Table", "THead", "TBody", "TFoot", "TR", "TH", "TD", "Caption")
	// wrongChild has the message for any other element that is directly in the type.
	wrongChild = map[string]string{
		"Table": "This element is directly in a table, which may only contain rows (TR), row groups (THead, TBody, TFoot) and a caption (Caption).",
		"THead": wrongInGroup, "TBody": wrongInGroup, "TFoot": wrongInGroup,
		"TR": "This element is directly in a table row (TR), which may only contain cells (TH, TD).",
	}
)

const wrongInGroup = "This element is directly in a THead, TBody or TFoot, which may only contain rows (TR)."

type placement struct {
	*rules.Check
	families map[*facts.Element]*family
}

// ruleFunc is what the engine runs.
type ruleFunc = func(context.Context, *facts.Document) (rule.Result, error)

// place returns a rule that judges every element of one type, and what is directly in
// it when that may only be parts of a table. Judge reports what is wrong with the
// place of the element and says whether it is right.
func place(id, name string, judge func(p *placement, e, parent *facts.Element) (right bool)) ruleFunc {
	return func(ctx context.Context, doc *facts.Document) (rule.Result, error) {
		view := rules.Upward
		if wrongChild[name] != "" {
			view = rules.Related
		}
		c, err := rules.Start(ctx, doc, id, view, rules.OfType(name))
		if err != nil {
			return rule.Result{}, err
		}
		p := &placement{c, map[*facts.Element]*family{}}
		for _, e := range c.Elements {
			right, f := judge(p, e, rules.Parent(e)), &family{}
			if view == rules.Related {
				f = readFamily(e)
				inside, err := p.judgeInside(ctx, e, f)
				if err != nil {
					return rule.Result{}, err
				}
				right = right && inside
			}
			if right {
				p.Pass()
			}
			for _, kid := range f.kids {
				if !tablePart(kid) && !rules.PartOfAssembly(kid) && !kid.TypeUnknown() {
					p.Fail(kid, "child-not-allowed", wrongChild[name])
				}
			}
		}
		return c.Done()
	}
}

// judgeInside judges whether a table has rows, and what a table, row group or row
// shows in none of its elements. It says whether that is right. Some producers put the
// lines of the border there: ISO 32000-1, Table 337 lists only elements, and nothing
// says that such lines break it.
func (p *placement) judgeInside(ctx context.Context, e *facts.Element, f *family) (bool, error) {
	shown, dropped := facts.ShowsNothing, (*facts.Content)(nil) // the first reference too damaged to follow
	for _, holder := range f.content {
		own, err := holder.ShowsOwn(ctx)
		if err != nil {
			return false, err
		}
		shown = max(shown, own)
		if dropped == nil {
			dropped = holder.DroppedContent()
		}
	}
	switch {
	case shown == facts.ShowsContent:
		p.Fail(e, "content-outside-cells", "This table, row group or row holds text, an image or an annotation of its own, which is in no cell.")
	// Any other child than these is a row or a TBody, or has a finding of a rule for tables.
	case e.Type == "Table" && f.known && !slices.ContainsFunc(f.kids, func(kid *facts.Element) bool { return kid.Type != "Caption" && !rules.PartOfAssembly(kid) }):
		p.Fail(e, "no-rows", "This table has no row (TR) and no TBody. It needs at least one.")
	case shown == facts.ShowsDrawing:
		p.Undecided(e, "drawing-outside-cells", "This table, row group or row holds lines or areas of its own, such as those of a border. The standard does not say clearly whether that is allowed.")
	case shown == facts.ShowsUnread:
		p.Undecided(e, "content-not-read", "This table, row group or row holds content of its own that uacheck could not read, so it does not know whether that has to be in a cell.")
	// The place of the element would be that of other content.
	case dropped != nil:
		p.Undecided(dropped, "content-not-read", "A reference to content directly in a table, row group or row is too damaged to follow, so uacheck does not know whether that content has to be in a cell.")
	default:
		return true, nil
	}
	return false, nil
}

// family is what stands directly in an element. NonStruct elements only group, and
// Private ones are not to be interpreted (ISO 32000-1, Table 333).
type family struct {
	kids    []*facts.Element
	content []*facts.Element       // the element and those that group, if they list content of their own
	known   bool                   // nothing is missing, and every type is known
	twice   bool                   // one is listed twice, but kids has it once
	place   map[*facts.Element]int // see at
	// The place of the first and last kid by type, or of any other than a caption.
	first, last map[string]int
}

func readFamily(e *facts.Element) *family {
	f := &family{known: true}
	f.add(e)
	return f
}

func (f *family) add(e *facts.Element) {
	if len(e.Content) > 0 || e.DroppedContent() != nil {
		f.content = append(f.content, e)
	}
	f.known, f.twice = f.known && e.HasEveryChild(), f.twice || !e.ChildrenKnown()
	for _, kid := range e.Children {
		switch {
		case kid.Type == "NonStruct":
			f.add(kid)
		case kid.Type != "Private":
			f.kids = append(f.kids, kid)
			f.known = f.known && !kid.TypeUnknown()
		}
	}
}

// familyOf returns what stands directly in the parent of an element. When that is not
// completely known, the parent gets a finding, and an element that is not certainly
// wrong needs none. For a rule about the order or number, a kid that is listed twice
// is not known either.
func (p *placement) familyOf(parent *facts.Element, order bool) *family {
	f := p.families[parent]
	if f != nil {
		return f
	}
	f = readFamily(parent)
	f.known = f.known && !(order && f.twice)
	f.first, f.last = map[string]int{}, map[string]int{}
	for i, kid := range f.kids {
		if kid.TypeUnknown() {
			continue
		}
		f.meet(kid.Type, i)
		if kid.Type != "Caption" {
			f.meet(other, i)
		}
	}
	if p.families[parent] = f; !f.known {
		p.Undecided(parent, "children-unknown", "uacheck does not know everything that is directly in this element, or in which order, so it does not know whether its parts are where they belong.")
	}
	return f
}

// other stands for every type but Caption.
const other = "other"

func (f *family) meet(name string, i int) {
	if !f.has(name) {
		f.first[name] = i
	}
	f.last[name] = i
}

func (f *family) has(types ...string) bool {
	return slices.ContainsFunc(types, func(name string) bool { _, met := f.first[name]; return met })
}

func (f *family) before(e *facts.Element, types ...string) bool {
	return slices.ContainsFunc(types, func(name string) bool { return f.has(name) && f.first[name] < f.at(e) })
}

func (f *family) after(e *facts.Element, types ...string) bool {
	return slices.ContainsFunc(types, func(name string) bool { return f.has(name) && f.last[name] > f.at(e) })
}

// at returns the place of a kid. Most tables never need it.
func (f *family) at(kid *facts.Element) int {
	if f.place == nil {
		f.place = make(map[*facts.Element]int, len(f.kids))
		for i, k := range f.kids {
			f.place[k] = i
		}
	}
	return f.place[kid]
}

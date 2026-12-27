package rules

import "ua1.dev/uacheck/internal/facts"

// Parent returns the element that e stands in, nil at the top of the tree. A
// NonStruct element only groups what is in it (ISO 32000-1, Table 333), so it is
// left out.
func Parent(e *facts.Element) *facts.Element {
	p := e.Parent
	for p != nil && p.Type == "NonStruct" {
		p = p.Parent
	}
	return p
}

// HoldsOnlyParts selects the types that may contain nothing but their own parts
// (ISO 32000-1, 14.8.4).
var HoldsOnlyParts = OfType("Table", "TR", "THead", "TBody", "TFoot", "L", "TOC", "Ruby", "Warichu")

// PartOfTable selects those of them that the conformance rules for tables look into.
// When two rules see the same mistake, the conformance rule reports it. So a quality
// rule about the place of an element says nothing about one that is directly in these.
var PartOfTable = OfType("Table", "TR", "THead", "TBody", "TFoot")

// PartOfAssembly selects Ruby, Warichu and their parts. The conformance rules for these
// report every one that is directly in a table, a row or a row group, so the rules for the
// element around it leave it to them.
var PartOfAssembly = OfType("Ruby", "RB", "RT", "RP", "Warichu", "WT", "WP")

// NeedsAssembly selects those of them that may only be in a Ruby or Warichu. Their rules
// report them in every other element. A Ruby or Warichu itself may be in many.
var NeedsAssembly = OfType("RB", "RT", "RP", "WT", "WP")

// HoldsLine selects the types that contain a line of text.
func HoldsLine(e *facts.Element) bool { return e.IsHeading() || holdsLine(e) }

var holdsLine = OfType("P", "Span", "Quote", "Note", "Reference", "BibEntry", "Code", "Link", "Annot", "RB", "RT", "RP", "WT", "WP")

// Groups selects the elements that hold blocks and no line of text of their own (ISO
// 32000-1, 14.8.4.2).
var Groups = OfType("Document", "Part", "Art", "Sect", "Div", "BlockQuote", "Caption", "Index")

// Layout is how the Placement attribute lays out an inline element (ISO 32000-1, Table 343).
type Layout int

const (
	UnknownLayout Layout = iota
	Inline
	Block
	Floating // a block at the edge of the area around it
)

// LayoutOf reads the Placement of an element. Without one it is Inline.
func LayoutOf(e *facts.Element) Layout {
	placement := e.Attribute("Layout", "Placement")
	switch name := placement.Value.Name; {
	case placement.State == facts.Absent, name == "Inline":
		return Inline
	case name == "Block":
		return Block
	case name == "Before", name == "Start", name == "End":
		return Floating
	}
	return UnknownLayout
}

// LayoutsAround returns a lookup of the layout of an element that holds a line of text. A
// paragraph and a heading are blocks that hold one, whatever their Placement says. Any
// number of elements may have one parent, so the lookup reads each element once: reading
// for every child makes a small file slow. Each run of a rule needs its own lookup, as
// after a stop a Placement may be unknown for that reason only.
func LayoutsAround() func(*facts.Element) Layout {
	read := map[*facts.Element]Layout{}
	return func(e *facts.Element) Layout {
		if e.Type == "P" || e.IsHeading() {
			return Inline
		}
		layout, known := read[e]
		if !known {
			layout = LayoutOf(e)
			read[e] = layout
		}
		return layout
	}
}

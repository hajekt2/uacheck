// Package text checks how ruby and warichu are built.
package text

import (
	"context"
	"slices"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// ruleFunc is what the engine runs.
type ruleFunc = func(context.Context, *facts.Document) (rule.Result, error)

// assembly is what stands directly in a Ruby or Warichu element. NonStruct elements
// only group, and Private ones are not to be interpreted (ISO 32000-1, Table 333).
type assembly struct {
	parts   []*facts.Element // those that belong in it, in document order
	others  []*facts.Element // those of any other type that is known
	holders []*facts.Element // the element and those that group, where they list content
	// slots has the place before each part, and the one after the last.
	slots []slot
	// complete says that no element is missing and every type is known. ordered says that
	// also none is listed twice: one that is stands only in its first place here.
	complete, ordered bool
}

// slot is the place between two parts that follow each other. NonStruct elements do not
// divide it.
type slot struct {
	// unknown says that parts may stand there that uacheck does not know, of any type and
	// number: an element of unknown type may be a NonStruct with several.
	unknown bool
	other   bool // an element that is no part stands there
}

func readAssembly(e *facts.Element, isPart func(*facts.Element) bool) *assembly {
	a := &assembly{complete: true, ordered: true, slots: make([]slot, 1)}
	a.add(e, isPart, false)
	a.ordered = a.ordered && a.complete
	return a
}

// add reads what is directly in an element. The place of a child that is missing is not
// known, so it may be anywhere in the element that lists it. Anywhere says that this is
// so for an element around it already.
func (a *assembly) add(e *facts.Element, isPart func(*facts.Element) bool, anywhere bool) {
	if len(e.Content) > 0 || e.DroppedContent() != nil {
		a.holders = append(a.holders, e)
	}
	a.complete, a.ordered = a.complete && e.HasEveryChild(), a.ordered && e.ChildrenKnown()
	anywhere = anywhere || !e.ChildrenKnown()
	last := func() *slot { return &a.slots[len(a.slots)-1] }
	last().unknown = last().unknown || anywhere
	for _, kid := range e.Children {
		switch {
		case kid.Type == "NonStruct":
			a.add(kid, isPart, anywhere)
		case kid.Type == "Private":
		case kid.TypeUnknown():
			a.complete, last().unknown = false, true
		case isPart(kid):
			a.parts, a.slots = append(a.parts, kid), append(a.slots, slot{unknown: anywhere})
		default:
			a.others, last().other = append(a.others, kid), true
		}
	}
}

// wrongKids returns the elements that are no parts and have no rule that reports them.
func (a *assembly) wrongKids() []*facts.Element {
	return slices.DeleteFunc(slices.Clone(a.others), ownRule)
}

func (a *assembly) has(name string) bool {
	return slices.ContainsFunc(a.parts, func(e *facts.Element) bool { return e.Type == name })
}

// mistake is what is certainly wrong with the place of a part among the others. What is
// wrong only when nothing is missing, or when an element of unknown type is no part, is
// none.
type mistake struct {
	code, message string
	// open is set when the standard does not settle whether it is a mistake.
	open bool
	// covered is set when the finding about another part of the same type is enough.
	covered bool
}

// kind says how one of the two assemblies is built.
type kind struct {
	name   string // of the element around it
	isPart func(*facts.Element) bool
	// text is the type of the annotation text, marks that of the punctuation around it.
	text, marks string
	judge       func(*assembly) map[*facts.Element]mistake
	outside     mistake // for a part that is in another element
}

// judged has the answers for the parts of one assembly.
type judged struct {
	mistakes map[*facts.Element]mistake
	settled  bool // a part without a mistake is right
}

// part returns a rule that judges where the parts of one type are.
func part(id, name string, k *kind) ruleFunc {
	return func(ctx context.Context, doc *facts.Document) (rule.Result, error) {
		c, err := rules.Start(ctx, doc, id, rules.Upward, rules.OfType(name))
		if err != nil {
			return rule.Result{}, err
		}
		seen := map[*facts.Element]judged{}
		for _, e := range c.Elements {
			parent := rules.Parent(e)
			if parent == nil || parent.Type != k.name {
				c.Fail(e, k.outside.code, k.outside.message)
				continue
			}
			in, met := seen[parent]
			if !met {
				in = judgeParts(c, parent, name, k)
				seen[parent] = in
			}
			switch m, wrong := in.mistakes[e]; {
			case !wrong && in.settled:
				c.Pass()
			case !wrong, m.covered: // another finding is enough
			case m.open:
				c.Undecided(e, m.code, m.message)
			default:
				c.Fail(e, m.code, m.message)
			}
		}
		return c.Done()
	}
}

// judgeParts judges the parts of one assembly for the rule about those with the type name.
// When that depends on something that is missing, the assembly gets a finding.
func judgeParts(c *rules.Check, e *facts.Element, name string, k *kind) judged {
	a := readAssembly(e, k.isPart)
	in := judged{k.judge(a), a.ordered}
	switch {
	case !a.ordered:
		c.Undecided(e, "children-unknown", "uacheck does not know everything that is directly in this element, or in which order, so it does not know whether its parts are where they belong.")
	case name == k.marks && !a.has(k.text):
		in.settled = false
		if slices.ContainsFunc(a.parts, func(e *facts.Element) bool { _, wrong := in.mistakes[e]; return e.Type == name && !wrong }) {
			c.Undecided(e, "nothing-to-surround", "This element has "+k.marks+" but no "+k.text+", which the rule for "+k.name+" reports. Until it has one, uacheck cannot tell whether the "+k.marks+" is in the right place.")
		}
	}
	return in
}

// ownRule selects the types with a conformance rule on this engine that reports them
// when they are directly in a Ruby or Warichu. So the rules for these two do not.
var ownRule = rules.OfType("Ruby", "RB", "RT", "RP", "Warichu", "WT", "WP",
	"Table", "THead", "TBody", "TFoot", "TR", "TH", "TD", "Caption", "L", "LI", "Lbl", "LBody", "TOC", "TOCI")

// suitsParent judges where a Ruby or Warichu element is and says whether that is right.
// Both are inline elements (ISO 32000-1, Table 338). What is in a grouping element should
// be a block (14.8.4.3), and an inline element with another Placement than Inline is one
// (Table 343). One that floats, with Before, Start or End, does not tear a line of text
// apart, so only Block does. In an inline element that is a block itself, it does not
// either: blocks may be nested (14.8.3). layoutAround is from rules.LayoutsAround.
func suitsParent(c *rules.Check, e *facts.Element, layoutAround func(*facts.Element) rules.Layout) bool {
	parent := rules.Parent(e)
	switch {
	case parent == nil:
		c.Warn(e, "element-at-top-level", "This element is at the top of the structure tree, not in a paragraph or another part of the document.")
		return false
	case parent.Type == "Warichu":
		c.Undecided(e, "parent-may-not-suit", "This element is directly in a Warichu. The standard names only WP, WT and WP as elements in it and does not say clearly whether others are allowed.")
		return false
	case rules.HoldsOnlyParts(parent):
		c.Fail(e, "parent-not-suitable", "The parent of this element is a table, a row, a row group, a list, a table of contents or ruby. It may only contain its own parts.")
		return false
	case !rules.Groups(parent) && !rules.HoldsLine(parent):
		return true
	}
	around := rules.Inline
	if !rules.Groups(parent) {
		around = layoutAround(parent)
	}
	own := rules.LayoutOf(e)
	switch {
	case around == rules.Block || around == rules.Floating:
		return true
	case own == rules.Inline:
		if rules.Groups(parent) {
			c.Warn(e, "inline-among-blocks", "This element is part of a line of text, but its parent groups blocks. It should be in a paragraph or another block.")
			return false
		}
	case own == rules.Block:
		if around == rules.UnknownLayout {
			c.Undecided(e, "parent-placement-unknown", "This element is laid out as a block. The Placement of the element around it could not be read or is not a known value, so uacheck does not know whether that contains a line of text.")
			return false
		}
		if !rules.Groups(parent) {
			c.Warn(e, "block-in-line", "This element is laid out as a block, but its parent contains a line of text.")
			return false
		}
	case own == rules.UnknownLayout:
		c.Undecided(e, "placement-unknown", "The Placement of this element could not be read or is not a known value, so uacheck does not know whether it suits its parent.")
		return false
	}
	return true
}

// ownContent returns the strongest thing that an element of the assembly shows outside
// its parts, and the first content item that shows it. A reference that is too damaged to
// lead to content counts only when nothing else does.
func ownContent(ctx context.Context, holder *facts.Element) (facts.Shown, *facts.Content, error) {
	shown, content, err := holder.ShowsOwnIn(ctx)
	if err == nil && shown == facts.ShowsNothing && holder.DroppedContent() != nil {
		return facts.ShowsUnread, holder.DroppedContent(), nil
	}
	return shown, content, err
}

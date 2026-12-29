// Package rules holds what the rule packages below it share.
package rules

import (
	"context"
	"slices"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
)

// Check collects what one rule says about the structure elements it is about, or
// about the document (rule.DocumentTarget) when it asks something of that.
// Every element needs one call of Pass, Fail, Warn or Undecided, or none when
// the rule does not apply to it. An element gets at most one finding of each code.
// What could not be read of the tree is not the rule's concern: Done reports it.
type Check struct {
	// Elements are those that the rule is about, in document order, without those
	// that are Hidden.
	Elements []*facts.Element

	tree   *facts.Tree
	view   View
	about  func(*facts.Element) bool
	result rule.Result
	failed *facts.Element // the last one that failed
	doubts int            // findings that Done added
}

// View says what a rule looks at, and so which gaps in the tree it cannot ignore.
type View int

const (
	// Alone is for a rule that judges each element without its Parent and
	// Children, or asks Element.Gap about what is below it.
	Alone View = iota
	// Upward is for a rule that looks at the parent of an element, see Parent, but
	// not at its children. An element that is listed twice is only in the first
	// place, so its parent is in doubt.
	Upward
	// Related is for a rule that looks at Children too, also through a NonStruct
	// element, which only groups. The other place that lists a child again lacks it. A
	// child that is ListedTwice is no gap: a rule about the order or number of
	// children has to look for that with Element.ChildrenKnown.
	// Done reports both for the elements that the rule is about, not for what lies
	// deeper: a rule about a whole table has to look for gaps in its part of the
	// tree with Element.ChildrenKnown.
	Related
)

// Start begins a rule about the elements that about selects by their Type, or
// about all elements when it is nil. See OfType and facts.Element.IsHeading.
func Start(ctx context.Context, doc *facts.Document, id string, view View, about func(*facts.Element) bool) (*Check, error) {
	tree, err := doc.Tree(ctx)
	if err != nil {
		return nil, err
	}
	c := &Check{tree: tree, view: view, about: about, result: rule.Result{RuleID: id}}
	for _, e := range tree.Elements {
		if !e.Hidden() && (about == nil || about(e)) {
			c.Elements = append(c.Elements, e)
		}
	}
	return c, nil
}

// OfType selects the elements with one of the standard types.
func OfType(types ...string) func(*facts.Element) bool {
	return func(e *facts.Element) bool { return slices.Contains(types, e.Type) }
}

func (c *Check) Pass() { c.result.Counts.Passed++ }

// Fail adds one reason why a target fails. One with several reasons counts
// once when the calls for it follow each other.
func (c *Check) Fail(target rule.Target, code, message string) {
	e, _ := target.(*facts.Element)
	if e == nil || c.failed != e {
		c.result.Counts.Failed++
	}
	c.failed = e
	c.add(rule.OutcomeFail, target, code, message)
}

func (c *Check) Warn(target rule.Target, code, message string) {
	c.result.Counts.Warned++
	c.add(rule.OutcomeWarn, target, code, message)
}

// Undecided says that something about the target itself is not known. The code
// names what that is. The reasons of package facts are for gaps in the tree.
func (c *Check) Undecided(target rule.Target, code, message string) {
	c.add(rule.OutcomeUndecided, target, code, message)
}

// Ask puts a question about the target to a person. Unless something else is wrong, that
// leaves the rule undecided.
func (c *Check) Ask(target rule.Target, code, message string) {
	c.add(rule.OutcomeReview, target, code, message)
}

func (c *Check) add(outcome rule.Outcome, target rule.Target, code, message string) {
	c.result.Findings = append(c.result.Findings, rule.Finding{Outcome: outcome, Code: code, Message: message, Target: target})
}

// Observed adds the values behind the last finding.
func (c *Check) Observed(values map[string]any) {
	c.result.Findings[len(c.result.Findings)-1].Facts = values
}

// maxDoubts is the most findings that Done adds; it only counts the others. One is
// enough for "undecided", but a damaged file can have a place for each of its
// elements, and every rule would repeat them all. The engine limits the findings of
// the rule itself.
const maxDoubts = 100

// Done returns the result. It adds a finding for everything in the tree that
// leaves the rule undecided, up to maxDoubts. That only sums up: it does not take
// back an answer. A rule whose answer for one element depends on what is known about
// others, such as the heading before it, has to find that out itself. The error is
// that of a stop.
func (c *Check) Done() (rule.Result, error) {
	reported := map[*facts.Element]bool{}
	c.addUnknownTypes(reported)
	c.addDoubles(reported)
	c.addGaps(reported)
	return c.Decided()
}

// Decided returns the result as Done does, but adds nothing. It is for a rule whose
// answer no element that is missing from the tree could change.
func (c *Check) Decided() (rule.Result, error) {
	r := &c.result
	switch {
	case r.Counts.Failed > 0:
		r.Outcome = rule.OutcomeFail
	case r.Counts.Warned > 0:
		r.Outcome = rule.OutcomeWarn
	case len(r.Findings) > 0:
		r.Outcome = rule.OutcomeUndecided
	case r.Counts.Passed > 0:
		r.Outcome = rule.OutcomePass
	default:
		r.Outcome = rule.OutcomeNotApplicable
	}
	return *r, c.tree.Err()
}

// doubt adds an undecided finding about an element, or about the document when it is
// nil. Past the limit it only counts.
func (c *Check) doubt(e *facts.Element, code, message string) {
	if c.doubts == maxDoubts {
		c.result.Drop(rule.OutcomeUndecided, 1)
		return
	}
	c.doubts++
	target := rule.DocumentTarget()
	if e != nil {
		target = e
	}
	c.add(rule.OutcomeUndecided, target, code, message)
}

// addUnknownTypes adds one finding for each type name whose standard type is not
// known, and one for each element without a readable name. It also stands for
// everything below them. A rule about all elements judges the element itself, so
// only what is below matters there.
func (c *Check) addUnknownTypes(reported map[*facts.Element]bool) {
	names := map[string]bool{}
	for _, e := range c.tree.Elements {
		if !e.TypeUnknown() || e.Hidden() || names[e.OriginalType] || c.about == nil && len(e.Children) == 0 {
			continue
		}
		names[e.OriginalType], reported[e] = e.OriginalType != "", true
		c.doubt(e, e.TypeWhy, "The standard type of this element could not be read, so uacheck does not know whether this rule applies to it or to what is in it. The same is true for every other element with this type name.")
	}
}

// addDoubles adds a finding for each element with more than one parent, unless
// the rule looks at each element alone.
func (c *Check) addDoubles(reported map[*facts.Element]bool) {
	if c.view == Alone {
		return
	}
	for _, e := range c.Elements {
		again := e.ListedAgain()
		for p := e.Parent; !again && p != nil && p.Type == "NonStruct"; p = p.Parent {
			again = p.ListedAgain()
		}
		if !again || reported[e] {
			continue
		}
		reported[e] = true
		c.doubt(e, facts.WhySharedKid, "The structure tree lists this element in more than one place, so uacheck does not know where it belongs.")
	}
}

// addGaps adds a finding for each place where the tree may lack an element, and
// for a Related rule also where an element it is about lacks a child that is
// listed elsewhere.
func (c *Check) addGaps(reported map[*facts.Element]bool) {
	for _, gap := range c.tree.Gaps() {
		e := gap.Element
		message := "The structure tree is not completely known here, so there may be elements that uacheck did not check."
		switch {
		case e != nil && (reported[e] || e.Type == "Private" || e.Hidden()):
			continue
		case gap.Loses:
		case gap.Hides && c.view == Related && c.isAbout(e) && !e.HasEveryChild():
			message = "This element lists something that the structure tree lists more than once, so uacheck does not know what it contains."
		default:
			continue
		}
		c.doubt(e, gap.Reason, message)
	}
}

// isAbout reports whether the rule is about the element or, when that only
// groups, about the one around it.
func (c *Check) isAbout(e *facts.Element) bool {
	for e != nil && e.Type == "NonStruct" && c.about != nil && !c.about(e) {
		e = e.Parent
	}
	return e != nil && (c.about == nil || c.about(e))
}

// Text says whether an entry holds text that somebody can read. An empty entry
// and one with nothing but white space or invisible characters count as absent.
// Without any readable character, one that could not be decoded is unknown: the
// decoder gives up on a damaged Unicode string, so there may be text in it.
func Text(entry facts.Entry) facts.State {
	switch {
	case entry.Readable:
		return facts.Present
	case entry.Why != "":
		return facts.Unknown
	}
	return facts.Absent
}

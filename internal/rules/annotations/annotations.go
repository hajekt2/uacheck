// Package annotations checks how annotations and form fields are tagged and described.
package annotations

import (
	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rules"
)

// noElement is for rules about annotations. What is not known of the tree is part of
// what they know about each annotation, so they end with Check.Decided.
func noElement(*facts.Element) bool { return false }

// inElement asks about the element that an annotation is in. Without one, the answer
// is Absent. It is Unknown when not every element that lists the annotation is known,
// when several of them give different answers, and for one that is Hidden or Private or
// may be Private, because its entries are not to be interpreted (ISO 32000-1, Table 333).
func inElement(a *facts.Annot, ask func(*facts.Element) facts.State) facts.State {
	if a.Listed != facts.Present {
		return a.Listed
	}
	var answer facts.State
	for i, e := range a.Elements {
		known := !e.Hidden()
		for e.Type == "NonStruct" && e.Parent != nil { // it only groups
			known = known && !e.ListedAgain()
			e = e.Parent
		}
		state := facts.Unknown
		if known && e.Type != "Private" && !e.TypeUnknown() {
			state = ask(e)
		}
		if i > 0 && state != answer {
			return facts.Unknown
		}
		answer = state
	}
	return answer
}

// unreadable reports an annotation of an unknown subtype, which may be of any.
func unreadable(c *rules.Check, a *facts.Annot) bool {
	if a.Subtype == "" {
		c.Undecided(a, a.Why, "An annotation of this page, or the list of them, could not be read or has no type, so uacheck does not know whether this rule applies.")
	}
	return a.Subtype == ""
}

func perhapsExempt(c *rules.Check, a *facts.Annot) {
	c.Undecided(a, "visibility-unknown", "uacheck could not determine whether this annotation is exempt, because it could not read whether it is hidden or outside the page. If it is not, uacheck did not find that it meets the rule.")
}

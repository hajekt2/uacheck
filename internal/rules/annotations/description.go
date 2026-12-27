package annotations

import (
	"context"
	"slices"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// AlternativeDescription implements ISO 14289-1, 7.18.1 and 7.18.2 (Matterhorn
// 28-004 and 28-006): every visible annotation, apart from Link, Popup, Widget,
// PrinterMark and TrapNet, needs a non-empty Contents entry, or non-empty
// alternative text (Alt) on its owning structure element, or non-empty
// replacement text (ActualText) on its owning element or an ancestor.
// Annotations of subtypes not defined in ISO 32000-1 are checked under this
// rule as required by 7.18.2. For Movie, Screen, Watermark and 3D annotations,
// missing or empty/whitespace text produces a warning; for all other subtypes,
// missing or empty/whitespace text fails. Link annotations are checked
// separately by LinkContents (7.18.5, Matterhorn 28-012).
func AlternativeDescription(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	list, err := doc.Annotations(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	incomplete, err := doc.PageTreeIncomplete(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	c, err := rules.Start(ctx, doc, "annotation-alternative-description", rules.Alone, noElement)
	if err != nil {
		return rule.Result{}, err
	}
	if incomplete {
		c.Undecided(rule.DocumentTarget(), "page-tree-incomplete", "The document's page tree is incomplete or could not be read, so uacheck could not check annotations on every page.")
	}
	excluded := []string{"Link", "Popup", "Widget", "PrinterMark", "TrapNet"}
	warnOnly := []string{"Movie", "Screen", "Watermark", "3D"}

	var cache descCache

	for _, a := range list {
		if a.Exempt == facts.Present || unreadable(c, a) || slices.Contains(excluded, a.Subtype) {
			continue
		}
		isWarn := slices.Contains(warnOnly, a.Subtype)
		contents := rules.Text(a.Contents)
		if contents == facts.Present {
			c.Pass()
			continue
		}
		treeDesc, hadEmpty := cache.of(a, rules.Text)
		switch {
		case treeDesc == facts.Present:
			c.Pass()
		case a.Exempt == facts.Unknown:
			perhapsExempt(c, a)
		case contents == facts.Unknown:
			c.Undecided(a, "description-unknown", "The Contents entry of this annotation could not be read, and no alternative text (Alt) or replacement text (ActualText) in the structure tree describes it.")
		case treeDesc == facts.Unknown && a.Elements == nil:
			c.Undecided(a, "structure-incomplete", "This annotation has no description (Contents), and no structure element lists it, but a part of the structure tree could not be read.")
		case treeDesc == facts.Unknown:
			c.Undecided(a, "description-unknown", "uacheck could not determine whether alternative text (Alt) or replacement text (ActualText) in the structure tree describes this annotation.")
		case isWarn && (a.Contents.State == facts.Present || hadEmpty):
			c.Warn(a, "description-empty", "The description (Contents) of this annotation, or the alternative text (Alt) or replacement text (ActualText) in the structure tree, is empty.")
		case isWarn:
			c.Warn(a, "description-missing", "This annotation has no description (Contents), and no alternative text (Alt) or replacement text (ActualText) in the structure tree describes it.")
		case a.Contents.State == facts.Present || hadEmpty:
			c.Fail(a, "description-empty", "The description (Contents) of this annotation, or the alternative text (Alt) or replacement text (ActualText) in the structure tree, is empty.")
		default:
			c.Fail(a, "description-missing", "This annotation has no description (Contents), and no alternative text (Alt) or replacement text (ActualText) in the structure tree describes it.")
		}
	}
	return c.Decided()
}

// LinkContents implements ISO 14289-1:2014, 7.18.5 (Matterhorn 28-012): every
// visible Link annotation shall include a non-empty alternate description in
// its Contents key (ISO 32000-1:2008, 14.9.3). Empty or whitespace-only
// Contents fails, and Alt or ActualText on a structure element does not
// satisfy this requirement.
func LinkContents(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	list, err := doc.Annotations(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	incomplete, err := doc.PageTreeIncomplete(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	c, err := rules.Start(ctx, doc, "link-annotation-contents", rules.Alone, noElement)
	if err != nil {
		return rule.Result{}, err
	}
	if incomplete {
		c.Undecided(rule.DocumentTarget(), "page-tree-incomplete", "The document's page tree is incomplete or could not be read, so uacheck could not check link annotations on every page.")
	}
	for _, a := range list {
		if a.Exempt == facts.Present || unreadable(c, a) || a.Subtype != "Link" {
			continue
		}
		switch rules.Text(a.Contents) {
		case facts.Present:
			c.Pass()
		case facts.Unknown:
			if a.Exempt == facts.Unknown {
				perhapsExempt(c, a)
			} else {
				c.Undecided(a, "description-unknown", "The Contents entry of this link annotation could not be read.")
			}
		default:
			switch {
			case a.Exempt == facts.Unknown:
				perhapsExempt(c, a)
			case a.Contents.State == facts.Present:
				c.Fail(a, "description-empty", "The Contents entry of this link annotation is empty.")
			default:
				c.Fail(a, "description-missing", "This link annotation has no description in its Contents entry.")
			}
		}
	}
	return c.Decided()
}

type descAnswer struct {
	state    facts.State
	hadEmpty bool
}

type descCache struct {
	elements map[*facts.Element]descAnswer
}

// of checks whether the owning structure element(s) of a provide Alt or
// ancestor ActualText. Semantics match inElement: Private, Hidden and
// unknown-type elements stay Unknown, NonStruct groups up to its enclosing
// semantic element, and differing answers across multiple elements stay Unknown.
func (dc *descCache) of(a *facts.Annot, textOf func(facts.Entry) facts.State) (facts.State, bool) {
	if a.Listed != facts.Present {
		return a.Listed, false
	}
	var answer facts.State
	hadEmpty := false
	for i, e := range a.Elements {
		res := dc.element(e, textOf)
		if i > 0 && res.state != answer {
			return facts.Unknown, false
		}
		answer = res.state
		hadEmpty = hadEmpty || res.hadEmpty
	}
	return answer, hadEmpty
}

func (dc *descCache) element(e0 *facts.Element, textOf func(facts.Entry) facts.State) descAnswer {
	if dc.elements == nil {
		dc.elements = map[*facts.Element]descAnswer{}
	}
	if cached, ok := dc.elements[e0]; ok {
		return cached
	}
	known := !e0.Hidden()
	owner := e0
	for owner.Type == "NonStruct" && owner.Parent != nil {
		known = known && !owner.ListedAgain()
		owner = owner.Parent
	}
	if !known || owner.Type == "Private" || owner.TypeUnknown() {
		ans := descAnswer{state: facts.Unknown}
		dc.elements[e0] = ans
		return ans
	}
	alt := textOf(owner.Alt)
	if alt == facts.Present {
		ans := descAnswer{state: facts.Present}
		dc.elements[e0] = ans
		return ans
	}
	hadEmpty := owner.Alt.State == facts.Present
	unknown := alt == facts.Unknown
	for p := e0; p != nil; p = p.Parent {
		at := rules.Text(p.ActualText)
		if at == facts.Present {
			ans := descAnswer{state: facts.Present}
			dc.elements[e0] = ans
			return ans
		}
		if p.ActualText.State == facts.Present {
			hadEmpty = true
		}
		if at == facts.Unknown {
			unknown = true
		}
		if p.ListedAgain() {
			unknown = true
			break
		}
	}
	state := facts.Absent
	if unknown {
		state = facts.Unknown
	}
	ans := descAnswer{state: state, hadEmpty: hadEmpty}
	dc.elements[e0] = ans
	return ans
}

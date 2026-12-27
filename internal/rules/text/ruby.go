package text

import (
	"context"
	"slices"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// The rules in this file follow ISO 32000-1, Table 339. ISO 14289-1, 7.2 asks for the
// right tag, and the standard types are those of ISO 32000-1, 14.8.4. A Ruby "shall
// contain one RB element followed by either an RT element or a three-element group
// consisting of RP, RT, and RP". So the base text and the annotation text are required,
// and the punctuation is not: there is none, or one on each side of the RT.
//
// Each mistake has one finding. The rule for Ruby reports a part that is missing and
// whatever is no part. The rules for the parts report one that is in the wrong place.

var ruby = &kind{
	name: "Ruby", isPart: rules.OfType("RB", "RT", "RP"), text: "RT", marks: "RP", judge: judgeRuby,
	outside: mistake{code: "not-in-ruby", message: "This element is part of a ruby, but it is not directly in a Ruby element."},
}

// BaseText, AnnotationText and RubyPunctuation judge where the parts of a Ruby are.
var (
	BaseText        = part("rb-element-placement", "RB", ruby)
	AnnotationText  = part("rt-element-placement", "RT", ruby)
	RubyPunctuation = part("rp-element-placement", "RP", ruby)
)

// judgeRuby reports what no part that uacheck does not know could make right.
func judgeRuby(a *assembly) map[*facts.Element]mistake {
	found := map[*facts.Element]mistake{}
	base := -1 // the place in parts of the RB that counts
	anyBase, text := false, false
	// An RB that is one too many or too late has the finding, so the RP elements are
	// judged as if it were not there.
	var parts []*facts.Element
	slots := []slot{a.slots[0]}
	for i, e := range a.parts {
		switch {
		case e.Type == "RB" && anyBase:
			found[e] = mistake{code: "second-base-text", message: "This Ruby has another RB before this one. It has to have exactly one."}
		case e.Type == "RB" && text:
			found[e] = mistake{code: "base-text-not-first", message: "This RB comes after the RT of its Ruby. The base text has to come first."}
		case e.Type == "RB":
			base = len(parts)
		case e.Type == "RT" && text:
			found[e] = mistake{code: "second-annotation-text", message: "This Ruby has another RT before this one. It has to have exactly one."}
		}
		anyBase, text = anyBase || e.Type == "RB", text || e.Type == "RT"
		next, last := a.slots[i+1], &slots[len(slots)-1]
		if _, wrong := found[e]; wrong && e.Type == "RB" {
			last.unknown, last.other = last.unknown || next.unknown, last.other || next.other
			continue
		}
		parts, slots = append(parts, e), append(slots, next)
	}
	tooMuch := mistake{code: "too-much-punctuation", message: "This Ruby has two other RP before this one. It may have only one on each side of its RT."}
	loose, misplaced := 0, false
	var unpaired []*facts.Element
	for i, e := range parts {
		switch {
		case e.Type != "RP":
		case i < base:
			misplaced = true
			found[e] = mistake{code: "punctuation-before-base-text", message: "This RP comes before the RB of its Ruby. The base text has to come first."}
		case !text:
			// An RT that uacheck does not know can only be between the first two. When there
			// is certainly none, the rule for Ruby reports that.
			loose++
			if loose > 2 {
				found[e] = tooMuch
			} else if loose == 2 && i == len(parts)-1 && !a.lacksRT() && !slots[i].unknown && !slots[i].other {
				found[e] = mistake{code: "punctuation-not-separated", message: "This RP directly follows another one. The RT has to be between them."}
			}
		default:
			after, noOpening := besideText(parts, slots, i, -1)
			before, noClosing := besideText(parts, slots, i, 1)
			if !after && !before {
				misplaced = true
				found[e] = mistake{code: "not-beside-annotation-text", message: "This RP is not directly before or after the RT of its Ruby. The order has to be RB, RP, RT, RP."}
			} else if (noOpening || !after) && (noClosing || !before) {
				unpaired = append(unpaired, e)
			}
		}
	}
	for _, e := range unpaired { // one that is misplaced may be the counterpart
		found[e] = mistake{code: "punctuation-not-paired", covered: misplaced, message: "This RP is only on one side of the RT. A Ruby has either no RP or one directly before and one directly after its RT."}
	}
	// Two RP at most can be right, whatever else is in the Ruby. So of those that have no
	// finding yet, each one after the second gets one.
	sound := 0
	for _, e := range parts {
		if m, wrong := found[e]; e.Type == "RP" && (!wrong || m.covered) {
			if sound++; sound > 2 {
				found[e] = tooMuch
			}
		}
	}
	return found
}

// lacksRB says that no RB stands before the other parts, whatever uacheck does not know.
func (a *assembly) lacksRB() bool { return !a.has("RB") && (a.complete || !a.slots[0].unknown) }

// lacksRT says that no RT stands after the RB, whatever uacheck does not know.
func (a *assembly) lacksRT() bool {
	base := slices.IndexFunc(a.parts, func(e *facts.Element) bool { return e.Type == "RB" })
	return !a.has("RT") && (a.complete || !slices.ContainsFunc(a.slots[base+1:], func(s slot) bool { return s.unknown }))
}

// besideText says whether the RP at i stands next to an RT, in the direction of step, and
// whether there is certainly no RP on the far side of that. Several RT in a row count as
// one: the finding about them is enough.
func besideText(parts []*facts.Element, slots []slot, i, step int) (next, alone bool) {
	alone = true
	j := i + step
	for ; j >= 0 && j < len(parts) && parts[j].Type == "RT"; j += step {
		far := slots[j]
		if step > 0 {
			far = slots[j+1]
		}
		next, alone = true, alone && !far.unknown
	}
	return next, alone && !(j >= 0 && j < len(parts) && parts[j].Type == "RP")
}

// Ruby judges where a Ruby element is, and whether it has what it needs and nothing else.
func Ruby(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "ruby-element-placement", rules.Related, rules.OfType("Ruby"))
	if err != nil {
		return rule.Result{}, err
	}
	around := rules.LayoutsAround()
	for _, e := range c.Elements {
		right, a := suitsParent(c, e, around), readAssembly(e, ruby.isPart)
		wrong := a.wrongKids()
		lacksRB, lacksRT := a.lacksRB(), a.lacksRT()
		// Another element may be one missing part, and then its finding is enough. It cannot
		// be both.
		missing := (lacksRB || lacksRT) && len(wrong) == 0 || (lacksRB && lacksRT) && len(wrong) == 1
		switch {
		case !missing:
		case lacksRB && lacksRT:
			c.Fail(e, "no-base-and-annotation-text", "This Ruby has no RB and no RT. It has to have one of each: the base text and the annotation text.")
		case lacksRB:
			c.Fail(e, "no-base-text", "This Ruby does not begin with an RB, which is the base text that the annotation is about.")
		default:
			c.Fail(e, "no-annotation-text", "This Ruby has no RT after its RB. That is the annotation text.")
		}
		none, err := judgeRubyContent(ctx, c, a, missing)
		if err != nil {
			return rule.Result{}, err
		}
		if right && a.has("RB") && a.has("RT") && none {
			c.Pass()
		}
		for _, kid := range wrong {
			c.Fail(kid, "child-not-allowed", "This element is directly in a Ruby, which may only contain an RB, an RT and one RP on each side of the RT.")
		}
	}
	return c.Done()
}

// judgeRubyContent looks for content that is directly in a Ruby, in none of its parts, and
// says whether there is none. When there is a finding about a missing part, the content may
// be that part, and the finding is enough. Blank content does not count.
func judgeRubyContent(ctx context.Context, c *rules.Check, a *assembly, missing bool) (bool, error) {
	none := true
	for _, holder := range a.holders {
		shown, content, err := ownContent(ctx, holder)
		if err != nil {
			return false, err
		}
		none = none && shown == facts.ShowsNothing
		switch {
		case shown == facts.ShowsNothing, missing && shown != facts.ShowsUnread:
		case shown == facts.ShowsUnread:
			c.Undecided(content, "content-not-read", "There is content directly in a Ruby, in none of its parts, that uacheck could not read, so it does not know whether it has to be in one.")
		case shown == facts.ShowsDrawing:
			c.Undecided(content, "drawing-outside-parts", "There are lines or areas directly in a Ruby, in none of its parts. The standard does not say clearly whether that is allowed.")
		default:
			c.Fail(content, "content-outside-parts", "There is text, an image or an annotation directly in a Ruby. It has to be in the RB, the RT or an RP.")
		}
	}
	return none, nil
}

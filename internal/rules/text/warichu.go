package text

import (
	"context"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// The rules in this file follow ISO 32000-1, Table 339, as those for ruby do. A Warichu
// "may contain a three-element group consisting of WP, WT, and WP". So it needs none of
// them and can hold its text itself, as any inline element (14.8.4.4.1). But a WT is
// "placed between surrounding WP elements", and a WP "surrounds the WT text": the three
// go together, and unlike in a Ruby the punctuation is not optional.
//
// The standard does not say what else may be in a Warichu, beside such a group or in place
// of it. Table 338 says that it "may also contain" WT and WP, which leaves room for more.
// So another element, a second group and content beside a group leave the rules undecided.

var warichu = &kind{
	name: "Warichu", isPart: rules.OfType("WT", "WP"), text: "WT", marks: "WP", judge: judgeWarichu,
	outside: mistake{code: "not-in-warichu", message: "This element is part of a warichu, but it is not directly in a Warichu element."},
}

// WarichuText and WarichuPunctuation judge where the parts of a Warichu are.
var (
	WarichuText        = part("wt-element-placement", "WT", warichu)
	WarichuPunctuation = part("wp-element-placement", "WP", warichu)
)

// judgeWarichu reports what no part that uacheck does not know could make right.
func judgeWarichu(a *assembly) map[*facts.Element]mistake {
	found := map[*facts.Element]mistake{}
	parts, slots := a.parts, a.slots
	is := func(i int, name string) bool { return i >= 0 && i < len(parts) && parts[i].Type == name }
	noText := a.complete && !a.has("WT") // the rule for Warichu reports that
	group := false                       // there is a WT between WP elements
	for i, e := range parts {
		if e.Type == "WP" {
			if !noText && !is(i-1, "WT") && !is(i+1, "WT") && !slots[i].unknown && !slots[i+1].unknown {
				found[e] = mistake{code: "not-beside-warichu-text", message: "This WP is not directly before or after a WT. The order has to be WP, WT, WP."}
			}
			continue
		}
		if is(i-1, "WT") && !slots[i].unknown {
			found[e] = mistake{code: "second-warichu-text", message: "This WT directly follows another one. There has to be exactly one between two WP."}
			continue
		}
		end := i + 1 // of the WT elements in a row, which count as one
		for is(end, "WT") && !slots[end].unknown {
			end++
		}
		opened, closed := is(i-1, "WP"), is(end, "WP")
		switch {
		case !opened && !slots[i].unknown, !closed && !slots[end].unknown:
			found[e] = mistake{code: "not-between-punctuation", message: "This WT does not have a WP directly before and directly after it. The order has to be WP, WT, WP."}
		case slots[i].unknown || slots[end].unknown:
		case group:
			found[e] = mistake{code: "second-group", open: true, message: "This Warichu has another group of WP, WT and WP before this one. The standard names one group and does not say clearly whether more are allowed."}
		default:
			group = true
		}
	}
	return found
}

// Warichu judges where a Warichu element is and what is directly in it.
func Warichu(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "warichu-element-placement", rules.Related, rules.OfType("Warichu"))
	if err != nil {
		return rule.Result{}, err
	}
	around := rules.LayoutsAround()
	for _, e := range c.Elements {
		right, a := suitsParent(c, e, around), readAssembly(e, warichu.isPart)
		// What else is in it may be the text, so the finding about that is enough.
		if a.complete && a.has("WP") && !a.has("WT") {
			c.Fail(e, "no-warichu-text", "This Warichu has WP but no WT, which is the text that they surround.")
			continue
		}
		none, err := judgeWarichuContent(ctx, c, a)
		if err != nil {
			return rule.Result{}, err
		}
		if right && none {
			c.Pass()
		}
		for _, kid := range a.wrongKids() {
			c.Undecided(kid, "child-may-not-suit", "This element is directly in a Warichu. The standard names only WP, WT and WP as elements in it and does not say clearly whether others are allowed.")
		}
	}
	return c.Done()
}

// judgeWarichuContent looks for content that is directly in a Warichu beside its parts,
// and says whether there is none. Without parts, the content is the text of the warichu.
// Blank content does not count.
func judgeWarichuContent(ctx context.Context, c *rules.Check, a *assembly) (bool, error) {
	none := true
	if len(a.parts) == 0 {
		return none, nil
	}
	for _, holder := range a.holders {
		shown, content, err := ownContent(ctx, holder)
		if err != nil {
			return false, err
		}
		none = none && shown == facts.ShowsNothing
		switch shown {
		case facts.ShowsNothing:
		case facts.ShowsUnread:
			c.Undecided(content, "content-not-read", "There is content directly in a Warichu, in none of its parts, that uacheck could not read, so it does not know whether it has to be in one.")
		default:
			c.Undecided(content, "content-outside-parts", "There is text, an image, a drawing or an annotation directly in a Warichu beside its WP and WT. The standard does not say clearly whether that is allowed.")
		}
	}
	return none, nil
}

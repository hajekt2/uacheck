package layout

import (
	"strings"
	"testing"
)

// The parents where the advice on Annot, Form and Link elements decides something that
// the tables for all inline elements do not show.
func TestAnnotationParents(t *testing.T) {
	doc := func(kids ...string) string { return element("Document", kids...) }
	for name, rule := range map[string]ruleFunc{"Annot": Annot, "Form": Form, "Link": Link} {
		child, block := element(name), element(placed(name, "Block"))
		for _, tt := range []struct{ name, kids, want string }{
			{"entry of contents", element("TOC", element("TOCI", child)), "pass"},
			{"label", element("Lbl", child), "pass"},
			{"formula", element("Formula", child), "pass"},
			// Only the exact spelling NonStruct groups. Another one is a type of its own.
			{"another spelling of NonStruct", doc(element("nonstruct", child)), "not_applicable"},
			{"private through NonStruct", element("Private", element("NonStruct", child)), "not_applicable"},
			// A Warichu holds a line of text.
			{"warichu", element("Warichu", child), "pass"},
			{"block in a warichu", element("Warichu", block), "warn block-in-line@/Warichu/" + name},
			// A Link or other element that holds a paragraph stands on its own.
			{"holding a paragraph", element("Sect", element(name, element("P"))), "warn inline-among-blocks@/Sect/" + name},
			{"a block holding a paragraph", element("Sect", element(placed(name, "Block"), element("P"))), "pass"},
			{"each of several", doc(child, element("P", child), element("L", child), block), "fail inline-among-blocks@/Document/" + name +
				" parent-not-suitable@/Document/L/" + name},
		} {
			got := answer(run(t, rule, tt.kids))
			if want := tt.want; got != want {
				t.Errorf("%s %s: got %q, want %q", name, tt.name, got, want)
			}
		}

		// Each warning says what has to move with the element, if it moves.
		for _, kids := range []string{child, element("L", child), doc(child), element("P", block)} {
			result := run(t, rule, kids)
			if len(result.Findings) != 1 || !strings.Contains(result.Findings[0].Message, "OBJR") ||
				!strings.Contains(result.Findings[0].Message, "If you move it, move the whole element") ||
				!strings.Contains(result.Findings[0].Message, "Do not move it alone if that takes text out of a Link or Annot around it") {
				t.Errorf("%s %s: %+v", name, kids, result.Findings)
			}
		}
	}
}

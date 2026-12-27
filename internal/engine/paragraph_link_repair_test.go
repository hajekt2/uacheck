package engine

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// tag is an element of a linked file. Its kids are other tags, "annot" for the reference
// to the link annotation, or else marked content: "text" for the linked words, or words of
// the same line before ("See") or after them ("today").
type tag struct {
	name, more string
	kids       []any
}

// linkFile builds a one-page file with a Document, correct parent links, one line of marked
// text and one link annotation over the linked words.
func linkFile(body tag) []byte {
	const first = 8
	var objects []string
	var annotIn int
	var content strings.Builder
	var textIn []string // the element of each marked content ID
	var add func(e tag, parent int) int
	add = func(e tag, parent int) int {
		self := first + len(objects)
		objects = append(objects, "")
		var kids []string
		for _, kid := range e.kids {
			switch kid := kid.(type) {
			case tag:
				kids = append(kids, fmt.Sprintf("%d 0 R", add(kid, self)))
			case string:
				if kid == "annot" {
					annotIn = self
					kids = append(kids, "<< /Type /OBJR /Obj 6 0 R /Pg 4 0 R >>")
				} else {
					words, x := kid, map[string]int{"See": 10, "text": 40, "today": 130}[kid]
					if kid == "text" {
						words = "Example site"
					}
					fmt.Fprintf(&content, "/P << /MCID %d >> BDC BT /F 12 Tf %d 100 Td (%s) Tj ET EMC ", len(textIn), x, words)
					kids = append(kids, fmt.Sprint(len(textIn)))
					textIn = append(textIn, fmt.Sprintf("%d 0 R", self))
				}
			}
		}
		objects[self-first] = fmt.Sprintf("<< /Type /StructElem /S /%s /P %d 0 R /Pg 4 0 R %s /K [%s] >>",
			e.name, parent, e.more, strings.Join(kids, " "))
		return self
	}
	add(tag{name: "Document", more: "/Lang (en)", kids: []any{body}}, 3)
	return pdftest.Annotated(
		fmt.Sprintf("/K %d 0 R /RoleMap << /Anchor /Link >> /ParentTree << /Nums [0 [%s] 1 %d 0 R] >> /ParentTreeNextKey 2", first, strings.Join(textIn, " "), annotIn),
		[]string{"/StructParents 0 /Tabs /S /Contents 5 0 R /Annots [6 0 R] /Resources << /Font << /F 7 0 R >> >>"},
		append([]string{
			pdftest.Stream("", content.String()),
			"<< /Type /Annot /Subtype /Link /Rect [40 95 120 115] /F 4 /StructParent 1 /Contents (Example site) /A << /S /URI /URI (https://example.org/) >> >>",
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		}, objects...)...)
}

// linkPlaces puts an element where blocks are.
var linkPlaces = map[string]func(tag) tag{
	"Sect": func(kid tag) tag { return tag{name: "Sect", kids: []any{kid}} },
	"LBody": func(kid tag) tag {
		return tag{name: "L", kids: []any{tag{name: "LI", kids: []any{tag{name: "LBody", kids: []any{kid}}}}}}
	},
}

// assertLinkRepaired checks that nothing is said about the place of an element or the
// annotation.
func assertLinkRepaired(t *testing.T, what string, results map[string]rule.Result) {
	t.Helper()
	for _, passes := range []string{
		"p-element-placement", "link-element-placement", "link-annotation-tagged-link", "link-annotation-contents",
		"annotation-text-declares-language", "content-tagged-or-artifact",
	} {
		if r := results[passes]; r.Outcome != rule.OutcomePass {
			t.Errorf("%s: %s says %s %+v", what, passes, r.Outcome, r.Findings)
		}
	}
	for id, r := range results {
		about := strings.Contains(id, "placement") || strings.Contains(id, "annot") ||
			id == "parent-tree-matches-pages" || id == "structure-elements-know-their-parent"
		if about && len(r.Findings) != 0 {
			t.Errorf("%s: %s says %+v", what, id, r.Findings)
		}
	}
}

// The repairs that the advice on a P in a link names clear it, keep the text and the
// annotation in the link and cause no finding about the place or the annotation.
func TestParagraphInLinkRepairs(t *testing.T) {
	const id = "p-element-placement"
	paragraph := tag{name: "P", kids: []any{"text"}}
	for place, in := range linkPlaces {
		for _, link := range []string{"Link", "Anchor"} {
			for _, broken := range []tag{
				{name: link, kids: []any{paragraph, "annot"}},
				{name: link, kids: []any{tag{name: "NonStruct", kids: []any{paragraph}}, "annot"}},
			} {
				r := runOn(t, linkFile(in(broken)))[id]
				if r.Outcome != rule.OutcomeWarn || len(r.Findings) != 1 || !strings.Contains(r.Findings[0].Message, "together under the Link") {
					t.Errorf("%s %s broken: %s %+v", place, link, r.Outcome, r.Findings)
				}
			}
			for name, repaired := range map[string]tag{
				"in running text": {name: "P", kids: []any{tag{name: link, kids: []any{"text", "annot"}}}},
				"among blocks":    {name: link, more: "/A << /O /Layout /Placement /Block >>", kids: []any{paragraph, "annot"}},
			} {
				assertLinkRepaired(t, place+" "+link+" "+name, runOn(t, linkFile(in(repaired))))
			}
		}
	}
}

// Deeper in a link only the element directly around the P decides, so Block on the link
// changes nothing and Block on the Span moves the warning to the Span. The repair puts
// the Link and its Span in the P.
func TestParagraphDeeperInLinkRepair(t *testing.T) {
	const id, block = "p-element-placement", "/A << /O /Layout /Placement /Block >>"
	paragraph := tag{name: "P", kids: []any{"text"}}
	for place, in := range linkPlaces {
		for _, link := range []string{"Link", "Anchor"} {
			nested := func(linkAttr, spanAttr string, kid tag) map[string]rule.Result {
				span := tag{name: "Span", more: spanAttr, kids: []any{kid}}
				return runOn(t, linkFile(in(tag{name: link, more: linkAttr, kids: []any{span, "annot"}})))
			}
			what := place + " " + link
			warnsAt := func(change string, results map[string]rule.Result, rid, at string) {
				t.Helper()
				r := results[rid]
				if r.Outcome != rule.OutcomeWarn || len(r.Findings) != 1 || !strings.HasSuffix(r.Findings[0].Location.StructPath, at) {
					t.Errorf("%s %s: %s says %s %+v", what, change, rid, r.Outcome, r.Findings)
				}
			}
			for change, results := range map[string]map[string]rule.Result{
				"broken":                   nested("", "", paragraph),
				"through NonStruct":        nested("", "", tag{name: "NonStruct", kids: []any{paragraph}}),
				"with the link as a block": nested(block, "", paragraph),
			} {
				warnsAt(change, results, id, "/P[1]")
				if r := results[id]; len(r.Findings) == 1 && !strings.Contains(r.Findings[0].Message, "P > Link > Span") {
					t.Errorf("%s %s: %q", what, change, r.Findings[0].Message)
				}
			}
			spanBlock := nested("", block, paragraph)
			if r := spanBlock[id]; r.Outcome != rule.OutcomePass {
				t.Errorf("%s with the Span as a block: %s %+v", what, r.Outcome, r.Findings)
			}
			warnsAt("with the Span as a block", spanBlock, "span-element-placement", "/Span[1]")

			span := tag{name: "Span", kids: []any{"text"}}
			linked := tag{name: link, kids: []any{span, "annot"}}
			assertLinkRepaired(t, what+" in running text", runOn(t, linkFile(in(tag{name: "P", kids: []any{linked}}))))
		}
		// Block helps on an inline element that is itself among blocks.
		alone := tag{name: "Span", more: block, kids: []any{tag{name: "P", kids: []any{tag{name: "Link", kids: []any{"text", "annot"}}}}}}
		assertLinkRepaired(t, place+" Span among blocks", runOn(t, linkFile(in(alone))))
	}
}

// lineOf returns the words of the first P, in the order of the structure tree.
func lineOf(t *testing.T, data []byte) string {
	t.Helper()
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := doc.Tree(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(tree.Elements, func(e *facts.Element) bool { return e.Type == "P" })
	location, _, err := tree.Elements[i].Locate(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(location.Text, " ", "")
}

// A link in a paragraph needs no P of its own. A P around the link would nest two, so the
// repair uses the paragraph that is there and leaves the unlinked words outside the link.
func TestParagraphAroundLinkedTextIsReused(t *testing.T) {
	const id = "p-element-placement"
	for place, in := range linkPlaces {
		for _, deeper := range []bool{false, true} {
			linked := func(kid any) tag {
				if deeper {
					kid = tag{name: "Span", kids: []any{kid}}
				}
				return tag{name: "Link", kids: []any{kid, "annot"}}
			}
			line := func(middle tag) []byte {
				return linkFile(in(tag{name: "P", kids: []any{"See", middle, "today"}}))
			}
			for _, tt := range []struct {
				name, at string // where the warning is, if any
				data     []byte
			}{
				{"broken", "/P[1]", line(linked(tag{name: "P", kids: []any{"text"}}))},
				{"with a P around the link", "/P[1]/P[1]", line(tag{name: "P", kids: []any{linked("text")}})},
				{"with the paragraph reused", "", line(linked("text"))},
			} {
				what := fmt.Sprintf("%s, Span %t, %s", place, deeper, tt.name)
				results := runOn(t, tt.data)
				if got := lineOf(t, tt.data); got != "SeeExamplesitetoday" {
					t.Errorf("%s: the line reads %q", what, got)
				}
				if tt.at == "" {
					assertLinkRepaired(t, what, results)
					if r := results[id]; r.Counts.Passed != 1 {
						t.Errorf("%s: %+v", what, r.Counts)
					}
					continue
				}
				r := results[id]
				if r.Outcome != rule.OutcomeWarn || len(r.Findings) != 1 || !strings.HasSuffix(r.Findings[0].Location.StructPath, tt.at) {
					t.Errorf("%s: %s %+v", what, r.Outcome, r.Findings)
				}
				for _, passes := range []string{"link-annotation-tagged-link", "content-tagged-or-artifact"} {
					if r := results[passes]; r.Outcome != rule.OutcomePass {
						t.Errorf("%s: %s says %s %+v", what, passes, r.Outcome, r.Findings)
					}
				}
			}
		}
	}
}

// A link inside another inline element is not the whole line. A P around the link stays in
// that element's line, so the new P has to go around the whole line.
func TestParagraphAroundWholeLine(t *testing.T) {
	const id = "p-element-placement"
	link := func(kid any) tag { return tag{name: "Link", kids: []any{kid, "annot"}} }
	span := func(middle tag) tag { return tag{name: "Span", kids: []any{"See", middle, "today"}} }
	file := func(kid tag) []byte { return linkFile(linkPlaces["Sect"](kid)) }
	warnsAt := func(what string, data []byte, at, says string) {
		t.Helper()
		results := runOn(t, data)
		r := results[id]
		if r.Outcome != rule.OutcomeWarn || len(r.Findings) != 1 || !strings.HasSuffix(r.Findings[0].Location.StructPath, at) ||
			!strings.Contains(r.Findings[0].Message, says) {
			t.Errorf("%s: %s %+v", what, r.Outcome, r.Findings)
		}
		for _, passes := range []string{"link-annotation-tagged-link", "content-tagged-or-artifact"} {
			if r := results[passes]; r.Outcome != rule.OutcomePass {
				t.Errorf("%s: %s says %s %+v", what, passes, r.Outcome, r.Findings)
			}
		}
	}

	warnsAt("broken", file(span(link(tag{name: "P", kids: []any{"text"}}))), "/Span[1]/Link[1]/P[1]",
		"put one P around the whole line, never a P inside a P")
	warnsAt("with a P around the link", file(span(tag{name: "P", kids: []any{link("text")}})), "/Span[1]/P[1]",
		"If its text is part of that line")

	whole := file(tag{name: "P", kids: []any{span(link("text"))}})
	assertLinkRepaired(t, "with a P around the line", runOn(t, whole))
	if got := lineOf(t, whole); got != "SeeExamplesitetoday" {
		t.Errorf("the line reads %q", got)
	}
}

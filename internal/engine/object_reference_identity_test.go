package engine

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// linkedElement is a structure element of a test file. Its kids are those that are not
// elements: marked content identifiers and object references.
type linkedElement struct {
	role    string
	parent  int // the index of its parent in the list, or -1 for the structure tree root
	entries string
	kids    string
}

// linkedElements writes the elements as objects numbered from first. Each names its parent,
// and each parent lists its children in the order of the list.
func linkedElements(first int, tags []linkedElement) []string {
	var objects []string
	for i, e := range tags {
		parent, kids := "3 0 R", e.kids
		if e.parent >= 0 {
			parent = fmt.Sprintf("%d 0 R", first+e.parent)
		}
		for j, child := range tags {
			if child.parent == i {
				kids += fmt.Sprintf(" %d 0 R", first+j)
			}
		}
		objects = append(objects, fmt.Sprintf("<< /Type /StructElem /S /%s /P %s %s /K [%s] >>", e.role, parent, e.entries, kids))
	}
	return objects
}

// ruleAnswer is what a rule says, without the places.
type ruleAnswer struct {
	outcome rule.Outcome
	counts  rule.Counts
}

func passes(n int) ruleAnswer { return ruleAnswer{rule.OutcomePass, rule.Counts{Passed: n}} }
func fails(n int) ruleAnswer  { return ruleAnswer{rule.OutcomeFail, rule.Counts{Failed: n}} }
func warns(n int) ruleAnswer  { return ruleAnswer{rule.OutcomeWarn, rule.Counts{Warned: n}} }

var (
	nothingToCheck = ruleAnswer{outcome: rule.OutcomeNotApplicable}
)

func expectAnswers(t *testing.T, results map[string]rule.Result, want map[string]ruleAnswer) {
	t.Helper()
	for id, w := range want {
		got, ok := results[id]
		if !ok {
			t.Errorf("no rule %s", id)
		} else if got.Outcome != w.outcome || got.Counts != w.counts {
			t.Errorf("%s: got %s %+v, want %s %+v", id, got.Outcome, got.Counts, w.outcome, w.counts)
		}
	}
}

// pageWithFont has one page, object 4, with the content, and F is the font, object 6. The
// other objects follow. The structure tree root is object 3.
func pageWithFont(root, page, content, font string, objects ...string) []byte {
	return pdftest.Serialize(append([]string{
		"<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /StructTreeRoot 3 0 R >>",
		"<< /Type /Pages /Kids [4 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
		"<< /Type /StructTreeRoot " + root + " >>",
		"<< /Type /Page /Parent 2 0 R /Contents 5 0 R /Resources << /Font << /F 6 0 R >> >> " + page + " >>",
		pdftest.Stream("", content),
		font,
	}, objects...))
}

const (
	parentTree  = "parent-tree-matches-pages"
	taggedLink  = "link-annotation-tagged-link"
	linkPlaced  = "link-element-placement"
	textUnicode = "text-maps-to-unicode"

	plainHelvetica = "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>"
)

// An object reference ties an annotation to its element. Whether the way back is right,
// from the annotation through the parent tree, is a question of its own: it must not
// make the link look untagged, and a tagged link must not hide it.
func TestObjectReferenceAndTheWayBack(t *testing.T) {
	const onFirst = "/Pg 4 0 R"
	for _, tt := range []struct {
		name, element, annotation, numbers string
		parentTree                         ruleAnswer
		code                               string
	}{
		{"consistent", onFirst, "/StructParent 0", "0 7 0 R", passes(1), ""},
		{"no StructParent", onFirst, "", "0 7 0 R", warns(1), "objr-missing-struct-parent"},
		{"null StructParent", onFirst, "/StructParent null", "0 7 0 R", warns(1), "objr-missing-struct-parent"},
		{"no entry", onFirst, "/StructParent 0", "1 7 0 R", warns(1), "parent-tree-objr-entry-missing"},
		{"entry of another element", onFirst, "/StructParent 0", "0 6 0 R", warns(1), "parent-tree-objr-mismatch"},
		{"entry of page content", onFirst, "/StructParent 0", "0 [7 0 R]", warns(1), "parent-tree-objr-entry-wrong-type"},
		{"StructParent not an integer", onFirst, "/StructParent 0.5", "0 7 0 R", warns(1), "struct-parent-wrong-type"},
		// The page of the element is not the page that lists the annotation.
		{"on another page", "/Pg 5 0 R", "/StructParent 0", "0 7 0 R", warns(1), "objr-annotation-wrong-page"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			results := runOn(t, pdftest.Annotated("/K 6 0 R /ParentTree << /Nums ["+tt.numbers+"] >>", []string{"/Annots [8 0 R]", ""},
				append(linkedElements(6, []linkedElement{{"P", -1, "", ""}, {"Link", 0, tt.element, "<< /Type /OBJR /Obj 8 0 R >>"}}),
					"<< /Type /Annot /Subtype /Link /Rect [20 20 60 32] /Contents (Timetable) "+tt.annotation+" >>")...))
			expectAnswers(t, results, map[string]ruleAnswer{parentTree: tt.parentTree, taggedLink: passes(1), linkPlaced: passes(1)})
			if tt.code != "" {
				r := results[parentTree]
				if len(r.Findings) != 1 || r.Findings[0].Code != tt.code || r.Findings[0].Location.On != rule.OnElement {
					t.Errorf("%s: want one %s on element, got %+v", parentTree, tt.code, r.Findings)
				}
			}
		})
	}
}

// Every reference and every annotation counts once, also in a long document, and a finding
// that has a place names the annotation that no element lists, not one of its neighbours.
func TestObjectReferencesOfManyLinks(t *testing.T) {
	// The pages are the objects from 4. An element with one Link for each annotation
	// follows, then the annotations, page by page.
	run := func(pages, onPage int, unlisted, withKey func(int) bool) map[string]rule.Result {
		p := 4 + pages
		annotation := func(i int) int { return p + 1 + pages*onPage + i }
		tags := []linkedElement{{"P", -1, "", ""}}
		var annotations, entries []string
		var numbers strings.Builder
		for i := range pages * onPage {
			if i%onPage == 0 {
				entries = append(entries, "/Annots [")
			}
			entries[i/onPage] += fmt.Sprintf("%d 0 R ", annotation(i))
			e := linkedElement{"Link", 0, fmt.Sprintf("/Pg %d 0 R", 4+i/onPage), fmt.Sprintf("<< /Type /OBJR /Obj %d 0 R >>", annotation(i))}
			if unlisted(i) {
				e.kids = ""
			}
			tags = append(tags, e)
			key := ""
			if withKey(i) {
				key = fmt.Sprintf("/StructParent %d", i)
				fmt.Fprintf(&numbers, "%d %d 0 R ", i, p+1+i)
			}
			x, y := 5+35*(i%onPage/10), 5+18*(i%onPage%10)
			annotations = append(annotations, fmt.Sprintf("<< /Type /Annot /Subtype /Link /Rect [%d %d %d %d] /Contents (Stop %d) %s >>", x, y, x+30, y+10, i, key))
		}
		for i := range entries {
			entries[i] += "]"
		}
		return runOn(t, pdftest.Annotated(fmt.Sprintf("/K %d 0 R /ParentTree << /Nums [%s] >>", p, numbers.String()), entries,
			append(linkedElements(p, tags), annotations...)...))
	}
	among := func(list ...int) func(int) bool { return func(i int) bool { return slices.Contains(list, i) } }
	all := func(int) bool { return true }
	mixed := func(passed, failed int) ruleAnswer {
		return ruleAnswer{rule.OutcomeFail, rule.Counts{Passed: passed, Failed: failed}}
	}
	mixedWarn := func(passed, warned int) ruleAnswer {
		return ruleAnswer{rule.OutcomeWarn, rule.Counts{Passed: passed, Warned: warned}}
	}
	for _, tt := range []struct {
		name              string
		pages, onPage     int
		unlisted, withKey func(int) bool
		parentTree, link  ruleAnswer
		places            []string
	}{
		{"all consistent", 2, 4, among(), all, passes(8), passes(8), nil},
		{"some without a key", 2, 4, among(), among(1, 6), mixedWarn(2, 6), passes(8), nil},
		{"two that no element lists", 2, 4, among(2, 5), among(1, 6), mixedWarn(2, 4), mixed(6, 2), []string{"1 17 0 R", "2 20 0 R"}},
		// A key alone does not tag a link, and the parent tree rule starts from the elements.
		{"unlisted ones with a key", 2, 4, among(2, 5), all, passes(6), mixed(6, 2), []string{"1 17 0 R", "2 20 0 R"}},
		// The annotations are the objects 251 to 490, and 451 is the first on the last page.
		{"many, all consistent", 6, 40, among(), all, passes(240), passes(240), nil},
		{"many, none with a key", 6, 40, among(), among(), warns(240), passes(240), nil},
		{"many, only the last without a key", 6, 40, among(), func(i int) bool { return i < 239 }, mixedWarn(239, 1), passes(240), nil},
		// Of the 235 references, 47 have a key: every fifth one, except 0.
		{"many, five that no element lists", 6, 40, among(0, 39, 121, 238, 239), func(i int) bool { return i%5 == 0 }, mixedWarn(47, 188), mixed(235, 5),
			[]string{"1 251 0 R", "1 290 0 R", "4 372 0 R", "6 489 0 R", "6 490 0 R"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			results := run(tt.pages, tt.onPage, tt.unlisted, tt.withKey)
			expectAnswers(t, results, map[string]ruleAnswer{parentTree: tt.parentTree, taggedLink: tt.link, linkPlaced: passes(tt.pages * tt.onPage)})
			if n := tt.parentTree.counts.Warned; n > 0 {
				if r := results[parentTree]; len(r.Findings) != n || r.Findings[0].Code != "objr-missing-struct-parent" {
					t.Errorf("%s: want %d objr-missing-struct-parent findings, got %d", parentTree, n, len(r.Findings))
				}
			}
			var places []string
			for _, f := range results[taggedLink].Findings {
				if f.Code != "annotation-not-in-structure" {
					t.Errorf("got %+v", f)
				}
				places = append(places, fmt.Sprintf("%d %s", f.Location.Page, f.Location.Object))
			}
			if !slices.Equal(places, tt.places) {
				t.Errorf("got %q, want %q", places, tt.places)
			}
		})
	}
}

// An element refers to an annotation that no page lists. The rules that follow the
// reference are undecided, not passed, and the others keep their answers.
func TestReferenceToAnUnlistedAnnotation(t *testing.T) {
	mixedWarn := ruleAnswer{rule.OutcomeWarn, rule.Counts{Passed: 1, Warned: 1}}
	for _, tt := range []struct {
		name, page, key    string
		parentTree, tagged ruleAnswer
		codes              []string
	}{
		{"unlisted", "", "", mixedWarn, nothingToCheck, []string{"objr-annotation-not-on-page", "objr-missing-struct-parent"}},
		{"unlisted, with a key", "", "/StructParent 1", mixedWarn, nothingToCheck, []string{"objr-annotation-not-on-page"}},
		{"another one listed", "/Annots [10 0 R]", "", mixedWarn, fails(1), []string{"objr-annotation-not-on-page", "objr-missing-struct-parent"}},
		{"listed", "/Annots [9 0 R]", "", mixedWarn, passes(1), []string{"objr-missing-struct-parent"}},
		{"listed, with a key", "/Annots [9 0 R]", "/StructParent 1", passes(2), passes(1), nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			const highlight = "<< /Type /Annot /Subtype /Highlight /Rect [20 90 90 110] /QuadPoints [20 110 90 110 20 90 90 90] /Contents (Check this) "
			results := runOn(t, pageWithFont("/K 7 0 R /ParentTree << /Nums [0 [7 0 R] 1 8 0 R] >>", "/StructParents 0 "+tt.page,
				"/P << /MCID 0 >> BDC BT /F 12 Tf 20 95 Td (Harbour) Tj ET EMC\n", plainHelvetica,
				append(linkedElements(7, []linkedElement{{"P", -1, "/Pg 4 0 R", "0"}, {"Annot", 0, "/Pg 4 0 R", "<< /Type /OBJR /Obj 9 0 R >>"}}),
					highlight+tt.key+" >>", highlight+" >>")...))
			expectAnswers(t, results, map[string]ruleAnswer{
				parentTree: tt.parentTree, "annot-element-placement": passes(1), "annotation-tagged-annot": tt.tagged,
				textUnicode: passes(1), "content-tagged-or-artifact": passes(1), taggedLink: nothingToCheck, "structure-elements-well-formed": passes(4),
			})
			var gotCodes []string
			for _, f := range results[parentTree].Findings {
				gotCodes = append(gotCodes, f.Code)
			}
			if !slices.Equal(gotCodes, tt.codes) {
				t.Errorf("%s: codes %q, want %q", parentTree, gotCodes, tt.codes)
			}
		})
	}
}

// The parent tree rule counts what is wrong with it. Elements that name marked content
// which the page does not have leave the text of the page decided.
func TestMarkedContentAndTheParentTree(t *testing.T) {
	// The page has the identifiers 0 to 2. The elements 7 to 9 name 0, 1 and 2 to 4.
	const content = "/P << /MCID 0 >> BDC BT /F 12 Tf 20 150 Td (Low) Tj ET EMC\n" +
		"/P << /MCID 1 >> BDC BT /F 12 Tf 20 120 Td (tide) Tj ET EMC\n" +
		"/P << /MCID 2 >> BDC BT /F 12 Tf 20 90 Td (at 6) Tj%s ET EMC\n"
	const page, whole = "/StructParents 0", "/ParentTree << /Nums [0 [7 0 R 8 0 R 9 0 R 9 0 R 9 0 R]] >>"
	numbers := func(entry string) string { return "/ParentTree << /Nums [0 " + entry + "] >>" }
	mixedWarn := func(passed, warned int) ruleAnswer {
		return ruleAnswer{rule.OutcomeWarn, rule.Counts{Passed: passed, Warned: warned}}
	}
	for _, tt := range []struct {
		name, page, tree string
		want             ruleAnswer
		findings         int
	}{
		{"consistent", page, whole, passes(5), 0},
		{"longer than needed", page, numbers("[7 0 R 8 0 R 9 0 R 9 0 R 9 0 R 9 0 R null]"), passes(5), 0},
		{"null", page, numbers("[7 0 R null 9 0 R 9 0 R 9 0 R]"), mixedWarn(4, 1), 1},
		{"two exchanged", page, numbers("[8 0 R 7 0 R 9 0 R 9 0 R 9 0 R]"), mixedWarn(3, 2), 2},
		{"too short", page, numbers("[7 0 R 8 0 R 9 0 R]"), mixedWarn(3, 2), 2},
		{"too short, two exchanged", page, numbers("[8 0 R 7 0 R 9 0 R]"), mixedWarn(1, 4), 4},
		{"empty", page, numbers("[]"), warns(5), 5},
		{"one element for all", page, numbers("9 0 R"), warns(5), 5},
		{"entry missing", page, "/ParentTree << /Nums [1 [7 0 R]] >>", warns(1), 1},
		{"page without a key", "", whole, warns(1), 1},
		{"no parent tree", page, "", warns(1), 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			run := func(more string) map[string]rule.Result {
				return runOn(t, pageWithFont("/K [7 0 R 8 0 R 9 0 R] "+tt.tree, tt.page, fmt.Sprintf(content, more), plainHelvetica,
					linkedElements(7, []linkedElement{{"P", -1, "/Pg 4 0 R", "0"}, {"P", -1, "/Pg 4 0 R", "1"}, {"P", -1, "/Pg 4 0 R", "2 3 4"}})...))
			}
			results := run("")
			expectAnswers(t, results, map[string]ruleAnswer{parentTree: tt.want, textUnicode: passes(1)})
			if got := len(results[parentTree].Findings); got != tt.findings {
				t.Errorf("%s: got %d findings, want %d", parentTree, got, tt.findings)
			}
			// The pass above is no accident: a code that has no character still fails.
			expectAnswers(t, run(` (\001) Tj`), map[string]ruleAnswer{parentTree: tt.want, textUnicode: fails(1)})
		})
	}
}

// Each placement rule counts its own elements and names no other type. Moving one kind of
// element to a place that suits it changes the answer of its rule only.
func TestPlacementCountsOwnElements(t *testing.T) {
	const block = "/A << /O /Layout /Placement /Block >>"
	tags := func() []linkedElement {
		return []linkedElement{
			{"Document", -1, "", ""},
			{"NonStruct", 0, "", ""}, {"L", 1, "", ""}, {"LI", 2, "", ""},
			{"P", 0, "", ""}, {"Span", 4, "", ""},
			{"Sect", 0, "", ""}, {"Div", 0, "", ""}, {"Link", 4, "", ""},
			// Those from here on, the elements 9 to 17, are in the wrong place.
			{"Span", 2, "", ""}, {"Span", 2, "", ""}, {"Span", 2, "", ""},
			{"Sect", 4, "", ""},
			{"Div", 5, "", ""}, {"Div", 5, "", ""},
			{"Link", 0, "", ""}, {"Link", 0, "", ""}, {"Link", 4, block, ""},
		}
	}
	const span, sect, div = "span-element-placement", "sect-element-placement", "div-element-placement"
	want := func() map[string]ruleAnswer {
		return map[string]ruleAnswer{
			span:       {rule.OutcomeFail, rule.Counts{Passed: 1, Failed: 3}},
			sect:       {rule.OutcomeWarn, rule.Counts{Passed: 1, Warned: 1}},
			div:        {rule.OutcomeWarn, rule.Counts{Passed: 1, Warned: 2}},
			linkPlaced: {rule.OutcomeWarn, rule.Counts{Passed: 1, Warned: 3}},
		}
	}
	for _, tt := range []struct {
		name, id        string
		first, last, to int // the elements that move, and the parent that suits them
		code            string
		items           int
		after           ruleAnswer
	}{
		{"Span in a list", span, 9, 11, 4, "parent-not-suitable", 3, passes(4)},
		{"Sect in a paragraph", sect, 12, 12, 0, "grouping-in-line", 1, passes(2)},
		{"Div in inline text", div, 13, 14, 0, "grouping-in-line", 2, passes(3)},
		{"inline Link outside a paragraph", linkPlaced, 15, 16, 4, "inline-among-blocks", 2, ruleAnswer{rule.OutcomeWarn, rule.Counts{Passed: 3, Warned: 1}}},
		{"block Link in a paragraph", linkPlaced, 17, 17, 0, "block-in-line", 1, ruleAnswer{rule.OutcomeWarn, rule.Counts{Passed: 2, Warned: 2}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			run := func(tags []linkedElement) map[string]rule.Result {
				return runOn(t, pdftest.Annotated("/K 5 0 R", []string{""}, linkedElements(5, tags)...))
			}
			results := run(tags())
			expectAnswers(t, results, want())
			var got, places []string
			for _, f := range results[tt.id].Findings {
				if f.Code == tt.code {
					got = append(got, f.Location.Object)
				}
			}
			for i := range tt.items {
				places = append(places, fmt.Sprintf("%d 0 R", 5+tt.first+i))
			}
			if !slices.Equal(got, places) {
				t.Errorf("%s %s: got %q, want %q", tt.id, tt.code, got, places)
			}

			moved, after := tags(), want()
			for i := tt.first; i <= tt.last; i++ {
				moved[i].parent = tt.to
			}
			after[tt.id] = tt.after
			expectAnswers(t, run(moved), after)
		})
	}
}

// Text in the body of the page that is marked as an artifact gets a warning for each
// piece, and is still marked: the rule for unmarked content does not count it as a mistake.
func TestBodyTextMarkedAsArtifact(t *testing.T) {
	text := func(tag, text string, y int) string {
		return fmt.Sprintf("%s BT /F 12 Tf 20 %d Td (%s) Tj ET EMC\n", tag, y, text)
	}
	const artifact, paragraph = "/Artifact BMC", "/P << /MCID 0 >> BDC"
	for _, tt := range []struct {
		name, content string
		want          ruleAnswer
		marked        int
	}{
		{"in the body", text(artifact, "Ferry", 100), warns(1), 1},
		{"two in the body", text(artifact, "Ferry", 100) + text(artifact, "Tram", 80), warns(2), 2},
		{"at the top", text(artifact, "Ferry", 185), nothingToCheck, 1},
		{"at the bottom", text(artifact, "Ferry", 5), nothingToCheck, 1},
		{"without a letter", text(artifact, "12-40", 100), nothingToCheck, 1},
		{"in a paragraph", text(paragraph, "Ferry", 100), nothingToCheck, 1},
		{"beside a paragraph", text(paragraph, "Ferry", 100) + text(artifact, "Tram", 80), warns(1), 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			results := runOn(t, pageWithFont("/K 7 0 R /ParentTree << /Nums [0 [7 0 R]] >>", "/StructParents 0", tt.content, plainHelvetica,
				linkedElements(7, []linkedElement{{"P", -1, "/Pg 4 0 R", "0"}})...))
			expectAnswers(t, results, map[string]ruleAnswer{"body-text-not-artifact": tt.want, "content-tagged-or-artifact": passes(tt.marked), parentTree: passes(1)})
			if n := tt.want.counts.Warned; n > 0 {
				r := results["body-text-not-artifact"]
				if len(r.Findings) != n {
					t.Fatalf("got %d findings, want %d: %+v", len(r.Findings), n, r.Findings)
				}
				for _, f := range r.Findings {
					if f.Outcome != rule.OutcomeWarn || f.Code != "artifact-body-text" || f.Location.On != rule.OnPage || f.Location.Page != 1 || f.Location.BBox == nil {
						t.Errorf("unexpected finding: %+v", f)
					}
				}
			}
		})
	}
}

const glyphMap = "cidtogidmap-entry-present"

// type2Font is a composite font with a CIDFont of Type 2 that has the entry.
type type2Font struct {
	entry    string
	embedded bool
}

// type2Fonts runs the rules on two pages with the same text. It uses each font under two
// names. The fonts are the objects from 7, named Sample0, Sample1 and so on. After them
// come two embedded ones without the entry that no text uses: one is only in the resources,
// and the other is selected for an empty string.
func type2Fonts(t *testing.T, list []type2Font) map[string]rule.Result {
	t.Helper()
	var names, content strings.Builder
	var fonts []string
	for i, f := range append(slices.Clone(list), type2Font{embedded: true}, type2Font{embedded: true}) {
		fmt.Fprintf(&names, "/F%d %d 0 R /Again%d %d 0 R ", i, 7+i, i, 7+i)
		if i < len(list) {
			fmt.Fprintf(&content, "BT /F%d 12 Tf 20 %d Td <00010002> Tj /Again%d 12 Tf <0003> Tj ET\n", i, 150-20*i, i)
		}
		program := ""
		if f.embedded {
			program = fmt.Sprintf("/FontFile2 %d 0 R", 9+len(list))
		}
		fonts = append(fonts, fmt.Sprintf("<< /Type /Font /Subtype /Type0 /BaseFont /Sample%d /Encoding /Identity-H /DescendantFonts [<< /Type /Font /Subtype /CIDFontType2 /BaseFont /Sample%d "+
			"/CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /FontDescriptor << /Type /FontDescriptor /FontName /Sample%d /Flags 4 %s >> %s >>] >>", i, i, i, program, f.entry))
	}
	fmt.Fprintf(&content, "BT /F%d 12 Tf <> Tj ET\n", len(list)+1)
	page := "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 5 0 R /Resources << /Font << " + names.String() + ">> >> >>"
	return runOn(t, pdftest.Serialize(append(append([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
		page, page,
		pdftest.Stream("", content.String()),
		pdftest.Stream("", "\x00\x00\x00\x01\x00\x02\x00\x03"),
	}, fonts...), pdftest.Stream("", ""))))
}

// expectFonts wants a finding of its own for each font of type2Fonts that has a code in the
// list, at that font on the first page, with both pages as evidence.
func expectFonts(t *testing.T, r rule.Result, codes []string) {
	t.Helper()
	var got, want []string
	ids := map[string]bool{}
	for _, f := range r.Findings {
		l := f.Location
		got = append(got, fmt.Sprintf("%s %s: %s %d %s %s, pages %v", f.Outcome, f.Code, l.On, l.Page, l.Object, l.Font, f.Facts["pages"]))
		if f.ID == "" || ids[f.ID] || f.IDMayMove {
			t.Errorf("the ID %q is empty, not unique or not stable", f.ID)
		}
		ids[f.ID] = true
	}
	for i, code := range codes {
		if code != "" {
			want = append(want, fmt.Sprintf("%s %s: %s 1 %d 0 R Sample%d, pages [1 2]", rule.OutcomeFail, code, rule.OnFont, 7+i, i))
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// The CIDToGIDMap rule counts fonts, not characters, pages or font resources, and only
// those that text uses (ISO 14289-1, 7.21.3.2).
func TestCIDToGIDMapCountsFonts(t *testing.T) {
	const missing, invalid = "cidtogidmap-missing", "cidtogidmap-invalid"
	for _, tt := range []struct {
		name  string
		maps  []string
		want  ruleAnswer
		codes []string // of each font, empty for one that passes
	}{
		{"none", []string{"", "", ""}, fails(3), []string{missing, missing, missing}},
		{"Identity", []string{"/CIDToGIDMap /Identity", "/CIDToGIDMap /Identity"}, passes(2), nil},
		{"stream", []string{"/CIDToGIDMap 6 0 R"}, passes(1), nil},
		{"another name", []string{"/CIDToGIDMap /Other"}, fails(1), []string{invalid}},
		{"null", []string{"/CIDToGIDMap null"}, fails(1), []string{missing}},
		{"mixed", []string{"", "/CIDToGIDMap /Identity", "/CIDToGIDMap /Other", ""}, ruleAnswer{rule.OutcomeFail, rule.Counts{Passed: 1, Failed: 3}},
			[]string{missing, "", invalid, missing}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var fonts []type2Font
			for _, entry := range tt.maps {
				fonts = append(fonts, type2Font{entry, true})
			}
			results := type2Fonts(t, fonts)
			expectAnswers(t, results, map[string]ruleAnswer{glyphMap: tt.want})
			expectFonts(t, results[glyphMap], tt.codes)
		})
	}
}

// Only an embedded CIDFont of Type 2 needs the entry (ISO 32000-1, 9.7.4.2). A font that is
// not embedded is neither a pass nor a failure, and hides no other font.
func TestCIDToGIDMapOfFontsThatAreNotEmbedded(t *testing.T) {
	var fonts []type2Font
	for _, entry := range []string{"", "/CIDToGIDMap /Identity", "/CIDToGIDMap 6 0 R", "/CIDToGIDMap /Other", "/CIDToGIDMap null"} {
		fonts = append(fonts, type2Font{entry, false})
		results := type2Fonts(t, fonts[len(fonts)-1:])
		expectAnswers(t, results, map[string]ruleAnswer{glyphMap: nothingToCheck, "fonts-embedded": fails(1)})
		expectFonts(t, results[glyphMap], nil)
	}
	results := type2Fonts(t, append(fonts, type2Font{"", true}, type2Font{"/CIDToGIDMap /Identity", true}))
	expectAnswers(t, results, map[string]ruleAnswer{glyphMap: {rule.OutcomeFail, rule.Counts{Passed: 1, Failed: 1}}})
	expectFonts(t, results[glyphMap], []string{"", "", "", "", "", "cidtogidmap-missing", ""})
}

// ActualText inside marked content is part of the text of that content: only with it does
// the text read as a web address. The parent tree tells which element the address is in.
func TestAddressCompletedByActualText(t *testing.T) {
	// The code of # stands for a joined "ffi" and has no meaning of its own in Unicode.
	const font = "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding /ToUnicode 9 0 R >>"
	const toUnicode = "/CIDInit /ProcSet findresource begin 12 dict begin begincmap /CMapName /Sample def /CMapType 2 def\n" +
		"1 begincodespacerange <00> <FF> endcodespacerange\n2 beginbfrange <20> <22> <0020> <24> <7E> <0024> endbfrange\n" +
		"1 beginbfchar <23> <E0A0> endbfchar endcmap CMapName currentdict /CMap defineresource pop end end\n"
	const linkLike = "link-like-text-tagged-link"
	for _, tt := range []struct {
		name, joined, role, numbers string
		want                        ruleAnswer
	}{
		{"in a Link", "/Span << /ActualText (ffi) >> BDC (#) Tj EMC", "Link", "[8 0 R]", passes(1)},
		{"in a paragraph", "/Span << /ActualText (ffi) >> BDC (#) Tj EMC", "Span", "[8 0 R]", warns(1)},
		{"Alt before ActualText", "/Span << /Alt (ffi) /ActualText (#) >> BDC (#) Tj EMC", "Span", "[8 0 R]", warns(1)},
		{"without ActualText", "/Span BMC (#) Tj EMC", "Span", "[8 0 R]", nothingToCheck},
		{"ActualText that is no address", "/Span << /ActualText ( ) >> BDC (#) Tj EMC", "Span", "[8 0 R]", nothingToCheck},
		{"parent tree names the paragraph", "/Span << /ActualText (ffi) >> BDC (#) Tj EMC", "Link", "[7 0 R]", warns(1)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			content := "/" + tt.role + " << /MCID 0 >> BDC BT /F 12 Tf 20 100 Td (http://o) Tj " + tt.joined + " (ce.test) Tj ET EMC\n"
			results := runOn(t, pageWithFont("/K 7 0 R /ParentTree << /Nums [0 "+tt.numbers+"] >>", "/StructParents 0", content, font,
				append(linkedElements(7, []linkedElement{{"P", -1, "", ""}, {tt.role, 0, "/Pg 4 0 R", "0"}}), pdftest.Stream("", toUnicode))...))
			expectAnswers(t, results, map[string]ruleAnswer{linkLike: tt.want})
			if tt.want == warns(1) {
				r := results[linkLike]
				if len(r.Findings) != 1 || r.Findings[0].Outcome != rule.OutcomeWarn || r.Findings[0].Code != "untagged-link-text" || r.Findings[0].Location.Page != 1 || r.Findings[0].Location.BBox == nil {
					t.Errorf("unexpected finding: %+v", r.Findings)
				}
			}
		})
	}
}

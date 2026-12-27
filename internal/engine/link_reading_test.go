package engine

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// A page of navigation has links in nested groups, in a table cell, in paragraphs and in
// list items, on two pages. Each badly placed link is named on its own, and one directly
// in a list item is left to the rule for the list item.
func TestLinkPlacementInANavigationPage(t *testing.T) {
	const inGroups, inCells = 12, 4
	tags := []linkedElement{
		{"Document", -1, "", ""}, // 0
		{"Div", 0, "", ""},       // 1
		{"Div", 1, "", ""},       // 2
		{"NonStruct", 2, "", ""}, // 3
		{"P", 2, "", ""},         // 4
		{"L", 3, "", ""},         // 5
		{"LI", 5, "", ""},        // 6
		{"LI", 5, "", ""},        // 7
		{"LI", 5, "", ""},        // 8
		{"Div", 8, "", ""},       // 9
		{"Table", 2, "", ""},     // 10
		{"TR", 10, "", ""},       // 11
		{"TD", 11, "", ""},       // 12
	}
	parents := slices.Concat([]int{4, 4, 6, 7}, slices.Repeat([]int{2}, inGroups/2), slices.Repeat([]int{1}, inGroups/2), slices.Repeat([]int{12}, inCells))
	// Objects 4 and 5 are the pages, 6 and 7 their contents, and the elements follow.
	const first = 8
	firstAnnotation := first + len(tags) + 2*len(parents)
	var contents, annots [2]strings.Builder
	var annotations []string
	for i, parent := range parents {
		page, link := i%2, len(tags)
		annotation := fmt.Sprintf("%d 0 R", firstAnnotation+i)
		tags = append(tags,
			linkedElement{"Link", parent, fmt.Sprintf("/Pg %d 0 R", 4+page), "<< /Type /OBJR /Obj " + annotation + " >>"},
			linkedElement{"NonStruct", link, fmt.Sprintf("/Pg %d 0 R", 4+page), fmt.Sprint(i / 2)})
		y := 280 - 10*i
		fmt.Fprintf(&contents[page], "/NonStruct << /MCID %d >> BDC BT /F 8 Tf 20 %d Td (Stop %d) Tj ET EMC\n", i/2, y, i)
		annots[page].WriteString(annotation + " ")
		annotations = append(annotations, fmt.Sprintf("<< /Type /Annot /Subtype /Link /Rect [20 %d 60 %d] /Contents (Stop %d) >>", y, y+8, i))
	}
	page := func(n int) string {
		return fmt.Sprintf("<< /Type /Page /Parent 2 0 R /Contents %d 0 R /Annots [%s] /Resources << /Font << /F %s >> >> >>", 6+n, annots[n].String(), plainHelvetica)
	}
	results := runOn(t, pdftest.Serialize(slices.Concat([]string{
		"<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /StructTreeRoot 3 0 R /Lang (en) >>",
		"<< /Type /Pages /Kids [4 0 R 5 0 R] /Count 2 /MediaBox [0 0 200 300] >>",
		fmt.Sprintf("<< /Type /StructTreeRoot /K %d 0 R >>", first),
		page(0), page(1),
		pdftest.Stream("", contents[0].String()), pdftest.Stream("", contents[1].String()),
	}, linkedElements(first, tags), annotations)))

	var inItems []string
	for _, f := range results["li-element-placement"].Findings {
		if f.Outcome == rule.OutcomeFail {
			inItems = append(inItems, f.Location.StructPath[strings.LastIndex(f.Location.StructPath, "/LI["):])
		}
	}
	if want := []string{"/LI[1]/Link[1]", "/LI[2]/Link[1]", "/LI[3]/Div[1]"}; !slices.Equal(inItems, want) {
		t.Errorf("the list item rule names %v, want %v", inItems, want)
	}
	result := results[linkPlaced]
	if want := (rule.Counts{Passed: 2 + inCells, Warned: inGroups}); result.Outcome != rule.OutcomeWarn || result.Counts != want || len(result.Findings) != inGroups {
		t.Fatalf("got %s %+v with %d findings, want warn %+v", result.Outcome, result.Counts, len(result.Findings), want)
	}
	ids, paths, pages := map[string]bool{}, map[string]bool{}, map[int]int{}
	for _, f := range result.Findings {
		if f.Code != "inline-among-blocks" {
			t.Errorf("got %+v", f)
		}
		ids[f.ID], paths[f.Location.StructPath] = true, true
		pages[f.Location.Page]++
	}
	if len(ids) != inGroups || len(paths) != inGroups || !maps.Equal(pages, map[int]int{1: inGroups / 2, 2: inGroups / 2}) {
		t.Errorf("%d IDs, %d paths, findings by page %v", len(ids), len(paths), pages)
	}
	if r := results[parentTree]; r.Outcome != rule.OutcomeWarn || len(r.Findings) == 0 {
		t.Errorf("%s: %s %+v", parentTree, r.Outcome, r.Counts)
	}
}

// Three figures have marked content but name no page, and a font has no measurements. The
// rule that needs the page is undecided, and the others keep their answers.
func TestFiguresWithoutAPageLeaveRulesUndecided(t *testing.T) {
	const content = "/P << /MCID 0 >> BDC BT /F 9 Tf 10 180 Td (Tide table) Tj ET EMC\n" +
		"/P << /MCID 1 >> BDC BT /G 9 Tf 10 160 Td (High water) Tj ET EMC\n" +
		"/Figure << /MCID 2 >> BDC 10 100 30 30 re f EMC\n" +
		"/Figure << /MCID 3 >> BDC 50 100 30 30 re f EMC\n" +
		"/Figure << /MCID 4 >> BDC 90 100 30 30 re f EMC\n" +
		"/Artifact BMC 0 10 200 1 re f EMC\n" +
		"BT /F 9 Tf 10 40 Td (Not tagged) Tj ET 10 60 5 5 re f\n"
	results := runOn(t, pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /StructTreeRoot 3 0 R /Lang (en) >>",
		"<< /Type /Pages /Kids [4 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
		"<< /Type /StructTreeRoot /K [6 0 R 9 0 R] /ParentTree << /Nums [0 [7 0 R 8 0 R 10 0 R 11 0 R 12 0 R]] >> >>",
		"<< /Type /Page /Parent 2 0 R /StructParents 0 /Contents 5 0 R /Resources << /Font << /F " + plainHelvetica + " /G << /Type /Font /Subtype /TrueType /BaseFont /Tides >> >> >> >>",
		pdftest.Stream("", content),
		"<< /Type /StructElem /S /Document /P 3 0 R /K [7 0 R 8 0 R] >>",
		"<< /Type /StructElem /S /P /P 6 0 R /Pg 4 0 R /K 0 >>",
		"<< /Type /StructElem /S /P /P 6 0 R /Pg 4 0 R /K 1 >>",
		"<< /Type /StructElem /S /Document /P 3 0 R /K [10 0 R 11 0 R 12 0 R] >>",
		"<< /Type /StructElem /S /Figure /P 9 0 R /K 2 >>",
		"<< /Type /StructElem /S /Figure /P 9 0 R /Alt () /K 3 >>",
		"<< /Type /StructElem /S /Figure /P 9 0 R /K << /Type /MCR /MCID 4 >> >>",
	}))
	expectAnswers(t, results, map[string]ruleAnswer{
		"figure-alternative-text":            fails(3),
		"structure-elements-well-formed":     {rule.OutcomeWarn, rule.Counts{Passed: 9, Warned: 3}},
		parentTree:                           {rule.OutcomeUndecided, rule.Counts{Passed: 2}},
		"document-title-not-path":            nothingToCheck,
		"content-tagged-or-artifact":         {rule.OutcomeFail, rule.Counts{Passed: 3, Failed: 2}},
		"marked-content-sits-legal-position": nothingToCheck,
		"artifact-content-not-tagged":        passes(5),
	})
	codes := map[string]int{}
	for _, id := range []string{"figure-alternative-text", "structure-elements-well-formed", parentTree} {
		for _, f := range results[id].Findings {
			codes[f.Code]++
		}
	}
	if want := map[string]int{"alternative-text-missing": 2, "alternative-text-empty": 1, "mcid-missing-page": 2, "mcr-missing-page": 1, "mcid-page-missing": 3}; !maps.Equal(codes, want) {
		t.Errorf("got %v, want %v", codes, want)
	}
}

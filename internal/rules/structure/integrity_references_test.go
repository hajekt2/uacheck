package structure

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/rule"
)

func warnings(n int, code string) []string { return slices.Repeat([]string{"warn:" + code}, n) }

func expectParentTree(t *testing.T, objects []string, counts rule.Counts, codes []string) rule.Result {
	t.Helper()
	res, _, _ := runAllIntegrity(t, objects)
	if res.Outcome != rule.OutcomeWarn || res.Counts != counts || !slices.Equal(findingCodes(res), codes) {
		t.Fatalf("got %s %+v %v, want warn %+v %v", res.Outcome, res.Counts, findingCodes(res), counts, codes)
	}
	return res
}

// Two pages have 40 links each, and no annotation has a StructParent. Every reference is
// read and named on its own, with its page. The text of the links maps back correctly.
func TestParentTreeManyReferencesWithoutStructParent(t *testing.T) {
	const pages, links = 2, 40
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 3 0 R >>",
		"<< /Type /Pages /Kids [5 0 R 6 0 R] /Count 2 /MediaBox [0 0 200 600] >>",
		"",
		"",
	}
	const firstLink, firstAnnotation = 7, 7 + pages*links
	var kids, nums strings.Builder
	var elements, annotations []string
	for page := range pages {
		var annots, owners strings.Builder
		for i := range links {
			number := page*links + i
			fmt.Fprintf(&annots, "%d 0 R ", firstAnnotation+number)
			fmt.Fprintf(&owners, "%d 0 R ", firstLink+number)
			elements = append(elements, fmt.Sprintf("<< /Type /StructElem /S /Link /P 4 0 R /Pg %d 0 R /K [%d << /Type /OBJR /Obj %d 0 R >>] >>", 5+page, i, firstAnnotation+number))
			annotations = append(annotations, fmt.Sprintf("<< /Type /Annot /Subtype /Link /Rect [20 %d 90 %d] /Contents (Stop %d) >>", 10*i, 10*i+8, number))
		}
		kids.WriteString(owners.String())
		fmt.Fprintf(&nums, "%d [%s] ", page, owners.String())
		objects = append(objects, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /StructParents %d /Annots [%s] >>", page, annots.String()))
	}
	objects[2] = "<< /Type /StructTreeRoot /K 4 0 R /ParentTree << /Nums [" + nums.String() + "] >> >>"
	objects[3] = "<< /Type /StructElem /S /Document /P 3 0 R /K [" + kids.String() + "] >>"
	objects = slices.Concat(objects, elements, annotations)

	res := expectParentTree(t, objects, rule.Counts{Passed: pages * links, Warned: pages * links}, warnings(pages*links, "objr-missing-struct-parent"))
	ids, onPage := map[string]bool{}, map[int]int{}
	for _, f := range res.Findings {
		ids[f.ID] = true
		onPage[f.Location.Page]++
	}
	if len(ids) != pages*links || onPage[1] != links || onPage[2] != links {
		t.Errorf("%d finding IDs, findings by page %v", len(ids), onPage)
	}
}

// The parent tree of a page is out of date: two slots name the element that had the
// content before, and content that was added later has no slot at all.
func TestParentTreeOutOfDate(t *testing.T) {
	expectParentTree(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /StructParents 0 >>",
		"<< /Type /StructTreeRoot /K 5 0 R /ParentTree << /Nums [0 [6 0 R 7 0 R 6 0 R 7 0 R 6 0 R]] >> >>",
		"<< /Type /StructElem /S /Sect /P 4 0 R /K [6 0 R 7 0 R 8 0 R] >>",
		"<< /Type /StructElem /S /P /P 5 0 R /Pg 3 0 R /K [0 2] >>",
		"<< /Type /StructElem /S /P /P 5 0 R /Pg 3 0 R /K 1 >>",
		"<< /Type /StructElem /S /Span /P 5 0 R /Pg 3 0 R /K [3 4 5 6 7 8 9 10 11 12] >>",
	}, rule.Counts{Passed: 3, Warned: 10},
		slices.Concat(warnings(2, "parent-tree-mcid-mismatch"), warnings(8, "parent-tree-mcid-missing")))
}

// An element refers to a highlight that has the right StructParent, but the page lists
// only another annotation. The highlight is read from the reference alone, and the
// reference to the annotation that is listed passes.
func TestParentTreeReferenceToUnlistedHighlight(t *testing.T) {
	document := func(annots string) []string {
		return []string{
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /StructParents 0 /Annots [" + annots + "] >>",
			"<< /Type /StructTreeRoot /K [5 0 R 7 0 R] /ParentTree << /Nums [0 [5 0 R 6 0 R] 1 6 0 R 2 7 0 R] >> >>",
			"<< /Type /StructElem /S /P /P 4 0 R /Pg 3 0 R /K [0 6 0 R] >>",
			"<< /Type /StructElem /S /Annot /P 5 0 R /Pg 3 0 R /K [1 << /Type /OBJR /Obj 8 0 R >>] >>",
			"<< /Type /StructElem /S /Form /P 4 0 R /Pg 3 0 R /K << /Type /OBJR /Obj 9 0 R >> >>",
			"<< /Type /Annot /Subtype /Highlight /Rect [20 100 90 112] /QuadPoints [20 112 90 112 20 100 90 100] /Contents (Check the date) /StructParent 1 >>",
			"<< /Type /Annot /Subtype /Widget /FT /Tx /T (date) /Rect [20 60 90 72] /StructParent 2 >>",
		}
	}
	res := expectParentTree(t, document("9 0 R"), rule.Counts{Passed: 3, Warned: 1}, warnings(1, "objr-annotation-not-on-page"))
	if f := res.Findings[0]; f.Location.StructPath != "/P[1]/Annot[1]" || f.Location.Page != 1 {
		t.Errorf("got %+v", f.Location)
	}
	listed, _, _ := runAllIntegrity(t, document("8 0 R 9 0 R"))
	if listed.Outcome != rule.OutcomePass || listed.Counts != (rule.Counts{Passed: 4}) {
		t.Errorf("listed: got %s %+v %v", listed.Outcome, listed.Counts, findingCodes(listed))
	}
}

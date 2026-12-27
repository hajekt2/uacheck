package structure_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules/structure"
)

// markedPDF is like pdftest.Tagged, but its pages have StructParents. Object 8 is the form Fm.
func markedPDF(root string, contents []string, objects ...string) []byte {
	var kids strings.Builder
	var pages []string
	for i, content := range contents {
		fmt.Fprintf(&kids, "%d 0 R ", 5+2*i)
		pages = append(pages,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /StructParents %d /Contents %d 0 R /Resources << /Font << /F 4 0 R >> /XObject << /Fm 8 0 R >> >> >>", 10*i, 6+2*i),
			pdftest.Stream("", content))
	}
	return pdftest.Serialize(slices.Concat([]string{
		"<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /StructTreeRoot 3 0 R >>",
		fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d /MediaBox [0 0 200 200] >>", kids.String(), len(contents)),
		"<< /Type /StructTreeRoot " + root + " >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
	}, pages, objects))
}

// Content belongs to the structure tree when an element refers to it. The parent tree names an
// element for all of the marked content here.
func TestTextThatNoElementLists(t *testing.T) {
	const (
		shown = "/P << /MCID 0 >> BDC BT /F 12 Tf 20 100 Td (One) Tj ET EMC "
		lost  = "/P << /MCID 1 >> BDC %s EMC"
		text  = "BT /F 12 Tf 20 80 Td (Two) Tj ET"
		// The paragraph is object 7, and object 8 is for the tests.
		root    = "/K 7 0 R /ParentTree << /Nums [0 [7 0 R 7 0 R 7 0 R] 1 [7 0 R]] >>"
		element = "<< /Type /StructElem /S /P /P 3 0 R /Pg 5 0 R /K %s >>"
	)
	form := pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 200 200] /StructParents 1 /Resources << /Font << /F 4 0 R >> >>", "/P << /MCID 0 >> BDC "+text+" EMC")
	for _, tt := range []struct {
		name, content, kids string
		object              string
		want                string
		counts              rule.Counts
	}{
		{"listed", text, "[0 1]", "", "pass", rule.Counts{Passed: 2}},
		{"listed as a reference", text, "[0 << /Type /MCR /Pg 5 0 R /MCID 1 >>]", "", "pass", rule.Counts{Passed: 2}},
		{"not listed", text, "0", "", "fail text-not-in-structure-tree", rule.Counts{Passed: 1, Failed: 1}},
		{"two texts", text + " BT /F 12 Tf 20 60 Td (More) Tj ET", "0", "", "fail text-not-in-structure-tree", rule.Counts{Passed: 1, Failed: 2}},
		{"inside a listed sequence", "EMC /P << /MCID 0 >> BDC /Span << /MCID 2 >> BDC " + text + " EMC", "0", "", "pass", rule.Counts{Passed: 2}},
		{"plain sequence inside", "/Span BMC " + text + " EMC", "0", "", "fail text-not-in-structure-tree", rule.Counts{Passed: 1, Failed: 1}},
		{"an artifact inside", "/Artifact BMC " + text + " EMC", "0", "", "pass", rule.Counts{Passed: 2}},

		// Nothing of it can be seen.
		{"nothing", "", "0", "", "pass", rule.Counts{Passed: 1}},
		{"spaces", "BT /F 12 Tf 20 80 Td (  ) Tj ET", "0", "", "pass", rule.Counts{Passed: 2}},
		{"invisible", "BT 3 Tr /F 12 Tf 20 80 Td (Two) Tj 0 Tr ET", "0", "", "pass", rule.Counts{Passed: 2}},
		{"only a clip", "q BT 7 Tr /F 12 Tf 20 80 Td (Two) Tj ET Q", "0", "", "pass", rule.Counts{Passed: 2}},
		{"off the page", "BT /F 12 Tf 20 -80 Td (Two) Tj ET", "0", "", "pass", rule.Counts{Passed: 2}},

		// Nobody knows.
		{"a drawing", "20 20 40 40 re f", "0", "", "undecided graphics-not-in-structure-tree", rule.Counts{Passed: 2}},
		{"listed for an unknown page", text, "[0 << /S /P /K 1 >>]", "", "undecided page-unknown", rule.Counts{Passed: 2}},
		{"a reference that is too damaged", text, "[0 << /Type /MCR /Pg 5 0 R /MCID (1) >>]", "", "undecided mcid-invalid", rule.Counts{Passed: 2}},
		{"text and a drawing", "20 20 40 40 re f " + text, "0", "", "fail text-not-in-structure-tree", rule.Counts{Passed: 2, Failed: 1}},

		{"form listed by its stream", "EMC /Fm Do /Artifact BMC", "[0 << /Type /MCR /Pg 5 0 R /Stm 8 0 R /MCID 0 >>]", form, "pass", rule.Counts{Passed: 2}},
		{"form listed as a whole", "EMC /Fm Do /Artifact BMC", "[0 << /Type /OBJR /Pg 5 0 R /Obj 8 0 R >>]", form, "pass", rule.Counts{Passed: 2}},
		{"form listed by the page", "EMC /Fm Do /Artifact BMC", "0", form, "pass", rule.Counts{Passed: 2}},
		{"form not listed", "EMC /Fm Do /Artifact BMC", "[1]", form, "fail text-not-in-structure-tree text-not-in-structure-tree", rule.Counts{Failed: 2}},
	} {
		if tt.object == "" {
			tt.object = "null"
		}
		data := markedPDF(root, []string{shown + fmt.Sprintf(lost, tt.content)}, fmt.Sprintf(element, tt.kids), tt.object)
		res := runAndValidate(t, structure.ContentTaggedOrArtifact, data)
		got := []string{string(res.Outcome)}
		for _, f := range res.Findings {
			got = append(got, f.Code)
		}
		if strings.Join(got, " ") != tt.want || res.Counts != tt.counts {
			t.Errorf("%s: got %v %+v, want %s %+v", tt.name, got, res.Counts, tt.want, tt.counts)
		}
	}

	res := runAndValidate(t, structure.ContentTaggedOrArtifact, markedPDF(root, []string{shown + fmt.Sprintf(lost, text)}, fmt.Sprintf(element, "0")))
	if f := res.Findings[0]; f.Location.Page != 1 || !slices.Equal(f.Facts["mcids"].([]int), []int{1}) || strings.Contains(f.Message, "Two") {
		t.Errorf("got %+v", f)
	}
}

// The reason is said once, with the number of later pages.
func TestUnlistedGraphicsOnManyPages(t *testing.T) {
	var pages []string
	var nums, kids strings.Builder
	for i := range 5 {
		pages = append(pages, "/P << /MCID 0 >> BDC BT /F 12 Tf 20 100 Td (One) Tj ET EMC /P << /MCID 1 >> BDC 20 20 40 40 re f EMC")
		fmt.Fprintf(&nums, "%d [15 0 R 15 0 R] ", 10*i)
		fmt.Fprintf(&kids, "<< /Type /MCR /Pg %d 0 R /MCID 0 >> ", 5+2*i)
	}
	data := markedPDF("/K 15 0 R /ParentTree << /Nums ["+nums.String()+"] >>", pages, "<< /Type /StructElem /S /P /P 3 0 R /K ["+kids.String()+"] >>")
	res := runAndValidate(t, structure.ContentTaggedOrArtifact, data)
	if len(res.Findings) != 1 || res.Findings[0].Facts["later_pages"] != 4 || !strings.Contains(res.Findings[0].Message, "4 later page") {
		t.Errorf("got %+v", res)
	}
}

package pdf

import (
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

func TestContentOnlyContainingElementSuppliesPage(t *testing.T) {
	for _, child := range []string{"0", "[[0]]", "<< /Type /MCR /MCID 0 >>", "<< /Type /MCR /Stm 8 0 R /MCID 0 >>"} {
		for _, page := range []string{"", "/Pg 3 0 R", "/Pg null", "/Pg 12"} {
			t.Run(child+page, func(t *testing.T) {
				content := "/P /P0 BDC EMC"
				parentKey := 0
				if strings.Contains(child, "/Stm") {
					content, parentKey = "/Fm Do", 1
				}
				o := contentObjects(content)
				o[5] = "<< /Type /StructElem /S /Document /P 5 0 R /Pg 3 0 R /K 9 0 R >>"
				o = append(o, "<< /Type /StructElem /S /P /P 6 0 R "+page+" /K "+child+" >>")
				o[6] = fmt.Sprintf("<< /Nums [%d [9 0 R]] >>", parentKey)
				f := readContent(t, o)
				available := page == "/Pg 3 0 R"
				if contentDiagnostic(f, "structure_context_unavailable") == available || f.Complete != available {
					t.Fatal(f.Diagnostics)
				}
				for _, link := range f.Links {
					if link.Context != nil && (len(link.StructurePaths) > 0) != available {
						t.Fatal("borrowed page beyond the containing element", link)
					}
					if !available && link.Conclusive {
						t.Fatal("unknown structure context made a conclusive join", link)
					}
				}
			})
		}
	}
}

func TestContentMCRNullEntriesUseContainingPage(t *testing.T) {
	o := contentObjects("/P /P0 BDC EMC")
	o[5] = "<< /Type /StructElem /S /P /P 5 0 R /Pg 3 0 R /K << /Type /MCR /Pg null /Stm null /MCID 0 >> >>"
	o[6] = "<< /Nums [0 [6 0 R]] >>"
	f := readContent(t, o)
	if !f.Complete || len(f.Links) != 1 || len(f.Links[0].StructurePaths) != 1 || !f.Links[0].Conclusive {
		t.Fatal("null MCR entries did not use absent-entry rules", f.Diagnostics, f.Links)
	}
}

func TestContentFormLinksRetainPageAndStreamOwnership(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		o := contentObjects("/Fm Do /Fm Do")
		o[1] = strings.Replace(o[1], "/Count 1 /Kids [3 0 R]", "/Count 2 /Kids [3 0 R 9 0 R]", 1)
		o = append(o, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Contents 4 0 R >>")
		// The Form belongs to one stream namespace in ParentTree. Its structure
		// reference names page 9, so page 3's occurrences must not join it.
		pg := ""
		parentPg := "/Pg 9 0 R"
		if explicit {
			pg, parentPg = "/Pg 9 0 R", "/Pg 3 0 R"
		}
		o[5] = "<< /Type /StructElem /S /P /P 5 0 R " + parentPg + " /K << /Type /MCR " + pg + " /Stm 8 0 R /MCID 0 >> >>"
		o[6] = "<< /Nums [1 [6 0 R]] >>"
		f := readContent(t, o)
		matched, mismatched := 0, 0
		for _, link := range f.Links {
			if link.Context == nil {
				continue
			}
			ctx := f.Contexts[*link.Context]
			if ctx.Form == nil {
				continue
			}
			if len(link.ParentTreePaths) != 1 || !link.Conclusive {
				t.Fatal("lost stream ParentTree ownership", link)
			}
			if ctx.Page.Object == 9 {
				matched++
				if len(link.StructurePaths) != 1 {
					t.Fatal("matching page did not join", link)
				}
			} else {
				mismatched++
				if len(link.StructurePaths) != 0 {
					t.Fatal("wrong page joined", link)
				}
			}
		}
		if matched != 2 || mismatched != 2 || !contentDiagnostic(f, "parent_tree_structure_mismatch") || contentDiagnostic(f, "duplicate_mcid") || contentDiagnostic(f, "structure_mcid_unobserved") {
			t.Fatal(matched, mismatched, f.Diagnostics)
		}
	}
}

func TestContentRepeatedPageSegmentIdentity(t *testing.T) {
	for _, contents := range []string{"[4 0 R 4 0 R]", "[4 0 R 9 0 R 4 0 R]"} {
		o := contentObjects("/P /P0 BDC EMC")
		o[2] = strings.Replace(o[2], "/Contents 4 0 R", "/Contents "+contents, 1)
		o[6] = "<< /Nums [0 [6 0 R]] >>"
		o = append(o, pdftest.Stream("", "q Q"))
		f := readContent(t, o)
		if !f.Parsed || f.Complete || !contentDiagnostic(f, "duplicate_mcid") || len(f.Contexts[0].Marked) != 2 {
			t.Fatal(f.Diagnostics)
		}
		first, second := f.Contexts[0].Marked[0].Start, f.Contexts[0].Marked[1].Start
		if first.Stream != second.Stream || first.Offset != second.Offset || first.Segment == second.Segment {
			t.Fatal("lost repeated segment identity", first, second)
		}
	}
}

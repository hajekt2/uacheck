package facts

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

// The texts of the elements need only the pages that have elements, and the geometry all
// pages. What either finds must not depend on the other.
func TestTextsAndGeometryReadTogether(t *testing.T) {
	var pages []pdftest.Page
	var tags []pdftest.Element
	for i := range 70 {
		page := pdftest.Page{Resources: "/Font << /F 8 0 R >>", Content: fmt.Sprintf("BT /F 12 Tf 10 %d Td (artifact) Tj ET", 10+i)}
		if i%7 != 3 && i != 0 {
			page.Content = fmt.Sprintf("/P << /MCID 0 >> BDC BT /F 12 Tf 10 %d Td (page %d) Tj ET EMC", 10+i, i)
			tags = append(tags, pdftest.Element{Role: "P", Page: i, Content: []int{0}})
		}
		pages = append(pages, page)
	}
	data := pdftest.Document(pages, tags, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
	open := func() *Document {
		doc, err := Open(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	together, alone := open(), open()
	together.ExpectContentGeometry()
	tree, err := together.Tree(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	texts, err := tree.passages(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if together.contentGeometry == nil {
		t.Fatal("the geometry was not read along")
	}

	if tree, err = alone.Tree(t.Context()); err != nil {
		t.Fatal(err)
	}
	geometry, err := buildContentGeometry(t.Context(), alone.PDF, tree)
	if err != nil {
		t.Fatal(err)
	}
	// The owner leads to all that its document keeps. OwnerRef names it too.
	owned := 0
	for _, g := range []*ContentGeometry{together.contentGeometry, geometry} {
		for _, page := range g.Pages {
			for _, sequence := range page.Sequences {
				if sequence.Owner != nil {
					owned++
				}
				sequence.Owner = nil
			}
		}
	}
	if owned != 2*len(tags) {
		t.Errorf("%d sequences have an owner, not %d", owned, 2*len(tags))
	}
	if !reflect.DeepEqual(together.contentGeometry.Pages, geometry.Pages) || len(geometry.Pages) != len(pages) {
		t.Error("the geometry differs when the texts are read with it")
	}
	want, err := tree.passages(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if alone.contentGeometry != nil {
		t.Fatal("the geometry was read for nobody")
	}
	for i := range want {
		if !reflect.DeepEqual(texts[i], want[i]) || string(want[i].text) == "" {
			t.Fatalf("content %d is %+v with the geometry and %+v alone", i, texts[i], want[i])
		}
	}
	if len(want) != len(tags) {
		t.Fatalf("%d texts for %d elements", len(want), len(tags))
	}
}

// A read has a limit for the work on all font maps. A kept read of the whole document, which
// ran out of it, must not stand in for the reads of some pages, which do not.
func TestGeometryDoesNotDependOnAnEarlierRead(t *testing.T) {
	const count = 40
	var ranges strings.Builder
	for high := 0; high < 0xD8; high += 0x48 {
		ranges.WriteString("72 beginbfrange\n")
		for h := high; h < high+0x48; h++ {
			fmt.Fprintf(&ranges, "<%02X00> <%02XFF> <%02X00>\n", h, h, h)
		}
		ranges.WriteString("endbfrange\n")
	}
	var pages []pdftest.Page
	var others []string
	for i := range count {
		first := pdftest.FirstDocumentObject + 3*i
		pages = append(pages, pdftest.Page{Resources: fmt.Sprintf("/Font << /F %d 0 R >>", first), Content: "/P << /MCID 0 >> BDC BT /F 12 Tf 10 100 Td <00540065007800740020> Tj ET EMC"})
		others = append(others,
			fmt.Sprintf("<< /Type /Font /Subtype /Type0 /BaseFont /Foo /Encoding /Identity-H /DescendantFonts [%d 0 R] /ToUnicode %d 0 R >>", first+1, first+2),
			"<< /Type /Font /Subtype /CIDFontType2 /BaseFont /Foo /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /DW 500 /FontDescriptor << /Type /FontDescriptor /FontName /Foo /Flags 4 /FontBBox [0 -200 1000 800] /ItalicAngle 0 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 >> >>",
			pdftest.Stream("/Type /CMap /CMapName /Foo", "begincmap /CMapName /Foo def /CMapType 2 def\n1 begincodespacerange <0000> <FFFF> endcodespacerange\n"+ranges.String()+"endcmap\n"))
	}
	data := pdftest.Document(pages, nil, others...)
	read := func(before bool) *ContentGeometry {
		doc, err := Open(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		if before {
			content, err := doc.PDF.ContentSyntaxWithoutTrace(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(content.Fonts.Diagnostics) == 0 {
				t.Fatal("the read of the whole document did not reach the limit")
			}
		}
		g, err := doc.ContentGeometry(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	if alone, after := read(false), read(true); len(alone.Pages) != count || !reflect.DeepEqual(alone.Pages, after.Pages) {
		t.Error("the geometry differs after a read of the whole document")
	}
}

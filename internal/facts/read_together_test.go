package facts

import (
	"fmt"
	"reflect"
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

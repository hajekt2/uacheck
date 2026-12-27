package facts

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/pdftest"
)

// openLinks makes a file with one page, object 3. The name tree starts at object 4
// and object 5 is a link with these entries. The other objects start at 6.
func openLinks(t *testing.T, link string, tree ...string) *Document {
	t.Helper()
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R /Names << /Dests 4 0 R >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 100 100] >>",
		"<< /Type /Page /Parent 2 0 R >>",
		tree[0],
		"<< /Type /Annot /Subtype /Link " + link + " >>",
	}
	doc, err := Open(t.Context(), pdftest.Serialize(append(objects, tree[1:]...)))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func linkAt(t *testing.T, doc *Document) LinkAnnotation {
	t.Helper()
	got, err := doc.LinkAnnotation(t.Context(), pdf.Ref{Object: 5})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestLinkAnnotationValues(t *testing.T) {
	got := linkAt(t, openLinks(t, "/Dest [3 0 R /FitR 1 2.5 -3 null]", "<< >>"))
	if got.Link != Present || got.Destination != nil || got.Why != WhyDestinationInvalid {
		t.Fatalf("%+v", got)
	}
	got = linkAt(t, openLinks(t, "/Dest [3 0 R /FitR 1 2.5 -3 4]", "<< >>"))
	d := got.Destination
	if d == nil || d.Page != 1 || d.Fit != "FitR" || *d.Left != 1 || *d.Bottom != 2.5 || *d.Right != -3 || *d.Top != 4 {
		t.Fatalf("%+v", got)
	}
	got = linkAt(t, openLinks(t, "/Dest [3 0 R /XYZ null 7 0]", "<< >>"))
	if d = got.Destination; d == nil || d.Left != nil || *d.Top != 7 || d.Bottom != nil || d.Right != nil {
		t.Fatalf("%+v", got)
	}
	other, err := openLinks(t, "", "<< >>").LinkAnnotation(t.Context(), pdf.Ref{Object: 3})
	if err != nil || other != (LinkAnnotation{Link: Absent}) {
		t.Fatalf("%+v %v", other, err)
	}
}

// A tree deeper or with longer keys than uacheck reads does not show that a name
// is not there.
func TestNameTreeLimits(t *testing.T) {
	deep := func(levels int) []string {
		var tree []string
		next := 6
		for i := range levels {
			tree = append(tree, fmt.Sprintf("<< /Kids [%d 0 R] >>", next+i))
		}
		// The link sits between the root and the other nodes.
		return append(tree, "<< /Names [(n) [3 0 R /Fit]] >>")
	}
	if got := linkAt(t, openLinks(t, "/Dest (n)", deep(maxDepth)...)); got.Destination == nil {
		t.Fatalf("at the limit: %+v", got)
	}
	if got := linkAt(t, openLinks(t, "/Dest (n)", deep(maxDepth+1)...)); got.Why != WhyDepthLimit {
		t.Fatalf("too deep: %+v", got)
	}

	// Many entries may share one long string.
	long := "(" + strings.Repeat("k", maxDestinationName) + ")"
	entries := strings.Repeat("6 0 R null ", maxDestinationKeys/maxDestinationName+1)
	got := linkAt(t, openLinks(t, "/Dest (n)", "<< /Names ["+entries+"(n) [3 0 R /Fit]] >>", long))
	if got.Destination == nil {
		t.Fatalf("a short key after the limit: %+v", got)
	}
	got = linkAt(t, openLinks(t, "/Dest (m)", "<< /Names ["+entries+"] >>", long))
	if got.Why != WhyDestinationTreeLimit {
		t.Fatalf("key bytes: %+v", got)
	}
	got = linkAt(t, openLinks(t, "/Dest ("+strings.Repeat("k", maxDestinationName+1)+")", "<< >>"))
	if got.Why != WhyLongName {
		t.Fatalf("long name: %+v", got)
	}

	// Kids that share one array are counted each time.
	const nodes = 2_000
	var kids strings.Builder
	tree := []string{"", "[" + strings.Repeat("() null ", 20_000) + "]"}
	for i := range nodes {
		fmt.Fprintf(&kids, "%d 0 R ", 7+i)
		tree = append(tree, "<< /Names 6 0 R >>")
	}
	tree[0] = "<< /Kids [" + kids.String() + "] >>"
	got = linkAt(t, openLinks(t, "/Dest (n)", tree...))
	if got.Why != WhyNodeLimit || got.Destination != nil {
		t.Fatalf("node limit: %+v", got)
	}
}

func TestLinkAnnotationKeepsNothingWhenStopped(t *testing.T) {
	doc := openLinks(t, "/Dest (n)", "<< /Kids [6 0 R] >>", "<< /Names [(n) [3 0 R /Fit]] >>")
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := doc.LinkAnnotation(canceled, pdf.Ref{Object: 5}); !errors.Is(err, context.Canceled) || doc.destinations != nil {
		t.Fatal(err)
	}
	for after := 0; after < 100; after++ {
		doc := openLinks(t, "/Dest (n)", "<< /Kids [6 0 R] >>", "<< /Names [(n) [3 0 R /Fit]] >>")
		_, err := doc.LinkAnnotation(&stopLink{Context: t.Context(), left: after}, pdf.Ref{Object: 5})
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		if got := linkAt(t, doc); got.Destination == nil {
			t.Fatalf("after %d: %+v", after, got)
		}
	}
}

type stopLink struct {
	context.Context
	left int
}

func (c *stopLink) Err() error {
	if c.left--; c.left < 0 {
		return context.Canceled
	}
	return nil
}

// Forms use the same marked content identifiers. A content item names one by its
// stream, or by the owner that the form's StructParents entry gives.
func TestElementBoxSameMCIDInForms(t *testing.T) {
	form := func(entries string) string {
		return pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 5 5] "+entries, "/P << /MCID 0 >> BDC 0 0 5 5 re f EMC")
	}
	element := func(entries string) string {
		return "<< /Type /StructElem /S /Note /P 5 0 R /Pg 3 0 R " + entries + " >>"
	}
	doc := openGeoDoc(t, pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 5 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /XObject << /A 6 0 R /B 7 0 R /C 8 0 R /D 9 0 R >> >> >>",
		pdftest.Stream("", "q 1 0 0 1 10 10 cm /A Do Q q 1 0 0 1 10 100 cm /B Do Q q 1 0 0 1 100 10 cm /C Do Q q 1 0 0 1 100 100 cm /D Do Q"),
		"<< /Type /StructTreeRoot /K [10 0 R 11 0 R 12 0 R 13 0 R] /ParentTree << /Nums [1 [12 0 R] 2 [13 0 R]] >> >>",
		form(""),
		form(""),
		form("/StructParents 1"),
		form("/StructParents 2"),
		element("/K << /Type /MCR /Pg 3 0 R /Stm 6 0 R /MCID 0 >>"),
		element("/K << /Type /MCR /Pg 3 0 R /Stm 7 0 R /MCID 0 >>"),
		element("/K 0"),
		element("/K 0"),
	}))
	geo, err := doc.ContentGeometry(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	tree, err := doc.Tree(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []Rect{{X0: 10, Y0: 10, X1: 15, Y1: 15}, {X0: 10, Y0: 100, X1: 15, Y1: 105}, {X0: 100, Y0: 10, X1: 105, Y1: 15}, {X0: 100, Y0: 100, X1: 105, Y1: 105}} {
		box, why, err := geo.ElementBox(t.Context(), tree.Elements[i], 1)
		if err != nil || why != "" || box == nil || *box != want {
			t.Errorf("element %d: %+v %q %v, want %+v", i, box, why, err, want)
		}
	}
}

// Any number of content items may name the same sequences.
func TestElementBoxRepeatedContent(t *testing.T) {
	const n = 5_000
	doc := openGeoDoc(t, pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 5 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R >>",
		pdftest.Stream("", "/P << /MCID 0 >> BDC 10 10 5 5 re f EMC\n"+strings.Repeat("/P << /MCID 0 >> BDC EMC\n", n)+"/P << /MCID 0 >> BDC 50 60 5 5 re f EMC"),
		"<< /Type /StructTreeRoot /K 6 0 R >>",
		"<< /Type /StructElem /S /Note /P 5 0 R /Pg 3 0 R /K [" + strings.Repeat("0 ", n) + "] >>",
	}))
	geo, err := doc.ContentGeometry(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	tree, err := doc.Tree(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		box, why, err := geo.ElementBox(t.Context(), tree.Elements[0], 1)
		if err != nil || why != "" || box == nil || *box != (Rect{X0: 10, Y0: 10, X1: 55, Y1: 65}) {
			t.Fatalf("%+v %q %v", box, why, err)
		}
	}
}

// What a link has beside a destination in this document.
func TestLinkAnnotationOther(t *testing.T) {
	for _, tt := range []struct {
		link, action, why string
		mayWork           bool
		structure         int // object
		found, chained    bool
	}{
		{link: "/Dest [3 0 R /Fit]", found: true},
		{link: "/A << /S /GoTo /D [3 0 R /Fit] >>", action: "GoTo", found: true},
		{link: "/A << /S /URI >>", action: "URI"},
		{link: "/A << /S /URI >> /Dest [3 0 R /Fit]", action: "URI", found: true},
		{link: "/A << /S 1 >>", why: WhyWrongType},
		{link: "/Dest [0 /Fit]", why: WhyDestinationPage, mayWork: true},
		{link: "/Dest [null /Fit]", why: WhyDestinationPage},
		{link: "/Dest [(a) /Fit]", why: WhyDestinationPage},
		{link: "/Dest [6 0 R /Fit]", why: WhyDestinationPage, structure: 6},
		{link: "/Dest (s)", why: WhyDestinationPage, structure: 6},
		{link: "/A << /S /GoTo /SD [6 0 R /Fit] /D [3 0 R /Fit] >>", action: "GoTo", structure: 6, found: true, mayWork: true},
		{link: "/A << /S /GoTo /SD [6 0 R /Fit] >>", action: "GoTo", why: WhyDestinationMissing, structure: 6, mayWork: true},
		{link: "/A << /S /GoTo /SD (x) /D [3 0 R /Fit] >>", action: "GoTo", found: true, mayWork: true},
		{link: "/A << /S /GoTo /SD [7 /Fit] /D [3 0 R /Fit] >>", action: "GoTo", found: true, mayWork: true},
		{link: "/Dest (sd)", why: WhyDestinationMissing, structure: 6, mayWork: true},
		{link: "/Dest (both)", structure: 6, found: true, mayWork: true},
		{link: "/A << /S /GoTo /D (both) >>", action: "GoTo", structure: 6, found: true, mayWork: true},
		{link: "/Dest (bad)", found: true, mayWork: true},
		{link: "/Dest (null)", why: WhyDestinationMissing},
		{link: "/A << /S /GoTo /D [3 0 R /Fit] /Next << /S /URI >> >>", action: "GoTo", found: true, chained: true},
		{link: "/A << /S /GoTo /D [3 0 R /Fit] /Next 7 >>", action: "GoTo", found: true, chained: true},
		{link: "/A << /S /GoTo /D [3 0 R /Fit] /Next null /Next null >>", action: "GoTo", found: true, chained: true},
		{link: "/A << /S /GoTo /D [3 0 R /Fit] /Next null >>", action: "GoTo", found: true},
	} {
		got := linkAt(t, openLinks(t, tt.link, "<< /Names [(s) [6 0 R /Fit] (sd) << /SD [6 0 R /Fit] >> (both) << /SD [6 0 R /Fit] /D [3 0 R /Fit] >> (bad) << /SD 7 /D [3 0 R /Fit] >> (null) << /SD null >>] >>", "<< /S /H1 >>"))
		structure := 0
		if got.Structure != nil {
			structure = got.Structure.Object
		}
		if got.Link != Present || got.Action != tt.action || got.Why != tt.why || got.MayWork != tt.mayWork || structure != tt.structure || got.Chained != tt.chained || got.Destination != nil != tt.found {
			t.Errorf("%s: %+v", tt.link, got)
		}
	}
}

// Names and strings are looked up in different places (ISO 32000-1, 12.3.2.3).
func TestDestinationMisplaced(t *testing.T) {
	const old = " /Dests << /old [3 0 R /Fit] /bad 7 >>"
	for _, tt := range []struct {
		link, why string
		mayWork   bool
	}{
		{"/Dest /old", "", false}, {"/Dest (n)", "", false},
		{"/Dest (old)", WhyDestinationNotFound, true}, {"/Dest /n", WhyDestinationNotFound, true},
		{"/Dest (bad)", WhyDestinationNotFound, false}, {"/Dest (none)", WhyDestinationNotFound, false}, {"/Dest /none", WhyDestinationNotFound, false},
	} {
		doc, err := Open(t.Context(), pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /Names << /Dests 4 0 R >>" + old + " >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 100 100] >>",
			"<< /Type /Page /Parent 2 0 R >>",
			"<< /Names [(n) [3 0 R /Fit]] >>",
			"<< /Type /Annot /Subtype /Link " + tt.link + " >>",
		}))
		if err != nil {
			t.Fatal(err)
		}
		if got := linkAt(t, doc); got.Why != tt.why || got.MayWork != tt.mayWork || (got.Destination != nil) != (tt.why == "") {
			t.Errorf("%s: %+v", tt.link, got)
		}
	}
}

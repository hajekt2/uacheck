package facts

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
	"unsafe"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// annotations reads those of a file with two pages, objects 4 and 5. The other objects
// are numbered from 6.
func annotations(t *testing.T, root, first, second string, objects ...string) []*Annot {
	t.Helper()
	doc, err := Open(t.Context(), pdftest.Annotated(root, []string{first, second}, objects...))
	if err != nil {
		t.Fatal(err)
	}
	list, err := doc.Annotations(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return list
}

var stateNames = map[State]string{Unknown: "unknown", Absent: "no", Present: "yes"}

func TestAnnotationsOfPages(t *testing.T) {
	const inside, outside = "/Rect [10 10 20 20]", "/Rect [210 10 220 20]"
	link := func(entries string) string { return "<< /Subtype /Link " + entries + " >>" }
	for _, tt := range []struct {
		name, first, second string
		want                string // page, subtype or reason, and exempt
		object              string // object 6
	}{
		{"none", "", "/Annots []", "", ""},
		{"in place and by reference", "/Annots [" + link(inside) + " 6 0 R null 99 0 R]", "/Annots [" + link(inside) + "]", "1 Link no, 1 Text no, 2 Link no", "<< /Subtype /Text >>"},
		{"on two pages", "/Annots [6 0 R 6 0 R]", "/Annots [6 0 R]", "1 Link no", link(inside)},
		{"on two pages, first outside", "/Annots [6 0 R]", "/MediaBox [205 0 300 200] /Annots [6 0 R 6 0 R]", "1 Link yes, 2 Link no", link(outside)},
		{"list that is none", "/Annots 7", "/Annots [" + link(inside) + "]", "1 wrong-type unknown, 2 Link no", ""},
		{"something else in the list", "/Annots [7 " + link(inside) + "]", "", "1 wrong-type unknown, 1 Link no", ""},
		{"no subtype", "/Annots [<< " + inside + " >>]", "", "1 type-missing no", ""},
		{"subtype that is no name", "/Annots [<< /Subtype (Link) " + inside + " >>]", "", "1 wrong-type no", ""},
	} {
		var got []string
		for _, a := range annotations(t, "", tt.first, tt.second, cmp.Or(tt.object, "null")) {
			got = append(got, fmt.Sprint(a.Page, " ", a.Subtype, a.Why, " ", stateNames[a.Exempt]))
		}
		if got := strings.Join(got, ", "); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestExempt(t *testing.T) {
	for _, tt := range []struct {
		page, entries string
		want          State
	}{
		{"", "/Rect [10 10 20 20]", Absent},
		{"", "/Rect [10 10 20 20] /F 4", Absent},
		{"", "/Rect [10 10 20 20] /F 6", Present},
		{"", "/F 2", Present},
		{"", "", Absent},
		{"", "/Rect [190 190 300 300]", Absent},
		{"", "/Rect [200 10 300 20]", Present},
		{"", "/Rect [10 -9 20 0]", Present},
		{"", "/Rect [10 200 20 190]", Absent}, // the corners the other way round
		{"", "/Rect [10 10 20]", Unknown},
		{"", "/Rect [10 10 20 /A]", Unknown},
		{"", "/Rect 9", Unknown},
		{"", "/Rect [10 10 20 20] /F /Hidden", Unknown},
		{"", "/Rect [210 10 220 20] /F /Hidden", Present},
		{"/CropBox [50 50 100 100]", "/Rect [10 10 20 20]", Present},
		{"/CropBox [100 100 50 50]", "/Rect [60 60 70 70]", Absent},
		{"/MediaBox [50 50 100 100]", "/Rect [10 10 20 20]", Present},
		{"/CropBox 9", "/Rect [10 10 20 20]", Unknown},
		{"/CropBox 9", "/Rect [10 10 20 20] /F 2", Present},
		{"/MediaBox [0 0 /A 9]", "/Rect [10 10 20 20]", Unknown},
		// The crop box counts as far as it is inside the media box.
		{"/CropBox [0 0 300 300]", "/Rect [210 10 220 20]", Present},
		{"/CropBox [0 0 300 300]", "/Rect [190 10 220 20]", Absent},
		{"/CropBox [150 0 300 300]", "/Rect [100 10 120 20]", Present},
		// With only one box, it is certain only outside the media box.
		{"/CropBox 9", "/Rect [210 10 220 20]", Present},
		{"/MediaBox 9 /CropBox [50 50 100 100]", "/Rect [10 10 20 20]", Unknown},
		{"/MediaBox 9 /CropBox [50 50 100 100]", "/Rect [60 60 70 70]", Unknown},
		// Nothing is in both boxes, or a box has no area.
		{"/CropBox [300 300 400 400]", "/Rect [10 10 20 20]", Present},
		{"/CropBox [300 300 400 400]", "/Rect [10 10 390 390]", Present},
		{"/CropBox [200 0 400 200]", "/Rect [10 10 390 20]", Present},
		{"/CropBox [0 0 0 0]", "/Rect [10 10 20 20]", Unknown},
		{"/MediaBox [0 0 0 0]", "/Rect [10 10 20 20]", Unknown},
	} {
		list := annotations(t, "", tt.page+" /Annots [<< /Subtype /Link "+tt.entries+" >>]", "")
		if len(list) != 1 || list[0].Exempt != tt.want {
			t.Errorf("page %q, annotation %q: got %+v, want %s", tt.page, tt.entries, list, stateNames[tt.want])
		}
	}
}

func TestListed(t *testing.T) {
	const reference = "<< /Type /OBJR /Pg 4 0 R /Obj 6 0 R >>"
	for _, tt := range []struct{ name, root, want string }{
		{"no element", "/K << /S /Link /K 0 >>", "no"},
		{"one", "/K << /S /P /K << /S /Link /K " + reference + " >> >>", "yes Link"},
		{"one, twice", "/K << /S /Link /K [" + reference + " 0 " + reference + "] >>", "yes Link"},
		{"two", "/K [<< /S /Link /K " + reference + " >> << /S /P /K " + reference + " >>]", "yes Link P"},
		{"another object", "/K << /S /Link /K << /Type /OBJR /Obj 4 0 R >> >>", "no"},
		{"lost element", "/K << /S /P /K << /Type /Lost >> >>", "unknown"},
		{"lost element beside it", "/K [<< /S /Link /K " + reference + " >> << /Type /Lost >>]", "yes Link"},
		{"two objects in a reference", "/K << /S /Link /K << /Type /OBJR /Obj 6 0 R /Obj 4 0 R >> >>", "unknown"},
		{"two objects in a reference, after another gap", "/K << /S /Link /K [<< /Type /MCR >> << /Type /OBJR /Obj 6 0 R /Obj 4 0 R >>] >>", "unknown"},
		{"other damage", "/K << /S /Link /K << /Type /MCR >> >>", "no"},
		{"two pages in an element", "/K << /S /Link /Pg 4 0 R /Pg 5 0 R >>", "no"},
		{"unreadable tree", "/K (x) /K 7", "unknown"},
		{"shared kids", "/K [<< /S /Link /K 7 0 R >> << /S /P /K 7 0 R >>]", "unknown Link"},
		{"shared kids, the other way round", "/K [<< /S /P /K 7 0 R >> << /S /Link /K 7 0 R >>]", "unknown P"},
		{"shared kids in a list", "/K [<< /S /Link /K [0 7 0 R] >> << /S /P /K [7 0 R 0] >>]", "unknown Link"},
		{"shared kids below", "/K [<< /S /Link /K 8 0 R >> << /S /P /K 8 0 R >>]", "unknown Link"},
		{"shared with the root", "/K [7 0 R << /S /Link /K 7 0 R >>]", "unknown"},
		{"the same kids twice", "/K << /S /Link /K [7 0 R 7 0 R] >>", "yes Link"},
		{"not among the shared kids", "/K [<< /S /Link /K [" + reference + " 9 0 R] >> << /S /P /K 9 0 R >>]", "yes Link"},
	} {
		a := annotations(t, tt.root, "/Annots [6 0 R << /Subtype /Link >>]", "",
			"<< /Subtype /Link >>", "["+reference+"]", "[[7 0 R]]", "[0 << /Type /OBJR /Obj 4 0 R >>]")
		got := stateNames[a[0].Listed]
		for _, e := range a[0].Elements {
			got += " " + e.Type
		}
		if got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
		if a[1].Listed != Absent { // nothing can refer to it
			t.Errorf("%s: the annotation without an object is %s", tt.name, stateNames[a[1].Listed])
		}
	}
}

func TestField(t *testing.T) {
	for _, tt := range []struct {
		name, widget string
		want         string   // name and description of the field, and whether it is nameless
		above        []string // from object 7, after the entry of the form
	}{
		{"field and widget in one", "/T (a) /TU (A)", "a yes A", nil},
		{"no description", "/T (a)", "a no ", nil},
		{"widget of a field", "/Parent 7 0 R", "a yes A", []string{"<< /T (a) /TU (A) >>"}},
		{"the description of a widget", "/TU (B) /Parent 7 0 R", "a no ", []string{"<< /T (a) >>"}},
		{"not inherited", "/T (b) /Parent 7 0 R", "b no ", []string{"<< /T (a) /TU (A) >>"}},
		{"two levels without a name", "/Parent 7 0 R", " no , nameless", []string{"<< /Parent 8 0 R >>", "<< /T (a) /TU (A) >>"}},
		{"unreadable name", "/T 7 /TU (B) /Parent 7 0 R", " unknown field-unknown", []string{"<< /T (a) /TU (A) >>"}},
		{"unreadable name, kid of a field", "/T 7", " unknown field-unknown", []string{"/Fields [7 0 R]", "<< /T (a) /Kids [6 0 R] >>"}},
		{"unreadable name at the top", "/T 7", " no ", []string{"/Fields [6 0 R]"}},
		{"unreadable name, not in the form", "/T 7", " unknown field-unknown", nil},
		{"unreadable name of the field", "/Parent 7 0 R", " yes A, nameless", []string{"<< /T 7 /TU (A) /Parent 8 0 R >>", "<< /T (a) >>"}},
		{"unreadable parent", "/Parent 7 0 R", " unknown wrong-type", []string{"9"}},
		{"loop", "/Parent 7 0 R", " no , nameless", []string{"<< /Parent 6 0 R >>"}},
		{"neither name nor parent", "", " unknown field-unknown", nil},
		{"only a description", "/TU (A)", " yes A", nil},
		{"at the top of the form", "", " no ", []string{"/Fields [6 0 R]"}},
		{"below the top of the form", "/Parent 7 0 R", " no ", []string{"/Fields [7 0 R]", "<< /FT /Btn >>"}},
		{"kid of a field", "/TU (B)", "a yes A", []string{"/Fields [7 0 R]", "<< /T (a) /TU (A) /Kids [6 0 R 6 0 R] >>"}},
		{"kid of two fields", "", " unknown field-unknown", []string{"/Fields [7 0 R 8 0 R]", "<< /T (a) /Kids [6 0 R] >>", "<< /T (b) /Kids [6 0 R] >>"}},
		{"kid of a field and at the top", "", " unknown field-unknown", []string{"/Fields [6 0 R 7 0 R]", "<< /T (a) /Kids [6 0 R] >>"}},
		{"loop of kids", "", " no , nameless", []string{"/Fields [9 0 R]", "<< /Kids [6 0 R] >>", "<< /Kids [7 0 R] >>", "<< /Kids [8 0 R] /Parent 7 0 R >>"}},
		{"field without a name", "/TU (C) /Parent 7 0 R", " yes A, nameless", []string{"/Fields [8 0 R]", "<< /TU (A) /Parent 8 0 R /Kids [6 0 R] >>", "<< /T (a) /TU (B) /Kids [7 0 R] >>"}},
		{"field that two others have", "/Parent 7 0 R", " no , nameless", []string{"/Fields [8 0 R 9 0 R]", "<< /Parent 8 0 R /Kids [6 0 R] >>", "<< /T (a) /Kids [7 0 R] >>", "<< /T (b) /Kids [7 0 R] >>"}},
		{"kid of its parent and another field", "/Parent 7 0 R", " unknown field-unknown", []string{"/Fields [7 0 R 8 0 R]", "<< /T (a) /TU (A) /Kids [6 0 R] >>", "<< /T (b) /Kids [6 0 R] >>"}},
		{"kid of another field", "/TU (B) /Parent 7 0 R", " unknown field-unknown", []string{"/Fields [7 0 R 8 0 R]", "<< /T (a) /TU (A) >>", "<< /T (b) /Kids [6 0 R] >>"}},
		{"parent and at the top", "/Parent 7 0 R", " unknown field-unknown", []string{"/Fields [6 0 R 7 0 R]", "<< /T (a) /TU (A) >>"}},
		{"parent that does not list it", "/Parent 7 0 R", "a yes A", []string{"/Fields [7 0 R]", "<< /T (a) /TU (A) >>"}},
		{"named kid of two fields", "/T (c) /TU (C)", "c yes C", []string{"/Fields [7 0 R 8 0 R]", "<< /T (a) /Kids [6 0 R] >>", "<< /T (b) /Kids [6 0 R] >>"}},
		{"not in the form", "", " unknown field-unknown", []string{"/Fields [7 0 R 9 99 0 R]", "<< /T (a) /Kids 9 >>"}},
	} {
		root := ""
		if len(tt.above) > 0 && strings.HasPrefix(tt.above[0], "/Fields") {
			root, tt.above = tt.above[0], tt.above[1:]
		}
		a := annotations(t, root, "/Annots [6 0 R << /Subtype /Link /T (x) >>]", "", append([]string{"<< /Subtype /Widget " + tt.widget + " >>"}, tt.above...)...)
		f := a[0].Field
		got := f.name.Value + " " + stateNames[f.TU.State] + " " + f.TU.Value + f.TU.Why
		if f.Nameless {
			got += ", nameless"
		}
		if got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
		if a[1].Field != nil {
			t.Errorf("%s: a link has a field", tt.name)
		}
	}
	a := annotations(t, "", "/Annots [7 0 R 8 0 R << /Subtype /Widget /T (b) >>]", "", "<< /T (a) >>", "<< /Subtype /Widget /Parent 6 0 R >>", "<< /Subtype /Widget /Parent 6 0 R >>")
	if a[0].Field != a[1].Field || a[1].Field == a[2].Field {
		t.Error("two widgets of one field do not share it, or a third one does")
	}
}

func TestLocateAnnotation(t *testing.T) {
	list := annotations(t, "/K << /S /Form /ID (f) /Alt (x) /K << /Type /OBJR /Obj 6 0 R >> >>",
		"/Annots [6 0 R 7 0 R << /Subtype /Widget /T (b) >> 9]", "/Annots [<< /Subtype /Link /Rect [1 2 3 4] >>]",
		"<< /Subtype /Widget /T (a) /Rect [30 40 10 20] >>", "<< /Subtype /Widget /T (a) >>")
	type place struct {
		rule.Location
		rule.Identity
	}
	want := []place{
		{rule.Location{On: rule.OnAnnotation, Page: 1, StructPath: "/Form[1]", ElementID: "f", Object: "6 0 R", BBox: &[4]float64{10, 20, 30, 40}}, rule.Identity{Type: "Widget", Content: "a", N: 1, MayMove: true}},
		{rule.Location{On: rule.OnAnnotation, Page: 1, Object: "7 0 R"}, rule.Identity{Type: "Widget", Content: "a", N: 2, MayMove: true}},
		{rule.Location{On: rule.OnAnnotation, Page: 1}, rule.Identity{Type: "Widget", Content: "b", N: 1}},
		{rule.Location{On: rule.OnAnnotation, Page: 1}, rule.Identity{Type: "annotation", N: 1, MayMove: true}},
		{rule.Location{On: rule.OnAnnotation, Page: 2, BBox: &[4]float64{1, 2, 3, 4}}, rule.Identity{Type: "Link", N: 1, MayMove: true}},
	}
	for i, a := range list {
		l, id := locate(t, a)
		if got := (place{l, id}); !reflect.DeepEqual(got, want[i]) {
			t.Errorf("annotation %d: got %+v, want %+v", i, got, want[i])
		}
	}
}

// The place of an annotation does not collect the content of its element, because many
// annotations may be in one element with a long content.
func TestLocateAnnotationInLongElement(t *testing.T) {
	allocations := func(n int) float64 {
		list := annotations(t, "/K << /S /Form /Pg 4 0 R /K [<< /Type /OBJR /Obj 6 0 R >>"+strings.Repeat(" 0", n)+"] >>", "/Annots [6 0 R]", "", "<< /Subtype /Widget >>")
		return testing.AllocsPerRun(10, func() { locate(t, list[0]) }) // the first call reads the whole document
	}
	if short, long := allocations(1), allocations(20_000); long > short+2 {
		t.Errorf("a place in a long element takes %v allocations, in a short one %v", long, short)
	}
}

func TestAnnotationsStopped(t *testing.T) {
	doc, err := Open(t.Context(), pdftest.Annotated("", []string{"/Annots [<< /Subtype /Link >>]"}))
	if err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := doc.Tree(t.Context()); err != nil {
		t.Fatal(err)
	}
	if list, err := doc.Annotations(cancelled); !errors.Is(err, context.Canceled) || list != nil {
		t.Errorf("got %v, %v", list, err)
	}
	if list, err := doc.Annotations(t.Context()); err != nil || len(list) != 1 {
		t.Errorf("got %v, %v after a stop", list, err)
	}
	// Cancelled after caching must still return context.Canceled.
	if list, err := doc.Annotations(cancelled); !errors.Is(err, context.Canceled) || list != nil {
		t.Errorf("got %v, %v after cache with cancelled ctx", list, err)
	}
}

func TestAnnotationContentsDuplicateAndInStructureTree(t *testing.T) {
	const outside = "/Rect [210 10 220 20]"
	list := annotations(t, "", "/Annots [6 0 R]", "/MediaBox [205 0 300 200] /Annots [6 0 R]",
		"<< /Subtype /TrapNet "+outside+" /Contents (trap) >>")
	if len(list) != 2 {
		t.Fatalf("got %d entries, want 2", len(list))
	}
	if list[0].Duplicate || !list[1].Duplicate {
		t.Fatalf("Duplicate flags = (%v, %v), want (false, true)", list[0].Duplicate, list[1].Duplicate)
	}
	if list[0].Contents.State != Present || list[0].Contents.Value != "trap" || !list[0].Contents.Readable {
		t.Fatalf("Contents = %+v", list[0].Contents)
	}

	// Duplicate /Contents key and wrong type stay Unknown with explicit Why.
	dup := annotations(t, "", "/Annots [<< /Subtype /Text /Contents (a) /Contents (b) >> << /Subtype /Text /Contents 5 >>]", "")
	if dup[0].Contents.State != Unknown || dup[0].Contents.Why != WhyDuplicateKey {
		t.Fatalf("duplicate Contents = %+v", dup[0].Contents)
	}
	if dup[1].Contents.State != Unknown || dup[1].Contents.Why != WhyWrongType {
		t.Fatalf("wrong-type Contents = %+v", dup[1].Contents)
	}

	// InStructureTree reports Present for Private, shared kids, and root-shared kids.
	const ref = "<< /Type /OBJR /Pg 4 0 R /Obj 6 0 R >>"
	for _, tt := range []struct {
		name, root string
		want       State
	}{
		{"unlisted", "/K << /S /P /K 0 >>", Absent},
		{"in Private", "/K << /S /Private /K " + ref + " >>", Present},
		{"below Private", "/K << /S /Private /K << /S /Annot /K " + ref + " >> >>", Present},
		{"shared kids", "/K [<< /S /P /K 7 0 R >> << /S /Div /K 7 0 R >>]", Present},
		{"shared with root", "/K [7 0 R << /S /P /K 7 0 R >>]", Present},
		{"incomplete tree", "/K << /Type /Lost >>", Unknown},
	} {
		a := annotations(t, tt.root, "/Annots [6 0 R]", "", "<< /Subtype /PrinterMark >>", "["+ref+"]")
		if got := a[0].InStructureTree(); got != tt.want {
			t.Errorf("%s: InStructureTree = %s, want %s", tt.name, stateNames[got], stateNames[tt.want])
		}
	}
}

// Many pages may share one long list of annotations.
func TestSharedAnnotationsAreReadOnce(t *testing.T) {
	const n = 3000
	pages := make([]string, n)
	objects := []string{""}
	var refs strings.Builder
	for i := range n {
		pages[i] = fmt.Sprintf("/Annots %d 0 R", 4+n)
		fmt.Fprintf(&refs, "%d 0 R ", 5+n+i)
		objects = append(objects, "<< /Subtype /Widget /Rect [10 10 20 20] /Parent 1 0 R >>")
	}
	objects[0] = "[" + refs.String() + "]"
	doc, err := Open(t.Context(), pdftest.Annotated("", pages, objects...))
	if err != nil {
		t.Fatal(err)
	}
	list, err := doc.Annotations(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != n+1 || list[n].Why != WhyNodeLimit {
		t.Errorf("got %d annotations, the last %+v", len(list), list[len(list)-1])
	}
}

// A hidden annotation with a large direct Contents string repeated many times
// on one page or across many pages decodes Contents only once.
func TestRepeatedHiddenDirectContentsDecodedOnce(t *testing.T) {
	large := "(" + strings.Repeat("a", 1<<20) + ")"
	hidden := "<< /Subtype /Text /F 2 /Rect [10 10 20 20] /Contents " + large + " >>"

	t.Run("repeated on one page", func(t *testing.T) {
		const repeats = 2000
		annots := "/Annots [" + strings.Repeat("5 0 R ", repeats) + "]"
		doc, err := Open(t.Context(), pdftest.Annotated("", []string{annots}, hidden))
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		list, err := doc.Annotations(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if took := time.Since(start); took > time.Second {
			t.Errorf("repeated hidden annotation on one page took %v, want <1s", took)
		}
		if len(list) != 1 || list[0].Exempt != Present || len(list[0].Again) != repeats-1 || !list[0].Contents.Readable {
			t.Fatalf("got %d entries, first=%+v", len(list), list[0])
		}
	})

	t.Run("shared across many pages", func(t *testing.T) {
		const nPages = 1500
		pages := make([]string, nPages)
		annotObj := fmt.Sprintf("%d 0 R", 4+nPages)
		for i := range nPages {
			pages[i] = "/Annots [" + annotObj + "]"
		}
		doc, err := Open(t.Context(), pdftest.Annotated("", pages, hidden))
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		list, err := doc.Annotations(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if took := time.Since(start); took > time.Second {
			t.Errorf("repeated hidden annotation across %d pages took %v, want <1s", nPages, took)
		}
		if len(list) != 1 || list[0].Exempt != Present || len(list[0].Again) != nPages-1 || !list[0].Contents.Readable {
			t.Fatalf("got %d entries, first=%+v", len(list), list[0])
		}
	})
}

// Direct annotations inside a shared /Annots array referenced by many pages
// decode their direct Contents string only once (both hidden and visible).
func TestSharedAnnotsDirectContentsDecodedOnce(t *testing.T) {
	const nPages = 2500
	const payloadLen = 1 << 20
	large := "(" + strings.Repeat("a", payloadLen) + ")"

	for _, tt := range []struct {
		name  string
		flags int
	}{
		{"hidden direct annotation", 2},
		{"visible direct annotation", 4},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pages := make([]string, nPages)
			sharedRef := fmt.Sprintf("%d 0 R", 4+nPages)
			for i := range nPages {
				pages[i] = "/Annots " + sharedRef
			}
			sharedAnnots := fmt.Sprintf("[<< /Subtype /Text /F %d /Rect [10 10 20 20] /Contents %s >>]", tt.flags, large)
			doc, err := Open(t.Context(), pdftest.Annotated("", pages, sharedAnnots))
			if err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			list, err := doc.Annotations(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if took := time.Since(start); took > 5*time.Second {
				t.Errorf("%s across %d pages took %v, want <5s", tt.name, nPages, took)
			}
			if len(list) != nPages {
				t.Fatalf("got %d annotations, want %d", len(list), nPages)
			}
			wantData := unsafe.StringData(list[0].Contents.Value)
			for i, a := range list {
				if !a.Contents.Readable || len(a.Contents.Value) != payloadLen {
					t.Fatalf("annotation %d: readable=%v len=%d", i, a.Contents.Readable, len(a.Contents.Value))
				}
				if unsafe.StringData(a.Contents.Value) != wantData {
					t.Fatalf("annotation %d decoded Contents separately instead of reusing cached direct string", i)
				}
			}
		})
	}
}

// Many malformed OBJR/MCR entries sharing a large indirect or direct /Obj array
// walk that array only once, and distinct /Obj arrays respect a tree-wide cap.
func TestSharedMalformedObjArrayWalkedOnce(t *testing.T) {
	const (
		nEntries = 10000
		arrLen   = 10000
	)
	pm := "<< /Subtype /PrinterMark /Rect [10 10 20 20] >>"
	largeArr := "[" + strings.Repeat("null ", arrLen-1) + "5 0 R]"

	t.Run("indirect shared Obj array", func(t *testing.T) {
		var kids strings.Builder
		for i := range nEntries {
			if i%2 == 0 {
				kids.WriteString("<< /Type /OBJR /Obj 6 0 R >> ")
			} else {
				kids.WriteString("<< /Type /MCR /Obj 6 0 R >> ")
			}
		}
		root := "/K << /S /P /K [" + kids.String() + "] >>"
		doc, err := Open(t.Context(), pdftest.Annotated(root, []string{"/Annots [5 0 R]"}, pm, largeArr))
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		list, err := doc.Annotations(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if took := time.Since(start); took > 5*time.Second {
			t.Errorf("indirect shared /Obj array took %v, want <5s", took)
		}
		if len(list) != 1 || !list[0].SuspectStructureRef() || list[0].Listed != Absent {
			t.Fatalf("got %d entries, first=%+v", len(list), list[0])
		}
	})

	t.Run("direct Obj array inside indirect OBJR listed many times", func(t *testing.T) {
		root := "/K << /S /P /K [" + strings.Repeat("6 0 R ", nEntries) + "] >>"
		indirectOBJR := "<< /Type /OBJR /Obj " + largeArr + " >>"
		doc, err := Open(t.Context(), pdftest.Annotated(root, []string{"/Annots [5 0 R]"}, pm, indirectOBJR))
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		list, err := doc.Annotations(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if took := time.Since(start); took > 5*time.Second {
			t.Errorf("direct /Obj array inside repeated indirect OBJR took %v, want <5s", took)
		}
		if len(list) != 1 || !list[0].SuspectStructureRef() || list[0].Listed != Absent {
			t.Fatalf("got %d entries, first=%+v", len(list), list[0])
		}
	})

	t.Run("indirect shared Obj array without mark stays false without hitting cap", func(t *testing.T) {
		// 1000 * 1000 = 1,000,000 > maxNodes (500,000), so without memoization
		// this deterministically trips the tree-wide cap and sets SuspectStructureRef.
		const (
			entries = 1000
			width   = 1000
		)
		emptyArr := "[" + strings.Repeat("null ", width) + "]"
		var kids strings.Builder
		for i := range entries {
			if i%2 == 0 {
				kids.WriteString("<< /Type /OBJR /Obj 6 0 R >> ")
			} else {
				kids.WriteString("<< /Type /MCR /Obj 6 0 R >> ")
			}
		}
		root := "/K << /S /P /K [" + kids.String() + "] >>"
		doc, err := Open(t.Context(), pdftest.Annotated(root, []string{"/Annots [5 0 R]"}, pm, emptyArr))
		if err != nil {
			t.Fatal(err)
		}
		list, err := doc.Annotations(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(list) != 1 || list[0].SuspectStructureRef() || list[0].Listed != Absent {
			t.Fatalf("got %d entries, first=%+v (want SuspectStructureRef=false)", len(list), list[0])
		}
	})

	t.Run("direct Obj array inside repeated indirect OBJR without mark stays false without hitting cap", func(t *testing.T) {
		const (
			entries = 1000
			width   = 1000
		)
		emptyArr := "[" + strings.Repeat("null ", width) + "]"
		root := "/K << /S /P /K [" + strings.Repeat("6 0 R ", entries) + "] >>"
		indirectOBJR := "<< /Type /OBJR /Obj " + emptyArr + " >>"
		doc, err := Open(t.Context(), pdftest.Annotated(root, []string{"/Annots [5 0 R]"}, pm, indirectOBJR))
		if err != nil {
			t.Fatal(err)
		}
		list, err := doc.Annotations(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(list) != 1 || list[0].SuspectStructureRef() || list[0].Listed != Absent {
			t.Fatalf("got %d entries, first=%+v (want SuspectStructureRef=false)", len(list), list[0])
		}
	})

	t.Run("unreadable or missing indirect Obj in suspect structure entry sets openSuspectRef", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			kid  string
		}{
			{"OBJR with missing indirect Obj in repaired PDF", "<< /Type /OBJR /Obj 99 0 R >>"},
			{"MCR with missing indirect Obj in repaired PDF", "<< /Type /MCR /Obj 99 0 R >>"},
			{"untyped dict with missing indirect Obj in repaired PDF", "<< /Obj 99 0 R >>"},
			{"OBJR array containing missing indirect Obj in repaired PDF", "<< /Type /OBJR /Obj [99 0 R] >>"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				root := "/K << /S /P /K " + tc.kid + " >>"
				raw := pdftest.Annotated(root, []string{"/Annots [5 0 R]"}, pm)
				// Shifting the header forces xref repair so 99 0 R resolves as
				// WhyMissing with ref=99 0 R rather than provably undefined null.
				damaged := bytes.Replace(raw, []byte("%PDF-1.7\n"), []byte("%PDF-1.7\n%pad\n"), 1)
				doc, err := Open(t.Context(), damaged)
				if err != nil {
					t.Fatal(err)
				}
				list, err := doc.Annotations(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if len(list) != 1 || !list[0].SuspectStructureRef() || list[0].Listed != Absent {
					t.Fatalf("%s: got %d entries, first=%+v (want SuspectStructureRef=true, Listed=Absent)", tc.name, len(list), list[0])
				}
			})
		}

		for _, tc := range []struct {
			name string
			kid  string
		}{
			{"MCR with cyclic Obj ref", "<< /Type /MCR /Obj 6 0 R >>"},
			{"untyped dict with cyclic Obj ref", "<< /Obj 6 0 R >>"},
			{"OBJR array containing cyclic Obj ref", "<< /Type /OBJR /Obj [6 0 R] >>"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				root := "/K << /S /P /K " + tc.kid + " >>"
				doc, err := Open(t.Context(), pdftest.Annotated(root, []string{"/Annots [5 0 R]"}, pm, "6 0 R"))
				if err != nil {
					t.Fatal(err)
				}
				list, err := doc.Annotations(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if len(list) != 1 || !list[0].SuspectStructureRef() || list[0].Listed != Absent {
					t.Fatalf("%s: got %d entries, first=%+v (want SuspectStructureRef=true, Listed=Absent)", tc.name, len(list), list[0])
				}
			})
		}
	})

	t.Run("tree-wide suspect node limit sets openSuspectRef", func(t *testing.T) {
		const (
			groups = 100
			width  = 6000
		)
		chunk := "[" + strings.Repeat("null ", width) + "]"
		objs := make([]string, 1+groups)
		objs[0] = pm
		var kids strings.Builder
		for i := range groups {
			objs[1+i] = chunk
			fmt.Fprintf(&kids, "<< /Type /OBJR /Obj %d 0 R >> ", 6+i)
		}
		root := "/K << /S /P /K [" + kids.String() + "] >>"
		doc, err := Open(t.Context(), pdftest.Annotated(root, []string{"/Annots [5 0 R]"}, objs...))
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		list, err := doc.Annotations(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if took := time.Since(start); took > 5*time.Second {
			t.Errorf("tree-wide suspect cap test took %v, want <5s", took)
		}
		if len(list) != 1 || !list[0].SuspectStructureRef() || list[0].Listed != Absent {
			t.Fatalf("got %d entries, first=%+v", len(list), list[0])
		}
	})
}

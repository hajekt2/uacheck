package facts

import (
	"context"
	"errors"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/pdftest"
)

func pageTabs(t *testing.T, pages []string, objects ...string) *PageTabOrders {
	t.Helper()
	doc, err := Open(t.Context(), pdftest.Annotated("", pages, objects...))
	if err != nil {
		t.Fatal(err)
	}
	got, err := doc.PageTabOrders(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestPageTabOrders(t *testing.T) {
	annot := "<< /Subtype /Text /Rect [10 10 20 20] >>"
	for _, tt := range []struct {
		name         string
		page         string
		objects      []string
		hasAnnots    State
		annotsWhy    string
		tabs         State
		tabsName     string
		tabsOverlong bool
		tabsWhy      string
	}{
		{"no annots", "", nil, Absent, "", Unknown, "", false, ""},
		{"empty annots", "/Annots []", nil, Absent, "", Unknown, "", false, ""},
		{"null annots", "/Annots null", nil, Absent, "", Unknown, "", false, ""},
		{"annots with only null and undefined ref", "/Annots [null 99 0 R]", nil, Absent, "", Unknown, "", false, ""},
		{"no annots ignores bad Tabs", "/Tabs 7", nil, Absent, "", Unknown, "", false, ""},
		{"Tabs S", "/Annots [5 0 R] /Tabs /S", []string{annot}, Present, "", Present, "S", false, ""},
		{"Tabs R", "/Annots [5 0 R] /Tabs /R", []string{annot}, Present, "", Present, "R", false, ""},
		{"Tabs C", "/Annots [5 0 R] /Tabs /C", []string{annot}, Present, "", Present, "C", false, ""},
		{"Tabs A", "/Annots [5 0 R] /Tabs /A", []string{annot}, Present, "", Present, "A", false, ""},
		{"Tabs W", "/Annots [5 0 R] /Tabs /W", []string{annot}, Present, "", Present, "W", false, ""},
		{"Tabs custom name", "/Annots [5 0 R] /Tabs /Custom", []string{annot}, Present, "", Present, "Custom", false, ""},
		{"Tabs absent", "/Annots [5 0 R]", []string{annot}, Present, "", Absent, "", false, ""},
		{"Tabs null", "/Annots [5 0 R] /Tabs null", []string{annot}, Present, "", Absent, "", false, ""},
		{"Tabs undefined ref", "/Annots [5 0 R] /Tabs 99 0 R", []string{annot}, Present, "", Absent, "", false, ""},
		{"Tabs wrong type string", "/Annots [5 0 R] /Tabs (S)", []string{annot}, Present, "", Unknown, "", false, WhyWrongType},
		{"Tabs wrong type integer", "/Annots [5 0 R] /Tabs 1", []string{annot}, Present, "", Unknown, "", false, WhyWrongType},
		{"Tabs duplicate key", "/Annots [5 0 R] /Tabs /S /Tabs /R", []string{annot}, Present, "", Unknown, "", false, WhyDuplicateKey},
		{"Tabs overlong name is Present and overlong", "/Annots [5 0 R] /Tabs /" + strings.Repeat("S", maxName+1), []string{annot}, Present, "", Present, "", true, ""},
		{"Tabs exact maxName", "/Annots [5 0 R] /Tabs /" + strings.Repeat("A", maxName), []string{annot}, Present, "", Present, strings.Repeat("A", maxName), false, ""},
		{"direct annotation dict", "/Annots [" + annot + "] /Tabs /S", nil, Present, "", Present, "S", false, ""},
		{"dict without subtype still counts", "/Annots [<< /Rect [0 0 10 10] >>] /Tabs /S", nil, Present, "", Present, "S", false, ""},
		{"unreadable entry then real dict", "/Annots [7 5 0 R]", []string{annot}, Present, "", Absent, "", false, ""},
		{"only unreadable entry", "/Annots [7] /Tabs /S", nil, Unknown, WhyWrongType, Unknown, "", false, ""},
		{"annots wrong type", "/Annots 7 /Tabs /S", nil, Unknown, WhyWrongType, Unknown, "", false, ""},
		{"annots duplicate key", "/Annots [5 0 R] /Annots [] /Tabs /S", []string{annot}, Unknown, WhyDuplicateKey, Unknown, "", false, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := pageTabs(t, []string{tt.page}, tt.objects...)
			if got.PageTreeIncomplete {
				t.Fatalf("PageTreeIncomplete = true, want false")
			}
			if len(got.Pages) != 1 {
				t.Fatalf("got %d pages, want 1", len(got.Pages))
			}
			p := got.Pages[0]
			if p.Page != 1 || p.HasAnnots != tt.hasAnnots || p.AnnotsWhy != tt.annotsWhy ||
				p.Tabs != tt.tabs || p.TabsName != tt.tabsName || p.TabsOverlong != tt.tabsOverlong || p.TabsWhy != tt.tabsWhy {
				t.Fatalf("got %+v, want HasAnnots=%v(%q) Tabs=%v(%q,overlong=%v,%q)", p, tt.hasAnnots, tt.annotsWhy, tt.tabs, tt.tabsName, tt.tabsOverlong, tt.tabsWhy)
			}
		})
	}
}

func TestPageTabOrdersNotInherited(t *testing.T) {
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 /Tabs /S >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [4 0 R] >>",
		"<< /Subtype /Link /Rect [10 10 20 20] >>",
	})
	doc, err := Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	got, err := doc.PageTabOrders(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got.PageTreeIncomplete || len(got.Pages) != 1 || got.Pages[0].HasAnnots != Present || got.Pages[0].Tabs != Absent {
		t.Fatalf("Tabs must not inherit from Pages: got %+v", got)
	}
}

func TestPageTabOrdersNilAndIncompletePageTree(t *testing.T) {
	var nilDoc *Document
	got, err := nilDoc.PageTabOrders(t.Context())
	if err != nil || !got.PageTreeIncomplete || len(got.Pages) != 0 {
		t.Fatalf("nil doc: got %+v, %v", got, err)
	}
	emptyDoc := &Document{}
	got, err = emptyDoc.PageTabOrders(t.Context())
	if err != nil || !got.PageTreeIncomplete || len(got.Pages) != 0 {
		t.Fatalf("nil PDF doc: got %+v, %v", got, err)
	}

	// Declared Count 2 with only 1 readable page sets PageCountMismatch -> PageTreeIncomplete.
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [4 0 R] /Tabs /S >>",
		"<< /Subtype /Link /Rect [10 10 20 20] >>",
	})
	doc, err := Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	got, err = doc.PageTabOrders(t.Context())
	if err != nil || !got.PageTreeIncomplete || len(got.Pages) != 1 || got.Pages[0].TabsName != "S" {
		t.Fatalf("mismatched page count: got %+v, %v", got, err)
	}

	// Ambiguous page trees: duplicate /Kids, duplicate /Type with /Kids on a page leaf,
	// and duplicate /Count on /Pages must all set PageTreeIncomplete.
	for _, tt := range []struct {
		name    string
		objects []string
	}{
		{
			name: "duplicate Kids on Pages",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Kids [4 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [5 0 R] /Tabs /S >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [6 0 R] >>",
				"<< /Subtype /Link /Rect [10 10 20 20] >>",
				"<< /Subtype /TrapNet /Rect [10 10 20 20] >>",
			},
		},
		{
			name: "duplicate Type on page leaf",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Pages /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Kids [4 0 R] /Annots [5 0 R] /Tabs /S >>",
				"<< /Type /Page /Parent 3 0 R /MediaBox [0 0 200 200] /Annots [6 0 R] >>",
				"<< /Subtype /Link /Rect [10 10 20 20] >>",
				"<< /Subtype /TrapNet /Rect [10 10 20 20] >>",
			},
		},
		{
			name: "duplicate Count on Pages",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 2 /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [4 0 R] /Tabs /S >>",
				"<< /Subtype /Link /Rect [10 10 20 20] >>",
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			doc, err := Open(t.Context(), pdftest.Serialize(tt.objects))
			if err != nil {
				t.Fatal(err)
			}
			inc, err := doc.PageTreeIncomplete(t.Context())
			if err != nil || !inc {
				t.Fatalf("PageTreeIncomplete = %v, %v; want true, nil", inc, err)
			}
			got, err := doc.PageTabOrders(t.Context())
			if err != nil || !got.PageTreeIncomplete {
				t.Fatalf("PageTabOrders = %+v, %v; want PageTreeIncomplete=true", got, err)
			}
		})
	}
}

// Each guard gives its own reason. The reader refuses or leaves out most of these
// trees, so the cases point the lists of the page tree at another object, 4. The
// root has no Kids, so that the one page of the list can be replaced.
func TestPageTreeProblemReasons(t *testing.T) {
	spare := pdf.Ref{Object: 4}
	catalog := func(d *pdf.Document) { d.CatalogRef = &spare }
	node := func(d *pdf.Document) { d.PageNodes = append(d.PageNodes, spare) }
	leaf := func(d *pdf.Document) { d.Pages[0].ObjectRef = spare }
	dangling := pdf.Ref{Object: 99}
	const soundNode = "<< /Type /Pages /Kids [] /Count 0 >>"
	for _, tt := range []struct {
		name, object, want string
		change             func(*pdf.Document)
		damaged            bool
	}{
		{name: "sound", object: "<< >>", change: func(*pdf.Document) {}},
		{name: "count of the reader", object: "<< >>", want: WhyPageTreeCount, change: func(d *pdf.Document) { d.PageCountMismatch = true }},
		{name: "no catalog", object: "<< >>", want: WhyUnreadable, change: func(d *pdf.Document) { d.CatalogRef = nil }},

		{name: "catalog that is no dictionary", object: "[1]", want: WhyWrongType, change: catalog},
		{name: "catalog that is undefined", object: "<< >>", want: WhyPageTreeEntry, change: func(d *pdf.Document) { d.CatalogRef = &dangling }},
		{name: "catalog that is lost", object: "<< >>", want: WhyMissing, damaged: true, change: func(d *pdf.Document) { d.CatalogRef = &dangling }},
		{name: "no Pages", object: "<< >>", want: WhyPageTreeEntry, change: catalog},
		{name: "Pages twice", object: "<< /Pages 2 0 R /Pages 2 0 R >>", want: WhyDuplicateKey, change: catalog},
		{name: "Pages of the wrong type", object: "<< /Pages 5 >>", want: WhyWrongType, change: catalog},
		{name: "direct Pages", object: "<< /Pages " + soundNode + " >>", want: WhyWrongType, change: catalog},
		{name: "root that was not walked", object: "<< /Pages 4 0 R >>", want: WhyUnreadable, change: catalog},

		{name: "sound node", object: soundNode, change: node},
		{name: "node that is no dictionary", object: "[1]", want: WhyWrongType, change: node},
		{name: "node that is undefined", object: "<< >>", want: WhyPageTreeEntry, change: func(d *pdf.Document) { d.PageNodes = append(d.PageNodes, dangling) }},
		{name: "node without Type", object: "<< /Kids [] /Count 0 >>", want: WhyPageTreeEntry, change: node},
		{name: "node of another type", object: "<< /Type /Font /Kids [] /Count 0 >>", want: WhyWrongType, change: node},
		{name: "node without Count", object: "<< /Type /Pages /Kids [] >>", want: WhyPageTreeEntry, change: node},
		{name: "Count of the wrong type", object: "<< /Type /Pages /Kids [] /Count /x >>", want: WhyWrongType, change: node},
		{name: "Count of the root", object: "<< >>", want: WhyPageTreeCount, change: func(d *pdf.Document) { d.Pages = nil }},
		{name: "node without Kids", object: "<< /Type /Pages /Count 0 >>", want: WhyPageTreeEntry, change: node},
		{name: "Kids of the wrong type", object: "<< /Type /Pages /Count 0 /Kids 1 >>", want: WhyWrongType, change: node},
		{name: "kid that is undefined", object: "<< /Type /Pages /Count 0 /Kids [99 0 R] >>", want: WhyPageTreeEntry, change: node},
		{name: "kid that is no dictionary", object: "<< /Type /Pages /Count 0 /Kids [5] >>", want: WhyWrongType, change: node},
		{name: "direct kid", object: "<< /Type /Pages /Count 0 /Kids [<< /Type /Page >>] >>", want: WhyWrongType, change: node},
		{name: "kid that was not walked", object: "<< /Type /Pages /Count 0 /Kids [5 0 R] >>", want: WhyUnreadable, change: node},

		{name: "sound page", object: "<< /Type /Page >>", change: leaf},
		{name: "page that is no dictionary", object: "[1]", want: WhyWrongType, change: leaf},
		{name: "page that is undefined", object: "<< >>", want: WhyPageTreeEntry, change: func(d *pdf.Document) { d.Pages[0].ObjectRef = dangling }},
		{name: "page without Type", object: "<< >>", want: WhyPageTreeEntry, change: leaf},
		{name: "page of another type", object: "<< /Type /Pages >>", want: WhyWrongType, change: leaf},
		{name: "Type of a page twice", object: "<< /Type /Font /Type /Page >>", want: WhyDuplicateKey, change: leaf},
		{name: "Kids of a page twice", object: "<< /Type /Page /Kids [] /Kids [] >>", want: WhyDuplicateKey, change: leaf},
		{name: "page with Kids", object: "<< /Type /Page /Kids [] >>", want: WhyPageTreeLeafKids, change: leaf},
	} {
		t.Run(tt.name, func(t *testing.T) {
			data := pdftest.Serialize([]string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R >>",
				tt.object,
				"<< >>",
			})
			if tt.damaged {
				data = damaged(data)
			}
			doc, err := Open(t.Context(), data)
			if err != nil {
				t.Fatal(err)
			}
			doc.PDF.PageCountMismatch = false
			doc.PDF.Pages = []pdf.Page{{ObjectRef: pdf.Ref{Object: 3}}}
			tt.change(doc.PDF)
			got, err := doc.PageTreeProblem(t.Context())
			if err != nil || got != tt.want {
				t.Errorf("got %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func TestPageTabOrdersStoppedAndCached(t *testing.T) {
	doc, err := Open(t.Context(), pdftest.Annotated("", []string{"/Annots [<< /Subtype /Link >>] /Tabs /S"}))
	if err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()

	// Cancelled before first read must not poison cache.
	if got, err := doc.PageTabOrders(cancelled); !errors.Is(err, context.Canceled) || got != nil {
		t.Fatalf("before cache: got %v, %v", got, err)
	}
	// Normal read populates cache.
	if got, err := doc.PageTabOrders(t.Context()); err != nil || len(got.Pages) != 1 || got.Pages[0].TabsName != "S" {
		t.Fatalf("after cancel: got %+v, %v", got, err)
	}
	// Cancelled after cache is populated must still return context.Canceled.
	if got, err := doc.PageTabOrders(cancelled); !errors.Is(err, context.Canceled) || got != nil {
		t.Fatalf("after cache: got %v, %v", got, err)
	}
}

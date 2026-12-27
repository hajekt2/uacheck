package facts

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func refXObjPDF(objects ...string) []byte {
	return pdftest.Serialize(objects)
}

func openFactsDoc(t *testing.T, data []byte) *Document {
	t.Helper()
	doc, err := Open(t.Context(), data)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	return doc
}

func TestReferenceXObjectsReachabilityContainers(t *testing.T) {
	refForm := pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref << /F (/secret/file.pdf) /Page 0 >>", "")
	cleanForm := pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 20 20]", "")
	imageXObj := pdftest.Stream("/Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8", "\x00")

	t.Run("page resources image and normal form", func(t *testing.T) {
		doc := openFactsDoc(t, refXObjPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /Im0 4 0 R /Fm0 5 0 R >> >> >>",
			imageXObj,
			cleanForm,
		))
		got, err := doc.ReferenceXObjects(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Gaps) != 0 || len(got.Forms) != 1 {
			t.Fatalf("forms=%d gaps=%+v, want 1 form, 0 gaps", len(got.Forms), got.Gaps)
		}
		f := got.Forms[0]
		if f.Page != 1 || f.Origin != FormOriginPageXObject || f.RefState != RefXObjectRefAbsent {
			t.Fatalf("form = %+v", f)
		}
	})

	t.Run("inherited page resources reports first inheriting page", func(t *testing.T) {
		doc := openFactsDoc(t, refXObjPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 /Resources << /XObject << /Fm0 5 0 R >> >> >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << >> >>", // overrides inherited
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",                  // inherits from 2 0 R
			refForm,
		))
		got, err := doc.ReferenceXObjects(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Gaps) != 0 || len(got.Forms) != 1 {
			t.Fatalf("forms=%d gaps=%+v, want 1 form, 0 gaps", len(got.Forms), got.Gaps)
		}
		f := got.Forms[0]
		if f.Page != 2 || f.RefState != RefXObjectRefPresent || f.RefValueKind != "dictionary" {
			t.Fatalf("form = %+v, want page 2 RefPresent dictionary", f)
		}
		loc, _, err := f.Locate(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if loc.On != rule.OnPage || loc.Page != 2 || loc.Object != "5 0 R" {
			t.Fatalf("loc = %+v", loc)
		}
	})

	t.Run("nested form, AP direct and subdict, MK, tiling pattern, shading pattern, type 3 font, and SMask", func(t *testing.T) {
		doc := openFactsDoc(t, refXObjPDF(
			"<< /Type /Catalog /Pages 2 0 R /AcroForm << /DR << /XObject << /OffPage 14 0 R >> >> >> /Names << /AP << /Names [(n) 15 0 R] >> >> >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] "+
				"/Resources << "+
				"/XObject << /Outer 4 0 R >> "+
				"/Pattern << /P1 6 0 R /P2 8 0 R >> "+
				"/Font << /T3 10 0 R /T1 << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> >> "+
				"/ExtGState << /GS0 << /Type /ExtGState /SMask << /Type /Mask /S /Alpha /G 12 0 R >> >> /GS1 << /Type /ExtGState /SMask /None >> >> "+
				">> /Annots [13 0 R] >>",
			// 4: outer form referencing nested form 5
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Resources << /XObject << /Inner 5 0 R >> >>", ""),
			// 5: nested reference form
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 11 11] /Ref << /F (nested.pdf) /Page 0 >>", ""),
			// 6: Type 1 tiling pattern referencing form 7
			pdftest.Stream("/Type /Pattern /PatternType 1 /PaintType 1 /TilingType 1 /BBox [0 0 10 10] /XStep 10 /YStep 10 /Resources << /XObject << /PatForm 7 0 R >> >>", ""),
			// 7: pattern reference form
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 12 12] /Ref << /F (pat.pdf) /Page 0 >>", ""),
			// 8: Type 2 shading pattern with ExtGState SMask G -> form 9
			"<< /Type /Pattern /PatternType 2 /Shading << /ShadingType 2 >> /ExtGState << /SMask << /S /Alpha /G 9 0 R >> >> >>",
			// 9: shading-pattern SMask reference form
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 13 13] /Ref << /F (pat-smask.pdf) /Page 0 >>", ""),
			// 10: Type 3 font referencing form 11
			"<< /Type /Font /Subtype /Type3 /FontBBox [0 0 10 10] /FontMatrix [0.01 0 0 0.01 0 0] /CharProcs << >> /Encoding << /Type /Encoding >> /FirstChar 0 /LastChar 0 /Widths [1] /Resources << /XObject << /T3Form 11 0 R >> >> >>",
			// 11: Type 3 font reference form
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 14 14] /Ref << /F (t3.pdf) /Page 0 >>", ""),
			// 12: ExtGState SMask G reference form
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 15 15] /Ref << /F (smask.pdf) /Page 0 >>", ""),
			// 13: annotation with direct AP /N (16), subdict AP /R (17, 18), and MK /I (19)
			"<< /Type /Annot /Subtype /Widget /Rect [0 0 10 10] /AP << /N 16 0 R /R << /On 17 0 R /Off 18 0 R >> >> /MK << /I 19 0 R >> >>",
			// 14: AcroForm /DR off-page reference form
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 16 16] /Ref << /F (dr.pdf) /Page 0 >>", ""),
			// 15: Names /AP off-page reference form
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 17 17] /Ref << /F (names.pdf) /Page 0 >>", ""),
			// 16: AP /N clean form with nested reference form 20
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 18 18] /Resources << /XObject << /ApNested 20 0 R >> >>", ""),
			// 17: AP /R /On reference form
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 19 19] /Ref << /F (ap-on.pdf) /Page 0 >>", ""),
			// 18: AP /R /Off clean form
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 20 20]", ""),
			// 19: MK /I reference form
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 21 21] /Ref << /F (mk.pdf) /Page 0 >>", ""),
			// 20: nested inside AP /N
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 22 22] /Ref << /F (ap-nested.pdf) /Page 0 >>", ""),
		))
		got, err := doc.ReferenceXObjects(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Gaps) != 0 {
			t.Fatalf("unexpected gaps: %+v", got.Gaps)
		}
		// Total distinct Form XObjects: 4, 5, 7, 9, 11, 12, 16, 20, 17, 18, 19, 14, 15 = 13
		// Clean: 4, 16, 18 (3); Failing: 5, 7, 9, 11, 12, 20, 17, 19, 14, 15 (10)
		if len(got.Forms) != 13 {
			t.Fatalf("got %d forms, want 13", len(got.Forms))
		}
		passed, failed, onDoc := 0, 0, 0
		for _, f := range got.Forms {
			if f.RefState == RefXObjectRefPresent {
				failed++
			} else if f.RefState == RefXObjectRefAbsent {
				passed++
			}
			if f.Page == 0 {
				onDoc++
			}
		}
		if passed != 3 || failed != 10 || onDoc != 2 {
			t.Fatalf("passed=%d failed=%d onDoc=%d, want 3, 10, 2", passed, failed, onDoc)
		}
	})
}

func TestReferenceXObjectsCyclesAndSharedResourcesNoQuadraticBlowup(t *testing.T) {
	t.Run("cyclic form XObjects and shared parent resources terminate cleanly", func(t *testing.T) {
		doc := openFactsDoc(t, refXObjPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources 4 0 R >>",
			// 4: shared resources referenced by Page AND by Form 5 (cycle 4 -> 5 -> 4)
			"<< /XObject << /A 5 0 R /B 6 0 R >> >>",
			// 5: Form A referencing Resources 4 and Form B
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Resources 4 0 R", ""),
			// 6: Form B referencing Form A via its own Resources (cycle 6 -> 5 -> 4 -> 6)
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 20 20] /Resources << /XObject << /Back 5 0 R >> >> /Ref << /F (cycle.pdf) /Page 0 >>", ""),
		))
		got, err := doc.ReferenceXObjects(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Gaps) != 0 || len(got.Forms) != 2 {
			t.Fatalf("forms=%d gaps=%+v, want 2 forms and 0 gaps", len(got.Forms), got.Gaps)
		}
	})

	t.Run("500 pages inheriting one direct Pages Resources with 40 forms runs in O(N+M)", func(t *testing.T) {
		const numPages = 500
		const numForms = 40
		objects := make([]string, 0, 2+numForms+numPages)
		objects = append(objects, "<< /Type /Catalog /Pages 2 0 R >>")
		var kids []string
		firstPage := 3 + numForms
		for i := range numPages {
			kids = append(kids, fmt.Sprintf("%d 0 R", firstPage+i))
		}
		var xobjs []string
		for i := range numForms {
			xobjs = append(xobjs, fmt.Sprintf("/F%02d %d 0 R", i, 3+i))
		}
		objects = append(objects, fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d /Resources << /XObject << %s >> >> >>",
			strings.Join(kids, " "), numPages, strings.Join(xobjs, " ")))
		for i := range numForms {
			objects = append(objects, pdftest.Stream(fmt.Sprintf("/Type /XObject /Subtype /Form /BBox [0 0 %d 10]", i+1), ""))
		}
		for range numPages {
			objects = append(objects, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>")
		}
		doc := openFactsDoc(t, refXObjPDF(objects...))
		start := time.Now()
		got, err := doc.ReferenceXObjects(t.Context())
		elapsed := time.Since(start)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Gaps) != 0 || len(got.Forms) != numForms {
			t.Fatalf("forms=%d gaps=%+v, want %d forms, 0 gaps", len(got.Forms), got.Gaps, numForms)
		}
		if elapsed > 2*time.Second {
			t.Fatalf("shared inherited resources took %v, expected linear time", elapsed)
		}
		for _, f := range got.Forms {
			if f.Page != 1 {
				t.Fatalf("form page = %d, want 1", f.Page)
			}
		}
	})
}

func TestReferenceXObjectsZeroPayloadDecoding(t *testing.T) {
	// Stream body has an unsupported filter and corrupt bytes; dictionary inspection must succeed.
	doc := openFactsDoc(t, refXObjPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /F1 4 0 R /F2 5 0 R >> >> >>",
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Filter /JPXDecode", "not-valid-jpx-payload"),
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Filter /FlateDecode /Ref << /F (x.pdf) /Page 0 >>", "\xff\xfe\xfdcorrupt-flate"),
	))
	got, err := doc.ReferenceXObjects(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Gaps) != 0 || len(got.Forms) != 2 {
		t.Fatalf("forms=%d gaps=%+v, want 2 forms, 0 gaps", len(got.Forms), got.Gaps)
	}
	if got.Forms[0].RefState != RefXObjectRefAbsent || got.Forms[1].RefState != RefXObjectRefPresent {
		t.Fatalf("forms = %+v, %+v", got.Forms[0], got.Forms[1])
	}
}

func TestReferenceXObjectsCachingCancellationAndRetry(t *testing.T) {
	doc := openFactsDoc(t, refXObjPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /Fm0 4 0 R >> >> >>",
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10]", ""),
	))

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := doc.ReferenceXObjects(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled call err = %v, want context.Canceled", err)
	}
	if doc.refXObjects != nil {
		t.Fatal("canceled call poisoned cache")
	}

	first, err := doc.ReferenceXObjects(t.Context())
	if err != nil {
		t.Fatalf("retry after cancel failed: %v", err)
	}
	if len(first.Forms) != 1 || len(first.Gaps) != 0 {
		t.Fatalf("first = %+v", first)
	}
	second, err := doc.ReferenceXObjects(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if second != first {
		t.Fatal("second call did not return cached pointer")
	}
	if _, err := doc.ReferenceXObjects(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled call on cached doc err = %v, want context.Canceled", err)
	}
}

func TestReferenceXObjectsBoundsTruncationAndDepth(t *testing.T) {
	t.Run("node limit truncates cleanly and marks IDMayMove", func(t *testing.T) {
		doc := openFactsDoc(t, refXObjPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /A 4 0 R /B 5 0 R /C 6 0 R >> >> >>",
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref << /F (a.pdf) /Page 0 >>", ""),
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 20 20]", ""),
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 30 30]", ""),
		))
		got, err := readReferenceXObjects(t.Context(), doc, refXObjectLimits{maxNodes: 20, maxDepth: 16})
		if err != nil {
			t.Fatal(err)
		}
		if !got.Truncated {
			t.Fatal("expected Truncated=true")
		}
		hasNodeLimit := false
		for _, g := range got.Gaps {
			if g.Why == WhyNodeLimit {
				hasNodeLimit = true
			}
		}
		if !hasNodeLimit {
			t.Fatalf("gaps = %+v, want WhyNodeLimit", got.Gaps)
		}
		for _, f := range got.Forms {
			_, id, err := f.Locate(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if !id.MayMove {
				t.Fatalf("truncated run must set MayMove=true on %+v", f)
			}
		}
	})

	t.Run("depth limit records depth-limit gap and preserves shallower forms", func(t *testing.T) {
		doc := openFactsDoc(t, refXObjPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /Outer 4 0 R >> >> >>",
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Resources << /XObject << /Mid 5 0 R >> >>", ""),
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 20 20] /Resources << /XObject << /Deep 6 0 R >> >>", ""),
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 30 30] /Ref << /F (deep.pdf) /Page 0 >>", ""),
		))
		got, err := readReferenceXObjects(t.Context(), doc, refXObjectLimits{maxNodes: 1000, maxDepth: 2})
		if err != nil {
			t.Fatal(err)
		}
		hasDepth := false
		for _, g := range got.Gaps {
			if g.Why == WhyDepthLimit {
				hasDepth = true
			}
		}
		if !hasDepth {
			t.Fatalf("gaps = %+v, want WhyDepthLimit", got.Gaps)
		}
	})
}

func TestReferenceXObjectsNilDocument(t *testing.T) {
	var nilDoc *Document
	got, err := nilDoc.ReferenceXObjects(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Gaps) != 1 || got.Gaps[0].Why != WhyMissing {
		t.Fatalf("nil doc gaps = %+v", got.Gaps)
	}
}

func TestReferenceXObjectsPageTreeHiddenKidGap(t *testing.T) {
	// Crafted page tree with lowered Count (1) and two Kids where only the first
	// page is present in doc.PDF.Pages: checkPageTree must detect the unvisited kid.
	doc := openFactsDoc(t, refXObjPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << >> >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << >> >>",
	))
	// Simulate a reader state where Count matched len(Pages)==1 and PageCountMismatch
	// was false, yet Kids still references unvisited page 4 0 R.
	doc.PDF.Pages = doc.PDF.Pages[:1]
	doc.PDF.PageCountMismatch = false
	got, err := doc.ReferenceXObjects(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	hasIncomplete := false
	for _, g := range got.Gaps {
		if g.Entry == "Pages" && g.Why == WhyRefXObjectPageTreeIncomplete {
			hasIncomplete = true
		}
	}
	if !hasIncomplete {
		t.Fatalf("expected Pages %s gap for unvisited kid, got gaps=%+v", WhyRefXObjectPageTreeIncomplete, got.Gaps)
	}
}

func TestReferenceXObjectsSharedPresStepsNoQuadraticBlowup(t *testing.T) {
	t.Run("500 pages sharing one 40-node indirect PresSteps chain runs in O(N+M)", func(t *testing.T) {
		const numPages = 500
		const numNav = 40
		// Objects: 1=Catalog, 2=Pages, 3..(2+numPages)=Pages,
		//          (3+numPages)..(2+numPages+numNav)=NavNodes,
		//          (3+numPages+numNav)=RefForm
		firstNav := 3 + numPages
		refForm := firstNav + numNav
		objs := make([]string, 0, refForm)
		objs = append(objs, "<< /Type /Catalog /Pages 2 0 R >>")
		var kids []string
		for i := range numPages {
			kids = append(kids, fmt.Sprintf("%d 0 R", 3+i))
		}
		objs = append(objs, fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), numPages))
		for range numPages {
			objs = append(objs, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /PresSteps %d 0 R >>", firstNav))
		}
		for i := range numNav {
			if i+1 < numNav {
				objs = append(objs, fmt.Sprintf("<< /Type /NavNode /Next %d 0 R >>", firstNav+i+1))
			} else {
				objs = append(objs, fmt.Sprintf("<< /Type /NavNode /NA << /S /Rendition /R << /S /MR /C << /S /MCD /D %d 0 R >> >> >> >>", refForm))
			}
		}
		objs = append(objs, pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref << /F (shared-nav.pdf) /Page 0 >>", ""))

		doc := openFactsDoc(t, refXObjPDF(objs...))
		// Tight maxNodes budget (15,000) would be blown by O(500 * 40) = 20,000+
		// steps without reader-level PresSteps memoization.
		got, err := readReferenceXObjects(t.Context(), doc, refXObjectLimits{maxNodes: 15_000, maxDepth: 64})
		if err != nil {
			t.Fatal(err)
		}
		if got.Truncated || len(got.Gaps) != 0 {
			t.Fatalf("truncated=%t gaps=%+v, want O(pages+nodes) without node-limit", got.Truncated, got.Gaps)
		}
		if len(got.Forms) != 1 || got.Forms[0].Page != 1 || got.Forms[0].RefState != RefXObjectRefPresent {
			t.Fatalf("forms=%+v, want 1 failing form on page 1", got.Forms)
		}
	})

	t.Run("shared indirect PresSteps skip preserves direct depth-limit gaps on enclosing templates", func(t *testing.T) {
		// Build a 12-deep direct /Next action chain ending in a Rendition -> /Ref Form XObject.
		action := "<< /S /Rendition /R << /S /MR /C << /S /MCD /D 10 0 R >> >> >>"
		for range 12 {
			action = fmt.Sprintf("<< /S /URI /URI (https://example.invalid) /Next %s >>", action)
		}
		// Objects:
		//  1: Catalog -> Names /Templates -> Kids [4 0 R (deep) 6 0 R (shallow)]
		//  2: Pages
		//  3: Page 1 (clean)
		//  4: Deep intermediate node (depth 1) -> Kids [5 0 R]
		//  5: Deep leaf (depth 2) -> Names [(a) 8 0 R (b) 7 0 R]  (T2, then T1)
		//  6: Shallow leaf (depth 1) -> Names [(c) 7 0 R (d) 8 0 R] (T1, then T2)
		//  7: Template T1 -> PresSteps 9 0 R
		//  8: Template T2 -> PresSteps 9 0 R
		//  9: Shared indirect NavNode N -> direct 12-deep /NA chain
		// 10: Hidden /Ref Form XObject
		doc := openFactsDoc(t, refXObjPDF(
			"<< /Type /Catalog /Pages 2 0 R /Names << /Templates << /Kids [4 0 R 6 0 R] >> >> >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
			"<< /Kids [5 0 R] >>",
			"<< /Names [(a) 8 0 R (b) 7 0 R] >>",
			"<< /Names [(c) 7 0 R (d) 8 0 R] >>",
			"<< /Type /Template /PresSteps 9 0 R >>",
			"<< /Type /Template /PresSteps 9 0 R >>",
			fmt.Sprintf("<< /Type /NavNode /NA %s >>", action),
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref << /F (hidden-nav.pdf) /Page 0 >>", ""),
		))
		got, err := readReferenceXObjects(t.Context(), doc, refXObjectLimits{maxNodes: 10_000, maxDepth: 10})
		if err != nil {
			t.Fatal(err)
		}
		depthGaps := 0
		for _, g := range got.Gaps {
			if g.Why == WhyDepthLimit {
				depthGaps++
			}
		}
		if depthGaps != 2 {
			t.Fatalf("depthGaps=%d (gaps=%+v, forms=%d), want 2 preserved depth-limit gaps (never withdrawn)", depthGaps, got.Gaps, len(got.Forms))
		}
	})
}

func TestReferenceXObjectsDepthPoisoningDoesNotSuppressShallowFailures(t *testing.T) {
	t.Run("nested form chain hits depth limit on page 1 then succeeds shallow on page 2", func(t *testing.T) {
		// Page 1: Res(0) -> F1(1) -> Res(2) -> Shared(3) -> Shared.Res(4 >= maxDepth=4!)
		// Shared is visited on Page 1 before its own Resources hits depth limit.
		// Page 2: Res(0) -> Shared(1) -> Shared.Res(2) -> Bad(3) must discover Bad!
		doc := openFactsDoc(t, refXObjPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /F1 5 0 R >> >> >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /Shared 6 0 R >> >> >>",
			// 5: F1 -> Shared (6)
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Resources << /XObject << /Shared 6 0 R >> >>", ""),
			// 6: Shared -> Bad (7)
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 12 12] /Resources << /XObject << /Bad 7 0 R >> >>", ""),
			// 7: Bad reference XObject
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 13 13] /Ref << /F (deep-shallow.pdf) /Page 0 >>", ""),
		))
		got, err := readReferenceXObjects(t.Context(), doc, refXObjectLimits{maxNodes: 1000, maxDepth: 4})
		if err != nil {
			t.Fatal(err)
		}
		foundBad, foundDepth, sharedCount := 0, false, 0
		for _, f := range got.Forms {
			if f.RefState == RefXObjectRefPresent {
				foundBad++
			}
			if f.ref != nil && f.ref.Object == 6 {
				sharedCount++
			}
		}
		for _, g := range got.Gaps {
			if g.Why == WhyDepthLimit {
				foundDepth = true
			}
		}
		if foundBad != 1 || foundDepth || sharedCount != 1 {
			t.Fatalf("foundBad=%d foundDepth=%t sharedCount=%d forms=%d gaps=%+v, want foundBad=1 foundDepth=false (stale depth gap withdrawn) sharedCount=1",
				foundBad, foundDepth, sharedCount, len(got.Forms), got.Gaps)
		}
	})

	t.Run("tiling pattern hits depth limit on page 1 then succeeds shallow on page 2", func(t *testing.T) {
		// Page 1: Res(0) -> F1(1) -> Res(2) -> SharedPattern(3) -> Pat.Res(3 >= maxDepth=3!)
		// Page 2: Res(0) -> SharedPattern(1) -> Pat.Res(1) -> Bad(2) must discover Bad!
		doc := openFactsDoc(t, refXObjPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /F1 5 0 R >> >> >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /Pattern << /P1 6 0 R >> >> >>",
			// 5: F1 -> Pattern P1 (6)
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Resources << /Pattern << /P1 6 0 R >> >>", ""),
			// 6: Shared Type 1 Tiling Pattern -> Bad (7)
			pdftest.Stream("/Type /Pattern /PatternType 1 /PaintType 1 /TilingType 1 /BBox [0 0 10 10] /XStep 10 /YStep 10 /Resources << /XObject << /Bad 7 0 R >> >>", ""),
			// 7: Bad reference XObject
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 13 13] /Ref << /F (pat-shallow.pdf) /Page 0 >>", ""),
		))
		got, err := readReferenceXObjects(t.Context(), doc, refXObjectLimits{maxNodes: 1000, maxDepth: 3})
		if err != nil {
			t.Fatal(err)
		}
		foundBad, foundDepth := 0, false
		for _, f := range got.Forms {
			if f.RefState == RefXObjectRefPresent {
				foundBad++
			}
		}
		for _, g := range got.Gaps {
			if g.Why == WhyDepthLimit {
				foundDepth = true
			}
		}
		if foundBad != 1 || foundDepth {
			t.Fatalf("foundBad=%d foundDepth=%t forms=%d gaps=%+v, want foundBad=1 foundDepth=false (stale depth gap withdrawn)",
				foundBad, foundDepth, len(got.Forms), got.Gaps)
		}
	})

	t.Run("page order independence on clean 50-form chain (deep first vs flat first)", func(t *testing.T) {
		const n = 50
		build := func(deepFirst bool) *Document {
			// Objects: 1=Catalog, 2=Pages, 3=PageA, 4=PageB, 5..(4+n)=Forms
			// Deep page points to Form 5 (which chains 5->6->...->4+n).
			// Flat page directly lists every Form 5..(4+n) at depth 0.
			objs := make([]string, 0, 4+n)
			objs = append(objs, "<< /Type /Catalog /Pages 2 0 R >>")
			if deepFirst {
				objs = append(objs, "<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>")
			} else {
				objs = append(objs, "<< /Type /Pages /Kids [4 0 R 3 0 R] /Count 2 >>")
			}
			objs = append(objs, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /F0 5 0 R >> >> >>")
			var flatEntries []string
			for i := range n {
				flatEntries = append(flatEntries, fmt.Sprintf("/F%02d %d 0 R", i, 5+i))
			}
			objs = append(objs, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << %s >> >> >>", strings.Join(flatEntries, " ")))
			for i := range n {
				if i+1 < n {
					objs = append(objs, pdftest.Stream(fmt.Sprintf("/Type /XObject /Subtype /Form /BBox [0 0 %d 10] /Resources << /XObject << /Next %d 0 R >> >>", i+1, 5+i+1), ""))
				} else {
					objs = append(objs, pdftest.Stream(fmt.Sprintf("/Type /XObject /Subtype /Form /BBox [0 0 %d 10]", i+1), ""))
				}
			}
			return openFactsDoc(t, refXObjPDF(objs...))
		}
		deepGot, err := build(true).ReferenceXObjects(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		flatGot, err := build(false).ReferenceXObjects(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(deepGot.Forms) != n || len(flatGot.Forms) != n {
			t.Fatalf("forms: deep=%d flat=%d, want %d", len(deepGot.Forms), len(flatGot.Forms), n)
		}
		if len(deepGot.Gaps) != 0 || len(flatGot.Gaps) != 0 {
			t.Fatalf("gaps: deep=%+v flat=%+v, want 0 gaps for both page orders", deepGot.Gaps, flatGot.Gaps)
		}
	})

	t.Run("direct font depth-limit inside ExtGState is not withdrawn when ExtGState ref is also visited as a Font", func(t *testing.T) {
		// Page 1: Res(0) -> F0(1) -> ... -> F30(61) -> Res(62) -> GS(X,63) -> direct Font(64 >= maxDepth!)
		// The direct Type 3 Font inside ExtGState X holds a /Ref Form XObject.
		// Page 2: Res(0) -> Font << /F X >> visits X as a Font (in visitedFonts, NOT visitedGS).
		// The depth-limit gap from ExtGState X's direct Font must NOT be withdrawn!
		const chainLen = 31
		// Objects: 1=Catalog, 2=Pages, 3=Page1, 4=Page2, 5..(4+chainLen)=Forms, 5+chainLen=X(ExtGState+Subtype), 6+chainLen=BadForm
		gsObj := 5 + chainLen
		badObj := 6 + chainLen
		objs := make([]string, 0, badObj)
		objs = append(objs,
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /F0 5 0 R >> >> >>",
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /Font << /F %d 0 R >> >> >>", gsObj),
		)
		for i := range chainLen {
			if i+1 < chainLen {
				objs = append(objs, pdftest.Stream(fmt.Sprintf("/Type /XObject /Subtype /Form /BBox [0 0 %d 10] /Resources << /XObject << /Next %d 0 R >> >>", i+1, 5+i+1), ""))
			} else {
				objs = append(objs, pdftest.Stream(fmt.Sprintf("/Type /XObject /Subtype /Form /BBox [0 0 %d 10] /Resources << /ExtGState << /G %d 0 R >> >>", i+1, gsObj), ""))
			}
		}
		// X acts as ExtGState on Page 1 (with a direct Type 3 Font carrying Bad)
		// and as a valid Type1 Font on Page 2.
		objs = append(objs, fmt.Sprintf("<< /Type /ExtGState /Subtype /Type1 /Font [<< /Type /Font /Subtype /Type3 /Resources << /XObject << /Bad %d 0 R >> >> >> 12] >>", badObj))
		objs = append(objs, pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref << /F (hidden.pdf) /Page 0 >>", ""))

		doc := openFactsDoc(t, refXObjPDF(objs...))
		got, err := doc.ReferenceXObjects(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		hasDepthGap := false
		for _, g := range got.Gaps {
			if g.Why == WhyDepthLimit {
				hasDepthGap = true
			}
		}
		if !hasDepthGap {
			t.Fatalf("gaps=%+v, want depth-limit gap preserved (ExtGState X was never completed as ExtGState)", got.Gaps)
		}
	})

	for _, n := range []int{32, 60} {
		t.Run(fmt.Sprintf("mutually-referencing %d clean forms return 0 depth gaps", n), func(t *testing.T) {
			// Objects: 1=Catalog, 2=Pages, 3=Page1, 4..(3+n)=Forms
			// Page 1 lists all n forms; each Form i references Form (i+1)%n.
			objs := make([]string, 0, 3+n)
			objs = append(objs,
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			)
			var pageEntries []string
			for i := range n {
				pageEntries = append(pageEntries, fmt.Sprintf("/F%02d %d 0 R", i, 4+i))
			}
			objs = append(objs, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << %s >> >> >>", strings.Join(pageEntries, " ")))
			for i := range n {
				nextObj := 4 + ((i + 1) % n)
				objs = append(objs, pdftest.Stream(fmt.Sprintf("/Type /XObject /Subtype /Form /BBox [0 0 %d 10] /Resources << /XObject << /Next %d 0 R >> >>", i+1, nextObj), ""))
			}
			doc := openFactsDoc(t, refXObjPDF(objs...))
			got, err := doc.ReferenceXObjects(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Forms) != n {
				t.Fatalf("forms=%d, want %d", len(got.Forms), n)
			}
			if len(got.Gaps) != 0 {
				t.Fatalf("gaps=%+v, want 0 depth gaps on mutually-referencing clean cycle", got.Gaps)
			}
		})
	}

	t.Run("fully-connected 40-form clique returns 0 depth gaps", func(t *testing.T) {
		const n = 40
		// Objects: 1=Catalog, 2=Pages, 3=Page1, 4..(3+n)=Forms
		// Every form references all n forms (including itself), and Page 1 lists all n forms.
		objs := make([]string, 0, 3+n)
		objs = append(objs,
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		)
		var allEntries []string
		for i := range n {
			allEntries = append(allEntries, fmt.Sprintf("/F%02d %d 0 R", i, 4+i))
		}
		xobjDict := strings.Join(allEntries, " ")
		objs = append(objs, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << %s >> >> >>", xobjDict))
		for i := range n {
			objs = append(objs, pdftest.Stream(fmt.Sprintf("/Type /XObject /Subtype /Form /BBox [0 0 %d 10] /Resources << /XObject << %s >> >>", i+1, xobjDict), ""))
		}
		doc := openFactsDoc(t, refXObjPDF(objs...))
		got, err := doc.ReferenceXObjects(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Forms) != n {
			t.Fatalf("forms=%d, want %d", len(got.Forms), n)
		}
		if len(got.Gaps) != 0 {
			t.Fatalf("gaps=%+v, want 0 depth gaps on fully-connected cyclic clique", got.Gaps)
		}
	})

	t.Run("unrecovered depth-limit on forked branch stays undecided when sibling branch completes shallow", func(t *testing.T) {
		// maxDepth = 6.
		// Page 1: Res(0) -> Pad(1) -> Res(2) -> Shared(3) -> Res(4) -> A(5) (clean), B(5) -> Res(6 >= maxDepth!)
		// Page 2: Res(0) -> Shared(1) -> Res(2) -> A(3) (clean), B(3) -> Res(4) -> B1(5) -> Res(6 >= maxDepth!)
		// B completes cleanly on Page 2, withdrawing B's old gap, while B1 records its own unrecovered depth gap.
		doc := openFactsDoc(t, refXObjPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /Pad 5 0 R >> >> >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /Shared 6 0 R >> >> >>",
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 1 10] /Resources << /XObject << /Shared 6 0 R >> >>", ""),
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 2 10] /Resources << /XObject << /A 7 0 R /B 8 0 R >> >>", ""),
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 3 10]", ""),
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 4 10] /Resources << /XObject << /B1 9 0 R >> >>", ""),
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 5 10] /Resources << /XObject << /Bad 10 0 R >> >>", ""),
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 6 10] /Ref << /F (deep-fork.pdf) /Page 0 >>", ""),
		))
		got, err := readReferenceXObjects(t.Context(), doc, refXObjectLimits{maxNodes: 1000, maxDepth: 6})
		if err != nil {
			t.Fatal(err)
		}
		hasDepthGap := false
		for _, g := range got.Gaps {
			if g.Why == WhyDepthLimit {
				hasDepthGap = true
			}
		}
		if !hasDepthGap {
			t.Fatalf("gaps=%+v, want unrecovered depth-limit gap for B1", got.Gaps)
		}
	})

	t.Run("active cycle back-edge does not suppress shallower revisit via cycle peer", func(t *testing.T) {
		// maxDepth = 10.
		// Cycle A(7) <-> B(8), and A also has branch C(9) -> C1(10) -> Bad(11).
		// Page 1 enters A at depth 5: B(7) hits active A(9) while C(7)->C1(9) hits maxDepth=10.
		// Page 2 enters B at depth 1: B(1)->A(3)->C(5)->C1(7)->Bad(9) must still discover Bad.
		doc := openFactsDoc(t, refXObjPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /Pad1 5 0 R >> >> >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /B 8 0 R >> >> >>",
			// 5: Pad1 -> Pad2(6)
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 1 10] /Resources << /XObject << /Pad2 6 0 R >> >>", ""),
			// 6: Pad2 -> A(7)
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 2 10] /Resources << /XObject << /A 7 0 R >> >>", ""),
			// 7: A -> B(8) and C(9)
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 3 10] /Resources << /XObject << /B 8 0 R /C 9 0 R >> >>", ""),
			// 8: B -> A(7)
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 4 10] /Resources << /XObject << /A 7 0 R >> >>", ""),
			// 9: C -> C1(10)
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 5 10] /Resources << /XObject << /C1 10 0 R >> >>", ""),
			// 10: C1 -> Bad(11)
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 6 10] /Resources << /XObject << /Bad 11 0 R >> >>", ""),
			// 11: Bad
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 7 10] /Ref << /F (cycle-peer.pdf) /Page 0 >>", ""),
		))
		got, err := readReferenceXObjects(t.Context(), doc, refXObjectLimits{maxNodes: 1000, maxDepth: 10})
		if err != nil {
			t.Fatal(err)
		}
		foundBad := 0
		for _, f := range got.Forms {
			if f.RefState == RefXObjectRefPresent {
				foundBad++
			}
		}
		if foundBad != 1 || len(got.Gaps) != 0 {
			t.Fatalf("foundBad=%d gaps=%+v, want foundBad=1 and 0 gaps", foundBad, got.Gaps)
		}
	})
}

func TestReferenceXObjectsLongResourceNamePerformance(t *testing.T) {
	// A 256 KB resource name nested across 16 Form XObjects should hash once per
	// hop (fixed-size path token) rather than copying O(depth * len(name)) bytes.
	longName := strings.Repeat("A", 256*1024)
	const levels = 16
	objs := make([]string, 0, 3+levels)
	objs = append(objs,
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /%s 4 0 R >> >> >>", longName),
	)
	for i := range levels {
		if i+1 < levels {
			objs = append(objs, pdftest.Stream(fmt.Sprintf("/Type /XObject /Subtype /Form /BBox [0 0 %d 10] /Resources << /XObject << /%s %d 0 R >> >>", i+1, longName, 4+i+1), ""))
		} else {
			objs = append(objs, pdftest.Stream(fmt.Sprintf("/Type /XObject /Subtype /Form /BBox [0 0 %d 10] /Ref << /F (long.pdf) /Page 0 >>", i+1), ""))
		}
	}
	doc := openFactsDoc(t, refXObjPDF(objs...))
	got, err := doc.ReferenceXObjects(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Forms) != levels || len(got.Gaps) != 0 {
		t.Fatalf("forms=%d gaps=%+v, want %d forms and 0 gaps", len(got.Forms), got.Gaps, levels)
	}
	if got.Forms[levels-1].RefState != RefXObjectRefPresent {
		t.Fatalf("last form RefState=%v, want Present", got.Forms[levels-1].RefState)
	}
}

func TestReferenceXObjectsLargeDocumentBudget(t *testing.T) {
	// 5,000 pages with 5 link annotations each, with a clean variant and a variant
	// carrying a Reference XObject on the last page (page 5,000).
	const numPages = 5000
	build := func(lastPageRef bool) []byte {
		// 1=Catalog, 2=Pages, 3..5002=Pages, optional 5003=RefForm
		objs := make([]string, 0, 2+numPages+1)
		objs = append(objs, "<< /Type /Catalog /Pages 2 0 R >>")
		var kids []string
		for i := range numPages {
			kids = append(kids, fmt.Sprintf("%d 0 R", 3+i))
		}
		objs = append(objs, fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), numPages))
		const links = "<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] >> << /Type /Annot /Subtype /Link /Rect [0 0 10 10] >> << /Type /Annot /Subtype /Link /Rect [0 0 10 10] >> << /Type /Annot /Subtype /Link /Rect [0 0 10 10] >> << /Type /Annot /Subtype /Link /Rect [0 0 10 10] >>"
		for i := range numPages {
			if lastPageRef && i == numPages-1 {
				objs = append(objs, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [%s] /Resources << /XObject << /Last %d 0 R >> >> >>", links, 3+numPages))
			} else {
				objs = append(objs, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [%s] /Resources << >> >>", links))
			}
		}
		if lastPageRef {
			objs = append(objs, pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref << /F (last.pdf) /Page 0 >>", ""))
		}
		return refXObjPDF(objs...)
	}

	t.Run("5000 pages with 5 links each and Ref on last page fails without node-limit", func(t *testing.T) {
		doc := openFactsDoc(t, build(true))
		got, err := doc.ReferenceXObjects(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if got.Truncated || len(got.Gaps) != 0 {
			t.Fatalf("truncated=%t gaps=%+v, want clean traversal within budget", got.Truncated, got.Gaps)
		}
		if len(got.Forms) != 1 || got.Forms[0].Page != numPages || got.Forms[0].RefState != RefXObjectRefPresent {
			t.Fatalf("forms = %+v, want 1 failing form on page %d", got.Forms, numPages)
		}
	})

	t.Run("clean 5000 pages with 5 links each stays clean without node-limit", func(t *testing.T) {
		doc := openFactsDoc(t, build(false))
		got, err := doc.ReferenceXObjects(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if got.Truncated || len(got.Gaps) != 0 || len(got.Forms) != 0 {
			t.Fatalf("truncated=%t gaps=%+v forms=%d, want 0", got.Truncated, got.Gaps, len(got.Forms))
		}
	})
}

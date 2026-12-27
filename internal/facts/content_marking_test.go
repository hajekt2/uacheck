package facts_test

import (
	"bytes"
	"compress/zlib"
	"context"
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
)

// markingPDF builds a minimal classic-xref PDF with customizable catalog,
// structure tree, parent tree, page contents, resources, and extra objects.
// Object layout:
//
//	1: Catalog
//	2: Pages
//	3: StructTreeRoot (when structRoot != "")
//	4: Document StructElem (when structRoot != "")
//	5: Page 1
//	6: Page 1 Contents stream (or placeholder when pageContents == "")
//	7: P StructElem (when structRoot != "")
//	8+: extra objects
func markingPDF(
	content string,
	pageResExtra string,
	structRoot string,
	docKids string,
	elem7 string,
	pageExtra string,
	extraObjs ...string,
) []byte {
	catExtra := ""
	if structRoot != "" {
		catExtra = " /MarkInfo << /Marked true >> /StructTreeRoot 3 0 R"
	}
	contentsEntry := "/Contents 6 0 R"
	stream6 := pdftest.Stream("", content)
	if content == "<ABSENT>" {
		contentsEntry = ""
		stream6 = "null"
	} else if strings.HasPrefix(content, "<RAW>") {
		contentsEntry = strings.TrimPrefix(content, "<RAW>")
		stream6 = "null"
	}
	if structRoot == "" {
		structRoot = "null"
		docKids = "null"
		elem7 = "null"
	} else {
		docKids = "<< /Type /StructElem /S /Document /P 3 0 R /K " + docKids + " >>"
	}
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R" + catExtra + " >>",
		"<< /Type /Pages /Kids [5 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
		structRoot,
		docKids,
		fmt.Sprintf("<< /Type /Page /Parent 2 0 R %s %s /Resources << /Font << /F1 << /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >> >> %s >> >>", contentsEntry, pageExtra, pageResExtra),
		stream6,
		elem7,
	}
	objs = append(objs, extraObjs...)
	return pdftest.Serialize(objs)
}

func standardTaggedPDF(content, pageResExtra string, extraObjs ...string) []byte {
	return markingPDF(
		content,
		pageResExtra,
		"<< /Type /StructTreeRoot /K 4 0 R /ParentTree << /Nums [0 [7 0 R]] >> >>",
		"[7 0 R]",
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 5 0 R /K 0 >>",
		"/StructParents 0",
		extraObjs...,
	)
}

func TestContentMarkingCachingAndCancellation(t *testing.T) {
	data := standardTaggedPDF("/P << /MCID 0 >> BDC BT /F1 12 Tf (Hello) Tj ET EMC", "")
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := doc.ContentMarking(canceled); err == nil {
		t.Fatal("expected cancellation error")
	}

	// Zero cache poisoning: subsequent live call succeeds and caches.
	cm1, err := doc.ContentMarking(t.Context())
	if err != nil {
		t.Fatalf("after canceled call: %v", err)
	}
	if cm1.LeavesPassed != 1 || cm1.LeavesFailed != 0 || cm1.TaggedPassed != 1 {
		t.Fatalf("unexpected facts: %+v", cm1)
	}
	cm2, err := doc.ContentMarking(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if cm1 != cm2 {
		t.Fatal("expected cached *ContentMarking pointer")
	}
}

func TestContentMarkingEmptyAndAbsentContents(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content string
	}{
		{"absent-contents", "<ABSENT>"},
		{"empty-stream", ""},
		{"clip-and-state-only", "q 0 0 100 100 re W n 0 0 100 100 re W* n n 0.5 g BT /F1 12 Tf () Tj [100 -50 ()] TJ ET Q"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := standardTaggedPDF(tc.content, "")
			doc, err := facts.Open(t.Context(), data)
			if err != nil {
				t.Fatal(err)
			}
			cm, err := doc.ContentMarking(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if cm.LeavesPassed != 0 || cm.LeavesFailed != 0 || len(cm.UntaggedGaps) != 0 {
				t.Fatalf("%s: got %+v, want zero leaves and zero gaps", tc.name, cm)
			}
		})
	}
}

func TestContentMarkingLeafTypesAndTextModes(t *testing.T) {
	// Text (Tj, TJ, ', ", space-only, Tr 3 invisible, Tr 7 clip), path, image XObject, inline image, shading.
	content := strings.Join([]string{
		"BT /F1 12 Tf (Hello) Tj [(A) -10 (B)] TJ (Line) ' 0 0 (Quote) \" ( ) Tj 3 Tr (Hidden) Tj 7 Tr (Clip) Tj ET",
		"0 0 10 10 re f",
		"q 10 0 0 10 0 0 cm /Im0 Do Q",
		"q 10 0 0 10 0 0 cm BI /W 1 /H 1 /BPC 8 /CS /G /F /AHx ID 80> EI Q",
		"q 0 0 10 10 re W n /Sh0 sh Q",
	}, "\n")
	res := "/XObject << /Im0 8 0 R >> /Shading << /Sh0 << /ShadingType 2 /ColorSpace /DeviceRGB /Coords [0 0 10 0] /Function << /FunctionType 2 /Domain [0 1] /C0 [0 0 0] /C1 [1 1 1] /N 1 >> >> >>"
	img := pdftest.Stream("/Type /XObject /Subtype /Image /Width 1 /Height 1 /BitsPerComponent 8 /ColorSpace /DeviceGray", "\x80")

	data := markingPDF(content, res, "", "", "", "", img)
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	cm, err := doc.ContentMarking(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// 7 text ops + 1 path + 1 image + 1 inline image + 1 shading = 11 failures.
	if cm.LeavesFailed != 11 || cm.LeavesPassed != 0 || len(cm.UntaggedGaps) != 0 {
		t.Fatalf("got passed=%d failed=%d gaps=%+v, want failed=11", cm.LeavesPassed, cm.LeavesFailed, cm.UntaggedGaps)
	}
	byKind := map[facts.ContentLeafKind]int{}
	for _, u := range cm.Untagged {
		byKind[u.Kind] += u.Count
	}
	want := map[facts.ContentLeafKind]int{
		facts.ContentLeafText:        7,
		facts.ContentLeafPath:        1,
		facts.ContentLeafImage:       1,
		facts.ContentLeafInlineImage: 1,
		facts.ContentLeafShading:     1,
	}
	for k, w := range want {
		if byKind[k] != w {
			t.Errorf("kind %s count=%d, want %d", k, byKind[k], w)
		}
	}
}

func TestContentMarkingFormXObjectsAndOBJR(t *testing.T) {
	t.Run("form inherits outer artifact and tagged", func(t *testing.T) {
		form := pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 50 50]", "0 0 10 10 re f")
		content := "/Artifact BMC /Fm0 Do EMC /P << /MCID 0 >> BDC /Fm0 Do EMC /Fm0 Do"
		data := standardTaggedPDF(content, "/XObject << /Fm0 8 0 R >>", form)
		doc, err := facts.Open(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		cm, err := doc.ContentMarking(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if cm.LeavesPassed != 2 || cm.LeavesFailed != 1 || len(cm.Untagged) != 1 || cm.Untagged[0].FormRef == nil {
			t.Fatalf("unexpected form results: %+v", cm)
		}
	})

	t.Run("form with own StructParents and artifact", func(t *testing.T) {
		form := pdftest.Stream(
			"/Type /XObject /Subtype /Form /BBox [0 0 50 50] /StructParents 1",
			"/P << /MCID 0 >> BDC 0 0 10 10 re f EMC /Artifact BMC 20 0 10 10 re f EMC",
		)
		data := markingPDF(
			"/Fm0 Do",
			"/XObject << /Fm0 8 0 R >>",
			"<< /Type /StructTreeRoot /K 4 0 R /ParentTree << /Nums [0 [7 0 R] 1 [9 0 R]] >> >>",
			"[7 0 R 9 0 R]",
			"<< /Type /StructElem /S /P /P 4 0 R /Pg 5 0 R /K 0 >>",
			"/StructParents 0",
			form,
			"<< /Type /StructElem /S /Figure /Alt (box) /P 4 0 R /Pg 5 0 R /K << /Type /MCR /MCID 0 /Pg 5 0 R /Stm 8 0 R >> >>",
		)
		doc, err := facts.Open(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		cm, err := doc.ContentMarking(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if cm.LeavesPassed != 2 || cm.LeavesFailed != 0 || cm.ArtifactsPassed != 1 || cm.TaggedPassed != 1 {
			t.Fatalf("unexpected own-StructParents form facts: %+v", cm)
		}
	})

	t.Run("form tagged via StructParent OBJR outside and inside artifact", func(t *testing.T) {
		form := pdftest.Stream(
			"/Type /XObject /Subtype /Form /BBox [0 0 50 50] /StructParent 1",
			"0 0 10 10 re f /Artifact BMC 20 0 10 10 re f EMC",
		)
		data := markingPDF(
			"/Fm0 Do /Artifact BMC /Fm0 Do EMC",
			"/XObject << /Fm0 8 0 R >>",
			"<< /Type /StructTreeRoot /K 4 0 R /ParentTree << /Nums [1 9 0 R] >> >>",
			"[9 0 R]",
			"null",
			"/StructParents 0",
			form,
			"<< /Type /StructElem /S /Figure /Alt (form) /P 4 0 R /Pg 5 0 R /K << /Type /OBJR /Obj 8 0 R /Pg 5 0 R >> >>",
		)
		doc, err := facts.Open(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		cm, err := doc.ContentMarking(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		// 4 leaves all pass 01-005; the outer page Artifact passes 01-003 (passed=1) while
		// both inner Artifacts inside the OBJR-tagged Form fail 01-003 (failed=2);
		// 1st invocation passes 01-004, 2nd invocation sits inside outer Artifact (1 fail on 01-004).
		if cm.LeavesPassed != 4 || cm.LeavesFailed != 0 {
			t.Fatalf("01-005 counts: passed=%d failed=%d", cm.LeavesPassed, cm.LeavesFailed)
		}
		if cm.ArtifactsFailed != 2 || cm.ArtifactsPassed != 1 {
			t.Fatalf("01-003 counts: passed=%d failed=%d", cm.ArtifactsPassed, cm.ArtifactsFailed)
		}
		if cm.TaggedPassed != 1 || cm.TaggedFailed != 1 {
			t.Fatalf("01-004 counts: passed=%d failed=%d", cm.TaggedPassed, cm.TaggedFailed)
		}
	})

	t.Run("image tagged via StructParent OBJR", func(t *testing.T) {
		img := pdftest.Stream("/Type /XObject /Subtype /Image /Width 1 /Height 1 /BitsPerComponent 8 /ColorSpace /DeviceGray /StructParent 1", "\x80")
		data := markingPDF(
			"/Im0 Do /Artifact BMC /Im0 Do EMC",
			"/XObject << /Im0 8 0 R >>",
			"<< /Type /StructTreeRoot /K 4 0 R /ParentTree << /Nums [1 9 0 R] >> >>",
			"[9 0 R]",
			"null",
			"/StructParents 0",
			img,
			"<< /Type /StructElem /S /Figure /Alt (img) /P 4 0 R /Pg 5 0 R /K << /Type /OBJR /Obj 8 0 R /Pg 5 0 R >> >>",
		)
		doc, err := facts.Open(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		cm, err := doc.ContentMarking(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if cm.LeavesPassed != 2 || cm.LeavesFailed != 0 || cm.TaggedPassed != 1 || cm.TaggedFailed != 1 {
			t.Fatalf("unexpected image OBJR facts: %+v", cm)
		}
	})

	t.Run("form recursion cycle produces form-cycle gap without hanging", func(t *testing.T) {
		form := pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 50 50] /Resources << /XObject << /Fm0 8 0 R >> >>", "/Fm0 Do")
		data := standardTaggedPDF("/Fm0 Do", "/XObject << /Fm0 8 0 R >>", form)
		doc, err := facts.Open(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		cm, err := doc.ContentMarking(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(cm.UntaggedGaps) != 1 || cm.UntaggedGaps[0].Why != facts.WhyFormCycle {
			t.Fatalf("expected form-cycle gap, got %+v", cm.UntaggedGaps)
		}
	})
}

func TestContentMarkingMultiStreamAndCompatibility(t *testing.T) {
	// BDC opens in stream 8, content and BX/EX unknown op + EMC in stream 9.
	s8 := pdftest.Stream("", "/P << /MCID 0 >> BDC BT /F1 12 Tf")
	s9 := pdftest.Stream("", "BX 42 CustomUnknownOp EX (Hello) Tj ET EMC")
	data := markingPDF(
		"<RAW>/Contents [8 0 R 9 0 R]",
		"",
		"<< /Type /StructTreeRoot /K 4 0 R /ParentTree << /Nums [0 [7 0 R]] >> >>",
		"[7 0 R]",
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 5 0 R /K 0 >>",
		"/StructParents 0",
		s8, s9,
	)
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	cm, err := doc.ContentMarking(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if cm.LeavesPassed != 1 || cm.LeavesFailed != 0 || len(cm.UntaggedGaps) != 0 {
		t.Fatalf("unexpected multi-stream/BX facts: %+v", cm)
	}
}

func TestContentMarkingNamedPropertiesAndDetachedElement(t *testing.T) {
	t.Run("named Properties BDC resolves MCID", func(t *testing.T) {
		data := standardTaggedPDF("/P /MC0 BDC 0 0 10 10 re f EMC", "/Properties << /MC0 << /MCID 0 >> >>")
		doc, err := facts.Open(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		cm, err := doc.ContentMarking(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if cm.LeavesPassed != 1 || cm.LeavesFailed != 0 || cm.TaggedPassed != 1 {
			t.Fatalf("unexpected named-properties facts: %+v", cm)
		}
	})

	t.Run("detached StructElem in ParentTree does not count as tagged", func(t *testing.T) {
		data := markingPDF(
			"/P << /MCID 0 >> BDC 0 0 10 10 re f EMC",
			"",
			"<< /Type /StructTreeRoot /K 4 0 R /ParentTree << /Nums [0 [8 0 R]] >> >>",
			"[7 0 R]",
			"<< /Type /StructElem /S /P /P 4 0 R /Pg 5 0 R >>",
			"/StructParents 0",
			"<< /Type /StructElem /S /P /Pg 5 0 R >>", // missing /P -> detached!
		)
		doc, err := facts.Open(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		cm, err := doc.ContentMarking(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if cm.LeavesFailed != 1 || cm.LeavesPassed != 0 || cm.TaggedPassed != 0 {
			t.Fatalf("detached element counted as tagged: %+v", cm)
		}
	})

	t.Run("multi-level ParentTree Kids", func(t *testing.T) {
		data := markingPDF(
			"/P << /MCID 0 >> BDC 0 0 10 10 re f EMC",
			"",
			"<< /Type /StructTreeRoot /K 4 0 R /ParentTree << /Kids [8 0 R] >> >>",
			"[7 0 R]",
			"<< /Type /StructElem /S /P /P 4 0 R /Pg 5 0 R /K 0 >>",
			"/StructParents 0",
			"<< /Limits [0 0] /Nums [0 [7 0 R]] >>",
		)
		doc, err := facts.Open(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		cm, err := doc.ContentMarking(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if cm.LeavesPassed != 1 || cm.LeavesFailed != 0 {
			t.Fatalf("multi-level ParentTree failed: %+v", cm)
		}
	})
}

func TestContentMarkingPageCountMismatchPreservesFailures(t *testing.T) {
	// /Pages /Count 2 but only 1 page in /Kids -> PageCountMismatch == true.
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 2 /MediaBox [0 0 200 200] >>",
		"<< /Type /Page /Parent 2 0 R /Contents 4 0 R >>",
		pdftest.Stream("", "0 0 10 10 re f"),
	}
	doc, err := facts.Open(t.Context(), pdftest.Serialize(objs))
	if err != nil {
		t.Fatal(err)
	}
	if !doc.PDF.PageCountMismatch {
		t.Fatal("expected PageCountMismatch to be true")
	}
	cm, err := doc.ContentMarking(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if cm.LeavesFailed != 1 {
		t.Fatalf("expected proven failure preserved, got %+v", cm)
	}
	if len(cm.UntaggedGaps) != 1 || cm.UntaggedGaps[0].Why != facts.WhyPageTreeIncomplete {
		t.Fatalf("expected page-tree-incomplete gap, got %+v", cm.UntaggedGaps)
	}
}

func TestContentMarkingUnsupportedFilterPreservesOtherPages(t *testing.T) {
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 5 0 R] /Count 2 /MediaBox [0 0 200 200] >>",
		"<< /Type /Page /Parent 2 0 R /Contents 4 0 R >>",
		pdftest.Stream("/Filter /UnsupportedFilter", "rawbytes"),
		"<< /Type /Page /Parent 2 0 R /Contents 6 0 R >>",
		pdftest.Stream("", "0 0 10 10 re f"),
	}
	doc, err := facts.Open(t.Context(), pdftest.Serialize(objs))
	if err != nil {
		t.Fatal(err)
	}
	cm, err := doc.ContentMarking(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if cm.LeavesFailed != 1 || len(cm.Untagged) != 1 || cm.Untagged[0].Page != 2 {
		t.Fatalf("expected proven failure on page 2, got %+v", cm)
	}
	if len(cm.UntaggedGaps) != 1 || cm.UntaggedGaps[0].Page != 1 || cm.UntaggedGaps[0].Why != facts.WhyContentDecodeUnavailable {
		t.Fatalf("expected content-decode-unavailable gap on page 1, got %+v", cm.UntaggedGaps)
	}
}

func TestContentMarkingHugeStreamGroupsBounded(t *testing.T) {
	const n = 50_000
	content := "BT /F1 12 Tf " + strings.Repeat("(x) Tj ", n) + "ET"
	data := markingPDF(content, "", "", "", "", "")
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	cm, err := doc.ContentMarking(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if cm.LeavesFailed != n || len(cm.Untagged) != 1 || cm.Untagged[0].Count != n {
		t.Fatalf("expected 1 grouped entry of %d, got failed=%d groups=%+v", n, cm.LeavesFailed, cm.Untagged)
	}
}

func TestContentMarkingNilGuards(t *testing.T) {
	for _, tc := range []struct {
		name string
		doc  *facts.Document
	}{
		{"nil-document", nil},
		{"nil-pdf", &facts.Document{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cm, err := tc.doc.ContentMarking(t.Context())
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(cm.UntaggedGaps) != 1 || cm.UntaggedGaps[0].Why != facts.WhyUnreadable ||
				len(cm.ArtifactInTaggedGaps) != 1 || len(cm.TaggedInArtifactGaps) != 1 {
				t.Fatalf("expected unreadable gaps on all three rules, got %+v", cm)
			}
		})
	}
}

func TestContentMarkingAmbiguousPageTree(t *testing.T) {
	cases := []struct {
		name string
		objs []string
	}{
		{
			name: "duplicate-catalog-pages",
			objs: []string{
				"<< /Type /Catalog /Pages 2 0 R /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
				"<< /Type /Page /Parent 2 0 R /Contents 4 0 R >>",
				pdftest.Stream("", "0 0 10 10 re f"),
			},
		},
		{
			name: "duplicate-pages-count",
			objs: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 /Count 1 /MediaBox [0 0 200 200] >>",
				"<< /Type /Page /Parent 2 0 R /Contents 4 0 R >>",
				pdftest.Stream("", "0 0 10 10 re f"),
			},
		},
		{
			name: "duplicate-page-type",
			objs: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
				"<< /Type /Page /Type /Page /Parent 2 0 R /Contents 4 0 R >>",
				pdftest.Stream("", "0 0 10 10 re f"),
			},
		},
		{
			name: "leaf-page-has-kids",
			objs: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
				"<< /Type /Page /Parent 2 0 R /Kids [] /Contents 4 0 R >>",
				pdftest.Stream("", "0 0 10 10 re f"),
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := facts.Open(t.Context(), pdftest.Serialize(tc.objs))
			if err != nil {
				t.Fatal(err)
			}
			cm, err := doc.ContentMarking(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if cm.LeavesFailed != 1 {
				t.Fatalf("%s: expected proven failure preserved, got %+v", tc.name, cm)
			}
			if len(cm.UntaggedGaps) != 1 || cm.UntaggedGaps[0].Why != facts.WhyPageTreeIncomplete ||
				len(cm.ArtifactInTaggedGaps) != 1 || cm.ArtifactInTaggedGaps[0].Why != facts.WhyPageTreeIncomplete ||
				len(cm.TaggedInArtifactGaps) != 1 || cm.TaggedInArtifactGaps[0].Why != facts.WhyPageTreeIncomplete {
				t.Fatalf("%s: expected page-tree-incomplete on all 3 rules, got untagged=%+v art=%+v tag=%+v",
					tc.name, cm.UntaggedGaps, cm.ArtifactInTaggedGaps, cm.TaggedInArtifactGaps)
			}
		})
	}
}

func TestContentMarkingInlineImageFlateBudgetAcrossForms(t *testing.T) {
	// Build a small compressed Flate inline image (~4 KiB compressed, 4 MiB decoded)
	// inside one Form XObject, then invoke it 80 times (320 MiB > 256 MiB maxMarkingBytes).
	// The document-wide decode budget must stop decompression cleanly with WhyContentLimit.
	var zipped bytes.Buffer
	zw := zlib.NewWriter(&zipped)
	zeros := make([]byte, 4<<20)
	if _, err := zw.Write(zeros); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	formBody := "/Artifact BMC BI /W 2048 /H 2048 /BPC 8 /CS /G /F /Fl ID " + zipped.String() + " EI EMC"
	formObj := pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100]", formBody)
	// Trailing untagged text after the 80 Form invocations verifies that the
	// outer scanStream loop stops promptly once r.budgetHit is set instead of
	// continuing to scan remaining operators on the page.
	pageContent := strings.Repeat("/Fm0 Do\n", 80) + "BT /F1 12 Tf (after-budget) Tj ET\n"
	data := markingPDF(pageContent, "/XObject << /Fm0 8 0 R >>", "", "", "", "", formObj)
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	cm, err := doc.ContentMarking(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if cm.LeavesPassed >= 80 {
		t.Fatalf("inline image Flate decode bypassed document budget: LeavesPassed=%d (want < 80)", cm.LeavesPassed)
	}
	if cm.LeavesFailed != 0 || len(cm.Untagged) != 0 {
		t.Fatalf("outer scanStream kept scanning after budgetHit: LeavesFailed=%d Untagged=%+v", cm.LeavesFailed, cm.Untagged)
	}
	hasLimit := func(gaps []facts.ContentMarkingGap) bool {
		for _, g := range gaps {
			if g.Why == facts.WhyContentLimit {
				return true
			}
		}
		return false
	}
	if !hasLimit(cm.UntaggedGaps) || !hasLimit(cm.ArtifactInTaggedGaps) || !hasLimit(cm.TaggedInArtifactGaps) {
		t.Fatalf("expected WhyContentLimit on all 3 rules, got untagged=%+v art=%+v tag=%+v",
			cm.UntaggedGaps, cm.ArtifactInTaggedGaps, cm.TaggedInArtifactGaps)
	}
}

func TestContentMarkingIntermediateAncestorMalformedType(t *testing.T) {
	structRoot := "<< /Type /StructTreeRoot /K 4 0 R /ParentTree << /Nums [0 [7 0 R]] >> >>"
	elem7 := "<< /Type /StructElem /S /P /P 8 0 R /Pg 5 0 R /K 0 >>"
	badParent := "<< /Type 123 /P 3 0 R >>"
	data := markingPDF("/P << /MCID 0 >> BDC 0 0 10 10 re f EMC", "", structRoot, "[]", elem7, "/StructParents 0", badParent)
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	cm, err := doc.ContentMarking(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if cm.LeavesPassed != 0 || cm.LeavesFailed != 0 || len(cm.UntaggedGaps) != 1 || cm.UntaggedGaps[0].Why != facts.WhyWrongType {
		t.Fatalf("expected wrong-type gap for malformed intermediate /Type, got %+v", cm)
	}
}

func TestContentMarkingSharedPageContentsStreamCached(t *testing.T) {
	// 200 pages sharing one multi-Flate zero-output content stream must decode
	// the stream once and complete quickly without error or timeout.
	var layer1 bytes.Buffer
	w1 := zlib.NewWriter(&layer1)
	if err := w1.Close(); err != nil {
		t.Fatal(err)
	}
	var layer2 bytes.Buffer
	w2 := zlib.NewWriter(&layer2)
	if _, err := w2.Write(layer1.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := w2.Close(); err != nil {
		t.Fatal(err)
	}

	const numPages = 200
	var kids []string
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"", // placeholder for Pages
		pdftest.Stream("/Filter [/FlateDecode /FlateDecode]", layer2.String()),
	}
	for i := 0; i < numPages; i++ {
		ref := len(objs) + 1
		kids = append(kids, fmt.Sprintf("%d 0 R", ref))
		objs = append(objs, "<< /Type /Page /Parent 2 0 R /Contents 3 0 R >>")
	}
	objs[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d /MediaBox [0 0 200 200] >>", strings.Join(kids, " "), numPages)

	doc, err := facts.Open(t.Context(), pdftest.Serialize(objs))
	if err != nil {
		t.Fatal(err)
	}
	cm, err := doc.ContentMarking(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if cm.LeavesPassed != 0 || cm.LeavesFailed != 0 || len(cm.UntaggedGaps) != 0 {
		t.Fatalf("expected clean empty result on shared zero-output Flate stream, got %+v", cm)
	}
}

func TestContentMarkingDeepParentChainDirectEntriesFast(t *testing.T) {
	// 200-deep /Div chain with 3,000 direct ParentTree entries pointing to the
	// deepest /Div. Caching visited indirect ancestor refs makes every lookup O(1)
	// after the first walk instead of re-walking 200 /P links per entry.
	const (
		chainDepth    = 200
		directEntries = 3000
	)
	// Objects:
	// 1: Catalog
	// 2: Pages
	// 3: StructTreeRoot
	// 4: Page 1
	// 5: Page 1 Contents
	// 6..6+chainDepth-1: Div chain (6 has /P 3 0 R, ..., deepest has /P (deepest-1) 0 R)
	deepestObj := 5 + chainDepth
	var parentItems strings.Builder
	parentItems.WriteByte('[')
	var pageContent strings.Builder
	for i := 0; i < directEntries; i++ {
		fmt.Fprintf(&parentItems, "<< /Type /StructElem /S /P /P %d 0 R /Pg 4 0 R /K %d >> ", deepestObj, i)
		fmt.Fprintf(&pageContent, "/P << /MCID %d >> BDC 0 0 1 1 re f EMC\n", i)
	}
	parentItems.WriteByte(']')

	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /StructTreeRoot 3 0 R >>",
		"<< /Type /Pages /Kids [4 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
		fmt.Sprintf("<< /Type /StructTreeRoot /K 6 0 R /ParentTree << /Nums [0 %s] >> >>", parentItems.String()),
		"<< /Type /Page /Parent 2 0 R /StructParents 0 /Contents 5 0 R >>",
		pdftest.Stream("", pageContent.String()),
	}
	for i := 0; i < chainDepth; i++ {
		parentRef := 3
		if i > 0 {
			parentRef = 6 + i - 1
		}
		kids := "/K " + fmt.Sprintf("%d 0 R", 7+i)
		if i == chainDepth-1 {
			kids = "/K " + parentItems.String()
		}
		objs = append(objs, fmt.Sprintf("<< /Type /StructElem /S /Div /P %d 0 R %s >>", parentRef, kids))
	}

	doc, err := facts.Open(t.Context(), pdftest.Serialize(objs))
	if err != nil {
		t.Fatal(err)
	}
	cm, err := doc.ContentMarking(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if cm.LeavesPassed != directEntries || cm.LeavesFailed != 0 || len(cm.UntaggedGaps) != 0 {
		t.Fatalf("got passed=%d failed=%d gaps=%+v, want %d passed / 0 failed / 0 gaps",
			cm.LeavesPassed, cm.LeavesFailed, cm.UntaggedGaps, directEntries)
	}
}

func TestContentMarkingRawInlineImageBudget(t *testing.T) {
	// 1. Hostile repeated raw inline image in a Form XObject (64 KiB raw image
	//    invoked 10,000 times = 640 MiB > 512 MiB inline budget / 256 MiB decoded
	//    stream budget) must trip WhyContentLimit promptly.
	rawImg := strings.Repeat("\x00", 256*256) // 64 KiB raw DeviceGray image
	formBody := "/Artifact BMC BI /W 256 /H 256 /BPC 8 /CS /G ID " + rawImg + " EI EMC"
	formObj := pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100]", formBody)
	hostileContent := strings.Repeat("/Fm0 Do\n", 10000)
	doc, err := facts.Open(t.Context(), markingPDF(hostileContent, "/XObject << /Fm0 8 0 R >>", "", "", "", "", formObj))
	if err != nil {
		t.Fatal(err)
	}
	cm, err := doc.ContentMarking(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if cm.LeavesPassed >= 10000 {
		t.Fatalf("raw inline image bypassed budget: LeavesPassed=%d (want < 10000)", cm.LeavesPassed)
	}
	hasLimit := false
	for _, g := range cm.UntaggedGaps {
		if g.Why == facts.WhyContentLimit {
			hasLimit = true
		}
	}
	if !hasLimit {
		t.Fatalf("expected WhyContentLimit for repeated raw inline image, got gaps=%+v", cm.UntaggedGaps)
	}

	// 2. Legitimate repeated small inline logo (1 KiB raw image repeated 50 times)
	//    must stay cleanly decided without hitting the budget.
	smallImg := strings.Repeat("\x80", 32*32) // 1 KiB
	smallForm := pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 32 32]",
		"/Artifact BMC BI /W 32 /H 32 /BPC 8 /CS /G ID "+smallImg+" EI EMC")
	logoContent := strings.Repeat("/Fm0 Do\n", 50)
	logoDoc, err := facts.Open(t.Context(), markingPDF(logoContent, "/XObject << /Fm0 8 0 R >>", "", "", "", "", smallForm))
	if err != nil {
		t.Fatal(err)
	}
	logoCM, err := logoDoc.ContentMarking(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if logoCM.LeavesPassed != 50 || logoCM.LeavesFailed != 0 || len(logoCM.UntaggedGaps) != 0 {
		t.Fatalf("repeated small logo should stay decided: got %+v", logoCM)
	}
}

func TestContentMarkingDroppedGapsDeduplicatedPerPage(t *testing.T) {
	// 120 pages, each repeating an unreadable XObject 50 times.
	// The first 100 pages fill maxMarkingGaps; the remaining 20 pages must record
	// exactly 20 unique dropped gaps (not 20 * 50 = 1000).
	const (
		numPages = 120
		repeats  = 50
	)
	body := strings.Repeat("/Missing Do\n", repeats)
	var kids []string
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"", // placeholder for Pages
		pdftest.Stream("", body),
	}
	for i := 0; i < numPages; i++ {
		ref := len(objs) + 1
		kids = append(kids, fmt.Sprintf("%d 0 R", ref))
		objs = append(objs, "<< /Type /Page /Parent 2 0 R /Contents 3 0 R /Resources << /XObject << >> >> >>")
	}
	objs[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d /MediaBox [0 0 200 200] >>", strings.Join(kids, " "), numPages)

	doc, err := facts.Open(t.Context(), pdftest.Serialize(objs))
	if err != nil {
		t.Fatal(err)
	}
	cm, err := doc.ContentMarking(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	wantDropped := numPages - 100
	if len(cm.UntaggedGaps) != 100 || cm.UntaggedGapDrops != wantDropped {
		t.Fatalf("untagged gaps: len=%d drops=%d, want 100 and %d", len(cm.UntaggedGaps), cm.UntaggedGapDrops, wantDropped)
	}
	if len(cm.ArtifactInTaggedGaps) != 100 || cm.ArtifactInTaggedGapDrops != wantDropped {
		t.Fatalf("artifact gaps: len=%d drops=%d, want 100 and %d", len(cm.ArtifactInTaggedGaps), cm.ArtifactInTaggedGapDrops, wantDropped)
	}
	if len(cm.TaggedInArtifactGaps) != 100 || cm.TaggedInArtifactGapDrops != wantDropped {
		t.Fatalf("tagged gaps: len=%d drops=%d, want 100 and %d", len(cm.TaggedInArtifactGaps), cm.TaggedInArtifactGapDrops, wantDropped)
	}
}

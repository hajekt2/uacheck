package contrast

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/raster"
	"ua1.dev/uacheck/internal/rule"
)

func blankTestObjects(pageEntries, pagesEntries, content string, more ...string) []string {
	return append([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 " + pagesEntries + " >>",
		"<< /Type /Page /Parent 2 0 R " + pageEntries + " /Contents 4 0 R /Resources << /Font << /F1 5 0 R >>" +
			" /XObject << /Im0 8 0 R /Fm0 9 0 R >> /ExtGState << /GS0 << /ca 0.5 /BM /Multiply >> >>" +
			" /Shading << /Sh0 << /ShadingType 2 /ColorSpace /DeviceGray /Coords [0 0 100 0] /Extend [true true]" +
			" /Function << /FunctionType 2 /Domain [0 1] /C0 [0] /C1 [0.5] /N 1 >> >> >> >> >>",
		pdftest.Stream("", content),
		"<< /Type /Font /Subtype /TrueType /BaseFont /TestFont /FirstChar 65 /LastChar 65 /Widths [500] /FontDescriptor 6 0 R /Encoding /WinAnsiEncoding /ToUnicode 7 0 R >>",
		"<< /Type /FontDescriptor /FontName /TestFont /Flags 32 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 /MissingWidth 500 >>",
		pdftest.Stream("", asciiToUnicode()),
		pdftest.Stream("/Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8", "\x00"),
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << >>", "0 0 100 100 re f"),
	}, more...)
}

func blankTestPDF(pageEntries, pagesEntries, content string, more ...string) []byte {
	return pdftest.Serialize(blankTestObjects(pageEntries, pagesEntries, content, more...))
}

func inspectBlankPage(t *testing.T, data []byte) (got blankBitmap, isBlank bool, rendered raster.Bitmap) {
	t.Helper()
	ctx := t.Context()
	doc, err := pdf.Read(ctx, data)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	content, err := doc.ContentSyntaxWithoutTrace(ctx, nil)
	if err != nil {
		t.Fatalf("content: %v", err)
	}
	pages := raster.NewDocument(data)
	defer pages.Close()
	proj, gap := newPageReader(ctx, doc).projectPage(ctx, pages, doc.Pages[0], indexDecodedShows(content), &renderPageBudget{remaining: 100})
	if gap != "" || proj.render == nil {
		t.Fatalf("projectPage: gap %q", gap)
	}
	bm, gap := proj.render(ctx)
	if gap != "" {
		t.Fatalf("render: gap %q", gap)
	}
	rendered, err = pages.RenderPageTextOff(ctx, 0, 1)
	if err != nil {
		t.Fatalf("RenderPageTextOff: %v", err)
	}
	got, isBlank = bm.(blankBitmap)
	return got, isBlank, rendered
}

func TestBlankPageEqualsRenderedPage(t *testing.T) {
	const box = "/MediaBox [0 0 100 100]"
	const text = "BT /F1 12 Tf 1 0 0 1 10 40 Tm (A) Tj ET "
	for _, tc := range []struct{ name, page, pages, content string }{
		{"plain text", box, "", text},
		{"every markless operator", box, "", "q 1 0 0 1 0 0 cm /GS0 gs 5 w 1 J 1 j 3 M 1 i /Perceptual ri " +
			"0 g 0 G 1 0 0 rg 1 0 0 RG 0 0 0 1 k 0 0 0 1 K /DeviceGray cs /DeviceGray CS 0 sc 0 SC 0 scn 0 SCN " +
			"0 0 90 90 re W n 1 1 m 50 50 l 1 2 3 4 5 6 c 1 2 3 4 v 1 2 3 4 y h W* n " +
			"/P MP /P << /X 1 >> DP /P BMC EMC /P << /MCID 0 >> BDC " +
			"BT 1 Tc 1 Tw 90 Tz 14 TL 1 Ts 0 Tr /F1 12 Tf 10 60 Td 1 -1 TD T* (A) Tj [(A) 20 (A)] TJ (A) ' 1 1 (A) \" ET EMC Q"},
		{"text that clips", box, "", "BT /F1 12 Tf 7 Tr 1 0 0 1 10 40 Tm (A) Tj ET"},
		{"fractional media box", "/MediaBox [0 0 595.32 841.92]", "", text},
		{"offset fractional crop box", "/MediaBox [0 0 700 900] /CropBox [10.25 20.5 605.57 862.42]", "", text},
		{"negative origin", "/MediaBox [-50 -60.5 100 100]", "", text},
		{"inherited boxes", "", "/MediaBox [0 0 300 200] /CropBox [0 0 250 150]", text},
		{"link without appearance", box + " /Annots [<< /Type /Annot /Subtype /Link /Rect [5 5 95 95] /Border [0 0 9] /C [1 0 0] >>]", "", text},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, isBlank, rendered := inspectBlankPage(t, blankTestPDF(tc.page, tc.pages, tc.content))
			if !isBlank {
				t.Fatalf("expected blank-page shortcut, fell back to renderer")
			}
			if got.Width() != rendered.Width || got.Height() != rendered.Height {
				t.Fatalf("size %dx%d, rendered %dx%d", got.Width(), got.Height(), rendered.Width, rendered.Height)
			}
			for _, b := range rendered.RGB {
				if b != 0xff {
					t.Fatalf("rendered page is not pure white (saw byte %d)", b)
				}
			}
		})
	}
}

func TestPagesWithMarksDoNotUseBlankShortcut(t *testing.T) {
	const box = "/MediaBox [0 0 100 100]"
	const text = "BT /F1 12 Tf 1 0 0 1 10 40 Tm (A) Tj ET "
	for _, tc := range []struct{ name, page, content string }{
		{"filled rectangle", box, "0 g 0 0 10 10 re f " + text},
		{"shading", box, "/Sh0 sh " + text},
		{"image xobject", box, "q 10 0 0 10 0 0 cm /Im0 Do Q " + text},
		{"form xobject", box, "/Fm0 Do " + text},
		{"non-link annotation", box + " /Annots [<< /Type /Annot /Subtype /Text /Rect [5 5 20 20] >>]", text},
		{"link with appearance", box + " /Annots [<< /Type /Annot /Subtype /Link /Rect [5 5 20 20] /AP << /N 9 0 R >> >>]", text},
		{"crop box outside media box", "/MediaBox [0 0 100 100] /CropBox [-10 0 100 100]", text},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, isBlank, _ := inspectBlankPage(t, blankTestPDF(tc.page, "", tc.content))
			if isBlank {
				t.Fatalf("expected renderer fallback, used blank-page shortcut")
			}
		})
	}
}

func TestBlankShortcutSafetyGuards(t *testing.T) {
	const box = "/MediaBox [0 0 100 100]"
	const text = "BT /F1 12 Tf 1 0 0 1 10 40 Tm (A) Tj ET "

	hexContent := func(filterSpec string) []byte {
		objects := blankTestObjects(box, "", "")
		objects[3] = pdftest.Stream("/Filter "+filterSpec, hex.EncodeToString([]byte(text))+">")
		return pdftest.Serialize(objects)
	}

	t.Run("DecodeParms disables blank shortcut", func(t *testing.T) {
		if _, isBlank, _ := inspectBlankPage(t, hexContent("/ASCIIHexDecode")); !isBlank {
			t.Fatal("control without DecodeParms did not take blank shortcut")
		}
		if _, isBlank, _ := inspectBlankPage(t, hexContent("[/ASCIIHexDecode] /DecodeParms [null]")); isBlank {
			t.Fatal("DecodeParms present: took blank shortcut, want renderer fallback")
		}
	})

	t.Run("encrypted file disables blank shortcut", func(t *testing.T) {
		plain := blankTestPDF(box, "", text)
		if _, isBlank, _ := inspectBlankPage(t, plain); !isBlank {
			t.Fatal("unencrypted control did not take blank shortcut")
		}
		encrypted, err := pdftest.EncryptWithAESPasswords(t.Context(), plain, "", "owner")
		if err != nil {
			t.Fatalf("encrypt: %v", err)
		}
		if _, isBlank, _ := inspectBlankPage(t, encrypted); isBlank {
			t.Fatal("encrypted file took blank shortcut, want renderer fallback")
		}
	})

	t.Run("file over size limit disables blank shortcut", func(t *testing.T) {
		large := blankTestPDF(box, "", text, pdftest.Stream("", strings.Repeat("A", blankMaxFile)))
		if _, isBlank, _ := inspectBlankPage(t, large); isBlank {
			t.Fatal("file over blankMaxFile took blank shortcut, want renderer fallback")
		}
	})

	t.Run("unverified object scan disables blank shortcut", func(t *testing.T) {
		wrongOffset := blankTestPDF(box, "", text)
		image := bytes.Index(wrongOffset, []byte("\n8 0 obj"))
		if image < 0 {
			t.Fatal("image object marker not found")
		}
		wrongOffset = bytes.Replace(
			wrongOffset,
			fmt.Appendf(nil, "%010d 00000 n", image+1),
			fmt.Appendf(nil, "%010d 00000 n", image),
			1,
		)
		doc, err := pdf.Read(t.Context(), wrongOffset)
		if err != nil {
			t.Fatalf("read wrongOffset: %v", err)
		}
		if doc.Facts.XRefEntriesVerified {
			t.Fatal("expected unverified object scan for shifted xref offset")
		}
		if _, isBlank, _ := inspectBlankPage(t, wrongOffset); isBlank {
			t.Fatal("unverified object scan took blank shortcut, want renderer fallback")
		}
	})
}

func TestTextBelowCoveringImage(t *testing.T) {
	const sampleText = "BT /F1 12 Tf 10 50 Td (HI) Tj ET"
	const image = "/Type /XObject /Subtype /Image /Width 1 /Height 1 "
	const gray, scan = image + "/ColorSpace /DeviceGray /BitsPerComponent 8 ", " q 100 0 0 100 0 0 cm /X Do Q"
	const small, hundred = ".8 g BT /F2 .2 Tf .02 .5 Td (HI) Tj ET ", "/MediaBox [0 0 1 1] /UserUnit 100"

	for _, tc := range []struct {
		name, content, dict, resources, entries string
		counts, warns                           bool
	}{
		{name: "hidden", content: sampleText + scan},
		{name: "hidden by larger image", content: sampleText + " q 120 0 0 120 -9 -9 cm /X Do Q"},
		{name: "upside down image", content: sampleText + " q -100 0 0 -100 100 100 cm /X Do Q"},
		{name: "harmless graphics state", content: sampleText + " /G gs" + scan, resources: "/ExtGState << /G << /ca 1 /SMask /None /BM /Normal /OP false /op false >> >>"},
		{name: "text above image", content: scan + " " + sampleText, counts: true},
		{name: "image 0.49 short at left", content: sampleText + " q 99.51 0 0 100 0.49 0 cm /X Do Q"},
		{name: "clip 0.49 short at left", content: sampleText + " 0.49 0 99.51 100 re W n" + scan},
		{name: "image 0.51 short at left", content: sampleText + " q 99.49 0 0 100 0.51 0 cm /X Do Q", counts: true},
		{name: "clip 0.51 short at left", content: sampleText + " 0.51 0 99.49 100 re W n" + scan, counts: true},
		{name: "image 0.49 short at right", content: sampleText + " q 99.51 0 0 100 0 0 cm /X Do Q"},
		{name: "image 0.51 short at right", content: sampleText + " q 99.49 0 0 100 0 0 cm /X Do Q", counts: true},
		{name: "image 0.49 short at bottom", content: sampleText + " q 100 0 0 99.51 0 0.49 cm /X Do Q"},
		{name: "image 0.51 short at bottom", content: sampleText + " q 100 0 0 99.49 0 0.51 cm /X Do Q", counts: true},
		{name: "image 0.49 short at top", content: sampleText + " q 100 0 0 99.51 0 0 cm /X Do Q"},
		{name: "image 0.51 short at top", content: sampleText + " q 100 0 0 99.49 0 0 cm /X Do Q", counts: true},
		{name: "slanted letter", content: ".8 g BT /F2 36 Tf 40 50 Td (f) Tj ET q 51 0 0 100 0 0 cm /X Do Q", counts: true, warns: true},
		{name: "thick outline", content: ".8 G 10 w BT /F2 24 Tf 1 Tr 40 50 Td (HI) Tj ET q 60 0 0 100 40 0 cm /X Do Q", counts: true, warns: true},
		{name: "text set backwards", content: ".8 g BT /F2 24 Tf -15 Tc 60 50 Td (III) Tj ET q 52 0 0 100 48 0 cm /X Do Q", counts: true, warns: true},
		{name: "rotated image", content: sampleText + " q 60 60 -60 60 50 0 cm /X Do Q", counts: true},
		{name: "transparent image", content: sampleText + scan, dict: "/SMask 9 0 R", counts: true},
		{name: "stencil image", content: sampleText + scan, dict: "/ImageMask true", counts: true},
		{name: "image in optional layer", content: sampleText + " /OC /L BDC" + scan + " EMC", counts: true},
		{name: "transparent graphics state", content: sampleText + " /G gs" + scan, resources: "/ExtGState << /G << /ca 0.5 >> >>", counts: true},
		{name: "overprint enabled", content: sampleText + " /G gs" + scan, resources: "/ExtGState << /G << /op true >> >>", counts: true},
		{name: "spot colour image", content: sampleText + scan, dict: "/ColorSpace [/Separation /Black /DeviceGray << /FunctionType 2 /Domain [0 1] /N 1 >>]"},
		{name: "Separation None image", content: sampleText + scan, dict: "/ColorSpace [/Separation /None /DeviceGray << /FunctionType 2 /Domain [0 1] /N 1 >>]", counts: true, warns: true},
		{name: "JPXDecode without ColorSpace", content: sampleText + scan, dict: "/NoColorSpace 1 /Filter /JPXDecode"},
		{name: "image on UserUnit page", content: small + "q .6 0 0 1 .4 0 cm /X Do Q", entries: hundred, counts: true, warns: true},
		{name: "full image on UserUnit page", content: small + "q 1 0 0 1 0 0 cm /X Do Q", entries: hundred},
		{name: "clipped image", content: sampleText + " 0 0 100 55 re W n" + scan, counts: true},
		{name: "clipped by text", content: sampleText + " BT 7 Tr ET" + scan, counts: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dict := gray
			if strings.Contains(tc.dict, "ImageMask") {
				dict = image
			}
			if strings.Contains(tc.dict, "ColorSpace") {
				dict = image + "/BitsPerComponent 8 "
			}
			data := twoPagePDF("0 g", tc.content, "/XObject << /X 11 0 R >> "+tc.resources, tc.entries,
				"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Oblique /Encoding /WinAnsiEncoding /ToUnicode 10 0 R >>",
				pdftest.Stream("", asciiToUnicode()), pdftest.Stream(dict+tc.dict, "\xff"), "/Separation")
			res := runContrast(t, data)
			if res.Counts.Passed == 0 {
				t.Fatalf("no pass for page 1: %+v", res)
			}
			gotCounts := res.Counts.Passed > 1 || res.Counts.Warned > 0 || res.Outcome == rule.OutcomeUndecided
			if gotCounts != tc.counts {
				t.Errorf("counted=%v (%s %+v), want %v", gotCounts, res.Outcome, res.Counts, tc.counts)
			}
			if tc.warns && (res.Outcome != rule.OutcomeWarn || res.Counts.Warned == 0) {
				t.Errorf("got %s %+v, want warning", res.Outcome, res.Counts)
			}
		})
	}
}

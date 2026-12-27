package raster

import (
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// manyPagePDF returns a file whose page i shows its own grey fill and own text.
// Every page also shares one content stream, one resource dictionary and one form
// with text, so a change that leaks from one page into the document changes the
// others. extra replaces the own content of the pages it names.
func manyPagePDF(pages int, extra map[int]string) []byte {
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"", // the page tree, filled in below
		"<< /Font << /F1 4 0 R >> /XObject << /Fm1 5 0 R >> >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		streamObject("<< /Type /XObject /Subtype /Form /BBox [0 0 200 200] /Resources << /Font << /F1 4 0 R >> >> ",
			"0 0 1 rg 60 60 30 30 re f BT /F1 24 Tf 0 g 1 0 0 1 20 100 Tm (Form text) Tj ET 1 0 0 rg 100 60 30 30 re f"),
		streamObject("<< ", "0 1 0 rg 10 10 30 30 re f BT /F1 12 Tf 0 g 1 0 0 1 10 150 Tm (Shared) Tj ET /Fm1 Do"),
	}
	var kids strings.Builder
	for page := 0; page < pages; page++ {
		content, ok := extra[page]
		if !ok {
			content = fmt.Sprintf("q %.3f g 0 0 200 200 re f Q BT /F1 12 Tf 1 0 0 1 20 180 Tm (Page %d) Tj ET", 1-float64(page%50)/100, page)
		}
		number := len(objects) + 1
		fmt.Fprintf(&kids, "%d 0 R ", number)
		objects = append(objects,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources 3 0 R /Contents [%d 0 R 6 0 R] >>", number+1),
			streamObject("<< ", content))
	}
	objects[1] = fmt.Sprintf("<< /Type /Pages /Count %d /Kids [%s] >>", pages, kids.String())
	return assemble(objects)
}

// limitOpen lowers the limits of one open document for the test.
func limitOpen(t *testing.T, pages, objects int) {
	t.Helper()
	savedPages, savedObjects := pagesPerOpen, objectsPerOpen
	t.Cleanup(func() { pagesPerOpen, objectsPerOpen = savedPages, savedObjects })
	pagesPerOpen, objectsPerOpen = pages, objects
}

// openDocument returns a Document that the test's cleanup closes.
func openDocument(t *testing.T, pdf []byte) *Document {
	t.Helper()
	document := NewDocument(pdf)
	t.Cleanup(document.Close)
	return document
}

func requireRender(t *testing.T, document *Document, pageIndex int) Bitmap {
	t.Helper()
	bitmap, err := document.RenderPageTextOff(t.Context(), pageIndex, 1)
	if err != nil {
		t.Fatalf("page %d: %v", pageIndex, err)
	}
	return bitmap
}

// TestDocumentPagesMatchPagesOpenedAlone renders every page from one document,
// across a reopen, and compares each with a render from a document opened for that
// page alone. Rendering the pages must also leave the document as it was: a page
// rendered again with its text still shows all of it.
func TestDocumentPagesMatchPagesOpenedAlone(t *testing.T) {
	const pages = 12
	limitOpen(t, 7, objectsPerOpen)
	pdf := manyPagePDF(pages, nil)
	shared := make([]Bitmap, pages)
	document := openDocument(t, pdf)
	for index := range shared {
		shared[index] = requireRender(t, document, index)
	}
	withText, err := document.renderPage(t.Context(), pages-1, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	document.Close()

	for index := range shared {
		alone, err := renderTextOff(pdf, index, 1)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(shared[index].RGB, alone.RGB) {
			t.Errorf("page %d differs from the same page of a document opened for it alone", index)
		}
	}
	alone, err := renderOnce(t.Context(), pdf, pages-1, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(alone.RGB, shared[pages-1].RGB) {
		t.Fatal("the page shows no text, so it cannot test that the text is still there")
	}
	if !bytes.Equal(withText.RGB, alone.RGB) {
		t.Error("rendering without text removed text from the open document")
	}
}

// TestDocumentIsOpenedOncePerLimit counts how often a document is opened: once for
// all pages inside the limits, and again after either limit.
func TestDocumentIsOpenedOncePerLimit(t *testing.T) {
	const pages = 100
	pdf := manyPagePDF(pages, nil)
	// Each page visits eight objects: its own fill and text, the shared fill,
	// text and form, and the three objects of the form.
	for _, test := range []struct {
		name                string
		pagesLimit, objects int
		opens               int
	}{
		{"inside both limits", 1000, 100_000, 1},
		{"page limit", 40, 100_000, 3},
		{"object limit", 1000, 8 * 25, 4},
	} {
		t.Run(test.name, func(t *testing.T) {
			limitOpen(t, test.pagesLimit, test.objects)
			document := openDocument(t, pdf)
			opens := 0
			for index := 0; index < pages; index++ {
				previous := document.document
				requireRender(t, document, index)
				if document.document != previous {
					opens++
				}
			}
			if opens != test.opens {
				t.Fatalf("%d pages opened the document %d times, want %d", pages, opens, test.opens)
			}
		})
	}
}

// TestDocumentRecoversAfterDeadline interrupts one page of an open document. The
// interrupted worker must be gone, and the next page must render from a new one.
func TestDocumentRecoversAfterDeadline(t *testing.T) {
	pdf := manyPagePDF(3, map[int]string{1: strings.Repeat("0 0 200 200 re f\n", 500000)})
	document := openDocument(t, pdf)
	requireRender(t, document, 0)
	interrupted := document.instance.GetImplementation()

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := document.RenderPageTextOff(ctx, 1, 1); !errors.Is(err, ErrRenderDeadline) {
		t.Fatalf("busy page: %v, want ErrRenderDeadline", err)
	}
	if document.instance != nil {
		t.Fatal("the document kept the interrupted worker")
	}
	got := requireRender(t, document, 2)
	if document.instance.GetImplementation() == interrupted {
		t.Fatal("the next page reused the interrupted worker")
	}
	document.Close()
	want, err := renderTextOff(pdf, 2, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.RGB, want.RGB) {
		t.Fatal("the page after the interrupted one differs from the same page opened alone")
	}
}

// TestDocumentRecoversAfterFailedPage renders on after a page that does not exist.
func TestDocumentRecoversAfterFailedPage(t *testing.T) {
	document := openDocument(t, manyPagePDF(2, nil))
	requireRender(t, document, 0)
	if _, err := document.RenderPageTextOff(t.Context(), 99, 1); err == nil || errors.Is(err, ErrRenderDeadline) {
		t.Fatalf("missing page: %v, want a load error", err)
	}
	requireRender(t, document, 1)
}

// TestDocumentRetriesAPageInANewWorker breaks the held worker between two pages.
// A page must not fail for a state that an earlier page left behind.
func TestDocumentRetriesAPageInANewWorker(t *testing.T) {
	document := openDocument(t, manyPagePDF(2, nil))
	requireRender(t, document, 0)
	if err := document.instance.Kill(); err != nil {
		t.Fatal(err)
	}
	requireRender(t, document, 1)
}

// TestDocumentKeepsItsWorkerWhenTheContextIsSpent proves that a call which never
// reaches the guest does not cost the open document.
func TestDocumentKeepsItsWorkerWhenTheContextIsSpent(t *testing.T) {
	document := openDocument(t, manyPagePDF(2, nil))
	requireRender(t, document, 0)
	opened := document.document
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := document.RenderPageTextOff(ctx, 1, 1); !errors.Is(err, ErrRenderDeadline) {
		t.Fatalf("cancelled context: %v, want ErrRenderDeadline", err)
	}
	requireRender(t, document, 1)
	if document.document != opened {
		t.Fatal("the cancelled call discarded the open document")
	}
}

// blackImagePDF returns a file whose last page is pageWidth points wide and painted
// all over with a black image of width by height pixels. Every page uses a graphics
// state with an array of numbers, which stays in the guest while the document is
// open.
func blackImagePDF(pages, numbers, pageWidth, width, height int) []byte {
	var image bytes.Buffer
	writer := zlib.NewWriter(&image)
	_, _ = writer.Write(make([]byte, width*height*3)) // a bytes.Buffer never fails
	_ = writer.Close()
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"", // the page tree, filled in below
		streamObject(fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width %d /Height %d /BitsPerComponent 8 /ColorSpace /DeviceRGB /Filter /FlateDecode ", width, height), image.String()),
	}
	numberArray := strings.Repeat("0 ", numbers)
	var kids strings.Builder
	for page := 0; page < pages; page++ {
		content := "/G gs"
		if page == pages-1 {
			content = fmt.Sprintf("/G gs q %d 0 0 200 0 0 cm /I Do Q", pageWidth)
		}
		number := len(objects) + 1
		fmt.Fprintf(&kids, "%d 0 R ", number)
		objects = append(objects,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %d 200] /Resources << /ExtGState << /G %d 0 R >> /XObject << /I 3 0 R >> >> /Contents %d 0 R >>", pageWidth, number+2, number+1),
			streamObject("<< ", content),
			"<< /Type /ExtGState /Numbers ["+numberArray+"] >>")
	}
	objects[1] = fmt.Sprintf("<< /Type /Pages /Count %d /Kids [%s] >>", pages, kids.String())
	return assemble(objects)
}

// limitMemory restarts the pool with a lower guest memory limit for the test.
func limitMemory(t *testing.T, pages uint32) {
	t.Helper()
	original := memoryLimitPages
	restart := func(limit uint32) {
		if err := Close(); err != nil {
			t.Error(err)
		}
		memoryLimitPages = limit
	}
	restart(pages)
	t.Cleanup(func() { restart(original) })
}

// TestDocumentPageKeepsItsImageWhenEarlierPagesFillTheMemory leaves too little guest
// memory for the image of the last page. PDFium then paints a white page and
// reports success, so the page must come from a new worker.
func TestDocumentPageKeepsItsImageWhenEarlierPagesFillTheMemory(t *testing.T) {
	const pages = 8
	limitMemory(t, 512) // 32 MiB
	pdf := blackImagePDF(pages, 60_000, 200, 2400, 2400)
	document := openDocument(t, pdf)
	for index := 0; index < pages-1; index++ {
		requireRender(t, document, index)
	}
	filled := document.instance
	shared := requireRender(t, document, pages-1)
	if !filled.outOfMemory() {
		t.Fatal("the earlier pages left enough memory, so the test proves nothing")
	}
	if document.instance == filled {
		t.Fatal("the page came from the worker that ran out of memory")
	}
	document.Close()
	alone, err := renderTextOff(pdf, pages-1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(shared.RGB, alone.RGB) {
		t.Error("the page differs from the same page of a document opened for it alone")
	}
	requireFlatRGB(t, "the page with the black image", shared.RGB, 0)
}

// TestPageWithoutMemoryForItsImageIsAnError renders pages whose image never gets the
// memory it needs. A new worker cannot help, so the page must be an error and not a
// white bitmap, and the worker must not serve the next document.
func TestPageWithoutMemoryForItsImageIsAnError(t *testing.T) {
	for _, test := range []struct {
		name                      string
		limit                     uint32
		pages, numbers, pageWidth int
		imageWidth, imageHeight   int
	}{
		{"one page fills the memory limit", 512, 1, 400_000, 200, 2400, 2400},
		// PDFium asks for image rows x page width x 3 bytes to shrink an image:
		// here just under 2 GiB, which exceeds the maximum of the module itself.
		{"one request above the module maximum", defaultMemoryLimitPages, 1, 0, 5440, 10, 131071},
		{"the same after other pages", defaultMemoryLimitPages, 3, 100_000, 5440, 10, 131071},
	} {
		t.Run(test.name, func(t *testing.T) {
			limitMemory(t, test.limit)
			document := openDocument(t, blackImagePDF(test.pages, test.numbers, test.pageWidth, test.imageWidth, test.imageHeight))
			for index := 0; index < test.pages-1; index++ {
				requireRender(t, document, index)
			}
			_, err := document.RenderPageTextOff(t.Context(), test.pages-1, 1)
			if !errors.Is(err, errOutOfMemory) {
				t.Fatalf("page without memory for its image: %v, want errOutOfMemory", err)
			}
			if document.instance != nil {
				t.Fatal("the document kept the worker that ran out of memory")
			}
			requireRecordedRender(t, loadFixtures(t)[0])
		})
	}
	// Control: the same wide page with fewer image rows gets its memory.
	bitmap, err := renderTextOff(blackImagePDF(1, 0, 5440, 10, 1000), 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	requireFlatRGB(t, "the wide page with a smaller image", bitmap.RGB, 0)
}

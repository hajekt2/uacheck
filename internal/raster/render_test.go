package raster

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/klippa-app/go-pdfium/requests"
)

// The eight synthetic contrast fixtures are built from the vectors' own object lists.
const vectorsPath = "testdata/rendering-contrast/vectors.json"

// recordedPage is what PDFium painted for one fixture without its text: the
// SHA-256 of the page as an RGB buffer, at scale 1 and 2. Every fixture paints
// one flat colour, so the digest pins the whole page.
type recordedPage struct {
	colour byte
	scale1 string
	scale2 string
}

var recorded = map[string]recordedPage{
	"fill-low-contrast":           {colour: 128, scale1: "2b726c12c47298db727ae2a23df345a8aa3d59130997ecdb4b50202d83f20cf6", scale2: "f8ceb9e2156f1950bb199dcca91943197096e45704c0fcac30544695495338d8"},
	"stroke-differs-from-fill":    {colour: 32, scale1: "1855beb585c9ae3cd1b61cc2cb2aaedc1544a4029e63d3595c4cd1c235f6b711", scale2: "107a0a08693a757c4d13fba6493a8202729b588b644c449164cee304a1305f14"},
	"invisible-render-mode-three": {colour: 128, scale1: "2b726c12c47298db727ae2a23df345a8aa3d59130997ecdb4b50202d83f20cf6", scale2: "f8ceb9e2156f1950bb199dcca91943197096e45704c0fcac30544695495338d8"},
	"clip-fill-render-mode-four":  {colour: 128, scale1: "2b726c12c47298db727ae2a23df345a8aa3d59130997ecdb4b50202d83f20cf6", scale2: "f8ceb9e2156f1950bb199dcca91943197096e45704c0fcac30544695495338d8"},
	"artifact-marked-text":        {colour: 128, scale1: "2b726c12c47298db727ae2a23df345a8aa3d59130997ecdb4b50202d83f20cf6", scale2: "f8ceb9e2156f1950bb199dcca91943197096e45704c0fcac30544695495338d8"},
	"off-page-text":               {colour: 128, scale1: "2b726c12c47298db727ae2a23df345a8aa3d59130997ecdb4b50202d83f20cf6", scale2: "f8ceb9e2156f1950bb199dcca91943197096e45704c0fcac30544695495338d8"},
	"whitespace-run":              {colour: 128, scale1: "2b726c12c47298db727ae2a23df345a8aa3d59130997ecdb4b50202d83f20cf6", scale2: "f8ceb9e2156f1950bb199dcca91943197096e45704c0fcac30544695495338d8"},
	"origin-shifted-page":         {colour: 128, scale1: "2b726c12c47298db727ae2a23df345a8aa3d59130997ecdb4b50202d83f20cf6", scale2: "f8ceb9e2156f1950bb199dcca91943197096e45704c0fcac30544695495338d8"},
}

// contrastFixture is one synthetic one-page document.
type contrastFixture struct {
	ID     string
	PDF    []byte
	Object []string
}

// assemble writes the classic cross-reference file the object lists
// describe: header, objects 1..N, xref, trailer.
func assemble(objects []string) []byte {
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n% synthetic test page\n")
	offsets := make([]int, 0, len(objects))
	for index, object := range objects {
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", index+1, object)
	}
	xref := out.Len()
	size := len(objects) + 1
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", size)
	for _, offset := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", size, xref)
	return out.Bytes()
}

// loadFixtures reads the vectors, checks every built pdf_sha256, and returns the
// eight fixtures in file order.
func loadFixtures(t *testing.T) []contrastFixture {
	t.Helper()
	data, err := os.ReadFile(vectorsPath)
	if err != nil {
		t.Fatalf("read vectors: %v", err)
	}
	var pack struct {
		Cases []struct {
			ID        string   `json:"id"`
			Objects   []string `json:"objects"`
			PDFSHA256 string   `json:"pdf_sha256"`
		} `json:"pdf_cases"`
	}
	if err := json.Unmarshal(data, &pack); err != nil {
		t.Fatalf("decode vectors: %v", err)
	}
	if len(pack.Cases) != len(recorded) {
		t.Fatalf("the vectors have %d PDF cases, want the eight contrast fixtures", len(pack.Cases))
	}
	fixtures := make([]contrastFixture, 0, len(pack.Cases))
	for _, item := range pack.Cases {
		pdf := assemble(item.Objects)
		if got := digest(pdf); got != item.PDFSHA256 {
			t.Fatalf("%s: built %s, want pdf_sha256 %s", item.ID, got, item.PDFSHA256)
		}
		if _, ok := recorded[item.ID]; !ok {
			t.Fatalf("%s has no recorded measurement", item.ID)
		}
		fixtures = append(fixtures, contrastFixture{ID: item.ID, PDF: pdf, Object: item.Objects})
	}
	return fixtures
}

// TestRenderPageTextOffMatchesRecordedMeasurement builds the eight synthetic
// fixtures, renders each at scale 1 and 2, and compares the whole-page RGB
// buffer with the recorded PDFium measurement.
func TestRenderPageTextOffMatchesRecordedMeasurement(t *testing.T) {
	for _, fixture := range loadFixtures(t) {
		want := recorded[fixture.ID]
		for _, scale := range []float64{1, 2} {
			size := int(200 * scale)
			bitmap, err := renderTextOff(fixture.PDF, 0, scale)
			if err != nil {
				t.Fatalf("%s at scale %v: %v", fixture.ID, scale, err)
			}
			if bitmap.Width != size || bitmap.Height != size {
				t.Fatalf("%s at scale %v: %dx%d, want %dx%d", fixture.ID, scale, bitmap.Width, bitmap.Height, size, size)
			}
			if len(bitmap.RGB) != size*size*3 {
				t.Fatalf("%s at scale %v: RGB holds %d bytes, want %d", fixture.ID, scale, len(bitmap.RGB), size*size*3)
			}
			wantDigest := want.scale1
			if scale == 2 {
				wantDigest = want.scale2
			}
			if got := digest(bitmap.RGB); got != wantDigest {
				t.Fatalf("%s at scale %v: RGB digest %s, want the recorded %s", fixture.ID, scale, got, wantDigest)
			}
			for pixel := 0; pixel < size*size; pixel++ {
				for channel := 0; channel < 3; channel++ {
					if got := bitmap.RGB[pixel*3+channel]; got != want.colour {
						t.Fatalf("%s at scale %v: pixel %d channel %d is %d, want the recorded %d", fixture.ID, scale, pixel, channel, got, want.colour)
					}
				}
			}
		}
	}
}

// TestRenderRemovesTextLikeTheTextOperatorDoes is the equivalence check: a page
// with the text-showing operators stripped from its content stream renders the
// same as the same page with its text objects removed. It fails when the page
// object removal breaks.
func TestRenderRemovesTextLikeTheTextOperatorDoes(t *testing.T) {
	for _, fixture := range loadFixtures(t) {
		requireMatchesStrippedReference(t, fixture.Object, fixture.ID)
	}
}

// TestRenderRemovesEveryTextObject covers pages where text is not a single last
// object. Removing shifts the objects after the removed one, so a forward loop
// skips objects and finally fails; the synthetic fixtures cannot show that because
// each holds one text object, last.
func TestRenderRemovesEveryTextObject(t *testing.T) {
	form := "q 0 0 200 200 re f Q\n" +
		"BT /F1 12 Tf 0 g 1 0 0 1 20 150 Tm (F1) Tj (F2) Tj (F3) Tj ET\n" +
		"0 0 100 100 re f"
	cases := []struct {
		name    string
		content string
		form    string
	}{
		{"two text objects in one block", "q 0 0 200 200 re f Q\nBT /F1 12 Tf 0 g 1 0 0 1 20 150 Tm (First) Tj (Second) Tj ET", ""},
		{"three text objects, then a rect", "q 0 0 200 200 re f Q\nBT /F1 12 Tf 0 g 1 0 0 1 20 150 Tm (A) Tj (B) Tj (C) Tj ET\nq 0 0 40 40 re f Q", ""},
		{"text first, then a rect", "BT /F1 12 Tf 0 g 1 0 0 1 20 150 Tm (Owned) Tj ET\nq 0 0 200 200 re f Q", ""},
		{"text between two rects", "q 0 0 200 200 re f Q\nBT /F1 12 Tf 0 g 1 0 0 1 20 150 Tm (Owned) Tj ET\n0 0 200 200 re f", ""},
		{"two text blocks after a rect", "q 0 0 200 200 re f Q\nBT /F1 12 Tf 0 g 1 0 0 1 20 150 Tm (A) Tj ET\nBT /F1 12 Tf 0 g 1 0 0 1 20 100 Tm (B) Tj ET", ""},
		{"page text around a form with three text objects and two rects", "BT /F1 12 Tf 0 g 1 0 0 1 10 180 Tm (Before) Tj ET\n/Fm1 Do\nBT /F1 12 Tf 0 g 1 0 0 1 10 10 Tm (After) Tj ET", form},
	}
	for _, test := range cases {
		requireMatchesStrippedReference(t, authoredPage(test.content, test.form), test.name)
	}
}

// TestGuestCannotSeeHostFiles proves the sandbox has no host directory mounted:
// with a nil FSConfig the binding mounts the host root into the guest, and the
// guest can then open host files by path.
func TestGuestCannotSeeHostFiles(t *testing.T) {
	fixtures := loadFixtures(t)
	path := filepath.Join(t.TempDir(), "host.pdf")
	if err := os.WriteFile(path, fixtures[0].PDF, 0o600); err != nil {
		t.Fatalf("write host file: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), defaultRenderDeadline)
	defer cancel()
	instance, err := getInstance(ctx)
	if err != nil {
		t.Fatalf("claim worker: %v", err)
	}
	defer instance.Close()
	_, err = instance.OpenDocument(&requests.OpenDocument{FilePath: &path})
	if err == nil {
		t.Fatal("the wasm guest opened a host path: the sandbox still mounts the host filesystem")
	}
	if runtime.GOOS == "windows" {
		// The WASM binding rejects Windows volume paths before reaching WASI,
		// so also verify the volume-stripped POSIX path fails inside the guest.
		posixPath := filepath.ToSlash(strings.TrimPrefix(path, filepath.VolumeName(path)))
		_, err = instance.OpenDocument(&requests.OpenDocument{FilePath: &posixPath})
		if err == nil {
			t.Fatalf("the wasm guest opened %q: the sandbox still mounts the host filesystem", posixPath)
		}
	}
	if !strings.Contains(err.Error(), "unable to read file") {
		t.Fatalf("guest failed with %q, want the empty-filesystem \"unable to read file\" error", err)
	}

	// Control: the same bytes open when they come from memory, so the failure
	// above is the empty filesystem and not a broken fixture or worker.
	pdf := bytes.Clone(fixtures[0].PDF)
	document, err := instance.OpenDocument(&requests.OpenDocument{File: &pdf})
	if err != nil {
		t.Fatalf("open the same bytes from memory: %v", err)
	}
	if _, err := instance.FPDF_CloseDocument(&requests.FPDF_CloseDocument{Document: document.Document}); err != nil {
		t.Fatalf("close the in-memory document: %v", err)
	}
}

func TestRenderMemoryLimitAndRecovery(t *testing.T) {
	if err := Close(); err != nil {
		t.Fatal(err)
	}
	original := memoryLimitPages
	memoryLimitPages = 1024 // 64 MiB: enough to start PDFium, not a 256-MB bitmap.
	t.Cleanup(func() {
		if err := Close(); err != nil {
			t.Error(err)
		}
		memoryLimitPages = original
	})
	fixture := loadFixtures(t)[0]
	_, err := renderTextOff(fixture.PDF, 0, 40)
	if err == nil || errors.Is(err, ErrRenderDeadline) {
		t.Fatalf("oversized render: %v, want a guest memory error", err)
	}
	t.Logf("guest memory exhaustion returned: %v", err)
	requireRecordedRender(t, fixture)
}

func TestRenderDeadlineAndRecovery(t *testing.T) {
	fixture := loadFixtures(t)[0]
	// Warm the pool so the short budget exercises a running guest, not module
	// compilation. Many distinct path objects make page loading a long call.
	requireRecordedRender(t, fixture)
	previous := workerIdentity(t)
	busy := assemble(authoredPage(strings.Repeat("0 0 200 200 re f\n", 500000), ""))
	original := renderDeadline
	renderDeadline = 20 * time.Millisecond
	t.Cleanup(func() { renderDeadline = original })
	start := time.Now()
	_, err := renderTextOff(busy, 0, 1)
	elapsed := time.Since(start)
	if !errors.Is(err, ErrRenderDeadline) {
		t.Fatalf("busy render: %v, want ErrRenderDeadline", err)
	}
	// Allow worker replacement and scheduler overhead, but not a full busy
	// page load. The cancellation must interrupt WASM, not just label its error.
	if elapsed > 250*time.Millisecond {
		t.Fatalf("deadline returned after %v; guest execution was not interrupted", elapsed)
	}
	t.Logf("busy render interrupted after %v", elapsed)
	renderDeadline = original
	requireRecordedRender(t, fixture)
	if workerIdentity(t) == previous {
		t.Fatal("deadline reused the interrupted worker instead of creating a fresh one")
	}
}

func TestRenderDeadlineIncludesPoolWait(t *testing.T) {
	fixture := loadFixtures(t)[0]
	ctx, cancel := context.WithTimeout(context.Background(), defaultRenderDeadline)
	defer cancel()
	instance, err := getInstance(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer instance.Close()
	original := renderDeadline
	renderDeadline = time.Millisecond
	t.Cleanup(func() { renderDeadline = original })
	start := time.Now()
	if _, err := renderTextOff(fixture.PDF, 0, 1); !errors.Is(err, ErrRenderDeadline) {
		t.Fatalf("exhausted pool: %v, want ErrRenderDeadline", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("pool wait exceeded render deadline: %v", elapsed)
	}
}

// Starting the pool can take seconds, and a caller must not wait longer than its
// deadline for it.
func TestClaimDoesNotWaitForThePoolStart(t *testing.T) {
	poolMu.Lock() // As while the pool starts.
	defer poolMu.Unlock()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if _, err := getInstance(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("claim: %v, want context.DeadlineExceeded", err)
	}
}

// TestRenderIsBoundedByTheCallerDeadline pins the caller deadline of a render: an
// already-expired caller deadline fails the render before a guest is claimed, so
// a caller that budgets a document's renders cannot be overrun by one page.
func TestRenderIsBoundedByTheCallerDeadline(t *testing.T) {
	fixture := loadFixtures(t)[0]
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	start := time.Now()
	if _, err := renderOnce(ctx, fixture.PDF, 0, 1, true); !errors.Is(err, ErrRenderDeadline) {
		t.Fatalf("expired caller deadline: %v, want ErrRenderDeadline", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("expired caller deadline took %v", elapsed)
	}
}

func workerIdentity(t *testing.T) any {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), defaultRenderDeadline)
	defer cancel()
	instance, err := getInstance(ctx)
	if err != nil {
		t.Fatal(err)
	}
	identity := instance.GetImplementation()
	if err := instance.Close(); err != nil {
		t.Fatal(err)
	}
	return identity
}

func requireRecordedRender(t *testing.T, fixture contrastFixture) {
	t.Helper()
	bitmap, err := renderTextOff(fixture.PDF, 0, 1)
	if err != nil {
		t.Fatalf("normal render: %v", err)
	}
	if got, want := digest(bitmap.RGB), recorded[fixture.ID].scale1; got != want {
		t.Fatalf("normal render digest %s, want the recorded %s", got, want)
	}
}

// TestRenderKeepsTheInputAndRepeats checks that the input
// bytes are untouched and two renders return the same buffer.
func TestRenderKeepsTheInputAndRepeats(t *testing.T) {
	fixtures := loadFixtures(t)
	original := bytes.Clone(fixtures[0].PDF)
	first, err := renderTextOff(fixtures[0].PDF, 0, 1)
	if err != nil {
		t.Fatalf("first render: %v", err)
	}
	second, err := renderTextOff(fixtures[0].PDF, 0, 1)
	if err != nil {
		t.Fatalf("second render: %v", err)
	}
	if !bytes.Equal(fixtures[0].PDF, original) {
		t.Fatal("the render changed the input PDF bytes")
	}
	if !bytes.Equal(first.RGB, second.RGB) {
		t.Fatal("two renders of the same page returned different buffers")
	}
}

// TestCloseReleasesThePool checks the lazy pool: Close is idempotent and a
// later render starts a fresh pool.
func TestCloseReleasesThePool(t *testing.T) {
	fixtures := loadFixtures(t)
	if err := Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if err := Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
	if _, err := renderTextOff(fixtures[0].PDF, 0, 1); err != nil {
		t.Fatalf("render after close: %v", err)
	}
}

// TestRenderRemovesTextInsideForms checks the form recursion: the text lives
// inside a Form XObject, where page-level removal alone leaves it painted.
func TestRenderRemovesTextInsideForms(t *testing.T) {
	form := streamObject("<< /Type /XObject /Subtype /Form /BBox [0 0 200 200] /Resources << /Font << /F1 4 0 R >> >> ",
		"BT /F1 24 Tf 0 g 1 0 0 1 20 100 Tm (Form text) Tj ET")
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << /Font << /F1 4 0 R >> /XObject << /Fm1 5 0 R >> >> /Contents 6 0 R >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		form,
		streamObject("<< ", "/Fm1 Do"),
	}
	thePage := assemble(objects)

	textOff := requireMatchesStrippedReference(t, objects, "form")
	textOn, err := renderOnce(context.Background(), thePage, 0, 1, false)
	if err != nil {
		t.Fatalf("text-on render: %v", err)
	}
	if bytes.Equal(textOn.RGB, textOff.RGB) {
		t.Fatal("the authored form fixture paints no text, so it cannot test the recursion")
	}
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func equalObjects(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for index := range a {
		if a[index] != b[index] {
			return false
		}
	}
	return true
}

// requireMatchesStrippedReference compares the text-off render of objects with a
// text-on render of the same objects after every BT ... ET block is stripped.
func requireMatchesStrippedReference(t *testing.T, objects []string, label string) Bitmap {
	t.Helper()
	textOff, err := renderTextOff(assemble(objects), 0, 1)
	if err != nil {
		t.Fatalf("%s: text-off render: %v", label, err)
	}
	stripped := stripTextBlocks(objects)
	if equalObjects(stripped, objects) {
		t.Fatalf("%s: the page kept its text operators, so no reference was built", label)
	}
	reference, err := renderOnce(context.Background(), assemble(stripped), 0, 1, false)
	if err != nil {
		t.Fatalf("%s: reference render: %v", label, err)
	}
	if !bytes.Equal(textOff.RGB, reference.RGB) {
		t.Fatalf("%s: text-off render differs from the text-operator-removed reference", label)
	}
	return textOff
}

// authoredPage writes a one-page file whose content stream is content, with an
// optional Form XObject /Fm1 holding form.
func authoredPage(content, form string) []string {
	resources := "<< /Font << /F1 4 0 R >>"
	contentNumber := 5
	if form != "" {
		resources += " /XObject << /Fm1 5 0 R >>"
		contentNumber = 6
	}
	resources += " >>"
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources %s /Contents %d 0 R >>", resources, contentNumber),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	if form != "" {
		objects = append(objects, streamObject("<< /Type /XObject /Subtype /Form /BBox [0 0 200 200] /Resources << /Font << /F1 4 0 R >> >> ", form))
	}
	return append(objects, streamObject("<< ", content))
}

// streamObject writes an opened dictionary with the stream length filled in.
func streamObject(openedDictionary, body string) string {
	return fmt.Sprintf("%s/Length %d >>\nstream\n%s\nendstream", openedDictionary, len(body), body)
}

var lengthEntry = regexp.MustCompile(`/Length \d+`)

// stripTextBlocks removes every BT ... ET block from the fixture's content
// streams and recomputes each stream length. This rebuilds the text-operator-
// removed page the recorded measurement was compared with.
func stripTextBlocks(objects []string) []string {
	stripped := make([]string, len(objects))
	for index, object := range objects {
		stripped[index] = object
		header, body, ok := splitStream(object)
		if !ok {
			continue
		}
		body = removeTextBlocks(body)
		stripped[index] = lengthEntry.ReplaceAllString(header, fmt.Sprintf("/Length %d", len(body))) +
			"\nstream\n" + body + "\nendstream"
	}
	return stripped
}

// splitStream separates the stream dictionary from the stream body.
func splitStream(object string) (header, body string, ok bool) {
	start := strings.Index(object, "stream\n")
	if start < 0 {
		return "", "", false
	}
	end := strings.LastIndex(object, "\nendstream")
	if end < start+len("stream\n") {
		return "", "", false
	}
	return object[:start], object[start+len("stream\n") : end], true
}

// removeTextBlocks drops each balanced BT ... ET block.
func removeTextBlocks(body string) string {
	for {
		start := indexToken(body, "BT", 0)
		if start < 0 {
			return body
		}
		end := indexToken(body, "ET", start+len("BT"))
		if end < 0 {
			return body
		}
		body = body[:start] + body[end+len("ET"):]
	}
}

// indexToken returns the first offset of token at or after from that stands as
// its own content-stream token.
func indexToken(body, token string, from int) int {
	for offset := from; offset <= len(body)-len(token); offset++ {
		if body[offset:offset+len(token)] != token {
			continue
		}
		if offset > 0 && !isDelimiter(body[offset-1]) {
			continue
		}
		if offset+len(token) < len(body) && !isDelimiter(body[offset+len(token)]) {
			continue
		}
		return offset
	}
	return -1
}

func isDelimiter(c byte) bool {
	switch c {
	case ' ', '\n', '\r', '\t':
		return true
	default:
		return false
	}
}

// TestRenderTextRemovalDoesNotGrowGuestMemory guards the object destroy call.
// Removing an object hands its ownership to the caller. A removed object that is
// not destroyed stays allocated in the long-lived worker, so the guest's linear
// memory grows with every render. Measured with destroyObject disabled: memory
// grows from 18.0 to 22.7 MiB over the 50 renders; with destroy it stays at 18.0.
func TestRenderTextRemovalDoesNotGrowGuestMemory(t *testing.T) {
	var content strings.Builder
	content.WriteString("BT /F1 12 Tf 0 g\n")
	for index := 0; index < 1500; index++ {
		fmt.Fprintf(&content, "1 0 0 1 %d %d Tm (x) Tj\n", index%190, (index*7)%190)
	}
	content.WriteString("ET")
	pdf := assemble(authoredPage(content.String(), ""))
	if got := pageObjectCount(t, pdf); got < 1500 {
		t.Fatalf("page has %d page objects, want the 1500 text objects the guard needs", got)
	}

	// The first render sets the working size; the guard measures after it.
	for render := 0; render < 3; render++ {
		if _, err := renderTextOff(pdf, 0, 1); err != nil {
			t.Fatalf("warm-up render %d: %v", render, err)
		}
	}
	warm := guestMemorySize(t)
	for render := 0; render < 50; render++ {
		if _, err := renderTextOff(pdf, 0, 1); err != nil {
			t.Fatalf("render %d: %v", render, err)
		}
	}
	if grown := guestMemorySize(t); grown > warm {
		t.Fatalf("guest memory grew from %d to %d bytes over 50 renders: removed text objects are not destroyed", warm, grown)
	}
}

// guestMemorySize returns the size of the worker's WebAssembly linear memory in
// bytes. go-pdfium keeps the wazero module in an exported field of its
// implementation struct, which is internal to go-pdfium, so the module is read by
// reflection. If a go-pdfium change moves the field, the test fails instead of
// passing without a signal.
func guestMemorySize(t *testing.T) uint32 {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), defaultRenderDeadline)
	defer cancel()
	instance, err := getInstance(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := instance.Close(); err != nil {
			t.Error(err)
		}
	}()
	module := reflect.ValueOf(instance.GetImplementation()).Elem().FieldByName("Module")
	if !module.IsValid() {
		t.Fatal("go-pdfium no longer exposes its wasm module; the memory guard needs a new signal")
	}
	memory := module.MethodByName("Memory").Call(nil)[0]
	return uint32(memory.MethodByName("Size").Call(nil)[0].Uint())
}

// pageObjectCount returns how many page objects PDFium reports on page 0 of pdf.
func pageObjectCount(t *testing.T, pdf []byte) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), defaultRenderDeadline)
	defer cancel()
	instance, err := getInstance(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := instance.Close(); err != nil {
			t.Error(err)
		}
	}()
	source := bytes.Clone(pdf)
	document, err := instance.OpenDocument(&requests.OpenDocument{File: &source})
	if err != nil {
		t.Fatalf("open document: %v", err)
	}
	defer func() {
		if _, err := instance.FPDF_CloseDocument(&requests.FPDF_CloseDocument{Document: document.Document}); err != nil {
			t.Error(err)
		}
	}()
	page := requests.Page{ByIndex: &requests.PageByIndex{Document: document.Document, Index: 0}}
	count, err := instance.FPDFPage_CountObjects(&requests.FPDFPage_CountObjects{Page: page})
	if err != nil {
		t.Fatalf("count page objects: %v", err)
	}
	return count.Count
}

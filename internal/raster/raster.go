// Package raster renders one PDF page to a text-off RGB bitmap with the
// WebAssembly PDFium binding.
//
// The construction is the measured one: PDFium has no "do not paint text"
// render flag, so text is removed from the page instead. Every page object of
// type FPDF_PAGEOBJ_TEXT is removed from the last index down, form objects are
// searched recursively, and removed objects are destroyed. The change stays in the
// loaded page: neither the open document nor the input PDF bytes are changed, so
// one open document serves all its pages. PDFium runs in a WebAssembly guest with
// an empty filesystem and discarded output.
//
// The WebAssembly module is compiled once per process and kept alive for later
// renders, and the compiled code is cached between processes under the user cache
// directory (CompilationCacheEnv overrides it), because that compile costs about
// four seconds and a one-shot CLI process would pay it on every document. The
// cache holds compiled code only, and a cache that cannot be read or written is
// ignored: a directory the environment names that the cache cannot use is
// reported once on stderr rather than passed over in silence.
//
// This package is plumbing only. It reports no finding and applies no
// threshold; the text contrast rule owns the comparison.
package raster

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"sync/atomic"
	"time"

	"github.com/klippa-app/go-pdfium"
	"github.com/klippa-app/go-pdfium/enums"
	"github.com/klippa-app/go-pdfium/references"
	"github.com/klippa-app/go-pdfium/requests"
	"github.com/klippa-app/go-pdfium/webassembly"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"
)

// Bitmap is a whole-page render. RGB holds three bytes per pixel in row-major
// order, top row first.
type Bitmap struct {
	Width  int
	Height int
	RGB    []byte
}

// These are plumbing resource limits (owner decision, 2026-11-04). The guest
// gets 512 MiB (8192 64-KiB pages), below wasm32's 65536-page ceiling; 20
// seconds leaves room inside the CLI's 30-second timeout.
const (
	defaultMemoryLimitPages = 8192
	defaultRenderDeadline   = 20 * time.Second
)

// ErrRenderDeadline means the render exhausted its time budget, including the
// wait for the pool worker. An interrupted worker is discarded, never reused.
var ErrRenderDeadline = errors.New("render deadline exceeded")

var (
	// Tests may lower these limits; reset the pool after changing the cap.
	memoryLimitPages uint32 = defaultMemoryLimitPages
	renderDeadline          = defaultRenderDeadline

	poolMu    sync.Mutex
	pool      pdfium.Pool
	poolCache wazero.CompilationCache
	// poolStarts counts the pool starts this process attempted, including the
	// ones a cache failure forces. Tests read it; it reports no finding.
	poolStarts atomic.Int64
)

// CompilationCacheEnv overrides the directory of the persistent compilation
// cache. The directory belongs to the cache: a start that cannot use the cache
// clears the entries in it. It is a performance setting only, so it reports no
// finding and changes no result.
const CompilationCacheEnv = "UACHECK_PDFIUM_CACHE_DIR"

// compilationCacheDir returns the directory of the persistent compilation cache:
// the CompilationCacheEnv override when it is set, else uacheck/pdfium under the
// user cache directory. An empty answer means no persistent cache, because none
// is available or because the directory is not private and writable. A refused
// override is reported once on stderr, because a configured directory that the
// cache passes over would otherwise be silent.
func compilationCacheDir() string {
	dir, configured := os.Getenv(CompilationCacheEnv), true
	if dir == "" {
		configured = false
		base, err := os.UserCacheDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(base, "uacheck", "pdfium")
	}
	if !cacheDirUsable(dir) {
		if configured {
			cacheRefusedNotice(dir)
		}
		return ""
	}
	return dir
}

var (
	// cacheNoticeOutput receives the refusal line: os.Stderr for the CLI, and a
	// test may replace it to read the line it produces.
	cacheNoticeOutput io.Writer = os.Stderr
	// cacheNoticeOnce keeps the refusal to one line per process: every render of
	// a process reads the same configured directory, so one line states it once.
	cacheNoticeOnce sync.Once
)

// cacheRefusedNotice says once that the configured compilation cache directory
// cannot be used. The cache is a performance setting that no result depends on,
// so a refused directory makes the start slower; the line tells the caller that
// the directory it configured is being ignored.
func cacheRefusedNotice(dir string) {
	cacheNoticeOnce.Do(func() {
		fmt.Fprintf(cacheNoticeOutput, "uacheck: %s=%s is not a private writable directory, so compiled PDFium code is not cached there\n", CompilationCacheEnv, dir)
	})
}

// cacheDirUsable reports whether dir is a private directory this process can write
// compiled code into, and creates it 0700 when it does not exist yet. The cache
// holds native code the binding maps and runs, so it is used only when the
// directory and every wazero-* subdirectory are real directories owned by the
// effective user with no group or other write bit, and a probe file can be
// created there: an unusable directory then costs no compile.
func cacheDirUsable(dir string) bool {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return false
	}
	if !cacheDirectoryPrivate(dir) {
		return false
	}
	subdirectories, err := filepath.Glob(filepath.Join(dir, "wazero-*"))
	if err != nil {
		return false
	}
	for _, subdirectory := range subdirectories {
		if !cacheDirectoryPrivate(subdirectory) {
			return false
		}
	}
	probe, err := os.CreateTemp(dir, ".probe-*")
	if err != nil {
		return false
	}
	name := probe.Name()
	if err := probe.Close(); err != nil {
		_ = os.Remove(name)
		return false
	}
	return os.Remove(name) == nil
}

// cacheDirectoryPrivate reports whether path is a real (not symlinked) directory
// owned by the effective user that no group or other user can write.
func cacheDirectoryPrivate(path string) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0o022 != 0 {
		return false
	}
	return cacheOwnedByEffectiveUser(info)
}

// startPool starts the PDFium webassembly pool with the persistent compilation
// cache at dir, or an in-memory one when dir is empty.
func startPool(dir string) (pdfium.Pool, wazero.CompilationCache, error) {
	poolStarts.Add(1)
	return startPoolGuarded(dir, startPoolBody)
}

// startPoolGuarded turns a panic from start into an error. A damaged cache entry
// can panic inside the binding, where wazero reads an offset the entry no longer
// holds, and a panic would kill a check that the cache must never fail.
func startPoolGuarded(dir string, start func(string) (pdfium.Pool, wazero.CompilationCache, error)) (created pdfium.Pool, cache wazero.CompilationCache, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			created, cache, err = nil, nil, fmt.Errorf("compile the WebAssembly module: %v", recovered)
		}
	}()
	return start(dir)
}

// startPoolBody builds and starts the pool itself.
func startPoolBody(dir string) (created pdfium.Pool, cache wazero.CompilationCache, err error) {
	// Supplying RuntimeConfig bypasses the binding's feature defaults. Its
	// bundled module needs exception handling for setjmp/longjmp.
	config := wazero.NewRuntimeConfig().
		WithCoreFeatures(api.CoreFeaturesV2 | experimental.CoreFeaturesExceptionHandling).
		WithMemoryLimitPages(memoryLimitPages).
		WithCloseOnContextDone(true)
	if dir != "" {
		opened, err := wazero.NewCompilationCacheWithDir(dir)
		if err != nil {
			return nil, nil, err
		}
		cache = opened
		// The compiled code of the embedded module is the same for every
		// process, so a cache entry makes a start about forty times cheaper.
		config = config.WithCompilationCache(opened)
	}
	// ReuseWorkers keeps one started worker in the pool. Without it the
	// binding starts a new WebAssembly instance for every render, which costs
	// about a hundred milliseconds per page instead of a few.
	//
	// FSConfig with no directory mounted leaves the guest an empty filesystem:
	// a nil FSConfig would mount the host root. PDFium only needs the document
	// bytes, so the guest must not see host files. Its output is discarded.
	created, err = webassembly.Init(webassembly.Config{
		Context:       watchAllocations(context.Background()),
		MinIdle:       1,
		MaxIdle:       1,
		MaxTotal:      1,
		ReuseWorkers:  true,
		FSConfig:      wazero.NewFSConfig(),
		Stdout:        io.Discard,
		Stderr:        io.Discard,
		RuntimeConfig: config,
	})
	if err != nil {
		if cache != nil {
			_ = cache.Close(context.Background())
		}
		return nil, nil, err
	}
	return created, cache, nil
}

// clearCompilationCache removes the entries the compilation cache wrote under
// dir and reports how many it removed. It touches only the files wazero names:
// a 64-hex entry or its temporary file inside a real (not symlinked) wazero-*
// directory, so a mistaken UACHECK_PDFIUM_CACHE_DIR never loses other files.
func clearCompilationCache(dir string) int {
	removed := 0
	subdirectories, err := filepath.Glob(filepath.Join(dir, "wazero-*"))
	if err != nil {
		return 0
	}
	for _, subdirectory := range subdirectories {
		if info, err := os.Lstat(subdirectory); err != nil || !info.IsDir() {
			continue
		}
		entries, err := os.ReadDir(subdirectory)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() || !compilationCacheEntryName.MatchString(entry.Name()) {
				continue
			}
			if os.Remove(filepath.Join(subdirectory, entry.Name())) == nil {
				removed++
			}
		}
	}
	return removed
}

var compilationCacheEntryName = regexp.MustCompile(`^[0-9a-f]{64}(\..*\.tmp)?$`)

// startPoolFallback starts the PDFium webassembly pool with the persistent
// compilation cache at dir, and falls back to the in-memory pool: the cache is a
// performance setting, so a directory that cannot be written or an entry that
// cannot be read must never fail a check. A failed start drops the entries the
// cache wrote and retries once; a start that removed nothing cannot have failed
// on an entry, so it goes straight to memory instead of paying another compile.
func startPoolFallback(dir string) (pdfium.Pool, wazero.CompilationCache, error) {
	return startPoolFallbackWith(dir, startPool)
}

// startPoolFallbackWith is startPoolFallback over a supplied start, so a test can
// drive every branch without a real compile.
func startPoolFallbackWith(dir string, start func(string) (pdfium.Pool, wazero.CompilationCache, error)) (pdfium.Pool, wazero.CompilationCache, error) {
	if dir == "" {
		return start("")
	}
	created, cache, err := start(dir)
	if err == nil {
		return created, cache, nil
	}
	if clearCompilationCache(dir) > 0 {
		if created, cache, err = start(dir); err == nil {
			return created, cache, nil
		}
	}
	return start("")
}

// getPool returns the shared PDFium pool, creating it on first use. The pool
// loads or compiles the embedded WebAssembly module once per process and keeps
// one worker alive for later renders.
func getPool() (pdfium.Pool, error) {
	poolMu.Lock()
	defer poolMu.Unlock()
	if pool != nil {
		return pool, nil
	}
	created, startCache, err := startPoolFallback(compilationCacheDir())
	if err != nil {
		return nil, fmt.Errorf("start PDFium webassembly pool: %w", err)
	}
	pool, poolCache = created, startCache
	return pool, nil
}

// PoolStarts reports how many PDFium pool starts this process attempted, including
// an attempt a cache failure forces; Close makes the next render start a new pool.
// It is an observation for tests only, and it reports no finding: the check starts
// the renderer on the first page a decided result samples, and every later page and
// check of the process reuses it.
func PoolStarts() int64 { return poolStarts.Load() }

// Close releases the shared PDFium pool. A later render starts a new pool.
// Do not call Close while a render is running.
func Close() error {
	poolMu.Lock()
	defer poolMu.Unlock()
	if pool == nil {
		return nil
	}
	closed, closedCache := pool, poolCache
	pool, poolCache = nil, nil
	if err := closed.Close(); err != nil {
		return fmt.Errorf("close PDFium webassembly pool: %w", err)
	}
	if closedCache != nil {
		if err := closedCache.Close(context.Background()); err != nil {
			return fmt.Errorf("close PDFium compilation cache: %w", err)
		}
	}
	return nil
}

// An open document grows with the pages it renders, so it is closed and opened
// again once it has rendered pagesPerOpen pages or visited objectsPerOpen page
// objects. Both are checked after a page, never inside one.
//
//   - The guest keeps the objects it parsed. An ordinary page adds well under
//     1 MiB, so 50 pages add less than a tenth of the guest's 512 MiB, and the cost
//     of opening is still shared by 50 pages. A hostile file can still fill the
//     memory sooner; runBounded detects that.
//   - The binding keeps about 130 bytes for every page object it returned until the
//     worker is released: about 13 MiB for 100,000 objects. This is a threshold and
//     not a peak, because all objects of the page that reaches it come on top.
//
// Tests may lower them.
var (
	pagesPerOpen   = 50
	objectsPerOpen = 100_000
)

// Document renders the pages of one PDF. The guest opens the PDF for the first
// page and renders the later pages from the open document, because opening costs
// time that grows with the file.
//
// Use one open Document per process at a time, and Close it before the next one
// renders. An open Document holds the only PDFium worker of the process between
// its pages too, so a render from a second Document waits for that worker and can
// run into its deadline. A Document is not safe for concurrent use.
type Document struct {
	pdf []byte
	// instance is nil while the document is not open in the guest.
	instance *worker
	document references.FPDF_DOCUMENT
	// pages and objects count the pages rendered and the page objects visited
	// since the document was opened.
	pages, objects int
}

// NewDocument returns a Document over pdf. It does no work: the first render
// opens the document.
func NewDocument(pdf []byte) *Document { return &Document{pdf: pdf} }

// Size returns the length of the PDF in bytes, and 0 for no Document.
func (d *Document) Size() int {
	if d == nil {
		return 0
	}
	return len(d.pdf)
}

// Close closes the document in the guest and releases the worker. The Document
// stays usable: a later render opens it again.
func (d *Document) Close() {
	if d.instance == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), renderDeadline)
	defer cancel()
	instance := d.instance
	d.instance = nil
	if runBounded(ctx, instance, func() error { return closeDocument(instance, d.document) }) == nil {
		_ = instance.Close()
	}
}

// RenderPageTextOff renders pageIndex with every text object removed, at scale
// pixels per point. The bitmap is ceil(page size * scale) pixels, where the page
// size is the crop-box-honouring size PDFium reports. The page is filled white
// before drawing, and annotations are rendered. The render deadline is the
// earlier of renderDeadline and the deadline of ctx.
//
// A failed or interrupted render discards the worker with the open document, and
// the next render starts from a new worker and a newly opened document.
func (d *Document) RenderPageTextOff(ctx context.Context, pageIndex int, scale float64) (Bitmap, error) {
	return d.renderPage(ctx, pageIndex, scale, true)
}

// renderPage renders one page, either with its text objects removed or as
// authored. The text-on form is the reference render of the tests.
func (d *Document) renderPage(ctx context.Context, pageIndex int, scale float64, textOff bool) (Bitmap, error) {
	if ctx == nil {
		return Bitmap{}, errors.New("render page: nil context")
	}
	if len(d.pdf) == 0 {
		return Bitmap{}, errors.New("render page: empty PDF")
	}
	if pageIndex < 0 {
		return Bitmap{}, fmt.Errorf("render page: negative page index %d", pageIndex)
	}
	if math.IsNaN(scale) || math.IsInf(scale, 0) || scale <= 0 {
		return Bitmap{}, fmt.Errorf("render page: scale must be a positive finite number, got %v", scale)
	}
	ctx, cancel := context.WithTimeout(ctx, renderDeadline)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return Bitmap{}, fmt.Errorf("render page %d: %w: %w", pageIndex, ErrRenderDeadline, err)
	}
	reused := d.instance != nil
	bitmap, err := d.renderPageOnce(ctx, pageIndex, scale, textOff)
	if err != nil && reused && !errors.Is(err, ErrRenderDeadline) {
		// The guest memory still held what the earlier pages left there. A page
		// must neither fail nor lose an image for that, so it gets one attempt in a
		// new worker.
		bitmap, err = d.renderPageOnce(ctx, pageIndex, scale, textOff)
	}
	if err != nil {
		return Bitmap{}, fmt.Errorf("render page %d: %w", pageIndex, err)
	}
	return bitmap, nil
}

// renderPageOnce renders one page, opening the document first when it is not
// open. The document stays open only after a successful render.
func (d *Document) renderPageOnce(ctx context.Context, pageIndex int, scale float64, textOff bool) (Bitmap, error) {
	instance, opened := d.instance, d.instance != nil
	d.instance = nil
	if !opened {
		claimed, err := getInstance(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return Bitmap{}, fmt.Errorf("%w: %w", ErrRenderDeadline, err)
			}
			return Bitmap{}, err
		}
		instance = claimed
	}
	var bitmap Bitmap
	release := false
	err := runBounded(ctx, instance, func() error {
		if !opened {
			// PDFium only reads the source bytes, but the caller's slice is never
			// handed to it, so the input cannot change even if a later binding does.
			source := bytes.Clone(d.pdf)
			document, err := instance.OpenDocument(&requests.OpenDocument{File: &source})
			if err != nil {
				return fmt.Errorf("open document: %w", err)
			}
			d.document, d.pages, d.objects = document.Document, 0, 0
		}
		var visited int
		var err error
		if bitmap, visited, err = renderOpenPage(instance, d.document, pageIndex, scale, textOff); err != nil {
			return err
		}
		d.pages++
		d.objects += visited
		if release = d.pages >= pagesPerOpen || d.objects >= objectsPerOpen; release {
			return closeDocument(instance, d.document)
		}
		return nil
	})
	if err != nil {
		return Bitmap{}, err
	}
	if release {
		_ = instance.Close()
	} else {
		d.instance = instance
	}
	return bitmap, nil
}

// runBounded runs guest work and discards the instance when the deadline of ctx
// passes, the work fails or an allocation failed in the guest. After an error the
// caller must not use the instance again.
func runBounded(ctx context.Context, instance *worker, work func() error) error {
	deadline, _ := ctx.Deadline()
	killed := make(chan struct{})
	timer := time.AfterFunc(time.Until(deadline), func() {
		_ = instance.Kill()
		close(killed)
	})
	err := work()
	// Stop or join Kill before anything else uses the instance: Kill invalidates
	// the worker while a WASM call may still be unwinding.
	if !timer.Stop() {
		<-killed
		return ErrRenderDeadline
	}
	if ctx.Err() != nil || !time.Now().Before(deadline) {
		_ = instance.Kill()
		return ErrRenderDeadline
	}
	if err == nil && instance.outOfMemory() {
		err = errOutOfMemory
	}
	if err != nil {
		// A guest allocation failure can trap/close the module. Discard it
		// rather than returning a possibly unusable worker to the pool.
		_ = instance.Kill()
	}
	return err
}

// closeDocument closes the document in the guest.
func closeDocument(instance pdfium.Pdfium, document references.FPDF_DOCUMENT) error {
	if _, err := instance.FPDF_CloseDocument(&requests.FPDF_CloseDocument{Document: document}); err != nil {
		return fmt.Errorf("close document: %w", err)
	}
	return nil
}

// renderOpenPage loads one page of the open document, renders it and closes the
// page again. It also returns the number of page objects it visited. Text removal
// changes only the loaded page, so a page that is loaded again is complete again.
func renderOpenPage(instance pdfium.Pdfium, document references.FPDF_DOCUMENT, pageIndex int, scale float64, textOff bool) (bitmap Bitmap, visited int, err error) {
	loaded, err := instance.FPDF_LoadPage(&requests.FPDF_LoadPage{Document: document, Index: pageIndex})
	if err != nil {
		return Bitmap{}, 0, fmt.Errorf("load page: %w", err)
	}
	page := requests.Page{ByReference: &loaded.Page}
	size, err := instance.GetPageSize(&requests.GetPageSize{Page: page})
	if err != nil {
		return Bitmap{}, 0, fmt.Errorf("page size: %w", err)
	}
	if size.Width <= 0 || size.Height <= 0 {
		return Bitmap{}, 0, fmt.Errorf("page size %vx%v is not positive", size.Width, size.Height)
	}
	if textOff {
		if visited, err = removePageTextObjects(instance, page); err != nil {
			return Bitmap{}, 0, fmt.Errorf("remove text: %w", err)
		}
	}

	width := int(math.Ceil(size.Width * scale))
	height := int(math.Ceil(size.Height * scale))
	rendered, err := instance.RenderPageInPixels(&requests.RenderPageInPixels{
		Page:        page,
		Width:       width,
		Height:      height,
		RenderFlags: enums.FPDF_RENDER_FLAG_ANNOT,
	})
	if err != nil {
		return Bitmap{}, 0, err
	}
	result := rendered.Result
	if result.Width != width || result.Height != height {
		return Bitmap{}, 0, fmt.Errorf("got %dx%d, want %dx%d", result.Width, result.Height, width, height)
	}
	rgba, ok := result.RenderedImage.(*image.RGBA)
	if !ok {
		return Bitmap{}, 0, fmt.Errorf("unexpected image type %T", result.RenderedImage)
	}
	bitmap = toBitmap(rgba, width, height, result.HasTransparency)
	rendered.Cleanup()
	if _, err := instance.FPDF_ClosePage(&requests.FPDF_ClosePage{Page: loaded.Page}); err != nil {
		return Bitmap{}, 0, fmt.Errorf("close page: %w", err)
	}
	return bitmap, visited, nil
}

// getInstance claims the pool worker. The pool starts the module on first use.
func getInstance(ctx context.Context) (*worker, error) {
	// Without a cached module the pool needs seconds to start, and nothing can
	// interrupt that. A caller out of time leaves it to a later claim.
	var shared pdfium.Pool
	var err error
	started := make(chan struct{})
	go func() {
		defer close(started)
		shared, err = getPool()
	}()
	select {
	case <-started:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	instance, err := shared.GetInstanceWithContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("claim PDFium worker: %w", err)
	}
	return &worker{Pdfium: instance, failedBefore: failedAllocations.Load()}, nil
}

// removePageTextObjects drops every text page object, descends into form
// objects, and returns the number of objects it visited. The render reads the
// loaded page's object list, so it sees only what is left.
//
// The content stream is not regenerated with FPDFPage_GenerateContent. That call
// writes the change into the open document, where a content stream, a resource
// dictionary or a form can belong to other pages too, and it walks the whole
// document for every page. It does not change the bitmap.
func removePageTextObjects(instance pdfium.Pdfium, page requests.Page) (int, error) {
	count, err := instance.FPDFPage_CountObjects(&requests.FPDFPage_CountObjects{Page: page})
	if err != nil {
		return 0, err
	}
	visited := count.Count
	// Remove from the last index down: removing shifts the objects after it,
	// and a forward loop would then skip one object per removal.
	for index := count.Count - 1; index >= 0; index-- {
		object, err := instance.FPDFPage_GetObject(&requests.FPDFPage_GetObject{Page: page, Index: index})
		if err != nil {
			return 0, err
		}
		kind, err := instance.FPDFPageObj_GetType(&requests.FPDFPageObj_GetType{PageObject: object.PageObject})
		if err != nil {
			return 0, err
		}
		switch kind.Type {
		case enums.FPDF_PAGEOBJ_TEXT:
			if _, err := instance.FPDFPage_RemoveObject(&requests.FPDFPage_RemoveObject{Page: page, PageObject: object.PageObject}); err != nil {
				return 0, err
			}
			if err := destroyObject(instance, object.PageObject); err != nil {
				return 0, err
			}
		case enums.FPDF_PAGEOBJ_FORM:
			inside, err := removeFormTextObjects(instance, object.PageObject)
			if err != nil {
				return 0, err
			}
			visited += inside
		}
	}
	return visited, nil
}

// removeFormTextObjects does the same for the objects of a form XObject. The
// recursion is required: text inside a form survives page-level removal.
func removeFormTextObjects(instance pdfium.Pdfium, form references.FPDF_PAGEOBJECT) (int, error) {
	count, err := instance.FPDFFormObj_CountObjects(&requests.FPDFFormObj_CountObjects{PageObject: form})
	if err != nil {
		return 0, err
	}
	visited := count.Count
	for index := count.Count - 1; index >= 0; index-- {
		object, err := instance.FPDFFormObj_GetObject(&requests.FPDFFormObj_GetObject{PageObject: form, Index: uint64(index)})
		if err != nil {
			return 0, err
		}
		kind, err := instance.FPDFPageObj_GetType(&requests.FPDFPageObj_GetType{PageObject: object.PageObject})
		if err != nil {
			return 0, err
		}
		switch kind.Type {
		case enums.FPDF_PAGEOBJ_TEXT:
			if _, err := instance.FPDFFormObj_RemoveObject(&requests.FPDFFormObj_RemoveObject{PageObject: form, FormObject: object.PageObject}); err != nil {
				return 0, err
			}
			if err := destroyObject(instance, object.PageObject); err != nil {
				return 0, err
			}
		case enums.FPDF_PAGEOBJ_FORM:
			inside, err := removeFormTextObjects(instance, object.PageObject)
			if err != nil {
				return 0, err
			}
			visited += inside
		}
	}
	return visited, nil
}

// destroyObject frees a page object. Removing an object from a page or a form
// hands its ownership to the caller, and the worker lives on, so an object that
// is not destroyed leaks in the long-lived WebAssembly instance.
func destroyObject(instance pdfium.Pdfium, object references.FPDF_PAGEOBJECT) error {
	_, err := instance.FPDFPageObj_Destroy(&requests.FPDFPageObj_Destroy{PageObject: object})
	return err
}

// toBitmap converts the rendered RGBA buffer to RGB. go-pdfium clears a page
// that has transparency to transparent black rather than white, and PDFium
// leaves the colour in that buffer straight, not premultiplied. The straight
// colour is composited over white paper, which keeps the white fill of the
// measured construction for transparent pages too. Opaque pages are copied
// unchanged.
func toBitmap(rendered *image.RGBA, width, height int, hasTransparency bool) Bitmap {
	bitmap := Bitmap{Width: width, Height: height, RGB: make([]byte, width*height*3)}
	for y := 0; y < height; y++ {
		row := rendered.Pix[y*rendered.Stride:]
		out := bitmap.RGB[y*width*3:]
		for x := 0; x < width; x++ {
			pixel := row[x*4:]
			red, green, blue := pixel[0], pixel[1], pixel[2]
			if hasTransparency && pixel[3] != 0xff {
				red = straightOverWhite(red, pixel[3])
				green = straightOverWhite(green, pixel[3])
				blue = straightOverWhite(blue, pixel[3])
			}
			out[x*3] = red
			out[x*3+1] = green
			out[x*3+2] = blue
		}
	}
	return bitmap
}

// straightOverWhite composites a straight (non-premultiplied) sample of the
// given alpha over a white background, rounding down.
func straightOverWhite(straight byte, alpha byte) byte {
	return byte((int(straight)*int(alpha) + 0xff*(0xff-int(alpha))) / 0xff)
}

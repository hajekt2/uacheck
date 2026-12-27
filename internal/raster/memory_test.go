package raster

import (
	"context"
	"io"
	"slices"
	"testing"

	"github.com/klippa-app/go-pdfium/requests"
	"github.com/klippa-app/go-pdfium/webassembly"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"
)

// growthWatch measures the guest memory before and after every malloc. A growth
// between two calls of malloc comes from another function.
type growthWatch struct {
	size, inside, outside uint32
	reallocs              int
}

func (w *growthWatch) NewFunctionListener(function api.FunctionDefinition) experimental.FunctionListener {
	switch names := function.ExportNames(); {
	case slices.Contains(names, "malloc"):
		return w
	case slices.Contains(names, "realloc"):
		return reallocCount{w}
	}
	return nil
}

func (w *growthWatch) grown(module api.Module) uint32 {
	size := module.Memory().Size()
	grown := size - w.size
	if w.size == 0 {
		grown = 0 // The first call only shows where the memory starts.
	}
	w.size = size
	return grown
}

func (w *growthWatch) Before(_ context.Context, module api.Module, _ api.FunctionDefinition, _ []uint64, _ experimental.StackIterator) {
	w.outside += w.grown(module)
}

func (w *growthWatch) After(_ context.Context, module api.Module, _ api.FunctionDefinition, _ []uint64) {
	w.inside += w.grown(module)
}

func (*growthWatch) Abort(context.Context, api.Module, api.FunctionDefinition, error) {}

// reallocCount counts the calls of realloc, so that the test can prove it had some.
type reallocCount struct{ watch *growthWatch }

func (c reallocCount) Before(context.Context, api.Module, api.FunctionDefinition, []uint64, experimental.StackIterator) {
	c.watch.reallocs++
}
func (reallocCount) After(context.Context, api.Module, api.FunctionDefinition, []uint64) {}
func (reallocCount) Abort(context.Context, api.Module, api.FunctionDefinition, error)    {}

// mallocListener can only see that the guest ran out of memory while malloc is the
// one function that grows it. An update of the PDFium module could change that.
func TestOnlyMallocGrowsTheGuestMemory(t *testing.T) {
	watch := &growthWatch{}
	pool, err := webassembly.Init(webassembly.Config{
		Context: experimental.WithFunctionListenerFactory(context.Background(), watch),
		MinIdle: 1, MaxIdle: 1, MaxTotal: 1, ReuseWorkers: true, FSConfig: wazero.NewFSConfig(), Stdout: io.Discard, Stderr: io.Discard,
		RuntimeConfig: wazero.NewRuntimeConfig().WithCoreFeatures(api.CoreFeaturesV2 | experimental.CoreFeaturesExceptionHandling).WithMemoryLimitPages(defaultMemoryLimitPages),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pool.Close() }()
	instance, err := pool.GetInstanceWithContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	pdfs := [][]byte{blackImagePDF(1, 400_000, 200, 2400, 2400)}
	for _, fixture := range loadFixtures(t) {
		pdfs = append(pdfs, fixture.PDF)
	}
	for i, pdf := range pdfs {
		document, err := instance.OpenDocument(&requests.OpenDocument{File: &pdf})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := renderOpenPage(instance, document.Document, 0, 1, true); err != nil {
			t.Fatalf("file %d: %v", i, err)
		}
		if err := closeDocument(instance, document.Document); err != nil {
			t.Fatal(err)
		}
	}
	if watch.inside == 0 || watch.reallocs == 0 {
		t.Fatalf("malloc grew the memory by %d bytes and realloc had %d calls, so the test proves nothing", watch.inside, watch.reallocs)
	}
	if watch.outside != 0 {
		t.Errorf("the memory grew by %d bytes outside malloc", watch.outside)
	}
}

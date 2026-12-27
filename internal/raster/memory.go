package raster

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"

	"github.com/klippa-app/go-pdfium"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"
)

// errOutOfMemory means an allocation failed in the guest. PDFium can leave out an
// image it got no memory for and still report success, so a page from such a guest
// is never used.
var errOutOfMemory = errors.New("the renderer ran out of memory")

// failedAllocations counts the allocations that failed in the guest. The pool has
// at most one worker and a killed one has stopped before the next one is claimed,
// so an increase belongs to the worker that is claimed at the time.
var failedAllocations atomic.Int64

// mallocListener records every call of the guest's malloc that returns no memory.
//
// malloc is the one function to watch: in the bundled PDFium module it is the only
// caller of the function that grows the memory. calloc, realloc, aligned allocation
// and operator new get new memory from it, so a growth that is refused, by the
// memory limit or by the 2 GiB maximum of the module, ends in a malloc that returns
// 0. PDFium's own size limits refuse a request without calling malloc, so those are
// not recorded.
type mallocListener struct{}

// watchAllocations returns a context whose compiled modules report to
// mallocListener.
func watchAllocations(ctx context.Context) context.Context {
	return experimental.WithFunctionListenerFactory(ctx, mallocListener{})
}

func (l mallocListener) NewFunctionListener(function api.FunctionDefinition) experimental.FunctionListener {
	if slices.Contains(function.ExportNames(), "malloc") {
		return l
	}
	return nil
}

func (mallocListener) Before(context.Context, api.Module, api.FunctionDefinition, []uint64, experimental.StackIterator) {
}

func (mallocListener) After(_ context.Context, _ api.Module, _ api.FunctionDefinition, results []uint64) {
	if uint32(results[0]) == 0 {
		failedAllocations.Add(1)
	}
}

func (mallocListener) Abort(context.Context, api.Module, api.FunctionDefinition, error) {}

// worker is a claimed PDFium worker.
type worker struct {
	pdfium.Pdfium
	// failedBefore is failedAllocations at the time of the claim.
	failedBefore int64
}

// outOfMemory reports whether an allocation failed since the worker was claimed.
func (w *worker) outOfMemory() bool { return failedAllocations.Load() != w.failedBefore }

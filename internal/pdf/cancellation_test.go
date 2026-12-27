package pdf

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"ua1.dev/uacheck/internal/pdftest"
)

// Cancel only after the real parser has made a successful read. This covers the
// live contextReader path, not merely a context cancelled before parsing starts.
func TestParserActiveReadCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reader := &cancelAfterRead{contextReader: &contextReader{ctx: ctx, Reader: bytes.NewReader(pdftest.Form(false))}, cancel: cancel}
	conf := model.NewStatelessConfiguration()
	conf.Offline = true
	conf.ValidationMode = model.ValidationStrict
	cpu, err := api.ReadContext(ctx, reader, conf)
	if !reader.entered || cpu != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("active parser read cancellation lost: entered=%t context=%v error=%v", reader.entered, ctx.Err(), err)
	}
}

type cancelAfterRead struct {
	*contextReader
	cancel  context.CancelFunc
	entered bool
}

func (r *cancelAfterRead) Read(p []byte) (int, error) {
	n, err := r.contextReader.Read(p)
	if n > 0 && err == nil && !r.entered {
		r.entered = true
		r.cancel()
	}
	return n, err
}

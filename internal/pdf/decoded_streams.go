package pdf

import (
	"sync"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

const (
	// maxKeptStreams bounds the decoded bytes that a document keeps for its readers.
	maxKeptStreams = 8 << 20
	// maxObjectScan is where the scan of an object ends when the byte limit is higher.
	maxObjectScan = 4 << 20
)

// decodedStreams has the streams of a document that were decoded first. The readers of
// the texts, the fonts, the marks and the languages all need the content of the pages.
type decodedStreams struct {
	mu              sync.Mutex
	values          map[Ref]decodedStream
	bytes           int
	fullPageContent *cachedPageContent
	objectSources   map[int]ObjectSource
}

// cachedPageContent keeps one complete read of all pages under the default limits, so that
// ContentSyntaxWithoutTrace and PageContent do not both parse them. The counts say what the
// read cost. They, diags, complete and parsed are from before the content was linked to the
// structure tree, which differs between the two. Only a read of all pages may use it: a read
// of a part has limits of its own.
type cachedPageContent struct {
	contexts        []ContentContext
	data            [][]byte
	fonts           *FontFacts
	diags           []ContentDiagnostic
	complete        bool
	parsed          bool
	gNodes          int
	events          int
	stepsUsed       int
	finishSteps     int
	diagBytes       int
	finishDiagBytes int
	workBytes       int
}

type decodedStream struct {
	data  []byte
	size  int64 // of the larger of the stored and the decoded bytes
	limit int64 // under which it was decoded
	cost  readCost
}

// kept returns a stream that was decoded before, when the walker would get the same
// bytes for the same cost, and pays that.
func (w *walker) kept(ref Ref) ([]byte, bool) {
	if w.doc.decoded == nil || w.limits.Depth != w.doc.reader.limits.Depth {
		return nil, false
	}
	w.doc.decoded.mu.Lock()
	s, ok := w.doc.decoded.values[ref]
	w.doc.decoded.mu.Unlock()
	limit := w.limits.Bytes
	if !ok || limit != s.limit && min(limit, s.limit) < max(maxObjectScan, s.size) || !w.pay(s.cost) {
		return nil, false
	}
	return s.data, true
}

// keep keeps a decoded stream while there is room. How far a limit lets a chain of
// filters or a predictor go depends on more than the size of the result.
func (w *walker) keep(ref Ref, sd *types.StreamDict, data []byte, cost readCost) {
	if len(sd.FilterPipeline) > 1 || len(sd.FilterPipeline) == 1 && len(sd.FilterPipeline[0].DecodeParms) > 0 {
		return
	}
	d := w.doc.decoded
	if d == nil || w.limits.Depth != w.doc.reader.limits.Depth {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(data) > maxKeptStreams-d.bytes {
		return
	}
	if old, ok := d.values[ref]; ok {
		d.bytes -= len(old.data)
	}
	d.bytes += len(data)
	d.values[ref] = decodedStream{data: data[:len(data):len(data)], size: int64(max(len(data), len(sd.Raw))), limit: w.limits.Bytes, cost: cost}
}

func (d *decodedStreams) getFullPageContent() *cachedPageContent {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.fullPageContent
}

func (d *decodedStreams) setFullPageContent(c *cachedPageContent) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.fullPageContent = c
}

func (d *decodedStreams) getObjectSources(objects []ObjectSource) map[int]ObjectSource {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.objectSources == nil {
		m := make(map[int]ObjectSource, len(objects))
		for _, source := range objects {
			m[source.Object] = source
		}
		d.objectSources = m
	}
	return d.objectSources
}

// forget drops all kept streams.
func (d *decodedStreams) forget() {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	clear(d.values)
	d.bytes = 0
	d.fullPageContent = nil
	d.objectSources = nil
}

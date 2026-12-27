package pdf

import "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"

// A content read counts its work in steps. One step is about 100 ns, the time to
// read an operator, so a number of steps bounds the time on any file. The other
// limits of a read bound what it accepts. They say nothing about what it refuses
// or does again.
const (
	// defaultContentSteps is for a read whose caller sets no number. It bounds a read to
	// about seven seconds, well above what ordinary documents need for all their pages.
	defaultContentSteps = 64 << 20
	// stepsPerValue is for each number, string, name, array or dictionary among the
	// operands, and for each value in it.
	stepsPerValue = 2
	// bytesPerStep is for the stored and the decoded bytes of a stream.
	bytesPerStep = 32
	// contentBytesPerStep is for the decoded content of a page or form, on top of that:
	// whoever reads it goes through each byte again, twice in a long string.
	contentBytesPerStep = 8
	// objectBytesPerStep is for the bytes of objects in the file, each time that one is
	// scanned: spaces and comments around a value too, and a value within another one
	// once more for each level. Most objects are scanned at least twice in each read.
	objectBytesPerStep = 14
	// stepsPerEvent is for a page, form, stream, marked sequence or text, which leave
	// large records.
	stepsPerEvent = 8
	// stepsPerMapUnit is for the units in which the parser of font maps counts.
	stepsPerMapUnit = 3
	// stepsPerGlyph is for each glyph of a Type 3 font that a page shows, once for each text
	// rendering mode, also when the glyph was read before.
	stepsPerGlyph = 3
	// maxDiagnosticBytes bounds what the diagnostics of one read hold. There can be
	// one for each operator.
	maxDiagnosticBytes = 64 << 20
)

// ContentSteps is what several content reads, and scans of what they return, may
// still do together.
type ContentSteps struct {
	Left int
	// refused has the streams that could not be decoded and are paid for, with the
	// byte limit, as Document.refusedStreams has them. The document may know them
	// from another reader and not try them again. They cost the same then, so that
	// what was read before does not change the result.
	refused map[Ref]int64
	// proven has the glyphs that need not be read again.
	proven map[provenGlyph]bool
}

// contentWork is shared by the parts of one content read.
type contentWork struct {
	steps       *ContentSteps
	diagnostics int // bytes that they hold
	bytes       int // of objects, scanned since the last step for them
	// stopped is set when a limit is reached. No part of the read goes on then.
	stopped error
}

// spend counts steps. Only a content read has a limit for them.
func (w *walker) spend(steps int) error {
	if w.work == nil {
		return nil
	}
	if w.work.stopped == nil {
		if w.work.steps.Left -= steps; w.work.steps.Left < 0 {
			w.work.steps.Left = 0
			w.work.stopped = limitError("content work limit exceeded")
		}
	}
	return w.work.stopped
}

// scanned counts a byte of an object. Every scan of the file that a content read
// makes comes through here. The data of streams is not scanned.
func (w *walker) scanned() error {
	if w.work == nil {
		return nil
	}
	if w.work.bytes++; w.work.bytes < objectBytesPerStep {
		return nil
	}
	w.work.bytes = 0
	return w.spend(1)
}

func (g *graphReader) spend(steps int) bool {
	if g.err == nil {
		g.err = g.w.spend(steps)
	}
	return g.err == nil
}

// spendRefused counts the first meeting with a stream that cannot be decoded.
func (w *walker) spendRefused(ref Ref, sd *types.StreamDict, limit int64) {
	if w.work == nil || limit <= w.work.steps.refused[ref] {
		return
	}
	if w.work.steps.refused == nil {
		w.work.steps.refused = map[Ref]int64{}
	}
	w.work.steps.refused[ref] = limit
	_ = w.spend(decodeSteps(sd, -1, limit))
}

// noteDiagnostic counts a diagnostic that is about to be kept. The limit ends the
// read. The diagnostic that reaches it is still kept, and so are the few that say
// why and where the read ended.
func (w *walker) noteDiagnostic(path string) {
	if w.work == nil {
		return
	}
	w.work.diagnostics += 80 + len(path)
	if w.spend(2) == nil && w.work.diagnostics > maxDiagnosticBytes {
		w.work.stopped = limitError("diagnostics limit exceeded")
	}
}

// filterCost says how much work a filter is: how many bytes it can make of one,
// and how the time for each byte compares with that of FlateDecode.
var filterCost = map[string]struct{ expansion, weight int64 }{
	"FlateDecode": {1032, 1}, "LZWDecode": {2048, 4}, "ASCIIHexDecode": {1, 4}, "ASCII85Decode": {4, 4}, "RunLengthDecode": {64, 4},
}

// decodeSteps counts the bytes that go into and come out of each filter. The
// decoder does not say how far it came with a stream that it refused, or what an
// inner filter made. That counts as much as it can have been. Decoded is the length
// of the result, or negative when the stream was refused.
func decodeSteps(sd *types.StreamDict, decoded, limit int64) int {
	size := int64(len(sd.Raw))
	total := size // a stream without a filter is copied
	for i, f := range sd.FilterPipeline {
		cost, known := filterCost[f.Name]
		if !known { // Crypt was applied before
			continue
		}
		in := size
		if size = min(limit, size*cost.expansion); decoded >= 0 && i == len(sd.FilterPipeline)-1 {
			size = decoded
		}
		total += (in + size) * cost.weight
	}
	return int(total/bytesPerStep) + 1
}

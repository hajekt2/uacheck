package pdf

import (
	"bytes"
	"context"
	"errors"

	"github.com/pdfcpu/pdfcpu/pkg/filter"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// ErrStreamLimit reports that decoding a stream stopped at a byte or work limit.
var ErrStreamLimit = errors.New("stream decode limit exceeded")

// ContentStreamBytes decodes an identity-checked standard-filter stream within
// reader limits. It never resolves external files or returns replacement bytes. The
// document may keep the bytes for another caller, so they must not be modified.
func (d *Document) ContentStreamBytes(ctx context.Context, ref Ref) ([]byte, bool, error) {
	v, err := d.SyntaxObject(ctx, ref)
	if err != nil || v.Kind != "stream" {
		return nil, false, err
	}
	ctx, cancel := context.WithTimeout(ctx, d.reader.limits.Timeout)
	defer cancel()
	w := *d.reader
	w.ctx, w.nodes = ctx, 0
	return w.contentStreamBytes(ref, v)
}

// StreamBytes decodes an identity-checked standard-filter stream within the smaller of
// reader limits and maxBytes. It never resolves external files or returns replacement
// bytes. When decoding stops at a byte or work limit, it returns ErrStreamLimit.
func (d *Document) StreamBytes(ctx context.Context, ref Ref, maxBytes int64) ([]byte, bool, error) {
	return d.StreamBytesWithSteps(ctx, ref, maxBytes, nil)
}

// StreamBytesWithSteps decodes an identity-checked standard-filter stream within the
// smaller of reader limits and maxBytes, charging decoded and refused work to steps
// when non-nil. When decoding stops at a byte or work limit, it returns ErrStreamLimit.
func (d *Document) StreamBytesWithSteps(ctx context.Context, ref Ref, maxBytes int64, steps *ContentSteps) ([]byte, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if maxBytes <= 0 || (steps != nil && steps.Left <= 0) {
		return nil, false, ErrStreamLimit
	}
	v, err := d.SyntaxObject(ctx, ref)
	if err != nil {
		return nil, false, err
	}
	if v.Kind != "stream" {
		return nil, false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, d.reader.limits.Timeout)
	defer cancel()
	w := *d.reader
	w.ctx, w.nodes = ctx, 0
	w.limits.Bytes = min(w.limits.Bytes, maxBytes)
	if steps != nil {
		w.work = &contentWork{steps: steps}
	}
	return w.boundedStreamBytes(ref, v)
}

func (w *walker) boundedStreamBytes(ref Ref, v SyntaxValue) ([]byte, bool, error) {
	if data, ok := w.kept(ref); ok {
		return bytes.Clone(data), true, nil
	}
	sd, _, _, err := w.provenStream(ref, v)
	if err != nil {
		if msg := err.Error(); msg == "physical_stream_decode_limit" || msg == "raw object byte limit exceeded" {
			_ = w.spend(int(w.limits.Bytes/bytesPerStep) + 1)
			return nil, false, ErrStreamLimit
		}
		return nil, false, err
	}
	if sd == nil {
		return nil, false, nil
	}
	if w.work != nil && w.work.stopped != nil {
		return nil, false, ErrStreamLimit
	}
	for i, f := range sd.FilterPipeline {
		switch f.Name {
		case "FlateDecode", "LZWDecode", "ASCIIHexDecode", "ASCII85Decode", "RunLengthDecode":
		case "Crypt":
			if i != 0 || !w.effectiveCryptFilterSupported(f, ref, 0) {
				return nil, false, nil
			}
		default:
			return nil, false, nil
		}
	}
	limit := w.limits.Bytes
	if int64(len(sd.Raw)) > limit || int64(len(sd.Content)) > limit {
		w.spendRefused(ref, sd, limit)
		return nil, false, ErrStreamLimit
	}
	if limit <= w.doc.refusedStreams[ref] {
		w.spendRefused(ref, sd, limit)
		if limit <= w.doc.refusedLimitStreams[ref] {
			return nil, false, ErrStreamLimit
		}
		return nil, false, nil
	}
	decoded, err := sd.DecodeLengthWithLimit(-1, limit)
	if stopped := w.ctx.Err(); stopped != nil {
		return nil, false, stopped
	}
	length := int64(len(decoded))
	if errors.Is(err, filter.ErrDecodeLimitExceeded) || (err == nil && length > limit) {
		w.doc.refusedStreams[ref] = limit
		w.doc.refusedLimitStreams[ref] = limit
		w.spendRefused(ref, sd, limit)
		return nil, false, ErrStreamLimit
	}
	if err != nil {
		w.doc.refusedStreams[ref] = limit
		w.spendRefused(ref, sd, limit)
		return nil, false, err
	}
	if spendErr := w.spend(decodeSteps(sd, length, limit)); spendErr != nil {
		return nil, false, ErrStreamLimit
	}
	return bytes.Clone(decoded), true, nil
}

// contentStreamBytes decodes a stream for a reader, which pays for it from its own
// budgets, also when the bytes are kept from another reader. They must not be modified.
func (w *walker) contentStreamBytes(ref Ref, v SyntaxValue) ([]byte, bool, error) {
	if data, ok := w.kept(ref); ok {
		return data, true, nil
	}
	m := w.measure()
	data, sd, err := w.decodeStream(ref, v)
	metered := w.metered
	cost := m.cost()
	if sd != nil && (metered || w.work.stopped == nil) {
		w.keep(ref, sd, data, cost)
	}
	return data, sd != nil, err
}

// decodeStream returns no dictionary when the stream is not decoded.
func (w *walker) decodeStream(ref Ref, v SyntaxValue) ([]byte, *types.StreamDict, error) {
	sd, _, _, err := w.provenStream(ref, v)
	if err != nil || sd == nil {
		return nil, nil, err
	}
	for i, f := range sd.FilterPipeline {
		switch f.Name {
		case "FlateDecode", "LZWDecode", "ASCIIHexDecode", "ASCII85Decode", "RunLengthDecode":
		case "Crypt":
			if i != 0 || !w.effectiveCryptFilterSupported(f, ref, 0) {
				return nil, nil, nil
			}
		default:
			return nil, nil, nil
		}
	}
	limit := w.limits.Bytes
	if int64(len(sd.Raw)) > limit || int64(len(sd.Content)) > limit {
		return nil, nil, nil
	}
	if limit <= w.doc.refusedStreams[ref] {
		w.spendRefused(ref, sd, limit)
		if limit <= w.doc.refusedLimitStreams[ref] {
			return nil, nil, limitError("PDF stream byte limit exceeded")
		}
		return nil, nil, nil
	}
	decoded, err := sd.DecodeLengthWithLimit(-1, limit)
	if stopped := w.ctx.Err(); stopped != nil {
		return nil, nil, stopped
	}
	length := int64(len(decoded))
	if err != nil || length > limit {
		w.doc.refusedStreams[ref] = limit
		w.spendRefused(ref, sd, limit)
		if err == nil || errors.Is(err, filter.ErrDecodeLimitExceeded) {
			w.doc.refusedLimitStreams[ref] = limit
			return nil, nil, limitError("PDF stream byte limit exceeded")
		}
		return nil, nil, err
	}
	_ = w.spend(decodeSteps(sd, length, limit)) // whoever reads on finds out
	return bytes.Clone(decoded), sd, nil
}

// provenStream returns the parser's stream together with its bytes as the file
// stores them, or nil when the source does not prove where those bytes start and
// end, which filters apply to them, or that they are in this file at all.
// exact reports that nothing but one line ending stands between them and endstream.
func (w *walker) provenStream(ref Ref, v SyntaxValue) (sd *types.StreamDict, stored []byte, exact bool, err error) {
	return w.provenStreamChecked(ref, v, false)
}

func (w *walker) provenStreamChecked(ref Ref, v SyntaxValue, allowUnrelatedDuplicates bool) (sd *types.StreamDict, stored []byte, exact bool, err error) {
	if v.Kind != "stream" {
		return nil, nil, false, nil
	}
	keys := []string{"Length", "Filter", "DecodeParms", "F", "FFilter", "FDecodeParms"}
	if allowUnrelatedDuplicates {
		// On the strict metadata path, FFilter/FDecodeParms apply only when F is
		// present (ISO 32000-1 Table 5); F has already been proven absent/null.
		keys = []string{"Length", "Filter", "DecodeParms", "F", "Subtype"}
		if w.cpu.Encrypt != nil {
			keys = append(keys, "Type")
		}
		if hasDuplicateDictKeys(v, keys) {
			return nil, nil, false, nil
		}
	} else if v.Duplicate {
		return nil, nil, false, nil
	}
	sd, _, err = w.cpu.DereferenceStreamDict(*types.NewIndirectRef(ref.Object, ref.Generation))
	if err != nil || sd == nil {
		return nil, nil, false, err
	}
	if entry, external := v.Dict["F"]; external {
		if !allowUnrelatedDuplicates {
			return nil, nil, false, nil
		}
		// For strict metadata reads, ISO 32000-1 7.3.9 treats null (or an
		// indirect reference already verified to resolve to null by the caller)
		// as equivalent to omitting F.
		if entry.Kind != "null" && entry.Ref == nil {
			return nil, nil, false, nil
		}
	}
	// Stream payloads cannot live in object streams. Prove the physical extent
	// using the preserved Length, before trusting the parser's decoded cache.
	entry, ok := w.cpu.FindTableEntryLight(ref.Object)
	if !ok || entry == nil || entry.Offset == nil || entry.ObjectStream != nil || *entry.Offset < 0 || *entry.Offset >= int64(len(w.checkInput)) {
		return nil, nil, false, nil
	}
	length := v.Dict["Length"]
	var rawLength types.Object
	if length.Kind == "integer" && length.Integer != nil {
		rawLength = types.Integer(*length.Integer)
	} else if length.Ref != nil {
		rawLength = *types.NewIndirectRef(length.Ref.Object, length.Ref.Generation)
	} else {
		return nil, nil, false, nil
	}
	l := objectRawLexer{w: w, data: w.checkInput[*entry.Offset:]}
	for range 3 {
		if _, err := l.word(); err != nil {
			return nil, nil, false, err
		}
	}
	if _, err := l.value(0); err != nil {
		return nil, nil, false, err
	}
	stored, exact, err = w.physicalStream(&l, types.Dict{"Length": rawLength})
	if err != nil {
		return nil, nil, false, err
	}
	if ok, err := w.effectiveSourceReferencesMatch(ref, keys, 0); err != nil || !ok {
		return nil, nil, false, err
	}
	for _, key := range keys {
		if ok, err := w.effectiveReferencesMatch(sd.Dict[key], 0); err != nil || !ok {
			return nil, nil, false, err
		}
	}
	return sd, stored, exact, nil
}

func hasDuplicateDictKeys(v SyntaxValue, keys []string) bool {
	if !v.Duplicate {
		return false
	}
	wanted := make(map[string]bool, len(keys))
	for _, k := range keys {
		wanted[k] = true
		if val, ok := v.Dict[k]; ok && val.Duplicate {
			return true
		}
	}
	seen := make(map[string]bool, len(keys))
	for _, k := range v.Keys {
		if !wanted[k] {
			continue
		}
		if seen[k] {
			return true
		}
		seen[k] = true
	}
	return false
}

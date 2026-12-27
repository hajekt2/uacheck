package pdf

import (
	"context"
	"fmt"
	"reflect"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// UpdateAllowance describes fields a caller permits to differ in a single
// replacement. Stream payloads are compared by the caller, after decoding.
type UpdateAllowance struct {
	Ref    Ref
	Keys   []string
	Stream bool
}

// SingleObjectUpdate returns the previous document only for two complete
// classic revisions, with one same-generation object replacement and stable
// trailer keys, except caller-permitted omissions. It supplies syntax facts,
// not authority on which revision to read.
// The caller must compare stream payloads and decide which changes are admitted.
func (d *Document) SingleObjectUpdate(ctx context.Context, allowances []UpdateAllowance, omittedTrailerKeys []string) (*Document, error) {
	if err := metadataContext(ctx); err != nil {
		return nil, err
	}
	if d == nil {
		return nil, nil
	}
	f := d.Facts
	if d.reader == nil || f.RevisionsSeen == nil || *f.RevisionsSeen != 2 || f.XRefKind != "classic" || !f.XRefChainComplete || f.ObjectStreamsUsed || f.Linearized || d.EncryptRef != nil {
		return nil, nil
	}
	data := d.reader.checkInput
	offset, _, err := classicStartXRef(data)
	if err != nil {
		return nil, nil
	}
	current, trailer, _, err := parseClassicXRef(ctx, data, offset)
	if err != nil {
		return nil, ctx.Err()
	}
	prev, ok := trailer["Prev"].(types.Integer)
	if !ok || prev.Value() <= 0 || int64(prev.Value()) >= offset {
		return nil, nil
	}
	old, oldTrailer, _, err := parseClassicXRef(ctx, data, int64(prev.Value()))
	if err != nil {
		return nil, ctx.Err()
	}
	if _, found := oldTrailer["Prev"]; found {
		return nil, nil
	}
	for _, key := range []string{"XRefStm", "Encrypt"} {
		if _, found := trailer[key]; found {
			return nil, nil
		}
		if _, found := oldTrailer[key]; found {
			return nil, nil
		}
	}
	delete(trailer, "Prev")
	for _, key := range omittedTrailerKeys {
		if _, present := trailer[key]; !present {
			delete(oldTrailer, key)
		}
	}
	if !reflect.DeepEqual(trailer, oldTrailer) {
		return nil, nil
	}
	delete(current, 0)
	if len(current) != 1 {
		return nil, nil
	}
	for number, entry := range current {
		previous, exists := old[number]
		if !exists || previous.free || entry.free || entry.generation != previous.generation || entry.offset <= int64(prev.Value()) || entry.offset >= offset {
			return nil, nil
		}
		var allowance *UpdateAllowance
		for i := range allowances {
			if allowances[i].Ref == (Ref{number, entry.generation}) {
				allowance = &allowances[i]
				break
			}
		}
		if allowance == nil {
			return nil, nil
		}
		base := data[:entry.offset]
		baseOffset, _, err := classicStartXRef(base)
		if err != nil || baseOffset != int64(prev.Value()) {
			return nil, nil
		}
		before, err := ReadWithLimits(ctx, base, d.reader.limits)
		if err != nil {
			return nil, ctx.Err()
		}
		if before.Facts.Recovery.RepairOffset != 0 || before.Facts.Recovery.DiscardRecords != 0 || before.Facts.Recovery.SaturatedSources != 0 || before.Facts.Recovery.SaturatedTrailerKeys != 0 {
			return nil, nil
		}
		a, err := before.updateDictionary(ctx, allowance.Ref, allowance.Stream)
		if err != nil {
			return nil, ctx.Err()
		}
		b, err := d.updateDictionary(ctx, allowance.Ref, allowance.Stream)
		if err != nil {
			return nil, ctx.Err()
		}
		changed := 0
		for _, key := range allowance.Keys {
			if !reflect.DeepEqual(a[key], b[key]) {
				changed++
			}
			delete(a, key)
			delete(b, key)
		}
		if !reflect.DeepEqual(a, b) || !allowance.Stream && changed != 1 {
			return nil, nil
		}
		return before, nil
	}
	return nil, nil
}

func (d *Document) updateDictionary(ctx context.Context, ref Ref, stream bool) (types.Dict, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	raw := types.NewIndirectRef(ref.Object, ref.Generation)
	var dict types.Dict
	if stream {
		sd, _, err := d.reader.cpu.DereferenceStreamDict(*raw)
		if err != nil || sd == nil {
			return nil, fmt.Errorf("replacement is not a stream")
		}
		dict = sd.Dict
	} else {
		var err error
		dict, err = d.reader.cpu.DereferenceDict(*raw)
		if err != nil || dict == nil {
			return nil, fmt.Errorf("replacement is not a dictionary")
		}
	}
	copy := types.Dict{}
	for key, value := range dict {
		copy[key] = value
	}
	return copy, nil
}

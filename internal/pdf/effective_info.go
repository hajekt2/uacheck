package pdf

import (
	"bytes"
	"context"
	"fmt"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// EffectiveInfoContainer distinguishes an absent source from a present value
// that cannot supply a dictionary. It does not apply a validation policy.
func (d *Document) EffectiveInfoContainer(ctx context.Context) (InfoContainer, error) {
	result, _, err := d.effectiveInfoDictionary(ctx)
	return result, err
}

func (d *Document) effectiveInfoDictionary(ctx context.Context) (InfoContainer, types.Dict, error) {
	result := InfoContainer{State: StateUnsupported}
	if err := metadataContext(ctx); err != nil {
		return result, nil, err
	}
	if err := d.effectiveMetadataReaderAvailable(); err != nil {
		return result, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, d.reader.limits.Timeout)
	defer cancel()
	if !d.trailerInfoKnown {
		return result, nil, nil
	}
	cpu := d.reader.cpu
	if d.trailerInfo == nil {
		if cpu.Info == nil && cpu.DirectInfoDict == nil {
			result.State = StateMissing
		}
		return result, nil, nil
	}
	node := d.trailerInfo
	result.Raw = bytes.Clone(node.data)
	if bytes.Equal(node.data, []byte("null")) {
		result.State, result.ResolvedType = StateNull, "null"
		return result, nil, nil
	}
	if node.ref == nil {
		// The fork discards pre-2.0 direct Info dictionaries and synthesizes
		// references for 2.0 ones. Neither is an identity-checked source yet.
		result.ResolvedType = rawInfoType(*node)
		return result, nil, nil
	}
	ref := *node.ref
	result.Ref = &ref
	cpuRef := objectRef(cpu.Info)
	if cpuRef == nil || *cpuRef != ref {
		return result, nil, nil
	}
	w := *d.reader
	w.ctx, w.nodes = ctx, 0
	if ok, err := w.effectiveReferenceMatches(*cpu.Info, 0); err != nil || !ok {
		return result, nil, err
	}
	resolved, incr, err := cpu.DereferenceWithIncr(*cpu.Info)
	if err != nil {
		return result, nil, ctx.Err()
	}
	result.Increment = incr
	result.ResolvedType = fmt.Sprintf("%T", resolved)
	if resolved == nil {
		result.State, result.ResolvedType = StateNull, "null"
		return result, nil, nil
	}
	dict, ok := resolved.(types.Dict)
	if ok && dict != nil {
		result.State, result.ResolvedType = StatePresent, "dictionary"
		return result, dict, nil
	}
	return result, nil, nil
}

func rawInfoType(node objectRawNode) string {
	switch node.kind {
	case 'd':
		return "dictionary"
	case '[':
		return "array"
	case '(', 'h':
		return "string"
	case '/':
		return "name"
	default:
		return "scalar"
	}
}

package pdf

import (
	"bytes"
	"context"
	"errors"
	"sort"
	"time"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// NoRepairRefusal contains only the fork's closed site code and numeric locations.
type NoRepairRefusal struct {
	Site   uint8 `json:"site"`
	Object int   `json:"object"`
	Offset int64 `json:"offset"`
}

// NoRepairNormalizations records the three reader normalizations that ADR 0008 permits.
type NoRepairNormalizations struct {
	FreeListHeadSynthesized     bool `json:"free_list_head_synthesized"`
	FreeListHeadGenerationFixed bool `json:"free_list_head_generation_fixed"`
	XRefSizeLowered             bool `json:"xref_size_lowered"`
	XRefSizeDeclared            int  `json:"xref_size_declared"`
	XRefSizeEffective           int  `json:"xref_size_effective"`
}

// VerifyNoRepair requests the ADR 0008 certificate once. A refusal leaves the
// original readable snapshot available. The proof has a time budget of its own
// inside the caller's context: running out of it is a refusal with a reason, and
// only a stop of the caller is returned as an error. A stopped proof leaves no
// trace, so a later call tries again. Call it only when a rule or a content observation
// needs the proof: Read alone does not pay for it.
// All selected objects are materialized; uninterpreted stream payloads are outside
// this syntax certificate. Subsequent decoders retain the NoRepair policy.
func (d *Document) VerifyNoRepair(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d == nil || d.reader == nil {
		return nil
	}
	w := d.reader
	if w.certificateRequested {
		return nil
	}
	w.certificateRequested = true
	r := &d.Facts.Recovery
	refuse := func(reason string) {
		r.Reason = reason
		d.Provenance.RevisionLineageReason = reason
	}
	if !d.Facts.RevisionChainPhysicallyVerified {
		refuse("physical_proof_required")
		return nil
	}
	if r.RepairOffset != 0 || r.DiscardRecords != 0 || r.SaturatedSources != 0 || r.SaturatedTrailerKeys != 0 || len(d.Provenance.Replacements) != 0 || len(d.Provenance.Saturated) != 0 || len(d.Provenance.SaturatedTrailerKeys) != 0 {
		refuse("discard_or_recovery_observed")
		return nil
	}
	// A check can ask long after the document was read, so the budget starts here.
	// A caller that stops first or at the same moment needs no second timer, which
	// could fire before the caller's own and hide that stop.
	caller := ctx
	own := time.Now().Add(w.limits.Timeout)
	if deadline, limited := caller.Deadline(); !limited || own.Before(deadline) {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(caller, own)
		defer cancel()
	}
	conf := readConfiguration(w.limits)
	conf.NoRepair = true
	cpu, err := api.ReadContext(ctx, &contextReader{ctx: ctx, Reader: bytes.NewReader(w.checkInput)}, conf)
	if err == nil {
		err = materializeNoRepair(ctx, cpu, w.limits)
	}
	// Read the proof's own state first and only once: a caller that stops between
	// two reads would otherwise look like a proof that ran out of time.
	outOfTime := ctx.Err() != nil
	if stopped := caller.Err(); stopped != nil {
		w.certificateRequested = false
		return stopped
	}
	r.NoRepairReadAttempted = true
	if outOfTime {
		refuse("no_repair_time_limit")
		return nil
	}
	if err != nil {
		var refused *model.RepairRefusedError
		if errors.As(err, &refused) {
			r.Refusal = &NoRepairRefusal{uint8(refused.Site), refused.Object, refused.Offset}
			refuse("no_repair_refused")
		} else {
			refuse("no_repair_read_failed")
		}
		return nil
	}
	if log := cpu.Discards; log != nil && (len(log.Records) != 0 || len(log.Saturated) != 0 || len(log.SaturatedTrailerKeys) != 0) {
		refuse("discard_or_recovery_observed")
		return nil
	}
	n := cpu.NoRepairNormalizations()
	r.Normalizations = NoRepairNormalizations{n.FreeListHeadSynthesized, n.FreeListHeadGenerationFixed, n.XRefSizeLowered, n.XRefSizeDeclared, n.XRefSizeEffective}
	// Release the original parser graph. All subsequent access uses the certified
	// graph, whose lazy syntax and stream decoders retain the refusal policy.
	w.cpu = cpu
	d.structureSyntax, d.Structure = nil, nil
	d.contentReads = nil
	w.doc.forgetSyntaxCosts()
	w.doc.decoded.forget()
	w.doc.content = nil
	clear(w.doc.refusedStreams)
	clear(w.doc.refusedLimitStreams)
	d.Content, d.Navigation, d.ContentObservation = nil, nil, nil
	r.NoRepairReadVerified = true
	r.Reason = "no_repair_read_verified"
	d.Provenance.RevisionLineageReason = "physical_chain_and_no_repair_verified"
	d.Provenance.RevisionLineageKnown = true
	return nil
}

func materializeNoRepair(ctx context.Context, cpu *model.Context, limits Limits) error {
	w := walker{ctx: ctx, limits: limits}
	keys := make([]int, 0, len(cpu.Table))
	for n := range cpu.Table {
		if err := w.budget(0); err != nil {
			return err
		}
		keys = append(keys, n)
	}
	sort.Ints(keys)
	for _, n := range keys {
		if err := ctx.Err(); err != nil {
			return err
		}
		e := cpu.Table[n]
		if e == nil || e.Free || e.Generation == nil {
			continue
		}
		if lazy, ok := e.Object.(types.LazyObjectStreamObject); ok {
			object, err := lazy.DecodedObject(model.WithDiscardScope(ctx, cpu.Discards, n, -1))
			if err != nil {
				return err
			}
			if err := model.ProcessRefCountsWithError(cpu.XRefTable, object); err != nil {
				return err
			}
			e.Object = object
		}
	}
	return ctx.Err()
}

# 0008: Certify syntax reads without recovery

## Status

Accepted by the owner on 2026-10-21, with later additions noted below.

## Decision

pdfcpu is used through an Apache-2.0 [fork](../pdfcpu-fork.md) that has an opt-in
`NoRepair` mode. A first successful read, or zero repair counters, cannot supply
a certificate. `Document.VerifyNoRepair` grants it only when all of these hold:

1. The physical xref entries and the complete supported revision chain are proved.
2. The original read has no repair offset, discard replacement or saturation.
3. A second read of the same bytes succeeds with `NoRepair=true`.
4. Every selected object in use is materialized without a lazy parse failure.
5. The second context has no discard replacements and no saturation.

The certificate is requested at most once per document, and only when a check
needs a fact that it would prove. Refusal leaves the first outcome unchanged.

## Allowed normalizations

| JSON fact under `facts.recovery.normalizations` | Allowed operation |
| --- | --- |
| `free_list_head_synthesized` | Synthesize free object zero. |
| `free_list_head_generation_fixed` | Set the generation of a free object zero to 65535. |
| `xref_size_lowered` | Lower an oversized `Size` to one past the highest selected entry. |
| `xref_size_declared`, `xref_size_effective` | Keep both values when lowering `Size`. |

All other free-list and `Size` corrections refuse. No shifting, link repair,
raised `Size`, missing-record inference or change of selected objects is allowed.

A duplicated dictionary key is accepted: the later non-null value wins and a null
value removes the key (2026-11-14). An unused bad xref entry does not refuse the
open (2026-11-15); a bad entry reached by an object leaves the facts that need it
unknown, and a bad catalog or page-tree reference still refuses.

## Limits

A successful certificate proves a bounded syntax read. It does not prove PDF
conformance, content codec validity or accessibility.

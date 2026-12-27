# 0002: Use Go and pdfcpu for the native platform

## Status

Accepted. The PDFium renderer in `internal/raster` was approved on 2026-11-04.

## Decision

Keep Go, the pinned [pdfcpu fork](../pdfcpu-fork.md), read-only PDF syntax and
source access, bounded workers and deterministic JSON output. The parser is not
an accessibility authority: its recovery, null normalization and selected xref
entries do not prove complete provenance.

PDFium runs as a WebAssembly module under wazero, in a sandbox with an empty file
system, and renders one page at a time for the contrast check, when the page content alone
does not give the colours behind the text.

The product contains no external validator. A new dependency needs approval.

# 0006: Treat standard PDF syntax as platform plumbing

## Status

Accepted by the owner on 2026-10-20.

## Decision

Decoding standard-conforming PDF syntax is platform plumbing. It is verified by
differential tests against pdfcpu and by authored edge cases. This includes:

- Xref tables and streams, hybrid files, object streams and incremental updates.
- The standard security handler with an empty user password, and stream filters.
- PDF text strings in PDFDocEncoding, UTF-16BE with BOM and UTF-8 with BOM.
- XMP packet parsing.
- Structure, content, font and navigation syntax as defined by ISO 32000-1.

Parser agreement establishes syntax behavior within the measured scope. It does
not decide any accessibility rule.

Reads are bounded in bytes, work, nesting and recursion. A partial read keeps
its observations and names why it stopped, and a negative finding from a partial
read is inconclusive. These limits are platform safety policy.

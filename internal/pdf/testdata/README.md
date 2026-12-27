# PDF reader test files

`xref-stream-panic.pdf` is synthetic, written for this project and licensed under Apache-2.0 (see [LICENSE](../../../LICENSE)).
The end-to-end fuzz target of this project found the input, and it was then minimized. It holds no text, fonts or
metadata, and nothing in it comes from a third-party document.

| File | Bytes | SHA-256 | Origin | Licence | What it exercises |
| --- | --- | --- | --- | --- | --- |
| `xref-stream-panic.pdf` | 239 | `0b84a33cbcad5020c270ecc9fda2ef65d9ee5e3562578ee883be7a65b05e6b79` | synthetic fuzz-minimized input generated for this project | Apache-2.0 | A cross-reference stream that lists object 0, the head of the free list, as compressed. The reader must refuse it without a panic |

`read_panic_test.go` and `read_safety_test.go` read it. The files under `fuzz/` are seeds in Go's own fuzz format.

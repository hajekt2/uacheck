# Licences

## uacheck

uacheck v0.1.0 is open source under the [Apache License, Version 2.0](../LICENSE), selected on 2026-12-26.
[NOTICE](../NOTICE) sums up the attributions that a copy has to keep. For a binary release, `make notices` collects
uacheck's licence and notice, the Go standard library licence, every linked Go module's licence and notice files, and the
data and PDFium notices into `build/THIRD-PARTY-NOTICES.txt`. The licence covers the work of this project. It does not
replace the terms of the data, dependencies and test files below.

### Open before a public release

The owner and legal must give final sign-off before the project publishes source or distributes binaries.

On 2026-12-27, the owner (Tomas Hajek) granted sign-off to proceed on the three previously open licence and notice
items:

- **Adobe Technical Note #5176** ([reference data](#published-reference-data)): signed off on 2026-12-27 to proceed with
  the CFF standard string and predefined encoding tables in `internal/fontprog/names.go`, retaining attribution and
  noting that the source contains only the glyph names and codes required to read the format (none of the note's text).
- **SIL Global ISO 639-3 condition 3** ([language codes](#document-language-code-tables)): signed off on 2026-12-27 to
  proceed with the embedded generated language code table in `internal/rules/document/language_codes_data.go`, retaining
  SIL Global and Library of Congress attributions.
- **Embedded PDFium WASM notices** ([embedded PDFium](#embedded-pdfium)): signed off on 2026-12-27 to proceed with
  [third-party notices](third-party-notices.md) and the `make notices` consolidated bundle for binary releases, while
  still noting that `go-pdfium v1.21.3` does not ship an upstream PDFium Git commit hash or a build-generated component
  manifest.

The public source tree contains only [project-authored test PDFs](#test-corpus).

## Reference data and dependencies

The public Adobe Glyph List supplies glyph-name membership. Its redistribution
notice is in [Adobe Glyph List license](adobe-glyph-list-license.md).
[Published reference data](#published-reference-data) lists the other tables.

## Current dependency scope, 2026-11-04

The WebAssembly PDFium renderer in `internal/raster` was approved on 2026-11-04.
It adds
`github.com/klippa-app/go-pdfium v1.21.3`, with a direct `github.com/tetratelabs/wazero
v1.12.0` import that configures the empty WebAssembly sandbox, plus
`github.com/google/uuid v1.6.0`, `github.com/jolestar/go-commons-pool/v2 v2.1.2`
and `golang.org/x/sys v0.48.0` (indirect). No other module is added, and
the renderer needs no cgo, no process launch and no native artifact. The pinned
pdfcpu fork remains the other direct dependency, unchanged by the earlier NoRepair
pin update. The renderer resolves from the Go module cache.

The selected module graph contains **53 third-party modules**. **14** occur in
the product and raster import graph; **39** occur only in the selected upstream
graph. These counts exclude the main module and the Go toolchain. R marks the
import graph; **R (raster)** marks the modules only `internal/raster` links.

| Scope | Module | Version | License (file) | Purpose |
| --- | --- | --- | --- | --- |
| R | github.com/pdfcpu/pdfcpu | v0.16.2, replaced by github.com/hajekt2/pdfcpu v0.16.3-0.20261115232744-c748b62b24ef | Apache-2.0 (`LICENSE.txt`); nested MIT (`pkg/pdfcpu/pkcs7/LICENSE`) and BSD-3-Clause (`internal/filter/lzw/LICENSE`) | Direct: read-only PDF syntax, selected xrefs and source provenance. The fork adds an opt-in discard log and NoRepair policy ([pdfcpu fork](pdfcpu-fork.md); earlier pins approved 2026-10-21, 2026-11-07 and 2026-11-14; current pin approved 2026-12-27) |
| R | github.com/hhrutter/tiff | v1.0.7 | BSD-3-Clause (`LICENSE`; nested `internal/lzw/LICENSE`) | pdfcpu image decoding |
| R | github.com/mattn/go-runewidth | v0.0.30 | MIT (`LICENSE`) | pdfcpu display width helpers |
| R | github.com/clipperhouse/uax29/v2 | v2.7.0 | MIT (`LICENSE`) | Grapheme segmentation for runewidth |
| R | github.com/xdg-go/stringprep | v1.0.4 | Apache-2.0 (`LICENSE`) | pdfcpu password preparation |
| R | go.yaml.in/yaml/v3 | v3.0.5 | MIT AND Apache-2.0 (`LICENSE`) | pdfcpu configuration parser |
| R | golang.org/x/crypto | v0.57.0 | BSD-3-Clause (`LICENSE`) | pdfcpu encryption |
| R | golang.org/x/image | v0.46.0 | BSD-3-Clause (`LICENSE`) | Image/font decoding helpers |
| R | golang.org/x/text | v0.42.0 | BSD-3-Clause (`LICENSE`) | PDF strings and encodings |
| R (raster) | github.com/klippa-app/go-pdfium | v1.21.3 | MIT (`LICENSE`) | Direct: PDFium bindings and the embedded WebAssembly module |
| R (raster) | github.com/tetratelabs/wazero | v1.12.0 | Apache-2.0 (`LICENSE`) | Direct: WebAssembly runtime and empty-sandbox configuration |
| R (raster) | github.com/google/uuid | v1.6.0 | BSD-3-Clause (`LICENSE`) | PDFium handle identifiers |
| R (raster) | github.com/jolestar/go-commons-pool/v2 | v2.1.2 | Apache-2.0 (`LICENSE`) | PDFium worker pool |
| R (raster) | golang.org/x/sys | v0.48.0 | BSD-3-Clause (`LICENSE`) | Runtime OS helpers |

Reproduce the current inventory with:

```sh
go list -m all
go mod graph
CGO_ENABLED=0 go list -deps -f '{{if .Module}}{{.Module.Path}} {{.Module.Version}}{{end}}' ./cmd/uacheck ./internal/raster | sort -u
```

No graph-only module is linked into the product.

To collect the consolidated notice bundle for a binary release (uacheck `LICENSE`
and `NOTICE`, Go standard library `LICENSE`, verbatim `LICENSE*`/`COPYING*`/`NOTICE*`
files for all 14 linked Go modules and their nested linked packages from the
module cache, and the PDFium and Adobe reference-data notices), run:

```sh
make notices
```

That writes `build/THIRD-PARTY-NOTICES.txt` (generated by `scripts/collect-notices`)
and fails if any linked Go module lacks a licence file.

PDFium's embedded third-party notices and the verified metadata from
`go-pdfium v1.21.3` are recorded in [third-party notices](third-party-notices.md).
`go-pdfium v1.21.3` does not ship an upstream PDFium Git commit hash or a
build-generated component manifest; on 2026-12-27, the owner (Tomas Hajek)
signed off to proceed with those notices and the `make notices` consolidated
bundle for binary releases. This module audit itself gives no legal clearance.

## License audit

The audit of 2026-10-12 read and classified all 53 selected module license files.
Every selected module has one top-level `LICENSE*` or `COPYING*` file. No unknown
or out-of-policy license was found. MPL-2.0 is file-level copyleft, and its
obligations apply if such a backend is distributed. The filename in each license
cell is relative to that module's cache directory. Retain the actual notices when
distributing a binary.

### Selected modules outside the import graph

| Scope | Module | Version | License (file) | Purpose in upstream graph |
| --- | --- | --- | --- | --- |
| G | github.com/Masterminds/semver/v3 | v3.4.0 | MIT (`LICENSE.txt`) | Upstream version constraints/tests |
| G | github.com/davecgh/go-spew | v1.1.1 | ISC (`LICENSE`) | Upstream test diagnostics |
| G | github.com/fatih/color | v1.13.0 | MIT (`LICENSE.md`) | Alternative backend/plugin colored logs |
| G | github.com/fortytw2/leaktest | v1.3.0 | BSD-3-Clause (`LICENSE`) | Upstream pool leak tests |
| G | github.com/go-logr/logr | v1.4.3 | Apache-2.0 (`LICENSE`) | Upstream test logging |
| G | github.com/go-task/slim-sprig/v3 | v3.0.0 | MIT (`LICENSE.txt`) | Upstream Ginkgo generator templates |
| G | github.com/golang/protobuf | v1.5.4 | BSD-3-Clause (`LICENSE`) | Legacy protobuf for alternative RPC/backend |
| G | github.com/google/go-cmp | v0.7.0 | BSD-3-Clause (`LICENSE`) | Upstream comparisons/tests |
| G | github.com/google/jsonschema-go | v0.4.3 | MIT (`LICENSE`) | pdfcpu schema tooling, not linked here |
| G | github.com/google/pprof | v0.0.0-20260402051712-545e8a4df936 | Apache-2.0 (`LICENSE`) | Upstream test/tool profiling |
| G | github.com/hashicorp/go-hclog | v1.6.3 | MIT (`LICENSE`) | Alternative plugin backend logging |
| G | github.com/hashicorp/go-plugin | v1.8.0 | MPL-2.0 (`LICENSE`) | Alternative plugin backend |
| G | github.com/hashicorp/yamux | v0.1.2 | MPL-2.0 (`LICENSE`) | Plugin/RPC multiplexing |
| G | github.com/inconshreveable/mousetrap | v1.1.0 | Apache-2.0 (`LICENSE`) | Upstream CLI Windows launch helper |
| G | github.com/mattn/go-colorable | v0.1.12 | MIT (`LICENSE`) | Alternative backend colored logs |
| G | github.com/mattn/go-isatty | v0.0.17 | MIT (`LICENSE`) | Alternative backend terminal detection |
| G | github.com/oklog/run | v1.1.0 | Apache-2.0 (`LICENSE`) | Alternative plugin lifecycle |
| G | github.com/onsi/ginkgo/v2 | v2.33.0 | MIT (`LICENSE`) | Upstream test framework |
| G | github.com/onsi/gomega | v1.44.0 | MIT (`LICENSE`) | Upstream test assertions |
| G | github.com/pmezard/go-difflib | v1.0.0 | BSD-3-Clause (`LICENSE`) | Upstream test diffs |
| G | github.com/samyfodil/wazy | v0.3.1-0.20260920105944-ed4381b86521 | Apache-2.0 (`LICENSE`) | Alternative WASM backend |
| G | github.com/spf13/cobra | v1.10.2 | Apache-2.0 (`LICENSE.txt`) | Upstream pdfcpu CLI |
| G | github.com/spf13/pflag | v1.0.10 | BSD-3-Clause (`LICENSE`) | Upstream CLI flags |
| G | github.com/stretchr/objx | v0.1.0 | MIT (`LICENSE`) | Upstream test support |
| G | github.com/stretchr/testify | v1.12.1 | MIT (`LICENSE`) | Upstream test assertions |
| G | github.com/wago-org/wago | v0.1.0-beta.9.0.20260923033105-fa26daaf4a4b | Apache-2.0 (`LICENSE`) | Alternative WASM backend |
| G | github.com/wago-org/wasi | v0.3.1 | Apache-2.0 (`LICENSE`) | Alternative backend WASI adapter |
| G | github.com/yuin/goldmark | v1.4.13 | MIT (`LICENSE`) | Transitive upstream tooling Markdown |
| G | golang.org/x/mod | v0.41.0 | BSD-3-Clause (`LICENSE`) | Transitive upstream module tooling |
| G | golang.org/x/net | v0.59.0 | BSD-3-Clause (`LICENSE`) | Transitive RPC/test networking |
| G | golang.org/x/sync | v0.23.0 | BSD-3-Clause (`LICENSE`) | Transitive upstream tooling synchronization |
| G | golang.org/x/term | v0.46.0 | BSD-3-Clause (`LICENSE`) | Transitive crypto terminal helpers |
| G | golang.org/x/tools | v0.49.0 | BSD-3-Clause (`LICENSE`) | Upstream tooling/test dependency |
| G | golang.org/x/xerrors | v0.0.0-20190717185122-a985d3407aa7 | BSD-3-Clause (`LICENSE`) | Historical upstream tool errors |
| G | google.golang.org/genproto/googleapis/rpc | v0.0.0-20260526163538-3dc84a4a5aaa | Apache-2.0 (`LICENSE`) | Alternative backend RPC messages |
| G | google.golang.org/grpc | v1.83.2 | Apache-2.0 (`LICENSE`) | Alternative plugin RPC |
| G | google.golang.org/protobuf | v1.36.11 | BSD-3-Clause (`LICENSE`) | Alternative RPC/test serialization |
| G | gopkg.in/check.v1 | v0.0.0-20161208181325-20d25e280405 | BSD-2-Clause (`LICENSE`) | Transitive upstream YAML tests |
| G | gopkg.in/yaml.v3 | v3.0.0-20200313102051-9f266ea9e77c | MIT AND Apache-2.0 (`LICENSE`) | Historical upstream test configuration |

The Go toolchain/standard library uses BSD-3-Clause. The repository's pinned
staticcheck is a separate development tool, not a selected or linked product
module. Its own graph is not mixed into the selected-module inventory.

### Embedded PDFium

The go-pdfium README calls PDFium Apache-2.0. The upstream
[PDFium LICENSE](https://pdfium.googlesource.com/pdfium/+/refs/heads/main/LICENSE)
contains BSD-3-Clause and Apache-2.0 notices. The binding's MIT license does not
replace PDFium or third-party component notices. In `go-pdfium v1.21.3`,
`internal/pdfium_wasm/pdfium.wasm` (5,754,045 bytes, SHA-256
`d1dbc423597c0c65cd932cd1bb6a452fdc457a1f3b5009d3d5ec4ca768c47f53`) ships without
a consolidated embedded-component notice bundle and has no WebAssembly custom
sections. `go-pdfium`'s `experimental/BENCHMARKS.md` identifies it as PDFium
Chromium branch `8057`, and `NATIVE_VS_WEBASSEMBLY.md` describes it as a release
AGG build (no V8/XFA) using patches from the `wasm-standalone` branch of
`github.com/jerbob92/pdfium-binaries` (patch inventory as of `e33a1ef`,
2026-08-23; `NATIVE_VS_WEBASSEMBLY.md` notes `webassembly/pdfium.wasm` was
rebuilt the same day, and its link to the current `internal/pdfium_wasm/pdfium.wasm`
path is inferred). Neither the module nor the binary records the exact upstream PDFium Git commit
hash or a build-generated component manifest, and the module audit is not proof
of a complete native-component SBOM. On 2026-12-27, the owner (Tomas Hajek)
granted sign-off to proceed for binary releases with the stock PDFium notices in
[third-party notices](third-party-notices.md) and the consolidated `make notices`
bundle; re-verify the inventory whenever the pinned `go-pdfium` version changes.

### Test corpus

The project includes five synthetic PDFs under [Apache-2.0](../LICENSE). The project authors created each one
for a regression test.

- [`internal/pdf/testdata/xref-stream-panic.pdf`](../internal/pdf/testdata/xref-stream-panic.pdf)
- [`internal/rules/document/testdata/encrypted-no-permissions-key.pdf`](../internal/rules/document/testdata/encrypted-no-permissions-key.pdf)
- [`internal/rules/document/testdata/encrypted-permissions-key-present.pdf`](../internal/rules/document/testdata/encrypted-permissions-key-present.pdf)
- [`internal/rules/structure/testdata/objr/ObjrExtGStateTarget-fccadf63.pdf`](../internal/rules/structure/testdata/objr/ObjrExtGStateTarget-fccadf63.pdf)
- [`internal/rules/structure/testdata/objr/ObjrPatternTarget-ad4bcdac.pdf`](../internal/rules/structure/testdata/objr/ObjrPatternTarget-ad4bcdac.pdf)

Tests also build documents with `internal/pdftest`. `make check` runs offline without third-party PDFs.
To fetch third-party corpus fixtures separately, run `go run ./scripts/corpus fetch`. The
[corpus manifest](corpus/README.md) records the sources, licences and required attributions.

## Published reference data

These tables in the source come from published documents. They are data, not Go
modules, and add no dependency.

| Data | Where | Source | Terms |
| --- | --- | --- | --- |
| Metrics of the standard 14 fonts | `internal/rules/contrast/standard_fonts.go`, vertical metrics also in `internal/facts/content_geometry.go` | Adobe Core 14 AFM files, read by `scripts/gen-standard-fonts` | [Adobe Core 14 AFM licence](adobe-core14-afm-license.md): use, copying and distribution for any purpose, with the notices kept and modifications noted |
| Failure conditions that software can decide | `internal/rule/conditions.go` | Matterhorn Protocol 1.1, Copyright 2021 PDF Association, <https://pdfa.org/resource/the-matterhorn-protocol/> | [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/). Modified: only the machine-checkable conditions, with shortened wording and in places a more exact clause |
| Standard strings and predefined encodings of the Compact Font Format, and the standard Macintosh glyph order for TrueType `post` tables (`macGlyphList`) | `internal/fontprog/names.go` | Adobe Technical Note #5176, The Compact Font Format Specification, appendices A and B, Copyright 1996-1998, 2000, 2003 Adobe Systems Incorporated, <https://adobe-type-tools.github.io/font-tech-notes/pdfs/5176.CFF.pdf> | The note reserves all rights and states no separate licence for its tables. The source has only the glyph names and codes that a reader of the format needs, and none of the note's text. `macGlyphList` is not from the note: it is the published order of 258 glyph names that `post` tables refer to by number. Owner (Tomas Hajek) granted sign-off on 2026-12-27 to proceed |
| Names of the characters in the Symbol font (`symbolNames`, 189 names) | `internal/facts/text_map.go` | ISO 32000-1:2008, Annex D.5, "Symbol Set and Encoding", in the [copy that Adobe publishes](https://opensource.adobe.com/dc-acrobat-sdk-docs/pdfstandards/PDF32000_2008.pdf) | The source has only the glyph names, which are also in the Adobe Glyph List. [Compared with the standard](#comparison-of-the-symbol-names) |

### Comparison of the Symbol names

Compared on 2026-12-26 with the table in Annex D.5, printed pages 668 to 670 of that copy (SHA-256
`9de0ca9e8570d6209e8bd48a355be8eb6ec376acfc3fc3ae97cd8730351417ff`). The text of the table was extracted with
`pdftotext -layout`, and every pair of a name and an octal code was read from it.

- The table has 189 rows, with 189 different names and 189 different codes.
- `symbolNames` has the same 189 names: none is missing, none is added and none is spelled differently.
- As a check of the extraction, the 189 names and codes were compared with the encoded characters of Adobe's `Symbol.afm`
  (the file that `scripts/gen-standard-fonts` pins). They are equal. That file also has `apple`, which has no code there
  and is not in Annex D.5, so it is not in `symbolNames`.

A test pins the number of names and the SHA-256 of the sorted list, and checks that the Adobe Glyph List has each name.

## Document-language code tables

The `document-language-names-known-language` rule answers ISO 639 membership from two public code
tables. `scripts/document-language-membership/generate.py` rebuilds them into
`internal/rules/document/language_codes_data.go`, the only copy in the
repository. They are public data, not a Go module: this adds no dependency.

| Source | File | SHA-256 |
| --- | --- | --- |
| Library of Congress, ISO 639-2 Registration Authority | `iso639-2.txt` from <https://www.loc.gov/standards/iso639-2/ISO-639-2_utf-8.txt> | `42b71885e4dc885559fda5ad059fd81838cf4782cedb5fd08cc3431f7d067371` |
| SIL Global, ISO 639-3 Language Coding Agency (`SIL-639-3`) | `iso-639-3.tab` extracted from [`iso-639-3_Code_Tables_20260715.zip`](https://iso639-3.sil.org/sites/iso639-3/files/downloads/iso-639-3_Code_Tables_20260715.zip) and saved as `iso639-3.tab` | `7a5ac370703ea0897356a8c383f2147865caf479e41c1c7bd96cc4c5f65e6907` |

The SIL checksum in the table covers the extracted file. The `archive_sha256` field in
[`sources.json`](../scripts/document-language-membership/sources.json) pins the ZIP archive to
`7c6d4d2250d6432d3bf20e838b53b27e7d3dfe847402b03ed7505516b411af86`.

Attribution:

- ISO 639-2 code list: Library of Congress, the ISO 639-2 Registration Authority
  (loc.gov).
- ISO 639-3 code tables: sil.org, source iso639-3.sil.org.

The ISO 639-3 Code Tables Terms of Use allow the code set to be incorporated
into software products, commercial or not, provided that attribution is given to
iso639-3.sil.org, that the identifiers are not modified or extended (privately
agreed qaa to qtz extensions excepted, and those are not distributed publicly),
that added information is marked as not part of the standard, and that the ISO
639-3 website is the only authorized distribution site. The Library of Congress
publishes no explicit licence statement for the code list; its general legal
notice says it generally does not own the rights to materials in its
collections.

The third SIL condition requires that the product provide no means to
redistribute the code set. It does not explicitly address an embedded generated
lookup table; on 2026-12-27, the owner (Tomas Hajek) granted sign-off to proceed
with `internal/rules/document/language_codes_data.go` while retaining the
attributions above.

# Releasing uacheck

This runbook covers the public source tree, the `ua1.dev/uacheck` vanity import path, third-party notices,
cross-compiled release archives and release checks.

A public source or binary release requires final sign-off from both the owner and legal.

## 1. Clean export verification

Start from a reviewed source snapshot without development history. Check that the only PDFs in the
tree are the [five synthetic test files](licenses.md#test-corpus). Exclude third-party PDFs and the
tests and documentation that require them. Run `make check` and `make notices` offline before tagging.

## 2. Public module path and `ua1.dev` vanity import

Use `ua1.dev/uacheck` in `go.mod`, Go imports and tests.

Serve the Go vanity import metadata on `https://ua1.dev/uacheck` (and any subpackage path beneath it) whenever
`?go-get=1` is requested:

```html
<!DOCTYPE html>
<html>
<head>
<meta charset="utf-8">
<meta name="go-import" content="ua1.dev/uacheck git https://github.com/hajekt2/uacheck">
<meta name="go-source" content="ua1.dev/uacheck https://github.com/hajekt2/uacheck https://github.com/hajekt2/uacheck/tree/main{/dir} https://github.com/hajekt2/uacheck/blob/main{/dir}/{file}#L{line}">
</head>
</html>
```

Verify the endpoint with `curl -fsS 'https://ua1.dev/uacheck?go-get=1'`.

Because `go.mod` carries a `replace` directive for the `pdfcpu` fork ([pdfcpu fork](pdfcpu-fork.md)),
`go install ua1.dev/uacheck/cmd/uacheck@version` does not work; users either download a release archive or build from a
checkout.

## 3. Consolidated third-party notices

Generate the consolidated notice bundle for binary releases:

```sh
make notices
```

This runs `scripts/collect-notices` and writes `build/THIRD-PARTY-NOTICES.txt` containing:

1. `uacheck` `LICENSE` and `NOTICE`.
2. Go standard library `LICENSE` (from the active toolchain's `GOROOT`).
3. Verbatim `LICENSE*`, `COPYING*` and `NOTICE*` files for every third-party Go module and nested linked package linked
   into `./cmd/uacheck` and `./internal/raster` with `CGO_ENABLED=0` (failing if any linked module has no licence file).
4. `docs/third-party-notices.md`, `docs/adobe-core14-afm-license.md` and `docs/adobe-glyph-list-license.md`.

Every binary archive must ship `LICENSE`, `NOTICE` and `THIRD-PARTY-NOTICES.txt`.

## 4. Cross-compiling release archives

Build from a clean, tagged export checkout with `CGO_ENABLED=0` and `-trimpath` for all six release targets:

- `linux/amd64`
- `linux/arm64`
- `darwin/arm64`
- `darwin/amd64`
- `windows/amd64`
- `windows/arm64`

Write staged archives under `build/dist/` so `scripts/check-wall.sh` (which exempts `build/*` from the 5 MB file-size
limit) does not trip on release archives if `make check` is run afterwards:

```sh
VERSION=v0.2.0   # replace with the release tag
make notices
mkdir -p build/dist

for target in \
  linux/amd64 \
  linux/arm64 \
  darwin/arm64 \
  darwin/amd64 \
  windows/amd64 \
  windows/arm64; do
  GOOS=${target%/*}
  GOARCH=${target#*/}
  ext=""
  if [ "$GOOS" = "windows" ]; then ext=".exe"; fi

  stage="build/dist/uacheck_${VERSION}_${GOOS}_${GOARCH}"
  rm -rf "$stage"
  mkdir -p "$stage"

  CGO_ENABLED=0 GOOS="$GOOS" GOARCH="$GOARCH" \
    go build -trimpath \
    -ldflags "-X main.toolVersion=${VERSION}" \
    -o "${stage}/uacheck${ext}" ./cmd/uacheck

  cp LICENSE NOTICE "$stage/"
  cp build/THIRD-PARTY-NOTICES.txt "$stage/THIRD-PARTY-NOTICES.txt"

  if [ "$GOOS" = "windows" ]; then
    (cd build/dist && zip -qr "uacheck_${VERSION}_${GOOS}_${GOARCH}.zip" "uacheck_${VERSION}_${GOOS}_${GOARCH}")
  else
    tar --owner=0 --group=0 --numeric-owner -C build/dist -czf "build/dist/uacheck_${VERSION}_${GOOS}_${GOARCH}.tar.gz" "uacheck_${VERSION}_${GOOS}_${GOARCH}"
  fi
  rm -rf "$stage"
done

(cd build/dist && sha256sum uacheck_"${VERSION}"_*.tar.gz uacheck_"${VERSION}"_*.zip > SHA256SUMS.txt)
```

Verify that `uacheck version` reports the exact tag (and not `0.0.0-dev` or `-dirty`) and that each archive contains the
binary, `LICENSE`, `NOTICE` and `THIRD-PARTY-NOTICES.txt`.

## 5. Pre-release checklist

Engineering checks:

- [ ] The [clean export checks](#1-clean-export-verification) pass on the release commit.
- [ ] `make notices` succeeds and `THIRD-PARTY-NOTICES.txt` is included in every binary archive.
- [ ] Cross-compilation succeeds for all six targets (`linux/amd64`, `linux/arm64`, `darwin/arm64`, `darwin/amd64`,
      `windows/amd64`, `windows/arm64`) and `SHA256SUMS.txt` is generated.
- [ ] Real macOS and Windows smoke verification completed: run the manual-dispatch `Platform Smoke` workflow
      (`.github/workflows/platform-smoke.yml`) on `macos-latest` and `windows-latest` (covering `uacheck version`,
      `rules`, `check`, `inspect`, `diff`, `collect-notices`, and platform-sensitive/native Go tests) and separately
      verify interactive Ctrl+C/interrupt handling on real hosts (see [platforms](usage.md#platforms)).
- [ ] `https://ua1.dev/uacheck?go-get=1` serves the `go-import` meta tag above.

Owner and legal sign-off gates (see [licences](licenses.md#open-before-a-public-release)):

- [x] **Adobe Technical Note #5176**: owner (Tomas Hajek) granted sign-off on 2026-12-27 to proceed with the CFF
      standard string and predefined encoding tables in `internal/fontprog/names.go`.
- [x] **SIL Global ISO 639-3 condition 3**: owner (Tomas Hajek) granted sign-off on 2026-12-27 to proceed with the
      embedded generated ISO 639-3 language code table in `internal/rules/document/language_codes_data.go`.
- [x] **Embedded PDFium WASM notices** (for binary releases): owner (Tomas Hajek) granted sign-off on 2026-12-27 to
      proceed with [third-party notices](third-party-notices.md) and the `make notices` consolidated bundle (noting that
      `go-pdfium v1.21.3` does not ship an upstream PDFium Git commit hash or build-generated component manifest).
- [ ] **Final sign-off**: recorded approval from both the owner and legal for source publication and for binary
      distribution.

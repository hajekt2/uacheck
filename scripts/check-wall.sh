#!/usr/bin/env bash
# Scan the working tree, including untracked/ignored files, but not Git metadata.
# Exact allow-list paths exempt size only. Forbidden artifact types stay forbidden.
set -euo pipefail

root=${1:-"$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"}
cd -- "$root"
allowlist=scripts/wall-allowlist.txt
if [[ ! -f "$allowlist" || -L "$allowlist" ]]; then
  printf 'wall: missing or symlinked allow-list: %s\n' "$allowlist" >&2
  exit 1
fi
failed=0

files=$(mktemp)
trap 'rm -f -- "$files"' EXIT
find . -path ./.git -prune -o \( -type f -o -type l \) -print0 >"$files"
while IFS= read -r -d '' file; do
  path=${file#./}
  if [[ -L "$file" ]]; then
    printf 'wall: symlinks are not allowed: %q\n' "$path" >&2
    failed=1
    continue
  fi
  # Match the extension of the base name, not a suffix of the whole path: a
  # trailing space or dot ("tool.dll ", "x.dll.") escapes a *.dll-style glob.
  base=${path##*/}
  base=$(printf '%s' "$base" | tr '[:upper:]' '[:lower:]')
  while [[ -n "$base" && "$base" == *[.[:space:]] ]]; do
    base=${base%[.[:space:]]}
  done
  if [[ "$base" == *.* ]]; then
    case "${base##*.}" in
    dll | exe | msi | onnx | pt | safetensors | resources | resx)
      printf 'wall: forbidden artifact: %q\n' "$path" >&2
      failed=1
      continue
      ;;
    esac
  fi
  size=$(wc -c <"$file")
  # 5 MB means 5,000,000 bytes, not 5 MiB. A larger file needs an exact path.
  # Exception: build/ is `make build` output, not source, and the compiled CLI
  # always exceeds the limit, so `make build && make check` must not fail here.
  # The symlink and artifact-type rules above still scan build/, so a vendor
  # binary dropped there stays forbidden; only its size stops being a finding.
  if [[ "$path" != build/* ]] && ((size > 5000000)); then
    if [[ "$path" == *$'\n'* ]] || ! grep -Fqx -- "$path" "$allowlist"; then
      printf 'wall: file exceeds 5 MB (%s bytes): %q\n' "$size" "$path" >&2
      failed=1
    fi
  fi
done <"$files"

if ((failed)); then
  exit 1
fi
printf 'wall: passed\n'

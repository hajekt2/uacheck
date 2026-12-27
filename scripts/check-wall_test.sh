#!/usr/bin/env bash
set -euo pipefail
checker="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)/check-wall.sh"
root=$(mktemp -d)
trap 'rm -rf -- "$root"' EXIT
mkdir -p "$root/scripts"
: >"$root/scripts/wall-allowlist.txt"

expect_pass() {
  if ! bash "$checker" "$root" >"$root/output" 2>&1; then
    printf 'wall test failed (expected pass): %s\n' "$1" >&2
    exit 1
  fi
}
expect_fail() {
  if bash "$checker" "$root" >"$root/output" 2>&1; then
    printf 'wall test failed (expected rejection): %s\n' "$1" >&2
    exit 1
  fi
  if ! grep -Fq -- "$2" "$root/output"; then
    printf 'wall test failed (wrong diagnostic): %s\n' "$1" >&2
    exit 1
  fi
}

expect_pass 'empty tree'
printf 'source\n' >"$root/file with spaces.go"
expect_pass 'ordinary file with spaces'
for ext in dll exe msi onnx pt safetensors resources resx DLL ONNX; do
  artifact="nested $ext.$ext"
  touch "$root/$artifact"
  expect_fail "$ext artifact" 'forbidden artifact'
  # The allow-list must not override artifact bans.
  printf '%s\n' "$artifact" >"$root/scripts/wall-allowlist.txt"
  expect_fail "allow-listed $ext artifact" 'forbidden artifact'
  rm -- "$root/$artifact"
done
: >"$root/scripts/wall-allowlist.txt"
truncate -s 5000000 "$root/large file.dat"
expect_pass 'exactly 5 MB'
truncate -s 5000001 "$root/large file.dat"
expect_fail 'over 5 MB' 'exceeds 5 MB'
printf 'large*\n' >"$root/scripts/wall-allowlist.txt"
expect_fail 'glob does not exempt' 'exceeds 5 MB'
printf 'large file.dat\n' >"$root/scripts/wall-allowlist.txt"
expect_pass 'exact size exemption'
rm -- "$root/large file.dat"
# `make build` writes build/uacheck: a compiled, git-ignored build artifact that
# is always larger than the limit. The wall guards source, so the build output
# directory is exempt from the size rule with no allow-list entry, while the
# artifact-type rule still scans it and a vendor binary there stays forbidden.
mkdir -p "$root/build"
truncate -s 5000001 "$root/build/uacheck"
expect_pass 'build output exempt from the size limit'
touch "$root/build/vendor.dll"
expect_fail 'vendor binary in build output still forbidden' 'forbidden artifact'
rm -r -- "$root/build"
ln -s /nonexistent "$root/link"
expect_fail 'symlink' 'symlinks are not allowed'
rm -- "$root/link"
mkdir -p "$root/.git/objects"
touch "$root/.git/objects/metadata.dll"
expect_pass 'Git metadata excluded'
mkdir -p "$root/corpus/.git"
touch "$root/corpus/.git/hidden.exe"
expect_fail 'nested .git cannot hide an artifact' 'forbidden artifact'
rm -- "$root/corpus/.git/hidden.exe"
rm -- "$root/scripts/wall-allowlist.txt"
expect_fail 'missing allow-list' 'missing or symlinked allow-list'

printf 'wall tests: passed\n'

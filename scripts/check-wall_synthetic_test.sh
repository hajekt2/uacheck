#!/usr/bin/env bash
# Synthetic fixtures for the wall guard (scripts/check-wall.sh).
#
# Every artifact here is an empty or sparse file this script creates itself.
# The wall guard is name-, type- and size-based, so synthetic names are enough to exercise it.
#
# Fixtures live only inside one mktemp tree that the EXIT trap removes, so a
# failing run leaves nothing behind. The crash phase at the bottom proves that.
set -euo pipefail

checker="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)/check-wall.sh"
self="${BASH_SOURCE[0]}"

# crash builds fixtures, records that it reached the failing point, then dies
# part-way through. The main run below checks that the EXIT trap still removed
# the whole fixture tree. It runs first so it never executes the full suite.
if [[ ${1:-} == crash ]]; then
  marker=${2:?crash marker path required}
  crash_root=$(mktemp -d "${TMPDIR:-/tmp}/uacheck-wall-synthetic-crash.XXXXXX")
  trap 'rm -rf -- "$crash_root"' EXIT INT TERM
  printf 'crash-root %s\n' "$crash_root"
  mkdir -p "$crash_root/tree/scripts"
  : >"$crash_root/tree/scripts/wall-allowlist.txt"
  truncate -s 1 "$crash_root/tree/tool.dll"
  bash "$checker" "$crash_root/tree" >/dev/null 2>&1 || true
  : >"$marker"
  exit 7
fi

# hang builds fixtures and then waits to be interrupted, so the main run below
# can send SIGTERM and check that the trap still removed the fixture tree.
if [[ ${1:-} == hang ]]; then
  marker=${2:?hang marker path required}
  hang_root=$(mktemp -d "${TMPDIR:-/tmp}/uacheck-wall-synthetic-hang.XXXXXX")
  trap 'rm -rf -- "$hang_root"' EXIT
  trap 'rm -rf -- "$hang_root"; exit 143' INT TERM
  printf 'hang-root %s\n' "$hang_root"
  mkdir -p "$hang_root/tree/scripts"
  : >"$hang_root/tree/scripts/wall-allowlist.txt"
  truncate -s 1 "$hang_root/tree/tool.dll"
  : >"$marker"
  sleep 30 &
  wait $!
  exit 0
fi

# Fixture budget. A bad loop must not fill the disk: the script fails closed if
# it creates more entries or more bytes than these caps allow. The over-size
# fixtures are sparse, so the byte cap bounds the logical size, not blocks.
readonly max_fixtures=200
readonly max_bytes=40000000
created=0
written=0

fail() {
  printf 'synthetic wall test failed: %s\n' "$1" >&2
  exit 1
}

[[ -f "$checker" ]] || fail "missing wall checker: $checker"

# Every fixture tree is created under one parent directory. The single trap is
# what bounds cleanup: it runs on a normal exit, on any fail() exit, and when a
# signal interrupts the run.
parent=$(mktemp -d "${TMPDIR:-/tmp}/uacheck-wall-synthetic.XXXXXX")
trap 'rm -rf -- "$parent"' EXIT INT TERM
case "$parent" in
"$(pwd)"/*) fail "fixture tree escaped the working directory: $parent" ;;
esac

# prefixed_line returns the remainder of the first line that starts with the
# given label, using only shell builtins so the fixtures need no extra tools.
prefixed_line() {
  local label=$1 line value=""
  while IFS= read -r line; do
    if [[ "$line" == "$label "* ]]; then
      value=${line#"$label" }
      break
    fi
  done <<<"$2"
  printf '%s\n' "$value"
}

phase=0
root=""
out="$parent/out"
err="$parent/err"
# cwd is where the wall checker runs, so a relative root can be tested too.
start_cwd=$PWD
cwd=$start_cwd

# new_tree starts one fixture tree with a valid, empty allow-list.
new_tree() {
  phase=$((phase + 1))
  root="$parent/$(printf '%02d' "$phase")"
  mkdir -p "$root/scripts"
  : >"$root/scripts/wall-allowlist.txt"
  created=$((created + 2))
}

# touch_artifact <relative path> [bytes]: count every fixture against the budget.
touch_artifact() {
  local path="$root/$1" bytes=${2:-0}
  mkdir -p "$(dirname -- "$path")"
  if ((bytes > 0)); then
    truncate -s "$bytes" -- "$path"
  else
    : >"$path"
  fi
  created=$((created + 1))
  written=$((written + bytes))
  ((created <= max_fixtures)) || fail "fixture budget exceeded: $created entries"
  ((written <= max_bytes)) || fail "fixture byte budget exceeded: $written bytes"
}

allow() { printf '%s\n' "$1" >"$root/scripts/wall-allowlist.txt"; }

expect_pass() {
  local label=$1 target=${2:-$root}
  if ! (cd -- "$cwd" && bash "$checker" "$target") >"$out" 2>"$err"; then
    printf 'expected pass: %s\n%s\n' "$label" "$(cat "$err")" >&2
    fail "$label"
  fi
}

# expect_fail <label> <needle> [root]: the run must exit 1 and name the fixture.
expect_fail() {
  local label=$1 needle=$2 target=${3:-$root}
  local status=0
  (cd -- "$cwd" && bash "$checker" "$target") >"$out" 2>"$err" || status=$?
  if ((status != 1)); then
    printf 'expected exit 1, got %s: %s\n' "$status" "$label" >&2
    fail "$label"
  fi
  if ! grep -Fq -- "$needle" "$err"; then
    printf 'wrong diagnostic for %s: %s\n' "$label" "$(head -3 "$err")" >&2
    fail "$label"
  fi
}

# 1. A clean tree passes with one exact line on stdout and nothing on stderr.
new_tree
if ! bash "$checker" "$root" >"$out" 2>"$err"; then
  fail "empty tree rejected: $(cat "$err")"
fi
[[ "$(cat "$out")" == "wall: passed" ]] || fail "clean-run stdout changed: $(cat "$out")"
[[ ! -s "$err" ]] || fail "clean-run wrote to stderr: $(cat "$err")"

# 2. A forbidden artifact stays forbidden at any nesting depth and in any case.
new_tree
touch_artifact 'a/b/c/d/e/f/tool.DLL'
expect_fail 'deep nested artifact' 'forbidden artifact: a/b/c/d/e/f/tool.DLL'

# 3. Every banned extension, in a path with spaces, a quote and a newline.
new_tree
for ext in dll exe msi onnx pt safetensors resources resx DLL ONNX ResX; do
  touch_artifact "nested dir/it's/$(printf 'bad\nname').$ext"
done
expect_fail 'banned extensions in odd paths' 'forbidden artifact'
reported=$(grep -c 'forbidden artifact' "$err")
if [[ "$reported" != 11 ]]; then
  fail "one bad file hid another: $reported of 11 reported"
fi

# 4. An artifact named only by its extension, and under uppercase directories.
new_tree
touch_artifact '.dll'
expect_fail 'extension-only artifact name' 'forbidden artifact: .dll'
new_tree
touch_artifact 'A.B/C D/Tool.EXE'
expect_fail 'uppercase directories and extension' 'forbidden artifact: A.B/C\ D/Tool.EXE'

# 4b. A trailing space or dot after a banned extension must not dodge it.
# A *.dll-style suffix glob accepts every one of these three names.
new_tree
touch_artifact 'tool.dll '
touch_artifact 'model.onnx '
touch_artifact 'x.dll.'
expect_fail 'trailing space or dot cannot dodge the extension' 'forbidden artifact'
reported=$(grep -c 'forbidden artifact' "$err")
if [[ "$reported" != 3 ]]; then
  fail "trailing-name fixtures: $reported of 3 reported"
fi
for name in 'tool.dll ' 'model.onnx ' 'x.dll.'; do
  grep -Fq -- "forbidden artifact: $(printf '%q' "$name")" "$err" ||
    fail "trailing-name fixture not reported by name: $name"
done

# 5. A directory named like an artifact is not an artifact: the guard scans
#    files and links, so it must not reject a plain directory.
new_tree
mkdir -p "$root/tool.dll"
created=$((created + 1))
expect_pass 'directory named tool.dll'

# 6. Only the top-level .git is excluded. A nested .git directory is ordinary
#    content and cannot hide an artifact.
new_tree
mkdir -p "$root/.git/objects"
touch_artifact '.git/objects/hidden.dll'
expect_pass 'artifact under the top-level .git is out of scope'
new_tree
touch_artifact 'corpus/.git/deep/.git/hidden.exe'
expect_fail 'nested .git cannot hide an artifact' 'forbidden artifact: corpus/.git/deep/.git/hidden.exe'

# 7. The allow-list exempts size only. It never exempts an artifact type, and a
#    symlink stays a symlink even when its exact path is listed.
new_tree
touch_artifact 'reviewed/tool.dll'
allow 'reviewed/tool.dll'
expect_fail 'allow-list cannot exempt an artifact type' 'forbidden artifact: reviewed/tool.dll'
new_tree
ln -s /nonexistent "$root/linked.dat"
created=$((created + 1))
allow 'linked.dat'
expect_fail 'allow-list cannot exempt a symlink' 'symlinks are not allowed: linked.dat'

# 8. Symlink forms: dangling, pointing at an artifact, pointing at a name that
#    looks native, and pointing outside the tree. The outside artifact must not
#    be reported: the guard must not follow a link out of the scanned tree.
new_tree
ln -s /nonexistent "$root/dangling"
ln -s /usr/bin/java "$root/verapdf.dll"
ln -s /etc/passwd "$root/alias.dat"
created=$((created + 3))
expect_fail 'symlinks of every form' 'symlinks are not allowed'
new_tree
outside="$parent/outside"
mkdir -p "$outside"
: >"$outside/hidden.dll"
ln -s "$outside" "$root/join"
created=$((created + 3))
expect_fail 'symlinked directory' 'symlinks are not allowed: join'
if grep -Fq -- 'hidden.dll' "$err"; then
  fail "the guard followed a link out of the tree: $(cat "$err")"
fi

# 9. Size boundary and allow-list shape. Only an exact repository-relative path
#    exempts size; a prefix, glob, trailing space, CRLF or comment line does not.
new_tree
touch_artifact 'big.dat' 5000000
expect_pass 'exactly 5,000,000 bytes'
touch_artifact 'big.dat' 5000001
expect_fail 'one byte over 5 MB' 'exceeds 5 MB (5000001 bytes): big.dat'
allow 'big.dat'
expect_pass 'exact size exemption'
printf 'big.dat' >"$root/scripts/wall-allowlist.txt"
expect_pass 'size exemption without a trailing newline'
for entry in './big.dat' 'big.dat ' 'big*.dat' 'bi?.dat' '#big.dat' 'big.datx' 'big da.dat'; do
  printf '%s\n' "$entry" >"$root/scripts/wall-allowlist.txt"
  expect_fail "allow-list entry cannot exempt: $entry" 'exceeds 5 MB'
done
printf 'big.dat\r\n' >"$root/scripts/wall-allowlist.txt"
expect_fail 'CRLF allow-list entry cannot exempt' 'exceeds 5 MB'

# 10. A newline in a path is quoted in the diagnostic and never takes an
#     allow-list exemption.
new_tree
touch_artifact "$(printf 'bad\nname').dat" 5000001
allow "$(printf 'bad\nname').dat"
expect_fail 'newline path cannot take an exemption' "exceeds 5 MB (5000001 bytes): \$'bad\\nname.dat'"

# 11. A missing or symlinked allow-list fails closed: without it the size
#     exemptions are unknown, not empty by accident.
new_tree
rm -f -- "$root/scripts/wall-allowlist.txt"
expect_fail 'missing allow-list' 'missing or symlinked allow-list'
ln -s /nonexistent "$root/scripts/wall-allowlist.txt"
created=$((created + 1))
expect_fail 'symlinked allow-list' 'missing or symlinked allow-list'

# 12. The root argument: a directory with spaces, a trailing slash, a root path
#    with spaces and a quote, and a relative root must all give the same verdict
#    as the plain absolute path.
new_tree
touch_artifact 'nested dir/big file.dat' 5000001
expect_fail 'over-size under a directory with spaces' 'exceeds 5 MB'
allow 'nested dir/big file.dat'
expect_pass 'exact nested exemption'
expect_pass 'root with a trailing slash' "$root/"
odd="$parent/we ird'q"
mkdir -p "$odd/scripts"
: >"$odd/scripts/wall-allowlist.txt"
truncate -s 5000001 "$odd/big file.dat"
created=$((created + 4))
expect_fail 'root path with spaces and a quote' 'exceeds 5 MB' "$odd"
printf 'big file.dat\n' >"$odd/scripts/wall-allowlist.txt"
expect_pass 'exact exemption under an odd root' "$odd"
cwd="$parent"
expect_pass 'relative root' "$(basename -- "$odd")"
cwd=$start_cwd

# 13. The guard is read-only: a rejecting run must not add, remove or grow a
#     single file in the tree it scans.
new_tree
touch_artifact 'tool.dll'
touch_artifact 'big.dat' 5000001
before=$(find "$root" -mindepth 1 | wc -l)
before_bytes=$(find "$root" -type f -exec wc -c {} + | tail -1 | tr -d ' ')
expect_fail 'read-only scan fixture' 'forbidden artifact'
after=$(find "$root" -mindepth 1 | wc -l)
after_bytes=$(find "$root" -type f -exec wc -c {} + | tail -1 | tr -d ' ')
if [[ "$before" != "$after" || "$before_bytes" != "$after_bytes" ]]; then
  fail "the guard modified the scanned tree: $before/$before_bytes -> $after/$after_bytes"
fi

# 14. Cleanup is bounded: a run that dies part-way through still removes its
#     whole fixture tree. The marker written outside that tree proves the crash
#     phase reached its failing point, so a missing tree means the trap ran.
crash_log=$(bash "$self" crash "$parent/crash-marker" 2>/dev/null || true)
crash_root=$(prefixed_line crash-root "$crash_log")
[[ -n "$crash_root" ]] || fail 'crash phase reported no fixture tree'
[[ -f "$parent/crash-marker" ]] || fail 'crash phase never reached its failure point'
if [[ -e "$crash_root" ]]; then
  fail "crash phase left fixtures behind: $crash_root"
fi

# 15. An interrupted run is bounded the same way: SIGTERM must remove the
#     fixture tree instead of leaving it in the temporary directory.
hang_marker="$parent/hang-marker"
bash "$self" hang "$hang_marker" >"$parent/hang-log" 2>/dev/null &
hang_pid=$!
for _ in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15; do
  [[ -f "$hang_marker" ]] && break
  sleep 0.2
done
if [[ ! -f "$hang_marker" ]]; then
  kill -TERM "$hang_pid" 2>/dev/null || true
  fail 'interrupt phase never built its fixtures'
fi
hang_root=$(prefixed_line hang-root "$(<"$parent/hang-log")")
[[ -n "$hang_root" ]] || fail 'interrupt phase reported no fixture tree'
kill -TERM "$hang_pid" 2>/dev/null || true
wait "$hang_pid" 2>/dev/null || true
if [[ -e "$hang_root" ]]; then
  fail "interrupted run left fixtures behind: $hang_root"
fi

printf 'synthetic wall tests: passed\n'

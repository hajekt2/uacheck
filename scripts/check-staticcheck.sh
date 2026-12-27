#!/usr/bin/env bash
set -euo pipefail
if command -v staticcheck >/dev/null 2>&1; then
  staticcheck ./...
else
  printf '%s\n' 'staticcheck is required. Install with:' \
    "GOTOOLCHAIN=auto go install honnef.co/go/tools/cmd/staticcheck@${1:?version required}" \
    'Then add $(go env GOPATH)/bin to PATH and rerun make check.' >&2
  exit 1
fi

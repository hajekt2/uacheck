# 0003: Keep veraPDF outside the product

## Status

Accepted by the owner on 2026-10-15.

## Decision

uacheck must not include, link, launch or expose veraPDF, even as a separate
process. The command line has no flag that selects an engine or a runtime.

Only isolated test tooling outside the product may use an external validator.
The runtime, protocol and provisioning primitives under
`scripts/corpus/internal` cannot be imported by the product and are not built by
`make build`.

A test guard checks transitive imports, sources, the compiled binary and the
pinned self-worker launch chain. It is a safety tripwire, not a sandbox.

## Consequences

There is no delegated backend and no combined report. An empty output is not an
accessibility pass.

## Note, 2026-12-24

The runtime, protocol and provisioning primitives named above, and the `scripts/corpus/provision` command, are deleted:
nothing used them. The decision does not change. `make conformance` compares with a veraPDF report that the user makes.

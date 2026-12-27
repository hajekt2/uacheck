# pdfcpu fork: syntax provenance and no-repair reads

uacheck uses the owner-approved Apache-2.0 pdfcpu fork through `go.mod`.
[ADR 0008](adr/0008-no-repair-certificate.md) records the 2026-10-21 pin approval.
The 2026-11-07 pin moves to the fork fix that refuses a compressed object-zero
free-list head instead of panicking.
The 2026-11-14 pin adds the accepted duplicate dictionary key: the later
non-null value wins, a null value removes the key and no message is raised.
With the current pin, unused bad xref entries do not prevent opening. A read that
reaches one leaves the affected facts unknown, and an invalid catalog or page-tree
reference still refuses ([ADR 0008](adr/0008-no-repair-certificate.md)). The
owner approved the current pin on 2026-12-27.

| Item | Value |
| --- | --- |
| Upstream | `github.com/pdfcpu/pdfcpu` v0.16.2, tag commit `b41a41d5323f6119ff6a183ad3f287eb4a20a617` |
| Fork | https://github.com/hajekt2/pdfcpu (public) |
| Pin | `c748b62b24eff053202e1b45e4fda883a9f4c8d4` |
| Pin approval | 2026-12-27, owner |
| Replacement | `github.com/hajekt2/pdfcpu v0.16.3-0.20261115232744-c748b62b24ef` |
| Previous pin | `d1936d88f7500b100e56be1157d7af3d764b4458` (fork PR https://github.com/hajekt2/pdfcpu/pull/3) |
| Historical rollback (previous pin) | `github.com/hajekt2/pdfcpu v0.16.3-0.20261107122956-8ac70b848f13` |
| Historical rollback commit (previous pin) | `8ac70b848f1395bd392938281e62f361576e11cc` |

The original discard log remains enabled and bounded. It records object version,
slot path, replacement kind and consulted-trailer scope. Zero records cannot
prove that a legacy read avoided recovery.

`Configuration.NoRepair` refuses other recovery before it changes source meaning,
including deferred syntax parsing and stream decoding. The owner permits only
recorded free-head synthesis, object-zero generation correction and lowering an
oversized xref Size. A duplicated dictionary key is accepted, not repaired: the
later non-null value wins and a null value removes the key. The fork's
[NOREPAIR.md](https://github.com/hajekt2/pdfcpu/blob/c748b62b24eff053202e1b45e4fda883a9f4c8d4/NOREPAIR.md)
defines each allowance, typed refusal site, lazy policy and certificate lifetime.

The product first reads using its existing limits. Only a registered check that
reaches a missing proof requests a second read with NoRepair. A certificate also
requires the owned physical chain proof and no discard replacements/saturation.
Every selected object is materialized. The successful context replaces the
original parser graph and retains NoRepair for later decoding. The JSON facts
record each allowed normalization, and `no_repair_read_verified` records the
certificate. Plain syntax and title-only reads run once.

This proves a bounded syntax read, not complete PDF conformance, content codec
validity or accessibility. Per-check guards remain intact.

## Maintenance and rollback

Keep the opt-in policy, numeric refusal privacy, lazy-policy lifetime, allowed
normalization boundaries and bounded discard semantics when changing the fork.
No other dependency changed. Any further pin update needs owner approval.

Run fork parser/model and race tests, physical/source identity regressions,
certificate refusal controls, native-only boundary tests and `make check`.

No rollback target is recorded for the current pin. The historical rollback for
the previous pin restores the `8ac70b848f13` replacement, then runs `go mod download`
and `make check`. The NoRepair integration requires the new API, so revert its
product change together with the pin.

Because `go.mod` has a replacement directive, build from a checkout rather than
using `go install ua1.dev/uacheck/...@version`.

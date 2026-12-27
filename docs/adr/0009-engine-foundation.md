# 0009: Keep the uacheck platform and replace its check layer

## Status

Accepted by the owner on 2026-12-23.

Note of 2026-12-26: all 129 rules are native and `internal/checks` is gone. The 24 PDFs that tests read moved to
`internal/engine/testdata/` and `internal/rules/`. The other 222 PDFs of `internal/checks`, which no remaining test
reads, were removed, unlike what the table below says about keeping them.

## Question

Which engine should the [roadmap](../roadmap.md) build on? Four options were compared:

- **A. Improve in place.** Keep `internal/checks` and add missing rules and locations to it.
- **B. Build on pdfa11y** (Go, MIT) and move uacheck's renderer, font reader and limits there.
- **C. Keep the platform, replace the check layer.** Keep the PDF reader, worker, renderer, font reader and rule types.
  Rewrite the checks group by group on shared facts, and take ideas and test cases from the other tools.
- **D. Build on Horn** (Rust, MIT).

veraPDF is a reference only ([ADR 0003](0003-native-only-product.md)).

## Decision

**Option C.** The platform is better than the alternatives where it is hard to change later. The check layer is worse where
it can be replaced in steps.

## Evidence

Versions: uacheck of 2026-12-23, pdfa11y `257ebc29`, Horn 0.4.0, veraPDF 1.30.2. A file counts as failed when at least one
conformance error is reported. "Good" includes files that look wrong but that the standard allows.

| | uacheck | pdfa11y | Horn | veraPDF |
| --- | --- | --- | --- | --- |
| **New test files:** defects found, of 154 | 102 (66%) | 108 (70%) | 125 (81%) | 145 (94%) |
| the same without the 40 font defects, of 114 | 91 (80%) | 94 (82%) | 90 (79%) | 108 (95%) |
| could not decide, and said so | 9 | 0 | 0 | 1 |
| good files wrongly failed, of 70 | 10 | 25 | 14 | 4 |
| **veraPDF corpus:** bad files flagged, of 156 | 114 | 130 | 154 | 155 |
| good files wrongly failed, of 141 | 31 | 26 | 0 | 0 |
| **Reference suite:** good files wrongly failed, of 10 | 1 | 3 | 0 | 0 |
| Two figures without a description get two distinct locations | no | no | in prose only | yes |
| Can report "could not check" | yes | no | no | not assessed |

How to read this:

- The new files and their expected results were written from the standard. Three details of the good base files were corrected after a veraPDF run;
  then everything was frozen before uacheck, pdfa11y and Horn ran. They measure how many conditions a tool covers, not how often defects occur in
  real documents. One author wrote both files and expectations; veraPDF confirmed 145 of the 154 defects.
- After the results were read, three doubtful cases were taken out of the score. One of them helped uacheck: with it, uacheck has 19 false
  alarms, not 10.
- The veraPDF corpus is not a neutral test for the other tools. pdfa11y and Horn were developed against it, and it is veraPDF's own.
- Two corpus files labelled as bad (`7.10-t01-fail-a`, `-b`) are allowed by clause 7.10. uacheck is right not to flag them.

Median times on a shared 24-core machine with other work running, so differences below about 10% mean nothing. Each cell is wall time.

| | uacheck | with the patch from step 1 | pdfa11y | Horn | veraPDF |
| --- | --- | --- | --- | --- | --- |
| One small file (45 KB), 1 core | 0.13 s | 0.12 s | under 0.01 s | under 0.01 s | 2.5 s |
| Largest reference file (13 MB), 1 core | 8.6 s | 4.4 s | 1.0 s | 1.0 s | 8.5 s |
| 297 corpus files, 1 core | 41 s | 38 s | 0.6 s | 1.6 s | 13 s |
| 297 corpus files, 8 cores | 6.2 s | 5.4 s | 0.5 s | 1.4 s | 4.9 s |
| Peak memory, largest reference file | 522 MB | 522 MB | 112 MB | 178 MB | 553 MB |

**uacheck is the slowest tool on many small files,** slower even than veraPDF. It is the only one that starts a process for every file and the only
one that renders pages. How the time divides between the two is not yet measured. The first run on a machine also takes about 2.5 s to prepare the renderer.

**uacheck finds the fewest defects today,** although its difference from pdfa11y is too small to be sure of. That is the strongest argument against this decision. It is accepted for these reasons:

1. **The gap is known and can be closed.** Fonts account for all of Horn's lead. A font program reader already exists
   in `internal/fontprog`, and no check uses it yet. Of the 42 defects uacheck misses in silence, 29 have no rule at all.
2. **Honest unknowns are part of the platform.** Both alternatives can pass a file they could not read. In pdfa11y the reader
   hides read errors from the checks, so an "undecided" result would change most of the program.
3. **Untrusted files are contained.** Files of a few kilobytes make both alternatives crash or run without end, and a crash loses the
   whole batch. uacheck runs each file in its own process with a deadline and a size limit.
4. **Exact locations are within reach.** A prototype of 53 lines gave the two figures a separate page, box, object, structure path and marked
   content number, from facts the engine already has.
5. **Only uacheck renders pages,** which the contrast check needs and layout debugging will need.

Option A is rejected because of the check layer itself. `internal/checks` has 54,212 lines of code for 129 checks; by our
classification 26% of them are rule logic. It contains four extra content interpreters, and its validators reject any result with a location. Option B would
replace most of pdfa11y's reader, result types and tree walkers. Option D also needs a second language, has no shared
structure model, and ignores role maps in most structure rules. No veraPDF corpus file has a role map.

## What stays, what goes

| Part | Decision |
| --- | --- |
| `internal/pdf`, worker process and limits, `internal/raster`, `internal/rule` | Keep. Raise the limits that ordinary large files reach (1,000 pages, 10,000 structure nodes). |
| `internal/fontprog` | Keep, fix its open review points, connect it to rules. |
| `internal/checks` | Replace one group at a time, then delete the group. Keep its PDF fixtures. |
| Contrast check | Keep the measurement. Give it the shared content model. |
| From pdfa11y | The style: one small file per rule on one facts interface. Rule ideas for clauses 7.18, 7.20 and 7.21, and hint wording. |
| From Horn | A comparison tool for font rules, and the narrow triggers for human review questions. |

Reused text or code keeps its MIT notice. No new dependency is needed.

## Steps

1. **Fix wrong answers and speed now.** A role map loop of two types passes today; that is the worst kind of error. A patch of 63 lines makes the reference
   suite 2.7 times faster (15.4 s to 5.7 s) with byte-identical reports. It does little for small files, so also measure and reduce the
   fixed cost per file.
2. **New engine and report** with the old checks behind a bridge. A finding has an identity and a location or a reason why it is unknown. A run in
   which conformance rules could not decide gets its own exit code. Conditions without a rule are listed as not checked.
3. **First group: figures, headings, tables,** on one structure tree and one content model. This is also the roadmap's Phase 1.
4. **Fonts,** because most missing conditions are there.
5. **The other groups,** one at a time.

**Checkpoint after step 3.** Compare the new group with the old one: size, accuracy, speed and time per change. If it is not clearly smaller and at least
as accurate, stop and reconsider this decision before moving more groups.

Every step must keep or improve the results on the labelled corpora and the new test files. A changed result is listed with
the clause that justifies it.

## Consequences and risks

- This rewrites the largest package. We estimate about 30 reviewable changes, from the number of rule groups, not from a measured rate.
- Old and new checks run side by side for a while. The bridge must shrink with each group, and no new rule may be added to `internal/checks`.
- The public output changes once, in step 2, before any release.
- Rewriting may lose correct behaviour that only the old tests describe. The comparison above is the protection, and it is only as good as the files in it.
- Process isolation has a price in speed. If the fixed cost per file cannot be brought down, reuse a worker for several files and replace it after any failure.
- Tiny files with heavily shared or very deep structure still run into the deadline. The new structure tree must visit each node once.
- Licences do not decide between the options.

## Not established

- Accuracy on real documents. The files above do not measure it.
- Whether an agent completes the fix-and-verify loop. That is the test of Phase 1.

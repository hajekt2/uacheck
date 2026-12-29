# uacheck roadmap

The [vision](vision.md) defines the product goal. This roadmap defines how to test progress toward it.
Phases marked Done describe what is in this repository. The others describe proposed work. There are no release dates.

**Phases 0 to 4 are complete.** All 154 rules run on the new engine, and the old checks and the bridge to them are
gone. **The current priority is [public release readiness](#public-release-readiness).** Phases 5 and 6 wait until
after the first public release of the command line program and its use in CI.
This plan does not approve new dependencies, model weights or publication.

Complete means that the tests named below cover the criterion of the phase. It does not mean that uacheck finds
every defect: [Measurements](#measurements) has the numbers and the gaps.

## 0. Choose the foundation

**Done.** [ADR 0009](adr/0009-engine-foundation.md), accepted on 2026-12-23, keeps the platform and replaces the
check layer in steps. It records the comparison, the rejected alternatives, the migration cost and the remaining
risks. [Conformance testing](conformance-testing.md) describes how to measure uacheck against labelled files, and how to
generate the [defect set](conformance-testing.md#the-defect-set) of that comparison and score a checker on it.

The record does not assess local AI, which [section 6](#6-evaluate-optional-local-ai) covers.

## 1. Prove the agent workflow

**Done.** From the source of a document, the installed program and its built-in help, each supported defect can be
found, repaired at the source and verified. After one of two figures is repaired, the other one is still named. Open
questions go to a person and do not count as success.

- **Test:** the [repair workflow test](../cmd/uacheck/repair_workflow_test.go) runs the command line from a file
  with two figures without alternative text, a header cell without Scope and a skipped heading level, through
  repairing one figure, to the repaired file and a correct one. It does so for two different and for two equal
  figures, and follows the commands that the report names.
- **Measured:** 4 of 4 seeded defects are named with their page and structure path. A check of this file takes
  0.12 s.
- **Not measured:** how often real agents succeed. The test is a script that uses the program as an agent would.

## 2. Stabilise the diagnostic contract

**Done.** A person and a program get the same evidence for one issue from `uacheck show`, as text or JSON, without
the full report. The [report format](../spec/uacheck-report-1.schema.json) describes the fields and how it may
change. [Usage](usage.md#findings-and-their-ids) says what an ID does and does not prove.

- **Tests:** the [schema check](../internal/report/schema_test.go) also refuses a field that the schema does not
  list. The [report tests](../internal/report/file_test.go) apply it to failing, clean and unreadable files and to
  single findings, and cover unknown places and rules that do not apply. The
  [show test](../cmd/uacheck/show_test.go) covers a file that cannot be read, a time limit and a crash. The repair
  workflow test covers repeated elements.
- **Review needs:** `headings-present` asks a person about each paragraph that looks like a heading, with its place
  and the font sizes behind the question. The [heading review test](../cmd/uacheck/heading_review_test.go) covers it
  in every output format.
- **Measured:** each of the 483 conformance failures that the reports of the public files list has a place: 315 name
  a page, 11 only a structure path, and 157 are about the whole document.
- **Gaps:** `looks-like-heading` is the only review need about one place so far. How often it is right is not
  measured. The schema does not describe the JSON of `uacheck inspect`; [usage](usage.md#looking-into-a-file) does.
  Until the first release the format can change without a new version name.

## 3. Support accessibility debugging

**Done.** [`uacheck inspect`](usage.md#looking-into-a-file) connects the structure tree to the content of the pages.
It has views of the tree, the reading order, tables, figures and fonts. With `-finding ID` it leads from a finding
to its element, the elements around it, its content on the page, and the table, figure, font or colours behind it.
It keeps apart what the file says (`observed`), what uacheck worked out (`interpreted`) and each link that is not
known, with the reason (`unavailable`).

- **Tests:** the [inspect test](../cmd/uacheck/inspect_test.go) leads findings to their elements or to the reason
  why there is none, by tag, area and marked content. The [tests of the views](../internal/inspect/inspect_test.go)
  cover each view, damaged files and limits.
- **Measured:** of the 483 failures on the public files, 248 lead to a structure element. The other 235 give the
  reason: the finding is about the document (157), a font (42) or a page (24), its annotation is not in the
  structure tree (9), the file has no structure tree (2), or the content is an artifact (1).
- **Gaps:** without Scope or Headers, uacheck does not guess which header cells belong to a cell. It draws no
  picture of the page.

## 4. Detect regressions

**Done.** [`uacheck diff`](usage.md#comparing-with-a-baseline) compares two PDF files, directories or saved reports.
It separates new, resolved, uncertain and unchanged findings from changes in coverage and structure.

- **Test:** the [diff test](../cmd/uacheck/diff_test.go) finds a lost heading although the pages look the same,
  ignores other object numbers, and never calls an issue resolved that the new run could not assess. It does so for
  PDF files and for saved reports.
- **Measured:** each of the 126 defects of the defect set that fail a rule is a regression against its base
  document. The 238 documents in three other file layouts gave no regression in 714 comparisons. Six of these were
  uncertain, because two documents have a heading whose text cannot be read.
- **Gaps:** a heading is known by its level and the start of its text. A defect that no rule finds is no regression
  either, unless it takes a heading away.

## 5. Build an accessible web interface

**Deferred** until after the first public release.

Start with a local web application that calls the CLI and displays the document beside its findings.
Use the shared diagnostic contract for navigation, highlighting, evidence and manual review.
Evaluate self-hosting separately from any public upload service.

**Done when:** a keyboard and screen reader user can navigate the pilot findings and inspect the affected
content. The same input and settings produce the same assessments in the web interface and CLI.

## 6. Evaluate optional local AI

**Deferred** until after the first public release.

Prototype detection of visually apparent headings and tables that may disagree with the tag structure.
Compare predictions with human-reviewed examples across document types and languages. Measure missed issues,
false alarms, review effort, latency and memory on CPU-only machines.

**Done when:** the evaluation supports a documented decision to ship, revise or defer the model. Any shipped
model must run offline, identify its version, expose review evidence and leave deterministic assessments
unchanged. A model is not required for the first public release.

## Public release readiness

**Current priority.** The first public release is the command line program and its use in CI. Phases 5 and 6 are not
needed for it.

Ready:

- One native Go program for all 154 rules, with the commands of phases 1 to 4.
- [Usage](usage.md) with exit codes for CI, the [report schema](../spec/uacheck-report-1.schema.json) and the
  [SARIF mapping](../spec/sarif.md).
- Public [measurements](#measurements) that anyone with the public files can repeat, and a list of
  [known misses](../scripts/conformance/expectations.json).
- Reproducible builds with `make build`, which passes `-trimpath`: two clones of one commit in different directories
  gave the same bytes on Linux. Without it, the binary contains the path of the directory and differs.
- A licence for uacheck: [Apache-2.0](../LICENSE), selected by the owner on 2026-12-26, with owner copyright in
  [NOTICE](../NOTICE), a recorded 2026-12-27 owner approval of the current [pdfcpu fork](pdfcpu-fork.md) pin, a
  recorded 2026-12-27 owner (Tomas Hajek) sign-off to proceed on the three previously open licence/notice items (Adobe
  Technical Note #5176 tables in `internal/fontprog/names.go`, SIL Global ISO 639-3 condition 3 for
  `internal/rules/document/language_codes_data.go`, and the embedded PDFium WASM notices via
  [third-party notices](third-party-notices.md) and `make notices`; see [licences](licenses.md#open-before-a-public-release)),
  and `make notices` to generate a consolidated `build/THIRD-PARTY-NOTICES.txt` bundle for binary releases.
- [Offline tests](../CONTRIBUTING.md#checks) that use synthetic PDFs.
- A [release runbook](releasing.md) for the public source tree and binary archives.
- `scripts/check-wall.sh`, part of `make check`, which rejects symlinks, files over 5 MB (5,000,000 bytes) outside
  `build/`, and files with the extension `dll`, `exe`, `msi`, `onnx`, `pt`, `safetensors`, `resources` or `resx`. It
  goes by the name and size only, so it does not find a small binary with another name.

Needs the owner and legal:

- **Sign-off** of the release by both. (The three previously open licence/notice items - Adobe Technical Note #5176,
  SIL Global ISO 639-3 condition 3, and the embedded PDFium WASM notices, while still noting that `go-pdfium v1.21.3`
  does not ship an upstream PDFium Git commit hash - received owner sign-off from Tomas Hajek on 2026-12-27; see
  [licences](licenses.md#open-before-a-public-release).)

The `Platform Smoke` GitHub Actions workflow (`.github/workflows/platform-smoke.yml`) passed on macOS and Windows on
2026-12-27. The full test suite has run on Linux only ([platforms](usage.md#platforms)).

## Measurements

Measured on public files only. Accuracy is that of v0.2.0, measured on 2026-12-27. Places, time and memory were
measured on 2026-12-26 with 129 rules. [Conformance testing](conformance-testing.md) explains the columns and how to
repeat the scores:

```sh
make defect-set
make conformance CORPUS=/path/to/verapdf-ua1 REFSUITE=/path/to/reference-suite
```

**Accuracy.** Files that should fail:

| Set | Files | Caught | Another rule fails | Undecided | Missed |
| --- | --- | --- | --- | --- | --- |
| Defect set, layout `plain` | 154 | 149 (97%) | 3 | 1 | 1 |
| veraPDF PDF/UA-1 corpus | 156 | 147 (94%) | 1 | 1 | 7 |

Files that should pass:

| Set | Files | Clean | Undecided | False alarms |
| --- | --- | --- | --- | --- |
| Defect set, layout `plain` | 70 | 67 | 3 | 0 |
| veraPDF PDF/UA-1 corpus | 141 | 133 | 4 | 4 |
| PDF/UA reference suite | 10 | 9 | 1 | 0 |

- Every miss and false alarm is in the [list](../scripts/conformance/expectations.json) with its reason. The miss
  in the defect set and 4 of the 7 in the corpus are gaps to close. In the other 3, and in the 4 false alarms, the text
  of the standard supports uacheck and not the label.
- The 14 disputed files of the defect set are not scored. In the layouts `renum`, `objstm` and `recomp`, none of the
  238 documents gets another answer than in `plain`.
- The defect set shows which conditions uacheck covers. It does not show how often it is right about real documents.

**Reading order.** Four rules give advice and change no result: `blocks-read-top-down`, `lines-read-top-down`,
`table-cells-read-in-order` and `structure-elements-listed-once`. Measured on 2026-12-28 after v0.2.1:

| Set | Files with advice | What it is about |
| --- | --- | --- |
| Defect set, layout `plain`, all 238 files | 63 | The page and the tags do have another order. The nested list stands below the third item and is tagged in the second, or the letter lists a phrase before the start of its sentence. |
| PDF/UA-1 test corpus | 1 of 297 | A header row whose cells are tagged in another order than they stand in. |
| PDF/UA reference suite | 2 of 10 | 4 places that need no change: a term explained in the margin, a figure read after the text that names it, an introduction in a box, and the caption of a picture beside it. |

How often the findings are right was judged on 600 real tagged files that are not published. They are not a random
sample of all documents: most are contracts, insurance terms and price lists. Each finding was compared with the
page, with at most two for each file and rule:

| New finding | Findings | Files | Judged | Right | Doubtful |
| --- | --- | --- | --- | --- | --- |
| Block read after a later page | 66 | 24 | 33 | 32 | 1: a caption tagged as a paragraph |
| Table cell read too late | 126 | 28 | 36 | 35 | 1: a title and a column heading in one row |
| Text inside an element, new cases only | 1 | 1 | 1 | 1 | 0 |

One finding shows that a rule can be right, and not how often it is. No whole table row
out of order was found in the real files. The findings that were there before v0.2.0 were not judged again.

The rules stay silent when the evidence is weak. They miss, for example, two columns that are read in the wrong order,
cells exchanged between two rows, and blocks that are out of order on a page that is wider than high and before or
after another page. A block that is read after a later page is reported only when both blocks stand in the column of
the longest text of their page, more than one block stands there, and no article begins between them. So a short
heading at the edge or a narrow column can be missed.

**Replacement texts.** `replacement-text-matches-page` gives advice and changes no result. Measured on 2026-12-28:

| Set | Files with advice | What it is about |
| --- | --- | --- |
| Defect set, layout `plain`, all 238 files | 0 | |
| PDF/UA-1 test corpus | 8 of 297 | 5 texts have other words than the page, such as "Replacement text". 3 are empty over visible text. |
| PDF/UA reference suite | 0 of 10 | |

In the 600 real files it has 17 findings in 3 files. All were judged on the page, and all are right: 15 amounts in one
table that are read as nothing, a paragraph that is read as the name of an object, and a text that is cut off. The rule
was made with these files at hand, and 3 files are too few to say how often it is right in others. None of the 600
files has another number in the same text, so nothing is known about how often that finding is right.

It does not judge whether an alternative text describes a picture. It misses a single other word, a wrong number that is
also written in another way or beside other changes, an exchanged day and month, and other words beside an acronym. A
replacement that says the same in other words or another language is reported, because the rule cannot tell the two apart.

**Misleading headings.** Three rules give advice and change no result: `section-titles-tagged-headings`,
`heading-levels-match-numbers` and `headings-are-titles`. They are three because each needs another repair: tag the
title as a heading, change the level, or tag the text as a paragraph. Measured on 2026-12-29:

| Set | Files with advice | What it is about |
| --- | --- | --- |
| Defect set, layout `plain`, all 238 files | 1 | A paragraph that is tagged H. |
| PDF/UA-1 test corpus | 0 of 297 | |
| PDF/UA reference suite | 0 of 10 | |

The thresholds are uacheck's own and not values from a standard:

- A paragraph is compared with a look (font, size, weight and colour) that at least 3 headings have. These have to be at
  least half of all paragraphs and headings with it, and at most 2% of the running text may have it. The paragraph has at
  least 4 letters, and no other paragraph or heading has its text.
- The look alone is not enough. Running text, a line that ends with a colon, a list or a table of contents has to follow,
  and no heading, figure or line of the same look may stand right before. A section number replaces both signs. Without a
  second sign a paragraph that stands out keeps its question from `headings-present`.
- Levels are compared in a series of at least 2 consecutive section numbers, and the level that most of them have is the
  right one. Without such a level nothing is reported. A heading without a number ends the sections of its own level and
  below. The first number of a subsection may be 1 to 3. Entries of a table of contents with a row of dots are left out.
- Running text has at least 100 letters, is written in sentences, and looks like at least 10% of the running text in
  paragraphs. A single long question is a title.

How often the findings are right was judged on 4,459 real tagged files that are not published, mostly insurance terms,
contracts, price lists and forms. The rules were made with these files at hand. One finding for each file and each template
was compared with the page, layouts that occur once first. One finding counts all headings or paragraphs of its kind.

| Finding | Files | Headings or paragraphs | Judged | Right | Wrong | Doubtful |
| --- | --- | --- | --- | --- | --- | --- |
| Paragraph that looks like the headings | 126 | 260 | 30 | 28 | 1 | 1 |
| Subsection that is not on a lower level | 44 | 879 | 19 | 19 | 0 | 0 |
| Heading on another level than most of its series | 14 | 20 | 13 | 13 | 0 | 0 |
| Running text in a heading | 181 | 1,053 | 30 | 30 | 0 | 0 |

The wrong one is a line with a date below the title of a price list. The doubtful one is the name of a company above its
address. The files with wrong levels come from only 19 and 13 templates. All were judged, and all but 3 were known from
earlier rounds, so these two rows say less than the others.

What the rules find of one defect that was made in a file without such advice, with up to 80 files for each kind:

| Defect | Found |
| --- | --- |
| Title tagged as a paragraph | 22 of 80, and a question about 21 more |
| A quarter of the titles tagged as paragraphs | 301 of 555 titles, in 50 of 80 files |
| Subsection on the level of its section | 36 of 44 |
| Numbered heading one level lower than the one before it | 28 of 46 |
| Paragraph with at least 150 letters tagged as a heading | 67 of 80 |
| Sentence with 40 to 99 letters tagged as a heading | 1 of 80 |

They stay silent when the evidence is weak. A title is missed when fewer than three headings look the same, in a table,
right before a table, a figure or another heading, or when it stands twice in the document. Levels are compared by section
numbers only: headings of one look with different levels, and a subheading that is larger than the heading above it, are
often meant that way. Of 18 such larger subheadings that were judged, about half were. A long text in a look of its own is
not reported, because a real title can be long. The number of a page that is tagged as a heading is not looked for.
Headings in invisible text, as over a scan, are left out. In 100 of the files a rule is undecided because the text of a
heading cannot be read.

**Places.** The defect set has 12 files with the same defect twice. In 8 of them each defect has findings with a
structure path of its own. In 2, both are reported without separate places: two findings about the document, and one
finding about a page that counts two. In 1, one is a failure and the other a warning. In 1, both are missed.

**Coverage.** `uacheck rules` lists 154 rules: 94 for conformance and 60 for quality. All 87 conditions of the
Matterhorn Protocol that software can decide now have a rule (0 of 87 unchecked).

**Time and memory.** On 8 cores of an AMD Ryzen Threadripper PRO 5965WX under Linux, with a filled
[renderer cache](usage.md#renderer-cache). Memory is the peak of the largest process.

| `uacheck check -format jsonl -rules -limit 0 -jobs 8` | Files | Wall time, median of 3 | Memory |
| --- | --- | --- | --- |
| Defect set, layout `plain` | 238 | 3.1 s | 77 MiB |
| veraPDF PDF/UA-1 corpus | 297 | 2.6 s | 167 MiB |
| PDF/UA reference suite | 10 | 5.3 s | 551 MiB |

**One small file.** `broken.pdf` is the file with four defects from the repair workflow test, with two different
figures (36 KB, 3 pages). `base-report.pdf` is a correct document of the defect set (35 KB, 3 pages). Wall time is
the median of 30 runs. The first run on a computer fills the renderer cache and takes about 2.5 s.

| Command | `broken.pdf` | `base-report.pdf` |
| --- | --- | --- |
| `check` | 0.12 s, 6.2 KB | 0.12 s, 4.6 KB |
| `check -format json` | 0.12 s, 11.9 KB | 0.12 s, 9.2 KB |
| `check -format json -rules -limit 0` | 0.12 s, 25.9 KB | 0.12 s, 23.2 KB |
| `show -format json`, one finding | 0.12 s, 1.2 KB | |
| `inspect` | 0.02 s, 11.8 KB | 0.02 s, 11.6 KB |
| `inspect -format json -finding`, one finding | 0.12 s, 4.9 KB | |
| `diff`, against `repaired.pdf` of the test | 0.24 s, 1.7 KB | |

## How to track progress

For each milestone, link the tests, measurements or decision record here when the acceptance criteria are met.
Record sample size and scope alongside accuracy, localisation rate, agent task success, report size and timing. Use
public files only, so that others can repeat the measurement. Track whether teams can fix problems at the source and
keep those fixes in CI. Use the measurements to set targets rather than treating the number of registered checks as
a measure of user success.

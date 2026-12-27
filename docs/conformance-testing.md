# Conformance testing

`scripts/conformance` answers one question: how correct is uacheck on files whose right answer is known? It runs a
uacheck binary over labelled files and compares each report with the label. There are two sets of files: the veraPDF
PDF/UA-1 test corpus with the PDF/UA reference suite, and a [defect set](#the-defect-set) that a script in this repository
generates.

## The corpus and the reference suite

The tool needs local copies of the files pinned in [`docs/corpus/manifest.json`](corpus/manifest.json). It never downloads,
and it stops if a copy is missing or differs from the pinned one.

```sh
make conformance CORPUS=/path/to/verapdf-ua1 REFSUITE=/path/to/reference-suite
```

| Variable | Meaning |
| --- | --- |
| `CORPUS` | Required. The directory that holds the corpus folder `PDF_UA-1`. |
| `REFSUITE` | The directory with the reference suite files. Every one of them is expected to pass. |
| `VERAPDF` | A veraPDF JSON report that you made. The tool lists where the two tools disagree. |
| `UACHECK` | The binary to measure. The default is the one the target builds. |
| `CONFORMANCE_FLAGS` | More flags, for example `-json result.json` for the full result, or `-jobs 4`. |

## What the tool reads

The tool runs `check -format json -rules -limit 0 FILE` and reads the outcome of every rule. For an undecided rule it also
reads the reason, which is the `code` of the finding. Only the exit codes 0, 1 and 6 come with a result, and the verdict of
the report must fit them. Anything else, or a report without a result for a rule of the catalogue, makes the file an
`error`.

`make check` builds the command and runs the tool with it on small synthetic files.

## What the columns mean

The columns are the same for both sets. Only conformance rules count. A file that should fail is one of:

| Column | Meaning |
| --- | --- |
| caught | A rule that covers the file's clause fails. |
| other | Only rules for other requirements fail. |
| undecided | Nothing fails, and a rule that covers the clause could not decide. |
| missed | Nothing fails and no covering rule is undecided. |

A file that should pass is one of:

| Column | Meaning |
| --- | --- |
| clean | Every conformance rule was decided and none failed. |
| incomplete | Nothing failed, but at least one rule could not decide. |
| false alarm | At least one rule failed. |

`error` means the file could not be measured: the binary gave no result, or a report the tool cannot use.

In the corpus, the file name gives the clause, and a rule covers it when it cites that clause. Some corpus files sit under another
clause than the rules that answer them, such as the table and list files under 7.2. The table in
[`scripts/conformance/match.go`](../scripts/conformance/match.go) lists those cases by Matterhorn condition.

## The defect set

```sh
make defect-set
```

This generates the files, checks them against the listed SHA-256 values and scores uacheck on them. It needs Python 3.10
or later and nothing else: no network, no fonts from the machine. `VERAPDF`, `UACHECK` and `CONFORMANCE_FLAGS` work as
above. `DEFECT_SET` is the output directory, `build/defect-set` by default.

[`generate.py`](../scripts/conformance/defectset/generate.py) writes 238 documents of two to four pages:

| Kind | Files | Expected answer |
| --- | --- | --- |
| Base documents | 8 | Pass. They cover classic and compressed files, several kinds of font, forms, encryption and a file without a document language. |
| Files with a seeded defect | 154 | Fail. Each is a base with one fact changed; 12 of them have the same defect twice. |
| Allowed files | 62 | Pass. They look unusual, but the standard allows them. |
| Disputed files | 14 | None. The standard leaves a doubt. The tool lists what fails and does not score them. |

[`cases.json`](../scripts/conformance/defectset/cases.json) lists the expectation of each file with its clause, its
Matterhorn conditions, the reason and the hashes. The fonts are drawn by the generator: each character is a stem with a
few arms, so the pages are not readable text.

The columns have these additions for this set:

- A rule covers a defect when it carries one of the conditions of the file. A rule without conditions covers the defects
  of its clause.
- A rule that already fails on the base does not catch a defect.
- A false alarm on a base repeats in the allowed files made from that base.

Every document exists in four file layouts: `plain`, `renum` (objects renumbered and reordered), `objstm` (object streams
switched on or off) and `recomp` (another filter chain). Only `plain` is scored. For the others the tool says how many
files get another answer than in `plain`; there should be none. This does not change the exit code.

To change or add a case, edit the Python files, run `python3 scripts/conformance/defectset/generate.py --update
build/defect-set` and review the change of `cases.json`. Write the expectation from the text of the standard before you
run a checker. `make check` generates the set and fails when it differs from `cases.json`.

### Limits

- One author wrote both the files and the expectations. A misreading of the standard can be in both.
- The set is public now. A later score shows whether something got worse. It does not show accuracy on unseen files.
- The set covers conditions, not how often they occur. A percentage says nothing about the share of real documents that
  uacheck gets right.
- It has no files for vertical writing, CJK fonts, signatures, damaged files or very large files, and none for conditions
  that need a person.

### Scoring another checker

`make defect-set RESULTS=answers.csv` scores the answers of another checker in the same columns instead of running
uacheck. Run the checker over `build/defect-set` and write its answers as CSV with this first line:

```csv
file,rule,clause,conditions,outcome
plain/base-report.pdf,,,,pass
plain/fig-no-alt.pdf,figure-needs-alt,7.3,13-004,fail
plain/tabs-r.pdf,page-tabs,,28-008 28-009,fail
```

| Column | Meaning |
| --- | --- |
| `file` | The path, ending in the layout and file name. |
| `rule` | The checker's own name for the rule. |
| `clause`, `conditions` | What the rule tests: a clause of ISO 14289-1, Matterhorn conditions separated by spaces, or both. Give conditions when you know them, because a clause alone also covers other defects of that clause. They must be the same in every row of a rule. |
| `outcome` | `fail`, `undecided`, `pass`, or `error` when the checker could not check the file. |

Write one row for each rule that fails or cannot decide, and one `pass` row for a file with neither. Leave out advice. Every
`plain` file needs a row; the other layouts are optional. The tool cannot see whether the checker read the same files.
The listed disagreements below do not apply, so the exit code is 0 when every file has an answer and 2 otherwise.
`-results` also works with the corpus when you run the tool directly.

## Listed disagreements

[`scripts/conformance/expectations.json`](../scripts/conformance/expectations.json) lists the misses and false alarms we
know about. Each entry names the corpus, file, kind (`miss` or `false_alarm`), rule, status and a reason that cites the
clause. A false alarm has one entry per failing rule. A file that should pass can also be listed as `incomplete`, when
the standard leaves the case open and the rule is undecided on purpose; other incomplete files are only counted. A miss
names the rule that should catch it, or no rule when none covers the requirement yet.

- `open` is a gap that still has to be closed. The aim is an empty list of open entries.
- `accepted` is a disagreement we keep, because the standard supports our answer. The reason says why.

A corpus label or another tool's answer does not decide a case. The text of the standard decides.

| Exit code | Meaning |
| --- | --- |
| 0 | Every miss and false alarm is listed, and every listed one still occurs. |
| 1 | There is an unlisted miss or false alarm, or a listed one no longer occurs. |
| 2 | The measurement did not work: bad arguments, a missing or changed corpus file, or a file without a usable report. |

`make` turns any failure of the tool into its own error. To read the exit code, build the tool with
`go build -o build/conformance ./scripts/conformance` and run it directly.

When you fix a gap, delete its entry in the same change. The tool fails until you do.

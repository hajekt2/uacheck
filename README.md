# uacheck

uacheck checks PDF files against the requirements of PDF/UA-1 (ISO 14289-1:2014). It says what failed and how to fix
it. The native program needs no Java or network access. uacheck is open source under [Apache-2.0](LICENSE).

## Try it online

You can test uacheck for free at **[ua1.dev](https://ua1.dev)**, without an account or an installation. Upload a PDF of
up to 25 MB, or give its public web address, and read what failed, where, and how to fix it. The website runs this program.

The file is sent to the server for the check and deleted right after it. For confidential documents, or for many files,
[install uacheck](#install-and-build): it then runs on your own computer and sends nothing.

Scripts and agents can use the same service through its [API](https://ua1.dev/agents).

## About and services

uacheck is maintained by Tomas Hajek, a customer communications management (CCM) and PDF accessibility consultant.
uacheck was built for automated PDF/UA testing and remediation in real document pipelines.

If you need help integrating uacheck into your workflow, I offer:

- integrating uacheck into CI/CD pipelines and automated document generation workflows
- PDF/UA accessibility audits, troubleshooting and remediation
- accessibility consulting for high-volume CCM and document engineering teams

Homepage: <https://hajek.no> · <https://ua1.dev>. Contact: [tomas@hajek.no](mailto:tomas@hajek.no).

## How well it works

![Broken files noticed, new to every checker: uacheck 0.4.0 22 of 40, Next best of five 4 of 40. Healthy files with an alarm: uacheck 0.4.0 5 of 30, Middle one of five 5 of 30. Broken files noticed, from an independent study: uacheck 0.4.0 34 of 39, Next best of five 11 of 39](docs/benchmark.svg)

A document can follow almost every rule of the standard and still be read in the wrong order or with the wrong voice. uacheck
notices more of these documents than the five other open-source checkers in a
[public benchmark](https://github.com/hajekt2/uacheck-bench), which names them. "Next best" is the one that notices most
after uacheck, and "middle one" has the median of the five.

It still misses many of them, mostly wrong headings and wrong text alternatives. The author of uacheck made the benchmark,
and anyone can repeat most of it. It also shows where uacheck is behind: three checkers score a little higher on the plain
rules of PDF/UA-1, and three need less than half the time on one core.

## What it claims

- It checks what software can decide. The report asks a person the rest, as questions.
- A conformance rule cites its clause, the text of the standard decides it, and a case that stays open is reported as
  undecided, never as a pass.
- All 87 machine-checkable conditions of the Matterhorn Protocol have a rule; any unchecked condition would be listed in the report.
- Quality advice never changes the result.
- It never says that a document is compliant or accessible.

## Install and build

Download a prebuilt archive for Linux, macOS or Windows (`amd64` / `arm64`) from
[GitHub Releases](https://github.com/hajekt2/uacheck/releases), verify its SHA-256 against `SHA256SUMS.txt`, and place
`uacheck` on `PATH`.

To build from source (using the Go version named in `go.mod`):

```sh
git clone https://github.com/hajekt2/uacheck.git
cd uacheck
make build                        # -> ./build/uacheck
export PATH="$PWD/build:$PATH"    # the examples call it uacheck
```

## Example: check, repair, check

This repository can generate documents with known defects (Python 3.10 or later). In one of them, two table header cells
have no `Scope`:

```sh
python3 -B scripts/conformance/defectset/generate.py build/defect-set
cd build/defect-set/plain
uacheck check table-no-scope.pdf
```

Output, shortened (`...`). The exit code is 1:

```text
table-no-scope.pdf: FAIL - 1 conformance rule failed; ...
...
FAILED
  Header cells are linked to their cells (ISO 14289-1:2014 7.5): 2 items [table-header-association]
    - page 2, /Document[1]/Table[2]/TR[1]/TH[1], text "Sensor", under "Measurements": This header cell has no Scope ... [e1383b854242]
    - page 2, /Document[1]/Table[2]/TR[1]/TH[2], text "Installed", under "Measurements": This header cell has no Scope ... [f00be3fc14de]
    Fix: Choose one way for the whole table. Either set Scope to Row, Column or Both on every TH. Or ...
...
```

A finding says where it is: the page, the path in the tags, the start of the text and the heading above it, as far as the
PDF has them. `uacheck show` and `uacheck inspect` add the object, the marked content and the area on the page, where they
are known. A finding about the document as a whole says "whole document". If a place cannot be found, the finding gives
the reason.

Look at the finding, and read what its rule means:

```sh
uacheck show table-no-scope.pdf e1383b854242
uacheck explain table-header-association
```

To see the finding among the tags and on the page, use `uacheck inspect -finding e1383b854242 table-no-scope.pdf`.

Repair the source of the PDF, not the PDF, and make it again. Here the generator already made the repaired document,
`base-report.pdf`. Check it, and ask what the rule says now:

```sh
uacheck check base-report.pdf
uacheck show -rule table-header-association base-report.pdf e1383b854242
```

Both end with exit code 0. The second says, shortened:

```text
base-report.pdf: NO FAILURES FOUND - a person still has to answer 7 questions; ...

NOT FOUND: e1383b854242
    Note: No such finding. ... The rule decided everything it looked at and found nothing wrong.
    Rule table-header-association in this file: pass (8 passed, 0 warned, 0 failed)
```

## Output formats

Choose with `-format`.

| Format | Content |
| --- | --- |
| `text` (default) | For a person. For a directory: one line per file and a total. |
| `json` | One report as one line of JSON. One file only. `uacheck schema` prints its [schema](spec/uacheck-report-1.schema.json). |
| `jsonl` | The same report, one line per file. |
| `sarif` | One SARIF 2.1.0 log for a file or a directory ([how it maps](spec/sarif.md)). |

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | No failure found. This does not prove conformance. |
| 1 | A conformance rule failed. With `-fail-on quality` also when there is any advice. |
| 2 | Wrong usage, a directory without any PDF, or an ID that `show` or `inspect` cannot use. |
| 3 | A file or directory could not be read. |
| 4 | Internal error; stderr says more. |
| 5 | Time limit reached, or interrupted. |
| 6 | Nothing failed, but a conformance rule could not decide everything. `-allow-incomplete` gives 0 instead. |

## In CI

Point `check` at the directory with your generated PDFs and let the exit code decide. Any code but 0 should fail the job:

```sh
uacheck check -format sarif out/ > uacheck.sarif
```

A SARIF viewer may leave results out, so an empty alert list is not a pass. Add `-allow-incomplete` only if you accept
rules that could not decide.

To see what changed since a baseline, such as a heading that became a paragraph, compare the two:

```sh
uacheck diff baseline/ out/
```

It exits with 1 for a new failure or a lost heading, and with 6 when it cannot tell
([details](docs/usage.md#comparing-with-a-baseline)).

## What it does not cover

- **Only PDF/UA-1.** There are no rules for PDF/UA-2 or PDF/A.
- **Questions for a person.** Software cannot judge, for example, whether an alternative text is right. All 87
  machine-checkable conditions of Matterhorn Protocol 1.1 have a rule (`uacheck rules`); human checks remain as
  questions about the document as a whole (`ask` in JSON) and about single places (findings with the outcome `review`).
- **Platforms.** Primary development and full regression testing run on Linux; macOS and Windows builds are verified by
  smoke tests in CI ([details](docs/usage.md#platforms)).

[Measurements](docs/roadmap.md#measurements) on public files show what it finds and misses.

## More

- [Usage](docs/usage.md): comparing, directories, IDs, a look into the tags, limits, interrupts, and how an
  [agent](docs/usage.md#for-agents) uses uacheck.
- `uacheck help`, and `-h` after a command.
- [Vision](docs/vision.md), [roadmap](docs/roadmap.md) and [all documentation](docs/README.md).
- [How to contribute](CONTRIBUTING.md).

## Licence

uacheck is licensed under the [Apache License 2.0](LICENSE). [NOTICE](NOTICE) names the data and software of others in
it. See [licences](docs/licenses.md) for details.

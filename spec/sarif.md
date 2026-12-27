# SARIF output

`uacheck check -format sarif FILE.pdf|DIR` writes one [SARIF 2.1.0](https://docs.oasis-open.org/sarif/sarif/v2.1.0/sarif-v2.1.0.html)
log with one run, as one line of JSON. It says what the [JSON report](uacheck-report-1.schema.json) says. Exit codes and
options are those of the other formats, with one difference: a log lists all findings that uacheck keeps unless you give
`-limit`, while the other formats show at most five per rule. SARIF 2.1.0 requires all results to be in the log (3.14.23),
so a log that `-limit` or [the number of findings](../docs/usage.md#how-much-a-report-shows) shortened does not conform to
the standard. It says so with the notification `findings-not-listed`.

## Results

One result for each finding of a file. A log without results does not mean that nothing is left to do: the
[general questions for a person](#questions-for-a-person) are no results, conditions without a rule are not tested, `-limit`
and the number of findings can leave some out, and a file or directory may not have been checked. The verdicts and the
notifications say which.

One result can stand for many items, and its message then says how many, so the number of results is not the number of
problems.

| In the report | `kind` | `level` | Message starts with |
| --- | --- | --- | --- |
| `fail`, conformance rule | `fail` | `error` | |
| `warn`, conformance rule | `fail` | `warning` | `Warning: ` |
| `fail`, quality rule | `fail` | `warning` | `Advice: ` |
| `warn`, quality rule | `fail` | `note` | `Advice: ` |
| `undecided` | `open` | `none` | `Could not be decided: ` |
| `error` | `open` | `none` | `Could not be decided, the check stopped with an error: ` |
| file not checked | `open` | `none` | `Could not be decided, the file was not checked: ` |
| `review` finding | `review` | `none` | `Question for a person: ` |

A viewer that ignores `kind` shows open and review results with level `none`, and some viewers hide that level. The
start of the message is then what says that nothing was decided.

| Result member | Content |
| --- | --- |
| `ruleId`, `ruleIndex` | Rule in `tool.driver.rules`. Only rules that results name are listed. |
| `message.text` | The message of the finding and, after `Place: `, where it is. Without `Place:` when the place is not known; `properties.location.why` says why. |
| `locations[0].physicalLocation` | The file, with its index in `artifacts`. There is no `region`: a PDF has no lines. |
| `locations[0].logicalLocations` | The structure path, when known. |
| `partialFingerprints["uacheckFindingId/v1"]` | The finding ID. |
| `properties` | `code`, `location` as in the report, `page` and `idMayMove` when they apply. |

A rule has `shortDescription` (title), `fullDescription`, `help` (how to fix it), and in `properties` `tags` (`conformance`
or `quality`), `clause` and `conditions`.

As SARIF requires of message strings, `{` and `}` are doubled. `](` is written `\](`, and backslashes before it are doubled, so
that text of a document cannot become a link. Control characters are written as escapes such as `\n`.

## Questions for a person

The `ask` entries of the report are no results: a list of alerts would keep them open for ever. They are in
`artifacts[].properties.ask`, as in the report (`rule_id`, `question`, `items`), and one notification of level `note`
counts the files that have them. `uacheck explain RULE_ID` describes the rule that a question names.

These questions are about the whole document. A question about one place in it, such as a paragraph that looks like a
heading, is a `review` finding and so a result of kind `review`.

## Files

`artifacts` has one entry per file, also for a file without results:

- `location.uri`: the path as in the other formats, percent-encoded. A relative path stays relative to the working
  directory; an absolute one is a `file:` URI. Bytes that are not UTF-8 keep their value. Segments `.` are left out. A
  path with `..` is resolved on disk up to the last `..`, links included; a relative path that then leads outside the
  working directory becomes a `file:` URI. When the path cannot be resolved, as in `absent/../a.pdf`, there is no `uri`:
  a reader would take `..` as text and arrive at another file. `location` then has only `index` and, as `description`,
  the path, and the messages of that file end with it.
- `hashes["sha-256"]`, when the file could be read.
- `properties`: `verdict` and `summary` as in the report; `pages`, `pdfVersion`, `claimsPdfuaPart`,
  `findingsTruncated` and `ask` when known or not empty; `rules` with `-rules`.

## Run

`invocations[0].executionSuccessful` says whether uacheck checked all that it was asked to: true for exit codes 0, 1
and 6; false for 3, 4, 5 and after an interrupt. It says nothing about how good the files are.

`invocations[0].toolExecutionNotifications`, each with a `descriptor.id`:

| `descriptor.id` | Level | When |
| --- | --- | --- |
| `file-not-checked` | `error` | No rule gave a result for a file. `properties.cause` says why. |
| `directory-not-read` | `error` | The files of a directory are missing. |
| `run-interrupted` | `error` | A directory run was interrupted; files are missing. |
| `link-not-followed` | `warning` | A link to a directory was not followed. |
| `findings-not-listed` | `warning` | A given `-limit` left out findings, or a file has more than uacheck keeps. |
| `conditions-not-checked` | `warning` | Conditions that software can decide have no rule yet, listed in `properties.notChecked`. |
| `questions-for-a-person` | `note` | Files have general questions in `artifacts[].properties.ask`. |

## Limits

- The files of a directory are written in the order of their paths. A slow file holds back the start of further files
  once four for each job are waiting.
- A directory without any PDF exits with 2 and writes no log, as with the other formats.
- A relative URI has no `uriBaseId`. A consumer that expects paths from the root of a repository gets them when the
  command runs there with a relative path.

## Code scanning pages

The log follows SARIF 2.1.0. That does not make a code scanning page show all of it, and no such page has been tested
with these logs. GitHub's [description of the SARIF it supports](https://docs.github.com/en/code-security/reference/code-scanning/sarif-files/sarif-support),
read in December 2026, says that code scanning uses only the properties listed there:

- It marks `region.startLine` as required. A PDF has no lines, so a log of uacheck has no `region`.
- It does not list `result.kind` or notifications. Undecided results, files that were not checked and conditions without
  a rule may therefore not show, and verdicts and questions in `artifacts` neither.
- It says that of `partialFingerprints` only `primaryLocationLineHash` is used. uacheck writes its finding ID under
  another name.
- It limits the size of an upload and the number of results it shows. A large directory can exceed both.

So an empty alert list is not a pass. Let CI decide by the exit code of uacheck, without `-allow-incomplete`: only 0 says
that no conformance rule failed or was left undecided, and even that does not prove conformance.

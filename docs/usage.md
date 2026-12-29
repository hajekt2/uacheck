# Using uacheck

The [README](../README.md) has the build, an example, the output formats and the exit codes. This page has the details.

## Commands

```sh
uacheck check [-format text|json|jsonl|sarif] [-limit 5] [-rules] [-no-text] [-fail-on conformance|quality] \
  [-allow-incomplete] [-profile ua1] [-jobs N] [-timeout 60s] FILE.pdf|DIR
uacheck diff [-format text|json] [-fail-on conformance|quality] [-allow-incomplete] [-no-text] [-jobs N] \
  [-timeout 60s] BASELINE CANDIDATE
uacheck show [-rule RULE] [-format text|json] [-no-text] [-timeout 60s] FILE.pdf ID
uacheck inspect [-view tree|reading-order|tables|figures|fonts|finding] [-finding ID] [-rule RULE] [-page N] \
  [-format text|json] [-no-text] [-timeout 60s] FILE.pdf
uacheck explain [-format text|json] RULE
uacheck rules [-format text|json]
uacheck structure [-content-facts] [-timeout 30s] FILE.pdf
uacheck schema
uacheck version
uacheck help
```

- `check` checks a file, or every PDF file below a directory.
- `diff` says what changed between two versions of a file, or of a set of files ([details](#comparing-with-a-baseline)).
- `show` checks the file again and shows one finding with all its evidence.
- `inspect` shows [how the tags lead to the pages](#looking-into-a-file), and where a finding is among them.
- `explain` says what a rule means and how to fix what it finds.
- `rules` lists every rule, whether it decides the result or gives advice, and the conditions that no rule tests.
- `structure` publishes observed PDF syntax as an [objects-1 snapshot](structure-json.md). It is an observation, not an
  assessment ([ADR 0006](adr/0006-standard-pdf-syntax-is-platform.md), [ADR 0008](adr/0008-no-repair-certificate.md)).
- `explain` and `rules` need no PDF.

Flags work before and after the path. After `--` everything is a path or an ID.

## Verdict

The verdict of a file comes from the conformance rules only.

- `fail`: at least one failed.
- `incomplete`: none failed, but at least one could not decide everything.
- `no_failures_found`: all were decided and none failed. This does not prove conformance. The report lists the conditions
  that no rule tests yet and the questions that need a person.
- `error`: no rule gave a result. The report says why, for example that the file needs a password.

## How much a report shows

A report shows at most five findings per rule. `-limit N` changes that, and `-limit 0` shows all that uacheck keeps. The
counts are always complete. A SARIF log is the exception: it lists all of these findings unless `-limit` is given. Of the
findings of a conformance rule that are undecided or an error, the first is shown even past the limit.

uacheck keeps the first 10,000 findings of each rule and outcome, such as failures or warnings. After 50,000 in one
document, every further rule keeps 100 of each outcome. The same happens from the rule on whose results would bring
those of the document above 64 MiB, usually because of very long structure paths. Further means the order in which the
rules run, which is not the order in the report. Of the gaps in a damaged structure tree, a rule about structure elements
lists 100. The rest is only counted: `findings_truncated` has it by rule and outcome, together with what `-limit` left
out, and the text says how many are only counted. The verdict, the exit code and the counts do not depend on this.

`-rules` adds the outcome of every rule, also of those that found nothing, and in JSON the list of headings. The text of
a directory never has them.

`-no-text` leaves out the short quotes from the document that show where a finding is. `show` then leaves out the observed
values too.

A report to compare a later one with has to list every rule and every finding:

```sh
uacheck check -format json -rules -limit 0 FILE.pdf
```

Its field `usable_as_baseline` says whether every rule and every finding is listed. It is false for a file that could not
be checked. What two reports allow to compare:

- Everything, when `usable_as_baseline` is true in both.
- Otherwise the findings of a rule, when `findings_truncated` names the rule in neither report. A finding that is only left
  out would look repaired.
- The counts of every rule, when both have `-rules`.

A report without a result for the file cannot be compared at all. `uacheck diff` follows these rules, and is stricter in
one point: without `-rules` it calls no finding resolved.

The field `structure` counts what a reader can navigate by: headings, tables, figures, lists, links and bookmarks. With
`-rules` it lists the headings in their order, up to 10,000, with their level, page and the start of their text. It says
when a part of the structure tree could not be read. Elements in a `Private` element do not count.

`show`, `explain` and `rules` write text or, with `-format json`, one line of JSON. The schema of the report describes
it too.

## Findings and their IDs

A report shows the ID of a finding in brackets. `show` takes the start of an ID too. If several findings have that
start, the command names them and exits with 2. When the rule, or without `-rule` any rule, has more findings than uacheck
keeps, only a whole ID will do, because one that was left out can have the same start. The command says so and exits
with 2.

An ID that is gone does not prove a repair:

- An edit of the text, an image or a drawing can change the ID of an element and of those around it. So can a repair, such
  as a figure that leaves its parent because it is made an artifact.
- An element that is empty or equal to another one, such as an empty cell, is recognised by the last text before it that
  occurs only once. Only the letters of that text count. An edit of that text changes the ID of the element. So does a
  repair that adds or removes an equal element near it, and a move of the element to another place.
- When a finding has `id_may_move` in JSON, an edit can give its ID to another element. All such empty or equal elements
  have it, and all that uacheck could not read completely. For example, when each row of a table begins with an empty
  cell, the cell of a new row takes over the ID of the cell below it. When a figure inside an equal one is removed, the
  outer one can take over its ID.
- When neither report has `id_may_move`, the same ID on an element means the same type and, as far as uacheck compares,
  the same content. No other element of that type whose content it could read has the same. On a form field it means the
  same field name, whatever the field contains or looks like.
- When the place of a finding is not known, it stands for every item of the rule with the same cause. Its ID stays until
  none is left, so look at the counts of the rule.
- The rule may be undecided now.
- The rule may have more findings now than uacheck keeps. The answer of `show` says so.

uacheck compares text and images, and lines and areas where an element has neither. It does not look at:

- spaces, colours, clipping, and transformations that move, scale or turn something;
- lines and areas next to text or an image;
- which shading fills an area;
- the distance between parts of a drawing that are marked separately;
- how an image is shown. uacheck compares its width, its height and its data, not the picture that a reader sees. A
  separate mask or a `Decode` entry can change the picture, and the ID stays without `id_may_move`. The other way round,
  the same picture can get a new ID when it is stored in another way, such as a JPEG that was saved again.

Ask what the rule says now with `uacheck show -rule RULE FILE.pdf ID`. If the finding is there but belongs to another
rule, the command names that rule and exits with 2.

The exit code of `show` is that of the check of the whole file, not of the one finding.

## Comparing with a baseline

A change to a template can turn a heading into a paragraph without changing a pixel. `uacheck diff` finds that, and says
which findings are new, resolved or unchanged.

```sh
uacheck diff old.pdf new.pdf
uacheck diff -jobs 4 baseline/ out/
uacheck diff baseline.jsonl candidate.jsonl
```

Both arguments are of the same kind:

- **Two PDF files or two directories.** They are checked with `-rules -limit 0`. Files of directories are matched by
  their path in the directory.
- **Two saved reports**, from `check -format json` or `jsonl`. Nothing is checked again, so a CI job can keep the report
  of the last release and not its PDF files. Make them with `-rules -limit 0`: without that, a lost heading or a new
  failure may not show, which is an uncertainty. A file with the name `.jsonl` or with several reports is a set. A report
  whose parts contradict each other is refused, such as one with a failed rule but none of its failures.

The files of two sets of reports are matched by their path. If no path is in both, a directory above the files may
differ, such as `old/` and `new/`. `root` in JSON says which one was left out. If the files fit in more than one way,
nothing is compared and the exit code is 2. The same paths in both sets avoid that.

A set whose directory has no PDF file, or whose file has no report, exits with 2: all files would look new or gone.

### What counts as what

| Part | Meaning |
| --- | --- |
| New | In the candidate only, or worse than before. A failure of a rule that the baseline did not decide, or does not have, counts as new and has a note. |
| Resolved | In the baseline only, and the candidate proves that the rule looked: it lists the rule, decided everything and left out no finding. |
| Uncertain | In the baseline only, but the candidate does not prove that. Never count it as resolved. |
| Unchanged | In both, by the ID. |

Conformance, quality, questions for a person and undecided findings are apart. When a report leaves out findings, or one
finding stands for all with the same cause, new ones are counted from the numbers of the rule. The numbers do not show
that one failure went and another came. So when both reports leave out failures of a rule, that is an uncertainty.

A finding without a known place stands for all with the same cause. If one of them is repaired and another one is new,
their number is the same and `diff` shows the finding as unchanged.

An ID [does not prove](#findings-and-their-ids) that an element is the same. A finding with `id_may_move` has a note.
If it is gone and its rule has a new finding with the same cause, it is uncertain. Without `id_may_move` it is
resolved and the other one is new, and both have a note that an edit may only have changed the ID.

### Structure

Headings are compared in their order, by level and the start of their text. The page and the object numbers do not
count.

- The same level and text in another place is a heading that moved. If several headings have the same level and text,
  only their number shows that one is lost.
- A heading that is gone is **lost**, whether its text is still on the page or not. This is a regression. If the change
  is intended, make a new baseline.
- If another heading of the same level is in its place, it may have new words, or be lost while another text became a
  heading. uacheck cannot tell, so this is uncertain. If only numbers, spaces or punctuation differ, and there is a
  letter, it is the same heading. The signs `#`, `&`, `%` and `@`, symbols and vowel marks do count.
- If the text of a heading is not known, any other one can be in its place, so it is uncertain even if nothing seems to
  have changed. This is so for an image without readable text, and for a text with a character that could not be
  decoded. It can also be the heading that seems to be gone. So a heading is lost then only if fewer are left than such
  headings can explain. `headings_lost` has that number, and `lost_headings` names only those that no other heading can
  be.
- If a part of the new structure tree could not be read, a heading that is gone is uncertain.
- Another level, new headings, and other numbers of pages, tables, figures, lists, links and bookmarks are shown, but
  are no regression.
- Without the list of headings in both reports only their numbers are compared, and without `structure` nothing. Reports
  of earlier builds do not have it. Both are an uncertainty.

`diff -no-text` leaves out the text of the documents, but still compares it. A saved report that was made with
`check -no-text` does not have it. Then only fewer headings than before prove that one is lost, and all others are
uncertain. So such reports exit with 6 for every changed file with headings.

If both reports come from the same version of uacheck and have the same `sha256`, the document did not change. What the
reports leave out is then no uncertainty.

### Exit codes of diff

| Code | Meaning |
| --- | --- |
| 0 | No regression. The candidate can still have the failures of the baseline. |
| 1 | A new conformance failure or a lost heading. With `-fail-on quality` also new advice. |
| 2 | Wrong usage, or arguments that cannot be compared, such as a PDF file with a report, or a saved report without a result or with values that are impossible or contradict each other. A saved report without a result counts also when only one of the sets has the file. |
| 3 | A file or directory could not be read, or is no valid JSON. |
| 4 | Internal error. |
| 5 | Time limit reached, or interrupted. |
| 6 | No regression, but something that may be one could not be ruled out. `-allow-incomplete` gives 0 instead. |

An uncertainty is a failure that is gone but uncertain, or that both reports may leave out, a conformance rule that did
not run or has a new undecided finding, a condition that is no longer checked, a heading or structure as above, or a
file that is gone. With `-fail-on quality` advice and quality rules count too. An added file is judged by its own
report: all its failures are new.

For several files the most serious code wins, in the order 4, 5, 3, 2, 1, 6, 0. `-format json` gives the reasons for
each file in `regressions` and `uncertainties`, and lists everything. The text shows at most 20 lines of each part.

## Looking into a file

`uacheck inspect FILE.pdf` shows how the structure tree leads to the content of the pages. It judges nothing. `-view`
chooses what to show:

| View | Content |
| --- | --- |
| `tree` (default) | Every structure element: its type and role, page, Alt, ActualText, language, ID and the start of its text. |
| `reading-order` | For each page the content in the order of the structure tree, and then what is on the page but not in the tree. |
| `tables` | The rows and cells of each table with Scope, Headers and spans, and which header cells apply to each cell. |
| `figures` | Each Figure and Formula with Alt, ActualText and the area that its content covers. |
| `fonts` | Each font: embedded or not, Encoding, ToUnicode, and the character codes without a useful character. |
| `finding` | One finding, the default with `-finding ID`. |

`-page N` shows only what is on page N, counted from 1. In the tree, an element stays when something below it is there. A
table lists its rows and cells on that page, but their positions, their header cells and the counts are those of the whole
table. A figure lists its content on that page, and the area is the one there.

`uacheck inspect -finding ID FILE.pdf` checks the file again and leads from the finding to its element, with the elements
around it, and to its content on the page. It adds the table or figure around the element, the font of a finding about a
font, and the colours of one about contrast. The start of the ID and `-rule` work as with `show`, and so does the exit
code. The other views exit with 0 when uacheck could read the file.

```sh
uacheck inspect -view reading-order -page 2 FILE.pdf
uacheck inspect -finding e1383b854242 FILE.pdf
```

Everything it shows is in one of three groups, in text and in JSON:

- `observed` is what the PDF file says, such as the entries of an element or the position in the order of drawing.
- `interpreted` is what uacheck worked out from it, and can be wrong: the role, the page, an area, the text, the position
  in the reading order, the position of a cell and its header cells, what a character code means, and all of a finding.
- `unavailable` names each link that is not known. `why` has the reason as a short name, and `message` explains it. A
  finding about the whole document, for example, leads to no element, and content can be missing on the page that the
  structure tree names.

Some findings name a place and not an element. `structure` then says in `state` how uacheck came to the element, and in
`why` and `message` what that means:

- `linked`: the finding names marked content, and the structure tree lists it in this element. `why` says when the parent
  tree does not lead from the content back to the element.
- `matched-by-area`: the finding names an area, such as one about contrast. Of the text that covers at least half of it,
  that of this element is most like it in place and size.
- `matched-by-form`: the finding names a form XObject, and this element lists content of it. The finding can be about
  other content there.
- `unavailable`: no element fits.

`candidates` has up to three other elements with content at the same place, the best fit first, and `candidates_total` how
many there are when that is more.

A header cell applies to a data cell when the Headers of the cell name its ID. In a cell without Headers, the Scope
decides: Row for the cells after it in its rows, Column for those below it in its columns. Without either, uacheck
does not guess from the position of a header cell, and says so. The Headers of a header cell count for the data cell too,
so what is wrong with them is also under `unavailable` of the data cell.

`-no-text` leaves out everything that quotes the document: text, Alt, ActualText, expansions, headings, character codes
and the evidence of a finding. IDs, types, font names, languages and structure paths stay.

`-format json` writes one line. Its `schema_version` is `uacheck-inspect-1`, and it has all that the text has.
`uacheck schema` does not describe it.

- What uacheck worked out about tables and content is under `interpreted` too: the `grid` of a table, the `group` of a
  row, the `position` and `headers` of a cell, and the `state` and `pages` of the `content` of a figure or finding. The
  Headers attribute that a cell has in the file is under `observed`, in `attributes`. A cell lists at most 20 header
  cells and reports `headers_total` when more apply; when more than 20 apply through `Headers` references (including
  headers of headers), resolution stops early (`too-many-headers` in `unavailable`) and `headers_total` is a lower
  bound.
- `total` is the number of elements, items, tables, figures or fonts, and `shown` how many are listed.
- `truncated` is true when something is left out. A view lists at most 10,000 elements, items, rows or cells, and stops
  earlier when they need more than 32 MiB. Use `-page` to see the rest. Texts are cut after 200 characters, and Alt,
  ActualText and expansions after 500.
- An area is `[x0, y0, x1, y1]` in the user space of the page, whose y axis points up.

## Exit codes

The table is in the [README](../README.md#exit-codes). `diff` has [its own](#exit-codes-of-diff).

For a directory the most serious code of all files wins, in the order 4, 5, 3, 1, 6, 0.

`-fail-on quality` counts everything that the report shows as advice: a failure or warning of a quality rule, and a
warning of a conformance rule. Questions for a person never change an exit code.

## Directories and links

For a directory, `check` reports on every file below it whose name ends in `.pdf`, in any case. Use `-format jsonl` or
`sarif` for JSON. `-jobs N` checks several files at the same time.

- A link to a PDF is checked like the file it names.
- A link whose target is gone, a pipe or a device is reported as not checked, without opening it.
- Links to directories are not followed. stderr names them, and the exit code stays the same.
- A directory that cannot be read is named on stderr. The rest is still checked, and the run exits with at least 3.
- A directory without any PDF exits with 2, because nothing was checked.

`jsonl` writes each line as soon as its file is done. Find a file by `input.path`, not by its position.

## Time and size

`-timeout` is the time limit for each file, 60 s unless you change it. A file that reaches it gets the verdict `error`,
and the exit code is 5.

Reading and drawing pages can be slow, so the contrast check may use half of the time that is left once all other rules
are done. Pages that are not checked by then are undecided. How many depends on the computer. A longer `-timeout` allows
more.

A file that is too large, or has too many pages, objects or levels, is not checked. Its report says so.

The memory for a file depends on what is in it, not on its size. The 545 public files of the
[measurements](roadmap.md#measurements) took less than 0.6 GiB each. The reader accepts up to 300,000 objects per
cross-reference section; large tagged test files within that limit (such as 120,000 structure elements) took about
1.1 GiB, and files with very long alternative texts can need more before reaching the time limit.
`-jobs N` needs that for each of the N files at work, so use fewer jobs where memory is short.

The process that checks a file collects garbage more often when it nears 512 MiB, or one and a half times what the file
keeps in use, up to 2 GiB. Set `GOMEMLIMIT` to lower that; the process ignores `GOGC`.

On Linux the memory limit of the control group, such as a container, also lowers it: the `-jobs` share four fifths of
that limit, each with at least 128 MiB where there is that much. `GOMEMLIMIT` is for each job on its own. A small share
costs time, so a large file can then reach `-timeout`. Use fewer jobs or give the container more memory.

None of these is a hard bound. A file that keeps more in use still needs it, and the system can then stop the process.
Its report says that the check did not finish.

## Interrupts and pipes

An interrupt of a directory run starts no new file, stops the files at work and keeps the reports that are
done. The total then says that it is not complete, and the exit code is 5. A single file whose check is already done is
still written in full and keeps its normal exit code. If nobody reads the output, the command ends after a few seconds
without the rest and with exit code 5. An interrupt is Ctrl+C, and on Linux and macOS also `SIGTERM`.

When the program that reads the output closes the pipe, Linux and macOS end `uacheck` without a message and a shell
reports 141.

## Platforms

uacheck is tested on Linux. On macOS and Windows a smaller set of tests passed on 2026-12-27, for v0.2.0: the main
commands, the PDF reader, the page renderer and the handling of worker processes. Ctrl+C has not been tried by hand
there. What each is written to do:

| | Linux | macOS | Windows |
| --- | --- | --- | --- |
| State | Tested | Main parts tested | Main parts tested |
| Pipes and devices named as input | Refused | Refused | Refused, first by name |
| Time limit or interrupt | Kills the process group of the worker | The same | Ends the worker and its job object |
| uacheck itself is killed | The worker ends too | The worker finishes its file | The worker ends too, unless Windows refused the job object |
| Memory limit of a container | Followed | Not read | Not read |

The worker is the process that checks one file. It starts no other processes.

On Windows, uacheck refuses every path whose last part is a device name such as `NUL` or `COM1`, also with an extension,
as in `NUL.pdf`. Windows 11 allows some of these as file names, so rename such a file. Paths that start with `\\.\` and
the pipes of other computers are refused too. A junction to a directory is treated like a link: it is named on stderr
and not followed.

## Renderer cache

The contrast check compares text with what is behind it. It renders a page, through a WebAssembly PDFium module, only
when the page content does not give the colour there, for example with text on a picture, on a CMYK colour or on a
transparent area. The compiled code of the module is cached between runs in the
user cache directory under `uacheck/pdfium`, about 21 MB per entry. The directory has mode 0700, and no group or other
user may be able to write it. Set `UACHECK_PDFIUM_CACHE_DIR` to use another such directory. You can delete the cache at
any time. Entries of an older wazero or PDFium module are not cleaned up. On Windows the cache is not used, because
uacheck cannot tell there who may write the directory, so each check starts more slowly.

## SARIF and code scanning

The SARIF log has no line numbers, so a viewer, such as a code scanning page, may leave out findings, the undecided ones
too ([details](../spec/sarif.md#code-scanning-pages)). An empty alert list is not a pass.

## Version

`make build` takes the version from `git describe --tags --always --dirty`: a tag names a release, otherwise the commit
hash is used, with `-dirty` for a modified tree. Set `VERSION` to override it. A plain `go build` gives `0.0.0-dev`.
`uacheck version` and every report carry this identity.

## For agents

The goal of a loop is a repaired source, such as a document or a template, not a shorter report.

1. Run `uacheck check -format json -rules -limit 0 FILE.pdf`. For a directory, use `-format jsonl`.
   `uacheck schema` describes the fields.
2. Read the exit code. It decides what comes next.

   | Exit code | What to do |
   | --- | --- |
   | 0 | Stop repairing. Hand the questions and the conditions not checked to a person. |
   | 1 | Repair the failures. |
   | 6 | Report the undecided rules to a person. The document did not pass. |
   | 2, 3, 4, 5 | The run did not do its work. Fix the call or the file, then run again. |

3. For a finding with the outcome `fail`: `guidance` has the fix of its rule. `uacheck show FILE.pdf ID` and
   `uacheck explain RULE` say more. Change the source, make the PDF again and check it again.
4. For `undecided` or `error`: it is not a pass. `uacheck explain RULE` says what to check by hand. Report the finding
   with its `code` and `message`. Do not change the document only to silence it.
5. For each entry of `ask` and each finding with the outcome `review`: give the question to a person. Do not answer it as
   passed. `uacheck show FILE.pdf ID` has what uacheck saw. For example, `looks-like-heading` asks about a paragraph that
   is set like a heading, and names its font size and that of the running text. When it also looks the same as headings of
   the document and begins a section, the rule `section-titles-tagged-headings` gives advice instead.
   `running-text-in-heading` asks about a heading that is written like the running text. Until a person has decided, its
   rule `headings-are-titles` is undecided.
6. Confirm a repair by the rule, not by the ID. A missing ID [does not prove a repair](#findings-and-their-ids). Compare
   the outcome and the counts of the rule in `rules` with the earlier report, or run
   `uacheck show -rule RULE FILE.pdf ID`.
7. Keep the first report and compare: `uacheck diff -format json OLD.json NEW.json`. It shows what the change
   repaired, and what it broke, such as a heading that is gone. An `uncertain` finding is not repaired.

Never report a document as compliant. Say that no failure was found, and what was left open.

## Limits of a result

- The verdict covers the conditions that a rule tests. It never says that a document is accessible.
- Undecided is not a pass. Neither is an empty findings list, as long as the report lists conditions that were not
  checked.
- uacheck links and launches no external validator, uses no network and has no model weights.

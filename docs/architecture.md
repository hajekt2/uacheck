# Architecture

This is the layout of the code. All 155 rules run natively in it.

```
cmd/uacheck          command line: arguments, output formats, exit codes
  internal/diff      compares two reports
  internal/report    builds and writes the report
  internal/engine    runs the rules
    internal/rules/<topic>   the checks, one package per topic
      internal/facts         shared document facts
        internal/pdf         PDF reader
        internal/fontprog    font program reader
        internal/raster      page renderer
      internal/language      tells in which language a text is

internal/rule        shared types and the rule catalogue
```

## Dependency direction

Each layer imports only layers below it.

- `cmd/uacheck` holds no checking logic. For every file it starts itself as a worker process, which reads the file and
  runs `internal/engine`. The worker sends back the results, and the parent makes the report with `internal/report`.
- `internal/engine` runs the rules from `internal/rules/<topic>` and returns one valid result for each.
- `internal/report` derives the verdict and writes a report as JSON or text. It reads no PDF.
- `internal/diff` compares reports and nothing else, so two PDF files and two saved reports take the same path. The
  structure of a document is in its report as numbers and a list of headings, from `Document.Summary` in
  `internal/facts`.
- `internal/inspect` shows how the structure tree leads to the pages, for `uacheck inspect`. It reads `internal/facts`
  and judges nothing. Its worker process builds the whole answer.
- `internal/rules/<topic>` reads `internal/facts` and returns results. Rule packages never import each other or the
  command line. What they share is in `internal/rules` itself: which elements a rule looks at, what a gap in the
  structure tree means for it, and how findings become an outcome.
- `internal/facts` computes what several rules need, once per document: the structure tree walk, resolved roles, page
  content, navigation and fonts.
- `internal/pdf`, `internal/fontprog` and `internal/raster` read bytes. They know nothing about rules. A `pdf.Document`
  keeps a bounded amount of what it has parsed and decoded, because many facts start from the same objects and pages. A
  reader that gets a kept result still pays its full work, so what was read before never decides where a limit ends a
  read (`internal/pdf/read_cost.go`). The same holds for one complete read of all pages, which is kept for a second
  reader of all pages. A reader of a part of the pages never gets it, because each read has its own limits.
- `internal/language` compares a text with a declared language. It knows nothing about PDF. Its tables of common words
  in `internal/language/tables.go` are written by hand and are meant to be read and corrected.
- `internal/rule` holds the types every layer shares: definitions, results, findings and the verdict. It imports the
  standard library only, so anything may import it.

## Topics

Document, structure, headings, tables, lists, text, figures, annotations, forms, table of contents, fonts, security and
quality. A rule's definition lives in the catalogue file of its topic in `internal/rule`. Its check usually lives in the
package with the same name under `internal/rules`. The list in `internal/engine/engine.go` says which function runs each
rule, and it decides. The exceptions:

- `layout` has no catalogue file. It checks where most element types may stand, for rules defined in `structure`, `text`,
  `headings`, `annotations` and `forms`.
- `notes` checks the rules about notes, which are defined in `text`.
- `contrast` checks `text-contrast`, which is defined in `quality`.
- There is no package `rules/security`. `document` checks both security rules, and also `document-marked-tagged` and
  `no-suspect-content-flagged`, which are defined in `structure`.
- `annotations` checks `widget-annotation-tagged-form` and `form-field-alternative-description`, which are defined in
  `forms`.
- `tables` checks `caption-element-placement`, which is defined in `figures`, and `headings` checks
  `toc-entry-links-heading`, which is defined in `toc`.

## Rules and their checks

All 155 rules run natively. `internal/engine/engine.go` lists the check of each rule, and `text-contrast` runs last because page
rendering may take much of the time budget. It renders only pages where the content does not settle the colours behind
the text: `internal/rules/contrast/backdrop.go` works out where the content is sure to be white or one flat colour.
The former `internal/checks` package and its bridge are retired;
[ADR 0009](adr/0009-engine-foundation.md) records why.

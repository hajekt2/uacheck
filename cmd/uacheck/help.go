package main

// help is the text of `uacheck help`. A test runs every command in it.
const help = `usage: uacheck COMMAND [flags] [arguments]

uacheck checks PDF files against the requirements of PDF/UA-1 that software can decide, and adds advice on quality.

HOW TO REPAIR A DOCUMENT
  1. uacheck check FILE.pdf       What failed and how to fix it.
  2. uacheck show FILE.pdf ID     One finding with its evidence. The report shows the ID in brackets.
  3. Fix the source of the PDF, such as the text document or the template, and make the PDF again.
  4. uacheck check FILE.pdf       Check again.

  A finding names its place when the rule knows it, and says so when it does not. A place can lead back to the source
  by its text, the heading it is under, and the ID of the structure element. JSON names them text, under and element_id.
  To see where a finding is among the tags and on the page: uacheck inspect -finding ID FILE.pdf
  An ID that is gone does not prove a repair. Ask what the rule says now: uacheck show -rule RULE FILE.pdf ID

COMMANDS
  check FILE.pdf|DIR    Check a file, or every PDF file below a directory.
  diff OLD NEW          What changed between two PDF files, two directories, or two saved JSON or JSONL reports.
  show FILE.pdf ID      Check the file again and show one finding. The start of the ID is enough.
  inspect FILE.pdf      How the tags lead to the pages: tag tree, reading order, tables, figures, fonts, or one finding.
  explain RULE          What a rule means, its clause and conditions, and how to fix what it finds.
  rules                 All rules, and the conditions that no rule tests yet.
  structure FILE.pdf    The PDF as read: objects, structure tree, content and navigation. JSON in a format of its own.
  schema                The JSON Schema of what check, diff, show, explain and rules write as JSON.
  version               The version.
  help                  This text.

  For the flags of a command: uacheck check -h
  Flags work before and after the path. After -- everything is a path or an ID.

HOW MUCH A REPORT SHOWS
  -limit N    The most findings per rule, 5 unless you change it. 0 shows all that uacheck keeps. A SARIF log lists all
              of these unless you give -limit. One exception: of the findings of a conformance rule that are undecided
              or an error, the first is always shown. The counts are always complete.
              uacheck keeps at most the first 10000 failures of a rule, and as many of its warnings and of its undecided
              findings. In a document with very many findings it can be fewer. The rest is counted as not shown, and
              show then needs the whole ID.
  -rules      Adds the outcome of every rule, also of those that found nothing. The text of a directory never has it.
  Baseline    A report to compare a later one with has to list every rule and every finding. Ask for all of it:
              uacheck check -format json -rules -limit 0 FILE.pdf
              Two reports can be compared completely when usable_as_baseline is true in both. Otherwise compare the
              findings of a rule only when findings_truncated names it in neither report, and the counts of all rules
              only when both have -rules. A report without a result for the file cannot be compared.

HOW TO FIND REGRESSIONS
  uacheck diff old.pdf new.pdf    Or two directories, matched by path. It checks every file with -rules -limit 0.
  uacheck diff old.jsonl new.jsonl
                                  Compares saved reports without checking again. With .json, one file each.

  It shows new, resolved and unchanged findings, lost headings, and other changes of the structure and of the rules.
  A finding that is gone is resolved only when the new report shows that its rule could decide everything. Otherwise it
  is uncertain. Other object numbers in a file are no change.

EXIT CODES
  0  No failure found. This does not prove conformance: see what was not checked and the questions for a person.
  1  A conformance rule failed. With -fail-on quality also when there is any advice.
  2  Wrong usage, a directory without any PDF, or an ID that fits several findings, may fit one that was
     left out, or belongs to another rule.
  3  A file or directory could not be read.
  4  Internal error; stderr says more.
  5  Time limit reached (-timeout), or interrupted.
  6  Nothing failed, but a conformance rule could not decide everything. -allow-incomplete gives 0 instead.
  The code of show, and of inspect with -finding, is that of the check, not of the one finding. Without -finding,
  inspect exits with 0 when it could read the file. For a directory the most serious code wins, in the order
  4, 5, 3, 1, 6, 0.

  For diff: 0  No regression. Failures that the baseline has too do not count.
            1  A new conformance failure or a lost heading. With -fail-on quality also new advice.
            2  Wrong usage, or arguments that cannot be compared, such as a saved report without a result.
            6  No regression, but something could not be assessed, or a file is gone. -allow-incomplete gives 0 instead.
            3, 4 and 5 as above. For several files the order is 4, 5, 3, 2, 1, 6, 0.
`

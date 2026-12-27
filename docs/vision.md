# uacheck vision

**Make PDF accessibility as easy to test, understand and maintain as software quality.**

A change to an invoice template can turn every heading into a paragraph without changing a single pixel.
A visual comparison will miss it. A reader navigating by heading may no longer find the payment instructions.
We want the team that owns the template to catch that change before the next invoice goes out.

Our goal is an open-source, cross-platform PDF accessibility testing and debugging engine. It should help
developers, document teams and AI agents find problems, understand what a reader might lose, fix the source
and verify the next PDF. Fixing a template once can improve every document it produces.

uacheck v0.1.0 is open source under [Apache-2.0](../LICENSE).
See the [README](../README.md) and [usage](usage.md) for current behaviour and the [roadmap](roadmap.md) for how
we will test the ideas below.

## The workflow we want to make routine

1. A developer or agent generates a PDF and checks it locally.
2. A compact report tells them what failed, what could not be checked and what needs a person.
3. They inspect the affected content, trace it back to the template or generator and correct the source.
4. They regenerate the PDF and verify the correction. Continuous integration checks for regressions across
   the rest of the document suite.
5. A reviewer uses the same evidence to judge the remaining questions in context.

For example, if two figures on one page lack alternative text, reporting two failures is not enough.
A developer should be able to distinguish the figures, fix the first and confirm that only the second still
needs attention. A reviewer must still decide whether the new description conveys the purpose of the figure.

## What guides product decisions

- **Agent-first, usable without AI.** A tool should be able to discover capabilities, read versioned results
  and request details about one issue without parsing prose or loading the entire diagnostic record.
  A developer should be able to follow the same investigation in a terminal.
- **Make findings actionable.** Explain the impact, the observed facts and the next step. Identify the page,
  structure element, PDF object or region where evidence permits. Say when the source location is unknown.
- **Keep the feedback loop short.** Measure both single-document latency and batch throughput. Make it
  practical to check a document after each edit and a template collection before release.
- **Work locally.** Target a native CLI on Linux, macOS and Windows. Core checks must work offline without
  an account, a model or an external service. Documents stay on the user's machine by default.
- **Share the engine.** The CLI comes first. An accessible web interface, API and agent integrations should
  present the same evidence and results without reimplementing checks.

## What a result can tell us

| Question | Evidence and limits |
| --- | --- |
| Does a machine-checkable PDF/UA-1 requirement hold? | Cite the applicable standard and Matterhorn condition where available. Report only what the check established. |
| Is there a potential usability problem? | Explain the observation and why it matters. Quality advice does not change the conformance verdict or default exit code. |
| What needs human review? | Point to the content and ask a specific question, such as whether the reading order makes sense. |
| What could not be determined? | Give the reason. Distinguish missing evidence or an execution error from a check that does not apply. |

A clean report does not certify accessibility or replace testing with people who use assistive technology.
Matching another checker is useful evidence for investigation, not the purpose of the product.

## Optional local AI

An agent calling the CLI and a model running inside the checker solve different problems. The first can
investigate and change the source. The second could compare the visual layout of a rendered page with
its tags. For example, a model might identify what looks like a heading where the PDF declares a paragraph.

Show the region, the observed tag and the model's prediction separately. Record the model version and
explain what a reviewer should verify. A prediction is a reason to look closer, never a standards violation
by itself. The same deterministic checks must remain available with the model disabled.

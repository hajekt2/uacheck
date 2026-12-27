# Contributing

uacheck checks PDF files against the machine-checkable requirements of PDF/UA-1 and adds practical quality checks the
standard leaves out. It is one native program that says what failed, where and how to fix it, and never counts an
undecided rule as a pass. See [the vision](docs/vision.md) and [the architecture](docs/architecture.md).

uacheck v0.1.0 is open source under the [Apache License 2.0](LICENSE). Contributions use the same licence.

## Rule policy

- A **conformance** rule cites its clause of ISO 14289-1:2014, and its Matterhorn Protocol 1.1 failure condition when
  one exists. It decides the verdict.
- A **quality** rule documents what it measures and why that helps readers. It never changes the conformance verdict or
  the default exit code.
- Nothing is guessed. The standard text decides a conformance rule. If neither the standard nor existing tested
  behaviour settles a case, the rule returns undecided with a named reason, and you report the case.
- Undecided is never a pass.
- Every issue says where it is (page, object and structure path when known) and how to fix it.
- Describe a rule by what it does and the clause it implements. Do not use other vendors' product names or codes in
  rules, code or docs.

## Adding a rule

1. Add a definition to the topic file in `internal/rule` (for example `tables.go`): a unique kebab-case ID, title,
   description, category and remediation. A conformance rule also needs its clause, and its Matterhorn condition when
   one exists. A conformance rule without a condition must be added to the list in `catalogue_test.go`.
2. Write the check in the package for its topic (see [the architecture](docs/architecture.md)). Return a result that
   passes `Result.Complete`, with a target for every finding. A finding's message never quotes text from the document,
   because reports without document text still show it.
3. Add table-driven tests with small synthetic inputs and neutral names. Cover pass, fail, not applicable and
   undecided.
4. Run `make check`.

A rule ID is part of the public output. Do not reuse or rename one without a reason stated in the change.

## Dependencies and licences

Ask the owner before adding **any** dependency, including a development dependency in the module. Allowed licences are
MIT, BSD, Apache-2.0 and MPL-2.0. Never add or link GPL or AGPL code. Keep every licence notice and attribution, and add
new ones to [NOTICE](NOTICE) and [the licence page](docs/licenses.md).

## Native-only boundary

The product is one native binary. It needs no Java and no network, and document content is never sent anywhere. Do not
link, launch or copy code from veraPDF, even as a separate process. Test helpers outside the product may use it.

## Checks

The Go toolchain is pinned in `go.mod`; use `GOTOOLCHAIN=auto`. `make staticcheck` uses a pinned development build and
fails with instructions if it is missing:

```sh
GOTOOLCHAIN=auto go install honnef.co/go/tools/cmd/staticcheck@v0.7.0-0.dev.0.20261009230814-452d5bb86b45
export PATH="$(go env GOPATH)/bin:$PATH"
make fmt
make check
make build
```

Run targeted tests while working, and `make check` once before you push. CI runs it again for every pull request and
every commit on `main`. Set `TEST_PROCS` to match your host, for example `make check TEST_PROCS=4`.

`make wall`, part of `make check`, rejects binaries, model files, symlinks and files over 5,000,000 bytes.

Build synthetic PDFs in your tests with `internal/pdftest`. `make check` runs without third-party PDFs.
[The licence page](docs/licenses.md#test-corpus) lists the synthetic PDFs in this repository. Each has a
`README.md` in its directory with its origin, licence and SHA-256. Keep other documents outside the repository.

## Commits

Use Conventional Commits with concise imperative subjects. Do not put AI or assistant names in branches, commit messages
or co-author lines.

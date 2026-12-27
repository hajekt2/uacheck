# Test corpora

[manifest.json](manifest.json) lists the public test files with their source,
licence, size and SHA-256. Keep the named attribution for every source.

`go run ./scripts/corpus fetch` downloads the listed files and verifies them. It is test
tooling and not part of `make build`. It writes to `../uacheck-corpus/public`, or to the
directory that `--out` names, and refuses a directory inside a Git checkout.

Keep the downloaded corpus and per-file results outside Git. The repository includes only
[synthetic PDFs](../licenses.md#test-corpus). `make check` needs no downloads from the corpus.

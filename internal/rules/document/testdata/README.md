# Document rule test files

The two encrypted PDFs are synthetic, written for this project and licensed under Apache-2.0 (see
[LICENSE](../../../../LICENSE)). They hold one empty page, without text, fonts or metadata.

| File | Bytes | SHA-256 | Origin | Licence | What it exercises |
| --- | --- | --- | --- | --- | --- |
| `encrypted-no-permissions-key.pdf` | 632 | `2b92971605b86d4de50c4dcd6aad45d6080176012db0b181d7c73b942f7bd3dc` | synthetic minimal PDF written for this project | Apache-2.0 | An encryption dictionary without the required `P` entry |
| `encrypted-permissions-key-present.pdf` | 638 | `52361859e1157bd453377fa33f3cb1acc7418a99e5b64024aaa50ca88f82fe1a` | synthetic minimal PDF written for this project | Apache-2.0 | The same file with `/P -4` |

Both use the standard security handler, revision 2, with a 40-bit RC4 key (ISO 32000-1, 7.6.3). To make them again:

- The user password is empty and the owner password is `owner`. Algorithm 3 gives `O` from the two passwords.
- Both parts of `ID` are the ten ASCII bytes `synthetic1`.
- Algorithms 2 and 4 give `U` from `O`, `P` and the first part of `ID`. Both files use `P` -4 for it, also the file that
  leaves the entry out.

`encryption_test.go` and `internal/engine/outcomes_test.go` read the files.

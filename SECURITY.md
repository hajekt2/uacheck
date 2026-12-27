# Security

uacheck v0.1.0 is open source under [Apache-2.0](LICENSE). It parses PDF syntax with bounded
self-workers but is not a hardened service. Registered checks cover only the
machine-checkable parts of PDF/UA-1; human review is still required, and any
unchecked machine condition would be listed under `not_checked`. Do not rely on
it for accessibility or compliance.

Report vulnerabilities privately through this repository's GitHub security advisory
workflow if enabled; otherwise contact the repository owner privately. Include the
version and reproduction steps, but do not attach confidential documents, personal
data or credentials. A small synthetic PDF that shows the problem is best. Do not open
a public issue with sensitive material.

Keep per-file watchdogs, input/page/object/depth/work and output limits,
cancellation tests and syntax fuzz seeds. Parsing accesses no network. Native
workers have no OS RSS ceiling. The default per-file deadline (`-timeout`) is
60 s for `check` and 30 s for `structure`. When the deadline expires, the exit code is 5.
`check` then writes a report with the verdict `error` and the cause
`deadline-exceeded`, also for a file of a directory run, which goes on with the other
files; `structure` writes nothing to stdout. Final stdout consumers have no deadline. Parser
recovery and an empty report are never evidence of accessibility or compliance.

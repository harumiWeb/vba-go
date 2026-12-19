# Contributing

Keep changes small and preserve VBA semantics independently of host/CLI concerns.
The pipeline is source -> CST -> normalized syntax -> binding -> bound IR ->
bytecode -> VM -> host interfaces. Investigate the pinned MS-VBAL revision and
establish an independent expectation before changing behavior. Do not infer VBA
rules from Go or manufacture oracle output from engine results.

Use the Go/CGO prerequisites and checks in README. Add positive, negative,
boundary and interaction cases relevant to a change. Keep source bytes/spans,
UTF-16 behavior and typed Empty/Null/Nothing/Missing/Error distinctions explicit.
Generated grammar defects belong upstream in tree-sitter-vba. Keep third-party
copyright/license notices and document source/version/scope for reused material.
Submit only material you have the right to contribute. Never submit real customer
workbooks, personal paths, credentials or unreviewed capture logs.

The public verification subset is explicit in conformance/PUBLIC_SCOPE.md.
Run its listed checks alongside go test/vet/build and a clean gofmt result in a
disposable environment. Reference execution is a separately authorized workflow
on an isolated machine; do not enable macros globally or run unknown workbooks.
The recorded Linux run used Go 1.26.1/CGO/GCC in Docker; cohort and two inherited
skips are in PUBLIC_SCOPE.md. The 4,062 pass events include subtests and are not
a language-coverage denominator. Windows/macOS and remote CI are unverified.
Use trusted-main manual CI before claiming those platforms and for release/CGO/OS
review. Binary distribution requires a separate license/link-closure review.
Fork PRs receive only a
read-only token, no secrets, OIDC or self-hosted runner. No automatic releases.

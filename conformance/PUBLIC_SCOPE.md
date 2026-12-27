# Public verification scope

The public package retains product Go source and Go tests, with their required
synthetic source/hash fixtures. The public package does not include real capture
cohorts, workbooks, OOXML, environment logs or derived records. No reference
result was relabeled synthetic. Microsoft oracle replay: **0 public records,
not distributed, not run, unverified**. Old private results do not certify this tree.

`public-scope.json` explicitly enumerates the Python test modules omitted with
their capture/report subsystems. This changes the verification denominator:
success in the public subset must not be reported as the full omitted
differential suite passing. Public Go tests preserve the existing optional external
storage-capture check gated by VBA_GO_SAVED_FIXTURE_DIR; its default skip remains
an unverified area, not a new packaging workaround.
The unchanged `TestIssue61FixedExternalBlankSourceThroughCLIAndTypedAPI` in
`internal/compilecli/issue61_private_string_boolean_if_test.go:46-51` also skips
when its external `blank.bas` is absent. That external-source observation is
unverified; separate self-contained synthetic Issue61 tests remain in the suite.
Both skip boundaries predate this snapshot. The initial snapshot's 209 Go test files are
a file inventory, not a count of tests executed or passed.


| Public checks | Evidence meaning |
| --- | --- |
| go test ./...; go vet ./...; go build ./... | Internal implementation checks; not independently observed VBA |
| python conformance/spec/validate_inventory.py | Inventory structure and pinned-reference consistency |
| python conformance/fixtures/compile-single-module/validate.py | 17 unchanged specification expectations, source bytes and hashes |
| python -m unittest discover -s conformance/differential -v | Three synthetic comparator/readiness modules and one real engine-adapter module using synthetic inputs; no Microsoft oracle replay |
| python scripts/verify_public.py | Public packaging inventory and source/hash consistency |

The old report generator and saved runtime replay commands are deliberately not
CI checks in this package. The inventory retains its full feature denominator,
but resets non-excluded public evidence states to planned and removes private
evidence mappings. This does not change the product's implementation support.

## Saved runtime v1 comparison

Runtime v1 comparisons require lossless UTF-8 for source text, entry identity,
typed String arguments and return values, and the names and typed String
values of declared and observed effects. Valid supplementary characters
(including escaped surrogate pairs), U+FFFD, embedded NUL and literal
backslash-u text retain their exact values. The canonical input digest still
binds the original source digest, entry, typed arguments and ordered declared
effects.

The engine observer checks the original JSON input before decoding these
fields for hashing or execution. Malformed UTF-8 or an unpaired surrogate in
an execution input produces an input error with no observation. The offline
comparator reports a record with such a value as incomparable. When a
collector cannot preserve an observation losslessly, the capture stays
pending. A String produced by execution that cannot cross the existing API
boundary retains its unsupported outcome. A genuine U+FFFD cannot establish
whether an earlier collector replaced a value.

## Recorded Linux validation

The finite direct positional String actual profile now includes the closed
`Trim$`/`LTrim$`/`RTrim$` set. It keeps the existing Private scalar ByVal
String-to-Long helper, direct whole-RHS placement, leaf and Long-destination
restrictions. Source-derived IDs, original spans, independent retained checks,
normal typed VM storage and separate scan/copy budget boundaries have synthetic
tests. The [example provenance](../internal/compile/testdata/trim-sides-actual.provenance.json)
identifies self-authored source; it adds no Microsoft observation.

The dated results below describe the initial public snapshot. They do not certify
this incremental candidate. Its independent review, candidate remote CI and OS
validation are separate acceptance steps; the two inherited skip boundaries and
omitted public-oracle denominator remain unchanged.

On 2026-12-19, Linux/amd64 validation in nonroot Docker with Go 1.26.1,
CGO/GCC 12.2.0 and Python 3.11.2 passed formatting, all-package Go tests/vet/build,
53 public Python tests, 17 specification-fixture integrity cases, packaging,
and CLI help/compile/run smoke checks. Go recorded 4,062 passing events including
subtests across 11 test-bearing packages, with two pre-existing external-fixture
tests skipped. This is internal implementation evidence, not VBA compatibility.
The source package differs from the executed source only in documentation and
verification-scope metadata; product, dependencies, tests and fixtures are byte
identical. Inventory/packaging checks were repeated after documentation updates.
The full Go suite was not repeated for documentation alone.
Windows/macOS, remote CI, Microsoft oracle replay (0 public records), and binary
distribution/license closure remain unverified. Earlier container setup failures
were retained separately and are not counted as successful runs.

Anonymous dependency download started with empty Go module/build caches and
explicit public GOPROXY/GOSUMDB settings. Download, pinned go.sum verification
and module-graph resolution passed; separate fresh database lookups are not
asserted. Product execution used a separate network-disabled container, a
read-only source mount and no host home, credentials or Docker socket.

CLI compile returned limited profile valid, project indeterminate, Microsoft
not_observed; SumTo(10) returned 55. The 17 fixture checks establish source/hash
integrity and are not 17 observed Microsoft cases. The two inherited skips
remain unverified external evidence despite the successful suite exit.

Checksum-verified Gitleaks 8.30.0 scanned all 426 files' content with full
redaction and no matches. Rule/content allowlists remain active; no matches is
not proof that unknown secrets cannot exist. Final inventory/packaging/static
checks and the source scan were repeated after the documentation update.
A configured workflow is not a completed remote CI run. The conservative public
inventory is not automatically promoted by these internal checks.

## Item460 local candidate evidence

The K candidate adds a direct bare own-String-result copy into a different
preceding unique scalar String local, for the existing one-required-parameter
Function profile. Its self-authored UTF-8/LF corpus has 12 sources and 18
parameter pairs. Against the T325 fixed source baseline, separate Basic API,
Runtime API and normal CLI runs moved 12 bare-copy pairs to successful typed
String results; the existing formal-copy and single-concat pairs remained
successful, and four bounded negative controls remained unsupported. CLI output
is text presentation evidence; typed API values are recorded separately. These
are product tests on synthetic source, not Microsoft Excel observations.

The local candidate's full all-package validation, independent review, remote
CI and other operating systems remain separate acceptance steps. New Excel
observations, extra internal resilience, performance, and token/cost evidence
remain unverified.


`test_observe_engine` builds and runs the actual Go adapter and CLI using synthetic
programs. Its outputs are engine evidence, not simulated product execution and
not Microsoft observations. Run the entire public verification suite only in
the same disposable isolated environment as Go/CLI checks.

## Fixed-literal String result wrapper

The source boundary in Issue #26 is a direct whole RHS with two left-associated
concatenations: ordinary String literal, bare owning String result, ordinary
String literal. It saves to a different preceding unique scalar String local.
The Public entry and already-callable Private helper keep the existing
one-required-explicit-ByVal-String-to-String signature. An explicit Let uses the
same parser normalization. The original two operators are preserved in the
compiler's execution spans.

The verification inputs are self-authored VBA and typed VM executions. The
66ee baseline covers 12 source files and 24 typed pairs. Independent review,
candidate operating-system CI and Microsoft Excel observations are separate.

## Direct Long result copy

Issue #27 covers a whole direct assignment from the owning Function's bare
result name to a different preceding unique scalar Long local. The Function
is an explicitly Public standard-module entry with required explicit scalar
ByVal String and Long parameters, in that order, and a scalar Long result.
An explicit Let uses the same existing normalization. The copy preserves
the initial Long zero and both signed 32-bit endpoints. The separate binary
arithmetic boundary and the whole-project static verdict remain in force.

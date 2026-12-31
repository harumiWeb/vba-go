# vba-go

[日本語](README.ja.md)

An experimental VBA compiler and runtime written in Go. The current M1 slice
checks explicit UTF-8 standard modules and executes a restricted set of bound
programs. It is not a full VBA implementation or an Excel/COM host. Public Go
APIs remain unsettled; implementation packages are internal.

## Build and try

Use Go 1.26.1 (the go.mod minimum) and a C11 compiler with CGO enabled. Linux
needs GCC; Windows needs an appropriate GCC toolchain such as MSYS2 UCRT64;
macOS needs Apple Command Line Tools/Clang. Cross-compilation requires a matching
C cross-toolchain. No grammar generation or private module credentials are needed
by the declared dependency configuration. Anonymous retrieval from empty Go module/build
caches through the public proxy, with GOSUMDB enabled, succeeded in the Linux
container. Integrity was checked against pinned go.sum; a separate fresh
checksum-database lookup is not claimed.

From the repository root, in a disposable environment:

```text
go mod download
go mod verify
go test ./...
go vet ./...
go build ./...
gofmt -l .
go build -o vba ./cmd/vba
./vba --help
./vba compile --scope single-module-long-function-v1 --project Demo --module Sample=conformance/differential/inputs/sum-to-long.bas --attributes-known-empty --json
./vba run conformance/differential/inputs/sum-to-long.bas --entry SumTo --args '[10]'
```

For PowerShell use `.\vba.exe` and build with `-o vba.exe`. The reviewed SumTo
example returned 55 for input 10 in the Linux container. The PowerShell
instructions and native Windows/macOS execution remain unverified.
Use only reviewed, bounded source in a disposable OS sandbox. The compile path
has no general resource-budget controller; VM limits do not constitute a sandbox.

For a standard module with `Option Explicit` and a single explicit Public
Function with two required scalar `ByVal … As Double` parameters and a Double
result, pass both inputs as `--args '[{"type":"Double","value":80},{"type":"Double","value":0.125}]'`.
Each object requires exactly one `type` key with the case-sensitive value
`Double` and one `value` key with a finite JSON number. Bare integer arguments
are Long values. Bare fractional arguments are rejected. The function can
read the formals and use unsigned decimal Integer literals (0 through 32767)
with parentheses, addition, binary subtraction and multiplication.
Multiplication binds before addition and subtraction, and ungrouped operators
of the same precedence associate to the left. A result assignment requires a
Double expression. Integer-only operations use Integer arithmetic and can
overflow. A mixed operation widens the completed Integer operand to Double.
The CLI writes the Double result as a number.

This two-Double runtime entry can use its own result name inside a binary
arithmetic expression on the right-hand side of a later result assignment.
The earlier result assignment must complete before the read. A straight-line
body can start with scalar `Dim ... As Double` declarations. Each local
requires a store before its first read and at least one later read.
Each assignment takes a Double expression.

```vb
Option Explicit
Public Function RepeatNet(ByVal amount As Double, ByVal rate As Double) As Double
    Dim discount As Double
    discount = amount * rate
    RepeatNet = amount - discount
    RepeatNet = RepeatNet - discount
End Function
```

With 9 and 0.125 the CLI prints `6.75`. A body that reads the result
excludes calls (including `Round`), branches and conditional compilation.
Microsoft VBA behavior for this profile is unverified.

An `Option Explicit` runtime entry can also use a single multiline
`If` with `Else` and no locals. It compares its two distinct required scalar
`ByVal Double` parameters by bare name using `>` and assigns the Double function
result once per arm. Both right-hand sides can be bare parameter names, or both
can be one subtraction of the two distinct bare names. Each subtraction uses
its written operand order. For example, assign `paid - due` when `paid > due`
and `due - paid` otherwise. Inputs 128 and 120 in either order return 8.
Only the selected assignment executes.

This profile excludes mixed copy and subtraction arms, repeated subtraction
operands, other operators in the assignments, literals, grouping, chained
expressions, calls, result reads, additional statements, `ElseIf`, nesting and
conditional compilation. Microsoft VBA behavior for these profiles is unverified.

In the straight-line two-Double entry, a declared Double local may receive a
binary Integer expression built from decimal literals between 0 and 32767,
parentheses, and binary `+`, `-`, or `*`. For example, `fixedFee = (10 + 2)`
calculates the value in Integer and then converts it once to Double. The
conversion uses one instruction at the full right-hand-side span. Overflow
in any Integer operation raises guest error 6 at that operator before
conversion or storage. This also works in bodies with verified result reads.
A function result still requires a Double expression.

The same runtime entry can declare one leading scalar Double local and assign
it once before the terminal `If`. Use one `+`, `-` or `*` on bare parameter names
for that store. A parameter may appear twice. Compare the stored local with one
parameter using `>` in either order. The arms can assign different compared
names to the result. They can also both assign a subtraction of the two compared
names, with either operand order in each arm. A failure in the local calculation
occurs before the comparison.

```vb
Option Explicit
Public Function CappedCharge(ByVal units As Double, ByVal cap As Double) As Double
    Dim charge As Double
    charge = units + units
    If charge > cap Then
        CappedCharge = cap
    Else
        CappedCharge = charge
    End If
End Function
```

With 9 and 12 the CLI prints `12`. With 4 and 12 it prints `8`.
At equality the `Else` arm runs. This local form requires bare names in both arms.

An explicit Public Function in an `Option Explicit` standard module can take
a caller-supplied Variant array and a Long index. Both parameters are required
scalar `ByVal` formals. The only statement assigns `VarType(array(index))`
to a Long result or `CDbl(array(index))` to a Double result. `CDbl` converts
only the selected element and uses the existing ASCII decimal and uppercase-E
rules for String values. It also charges one instruction per UTF-16 unit of
the selected String.

```vb
Option Explicit
Public Function ItemKind(ByVal prices As Variant, ByVal i As Long) As Long
    ItemKind = VarType(prices(i))
End Function
```

```sh
vba run ItemKind.bas --entry ItemKind --args '[{"type":"Variant","subtype":"Variant()","lower":-1,"values":[{"type":"Long","value":10},{"type":"String","value":"20"}]},0]'
```

This prints `8`. The descriptor supplies the array's actual lower bound.
Elements may hold Long, finite Double or valid Unicode String values. The
descriptor and element objects require exactly the case-sensitive keys shown.
An out-of-range index reports VBA error 9. The input limits are 1–4096
elements, 65,536 UTF-8 bytes and 32,768 UTF-16 units across String elements,
and 262,144 bytes and four container levels for the JSON. The execution
budget charges one unit per element and per UTF-16 unit at entry.

A `Public Function` with one required `ByVal Variant` parameter and a
`Double` result can use the same descriptor as its only argument. A
`Long` counter can loop from `LBound` to `UBound` over the read-only array.
Use `IsNumeric` before adding `CDbl` of the indexed element to a `Double`
local. The existing numeric String restrictions apply.

A Public Function with required scalar `ByVal Variant` and `ByVal Double`
parameters and a Double result can combine the subtotal statements above with
a top-level result expression. That expression can read Double locals and the
rate, group operands, use the same arithmetic operators, and call `Round(D, 2)`.
Only the gaps after `(`, after the parameter comma, and before `)` allow a
single explicit line continuation in this signature. Pass the rate as a
tagged Double object. A bare JSON integer still represents a Long index.

For example, call a `CalculateTotal` Function that sums the numeric rows into
`total` and assigns `Round(total * (1 + rate), 2)` to the result.

```sh
vba run CalculateTotal.bas --entry CalculateTotal --args '[{"type":"Variant","subtype":"Variant()","lower":0,"values":[{"type":"Long","value":10},{"type":"String","value":"20"},{"type":"String","value":"x"}]},{"type":"Double","value":0.1}]'
```

This prints `33`.

To apply a discount, assign `Round(total * (1 - rate), 2)` in the same
top-level result position. The subtotal loop still adds selected row values.

Inside the mixed entry's array For loop, a Double local update can add
`Round(P, 2)` on either side of the sum, including in either arm of its
existing `If`. The first argument can be a single Double local, the rate,
or `CDbl` of the current element, or a grouped product of those factors.
Independent rounded terms can appear in the same sum. The update must have
addition at its root after removing outer parentheses. Direct local stores
of `Round`, nested `Round`, and rate reads or products outside a rounded term
are rejected in local updates. This rule requires the mixed signature.

Save the following as `LineFees.bas` to round each numeric line fee before
adding it.

~~~vb
Option Explicit
Public Function LineFees(ByVal amounts As Variant, ByVal rate As Double) As Double
    Dim i As Long
    Dim fees As Double
    For i = LBound(amounts) To UBound(amounts)
        If IsNumeric(amounts(i)) Then
            fees = fees + Round(CDbl(amounts(i)) * rate, 2)
        End If
    Next i
    LineFees = fees
End Function
~~~

~~~sh
vba run LineFees.bas --entry LineFees --args '[{"type":"Variant","subtype":"Variant()","lower":1,"values":[{"type":"Long","value":1},{"type":"String","value":"n/a"},{"type":"Double","value":1}]},{"type":"Double","value":0.125}]'
~~~

This prints `0.24`. Each of the two numeric rows produces 0.125 and rounds
to 0.12 before addition. Rounding the subtotal once produces 0.25.

Save this example as `InvoiceNet.bas`. The two-Double runtime entry accepts leading scalar `Dim ... As Double` declarations. Store each local before its first read and read it at least once. This example prints `7.88`.

~~~vb
Option Explicit
Public Function InvoiceNet(ByVal amount As Double, ByVal rate As Double) As Double
    Dim fee As Double
    fee = Round(amount * rate, 2)
    InvoiceNet = amount - fee
End Function
~~~

~~~sh
vba run InvoiceNet.bas --entry InvoiceNet --args '[{"type":"Double","value":9},{"type":"Double","value":0.125}]'
~~~

In a two-Double entry or the Variant/Double result expression above, an
unqualified and unshadowed `Round(D, 2)` can appear anywhere a Double operand
is allowed. The first argument is a Double
expression without another `Round` inside it. The second argument is the
literal token `2`. The runtime rounds the exact finite binary64 value to the
nearest cent, uses ties to even, converts the result to Double, and preserves
the sign of zero. This is a vba-go contract. Microsoft runtime confirmation
and strict compatibility comparisons for this behavior are both at zero.

The Integer/Double promotion for subtraction follows the existing runtime
profile and the VBA subtraction operator reference. The pinned MS-VBAL
revision 3.0 has empty cells for Double in the mixed effective type table.

## Scope and evidence

Ordinary compile output retains a project verdict of `indeterminate` whenever
project/reference evidence is incomplete. `standard-module-body-v1` is a narrow
Sub-body check. `single-module-long-function-v1` and the additive
`single-module-long-function-features-v1` are closed static scopes; their valid
result does not imply whole-project validity. JSON schemas 1/2/3 are local
contracts. Runtime/lowering support and `microsoft_observation` are separate fields.

The runtime supports selected Long/Double/Boolean/String/Variant operations,
bounded loops, calls, selected arrays and intrinsics subject to per-input gates.
It reports unsupported forms explicitly. Runtime errors, unsupported behavior,
cancellation, resource limits and internal failures remain distinct. There is no
claim of complete coercion, locale, object-lifetime, host or language coverage.

The finite [String selector example](internal/compile/testdata/formal-string-selector.bas)
compares the sole required explicit scalar `ByVal String` parameter of a Public
Function returning Long with one literal Case and a final Else under default Binary
comparison. It reads the raw parameter: `"A"` returns 3 and `" A "` returns 7.
Only this parameter-selector route is entry-only; existing preceding-local String
selectors and their eligible helper calls retain their behavior. General Case syntax,
explicit comparison modes and additional signatures remain outside this extension.

The finite [String copy example](internal/compile/testdata/public-string-copy.bas)
copies the bare name of an existing required explicit scalar Public `ByVal String`
parameter into a preceding unique String local in the direct procedure body.
It preserves the raw value, separate local storage and existing callability;
eligible internal Public calls are not made entry-only. Parentheses and empty
concatenation remain independent existing paths. Parameter writes, later locals,
structured-child placement and additional signatures are not added by this copy.

The finite [String result-to-local example](internal/compile/testdata/string-result-local.bas)
reads the owning Function's String result once in a single `&` assigned to a
preceding unique scalar String local in the direct body. The existing Function
profile has one required explicit scalar `ByVal String` parameter. Either leaf
may be the bare result name; its peer is a String literal, eligible parameter or
preceding local. A destination used as the peer reads its old value before the
store, and later result writes preserve the saved local. Grouping, two result
reads, longer local-target chains and new child placements are outside this addition;
existing own-result chains and callability are retained.

The finite [String result-copy example](internal/compile/testdata/string-result-copy.bas)
adds a direct simple Assignment/Let that copies the owning Function's bare String
result into a different preceding unique scalar String local. It uses the same
one required explicit scalar `ByVal String` parameter and applies only to a
supported Public entry or an already-callable Private helper. Grouping, other
Function names, calls, child-body placement and broader lookup or signatures
remain outside this route.

The fixed-literal wrapper saves `"[" & Main & "]"` as the whole RHS of a
direct assignment to a different preceding unique scalar String local in
the same Function. It uses the same String entry or Private-helper signature
as the bare-result copy. The result is the single middle operand of two
left-associated concatenations. Both ends are ordinary String literals,
including empty and escaped literals. An explicit Let is supported when it
normalizes to the same assignment. Other operand positions, peer operands,
grouping and child-body placements are outside this addition.

A direct assignment such as `saved = Main` can also copy the current Long
result to a distinct, preceding unique scalar `Dim ... As Long` local.
The eligible entry is an explicitly Public Function returning Long with
required explicit scalar `ByVal String` and `ByVal Long` parameters in that
order. An explicit Let uses the same normalized assignment. The copy uses
the current frame's value, including the initial Long zero, and keeps that
value when the Function result is subsequently overwritten. The existing
binary arithmetic rules also apply to separate statements.

The finite [Trim$ actual example](internal/compile/testdata/trim-actual.bas) and
[side-trim example](internal/compile/testdata/trim-sides-actual.bas) pass
one positional `Trim$(leaf)`, `LTrim$(leaf)` or `RTrim$(leaf)` directly to a unique unqualified same-module Private
Function with one required explicit scalar `ByVal String` parameter and a Long result.
The whole RHS must be that call in a direct-body assignment to the existing own
Long result or a preceding unique Long local. The selected unshadowed intrinsic reads an eligible
String formal, preceding unique String local or ordinary String literal once; the
existing ByVal frame copies its value once. Grouped/concatenated/nested operands,
other intrinsics, named expression actuals, Public-helper calls in this profile and new child
placements are outside this addition. Existing bare/literal calls, Private String-return
expression actuals and signature/body restrictions are retained. The three suffixed
names form a closed set with source-derived IDs; unsuffixed forms remain outside it.
They remove U+0020 at both ends, the left end or the right end, respectively, while
preserving tabs/NBSP and UTF-16 units. Their scan and copy charges can differ.

A standard module with a single explicit Public Function from ByVal String
to String can run without `Option Explicit` when its String locals precede
the assignments and every read and destination resolves to a declaration.
Direct assignments can compose literals, declared reads, parentheses, `&`,
`Trim$` and `UCase$`. `UCase$` uppercases ASCII letters and rejects non-ASCII
values at the call site. Project-wide checks and locale-specific casing remain
outside this execution profile.

In the runtime entry, the same declared String function can use `Left$` and
`Right$` within a source-verified argument of unqualified `UCase$` or `LCase$`.
Each selection takes a supported String expression and one positional unsigned
ASCII decimal Integer token from 0 through 32767.
`Left$` selects a prefix and `Right$` selects a suffix in UTF-16 units.
Each case conversion processes its own resulting argument, including any
concatenated pieces. In the same declared runtime profile, a selection outside
these case arguments can take a single identifier for the required `ByVal String`
parameter or a String local already assigned in the same function. The same
length rule applies. `Option Explicit` is optional.

```vb
Public Function RegionCode(ByVal raw As String) As String
    RegionCode = UCase$(Left$(Trim$(raw), 2))
End Function
```

```sh
vba run RegionCode.bas --entry RegionCode --args '["  jp-042  "]'
```

The command prints `"JP"`. The
[OrderTail example](internal/compile/testdata/order-tail.bas) uses `Right$` to
turn `"  po-7az  "` into `"7AZ"`. The
[RouteKey example](internal/compile/testdata/route-key.bas) combines both
selections to turn `"  jp-042-b7x  "` into `"JP-B7X"`.

The [RawRoute example](internal/compile/testdata/raw-route.bas) also selects a
prefix and suffix from its assigned `code` local. It preserves their case and
returns `"Jp-b7X"` for input `"  Jp-042-b7X  "`.

#### Build an ASCII account key

In runtime mode, a single explicit `Public Function` with one required scalar
`ByVal String` parameter and a `String` result can call unqualified `LCase$`
in a direct assignment. `Option Explicit` is optional. The profile supports
preceding `Dim ... As String` locals, positional String arguments, and the
existing declared String expressions.

```vb
Option Explicit
Public Function AccountKey(ByVal raw As String) As String
    AccountKey = "acct:" & LCase$(Trim$(raw))
End Function
```

```sh
vba run AccountKey.bas --entry AccountKey --args '["  AbC-07  "]'
# "acct:abc-07"
```

`LCase$` converts ASCII `A` through `Z` and leaves the other ASCII units
unchanged. A non-ASCII UTF-16 unit in its argument is unsupported at the call.
It returns an independent String. The [MixedRoute example](internal/compile/testdata/mixed-route.bas)
uses `LCase$(Left$(code, 2))` and `UCase$(Right$(code, 3))` to turn
`"  Jp-042-b7X  "` into `"jp-B7X"`. Static checks and Basic execution retain
their existing behavior.

A runtime entry can also take two required explicit scalar `ByVal String`
parameters in declaration order and return String. The standard module has
known empty attributes and contains one explicitly Public Function, with
optional `Option Explicit`. Its leading String locals can be read after their
first assignment. A reassignment reads the previous value on its right-hand
side. The formals are read-only. The body uses straight-line String assignment
and Let with the existing typed expressions. Direct `Left$` and `Right$` take
a formal or stored String local and a single integer token from 0 through
32767. Reads of the Function result and calls to other procedures are outside
this entry profile.

```sh
vba run internal/compile/testdata/DispatchLabel.bas --entry DispatchLabel --args '["  Jp-East  ","  PK-9Qa  "]'
```

The result is `"Jp-9Qa"`. Before checking the source, runtime execution
validates each input as UTF-8 in order and compares its UTF-16 code units
against the remaining input allowance. Each code unit is charged once when
the VM copies the input into its formal slot.

The finite [named String literal example](internal/compile/testdata/named-string-literal.bas)
passes one ordinary ungrouped String literal and one pure Long name, both named,
to an existing unique same-module Private `ByVal String, ByVal Long` Function
returning Long. Either label order is accepted in a direct whole-RHS assignment
to the owning Long result or a preceding unique Long local. Empty, escaped-quote
and Unicode literals use the existing decoder. General argument known/unknown
normalization is preserved; a separate syntax candidate alone proves no binding.
For the same eligible placement and signature, one literal plus zero to two known
String/Long/Boolean names reaches existing source-order association diagnostics
before the final execution gates. Valid-label Boolean and mismatched mapped types
remain unsupported. Existing name-only diagnostics and positional successes remain.
This does not add general expressions, named Long literals, new signatures,
coercions, call statements, qualified calls, arrays or child placements.

Read [architecture](docs/architecture.md), [specification inventory](conformance/spec/README.md),
and [public verification scope](conformance/PUBLIC_SCOPE.md). Saved Microsoft
observations, workbooks, raw logs and capture tooling are not distributed here.
Synthetic comparator tests do not replace oracle replay.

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


Saved runtime v1 comparisons require lossless UTF-8 for source, entry, typed
String arguments and returns, and declared and observed effect names and
String values. Records with unrepresentable values are incomparable. If a
collector cannot preserve a value, its observation stays pending.
[Runtime v1 comparison contract](conformance/PUBLIC_SCOPE.md#saved-runtime-v1-comparison)

## CI and license

The proposed workflow checks main PRs and main pushes on Ubuntu. Trusted main
manual runs also check Windows/macOS; use this before releases and for CGO/OS
changes. No CI run is claimed. Cache/artifact publication is disabled initially.
See [contributing](CONTRIBUTING.md), [security](SECURITY.md), [MIT license](LICENSE),
and [third-party notices](THIRD_PARTY_NOTICES.md).

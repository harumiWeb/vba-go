package compile

import (
	"context"
	"errors"
	"maps"
	"os"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/vm"
)

const issue69Header = "Option Explicit\nPublic Function Tally(ByVal row As String) As Long\n"

func issue69Input(text string) Input {
	return Input{ProjectName: "Issue69", ModuleName: "Results", Text: text, AttributesKnownEmpty: true}
}

func issue69Fixture(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("testdata/issue69-long-result-read.bas")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func issue69Checks(t *testing.T, text string) []Result {
	t.Helper()
	in := issue69Input(text)
	basic, err := Check(in)
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := checkRuntime(in)
	if err != nil {
		t.Fatal(err)
	}
	project, err := CheckProject(profileProject(t, text, true))
	if err != nil {
		t.Fatal(err)
	}
	return []Result{basic, runtime, project.Modules[0].Result}
}

func issue69Long(t *testing.T, text, row string, want int32, seeds ...int32) {
	t.Helper()
	args := []ExecutionArgument{{Kind: ExecutionArgumentString, String: row}}
	for _, seed := range seeds {
		args = append(args, ExecutionArgument{Kind: ExecutionArgumentLong, Long: seed})
	}
	for _, mode := range []ExecutionCheckMode{ExecutionCheckBasic, ExecutionCheckRuntime} {
		got, err := ExecuteFunction(t.Context(), issue69Input(text), "Tally", args, 100000, mode)
		if err != nil || got.Value != (ExecutionValue{Type: "Long", Long: want}) || got.Instructions == 0 {
			t.Fatalf("mode %d args %v: got %+v, %v; want Long %d\n%s", mode, args, got, err, want, text)
		}
	}
}

func issue69Failure(t *testing.T, got ExecutionResult, err error, class vm.ErrorClass, code ExecutionErrorCode) source.Span {
	t.Helper()
	failure, ok := errors.AsType[*ExecutionError](err)
	if !ok || got != (ExecutionResult{}) || failure.Class() != class || failure.Code != code {
		t.Fatalf("got %+v, %v; want no result and %s/%s", got, err, class, code)
	}
	number, numbered := failure.Number()
	if numbered != (code == ExecutionOverflow) || numbered && number != 6 {
		t.Fatalf("unexpected VBA number for %s: %d, %v", code, number, numbered)
	}
	if code == ExecutionCancelled && !errors.Is(err, context.Canceled) {
		t.Fatalf("lost cancellation cause: %v", err)
	}
	return failure.Span
}

// AR05: the header has two roles. Only its result is read and assigned.
func TestIssue69ResultIdentity(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		for _, prefix := range []string{"", "' 日本語😀\n"} {
			text := functionModule("ByVal a As Long", prefix+"Calculate = Calculate * 10\n").Text
			text = strings.ReplaceAll(text, "\n", nl)
			for _, r := range issue69Checks(t, text) {
				m := r.ir
				if !m.coverage.complete() || len(r.Calls) != 0 || len(r.ValueAssignments) != 1 ||
					len(m.procedures) != 1 || len(m.procedures[0].operations) != 1 {
					t.Fatalf("incomplete AR05: %+v", r)
				}
				proc := m.procedures[0]
				op := proc.operations[0]
				a := op.assignment
				if a == nil || a.value.binary == nil || len(operationCalls(op)) != 0 || a.target.id != proc.result ||
					a.value.typ != "Long" || a.conversion != (letConversion{"Long", "Long"}) {
					t.Fatalf("expected a single result assignment: %+v", op)
				}
				b := a.value.binary
				id := b.left.declaration
				if id != proc.result || id.role != boundResultRole || id.declaration != proc.id.declaration ||
					m.symbols[id].owner != proc.id || b.left.typ != "Long" || b.left.call != nil || b.right.typ != "Integer" ||
					b.leftConversion != (letConversion{"Long", "Long"}) || b.rightConversion != (letConversion{"Integer", "Long"}) {
					t.Fatalf("wrong declaration or conversions: %+v", b)
				}
				assertFunctionSite(t, id.declaration, m.source, "Calculate", strings.Index(text, "Calculate"))
				assertFunctionSite(t, b.left.site.Span, m.source, "Calculate", strings.LastIndex(text, "Calculate"))
				assertFunctionSite(t, b.operator.Span, m.source, "*", strings.Index(text, "*"))
				code, _, slots, err := prepareLongFunction(m, "Calculate")
				loc, found := slots[id]
				if err != nil || !found || loc != 0 || len(code) != 1 || code[0].Op != vm.AssignLong ||
					code[0].Location != loc || len(code[0].Value) != 5 {
					t.Fatalf("wrong result storage or statement: %v %v %v", slots, code, err)
				}
				v := code[0].Value
				if v[0].Op != vm.LoadLong || v[0].Location != loc || v[0].Span != b.left.site.Span ||
					v[1].Op != vm.Convert || v[1].From != "Long" || v[1].To != "Long" ||
					v[2].Op != vm.PushInteger || v[2].Integer != 10 || v[3].Op != vm.Convert ||
					v[3].From != "Integer" || v[3].To != "Long" || v[4].Op != vm.Multiply ||
					v[4].Type != "Long" || v[4].Span != b.operator.Span {
					t.Fatalf("wrong result program: %+v", v)
				}
				got, err := executeBoundLongFunction(t.Context(), m, "Calculate", 7, 100)
				if err != nil || got.Value != (ExecutionValue{Type: "Long"}) || got.Instructions != 6 {
					t.Fatalf("first read: %+v %v", got, err)
				}
				for _, storage := range []vm.Storage{{}, {loc: {Kind: vm.ValueKindString}}} {
					_, err := vm.Execute(t.Context(), code, storage, 100)
					failure, ok := errors.AsType[*ExecutionError](err)
					if !ok || failure.Code != ExecutionUnsupported || failure.Span != b.left.site.Span {
						t.Fatalf("bad cell reached assignment: %v", err)
					}
				}
			}
		}
	}
	text := functionModule("ByVal a As Long", "Calculate = 7\nCalculate = Calculate * 10\n").Text
	got, err := ExecuteLongFunction(t.Context(), issue69Input(text), "Calculate", 3, 100)
	if err != nil || got.Value != (ExecutionValue{Type: "Long", Long: 70}) {
		t.Fatalf("stored result: %+v %v", got, err)
	}
}

func TestIssue69RejectForeignResultFacts(t *testing.T) {
	text := issue69Header + "Dim held As Long\nTally = Tally + Tally\nEnd Function\nPrivate Function Other() As Long\nEnd Function\n"
	in := issue69Input(text)
	r, err := Check(in)
	if err != nil || !r.ir.coverage.complete() || len(r.ir.procedures) != 2 || len(r.ValueAssignments) != 1 {
		t.Fatalf("control: %+v %v", r, err)
	}
	mod, err := parseSource(r.ir.source)
	if err != nil {
		t.Fatal(err)
	}
	other, err := Check(in)
	if err != nil || other.ir.source == mod.Source {
		t.Fatalf("need a distinct snapshot: %v", err)
	}
	own, peer := r.ir.procedures[0], r.ir.procedures[1]
	foreign := other.ir.procedures[0]
	if mod.Items[1].Body[0].Name.Text != "held" {
		t.Fatal("expected a real Long local for the fallback control")
	}
	for _, fault := range []string{
		"missing-id", "procedure", "missing-symbol", "wrong-owner", "wrong-type", "wrong-header",
		"both-peer", "both-snapshot", "wrong-use", "other-operand", "wrong-leaf-type", "local-fallback",
	} {
		t.Run(fault, func(t *testing.T) {
			facts := check(in, mod)
			symbols := maps.Clone(r.ir.symbols)
			maps.Copy(symbols, other.ir.symbols)
			a := &facts.ValueAssignments[0]
			left, right := a.expression.left, a.expression.right
			s := symbols[own.result]
			switch fault {
			case "missing-id":
				left.result = boundID{}
			case "procedure":
				left.result = own.id
			case "missing-symbol":
				delete(symbols, own.result)
			case "wrong-owner":
				s.owner = peer.id
				symbols[own.result] = s
			case "wrong-type":
				s.typ.Text = "String"
				symbols[own.result] = s
			case "wrong-header":
				s.name = a.Target
				symbols[own.result] = s
			case "both-peer", "both-snapshot":
				id := peer.result
				if fault == "both-snapshot" {
					id = foreign.result
				}
				a.Declaration, a.TargetType = symbols[id].name, symbols[id].typ
				for _, leaf := range []*checkedExpression{left, right} {
					leaf.result, leaf.declaration = id, a.Declaration
				}
			case "wrong-use":
				left.site = other.ValueAssignments[0].expression.left.site
			case "other-operand":
				left.site = right.site
			case "wrong-leaf-type":
				left.typ = "Integer"
			case "local-fallback":
				left.result = boundID{}
				left.declaration = mod.Items[1].Body[0].Name
			}
			m := buildBoundModule(mod, &facts, symbols)
			if len(m.procedures[0].operations) != 0 || len(m.coverage.holes) != 1 || m.coverage.holes[0] != a.Span {
				t.Fatalf("bad fact became an operation: %+v", m)
			}
		})
	}
}

func TestIssue69Boundaries(t *testing.T) {
	base := issue69Header + "Tally = Tally + 1\nEnd Function\n"
	for _, text := range []string{
		strings.Replace(base, "Tally + 1", "Tally", 1),
		strings.Replace(base, "Tally + 1", "(Tally)", 1),
		strings.Replace(base, "Tally + 1", "-(Tally + 1)", 1),
		strings.Replace(base, "Tally + 1", "1 + -(Tally + 1)", 1),
		strings.Replace(base, "Tally + 1", "Results.Tally + 1", 1),
		strings.Replace(base, "Tally + 1", "Tally() + 1", 1),
		strings.Replace(base, "Tally + 1", "Tally(row, row) + 1", 1),
		strings.Replace(base, "Tally + 1", "Len(Mid$(row, Tally + 1, 1)) + 1", 1),
		strings.Replace(base, "Tally + 1", "Other(Tally + 1) + 1", 1) +
			"Private Function Other(ByVal n As Long) As Long\nEnd Function\n",
		strings.Replace(base, "Tally + 1", "Other + 1", 1) + "Private Function Other() As Long\nEnd Function\n",
		strings.Replace(base, ") As Long", ") As Long()", 1),
		strings.Replace(base, ") As Long", ") As Double", 1),
		issue69Header + "Dim a As Long\na = Tally + 1\nEnd Function\n",
		issue69Header + "Dim a(0 To 1) As Long\nTally = a(Tally + 1) + 1\nEnd Function\n",
		issue69Header + "Dim a(0 To 1) As Long\na(0) = Tally + 1\nEnd Function\n",
		issue69Header + "If Tally + 1 > 0 Then\nEnd If\nEnd Function\n",
		issue69Header + "Dim i As Long\nFor i = 1 To Tally + 1\nNext i\nEnd Function\n",
		issue69Header + "Const c = 1\nTally = Tally + 1\nEnd Function\n",
		issue69Header + "Dim Tally As Long\nTally = Tally + 1\nEnd Function\n",
		issue69Header + "Tally = Tally + 1\nDim Tally As Long\nEnd Function\n",
		"Option Explicit\nPublic Sub Tally()\nTally = Tally + 1\nEnd Sub\n",
		"Option Explicit\nPublic Function Tally(ByVal row As String) As String\nTally = Tally & row\nEnd Function\n",
	} {
		for _, r := range issue69Checks(t, text) {
			if len(r.ValueAssignments) != 0 || r.ir.coverage.complete() || len(r.Gaps) == 0 {
				t.Fatalf("unexpected coverage: %+v\n%s", r, text)
			}
		}
	}
	// Check the normalized array header directly, independently of execution.
	snap, err := source.NewSnapshot(strings.Replace(base, ") As Long", ") As Long()", 1))
	if err != nil {
		t.Fatal(err)
	}
	mod, err := parseSource(snap)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range mod.Items {
		if item.Kind == syntax.Function && strings.EqualFold(item.Type.Text, "Long") {
			t.Fatalf("array result normalized as a scalar: %+v", item)
		}
	}
}

func TestIssue69Collisions(t *testing.T) {
	const body = "Tally = Tally + 1\nEnd Function\n"
	text := strings.Replace(issue69Header, "Public", "Private tAlLy As Long\nPublic", 1) + body
	for _, r := range issue69Checks(t, text) {
		if len(r.ValueAssignments) != 0 || len(r.Violations) != 1 || r.Violations[0].Code != "compile.duplicate-module-member" {
			t.Fatalf("collision acquired a result read or lost its diagnostic: %+v", r)
		}
		v := r.Violations[0]
		assertFunctionSite(t, v.Span, r.ir.source, "Tally", strings.Index(text, "Tally"))
		assertFunctionSite(t, v.Previous, r.ir.source, "tAlLy", strings.Index(text, "tAlLy"))
	}
	got, err := ExecuteStringRuntimeFunction(t.Context(), issue69Input(text), "Tally", "", 100)
	issue69Failure(t, got, err, vm.ErrorClassInvalidInput, ExecutionInvalidInput)
	for _, r := range issue69Checks(t, strings.Replace(issue69Header, "row", "tally", 1)+body) {
		if len(r.ValueAssignments) != 0 || len(r.Violations) != 1 || r.Violations[0].Code != "compile.parameter-function-name" {
			t.Fatalf("parameter conflict: %+v", r)
		}
	}
	in := issue69Input(strings.Replace(issue69Header, "Public", "Private x As Long\nPrivate X As Long\nPublic", 1) + body)
	in.AttributesKnownEmpty = false
	r, err := Check(in)
	if err != nil || len(r.Violations) != 1 || len(r.Gaps) == 0 || len(r.ValueAssignments) != 1 ||
		len(r.ir.procedures[0].operations) != 1 || r.ValueAssignments[0].expression.left.result != r.ir.procedures[0].result {
		t.Fatalf("unrelated gaps or violations suppressed local evidence: %+v %v", r, err)
	}
}

func TestIssue69Profiles(t *testing.T) {
	read := strings.Replace(profileSumTo, "SumTo = total", "SumTo = (SumTo) + total", 1)
	for _, inspect := range []func(*Project) (StaticProfileInspection, error){CheckStaticProfile, CheckLongFunctionFeaturesProfile} {
		control, err := inspect(profileProject(t, profileSumTo, true))
		if err != nil || control.Verdict() != "valid" {
			t.Fatalf("control: %+v %v", control, err)
		}
		p, err := inspect(profileProject(t, read, true))
		if err != nil || p.Verdict() != "indeterminate" || len(p.Gaps) != 1 ||
			p.Gaps[0].Code != "compile.profile.closed-name-resolution" || !p.Result.ir.coverage.complete() {
			t.Fatalf("unexpected profile obligations: %+v %v", p, err)
		}
		if lowering, runtime := LongFunctionExecutionSupport(p); lowering != "not_assessed" || runtime != "not_assessed" {
			t.Fatalf("unexpected support: %s %s", lowering, runtime)
		}
		invalid, err := inspect(profileProject(t, strings.Replace(read, "Next i", "Next total", 1), true))
		if err != nil || invalid.Verdict() != "invalid" {
			t.Fatalf("lost violation: %+v %v", invalid, err)
		}
	}
}

func TestIssue69Accumulators(t *testing.T) {
	text := issue69Fixture(t)
	issue69Long(t, text, "x", 1)
	issue69Long(t, strings.Replace(text, "Tally + 1", "total + 1", 1), "x", 1)
	issue69Long(t, issue69Header+"Tally = 3\nTally = 10 - tAlLy\nTally = (Tally + Tally) * 2\nEnd Function\n", "x", 28)
	issue69Long(t, issue69Header+"Tally = ((Tally) + 2)\nExit Function\nTally = 3\nEnd Function\n", "", 2)
	const marks = issue69Header + `Dim i As Long
Dim mark As String
For i = 1 To Len(row)
    mark = Mid$(row, i, 1)
    If mark = "A" Then
        Tally = Tally + 3
    ElseIf mark = "L" Then
        Tally = Tally + 1
    Else
        Tally = Tally + 0
    End If
Next i
End Function
`
	issue69Long(t, marks, "", 0)
	issue69Long(t, marks, "ALX", 4)
	issue69Long(t, marks, "LAA", 7)
	const frames = `Option Explicit
Public Function Tally(ByVal row As String, ByVal seed As Long) As Long
Tally = 10
Tally = Bump(seed) + Tally
Tally = Bump(seed) + Tally
Tally = Tally + seed
End Function
Private Function Bump(ByVal n As Long) As Long
n = n + 1
Bump = Bump + n
End Function
`
	issue69Long(t, frames, "x", 21, 3)
	issue69Long(t, frames, "", 9, -1)
	const recursive = issue69Header + `Tally = 5
If Len(row) > 0 Then
    Tally = 2
    Tally = Tally("") + Tally + 3
End If
End Function
`
	issue69Long(t, recursive, "", 5)
	issue69Long(t, recursive, "x", 10)
	for _, r := range issue69Checks(t, recursive) {
		proc := r.ir.procedures[0]
		calls := operationCalls(proc.operations[1])
		if len(calls) != 1 || calls[0].target != proc.id || mustSpanText(t, calls[0].fact.Span) != `Tally("")` {
			t.Fatalf("explicit recursion: %+v", calls)
		}
	}
}

func TestIssue69WidthsAndErrorOrder(t *testing.T) {
	const seed = "Option Explicit\nPublic Function Tally(ByVal row As String, ByVal seed As Long) As Long\n' 日本語😀\nTally = seed\n"
	const plus = seed + "Tally = Tally + 1\nEnd Function\n"
	const minus = seed + "Tally = Tally - 1\nEnd Function\n"
	issue69Long(t, plus, "", 32768, 32767)
	issue69Long(t, plus, "x", 2147483647, 2147483646)
	issue69Long(t, minus, "x", -2147483648, -2147483647)
	for _, tc := range []struct {
		text, site string
		seed       int32
	}{
		{plus, "+ 1", 2147483647},
		{minus, "- 1", -2147483648},
		{issue69Header + "Tally = 1\nTally = Tally + (32767 + 1)\nEnd Function\n", "+ 1)", 0},
		{issue69Header + "Tally = 32767 + 1\nTally = Tally + 1\nEnd Function\n", "+ 1", 0},
		{issue69Header + "Tally = (32767 * 2) + (Tally + (32767 + 1))\nEnd Function\n", "*", 0},
	} {
		args := []ExecutionArgument{{Kind: ExecutionArgumentString, String: "x"}}
		if tc.seed != 0 {
			args = append(args, ExecutionArgument{Kind: ExecutionArgumentLong, Long: tc.seed})
		}
		for _, mode := range []ExecutionCheckMode{ExecutionCheckBasic, ExecutionCheckRuntime} {
			for _, nl := range []string{"\n", "\r\n"} {
				text := strings.ReplaceAll(tc.text, "\n", nl)
				got, err := ExecuteFunction(t.Context(), issue69Input(text), "Tally", args, 100000, mode)
				span := issue69Failure(t, got, err, vm.ErrorClassGuestRuntime, ExecutionOverflow)
				start := strings.Index(text, tc.site)
				issue68RequireExecutionSite(t, span, text, start, start+1)
			}
		}
	}
}

// Trigger cancellation at a deterministic tick without depending on wall time.
type issue69Cancel struct {
	context.Context
	cancel context.CancelFunc
	after  int
}

func (c *issue69Cancel) Err() error {
	if c.after == 0 {
		c.cancel()
	}
	c.after--
	return c.Context.Err()
}

func TestIssue69ExecutionLimits(t *testing.T) {
	text := issue69Fixture(t)
	in := issue69Input(text)
	got, err := ExecuteStringLongFunction(t.Context(), in, "Tally", "", 1)
	span := issue69Failure(t, got, err, vm.ErrorClassResourceLimit, ExecutionBudget)
	start := strings.LastIndex(text, "Tally")
	issue68RequireExecutionSite(t, span, text, start, start+len("Tally"))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	got, err = ExecuteStringLongFunction(ctx, in, "Tally", "", 1)
	if issue69Failure(t, got, err, vm.ErrorClassCancellation, ExecutionCancelled).HasLocation() {
		t.Fatal("pre-cancelled String validation acquired an instruction span")
	}
	got, err = ExecuteStringLongFunction(t.Context(), in, "Tally", "", 6)
	if err != nil || got != (ExecutionResult{Value: ExecutionValue{Type: "Long", Long: 1}, Instructions: 6}) {
		t.Fatalf("exact budget: %+v %v", got, err)
	}

	const loop = "Option Explicit\nPublic Function Tally(ByVal n As Long) As Long\nDim i As Long\nFor i = 1 To n\nTally = Tally + 1\nNext i\nEnd Function\n"
	// For and three controls, then seven ticks per iteration. The second
	// result load follows the second iteration check and assignment.
	got, err = ExecuteLongFunction(t.Context(), issue69Input(loop), "Tally", 10, 13)
	span = issue69Failure(t, got, err, vm.ErrorClassResourceLimit, ExecutionBudget)
	start = strings.LastIndex(loop, "Tally")
	issue68RequireExecutionSite(t, span, loop, start, start+len("Tally"))
	ctx, cancel = context.WithCancel(t.Context())
	defer cancel()
	got, err = ExecuteLongFunction(&issue69Cancel{ctx, cancel, 13}, issue69Input(loop), "Tally", 10, 13)
	span = issue69Failure(t, got, err, vm.ErrorClassCancellation, ExecutionCancelled)
	issue68RequireExecutionSite(t, span, loop, start, start+len("Tally"))

	const deep = issue69Header + "Tally = Tally + Tally(row)\nEnd Function\n"
	got, err = ExecuteStringRuntimeFunction(t.Context(), issue69Input(deep), "Tally", "", 100000)
	span = issue69Failure(t, got, err, vm.ErrorClassResourceLimit, ExecutionCallDepthLimit)
	start = strings.Index(deep, "Tally(row)")
	issue68RequireExecutionSite(t, span, deep, start, start+len("Tally(row)"))
}

func TestIssue69ExplicitCallGates(t *testing.T) {
	const triple = "Public Function Main(ByVal x As Long, ByVal y As Long, ByVal z As Long) As Long\n"
	const call = "Main(x, y, z)"
	args := []ExecutionArgument{{Kind: ExecutionArgumentLong}, {Kind: ExecutionArgumentLong}, {Kind: ExecutionArgumentLong}}
	for _, earlier := range []string{"", "Main = missing + 1\n"} {
		text := "Option Explicit\n" + triple + earlier + "Main = Main + " + call + "\nEnd Function\n"
		got, err := ExecuteFunction(t.Context(), issue69Input(text), "Main", args, 100000, ExecutionCheckRuntime)
		span := issue69Failure(t, got, err, vm.ErrorClassUnsupported, ExecutionUnsupported)
		want := call
		if earlier != "" {
			want = strings.TrimSpace(earlier)
		}
		start := strings.Index(text, want)
		issue68RequireExecutionSite(t, span, text, start, start+len(want))
	}
	const short = "Encode3(first:=first, second:=second)"
	in := issue68SelfInput(issue68FullNamedCall+" + Main", "", "Encode3 + "+short)
	r, err := Check(in)
	if err != nil || len(r.Violations) != 1 || r.Violations[0].Code != "compile.argument-count" ||
		mustSpanText(t, r.Violations[0].Span) != short || r.Violations[0].Previous != r.ir.procedures[1].id.declaration {
		t.Fatalf("lost short self call: %+v %v", r, err)
	}
	in = issue68SelfInput(issue68FullNamedCall+" + Main", "", "Encode3 + first")
	r, err = Check(in)
	if err != nil || !r.ir.coverage.complete() {
		t.Fatalf("complete named call: %+v %v", r, err)
	}
	code, _, _, err := prepareLongFunction(r.ir, "Main")
	if err != nil || len(code) != 1 || len(code[0].Value) != 5 {
		t.Fatalf("named call program: %+v %v", code, err)
	}
	c := code[0].Value[0]
	if c.Op != vm.CallFunction || len(c.Arguments) != 3 || len(c.ArgumentParameters) != 3 ||
		c.ArgumentParameters[0] != 1 || c.ArgumentParameters[1] != 2 || c.ArgumentParameters[2] != 0 ||
		mustSpanText(t, c.Arguments[0][0].Span) != "y" {
		t.Fatalf("lost source-order actuals: %+v", c)
	}
	got, err := ExecuteFunction(t.Context(), in, "Main", args[:2], 2, ExecutionCheckRuntime)
	span := issue69Failure(t, got, err, vm.ErrorClassResourceLimit, ExecutionBudget)
	start := strings.Index(in.Text, "first:=x") + len("first:=")
	issue68RequireExecutionSite(t, span, in.Text, start, start+1)
}

package compile

import (
	"os"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/vm"
)

const issue5Header = "Option Explicit\nPublic Function Balance(ByVal row As String, ByVal n As Long) As Long\n"
const issue5Dim = issue5Header + "Dim delta As Long\n"
const issue5End = "\nBalance = delta\nEnd Function\n"
const issue5Current = issue5Dim + "Balance = 19\ndelta = 10 - bALANCE" + issue5End

func issue5Fixture(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("testdata/issue5-long-result-local.bas")
	if err != nil || string(data) != issue5Dim+"Balance = n\ndelta = 10 - Balance"+issue5End {
		t.Fatalf("original LF fixture: %q %v", data, err)
	}
	return string(data)
}

func TestLongLocalResultValues(t *testing.T) {
	original := issue5Fixture(t)
	const parameter = issue5Dim + "Balance = 19\ndelta = 10 - n" + issue5End
	const product = issue5Dim + "Balance = 19\ndelta = (Balance + n) * 3" + issue5End
	const inner = issue5Dim + "delta = Balance + (32767 + 1)" + issue5End
	const earlier = issue5Dim + "Balance = 32767 * 2\ndelta = Balance + (32767 + 1)" + issue5End
	for _, tc := range []struct {
		text, row string
		n, want   int32
		overflow  int
	}{
		{original, "R", 7, 3, 0},
		{original, "", 2147483647, -2147483637, 0},
		{original, "R", -2147483648, 0, 127},
		{issue5Current, "R", 7, -9, 0},
		{issue5Current, "", 19, -9, 0},
		{issue5Current, "R", -2147483648, -9, 0},
		{parameter, "R", 7, 3, 0},
		{parameter, "", 19, -9, 0},
		{parameter, "R", -2147483648, 0, 128},
		{issue5Dim + "Balance = 19\ndelta = bALANCE - 10" + issue5End, "R", 7, 9, 0},
		{product, "R", 7, 78, 0},
		{product, "R", 715827863, 2147483646, 0},
		{product, "R", 715827864, 0, 139},
		{product, "R", 2147483647, 0, 134},
		{issue5Dim + "delta = 10 - Balance" + issue5End, "R", 7, 10, 0},
		{issue5Dim + "delta = (Balance + 1)" + issue5End, "R", 7, 1, 0},
		{issue5Dim + "delta = Balance" + issue5End, "R", 7, 0, 0},
		{issue5Dim + "delta = 4\nBalance = 3\ndelta = ((Balance) + delta) * bALANCE" + issue5End, "", 7, 21, 0},
		{inner, "", 7, 0, strings.LastIndex(inner, "+")},
		{earlier, "", 7, 0, strings.Index(earlier, "*")},
	} {
		args := []ExecutionArgument{{Kind: ExecutionArgumentString, String: tc.row}, {Kind: ExecutionArgumentLong, Long: tc.n}}
		for _, mode := range []ExecutionCheckMode{ExecutionCheckBasic, ExecutionCheckRuntime} {
			got, err := ExecuteFunction(t.Context(), issue69Input(tc.text), "Balance", args, 1000, mode)
			if tc.overflow != 0 {
				span := issue69Failure(t, got, err, vm.ErrorClassGuestRuntime, ExecutionOverflow)
				issue68RequireExecutionSite(t, span, tc.text, tc.overflow, tc.overflow+1)
			} else if err != nil || got.Value != (ExecutionValue{Type: "Long", Long: tc.want}) || got.Instructions == 0 {
				t.Fatalf("mode %d n=%d: %+v %v, want %d\n%s", mode, tc.n, got, err, tc.want, tc.text)
			}
		}
	}
}

func TestLongLocalResultFramesAndProfiles(t *testing.T) {
	// This exact source was previously an excluded local destination.
	// A successful local store leaves the untouched result at its initial value.
	const moved = issue69Header + "Dim a As Long\na = Tally + 1\nEnd Function\n"
	issue69Long(t, moved, "", 0)
	for _, r := range issue69Checks(t, moved) {
		if !r.ir.coverage.complete() || len(r.ValueAssignments) != 1 || len(r.ir.procedures[0].longLocals) != 1 {
			t.Fatalf("missing local read: %+v", r)
		}
	}
	const frames = "Option Explicit\nPublic Function Tally(ByVal row As String, ByVal seed As Long) As Long\n" +
		"Tally = 10\nTally = Bump(seed) + Tally\nTally = Bump(seed) + Tally\nTally = Tally + seed\nEnd Function\n" +
		"Private Function Bump(ByVal n As Long) As Long\nDim held As Long\nn = n + 1\nheld = Bump + n\nBump = held\nEnd Function\n"
	issue69Long(t, frames, "x", 21, 3)
	issue69Long(t, frames, "", 9, -1)
	read := strings.Replace(profileSumTo, "SumTo = total", "total = SumTo + total\nSumTo = total", 1)
	for _, inspect := range []func(*Project) (StaticProfileInspection, error){CheckStaticProfile, CheckLongFunctionFeaturesProfile} {
		p, err := inspect(profileProject(t, read, true))
		if err != nil || p.Verdict() != "indeterminate" || len(p.Gaps) != 1 ||
			p.Gaps[0].Code != "compile.profile.closed-name-resolution" || !p.Result.ir.coverage.complete() {
			t.Fatalf("profile: %+v %v", p, err)
		}
		if l, r := LongFunctionExecutionSupport(p); l != "not_assessed" || r != "not_assessed" {
			t.Fatalf("support: %s %s", l, r)
		}
	}
}

func TestLongLocalResultBoundaries(t *testing.T) {
	const stmt = "delta = Balance + 1"
	const tail = "\nEnd Function\n"
	for _, body := range []string{
		"delta = (Balance)", "delta = -Balance + 1", "delta = Balance + -1",
		"delta = Balance + Len(row)", "delta = Balance + Results.x", "delta = Balance + row",
		"delta = Balance + Balance(row, n)", "delta = Balance + 32768",
		"Dim items(0 To 1) As Long\ndelta = Balance + items(0)",
		"n = Balance + 1", "If n > 0 Then\n" + stmt + "\nEnd If",
		"Dim i As Long\nFor i = 1 To n\n" + stmt + "\nNext i",
		"Do While n > 0\n" + stmt + "\nLoop",
		"Dim mark As String\nSelect Case mark\nCase \"A\"\n" + stmt + "\nCase Else\ndelta = 1\nEnd Select",
		"Const x = 1\n" + stmt,
	} {
		for _, r := range issue69Checks(t, issue5Dim+body+tail) {
			if r.ir.coverage.complete() || len(r.ir.procedures) != 1 || len(r.ir.procedures[0].longLocals) != 0 {
				t.Fatalf("unexpected coverage for %s: %+v", body, r)
			}
			for _, a := range r.ValueAssignments {
				if checkedLongResult(a.expression, r.ir.symbols[r.ir.procedures[0].id].name) {
					t.Fatalf("result read in %s", body)
				}
			}
		}
	}
	for _, text := range []string{
		issue5Header + stmt + "\nDim delta As Long" + tail,
		issue5Header + "Dim delta(0 To 1) As Long\n" + stmt + tail,
		issue5Header + "Dim delta(0 To 1) As Long\ndelta(0) = Balance + 1" + tail,
		strings.Replace(issue5Header, "Public", "Private delta As Long\nPublic", 1) + stmt + tail,
		strings.Replace(issue5Dim, "ByVal n", "ByRef n", 1) + "delta = Balance + n" + tail,
		strings.Replace(issue5Dim, "Long) As Long", "Long) As Double", 1) + stmt + tail,
	} {
		for _, r := range issue69Checks(t, text) {
			if r.ir.coverage.complete() || len(r.ValueAssignments) != 0 {
				t.Fatalf("unexpected assignment: %+v\n%s", r, text)
			}
		}
	}
}

func TestLongLocalResultSavedExclusions(t *testing.T) {
	for _, tc := range []struct {
		text       string
		start, end int
	}{
		{issue5Header + "Balance = 19\nn = 10 - Balance\nBalance = n\nEnd Function\n", 99, 115},
		{issue5Header + "Dim delta(1) As Long\nBalance = 19\ndelta = 10 - Balance\nEnd Function\n", 86, 106},
		{issue5Dim + "Balance = 19\ndelta = 10 - Balance\nDim DELTA(1) As Long" + issue5End, 104, 116},
	} {
		args := []ExecutionArgument{{Kind: ExecutionArgumentString, String: "R"}, {Kind: ExecutionArgumentLong, Long: 7}}
		for _, mode := range []ExecutionCheckMode{ExecutionCheckBasic, ExecutionCheckRuntime} {
			got, err := ExecuteFunction(t.Context(), issue69Input(tc.text), "Balance", args, 100, mode)
			site := issue69Failure(t, got, err, vm.ErrorClassUnsupported, ExecutionUnsupported)
			issue68RequireExecutionSite(t, site, tc.text, tc.start, tc.end)
		}
	}
}

func TestLongLocalResultLoweringIdentity(t *testing.T) {
	text := issue5Fixture(t)
	for _, r := range issue69Checks(t, text) {
		m := r.ir
		if !m.coverage.complete() || len(r.Calls) != 0 || len(m.procedures) != 1 || len(m.procedures[0].operations) != 3 {
			t.Fatalf("coverage: %+v", r)
		}
		proc := m.procedures[0]
		op := proc.operations[1]
		a := op.assignment
		if a == nil || a.target.id.role != boundLocalRole || a.target.array != nil || a.value.binary == nil ||
			a.conversion != (letConversion{"Long", "Long"}) || m.symbols[a.target.id].owner != proc.id {
			t.Fatalf("destination: %+v", a)
		}
		b := a.value.binary
		parameter := proc.parameters[1]
		if parameter.role != boundParameterRole || parameter == proc.result || parameter == a.target.id ||
			proc.result == a.target.id || m.symbols[parameter].owner != proc.id ||
			m.symbols[parameter].passingMode != syntax.ByVal || proc.operations[0].assignment.value.declaration != parameter {
			t.Fatal("result, local and ByVal parameter identities must remain distinct")
		}
		if b.right.declaration != proc.result || proc.result.role != boundResultRole || m.symbols[proc.result].owner != proc.id ||
			b.leftConversion != (letConversion{"Integer", "Long"}) || b.rightConversion != (letConversion{"Long", "Long"}) {
			t.Fatalf("operands: %+v", b)
		}
		assertFunctionSite(t, proc.result.declaration, m.source, "Balance", 32)
		assertFunctionSite(t, a.target.id.declaration, m.source, "delta", 90)
		assertFunctionSite(t, op.span, m.source, "delta = 10 - Balance", 116)
		assertFunctionSite(t, a.value.site.Span, m.source, "10 - Balance", 124)
		assertFunctionSite(t, b.operator.Span, m.source, "-", 127)
		assertFunctionSite(t, b.right.site.Span, m.source, "Balance", 129)
		code, _, slots, err := prepareLongFunction(m, "Balance")
		dst, hasDst := slots[a.target.id]
		result, hasResult := slots[proc.result]
		if err != nil || !hasDst || !hasResult || dst == result || len(code) != 3 || code[1].Op != vm.AssignLong ||
			code[1].Location != dst || code[1].Span != op.span || code[1].ValueSpan != a.value.site.Span ||
			code[0].Location != result || code[2].Location != result || len(code[2].Value) != 1 ||
			code[2].Value[0].Op != vm.LoadLong || code[2].Value[0].Location != dst {
			t.Fatalf("locations: %+v %+v %v", slots, code, err)
		}
		v := code[1].Value
		if len(v) != 5 || v[0].Op != vm.PushInteger || v[0].Integer != 10 || v[0].Span != b.left.site.Span ||
			v[1].Op != vm.Convert || v[1].From != "Integer" || v[1].To != "Long" || v[1].Span != b.operator.Span ||
			v[2].Op != vm.LoadLong || v[2].Location != result || v[2].Span != b.right.site.Span ||
			v[3].Op != vm.Convert || v[3].From != "Long" || v[3].To != "Long" || v[3].Span != b.operator.Span ||
			v[4].Op != vm.Subtract || v[4].Type != "Long" || v[4].Span != b.operator.Span {
			t.Fatalf("program: %+v", v)
		}
	}
}

func TestLongLocalArithmeticBindsUsedFormalWithUnusedByRef(t *testing.T) {
	text := strings.Replace(issue5Dim, "ByVal row As String", "ByRef unused As Long", 1) +
		"Balance = 19\ndelta = Balance + n" + issue5End
	for _, r := range issue69Checks(t, text) {
		if r.ir == nil || len(r.ir.procedures) != 1 {
			t.Fatalf("missing function for local arithmetic: %v %v", r.Gaps, r.Violations)
		}
		proc := r.ir.procedures[0]
		if len(proc.longLocals) != 1 || len(proc.operations) != 3 || len(proc.parameters) != 2 {
			t.Fatalf("missing checked local arithmetic: %+v", proc)
		}
		a := proc.operations[1].assignment
		if a == nil || a.value.binary == nil || a.value.binary.left.declaration != proc.result ||
			a.value.binary.right.declaration != proc.parameters[1] {
			t.Fatalf("expected the result and the second formal: %+v", a)
		}
	}
}

package compile

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/testfixture"
	"github.com/harumiWeb/vba-go/internal/vm"
)

const (
	issue70Entry     = "CharacterCodeAt"
	issue70Call      = "CharacterCode(row, position)"
	issue70Intrinsic = "Len(Mid$(row, position, 1))"
	issue70Budget    = 100000
)

func issue70Fixture(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("testdata/issue70-private-string-long.bas")
	if err != nil {
		t.Fatal(err)
	}
	const want = "9fb1cd510611d595865be59dbd83b1f849c9e8e293d1cad29b68bd1fd300f481"
	if got := fmt.Sprintf("%x", sha256.Sum256(data)); got != want {
		t.Fatalf("fixture SHA-256 = %s, want %s", got, want)
	}
	return string(data)
}

func issue70Input(text string) Input {
	return Input{ProjectName: "Issue70", ModuleName: "TextModule", Text: text, AttributesKnownEmpty: true}
}

func issue70Run(ctx context.Context, text, entry, row string, position int32, budget uint64) (ExecutionResult, error) {
	return ExecuteStringLongLongFunction(ctx, issue70Input(text), entry, row, position, budget)
}

func issue70Long(t *testing.T, text, entry, row string, position, want int32) ExecutionResult {
	t.Helper()
	got, err := issue70Run(t.Context(), text, entry, row, position, issue70Budget)
	if err != nil || got.Value != (ExecutionValue{Type: "Long", Long: want}) || got.Instructions == 0 || got.Instructions > issue70Budget {
		t.Fatalf("%s(%q, %d) = %+v, %v, want Long %d within budget", entry, row, position, got, err, want)
	}
	return got
}

func issue70Failure(t *testing.T, got ExecutionResult, err error, class vm.ErrorClass, code ExecutionErrorCode, number int) *ExecutionError {
	t.Helper()
	var failure *ExecutionError
	if got != (ExecutionResult{}) || !errors.As(err, &failure) || failure.Class() != class || failure.Code != code {
		t.Fatalf("execution = %+v, %v, want zero result and %s/%s", got, err, class, code)
	}
	if n, has := failure.Number(); n != number || has != (number != 0) {
		t.Fatalf("error number = %d (%t), want %d (%t)", n, has, number, number != 0)
	}
	return failure
}

func issue70Site(t *testing.T, span source.Span, text, spelling string, start int) {
	t.Helper()
	from, to := span.Bounds()
	if start < 0 || start+len(spelling) > len(text) || !span.HasLocation() || span.Source().Text() != text ||
		from != start || to != start+len(spelling) || text[from:to] != spelling {
		t.Fatalf("span = %v [%d,%d), want original %q at byte %d", span, from, to, spelling, start)
	}
}

func issue70R2(t *testing.T, fixture, init string, inline bool) string {
	t.Helper()
	statement := issue70Entry + " = " + issue70Call
	rhs := "CharacterCode(s, n)"
	if inline {
		rhs = "Len(Mid$(s, n, 1))"
		fixture, _, _ = strings.Cut(fixture, "Private Function ")
	}
	return testfixture.ReplaceOnce(t, fixture, statement,
		"Dim s As String\nDim n As Long\n"+init+"\nn = position\n"+issue70Entry+" = "+rhs)
}

func TestIssue70PrivateMixedBindingAndLowering(t *testing.T) {
	fixture := issue70Fixture(t)
	const literalCall = "CharacterCode(\"日本\"\"B\", 32767)"
	for _, tc := range []struct {
		name, text, call string
		types            [2]string
		actuals          [2]string
		declarations     [2]string
		role             boundRole
	}{
		{"parameters", fixture, issue70Call, [2]string{"String", "Long"}, [2]string{"row", "position"},
			[2]string{"ByVal row As String", "ByVal position As Long"}, boundParameterRole},
		{"locals", issue70R2(t, fixture, "s = row & \"\"", false), "CharacterCode(s, n)", [2]string{"String", "Long"}, [2]string{"s", "n"},
			[2]string{"Dim s As String", "Dim n As Long"}, boundLocalRole},
		{"literals-crlf", strings.ReplaceAll(testfixture.ReplaceOnce(t, fixture, issue70Call, literalCall), "\n", "\r\n"), literalCall,
			[2]string{"String", "Integer"}, [2]string{"\"日本\"\"B\"", "32767"}, [2]string{}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, mode := range []struct {
				name string
				fn   func(Input) (Result, error)
			}{{"static", Check}, {"runtime", checkRuntime}} {
				t.Run(mode.name, func(t *testing.T) {
					r, err := mode.fn(issue70Input(tc.text))
					if err != nil || r.ir == nil || !r.ir.coverage.complete() || len(r.ir.procedures) != 2 {
						t.Fatalf("incomplete module: %+v, %v", r, err)
					}
					m := r.ir
					callStart := strings.Index(tc.text, tc.call)
					if callStart < 0 {
						t.Fatal("fixture call missing")
					}
					callSite, err := m.source.Span(callStart, callStart+len(tc.call))
					if err != nil {
						t.Fatal(err)
					}
					module, err := parseSource(m.source)
					if err != nil || len(module.Recovery) != 0 || len(module.Items) != 3 {
						t.Fatalf("unexpected parsed module: %+v, %v", module, err)
					}
					rawCaller, rawHelper := module.Items[1], module.Items[2]
					formalTypes := [2]string{"String", "Long"}
					headerStart := strings.Index(tc.text, "Private Function CharacterCode(")
					targetStart := headerStart + len("Private Function ")
					if rawHelper.Kind != syntax.Function || !rawHelper.Private || len(rawHelper.Parameters) != 2 ||
						rawHelper.Name.Text != "CharacterCode" || rawHelper.Type.Text != "Long" {
						t.Fatalf("unexpected normalized helper: %+v", rawHelper)
					}
					issue70Site(t, rawHelper.Name.Span, tc.text, "CharacterCode", targetStart)
					issue70Site(t, rawHelper.Type.Span, tc.text, "Long", headerStart+strings.Index(tc.text[headerStart:], ") As Long")+len(") As "))
					var rawCall *syntax.Item
					for _, stmt := range rawCaller.Body {
						if stmt.Expression != nil && stmt.Expression.Span == callSite {
							rawCall = stmt.Expression
						}
					}
					if rawCall == nil || rawCall.Kind != syntax.SimpleValueCall || !rawCall.ArgumentsKnown || len(rawCall.Arguments) != 2 {
						t.Fatalf("unexpected normalized call: %+v", rawCall)
					}
					index := slices.IndexFunc(r.Calls, func(c Call) bool { return c.Span == callSite })
					if index < 0 {
						t.Fatalf("missing checked call at %v: %+v", callSite, r.Calls)
					}
					fact := r.Calls[index]
					if fact.Declaration != rawHelper.Name || fact.ReturnType != rawHelper.Type || fact.ProcedureKind != syntax.Function ||
						fact.Qualifier != (syntax.Atom{}) || !fact.ArgumentsChecked || !fact.argumentsAssociated ||
						len(fact.Arguments) != 2 || len(fact.associations) != 2 {
						t.Fatalf("incorrect checked call: %+v", fact)
					}
					caller, helper := &m.procedures[0], &m.procedures[1]
					targetID := boundID{rawHelper.Name.Span, boundProcedureRole}
					resultID := boundID{rawHelper.Name.Span, boundResultRole}
					callerResultID := boundID{rawCaller.Name.Span, boundResultRole}
					if helper.id != targetID || helper.result != resultID || m.symbols[resultID].owner != targetID ||
						m.symbols[resultID].typ != rawHelper.Type || !m.symbols[targetID].private || len(helper.parameters) != 2 {
						t.Fatalf("incorrect helper declarations: %+v", helper)
					}
					var call *boundCall
					for _, op := range caller.operations {
						if op.assignment != nil && op.assignment.target.id == callerResultID && op.assignment.value.call != nil {
							call = op.assignment.value.call
						}
					}
					if call == nil || call.fact.Span != callSite || call.target != targetID || call.result != resultID || len(call.arguments) != 2 {
						t.Fatalf("incorrect bound call: %+v", call)
					}

					programs, entry, err := prepareCallableModule(m, issue70Entry)
					if err != nil {
						t.Fatal(err)
					}
					var lowered vm.Instruction
					for _, stmt := range programs[entry].Code {
						for _, op := range stmt.Value {
							if op.Op == vm.CallFunction && op.Span == callSite {
								lowered = op
							}
						}
					}
					callee, exists := programs[lowered.CallTarget]
					if lowered.Span != callSite || lowered.CallTarget == entry || !exists || len(callee.Parameters) != 2 ||
						len(lowered.Arguments) != 2 || !slices.Equal(lowered.ArgumentParameters, []uint32{0, 1}) {
						t.Fatalf("incorrect lowered call: %+v", lowered)
					}
					s, n := callee.Parameters[0], callee.Parameters[1]
					if callee.IsSub || !slices.Equal(callee.ByRef, []bool{false, false}) ||
						s == n || s == callee.Result || n == callee.Result ||
						callee.Slots[s].Kind != vm.ValueKindString || callee.Slots[n].Kind != vm.ValueKindLong ||
						callee.Slots[callee.Result].Kind != vm.ValueKindLong {
						t.Fatalf("wrong ByVal frame: %+v", callee)
					}
					locations, err := procedureLocations(m, caller)
					if err != nil {
						t.Fatal(err)
					}
					stringOp, longOp := vm.LoadString, vm.LoadLong
					if tc.role == 0 {
						stringOp, longOp = vm.PushString, vm.PushInteger
					}
					actualStart := callStart + len("CharacterCode(")
					for i, a := range fact.Arguments {
						formal := rawHelper.Parameters[i]
						formalName := [2]string{"row", "position"}[i]
						formalStart := headerStart + strings.Index(tc.text[headerStart:], "ByVal "+formalName+" As ") + len("ByVal ")
						issue70Site(t, formal.Name.Span, tc.text, formalName, formalStart)
						issue70Site(t, formal.Passing.Span, tc.text, "ByVal", formalStart-len("ByVal "))
						issue70Site(t, formal.Type.Span, tc.text, formalTypes[i], formalStart+len(formalName+" As "))
						issue70Site(t, a.Expression.Span, tc.text, tc.actuals[i], actualStart)
						actualStart += len(tc.actuals[i]) + len(", ")
						if a.Expression.Span.Source() != m.source || formal.Name.Span.Source() != m.source ||
							a.Expression.Text != tc.actuals[i] || a.SourceType != tc.types[i] || a.Parameter != formal.Name ||
							formal.PassingMode != syntax.ByVal || fact.associations[i].parameter.Name != formal.Name ||
							fact.associations[i].actual.Value != rawCall.Arguments[i].Value {
							t.Fatalf("incorrect argument %d association: %+v", i, a)
						}
						b := call.arguments[i]
						formalID := boundID{formal.Name.Span, boundParameterRole}
						if b.parameter.id != formalID || helper.parameters[i] != formalID || m.symbols[formalID].owner != targetID ||
							b.parameter.site != formal.Name || b.parameter.typ != formalTypes[i] || b.formalIndex != uint32(i) ||
							b.passingMode != syntax.ByVal || b.value.site != a.Expression || b.value.typ != tc.types[i] {
							t.Fatalf("incorrect bound argument %d: %+v", i, b)
						}
						program := lowered.Arguments[i]
						wantOp := stringOp
						if i == 1 {
							wantOp = longOp
						}
						if len(program) == 0 || program[0].Op != wantOp || program[0].Span != a.Expression.Span {
							t.Fatalf("incorrect argument %d instructions: %+v", i, program)
						}
						if tc.role == 0 {
							if a.Declaration != (syntax.Atom{}) || b.value.declaration != (boundID{}) {
								t.Fatalf("literal argument has declaration: %+v / %+v", a, b)
							}
						} else {
							declStart := strings.Index(tc.text, tc.declarations[i]) + strings.Index(tc.declarations[i], tc.actuals[i])
							issue70Site(t, a.Declaration.Span, tc.text, tc.actuals[i], declStart)
							actualID := boundID{a.Declaration.Span, tc.role}
							symbol, known := m.symbols[actualID]
							slot, hasSlot := locations[actualID]
							if a.Declaration.Span.Source() != m.source || b.value.declaration != actualID || !known ||
								symbol.owner != caller.id || symbol.name != a.Declaration || symbol.typ.Text != tc.types[i] ||
								!hasSlot || program[0].Location != slot {
								t.Fatalf("incorrect actual declaration or slot at argument %d: %+v / %+v", i, b, program)
							}
						}
						if i == 1 && (len(program) != 2 || program[1].Op != vm.Convert || program[1].From != tc.types[i] ||
							program[1].To != "Long" || program[1].Span != a.Expression.Span) {
							t.Fatalf("incorrect Long conversion: %+v", program)
						}
					}
				})
			}
		})
	}
}

func TestIssue70PrivateMixedCharacterCode(t *testing.T) {
	fixture := issue70Fixture(t)
	inline, _, _ := strings.Cut(testfixture.ReplaceOnce(t, fixture, issue70Call, issue70Intrinsic), "Private Function ")
	for _, tc := range []struct {
		name, row string
		position  int32
		want      int32
	}{
		{"ascii-middle", "A,B", 2, 1},
		{"ascii-first", "A", 1, 1},
		{"empty", "", 1, 0},
		{"tab", "\t", 1, 1},
		{"nbsp", "\u00a0", 1, 1},
		{"bmp-before-supplementary", "日本😀", 2, 1},
		{"past-end", "A", 2, 0},
		{"maximum-long", "A", 2147483647, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			issue70Long(t, fixture, issue70Entry, tc.row, tc.position, tc.want)
		})
	}
	t.Run("engine-utf16-split", func(t *testing.T) {
		for _, position := range []int32{3, 4} {
			want := issue70Long(t, inline, issue70Entry, "日本😀", position, 1)
			issue70Long(t, fixture, issue70Entry, "日本😀", position, want.Value.Long)
		}
	})
	t.Run("engine-nonpositive-Mid", func(t *testing.T) {
		const mid = "Mid$(row, position, 1)"
		for _, position := range []int32{0, -2147483648} {
			for _, text := range []string{inline, fixture} {
				got, err := issue70Run(t.Context(), text, issue70Entry, "A", position, issue70Budget)
				failure := issue70Failure(t, got, err, vm.ErrorClassUnsupported, ExecutionUnsupported, 0)
				issue70Site(t, failure.Span, text, mid, strings.Index(text, mid))
			}
		}
	})
}

func TestIssue70PrivateMixedLiteralValues(t *testing.T) {
	fixture := issue70Fixture(t)
	for _, tc := range []struct {
		name, call, body string
		want             int32
	}{
		{"string-only", "CharacterCode(\"A,B\", position)", issue70Intrinsic, 1},
		{"integer-only-zero", "CharacterCode(row, 0)", "position", 0},
		{"both-upper-bound", "CharacterCode(\"日\"\"A\", 32767)", "Len(row) + position", 32770},
		{"empty-string", "CharacterCode(\"\", position)", issue70Intrinsic, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := testfixture.ReplaceOnce(t, fixture, issue70Call, tc.call)
			if tc.body != issue70Intrinsic {
				text = testfixture.ReplaceOnce(t, text, issue70Intrinsic, tc.body)
			}
			row := ""
			if tc.name == "empty-string" {
				row = "AB"
			}
			issue70Long(t, text, issue70Entry, row, 2, tc.want)
		})
	}
}

func TestIssue70PrivateMixedR2LocalInitialization(t *testing.T) {
	fixture := issue70Fixture(t)
	for _, variant := range []struct {
		name   string
		inline bool
	}{{"inline", true}, {"helper", false}} {
		t.Run(variant.name, func(t *testing.T) {
			old := issue70R2(t, fixture, "s = row", variant.inline)
			got, err := issue70Run(t.Context(), old, issue70Entry, "A,B", 2, issue70Budget)
			// The original direct, preceding-local copy is now the Public
			// String-copy route; the mixed helper profile is unchanged.
			if err != nil || got.Value.Type != "Long" || got.Value.Long != 1 {
				t.Fatalf("Public formal copy initialization = %+v, %v; want Long 1", got, err)
			}
			r, err := checkRuntime(issue70Input(old))
			if err != nil {
				t.Fatal(err)
			}
			start := strings.Index(old, "s = row")
			found := false
			for site := range r.ir.original.publicCopies {
				lo, hi := site.Bounds()
				if lo == start && hi == start+len("s = row") {
					found = true
				}
			}
			if !found {
				t.Fatal("original copy site lacks independent witness")
			}

			updated := issue70R2(t, fixture, "s = row & \"\"", variant.inline)
			issue70Long(t, updated, issue70Entry, "A,B", 2, 1)
			issue70Long(t, updated, issue70Entry, "A", 1, 1)
		})
	}
}

const (
	issue70Main = "Option Explicit\nPublic Function Main(ByVal s As String, ByVal n As Long) As Long\n"
	issue70H    = "Private Function H(ByVal t As String, ByVal k As Long) As Long\n"
)

func TestIssue70PrivateMixedR1Destinations(t *testing.T) {
	const array = "Dim a(0 To 1) As Long\n"
	const identity = "Private Function IdentityLong(ByVal k As Long) As Long\nIdentityLong = k\nEnd Function\n"
	for _, tc := range []struct {
		name, suffix string
		want         int32
	}{{"direct", "", 2}, {"arithmetic", " + 1", 3}} {
		t.Run(tc.name, func(t *testing.T) {
			const call = "H(s, n)"
			stmt := "a = " + call + tc.suffix
			text := issue70Main + array + stmt + "\nMain = 1\nEnd Function\n" + issue70H + "H = k\nEnd Function\n"
			for _, check := range []func(Input) (Result, error){Check, checkRuntime} {
				r, err := check(issue70Input(text))
				if err != nil || r.ir == nil || len(r.Violations) != 0 {
					t.Fatalf("expected R1 coverage gap: %+v, %v", r, err)
				}
				issue70ResolvedEdge(t, r, call, "H", true)
				start := strings.Index(text, stmt)
				site, err := r.ir.source.Span(start, start+len(stmt))
				if err != nil {
					t.Fatal(err)
				}
				if !slices.Contains(r.ir.coverage.holes, site) || !slices.ContainsFunc(r.Gaps, func(g diagnostic.Diagnostic) bool {
					from, to := g.Span.Bounds()
					return g.Span.Source() == r.ir.source && from >= start && to <= start+len(stmt)
				}) {
					t.Fatalf("missing R1 gap or statement hole: gaps=%+v holes=%+v", r.Gaps, r.ir.coverage.holes)
				}
				if slices.ContainsFunc(r.ValueAssignments, func(a ValueAssignment) bool { return a.Span == site }) ||
					slices.ContainsFunc(r.ir.procedures[0].operations, func(op boundOperation) bool { return op.span == site && op.assignment != nil }) {
					t.Fatal("unindexed array acquired a checked assignment")
				}
			}
			got, err := issue70Run(t.Context(), text, "Main", "A", 2, issue70Budget)
			failure := issue70Failure(t, got, err, vm.ErrorClassUnsupported, ExecutionUnsupported, 0)
			issue70Site(t, failure.Span, text, stmt, strings.Index(text, stmt))

			indexed := issue70Main + array + "a(0) = IdentityLong(n)" + tc.suffix + "\nMain = a(0)\nEnd Function\n" + identity
			issue70Long(t, indexed, "Main", "A", 2, tc.want)

			mixed := issue70Main + array + "a(0) = " + call + tc.suffix + "\nMain = a(0)\nEnd Function\n" + issue70H + "H = k\nEnd Function\n"
			issue70Long(t, mixed, "Main", "A", 2, tc.want)

			scalar := issue70Main + "Dim answer As Long\nanswer = " + call + tc.suffix + "\nMain = answer\nEnd Function\n" + issue70H + "H = k\nEnd Function\n"
			issue70Long(t, scalar, "Main", "A", 2, tc.want)
		})
	}
}

const issue70ByVal = issue70Main +
	"Dim answer As Long\nanswer = H(s, n)\nMain = answer * 100 + Len(s) * 10 + n\nEnd Function\n" +
	issue70H + "t = t & \"Z\"\nk = k + 1\nH = Len(t) * 10 + k\nEnd Function\n"

func TestIssue70PrivateMixedByValAndFrames(t *testing.T) {
	// Either alias changes the caller term independently of the callee result.
	issue70Long(t, issue70ByVal, "Main", "AB", 4, 3524)
	issue70Long(t, issue70ByVal, "Main", "", 0, 1100)
	literal := testfixture.ReplaceOnce(t, issue70ByVal, "t = t & \"Z\"", "t = \"XYZ\"")
	issue70Long(t, literal, "Main", "AB", 4, 3524)

	const repeated = issue70Main +
		"Dim first As Long\nfirst = H(s, n)\nMain = first * 10 + H(s, 0)\nEnd Function\n" +
		issue70H + "If k > 0 Then\nH = k + Len(t)\nEnd If\nEnd Function\n"
	// The second invocation leaves its result untouched, so it contributes Long 0.
	issue70Long(t, repeated, "Main", "A", 2, 30)

	const reentry = issue70Main + "Main = H(s, n)\nEnd Function\n" + issue70H +
		"Dim saved As Long\nsaved = k\nIf k > 1 Then\nk = k - 1\nH = H(t, k) + saved\nElse\nH = Len(t)\nEnd If\nEnd Function\n"
	issue70Long(t, reentry, "Main", "A", 3, 6)
}

func issue70Chain(last int) string {
	var body strings.Builder
	body.WriteString(issue70Main + "Main = F0(s, n)\nEnd Function\n")
	for i := 0; i <= last; i++ {
		fmt.Fprintf(&body, "Private Function F%d(ByVal t As String, ByVal k As Long) As Long\n", i)
		if i == last {
			fmt.Fprintf(&body, "F%d = Len(t) + k\n", i)
		} else {
			fmt.Fprintf(&body, "F%d = F%d(t, k) + 1\n", i, i+1)
		}
		body.WriteString("End Function\n")
	}
	return body.String()
}

type issue70CancelAtCheck struct {
	context.Context
	cancel    context.CancelFunc
	remaining int
}

func (ctx *issue70CancelAtCheck) Err() error {
	if ctx.remaining > 0 {
		ctx.remaining--
		if ctx.remaining == 0 {
			ctx.cancel()
		}
	}
	return ctx.Context.Err()
}

func TestIssue70PrivateMixedFailuresAndLimits(t *testing.T) {
	const overflow = "k = k + 1"
	got, err := issue70Run(t.Context(), issue70ByVal, "Main", "AB", 2147483647, issue70Budget)
	failure := issue70Failure(t, got, err, vm.ErrorClassGuestRuntime, ExecutionOverflow, 6)
	issue70Site(t, failure.Span, issue70ByVal, "+", strings.Index(issue70ByVal, overflow)+len("k = k "))

	issue70Long(t, issue70Chain(2), "Main", "AB", 3, 7)
	issue70Long(t, issue70Chain(126), "Main", "AB", 3, 131)
	deep := issue70Chain(127)
	got, err = issue70Run(t.Context(), deep, "Main", "AB", 3, issue70Budget)
	failure = issue70Failure(t, got, err, vm.ErrorClassResourceLimit, ExecutionCallDepthLimit, 0)
	const rejected = "F127(t, k)"
	issue70Site(t, failure.Span, deep, rejected, strings.Index(deep, rejected))

	fixture := issue70Fixture(t)
	// Entry clone consumes three ticks; assignment, call, two loads and the
	// Long conversion consume five. Tick ten is inside the helper clone.
	got, err = issue70Run(t.Context(), fixture, issue70Entry, "A,B", 2, 9)
	failure = issue70Failure(t, got, err, vm.ErrorClassResourceLimit, ExecutionBudget, 0)
	issue70Site(t, failure.Span, fixture, issue70Call, 119)

	pre, cancelPre := context.WithCancel(t.Context())
	cancelPre()
	got, err = issue70Run(pre, fixture, issue70Entry, "A,B", 2, issue70Budget)
	failure = issue70Failure(t, got, err, vm.ErrorClassCancellation, ExecutionCancelled, 0)
	if !errors.Is(failure, context.Canceled) || failure.Span.HasLocation() {
		t.Fatalf("pre-cancellation did not preserve its cause and absence of source location: %v", failure)
	}

	// Two API checks precede VM ticks. Cancel on the second helper clone tick
	// without a wall-clock race.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	got, err = issue70Run(&issue70CancelAtCheck{Context: ctx, cancel: cancel, remaining: 12}, fixture, issue70Entry, "A,B", 2, issue70Budget)
	failure = issue70Failure(t, got, err, vm.ErrorClassCancellation, ExecutionCancelled, 0)
	if !errors.Is(failure, context.Canceled) {
		t.Fatalf("execution cancellation lost its cause: %v", failure)
	}
	issue70Site(t, failure.Span, fixture, issue70Call, 119)
}

func issue70RequireUnchecked(t *testing.T, r Result, target string) {
	t.Helper()
	for _, c := range r.Calls {
		if strings.EqualFold(c.Member.Text, target) && (c.ArgumentsChecked || c.argumentsAssociated || len(c.Arguments) != 0 || len(c.associations) != 0) {
			t.Fatalf("out-of-slice edge acquired argument evidence: %+v", c)
		}
	}
}

func issue70GapAt(t *testing.T, r Result, spelling string, code diagnostic.Code) {
	t.Helper()
	text := r.ir.source.Text()
	start := strings.Index(text, spelling)
	site, err := r.ir.source.Span(start, start+len(spelling))
	if err != nil || !slices.ContainsFunc(r.Gaps, func(g diagnostic.Diagnostic) bool {
		return g.Span == site && g.Code == code
	}) {
		t.Fatalf("missing %s at %q: %+v", code, spelling, r.Gaps)
	}
}

func issue70ResolvedEdge(t *testing.T, r Result, spelling, target string, checked bool) Call {
	t.Helper()
	text := r.ir.source.Text()
	start := strings.Index(text, spelling)
	site, err := r.ir.source.Span(start, start+len(spelling))
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(r.Calls, func(c Call) bool { return c.Span == site })
	if i < 0 {
		t.Fatalf("missing resolved call at %q: %+v", spelling, r.Calls)
	}
	c := r.Calls[i]
	issue70Site(t, c.Declaration.Span, text, target, strings.Index(text, "Function "+target+"(")+len("Function "))
	if c.ProcedureKind != syntax.Function || c.Declaration.Span.Source() != r.ir.source || c.Member.Text != target ||
		c.ArgumentsChecked != checked || c.argumentsAssociated != checked {
		t.Fatalf("wrong edge at %q: %+v", spelling, c)
	}
	if checked {
		if len(c.Arguments) != 2 || len(c.associations) != 2 || len(c.parameters) != 2 ||
			c.Arguments[0].Parameter != c.parameters[0].Name || c.Arguments[1].Parameter != c.parameters[1].Name {
			t.Fatalf("incomplete forward edge: %+v", c)
		}
	} else {
		issue70RequireUnchecked(t, r, target)
	}
	return c
}

func TestIssue70PrivateMixedBoundaries(t *testing.T) {
	fixture := issue70Fixture(t)
	const header = "Private Function CharacterCode(ByVal row As String, ByVal position As Long) As Long"
	const statement = "CharacterCodeAt = " + issue70Call
	for _, tc := range []struct {
		name, old, replacement, target string
	}{
		{"public-helper", "Private Function CharacterCode", "Public Function CharacterCode", "CharacterCode"},
		{"reversed-formal-types", header, "Private Function CharacterCode(ByVal position As Long, ByVal row As String) As Long", "CharacterCode"},
		{"byref", header, "Private Function CharacterCode(ByRef row As String, ByVal position As Long) As Long", "CharacterCode"},
		{"implicit-byref", header, "Private Function CharacterCode(ByVal row As String, position As Long) As Long", "CharacterCode"},
		{"optional", header, "Private Function CharacterCode(ByVal row As String, Optional ByVal position As Long = 1) As Long", "CharacterCode"},
		{"paramarray", header, "Private Function CharacterCode(ByVal row As String, ParamArray position() As Variant) As Long", "CharacterCode"},
		{"array-formal", header, "Private Function CharacterCode(ByVal row As String, ByRef position() As Long) As Long", "CharacterCode"},
		{"return-type", header, "Private Function CharacterCode(ByVal row As String, ByVal position As Long) As String", "CharacterCode"},
		{"swapped-actuals", issue70Call, "CharacterCode(position, row)", "CharacterCode"},
		// Pure bare-name suffixes are supported by the finite mixed named path.
		// A named literal still belongs outside that path.
		{"named-literal", issue70Call, "CharacterCode(row, position:=1)", "CharacterCode"},
		{"omission", issue70Call, "CharacterCode(, position)", "CharacterCode"},
		{"grouped", issue70Call, "CharacterCode((row), position)", "CharacterCode"},
		{"computed", issue70Call, "CharacterCode(row, position + 1)", "CharacterCode"},
		{"nested", issue70Call, "CharacterCode(row, Len(row))", "CharacterCode"},
		{"out-of-range", issue70Call, "CharacterCode(row, 32768)", "CharacterCode"},
		{"signed", issue70Call, "CharacterCode(row, -1)", "CharacterCode"},
		{"suffixed", issue70Call, "CharacterCode(row, 1&)", "CharacterCode"},
		{"missing-name", issue70Call, "CharacterCode(absent, position)", "CharacterCode"},
		{"missing-target", issue70Call, "Absent(row, position)", "Absent"},
		{"fixed-array-actual", statement, "Dim a(0 To 1) As Long\nCharacterCodeAt = CharacterCode(row, a)", "CharacterCode"},
		{"indexed-actual", statement, "Dim a(0 To 1) As Long\nCharacterCodeAt = CharacterCode(row, a(0))", "CharacterCode"},
		{"dynamic-array-actual", statement, "Dim a() As String\nCharacterCodeAt = CharacterCode(a, position)", "CharacterCode"},
		{"module-actual", "Public Function CharacterCodeAt", "Private g As Long\nPublic Function CharacterCodeAt", "CharacterCode"},
		{"later-local", statement, "CharacterCodeAt = CharacterCode(row, later)\nDim later As Long", "CharacterCode"},
		{"public-self", issue70Call, "CharacterCodeAt(row, position)", "CharacterCodeAt"},
		{"reverse-to-public", issue70Intrinsic, "CharacterCodeAt(row, position)", "CharacterCodeAt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := testfixture.ReplaceOnce(t, fixture, tc.old, tc.replacement)
			if tc.name == "module-actual" {
				text = testfixture.ReplaceOnce(t, text, issue70Call, "CharacterCode(row, g)")
			}
			if tc.name == "reversed-formal-types" {
				text = testfixture.ReplaceOnce(t, text, issue70Call, "CharacterCode(position, row)")
			}
			for _, check := range []func(Input) (Result, error){Check, checkRuntime} {
				r, err := check(issue70Input(text))
				if err != nil || r.ir == nil || r.ir.coverage.complete() || len(r.Gaps) == 0 || len(r.Violations) != 0 {
					t.Fatalf("expected incomplete coverage without a proved violation: %+v, %v", r, err)
				}
				switch tc.name {
				case "reverse-to-public":
					issue70ResolvedEdge(t, r, issue70Call, "CharacterCode", true)
					issue70ResolvedEdge(t, r, tc.replacement, tc.target, false)
					issue70GapAt(t, r, tc.replacement, entryOnlyCallCode)
				case "public-self":
					issue70ResolvedEdge(t, r, tc.replacement, tc.target, false)
					issue70GapAt(t, r, tc.replacement, entryOnlyCallCode)
				case "public-helper":
					issue70ResolvedEdge(t, r, issue70Call, tc.target, false)
					issue70GapAt(t, r, issue70Call, entryOnlyCallCode)
				default:
					issue70RequireUnchecked(t, r, tc.target)
				}
			}
			got, err := issue70Run(t.Context(), text, issue70Entry, "A", 1, issue70Budget)
			issue70Failure(t, got, err, vm.ErrorClassUnsupported, ExecutionUnsupported, 0)
		})
	}

	t.Run("later-duplicate-long", func(t *testing.T) {
		const call = "CharacterCode(row, n)"
		control := testfixture.ReplaceOnce(t, fixture, statement, "Dim n As Long\nn = position\nCharacterCodeAt = "+call)
		control = testfixture.ReplaceOnce(t, control, issue70Intrinsic, "Len(row) + position")
		duplicate := testfixture.ReplaceOnce(t, control, call, call+"\nDim N As Long")
		args := []ExecutionArgument{{Kind: ExecutionArgumentString, String: "A,B"}, {Kind: ExecutionArgumentLong, Long: 2}}
		for _, tc := range []struct {
			check func(Input) (Result, error)
			mode  ExecutionCheckMode
		}{{Check, ExecutionCheckBasic}, {checkRuntime, ExecutionCheckRuntime}} {
			r, err := tc.check(issue70Input(control))
			if err != nil || r.ir == nil || !r.ir.coverage.complete() {
				t.Fatalf("control: %+v, %v", r, err)
			}
			c := issue70ResolvedEdge(t, r, call, "CharacterCode", true)
			issue70Site(t, c.Arguments[0].Declaration.Span, control, "row", strings.Index(control, "ByVal row")+len("ByVal "))
			issue70Site(t, c.Arguments[1].Declaration.Span, control, "n", strings.Index(control, "Dim n")+len("Dim "))
			want := []boundID{{c.Arguments[0].Declaration.Span, boundParameterRole}, {c.Arguments[1].Declaration.Span, boundLocalRole}}
			ops := r.ir.procedures[0].operations
			if len(ops) != 2 {
				t.Fatalf("expected initialization and call: %+v", ops)
			}
			edges := operationCalls(ops[1])
			if len(edges) != 1 || edges[0].fact.Span != c.Span || len(edges[0].arguments) != 2 ||
				edges[0].arguments[0].value.declaration != want[0] || edges[0].arguments[1].value.declaration != want[1] {
				t.Fatalf("wrong mixed parameter/local mapping: %+v", edges)
			}
			got, err := ExecuteFunction(t.Context(), issue70Input(control), issue70Entry, args, issue70Budget, tc.mode)
			if err != nil || got.Value != (ExecutionValue{Type: "Long", Long: 5}) {
				t.Fatalf("control: %+v, %v", got, err)
			}
			r, err = tc.check(issue70Input(duplicate))
			if err != nil || r.ir == nil || !slices.Equal(codes(r), []diagnostic.Code{"compile.duplicate-local"}) {
				t.Fatalf("missing Long duplicate: %+v, %v", r, err)
			}
			issue70Site(t, r.Violations[0].Span, duplicate, "N", strings.Index(duplicate, "Dim N")+len("Dim "))
			issue70Site(t, r.Violations[0].Previous, duplicate, "n", strings.Index(duplicate, "Dim n")+len("Dim "))
			issue70ResolvedEdge(t, r, call, "CharacterCode", false)
			issue70GapAt(t, r, call, "compile.call-arguments-unverified")
			got, err = ExecuteFunction(t.Context(), issue70Input(duplicate), issue70Entry, args, issue70Budget, tc.mode)
			issue70Failure(t, got, err, vm.ErrorClassInvalidInput, ExecutionInvalidInput, 0)
		}
	})

	t.Run("later-duplicate-array", func(t *testing.T) {
		text := issue70R2(t, fixture, "s = row & \"\"", false)
		const stmt = "CharacterCodeAt = CharacterCode(s, n)"
		text = testfixture.ReplaceOnce(t, text, stmt, stmt+"\nDim S() As String")
		r, err := checkRuntime(issue70Input(text))
		if err != nil || !slices.Equal(codes(r), []diagnostic.Code{"compile.duplicate-local"}) {
			t.Fatalf("lost independently proved duplicate: %+v, %v", r, err)
		}
		issue70Site(t, r.Violations[0].Span, text, "S", strings.Index(text, "Dim S()")+len("Dim "))
		issue70Site(t, r.Violations[0].Previous, text, "s", strings.Index(text, "Dim s As")+len("Dim "))
		issue70RequireUnchecked(t, r, "CharacterCode")
		got, err := issue70Run(t.Context(), text, issue70Entry, "A", 1, issue70Budget)
		issue70Failure(t, got, err, vm.ErrorClassInvalidInput, ExecutionInvalidInput, 0)
	})

	t.Run("known-arity", func(t *testing.T) {
		const call = "CharacterCode(row)"
		text := testfixture.ReplaceOnce(t, fixture, issue70Call, call)
		r, err := checkRuntime(issue70Input(text))
		if err != nil || !slices.Equal(codes(r), []diagnostic.Code{"compile.argument-count"}) {
			t.Fatalf("lost independently proved arity: %+v, %v", r, err)
		}
		issue70Site(t, r.Violations[0].Span, text, call, strings.Index(text, call))
		issue70Site(t, r.Violations[0].Previous, text, "CharacterCode", strings.Index(text, "Private Function CharacterCode")+len("Private Function "))
		issue70RequireUnchecked(t, r, "CharacterCode")
		got, err := issue70Run(t.Context(), text, issue70Entry, "A", 1, issue70Budget)
		issue70Failure(t, got, err, vm.ErrorClassInvalidInput, ExecutionInvalidInput, 0)
	})

	t.Run("recovery", func(t *testing.T) {
		text := testfixture.ReplaceOnce(t, fixture, issue70Call, "CharacterCode(row, position")
		r, err := checkRuntime(issue70Input(text))
		if err != nil || r.ir == nil || r.ir.coverage.complete() {
			t.Fatalf("recovered source gained complete coverage: %+v, %v", r, err)
		}
		recovered, err := parseSource(r.ir.source)
		if err != nil || len(recovered.Recovery) == 0 {
			t.Fatalf("fixture must exercise parser recovery: %+v, %v", recovered, err)
		}
		issue70RequireUnchecked(t, r, "CharacterCode")
	})

	t.Run("private-entry", func(t *testing.T) {
		issue70Long(t, fixture, issue70Entry, "A", 1, 1)
		got, err := issue70Run(t.Context(), fixture, "CharacterCode", "A", 1, issue70Budget)
		issue70Failure(t, got, err, vm.ErrorClassUnsupported, ExecutionUnsupported, 0)
	})
}

func TestIssue70PublicMixedExecutionSites(t *testing.T) {
	const self = "If n > 0 Then\nn = n - 1\nMain = Main(s, n)\nElse\nMain = 7\nEnd If\nEnd Function\n"
	const forward = issue70Main + "If n > 0 Then\nMain = H(s, n)\nElse\nMain = 7\nEnd If\nEnd Function\n" + issue70H
	args := []ExecutionArgument{{Kind: ExecutionArgumentString, String: "A"}, {Kind: ExecutionArgumentLong, Long: 1}}
	for _, tc := range []struct {
		name, text, site string
		start            int
	}{
		{"public-self", issue70Main + self, "Main(s, n)", 112},
		{"reverse-to-public", forward + "k = k - 1\nH = Main(t, k)\nEnd Function\n", "Main(t, k)", 221},
		{"earlier-hole", issue70Main + "Main = missing + 1\n" + self, "Main = missing + 1", 81},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, mode := range []ExecutionCheckMode{ExecutionCheckBasic, ExecutionCheckRuntime} {
				got, err := ExecuteFunction(t.Context(), issue70Input(tc.text), "Main", args, issue70Budget, mode)
				failure := issue70Failure(t, got, err, vm.ErrorClassUnsupported, ExecutionUnsupported, 0)
				issue70Site(t, failure.Span, tc.text, tc.site, tc.start)
			}
		})
	}
	for _, text := range []string{
		issue70Main + "Main = Len(s) + n\nEnd Function\n",
		forward + "H = Len(t) + k\nEnd Function\n",
	} {
		for _, mode := range []ExecutionCheckMode{ExecutionCheckBasic, ExecutionCheckRuntime} {
			got, err := ExecuteFunction(t.Context(), issue70Input(text), "Main", args, issue70Budget, mode)
			if err != nil || got.Value != (ExecutionValue{Type: "Long", Long: 2}) {
				t.Fatalf("mode %v: got %+v, %v, want Long 2 for %q", mode, got, err, text)
			}
		}
	}
}

func TestIssue70PrivateMixedResultRead(t *testing.T) {
	const text = issue70Main + "Main = 10\nMain = Main + H(s, n)\nEnd Function\n" +
		issue70H + "H = H + k\nEnd Function\n"
	issue70Long(t, text, "Main", "AB", 4, 14)
}

func TestIssue70PrivateMixedVisitedEntry(t *testing.T) {
	const back = "CharacterCodeAt(row, position)"
	text := testfixture.ReplaceOnce(t, issue70Fixture(t), issue70Intrinsic, back)
	text = testfixture.ReplaceOnce(t, text, "Public Function ", "Private Function ")
	for _, check := range []func(Input) (Result, error){Check, checkRuntime} {
		r, err := check(issue70Input(text))
		if err != nil || r.ir == nil || !r.ir.coverage.complete() || len(r.ir.procedures) != 2 {
			t.Fatalf("incomplete Private cycle: %+v, %v", r, err)
		}
		issue70ResolvedEdge(t, r, issue70Call, "CharacterCode", true)
		reverse := issue70ResolvedEdge(t, r, back, issue70Entry, true)
		// Simulate a stale edge after the entry has changed visibility.
		// Only prepare this graph. Never execute the unbounded cycle.
		id := r.ir.procedures[0].id
		symbol := r.ir.symbols[id]
		symbol.private = false
		r.ir.symbols[id] = symbol
		_, _, err = prepareCallableModule(r.ir, issue70Entry)
		failure, ok := errors.AsType[*ExecutionError](err)
		if !ok || failure.Code != ExecutionUnsupported || failure.Span != reverse.Span {
			t.Fatalf("visited Public entry accepted or wrong edge rejected: %v", err)
		}
	}
}

func TestIssue70PrivateMixedStaticProfiles(t *testing.T) {
	p := profileProject(t, issue70Fixture(t), true)
	for _, inspect := range []func(*Project) (StaticProfileInspection, error){CheckStaticProfile, CheckLongFunctionFeaturesProfile} {
		result, err := inspect(p)
		if err != nil || result.Verdict() != "indeterminate" || result.Result.ir == nil || !result.Result.ir.coverage.complete() {
			t.Fatalf("unexpected profile or local coverage: %+v, %v", result, err)
		}
		if lowering, runtime := LongFunctionExecutionSupport(result); lowering != "not_assessed" || runtime != "not_assessed" {
			t.Fatalf("unexpected profile support: %s, %s", lowering, runtime)
		}
	}
}

func TestIssue70PrivateMixedQualifiedAndCrossModule(t *testing.T) {
	const qualified = "TextModule." + issue70Call
	text := testfixture.ReplaceOnce(t, issue70Fixture(t), issue70Call, qualified)
	for _, check := range []func(Input) (Result, error){Check, checkRuntime} {
		local, err := check(issue70Input(text))
		if err != nil || local.ir == nil || len(local.Calls) != 0 || len(local.Violations) != 0 {
			t.Fatalf("unexpected single-module resolution: %+v, %v", local, err)
		}
		issue70GapAt(t, local, qualified, "compile.call-project-unverified")
	}
	local := withReferenceNames(t, nil, ModuleInput{"TextModule", text, true})
	r := local.Modules[0].Result
	if len(r.Gaps) == 0 || len(r.Violations) != 0 {
		t.Fatalf("qualified same-module call must remain incomplete: %+v", r)
	}
	c := issue70ResolvedEdge(t, r, qualified, "CharacterCode", false)
	issue70GapAt(t, r, qualified, "compile.call-arguments-unverified")
	issue70Site(t, c.Qualifier.Span, text, "TextModule", strings.Index(text, qualified))

	caller, helper, found := strings.Cut(text, "Private Function ")
	if !found {
		t.Fatal("private declaration missing")
	}
	foreign := withReferenceNames(t, nil, ModuleInput{"Caller", caller, true},
		ModuleInput{"TextModule", "Option Explicit\nPrivate Function " + helper, true})
	r = foreign.Modules[0].Result
	issue70GapAt(t, r, qualified, "compile.call-lookup-unverified")
	if len(r.Calls) != 0 || len(r.Violations) != 0 || !slices.Contains(gapCodes(r), "compile.call-lookup-unverified") {
		t.Fatalf("cross-module call acquired Private resolution: %+v", r)
	}
}

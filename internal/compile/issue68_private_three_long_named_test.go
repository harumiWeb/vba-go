package compile

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/testfixture"
	"github.com/harumiWeb/vba-go/internal/vm"
)

const issue68Reverse = "Encode3(third:=z, second:=y, first:=x)"

func issue68Input(t *testing.T) Input {
	t.Helper()
	data, err := os.ReadFile("testdata/issue68-private-three-long-named.bas")
	if err != nil {
		t.Fatal(err)
	}
	return Input{ProjectName: "Issue68", ModuleName: "NamedCalls", Text: string(data), AttributesKnownEmpty: true}
}

func issue68Execute(t *testing.T, in Input, x, y int32) (ExecutionResult, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	return ExecuteFunction(ctx, in, "Main", []ExecutionArgument{
		{Kind: ExecutionArgumentLong, Long: x}, {Kind: ExecutionArgumentLong, Long: y},
	}, 100000, ExecutionCheckRuntime)
}

func issue68RequireError(t *testing.T, got ExecutionResult, err error, class vm.ErrorClass, code ExecutionErrorCode) *ExecutionError {
	t.Helper()
	failure, ok := errors.AsType[*ExecutionError](err)
	if !ok || got != (ExecutionResult{}) || failure.Class() != class || failure.Code != code {
		t.Fatalf("execution = %+v, %v; want %s/%s with no result", got, err, class, code)
	}
	return failure
}

func issue68RequireLong(t *testing.T, in Input, x, y, want int32) {
	t.Helper()
	got, err := issue68Execute(t, in, x, y)
	if err != nil || got.Value != (ExecutionValue{Type: "Long", Long: want}) || got.Instructions == 0 || got.Instructions > 100000 {
		t.Fatalf("Main(%d, %d) = %+v, %v; want Long %d within budget", x, y, got, err, want)
	}
}

// MS-VBAL 5.3.1.11 maps labels to formal names independently of source order.
func TestIssue68PrivateThreeLongSourceAndFormalOrder(t *testing.T) {
	for _, tc := range []struct {
		name, call string
		formals    []uint32
		product    int
	}{
		{"positional", "Encode3(x, y, z)", []uint32{0, 1, 2}, 269},
		{"reverse", issue68Reverse, []uint32{2, 1, 0}, 291},
		{"mixed", "Encode3(x, third:=z, second:=y)", []uint32{0, 2, 1}, 284},
		{"case", "Encode3(ThIrD:=z, SECOND:=y, FiRsT:=x)", []uint32{2, 1, 0}, 291},
		{"cycle", "Encode3(second:=y, third:=z, first:=x)", []uint32{1, 2, 0}, 291},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := issue68Input(t)
			if tc.name != "reverse" {
				in.Text = testfixture.ReplaceOnce(t, in.Text, issue68Reverse, tc.call)
			}
			for _, check := range []struct {
				name string
				fn   func(Input) (Result, error)
			}{{"static", Check}, {"runtime-check", checkRuntime}} {
				t.Run(check.name, func(t *testing.T) {
					r, err := check.fn(in)
					if err != nil {
						t.Fatal(err)
					}
					issue68CheckAssociation(t, r, tc.call, tc.formals)
				})
			}
			for _, row := range []struct{ x, y, want int32 }{{1, 2, 123}, {2, 1, 213}, {3, -2, 281}} {
				issue68RequireLong(t, in, row.x, row.y, row.want)
			}
			for _, args := range [][2]int32{{21474837, 0}, {-21474837, 1}} {
				got, err := issue68Execute(t, in, args[0], args[1])
				e := issue68RequireError(t, got, err, vm.ErrorClassGuestRuntime, ExecutionOverflow)
				n, numbered := e.Number()
				start, end := e.Span.Bounds()
				if !numbered || n != 6 || !e.Span.HasLocation() || e.Span.Source().Text() != in.Text ||
					start != tc.product || end != tc.product+1 || in.Text[start:end] != "*" {
					t.Fatalf("overflow = %v, number %d (%t), span [%d,%d); want error 6 at helper * byte %d", err, n, numbered, start, end, tc.product)
				}
			}
		})
	}
}

func issue68SpanMatches(span source.Span, snapshot source.Snapshot, start, end int) bool {
	actualStart, actualEnd := span.Bounds()
	return span.HasLocation() && span.Source() == snapshot && actualStart == start && actualEnd == end
}

func issue68CheckAssociation(t *testing.T, r Result, callText string, formals []uint32) {
	t.Helper()
	m := r.ir
	if m == nil || !m.coverage.complete() || len(m.procedures) != 2 || len(r.Calls) != 1 {
		t.Fatalf("incomplete module-local call evidence: gaps=%+v violations=%+v calls=%+v", r.Gaps, r.Violations, r.Calls)
	}
	fact := r.Calls[0]
	text := m.source.Text()
	start := strings.Index(text, callText)
	if start < 0 || !issue68SpanMatches(fact.Span, m.source, start, start+len(callText)) || !fact.ArgumentsChecked ||
		!fact.argumentsAssociated || len(fact.Arguments) != 3 {
		t.Fatalf("wrong call site or unchecked arguments: %+v", fact)
	}
	caller, target := &m.procedures[0], &m.procedures[1]
	var calls []*boundCall
	for _, op := range caller.operations {
		calls = append(calls, operationCalls(op)...)
	}
	if len(calls) != 1 || calls[0].target != target.id || len(calls[0].arguments) != 3 || len(target.parameters) != 3 {
		t.Fatalf("missing checked bound call to helper: %+v", calls)
	}
	locations, err := procedureLocations(m, caller)
	if err != nil {
		t.Fatal(err)
	}
	programs, entry, err := prepareCallableModule(m, "Main")
	if err != nil {
		t.Fatal(err)
	}
	var ins vm.Instruction
	for _, stmt := range programs[entry].Code {
		for _, op := range stmt.Value {
			if op.Op == vm.CallFunction {
				ins = op
			}
		}
	}
	if ins.Span != fact.Span || len(ins.Arguments) != 3 || !slices.Equal(ins.ArgumentParameters, formals) {
		t.Fatalf("lowered call = %+v; want formal vector %v", ins, formals)
	}
	prefix := "Encode3("
	cursor := start + len(prefix)
	actuals := strings.Split(strings.TrimSuffix(strings.TrimPrefix(callText, prefix), ")"), ", ")
	for i, part := range actuals {
		label, value, named := strings.Cut(part, ":=")
		if !named {
			label, value = "", part
		}
		useStart := cursor + len(part) - len(value)
		a, b := fact.Arguments[i], calls[0].arguments[i]
		formal := target.parameters[formals[i]]
		word := value + " As Long"
		declarationStart := strings.Index(text, word)
		if a.Label.Text != label || named && !issue68SpanMatches(a.Label.Span, m.source, cursor, cursor+len(label)) ||
			!named && a.Label.Span.HasLocation() || a.Expression.Text != value ||
			!issue68SpanMatches(a.Expression.Span, m.source, useStart, useStart+len(value)) ||
			a.Declaration.Text != value || !issue68SpanMatches(a.Declaration.Span, m.source, declarationStart, declarationStart+len(value)) ||
			a.Parameter.Span != formal.declaration || a.SourceType != "Long" ||
			b.parameter.id != formal || b.formalIndex != formals[i] || b.passingMode != syntax.ByVal ||
			b.value.site != a.Expression || b.value.declaration.declaration != a.Declaration.Span ||
			m.symbols[b.value.declaration].owner != caller.id {
			t.Fatalf("lost source site or formal association at actual %d: %+v / %+v", i, a, b)
		}
		program := ins.Arguments[i]
		if len(program) != 2 || program[0].Op != vm.LoadLong || program[0].Location != locations[b.value.declaration] ||
			program[0].Span != a.Expression.Span || program[1].Op != vm.Convert || program[1].From != "Long" ||
			program[1].To != "Long" || program[1].Span != a.Expression.Span {
			t.Fatalf("wrong source-ordered bytecode at actual %d: %+v", i, program)
		}
		cursor += len(part) + 2
	}
}

func TestIssue68PrivateThreeLongByValCellsAndRepeatedSource(t *testing.T) {
	in := issue68Input(t)
	in.Text = testfixture.ReplaceOnce(t, in.Text, "    Dim z As Long\n", "    Dim z As Long\n    Dim answer As Long\n")
	in.Text = testfixture.ReplaceOnce(t, in.Text, "    Main = "+issue68Reverse, "    answer = "+issue68Reverse+"\n    Main = answer + x * 100 + y * 10 + z")
	in.Text = testfixture.ReplaceOnce(t, in.Text, "    Encode3 = ", "    first = 7\n    second = 8\n    third = 9\n    Encode3 = ")
	issue68RequireLong(t, in, 1, 2, 912)
	issue68RequireLong(t, in, 3, -2, 1070)

	in = issue68Input(t)
	in.Text = testfixture.ReplaceOnce(t, in.Text, "third:=z", "third:=x")
	issue68RequireLong(t, in, 1, 2, 121)
}

func TestIssue68PrivateThreeLongStaticViolations(t *testing.T) {
	for _, tc := range []struct {
		name, actuals     string
		code              diagnostic.Code
		primary, previous [2]int
	}{
		{"unknown", "first:=x, second:=y, other:=z", "compile.argument-name", [2]int{151, 156}, [2]int{191, 198}},
		{"duplicate", "first:=x, second:=y, FIRST:=z", "compile.argument-duplicate", [2]int{151, 156}, [2]int{130, 135}},
		{"collision", "x, first:=y, third:=z", "compile.argument-duplicate", [2]int{133, 138}, [2]int{130, 131}},
		{"missing", "first:=x, second:=y", "compile.argument-count", [2]int{122, 150}, [2]int{181, 188}},
		{"order", "first:=x, y, third:=z", "compile.argument-order", [2]int{140, 141}, [2]int{122, 152}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := issue68Input(t)
			in.Text = testfixture.ReplaceOnce(t, in.Text, issue68Reverse, "Encode3("+tc.actuals+")")
			invalid := true
			for _, check := range []struct {
				name string
				fn   func(Input) (Result, error)
			}{{"static", Check}, {"runtime-check", checkRuntime}} {
				t.Run(check.name, func(t *testing.T) {
					r, err := check.fn(in)
					if err != nil || r.ir == nil || r.ir.coverage.complete() {
						t.Fatalf("expected incomplete call coverage: %+v, %v", r, err)
					}
					mod, err := parseSource(r.ir.source)
					if err != nil {
						t.Fatal(err)
					}
					if tc.name == "order" && len(mod.Recovery) != 0 {
						if len(r.Violations) != 0 {
							t.Fatalf("recovered input gave a violation: %+v", r.Violations)
						}
						t.Logf("argument order is unverified after parser recovery: %+v", mod.Recovery)
						invalid = false
						return
					}
					if len(mod.Recovery) != 0 || !slices.Equal(codes(r), []diagnostic.Code{tc.code}) ||
						len(r.Calls) != 1 || r.Calls[0].argumentsAssociated || r.Calls[0].ArgumentsChecked || len(r.Calls[0].Arguments) != 0 {
						t.Fatalf("expected one proved %s violation and no mapping: %+v", tc.code, r)
					}
					v := r.Violations[0]
					if !issue68SpanMatches(v.Span, r.ir.source, tc.primary[0], tc.primary[1]) ||
						!issue68SpanMatches(v.Previous, r.ir.source, tc.previous[0], tc.previous[1]) {
						t.Fatalf("wrong original diagnostic sites: %+v", v)
					}
				})
			}
			got, err := issue68Execute(t, in, 1, 2)
			var class vm.ErrorClass = vm.ErrorClassInvalidInput
			code := ExecutionInvalidInput
			if !invalid {
				class, code = vm.ErrorClassUnsupported, ExecutionUnsupported
			}
			e := issue68RequireError(t, got, err, class, code)
			if _, numbered := e.Number(); numbered {
				t.Fatalf("static rejection returned a guest error number: %v", e)
			}
		})
	}
}

func TestIssue68PrivateThreeLongUnsupportedActuals(t *testing.T) {
	for _, tc := range []struct{ name, old, replacement string }{
		{"named Integer", "second:=y", "second:=1"},
		{"prefix Integer", issue68Reverse, "Encode3(1, third:=z, second:=y)"},
		{"group", "second:=y", "second:=(y)"},
		{"expression", "second:=y", "second:=x + y"},
		{"nested call", "second:=y", "second:=Encode3(x, y, z)"},
		{"omitted", issue68Reverse, "Encode3(, second:=y, third:=z)"},
		{"missing value", "second:=y", "second:="},
		{"unresolved and unknown label", "second:=y", "other:=missingValue"},
		{"fixed array", "    Dim z As Long\n    z = x + y\n", "    Dim z(0 To 1) As Long\n"},
		{"dynamic array", "    Dim z As Long\n    z = x + y\n", "    Dim z() As String\n"},
		{"module variable", "Public Function Main(ByVal x As Long, ByVal y As Long) As Long\n    Dim z As Long\n    z = x + y\n", "Private z As Long\nPublic Function Main(ByVal x As Long, ByVal y As Long) As Long\n"},
		{"constant", "    Dim z As Long\n    z = x + y\n", "    Const z As Long = 1\n"},
		{"later local", "    Dim z As Long\n    z = x + y\n    Main = " + issue68Reverse, "    Main = " + issue68Reverse + "\n    Dim z As Long"},
		{"optional parameter", "ByVal y As Long", "Optional ByVal y As Long = 1"},
		{"ByRef parameter", "ByVal y As Long", "ByRef y As Long"},
		{"implicit ByRef parameter", "ByVal y As Long", "y As Long"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := issue68Input(t)
			in.Text = testfixture.ReplaceOnce(t, in.Text, tc.old, tc.replacement)
			r, err := checkRuntime(in)
			if err != nil || r.ir == nil || r.ir.coverage.complete() || len(r.Violations) != 0 {
				t.Fatalf("expected incomplete evidence without violations: %+v, %v", r, err)
			}
			for _, call := range r.Calls {
				if call.ArgumentsChecked || call.argumentsAssociated || len(call.Arguments) != 0 {
					t.Fatalf("unsupported actual gained mapping: %+v", call)
				}
			}
			got, err := issue68Execute(t, in, 1, 2)
			issue68RequireError(t, got, err, vm.ErrorClassUnsupported, ExecutionUnsupported)
		})
	}
}

func TestIssue68PrivateThreeLongLaterDuplicateRetainsIndependentViolation(t *testing.T) {
	in := issue68Input(t)
	in.Text = testfixture.ReplaceOnce(t, in.Text, issue68Reverse+"\nEnd Function", issue68Reverse+"\n    Dim Z As Long\nEnd Function")
	r, err := Check(in)
	if err != nil || !slices.Equal(codes(r), []diagnostic.Code{"compile.duplicate-local"}) || len(r.Calls) != 1 ||
		r.Calls[0].ArgumentsChecked || r.Calls[0].argumentsAssociated || len(r.Calls[0].Arguments) != 0 {
		t.Fatalf("ambiguous actual lost gap or independent duplicate evidence: %+v, %v", r, err)
	}
	got, err := issue68Execute(t, in, 1, 2)
	issue68RequireError(t, got, err, vm.ErrorClassInvalidInput, ExecutionInvalidInput)
}

func TestIssue68PrivateThreeLongQualifiedAndPublicEdges(t *testing.T) {
	in := issue68Input(t)
	qualified := "NamedCalls." + issue68Reverse
	text := testfixture.ReplaceOnce(t, in.Text, issue68Reverse, qualified)
	project := withReferenceNames(t, nil, ModuleInput{in.ModuleName, text, true})
	result := project.Modules[0].Result
	if len(result.Violations) != 0 || len(result.Calls) != 1 || result.Calls[0].ArgumentsChecked ||
		result.Calls[0].argumentsAssociated || !slices.Contains(gapCodes(result), "compile.call-arguments-unverified") {
		t.Fatalf("qualified same-module call must stay incomplete: %+v", result)
	}
	caller, helper, ok := strings.Cut(text, "Private Function ")
	if !ok {
		t.Fatal("fixture does not contain Private helper")
	}
	foreign := withReferenceNames(t, nil, ModuleInput{"Caller", caller, true},
		ModuleInput{in.ModuleName, "Option Explicit\nPrivate Function " + helper, true})
	result = foreign.Modules[0].Result
	if len(result.Calls) != 0 || len(result.Violations) != 0 || !slices.Contains(gapCodes(result), "compile.call-lookup-unverified") {
		t.Fatalf("qualified cross-module Private call gained resolution: %+v", result)
	}
	in.Text = testfixture.ReplaceOnce(t, in.Text, "Private Function Encode3", "Public Function Encode3")
	in.Text = testfixture.ReplaceOnce(t, in.Text, "third:=z", "unknown:=z")
	result, err := checkRuntime(in)
	if err != nil || len(result.Violations) != 0 || len(result.Calls) != 1 || result.Calls[0].argumentsAssociated ||
		result.Calls[0].ArgumentsChecked || !slices.Contains(gapCodes(result), "compile.entry-only-function-call") {
		t.Fatalf("Public entry-only edge must stop before argument validation: %+v, %v", result, err)
	}
	got, err := issue68Execute(t, in, 1, 2)
	issue68RequireError(t, got, err, vm.ErrorClassUnsupported, ExecutionUnsupported)
}

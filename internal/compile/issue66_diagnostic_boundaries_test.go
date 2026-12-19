package compile

import (
	"errors"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
)

// These diagnostic boundaries follow the independent M1 probes at d5bf6441.
// They describe the supported compiler subset, not Microsoft VBA diagnostics.
func issue66DiagnosticInput(text string) Input {
	return Input{ProjectName: "IndependentReview", ModuleName: "Checks", Text: text, AttributesKnownEmpty: true}
}

func requireIssue66Diagnostic(t *testing.T, r Result, code diagnostic.Code, text string, at int, token string) {
	t.Helper()
	found := false
	for _, gap := range r.Gaps {
		if gap.Code != code {
			continue
		}
		start, end := gap.Span.Bounds()
		if gap.Kind != diagnostic.Incomplete || !gap.Span.HasLocation() || gap.Span.Source().Text() != text ||
			start != at || end != at+len(token) || text[start:end] != token {
			t.Fatalf("%s at [%d,%d), want incomplete at %q [%d,%d)", code, start, end, token, at, at+len(token))
		}
		found = true
	}
	if !found {
		t.Fatalf("missing %s at %q: %+v", code, token, r.Gaps)
	}
}

func TestIssue66PreservesFixedLongIndexDiagnostic(t *testing.T) {
	const valid = "Option Explicit\nPublic Function Probe() As Long\nDim values(0 To 2) As Long\nDim idx As Long\nidx = 1\nLet values(idx) = 7\nProbe = values(idx)\nEnd Function\n"
	got, err := ExecuteFunction(t.Context(), issue66DiagnosticInput(valid), "Probe", nil, 1000, ExecutionCheckRuntime)
	if err != nil || got.Value.Type != "Long" || got.Value.Long != 7 {
		t.Fatalf("integer index control = %+v, %v; want Long 7", got, err)
	}
	for _, tc := range []struct{ name, statements string }{
		{"read", "Probe = values(idx)\n"},
		{"write", "Let values(idx) = 7\nProbe = 1\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := "Option Explicit\nPublic Function Probe() As Long\nDim values(0 To 2) As Long\nDim idx As String\nidx = \"1\"\n" + tc.statements + "End Function\n"
			input := issue66DiagnosticInput(text)
			r, err := Check(input)
			if err != nil || r.ir == nil || r.ir.coverage.complete() || len(r.Violations) != 0 {
				t.Fatalf("String index must leave incomplete coverage: %+v, %v", r, err)
			}
			_, err = ExecuteFunction(t.Context(), input, "Probe", nil, 1000, ExecutionCheckRuntime)
			var execution *ExecutionError
			if !errors.As(err, &execution) || execution.Code != ExecutionUnsupported {
				t.Errorf("String index execution = %v; want unsupported", err)
			}
			want := strings.Index(text, "values(idx)") + len("values(")
			requireIssue66Diagnostic(t, r, "compile.array-index-unverified", text, want, "idx")
		})
	}
}

func TestIssue66PreservesArithmeticDiagnosticRanges(t *testing.T) {
	for _, rhs := range []string{"operand + 1", "operand & 1"} {
		t.Run(rhs, func(t *testing.T) {
			text := "Option Explicit\n' 日本語\nPublic Function Probe() As Long\nDim operand As String\nProbe = " + rhs + "\nEnd Function\n"
			r, err := Check(issue66DiagnosticInput(text))
			if err != nil || r.ir == nil || r.ir.coverage.complete() || len(r.Violations) != 0 {
				t.Fatalf("mixed operand check: gaps=%+v violations=%+v err=%v", r.Gaps, r.Violations, err)
			}
			requireIssue66Diagnostic(t, r, "compile.arithmetic-unverified", text, strings.Index(text, rhs), rhs)
		})
	}
}

func TestIssue66StringHelperArgumentDiagnosticContexts(t *testing.T) {
	const helper = "Private Function IsBlank(ByVal token As String) As Boolean\nIsBlank = (token = \"\")\nEnd Function\n"
	for _, tc := range []struct {
		name, body string
		want       ExecutionErrorCode
	}{
		{"plain assignment", "Probe = IsBlank(n)\n", ExecutionUnsupported},
		{"direct If control", "If IsBlank(n) Then\nProbe = 1\nEnd If\n", ExecutionInvalidInput},
		{"logical If", "If True Or Not (IsBlank(n)) Then\nProbe = 1\nEnd If\n", ExecutionInvalidInput},
		{"logical local", "Dim flag As Boolean\nflag = Not IsBlank(n)\nProbe = 1\n", ExecutionInvalidInput},
		{"arithmetic operand", "Probe = IsBlank(n) + 1\n", ExecutionUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := "Option Explicit\nPublic Function Probe(ByVal n As Long) As Long\n" + tc.body + "End Function\n" + helper
			input := issue66DiagnosticInput(text)
			r, err := Check(input)
			if err != nil || r.ir == nil || r.ir.coverage.complete() || len(r.Calls) != 1 {
				t.Fatalf("expected one resolved call and incomplete coverage: %+v, %v", r, err)
			}
			if tc.want == ExecutionUnsupported {
				if len(r.Violations) != 0 || r.Calls[0].argumentsAssociated || r.Calls[0].ArgumentsChecked {
					t.Errorf("unexpected argument checks outside Boolean context: calls=%+v violations=%+v", r.Calls, r.Violations)
				}
				requireIssue66Diagnostic(t, r, "compile.call-arguments-unverified", text, strings.Index(text, "IsBlank(n)"), "IsBlank(n)")
			} else if len(r.Violations) != 1 || r.Violations[0].Code != "compile.argument-type" {
				t.Errorf("expected one argument type mismatch: %+v", r.Violations)
			} else {
				start, end := r.Violations[0].Span.Bounds()
				want := strings.Index(text, "IsBlank(n)") + len("IsBlank(")
				if r.Violations[0].Span.Source() != r.ir.source || start != want || end != want+1 {
					t.Errorf("wrong argument site [%d,%d), want n at %d", start, end, want)
				}
			}
			_, err = ExecuteLongFunction(t.Context(), input, "Probe", 0, 1000)
			var execution *ExecutionError
			if !errors.As(err, &execution) || execution.Code != tc.want {
				t.Errorf("execution = %v; want %s", err, tc.want)
			}
		})
	}
}

func TestIssue66BooleanHelpersRemainOutsideDoConditions(t *testing.T) {
	for _, tc := range []struct{ keyword, condition string }{
		{"While", "False And (Ready(n))"},
		{"Until", "Not Ready(n)"},
	} {
		t.Run(tc.keyword, func(t *testing.T) {
			text := "Option Explicit\nPublic Function Probe(ByVal n As Long) As Long\nDo " + tc.keyword + " " + tc.condition + "\nExit Do\nLoop\nProbe = 7\nEnd Function\nPrivate Function Ready(ByVal n As Long) As Boolean\nReady = n > 0\nEnd Function\n"
			input := issue66DiagnosticInput(text)
			r, err := Check(input)
			if err != nil || r.ir == nil || r.ir.coverage.complete() || len(r.Gaps) == 0 || len(r.Violations) != 0 {
				t.Errorf("Do condition should remain incomplete: gaps=%+v violations=%+v err=%v", r.Gaps, r.Violations, err)
			}
			_, err = ExecuteLongFunction(t.Context(), input, "Probe", 1, 1000)
			var execution *ExecutionError
			if !errors.As(err, &execution) || execution.Code != ExecutionUnsupported {
				t.Errorf("Do condition execution = %v; want unsupported", err)
			}
		})
	}
}

package compilecli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/compile"
	"github.com/harumiWeb/vba-go/internal/vm"
)

const issue67Header = "Public Function Main(ByVal first As Long, ByVal second As Long, ByVal third As Long) As Long"

func issue67Fixture(t *testing.T) (string, compile.Input) {
	t.Helper()
	path := filepath.Join("..", "compile", "testdata", "issue67-public-three-long.bas")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	const originalLF = "Option Explicit\n" + issue67Header + "\n    Main = first * 100 + second * 10 + third\nEnd Function\n"
	if string(data) != originalLF {
		t.Fatalf("Issue 67 fixture differs from the original LF source: %q", data)
	}
	return path, compile.Input{ProjectName: "Issue67", ModuleName: "Three", Text: string(data), AttributesKnownEmpty: true}
}

func issue67Longs(numbers ...int32) []compile.ExecutionArgument {
	arguments := make([]compile.ExecutionArgument, len(numbers))
	for i, number := range numbers {
		arguments[i] = compile.ExecutionArgument{Kind: compile.ExecutionArgumentLong, Long: number}
	}
	return arguments
}

func issue67Run(path, args string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	status := Run([]string{"run", path, "--entry", "Main", "--args", args}, &stdout, &stderr)
	return status, stdout.String(), stderr.String()
}

func issue67RequireFailure(t *testing.T, got compile.ExecutionResult, err error, want compile.ExecutionErrorCode) *compile.ExecutionError {
	t.Helper()
	execution, ok := errors.AsType[*compile.ExecutionError](err)
	if !ok || execution.Code != want || got != (compile.ExecutionResult{}) {
		t.Fatalf("typed result=%+v err=%v; want %s with no value or instruction count", got, err, want)
	}
	return execution
}

func TestIssue67OriginalPublicThreeLongEntry(t *testing.T) {
	path, input := issue67Fixture(t)
	for _, tc := range []struct {
		name string
		args [3]int32
		want int32
	}{
		{"original", [3]int32{1, 2, 3}, 123},
		{"reverse", [3]int32{3, 2, 1}, 321},
		{"negative", [3]int32{-1, 2, -3}, -83},
		{"minimum", [3]int32{0, 0, -2147483648}, -2147483648},
		{"maximum", [3]int32{0, 0, 2147483647}, 2147483647},
		{"maximum by arithmetic", [3]int32{21474836, 4, 7}, 2147483647},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := compile.ExecuteFunction(t.Context(), input, "Main", issue67Longs(tc.args[:]...), 1000, compile.ExecutionCheckRuntime)
			if err != nil || got.Value != (compile.ExecutionValue{Type: "Long", Long: tc.want}) || got.Instructions == 0 {
				t.Fatalf("typed result=%+v err=%v; want Long %d", got, err, tc.want)
			}
			args := fmt.Sprintf("[%d,%d,%d]", tc.args[0], tc.args[1], tc.args[2])
			status, stdout, stderr := issue67Run(path, args)
			if status != 0 || stdout != fmt.Sprintf("%d\n", tc.want) || stderr != "" {
				t.Fatalf("CLI exit=%d stdout=%q stderr=%q; want Long %d and one LF", status, stdout, stderr, tc.want)
			}
		})
	}
}

func TestIssue67LongOverflowUsesOriginalOperator(t *testing.T) {
	path, input := issue67Fixture(t)
	for _, tc := range []struct {
		name     string
		args     [3]int32
		start    int
		operator byte
	}{
		{"last addition", [3]int32{21474836, 4, 8}, 146, '+'},
		{"positive product", [3]int32{21474837, 0, 0}, 126, '*'},
		{"negative product", [3]int32{-21474837, 0, 0}, 126, '*'},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := compile.ExecuteFunction(t.Context(), input, "Main", issue67Longs(tc.args[:]...), 1000, compile.ExecutionCheckRuntime)
			execution := issue67RequireFailure(t, got, err, compile.ExecutionOverflow)
			number, numbered := execution.Number()
			if execution.Class() != vm.ErrorClassGuestRuntime || !numbered || number != 6 {
				t.Fatalf("overflow class=%q number=%d present=%t; want guest runtime error 6", execution.Class(), number, numbered)
			}
			start, end := execution.Span.Bounds()
			if !execution.Span.HasLocation() || execution.Span.Source().Text() != input.Text || start != tc.start || end != tc.start+1 || input.Text[start] != tc.operator {
				t.Fatalf("overflow span=[%d,%d); want original %q at byte %d", start, end, tc.operator, tc.start)
			}
			args := fmt.Sprintf("[%d,%d,%d]", tc.args[0], tc.args[1], tc.args[2])
			status, stdout, stderr := issue67Run(path, args)
			want := fmt.Sprintf("run.overflow: VBA runtime error 6: Long overflow (%s bytes [%d,%d))\n", path, tc.start, tc.start+1)
			if status != 4 || stdout != "" || stderr != want {
				t.Fatalf("CLI exit=%d stdout=%q stderr=%q; want exit 4, empty stdout and %q", status, stdout, stderr, want)
			}
		})
	}
}

func TestIssue67EntryArgumentBoundaries(t *testing.T) {
	path, input := issue67Fixture(t)
	mixed := issue67Longs(1, 2, 3)
	mixed[1] = compile.ExecutionArgument{Kind: compile.ExecutionArgumentString, String: "2"}
	for _, tc := range []struct {
		name      string
		typed     []compile.ExecutionArgument
		json      string
		want      compile.ExecutionErrorCode
		status    int
		wantError string
	}{
		{"missing third", issue67Longs(1, 2), "[1,2]", compile.ExecutionUnsupported, 3, "run.unsupported:"},
		{"extra fourth", issue67Longs(1, 2, 3, 4), "[1,2,3,4]", compile.ExecutionInvalidInput, 2, "run.argument_error: --args: expected a JSON array"},
		{"numeric text", mixed, "[1,\"2\",3]", compile.ExecutionInvalidInput, 2, "run.argument_error: --args: argument 2 must be a signed 32-bit integer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := compile.ExecuteFunction(t.Context(), input, "Main", tc.typed, 1000, compile.ExecutionCheckRuntime)
			issue67RequireFailure(t, got, err, tc.want)
			status, stdout, stderr := issue67Run(path, tc.json)
			if status != tc.status || stdout != "" || !strings.HasPrefix(stderr, tc.wantError) {
				t.Fatalf("CLI exit=%d stdout=%q stderr=%q; want exit %d, empty stdout and %q", status, stdout, stderr, tc.status, tc.wantError)
			}
		})
	}
	for _, invalid := range []string{"0.5", "2147483648", "-2147483649", "true", "null"} {
		for slot := range 3 {
			values := [3]string{"1", "2", "3"}
			values[slot] = invalid
			args := "[" + strings.Join(values[:], ",") + "]"
			t.Run(args, func(t *testing.T) {
				status, stdout, stderr := issue67Run(path, args)
				want := fmt.Sprintf("run.argument_error: --args: argument %d must be a signed 32-bit integer (VBA Long)\n", slot+1)
				if status != 2 || stdout != "" || stderr != want {
					t.Fatalf("CLI exit=%d stdout=%q stderr=%q; want exit 2, empty stdout and %q", status, stdout, stderr, want)
				}
			})
		}
	}
	got, err := compile.ExecuteFunction(t.Context(), input, "Main", issue67Longs(1, 2, 3), 1000, compile.ExecutionCheckBasic)
	issue67RequireFailure(t, got, err, compile.ExecutionInvalidInput)
}

func TestIssue67RejectsUnsupportedEntrySignatures(t *testing.T) {
	_, input := issue67Fixture(t)
	for _, tc := range []struct{ name, old, replacement string }{
		{"ByRef", "ByVal third As Long", "ByRef third As Long"},
		{"implicit ByRef", "ByVal third As Long", "third As Long"},
		{"Optional", "ByVal third As Long", "Optional ByVal third As Long = 0"},
		{"array", "ByVal third As Long", "ByRef third() As Long"},
		{"ParamArray", "ByVal third As Long", "ParamArray rest() As Variant"},
		{"String parameter", "ByVal third As Long", "ByVal third As String"},
		{"array result", "third As Long) As Long", "third As Long) As Long()"},
		{"Boolean result", "third As Long) As Long", "third As Long) As Boolean"},
		{"four formals", "third As Long)", "third As Long, ByVal fourth As Long)"},
		{"Private entry", "Public Function Main", "Private Function Main"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := input
			// A constant body leaves the signature as the reason for rejection.
			body := "Option Explicit\n" + issue67Header + "\n    Main = 1\nEnd Function\n"
			if tc.name == "Boolean result" {
				body = strings.Replace(body, "Main = 1", "Main = True", 1)
			}
			source.Text = strings.Replace(body, tc.old, tc.replacement, 1)
			if source.Text == body {
				t.Fatal("test signature did not change")
			}
			got, err := compile.ExecuteFunction(t.Context(), source, "Main", issue67Longs(1, 2, 3), 1000, compile.ExecutionCheckRuntime)
			issue67RequireFailure(t, got, err, compile.ExecutionUnsupported)
			path := filepath.Join(t.TempDir(), "signature.bas")
			if err := os.WriteFile(path, []byte(source.Text), 0600); err != nil {
				t.Fatal(err)
			}
			status, stdout, stderr := issue67Run(path, "[1,2,3]")
			if status != 3 || stdout != "" || !strings.HasPrefix(stderr, "run.unsupported:") {
				t.Fatalf("CLI exit=%d stdout=%q stderr=%q; want unsupported and no output", status, stdout, stderr)
			}
		})
	}
}

func TestIssue67ThreeLongCallEdgesKeepTheirOwnEligibility(t *testing.T) {
	_, input := issue67Fixture(t)
	const entry = "Option Explicit\n" + issue67Header + "\n"
	const helperHeader = " Function Encode(ByVal a As Long, ByVal b As Long, ByVal c As Long) As Long\n"
	const helper = helperHeader + "    Encode = a * 100 + b * 10 + c\nEnd Function\n"
	const caller = entry + "    Main = Encode(first, second, third)\nEnd Function\n"
	for _, tc := range []struct {
		name, source, call string
	}{
		{"private helper", caller + "Private" + helper, ""},
		{"public helper", caller + "Public" + helper, "Encode(first, second, third)"},
		{"direct re-entry", entry + "    Main = Main(first, second, third)\nEnd Function\n", "Main(first, second, third)"},
		{"indirect re-entry", caller + "Private" + helperHeader + "    Encode = Main(a, b, c)\nEnd Function\n", "Main(a, b, c)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := input
			source.Text = tc.source
			budget := uint64(1000)
			if tc.call != "" {
				budget = 1 // Rejected edges fail before the VM can exhaust its budget.
			}
			got, err := compile.ExecuteFunction(t.Context(), source, "Main", issue67Longs(1, 2, 3), budget, compile.ExecutionCheckRuntime)
			path := filepath.Join(t.TempDir(), "calls.bas")
			if err := os.WriteFile(path, []byte(source.Text), 0600); err != nil {
				t.Fatal(err)
			}
			status, stdout, stderr := issue67Run(path, "[1,2,3]")
			if tc.call == "" {
				if err != nil || got.Value.Type != "Long" || got.Value.Long != 123 || status != 0 || stdout != "123\n" || stderr != "" {
					t.Fatalf("private positional call: typed=%+v err=%v CLI=%d/%q/%q; want Long 123", got, err, status, stdout, stderr)
				}
				return
			}
			execution := issue67RequireFailure(t, got, err, compile.ExecutionUnsupported)
			wantStart := strings.Index(source.Text, tc.call)
			start, end := execution.Span.Bounds()
			const reason = "three-argument Function calls require a Private Long Function"
			if execution.Err.Error() != reason || !execution.Span.HasLocation() || execution.Span.Source().Text() != source.Text || wantStart < 0 || start != wantStart || end != start+len(tc.call) {
				t.Fatalf("typed call rejection: err=%v span=[%d,%d); want %q at %q", err, start, end, reason, tc.call)
			}
			want := fmt.Sprintf("run.unsupported: %s (%s bytes [%d,%d))\n", reason, path, wantStart, wantStart+len(tc.call))
			if status != 3 || stdout != "" || stderr != want {
				t.Fatalf("CLI exit=%d stdout=%q stderr=%q; want exit 3, empty stdout and %q", status, stdout, stderr, want)
			}
		})
	}
}

func TestIssue67EntryUsesSharedExecutionLimits(t *testing.T) {
	_, input := issue67Fixture(t)
	args := issue67Longs(1, 2, 3)
	got, err := compile.ExecuteFunction(t.Context(), input, "Main", args, 1, compile.ExecutionCheckRuntime)
	issue67RequireFailure(t, got, err, compile.ExecutionBudget)

	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	got, err = compile.ExecuteFunction(cancelled, input, "Main", args, 1000, compile.ExecutionCheckRuntime)
	issue67RequireFailure(t, got, err, compile.ExecutionCancelled)

	const depthCall = "Recur(a, b, c)"
	input.Text = "Option Explicit\n" + issue67Header + "\n    Main = Recur(first, second, third)\nEnd Function\n" +
		"Private Function Recur(ByVal a As Long, ByVal b As Long, ByVal c As Long) As Long\n    Recur = " + depthCall + "\nEnd Function\n"
	depthError := strings.Index(input.Text, depthCall)
	got, err = compile.ExecuteFunction(t.Context(), input, "Main", args, 100000, compile.ExecutionCheckRuntime)
	execution := issue67RequireFailure(t, got, err, compile.ExecutionCallDepthLimit)
	start, end := execution.Span.Bounds()
	if !execution.Span.HasLocation() || execution.Span.Source().Text() != input.Text || start != depthError || end != depthError+len(depthCall) {
		t.Fatalf("depth span=[%d,%d); want original %s at byte %d", start, end, depthCall, depthError)
	}
	path := filepath.Join(t.TempDir(), "depth.bas")
	if err := os.WriteFile(path, []byte(input.Text), 0600); err != nil {
		t.Fatal(err)
	}
	status, stdout, stderr := issue67Run(path, "[1,2,3]")
	wantSpan := fmt.Sprintf(" (%s bytes [%d,%d))\n", path, start, end)
	if status != 6 || stdout != "" || !strings.HasPrefix(stderr, "run.call_depth_limit:") || !strings.HasSuffix(stderr, wantSpan) {
		t.Fatalf("CLI exit=%d stdout=%q stderr=%q; want call depth limit at %q", status, stdout, stderr, wantSpan)
	}
}

func TestIssue67StaticCompileRetainsItsProfileBoundary(t *testing.T) {
	path, _ := issue67Fixture(t)
	for _, tc := range []struct {
		scope  string
		schema int
	}{
		{"", 1},
		{compile.SumToStaticScope, 3},
		{compile.LongFunctionFeaturesStaticScope, 3},
	} {
		t.Run(fmt.Sprintf("scope=%q", tc.scope), func(t *testing.T) {
			args := []string{"compile", "--project", "Issue67", "--module", "Three=" + path, "--attributes-known-empty", "--json"}
			if tc.scope != "" {
				args = append(args, "--scope", tc.scope)
			}
			var stdout, stderr bytes.Buffer
			status := Run(args, &stdout, &stderr)
			var result envelope
			if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
				t.Fatalf("CLI exit=%d stdout=%q stderr=%q: %v", status, stdout.String(), stderr.String(), err)
			}
			if status != 3 || stderr.Len() != 0 || result.SchemaVersion != tc.schema || result.Processing != "completed" || result.Verdict == nil || *result.Verdict != "indeterminate" {
				t.Fatalf("scope=%q: exit=%d stdout=%q stderr=%q; want completed indeterminate result", tc.scope, status, stdout.String(), stderr.String())
			}
			if tc.scope != "" && (result.ProfileResult == nil || result.ProfileResult.LoweringSupport != "not_assessed" || result.ProfileResult.RuntimeSupport != "not_assessed") {
				t.Fatalf("scope=%q: three inputs gained static profile execution support: %q", tc.scope, stdout.String())
			}
		})
	}
}

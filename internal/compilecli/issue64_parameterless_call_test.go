package compilecli

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/compile"
)

// The Private Long callee boundary is the selected execution slice, not a
// VBA prohibition on calling Public Functions or using recursion.
func TestIssue64PublicParameterlessEntryReentry(t *testing.T) {
	const body = `Option Explicit
Public Function Main() As Long
 Main = Helper()
End Function
Private Function Helper() As Long
 Helper = Main()
End Function
`
	for _, newline := range []string{"\n", "\r\n"} {
		text := strings.ReplaceAll("' 日本語\n"+body, "\n", newline)
		start := strings.LastIndex(text, "Main()")
		end := start + len("Main()")
		path := filepath.Join(t.TempDir(), "reentry.bas")
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		for _, budget := range []uint64{100000, 1} {
			name := fmt.Sprintf("newline=%q/budget=%d", newline, budget)
			t.Run(name+"/typed", func(t *testing.T) {
				input := compile.Input{ProjectName: "Issue64", ModuleName: "Reentry", AttributesKnownEmpty: true, Text: text}
				got, err := compile.ExecuteFunction(t.Context(), input, "Main", nil, budget, compile.ExecutionCheckRuntime)
				executionErr, ok := errors.AsType[*compile.ExecutionError](err)
				if !ok || executionErr.Code != compile.ExecutionUnsupported {
					t.Fatalf("got %+v, %v; want unsupported before execution", got, err)
				}
				if got.Instructions != 0 || got.Value != (compile.ExecutionValue{}) {
					t.Fatalf("execution started: %+v", got)
				}
				spanStart, spanEnd := executionErr.Span.Bounds()
				if spanStart != start || spanEnd != end {
					t.Fatalf("span [%d,%d); want original call [%d,%d)", spanStart, spanEnd, start, end)
				}
			})
			if budget == 1 {
				continue // The normal CLI uses its fixed instruction budget.
			}
			t.Run(name+"/CLI", func(t *testing.T) {
				var stdout, stderr bytes.Buffer
				status := Run([]string{"run", path, "--entry", "Main", "--args", "[]"}, &stdout, &stderr)
				wantSpan := fmt.Sprintf(" (%s bytes [%d,%d))\n", path, start, end)
				if status != 3 || stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), "run.unsupported:") || !strings.HasSuffix(stderr.String(), wantSpan) {
					t.Fatalf("CLI exit=%d stdout=%q stderr=%q; want unsupported, empty stdout and %q", status, stdout.String(), stderr.String(), wantSpan)
				}
			})
		}
	}
}

func TestIssue64GraceDaysThroughCLIAndTypedAPI(t *testing.T) {
	const body = `Option Explicit
Public Function Main(ByVal days As Long) As Long
 If days > GraceDays() Then
  Main = 1
 Else
  Main = 0
 End If
End Function
Private Function GraceDays() As Long
 GraceDays = 7
End Function
`
	for _, inline := range []bool{false, true} {
		text := body
		if inline {
			text = strings.Replace(text, "days > GraceDays()", "days > 7", 1)
		}
		path := filepath.Join(t.TempDir(), "grace.bas")
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct{ days, want int32 }{{-1, 0}, {0, 0}, {1, 0}, {7, 0}, {8, 1}, {2147483647, 1}} {
			name := fmt.Sprintf("inline=%t/days=%d", inline, tc.days)
			t.Run(name+"/typed", func(t *testing.T) {
				input := compile.Input{ProjectName: "Issue64", ModuleName: "Grace", AttributesKnownEmpty: true, Text: text}
				got, err := compile.ExecuteFunction(t.Context(), input, "Main", []compile.ExecutionArgument{{Kind: compile.ExecutionArgumentLong, Long: tc.days}}, 1000, compile.ExecutionCheckRuntime)
				if err != nil || got.Value.Type != "Long" || got.Value.Long != tc.want {
					t.Fatalf("got %+v, %v; want Long %d", got, err, tc.want)
				}
			})
			t.Run(name+"/CLI", func(t *testing.T) {
				var stdout, stderr bytes.Buffer
				status := Run([]string{"run", path, "--entry", "Main", "--args", fmt.Sprintf("[%d]", tc.days)}, &stdout, &stderr)
				if status != 0 || stdout.String() != fmt.Sprintf("%d\n", tc.want) || stderr.Len() != 0 {
					t.Fatalf("CLI exit=%d stdout=%q stderr=%q; want Long %d", status, stdout.String(), stderr.String(), tc.want)
				}
			})
		}
	}
}

func TestIssue64PrivateParameterlessRecursionKeepsDepthLimit(t *testing.T) {
	const text = `Option Explicit
Public Function Main() As Long
 Main = Helper()
End Function
Private Function Helper() As Long
 Helper = Again()
End Function
Private Function Again() As Long
 Again = Helper()
End Function
`
	start := strings.Index(text, "Again()")
	end := start + len("Again()")
	input := compile.Input{ProjectName: "Issue64", ModuleName: "PrivateRecursion", AttributesKnownEmpty: true, Text: text}
	_, err := compile.ExecuteFunction(t.Context(), input, "Main", nil, 100000, compile.ExecutionCheckRuntime)
	executionErr, ok := errors.AsType[*compile.ExecutionError](err)
	if !ok || executionErr.Code != compile.ExecutionCallDepthLimit {
		t.Fatalf("private recursion = %v; want call_depth_limit", err)
	}
	spanStart, spanEnd := executionErr.Span.Bounds()
	if spanStart != start || spanEnd != end {
		t.Fatalf("private recursion span [%d,%d); want [%d,%d)", spanStart, spanEnd, start, end)
	}
	path := filepath.Join(t.TempDir(), "private-recursion.bas")
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	status := Run([]string{"run", path, "--entry", "Main", "--args", "[]"}, &stdout, &stderr)
	wantSpan := fmt.Sprintf(" (%s bytes [%d,%d))\n", path, start, end)
	if status != 6 || stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), "run.call_depth_limit:") || !strings.HasSuffix(stderr.String(), wantSpan) {
		t.Fatalf("private recursion CLI exit=%d stdout=%q stderr=%q; want call_depth_limit at %q", status, stdout.String(), stderr.String(), wantSpan)
	}
}

package compile

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

// Expectations are specified in MS-VBAL 3.0 §§2.3, 5.3.1, 5.3.1.1,
// 5.3.1.4–5, 5.3.1.11, 5.4.3.8, and the existing Trim$ contract.
// These tests are internal evidence, not Microsoft VBA observations.
func issue65Source(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("testdata/issue65-private-string-result.bas")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func issue65Input(text string) Input {
	return Input{ProjectName: "Issue65", ModuleName: "Fields", Text: text, AttributesKnownEmpty: true}
}

func TestIssue65StringResultValues(t *testing.T) {
	text := issue65Source(t)
	for _, tc := range []struct{ input, want string }{
		{"", ""}, {"   ", ""}, {"  TYO 42  ", "TYO 42"},
		{" \tA\t ", "\tA\t"}, {" \u00a0A\u00a0 ", "\u00a0A\u00a0"},
		{" 日本語😀 ", "日本語😀"}, {" \"x\"\\\n ", "\"x\"\\\n"},
	} {
		for _, entry := range []string{"Main", "Inline", "Nested", "Named"} {
			for repeat := 0; repeat < 2; repeat++ {
				got, err := ExecuteFunction(t.Context(), issue65Input(text), entry, []ExecutionArgument{{Kind: ExecutionArgumentString, String: tc.input}}, 100000, ExecutionCheckRuntime)
				if err != nil || got.Value.Type != "String" || got.Value.String != tc.want {
					t.Fatalf("%s(%q) = %+v, %v; want %q", entry, tc.input, got, err, tc.want)
				}
			}
		}
	}
	for _, tc := range []struct{ entry, want string }{{"KeepCaller", "changed| original "}, {"DefaultResult", ""}, {"Repeated", "A|B"}} {
		got, err := ExecuteStringRuntimeFunction(t.Context(), issue65Input(text), tc.entry, " original ", 100000)
		if err != nil || got.Value.Type != "String" || got.Value.String != tc.want {
			t.Fatalf("%s = %+v, %v; want %q", tc.entry, got, err, tc.want)
		}
	}
}

func TestIssue65BindingAndLowering(t *testing.T) {
	text := issue65Source(t)
	checked, err := checkRuntime(issue65Input(text))
	if err != nil || checked.ir == nil || !checked.ir.coverage.complete() {
		t.Fatalf("incomplete: gaps=%+v violations=%+v, %v", checked.Gaps, checked.Violations, err)
	}
	call := checked.ir.procedures[0].operations[0].assignment.value.call
	if call == nil || !checked.ir.symbols[call.target].private || call.fact.ReturnType.Text != "String" || !call.fact.ArgumentsChecked {
		t.Fatalf("call = %+v", call)
	}
	a := call.arguments[0]
	formal := checked.ir.symbols[a.parameter.id]
	if formal.passingMode != syntax.ByVal || a.parameter.typ != "String" || a.value.typ != "String" || a.fact.SourceType != "String" || a.parameter.site.Text != "token" {
		t.Fatalf("mapping = %+v", a)
	}
	for _, atom := range []syntax.Atom{a.fact.Expression, a.parameter.site, call.fact.Declaration, call.fact.ReturnType} {
		start, end := atom.Span.Bounds()
		if !atom.Span.HasLocation() || text[start:end] != atom.Text {
			t.Fatalf("lost span: %+v", atom)
		}
	}
	programs, entry, err := prepareCallableModule(checked.ir, "Main")
	if err != nil || countCallFunctionInstructions(programs[entry].Code) != 1 {
		t.Fatalf("lowering: %v", err)
	}
}

func TestIssue65FailuresAndLocations(t *testing.T) {
	text := issue65Source(t)
	fail := func(ctx context.Context, source, entry, arg string, budget uint64, want ExecutionErrorCode, site string) {
		t.Helper()
		_, err := ExecuteStringRuntimeFunction(ctx, issue65Input(source), entry, arg, budget)
		var execution *ExecutionError
		if !errors.As(err, &execution) || execution.Code != want {
			t.Fatalf("%s: %v; want %s", entry, err, want)
		}
		if site != "" {
			start, end := execution.Span.Bounds()
			if !execution.Span.HasLocation() || source[start:end] != site {
				t.Fatalf("error site = [%d,%d); want %q", start, end, site)
			}
		}
	}
	fail(t.Context(), text, "Main", "", 1, ExecutionBudget, "")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	fail(ctx, text, "Main", "", 10000, ExecutionCancelled, "")
	fail(t.Context(), text, "CleanField", "", 10000, ExecutionUnsupported, "")
	guest := strings.Replace(text, "CleanField = Trim$(token)", "Dim fields As Variant\nfields = Split(token, \",\")\nCleanField = Trim$(fields(1))", 1)
	fail(t.Context(), guest, "Main", "A", 100000, ExecutionSubscriptOutOfRange, "fields(1)")
	var chain strings.Builder
	chain.WriteString("Option Explicit\nPublic Function Main(ByVal row As String) As String\nMain = F0(row)\nEnd Function\n")
	for i := 0; i < 130; i++ {
		fmt.Fprintf(&chain, "Private Function F%d(ByVal token As String) As String\nF%d = F%d(token)\nEnd Function\n", i, i, i+1)
	}
	chain.WriteString("Private Function F130(ByVal token As String) As String\nF130 = token\nEnd Function\n")
	fail(t.Context(), chain.String(), "Main", "", 100000, ExecutionCallDepthLimit, "F127(token)")
	for _, tc := range []struct{ old, replacement string }{
		{"Private Function CleanField", "Public Function CleanField"},
		{"ByVal token As String", "ByRef token As String"},
		{"ByVal token As String", "Optional ByVal token As String"},
		{"ByVal token As String", "ByVal token As String, ByVal extra As String"},
		{"Main = CleanField(row)", "Main = Absent(row)"},
		{"Main = CleanField(row)", "Main = CleanField(1)"},
	} {
		fail(t.Context(), strings.Replace(text, tc.old, tc.replacement, 1), "Main", "", 10000, ExecutionUnsupported, "")
	}
}

func TestIssue65IncompatibleTargetsAndPrivacyStayIncomplete(t *testing.T) {
	for _, statement := range []string{
		"Main = CleanField(row)",
		"Dim value As Long\nvalue = CleanField(row)\nMain = value",
	} {
		text := "Option Explicit\nPublic Function Main(ByVal row As String) As Long\n" + statement + "\nEnd Function\nPrivate Function CleanField(ByVal token As String) As String\nCleanField = token\nEnd Function\n"
		checked, err := checkRuntime(issue65Input(text))
		if err != nil || len(checked.Gaps) == 0 || len(checked.Violations) != 0 {
			t.Fatalf("incompatible target: gaps=%+v violations=%+v err=%v", checked.Gaps, checked.Violations, err)
		}
		_, runErr := ExecuteStringRuntimeFunction(t.Context(), issue65Input(text), "Main", "x", 10000)
		var execution *ExecutionError
		if !errors.As(runErr, &execution) || execution.Code != ExecutionUnsupported {
			t.Fatalf("incompatible target executed: %v", runErr)
		}
	}
	project := withReferenceNames(t, nil,
		ModuleInput{"Consumer", "Option Explicit\nPublic Function Main(ByVal row As String) As String\nMain = Provider.CleanField(row)\nEnd Function\n", true},
		ModuleInput{"Provider", "Option Explicit\nPrivate Function CleanField(ByVal token As String) As String\nCleanField = token\nEnd Function\n", true})
	result := project.Modules[0].Result
	if len(result.Calls) != 0 || len(result.Gaps) == 0 {
		t.Fatalf("Private cross-module target exposed: calls=%+v gaps=%+v", result.Calls, result.Gaps)
	}
}

func TestIssue65OriginalHelperAndInlineTypedEntry(t *testing.T) {
	for _, name := range []string{"string-helper", "string-inline"} {
		b, err := os.ReadFile("testdata/issue65-" + name + ".bas")
		if err != nil {
			t.Fatal(err)
		}
		for _, mode := range []ExecutionCheckMode{ExecutionCheckBasic, ExecutionCheckRuntime} {
			got, err := ExecuteFunction(t.Context(), issue65Input(string(b)), "Main", []ExecutionArgument{{Kind: ExecutionArgumentString, String: "  TYO 42  "}}, 100000, mode)
			if err != nil || got.Value.Type != "String" || got.Value.String != "TYO 42" {
				t.Fatalf("%s mode %d: %+v, %v", name, mode, got, err)
			}
			t.Logf("%s mode %d: String %q; instructions=%d", name, mode, got.Value.String, got.Instructions)
		}
	}
}

func TestIssue65LongActualTypeDiagnostic(t *testing.T) {
	text := "Option Explicit\nPublic Function Main(ByVal count As Long) As Long\nDim value As String\nvalue = Echo(count)\nMain = 1\nEnd Function\nPrivate Function Echo(ByVal token As String) As String\nEcho = token\nEnd Function\n"
	checked, err := checkRuntime(issue65Input(text))
	if err != nil || len(checked.Violations) != 1 || checked.Violations[0].Code != "compile.argument-type" {
		t.Fatalf("type check: violations=%+v err=%v", checked.Violations, err)
	}
	start, end := checked.Violations[0].Span.Bounds()
	if text[start:end] != "count" {
		t.Fatalf("type diagnostic lost actual span")
	}
}

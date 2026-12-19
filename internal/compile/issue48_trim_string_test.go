package compile

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestIssue48TrimStringAndSplitFieldTypedAPI(t *testing.T) {
	sourceBytes, err := os.ReadFile("testdata/issue48-trim-string.bas")
	if err != nil {
		t.Fatal(err)
	}
	input := Input{ProjectName: "P", ModuleName: "Issue48", Text: string(sourceBytes), AttributesKnownEmpty: true}
	for _, tc := range []struct {
		name, function, argument, want string
	}{
		{"outer spaces", "TrimField", "  TYO 42  ", "TYO 42"},
		{"unchanged", "TrimField", "TYO 42", "TYO 42"},
		{"empty", "TrimField", "", ""},
		{"spaces only", "TrimField", "   ", ""},
		{"only U+0020 at ends", "TrimField", " \tTYO 42\t ", "\tTYO 42\t"},
		{"present empty Split field", "SecondTrimmedField", "A,,C", ""},
		{"unchanged Split field", "SecondTrimmedField", "A,TYO 42,C", "TYO 42"},
		{"selected Split field", "SecondTrimmedField", "A,  TYO 42  ,C", "TYO 42"},
		{"existing Left$", "ExistingLeft", "abc", "ab"},
		{"existing Right$", "ExistingRight", "abc", "bc"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, runErr := ExecuteStringRuntimeFunction(t.Context(), input, tc.function, tc.argument, 10_000)
			if runErr != nil || got.Value.Type != "String" || got.Value.String != tc.want {
				t.Fatalf("%s(%q) = %+v, %v; want String %q", tc.function, tc.argument, got.Value, runErr, tc.want)
			}
		})
	}
}

func TestIssue48MissingSplitFieldKeepsGuestError9AtIndex(t *testing.T) {
	sourceBytes, err := os.ReadFile("testdata/issue48-trim-string.bas")
	if err != nil {
		t.Fatal(err)
	}
	input := Input{ProjectName: "P", ModuleName: "Issue48", Text: string(sourceBytes), AttributesKnownEmpty: true}
	_, runErr := ExecuteStringRuntimeFunction(t.Context(), input, "MissingTrimmedField", "A", 10_000)
	executionErr, ok := errors.AsType[*ExecutionError](runErr)
	if !ok || executionErr.Code != ExecutionSubscriptOutOfRange {
		t.Fatalf("missing Split field error = %v; want guest Error 9", runErr)
	}
	if number, known := executionErr.Number(); number != 9 || !known {
		t.Fatalf("missing Split field number = (%d, %t); want (9, true)", number, known)
	}
	start, end := executionErr.Span.Bounds()
	if start < 0 || end > len(sourceBytes) || string(sourceBytes[start:end]) != "fields(1)" || !strings.Contains(string(sourceBytes), "Trim$(fields(1))") {
		t.Fatalf("missing Split field span = [%d,%d) %q; want indexed expression fields(1)", start, end, sourceBytes[start:end])
	}
}

func TestIssue48TrimStringPreservesDiagnosticAndResolutionBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name, call, wantCode, wantText string
	}{
		{"wrong type", "Trim$(1)", "compile.intrinsic-argument-type", "1"},
		{"no arguments", "Trim$()", "compile.intrinsic-arguments-unverified", "Trim$()"},
		{"extra argument", "Trim$(payload, payload)", "compile.intrinsic-arguments-unverified", "Trim$(payload, payload)"},
		{"unresolved argument name", "Trim$(missing)", "compile.name-lookup-unverified", "missing"},
		{"known named argument", "Trim$(Expression:=payload)", "compile.intrinsic-named-arguments-unverified", "Expression"},
		{"unknown named argument", "Trim$(bogus:=payload)", "compile.intrinsic-named-arguments-unverified", "bogus"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := "Option Explicit\nPublic Function Probe(ByVal payload As String) As String\nProbe = " + tc.call + "\nEnd Function\n"
			checked, checkErr := Check(Input{ProjectName: "P", ModuleName: "M", Text: source, AttributesKnownEmpty: true})
			if checkErr != nil || checked.ir == nil || checked.ir.coverage.complete() {
				t.Fatalf("unsupported Trim$ shape passed checks: coverage=%+v err=%v", checked.ir, checkErr)
			}
			assignmentStart := strings.Index(source, "Probe = ")
			if assignmentStart < 0 {
				t.Fatal("missing Probe assignment")
			}
			relativeStart := strings.Index(source[assignmentStart:], tc.wantText)
			wantStart := assignmentStart + relativeStart
			found := false
			for _, gap := range checked.Gaps {
				start, end := gap.Span.Bounds()
				if string(gap.Code) == tc.wantCode && gap.Span.HasLocation() && gap.Span.Source().Text() == source && start == wantStart && end == wantStart+len(tc.wantText) {
					found = true
				}
			}
			if relativeStart < 0 || !found {
				t.Fatalf("missing %s at %q: %+v", tc.wantCode, tc.wantText, checked.Gaps)
			}
		})
	}

}

package compile

import (
	"os"
	"strings"
	"testing"
)

func TestIssue63LTrimStringMatchesManualScanThroughTypedAPI(t *testing.T) {
	trimBytes, err := os.ReadFile("testdata/issue63-ltrim-fixed-width.bas")
	if err != nil {
		t.Fatal(err)
	}
	manualBytes, err := os.ReadFile("testdata/issue63-ltrim-manual.bas")
	if err != nil {
		t.Fatal(err)
	}
	trimInput := Input{ProjectName: "P", ModuleName: "Issue63LTrim", Text: string(trimBytes), AttributesKnownEmpty: true}
	manualInput := Input{ProjectName: "P", ModuleName: "Issue63Manual", Text: string(manualBytes), AttributesKnownEmpty: true}
	cases := []struct{ name, argument, want string }{
		{"leading and trailing spaces", "  TEXT  ", "TEXT  "},
		{"internal spaces", "  A B", "A B"},
		{"empty", "", ""},
		{"all spaces", "   ", ""},
		{"unchanged trailing spaces", "X  ", "X  "},
		{"tab and trailing space", "  \tY ", "\tY "},
		{"NBSP and trailing space", "  \u00a0Z ", "\u00a0Z "},
		{"Japanese and supplementary character", "  字幕😀  ", "字幕😀  "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			trimmed, trimErr := ExecuteStringRuntimeFunction(t.Context(), trimInput, "Main", tc.argument, 100_000)
			manual, manualErr := ExecuteStringRuntimeFunction(t.Context(), manualInput, "Main", tc.argument, 100_000)
			if trimErr != nil || trimmed.Value.Type != "String" || trimmed.Value.String != tc.want {
				t.Fatalf("LTrim$(%q) = %+v, %v; want String %q", tc.argument, trimmed.Value, trimErr, tc.want)
			}
			if manualErr != nil || manual.Value.Type != "String" || manual.Value.String != tc.want || manual.Value.String != trimmed.Value.String {
				t.Fatalf("manual scan(%q) = %+v, %v; want String %q matching LTrim$", tc.argument, manual.Value, manualErr, tc.want)
			}
		})
	}

	mixedCaseInput := trimInput
	mixedCaseInput.Text = strings.Replace(string(trimBytes), "LTrim$", "lTrIm$", 1)
	got, runErr := ExecuteStringRuntimeFunction(t.Context(), mixedCaseInput, "Main", "  x  ", 10_000)
	if runErr != nil || got.Value.Type != "String" || got.Value.String != "x  " {
		t.Fatalf("mixed-case lTrIm$ = %+v, %v; want String %q", got.Value, runErr, "x  ")
	}
}

func TestIssue63LTrimStringRejectsUnverifiedCallShapesAtSourceSpans(t *testing.T) {
	for _, tc := range []struct {
		name, expression, wantCode, wantText string
	}{
		{"wrong type", "LTrim$(1)", "compile.intrinsic-argument-type", "1"},
		{"missing argument", "LTrim$()", "compile.intrinsic-arguments-unverified", "LTrim$()"},
		{"extra argument", "LTrim$(payload, payload)", "compile.intrinsic-arguments-unverified", "LTrim$(payload, payload)"},
		{"named argument", "LTrim$(Expression:=payload)", "compile.intrinsic-named-arguments-unverified", "Expression"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := "Option Explicit\nPublic Function Probe(ByVal payload As String) As String\nProbe = " + tc.expression + "\nEnd Function\n"
			checked, checkErr := Check(Input{ProjectName: "P", ModuleName: "M", Text: source, AttributesKnownEmpty: true})
			if checkErr != nil || checked.ir == nil || checked.ir.coverage.complete() {
				t.Fatalf("unsupported LTrim$ shape passed checks: coverage=%+v err=%v", checked.ir, checkErr)
			}
			assignmentStart := strings.Index(source, "Probe = ")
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

	for _, tc := range []struct{ name, expression string }{
		{"local name collision", "Dim LTrim$\nProbe = LTrim$(payload)"},
		{"dollarless form", "LTrim(payload)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := "Option Explicit\nPublic Function Probe(ByVal payload As String) As String\n" + tc.expression + "\nEnd Function\n"
			checked, checkErr := Check(Input{ProjectName: "P", ModuleName: "M", Text: source, AttributesKnownEmpty: true})
			if checkErr != nil || checked.ir == nil || checked.ir.coverage.complete() {
				t.Fatalf("unsupported LTrim$ binding passed checks: coverage=%+v err=%v", checked.ir, checkErr)
			}
		})
	}
}

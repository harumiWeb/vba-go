package compile

import (
	"strings"
	"testing"
)

const profileSumTo = "Option Explicit\nPublic Function SumTo(ByVal n As Long) As Long\nDim i As Long\nDim total As Long\nFor i = 1 To n\ntotal = total + i\nNext i\nSumTo = total\nEnd Function\n"

func profileProject(t *testing.T, text string, attrs bool) *Project {
	t.Helper()
	p, err := NewProject("Demo", []ModuleInput{{Name: "Sample", Text: text, AttributesKnownEmpty: attrs}})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestStaticProfileContract(t *testing.T) {
	for _, tc := range []struct {
		name, text, want string
		attrs            bool
	}{
		{"no-loop-arithmetic", "Option Explicit\nPublic Function DoubleValue(ByVal n As Long) As Long\nDoubleValue = n * 2\nEnd Function\n", "indeterminate", true},
		{"fixed", profileSumTo, "valid", true},
		{"renamed-identifiers", strings.NewReplacer("SumTo = total", "Accumulate = accumulated", "total = total + i", "accumulated = accumulated + loopCounter", "ByVal n As Long", "ByVal upperLimit As Long", "Dim i As Long", "Dim loopCounter As Long", "Dim total As Long", "Dim accumulated As Long", "For i = 1 To n", "For loopCounter = 1 To upperLimit", "Next i", "Next loopCounter", "Function SumTo(", "Function Accumulate(").Replace(profileSumTo), "valid", true},
		{"case-insensitive-long", strings.ReplaceAll(profileSumTo, "As Long", "As lOnG"), "valid", true},
		{"integer-literal-upper-bound", strings.Replace(profileSumTo, "1 To n", "32767 To n", 1), "valid", true},
		{"unknown-name", strings.Replace(profileSumTo, "1 To n", "1 To missingLimit", 1), "indeterminate", true},
		{"out-of-supported-literal-range", strings.Replace(profileSumTo, "1 To n", "32768 To n", 1), "indeterminate", true},
		{"legal-outside-profile", strings.Replace(profileSumTo, "Public Function", "Private Function", 1), "indeterminate", true},
		{"definite-next-mismatch", strings.Replace(profileSumTo, "Next i", "Next total", 1), "invalid", true},
		{"attributes-unknown", profileSumTo, "indeterminate", false},
		{"non-long-local", strings.Replace(profileSumTo, "Dim total As Long", "Dim total As Integer", 1), "indeterminate", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := CheckStaticProfile(profileProject(t, tc.text, tc.attrs))
			if err != nil {
				t.Fatal(err)
			}
			if got := result.Verdict(); got != tc.want {
				t.Fatalf("verdict=%s, want %s; checks=%+v violations=%v gaps=%v", got, tc.want, result.Checks, result.Result.Violations, result.Result.Gaps)
			}
			if tc.want == "valid" && (len(result.Project.Gaps) == 0 || result.Result.ir.execution.state != boundExecutionNotImplemented) {
				t.Fatalf("profile erased project/runtime boundary: project gaps=%v execution=%+v", result.Project.Gaps, result.Result.ir.execution)
			}
		})
	}
	p, err := NewProject("Demo", []ModuleInput{{Name: "Sample", Text: profileSumTo, AttributesKnownEmpty: true}, {Name: "Helper", Text: "Option Explicit\nPublic Sub Work()\nEnd Sub\n", AttributesKnownEmpty: true}})
	if err != nil {
		t.Fatal(err)
	}
	result, err := CheckStaticProfile(p)
	if err != nil || result.Verdict() != "indeterminate" {
		t.Fatalf("multi-module input must remain outside the profile: result=%+v err=%v", result, err)
	}
}

func TestLongFunctionFeaturesProfileContract(t *testing.T) {
	doubleValue := "Option Explicit\nPublic Function DoubleValue(ByVal n As Long) As Long\nDoubleValue = n * 2\nEnd Function\n"
	multipleOperations := "Option Explicit\nPublic Function Calculate(ByVal n As Long) As Long\nDim first As Long\nDim second As Long\nfirst = n * 2\nsecond = first + n\nCalculate = second\nEnd Function\n"
	nestedLoop := strings.Replace(profileSumTo, "Dim total As Long", "Dim total As Long\nDim j As Long", 1)
	nestedLoop = strings.Replace(nestedLoop, "For i = 1 To n\ntotal = total + i\nNext i", "For i = 1 To n\nFor j = i To n\ntotal = total + i\nNext j\nNext i", 1)
	for _, tc := range []struct {
		name, text, want string
		attrs            bool
	}{
		{"single-arithmetic-operation", doubleValue, "valid", true},
		{"renamed-identifiers", strings.NewReplacer("DoubleValue", "Accumulate", "ByVal n", "ByVal upperLimit", "= n", "= upperLimit").Replace(doubleValue), "valid", true},
		{"case-insensitive-long", strings.ReplaceAll(doubleValue, "As Long", "As lOnG"), "valid", true},
		{"multiple-operations", multipleOperations, "valid", true},
		{"zero-operations", "Option Explicit\nPublic Function EmptyBody(ByVal n As Long) As Long\nEnd Function\n", "indeterminate", true},
		{"unknown-name", strings.Replace(doubleValue, "n * 2", "missing * 2", 1), "indeterminate", true},
		{"known-violation", strings.Replace(profileSumTo, "Next i", "Next total", 1), "invalid", true},
		{"attributes-unknown", doubleValue, "indeterminate", false},
		{"legal-outside-profile", strings.Replace(doubleValue, "Public Function", "Private Function", 1), "indeterminate", true},
		{"nested-loop-static-coverage-complete", nestedLoop, "valid", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := CheckLongFunctionFeaturesProfile(profileProject(t, tc.text, tc.attrs))
			if err != nil {
				t.Fatal(err)
			}
			if got := result.Verdict(); got != tc.want {
				t.Fatalf("verdict=%s, want %s; checks=%+v violations=%v gaps=%v", got, tc.want, result.Checks, result.Result.Violations, result.Result.Gaps)
			}
			if tc.want == "valid" && (result.Scope != LongFunctionFeaturesStaticScope || len(result.Project.Gaps) == 0 || result.Result.ir.execution.state != boundExecutionNotImplemented) {
				t.Fatalf("profile scope/project boundary changed: %+v", result)
			}
		})
	}
}

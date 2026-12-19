package compilecli

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/compile"
)

func checkStaticProfileContract(t *testing.T, runBinary func([]string) (int, []byte, string)) {
	t.Helper()
	fixedPath := filepath.Join("..", "..", "conformance", "differential", "inputs", "sum-to-long.bas")
	data, err := os.ReadFile(fixedPath)
	if err != nil {
		t.Fatal(err)
	}
	fixed := string(data)
	invokeNames := func(text, project, module string) (int, envelope, string) {
		path := inputFile(t, text)
		args := []string{"compile", "--json", "--project", project, "--attributes-known-empty", "--module", module + "=" + path, "--scope", compile.SumToStaticScope}
		status, output, stderr := runBinary(args)
		var result envelope
		if err := json.Unmarshal(output, &result); err != nil {
			t.Fatalf("profile JSON: %v: %s", err, output)
		}
		return status, result, stderr
	}
	invoke := func(text string) (int, envelope, string) {
		return invokeNames(text, "Experiment", "Sample")
	}
	t.Run("fixed-source-is-static-valid", func(t *testing.T) {
		status, result, stderr := invoke(fixed)
		hash := sha256.Sum256(data)
		if status != 0 || stderr != "" || result.SchemaVersion != 3 || result.Processing != "completed" || result.ProfileResult == nil || result.ProfileResult.Scope != compile.SumToStaticScope || *result.ProfileResult.Verdict != "valid" || result.ProjectResult == nil || *result.ProjectResult.Verdict != "indeterminate" || result.ProfileResult.LoweringSupport != "supported" || result.ProfileResult.RuntimeSupport != "supported" || result.ProfileResult.MicrosoftObservation != "not_observed" || result.Sources[0].ByteLength != len(data) || result.Sources[0].SHA256 != hex.EncodeToString(hash[:]) {
			t.Fatalf("fixed profile: exit=%d result=%+v stderr=%s", status, result, stderr)
		}
		for _, check := range result.ProfileResult.Checks {
			if !check.Complete {
				t.Fatalf("profile check incomplete: %+v", check)
			}
			for _, location := range check.Locations {
				if location == nil || location.SourceID != result.Sources[0].ID || location.Start < 0 || location.Start > location.End || location.End > len(data) {
					t.Fatalf("profile lost original-source span: %+v", location)
				}
			}
		}
	})
	t.Run("renamed-identifiers", func(t *testing.T) {
		text := strings.NewReplacer("SumTo = total", "Accumulate = accumulated", "total = total + i", "accumulated = accumulated + loopCounter", "ByVal n As Long", "ByVal upperLimit As Long", "Dim i As Long", "Dim loopCounter As Long", "Dim total As Long", "Dim accumulated As Long", "For i = 1 To n", "For loopCounter = 1 To upperLimit", "Next i", "Next loopCounter", "Function SumTo(", "Function Accumulate(").Replace(fixed)
		status, result, stderr := invokeNames(text, "AnotherProject", "OtherModule")
		if status != 0 || stderr != "" || *result.ProfileResult.Verdict != "valid" {
			t.Fatalf("renamed names: %d %+v %s", status, result.ProfileResult, stderr)
		}
	})
	for _, tc := range []struct {
		name, text, verdict string
		status              int
	}{
		{"type-case", strings.ReplaceAll(fixed, "As Long", "As lOnG"), "valid", 0},
		{"integer-literal-upper-bound", strings.Replace(fixed, "1 To n", "32767 To n", 1), "valid", 0},
		{"unknown-name", strings.Replace(fixed, "1 To n", "1 To missingLimit", 1), "indeterminate", 3},
		{"out-of-range-literal", strings.Replace(fixed, "1 To n", "32768 To n", 1), "indeterminate", 3},
		{"legal-outside-profile", strings.Replace(fixed, "Public Function", "Private Function", 1), "indeterminate", 3},
		{"definite-next-mismatch", strings.Replace(fixed, "Next i", "Next total", 1), "invalid", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, result, stderr := invoke(tc.text)
			if status != tc.status || stderr != "" || result.ProfileResult == nil || result.ProfileResult.Verdict == nil || *result.ProfileResult.Verdict != tc.verdict {
				t.Fatalf("%s: exit=%d result=%s stderr=%s", tc.name, status, string(mustJSON(t, result)), stderr)
			}
			if tc.name == "definite-next-mismatch" {
				wantStart := strings.Index(tc.text, "Next total") + len("Next ")
				found := false
				for _, diagnostic := range result.ProfileResult.Diagnostics {
					if diagnostic.InternalCode == "compile.for-next-mismatch" {
						found = diagnostic.Primary != nil && diagnostic.Primary.Start == wantStart && diagnostic.Primary.End == wantStart+len("total")
					}
				}
				if !found {
					t.Fatalf("mismatch diagnostic lost original Next-name location: %+v", result.ProfileResult.Diagnostics)
				}
			}
			wantSupport := "not_assessed"
			if tc.verdict == "valid" {
				wantSupport = "supported"
			}
			if result.ProfileResult.LoweringSupport != wantSupport || result.ProfileResult.RuntimeSupport != wantSupport {
				t.Fatalf("%s: support assessment should be %q, got lowering=%q runtime=%q", tc.name, wantSupport, result.ProfileResult.LoweringSupport, result.ProfileResult.RuntimeSupport)
			}
		})
	}
	t.Run("input-failure-and-existing-schemas", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "missing.bas")
		args := append(arguments(missing), "--scope", compile.SumToStaticScope)
		status, output, stderr := runBinary(args)
		var failed envelope
		if err := json.Unmarshal(output, &failed); err != nil || status != 2 || stderr != "" || failed.SchemaVersion != 3 || failed.Processing != "input_error" || failed.ProfileResult != nil {
			t.Fatalf("profile input failure: %d %s %v %s", status, output, err, stderr)
		}
		path := inputFile(t, fixed)
		status, output, stderr = runBinary(arguments(path))
		ordinary := decode(t, output)
		if status != 3 || stderr != "" || ordinary.SchemaVersion != 1 {
			t.Fatalf("ordinary schema changed: %d %s %s", status, output, stderr)
		}
		status, output, stderr = runBinary(bodyArguments(path))
		body := decodeBody(t, output)
		if status != 3 || stderr != "" || body.SchemaVersion != 2 {
			t.Fatalf("body schema changed: %d %s %s", status, output, stderr)
		}
	})
}

func checkLongFunctionFeaturesProfileContract(t *testing.T, runBinary func([]string) (int, []byte, string)) {
	t.Helper()
	doubleValue := "Option Explicit\nPublic Function DoubleValue(ByVal n As Long) As Long\nDoubleValue = n * 2\nEnd Function\n"
	multiple := "Option Explicit\nPublic Function Calculate(ByVal n As Long) As Long\nDim first As Long\nDim second As Long\nfirst = n * 2\nsecond = first + n\nCalculate = second\nEnd Function\n"
	empty := "Option Explicit\nPublic Function EmptyBody(ByVal n As Long) As Long\nEnd Function\n"
	unsupported := "Option Explicit\nPublic Function Calculate(ByVal n As Long) As Long\nDim i As Long\nDim j As Long\nDim total As Long\nFor i = 1 To n\nFor j = 1 To n\ntotal = total + 1\nNext j\nNext i\nCalculate = total\nEnd Function\n"
	for _, tc := range []struct {
		name, scope, text, verdict, support string
		status                              int
		attributes                          bool
	}{
		{"single-operation", compile.LongFunctionFeaturesStaticScope, doubleValue, "valid", "supported", 0, true},
		{"legacy-v1-stays-pending", compile.SumToStaticScope, doubleValue, "indeterminate", "not_assessed", 3, true},
		{"multiple-operations", compile.LongFunctionFeaturesStaticScope, multiple, "valid", "supported", 0, true},
		{"zero-operations", compile.LongFunctionFeaturesStaticScope, empty, "indeterminate", "not_assessed", 3, true},
		{"unknown-name", compile.LongFunctionFeaturesStaticScope, strings.Replace(doubleValue, "n * 2", "missing * 2", 1), "indeterminate", "not_assessed", 3, true},
		{"known-violation", compile.LongFunctionFeaturesStaticScope, strings.Replace(profileBinarySumTo(t), "Next i", "Next total", 1), "invalid", "not_assessed", 1, true},
		{"attributes-unknown", compile.LongFunctionFeaturesStaticScope, doubleValue, "indeterminate", "not_assessed", 3, false},
		{"legal-outside-profile", compile.LongFunctionFeaturesStaticScope, strings.Replace(doubleValue, "Public Function", "Private Function", 1), "indeterminate", "not_assessed", 3, true},
		{"nested-loop-execution-support", compile.LongFunctionFeaturesStaticScope, unsupported, "valid", "supported", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := inputFile(t, tc.text)
			args := []string{"compile", "--json", "--project", "Demo", "--module", "Sample=" + path, "--scope", tc.scope}
			if tc.attributes {
				args = append(args, "--attributes-known-empty")
			}
			status, output, stderr := runBinary(args)
			var result envelope
			if err := json.Unmarshal(output, &result); err != nil {
				t.Fatalf("profile JSON: %v: %s", err, output)
			}
			wantProjectVerdict := "indeterminate"
			if tc.verdict == "invalid" {
				wantProjectVerdict = "invalid"
			}
			if status != tc.status || stderr != "" || result.SchemaVersion != 3 || result.ProfileResult == nil || result.ProfileResult.Scope != tc.scope || result.ProfileResult.Verdict == nil || *result.ProfileResult.Verdict != tc.verdict || result.ProfileResult.RuntimeSupport != tc.support || result.ProjectResult == nil || *result.ProjectResult.Verdict != wantProjectVerdict {
				t.Fatalf("profile contract: exit=%d result=%s stderr=%s", status, string(mustJSON(t, result)), stderr)
			}
		})
	}
}

func profileBinarySumTo(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "conformance", "differential", "inputs", "sum-to-long.bas"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

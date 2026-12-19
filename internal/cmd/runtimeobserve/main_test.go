package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/compile"
)

func TestExecuteRecordsActualTypedValueAndClassifications(t *testing.T) {
	const echo = "Option Explicit\nPublic Function Echo(ByVal value As Long) As Long\nEcho = value\nEnd Function\n"
	value, _ := json.Marshal(int32(7))
	got := execute(input{Source: echo, Entry: "Echo", Arguments: []typedValue{{Type: "Long", Value: value}}})
	if got.Outcome != "return" || got.Value == nil || got.Value.Type != "Long" || string(got.Value.Value) != "7" {
		t.Fatalf("execute() = %#v", got)
	}

	unsupported := execute(input{Source: echo, Entry: "Echo", Arguments: []typedValue{{Type: "Long", Value: json.RawMessage("true")}}})
	if unsupported.Outcome != "infrastructure_failure" {
		t.Fatalf("direct execute invalid-value guard = %#v", unsupported)
	}

	withEffects := execute(input{Source: echo, Entry: "Echo", Arguments: []typedValue{{Type: "Long", Value: value}},
		Effects: []effect{{Name: "counter", Value: typedValue{Type: "Long", Value: value}}}})
	if withEffects.Outcome != "unsupported" {
		t.Fatalf("declared effects without runtime observation = %#v", withEffects)
	}
}

func TestRunWritesObservedRecordAndRejectsSourceHashMismatch(t *testing.T) {
	const source = "Option Explicit\nPublic Function Echo(ByVal value As Long) As Long\nEcho = value\nEnd Function\n"
	argument, _ := json.Marshal(int32(7))
	sourceHash := sha256.Sum256([]byte(source))
	rec := record{SchemaVersion: 1, Phase: "runtime", CaseID: "adapter-smoke",
		Input: input{Source: source, SourceSHA256: hex.EncodeToString(sourceHash[:]), Entry: "Echo",
			Arguments: []typedValue{{Type: "Long", Value: argument}}, Effects: []effect{}}}
	canonical, err := canonicalInput(rec.Input)
	if err != nil {
		t.Fatal(err)
	}
	inputHash := sha256.Sum256(canonical)
	rec.InputSHA256 = hex.EncodeToString(inputHash[:])
	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "case.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{path}, &stdout, &stderr); code != 0 {
		t.Fatalf("run() = %d, stderr=%s", code, stderr.String())
	}

	var got record
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("decode output: %v", err)
	}
	if got.Capture.Origin != "engine" || got.Observation.Outcome != "return" || got.Observation.Value == nil || got.Observation.Value.Type != "Long" {
		t.Fatalf("runtime record = %#v", got)
	}

	// Reordered JSON keys and alternate Unicode/HTML escapes preserve the parsed input.
	reordered := rec
	reordered.Input.Source = "' 雪😀<>&\n" + source
	sourceHash = sha256.Sum256([]byte(reordered.Input.Source))
	reordered.Input.SourceSHA256 = hex.EncodeToString(sourceHash[:])
	canonical, err = canonicalInput(reordered.Input)
	if err != nil {
		t.Fatal(err)
	}
	inputHash = sha256.Sum256(canonical)
	reordered.InputSHA256 = hex.EncodeToString(inputHash[:])
	orderedBytes, err := json.Marshal(reordered)
	if err != nil {
		t.Fatal(err)
	}
	var orderedObject map[string]any
	if err := json.Unmarshal(orderedBytes, &orderedObject); err != nil {
		t.Fatal(err)
	}
	data, err = json.Marshal(orderedObject)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{path}, &stdout, &stderr); code != 0 {
		t.Fatalf("equivalent JSON run() = %d, stderr=%s", code, stderr.String())
	}
	negativeZero := rec
	negativeZero.Input.Arguments = []typedValue{{Type: "Long", Value: json.RawMessage("-0")}}
	canonical, err = canonicalInput(negativeZero.Input)
	if err != nil {
		t.Fatal(err)
	}
	inputHash = sha256.Sum256(canonical)
	negativeZero.InputSHA256 = hex.EncodeToString(inputHash[:])
	data, err = json.Marshal(negativeZero)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{path}, &stdout, &stderr); code != 0 {
		t.Fatalf("negative zero canonical input run() = %d, stderr=%s", code, stderr.String())
	}
	bad := rec
	bad.Input.SourceSHA256 = "0000000000000000000000000000000000000000000000000000000000000000"
	data, err = json.Marshal(bad)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{path}, &stdout, &stderr); code != 2 || !bytes.Contains(stderr.Bytes(), []byte("source SHA-256 mismatch")) {
		t.Fatalf("hash mismatch run() = %d, stderr=%s", code, stderr.String())
	}
	bad = rec
	bad.InputSHA256 = strings.Repeat("0", 64)
	data, err = json.Marshal(bad)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{path}, &stdout, &stderr); code != 2 || stdout.Len() != 0 || !bytes.Contains(stderr.Bytes(), []byte("input SHA-256 mismatch")) {
		t.Fatalf("input hash mismatch run() = %d, stdout=%s, stderr=%s", code, stdout.String(), stderr.String())
	}
	for _, malformed := range []string{"", "null", `"bad"`, "true"} {
		bad = rec
		bad.InputSHA256 = malformed
		data, err = json.Marshal(bad)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		stdout.Reset()
		stderr.Reset()
		if code := run([]string{path}, &stdout, &stderr); code != 2 || stdout.Len() != 0 {
			t.Fatalf("malformed input hash %q: code=%d stdout=%s stderr=%s", malformed, code, stdout.String(), stderr.String())
		}
	}
	var missingHash map[string]json.RawMessage
	if err := json.Unmarshal(data, &missingHash); err != nil {
		t.Fatal(err)
	}
	delete(missingHash, "input_sha256")
	data, err = json.Marshal(missingHash)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{path}, &stdout, &stderr); code != 2 || stdout.Len() != 0 {
		t.Fatalf("missing input hash run() = %d, stdout=%s, stderr=%s", code, stdout.String(), stderr.String())
	}
	data, err = json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	data = append(bytes.TrimSuffix(data, []byte("}")), []byte(`,"input_sha256":"`+rec.InputSHA256+`"}`)...)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{path}, &stdout, &stderr); code != 2 || stdout.Len() != 0 || !bytes.Contains(stderr.Bytes(), []byte("duplicate JSON key")) {
		t.Fatalf("duplicate input hash run() = %d, stdout=%s, stderr=%s", code, stdout.String(), stderr.String())
	}
	bad = rec
	bad.CaseID = " \t\n"
	data, err = json.Marshal(bad)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{path}, &stdout, &stderr); code != 2 || stdout.Len() != 0 {
		t.Fatalf("blank case id run() = %d, stdout=%s, stderr=%s", code, stdout.String(), stderr.String())
	}
	bad = rec
	bad.Input.Arguments[0].Value = json.RawMessage("true")
	data, err = json.Marshal(bad)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{path}, &stdout, &stderr); code != 2 || stdout.Len() != 0 || !bytes.Contains(stderr.Bytes(), []byte("argument 0 Long must be a signed 32-bit integer")) {
		t.Fatalf("invalid argument run() = %d, stdout=%s, stderr=%s", code, stdout.String(), stderr.String())
	}
	rec.Input.Arguments = []typedValue{{Type: "Long", Value: argument}}
	unsupported := rec
	unsupported.Input.Arguments = append(append([]typedValue(nil), rec.Input.Arguments...), rec.Input.Arguments[0])
	canonical, err = canonicalInput(unsupported.Input)
	if err != nil {
		t.Fatal(err)
	}
	inputHash = sha256.Sum256(canonical)
	unsupported.InputSHA256 = hex.EncodeToString(inputHash[:])
	data, err = json.Marshal(unsupported)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{path}, &stdout, &stderr); code != 0 {
		t.Fatalf("unsupported signature run() = %d, stderr=%s", code, stderr.String())
	}
	var unsupportedRecord record
	if err := json.Unmarshal(stdout.Bytes(), &unsupportedRecord); err != nil {
		t.Fatal(err)
	}
	if unsupportedRecord.Observation.Outcome != "unsupported" {
		t.Fatalf("unsupported signature observation = %#v", unsupportedRecord.Observation)
	}
}

func TestRunObservesParameterlessAndTwoLongFunctions(t *testing.T) {
	tests := []struct {
		name      string
		entry     string
		source    string
		arguments []typedValue
	}{
		{
			name:      "parameterless Long Function",
			entry:     "Answer",
			source:    "Option Explicit\nPublic Function Answer() As Long\nAnswer = 42\nEnd Function\n",
			arguments: []typedValue{},
		},
		{
			name:  "two Long arguments",
			entry: "Sum2",
			source: "Option Explicit\nPublic Function Sum2(ByVal a As Long, ByVal b As Long) As Long\n" +
				"Sum2 = a + b\nEnd Function\n",
			arguments: []typedValue{
				{Type: "Long", Value: json.RawMessage("20")},
				{Type: "Long", Value: json.RawMessage("22")},
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			sourceHash := sha256.Sum256([]byte(test.source))
			rec := record{SchemaVersion: 1, Phase: "runtime", CaseID: "synthetic-" + test.entry,
				Input: input{Source: test.source, SourceSHA256: hex.EncodeToString(sourceHash[:]), Entry: test.entry,
					Arguments: test.arguments, Effects: []effect{}}}
			canonical, err := canonicalInput(rec.Input)
			if err != nil {
				t.Fatal(err)
			}
			inputHash := sha256.Sum256(canonical)
			rec.InputSHA256 = hex.EncodeToString(inputHash[:])
			data, err := json.Marshal(rec)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "case.json")
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			if code := run([]string{path}, &stdout, &stderr); code != 0 {
				t.Fatalf("run() = %d, stderr=%s", code, stderr.String())
			}
			var got record
			if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
				t.Fatalf("decode output: %v", err)
			}
			if got.SchemaVersion != 1 || got.Capture.Origin != "engine" || got.Capture.Status != "observed" ||
				got.Observation.Outcome != "return" || got.Observation.Value == nil ||
				got.Observation.Value.Type != "Long" || string(got.Observation.Value.Value) != "42" {
				t.Fatalf("runtime record = %#v; want synthetic Long 42", got)
			}
		})
	}
}

func TestCanonicalJSONGoldenVectors(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "conformance", "differential", "runtime-canonical-vectors.json"))
	if err != nil {
		t.Fatal(err)
	}
	var vectors []struct {
		Name      string          `json:"name"`
		Value     json.RawMessage `json:"value"`
		Canonical string          `json:"canonical"`
	}
	if err := json.Unmarshal(data, &vectors); err != nil {
		t.Fatal(err)
	}
	for _, vector := range vectors {
		t.Run(vector.Name, func(t *testing.T) {
			// Decode number tokens without converting them to float64.
			var value any
			decoder := json.NewDecoder(strings.NewReader(string(vector.Value)))
			decoder.UseNumber()
			if err := decoder.Decode(&value); err != nil {
				t.Fatal(err)
			}
			got, err := canonicalJSON(value)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != vector.Canonical {
				t.Fatalf("canonical = %q, want %q", got, vector.Canonical)
			}
			hash := sha256.Sum256(got)
			if hex.EncodeToString(hash[:]) != digestString(vector.Canonical) {
				t.Fatal("canonical digest mismatch")
			}
		})
	}
}

func digestString(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func TestExecuteMapsKnownVBAErrorNumbers(t *testing.T) {
	const overflow = "Option Explicit\nPublic Function AddOne(ByVal value As Long) As Long\nAddOne = value + 1\nEnd Function\n"
	argument, _ := json.Marshal(int32(2147483647))
	got := execute(input{Source: overflow, Entry: "AddOne", Arguments: []typedValue{{Type: "Long", Value: argument}}})
	if got.Outcome != "guest_error" || got.Error == nil || got.Error.Number != 6 {
		t.Fatalf("overflow result = %#v", got)
	}
	const subscript = "Option Explicit\nPublic Function ReadOutside(ByVal unused As Long) As Long\nDim values(0 To 0) As Long\nReadOutside = values(1)\nEnd Function\n"
	got = execute(input{Source: subscript, Entry: "ReadOutside", Arguments: []typedValue{{Type: "Long", Value: json.RawMessage("0")}}})
	if got.Outcome != "guest_error" || got.Error == nil || got.Error.Number != 9 {
		t.Fatalf("subscript result = %#v", got)
	}
	const mid = "Option Explicit\nPublic Function UnsupportedMid(ByVal value As String) As Long\nUnsupportedMid = Len(Mid$(value, 0, 1))\nEnd Function\n"
	got = execute(input{Source: mid, Entry: "UnsupportedMid", Arguments: []typedValue{{Type: "String", Value: json.RawMessage(`"abc"`)}}})
	if got.Outcome != "unsupported" {
		t.Fatalf("unverified Mid$ arguments must remain unsupported: %#v", got)
	}
}

func TestObserveExecutionFailurePreservesExistingOutcomes(t *testing.T) {
	for _, tc := range []struct {
		code    compile.ExecutionErrorCode
		outcome string
		number  int
	}{
		{compile.ExecutionOverflow, "guest_error", 6},
		{compile.ExecutionSubscriptOutOfRange, "guest_error", 9},
		{compile.ExecutionUnsupported, "unsupported", 0},
		{compile.ExecutionBudget, "infrastructure_failure", 0},
		{compile.ExecutionCallDepthLimit, "infrastructure_failure", 0},
		{compile.ExecutionCancelled, "infrastructure_failure", 0},
		{compile.ExecutionEngineFailure, "infrastructure_failure", 0},
		{compile.ExecutionInvalidInput, "infrastructure_failure", 0},
	} {
		got := observeExecutionFailure(&compile.ExecutionError{Code: tc.code, Err: errors.New("detail")})
		if got.Outcome != tc.outcome {
			t.Errorf("%s outcome = %q, want %q", tc.code, got.Outcome, tc.outcome)
		}
		if tc.number == 0 {
			if got.Error != nil {
				t.Errorf("%s unexpectedly exposed a VBA error number: %#v", tc.code, got.Error)
			}
		} else if got.Error == nil || got.Error.Number != tc.number {
			t.Errorf("%s guest error = %#v, want number %d", tc.code, got.Error, tc.number)
		}
	}
}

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
	"github.com/harumiWeb/vba-go/internal/vm"
)

func TestTypedObservationCDblNullProjectsError94(t *testing.T) {
	const sourceText = "Option Explicit\nPublic Function Probe(ByVal n As Long) As Long\nDim value As Variant\nvalue = Null\nvalue = CDbl(value)\nProbe = 0\nEnd Function\n"
	sourceHash := sha256.Sum256([]byte(sourceText))
	in := input{Source: sourceText, SourceSHA256: hex.EncodeToString(sourceHash[:]), Entry: "Probe", Arguments: []typedValue{{Type: "Long", Value: json.RawMessage("0")}}, Effects: []effect{}}
	canonical, err := canonicalInput(in)
	if err != nil {
		t.Fatal(err)
	}
	inputHash := sha256.Sum256(canonical)
	rec := record{SchemaVersion: 1, Phase: "runtime", CaseID: "item244-cdbl-null", Input: in, InputSHA256: hex.EncodeToString(inputHash[:])}
	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "cdbl-null.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if status := run([]string{path}, &stdout, &stderr); status != 0 || stderr.Len() != 0 {
		t.Fatalf("runtimeobserve run = %d, stdout=%q stderr=%q", status, stdout.String(), stderr.String())
	}
	var got record
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Observation.Outcome != "guest_error" || got.Observation.Error == nil || got.Observation.Error.Number != 94 || got.Observation.Error.Code != "invalid_use_of_null" || got.Observation.EffectsObserved == nil || len(got.Observation.EffectsObserved) != 0 {
		t.Fatalf("CDbl Null observation = %#v, want guest_error 94", got.Observation)
	}
}

func TestTypedObservationCDblExponentStringFromItem229(t *testing.T) {
	const sourceText = "Option Explicit\nPublic Function Probe(ByVal n As Long) As Long\nDim value As Variant\nvalue = \"1.25E+3\"\nvalue = CDbl(value)\nProbe = VarType(value)\nEnd Function\n"
	sourceHash := sha256.Sum256([]byte(sourceText))
	in := input{Source: sourceText, SourceSHA256: hex.EncodeToString(sourceHash[:]), Entry: "Probe", Arguments: []typedValue{{Type: "Long", Value: json.RawMessage("0")}}, Effects: []effect{}}
	got := execute(in)
	if got.Outcome != "return" || got.Value == nil || got.Value.Type != "Long" || string(got.Value.Value) != "5" {
		t.Fatalf("typed CDbl exponent observation = %#v; want return Long 5 (Double VARTYPE)", got)
	}
}

func TestTypedObservationCDblNonnumericStringsFromItem229UseTypeMismatch(t *testing.T) {
	for _, inputText := range []string{"", "abc"} {
		t.Run(inputText, func(t *testing.T) {
			sourceText := "Option Explicit\n' preceding 😀\nPublic Function Probe(ByVal n As Long) As Long\nDim value As Variant\nvalue = \"" + inputText + "\"\nvalue = CDbl(value)\nProbe = 0\nEnd Function\n"
			sourceHash := sha256.Sum256([]byte(sourceText))
			in := input{Source: sourceText, SourceSHA256: hex.EncodeToString(sourceHash[:]), Entry: "Probe", Arguments: []typedValue{{Type: "Long", Value: json.RawMessage("0")}}, Effects: []effect{}}
			canonical, err := canonicalInput(in)
			if err != nil {
				t.Fatal(err)
			}
			inputHash := sha256.Sum256(canonical)
			rec := record{SchemaVersion: 1, Phase: "runtime", CaseID: "item229-cdbl-" + inputText, Input: in, InputSHA256: hex.EncodeToString(inputHash[:])}
			data, err := json.Marshal(rec)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "cdbl-nonnumeric.json")
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			if status := run([]string{path}, &stdout, &stderr); status != 0 || stderr.Len() != 0 {
				t.Fatalf("runtimeobserve run = %d, stdout=%q stderr=%q", status, stdout.String(), stderr.String())
			}
			var got record
			if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got.Observation.Outcome != "guest_error" || got.Observation.Error == nil || got.Observation.Error.Number != 13 || got.Observation.Error.Code != "type_mismatch" {
				t.Fatalf("CDbl(%q) observation = %#v, want guest_error 13/type_mismatch", inputText, got.Observation)
			}
			wantStart := strings.Index(sourceText, "CDbl(value)")
			span := got.Observation.Error.SourceSpan
			if span == nil || span.StartByte != wantStart || span.EndByte != wantStart+len("CDbl(value)") {
				t.Fatalf("CDbl(%q) source span = %#v, want bytes[%d,%d)", inputText, span, wantStart, wantStart+len("CDbl(value)"))
			}
		})
	}
}

func TestTypedObservationOmitsUnknownGuestErrorSourceSpan(t *testing.T) {
	got := observeExecutionFailure(&compile.ExecutionError{Code: vm.ErrorTypeMismatch, Err: errors.New("VBA runtime error 13: Type mismatch")})
	if got.Outcome != "guest_error" || got.Error == nil || got.Error.Number != 13 || got.Error.SourceSpan != nil {
		t.Fatalf("unlocated guest error observation = %#v; want error 13 without a source span", got)
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "source_span") {
		t.Fatalf("unlocated guest error JSON includes invented span: %s", data)
	}
}

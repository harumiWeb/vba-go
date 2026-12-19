package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/compile"
)

func TestExecuteTypedArgumentShapes(t *testing.T) {
	tests := []struct {
		name      string
		entry     string
		source    string
		arguments []typedValue
		wantType  string
		wantValue string
	}{
		{
			name:      "Long",
			entry:     "Echo",
			source:    "Option Explicit\nPublic Function Echo(ByVal value As Long) As Long\nEcho = value\nEnd Function\n",
			arguments: []typedValue{{Type: "Long", Value: json.RawMessage("42")}},
			wantType:  "Long",
			wantValue: "42",
		},
		{
			name:      "parameterless Long Function",
			entry:     "Answer",
			source:    "Option Explicit\nPublic Function Answer() As Long\nAnswer = 42\nEnd Function\n",
			arguments: []typedValue{},
			wantType:  "Long",
			wantValue: "42",
		},
		{
			name:      "parameterless Boolean true",
			entry:     "Answer",
			source:    "Option Explicit\nPublic Function Answer() As Boolean\nAnswer = True\nEnd Function\n",
			arguments: []typedValue{},
			wantType:  "Boolean",
			wantValue: "true",
		},
		{
			name:      "parameterless Boolean false expression",
			entry:     "Answer",
			source:    "Option Explicit\nPublic Function Answer() As Boolean\nAnswer = 1 = 2\nEnd Function\n",
			arguments: []typedValue{},
			wantType:  "Boolean",
			wantValue: "false",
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
			wantType:  "Long",
			wantValue: "42",
		},
		{
			name:      "String",
			entry:     "Echo",
			source:    "Option Explicit\nPublic Function Echo(ByVal value As String) As String\nEcho = value\nEnd Function\n",
			arguments: []typedValue{{Type: "String", Value: json.RawMessage(`"A😀B"`)}},
			wantType:  "String",
			wantValue: `"A😀B"`,
		},
		{
			name:   "String and Long",
			entry:  "Measure",
			source: "Option Explicit\nPublic Function Measure(ByVal value As String, ByVal count As Long) As Long\nMeasure = Len(value) + count\nEnd Function\n",
			arguments: []typedValue{
				{Type: "String", Value: json.RawMessage(`"😀"`)},
				{Type: "Long", Value: json.RawMessage("40")},
			},
			wantType:  "Long",
			wantValue: "42",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := execute(input{Source: test.source, Entry: test.entry, Arguments: test.arguments})
			if got.Outcome != "return" || got.Value == nil || got.Value.Type != test.wantType || string(got.Value.Value) != test.wantValue {
				t.Fatalf("execute() = %#v; want return %s %s", got, test.wantType, test.wantValue)
			}
		})
	}
}

func TestExecuteParameterlessBooleanStandardExportWithoutChangingInputIdentity(t *testing.T) {
	text := "Attribute VB_Name = \"Item3UnsignedExponent\"\nOption Explicit\n" +
		"Public Function ProbeItem3UnsignedExponent() As Boolean\n" +
		"ProbeItem3UnsignedExponent = IsNumeric(CVar(\"1.25E3\"))\nEnd Function\n"
	got := execute(input{Source: text, Entry: "ProbeItem3UnsignedExponent", Arguments: []typedValue{}})
	if got.Outcome != "return" || got.Value == nil || got.Value.Type != "Boolean" || string(got.Value.Value) != "true" {
		t.Fatalf("parameterless Boolean standard export = %#v; want true return", got)
	}
}

func TestIsNumericExponentObservationPreservesFalseAndUnsupportedBoundaries(t *testing.T) {
	for _, test := range []struct {
		text    string
		outcome string
		value   string
	}{
		{text: "E", outcome: "return", value: "false"},
		{text: "HELLO", outcome: "return", value: "false"},
		{text: "TEST", outcome: "return", value: "false"},
		{text: "1E999999", outcome: "unsupported"},
		{text: "1E-999999", outcome: "unsupported"},
	} {
		t.Run(test.text, func(t *testing.T) {
			literal := `"` + strings.ReplaceAll(test.text, `"`, `""`) + `"`
			source := "Option Explicit\nPublic Function Probe() As Boolean\n" +
				"Probe = IsNumeric(CVar(" + literal + "))\nEnd Function\n"
			got := execute(input{Source: source, Entry: "Probe", Arguments: []typedValue{}})
			if got.Outcome != test.outcome {
				t.Fatalf("typed IsNumeric(%q) outcome = %q (%s), want %q", test.text, got.Outcome, got.Reason, test.outcome)
			}
			if test.outcome == "return" && (got.Value == nil || got.Value.Type != "Boolean" || string(got.Value.Value) != test.value) {
				t.Fatalf("typed IsNumeric(%q) = %#v, want Boolean %s", test.text, got.Value, test.value)
			}
			if test.outcome == "unsupported" && got.Reason == "" {
				t.Fatalf("typed IsNumeric(%q) unsupported outcome has no reason", test.text)
			}
		})
	}
}

func TestRuntimeCompileInputPreservesExportBodyByteOffsets(t *testing.T) {
	text := "Attribute VB_Name = \"Item3UnsignedExponent\"\nOption Explicit\nPublic Function Probe() As Boolean\nProbe = True\nEnd Function\n"
	input := runtimeCompileInput(text)
	headerEnd := strings.IndexByte(text, '\n')
	if input.ModuleName != "Item3UnsignedExponent" || len(input.Text) != len(text) ||
		input.Text[headerEnd:] != text[headerEnd:] || input.Text[0] != '\'' {
		t.Fatalf("runtime compile export preparation changed identity/offsets: module=%q input=%q", input.ModuleName, input.Text)
	}
}

func TestExecutionCheckModeMatchesLegacyArgumentProfiles(t *testing.T) {
	for _, test := range []struct {
		name      string
		arguments []compile.ExecutionArgument
		wantMode  compile.ExecutionCheckMode
		wantOK    bool
	}{
		{name: "Long uses runtime check", arguments: []compile.ExecutionArgument{{Kind: compile.ExecutionArgumentLong}}, wantMode: compile.ExecutionCheckRuntime, wantOK: true},
		{name: "no arguments uses runtime check", arguments: []compile.ExecutionArgument{}, wantMode: compile.ExecutionCheckRuntime, wantOK: true},
		{name: "two Long arguments use runtime check", arguments: []compile.ExecutionArgument{{Kind: compile.ExecutionArgumentLong}, {Kind: compile.ExecutionArgumentLong}}, wantMode: compile.ExecutionCheckRuntime, wantOK: true},
		{name: "String uses basic check", arguments: []compile.ExecutionArgument{{Kind: compile.ExecutionArgumentString}}, wantMode: compile.ExecutionCheckBasic, wantOK: true},
		{name: "String Long uses runtime check", arguments: []compile.ExecutionArgument{{Kind: compile.ExecutionArgumentString}, {Kind: compile.ExecutionArgumentLong}}, wantMode: compile.ExecutionCheckRuntime, wantOK: true},
		{name: "Long String remains unsupported", arguments: []compile.ExecutionArgument{{Kind: compile.ExecutionArgumentLong}, {Kind: compile.ExecutionArgumentString}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			mode, ok := executionCheckMode(test.arguments)
			if mode != test.wantMode || ok != test.wantOK {
				t.Fatalf("executionCheckMode(%+v) = (%v, %t), want (%v, %t)", test.arguments, mode, ok, test.wantMode, test.wantOK)
			}
		})
	}
}

func TestTypedObservationRetainsGuestErrorNumber(t *testing.T) {
	const source = "Option Explicit\nPublic Function AddOne(ByVal value As Long) As Long\nAddOne = value + 1\nEnd Function\n"
	got := execute(input{Source: source, Entry: "AddOne", Arguments: []typedValue{{Type: "Long", Value: json.RawMessage("2147483647")}}})
	if got.Outcome != "guest_error" || got.Error == nil || got.Error.Number != 6 || got.EffectsObserved == nil || len(got.EffectsObserved) != 0 {
		t.Fatalf("overflow observation = %#v; want guest error 6", got)
	}
}

func TestTypedObservationSubscriptErrorHasKnownEmptyEffects(t *testing.T) {
	const source = "Option Explicit\nPublic Function ReadOutside(ByVal unused As Long) As Long\nDim values(0 To 0) As Long\nReadOutside = values(1)\nEnd Function\n"
	got := execute(input{Source: source, Entry: "ReadOutside", Arguments: []typedValue{{Type: "Long", Value: json.RawMessage("0")}}})
	if got.Outcome != "guest_error" || got.Error == nil || got.Error.Number != 9 || got.EffectsObserved == nil || len(got.EffectsObserved) != 0 {
		t.Fatalf("subscript error observation = %#v; want guest error 9 with known empty effects", got)
	}
}

func TestRunRecordsTypedExecutionProvenance(t *testing.T) {
	const source = "Option Explicit\nPublic Function Echo(ByVal value As Long) As Long\nEcho = value\nEnd Function\n"
	argument := json.RawMessage("7")
	sourceHash := sha256.Sum256([]byte(source))
	rec := record{
		SchemaVersion: 1,
		Phase:         "runtime",
		CaseID:        "typed-execution-provenance",
		Input: input{
			Source:       source,
			SourceSHA256: hex.EncodeToString(sourceHash[:]),
			Entry:        "Echo",
			Arguments:    []typedValue{{Type: "Long", Value: argument}},
			Effects:      []effect{},
		},
	}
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
	path := filepath.Join(t.TempDir(), "runtime-case.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{path}, &stdout, &stderr); code != 0 {
		t.Fatalf("run() = %d, stderr=%s", code, stderr.String())
	}
	var got record
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.SchemaVersion != 1 || got.InputSHA256 != rec.InputSHA256 || got.Capture.Origin != "engine" ||
		got.Capture.Status != "observed" || got.Capture.Method != runtimeObservationMethod || !got.Capture.SourceVerified {
		t.Fatalf("typed execution provenance = %#v", got.Capture)
	}
}

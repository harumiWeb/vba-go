package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const losslessEcho = "Option Explicit\nPublic Function Echo(ByVal value As String) As String\nEcho = value\nEnd Function\n"

func echoRecord(value json.RawMessage) record {
	return record{
		SchemaVersion: 1, Phase: "runtime", CaseID: "synthetic-transport-echo",
		Input: input{
			Source: losslessEcho, Entry: "Echo",
			Arguments: []typedValue{{Type: "String", Value: value}},
			Effects:   []effect{},
		},
		Capture: capture{Origin: "synthetic", Status: "pending"},
	}
}

func sealRuntimeInput(t *testing.T, rec record) []byte {
	t.Helper()
	rec.Input.SourceSHA256 = digestString(rec.Input.Source)
	canonical, err := canonicalInput(rec.Input)
	if err != nil {
		t.Fatal(err)
	}
	rec.InputSHA256 = digestString(string(canonical))
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func runRuntimeInput(t *testing.T, raw []byte) (int, []byte, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "case.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	var out, errs bytes.Buffer
	code := run([]string{path}, &out, &errs)
	saved, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(saved, raw) {
		t.Fatalf("original input changed: %v", err)
	}
	return code, out.Bytes(), errs.String()
}

func TestRunRejectsUnpairedInputBeforeReplacementDigestCanPass(t *testing.T) {
	for _, test := range []struct {
		label string
		edit  func(*input)
	}{
		{"source", func(in *input) { in.Source += "'�\n" }},
		{"entry", func(in *input) { in.Entry = "Echo�" }},
		{"argument 0 value", func(in *input) { in.Arguments[0].Value = json.RawMessage("\"�\"") }},
		{"declared effect 0 name", func(in *input) {
			in.Effects = []effect{{Name: "�", Value: typedValue{Type: "Long", Value: json.RawMessage("1")}}}
		}},
		{"declared effect 0 value", func(in *input) {
			in.Effects = []effect{{Name: "counter", Value: typedValue{Type: "String", Value: json.RawMessage("\"�\"")}}}
		}},
	} {
		t.Run(test.label, func(t *testing.T) {
			rec := echoRecord(json.RawMessage("\"ok\""))
			test.edit(&rec.Input)
			saved := sealRuntimeInput(t, rec)
			for _, escaped := range []string{"\\ud800", "\\udfff"} {
				raw := bytes.ReplaceAll(saved, []byte("�"), []byte(escaped))
				code, out, errs := runRuntimeInput(t, raw)
				if code != 2 || len(out) != 0 || !strings.Contains(errs, test.label+" cannot be represented losslessly as UTF-8") {
					t.Fatalf("%s: code=%d stdout=%q stderr=%q", escaped, code, out, errs)
				}
			}
		})
	}
}

func TestRunRejectsInvalidUTF8AndAlternateInputSpelling(t *testing.T) {
	raw := sealRuntimeInput(t, echoRecord(json.RawMessage("\"�\"")))
	for _, test := range []struct {
		input []byte
		want  string
	}{
		{bytes.ReplaceAll(raw, []byte("�"), []byte{0xed, 0xa0, 0x80}), "JSON input is not valid UTF-8"},
		{append(bytes.TrimSuffix(bytes.Clone(raw), []byte("}")), []byte(",\"INPUT\":{\"source\":\"\\ud800\"}}")...), "input key must be spelled exactly input"},
	} {
		code, out, errs := runRuntimeInput(t, test.input)
		if code != 2 || len(out) != 0 || !strings.Contains(errs, test.want) {
			t.Fatalf("code=%d stdout=%q stderr=%q", code, out, errs)
		}
	}
}

func TestRunKeepsLosslessStringAndOriginalDigests(t *testing.T) {
	const token = "\"" + "\\uD83d\\uDE00" + "𝄞漢�" + "\\u0000" + "\\\\ud800" + "\""
	rec := echoRecord(json.RawMessage(token))
	rec.Input.Source += "'𝄞�\\ud800\n"
	// The ignored observation is replaced by a fresh engine observation.
	rec.Observation.Value = &typedValue{Type: "String", Value: json.RawMessage("\"\\ud800\"")}
	raw := sealRuntimeInput(t, rec)
	code, out, errs := runRuntimeInput(t, raw)
	if code != 0 || errs != "" {
		t.Fatalf("code=%d stderr=%q", code, errs)
	}
	var saved, got record
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if got.Input.Source != rec.Input.Source || got.Input.SourceSHA256 != saved.Input.SourceSHA256 ||
		got.InputSHA256 != saved.InputSHA256 || string(got.Input.Arguments[0].Value) != token {
		t.Fatalf("input identity changed: %#v", got.Input)
	}
	if got.Capture.Origin != "engine" || got.Capture.Status != "observed" ||
		got.Observation.Outcome != "return" || got.Observation.Value == nil || got.Observation.Value.Type != "String" {
		t.Fatalf("unexpected output: %s", out)
	}
	var result string
	if err := json.Unmarshal(got.Observation.Value.Value, &result); err != nil || result != "😀𝄞漢�\x00\\ud800" {
		t.Fatalf("return String=%q err=%v", result, err)
	}
}

func TestRunLeavesSplitPairResultUnsupported(t *testing.T) {
	rec := echoRecord(json.RawMessage("\"\\ud83d\\ude00\""))
	rec.Input.Source = strings.Replace(losslessEcho, "Echo = value", "Echo = Left$(value, 1)", 1)
	code, out, errs := runRuntimeInput(t, sealRuntimeInput(t, rec))
	if code != 0 || errs != "" {
		t.Fatalf("code=%d stderr=%q", code, errs)
	}
	var got record
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if got.Observation.Outcome != "unsupported" || got.Observation.Value != nil ||
		got.Observation.Error != nil || !strings.Contains(got.Observation.Reason, "UTF-8") {
		t.Fatalf("unexpected outcome: %s", out)
	}
}

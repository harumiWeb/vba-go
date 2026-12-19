package main

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// The v1 saved-observation adapter must keep incomplete, even when the internal
// diagnostic now knows unsupported/unverified. This is a transport regression,
// not a new compile verdict or Microsoft reference expectation.
func TestInternalReasonsPreserveSavedObservation(t *testing.T) {
	text := "Option Explicit\nOption Explicit\nSub Probe()\nDim x As ExternalType\nEnd Sub\n"
	data, err := json.Marshal(map[string]any{
		"project": "ExperimentProject",
		"modules": []any{map[string]any{"name": "SampleModule", "kind": "standard", "source": text, "attributes": map[string]any{}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(bytes.NewReader(data), &out); err != nil {
		t.Fatal(err)
	}
	var got observation
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	typeStart := strings.Index(text, "ExternalType")
	want := []finding{
		{"incomplete", "compile.project-checks-unverified", new("Only limited local, module identity, qualified procedure/module variable and same-module Function call/value checks have been checked; project-wide semantics remain unverified"), nil, nil},
		{"incomplete", "compile.references-unverified", new("Ordered reference member/signature metadata, including implicit references, has not been acquired"), nil, nil},
		{"violation", "compile.duplicate-explicit", nil, &location{0, 16, 31}, &location{0, 0, 15}},
		{"incomplete", "compile.unsupported-type", new("Only As Long, Boolean and variable-length String locals are checked"), &location{0, typeStart, typeStart + 12}, nil},
		{"incomplete", "compile.type-lookup-unverified", new("Type binding is unchecked; external metadata, if needed, has not been acquired"), &location{0, typeStart, typeStart + 12}, nil},
	}
	if got.Outcome != "rejected" || !reflect.DeepEqual(got.Diagnostics, want) {
		t.Fatalf("saved diagnostics changed: %+v", got)
	}
	var raw struct {
		Diagnostics []map[string]json.RawMessage `json:"diagnostics"`
	}
	if err := json.Unmarshal(out.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	for _, d := range raw.Diagnostics {
		if len(d) != 5 {
			t.Fatalf("saved finding fields changed: %s", out.Bytes())
		}
		for _, key := range []string{"kind", "code", "message", "span", "previous"} {
			if _, ok := d[key]; !ok {
				t.Fatalf("missing %s", key)
			}
		}
	}
}

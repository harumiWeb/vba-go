package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"
)

func TestTypedObservationCVarStringPreservesSubtype(t *testing.T) {
	const sourceText = "Option Explicit\nPublic Function Probe(ByVal n As Long) As Long\nProbe = VarType(CVar(\"1.25E+\"))\nEnd Function\n"
	sourceHash := sha256.Sum256([]byte(sourceText))
	got := execute(input{
		Source: sourceText, SourceSHA256: hex.EncodeToString(sourceHash[:]), Entry: "Probe",
		Arguments: []typedValue{{Type: "Long", Value: json.RawMessage("0")}},
	})
	if got.Outcome != "return" || got.Value == nil || got.Value.Type != "Long" || string(got.Value.Value) != "8" {
		t.Fatalf("typed CVar observation = %#v; want return Long 8", got)
	}
}

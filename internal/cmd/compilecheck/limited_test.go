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
)

func TestDecodeAssumptionsStrictJSON(t *testing.T) {
	for _, input := range []string{
		`{"version":1,"version":1}`,
		`{"version":1,"unknown":true}`,
		`{"version":null}`,
		`{"version":2}`,
		`{"version":1} {}`,
		`{"version":`,
	} {
		if _, _, err := decodeAssumptions([]byte(input)); err == nil {
			t.Fatalf("accepted invalid assumptions %s", input)
		}
	}
	if _, missing, err := decodeAssumptions([]byte(`{"version":1,"supplier":null}`)); err != nil || !strings.Contains(missing, "supplier") {
		t.Fatalf("null optional field should remain insufficient: missing=%q err=%v", missing, err)
	}
	for _, input := range []string{
		`{"version":1,"target":{"modules":[{"byte_length":-1}]}}`,
		`{"version":1,"target":{"modules":[{"sha256":"xyz"}]}}`,
	} {
		if _, _, err := decodeAssumptions([]byte(input)); err == nil {
			t.Fatalf("accepted malformed field %s", input)
		}
	}
}

func TestLimitedCheckCLIInsufficientAndOptInIsolation(t *testing.T) {
	caller := "Option Explicit\nPublic Sub Probe()\n    Dim x As Long\n    x = 1\n    x = Provider.Calculate(x)\nEnd Sub\n"
	provider := "Option Explicit\nPublic Function Calculate(ByVal n As Long) As Long\n    Calculate = n\nEnd Function\n"
	callerPath, providerPath := writeSource(t, caller), writeSource(t, provider)
	document := map[string]any{
		"version": 1, "supplier": "fixture supplier", "basis": "fixture source inventory",
		"target":         map[string]any{"project": "Demo", "modules": []any{limitedTarget("Caller", caller), limitedTarget("Provider", provider)}},
		"source_project": true, "source_set_complete": true, "reference_names_basis": "complete reference inventory",
		"standard_library": map[string]any{"present": true, "reference_name": "VBA", "basis": "VBA library included"},
		"direct_host": map[string]any{
			"noninterfering": true, "scope": "all-bindings-in-target", "basis": "no review was performed",
			"mechanisms": map[string]string{
				"direct-publication":      "all operands tier candidate unique same-tier earlier-tier no irrelevant",
				"external-library":        "all operands tier candidate unique same-tier earlier-tier no irrelevant",
				"predefined-project":      "all operands tier candidate unique same-tier earlier-tier no irrelevant",
				"global-default-instance": "all operands tier candidate unique same-tier earlier-tier no irrelevant",
			},
		},
	}
	raw, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	assumptionsPath := filepath.Join(t.TempDir(), "assumptions.json")
	if err := os.WriteFile(assumptionsPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"-project", "Demo", "-attributes-known-empty", "-reference-names-complete=true", "-reference-name", "VBA", "-limited-check", "two-module-long-v1", "-limited-assumptions", assumptionsPath, "-module", "Caller=" + callerPath, "-module", "Provider=" + providerPath}
	status, out, errOut := invoke(args...)
	if status != 3 || errOut != "" || !strings.Contains(out, "limited-check two-module-long-v1: insufficient") || !strings.Contains(out, "finite-obligations-unverified") || !strings.Contains(out, "host-noninterference-unverified") || !strings.Contains(out, "whole-project validity not established") || !strings.Contains(out, "no host inspection") || !strings.Contains(out, "obligations dependencies-attribution:") || !strings.Contains(out, "assumptions-json-original-begin") || !strings.Contains(out, "obligation call-callee/project-function-signature") {
		t.Fatalf("status=%d\n%s\n%s", status, out, errOut)
	}
	var failedOutput bytes.Buffer
	if status := run(args, failLimitedWriter{}, &failedOutput); status != 2 || !strings.Contains(failedOutput.String(), "output-error:") {
		t.Fatalf("output failure status=%d stderr=%s", status, failedOutput.String())
	}
	status, _, errOut = invoke("-project", "Demo", "-limited-assumptions", assumptionsPath, "-module", "Caller="+callerPath)
	if status != 2 || !strings.Contains(errOut, "requires -limited-check") {
		t.Fatalf("assumption opt-in isolation: status=%d err=%s", status, errOut)
	}
	status, out, errOut = invoke("-project", "Demo", "-module", "Caller="+callerPath, "-module", "Provider="+providerPath)
	if status != 3 || errOut != "" || strings.Contains(out, "limited-check two-module-long-v1:") {
		t.Fatalf("ordinary entry changed: status=%d\n%s\n%s", status, out, errOut)
	}
}

type failLimitedWriter struct{}

func (failLimitedWriter) Write([]byte) (int, error) { return 0, errors.New("injected output failure") }

func limitedTarget(name, body string) map[string]any {
	sum := sha256.Sum256([]byte(body))
	return map[string]any{
		"name": name, "byte_length": len(body), "sha256": hex.EncodeToString(sum[:]), "kind": "standard-body",
		"logical_name_basis": "module name from supplied source inventory", "attribute_basis": "export record states no additional attributes",
	}
}

package main

import (
	"strings"
	"testing"
)

func TestByRefBodyThroughCommand(t *testing.T) {
	status, out, stderr := invoke("-project", "Experiment", "-attributes-known-empty", "-module", "Sample=testdata/byref-body.bas")
	if status != 3 || stderr != "" || !strings.Contains(out, "literal-assignments=1 value-assignments=3 calls=0") || strings.Contains(out, "compile.byref-parameter-unverified") || !strings.Contains(out, "compile.references-unverified") || strings.Contains(out, ": violation ") || strings.Contains(out, "compile.name-lookup-unverified") {
		t.Fatalf("BRB06 body command: %d %s %s", status, out, stderr)
	}
}

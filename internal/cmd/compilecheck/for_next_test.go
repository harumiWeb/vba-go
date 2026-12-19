package main

import (
	"strings"
	"testing"
)

func TestForNextThroughCommand(t *testing.T) {
	status, out, errOut := invoke("-project", "Experiment", "-attributes-known-empty", "-module", "Sample=testdata/for-next.bas")
	if status != 3 || errOut != "" || !strings.Contains(out, "value-assignments=1") || !strings.Contains(out, "violations=0 gaps=0") || !strings.Contains(out, "compile.references-unverified") {
		t.Fatalf("FN07 real file: %d %s %s", status, out, errOut)
	}
	text := "Option Explicit\nSub Work()\nDim i As Long\nDim j As Long\nFor i = 2 To 1\nNext j\nEnd Sub\n"
	path := writeSource(t, text)
	status, out, errOut = invoke("-project", "Experiment", "-attributes-known-empty", "-module", "Sample="+path)
	if status != 1 || errOut != "" || !strings.Contains(out, "violation compile.for-next-mismatch") || !strings.Contains(out, "related") {
		t.Fatalf("FN02 mismatch command sites: %d %s %s", status, out, errOut)
	}
}

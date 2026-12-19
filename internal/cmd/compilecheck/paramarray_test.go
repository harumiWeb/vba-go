package main

import (
	"strings"
	"testing"
)

func TestParamArrayFileThroughCommand(t *testing.T) {
	status, out, errOut := invoke("-project", "Experiment", "-attributes-known-empty", "-module", "Sample=testdata/paramarray.bas")
	if status != 3 || errOut != "" || !strings.Contains(out, "value-assignments=2 calls=4") || !strings.Contains(out, "compile.paramarray-parameter-unverified") || !strings.Contains(out, "compile.call-arguments-unverified") || !strings.Contains(out, "compile.references-unverified") || strings.Contains(out, ": violation ") {
		t.Fatalf("PA01/02/07 file: %d %s %s", status, out, errOut)
	}
	for _, tc := range []struct {
		actuals   string
		status    int
		violation bool
	}{
		{"", 1, true}, {"1", 3, false}, {"1,2,3", 3, false}, {",2", 3, false}, {"first:=1", 3, false}, {"1,", 3, false},
	} {
		path := writeSource(t, "Option Explicit\nSub Entry()\nDim result As Long\nresult = Work("+tc.actuals+")\nEnd Sub\nFunction Work(ByVal first As Long, ParamArray rest() As Variant) As Long\nWork = 7\nEnd Function\n")
		status, out, errOut := invoke("-project", "Experiment", "-attributes-known-empty", "-module", "Sample="+path)
		if status != tc.status || errOut != "" || strings.Contains(out, "violation compile.argument-count") != tc.violation || !strings.Contains(out, "value-assignments=1 calls=1") || !strings.Contains(out, "compile.references-unverified") {
			t.Fatalf("PA03/04 command %s: %d %s %s", tc.actuals, status, out, errOut)
		}
	}
}

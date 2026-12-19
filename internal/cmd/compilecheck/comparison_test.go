package main

import (
	"strings"
	"testing"
)

func TestComparisonThroughCommand(t *testing.T) {
	status, out, errOut := invoke("-project", "Experiment", "-attributes-known-empty", "-module", "Sample=testdata/comparison.bas")
	if status != 3 || errOut != "" || !strings.Contains(out, "value-assignments=3") || !strings.Contains(out, "violations=0 gaps=0") || !strings.Contains(out, "compile.references-unverified") {
		t.Fatalf("CP08 sample: %d %s %s", status, out, errOut)
	}
	for _, expr := range []string{"1 = 1", "1 <> 1", "absent < 1", `"a" < "b"`} {
		text := "Option Explicit\nSub Work()\nDim n As Long\nIf " + expr + " Then\nn = Calc(1, 2)\nElse\nn = Calc(3, 4)\nEnd If\nEnd Sub\nFunction Calc(ByVal x As Long) As Long\nCalc = x\nEnd Function\n"
		path := writeSource(t, text)
		status, out, errOut := invoke("-project", "Experiment", "-attributes-known-empty", "-module", "Sample="+path)
		if status != 1 || errOut != "" || strings.Count(out, "violation compile.argument-count") != 2 {
			t.Fatalf("CP04/08 both branches: %d %s %s", status, out, errOut)
		}
		if (expr == "absent < 1" || expr == `"a" < "b"`) && !strings.Contains(out, "compile.if-condition-unverified") {
			t.Fatalf("CP05/08 erased condition gap: %s", out)
		}
	}
	path := writeSource(t, "Option Explicit\nSub Work()\nDim n As Long\nIf n Then\nEnd If\nEnd Sub\n")
	status, out, errOut = invoke("-project", "Experiment", "-attributes-known-empty", "-module", "Sample="+path)
	if status != 3 || errOut != "" || !strings.Contains(out, "compile.if-condition-unverified") {
		t.Fatalf("CP06/08 Long condition conversion: %d %s %s", status, out, errOut)
	}
}

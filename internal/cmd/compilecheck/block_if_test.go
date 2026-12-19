package main

import (
	"strings"
	"testing"
)

func TestBlockIfThroughCommand(t *testing.T) {
	status, out, errOut := invoke("-project", "Experiment", "-attributes-known-empty", "-module", "Sample=testdata/block-if.bas")
	if status != 3 || errOut != "" || !strings.Contains(out, "value-assignments=3") || !strings.Contains(out, "violations=0 gaps=0") || !strings.Contains(out, "compile.references-unverified") {
		t.Fatalf("BI01/06 sample: %d %s %s", status, out, errOut)
	}
	for _, condition := range []string{"False", "True", "1"} {
		text := "Option Explicit\nSub Work()\nDim n As Long\nIf " + condition + " Then\nn = Calc(1, 2)\nElse\nn = Calc(3, 4)\nEnd If\nEnd Sub\nFunction Calc(ByVal x As Long) As Long\nCalc = x\nEnd Function\n"
		path := writeSource(t, text)
		status, out, errOut := invoke("-project", "Experiment", "-attributes-known-empty", "-module", "Sample="+path)
		if status != 1 || errOut != "" || strings.Count(out, "violation compile.argument-count") != 2 {
			t.Fatalf("BI03 both branches: %d %s %s", status, out, errOut)
		}
		if condition == "1" && !strings.Contains(out, "compile.if-condition-unverified") {
			t.Fatalf("BI04 erased conversion gap: %s", out)
		}
	}
}

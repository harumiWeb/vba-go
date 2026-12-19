package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestBasicLocalsThroughCommand(t *testing.T) {
	status, out, errOut := invoke("-project", "Experiment", "-attributes-known-empty", "-module", "Sample=testdata/basic-locals.bas")
	if status != 3 || errOut != "" || !strings.Contains(out, "value-assignments=4") || !strings.Contains(out, "violations=0 gaps=0") || !strings.Contains(out, "compile.references-unverified") {
		t.Fatalf("BL07 sample: %d %s %s", status, out, errOut)
	}
	// Boolean/Boolean And is now supported by Issue #13; preserve the old
	// incomplete-assignment check with a mixed-type operand outside that slice.
	for _, statements := range []string{
		"Dim b As Boolean\nb = 1\n", "Dim s As String\ns = True\n",
		"Dim s As String * 3\ns = \"abc\"\n", "Dim b As Variant\nb = False\n",
		"Dim s As String\ns = \"open\n", "Dim b As Boolean\nb = True And 1\n",
	} {
		path := writeSource(t, "Option Explicit\nSub Work()\n"+statements+"End Sub\n")
		status, out, errOut := invoke("-project", "Experiment", "-attributes-known-empty", "-module", "Sample="+path)
		if status != 3 || errOut != "" || strings.Contains(out, ": violation ") || !strings.Contains(out, "value-assignments=0") || !strings.Contains(out, "incomplete ") {
			t.Fatalf("BL04/05: %d %s %s", status, out, errOut)
		}
	}
	logicalPath := writeSource(t, "Option Explicit\nSub Work()\nDim b As Boolean\nb = True And False\nEnd Sub\n")
	status, out, errOut = invoke("-project", "Experiment", "-attributes-known-empty", "-module", "Sample="+logicalPath)
	if status != 3 || errOut != "" || !strings.Contains(out, "value-assignments=1") || !strings.Contains(out, "violations=0 gaps=0") || !strings.Contains(out, "compile.references-unverified") {
		t.Fatalf("BL13 Boolean And positive: %d %s %s", status, out, errOut)
	}
	for _, eol := range []string{"\n", "\r\n"} {
		prefix := "' 日本語😀" + eol + "Option Explicit" + eol + "Sub Work()" + eol + "Dim b As Boolean" + eol
		text := prefix + "\tDim B As String" + eol + "b = True" + eol + "End Sub" + eol
		path := writeSource(t, text)
		status, out, errOut := invoke("-project", "Experiment", "-attributes-known-empty", "-module", "Sample="+path)
		start := len(prefix) + len("\tDim ")
		prior := strings.Index(text, "b As Boolean")
		for _, want := range []string{
			fmt.Sprintf(":5:6 bytes[%d,%d): violation compile.duplicate-local", start, start+1),
			fmt.Sprintf(":4:5 bytes[%d,%d)", prior, prior+1), "value-assignments=0",
		} {
			if status != 1 || errOut != "" || !strings.Contains(out, want) {
				t.Fatalf("BL03/06 want %s: %d %s %s", want, status, out, errOut)
			}
		}
	}
}

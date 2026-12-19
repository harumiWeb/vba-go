package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestModuleLongThroughCommand(t *testing.T) {
	status, out, errOut := invoke("-project", "Experiment", "-attributes-known-empty", "-module", "Sample=testdata/module-long.bas")
	if status != 3 || errOut != "" || !strings.Contains(out, "literal-assignments=1 value-assignments=4 calls=1") || !strings.Contains(out, "violations=0 gaps=0") || !strings.Contains(out, "compile.references-unverified") {
		t.Fatalf("ML12 file: %d %s %s", status, out, errOut)
	}
	for _, nl := range []string{"\n", "\r\n"} {
		text := strings.ReplaceAll("' 日本語😀\nOption Explicit\nPrivate total As Long\nDim TOTAL As Long\nSub Work()\ntotal = 1\nEnd Sub\n", "\n", nl)
		path := writeSource(t, text)
		status, out, errOut := invoke("-project", "Experiment", "-attributes-known-empty", "-module", "Sample="+path)
		start, prior := strings.Index(text, "TOTAL As"), strings.Index(text, "total As")
		for _, want := range []string{
			fmt.Sprintf(":4:5 bytes[%d,%d): violation compile.duplicate-module-member", start, start+5),
			fmt.Sprintf(":3:9 bytes[%d,%d)", prior, prior+5), "literal-assignments=0 value-assignments=0",
		} {
			if status != 1 || errOut != "" || !strings.Contains(out, want) {
				t.Fatalf("ML05/12 want %s: %d %s %s", want, status, out, errOut)
			}
		}
	}
	for _, decl := range []string{"Public total As Long, other As Long", "Private total() As Long", "Private total As Long, other As Long", "Private total As"} {
		path := writeSource(t, "Option Explicit\n"+decl+"\nSub Work()\ntotal = 1\nEnd Sub\n")
		status, out, errOut := invoke("-project", "Experiment", "-attributes-known-empty", "-module", "Sample="+path)
		if status != 3 || errOut != "" || strings.Contains(out, ": violation ") || !strings.Contains(out, "literal-assignments=0 value-assignments=0") || !strings.Contains(out, "incomplete ") {
			t.Fatalf("ML06 command: %d %s %s", status, out, errOut)
		}
	}
}

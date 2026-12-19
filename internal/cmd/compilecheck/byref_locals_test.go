package main

import (
	"strings"
	"testing"
)

func TestByRefLocalsThroughCommand(t *testing.T) {
	for _, tc := range []struct {
		name, typ, mode, args, code string
		status, values              int
	}{
		{"direct", "Long", "ByRef ", "value", "", 3, 1},
		{"mismatch", "String", "", "value", "compile.argument-type", 1, 1},
		{"group", "String", "ByRef ", "(value)", "", 3, 1},
		{"group-long", "Long", "ByRef ", "((value))", "", 3, 1},
		{"group-zero", "Long", "ByRef ", "(0)", "", 3, 1},
		{"group-integer", "Long", "ByRef ", "(1)", "", 3, 1},
		{"group-boundary", "Long", "ByRef ", "((32767))", "", 3, 1},
		{"missing", "Long", "ByRef ", "", "compile.argument-count", 1, 1},
		{"byval", "Long", "ByVal ", "value", "", 3, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := "Option Explicit\nSub Main()\nDim result As Long\nDim value As " + tc.typ + "\nresult = Calculate(" + tc.args + ")\nEnd Sub\nFunction Calculate(" + tc.mode + "amount As Long) As Long\nCalculate = 1\nEnd Function\n"
			path := writeSource(t, text)
			status, out, errOut := invoke("-project", "Experiment", "-attributes-known-empty", "-module", "Sample="+path)
			values := "value-assignments=1"
			if tc.values == 2 {
				values = "value-assignments=2"
			}
			if status != tc.status || errOut != "" || !strings.Contains(out, "calls=1") || !strings.Contains(out, values) || !strings.Contains(out, "compile.references-unverified") {
				t.Fatalf("BRL06 command: %d %s %s", status, out, errOut)
			}
			if tc.code == "" {
				if strings.Contains(out, ": violation ") {
					t.Fatalf("BRL06 unexpected violation: %s", out)
				}
			} else if !strings.Contains(out, ": violation "+tc.code) {
				t.Fatalf("BRL06 missing %s: %s", tc.code, out)
			}
		})
	}
}

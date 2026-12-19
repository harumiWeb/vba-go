package main

import (
	"strings"
	"testing"
)

func TestOptionalLongThroughCommand(t *testing.T) {
	for _, tc := range []struct {
		name, signature, actuals, code string
		status, values                 int
	}{
		{"trailing", "ByVal first As Long, Optional ByVal second As Long = 7", "1", "", 3, 2},
		{"named", "ByVal first As Long, Optional ByVal second As Long = 7", "second:=2, first:=1", "", 3, 2},
		{"all-omitted", "Optional ByVal first As Long = 0", "", "", 3, 2},
		{"explicit-zero", "Optional ByVal first As Long = 0", "0", "", 3, 2},
		{"missing-required", "ByVal first As Long, Optional ByVal second As Long = 7", "second:=2", "compile.argument-count", 1, 1},
		{"empty-slot", "Optional ByVal first As Long = 0, Optional ByVal second As Long = 7", ",2", "", 3, 2},
		{"empty-slot-named", "Optional ByVal first As Long = 0, Optional ByVal second As Long = 7", ",second:=2", "", 3, 2},
		{"required-empty", "ByVal first As Long, Optional ByVal second As Long = 7", ",2", "compile.argument-count", 1, 1},
		{"empty-duplicate", "Optional ByVal first As Long = 0, Optional ByVal second As Long = 7", ",first:=2", "compile.argument-duplicate", 1, 1},
		{"trailing-comma", "Optional ByVal first As Long = 0, Optional ByVal second As Long = 7", "1,", "", 3, 1},
		{"excess-empty", "Optional ByVal first As Long = 0, Optional ByVal second As Long = 7", ",,2", "", 3, 1},
		{"recovery-empty", "Optional ByVal first As Long = 0, Optional ByVal second As Long = 7", ",second:=", "", 3, 1},
		{"unknown-default", "Optional ByVal first As Long = 32768", "", "", 3, 1},
		{"unknown-actual", "Optional ByVal first As Long = 7", "unknownValue", "", 3, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := "Option Explicit\nSub Entry()\nDim result As Long\nresult = Calculate(" + tc.actuals + ")\nEnd Sub\nFunction Calculate(" + tc.signature + ") As Long\nCalculate = 1\nEnd Function\n"
			path := writeSource(t, text)
			status, out, errOut := invoke("-project", "Experiment", "-attributes-known-empty", "-module", "Sample="+path)
			values := "value-assignments=1"
			if tc.values == 2 {
				values = "value-assignments=2"
			}
			calls := "calls=1"
			if tc.name == "recovery-empty" {
				calls = "calls=0"
				if !strings.Contains(out, "parser.recovery") {
					t.Fatalf("EP05 recovery was not preserved: %s", out)
				}
			}
			if status != tc.status || errOut != "" || !strings.Contains(out, calls) || !strings.Contains(out, values) || !strings.Contains(out, "compile.references-unverified") {
				t.Fatalf("OL command: %d %s %s", status, out, errOut)
			}
			if tc.code == "" {
				if strings.Contains(out, ": violation ") {
					t.Fatalf("OL command unexpected violation: %s", out)
				}
			} else if !strings.Contains(out, ": violation "+tc.code) {
				t.Fatalf("OL command missing %s: %s", tc.code, out)
			}
		})
	}
}

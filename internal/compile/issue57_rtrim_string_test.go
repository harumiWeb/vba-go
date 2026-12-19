package compile

import (
	"os"
	"testing"
)

func TestIssue57RTrimStringThroughTypedAPI(t *testing.T) {
	sourceBytes, err := os.ReadFile("testdata/issue57-rtrim-fixed-width.bas")
	if err != nil {
		t.Fatal(err)
	}
	input := Input{ProjectName: "P", ModuleName: "Issue57", Text: string(sourceBytes), AttributesKnownEmpty: true}
	for _, tc := range []struct{ name, argument, want string }{
		{"preserve indentation", "  A  ", "  A"},
		{"empty", "", ""},
		{"single space", " ", ""},
		{"all spaces", "     ", ""},
		{"internal spaces", " A B  ", " A B"},
		{"tab remains", "\t A\t ", "\t A\t"},
		{"full-width space remains", " A　 ", " A　"},
		{"supplementary character remains", "  😀 ", "  😀"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := tc.argument
			for range 2 {
				got, runErr := ExecuteStringRuntimeFunction(t.Context(), input, "Main", tc.argument, 10_000)
				if runErr != nil || got.Value.Type != "String" || got.Value.String != tc.want {
					t.Fatalf("Main(%q) = %+v, %v; want String %q", tc.argument, got.Value, runErr, tc.want)
				}
				if tc.argument != original {
					t.Fatalf("input changed from %q to %q", original, tc.argument)
				}
			}
		})
	}
}

func TestIssue57RTrimStringRejectsUnverifiedCallShapes(t *testing.T) {
	for _, tc := range []struct{ name, expression string }{
		{"wrong type", "RTrim$(1)"},
		{"missing argument", "RTrim$()"},
		{"extra argument", "RTrim$(payload, payload)"},
		{"unresolved argument", "RTrim$(missing)"},
		{"named argument", "RTrim$(Expression:=payload)"},
		{"bare name", "RTrim$"},
		{"dollarless LTrim remains unsupported", "LTrim(payload)"},
		{"local shadow", "Dim RTrim$\nProbe = RTrim$(payload)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := "Option Explicit\nPublic Function Probe(ByVal payload As String) As String\nProbe = " + tc.expression + "\nEnd Function\n"
			checked, checkErr := Check(Input{ProjectName: "P", ModuleName: "M", Text: source, AttributesKnownEmpty: true})
			if checkErr != nil || checked.ir == nil || checked.ir.coverage.complete() {
				t.Fatalf("unsupported RTrim$ shape passed checks: coverage=%+v err=%v", checked.ir, checkErr)
			}
		})
	}
}

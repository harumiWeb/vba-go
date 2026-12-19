package compilecli

import (
	"reflect"
	"strings"
	"testing"
)

// BRG02 uses the default production entry, without a strict-spec profile or
// inferred reference result. Other BRG facts and ADR-0003/0004 remain separate.
func checkByRefGroupedContract(t *testing.T, runBinary func([]string) (int, []byte, string)) {
	t.Helper()
	for _, eol := range []string{"\n", "\r\n"} {
		for _, tc := range []struct {
			name, args, params, locals, conflict string
			violations                           []string
		}{
			{"zero", "(0)", "a As Long", "", "(0)", nil},
			{"one", "(1)", "ByRef a As Long", "", "(1)", nil},
			{"boundary", "((32767))", "ByRef a As Long", "", "((32767))", nil},
			{"same-type", "((value))", "ByRef a As Long", "", "", nil},
			{"unsupported", "(32768)", "ByRef a As Long", "", "", nil},
			{"unsupported-string", "(s)", "ByRef a As Long", "", "", nil},
			{"direct", "value", "ByRef a As Long", "", "", nil},
			{"direct-mismatch", "s", "ByRef a As Long", "", "", []string{"compile.argument-type"}},
			{"missing", "", "ByRef a As Long", "", "", []string{"compile.argument-count"}},
			{"duplicate", "(1)", "ByRef a As Long", "Dim d As Long\nDim D As Long\n", "(1)", []string{"compile.duplicate-local"}},
			{"same-call-mismatch", "(0), s", "ByRef a As Long, b As Long", "", "(0)", []string{"compile.argument-type"}},
			{"both-independent", "((32767)), s", "ByRef a As Long, b As Long", "Dim d As Long\nDim D As Long\n", "((32767))", []string{"compile.duplicate-local", "compile.argument-type"}},
		} {
			t.Run(tc.name+"/"+strings.ReplaceAll(eol, "\n", "LF"), func(t *testing.T) {
				text := strings.ReplaceAll("Option Explicit\nSub Main()\n' 日本語😀\nDim result As Long\nDim value As Long\nDim s As String\n"+tc.locals+"result = Calculate("+tc.args+")\nEnd Sub\nFunction Calculate("+tc.params+") As Long\nCalculate = 1\nEnd Function\n", "\n", eol)
				path := inputFile(t, text)
				wantExit, wantVerdict := 3, "indeterminate"
				if len(tc.violations) != 0 {
					wantExit, wantVerdict = 1, "invalid"
				}
				status, data, stderr := runBinary(arguments(path))
				e := decode(t, data)
				if status != wantExit || stderr != "" || e.SchemaVersion != 1 || *e.Verdict != wantVerdict || e.Coverage.Complete || !e.DiagnosticsComplete || e.Input.TargetProfile != nil || e.Input.References != nil || e.Input.Constants != nil || e.Sources[0].ByteLength != len(text) {
					t.Fatalf("BRG02 ordinary: %d %s %s", status, data, stderr)
				}
				var got []string
				conflicts := 0
				for _, f := range e.Diagnostics {
					if f.Kind == "violation" {
						got = append(got, f.InternalCode)
					}
					if f.Code != nil || f.Microsoft != nil {
						t.Fatal("BRG02 fabricated public ID or Microsoft observation")
					}
					if tc.conflict != "" && f.InternalCode == "compile.call-arguments-unverified" && f.Primary != nil && f.Primary.Start == strings.Index(text, tc.conflict) {
						conflicts++
						start := strings.Index(text, tc.conflict)
						if f.Kind != "unverified" || f.Primary.SourceID != e.Sources[0].ID || f.Primary.End != start+len(tc.conflict) || f.Primary.Display.Start != bytePoint(text, start) || f.Primary.Display.End != bytePoint(text, start+len(tc.conflict)) || !strings.Contains(f.Message, "Integer") || !strings.Contains(f.Message, "ByRef Long") || len(f.Related) != 0 {
							t.Fatalf("BRG02 conflict facts/positions: %+v", f)
						}
					}
				}
				if !reflect.DeepEqual(got, tc.violations) || (tc.conflict != "" && conflicts != 1) || (tc.conflict == "" && conflicts != 0) {
					t.Fatalf("BRG02 violation/conflict separation: %v conflicts=%d", got, conflicts)
				}
				status, data, stderr = runBinary(bodyArguments(path))
				b := decodeBody(t, data)
				if status != wantExit || stderr != "" || b.SchemaVersion != 2 || *b.Verdict != wantVerdict || *b.BodyResult.Verdict == "valid" || b.BodyResult.Coverage.Complete || b.ProjectResult.Coverage.Complete || !reflect.DeepEqual(b.ProjectResult.Diagnostics, e.Diagnostics) || !reflect.DeepEqual(b.ProjectResult.Coverage, e.Coverage) {
					t.Fatalf("BRG02 initial body scope widened: %d %s %s", status, data, stderr)
				}
				status, data, stderr = runBinary(append(arguments(path), "--json=false"))
				if status != wantExit || stderr != "" || !strings.Contains(string(data), wantVerdict) {
					t.Fatalf("BRG02 text entry: %d %s %s", status, data, stderr)
				}
			})
		}
	}
}

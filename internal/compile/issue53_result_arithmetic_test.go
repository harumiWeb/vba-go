package compile

import (
	"strings"
	"testing"
)

func TestIssue53ResultArithmeticStructuredSources(t *testing.T) {
	const header = issue69Header + "' 日本語 😀\n"
	const chooser = header + `Dim mark As String
mark = Trim$(row)
Select Case mark
Case "A"
    Tally = 3
    Let Tally = Tally + 5
Case Else
    Tally = 7
    Tally = Tally * 2
End Select
End Function
`
	const loop = header + `Dim item(0 To 1) As Long
Dim i As Long
item(0) = 7
For i = 1 To 2
    Tally = Tally + (item(0) * 2)
Next i
Tally = Tally + Bump(i)
End Function
Private Function Bump(ByVal n As Long) As Long
Bump = -n + 1
End Function
`

	for _, tc := range []struct {
		name, text, input string
		value             int32
	}{
		{"case arm", chooser, " A ", 8},
		{"case else", chooser, "X", 14},
		{"array and private call", loop, "x", 26},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, newline := range []string{"\n", "\r\n"} {
				text := strings.ReplaceAll(tc.text, "\n", newline)
				in := issue69Input(text)
				for _, mode := range []ExecutionCheckMode{ExecutionCheckBasic, ExecutionCheckRuntime} {
					args := []ExecutionArgument{{Kind: ExecutionArgumentString, String: tc.input}}
					got, err := ExecuteFunction(t.Context(), in, "Tally", args, 100000, mode)
					if err != nil || got.Value.Type != "Long" || got.Value.Long != tc.value {
						t.Fatalf("newline %q mode %d: got %+v, %v, want Long %d", newline, mode, got, err, tc.value)
					}
				}
			}
		})
	}
}

func TestIssue53DirectStringResultConcatPreparation(t *testing.T) {
	const text = "Option Explicit\nPublic Function Join(ByVal row As String) As String\n" +
		"Join = \"x\"\nIf Len(row) > 0 Then\nJoin = Join & row\nEnd If\nEnd Function\n"
	for _, check := range []func(Input) (Result, error){Check, checkRuntime} {
		r, err := check(issue69Input(text))
		if err != nil || !r.ir.coverage.complete() {
			t.Fatalf("ordinary String result: %v, %+v", err, r.Gaps)
		}
		if _, err := procedureLocations(r.ir, &r.ir.procedures[0]); err != nil {
			t.Fatalf("direct String result slot preparation: %v", err)
		}
	}
}

package compile

import (
	"strings"
	"testing"
)

func TestTrimActualProcedureEvidence(t *testing.T) {
	const text = `Option Explicit

Public Function Main(ByVal row As String) As Long
    Main = WidthOf(Trim$(row))
End Function

Public Function Second(ByVal row As String) As Long
    Second = WidthOf(RTrim$(row))
End Function

Public Function Plain(ByVal row As String) As Long
    Plain = WidthOf(row)
End Function

Private Function WidthOf(ByVaL ToKeN As sTrInG) As Long
    WidthOf = Len(token)
End Function

Private Function Unused(ByVal token As String) As Long
    Unused = Len(token)
End Function
`
	for _, mode := range issue72Modes {
		t.Run(mode.name, func(t *testing.T) {
			m := issue72Checked(t, mode.check, text).ir
			other := issue72Checked(t, mode.check, text).ir
			if !m.coverage.complete() || !other.coverage.complete() {
				t.Fatalf("incomplete coverage: %+v / %+v", m.coverage, other.coverage)
			}
			if len(m.original.trimFormals) != 1 || len(m.original.trimCheckedResidue) != 0 {
				t.Fatal("shared formal or ordinary-call scope not preserved")
			}
			plainText := strings.NewReplacer("Trim$(row)", "row", "RTrim$(row)", "row").Replace(text)
			plain := issue72Checked(t, mode.check, plainText).ir
			if !plain.coverage.complete() || len(plain.original.trimActuals) != 0 || len(plain.original.trimCheckedResidue) != 0 {
				t.Fatal("ordinary calls acquired Trim evidence in a module without Trim syntax")
			}
			if _, _, err := prepareCallableModule(plain, "Main"); err != nil {
				t.Fatal(err)
			}
			for i, name := range []string{"Main", "Second", "Plain"} {
				proc := &m.procedures[i]
				if name == "Plain" {
					if len(proc.trimActuals) != 0 {
						t.Fatal("ordinary String argument acquired Trim evidence")
					}
				} else {
					if len(proc.trimActuals) != 1 || len(other.procedures[i].trimActuals) != 1 {
						t.Fatal("missing caller-local receipt")
					}
					p := m.original.trimActuals[proc.trimActuals[0].statement]
					secondSnapshot := other.original.trimActuals[other.procedures[i].trimActuals[0].statement]
					raw := m.original.module.Items[4].Parameters[0]
					if p.owner.id != proc.id || p.helper.id != m.procedures[3].id || p.formal.id == secondSnapshot.formal.id ||
						p.statement.Source() == secondSnapshot.statement.Source() {
						t.Fatal("conflated callers, callees or snapshots")
					}
					if !sameResultArithmeticEvidence(m.original.trimFormals[p.formal.id], raw) ||
						raw.Name.Text != "ToKeN" || raw.Type.Text != "sTrInG" || raw.Passing.Text != "ByVaL" {
						t.Fatal("lost original formal shape")
					}
				}
				for range 2 {
					programs, _, err := prepareCallableModule(m, name)
					if err != nil {
						t.Fatal(err)
					}
					// Each entry reaches the shared helper, but never the
					// other valid callers or the unused helper.
					if len(programs) != 2 {
						t.Fatalf("prepared %d procedures for %s", len(programs), name)
					}
				}
			}
		})
	}
}

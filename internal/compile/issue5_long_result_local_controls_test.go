package compile

import (
	"context"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/vm"
)

// These controls inspect only IR produced by ordinary source. They do not
// mutate facts, symbols, source trees or Bound operations.
func TestLongLocalResultStructuredControls(t *testing.T) {
	const text = issue5Dim + `Dim i As Long
Balance = 19
delta = 10 - bALANCE
If n > 0 Then
delta = 1
End If
For i = 1 To n
delta = 2
If n > 0 Then
Balance = Balance + 1
Else
delta = 3
delta = 4
End If
Next i
Do While delta > 0
delta = 0
Loop` + issue5End + `Public Function Peer(ByVal n As Long) As Long
Dim delta As Long
Dim mark As String
delta = Peer + n
Select Case mark
Case "A"
delta = 1
Case Else
delta = 2
End Select
Peer = delta
End Function
`
	r, err := Check(issue69Input(text))
	if err != nil || r.ir == nil || !r.ir.coverage.complete() || len(r.ir.procedures) != 2 {
		t.Fatalf("incomplete ordinary control: %+v %v", r, err)
	}
	p, peer := r.ir.procedures[0], r.ir.procedures[1]
	if len(p.longLocals) != 1 || p.longLocals[0].index != 1 || len(peer.longLocals) != 1 || len(peer.cases) != 1 {
		t.Fatal("missing direct or peer evidence")
	}
	for _, name := range []string{"Balance", "Peer"} {
		if _, _, err := prepareCallableModule(r.ir, name); err != nil {
			t.Fatalf("healthy %s: %v", name, err)
		}
	}
}

func TestLongLocalResultSourceCollisions(t *testing.T) {
	const stmt = "delta = Balance + 1\n"
	for _, text := range []string{
		strings.Replace(issue5Dim, "Public", "Private bALANCE As Long\nPublic", 1) + stmt + "End Function\n",
		strings.Replace(issue5Dim, "Public", "Private bALANCE As String\nPublic", 1) + stmt + "End Function\n",
		issue5Dim + stmt + "Dim DELTA() As String\nEnd Function\n",
		issue5Dim + stmt + "Dim DELTA As Long\nEnd Function\n",
		issue5Dim + stmt + "End Function\nPublic Function Balance() As Long\nEnd Function\n",
	} {
		r, err := Check(issue69Input(text))
		if err != nil || r.ir == nil || r.ir.coverage.complete() {
			t.Fatalf("unexpected collision result: %+v %v", r, err)
		}
		for _, proc := range r.ir.procedures {
			if len(proc.longLocals) != 0 {
				t.Fatalf("collision acquired local-result evidence: %s", text)
			}
		}
	}
	// An unrelated retained declaration does not suppress this local fact.
	text := strings.Replace(issue5Dim, "Public", "Private unrelated As String\nPublic", 1) + stmt + "End Function\n"
	r, err := Check(issue69Input(text))
	if err != nil || r.ir == nil || len(r.ir.procedures) != 1 || len(r.ir.procedures[0].longLocals) != 1 {
		t.Fatalf("unrelated declaration: %+v %v", r, err)
	}
}

func TestLongLocalResultSourceExecutionLimits(t *testing.T) {
	input := issue69Input(issue5Current)
	args := []ExecutionArgument{{Kind: ExecutionArgumentString, String: "R"}, {Kind: ExecutionArgumentLong, Long: 7}}
	for _, mode := range []ExecutionCheckMode{ExecutionCheckBasic, ExecutionCheckRuntime} {
		good, err := ExecuteFunction(t.Context(), input, "Balance", args, 1000, mode)
		if err != nil || good.Value != (ExecutionValue{Type: "Long", Long: -9}) || good.Instructions == 0 {
			t.Fatalf("control: %+v %v", good, err)
		}
		got, err := ExecuteFunction(t.Context(), input, "Balance", args, good.Instructions, mode)
		if err != nil || got != good {
			t.Fatalf("exact source budget: %+v %v", got, err)
		}
		for budget := uint64(1); budget < good.Instructions; budget++ {
			got, err := ExecuteFunction(t.Context(), input, "Balance", args, budget, mode)
			issue69Failure(t, got, err, vm.ErrorClassResourceLimit, ExecutionBudget)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		got, err = ExecuteFunction(ctx, input, "Balance", args, 1000, mode)
		if issue69Failure(t, got, err, vm.ErrorClassCancellation, ExecutionCancelled).HasLocation() {
			t.Fatal("pre-cancellation acquired an instruction span")
		}
		for tick := 1; tick < int(good.Instructions); tick++ {
			ctx, cancel := context.WithCancel(t.Context())
			got, err := ExecuteFunction(&issue69Cancel{ctx, cancel, tick}, input, "Balance", args, 1000, mode)
			cancel()
			issue69Failure(t, got, err, vm.ErrorClassCancellation, ExecutionCancelled)
		}
	}
}

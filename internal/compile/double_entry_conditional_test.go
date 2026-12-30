package compile

import (
	"math"
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

const pickDoubleHeader = "Option Explicit\nPublic Function Pick(ByVal a As Double, ByVal b As Double) As Double\n"

func TestDoubleEntryNoLocalConditional(t *testing.T) {
	for _, tc := range []struct {
		name, body, selected string
		want                 float64
	}{
		{"true", "#If True Then\n    Pick = a\n#End If\n", "a", 3},
		{"false-else", "#If False Then\n    Pick = a\n#Else\n    Pick = b\n#End If\n", "b", 4},
		{"plain", "    Pick = a\n", "a", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := doubleInput(pickDoubleHeader + tc.body + "End Function\n")
			got, err := ExecuteFunction(t.Context(), input, "Pick", doubleArguments(3, 4), 2, ExecutionCheckRuntime)
			if err != nil || got.Value.Type != "Double" || math.Float64bits(got.Value.Double) != math.Float64bits(tc.want) || got.Instructions != 2 {
				t.Fatalf("result=%+v, error=%v", got, err)
			}
			r, err := checkRuntime(input)
			if err != nil || r.ir == nil || !r.ir.coverage.complete() {
				t.Fatalf("check: gaps=%+v, error=%v", r.Gaps, err)
			}
			body := r.sourceModule.Items[1].Body
			if len(body) != 1 || body[0].Kind != syntax.Assignment || body[0].Value.Text != tc.selected ||
				body[0].Value.Span.Source() != r.sourceModule.Source {
				t.Fatalf("normalized body=%+v", body)
			}
			if _, _, _, err := prepareFunctionWithTargets(r.ir, "Pick", nil, false); err != nil {
				t.Fatalf("direct prepare: %v", err)
			}
		})
	}
}

func TestDoubleEntryNoLocalLegacyBoundaries(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"unknown", "#If UnknownFlag Then\n    Pick = a\n#End If\n"},
		{"active-conditional-local", "#If True Then\n    Dim fee As Double\n#End If\n    Pick = a\n"},
		{"unselected-double-local", "#If False Then\n    Dim a As Double\n#Else\n    Pick = a\n#End If\n"},
		{"active-long-local", "#If True Then\n    Dim fee As Long\n#End If\n    Pick = a\n"},
		{"directive-before-local", "#If True Then\n#End If\n    Dim fee As Double\n    fee = a\n    Pick = fee\n"},
		{"directive-after-local", "    Dim fee As Double\n    fee = a\n#If True Then\n    Pick = fee\n#End If\n"},
		{"extra-statement", "    Pick = a\n    Exit Function\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := doubleInput(pickDoubleHeader + tc.body + "End Function\n")
			got, err := ExecuteFunction(t.Context(), input, "Pick", doubleArguments(3, 4), 20, ExecutionCheckRuntime)
			requireMixedRouteFailure(t, got, err, ExecutionUnsupported)
		})
	}
}

func TestDoubleEntryNoLocalRejectsHiddenSource(t *testing.T) {
	for _, body := range []string{
		"    Dim a As Double\n    Pick = a\n",
		"#If True Then\n    Dim a As Long\n#End If\n    Pick = a\n",
		"#If UnknownFlag Then\n    Pick = b\n#End If\n    Pick = a\n",
		"    Exit Function\n    Pick = a\n",
	} {
		snap, err := source.NewSnapshot(pickDoubleHeader + body + "End Function\n")
		if err != nil {
			t.Fatal(err)
		}
		raw, err := parseSourceInContext(snap, nil, true)
		if err != nil || len(raw.Items) != 2 {
			t.Fatalf("parse error=%v items=%d", err, len(raw.Items))
		}
		proc := raw.Items[1]
		if len(proc.Body) != 2 || proc.Body[1].Kind != syntax.Assignment || proc.Body[1].Value.Text != "a" {
			t.Fatalf("fixture body=%+v", proc.Body)
		}
		proc.Body = proc.Body[1:]
		if _, invalid := doubleBodySource(proc); invalid == nil {
			t.Fatalf("incomplete normalized body admitted for %q", body)
		}
	}
}

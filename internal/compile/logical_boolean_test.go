package compile

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func logicalProbe(expression string) Input {
	return Input{ProjectName: "LogicalExperiment", ModuleName: "LogicalModule", AttributesKnownEmpty: true,
		Text: "Option Explicit\nPublic Function Probe(ByVal unused As Long) As Long\nIf " + expression + " Then\nProbe = 1\nElse\nProbe = 0\nEnd If\nEnd Function\n"}
}

func TestBooleanAndOrTruthTablesAndBoundStructure(t *testing.T) {
	for _, op := range []string{"And", "Or"} {
		for _, left := range []bool{false, true} {
			for _, right := range []bool{false, true} {
				expression := strings.ToLower(strconvBool(left)) + " " + op + " " + strings.ToLower(strconvBool(right))
				input := logicalProbe(expression)
				checked, err := Check(input)
				if err != nil || len(checked.Gaps) != 0 || len(checked.Violations) != 0 || checked.ir == nil || !checked.ir.coverage.complete() {
					t.Fatalf("static Boolean expression %q: gaps=%+v violations=%+v err=%v", expression, checked.Gaps, checked.Violations, err)
				}
				condition := checked.ir.procedures[0].operations[0].branch
				if condition == nil || condition.condition.binary == nil || condition.condition.binary.operator.Text != op || condition.condition.typ != "Boolean" || condition.condition.binary.leftConversion != (letConversion{"Boolean", "Boolean"}) || condition.condition.binary.rightConversion != (letConversion{"Boolean", "Boolean"}) {
					t.Fatalf("Boolean bound IR %q: %+v", expression, condition)
				}
				result, err := ExecuteLongFunction(context.Background(), input, "Probe", 0, 100)
				want := left && right
				if op == "Or" {
					want = left || right
				}
				if err != nil || result.Value.Type != "Long" || result.Value.Long != boolLong(want) {
					t.Fatalf("Probe with %q = %+v, %v; want %t", expression, result, err, want)
				}
			}
		}
	}
	for _, tc := range []struct {
		expression string
		want       int32
	}{
		{"Not True Or False And True", 0}, // Not > And > Or
		{"True Or False And False", 1},
		{"(True Or False) And False", 0},
		{"Not (True Or False) And True", 0},
		{"1 < 2 And 3 < 4 Or False", 1},
		{"1 < 2 Or 3 < 4 And 4 < 3", 1}, // A Or (B And C), not (A Or B) And C
	} {
		result, err := ExecuteLongFunction(context.Background(), logicalProbe(tc.expression), "Probe", 0, 200)
		if err != nil || result.Value.Long != tc.want {
			t.Fatalf("Probe(%q) = %+v, %v; want %d", tc.expression, result, err, tc.want)
		}
	}
}

func TestBooleanAndEvaluatesRightOperandAndPreservesFailures(t *testing.T) {
	base, err := ExecuteLongFunction(context.Background(), logicalProbe("True"), "Probe", 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	combined, err := ExecuteLongFunction(context.Background(), logicalProbe("True And False"), "Probe", 0, 200)
	if err != nil || combined.Instructions != base.Instructions+2 { // one right literal and one And opcode
		t.Fatalf("right Boolean and operator must each execute once: base=%d combined=%d err=%v", base.Instructions, combined.Instructions, err)
	}
	for _, expression := range []string{"False And (32767 + 1 = 0)", "True Or (32767 + 1 = 0)"} {
		input := logicalProbe(expression)
		_, err = ExecuteLongFunction(context.Background(), input, "Probe", 0, 200)
		executionErr, ok := errors.AsType[*ExecutionError](err)
		if !ok || executionErr.Code != ExecutionOverflow || !executionErr.Span.HasLocation() {
			t.Fatalf("right operand of %s was skipped or error classification/span lost: %v", expression, err)
		}
		start, end := executionErr.Span.Bounds()
		if got := input.Text[start:end]; got != "+" {
			t.Fatalf("right operand error span=%q, want +", got)
		}
	}
	_, err = ExecuteLongFunction(context.Background(), logicalProbe("True Or False"), "Probe", 0, 1)
	if executionErr, ok := errors.AsType[*ExecutionError](err); !ok || executionErr.Code != ExecutionBudget {
		t.Fatalf("Boolean operator did not consume instruction budget: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = ExecuteLongFunction(ctx, logicalProbe("True And False"), "Probe", 0, 100)
	if executionErr, ok := errors.AsType[*ExecutionError](err); !ok || executionErr.Code != ExecutionCancelled {
		t.Fatalf("Boolean evaluation lost cancellation: %v", err)
	}
}

func TestBooleanLogicalOperandsOutsideStaticBooleanStayUnverified(t *testing.T) {
	for _, tc := range []struct{ declarations, expression string }{
		{"", "1 And True"}, {"", "Null Or False"}, {"", "Empty And True"},
		{"Dim v As Variant\n", "v And True"}, {"", "absent And True"},
	} {
		text := "Option Explicit\nSub Work()\nDim flag As Boolean\n" + tc.declarations + "flag = " + tc.expression + "\nEnd Sub\n"
		r := checked(t, text)
		if len(r.ValueAssignments) != 0 || len(r.Violations) != 0 || r.ir.coverage.complete() || len(r.Gaps) == 0 {
			t.Fatalf("non-Boolean operand %q should stay unverified: %+v", tc.expression, r)
		}
	}
	text := "Option Explicit\nSub Work()\nDim flag As Boolean\nflag = True\nflag = flag And Not False\nEnd Sub\n"
	r := checked(t, text)
	if len(r.ValueAssignments) != 2 || len(r.Gaps) != 0 || len(r.Violations) != 0 || !r.ir.coverage.complete() {
		t.Fatalf("Boolean local operand did not bind statically: %+v", r)
	}
}

func strconvBool(value bool) string {
	if value {
		return "True"
	}
	return "False"
}
func boolLong(value bool) int32 {
	if value {
		return 1
	}
	return 0
}

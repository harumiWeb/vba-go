package compile

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/vm"
)

// UM01..UM05 expectations are specified by pinned MS-VBAL 3.0 §§5.6.9.1,
// 5.6.9.3 and 5.6.9.3.1; these are internal implementation tests, not Excel observations.

func unaryMinusInput(expression string) Input {
	return Input{
		ProjectName: "UnaryMinusProject", ModuleName: "UnaryMinusModule", AttributesKnownEmpty: true,
		Text: "Option Explicit\nPublic Function Calculate(ByVal amount As Long) As Long\nCalculate = " + expression + "\nEnd Function\n",
	}
}

func TestUnaryMinusKeepsCheckedIntegerAndLongTypes(t *testing.T) {
	for _, tc := range []struct {
		expression string
		wantType   string
		wantShape  string
	}{
		{"-amount", "Long", "unary"},
		{"-1", "Integer", "unary"},
		{"-(0 - 32767)", "Integer", "unary"},
		{"-amount * 2", "Long", "binary"},
		{"-(amount * 2)", "Long", "unary"},
		{"(-amount) + 3", "Long", "binary"},
	} {
		t.Run(tc.expression, func(t *testing.T) {
			text := unaryMinusInput(tc.expression).Text
			r := checked(t, text)
			if len(r.Gaps) != 0 || len(r.Violations) != 0 || len(r.ValueAssignments) != 1 || !r.ir.coverage.complete() {
				t.Fatalf("unary assignment did not bind completely: %+v", r)
			}
			value := r.ir.procedures[0].operations[0].assignment.value
			if value.typ != tc.wantType || value.site.Text != tc.expression {
				t.Fatalf("unary type/site = %s %q; want %s %q", value.typ, value.site.Text, tc.wantType, tc.expression)
			}
			var unary *boundValue
			if tc.wantShape == "unary" {
				if value.unary != nil {
					unary = &value
				} else if value.group != nil && value.group.unary != nil {
					unary = value.group
				}
			} else if value.binary != nil {
				left := value.binary.left
				if left.group != nil {
					left = *left.group
				}
				if left.unary != nil {
					unary = &left
				}
			}
			if unary == nil || unary.unary.typ != tc.wantType || !unary.unarySpan.HasLocation() || mustSpanText(t, unary.unarySpan) != "-" {
				t.Fatalf("checked unary operator/type lost: %+v", value)
			}
			if tc.wantType == "Integer" && unary.unary.typ != "Integer" {
				t.Fatalf("Integer unary operand widened: %+v", unary)
			}
		})
	}
}

func TestUnaryMinusLowersTypedZeroAndExistingSubtract(t *testing.T) {
	for _, tc := range []struct {
		expression string
		typ        string
		zeroOp     vm.Op
		operandOp  vm.Op
	}{
		{"-amount", "Long", vm.PushLong, vm.LoadLong},
		{"-1", "Integer", vm.PushInteger, vm.PushInteger},
	} {
		t.Run(tc.expression, func(t *testing.T) {
			r := checked(t, unaryMinusInput(tc.expression).Text)
			program, _, _, err := prepareLongFunction(r.ir, "Calculate")
			if err != nil || len(program) != 1 || len(program[0].Value) < 3 {
				t.Fatalf("lowering: program=%+v err=%v", program, err)
			}
			value := program[0].Value
			if value[0].Op != tc.zeroOp || value[0].Integer != 0 || value[0].Type != tc.typ || value[1].Op != tc.operandOp || value[2].Op != vm.Subtract || value[2].Type != tc.typ || mustSpanText(t, value[2].Span) != "-" {
				t.Fatalf("typed unary lowering = %+v; want %s zero, one operand, and Subtract at '-'", value, tc.typ)
			}
		})
	}
}

func TestUnaryMinusExecutesOnceWithPrecedenceAndParentheses(t *testing.T) {
	for _, tc := range []struct {
		expression string
		argument   int32
		want       int32
	}{
		{"-amount", 12, -12},
		{"-amount", 0, 0},
		{"-amount * 2 + 3", 12, -21},
		{"-(amount * 2 + 3)", 12, -27},
		{"(-amount) + 3", 12, -9},
		{"-1", 12, -1},
	} {
		t.Run(tc.expression+"/"+strconv.FormatInt(int64(tc.argument), 10), func(t *testing.T) {
			result, err := ExecuteFunction(t.Context(), unaryMinusInput(tc.expression), "Calculate", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: tc.argument}}, 1000, ExecutionCheckRuntime)
			if err != nil || result.Value.Type != "Long" || result.Value.Long != tc.want {
				t.Fatalf("Calculate(%d) = %+v, %v; want Long %d", tc.argument, result.Value, err, tc.want)
			}
		})
	}

	const callSource = `Option Explicit
Public Function Calculate(ByVal amount As Long) As Long
Calculate = -Bump(amount)
End Function
Private Function Bump(ByVal amount As Long) As Long
Bump = amount + 1
End Function
`
	r, err := ExecuteFunction(t.Context(), Input{ProjectName: "UnaryMinusProject", ModuleName: "UnaryMinusModule", AttributesKnownEmpty: true, Text: callSource}, "Calculate", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: 12}}, 1000, ExecutionCheckRuntime)
	if err != nil || r.Value.Type != "Long" || r.Value.Long != -13 {
		t.Fatalf("single call operand = %+v, %v; want Long -13", r.Value, err)
	}
	checkedCall := checked(t, callSource)
	program, _, _, err := prepareLongFunction(checkedCall.ir, "Calculate")
	if err != nil || countCallFunctionInstructions(program) != 1 {
		t.Fatalf("unary Function operand lowering contains %d calls, err=%v; want one", countCallFunctionInstructions(program), err)
	}
}

func TestUnaryMinusComparisonOperandRetainsIntegerType(t *testing.T) {
	const text = "Option Explicit\nSub Check()\nDim flag As Boolean\nflag = -1 < 2\nEnd Sub\n"
	r := checked(t, text)
	if len(r.Gaps) != 0 || len(r.Violations) != 0 || !r.ir.coverage.complete() || len(r.ValueAssignments) != 1 {
		t.Fatalf("checked unary comparison incomplete: %+v", r)
	}
	value := r.ValueAssignments[0].expression
	if value == nil || value.kind != syntax.ComparisonExpression || value.left == nil || value.left.kind != syntax.UnaryExpression || value.left.typ != "Integer" || value.typ != "Boolean" {
		t.Fatalf("unary comparison types = %+v; want Integer operand and Boolean result", value)
	}
}

func countCallFunctionInstructions(program []vm.Instruction) int {
	count := 0
	for _, instruction := range program {
		if instruction.Op == vm.CallFunction {
			count++
		}
		count += countCallFunctionInstructions(instruction.Value)
		count += countCallFunctionInstructions(instruction.Start)
		count += countCallFunctionInstructions(instruction.End)
		count += countCallFunctionInstructions(instruction.Step)
		count += countCallFunctionInstructions(instruction.Body)
		count += countCallFunctionInstructions(instruction.Condition)
		count += countCallFunctionInstructions(instruction.Then)
		count += countCallFunctionInstructions(instruction.Else)
		for _, argument := range instruction.Arguments {
			count += countCallFunctionInstructions(argument)
		}
	}
	return count
}

func TestUnaryMinusOverflowUsesOperatorSpanAndPreservesExecutionFailures(t *testing.T) {
	for _, tc := range []struct {
		name     string
		input    Input
		argument int32
		operator string
	}{
		{name: "Long minimum", input: unaryMinusInput("-amount"), argument: math.MinInt32, operator: "-amount"},
		{name: "Integer minimum", input: unaryMinusInput("-(0 - 32767 - 1)"), operator: "-("},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ExecuteFunction(t.Context(), tc.input, "Calculate", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: tc.argument}}, 1000, ExecutionCheckRuntime)
			executionErr, ok := errors.AsType[*ExecutionError](err)
			if !ok || executionErr.Code != ExecutionOverflow || !executionErr.Span.HasLocation() {
				t.Fatalf("overflow = %v; want guest Error 6", err)
			}
			start, end := executionErr.Span.Bounds()
			wantStart := strings.Index(tc.input.Text, tc.operator)
			if executionErr.Span.Source().Text() != tc.input.Text || start != wantStart || end != start+1 || tc.input.Text[start:end] != "-" {
				t.Fatalf("overflow span [%d,%d) = %q; want unary operator at %d", start, end, tc.input.Text[start:end], wantStart)
			}
		})
	}

	input := unaryMinusInput("-amount")
	_, err := ExecuteFunction(t.Context(), input, "Calculate", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: 12}}, 1, ExecutionCheckRuntime)
	if executionErr, ok := errors.AsType[*ExecutionError](err); !ok || executionErr.Code != ExecutionBudget {
		t.Fatalf("limited unary execution = %v; want budget exhaustion", err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ExecuteFunction(cancelled, input, "Calculate", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: 12}}, 100, ExecutionCheckRuntime); err == nil {
		t.Fatal("cancelled unary execution succeeded")
	} else if executionErr, ok := errors.AsType[*ExecutionError](err); !ok || executionErr.Code != ExecutionCancelled {
		t.Fatalf("cancelled unary execution = %v; want cancellation", err)
	}
}

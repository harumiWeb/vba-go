package compile

// Issue #44 expectations use the repository-pinned MS-VBAL Revision 3.0:
// §5.6.2.1 produces the Function result value, §5.6.9.5 gives Long relational
// comparisons a Boolean result, and §5.4.2.8 evaluates that Boolean in If.
// The 4999/5000 expectations come from the explicit Shipping body below.

import (
	"context"
	"errors"
	"strings"
	"testing"
)

const issue44ShippingSource = `Option Explicit
Public Function Main(ByVal amount As Long) As Long
If Shipping(amount) > 0 Then
Main = 1
Else
Main = 0
End If
End Function
Private Function Shipping(ByVal amount As Long) As Long
If amount < 5000 Then
Shipping = 1
Else
Shipping = 0
End If
End Function
`

func issue44Input(text string) Input {
	return Input{ProjectName: "Issue44", ModuleName: "ShippingModule", Text: text, AttributesKnownEmpty: true}
}

func TestIssue44CheckedLongFunctionComparisonExecution(t *testing.T) {
	for _, tc := range []struct {
		name, condition string
		want            int32
	}{
		{"call-left-below-threshold", "Shipping(amount) > 0", 1},
		{"call-left-at-threshold", "Shipping(amount) > 0", 0},
		{"call-left-parenthesized", "((Shipping(amount))) > 0", 1},
		{"call-right-below-threshold", "0 < Shipping(amount)", 1},
		{"call-right-at-threshold", "0 < Shipping(amount)", 0},
		{"call-right-parenthesized", "0 < ((Shipping(amount)))", 1},
		{"whole-comparison-parenthesized", "((Shipping(amount) > 0))", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			amount := int32(4999)
			if strings.Contains(tc.name, "at-threshold") {
				amount = 5000
			}
			source := strings.Replace(issue44ShippingSource, "Shipping(amount) > 0", tc.condition, 1)
			checked, err := Check(issue44Input(source))
			if err != nil || len(checked.Violations) != 0 || len(checked.Gaps) != 0 || checked.ir == nil || !checked.ir.coverage.complete() {
				t.Fatalf("checked comparison incomplete: violations=%+v gaps=%+v err=%v", checked.Violations, checked.Gaps, err)
			}
			condition := checked.ir.procedures[0].operations[0].branch.condition
			for condition.group != nil {
				condition = *condition.group
			}
			if condition.typ != "Boolean" || condition.binary == nil {
				t.Fatalf("checked-call comparison result = %+v; want Boolean binary", condition)
			}
			binary := condition.binary
			callOperand, integerOperand := binary.left, binary.right
			if strings.HasPrefix(tc.condition, "0 <") {
				callOperand, integerOperand = binary.right, binary.left
			}
			for callOperand.group != nil {
				callOperand = *callOperand.group
			}
			if callOperand.typ != "Long" || callOperand.call == nil || callOperand.call.target == (boundID{}) || integerOperand.typ != "Integer" || binary.leftConversion.to != "Long" || binary.rightConversion.to != "Long" {
				t.Fatalf("comparison lost checked call/type/coercion facts: %+v", binary)
			}
			result, err := ExecuteLongFunction(context.Background(), issue44Input(source), "Main", amount, 1000)
			if err != nil || result.Value.Type != "Long" || result.Value.Long != tc.want {
				t.Fatalf("Main(%d) = %+v, %v; want Long %d", amount, result.Value, err, tc.want)
			}
		})
	}
}

func TestIssue44CheckedLongFunctionComparisonMatchesLocalControl(t *testing.T) {
	localSource := strings.Replace(issue44ShippingSource,
		"If Shipping(amount) > 0 Then",
		"Dim shippingAmount As Long\nshippingAmount = Shipping(amount)\nIf shippingAmount > 0 Then", 1)
	for _, amount := range []int32{4999, 5000} {
		got, err := ExecuteLongFunction(context.Background(), issue44Input(issue44ShippingSource), "Main", amount, 1000)
		control, controlErr := ExecuteLongFunction(context.Background(), issue44Input(localSource), "Main", amount, 1000)
		if err != nil || controlErr != nil || got.Value != control.Value {
			t.Fatalf("direct/local Main(%d) = %+v, %v / %+v, %v", amount, got.Value, err, control.Value, controlErr)
		}
		want := int32(1)
		if amount == 5000 {
			want = 0
		}
		if got.Value.Type != "Long" || got.Value.Long != want {
			t.Fatalf("Main(%d) = %+v; want Long %d", amount, got.Value, want)
		}
	}
}

func TestIssue44FunctionCallMustBeDirectComparisonOperand(t *testing.T) {
	for _, condition := range []string{
		"Shipping(amount) + 1 > 0",
		"0 < Shipping(amount) + 1",
		"-Shipping(amount) > 0",
		"0 < -(Shipping(amount))",
	} {
		t.Run(condition, func(t *testing.T) {
			source := strings.Replace(issue44ShippingSource,
				"If Shipping(amount) > 0 Then", "If "+condition+" Then", 1)
			checked, err := Check(issue44Input(source))
			if err != nil || checked.ir == nil || checked.ir.coverage.complete() {
				var complete bool
				if checked.ir != nil {
					complete = checked.ir.coverage.complete()
				}
				t.Fatalf("condition %q: complete=%t gaps=%+v violations=%+v err=%v", condition, complete, checked.Gaps, checked.Violations, err)
			}
			found := false
			for _, gap := range checked.Gaps {
				if (gap.Code == "compile.comparison-unverified" || gap.Code == "compile.if-condition-unverified") && gap.Span.Source() == checked.ir.source {
					start, end := gap.Span.Bounds()
					if got := checked.ir.source.Text()[start:end]; got == condition {
						found = true
					}
				}
			}
			if !found {
				t.Fatalf("nested Function call lost the comparison boundary diagnostic: %+v", checked.Gaps)
			}
			if branch := checked.ir.procedures[0].operations[0].branch; branch == nil || branch.condition.typ != "" {
				t.Fatalf("condition %q retained checked Boolean facts: %+v", condition, branch)
			}
		})
	}
}

func TestIssue44DoesNotBroadenSubArithmeticDiagnostic(t *testing.T) {
	const source = `Option Explicit
Public Function Main(ByVal amount As Long) As Long
Main = Shipping(amount) + 1
End Function
Private Sub Shipping(ByVal amount As Long)
End Sub
`
	checked, err := Check(issue44Input(source))
	if err != nil || checked.ir == nil || checked.ir.coverage.complete() {
		t.Fatalf("Sub arithmetic unexpectedly checked: %+v err=%v", checked, err)
	}
	lookupGap, subViolation := false, false
	for _, gap := range checked.Gaps {
		lookupGap = lookupGap || gap.Code == "compile.call-lookup-unverified"
	}
	for _, violation := range checked.Violations {
		subViolation = subViolation || violation.Code == "compile.sub-value"
	}
	if !lookupGap || subViolation {
		t.Fatalf("comparison change altered Sub arithmetic classification: gaps=%+v violations=%+v", checked.Gaps, checked.Violations)
	}
}

func TestIssue44ComparisonPreservesUnsupportedCallAndValueBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name, source, code string
	}{
		{"unresolved function", `Option Explicit
Public Function Main(ByVal amount As Long) As Long
If Missing(amount) > 0 Then
Main = 1
End If
End Function
`, "compile.call-lookup-unverified"},
		{"non-Long function", `Option Explicit
Public Function Main(ByVal amount As Long) As Long
If DecimalResult(amount) > 0 Then
Main = 1
End If
End Function
Private Function DecimalResult(ByVal amount As Long) As Double
DecimalResult = amount
End Function
`, "compile.call-return-unverified"},
		{"String-return function", `Option Explicit
Public Function Main(ByVal amount As Long) As Long
If TextResult(amount) > 0 Then
Main = 1
End If
End Function
Private Function TextResult(ByVal amount As Long) As String
TextResult = "value"
End Function
`, "compile.call-lookup-unverified"},
		{"ambiguous same-module functions", `Option Explicit
Public Function Main(ByVal amount As Long) As Long
If Shipping(amount) > 0 Then
Main = 1
End If
End Function
Private Function Shipping(ByVal amount As Long) As Long
Shipping = amount
End Function
Private Function SHIPPING(ByVal amount As Long) As Long
SHIPPING = amount
End Function
`, "compile.call-lookup-unverified"},
		{"local value shadows a Sub spelling", `Option Explicit
Public Function Main(ByVal amount As Long) As Long
Dim Shipping As Long
If Shipping(amount) > 0 Then
Main = 1
End If
End Function
Private Sub Shipping(ByVal amount As Long)
End Sub
`, "compile.call-lookup-unverified"},
		{"Sub used as a value", `Option Explicit
Public Function Main(ByVal amount As Long) As Long
If Shipping(amount) > 0 Then
Main = 1
End If
End Function
Private Sub Shipping(ByVal amount As Long)
End Sub
`, "compile.sub-value"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := Check(issue44Input(tc.source))
			if err != nil || result.ir == nil || result.ir.coverage.complete() {
				t.Fatalf("unsupported case became complete: %+v err=%v", result, err)
			}
			for _, violation := range result.Violations {
				if tc.name != "ambiguous same-module functions" && string(violation.Code) != tc.code {
					t.Fatalf("unexpected violation: %+v; wanted %s", violation, tc.code)
				}
			}
			if tc.code == "compile.sub-value" {
				if len(result.Violations) != 1 || result.Violations[0].Span.Source() != result.ir.source || result.Violations[0].Previous.Source() != result.ir.source || len(result.Calls) != 0 {
					t.Fatalf("known Sub value use lost its source/declaration distinction: %+v", result)
				}
				start, end := result.Violations[0].Span.Bounds()
				if got := result.ir.source.Text()[start:end]; got != "Shipping(amount)" {
					t.Fatalf("Sub value violation span = %q", got)
				}
				start, end = result.Violations[0].Previous.Bounds()
				if got := result.ir.source.Text()[start:end]; got != "Shipping" {
					t.Fatalf("Sub declaration span = %q", got)
				}
				return
			}
			found := false
			for _, gap := range result.Gaps {
				found = found || tc.code == "" || string(gap.Code) == tc.code
			}
			if !found || len(result.ValueAssignments) == 0 || len(result.ir.procedures[0].operations) == 0 || result.ir.procedures[0].operations[0].branch == nil || result.ir.procedures[0].operations[0].branch.condition.typ != "" {
				t.Fatalf("missing boundary diagnostic %s: gaps=%+v violations=%+v", tc.code, result.Gaps, result.Violations)
			}
		})
	}

	const arraySource = `Option Explicit
Public Function Main(ByVal amount As Long) As Long
Dim values(0 To 1) As Long
values(0) = amount
If values(0) > 0 Then
Main = 1
End If
End Function
`
	result, err := Check(issue44Input(arraySource))
	if err != nil || len(result.Gaps) != 0 || len(result.Violations) != 0 || result.ir == nil || !result.ir.coverage.complete() {
		t.Fatalf("array element comparison changed value resolution: %+v err=%v", result, err)
	}
	condition := result.ir.procedures[0].operations[1].branch.condition
	if condition.binary == nil || condition.binary.left.array == nil || condition.binary.left.call != nil || condition.binary.left.typ != "Long" {
		t.Fatalf("array read was confused with a Function call: %+v", condition)
	}
	const unindexedArraySource = `Option Explicit
Public Function Main(ByVal amount As Long) As Long
Dim values(0 To 1) As Long
If values() > 0 Then
Main = 1
End If
End Function
`
	unindexed, err := Check(issue44Input(unindexedArraySource))
	if err != nil || unindexed.ir == nil || unindexed.ir.coverage.complete() || len(unindexed.Calls) != 0 || len(unindexed.Gaps) == 0 || len(unindexed.ValueAssignments) == 0 {
		t.Fatalf("unindexed array was treated as a Function value: %+v err=%v", unindexed, err)
	}
	const intrinsicSource = `Option Explicit
Public Function Main() As Long
If Mid$("shipping", 1, 1) = "s" Then
Main = 1
Else
Main = 0
End If
End Function
`
	intrinsic, err := Check(issue44Input(intrinsicSource))
	if err != nil || intrinsic.ir == nil || !intrinsic.ir.coverage.complete() || len(intrinsic.Gaps) != 0 || len(intrinsic.Violations) != 0 {
		t.Fatalf("existing String intrinsic comparison changed: gaps=%+v violations=%+v err=%v", intrinsic.Gaps, intrinsic.Violations, err)
	}
}

func TestIssue44HelperRuntimeErrorRetainsNumberAndSourceSpan(t *testing.T) {
	const text = `Option Explicit
Public Function Main(ByVal amount As Long) As Long
If Shipping(amount) > 0 Then
Main = 1
End If
End Function
Private Function Shipping(ByVal amount As Long) As Long
Shipping = amount + 1
End Function
`
	_, err := ExecuteLongFunction(context.Background(), issue44Input(text), "Main", 2147483647, 1000)
	var executionErr *ExecutionError
	if !errors.As(err, &executionErr) || executionErr.Code != ExecutionOverflow || !executionErr.Span.HasLocation() || executionErr.Span.Source().Text() != text {
		t.Fatalf("helper failure = %v; want overflow with original source span", err)
	}
	start, end := executionErr.Span.Bounds()
	if got := text[start:end]; got != "+" {
		t.Fatalf("helper failure span = %q; want +", got)
	}
}

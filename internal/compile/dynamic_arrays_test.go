package compile

import (
	"errors"
	"strings"
	"testing"
)

func TestDynamicStringArrayReDimExecution(t *testing.T) {
	const body = `Option Explicit
Public Function Probe(ByVal text As String) As Long
Dim a() As String
ReDim a(-2 To -1)
a(-2) = "old"
a(-1) = text
Probe = Len(a(-1))
End Function
`
	got, err := ExecuteStringLongFunction(t.Context(), Input{ProjectName: "DynamicArray", ModuleName: "DynamicArrayModule", Text: body, AttributesKnownEmpty: true}, "Probe", "😀a", 1000)
	if err != nil || got.Value.Long != 3 {
		t.Fatalf("negative-bound String array Len = %+v, %v; want 3 UTF-16 code units", got, err)
	}
}

func TestDynamicStringArrayReDimResetsAndChangesBounds(t *testing.T) {
	const body = `Option Explicit
Public Function Probe(ByVal text As String) As Long
Dim a() As String
ReDim a(3 To 4)
a(3) = text
ReDim a(8 To 9)
Probe = Len(a(8))
End Function
`
	got, err := ExecuteStringLongFunction(t.Context(), Input{ProjectName: "DynamicArray", ModuleName: "DynamicArrayModule", Text: body, AttributesKnownEmpty: true}, "Probe", "not empty", 1000)
	if err != nil || got.Value.Long != 0 {
		t.Fatalf("re-dimensioned String element length = %+v, %v; want empty String", got, err)
	}
}

func TestDynamicStringArrayReDimPreserveLifecycle(t *testing.T) {
	for _, tc := range []struct {
		name, setup, check string
		want               int32
	}{
		{
			name: "grow keeps values and initializes new elements",
			setup: `ReDim a(2 To 3)
a(2) = "x"
a(3) = "yz"
ReDim Preserve a(2 To 5)`,
			check: "Len(a(2)) * 100 + Len(a(3)) * 10 + Len(a(4)) + Len(a(5))",
			want:  120,
		},
		{
			name: "shrink discards removed values before regrow",
			setup: `ReDim a(2 To 3)
a(2) = "x"
a(3) = "gone"
ReDim Preserve a(2 To 2)
ReDim Preserve a(2 To 3)`,
			check: "Len(a(2)) * 10 + Len(a(3))",
			want:  10,
		},
		{
			name: "same bounds keep values",
			setup: `ReDim a(-1 To 0)
a(-1) = "kept"
ReDim Preserve a(-1 To 0)`,
			check: "Len(a(-1))",
			want:  4,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := "Option Explicit\nPublic Function Probe(ByVal n As Long) As Long\nDim a() As String\n" + tc.setup + "\nProbe = " + tc.check + "\nEnd Function\n"
			got, err := ExecuteLongFunction(t.Context(), Input{ProjectName: "DynamicArray", ModuleName: "DynamicArrayModule", Text: body, AttributesKnownEmpty: true}, "Probe", 0, 1000)
			if err != nil || got.Value.Long != tc.want {
				t.Fatalf("Preserve result = %+v, %v; want %d", got, err, tc.want)
			}
		})
	}
}

func TestDynamicStringArrayReDimPreserveLowerBoundError(t *testing.T) {
	for _, tc := range []struct {
		name, setup, wantSpan string
		wantCode              ExecutionErrorCode
	}{
		{name: "changed lower bound", setup: "ReDim a(2 To 3)\nReDim Preserve a(1 To 3)", wantCode: ExecutionSubscriptOutOfRange, wantSpan: "ReDim Preserve a(1 To 3)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := "Option Explicit\nPublic Function Probe(ByVal n As Long) As Long\nDim a() As String\n" + tc.setup + "\nProbe = 0\nEnd Function\n"
			_, err := ExecuteLongFunction(t.Context(), Input{ProjectName: "DynamicArray", ModuleName: "DynamicArrayModule", Text: body, AttributesKnownEmpty: true}, "Probe", 0, 1000)
			var execution *ExecutionError
			if !errors.As(err, &execution) || execution.Code != tc.wantCode {
				t.Fatalf("error = %v, want %s", err, tc.wantCode)
			}
			start, end := execution.Span.Bounds()
			if !execution.Span.HasLocation() || execution.Span.Source().Text()[start:end] != tc.wantSpan {
				t.Fatalf("error span = %+v, want %q", execution.Span, tc.wantSpan)
			}
		})
	}
}

func TestDynamicStringArrayReDimPreserveHonorsAllocationBudget(t *testing.T) {
	const body = `Option Explicit
Public Function Probe(ByVal n As Long) As Long
Dim a() As String
ReDim a(0 To 0)
a(0) = "copy this"
ReDim Preserve a(0 To 1)
Probe = Len(a(0))
End Function
`
	withoutPreserve := strings.Replace(body, "ReDim Preserve a(0 To 1)\n", "", 1)
	got, err := ExecuteLongFunction(t.Context(), Input{ProjectName: "DynamicArray", ModuleName: "DynamicArrayModule", Text: withoutPreserve, AttributesKnownEmpty: true}, "Probe", 0, 30)
	if err != nil || got.Value.Long != 9 {
		t.Fatalf("preceding allocation and assignment with budget 30 = %+v, %v; want 9", got, err)
	}
	_, err = ExecuteLongFunction(t.Context(), Input{ProjectName: "DynamicArray", ModuleName: "DynamicArrayModule", Text: body, AttributesKnownEmpty: true}, "Probe", 0, 30)
	var execution *ExecutionError
	if !errors.As(err, &execution) || execution.Code != ExecutionBudget {
		t.Fatalf("Preserve budget error = %v, want budget failure", err)
	}
	start, end := execution.Span.Bounds()
	if !execution.Span.HasLocation() || execution.Span.Source().Text()[start:end] != "ReDim Preserve a(0 To 1)" {
		t.Fatalf("budget error span = %+v, want ReDim Preserve statement", execution.Span)
	}
}

func TestDynamicStringArrayBoundsIntrinsicsUseCurrentDescriptor(t *testing.T) {
	for _, tc := range []struct {
		name, bounds, source string
		want                 int32
	}{
		{"LBound omitted", "ReDim a(-2 To 1)", "LBound(a)", -2},
		{"LBound dimension one", "ReDim a(-2 To 1)", "LBound(a, 1)", -2},
		{"UBound omitted", "ReDim a(-2 To 1)", "UBound(a)", 1},
		{"UBound dimension one", "ReDim a(-2 To 1)", "UBound(a, 1)", 1},
		{"positive nonzero lower", "ReDim a(3 To 5)", "LBound(a)", 3},
		{"after ReDim", "ReDim a(-2 To 1)\nReDim a(8 To 13)", "LBound(a) + UBound(a)", 21},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := "Option Explicit\nPublic Function Probe(ByVal n As Long) As Long\nDim a() As String\n" + tc.bounds + "\nProbe = " + tc.source + "\nEnd Function\n"
			got, err := ExecuteLongFunction(t.Context(), Input{ProjectName: "DynamicArray", ModuleName: "DynamicArrayModule", Text: body, AttributesKnownEmpty: true}, "Probe", 0, 1000)
			if err != nil || got.Value.Long != tc.want {
				t.Fatalf("%s = %+v, %v; want Long %d", tc.source, got, err, tc.want)
			}
		})
	}
}

func TestDynamicStringArrayPreserveAllocatesUnallocatedDescriptor(t *testing.T) {
	const body = `Option Explicit
Public Function Probe(ByVal n As Long) As Long
Dim a() As String
ReDim Preserve a(0 To 1)
Probe = Len(a(0)) * 100 + UBound(a)
End Function
`
	got, err := ExecuteLongFunction(t.Context(), Input{ProjectName: "DynamicArray", ModuleName: "DynamicArrayModule", Text: body, AttributesKnownEmpty: true}, "Probe", 0, 1000)
	if err != nil || got.Value.Long != 1 {
		t.Fatalf("initial ReDim Preserve = %+v, %v; want empty String and UBound 1", got, err)
	}
}

func TestDynamicStringArrayBoundsUnsupportedShapesRemainUnsupported(t *testing.T) {
	for _, tc := range []struct{ name, declarations, setup, expression string }{
		{"dimension zero", "Dim a() As String", "ReDim a(-1 To 1)", "LBound(a, 0)"},
		{"dimension two", "Dim a() As String", "ReDim a(-1 To 1)", "UBound(a, 2)"},
		{"fixed Long array", "Dim a(0 To 1) As Long", "", "LBound(a)"},
		{"whole scalar String", "Dim a As String", "", "LBound(a)"},
		{"named arguments", "Dim a() As String", "ReDim a(0 To 1)", "LBound(array:=a)"},
		{"intrinsic name shadow", "Dim a() As String\nDim LBound As Long", "ReDim a(0 To 1)", "LBound(a)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := "Option Explicit\nPublic Function Probe(ByVal n As Long) As Long\n" + tc.declarations + "\n" + tc.setup + "\nProbe = " + tc.expression + "\nEnd Function\n"
			_, err := ExecuteLongFunction(t.Context(), Input{ProjectName: "DynamicArray", ModuleName: "DynamicArrayModule", Text: body, AttributesKnownEmpty: true}, "Probe", 0, 1000)
			var execution *ExecutionError
			if !errors.As(err, &execution) || execution.Code != ExecutionUnsupported {
				t.Fatalf("%s error = %v, want unsupported", tc.name, err)
			}
		})
	}
}

func TestDynamicStringArrayUnallocatedBoundsAreError9AtExpression(t *testing.T) {
	for _, expression := range []string{"LBound(a)", "UBound(a)"} {
		t.Run(expression, func(t *testing.T) {
			body := `Option Explicit
Public Function Probe(ByVal n As Long) As Long
Dim a() As String
Probe = ` + expression + `
End Function
`
			_, err := ExecuteLongFunction(t.Context(), Input{ProjectName: "DynamicArray", ModuleName: "DynamicArrayModule", Text: body, AttributesKnownEmpty: true}, "Probe", 0, 1000)
			execution, ok := errors.AsType[*ExecutionError](err)
			if !ok || execution.Code != ExecutionSubscriptOutOfRange {
				t.Fatalf("unallocated %s error = %v, want guest error 9", expression, err)
			}
			if number, ok := execution.Number(); !ok || number != 9 {
				t.Fatalf("unallocated %s error number = %d, %t; want 9", expression, number, ok)
			}
			start, end := execution.Span.Bounds()
			if !execution.Span.HasLocation() || execution.Span.Source().Text()[start:end] != expression {
				t.Fatalf("unallocated %s error span = %+v; want %q", expression, execution.Span, expression)
			}
		})
	}
}

func TestDynamicArrayBoundsPreserveLenResult(t *testing.T) {
	const body = `Option Explicit
Public Function Probe(ByVal n As Long) As Long
Dim a() As String
ReDim a(-2 To 1)
Probe = LBound(a) + Len(a(-2))
End Function
`
	got, err := ExecuteLongFunction(t.Context(), Input{ProjectName: "DynamicArray", ModuleName: "DynamicArrayModule", Text: body, AttributesKnownEmpty: true}, "Probe", 0, 1000)
	if err != nil || got.Value.Long != -2 {
		t.Fatalf("bounds + Len = %+v, %v; want Long -2", got, err)
	}
}

func TestDynamicStringArrayElementIsStringButWholeArrayIsNotScalar(t *testing.T) {
	const body = `Option Explicit
Public Function Probe(ByVal text As String) As Long
Dim a() As String
ReDim a(0 To 1)
a(0) = text
Probe = Len(a(0))
End Function
`
	input := Input{ProjectName: "DynamicArray", ModuleName: "DynamicArrayModule", Text: body, AttributesKnownEmpty: true}
	got, err := ExecuteStringLongFunction(t.Context(), input, "Probe", "😀", 1000)
	if err != nil || got.Value.Long != 2 {
		t.Fatalf("Len(String array element) = %+v, %v; want 2 UTF-16 code units", got, err)
	}
	for _, bad := range []string{"Probe = Len(a)", "a(0) = a"} {
		text := strings.Replace(body, "Probe = Len(a(0))", bad, 1)
		_, err := ExecuteStringLongFunction(t.Context(), Input{ProjectName: "DynamicArray", ModuleName: "DynamicArrayModule", Text: text, AttributesKnownEmpty: true}, "Probe", "x", 1000)
		var execution *ExecutionError
		if !errors.As(err, &execution) || execution.Code != ExecutionUnsupported {
			t.Errorf("%s: error = %v, want unsupported", bad, err)
		}
	}
}

func TestDynamicStringArrayStorageIsIndependentPerFrame(t *testing.T) {
	const body = `Option Explicit
Public Function Probe(ByVal depth As Long) As Long
Dim a() As String
ReDim a(0 To 0)
If depth = 0 Then
a(0) = "inner"
Probe = Len(a(0))
Else
a(0) = "outside"
Probe = Probe(depth - 1) + Len(a(0))
End If
End Function
`
	got, err := ExecuteLongFunction(t.Context(), Input{ProjectName: "DynamicArray", ModuleName: "DynamicArrayModule", Text: body, AttributesKnownEmpty: true}, "Probe", 1, 1000)
	if err != nil || got.Value.Long != 12 {
		t.Fatalf("recursive frame String array storage = %+v, %v; want 12", got, err)
	}
}

func TestDynamicStringArrayUnallocatedAndOutOfRangeAreError9(t *testing.T) {
	for _, tc := range []struct{ name, body, access, wantSpan string }{
		{name: "unallocated", access: "Probe = Len(a(0))", wantSpan: "a(0)"},
		{name: "outside", body: "ReDim a(-1 To 0)\n", access: "Probe = Len(a(1))", wantSpan: "a(1)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := "Option Explicit\nPublic Function Probe(ByVal s As String) As Long\nDim a() As String\n" + tc.body + tc.access + "\nEnd Function\n"
			_, err := ExecuteStringLongFunction(t.Context(), Input{ProjectName: "DynamicArray", ModuleName: "DynamicArrayModule", Text: text, AttributesKnownEmpty: true}, "Probe", "", 1000)
			var execution *ExecutionError
			if !errors.As(err, &execution) || execution.Code != ExecutionSubscriptOutOfRange {
				t.Fatalf("error = %v, want guest error 9", err)
			}
			number, ok := execution.Number()
			if !ok || number != 9 || !execution.Span.HasLocation() {
				t.Fatalf("Error 9 metadata = %+v", execution)
			}
			start, end := execution.Span.Bounds()
			if execution.Span.Source().Text()[start:end] != tc.wantSpan {
				t.Fatalf("Error 9 span = %q, want %q", execution.Span.Source().Text()[start:end], tc.wantSpan)
			}
		})
	}
}

func TestDynamicStringArrayHonorsAllocationBudgetAndRejectsUnsupportedForms(t *testing.T) {
	const large = `Option Explicit
Public Function Probe(ByVal s As String) As Long
Dim a() As String
ReDim a(0 To 100)
Probe = Len(s)
End Function
`
	_, err := ExecuteStringLongFunction(t.Context(), Input{ProjectName: "DynamicArray", ModuleName: "DynamicArrayModule", Text: large, AttributesKnownEmpty: true}, "Probe", "x", 10)
	var execution *ExecutionError
	if !errors.As(err, &execution) || execution.Code != ExecutionBudget {
		t.Fatalf("low budget error = %v, want budget failure", err)
	}
	for _, redim := range []string{"ReDim a(1)", "ReDim a(0 To upper)", "ReDim a(0 To 1), b(0 To 1)", "ReDim a(2 To 1)", "ReDim a(-2147483648 To 2147483647)", "ReDim a(0 To 1, 0 To 1)", "ReDim a(0 To 1) As Long"} {
		text := "Option Explicit\nPublic Function Probe(ByVal s As String) As Long\nDim a() As String\n" + redim + "\nProbe = Len(s)\nEnd Function\n"
		_, err := ExecuteStringLongFunction(t.Context(), Input{ProjectName: "DynamicArray", ModuleName: "DynamicArrayModule", Text: text, AttributesKnownEmpty: true}, "Probe", "x", 1000)
		if !errors.As(err, &execution) || execution.Code != ExecutionUnsupported {
			t.Errorf("%s: error = %v, want unsupported", redim, err)
		}
	}
	for _, tc := range []struct{ declaration, redim string }{
		{"Dim a(0 To 1) As String", "ReDim a(0 To 1)"},
		{"Dim a As Variant", "ReDim a(0 To 1)"},
	} {
		text := "Option Explicit\nPublic Function Probe(ByVal s As String) As Long\n" + tc.declaration + "\n" + tc.redim + "\nProbe = Len(s)\nEnd Function\n"
		_, err := ExecuteStringLongFunction(t.Context(), Input{ProjectName: "DynamicArray", ModuleName: "DynamicArrayModule", Text: text, AttributesKnownEmpty: true}, "Probe", "x", 1000)
		var execution *ExecutionError
		if !errors.As(err, &execution) || execution.Code != ExecutionUnsupported {
			t.Errorf("declaration %q / %q: error = %v, want unsupported", tc.declaration, tc.redim, err)
		}
	}
	const elementByRef = `Option Explicit
Private Sub Touch(ByRef value As Long)
value = 1
End Sub
Public Function Probe(ByVal s As String) As Long
Dim a() As String
ReDim a(0 To 0)
Call Touch(a(0))
Probe = Len(s)
End Function
`
	_, err = ExecuteStringLongFunction(t.Context(), Input{ProjectName: "DynamicArray", ModuleName: "DynamicArrayModule", Text: elementByRef, AttributesKnownEmpty: true}, "Probe", "x", 1000)
	if !errors.As(err, &execution) || execution.Code != ExecutionUnsupported {
		t.Fatalf("dynamic array element ByRef error = %v, want unsupported", err)
	}
}

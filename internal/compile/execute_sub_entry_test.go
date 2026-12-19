package compile

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestExecuteNoArgumentSubEntryReturnsNoValue(t *testing.T) {
	const sourceText = `Option Explicit
Public Sub Main()
Dim value As Long
value = 42
End Sub
`
	input := Input{ProjectName: "P", ModuleName: "M", AttributesKnownEmpty: true, Text: sourceText}
	result, err := ExecuteNoArgumentEntry(t.Context(), input, "Main", 100)
	if err != nil || result != nil {
		t.Fatalf("Sub execution returned result=%+v err=%v; want successful no-value completion", result, err)
	}
}

func TestExecuteNoArgumentSubEntryPreservesGuestErrorSpanBudgetAndCancellation(t *testing.T) {
	const sourceText = `Option Explicit
Public Sub Main()
Dim values(0 To 1) As Long
values(2) = 1
End Sub
`
	input := Input{ProjectName: "P", ModuleName: "M", AttributesKnownEmpty: true, Text: sourceText}
	_, err := ExecuteNoArgumentEntry(t.Context(), input, "Main", 100)
	executionErr, ok := errors.AsType[*ExecutionError](err)
	start := strings.Index(sourceText, "values(2)")
	if !ok || executionErr.Code != ExecutionSubscriptOutOfRange || !executionErr.Span.HasLocation() {
		t.Fatalf("guest error = %v; want subscript error with original span", err)
	}
	spanStart, spanEnd := executionErr.Span.Bounds()
	if executionErr.Span.Source().Text() != sourceText || spanStart != start || spanEnd != start+len("values(2)") {
		t.Fatalf("guest span = [%d,%d); want [%d,%d)", spanStart, spanEnd, start, start+len("values(2)"))
	}

	const budgetSource = "Option Explicit\nPublic Sub Main()\nDim value As Long\nvalue = 1\nEnd Sub\n"
	budgetInput := Input{ProjectName: "P", ModuleName: "M", AttributesKnownEmpty: true, Text: budgetSource}
	_, err = ExecuteNoArgumentEntry(t.Context(), budgetInput, "Main", 1)
	if executionErr, ok := errors.AsType[*ExecutionError](err); !ok || executionErr.Code != ExecutionBudget {
		t.Fatalf("budget result = %v; want budget error", err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = ExecuteNoArgumentEntry(cancelled, budgetInput, "Main", 100)
	if executionErr, ok := errors.AsType[*ExecutionError](err); !ok || executionErr.Code != ExecutionCancelled {
		t.Fatalf("cancel result = %v; want cancelled", err)
	}
}

func TestExecuteNoArgumentSubEntryRejectsUnsupportedEntries(t *testing.T) {
	for _, tc := range []struct {
		name, entry, sourceText string
	}{
		{"unknown", "Missing", "Public Sub Main()\nEnd Sub\n"},
		{"private", "Main", "Private Sub Main()\nEnd Sub\n"},
		{"parameterized", "Main", "Public Sub Main(ByRef value As Long)\nEnd Sub\n"},
		{"Function with required argument", "Main", "Public Function Main(ByVal value As Long) As Long\nMain = value\nEnd Function\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := Input{ProjectName: "P", ModuleName: "M", AttributesKnownEmpty: true, Text: tc.sourceText}
			_, err := ExecuteNoArgumentEntry(t.Context(), input, tc.entry, 100)
			if executionErr, ok := errors.AsType[*ExecutionError](err); !ok || executionErr.Code != ExecutionUnsupported {
				t.Fatalf("entry returned %v; want unsupported", err)
			}
		})
	}
}

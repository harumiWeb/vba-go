package compile

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestIssue50WarehouseTypedRuntime(t *testing.T) {
	sourceBytes, err := os.ReadFile(filepath.Join("testdata", "issue50-warehouse.bas"))
	if err != nil {
		t.Fatal(err)
	}
	input := Input{
		ProjectName:          "Issue50",
		ModuleName:           "WarehouseModule",
		Text:                 string(sourceBytes),
		AttributesKnownEmpty: true,
	}
	cases := []struct {
		row  string
		want int32
	}{
		{"BOX,EA,BOX", 13},
		{"EA,EA", 2},
		{"BOX,,EA,box,X", 7},
		{"", 0},
		{"BOX,BOX,EA,EA", 14},
	}
	for _, tc := range cases {
		got, runErr := ExecuteFunction(t.Context(), input, "Warehouse", []ExecutionArgument{{Kind: ExecutionArgumentString, String: tc.row}}, 10_000, ExecutionCheckRuntime)
		if runErr != nil {
			t.Fatalf("Warehouse(%q): %v", tc.row, runErr)
		}
		if got.Value.Type != "Long" || got.Value.Long != tc.want {
			t.Errorf("Warehouse(%q) = %+v, want typed Long %d", tc.row, got.Value, tc.want)
		}
	}

	// Separate API executions start with a fresh local total each time.
	for _, tc := range []struct {
		row  string
		want int32
	}{{"BOX", 6}, {"EA", 1}, {"BOX", 6}} {
		got, runErr := ExecuteFunction(t.Context(), input, "Warehouse", []ExecutionArgument{{Kind: ExecutionArgumentString, String: tc.row}}, 10_000, ExecutionCheckRuntime)
		if runErr != nil || got.Value.Type != "Long" || got.Value.Long != tc.want {
			t.Errorf("independent Warehouse(%q) = %+v, %v; want Long %d", tc.row, got.Value, runErr, tc.want)
		}
	}
}

func TestIssue50WarehouseBudgetAndCancellation(t *testing.T) {
	sourceBytes, err := os.ReadFile(filepath.Join("testdata", "issue50-warehouse.bas"))
	if err != nil {
		t.Fatal(err)
	}
	input := Input{ProjectName: "Issue50", ModuleName: "WarehouseModule", Text: string(sourceBytes), AttributesKnownEmpty: true}
	args := []ExecutionArgument{{Kind: ExecutionArgumentString, String: "BOX,EA,BOX"}}

	_, err = ExecuteFunction(t.Context(), input, "Warehouse", args, 50, ExecutionCheckRuntime)
	var budgetErr *ExecutionError
	if !errors.As(err, &budgetErr) || budgetErr.Code != ExecutionBudget || !budgetErr.Span.HasLocation() || budgetErr.Span.Source().Text() != string(sourceBytes) {
		t.Fatalf("budget error = %v; want located execution budget error", err)
	}

	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = ExecuteFunction(cancelled, input, "Warehouse", args, 10_000, ExecutionCheckRuntime)
	var cancelErr *ExecutionError
	if !errors.As(err, &cancelErr) || cancelErr.Code != ExecutionCancelled {
		t.Fatalf("cancelled execution = %v; want cancellation", err)
	}
}

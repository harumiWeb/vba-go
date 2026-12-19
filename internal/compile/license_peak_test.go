package compile

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestIssue54LicensePeakTypedRuntime(t *testing.T) {
	sourceBytes, err := os.ReadFile(filepath.Join("testdata", "license-peak.bas"))
	if err != nil {
		t.Fatal(err)
	}
	input := Input{
		ProjectName:          "Issue54",
		ModuleName:           "LicensePeakModule",
		Text:                 string(sourceBytes),
		AttributesKnownEmpty: true,
	}

	// These are the issue's supplied Long results for this fixed example, not
	// Microsoft VBA observations. In particular, -1/-2/-3 are guest values.
	cases := []struct {
		events   string
		capacity int32
		want     int32
	}{
		{"++-++---", 3, 3},
		{"++-++---", 2, -2},
		{"-+", 4, -1},
		{"", 2, 0},
		{"+-+-", 1, 1},
		{"+.+-", 2, 2},
		{"+", 0, -2},
		{"", -1, -3},
		{"-++", 1, -1},
		{"++---", 1, -2},
		{"+++----", 2, -2},
	}
	for _, tc := range cases {
		got, runErr := ExecuteFunction(t.Context(), input, "Peak", []ExecutionArgument{
			{Kind: ExecutionArgumentString, String: tc.events},
			{Kind: ExecutionArgumentLong, Long: tc.capacity},
		}, 10_000, ExecutionCheckRuntime)
		if runErr != nil {
			t.Fatalf("Peak(%q, %d): %v", tc.events, tc.capacity, runErr)
		}
		if got.Value.Type != "Long" || got.Value.Long != tc.want {
			t.Errorf("Peak(%q, %d) = %+v, want Long %d", tc.events, tc.capacity, got.Value, tc.want)
		}
	}

	// Repeated calls use the same source and entry; local state must not leak.
	for _, tc := range []struct {
		events   string
		capacity int32
		want     int32
	}{
		{"++-++---", 3, 3},
		{"+-+-", 1, 1},
		{"+.+-", 2, 2},
		{"++-++---", 3, 3},
	} {
		got, runErr := ExecuteFunction(t.Context(), input, "Peak", []ExecutionArgument{
			{Kind: ExecutionArgumentString, String: tc.events},
			{Kind: ExecutionArgumentLong, Long: tc.capacity},
		}, 10_000, ExecutionCheckRuntime)
		if runErr != nil || got.Value.Type != "Long" || got.Value.Long != tc.want {
			t.Errorf("repeated Peak(%q, %d) = %+v, %v; want Long %d", tc.events, tc.capacity, got.Value, runErr, tc.want)
		}
	}
}

func TestIssue54LicensePeakBudgetAndCancellationAreExecutionErrors(t *testing.T) {
	sourceBytes, err := os.ReadFile(filepath.Join("testdata", "license-peak.bas"))
	if err != nil {
		t.Fatal(err)
	}
	input := Input{ProjectName: "Issue54", ModuleName: "LicensePeakModule", Text: string(sourceBytes), AttributesKnownEmpty: true}
	arguments := []ExecutionArgument{
		{Kind: ExecutionArgumentString, String: ""},
		{Kind: ExecutionArgumentLong, Long: 2},
	}

	_, err = ExecuteFunction(t.Context(), input, "Peak", arguments, 1, ExecutionCheckRuntime)
	if executionErr, ok := errors.AsType[*ExecutionError](err); !ok || executionErr.Code != ExecutionBudget {
		t.Fatalf("budget result = %v; want execution budget error", err)
	}

	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = ExecuteFunction(cancelled, input, "Peak", arguments, 10_000, ExecutionCheckRuntime)
	if executionErr, ok := errors.AsType[*ExecutionError](err); !ok || executionErr.Code != ExecutionCancelled {
		t.Fatalf("cancelled result = %v; want cancellation execution error", err)
	}
}

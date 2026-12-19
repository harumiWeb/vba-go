package compilecli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunSumCSVThroughNormalEntry(t *testing.T) {
	path := filepath.Join("..", "compile", "testdata", "sum-csv.bas")
	for _, tc := range []struct{ args, want string }{
		{`[""]`, "0\n"},
		{`["1,2.5,-3,ignored"]`, "0.5\n"},
		{`["-10.25,0,2.5"]`, "-7.75\n"},
	} {
		var stdout, stderr bytes.Buffer
		status := runLong([]string{path, "--entry", "SumCSV", "--args", tc.args}, &stdout, &stderr)
		if status != 0 || stdout.String() != tc.want || stderr.Len() != 0 {
			t.Fatalf("vba run args %s = status %d, stdout %q, stderr %q; want %q", tc.args, status, stdout.String(), stderr.String(), tc.want)
		}
	}
}

func TestRunSplitDefaultThroughNormalEntry(t *testing.T) {
	path := filepath.Join("..", "compile", "testdata", "split-default.bas")
	for _, tc := range []struct{ entry, args, want string }{
		{"DefaultUpper", `["alpha  beta\tgamma"]`, "2\n"},
	} {
		var stdout, stderr bytes.Buffer
		status := runLong([]string{path, "--entry", tc.entry, "--args", tc.args}, &stdout, &stderr)
		if status != 0 || stdout.String() != tc.want || stderr.Len() != 0 {
			t.Errorf("vba run %s args %s = status %d, stdout %q, stderr %q; want %q", tc.entry, tc.args, status, stdout.String(), stderr.String(), tc.want)
		}
	}
}

func TestRunBooleanNotOnSplitElementsThroughNormalEntry(t *testing.T) {
	path := filepath.Join("..", "compile", "testdata", "issue12-not.bas")
	for _, tc := range []struct{ args, want string }{
		{`["1,2.5,-3"]`, "0\n"},
		{`["1,ignored,-3"]`, "1\n"},
	} {
		var stdout, stderr bytes.Buffer
		status := runLong([]string{path, "--entry", "HasNonNumeric", "--args", tc.args}, &stdout, &stderr)
		if status != 0 || stdout.String() != tc.want || stderr.Len() != 0 {
			t.Fatalf("Not IsNumeric run args %s = status %d, stdout %q, stderr %q; want %q", tc.args, status, stdout.String(), stderr.String(), tc.want)
		}
	}
}

func TestRunIssue5SplitBoundsThroughNormalEntry(t *testing.T) {
	path := filepath.Join("..", "..", "conformance", "differential", "item5", "split-empty-bounds.bas")
	for _, tc := range []struct{ entry, args, want string }{
		{"EmptySplitLBound", `[""]`, "0\n"},
		{"EmptySplitUBound", `[""]`, "-1\n"},
		{"EmptySplitLoopCount", `[""]`, "0\n"},
		{"NonemptySplitLBound", `["alpha,beta"]`, "0\n"},
		{"NonemptySplitUBound", `["alpha,beta"]`, "1\n"},
		{"NonemptySplitLoopCount", `["alpha,beta"]`, "2\n"},
	} {
		var stdout, stderr bytes.Buffer
		status := runLong([]string{path, "--entry", tc.entry, "--args", tc.args}, &stdout, &stderr)
		if status != 0 || stdout.String() != tc.want || stderr.Len() != 0 {
			t.Errorf("vba run %s args %s = status %d, stdout %q, stderr %q; want %q", tc.entry, tc.args, status, stdout.String(), stderr.String(), tc.want)
		}
	}
}

func TestRunIssue5UnallocatedBoundsErrorsThroughNormalEntry(t *testing.T) {
	path := filepath.Join("..", "..", "conformance", "differential", "item5", "split-empty-bounds.bas")
	for _, entry := range []string{"UnallocatedLBound", "UnallocatedUBound"} {
		var stdout, stderr bytes.Buffer
		status := runLong([]string{path, "--entry", entry, "--args", `[""]`}, &stdout, &stderr)
		if status != 8 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "run.runtime_error: VBA runtime error 9: Subscript out of range") {
			t.Errorf("vba run %s = status %d, stdout %q, stderr %q; want runtime error 9", entry, status, stdout.String(), stderr.String())
		}
	}
}

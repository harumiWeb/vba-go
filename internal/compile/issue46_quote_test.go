package compile

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
)

const issue46QuoteSHA256 = "e871564ea62a7ed10aaf9653cb3699658bd917b10515553bb289745bae154e4a"

// Expected values are hand-computed from the hash-pinned, unchanged source.
// Argument processing, If/Exit Function control flow, and Long arithmetic and
// comparisons follow MS-VBAL 3.0 §§5.3.1.11, 5.4.2.8/.18, and 5.6.9. The
// overflow expectation is a guest Error 6 at p * q; this test is not a Microsoft
// VBA observation.
func TestIssue46OriginalQuoteTypedLongArguments(t *testing.T) {
	source, err := os.ReadFile("testdata/issue46-quote.bas")
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(source)); got != issue46QuoteSHA256 {
		t.Fatalf("Issue #46 source SHA-256 = %s; want original %s", got, issue46QuoteSHA256)
	}

	input := Input{ProjectName: "Issue46", ModuleName: "Quote", Text: string(source), AttributesKnownEmpty: true}
	tests := []struct {
		name  string
		price int32
		qty   int32
		want  int32
		error ExecutionErrorCode
	}{
		{name: "subtotal below shipping threshold", price: 1200, qty: 3, want: 4100},
		{name: "shipping just below threshold", price: 4999, qty: 1, want: 5499},
		{name: "shipping threshold", price: 2500, qty: 2, want: 5000},
		{name: "discount just below threshold", price: 5999, qty: 1, want: 5999},
		{name: "discount threshold", price: 6000, qty: 1, want: 5800},
		{name: "negative price early return", price: -1, qty: 0, want: 0},
		{name: "nonpositive quantity early return", price: 1, qty: 0, want: 1},
		{name: "Long multiplication overflow", price: 2147483647, qty: 2, error: ExecutionOverflow},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			arguments := []ExecutionArgument{
				{Kind: ExecutionArgumentLong, Long: test.price},
				{Kind: ExecutionArgumentLong, Long: test.qty},
			}
			got, err := ExecuteFunction(t.Context(), input, "Main", arguments, 1_000_000, ExecutionCheckRuntime)
			if test.error != "" {
				executionErr, ok := errors.AsType[*ExecutionError](err)
				if !ok || executionErr.Code != test.error {
					t.Fatalf("typed Main(%d, %d) error = %v; want %s", test.price, test.qty, err, test.error)
				}
				spanStart := strings.Index(string(source), "p * q") + 2
				if !executionErr.Span.HasLocation() || executionErr.Span.Source().Text() != string(source) {
					t.Fatalf("typed overflow span = %+v; want a location in the original source", executionErr.Span)
				}
				start, end := executionErr.Span.Bounds()
				if start != spanStart || end != spanStart+1 {
					t.Fatalf("typed overflow span = [%d,%d); want multiplication operator [%d,%d)", start, end, spanStart, spanStart+1)
				}
				if number, ok := executionErr.Number(); !ok || number != 6 {
					t.Fatalf("typed overflow VBA number = %d, %t; want error 6", number, ok)
				}
				return
			}
			if err != nil || got.Value.Type != "Long" || got.Value.Long != test.want {
				t.Fatalf("typed Main(%d, %d) = %+v, %v; want Long %d", test.price, test.qty, got.Value, err, test.want)
			}
		})
	}
}

func TestIssue46TypedOverflowRemainsDistinctFromBudgetAndCancellation(t *testing.T) {
	source, err := os.ReadFile("testdata/issue46-quote.bas")
	if err != nil {
		t.Fatal(err)
	}
	input := Input{ProjectName: "Issue46", ModuleName: "Quote", Text: string(source), AttributesKnownEmpty: true}
	arguments := []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: 1200}, {Kind: ExecutionArgumentLong, Long: 3}}

	_, err = ExecuteFunction(t.Context(), input, "Main", arguments, 1, ExecutionCheckRuntime)
	if executionErr, ok := errors.AsType[*ExecutionError](err); !ok || executionErr.Code != ExecutionBudget {
		t.Fatalf("typed low-budget result = %v; want budget classification", err)
	}

	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = ExecuteFunction(cancelled, input, "Main", arguments, 1_000_000, ExecutionCheckRuntime)
	if executionErr, ok := errors.AsType[*ExecutionError](err); !ok || executionErr.Code != ExecutionCancelled {
		t.Fatalf("typed cancelled result = %v; want cancellation classification", err)
	}
}

package compilecli

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestIssue46OriginalQuoteLongArguments(t *testing.T) {
	source, err := os.ReadFile(filepath.Join("..", "compile", "testdata", "issue46-quote.bas"))
	if err != nil {
		t.Fatal(err)
	}
	const originalSHA256 = "e871564ea62a7ed10aaf9653cb3699658bd917b10515553bb289745bae154e4a"
	if got := fmt.Sprintf("%x", sha256.Sum256(source)); got != originalSHA256 {
		t.Fatalf("Issue #46 source SHA-256 = %s; want original %s", got, originalSHA256)
	}

	path := filepath.Join(t.TempDir(), "quote.bas")
	if err := os.WriteFile(path, source, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name  string
		price int32
		qty   int32
		want  int32
		kind  string
	}{
		{name: "subtotal below shipping threshold", price: 1200, qty: 3, want: 4100},
		{name: "shipping just below threshold", price: 4999, qty: 1, want: 5499},
		{name: "shipping threshold", price: 2500, qty: 2, want: 5000},
		{name: "discount just below threshold", price: 5999, qty: 1, want: 5999},
		{name: "discount threshold", price: 6000, qty: 1, want: 5800},
		{name: "negative price early return", price: -1, qty: 0, want: 0},
		{name: "nonpositive quantity early return", price: 1, qty: 0, want: 1},
		{name: "Long multiplication overflow", price: 2147483647, qty: 2, kind: "overflow"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			args := []string{
				path, "--entry", "Main", "--args",
				"[" + strconv.FormatInt(int64(test.price), 10) + "," + strconv.FormatInt(int64(test.qty), 10) + "]",
			}
			status := runLong(args, &stdout, &stderr)
			if test.kind == "overflow" {
				spanStart := strings.Index(string(source), "p * q") + 2
				wantSpan := fmt.Sprintf("bytes [%d,%d)", spanStart, spanStart+1)
				if status != 4 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "run.overflow: VBA runtime error 6") || !strings.Contains(stderr.String(), wantSpan) {
					t.Fatalf("CLI Main(%d, %d) = status %d, stdout %q, stderr %q; want guest Error 6", test.price, test.qty, status, stdout.String(), stderr.String())
				}
				return
			}
			want := strconv.FormatInt(int64(test.want), 10) + "\n"
			if status != 0 || stdout.String() != want || stderr.Len() != 0 {
				t.Fatalf("CLI Main(%d, %d) = status %d, stdout %q, stderr %q; want %q", test.price, test.qty, status, stdout.String(), stderr.String(), want)
			}
		})
	}
}

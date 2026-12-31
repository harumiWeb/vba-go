package compilecli

import (
	"bytes"
	"path/filepath"
	"testing"
)

func TestDeclaredStringSubstringCLI(t *testing.T) {
	for _, tc := range []struct{ fixture, entry, args, want string }{
		{"order-tail", "OrderTail", `["  po-7az  "]`, "\"7AZ\"\n"},
		{"route-key", "RouteKey", `["  jp-042-b7x  "]`, "\"JP-B7X\"\n"},
	} {
		t.Run(tc.entry, func(t *testing.T) {
			path := filepath.Join("..", "compile", "testdata", tc.fixture+".bas")
			var stdout, stderr bytes.Buffer
			status := runLong([]string{path, "--entry", tc.entry, "--args", tc.args}, &stdout, &stderr)
			if status != 0 || stdout.String() != tc.want || stderr.Len() != 0 {
				t.Fatalf("exit=%d stdout=%q stderr=%q", status, &stdout, &stderr)
			}
		})
	}
}

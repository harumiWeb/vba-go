package compilecli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestAccountKeyRuntimeCLI(t *testing.T) {
	path := filepath.Join("..", "compile", "testdata", "account-key.bas")
	for _, c := range []struct {
		args, output, diagnostic string
		exit                     int
	}{
		{"[\"  AbC-07  \"]", "\"acct:abc-07\"\n", "", 0},
		{"[\"   \"]", "\"acct:\"\n", "", 0},
		{"[\"東\"]", "", "[101,119)", 3},
	} {
		t.Run(c.args, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			status := runLong([]string{path, "--entry", "AccountKey", "--args", c.args}, &stdout, &stderr)
			if status != c.exit || stdout.String() != c.output {
				t.Fatalf("exit=%d stdout=%q stderr=%q", status, &stdout, &stderr)
			}
			if c.diagnostic == "" && stderr.Len() != 0 ||
				c.diagnostic != "" && (!strings.Contains(stderr.String(), "run.unsupported") || !strings.Contains(stderr.String(), c.diagnostic)) {
				t.Fatalf("stderr=%q, want run.unsupported location %q or empty on success", &stderr, c.diagnostic)
			}
		})
	}
}

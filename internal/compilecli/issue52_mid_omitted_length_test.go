package compilecli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestIssue52MidOmittedLengthThroughNormalCLI(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "compile", "testdata", "issue52-mid-omitted-length.bas"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "issue52-mid-omitted-length.bas")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		entry, row, want string
	}{
		{"Payload", "ID:0012", "0012"},
		{"EmptyPayload", "", ""},
		{"FromFirst", "ID:0012", "ID:0012"},
		{"LastCharacter", "last", "t"},
		{"BeyondEnd", "last", ""},
		{"LongStart", "ID:0012", "0012"},
		{"ExplicitZero", "ID:0012", ""},
		{"ThreeArgumentControl", "ID:0012", "0012"},
	} {
		t.Run(tc.entry, func(t *testing.T) {
			args, err := json.Marshal([]string{tc.row})
			if err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			status := runLong([]string{path, "--entry", tc.entry, "--args", string(args)}, &stdout, &stderr)
			want, err := json.Marshal(tc.want)
			if err != nil {
				t.Fatal(err)
			}
			if status != 0 || stdout.String() != string(want)+"\n" || stderr.Len() != 0 {
				t.Fatalf("CLI %s(%q) = status %d, stdout %q, stderr %q; want %s", tc.entry, tc.row, status, stdout.String(), stderr.String(), want)
			}
		})
	}
}

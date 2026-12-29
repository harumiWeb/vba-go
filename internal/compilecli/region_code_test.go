package compilecli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRegionCodeCLI(t *testing.T) {
	const text = `Public Function RegionCode(ByVal raw As String) As String
    RegionCode = UCase$(Left$(Trim$(raw), 2))
End Function
`
	path := filepath.Join(t.TempDir(), "RegionCode.bas")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ input, want string }{
		{`["  jp-042  "]`, "\"JP\"\n"},
		{`["jp東"]`, "\"JP\"\n"},
		{`["a😀"]`, ""},
	} {
		var stdout, stderr bytes.Buffer
		code := runLong([]string{path, "--entry", "RegionCode", "--args", tc.input}, &stdout, &stderr)
		if tc.want != "" {
			if code != 0 || stdout.String() != tc.want || stderr.Len() != 0 {
				t.Fatalf("input=%s status=%d stdout=%q stderr=%q", tc.input, code, &stdout, &stderr)
			}
		} else if code != 3 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "run.unsupported: UCase$") ||
			!strings.Contains(stderr.String(), "bytes [75,103)") {
			t.Fatalf("status=%d stdout=%q stderr=%q", code, &stdout, &stderr)
		}
	}
}

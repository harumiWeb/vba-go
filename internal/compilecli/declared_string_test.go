package compilecli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeclaredStringCLI(t *testing.T) {
	const text = `Public Function LabelText(ByVal entryValue As String) As String
    LabelText = "[" & Trim$(entryValue) & "] - " & UCase$(entryValue)
End Function
`
	path := filepath.Join(t.TempDir(), "label.bas")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	args := []string{path, "--entry", "LabelText", "--args", `[" aB  "]`}
	status := runLong(args, &stdout, &stderr)
	var got string
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil || status != 0 || stderr.Len() != 0 || got != "[aB] -  AB  " {
		t.Fatalf("status=%d stdout=%q stderr=%q, decode error=%v", status, &stdout, &stderr, err)
	}
	stdout.Reset()
	stderr.Reset()
	args[4] = `["é"]`
	status = runLong(args, &stdout, &stderr)
	start := strings.Index(text, "UCase$(entryValue)")
	span := fmt.Sprintf("bytes [%d,%d)", start, start+len("UCase$(entryValue)"))
	if status != 3 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "run.unsupported") ||
		!strings.Contains(stderr.String(), span) {
		t.Fatalf("status=%d stdout=%q stderr=%q, want unsupported at %s", status, &stdout, &stderr, span)
	}
}

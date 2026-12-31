package compilecli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunTaggedDoubleArguments(t *testing.T) {
	const source = `Option Explicit
Public Function Total(ByVal x As Double, ByVal y As Double) As Double
    Total = (y + x) * y
End Function
`
	path := filepath.Join(t.TempDir(), "entry.bas")
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	const first = `{"type":"Double","value":2}`
	const second = `{"value":0.5,"type":"Double"}`
	run := func(args string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		status := runLong([]string{path, "--entry", "Total", "--args", args}, &stdout, &stderr)
		return status, stdout.String(), stderr.String()
	}
	for _, tc := range []struct {
		args, want string
	}{
		{"[" + first + "," + second + "]", "1.25\n"},
		{`[{"type":"Double","value":5e-324},{"type":"Double","value":1}]`, "1\n"},
	} {
		if status, stdout, stderr := run(tc.args); status != 0 || stdout != tc.want || stderr != "" {
			t.Fatalf("%s: status=%d stdout=%q stderr=%q; want %q", tc.args, status, stdout, stderr, tc.want)
		}
	}
	for _, bad := range []string{
		`{"type":"double","value":1}`,
		`{"Type":"Double","value":1}`,
		`{"type":"Double","value":"1"}`,
		`{"type":"Double","value":null}`,
		`{"type":"Double","value":true}`,
		`{"type":"Double","value":[]}`,
		`{"type":"Double","value":{}}`,
		`{"type":"Double","value":1e999}`,
		`{"type":"Double","value":1e-999}`,
		`{"type":"Double","value":NaN}`,
		`{"type":"Double","value":Infinity}`,
		`{"type":"Double","value":1,"extra":false}`,
		`{"type":"Double","type":"Double","value":1}`,
		`{"type":"Double","value":1,"value":2}`,
		`{"type":"Double","value":1,"\u0076alue":2}`,
		`{"type":"Double"}`,
		`{"value":1}`,
		`{}`,
		`1`,
		`"one"`,
		`null`,
	} {
		t.Run(bad, func(t *testing.T) {
			for _, args := range []string{"[" + bad + "," + second + "]", "[" + first + "," + bad + "]"} {
				status, stdout, stderr := run(args)
				if status != 2 || stdout != "" || !strings.HasPrefix(stderr, "run.argument_error:") {
					t.Fatalf("%s: status=%d stdout=%q stderr=%q", args, status, stdout, stderr)
				}
			}
		})
	}
	for _, args := range []string{
		`[80,0.125]`, "[" + first + "]", "[" + first + "," + second + ",1]",
		"[" + first + "," + second + "] []", "[" + first + "," + second + "] junk",
	} {
		if status, stdout, stderr := run(args); status != 2 || stdout != "" || !strings.HasPrefix(stderr, "run.argument_error:") {
			t.Fatalf("%s: status=%d stdout=%q stderr=%q", args, status, stdout, stderr)
		}
	}
	status, stdout, stderr := run(`[80,1]`)
	if status != 3 || stdout != "" || !strings.HasPrefix(stderr, "run.unsupported:") {
		t.Fatalf("untagged Longs: status=%d stdout=%q stderr=%q", status, stdout, stderr)
	}
	status, stdout, stderr = run(`[{"type":"Double","value":1.7976931348623157e308},{"type":"Double","value":2}]`)
	mul := strings.Index(source, "*")
	if status != 4 || stdout != "" || !strings.HasPrefix(stderr, "run.overflow:") ||
		!strings.Contains(stderr, "VBA runtime error 6") || !strings.Contains(stderr, fmt.Sprintf("bytes [%d,%d)", mul, mul+1)) {
		t.Fatalf("overflow: status=%d stdout=%q stderr=%q", status, stdout, stderr)
	}
}

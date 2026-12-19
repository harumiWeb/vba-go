package compilecli

import (
	"bytes"
	"strings"
	"testing"
)

func TestIssue68PrivateNamedShortSelfCLIRunInvalid(t *testing.T) {
	const text = `Option Explicit
Public Function Main(ByVal x As Long, ByVal y As Long) As Long
    Main = Encode3(first:=x, second:=y, third:=x)
End Function
Private Function Encode3(ByVal first As Long, ByVal second As Long, ByVal third As Long) As Long
    Encode3 = Encode3(first:=first, second:=second)
End Function
`
	path := issue68WriteSource(t, text)
	var stdout, stderr bytes.Buffer
	status := Run([]string{"run", path, "--entry", "Main", "--args", "[1,2]"}, &stdout, &stderr)
	if status != 1 || stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), "run.invalid:") {
		t.Fatalf("exit=%d stdout=%q stderr=%q; want exit 1, empty stdout and run.invalid", status, stdout.String(), stderr.String())
	}
}

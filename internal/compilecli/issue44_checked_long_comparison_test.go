package compilecli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestIssue44RunCheckedLongFunctionComparison(t *testing.T) {
	const source = `Option Explicit
Public Function Main(ByVal amount As Long) As Long
If Shipping(amount) > 0 Then
Main = 1
Else
Main = 0
End If
End Function
Private Function Shipping(ByVal amount As Long) As Long
If amount < 5000 Then
Shipping = 1
Else
Shipping = 0
End If
End Function
`
	for _, form := range []struct{ name, condition string }{
		{"call-left", "Shipping(amount) > 0"},
		{"call-right", "0 < Shipping(amount)"},
		{"local-control", "Dim shippingAmount As Long\nshippingAmount = Shipping(amount)\nIf shippingAmount > 0 Then"},
	} {
		formSource := source
		if form.name == "local-control" {
			formSource = string(bytes.Replace([]byte(source), []byte("If Shipping(amount) > 0 Then"), []byte(form.condition), 1))
		} else {
			formSource = string(bytes.Replace([]byte(source), []byte("Shipping(amount) > 0"), []byte(form.condition), 1))
		}
		path := filepath.Join(t.TempDir(), "issue44-"+form.name+".bas")
		if err := os.WriteFile(path, []byte(formSource), 0600); err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct{ argument, want string }{{"4999", "1\n"}, {"5000", "0\n"}} {
			var stdout, stderr bytes.Buffer
			status := runLong([]string{path, "--entry", "Main", "--args", "[" + tc.argument + "]"}, &stdout, &stderr)
			if status != 0 || stdout.String() != tc.want || stderr.Len() != 0 {
				t.Fatalf("%s run(%s): exit=%d stdout=%q stderr=%q; want %q", form.name, tc.argument, status, stdout.String(), stderr.String(), tc.want)
			}
		}
	}
}

func TestIssue44RunRejectsNestedFunctionArithmeticComparison(t *testing.T) {
	const source = `Option Explicit
Public Function Main(ByVal amount As Long) As Long
If Shipping(amount) + 1 > 0 Then
Main = 1
Else
Main = 0
End If
End Function
Private Function Shipping(ByVal amount As Long) As Long
If amount < 5000 Then
Shipping = 1
Else
Shipping = 0
End If
End Function
`
	path := filepath.Join(t.TempDir(), "issue44-nested-call.bas")
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	status := runLong([]string{path, "--entry", "Main", "--args", "[5000]"}, &stdout, &stderr)
	if status != 3 || stdout.Len() != 0 || !bytes.Contains(stderr.Bytes(), []byte("run.unsupported: source has incomplete bound facts")) {
		t.Fatalf("nested call run: exit=%d stdout=%q stderr=%q; want incomplete checked comparison", status, stdout.String(), stderr.String())
	}
}

func TestIssue44RunPreservesHelperOverflowNumberAndSourceSpan(t *testing.T) {
	const source = `Option Explicit
Public Function Main(ByVal amount As Long) As Long
If Shipping(amount) > 0 Then
Main = 1
End If
End Function
Private Function Shipping(ByVal amount As Long) As Long
Shipping = amount + 1
End Function
`
	path := filepath.Join(t.TempDir(), "issue44-overflow.bas")
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	status := runLong([]string{path, "--entry", "Main", "--args", "[2147483647]"}, &stdout, &stderr)
	start := bytes.Index([]byte(source), []byte("+"))
	wantSpan := []byte(fmt.Sprintf("%s bytes [%d,%d)", path, start, start+1))
	if status != 4 || stdout.Len() != 0 || !bytes.Contains(stderr.Bytes(), []byte("run.overflow: VBA runtime error 6: Long overflow")) || !bytes.Contains(stderr.Bytes(), wantSpan) {
		t.Fatalf("overflow: exit=%d stdout=%q stderr=%q; want runtime error 6 at %q", status, stdout.String(), stderr.String(), wantSpan)
	}
}

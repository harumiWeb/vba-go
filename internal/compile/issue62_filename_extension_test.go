package compile

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"testing"
)

const issue62FilenameExtensionSHA256 = "ddcfbccea5cab9d669d64d397cd3fbf91b21e0e55e0047ef1438806fb696efd7"

const issue62ForwardControl = `Option Explicit
Public Function Main(ByVal line As String) As String
    Dim i As Long
    Dim pos As Long
    For i = 2 To Len(line)
        If Mid$(line, i, 1) = "." Then
            pos = i
        End If
    Next i
    Main = ""
    If pos > 0 Then
        Main = Mid$(line, pos + 1)
    End If
End Function
`

const issue62ReverseControl = `Option Explicit
Public Function Main(ByVal line As String) As Long
    Dim i As Long
    Dim n As Long
    For i = Len(line) To 2 Step -1
        n = n * 10 + i
    Next i
    Main = n
End Function
`

func issue62Fixture(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("testdata/issue62-filename-extension.bas")
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(data)
	if got := hex.EncodeToString(hash[:]); got != issue62FilenameExtensionSHA256 {
		t.Fatalf("fixture SHA-256 = %s; want %s", got, issue62FilenameExtensionSHA256)
	}
	if string(data) != "Option Explicit\nPublic Function Main(ByVal line As String) As String\n    Dim i As Long\n    For i = Len(line) To 2 Step -1\n        If Mid$(line, i, 1) = \".\" Then\n            Main = Mid$(line, i + 1)\n            Exit Function\n        End If\n    Next i\n    Main = \"\"\nEnd Function\n" {
		t.Fatal("fixture source differs from the normalized original")
	}
	return string(data)
}

func TestIssue62FilenameExtensionTypedExecution(t *testing.T) {
	input := Input{ProjectName: "Issue62", ModuleName: "FilenameExtension", Text: issue62Fixture(t), AttributesKnownEmpty: true}
	for _, tc := range []struct{ name, line, want string }{
		{"simple", "a.pdf", "pdf"},
		{"multiple dots", "a.tar.gz", "gz"},
		{"leading dot and extension", ".a.b", "b"},
		{"adjacent dots", "x..y", "y"},
		{"unicode", "資料.表", "表"},
		{"no dot", "README", ""},
		{"leading dot only", ".profile", ""},
		{"trailing dot", "a.", ""},
		{"empty", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ExecuteStringRuntimeFunction(t.Context(), input, "Main", tc.line, 10_000)
			if err != nil || got.Value.Type != "String" || got.Value.String != tc.want {
				t.Fatalf("Main(%q) = %+v, %v; want String %q", tc.line, got.Value, err, tc.want)
			}
		})
	}
}

func TestIssue62ForwardScanControl(t *testing.T) {
	input := Input{ProjectName: "Issue62Control", ModuleName: "Forward", Text: issue62ForwardControl, AttributesKnownEmpty: true}
	for _, tc := range []struct{ line, want string }{
		{"a.pdf", "pdf"}, {"a.tar.gz", "gz"}, {".a.b", "b"}, {"x..y", "y"}, {"資料.表", "表"},
		{"README", ""}, {".profile", ""}, {"a.", ""}, {"", ""},
	} {
		got, err := ExecuteStringRuntimeFunction(t.Context(), input, "Main", tc.line, 10_000)
		if err != nil || got.Value.Type != "String" || got.Value.String != tc.want {
			t.Fatalf("forward Main(%q) = %+v, %v; want String %q", tc.line, got.Value, err, tc.want)
		}
	}
}

func TestIssue62ReverseLoopBoundaryControl(t *testing.T) {
	input := Input{ProjectName: "Issue62Control", ModuleName: "Reverse", Text: issue62ReverseControl, AttributesKnownEmpty: true}
	for _, tc := range []struct {
		line string
		want int32
	}{{"", 0}, {"x", 0}, {"xy", 2}, {"xyz", 32}, {"wxyz", 432}} {
		got, err := ExecuteFunction(t.Context(), input, "Main", []ExecutionArgument{{Kind: ExecutionArgumentString, String: tc.line}}, 10_000, ExecutionCheckRuntime)
		if err != nil || got.Value.Type != "Long" || got.Value.Long != tc.want {
			t.Fatalf("reverse Main(%q) = %+v, %v; want Long %d", tc.line, got.Value, err, tc.want)
		}
	}
}

package compilecli

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRunElseIfThroughNormalCLIBinary(t *testing.T) {
	const source = "Option Explicit\nPublic Function Main(ByVal price As Long, ByVal qty As Long) As Long\n" +
		"If price < 0 Then\nMain = 0\nExit Function\n" +
		"ElseIf qty <= 0 Then\nMain = 1\nExit Function\n" +
		"Else\nMain = 2\nEnd If\nEnd Function\n"
	path := filepath.Join(t.TempDir(), "guard.bas")
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	name := "vba"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	binary := filepath.Join(t.TempDir(), name)
	build := exec.Command("go", "build", "-o", binary, "../../cmd/vba")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v\n%s", err, output)
	}
	for _, tc := range []struct{ args, want string }{
		{`[-1,0]`, "0\n"},
		{`[1,0]`, "1\n"},
		{`[1,1]`, "2\n"},
	} {
		var stdout, stderr bytes.Buffer
		cmd := exec.Command(binary, "run", path, "--entry", "Main", "--args", tc.args)
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		status := binaryExit(t, cmd.Run())
		if status != 0 || stdout.String() != tc.want || stderr.Len() != 0 {
			t.Errorf("vba run args %s = status %d, stdout %q, stderr %q; want %q", tc.args, status, stdout.String(), stderr.String(), tc.want)
		}
	}
}

func TestIssue60AttendanceThroughNormalCLIBinary(t *testing.T) {
	module := filepath.Join("..", "compile", "testdata", "issue60-attendance.bas")
	name := "vba"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	binary := filepath.Join(t.TempDir(), name)
	build := exec.Command("go", "build", "-o", binary, "../../cmd/vba")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v\n%s", err, output)
	}
	for _, tc := range []struct {
		row  string
		want string
	}{
		{"", "0\n"}, {"P", "0\n"}, {"L", "1\n"}, {"A", "3\n"},
		{"PLALP", "5\n"}, {"LLL", "3\n"}, {"?", "-1\n"},
		{"LP?A", "-1\n"}, {"A L", "-1\n"},
	} {
		args, err := json.Marshal([]string{tc.row})
		if err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		cmd := exec.Command(binary, "run", module, "--entry", "Main", "--args", string(args))
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		status := binaryExit(t, cmd.Run())
		if status != 0 || stdout.String() != tc.want || stderr.Len() != 0 {
			t.Errorf("Issue60 Main(%q) = status %d stdout=%q stderr=%q; want %q", tc.row, status, stdout.String(), stderr.String(), tc.want)
		}
	}

	unsupported := filepath.Join(t.TempDir(), "unsupported-do.bas")
	source := "Option Explicit\nPublic Function Probe() As Long\nDim i As Long\nDo While i < 1\nIf i = 0 Then\nProbe = 1\nElseIf i = 1 Then\nProbe = 2\nEnd If\nLoop\nEnd Function\n"
	if err := os.WriteFile(unsupported, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(binary, "run", unsupported, "--entry", "Probe", "--args", "[]")
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	status := binaryExit(t, cmd.Run())
	if status != 3 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "run.unsupported: source has incomplete bound facts") {
		t.Fatalf("direct Do/ElseIf = status %d stdout=%q stderr=%q; want unsupported with empty stdout", status, stdout.String(), stderr.String())
	}
}

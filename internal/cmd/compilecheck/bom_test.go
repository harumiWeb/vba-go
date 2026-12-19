package main

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
)

func TestBOMFilesThroughBinary(t *testing.T) {
	// Exercise real process exit codes, not go run's remapped child exit code.
	binary := filepath.Join(t.TempDir(), "compilecheck")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	for _, mode := range []string{"body", "export"} {
		for _, eol := range []string{"\n", "\r\n"} {
			for _, marker := range []string{"", "\ufeff"} {
				t.Run(fmt.Sprintf("BM01-03/%s/eol%d/bom%d", mode, len(eol), len(marker)), func(t *testing.T) {
					header := ""
					if mode == "export" {
						header = "Attribute VB_Name = \"Actual\"" + eol
					}
					prefix := marker + header + "Option Explicit" + eol + "'日本語😀" + eol + "Sub Work()" + eol + "Dim n As Long" + eol
					text := prefix + "\tDim N As Long" + eol + "End Sub" + eol
					path := writeSource(t, text)
					args := bomArgs(mode, path)
					status, out, errOut := runBinary(t, binary, args...)
					line := 5
					if mode == "export" {
						line++
					}
					start := len(prefix) + 5 // tab + Dim + space; exact original bytes
					previous := len(prefix) - len("n As Long") - len(eol)
					for _, want := range []string{
						fmt.Sprintf(":%d:6 bytes[%d,%d): violation compile.duplicate-local", line, start, start+1),
						fmt.Sprintf(":%d:5 bytes[%d,%d)", line-1, previous, previous+1),
						"compile.references-unverified", "whole-project validity not established",
					} {
						if status != 1 || errOut != "" || !strings.Contains(out, want) {
							t.Fatalf("want %q, status=%d\n%s\n%s", want, status, out, errOut)
						}
					}
					if mode == "export" && (!strings.Contains(out, `module "Actual"`) || strings.Contains(out, "compile.export-name-unverified")) {
						t.Fatalf("BM01 VB_Name lost: %s", out)
					}
				})
			}
		}
		for _, tc := range []struct {
			id, text, want string
			status         int
		}{
			{"BM04-empty", "\ufeff", "whole-project validity not established", 3},
			{"BM05-double", "\ufeff\ufeffOption Explicit\n", "incomplete parser.", 3},
			{"BM05-interior", "Option\ufeff Explicit\n", "incomplete parser.", 3},
			{"BM05-comment", "\ufeff'日本\ufeff語\nOption Explicit\n", "violations=0", 3},
			{"BM06-invalid", "\xff", "expected UTF-8", 2},
			{"BM06-invalid-after-bom", "\ufeff\xff", "expected UTF-8", 2},
			{"BM06-utf16le", "\xff\xfeO\x00", "expected UTF-8", 2},
			{"BM06-utf16be", "\xfe\xff\x00O", "expected UTF-8", 2},
			// No encoding autodetection: BOM-less UTF-16 ASCII bytes are valid
			// UTF-8 containing NUL, so they reach parser recovery unchanged.
			{"BM06-nul", "O\x00p\x00", "incomplete parser.", 3},
		} {
			t.Run(tc.id+"/"+mode, func(t *testing.T) {
				status, out, errOut := runBinary(t, binary, bomArgs(mode, writeSource(t, tc.text))...)
				if status != tc.status || !strings.Contains(out+errOut, tc.want) || tc.status == 2 && out != "" || tc.status != 2 && errOut != "" {
					t.Fatalf("status=%d want=%d\n%s\n%s", status, tc.status, out, errOut)
				}
			})
		}
		for _, eol := range []string{"\n", "\r\n"} {
			header := ""
			line := 2
			if mode == "export" {
				header = "Attribute VB_Name = \"Actual\"" + eol
				line++
			}
			prefix := "\ufeff" + header + "Sub Main()" + eol
			text := prefix + "    value = \"結果😀\": other =" + eol + "End Sub" + eol
			status, out, errOut := runBinary(t, binary, bomArgs(mode, writeSource(t, text))...)
			// The missing operand follows 33 UTF-8 bytes on this physical line.
			want := fmt.Sprintf(":%d:34 bytes[%d,%d): incomplete parser.recovery.missing", line, len(prefix)+33, len(prefix)+33)
			if status != 3 || errOut != "" || !strings.Contains(out, want) {
				t.Fatalf("BM03 same-line Unicode byte column: want %s; %d %s %s", want, status, out, errOut)
			}
		}
		header := ""
		line, column := 1, 4
		if mode == "export" {
			header = "Attribute VB_Name = \"Actual\"\n"
			line, column = 2, 1
		}
		// Recovery extends to the original EOF, including the leading marker.
		text := "\ufeff" + header + "Sub Broken()\n    Dim value As Long\n"
		status, out, errOut := runBinary(t, binary, bomArgs(mode, writeSource(t, text))...)
		want := fmt.Sprintf(":%d:%d bytes[%d,%d): incomplete parser.recovery.error", line, column, 3+len(header), len(text))
		if status != 3 || errOut != "" || !strings.Contains(out, want) {
			t.Fatalf("BM04 original EOF: want %s; %d %s %s", want, status, out, errOut)
		}
	}
	// VB_Name's A is at byte 24 (BOM 3 + header prefix 21), column 25.
	path := writeSource(t, "\ufeffAttribute VB_Name = \"Actual\"\nOption Explicit\n")
	status, out, errOut := runBinary(t, binary, "-project", "Experiment", "-standard-export", path, "-standard-export", path)
	if status != 1 || errOut != "" || strings.Count(out, ":1:25 bytes[24,30)") != 2 || !strings.Contains(out, "compile.duplicate-module") {
		t.Fatalf("BM02 original header/related positions: %d %s %s", status, out, errOut)
	}
}

func bomArgs(mode, path string) []string {
	if mode == "export" {
		return []string{"-project", "Experiment", "-standard-export", path}
	}
	return []string{"-project", "Experiment", "-module", "Logical=" + path, "-attributes-known-empty"}
}

func runBinary(t *testing.T, binary string, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	cmd := exec.Command(binary, args...)
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		if _, ok := errors.AsType[*exec.ExitError](err); !ok {
			t.Fatal(err)
		}
	}
	return cmd.ProcessState.ExitCode(), out.String(), errOut.String()
}

func TestBOMDisplayByteColumnsAndEOF(t *testing.T) {
	for _, tc := range []struct {
		text       string
		start, end int
		want       string
	}{
		{"\ufeff'日本語😀\r\n", 13, 17, "body:1:14 bytes[13,17)"},
		{"\ufeff'日本語😀\r\n", 19, 19, "body:2:1 bytes[19,19)"},
		{"\ufeff'日本語😀\n", 18, 18, "body:2:1 bytes[18,18)"},
		{"\ufeff'日本語😀", 17, 17, "body:1:18 bytes[17,17)"},
		{"\ufeff", 3, 3, "body:1:4 bytes[3,3)"},
	} {
		snapshot, err := source.NewSnapshot(tc.text)
		if err != nil {
			t.Fatal(err)
		}
		span, err := snapshot.Span(tc.start, tc.end)
		if err != nil {
			t.Fatal(err)
		}
		if got := formatPosition(span, map[source.Snapshot]string{snapshot: "body"}); got != tc.want {
			t.Fatalf("BM03/04 got %q want %q", got, tc.want)
		}
	}
}

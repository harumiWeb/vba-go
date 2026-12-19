package compilecli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestIssue62FilenameExtensionThroughNormalCLI(t *testing.T) {
	path := filepath.Join("..", "compile", "testdata", "issue62-filename-extension.bas")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ line, want string }{
		{"a.pdf", "pdf"}, {"a.tar.gz", "gz"}, {".a.b", "b"}, {"x..y", "y"}, {"資料.表", "表"},
		{"README", ""}, {".profile", ""}, {"a.", ""}, {"", ""},
	} {
		t.Run(tc.line, func(t *testing.T) {
			args, err := json.Marshal([]string{tc.line})
			if err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			status := runLong([]string{path, "--entry", "Main", "--args", string(args)}, &stdout, &stderr)
			want, err := json.Marshal(tc.want)
			if err != nil {
				t.Fatal(err)
			}
			if status != 0 || stdout.String() != string(want)+"\n" || stderr.Len() != 0 {
				t.Fatalf("CLI Main(%q) = status %d, stdout %q, stderr %q; want JSON %s plus LF", tc.line, status, stdout.String(), stderr.String(), want)
			}
		})
	}
	if bytes.Contains(data, []byte("\r")) || !bytes.HasSuffix(data, []byte("\n")) {
		t.Fatal("fixture must use LF line endings and end with LF")
	}
}

func TestIssue62FilenameExtensionOrdinaryCompileRemainsIndeterminate(t *testing.T) {
	path := filepath.Join("..", "compile", "testdata", "issue62-filename-extension.bas")
	var stdout, stderr bytes.Buffer
	status := Run(arguments(path), &stdout, &stderr)
	e := decode(t, stdout.Bytes())
	if status != 3 || e.Verdict == nil || *e.Verdict != "indeterminate" || e.Coverage == nil || e.Coverage.Complete || len(e.Coverage.Reasons) != 2 || e.Coverage.Reasons[0] != "unsupported" || e.Coverage.Reasons[1] != "unverified" || len(e.Diagnostics) == 0 || stderr.Len() != 0 {
		t.Fatalf("ordinary compile = status %d, verdict %v, coverage %+v, diagnostics %d, stderr %q; want completed indeterminate with unsupported/unverified gaps", status, e.Verdict, e.Coverage, len(e.Diagnostics), stderr.String())
	}
}

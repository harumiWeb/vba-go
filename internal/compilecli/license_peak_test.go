package compilecli

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestIssue54LicensePeakThroughNormalCLI(t *testing.T) {
	path := filepath.Join("..", "compile", "testdata", "license-peak.bas")
	for _, tc := range []struct {
		events   string
		capacity int32
		want     string
	}{
		{"++-++---", 3, "3\n"},
		{"++-++---", 2, "-2\n"},
		{"-+", 4, "-1\n"},
		{"", 2, "0\n"},
		{"+-+-", 1, "1\n"},
		{"+.+-", 2, "2\n"},
		{"+", 0, "-2\n"},
		{"", -1, "-3\n"},
		{"-++", 1, "-1\n"},
		{"++---", 1, "-2\n"},
		{"+++----", 2, "-2\n"},
	} {
		encoded, err := json.Marshal([]any{tc.events, tc.capacity})
		if err != nil {
			t.Fatal(err)
		}
		arguments := string(encoded)
		var stdout, stderr bytes.Buffer
		status := runLong([]string{path, "--entry", "Peak", "--args", arguments}, &stdout, &stderr)
		if status != 0 || stdout.String() != tc.want || stderr.Len() != 0 {
			t.Errorf("vba run --args %s = exit %d, stdout %q, stderr %q; want exit 0 and %q", arguments, status, stdout.String(), stderr.String(), tc.want)
		}
	}
}

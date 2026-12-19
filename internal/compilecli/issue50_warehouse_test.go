package compilecli

import (
	"bytes"
	"path/filepath"
	"testing"
)

func TestIssue50WarehouseThroughNormalCLI(t *testing.T) {
	path := filepath.Join("..", "compile", "testdata", "issue50-warehouse.bas")
	for _, tc := range []struct {
		args string
		want string
	}{
		{`["BOX,EA,BOX"]`, "13\n"},
		{`["EA,EA"]`, "2\n"},
		{`["BOX,,EA,box,X"]`, "7\n"},
		{`[""]`, "0\n"},
		{`["BOX,BOX,EA,EA"]`, "14\n"},
	} {
		var stdout, stderr bytes.Buffer
		status := runLong([]string{path, "--entry", "Warehouse", "--args", tc.args}, &stdout, &stderr)
		if status != 0 || stdout.String() != tc.want || stderr.Len() != 0 {
			t.Errorf("vba run args %s = exit %d, stdout %q, stderr %q; want exit 0 and %q", tc.args, status, stdout.String(), stderr.String(), tc.want)
		}
	}
}

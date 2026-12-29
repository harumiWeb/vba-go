package compilecli

import (
	"bytes"
	"path/filepath"
	"testing"
)

func TestRunLineFeesVariantSubtotal(t *testing.T) {
	const args = `[{"type":"Variant","subtype":"Variant()","lower":1,"values":[{"type":"Long","value":1},{"type":"String","value":"n/a"},{"type":"Double","value":1}]},{"type":"Double","value":0.125}]`
	path := filepath.Join("..", "compile", "testdata", "line-fees.bas")
	var stdout, stderr bytes.Buffer
	status := runLong([]string{path, "--entry", "LineFees", "--args", args}, &stdout, &stderr)
	if status != 0 || stdout.String() != "0.24\n" || stderr.Len() != 0 {
		t.Fatalf("status=%d stdout=%q stderr=%q", status, stdout.String(), stderr.String())
	}
}

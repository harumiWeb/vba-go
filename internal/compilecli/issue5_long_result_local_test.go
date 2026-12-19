package compilecli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLongLocalResultRun(t *testing.T) {
	path := filepath.Join("..", "compile", "testdata", "issue5-long-result-local.bas")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	original := string(data)
	current := strings.Replace(original, "Balance = n", "Balance = 19", 1)
	product := strings.Replace(current, "10 - Balance", "(Balance + n) * 3", 1)
	reversed := strings.Replace(current, "10 - Balance", "bALANCE - 10", 1)
	parameter := strings.Replace(current, "10 - Balance", "10 - n", 1)
	current = strings.Replace(current, "10 - Balance", "10 - bALANCE", 1)
	initial := strings.Replace(original, "Balance = n\n", "", 1)
	inner := strings.Replace(initial, "10 - Balance", "Balance + (32767 + 1)", 1)
	for _, tc := range []struct {
		text, args, output string
		overflow           int
	}{
		{original, `["R",7]`, "3\n", 0},
		{original, `["",2147483647]`, "-2147483637\n", 0},
		{original, `["R",-2147483648]`, "", 127},
		{current, `["R",7]`, "-9\n", 0},
		{current, `["",19]`, "-9\n", 0},
		{current, `["R",-2147483648]`, "-9\n", 0},
		{parameter, `["R",7]`, "3\n", 0},
		{parameter, `["",19]`, "-9\n", 0},
		{parameter, `["R",-2147483648]`, "", 128},
		{reversed, `["R",7]`, "9\n", 0},
		{product, `["R",7]`, "78\n", 0},
		{product, `["R",715827863]`, "2147483646\n", 0},
		{product, `["R",715827864]`, "", 139},
		{product, `["R",2147483647]`, "", 134},
		{initial, `["R",7]`, "10\n", 0},
		{inner, `["",7]`, "", strings.LastIndex(inner, "+")},
	} {
		file := path
		if tc.text != original {
			file = issue68WriteSource(t, tc.text)
		}
		var out, diagnostic bytes.Buffer
		status := Run([]string{"run", file, "--entry", "Balance", "--args", tc.args}, &out, &diagnostic)
		ok := status == 0 && diagnostic.Len() == 0
		if tc.overflow != 0 {
			where := fmt.Sprintf(" (%s bytes [%d,%d))\n", file, tc.overflow, tc.overflow+1)
			ok = status == 4 && strings.HasPrefix(diagnostic.String(), "run.overflow: VBA runtime error 6:") &&
				strings.HasSuffix(diagnostic.String(), where)
		}
		if !ok || out.String() != tc.output {
			t.Fatalf("%s status %d, stdout %q, stderr %q\n%s", tc.args, status, out.String(), diagnostic.String(), tc.text)
		}
	}
}

package compilecli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/compile"
	"github.com/harumiWeb/vba-go/internal/vm"
)

func TestIssue45TrailingOptionalLongInternalCall(t *testing.T) {
	tests := []struct {
		name, defaultValue, actual string
		amount, want               int32
	}{
		{name: "omitted", defaultValue: "500", actual: "WithFee(amount)", amount: 3600, want: 4100},
		{name: "explicit default", defaultValue: "500", actual: "WithFee(amount, 500)", amount: 3600, want: 4100},
		{name: "explicit zero", defaultValue: "500", actual: "WithFee(amount, 0)", amount: 3600, want: 3600},
		{name: "named reverse order", defaultValue: "500", actual: "WithFee(fee:=500, amount:=amount)", amount: 3600, want: 4100},
		{name: "named required with omission", defaultValue: "500", actual: "WithFee(amount:=amount)", amount: 3600, want: 4100},
		{name: "zero default", defaultValue: "0", actual: "WithFee(amount)", amount: 3600, want: 3600},
		{name: "upper default", defaultValue: "32767", actual: "WithFee(amount)", amount: 0, want: 32767},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			source := issue45Source(test.defaultValue, test.actual)
			path := writeIssue45Source(t, source)
			var stdout, stderr bytes.Buffer
			status := runLong([]string{path, "--entry", "Main", "--args", "[" + strconv.FormatInt(int64(test.amount), 10) + "]"}, &stdout, &stderr)
			want := strconv.FormatInt(int64(test.want), 10) + "\n"
			if status != 0 || stdout.String() != want || stderr.Len() != 0 {
				t.Fatalf("CLI = status %d, stdout %q, stderr %q; want %q", status, stdout.String(), stderr.String(), want)
			}

			result, err := compile.ExecuteLongFunction(context.Background(), compile.Input{
				ProjectName: "Issue45", ModuleName: "FeeModule", Text: source, AttributesKnownEmpty: true,
			}, "Main", test.amount, 1_000_000)
			if err != nil || result.Value.Type != "Long" || result.Value.Long != test.want {
				t.Fatalf("typed API = %+v, %v; want Long %d", result.Value, err, test.want)
			}
		})
	}
}

func TestIssue45UnsupportedOptionalDefaultRemainsUnsupported(t *testing.T) {
	path := writeIssue45Source(t, issue45Source("32768", "WithFee(amount)"))
	var stdout, stderr bytes.Buffer
	status := runLong([]string{path, "--entry", "Main", "--args", "[3600]"}, &stdout, &stderr)
	if status != 3 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "run.unsupported") {
		t.Fatalf("CLI unsupported default = status %d, stdout %q, stderr %q; want explicit unsupported result", status, stdout.String(), stderr.String())
	}
}

func TestIssue45NamedArgumentOrderAffectsCalleeValues(t *testing.T) {
	for _, test := range []struct {
		name, actual string
	}{
		{name: "named reverse order", actual: "WithFee(fee:=500, amount:=amount)"},
		{name: "named forward control", actual: "WithFee(amount:=amount, fee:=500)"},
	} {
		t.Run(test.name, func(t *testing.T) {
			source := issue45OrderedSource(test.actual)
			path := writeIssue45Source(t, source)
			var stdout, stderr bytes.Buffer
			status := runLong([]string{path, "--entry", "Main", "--args", "[3600]"}, &stdout, &stderr)
			if status != 0 || stdout.String() != "360500\n" || stderr.Len() != 0 {
				t.Fatalf("CLI = status %d, stdout %q, stderr %q; want 360500", status, stdout.String(), stderr.String())
			}

			result, err := compile.ExecuteLongFunction(context.Background(), compile.Input{
				ProjectName: "Issue45", ModuleName: "FeeModule", Text: source, AttributesKnownEmpty: true,
			}, "Main", 3600, 1_000_000)
			if err != nil || result.Value.Type != "Long" || result.Value.Long != 360500 {
				t.Fatalf("typed API = %+v, %v; want Long 360500", result.Value, err)
			}
		})
	}
}

func TestIssue45MissingRequiredArgumentIsRejected(t *testing.T) {
	source := issue45Source("500", "WithFee()")
	checked, err := compile.Check(compile.Input{ProjectName: "Issue45", ModuleName: "FeeModule", Text: source, AttributesKnownEmpty: true})
	if err != nil || len(checked.Violations) != 1 || checked.Violations[0].Code != "compile.argument-count" {
		t.Fatalf("compile missing required argument = %+v, %v; want compile.argument-count", checked.Violations, err)
	}
	path := writeIssue45Source(t, source)
	var stdout, stderr bytes.Buffer
	status := runLong([]string{path, "--entry", "Main", "--args", "[3600]"}, &stdout, &stderr)
	if status == 0 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "compile violations") {
		t.Fatalf("CLI missing required argument = status %d, stdout %q, stderr %q; want compile rejection", status, stdout.String(), stderr.String())
	}
}

func TestIssue45VMFrameStillRejectsMissingArgument(t *testing.T) {
	procedure := vm.Procedure{
		Parameters: []vm.Location{0, 1},
		Slots:      vm.Storage{0: {Kind: vm.ValueKindLong}, 1: {Kind: vm.ValueKindLong}, 2: {Kind: vm.ValueKindLong}},
		Result:     2,
	}
	_, err := vm.ExecuteFunctionValues(context.Background(), map[uint32]vm.Procedure{1: procedure}, 1,
		[]vm.Value{{Kind: vm.ValueKindLong, Number: 1}}, 100, 10)
	var executionErr *vm.ExecutionError
	if !errors.As(err, &executionErr) || executionErr.Code != vm.ErrorUnsupported || !strings.Contains(err.Error(), "required argument mapping is unavailable") {
		t.Fatalf("VM frame validation = %v; want unsupported missing-argument mapping", err)
	}
}

func issue45Source(defaultValue, call string) string {
	return "Option Explicit\n" +
		"Public Function Main(ByVal amount As Long) As Long\n" +
		"    Main = " + call + "\n" +
		"End Function\n" +
		"Private Function WithFee(ByVal amount As Long, Optional ByVal fee As Long = " + defaultValue + ") As Long\n" +
		"    WithFee = amount + fee\n" +
		"End Function\n"
}

func issue45OrderedSource(call string) string {
	return "Option Explicit\n" +
		"Public Function Main(ByVal amount As Long) As Long\n" +
		"    Main = " + call + "\n" +
		"End Function\n" +
		"Private Function WithFee(ByVal amount As Long, Optional ByVal fee As Long = 500) As Long\n" +
		"    WithFee = amount * 100 + fee\n" +
		"End Function\n"
}

func writeIssue45Source(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fee.bas")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

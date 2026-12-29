package compilecli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunDiscountedTotal(t *testing.T) {
	const text = `Option Explicit
Public Function DiscountedTotal(ByVal prices As Variant, ByVal discount As Double) As Double
    Dim i As Long
    Dim subtotal As Double
    For i = LBound(prices) To UBound(prices)
        If IsNumeric(prices(i)) Then
            subtotal = subtotal + CDbl(prices(i))
        End If
    Next i
    DiscountedTotal = Round(subtotal * (1 - discount), 2)
End Function
`
	const args = `[{"type":"Variant","subtype":"Variant()","lower":-1,"values":[{"type":"Long","value":100},{"type":"String","value":"skip"},{"type":"String","value":"20"},{"type":"Double","value":0.5}]},{"type":"Double","value":0.125}]`
	path := filepath.Join(t.TempDir(), "DiscountedTotal.bas")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	status := runLong([]string{path, "--entry", "DiscountedTotal", "--args", args}, &stdout, &stderr)
	if status != 0 || stdout.String() != "105.44\n" || stderr.Len() != 0 {
		t.Fatalf("status=%d stdout=%q stderr=%q", status, stdout.String(), stderr.String())
	}
}

func TestVariantTotalTaggedRateWire(t *testing.T) {
	first := `[{"type":"Variant","subtype":"Variant()","lower":0,"values":[{"type":"Long","value":1}]},`
	for _, tc := range []struct {
		suffix string
		double bool
	}{
		{`{"type":"Double","value":1}]`, true}, {`{"value":1,"type":"Double"}]`, true}, {`1]`, false},
	} {
		args, err := parseJSONRunArguments(first + tc.suffix)
		if err != nil || len(args) != 2 || args[0].array == nil || args[1].isDouble != tc.double ||
			tc.double && args[1].double != 1 || !tc.double && args[1].integer != 1 {
			t.Fatalf("%s: %#v, %v", tc.suffix, args, err)
		}
	}
	for _, suffix := range []string{
		`{"type":"Double","value":1,"val\u0075e":2}]`,
		`{"type":"Double","ty\u0070e":"Double","value":1}]`,
		`{"type":"Double","value":1,"more":2}]`,
		`{"type":"Double"}]`,
		`{"value":1}]`,
		`{"type":"double","value":1}]`,
		`{"type":"Double","value":"1"}]`,
		`{"type":"Double","value":null}]`,
		`{"type":"Double","value":1e309}]`,
		`{"type":"Double","value":1e-999}]`,
		`{"type":"Double","value":[[[[1]]]]}]`,
		`{"type":"Double","value":1},2]`,
		`0.1]`,
	} {
		if _, err := parseJSONRunArguments(first + suffix); err == nil {
			t.Errorf("accepted %s", suffix)
		}
	}
	suffix := `{"type":"Double","value":1}]`
	bounded := first + strings.Repeat(" ", maxVariantArrayWire-len(first)-len(suffix)) + suffix
	if _, err := parseJSONRunArguments(bounded); err != nil {
		t.Fatalf("at wire limit: %v", err)
	}
	if _, err := parseJSONRunArguments(bounded + " "); err == nil {
		t.Fatal("accepted beyond wire limit")
	}
	const element = `{"type":"Long","value":1}`
	maxRows := strings.Repeat(element+",", 4095) + element
	for _, tc := range []struct {
		rows string
		ok   bool
	}{{maxRows, true}, {maxRows + "," + element, false}} {
		wire := arrayWire("0", tc.rows, `{"type":"Double","value":1}`)
		if _, err := parseJSONRunArguments(wire); (err == nil) != tc.ok {
			t.Fatalf("unexpected mixed array count result: %v", err)
		}
	}
}

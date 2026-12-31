package compilecli

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/compile"
)

func arrayWire(lower, elements, index string) string {
	return `[{"type":"Variant","subtype":"Variant()","lower":` + lower + `,"values":[` + elements + `]},` + index + `]`
}

func TestVariantArrayJSONClosedObjects(t *testing.T) {
	const element = `{"type":"Long","value":10}`
	wire := arrayWire("-1", element, "-1")
	for _, token := range []string{`"type":"Variant"`, `"subtype":"Variant()"`, `"lower":-1`, `"values":[` + element + `]`, `"type":"Long"`, `"value":10`} {
		key, value, _ := strings.Cut(token, ":")
		missing := strings.Replace(wire, token+",", "", 1)
		if missing == wire {
			missing = strings.Replace(wire, ","+token, "", 1)
		}
		for _, bad := range []string{
			missing,
			strings.Replace(wire, token, token+","+token, 1),
			strings.Replace(wire, token, strings.ToUpper(key)+":"+value, 1),
			strings.Replace(wire, token, key+":null", 1),
		} {
			if _, err := parseJSONRunArguments(bad); err == nil {
				t.Errorf("accepted %q", bad)
			}
		}
	}
	for _, bad := range []string{
		strings.Replace(wire, `"lower":-1`, `"lower":-1,"\u006cower":0`, 1),
		strings.Replace(wire, element, `{"type":"Long","value":10,"\u0076alue":1}`, 1),
		strings.Replace(wire, `"lower":-1`, `"rank":2,"lower":-1`, 1),
		strings.Replace(wire, element, `{"type":"Long","value":10,"extra":0}`, 1),
		arrayWire("0", "1", "0"),
		arrayWire("0", "[]", "0"),
		arrayWire("0", "", "0"),
		arrayWire("0", `{"type":"Long","value":[0]}`, "0"),
		arrayWire("0", `{"type":"Integer","value":1}`, "0"),
		arrayWire("0", element, `"0"`),
		wire + "[]",
		`[[1,2],0]`,
	} {
		if _, err := parseJSONRunArguments(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, bad := range []string{"-2147483649", "2147483648", "1.0", "1e0"} {
		for _, input := range []string{
			arrayWire(bad, element, "0"),
			arrayWire("0", element, bad),
			arrayWire("0", `{"type":"Long","value":`+bad+`}`, "0"),
		} {
			if _, err := parseJSONRunArguments(input); err == nil {
				t.Errorf("accepted %q", input)
			}
		}
	}
	reordered := `[{"values":[{"value":10,"t\u0079pe":"Long"}],"lower":-1,"subtype":"Variant()","type":"Variant"},-1]`
	args, err := parseJSONRunArguments(reordered)
	if err != nil || args[0].array.Lower != -1 || args[0].array.Values[0].Long != 10 || args[1].integer != -1 {
		t.Fatalf("reordered object = %+v / %v", args, err)
	}
}

func TestVariantArrayJSONEncodingAndLimits(t *testing.T) {
	tag := func(typ, value string) string { return `{"type":"` + typ + `","value":` + value + `}` }
	for _, tc := range []struct{ raw, want string }{
		{`""`, ""}, {`"\u0000"`, "\x00"}, {`"�"`, "�"}, {`"\ud83d\ude00"`, "😀"}, {`"\\ud800"`, `\ud800`},
	} {
		args, err := parseJSONRunArguments(arrayWire("0", tag("String", tc.raw), "0"))
		if err != nil || args[0].array.Values[0].String != tc.want {
			t.Fatalf("%s: args=%+v err=%v", tc.raw, args, err)
		}
	}
	for _, raw := range []string{`"\ud800"`, `"\udfff"`, `"\ud83d\u0061"`, "\"\xff\""} {
		if _, err := parseJSONRunArguments(arrayWire("0", tag("String", raw), "0")); err == nil {
			t.Errorf("accepted invalid String %q", raw)
		}
	}
	for _, tc := range []struct {
		raw  string
		bits uint64
	}{
		{"-0", 0x8000000000000000}, {"5e-324", 1}, {"1", 0x3ff0000000000000}, {"1.25", 0x3ff4000000000000},
	} {
		args, err := parseJSONRunArguments(arrayWire("0", tag("Double", tc.raw), "0"))
		if err != nil || math.Float64bits(args[0].array.Values[0].Double) != tc.bits {
			t.Fatalf("%s: args=%+v err=%v", tc.raw, args, err)
		}
	}
	for _, raw := range []string{"1e309", "1e-400"} {
		if _, err := parseJSONRunArguments(arrayWire("0", tag("Double", raw), "0")); err == nil {
			t.Errorf("accepted out-of-range Double %s", raw)
		}
	}
	long := tag("Long", "0")
	wire := arrayWire("0", long, "0")
	many := strings.Repeat(long+",", 4095) + long
	bytesLimit := tag("String", `"`+strings.Repeat("ࠀ", 21845)+`a"`)
	unitsHalf := tag("String", `"`+strings.Repeat("a", 16384)+`"`)
	for _, tc := range []struct{ pass, fail string }{
		{arrayWire("0", many, "0"), arrayWire("0", many+","+long, "0")},
		{arrayWire("0", bytesLimit, "0"), arrayWire("0", bytesLimit+","+tag("String", `"a"`), "0")},
		{arrayWire("0", unitsHalf+","+unitsHalf, "0"), arrayWire("0", unitsHalf+","+unitsHalf+","+tag("String", `"a"`), "0")},
		{wire + strings.Repeat(" ", 262144-len(wire)), wire + strings.Repeat(" ", 262145-len(wire))},
		{wire, arrayWire("0", tag("Long", `[0]`), "0")},
		{arrayWire("2147483646", long+","+long, "2147483647"), arrayWire("2147483647", long+","+long, "2147483647")},
	} {
		if _, err := parseJSONRunArguments(tc.pass); err != nil {
			t.Errorf("boundary length %d: %v", len(tc.pass), err)
		}
		if _, err := parseJSONRunArguments(tc.fail); err == nil {
			t.Errorf("accepted successor length %d", len(tc.fail))
		}
	}
	legacy := strings.Repeat(`[{\"type\":\"Variant\",\"values\":[] }]`, 10000)
	args, err := parseJSONRunArguments(`["` + legacy + `",0]`)
	if err != nil || !args[0].isString || len(args[0].text) < 262144 {
		t.Fatalf("legacy large String: %v", err)
	}
	if args, err := parseJSONRunArguments(`["\ud800"]`); err != nil || args[0].text != "�" {
		t.Fatalf("legacy String surrogate: %+v / %v", args, err)
	}
	if _, err := parseJSONRunArguments(`[{"type":"Double","value":"Variant"},{"type":"Double","value":1}]`); err == nil ||
		err.Error() != "argument 1: expected exactly one finite JSON number for Double value" {
		t.Fatalf("legacy Double error: %v", err)
	}
	if _, err := parseJSONRunArguments(`[{"values":[],"value":1,"type":"Double"},{"type":"Double","value":2}]`); err == nil ||
		err.Error() != `argument 1: unknown Double argument key "values"` {
		t.Fatalf("legacy Double extra key: %v", err)
	}
}

func TestVariantArrayWireGateBeforeLegacyDecode(t *testing.T) {
	const nested = `[{"blob":{"inner":{"more":{"n":1}}}},0]`
	const nonlegacy = `[{"type":"Double","values":[],"value":1},{"type":"Double","value":2}]`
	const doublePair = `[{"value":1,"t\u0079pe":"D\u006fuble"},{"type":"Double","value":2}]`
	const quoted = `["Variant() [ {",0]`
	tail := strings.Repeat(" ", maxVariantArrayWire)
	for _, tc := range []struct {
		name, wire string
		depth      int
		limited    bool
	}{
		{"only-nested-objects", nested + tail, 5, true},
		{"depth-five-within-byte-limit", nested, 5, true},
		{"oversized-unknown-double-key", nonlegacy + tail, 3, true},
		{"oversized-duplicate-decoded-key", `[{"type":"Double","t\u0079pe":"Double","value":1},{"type":"Double","value":2}]` + tail, 2, true},
		{"oversized-extra-argument", doublePair[:len(doublePair)-1] + ",0]" + tail, 2, true},
		{"oversized-malformed-number", strings.Replace(doublePair, `"value":1`, `"value":01`, 1) + tail, 2, true},
		{"oversized-escaped-double-pair", doublePair + tail, 2, false},
		{"oversized-long-double-number", strings.Replace(doublePair, `"value":1`, `"value":-0.`+strings.Repeat("0", maxVariantArrayWire), 1), 2, false},
		{"oversized-quoted-structure", quoted + tail, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidate, depth := variantArrayWire(tc.wire)
			_, err := parseJSONRunArguments(tc.wire)
			t.Logf("bytes=%d depth=%d limited-path=%v error=%v", len(tc.wire), depth, candidate, err)
			if depth != tc.depth || candidate != tc.limited {
				t.Fatalf("gate=(%v, %d), want (%v, %d)", candidate, depth, tc.limited, tc.depth)
			}
			if tc.limited && err != errVariantArrayWireLimit || !tc.limited && err != nil {
				t.Fatalf("unexpected parser result: %v", err)
			}
		})
	}
	// Exactly at the byte limit, preserve the established Double diagnostic.
	wire := nonlegacy + strings.Repeat(" ", maxVariantArrayWire-len(nonlegacy))
	_, err := parseJSONRunArguments(wire)
	if err == nil || err.Error() != `argument 1: unknown Double argument key "values"` {
		t.Fatalf("legacy Double diagnostic at byte limit: %v", err)
	}
	if _, err := parseJSONRunArguments(wire + " "); err != errVariantArrayWireLimit {
		t.Fatalf("first byte past limit: %v", err)
	}
}

func TestVariantArrayRunErrorOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "invalid.bas")
	if err := os.WriteFile(path, []byte("invalid source"), 0o600); err != nil {
		t.Fatal(err)
	}
	wire := arrayWire("0", `{"type":"Long","value":0}`, "0")
	for _, tc := range []struct {
		name, args, category string
		status               int
	}{
		{path + ".missing.bas", "[", "input_error", 2},
		{path, "[", "argument_error", 2},
		{path, arrayWire("0", `{"type":"Long","value":0}`, `{"type":"Double","value":1e309}`), "argument_error", 2},
		{path, arrayWire("0", `{"type":"Long","value":0}`, `{"type":"Double","value":0.1}`), "unsupported", 3},
		{path, wire, "unsupported", 3},
	} {
		var stdout, stderr bytes.Buffer
		status := runLong([]string{tc.name, "--entry", "F", "--args", tc.args}, &stdout, &stderr)
		if status != tc.status || stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), "run."+tc.category+":") {
			t.Fatalf("status %d, stdout %q, stderr %q", status, &stdout, &stderr)
		}
	}
	if _, _, _, err := parseRunArguments([]string{path, "--entry", "F", "--args", wire}); err == nil {
		t.Fatal("single-Long helper accepted a Variant array pair")
	}
	args, err := parseJSONRunArguments(wire)
	if err != nil || args[0].array.Values[0].Kind != compile.ExecutionArgumentLong {
		t.Fatalf("tagged Long element: %+v / %v", args, err)
	}
}

func TestVariantSubtotalSingleDescriptorWire(t *testing.T) {
	single := func(pair string) string { return strings.TrimSuffix(pair, ",0]") + "]" }
	long := `{"type":"Long","value":0}`
	wire := single(arrayWire("-1", long, "0"))
	for _, tc := range []struct{ pass, fail string }{
		{wire, strings.TrimSuffix(wire, "]") + ",]"},
		{wire, strings.TrimSuffix(wire, "]") + "],0"},
		{wire, strings.Replace(wire, `"lower":-1`, `"lower":-1,"\u006cower":0`, 1)},
		{wire, strings.Replace(wire, long, `{"type":"Long","value":[0]}`, 1)},
		{wire, strings.Replace(wire, long, `{"type":"Double","value":1e309}`, 1)},
		{wire + strings.Repeat(" ", maxVariantArrayWire-len(wire)), wire + strings.Repeat(" ", maxVariantArrayWire-len(wire)+1)},
		{single(arrayWire("0", strings.Repeat(long+",", 4095)+long, "0")), single(arrayWire("0", strings.Repeat(long+",", 4096)+long, "0"))},
		{single(arrayWire("0", `{"type":"String","value":"`+strings.Repeat("0", 32768)+`"}`, "0")), single(arrayWire("0", `{"type":"String","value":"`+strings.Repeat("0", 32769)+`"}`, "0"))},
	} {
		args, err := parseJSONRunArguments(tc.pass)
		if err != nil || len(args) != 1 || args[0].array == nil {
			t.Fatalf("single descriptor length %d: %v", len(tc.pass), err)
		}
		if _, err := parseJSONRunArguments(tc.fail); err == nil {
			t.Fatalf("accepted malformed single descriptor of length %d", len(tc.fail))
		}
	}
}

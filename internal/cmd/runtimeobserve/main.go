// Command runtimeobserve records one typed vba-go execution for offline comparison.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/harumiWeb/vba-go/internal/compile"
	"github.com/harumiWeb/vba-go/internal/parser"
	"github.com/harumiWeb/vba-go/internal/vm"
)

type typedValue struct {
	Type  string          `json:"type"`
	Value json.RawMessage `json:"value"`
}

type effect struct {
	Name  string     `json:"name"`
	Value typedValue `json:"value"`
}

type input struct {
	Source       string       `json:"source"`
	SourceSHA256 string       `json:"source_sha256"`
	Entry        string       `json:"entry"`
	Arguments    []typedValue `json:"arguments"`
	Effects      []effect     `json:"effects_declared"`
}

type capture struct {
	Origin          string         `json:"origin"`
	Status          string         `json:"status"`
	Method          string         `json:"method"`
	HarnessRevision string         `json:"harness_revision"`
	CapturedAt      string         `json:"captured_at"`
	SourceVerified  bool           `json:"source_verified"`
	Environment     map[string]any `json:"environment"`
}

type observation struct {
	Outcome         string        `json:"outcome"`
	Value           *typedValue   `json:"value,omitempty"`
	Error           *guestError   `json:"error,omitempty"`
	Reason          string        `json:"reason,omitempty"`
	EffectsObserved []effectValue `json:"effects_observed"`
}

type guestError struct {
	Number     int             `json:"number"`
	Code       string          `json:"code"`
	SourceSpan *sourceByteSpan `json:"source_span,omitempty"`
}

type sourceByteSpan struct {
	StartByte int `json:"start_byte"`
	EndByte   int `json:"end_byte"`
}

type effectValue struct {
	Name  string     `json:"name"`
	Value typedValue `json:"value"`
}

type record struct {
	SchemaVersion int         `json:"schema_version"`
	Phase         string      `json:"phase"`
	CaseID        string      `json:"case_id"`
	Input         input       `json:"input"`
	InputSHA256   string      `json:"input_sha256"`
	Capture       capture     `json:"capture"`
	Observation   observation `json:"observation"`
}

const runtimeObservationMethod = "internal/compile.ExecuteFunction"

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: runtimeobserve <runtime-case.json>")
		return 2
	}
	data, err := os.ReadFile(args[0])
	if err != nil {
		fmt.Fprintf(stderr, "input_error: %v\n", err)
		return 2
	}
	if !utf8.Valid(data) {
		fmt.Fprintln(stderr, "input_error: JSON input is not valid UTF-8")
		return 2
	}
	if err := rejectDuplicateJSONKeys(data); err != nil {
		fmt.Fprintf(stderr, "input_error: %v\n", err)
		return 2
	}
	if err := validateRawInput(data); err != nil {
		fmt.Fprintf(stderr, "input_error: %v\n", err)
		return 2
	}
	var rec record
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&rec); err != nil {
		fmt.Fprintf(stderr, "input_error: %v\n", err)
		return 2
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		fmt.Fprintln(stderr, "input_error: trailing JSON data")
		return 2
	}
	if rec.SchemaVersion != 1 || rec.Phase != "runtime" || rec.CaseID == "" || rec.Input.Entry == "" {
		fmt.Fprintln(stderr, "input_error: expected runtime schema v1, case_id, and entry")
		return 2
	}
	if strings.TrimSpace(rec.CaseID) == "" {
		fmt.Fprintln(stderr, "input_error: case_id must not be blank")
		return 2
	}
	if err := validateInput(rec.Input); err != nil {
		fmt.Fprintf(stderr, "input_error: %v\n", err)
		return 2
	}
	sourceHash := sha256.Sum256([]byte(rec.Input.Source))
	if !validDigest(rec.Input.SourceSHA256) || rec.Input.SourceSHA256 != hex.EncodeToString(sourceHash[:]) {
		fmt.Fprintln(stderr, "input_error: source SHA-256 mismatch")
		return 2
	}
	inputBytes, err := canonicalInput(rec.Input)
	if err != nil {
		fmt.Fprintf(stderr, "input_error: invalid canonical input: %v\n", err)
		return 2
	}
	inputHash := sha256.Sum256(inputBytes)
	if !validDigest(rec.InputSHA256) || rec.InputSHA256 != hex.EncodeToString(inputHash[:]) {
		fmt.Fprintln(stderr, "input_error: input SHA-256 mismatch")
		return 2
	}
	rec.Capture = capture{Origin: "engine", Status: "observed", Method: runtimeObservationMethod,
		HarnessRevision: "runtime-observe-v1", CapturedAt: time.Now().UTC().Format(time.RFC3339Nano),
		SourceVerified: true, Environment: map[string]any{"os": runtime.GOOS, "arch": runtime.GOARCH, "go": runtime.Version()}}
	rec.Observation = execute(rec.Input)
	encoder := json.NewEncoder(stdout)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(rec); err != nil {
		fmt.Fprintf(stderr, "output_error: %v\n", err)
		return 7
	}
	return 0
}

func rejectDuplicateJSONKeys(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := scanJSONValue(decoder); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return fmt.Errorf("trailing JSON data")
	}
	return nil
}

func scanJSONValue(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delimiter, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delimiter {
	case '{':
		seen := make(map[string]struct{})
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return err
			}
			key, ok := keyToken.(string)
			if !ok {
				return fmt.Errorf("object key is not a string")
			}
			if _, duplicate := seen[key]; duplicate {
				return fmt.Errorf("duplicate JSON key %q", key)
			}
			seen[key] = struct{}{}
			if err := scanJSONValue(decoder); err != nil {
				return err
			}
		}
		_, err = decoder.Token() // closing object delimiter
		return err
	case '[':
		for decoder.More() {
			if err := scanJSONValue(decoder); err != nil {
				return err
			}
		}
		_, err = decoder.Token() // closing array delimiter
		return err
	default:
		return fmt.Errorf("unexpected JSON delimiter %q", delimiter)
	}
}

func validDigest(value string) bool {
	if len(value) != sha256.Size*2 {
		return false
	}
	decoded, err := hex.DecodeString(value)
	return err == nil && hex.EncodeToString(decoded) == value
}

func validateRawInput(data []byte) error {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(data, &envelope); err != nil {
		return err
	}
	for key := range envelope {
		if key != "input" && strings.EqualFold(key, "input") {
			return fmt.Errorf("input key must be spelled exactly input")
		}
	}
	var rawInput map[string]json.RawMessage
	if err := json.Unmarshal(envelope["input"], &rawInput); err != nil || len(rawInput) != 5 {
		return fmt.Errorf("input must contain source, source_sha256, entry, arguments, effects_declared")
	}
	for _, key := range []string{"source", "source_sha256", "entry", "arguments", "effects_declared"} {
		if _, ok := rawInput[key]; !ok {
			return fmt.Errorf("input must contain source, source_sha256, entry, arguments, effects_declared")
		}
	}
	for _, key := range []string{"source", "entry"} {
		if err := requireLosslessJSONString(rawInput[key], key); err != nil {
			return err
		}
	}
	var rawArguments []map[string]json.RawMessage
	if err := json.Unmarshal(rawInput["arguments"], &rawArguments); err != nil {
		return fmt.Errorf("arguments must be an array of typed values")
	}
	for i, value := range rawArguments {
		if len(value) != 2 || value["type"] == nil || value["value"] == nil {
			return fmt.Errorf("typed values must contain exactly type and value")
		}
		if err := requireLosslessJSONString(value["value"], fmt.Sprintf("argument %d value", i)); err != nil {
			return err
		}
	}
	var rawEffects []map[string]json.RawMessage
	if err := json.Unmarshal(rawInput["effects_declared"], &rawEffects); err != nil {
		return fmt.Errorf("effects_declared must be an array")
	}
	for i, item := range rawEffects {
		if len(item) != 2 || item["name"] == nil || item["value"] == nil {
			return fmt.Errorf("declared effects require exactly name and value")
		}
		var typedFields map[string]json.RawMessage
		if err := json.Unmarshal(item["value"], &typedFields); err != nil || len(typedFields) != 2 || typedFields["type"] == nil || typedFields["value"] == nil {
			return fmt.Errorf("declared effect value must contain exactly type and value")
		}
		if err := requireLosslessJSONString(item["name"], fmt.Sprintf("declared effect %d name", i)); err != nil {
			return err
		}
		if err := requireLosslessJSONString(typedFields["value"], fmt.Sprintf("declared effect %d value", i)); err != nil {
			return err
		}
	}
	return nil
}

// The input has already passed JSON syntax and UTF-8 checks. Inspect only
// intact string tokens before decoding the record or hashing its values.
func requireLosslessJSONString(raw json.RawMessage, label string) error {
	if len(raw) == 0 || raw[0] != '"' {
		return nil
	}
	unpaired := func() error {
		return fmt.Errorf("%s cannot be represented losslessly as UTF-8: unpaired JSON surrogate", label)
	}
	for i := 1; i < len(raw)-1; i++ {
		if raw[i] != '\\' {
			continue
		}
		i++
		if raw[i] != 'u' {
			continue
		}
		unit, _ := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
		i += 4
		switch {
		case 0xd800 <= unit && unit <= 0xdbff:
			if i+6 >= len(raw)-1 || raw[i+1] != '\\' || raw[i+2] != 'u' {
				return unpaired()
			}
			low, _ := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
			if low < 0xdc00 || low > 0xdfff {
				return unpaired()
			}
			i += 6
		case 0xdc00 <= unit && unit <= 0xdfff:
			return unpaired()
		}
	}
	return nil
}

func validateInput(in input) error {
	if in.Entry == "" {
		return fmt.Errorf("entry is required")
	}
	if in.Arguments == nil {
		return fmt.Errorf("arguments must be an array of typed values")
	}
	for i, arg := range in.Arguments {
		if err := validateTyped(arg, fmt.Sprintf("argument %d", i)); err != nil {
			return err
		}
	}
	if in.Effects == nil {
		return fmt.Errorf("effects_declared must be an array")
	}
	for i, item := range in.Effects {
		if item.Name == "" {
			return fmt.Errorf("declared effect %d requires a name", i)
		}
		if err := validateTyped(item.Value, fmt.Sprintf("declared effect %d value", i)); err != nil {
			return err
		}
	}
	return nil
}

func validateTyped(value typedValue, label string) error {
	if len(value.Value) == 0 || string(value.Value) == "null" {
		return fmt.Errorf("%s must have a typed value", label)
	}
	switch value.Type {
	case "Long":
		var number int32
		if err := json.Unmarshal(value.Value, &number); err != nil {
			return fmt.Errorf("%s Long must be a signed 32-bit integer", label)
		}
		var exact json.Number
		if err := json.Unmarshal(value.Value, &exact); err != nil || strings.ContainsAny(string(value.Value), ".eE") {
			return fmt.Errorf("%s Long must be a signed 32-bit integer", label)
		}
	case "String":
		var text string
		if err := json.Unmarshal(value.Value, &text); err != nil {
			return fmt.Errorf("%s String value must be text", label)
		}
	default:
		return fmt.Errorf("%s has unsupported type %q", label, value.Type)
	}
	return nil
}

func canonicalInput(in input) ([]byte, error) {
	arguments := make([]any, len(in.Arguments))
	for i, arg := range in.Arguments {
		value, err := decodeJSONValue(arg.Value)
		if err != nil {
			return nil, err
		}
		arguments[i] = map[string]any{"type": arg.Type, "value": value}
	}
	effects := make([]any, len(in.Effects))
	for i, item := range in.Effects {
		value, err := decodeJSONValue(item.Value.Value)
		if err != nil {
			return nil, err
		}
		effects[i] = map[string]any{"name": item.Name, "value": map[string]any{"type": item.Value.Type, "value": value}}
	}
	return canonicalJSON(map[string]any{"source": in.Source, "source_sha256": in.SourceSHA256,
		"entry": in.Entry, "arguments": arguments, "effects_declared": effects})
}

func decodeJSONValue(raw json.RawMessage) (any, error) {
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	return value, nil
}

func canonicalJSON(value any) ([]byte, error) {
	var out strings.Builder
	if err := writeCanonical(&out, value); err != nil {
		return nil, err
	}
	return []byte(out.String()), nil
}

func writeCanonical(out *strings.Builder, value any) error {
	switch value := value.(type) {
	case nil:
		out.WriteString("null")
	case bool:
		if value {
			out.WriteString("true")
		} else {
			out.WriteString("false")
		}
	case json.Number:
		number := value.String()
		if integer, err := strconv.ParseInt(number, 10, 64); err == nil {
			number = strconv.FormatInt(integer, 10)
		}
		out.WriteString(number)
	case string:
		writeJSONString(out, value)
	case []any:
		out.WriteByte('[')
		for i, item := range value {
			if i > 0 {
				out.WriteByte(',')
			}
			if err := writeCanonical(out, item); err != nil {
				return err
			}
		}
		out.WriteByte(']')
	case map[string]any:
		keys := make([]string, 0, len(value))
		for key := range value {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		out.WriteByte('{')
		for i, key := range keys {
			if i > 0 {
				out.WriteByte(',')
			}
			writeJSONString(out, key)
			out.WriteByte(':')
			if err := writeCanonical(out, value[key]); err != nil {
				return err
			}
		}
		out.WriteByte('}')
	default:
		return fmt.Errorf("unsupported canonical JSON type %T", value)
	}
	return nil
}

func writeJSONString(out *strings.Builder, value string) {
	const hexDigits = "0123456789abcdef"
	out.WriteByte('"')
	for _, r := range value {
		switch r {
		case '"', '\\':
			out.WriteByte('\\')
			out.WriteRune(r)
		case '\b':
			out.WriteString("\\b")
		case '\f':
			out.WriteString("\\f")
		case '\n':
			out.WriteString("\\n")
		case '\r':
			out.WriteString("\\r")
		case '\t':
			out.WriteString("\\t")
		default:
			if r < 0x20 {
				writeHexEscape(out, uint16(r), hexDigits)
			} else if r < 0x7f {
				out.WriteByte(byte(r))
			} else if r <= 0xffff {
				writeHexEscape(out, uint16(r), hexDigits)
			} else {
				r -= 0x10000
				writeHexEscape(out, uint16(0xd800+(r>>10)), hexDigits)
				writeHexEscape(out, uint16(0xdc00+(r&0x3ff)), hexDigits)
			}
		}
	}
	out.WriteByte('"')
}

func writeHexEscape(out *strings.Builder, value uint16, digits string) {
	out.WriteString("\\u")
	for shift := 12; shift >= 0; shift -= 4 {
		out.WriteByte(digits[(value>>shift)&0xf])
	}
}

func execute(in input) observation {
	if len(in.Effects) != 0 {
		return observation{Outcome: "unsupported", Reason: "current execution API does not expose typed side-effect observations"}
	}
	arguments := make([]compile.ExecutionArgument, len(in.Arguments))
	for i := range in.Arguments {
		arg := in.Arguments[i]
		switch arg.Type {
		case "Long":
			var value int32
			if err := json.Unmarshal(arg.Value, &value); err != nil {
				return observation{Outcome: "infrastructure_failure", Reason: fmt.Sprintf("invalid Long argument %d: %v", i, err)}
			}
			arguments[i] = compile.ExecutionArgument{Kind: compile.ExecutionArgumentLong, Long: value}
		case "String":
			var value string
			if err := json.Unmarshal(arg.Value, &value); err != nil {
				return observation{Outcome: "infrastructure_failure", Reason: fmt.Sprintf("invalid String argument %d: %v", i, err)}
			}
			arguments[i] = compile.ExecutionArgument{Kind: compile.ExecutionArgumentString, String: value}
		default:
			return observation{Outcome: "unsupported", Reason: "argument type is outside the current typed runtime entry points"}
		}
	}
	mode, supported := executionCheckMode(arguments)
	if !supported {
		return observation{Outcome: "unsupported", Reason: "supported signatures: (), (Long), (String), (Long, Long), (String, Long)"}
	}
	input := runtimeCompileInput(in.Source)
	result, err := compile.ExecuteFunction(context.Background(), input, in.Entry, arguments, 1_000_000, mode)
	if err != nil {
		return observeExecutionFailure(err)
	}
	value := new(typedValue)
	value.Type = result.Value.Type
	switch result.Value.Type {
	case "Long":
		value.Value, _ = json.Marshal(result.Value.Long)
	case "Boolean":
		value.Value, _ = json.Marshal(result.Value.Boolean)
	case "String":
		value.Value, _ = json.Marshal(result.Value.String)
	default:
		return observation{Outcome: "unsupported", Reason: "runtime returned an unrepresentable typed value"}
	}
	return observation{Outcome: "return", Value: value, EffectsObserved: []effectValue{}}
}

// runtimeCompileInput retains the observation's original source and digest but
// passes a validated standard-module export to the compile API with VB_Name
// represented as a same-byte-length comment. The parser validates the header,
// and preserving its byte length keeps body source spans aligned to the input.
func runtimeCompileInput(text string) compile.Input {
	input := compile.Input{ProjectName: "RuntimeObservation", ModuleName: "RuntimeObservationModule",
		Text: text, AttributesKnownEmpty: true}
	document, err := parser.ParseStandardModule(text)
	if err != nil {
		return input
	}
	defer document.Close()
	_, name, err := document.StandardExportSyntax(nil)
	if err != nil || name.Text == "" {
		return input
	}
	headerEnd := strings.IndexByte(text, '\n')
	if headerEnd < 0 {
		return input
	}
	input.ModuleName = name.Text
	input.Text = "'" + strings.Repeat(" ", headerEnd-1) + text[headerEnd:]
	return input
}

func executionCheckMode(arguments []compile.ExecutionArgument) (compile.ExecutionCheckMode, bool) {
	switch {
	case len(arguments) == 0:
		return compile.ExecutionCheckRuntime, true
	case len(arguments) == 1 && arguments[0].Kind == compile.ExecutionArgumentLong:
		return compile.ExecutionCheckRuntime, true
	case len(arguments) == 1 && arguments[0].Kind == compile.ExecutionArgumentString:
		return compile.ExecutionCheckBasic, true
	case len(arguments) == 2 && arguments[0].Kind == compile.ExecutionArgumentString && arguments[1].Kind == compile.ExecutionArgumentLong:
		return compile.ExecutionCheckRuntime, true
	case len(arguments) == 2 && arguments[0].Kind == compile.ExecutionArgumentLong && arguments[1].Kind == compile.ExecutionArgumentLong:
		return compile.ExecutionCheckRuntime, true
	default:
		return 0, false
	}
}

func observeExecutionFailure(err error) observation {
	executionErr, ok := errors.AsType[*compile.ExecutionError](err)
	if !ok {
		return observation{Outcome: "infrastructure_failure", Reason: err.Error()}
	}
	switch executionErr.Class() {
	case vm.ErrorClassUnsupported:
		return observation{Outcome: "unsupported", Reason: executionErr.Error()}
	case vm.ErrorClassGuestRuntime:
		if number, known := executionErr.Number(); known {
			var span *sourceByteSpan
			if executionErr.Span.HasLocation() {
				start, end := executionErr.Span.Bounds()
				span = &sourceByteSpan{StartByte: start, EndByte: end}
			}
			return observation{Outcome: "guest_error", Error: &guestError{
				Number: number, Code: string(executionErr.Code), SourceSpan: span,
			}, EffectsObserved: []effectValue{}}
		}
	}
	return observation{Outcome: "infrastructure_failure", Reason: executionErr.Error()}
}

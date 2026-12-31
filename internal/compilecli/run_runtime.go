package compilecli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"github.com/harumiWeb/vba-go/internal/compile"
	"github.com/harumiWeb/vba-go/internal/compileinput"
	"github.com/harumiWeb/vba-go/internal/vm"
)

const runInstructionBudget = 1_000_000

func runLong(args []string, out, errOut io.Writer) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-help" || args[0] == "help") {
		if _, err := fmt.Fprintln(out, "usage: vba run <module.bas> --entry NAME --args '[]' | '[LONG]' | '[\"STRING\"]' | '[\"STRING\",\"STRING\"]' | '[\"STRING\", LONG]' | '[LONG,LONG]' | '[LONG,LONG,LONG]' | '[{\"type\":\"Double\",\"value\":80},{\"type\":\"Double\",\"value\":0.125}]' | '[{\"type\":\"Variant\",\"subtype\":\"Variant()\",\"lower\":-1,\"values\":[{\"type\":\"String\",\"value\":\"20\"}]},-1]' | '[{\"type\":\"Variant\",\"subtype\":\"Variant()\",\"lower\":0,\"values\":[{\"type\":\"Long\",\"value\":10}]},{\"type\":\"Double\",\"value\":0.1}]'"); err != nil {
			fmt.Fprintf(errOut, "output-error: %v\n", err)
			return 7
		}
		if _, err := fmt.Fprintln(out, "Two String inputs require one Public Function in a standard module with known empty attributes, two required explicit ByVal String parameters in declaration order, and a String result."); err != nil {
			fmt.Fprintf(errOut, "output-error: %v\n", err)
			return 7
		}
		return 0
	}
	path, entry, rawArgument, err := parseRunArgumentsJSON(args)
	if err != nil {
		return runFailure(errOut, "argument_error", err.Error(), 2)
	}
	sourceText, err := compileinput.Read(path)
	if err != nil {
		return runFailure(errOut, "input_error", err.Error(), 2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	input := compile.Input{
		ProjectName: "ExecutionExperiment", ModuleName: "ExecutionModule",
		Text: sourceText, AttributesKnownEmpty: true,
	}
	arguments, err := parseJSONRunArguments(rawArgument)
	if err != nil {
		return runFailure(errOut, "argument_error", "--args: "+err.Error(), 2)
	}
	var result compile.ExecutionResult
	if len(arguments) == 0 {
		var noArgumentResult *compile.ExecutionResult
		noArgumentResult, err = compile.ExecuteNoArgumentEntry(ctx, input, entry, runInstructionBudget)
		if err == nil && noArgumentResult == nil {
			return 0 // A successful Sub has no VBA value to print.
		}
		if err == nil {
			result = *noArgumentResult
		}
	} else {
		if len(arguments) == 2 && arguments[1].isString && !arguments[0].isString {
			return runFailure(errOut, "unsupported", "two-argument entries require String followed by Long or Long followed by Long", 3)
		}
		typed := make([]compile.ExecutionArgument, len(arguments))
		for i, argument := range arguments {
			if argument.array != nil {
				typed[i] = compile.ExecutionArgument{Kind: compile.ExecutionArgumentVariantArray, VariantArray: argument.array}
			} else if argument.isString {
				typed[i] = compile.ExecutionArgument{Kind: compile.ExecutionArgumentString, String: argument.text}
			} else if argument.isDouble {
				typed[i] = compile.ExecutionArgument{Kind: compile.ExecutionArgumentDouble, Double: argument.double}
			} else {
				typed[i] = compile.ExecutionArgument{Kind: compile.ExecutionArgumentLong, Long: argument.integer}
			}
		}
		result, err = compile.ExecuteFunction(ctx, input, entry, typed, runInstructionBudget, compile.ExecutionCheckRuntime)
	}
	if err != nil {
		kind, status, message := classifyExecutionFailure(err)
		if executionErr, ok := errors.AsType[*compile.ExecutionError](err); ok && executionErr.Span.HasLocation() {
			start, end := executionErr.Span.Bounds()
			message = fmt.Sprintf("%s (%s bytes [%d,%d))", message, path, start, end)
		}
		return runFailure(errOut, kind, message, status)
	}
	if result.Value.Type == "String" {
		encoded, marshalErr := json.Marshal(result.Value.String)
		if marshalErr != nil {
			return runFailure(errOut, "internal_failure", marshalErr.Error(), 7)
		}
		if _, err := fmt.Fprintf(out, "%s\n", encoded); err != nil {
			fmt.Fprintf(errOut, "output-error: %v\n", err)
			return 7
		}
		return 0
	}
	if result.Value.Type == "Double" {
		if _, err := fmt.Fprintf(out, "%s\n", strconv.FormatFloat(result.Value.Double, 'g', -1, 64)); err != nil {
			fmt.Fprintf(errOut, "output-error: %v\n", err)
			return 7
		}
		return 0
	}
	if result.Value.Type == "Boolean" {
		if _, err := fmt.Fprintf(out, "%t\n", result.Value.Boolean); err != nil {
			fmt.Fprintf(errOut, "output-error: %v\n", err)
			return 7
		}
		return 0
	}
	if _, err := fmt.Fprintf(out, "%d\n", result.Value.Long); err != nil {
		fmt.Fprintf(errOut, "output-error: %v\n", err)
		return 7
	}
	return 0
}

func classifyExecutionFailure(err error) (kind string, status int, message string) {
	executionErr, ok := errors.AsType[*compile.ExecutionError](err)
	if !ok {
		return "internal_failure", 7, err.Error()
	}
	switch executionErr.Class() {
	case vm.ErrorClassInvalidInput:
		return "invalid", 1, executionErr.Err.Error()
	case vm.ErrorClassUnsupported:
		return "unsupported", 3, executionErr.Err.Error()
	case vm.ErrorClassGuestRuntime:
		if executionErr.Code == compile.ExecutionOverflow {
			return "overflow", 4, executionErr.Err.Error()
		}
		return "runtime_error", 8, executionErr.Err.Error()
	case vm.ErrorClassCancellation:
		return "cancelled", 5, executionErr.Err.Error()
	case vm.ErrorClassResourceLimit:
		if executionErr.Code == compile.ExecutionCallDepthLimit {
			return "call_depth_limit", 6, executionErr.Err.Error()
		}
		return "budget_exceeded", 6, executionErr.Err.Error()
	default:
		return "internal_failure", 7, executionErr.Error()
	}
}

type runArgument struct {
	integer  int32
	text     string
	isString bool
	double   float64
	isDouble bool
	array    *compile.ExecutionVariantArray
}

func parseRunArguments(args []string) (path, entry string, argument int32, err error) {
	path, entry, raw, err := parseRunArgumentsJSON(args)
	if err != nil {
		return "", "", 0, err
	}
	value, err := parseJSONRunArgument(raw)
	if err != nil || value.isString || value.isDouble || value.array != nil {
		return "", "", 0, errors.New("--args requires one JSON Long argument")
	}
	return path, entry, value.integer, nil
}

func parseRunArgumentsJSON(args []string) (path, entry, jsonArgument string, err error) {
	jsonArgument = ""
	seen := make(map[string]bool, 2)
	positionals := make([]string, 0, 1)
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positionals = append(positionals, args[i+1:]...)
			break
		}
		if strings.HasPrefix(arg, "-") {
			name, value, hasValue := strings.Cut(strings.TrimPrefix(arg, "--"), "=")
			if strings.HasPrefix(arg, "--") {
				if name != "entry" && name != "args" {
					return "", "", "", fmt.Errorf("unknown flag %q", arg)
				}
				if seen[name] {
					return "", "", "", fmt.Errorf("%s may be specified only once", name)
				}
				seen[name] = true
				if !hasValue {
					i++
					if i >= len(args) {
						return "", "", "", fmt.Errorf("%s requires a value", name)
					}
					value = args[i]
				}
				if name == "entry" {
					entry = value
				} else {
					jsonArgument = value
				}
				continue
			}
			return "", "", "", fmt.Errorf("unknown flag %q", arg)
		}
		positionals = append(positionals, arg)
	}
	if len(positionals) != 1 {
		return "", "", "", errors.New("exactly one module path is required")
	}
	if !seen["entry"] || entry == "" {
		return "", "", "", errors.New("--entry requires a non-empty function name")
	}
	if !seen["args"] || jsonArgument == "" {
		return "", "", "", errors.New("--args requires a JSON argument array")
	}
	return positionals[0], entry, jsonArgument, nil
}

func parseJSONRunArgument(text string) (runArgument, error) {
	arguments, err := parseJSONRunArguments(text)
	if err != nil {
		return runArgument{}, err
	}
	if len(arguments) != 1 {
		return runArgument{}, errors.New("expected exactly one JSON argument and no trailing data")
	}
	return arguments[0], nil
}

func parseJSONRunArguments(text string) ([]runArgument, error) {
	if candidate, depth := variantArrayWire(text); candidate {
		return parseVariantArrayArguments(text, depth)
	}
	decoder := json.NewDecoder(strings.NewReader(text))
	var values []json.RawMessage
	if err := decoder.Decode(&values); err != nil {
		return nil, errors.New("expected a JSON array with up to three supported arguments")
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF || values == nil || len(values) > 3 {
		return nil, errors.New("expected a JSON array with zero to three arguments and no trailing data")
	}
	arguments := make([]runArgument, len(values))
	for i, raw := range values {
		if len(values) < 3 && len(raw) > 0 && raw[0] == '"' {
			var value string
			if err := json.Unmarshal(raw, &value); err != nil {
				return nil, errors.New("argument must be a valid JSON String")
			}
			arguments[i] = runArgument{text: value, isString: true}
			continue
		}
		if len(values) == 2 && raw[0] == '{' {
			value, err := parseTaggedDouble(raw)
			if err != nil {
				return nil, fmt.Errorf("argument %d: %w", i+1, err)
			}
			arguments[i] = runArgument{double: value, isDouble: true}
			continue
		}
		value, err := strconv.ParseInt(string(raw), 10, 32)
		if err != nil {
			if len(values) == 3 {
				return nil, fmt.Errorf("argument %d must be a signed 32-bit integer (VBA Long)", i+1)
			}
			return nil, errors.New("argument must be a signed 32-bit integer (VBA Long)")
		}
		arguments[i] = runArgument{integer: int32(value)}
	}
	if len(arguments) == 2 && arguments[0].isDouble != arguments[1].isDouble {
		return nil, errors.New("explicit Double arguments require a pair of Double objects")
	}
	return arguments, nil
}

// raw is a single JSON object already validated by the array decoder. Tokens
// preserve repeated keys, and UseNumber keeps null and strings distinct.
func parseTaggedDouble(raw json.RawMessage) (float64, error) {
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	_, _ = decoder.Token() // Opening object delimiter.
	return readTaggedDouble(decoder)
}

// The caller has consumed the opening object delimiter.
func readTaggedDouble(decoder *json.Decoder) (float64, error) {
	var seenType, seenValue bool
	var result float64
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return 0, err
		}
		value, err := decoder.Token()
		if err != nil {
			return 0, err
		}
		switch key {
		case "type":
			if seenType || value != "Double" {
				return 0, errors.New("expected exactly one case-sensitive Double type tag")
			}
			seenType = true
		case "value":
			if seenValue {
				return 0, errors.New("expected exactly one finite JSON number for Double value")
			}
			result, err = finiteJSONDouble(value)
			if err != nil {
				return 0, err
			}
			seenValue = true
		default:
			return 0, fmt.Errorf("unknown Double argument key %q", key)
		}
	}
	if close, err := decoder.Token(); err != nil || close != json.Delim('}') || !seenType || !seenValue {
		return 0, errors.New("Double arguments require type and value keys")
	}
	return result, nil
}

func finiteJSONDouble(value json.Token) (float64, error) {
	number, ok := value.(json.Number)
	if !ok {
		return 0, errors.New("expected exactly one finite JSON number for Double value")
	}
	result, err := number.Float64()
	mantissa, _, _ := strings.Cut(strings.ToLower(number.String()), "e")
	if err != nil || math.IsInf(result, 0) || math.IsNaN(result) || result == 0 && strings.ContainsAny(mantissa, "123456789") {
		return 0, errors.New("Double value is outside the finite binary64 range")
	}
	return result, nil
}

func parseJSONLong(text string) (int32, error) {
	decoder := json.NewDecoder(strings.NewReader(text))
	var values []json.RawMessage
	if err := decoder.Decode(&values); err != nil {
		return 0, errors.New("expected a JSON array with one integer")
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		return 0, errors.New("trailing JSON or data is not allowed")
	}
	if len(values) != 1 {
		return 0, errors.New("expected exactly one integer")
	}
	value, err := strconv.ParseInt(string(values[0]), 10, 32)
	if err != nil {
		return 0, errors.New("argument must be a signed 32-bit integer (VBA Long)")
	}
	return int32(value), nil
}

func runFailure(errOut io.Writer, kind, message string, status int) int {
	fmt.Fprintf(errOut, "run.%s: %s\n", kind, message)
	return status
}

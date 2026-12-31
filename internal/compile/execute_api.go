package compile

import (
	"context"
	"errors"
	"math"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/vm"
)

// ExecutionArgumentKind identifies one of the runtime argument types currently
// supported by the limited Function execution API.
type ExecutionArgumentKind uint8

const (
	ExecutionArgumentLong ExecutionArgumentKind = iota + 1
	ExecutionArgumentString
	ExecutionArgumentDouble
	ExecutionArgumentVariantArray
)

// ExecutionArgument carries a Long, String, finite Double, or Variant array.
// Fields for other kinds are ignored. The API performs no VBA coercion.
type ExecutionArgument struct {
	Kind         ExecutionArgumentKind
	Long         int32
	String       string
	Double       float64
	VariantArray *ExecutionVariantArray
}

// ExecutionVariantArray describes an allocated rank-one array of Variants.
// The caller may change it after ExecuteFunction returns.
type ExecutionVariantArray struct {
	Lower  int32
	Values []ExecutionVariantElement
}

// ExecutionVariantElement carries a Long, String or finite Double. Only the
// field selected by Kind is used.
type ExecutionVariantElement struct {
	Kind   ExecutionArgumentKind
	Long   int32
	String string
	Double float64
}

// ExecutionCheckMode selects the established source-checking profile.
type ExecutionCheckMode uint8

const (
	// ExecutionCheckBasic uses Check, as the legacy String-only entry does.
	ExecutionCheckBasic ExecutionCheckMode = iota + 1
	// ExecutionCheckRuntime uses checkRuntime, as the legacy Long and
	// String/Long entries do.
	ExecutionCheckRuntime
)

// ExecuteFunction checks and executes one of the currently supported entry
// signatures: a parameterless Long or Boolean Function, Long, String, two Long
// arguments, or String followed by Long. ExecutionCheckRuntime also supports
// a declared String Function with two required explicit ByVal String parameters,
// an explicit Public Function with three required scalar ByVal Long parameters
// and a Long result, or two required scalar ByVal Double parameters and a
// Double result. A Variant array followed by a Long index is supported for
// an indexed VarType assignment returning Long or CDbl assignment returning Double.
// A single Variant array supports a Double subtotal over its elements.
// A Variant array followed by a finite Double supports a Double total.
// Arguments are in entry-parameter order and retain their
// explicit types; no coercion occurs. String conversion and its validation
// precede source checking, matching the legacy String entry points.
func ExecuteFunction(ctx context.Context, input Input, functionName string, arguments []ExecutionArgument, budget uint64, checkMode ExecutionCheckMode) (ExecutionResult, error) {
	if ctx == nil || budget == 0 || functionName == "" {
		return ExecutionResult{}, &ExecutionError{Code: ExecutionInvalidInput, Err: errors.New("context, function name, and positive budget are required")}
	}
	if checkMode != ExecutionCheckBasic && checkMode != ExecutionCheckRuntime {
		return ExecutionResult{}, &ExecutionError{Code: ExecutionInvalidInput, Err: errors.New("execution check mode is invalid")}
	}
	if len(arguments) == 3 && checkMode != ExecutionCheckRuntime {
		return ExecutionResult{}, &ExecutionError{Code: ExecutionInvalidInput, Err: errors.New("three Long arguments require runtime checking")}
	}
	var values []vm.Value
	var err error
	if len(arguments) != 0 && arguments[0].Kind == ExecutionArgumentVariantArray {
		if checkMode != ExecutionCheckRuntime || arguments[0].VariantArray == nil || len(arguments) > 2 {
			return ExecutionResult{}, &ExecutionError{Code: ExecutionInvalidInput, Err: errors.New("Variant array arguments require an allocated descriptor in runtime mode")}
		}
		var second vm.Value
		if len(arguments) == 2 {
			arg := arguments[1]
			switch arg.Kind {
			case ExecutionArgumentLong:
				second = vm.Value{Kind: vm.ValueKindLong, Number: int64(arg.Long)}
			case ExecutionArgumentDouble:
				if math.IsInf(arg.Double, 0) || math.IsNaN(arg.Double) {
					return ExecutionResult{}, &ExecutionError{Code: ExecutionInvalidInput, Err: errors.New("Double argument must be finite")}
				}
				second = vm.Value{Kind: vm.ValueKindDouble, Double: arg.Double}
			default:
				return ExecutionResult{}, &ExecutionError{Code: ExecutionInvalidInput, Err: errors.New("Variant array second argument must be a Long index or a Double rate")}
			}
		}
		descriptor := arguments[0].VariantArray
		var array vm.Value
		array, err = vm.NewVariantArray(ctx, budget, descriptor.Lower, len(descriptor.Values), func(i int) (vm.ValueKind, int32, float64, string) {
			element := &descriptor.Values[i]
			switch element.Kind {
			case ExecutionArgumentLong:
				return vm.ValueKindLong, element.Long, 0, ""
			case ExecutionArgumentDouble:
				return vm.ValueKindDouble, 0, element.Double, ""
			case ExecutionArgumentString:
				return vm.ValueKindString, 0, 0, element.String
			default:
				return 0, 0, 0, ""
			}
		})
		values = []vm.Value{array}
		if len(arguments) == 2 {
			values = append(values, second)
		}
	} else {
		values, err = executionArgumentValues(ctx, arguments, budget, checkMode == ExecutionCheckRuntime)
	}
	if err != nil {
		return ExecutionResult{}, err
	}
	if checkMode != ExecutionCheckRuntime && len(values) == 2 && values[0].Kind == vm.ValueKindDouble {
		return ExecutionResult{}, &ExecutionError{Code: ExecutionInvalidInput, Err: errors.New("two Double arguments require runtime checking")}
	}
	var checked Result
	if checkMode == ExecutionCheckRuntime {
		checked, err = checkRuntime(input)
	} else {
		checked, err = Check(input)
	}
	if err != nil {
		return ExecutionResult{}, &ExecutionError{Code: ExecutionInvalidInput, Err: err}
	}
	return executeBoundFunctionValues(ctx, checked.ir, functionName, values, budget)
}

// ExecuteNoArgumentEntry checks and executes one parameterless Public entry.
// A non-nil result is returned for a Function; a successful Sub returns nil,
// because a VBA Sub has no value.
func ExecuteNoArgumentEntry(ctx context.Context, input Input, entryName string, budget uint64) (*ExecutionResult, error) {
	if ctx == nil || budget == 0 || entryName == "" {
		return nil, &ExecutionError{Code: ExecutionInvalidInput, Err: errors.New("context, entry name, and positive budget are required")}
	}
	checked, err := checkRuntime(input)
	if err != nil {
		return nil, &ExecutionError{Code: ExecutionInvalidInput, Err: err}
	}
	return executeBoundNoArgumentEntry(ctx, checked.ir, entryName, budget)
}

// An unchecked call leaves a hole for its enclosing statement or expression.
// Refine only that selected site when the binder identified an entry-only call.
func incompleteExecutionCoverage(coverage boundCoverage) error {
	site := firstCoverageSpan(coverage)
	start, end := site.Bounds()
	for _, gap := range coverage.gaps {
		if gap.Code != entryOnlyCallCode || gap.Span.Source() != site.Source() {
			continue
		}
		from, to := gap.Span.Bounds()
		if start <= from && to <= end {
			return unsupported(gap.Message, gap.Span)
		}
	}
	return unsupported("source has incomplete bound facts", site)
}

func executeBoundNoArgumentEntry(ctx context.Context, m *boundModule, entryName string, budget uint64) (*ExecutionResult, error) {
	if m == nil {
		return nil, unsupported("source has incomplete or invalid bound facts", source.Span{})
	}
	if len(m.coverage.violations) != 0 {
		return nil, &ExecutionError{Code: ExecutionInvalidInput, Err: errors.New("source has proved compile violations")}
	}
	if !m.coverage.complete() {
		return nil, incompleteExecutionCoverage(m.coverage)
	}
	var entry *boundProcedure
	for i := range m.procedures {
		procedure := &m.procedures[i]
		if strings.EqualFold(m.symbols[procedure.id].name.Text, entryName) {
			if entry != nil {
				if m.symbols[entry.id].kind == syntax.Function {
					return nil, unsupported("ambiguous function name", procedure.span)
				}
				return nil, unsupported("ambiguous procedure name", procedure.span)
			}
			entry = procedure
		}
	}
	if entry == nil {
		return nil, unsupported("entry must be a Public Function", source.Span{})
	}
	symbol := m.symbols[entry.id]
	if symbol.kind == syntax.Function {
		result, err := executeBoundFunctionValues(ctx, m, entryName, nil, budget)
		if err != nil {
			return nil, err
		}
		return &result, nil
	}
	if symbol.private {
		return nil, unsupported("entry must be a Public Function or zero-argument Sub", symbol.name.Span)
	}
	switch symbol.kind {
	case syntax.Sub:
		if len(entry.parameters) != 0 {
			return nil, unsupported("entry Sub must have no parameters", entry.span)
		}
		programs, entryID, err := prepareCallableSubModule(m, entryName)
		if err != nil {
			return nil, err
		}
		if err := vm.ExecuteSub(ctx, programs, entryID, budget, 128); err != nil {
			return nil, err
		}
		return nil, nil
	default:
		return nil, unsupported("entry must be a Public Function or zero-argument Sub", symbol.name.Span)
	}
}

func executionArgumentValues(ctx context.Context, arguments []ExecutionArgument, budget uint64, runtime bool) ([]vm.Value, error) {
	stringPair := runtime && len(arguments) == 2 && arguments[0].Kind == ExecutionArgumentString && arguments[1].Kind == ExecutionArgumentString
	valid := stringPair || len(arguments) == 0 ||
		len(arguments) == 1 && (arguments[0].Kind == ExecutionArgumentLong || arguments[0].Kind == ExecutionArgumentString) ||
		len(arguments) == 2 && (arguments[0].Kind == ExecutionArgumentLong && arguments[1].Kind == ExecutionArgumentLong ||
			arguments[0].Kind == ExecutionArgumentString && arguments[1].Kind == ExecutionArgumentLong ||
			arguments[0].Kind == ExecutionArgumentDouble && arguments[1].Kind == ExecutionArgumentDouble) ||
		len(arguments) == 3 && arguments[0].Kind == ExecutionArgumentLong && arguments[1].Kind == ExecutionArgumentLong && arguments[2].Kind == ExecutionArgumentLong
	if !valid {
		return nil, &ExecutionError{Code: ExecutionInvalidInput, Err: errors.New("arguments must be empty, one Long, one String, two Long values, String followed by Long, three Long values, or two Double values")}
	}
	values := make([]vm.Value, len(arguments))
	for i, argument := range arguments {
		switch argument.Kind {
		case ExecutionArgumentLong:
			values[i] = vm.Value{Kind: vm.ValueKindLong, Number: int64(argument.Long)}
		case ExecutionArgumentString:
			value, err := stringArgumentValue(ctx, argument.String, budget)
			if err != nil {
				return nil, err
			}
			values[i] = value
			budget -= uint64(len(value.String)) // Reserve input units; the VM charges each copy.
		case ExecutionArgumentDouble:
			if math.IsNaN(argument.Double) || math.IsInf(argument.Double, 0) {
				return nil, &ExecutionError{Code: ExecutionInvalidInput, Err: errors.New("Double argument must be finite")}
			}
			values[i] = vm.Value{Kind: vm.ValueKindDouble, Double: argument.Double}
		default:
			return nil, &ExecutionError{Code: ExecutionInvalidInput, Err: errors.New("argument type is invalid")}
		}
	}
	return values, nil
}

func ExecuteLongFunction(ctx context.Context, input Input, functionName string, argument int32, budget uint64) (ExecutionResult, error) {
	return ExecuteFunction(ctx, input, functionName, []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: argument}}, budget, ExecutionCheckRuntime)
}

func ExecuteStringLongFunction(ctx context.Context, input Input, functionName, argument string, budget uint64) (ExecutionResult, error) {
	return ExecuteFunction(ctx, input, functionName, []ExecutionArgument{{Kind: ExecutionArgumentString, String: argument}}, budget, ExecutionCheckBasic)
}

// ExecuteStringRuntimeFunction runs a String-entry Function through the runtime
// Variant profile and returns its tagged execution result.
func ExecuteStringRuntimeFunction(ctx context.Context, input Input, functionName, argument string, budget uint64) (ExecutionResult, error) {
	return ExecuteFunction(ctx, input, functionName, []ExecutionArgument{{Kind: ExecutionArgumentString, String: argument}}, budget, ExecutionCheckRuntime)
}

func ExecuteStringLongLongFunction(ctx context.Context, input Input, functionName, stringArgument string, longArgument int32, budget uint64) (ExecutionResult, error) {
	return ExecuteFunction(ctx, input, functionName, []ExecutionArgument{{Kind: ExecutionArgumentString, String: stringArgument}, {Kind: ExecutionArgumentLong, Long: longArgument}}, budget, ExecutionCheckRuntime)
}

func stringArgumentValue(ctx context.Context, argument string, budget uint64) (vm.Value, error) {
	if !utf8.ValidString(argument) {
		return vm.Value{}, &ExecutionError{Code: ExecutionInvalidInput, Err: errors.New("String argument must contain valid UTF-8")}
	}
	var units uint64
	for offset, character := range argument {
		if offset%256 == 0 {
			if err := ctx.Err(); err != nil {
				return vm.Value{}, &ExecutionError{Code: ExecutionCancelled, Err: err}
			}
		}
		units++
		if character > 0xffff {
			units++
		}
		if units > budget {
			return vm.Value{}, &ExecutionError{Code: ExecutionBudget, Err: errors.New("String argument exceeds the available execution budget")}
		}
	}
	if err := ctx.Err(); err != nil {
		return vm.Value{}, &ExecutionError{Code: ExecutionCancelled, Err: err}
	}
	encoded := make([]uint16, 0, int(units))
	for _, character := range argument {
		if character <= 0xffff {
			encoded = append(encoded, uint16(character))
			continue
		}
		high, low := utf16.EncodeRune(character)
		encoded = append(encoded, uint16(high), uint16(low))
	}
	return vm.Value{Kind: vm.ValueKindString, String: encoded}, nil
}

func LongFunctionExecutionSupport(result StaticProfileInspection) (lowering, runtime string) {
	if !result.Complete() || result.Result.ir == nil {
		return "not_assessed", "not_assessed"
	}
	for _, procedure := range result.Result.ir.procedures {
		symbol := result.Result.ir.symbols[procedure.id]
		if symbol.kind != syntax.Function || symbol.private {
			continue
		}
		if !strings.EqualFold(symbol.typ.Text, "Long") || len(procedure.parameters) != 1 || !strings.EqualFold(result.Result.ir.symbols[procedure.parameters[0]].typ.Text, "Long") {
			continue
		}
		if _, _, err := prepareCallableModule(result.Result.ir, symbol.name.Text); err == nil {
			return "supported", "supported"
		}
	}
	return "unsupported", "unsupported"
}

func executeBoundLongFunction(ctx context.Context, m *boundModule, functionName string, argument int32, budget uint64) (ExecutionResult, error) {
	return executeBoundFunction(ctx, m, functionName, vm.Value{Kind: vm.ValueKindLong, Number: int64(argument)}, budget)
}

func executeBoundFunction(ctx context.Context, m *boundModule, functionName string, argument vm.Value, budget uint64) (ExecutionResult, error) {
	if m == nil {
		return ExecutionResult{}, unsupported("source has incomplete or invalid bound facts", source.Span{})
	}
	if len(m.coverage.violations) != 0 {
		return ExecutionResult{}, &ExecutionError{Code: ExecutionInvalidInput, Err: errors.New("source has proved compile violations")}
	}
	if !m.coverage.complete() {
		return ExecutionResult{}, incompleteExecutionCoverage(m.coverage)
	}
	programs, entry, err := prepareCallableModule(m, functionName)
	if err != nil {
		return ExecutionResult{}, err
	}
	result, err := vm.ExecuteFunctionValue(ctx, programs, entry, argument, budget, 128)
	if err != nil {
		return ExecutionResult{}, err
	}
	return executionResult(ctx, m, functionName, result, budget)
}

func executeBoundFunctionValues(ctx context.Context, m *boundModule, functionName string, arguments []vm.Value, budget uint64) (ExecutionResult, error) {
	if m == nil {
		return ExecutionResult{}, unsupported("source has incomplete or invalid bound facts", source.Span{})
	}
	if len(m.coverage.violations) != 0 {
		return ExecutionResult{}, &ExecutionError{Code: ExecutionInvalidInput, Err: errors.New("source has proved compile violations")}
	}
	if !m.coverage.complete() {
		return ExecutionResult{}, incompleteExecutionCoverage(m.coverage)
	}
	programs, entry, err := prepareCallableModule(m, functionName)
	if err != nil {
		return ExecutionResult{}, err
	}
	var result vm.Result
	if len(arguments) == 1 {
		result, err = vm.ExecuteFunctionValue(ctx, programs, entry, arguments[0], budget, 128)
	} else {
		result, err = vm.ExecuteFunctionValues(ctx, programs, entry, arguments, budget, 128)
	}
	if err != nil {
		return ExecutionResult{}, err
	}
	return executionResult(ctx, m, functionName, result, budget)
}

func executionResult(ctx context.Context, m *boundModule, functionName string, result vm.Result, budget uint64) (ExecutionResult, error) {
	value := ExecutionValue{Type: result.Value.Kind.Name()}
	switch result.Value.Kind {
	case vm.ValueKindLong:
		value.Long = int32(result.Value.Number)
	case vm.ValueKindBoolean:
		value.Boolean = result.Value.Boolean
	case vm.ValueKindDouble:
		value.Double = result.Value.Double
	case vm.ValueKindString:
		span := result.ResultSpan
		if !span.HasLocation() {
			span = functionResultFallbackSpan(m, functionName)
		}
		converted, conversionCost, conversionErr := encodeUTF16Result(ctx, result.Value.String, result.Used, budget, span)
		if conversionErr != nil {
			return ExecutionResult{}, conversionErr
		}
		value.String = converted
		return ExecutionResult{Value: value, Instructions: result.Used + conversionCost}, nil
	default:
		return ExecutionResult{}, unsupported("Function result type is unsupported", source.Span{})
	}
	return ExecutionResult{Value: value, Instructions: result.Used}, nil
}

func functionResultFallbackSpan(m *boundModule, name string) source.Span {
	for _, procedure := range m.procedures {
		if strings.EqualFold(m.symbols[procedure.id].name.Text, name) {
			return procedure.span
		}
	}
	return source.Span{}
}

func encodeUTF16Result(ctx context.Context, units []uint16, used, budget uint64, span source.Span) (string, uint64, error) {
	var byteCount uint64
	for i := 0; i < len(units); i++ {
		if i%256 == 0 {
			if err := ctx.Err(); err != nil {
				return "", 0, &ExecutionError{Code: ExecutionCancelled, Err: err, Span: span}
			}
		}
		unit := units[i]
		var character rune
		if 0xd800 <= unit && unit <= 0xdbff {
			if i+1 >= len(units) || units[i+1] < 0xdc00 || units[i+1] > 0xdfff {
				return "", 0, unsupported("String result contains an unpaired UTF-16 surrogate and cannot be encoded as UTF-8", span)
			}
			character = utf16.DecodeRune(rune(unit), rune(units[i+1]))
			i++
		} else if 0xdc00 <= unit && unit <= 0xdfff {
			return "", 0, unsupported("String result contains an unpaired UTF-16 surrogate and cannot be encoded as UTF-8", span)
		} else {
			character = rune(unit)
		}
		runeBytes := uint64(utf8.RuneLen(character))
		if byteCount > ^uint64(0)-runeBytes {
			return "", 0, &ExecutionError{Code: ExecutionBudget, Err: errors.New("String result conversion size overflows execution budget"), Span: span}
		}
		byteCount += runeBytes
	}
	if err := ctx.Err(); err != nil {
		return "", 0, &ExecutionError{Code: ExecutionCancelled, Err: err, Span: span}
	}
	unitsCount := uint64(len(units))
	maxInt := uint64(int(^uint(0) >> 1))
	if unitsCount > ^uint64(0)/2 || byteCount > ^uint64(0)-2*unitsCount || byteCount > maxInt {
		return "", 0, &ExecutionError{Code: ExecutionBudget, Err: errors.New("String result conversion size overflows execution budget"), Span: span}
	}
	cost := 2*unitsCount + byteCount // UTF-16 decode work plus rune and UTF-8 output storage.
	if used > budget || cost > budget-used {
		return "", 0, &ExecutionError{Code: ExecutionBudget, Err: errors.New("String result conversion exceeds the available execution budget"), Span: span}
	}
	var output strings.Builder
	output.Grow(int(byteCount))
	for i := 0; i < len(units); i++ {
		if i%256 == 0 {
			if err := ctx.Err(); err != nil {
				return "", 0, &ExecutionError{Code: ExecutionCancelled, Err: err, Span: span}
			}
		}
		unit := units[i]
		var character rune
		if 0xd800 <= unit && unit <= 0xdbff {
			character = utf16.DecodeRune(rune(unit), rune(units[i+1]))
			i++
		} else {
			character = rune(unit)
		}
		output.WriteRune(character)
	}
	if err := ctx.Err(); err != nil {
		return "", 0, &ExecutionError{Code: ExecutionCancelled, Err: err, Span: span}
	}
	return output.String(), cost, nil
}

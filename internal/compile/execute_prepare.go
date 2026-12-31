package compile

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/vm"
)

func prepareCallableModule(m *boundModule, functionName string) (map[uint32]vm.Procedure, uint32, error) {
	return prepareCallableModuleForKind(m, functionName, syntax.Function)
}

func prepareCallableSubModule(m *boundModule, subName string) (map[uint32]vm.Procedure, uint32, error) {
	return prepareCallableModuleForKind(m, subName, syntax.Sub)
}

func prepareCallableModuleForKind(m *boundModule, entryName string, entryKind syntax.Kind) (map[uint32]vm.Procedure, uint32, error) {
	if m == nil || len(m.procedures) == 0 {
		return nil, 0, unsupported("module has no checked procedures", source.Span{})
	}
	ids := make(map[boundID]uint32, len(m.procedures))
	byID := make(map[boundID]*boundProcedure, len(m.procedures))
	var entry *boundProcedure
	for i := range m.procedures {
		procedure := &m.procedures[i]
		ids[procedure.id] = uint32(i + 1)
		byID[procedure.id] = procedure
		if strings.EqualFold(m.symbols[procedure.id].name.Text, entryName) {
			if entry != nil {
				message := "ambiguous procedure name"
				if entryKind == syntax.Function {
					message = "ambiguous function name"
				}
				return nil, 0, unsupported(message, procedure.span)
			}
			entry = procedure
		}
	}
	if entry == nil || m.symbols[entry.id].kind != entryKind || m.symbols[entry.id].private {
		if entryKind == syntax.Function {
			return nil, 0, unsupported("entry must be a Public Function", source.Span{})
		}
		return nil, 0, unsupported("entry must be a Public zero-argument Sub", source.Span{})
	}
	if entryKind == syntax.Sub && len(entry.parameters) != 0 {
		return nil, 0, unsupported("entry Sub must have no parameters", entry.span)
	}
	if !m.coverage.complete() {
		return nil, 0, unsupported("source has incomplete bound facts", firstCoverageSpan(m.coverage))
	}
	seen := make(map[boundID]bool)
	// Subtotal validation proves a single closed procedure. Keep that
	// validation local to this prepare call through both lowering passes.
	var verifiedSubtotal *boundProcedure
	var edges map[boundID][]boundID
	for i := range m.procedures {
		if len(m.procedures[i].mixedNamed) != 0 {
			edges = make(map[boundID][]boundID)
			break
		}
	}
	var visit func(*boundProcedure) error
	visit = func(procedure *boundProcedure) error {
		// Match the source tree before validators recurse through Bound operands.
		if _, err := m.validateDoubleEntry(procedure, procedure.id != entry.id); err != nil {
			return err
		}
		if procedure != verifiedSubtotal {
			if _, err := m.validateVariantArrayEntry(procedure, procedure.id != entry.id); err != nil {
				return err
			}
			if m.hasVariantSubtotalSource() {
				verifiedSubtotal = procedure
			}
		}
		if err := m.validateDeclaredStringOperations(procedure); err != nil {
			return err
		}
		if err := m.validateMixedNamed(procedure); err != nil {
			return err
		}
		if err := m.validateTrimActualPreparation(procedure); err != nil {
			return err
		}
		if err := m.validateSelectorCalls(procedure); err != nil {
			return err
		}
		if m.symbols[procedure.id].kind == syntax.Function {
			if err := m.validateStringResultPreparation(procedure); err != nil {
				return err
			}
		} else if err := m.validateStringLocalPreparation(procedure); err != nil {
			return err
		}
		if err := m.validateLongLocals(procedure); err != nil {
			return err
		}
		if seen[procedure.id] {
			return nil
		}
		seen[procedure.id] = true // Mark before traversing to close recursive and mutually recursive graphs.
		if m.symbols[procedure.id].kind == syntax.Sub {
			var err error
			if procedure.id == entry.id && entryKind == syntax.Sub {
				_, _, _, err = prepareNoArgumentSubWithTargets(m, procedure.id, ids)
			} else {
				_, _, _, err = prepareLongSubWithTargets(m, procedure.id, ids)
			}
			if err != nil {
				return err
			}
		} else if _, _, _, err := prepareFunctionWithVerifiedSubtotal(m, m.symbols[procedure.id].name.Text, ids, procedure.id != entry.id, verifiedSubtotal); err != nil {
			return err
		}
		for i, operation := range procedure.operations {
			// Check call edges even when the target has already been visited as an entry.
			for _, call := range operationCalls(operation) {
				if call == nil || call.fact == nil {
					return unsupported("reachable call target is unavailable", operation.span)
				}
				if markedMixedEdge(call) && (operation.assignment == nil || operation.assignment.value.call != call ||
					!procedure.hasMixedProof(i)) {
					return unsupported("named mixed call outside its original assignment", call.fact.Span)
				}
				target := byID[call.target]
				if target == nil {
					return unsupported("reachable call target is outside the checked module", call.fact.Span)
				}
				targetSymbol := m.symbols[target.id]
				if m.hasFormalSelector(target.id) {
					return unsupported(selectorCallMessage, call.fact.Span)
				}
				if targetSymbol.kind == syntax.Sub {
					if !call.fact.byrefStaticComplete || call.result != (boundID{}) {
						return unsupported("reachable Sub call lacks complete direct ByRef bindings", call.fact.Span)
					}
				} else if !call.fact.ArgumentsChecked || call.result == (boundID{}) {
					return unsupported("reachable call lacks a checked Function target and arguments", operation.span)
				} else if len(target.parameters) == 0 && (!targetSymbol.private || !strings.EqualFold(m.symbols[target.result].typ.Text, "Long")) {
					return unsupported("zero-argument Function calls require a Private Long Function", call.fact.Span)
				} else if len(target.parameters) == 3 && !targetSymbol.private {
					return unsupported("three-argument Function calls require a Private Long Function", call.fact.Span)
				} else if !targetSymbol.private && stringLongParameters(m, target) {
					return unsupported("Public String/Long Functions are entry-only", call.fact.Span)
				}
				if edges != nil {
					edges[procedure.id] = append(edges[procedure.id], target.id)
				}
				if err := visit(target); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := visit(entry); err != nil {
		return nil, 0, err
	}
	for _, proc := range m.procedures {
		if seen[proc.id] {
			for _, proof := range proc.mixedNamed {
				if mixedCycle(proof.origin.helper.id, proc.id, edges) {
					return nil, 0, unsupported("recursive named mixed call", proof.origin.value.Span)
				}
			}
		}
	}
	programs := make(map[uint32]vm.Procedure, len(seen))
	for id := range seen {
		var code []vm.Instruction
		var procedure *boundProcedure
		var locations map[boundID]vm.Location
		var err error
		if m.symbols[id].kind == syntax.Sub {
			if id == entry.id && entryKind == syntax.Sub {
				code, procedure, locations, err = prepareNoArgumentSubWithTargets(m, id, ids)
			} else {
				code, procedure, locations, err = prepareLongSubWithTargets(m, id, ids)
			}
		} else {
			code, procedure, locations, err = prepareFunctionWithVerifiedSubtotal(m, m.symbols[id].name.Text, ids, id != entry.id, verifiedSubtotal)
		}
		if err != nil {
			return nil, 0, err
		}
		slots := make(vm.Storage, len(locations))
		for declaration, location := range locations {
			if m.symbols[declaration].dynamicArray {
				continue // Dynamic arrays have descriptor storage, never a scalar String cell.
			}
			typ := executionTypeName(m.symbols[declaration].typ.Text)
			kind, ok := vm.KindForName(typ)
			if typ == "Variant" && declaration.role == boundParameterRole {
				kind, ok = vm.ValueKindArray, true
			} else if typ == "Variant" {
				kind, ok = vm.ValueKindEmpty, true
			}
			if !ok {
				return nil, 0, unsupported("local storage type is unknown", procedure.span)
			}
			slots[location] = vm.Value{Kind: kind}
		}
		parameters := make([]vm.Location, len(procedure.parameters))
		for i, parameter := range procedure.parameters {
			location, ok := locations[parameter]
			if !ok {
				return nil, 0, unsupported("parameter references unavailable storage", m.symbols[parameter].name.Span)
			}
			parameters[i] = location
		}
		byRef := make([]bool, len(procedure.parameters))
		for i, parameter := range procedure.parameters {
			byRef[i] = m.symbols[parameter].passingMode == syntax.ByRef
		}
		arrays := make(map[vm.Location]vm.ArraySpec)
		dynamicArrays := make(map[vm.Location]source.Span)
		for declaration, symbol := range m.symbols {
			if symbol.owner != procedure.id {
				continue
			}
			location, ok := locations[declaration]
			if !ok {
				continue
			}
			if symbol.dynamicArray {
				dynamicArrays[location] = symbol.name.Span
				continue
			}
			if len(symbol.arrayDimensions) == 0 {
				continue
			}
			lo, hi, valid := arrayBounds(syntax.Item{Type: symbol.typ, ArrayDimensions: symbol.arrayDimensions})
			if !valid {
				return nil, 0, unsupported("array bounds are unavailable", symbol.name.Span)
			}
			arrays[location] = vm.ArraySpec{Lower: lo, Upper: hi, Span: symbol.name.Span}
		}
		var resultLocation vm.Location
		if procedure.result != (boundID{}) {
			var ok bool
			resultLocation, ok = locations[procedure.result]
			if !ok {
				return nil, 0, unsupported("Function result references unavailable storage", m.symbols[procedure.result].name.Span)
			}
		}
		programs[ids[id]] = vm.Procedure{Code: code, Slots: slots, Parameters: parameters, Result: resultLocation, IsSub: m.symbols[id].kind == syntax.Sub, ByRef: byRef, Arrays: arrays, DynamicArrays: dynamicArrays}
	}
	return programs, ids[entry.id], nil
}

func executionTypeName(name string) string {
	switch strings.ToLower(name) {
	case "boolean":
		return "Boolean"
	case "long":
		return "Long"
	case "double":
		return "Double"
	case "string":
		return "String"
	case "variant":
		return "Variant"
	default:
		return name
	}
}

func firstCoverageSpan(coverage boundCoverage) source.Span {
	if len(coverage.holes) != 0 {
		return coverage.holes[0]
	}
	if len(coverage.gaps) != 0 {
		return coverage.gaps[0].Span
	}
	if len(coverage.violations) != 0 {
		return coverage.violations[0].Span
	}
	return source.Span{}
}

func prepareLongFunction(m *boundModule, functionName string) ([]vm.Instruction, *boundProcedure, map[boundID]vm.Location, error) {
	ids := make(map[boundID]uint32, len(m.procedures))
	for i, procedure := range m.procedures {
		ids[procedure.id] = uint32(i + 1)
	}
	return prepareLongFunctionWithTargets(m, functionName, ids, false)
}

func prepareLongFunctionWithTargets(m *boundModule, functionName string, callTargets map[boundID]uint32, isCallee bool) ([]vm.Instruction, *boundProcedure, map[boundID]vm.Location, error) {
	return prepareFunctionWithTargets(m, functionName, callTargets, isCallee)
}

func stringLongParameters(m *boundModule, proc *boundProcedure) bool {
	return len(proc.parameters) == 2 && strings.EqualFold(m.symbols[proc.parameters[0]].typ.Text, "String") &&
		strings.EqualFold(m.symbols[proc.parameters[1]].typ.Text, "Long")
}

func prepareFunctionWithTargets(m *boundModule, functionName string, callTargets map[boundID]uint32, isCallee bool) ([]vm.Instruction, *boundProcedure, map[boundID]vm.Location, error) {
	return prepareFunctionWithVerifiedSubtotal(m, functionName, callTargets, isCallee, nil)
}

func prepareFunctionWithVerifiedSubtotal(m *boundModule, functionName string, callTargets map[boundID]uint32, isCallee bool, verifiedSubtotal *boundProcedure) ([]vm.Instruction, *boundProcedure, map[boundID]vm.Location, error) {
	var proc *boundProcedure
	for i := range m.procedures {
		candidate := &m.procedures[i]
		if strings.EqualFold(m.symbols[candidate.id].name.Text, functionName) {
			if proc != nil {
				return nil, nil, nil, unsupported("ambiguous function name", candidate.span)
			}
			proc = candidate
		}
	}
	if proc == nil {
		return nil, nil, nil, unsupported("Function has no checked result", source.Span{})
	}
	doubleEntry, doubleReads, err := m.validateDoubleEntryWithReads(proc, isCallee)
	if err != nil {
		return nil, nil, nil, err
	}
	variantEntry := proc == verifiedSubtotal && !isCallee
	if !variantEntry {
		variantEntry, err = m.validateVariantArrayEntry(proc, isCallee)
		if err != nil {
			return nil, nil, nil, err
		}
	}
	if err := m.validateDeclaredStringOperations(proc); err != nil {
		return nil, nil, nil, err
	}
	if err := m.validateTrimActualPreparation(proc); err != nil {
		return nil, nil, nil, err
	}
	if err := m.validatePublicStringCopyPreparation(proc, false, nil); err != nil {
		return nil, nil, nil, err
	}
	// Formal-origin Case identity has its own original site. Validate it
	// before generic signature checks can report an unrelated local atom.
	if err := m.validateFormalSelectorPreparation(proc); err != nil {
		return nil, nil, nil, err
	}
	if proc.result == (boundID{}) {
		return nil, nil, nil, unsupported("Function has no checked result", source.Span{})
	}
	if isCallee && m.hasFormalSelector(proc.id) {
		return nil, nil, nil, unsupported(selectorCallMessage, proc.span)
	}
	procedureSymbol := m.symbols[proc.id]
	if procedureSymbol.kind != syntax.Function || procedureSymbol.private && !isCallee {
		return nil, nil, nil, unsupported("entry is not a Public Function", procedureSymbol.name.Span)
	}
	if len(proc.parameters) > 3 {
		return nil, nil, nil, unsupported("Functions support at most three parameters", proc.span)
	}
	if len(proc.parameters) == 3 {
		if isCallee && !procedureSymbol.private {
			return nil, nil, nil, unsupported("three-argument Function calls require a Private Long Function", proc.span)
		}
		if !strings.EqualFold(m.symbols[proc.result].typ.Text, "Long") {
			return nil, nil, nil, unsupported("three-parameter Functions require a Long result", m.symbols[proc.result].typ.Span)
		}
		// The common formal check below permits only required scalar ByVal
		// Long parameters at this arity for both entries and Private callees.
	}
	mixedSubtotal := variantEntry && len(proc.parameters) == 2 && strings.EqualFold(m.symbols[proc.parameters[1]].typ.Text, "Double")
	stringPairEntry := !isCallee && m.original.checks.declaredString.isStringPair(proc.id)
	stringLongEntry := !isCallee && stringLongParameters(m, proc)
	result := m.symbols[proc.result]
	privateStringLongCall := isCallee && procedureSymbol.private && stringLongParameters(m, proc) &&
		strings.EqualFold(result.typ.Text, "Long") && !result.dynamicArray && len(result.arrayDimensions) == 0 && result.arrayBounds.Text == ""
	longLongEntry := !isCallee && len(proc.parameters) == 2 && strings.EqualFold(m.symbols[proc.parameters[0]].typ.Text, "Long") && strings.EqualFold(m.symbols[proc.parameters[1]].typ.Text, "Long")
	stringParameter := len(proc.parameters) == 1 && strings.EqualFold(m.symbols[proc.parameters[0]].typ.Text, "String")
	privateBooleanLongCall := false
	if isCallee && procedureSymbol.private && procedureSymbol.kind == syntax.Function && len(proc.parameters) == 1 && strings.EqualFold(m.symbols[proc.result].typ.Text, "Boolean") {
		formal := m.symbols[proc.parameters[0]]
		privateBooleanLongCall = strings.EqualFold(formal.typ.Text, "Long") && formal.passingMode == syntax.ByVal && formal.optional.Text == "" && formal.paramArray.Text == "" && formal.arrayBounds.Text == ""
	}
	privateBooleanStringCall := isCallee && procedureSymbol.private && procedureSymbol.kind == syntax.Function && len(proc.parameters) == 1 && strings.EqualFold(m.symbols[proc.result].typ.Text, "Boolean") && strings.EqualFold(m.symbols[proc.parameters[0]].typ.Text, "String") && m.symbols[proc.parameters[0]].passingMode == syntax.ByVal && m.symbols[proc.parameters[0]].optional.Text == "" && m.symbols[proc.parameters[0]].paramArray.Text == "" && m.symbols[proc.parameters[0]].arrayBounds.Text == ""
	privateStringCall := isCallee && procedureSymbol.private && procedureSymbol.kind == syntax.Function && stringParameter && strings.EqualFold(m.symbols[proc.result].typ.Text, "String")
	if isCallee && stringParameter && !strings.EqualFold(m.symbols[proc.result].typ.Text, "Long") && !privateBooleanStringCall && !privateStringCall {
		return nil, nil, nil, unsupported("called String-parameter Functions require Long or a supported Private result", m.symbols[proc.result].typ.Span)
	}
	if !isCallee && len(proc.parameters) == 2 && !stringPairEntry && !stringLongEntry && !longLongEntry && !doubleEntry && !variantEntry {
		return nil, nil, nil, unsupported("two-argument entries require ByVal String followed by ByVal Long or two ByVal Long parameters", proc.span)
	}
	if stringLongEntry && !strings.EqualFold(m.symbols[proc.result].typ.Text, "Long") {
		return nil, nil, nil, unsupported("String/Long entries require a Long result", m.symbols[proc.result].typ.Span)
	}
	if !isCallee && !stringPairEntry && strings.EqualFold(m.symbols[proc.result].typ.Text, "String") && (len(proc.parameters) != 1 || !strings.EqualFold(m.symbols[proc.parameters[0]].typ.Text, "String")) {
		return nil, nil, nil, unsupported("String result entries require one required ByVal String parameter", proc.span)
	}
	storageIDs := slices.Clone(proc.parameters)
	storageIDs = append(storageIDs, proc.result)
	for _, id := range storageIDs {
		symbolType := m.symbols[id].typ.Text
		isResult := id == proc.result
		allowedString := !isCallee && (isResult && strings.EqualFold(symbolType, "String") || !isResult && strings.EqualFold(symbolType, "String") && (len(proc.parameters) == 1 || stringPairEntry || stringLongEntry && id == proc.parameters[0])) || isCallee && !isResult && stringParameter && id == proc.parameters[0] && strings.EqualFold(symbolType, "String")
		allowedString = allowedString || privateStringCall && isResult && strings.EqualFold(symbolType, "String")
		allowedString = allowedString || privateStringLongCall && !isResult && id == proc.parameters[0]
		allowedDouble := doubleEntry || mixedSubtotal && id == proc.parameters[1] || !isCallee && isResult && strings.EqualFold(symbolType, "Double") &&
			(variantEntry || len(proc.parameters) == 1 && strings.EqualFold(m.symbols[proc.parameters[0]].typ.Text, "String"))
		allowedBooleanResult := isResult && strings.EqualFold(symbolType, "Boolean") && (!isCallee && len(proc.parameters) == 0 || privateBooleanLongCall || privateBooleanStringCall)
		allowedDoubleLocal := id.role == boundLocalRole && strings.EqualFold(symbolType, "Double")
		allowedVariantLocal := id.role == boundLocalRole && strings.EqualFold(symbolType, "Variant")
		allowedVariantFormal := variantEntry && id == proc.parameters[0]
		if !strings.EqualFold(symbolType, "Long") && !allowedString && !allowedDouble && !allowedBooleanResult && !allowedDoubleLocal && !allowedVariantLocal && !allowedVariantFormal {
			return nil, nil, nil, unsupported("Function result type is outside the selected entry or private helper signature", m.symbols[id].typ.Span)
		}
	}
	for index, id := range proc.parameters {
		formal := m.symbols[id]
		validType := strings.EqualFold(formal.typ.Text, "Long") || !isCallee && strings.EqualFold(formal.typ.Text, "String") && (len(proc.parameters) == 1 || stringPairEntry || stringLongEntry && id == proc.parameters[0]) || isCallee && stringParameter && id == proc.parameters[0] && strings.EqualFold(formal.typ.Text, "String")
		validType = validType || doubleEntry || mixedSubtotal && index == 1 || (privateStringLongCall || variantEntry) && index == 0
		validOptional := isCallee && !privateStringLongCall && len(proc.parameters) == 2 && index == 1 && supportedOptionalLongDefault(formal)
		if privateStringLongCall && (!strings.EqualFold(formal.passing.Text, "ByVal") || !formal.passing.Span.HasLocation() ||
			formal.defaultValue.Text != "" || formal.dynamicArray || len(formal.arrayDimensions) != 0) {
			return nil, nil, nil, unsupported("Private String/Long helpers require explicit scalar ByVal parameters", formal.name.Span)
		}
		if formal.passingMode != syntax.ByVal || formal.optional.Text != "" && !validOptional || formal.paramArray.Text != "" || formal.arrayBounds.Text != "" || !validType {
			return nil, nil, nil, unsupported("Function requires a required ByVal Long parameter or one String entry parameter", formal.name.Span)
		}
	}
	var stringReads map[source.Span]*boundAssignment
	if strings.EqualFold(m.symbols[proc.id].typ.Text, "String") {
		stringReads = make(map[source.Span]*boundAssignment)
	}
	if err := m.validateStringResultReads(proc, stringReads); err != nil {
		return nil, nil, nil, err
	}
	locations, err := procedureLocationsWithReads(m, proc, stringReads, doubleReads)
	if err != nil {
		return nil, nil, nil, err
	}
	if stringPairEntry {
		for i, formal := range proc.parameters {
			if location, ok := locations[formal]; !ok || location != vm.Location(i+1) {
				return nil, nil, nil, unsupported("declared String formal does not match its storage position", m.symbols[formal].name.Span)
			}
		}
	}
	program, err := lowerOperations(proc.operations, proc.id, source.Span{}, source.Span{}, locations, callTargets)
	if err != nil {
		return nil, nil, nil, err
	}
	return program, proc, locations, nil
}

func supportedOptionalLongDefault(parameter boundSymbol) bool {
	if !strings.EqualFold(parameter.typ.Text, "Long") || parameter.defaultValue.Text == "" {
		return false
	}
	value, ok := smallInteger(parameter.defaultValue.Text)
	return ok && value >= 0
}

func prepareLongSubWithTargets(m *boundModule, id boundID, callTargets map[boundID]uint32) ([]vm.Instruction, *boundProcedure, map[boundID]vm.Location, error) {
	var proc *boundProcedure
	for i := range m.procedures {
		if m.procedures[i].id == id {
			proc = &m.procedures[i]
			break
		}
	}
	if proc == nil || m.symbols[id].kind != syntax.Sub || len(proc.parameters) == 0 {
		return nil, nil, nil, unsupported("Sub requires one or more required ByRef Long parameters", source.Span{})
	}
	for _, parameter := range proc.parameters {
		symbol := m.symbols[parameter]
		if symbol.passingMode != syntax.ByRef || !strings.EqualFold(symbol.typ.Text, "Long") || symbol.optional.Text != "" || symbol.paramArray.Text != "" || symbol.arrayBounds.Text != "" {
			return nil, nil, nil, unsupported("Sub requires required ByRef Long parameters", symbol.name.Span)
		}
	}
	locations, err := procedureLocations(m, proc)
	if err != nil {
		return nil, nil, nil, err
	}
	code, err := lowerOperations(proc.operations, proc.id, source.Span{}, source.Span{}, locations, callTargets)
	if err != nil {
		return nil, nil, nil, err
	}
	return code, proc, locations, nil
}

func prepareNoArgumentSubWithTargets(m *boundModule, id boundID, callTargets map[boundID]uint32) ([]vm.Instruction, *boundProcedure, map[boundID]vm.Location, error) {
	var proc *boundProcedure
	for i := range m.procedures {
		if m.procedures[i].id == id {
			proc = &m.procedures[i]
			break
		}
	}
	if proc == nil || m.symbols[id].kind != syntax.Sub || len(proc.parameters) != 0 {
		return nil, nil, nil, unsupported("entry Sub must have no parameters", source.Span{})
	}
	locations, err := procedureLocations(m, proc)
	if err != nil {
		return nil, nil, nil, err
	}
	code, err := lowerOperations(proc.operations, proc.id, source.Span{}, source.Span{}, locations, callTargets)
	if err != nil {
		return nil, nil, nil, err
	}
	return code, proc, locations, nil
}

func procedureLocations(m *boundModule, proc *boundProcedure) (map[boundID]vm.Location, error) {
	doubleReads, err := m.validateDoubleResultReads(proc, false)
	if err != nil {
		return nil, err
	}
	if err := m.validateDoubleIfLocationSource(proc); err != nil {
		return nil, err
	}
	if doubleReads == nil && strings.Contains(strings.ToLower(m.source.Text()), "double") {
		_, raw, branch := originalDoubleIf(m.source)
		if raw != nil && branch == nil && len(raw.Body) != 0 && raw.Body[0].Kind == syntax.Local {
			if valid, err := m.validateDoubleEntryWithoutReads(proc, false); !valid || err != nil {
				return nil, unsupported("Double local locations require matching original source evidence", proc.span)
			}
		}
	}
	return procedureLocationsWithReads(m, proc, nil, doubleReads)
}

func procedureLocationsWithReads(m *boundModule, proc *boundProcedure, stringReads map[source.Span]*boundAssignment, doubleReads map[int]*boundAssignment) (map[boundID]vm.Location, error) {
	if err := m.validateTrimActualPreparation(proc); err != nil {
		return nil, err
	}
	wraps := make(map[int]source.Span)
	directString := stringReads == nil
	var originalString *syntax.Item
	if directString && strings.EqualFold(m.symbols[proc.id].typ.Text, "String") {
		stringReads = make(map[source.Span]*boundAssignment)
		if m.original != nil {
			originalString, _ = originalProcedureAt(m.original.module, proc.id)
		}
	}
	if err := m.validateStringResultLocalReads(proc, wraps, stringReads); err != nil {
		return nil, err
	}
	arithmetic := resultArithmeticPreparation{module: m, proc: proc, stringReads: stringReads, originalString: originalString, doubleReads: doubleReads}
	if directString {
		arithmetic.indexStringConcats()
	}
	arithmetic.index()
	if err := m.validatePublicStringCopyPreparation(proc, true, &arithmetic); err != nil {
		return nil, err
	}
	if err := m.validateFormalSelectorPreparation(proc); err != nil {
		return nil, err
	}
	if err := m.validateMixedNamed(proc); err != nil {
		return nil, err
	}
	if err := m.validateSelectorCalls(proc); err != nil {
		return nil, err
	}
	if err := m.validateCases(proc); err != nil {
		return nil, err
	}
	if err := m.validateLongLocals(proc); err != nil {
		return nil, err
	}
	if err := m.validateStringChains(proc, wraps); err != nil {
		return nil, err
	}
	if err := arithmetic.finish(); err != nil {
		return nil, err
	}
	locations := make(map[boundID]vm.Location)
	ids := make([]boundID, 0)
	for id, symbol := range m.symbols {
		if symbol.owner == proc.id && (id.role == boundLocalRole || id.role == boundResultRole || id.role == boundParameterRole) {
			if !strings.EqualFold(symbol.typ.Text, "Long") && !strings.EqualFold(symbol.typ.Text, "String") && !strings.EqualFold(symbol.typ.Text, "Double") && !((id.role == boundLocalRole || id.role == boundParameterRole) && strings.EqualFold(symbol.typ.Text, "Variant")) && !(id.role == boundResultRole && strings.EqualFold(symbol.typ.Text, "Boolean")) || symbol.paramArray.Text != "" {
				return nil, unsupported(fmt.Sprintf("unsupported storage type for %s", symbol.name.Text), symbol.typ.Span)
			}
			ids = append(ids, id)
		}
	}
	slices.SortFunc(ids, func(a, b boundID) int {
		startA, endA := a.declaration.Bounds()
		startB, endB := b.declaration.Bounds()
		if order := cmp.Compare(startA, startB); order != 0 {
			return order
		}
		if order := cmp.Compare(endA, endB); order != 0 {
			return order
		}
		return cmp.Compare(a.role, b.role)
	})
	for _, id := range ids {
		locations[id] = vm.Location(len(locations))
	}
	if m.doubleIfSnapshot.IsValid() || m.doubleIfSite.HasLocation() {
		if err := m.checkDoubleIfLocations(proc, locations); err != nil {
			return nil, err
		}
	}
	return locations, nil
}

func (m *boundModule) checkDoubleIfLocations(proc *boundProcedure, locations map[boundID]vm.Location) error {
	reject := unsupported("Double If requires distinct Double parameter, result and declared local locations", proc.span)
	if m.original == nil || m.original.module.Source != m.source {
		return reject
	}
	raw := doubleEntrySource(m.original.module)
	if raw == nil || len(proc.parameters) != 2 || proc.id != (boundID{raw.Name.Span, boundProcedureRole}) {
		return reject
	}
	result := boundID{raw.Name.Span, boundResultRole}
	left := boundID{raw.Parameters[0].Name.Span, boundParameterRole}
	right := boundID{raw.Parameters[1].Name.Span, boundParameterRole}
	if proc.result != result || proc.parameters[0] != left || proc.parameters[1] != right {
		return reject
	}
	ids := []boundID{result, left, right}
	switch len(raw.Body) {
	case 1:
	case 3:
		ids = append(ids, boundID{raw.Body[0].Name.Span, boundLocalRole})
	default:
		return reject
	}
	if len(locations) != len(ids) {
		return reject
	}
	var seen [4]bool
	for _, id := range ids {
		slot, ok := locations[id]
		symbol := m.symbols[id]
		if !ok || int(slot) >= len(ids) || seen[slot] || symbol.id != id || symbol.owner != proc.id ||
			!strings.EqualFold(symbol.typ.Text, "Double") {
			return reject
		}
		seen[slot] = true
	}
	return nil
}

func unsupported(message string, span source.Span) error {
	return &ExecutionError{Code: ExecutionUnsupported, Err: errors.New(message), Span: span}
}

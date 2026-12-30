package compile

import (
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/vm"
)

func lowerOperations(operations []boundOperation, procedure boundID, loopTarget, doLoopTarget source.Span, locations map[boundID]vm.Location, callTargets map[boundID]uint32) ([]vm.Instruction, error) {
	program := make([]vm.Instruction, 0, len(operations))
	for _, operation := range operations {
		switch {
		case operation.assignment != nil:
			a := operation.assignment
			target, ok := locations[a.target.id]
			if !ok {
				return nil, unsupported("assignment target references unavailable storage", a.target.site.Span)
			}
			if a.target.typ != "Long" && a.target.typ != "Boolean" && a.target.typ != "String" && a.target.typ != "Variant" && a.target.typ != "Double" {
				return nil, unsupported("assignment target type is outside the supported runtime slice", operation.span)
			}
			value, err := lowerExpression(a.value, locations, callTargets)
			if err != nil {
				return nil, err
			}
			if a.target.array != nil {
				index, err := lowerExpression(a.target.array.index, locations, callTargets)
				if err != nil {
					return nil, err
				}
				op := vm.AssignArrayLong
				if a.target.array.dynamic {
					op = vm.AssignArrayString
				}
				program = append(program, vm.Instruction{Op: op, Location: target, Value: value, Condition: index, ArrayLower: a.target.array.lower, ArrayUpper: a.target.array.upper, Span: a.target.array.span})
				continue
			}
			op := vm.AssignLong
			if a.target.typ == "Boolean" {
				op = vm.AssignBoolean
			} else if a.target.typ == "String" {
				op = vm.AssignString
			} else if a.target.typ == "Variant" {
				op = vm.AssignVariant
			} else if a.target.typ == "Double" {
				op = vm.AssignDouble
				if a.value.typ == "Integer" && a.target.id.role == boundLocalRole &&
					a.conversion == (letConversion{"Integer", "Double"}) {
					value = append(value, vm.Instruction{Op: vm.Convert, From: "Integer", To: "Double", Span: a.value.site.Span})
				}
			}
			program = append(program, vm.Instruction{Op: op, Location: target, Type: a.target.typ, Value: value, Span: operation.span, ValueSpan: a.value.site.Span})
		case operation.call != nil:
			call := operation.call
			target, ok := callTargets[call.target]
			if !ok || !call.fact.byrefStaticComplete || call.result != (boundID{}) {
				return nil, unsupported("Sub call lacks complete static ByRef bindings", operation.span)
			}
			actuals := make([]vm.ByRefArgument, len(call.arguments))
			for i, argument := range call.arguments {
				if argument.passingMode != syntax.ByRef || argument.value.declaration == (boundID{}) || argument.value.typ != "Long" {
					return nil, unsupported("Sub argument is not a direct Long location", argument.fact.Expression.Span)
				}
				location, exists := locations[argument.value.declaration]
				if !exists {
					return nil, unsupported("Sub actual is outside caller storage", argument.fact.Expression.Span)
				}
				actuals[i] = vm.ByRefArgument{Location: location, Parameter: argument.formalIndex}
				if argument.value.array != nil {
					index, err := lowerExpression(argument.value.array.index, locations, callTargets)
					if err != nil {
						return nil, err
					}
					actuals[i].ArrayElement = &vm.ArrayElementReference{Index: index, Lower: argument.value.array.lower, Upper: argument.value.array.upper, Span: argument.value.array.span}
				}
			}
			program = append(program, vm.Instruction{Op: vm.CallSub, CallTarget: target, ByRefArguments: actuals, Span: operation.span})
		case operation.branch != nil:
			branch := operation.branch
			if branch.conversion == nil || branch.contextType != "Boolean" || branch.conversion.from != "Boolean" || branch.conversion.to != "Boolean" || branch.condition.typ != "Boolean" {
				return nil, unsupported("If condition lacks checked Boolean identity conversion", operation.span)
			}
			condition, err := lowerExpression(branch.condition, locations, callTargets)
			if err != nil {
				return nil, err
			}
			thenBody, err := lowerOperations(branch.then, procedure, loopTarget, doLoopTarget, locations, callTargets)
			if err != nil {
				return nil, err
			}
			elseBody, err := lowerOperations(branch.otherwise, procedure, loopTarget, doLoopTarget, locations, callTargets)
			if err != nil {
				return nil, err
			}
			program = append(program, vm.Instruction{Op: vm.If, Condition: condition, Then: thenBody, Else: elseBody, Span: operation.span})
		case operation.loop != nil:
			loop := operation.loop
			if loop.counter.typ != "Long" || !checkedForControl(loop.start) || !checkedForControl(loop.limit) || !checkedForControl(loop.step) || loop.nextName.Span.HasLocation() && loop.next == (boundID{}) {
				return nil, unsupported("For lacks checked Long counter or numeric bounds", operation.span)
			}
			start, err := lowerExpression(loop.start.value, locations, callTargets)
			if err != nil {
				return nil, err
			}
			end, err := lowerExpression(loop.limit.value, locations, callTargets)
			if err != nil {
				return nil, err
			}
			step := []vm.Instruction{{Op: vm.PushInteger, Integer: 1, Type: "Integer", Span: operation.span}}
			if !loop.defaultStep {
				step, err = lowerExpression(loop.step.value, locations, callTargets)
				if err != nil {
					return nil, err
				}
			}
			body, err := lowerOperations(loop.body, procedure, operation.span, doLoopTarget, locations, callTargets)
			if err != nil {
				return nil, err
			}
			counter, ok := locations[loop.counter.id]
			if !ok {
				return nil, unsupported("For counter references unavailable storage", loop.counter.site.Span)
			}
			program = append(program, vm.Instruction{Op: vm.For, Counter: counter, Start: start, End: end, Step: step, Body: body, Span: operation.span})
		case operation.doWhile != nil:
			loop := operation.doWhile
			if loop.conversion == nil || loop.contextType != "Boolean" || loop.conversion.from != "Boolean" || loop.conversion.to != "Boolean" || loop.condition.typ != "Boolean" {
				return nil, unsupported("Do loop condition lacks checked Boolean identity conversion", operation.span)
			}
			condition, err := lowerExpression(loop.condition, locations, callTargets)
			if err != nil {
				return nil, err
			}
			body, err := lowerOperations(loop.body, procedure, loopTarget, operation.span, locations, callTargets)
			if err != nil {
				return nil, err
			}
			program = append(program, vm.Instruction{Op: vm.DoWhile, Condition: condition, Body: body, Until: loop.until, Span: operation.span})
		case operation.exit != nil:
			if (operation.exit.kind == syntax.ExitFunction || operation.exit.kind == syntax.ExitSub) && operation.exit.procedure == procedure {
				program = append(program, vm.Instruction{Op: vm.ExitFunction, Span: operation.span})
				continue
			}
			if operation.exit.kind == syntax.ExitFor && loopTarget.HasLocation() && operation.exit.loop == loopTarget {
				program = append(program, vm.Instruction{Op: vm.ExitFor, Span: operation.span})
				continue
			}
			if operation.exit.kind == syntax.ExitDo && doLoopTarget.HasLocation() && operation.exit.doLoop == doLoopTarget {
				program = append(program, vm.Instruction{Op: vm.ExitDo, Span: operation.span})
				continue
			}
			return nil, unsupported("Exit target is outside the executing procedure or loop", operation.span)
		case operation.redim != nil:
			location, ok := locations[operation.redim.target]
			if !ok {
				return nil, unsupported("ReDim target references unavailable storage", operation.span)
			}
			program = append(program, vm.Instruction{Op: vm.ReDimArrayString, Location: location, Start: []vm.Instruction{{Op: vm.PushLong, Integer: int64(operation.redim.lower), Span: operation.span}}, End: []vm.Instruction{{Op: vm.PushLong, Integer: int64(operation.redim.upper), Span: operation.span}}, ArrayPreserve: operation.redim.preserve, Span: operation.span})
		default:
			return nil, unsupported("bound operation has no supported bytecode lowering", operation.span)
		}
	}
	return program, nil
}

func checkedForControl(control boundForExpression) bool {
	return control.conversion != nil && control.conversion.from == control.value.typ && control.conversion.to == "Double" && (control.value.typ == "Integer" || control.value.typ == "Long")
}

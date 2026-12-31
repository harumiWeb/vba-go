package compile

import (
	"strconv"
	"strings"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/vm"
)

func lowerExpression(expression boundValue, locations map[boundID]vm.Location, callTargets map[boundID]uint32) ([]vm.Instruction, error) {
	if expression.array != nil {
		index, err := lowerExpression(expression.array.index, locations, callTargets)
		if err != nil {
			return nil, err
		}
		location, ok := locations[expression.declaration]
		if !ok {
			return nil, unsupported("array expression references unavailable storage", expression.site.Span)
		}
		op := vm.LoadArrayLong
		if expression.array.external {
			op = vm.LoadArrayValueVariant
		} else if expression.array.variant {
			op = vm.LoadArrayValueString
		} else if expression.array.dynamic {
			op = vm.LoadArrayString
		}
		return []vm.Instruction{{Op: op, Location: location, Value: index, ArrayLower: expression.array.lower, ArrayUpper: expression.array.upper, Span: expression.array.span}}, nil
	}
	if expression.binary != nil {
		binary := expression.binary
		left, err := lowerExpression(binary.left, locations, callTargets)
		if err != nil {
			return nil, err
		}
		if strings.EqualFold(binary.operator.Text, "And") || strings.EqualFold(binary.operator.Text, "Or") {
			right, err := lowerExpression(binary.right, locations, callTargets)
			if err != nil {
				return nil, err
			}
			if expression.typ != "Boolean" || binary.left.typ != "Boolean" || binary.right.typ != "Boolean" {
				return nil, unsupported("And/Or lacks checked Boolean operands", binary.operator.Span)
			}
			left = append(left, right...)
			op := vm.AndBoolean
			if strings.EqualFold(binary.operator.Text, "Or") {
				op = vm.OrBoolean
			}
			return append(left, vm.Instruction{Op: op, Span: binary.operator.Span}), nil
		}
		if binary.leftConversion.from != "String" {
			left = append(left, vm.Instruction{Op: vm.Convert, From: binary.leftConversion.from, To: binary.leftConversion.to, Span: binary.operator.Span})
		}
		right, err := lowerExpression(binary.right, locations, callTargets)
		if err != nil {
			return nil, err
		}
		if binary.rightConversion.from != "String" {
			right = append(right, vm.Instruction{Op: vm.Convert, From: binary.rightConversion.from, To: binary.rightConversion.to, Span: binary.operator.Span})
		}
		left = append(left, right...)
		if binary.operator.Text == "&" {
			if binary.leftConversion.to != "String" || binary.rightConversion.to != "String" || expression.typ != "String" {
				return nil, unsupported("String concatenation lacks checked String operands", binary.operator.Span)
			}
			return append(left, vm.Instruction{Op: vm.ConcatString, Span: binary.operator.Span}), nil
		}
		if op := binary.stringComparison; op != "" {
			origin := binary.operator.Span
			if !origin.HasLocation() {
				origin = expression.site.Span
			}
			identity := letConversion{"String", "String"}
			if (op != "=" && op != "<>") || expression.typ != "Boolean" ||
				binary.leftConversion != identity || binary.rightConversion != identity ||
				binary.left.typ != "String" || binary.right.typ != "String" ||
				(binary.operator.Text != op && (binary.operator.Text != "" || op != "=")) {
				return nil, unsupported("String comparison lacks checked operands or operator", origin)
			}
			return append(left, vm.Instruction{Op: vm.CompareString, Operator: op, Span: origin}), nil
		}
		if binary.operator.Text == "=" || binary.operator.Text == "<>" || binary.operator.Text == "<" || binary.operator.Text == ">" || binary.operator.Text == "<=" || binary.operator.Text == ">=" {
			operandType := binary.leftConversion.to
			identityDouble := letConversion{"Double", "Double"}
			doubleGreater := binary.operator.Text == ">" &&
				binary.leftConversion == identityDouble && binary.rightConversion == identityDouble &&
				binary.left.typ == "Double" && binary.right.typ == "Double"
			if expression.typ != "Boolean" || binary.rightConversion.to != operandType ||
				(operandType != "Integer" && operandType != "Long" && !doubleGreater) {
				return nil, unsupported("comparison lacks checked numeric operand conversions", binary.operator.Span)
			}
			return append(left, vm.Instruction{Op: vm.Compare, Type: operandType, Operator: binary.operator.Text, Span: binary.operator.Span}), nil
		}
		var op vm.Op
		switch binary.operator.Text {
		case "+":
			op = vm.Add
		case "-":
			op = vm.Subtract
		case "*":
			op = vm.Multiply
		default:
			return nil, unsupported("arithmetic operator has no bytecode", binary.operator.Span)
		}
		return append(left, vm.Instruction{Op: op, Type: expression.typ, Span: binary.operator.Span}), nil
	}
	if expression.group != nil {
		return lowerExpression(*expression.group, locations, callTargets)
	}
	if expression.unary != nil {
		operand, err := lowerExpression(*expression.unary, locations, callTargets)
		if err != nil {
			return nil, err
		}
		if expression.typ == "Boolean" {
			return append(operand, vm.Instruction{Op: vm.NotBoolean, Span: expression.unarySpan}), nil
		}
		if (expression.typ != "Integer" && expression.typ != "Long") || expression.unary.typ != expression.typ {
			return nil, unsupported("unary minus lacks a checked Integer/Long operand", expression.unarySpan)
		}
		zero := vm.Instruction{Integer: 0, Span: expression.unarySpan}
		if expression.typ == "Integer" {
			zero.Op, zero.Type = vm.PushInteger, "Integer"
		} else {
			zero.Op, zero.Type = vm.PushLong, "Long"
		}
		program := append([]vm.Instruction{zero}, operand...)
		program = append(program, vm.Instruction{Op: vm.Subtract, Type: expression.typ, Span: expression.unarySpan})
		return program, nil
	}
	if expression.call != nil {
		target, ok := callTargets[expression.call.target]
		if !ok {
			return nil, unsupported("call target is not in the closed module", expression.call.fact.Span)
		}
		arguments := make([][]vm.Instruction, 0, len(expression.call.arguments))
		argumentParameters := make([]uint32, 0, len(expression.call.arguments))
		for _, argument := range expression.call.arguments {
			program, err := lowerExpression(argument.value, locations, callTargets)
			if err != nil {
				return nil, err
			}
			switch argument.parameter.typ {
			case "Long":
				program = append(program, vm.Instruction{Op: vm.Convert, From: argument.value.typ, To: "Long", Span: argument.fact.Expression.Span})
			case "String":
				if argument.value.typ != "String" {
					return nil, unsupported("String parameter lacks a checked String argument", argument.fact.Expression.Span)
				}
			default:
				return nil, unsupported("Function parameter type is outside the checked call slice", argument.parameter.site.Span)
			}
			arguments = append(arguments, program)
			argumentParameters = append(argumentParameters, argument.formalIndex)
		}
		if len(expression.call.omitted) > 1 {
			return nil, unsupported("call omits more than one supported trailing Optional Long argument", expression.call.fact.Span)
		}
		for _, omitted := range expression.call.omitted {
			formalIndex := -1
			for index, formal := range expression.call.fact.parameters {
				if formal.Name.Span == omitted.parameter.Name.Span {
					formalIndex = index
					break
				}
			}
			if formalIndex != len(expression.call.fact.parameters)-1 || formalIndex < 1 {
				return nil, unsupported("omitted Optional Long argument is not the supported trailing formal", expression.call.fact.Span)
			}
			defaultValue, ok := smallInteger(omitted.parameter.Value.Text)
			if !ok || defaultValue < 0 {
				return nil, unsupported("Optional Long default has no supported Integer literal", omitted.parameter.Value.Span)
			}
			arguments = append(arguments, []vm.Instruction{
				{Op: vm.PushInteger, Integer: int64(defaultValue), Type: "Integer", Span: omitted.parameter.Value.Span},
				{Op: vm.Convert, From: "Integer", To: "Long", Span: omitted.parameter.Value.Span},
			})
			argumentParameters = append(argumentParameters, uint32(formalIndex))
		}
		return []vm.Instruction{{Op: vm.CallFunction, CallTarget: target, Arguments: arguments, ArgumentParameters: argumentParameters, Span: expression.call.fact.Span}}, nil
	}
	if expression.intrinsic != intrinsic.Invalid {
		if expression.arrayBound {
			location, ok := locations[expression.declaration]
			if !ok {
				return nil, unsupported("array bounds expression references unavailable storage", expression.site.Span)
			}
			op := vm.ArrayBound
			if expression.arrayBoundVariant {
				op = vm.ArrayValueBound
			}
			return []vm.Instruction{{Op: op, Location: location, Intrinsic: expression.intrinsic, ArrayBoundUpper: expression.arrayBoundUpper, Span: expression.site.Span}}, nil
		}
		definition, ok := intrinsic.ByID(expression.intrinsic)
		if !ok || len(expression.arguments) != int(definition.Arity) {
			return nil, unsupported("bound intrinsic metadata is unavailable", expression.site.Span)
		}
		var program []vm.Instruction
		for index, argument := range expression.arguments {
			part, err := lowerExpression(argument, locations, callTargets)
			if err != nil {
				return nil, err
			}
			if conversion, ok := intrinsic.ConversionFor(definition, index, argument.typ); ok {
				part = append(part, vm.Instruction{Op: vm.Convert, From: string(conversion.From), To: string(conversion.To), Span: argument.site.Span})
			}
			program = append(program, part...)
		}
		return append(program, vm.Instruction{Op: vm.CallIntrinsic, Intrinsic: definition.ID, Span: expression.site.Span}), nil
	}
	if expression.declaration != (boundID{}) {
		if expression.typ != "Long" && expression.typ != "String" && expression.typ != "Variant" && expression.typ != "Double" {
			return nil, unsupported("loaded storage type is outside Long/String", expression.site.Span)
		}
		location, ok := locations[expression.declaration]
		if !ok {
			return nil, unsupported("expression references a non-local Long slot", expression.site.Span)
		}
		op := vm.LoadLong
		if expression.typ == "String" {
			op = vm.LoadString
		} else if expression.typ == "Variant" {
			op = vm.LoadVariant
		} else if expression.typ == "Double" {
			op = vm.LoadDouble
		}
		return []vm.Instruction{{Op: op, Location: location, Type: expression.typ, Span: expression.site.Span}}, nil
	}
	if expression.typ == "String" {
		text, ok := decodeStringLiteral(expression.site.Text)
		if ok {
			return []vm.Instruction{{Op: vm.PushString, String: text, Type: "String", Span: expression.site.Span}}, nil
		}
	}
	if expression.typ == "Boolean" {
		return []vm.Instruction{{Op: vm.PushBoolean, Boolean: strings.EqualFold(expression.site.Text, "True"), Span: expression.site.Span}}, nil
	}
	if expression.typ == "Null" {
		return []vm.Instruction{{Op: vm.PushNull, Span: expression.site.Span}}, nil
	}
	if expression.typ == "Integer" {
		integer, err := strconv.ParseInt(expression.site.Text, 10, 16)
		if err == nil {
			return []vm.Instruction{{Op: vm.PushInteger, Integer: integer, Type: "Integer", Span: expression.site.Span}}, nil
		}
	}
	return nil, unsupported("expression has no supported bytecode lowering", expression.site.Span)
}

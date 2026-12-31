package compile

import (
	"strconv"
	"strings"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// checkedExpression is static evidence only. There is deliberately no computed
// arithmetic/comparison value: MS-VBAL 5.6.9.3 overflow and 5.6.9.5 comparison
// evaluation belong to execution in this context.
type checkedExpression struct {
	kind                        syntax.ExpressionKind
	site, operator, declaration syntax.Atom
	stringComparison            string // Semantic operation. Only explicit comparisons have an operator token.
	result                      boundID
	typ                         string
	operandType                 string // Numeric comparison coercions; distinct from Boolean result.
	left, right                 *checkedExpression
	operand                     *checkedExpression
	call                        *Call
	intrinsic                   intrinsic.ID
	arguments                   []*checkedExpression
	array                       *checkedArrayElement
	arrayBound                  *checkedArrayBound
}

type checkedArrayBound struct {
	declaration syntax.Atom
	upper       bool
	variant     bool
}

type checkedArrayElement struct {
	declaration  syntax.Atom
	index        *checkedExpression
	lower, upper int32
	span         source.Span
	dynamic      bool
	variant      bool
	external     bool
}

func checkArithmeticAssignment(r *Result, proc, item syntax.Item, position directStatementPosition, path []resultArithmeticBranch, doubleMode resultReadMode, integerLocalStore bool) {
	doubleEntry := doubleMode.isDouble()
	if !doubleEntry && groupedStringLiteral(item.Arithmetic) && !r.noteDeclaredStringExpression(proc, item.Value.Span) {
		r.gapWithReason(diagnostic.Unsupported, "compile.unsupported", item.Span, "A grouped String literal requires a closed declared String function")
		return
	}
	a := ValueAssignment{Span: item.Span, Target: item.Name, Value: item.Value}
	var longTarget *syntax.Item
	if proc.Kind == syntax.Function && strings.EqualFold(proc.Name.Text, item.Name.Text) {
		if !doubleEntry && !resultLocationKnown(proc) {
			r.gap("compile.function-result-unverified", item.Name.Span, "Function result location is not uniquely checked")
			return
		}
		a.Declaration, a.TargetType, a.FunctionResult = proc.Name, proc.Type, true
	} else if local, ok := precedingDoubleLocal(proc, item, item.Name.Text); ok && r.runtimeVariantSlice {
		a.Declaration, a.TargetType = local.Name, local.Type
	} else if local, ok := assignmentBasicBinding(proc, item, item.Name.Text); ok {
		a.Declaration, a.TargetType = local.Name, local.Type
	} else {
		local, ok := r.assignmentLongBinding(proc, item)
		if !ok {
			r.gapWithReason(diagnostic.Unverified, "compile.value-assignment-unverified", item.Name.Span, "Arithmetic target has no unique supported procedure or accessible module Long binding")
			return
		}
		longTarget = &local
		a.Declaration, a.TargetType = local.Name, local.Type
	}
	mode := noResultRead
	if doubleEntry {
		mode = doubleMode
	} else if r.runtimeVariantSubtotal && !a.FunctionResult {
		mode = subtotalSumRoot
	} else if a.FunctionResult && strings.EqualFold(proc.Type.Text, "Long") && !item.Qualifier.Span.HasLocation() && len(item.Indices) == 0 {
		// resultLocationKnown covers the procedure namespace. A known
		// module collision independently blocks this new fact (5.3.1).
		key := strings.ToLower(proc.Name.Text)
		candidates := r.moduleNames.procedures[key]
		if len(candidates) == 1 && candidates[0].Name == proc.Name && len(r.moduleNames.variables[key]) == 0 {
			mode = resultAssignmentRoot
		}
	} else if a.FunctionResult && strings.EqualFold(proc.Type.Text, "String") {
		if _, ok := r.stringResultConcat(proc, item); ok {
			mode = stringResultRoot
		} else if _, ok := r.stringChainProof(proc, item); ok {
			mode = stringChainRoot
		}
	} else if !a.FunctionResult && strings.EqualFold(a.TargetType.Text, "String") && strings.EqualFold(proc.Type.Text, "String") {
		decision := r.stringLocalAssignmentSource(proc, item)
		if decision.kind == stringLocalProven {
			switch decision.shape {
			case stringLocalSingleConcat:
				mode = stringResultRoot
			case stringLocalFixedWrap:
				mode = stringChainRoot
			}
		}
	} else if longTarget != nil && proc.Kind == syntax.Function && strings.EqualFold(proc.Type.Text, "Long") &&
		rawLongResult(item.Arithmetic, proc.Name.Text) {
		if _, ok := r.longLocalSource(proc, item, &a); ok {
			mode = resultAssignmentRoot
		}
	}
	firstCall := len(r.Calls)
	var e *checkedExpression
	if strings.EqualFold(a.TargetType.Text, "Boolean") {
		e = checkBooleanExpression(r, proc, item, item.Arithmetic)
	} else {
		e = checkArithmeticIn(r, proc, item, item.Arithmetic, mode)
	}
	if e == nil {
		return
	}
	if e.typ == "String" {
		if !strings.EqualFold(a.TargetType.Text, "String") {
			r.gapWithReason(diagnostic.Unsupported, "compile.value-assignment-unverified", item.Span, "String concatenation requires a String target")
			return
		}
	} else if e.typ == "Boolean" && strings.EqualFold(a.TargetType.Text, "Boolean") {
		// Boolean Let assignments here retain the checked Boolean value.
	} else if e.typ == "Double" && strings.EqualFold(a.TargetType.Text, "Double") {
		// Double arithmetic retains its runtime subtype.
	} else if integerLocalStore && doubleEntry && r.runtimeVariantSlice && !a.FunctionResult &&
		strings.EqualFold(a.TargetType.Text, "Double") &&
		doubleLetConversion(item.Arithmetic, e.typ, boundLocalRole, true) == (letConversion{"Integer", "Double"}) {
		// Keep the checked expression Integer through the final operation.
	} else if (e.typ != "Integer" && e.typ != "Long") || !strings.EqualFold(a.TargetType.Text, "Long") {
		r.gapWithReason(diagnostic.Unsupported, "compile.arithmetic-unverified", e.site.Span, "Numeric assignment requires an Integer or Long expression")
		return
	}
	if longTarget != nil && !r.checkStringLongDestination(proc, item, *longTarget, firstCall) {
		return
	}
	// Numeric operands keep their declared types until the assignment conversion.
	a.SourceType, a.expression = e.typ, e
	r.ValueAssignments = append(r.ValueAssignments, a)
	if a.FunctionResult && mode == stringResultRoot {
		r.rememberStringResultConcat(proc, item, position, path)
	}
}

type resultReadMode uint8

const (
	noResultRead resultReadMode = iota
	resultAssignmentRoot
	resultOperand
	stringResultRoot
	stringResultLeaf
	stringChainRoot
	doubleEntryOperand
	doubleRoundOperand
	doubleResultInitial
	doubleResultRoot
	doubleResultOperand
	subtotalSumRoot
	subtotalSumTerm
	subtotalRoundFactor
)

// The mixed loop and its source verifier share these expression positions.
// The result expression has its own rules.
func (mode resultReadMode) isSubtotalUpdate() bool {
	return mode == subtotalSumRoot || mode == subtotalSumTerm || mode == subtotalRoundFactor
}

func (mode resultReadMode) subtotalOperator() string {
	if mode == subtotalRoundFactor {
		return "*"
	}
	return "+"
}

func (mode resultReadMode) allowsSubtotalRound() bool {
	return mode == subtotalSumTerm
}

// Only an independently proved chain permits a second binary node, on the left.
func (mode resultReadMode) childModes(operator string) (resultReadMode, resultReadMode) {
	if mode == stringChainRoot && operator == "&" {
		return stringResultRoot, stringResultLeaf
	}
	child := mode.children(operator)
	return child, child
}

// String result context stops after the two immediate leaves of a single &.
func (mode resultReadMode) children(operator string) resultReadMode {
	if mode == stringResultRoot && operator == "&" {
		return stringResultLeaf
	}
	return mode.binary(operator)
}

func (mode resultReadMode) isDouble() bool {
	return mode >= doubleEntryOperand && mode <= doubleResultOperand
}

func (mode resultReadMode) binary(operator string) resultReadMode {
	if mode.isSubtotalUpdate() && operator == mode.subtotalOperator() {
		if mode == subtotalRoundFactor {
			return mode
		}
		return subtotalSumTerm
	}
	if mode.isDouble() {
		if mode == doubleResultRoot {
			return doubleResultOperand
		}
		return mode
	}
	if mode != noResultRead && (operator == "+" || operator == "-" || operator == "*") {
		return resultOperand
	}
	return noResultRead
}

func checkArithmetic(r *Result, proc, item syntax.Item, expr *syntax.Expression) *checkedExpression {
	return checkValueExpression(r, proc, item, expr, false)
}

func checkValueExpression(r *Result, proc, item syntax.Item, expr *syntax.Expression, allowPrivateBooleanCall bool) *checkedExpression {
	return checkValueExpressionIn(r, proc, item, expr, allowPrivateBooleanCall, noResultRead)
}

// Only groups and numeric binary operands pass the assignment context on.
func checkArithmeticIn(r *Result, proc, item syntax.Item, expr *syntax.Expression, mode resultReadMode) *checkedExpression {
	return checkValueExpressionIn(r, proc, item, expr, false, mode)
}

func checkValueExpressionIn(r *Result, proc, item syntax.Item, expr *syntax.Expression, allowPrivateBooleanCall bool, mode resultReadMode) *checkedExpression {
	if expr == nil {
		r.gapWithReason(diagnostic.Unverified, "compile.arithmetic-unverified", item.Value.Span, "Arithmetic syntax is incomplete")
		return nil
	}
	if mode.isSubtotalUpdate() {
		switch {
		case expr.Kind == syntax.FunctionCallExpression && mode.allowsSubtotalRound() &&
			expr.Call != nil && strings.EqualFold(expr.Call.Name.Text, "Round") && mixedVariantFormals(proc):
			return checkDoubleRound(r, proc, item, expr, true)
		case !mode.validSubtotalOperand(expr):
			r.gapWithReason(diagnostic.Unsupported, "compile.arithmetic-unverified", expr.Site.Span, "Unsupported Double subtotal operand")
			return nil
		}
	}
	if mode.isDouble() {
		if expr.Kind == syntax.FunctionCallExpression && mode == doubleEntryOperand {
			return checkDoubleRound(r, proc, item, expr, false)
		}
		if !validDoubleRawOperand(expr) {
			r.gapWithReason(diagnostic.Unsupported, "compile.arithmetic-unverified", expr.Site.Span, "Unsupported Double entry operand")
			return nil
		}
	}
	e := &checkedExpression{kind: expr.Kind, site: expr.Site, operator: expr.Operator}
	switch expr.Kind {
	case syntax.NumberExpression:
		if _, ok := smallInteger(expr.Site.Text); !ok {
			r.gapWithReason(diagnostic.Unsupported, "compile.unsupported-literal", expr.Site.Span, "Only unsuffixed decimal Integer literals 0..32767 are checked")
			return nil
		}
		e.typ = "Integer"
	case syntax.StringExpression:
		if _, ok := decodeStringLiteral(expr.Site.Text); !ok {
			r.gapWithReason(diagnostic.Unsupported, "compile.unsupported-literal", expr.Site.Span, "String literal is outside the supported single-line quoted form")
			return nil
		}
		e.typ = "String"
	case syntax.BooleanExpression:
		e.typ = "Boolean"
	case syntax.NameExpression:
		if mode.isDouble() || mode.isSubtotalUpdate() {
			if mode == doubleResultOperand && strings.EqualFold(proc.Name.Text, expr.Site.Text) {
				return functionResultRead(expr.Site, proc.Name, proc.Type, "Double").checkedLeaf()
			}
			if mode.isDouble() || mode == subtotalRoundFactor {
				if formal, ok := doubleFormal(proc, expr.Site); ok {
					e.typ, e.declaration = "Double", formal.Name
					return e
				}
			}
			if mode.isDouble() || r.runtimeVariantSubtotal {
				if local, ok := precedingDoubleLocal(proc, item, expr.Site.Text); ok {
					e.typ, e.declaration = "Double", local.Name
					return e
				}
			}
			r.gapWithReason(diagnostic.Unverified, "compile.name-lookup-unverified", expr.Site.Span, "Operand has no unique Double binding")
			return nil
		}
		if (mode == resultOperand || mode == stringResultLeaf) && strings.EqualFold(proc.Name.Text, expr.Site.Text) {
			// MS-VBAL 5.6.10, 5.6.2.1: implicit local, no argument list.
			e.typ, e.declaration = executionTypeName(proc.Type.Text), proc.Name
			e.result = boundID{proc.Name.Span, boundResultRole}
			return e
		}
		local, ok := r.bodyLongBinding(proc, item, expr.Site.Text)
		if ok {
			e.typ, e.declaration = "Long", local.Name
		} else if local, found := precedingDoubleLocal(proc, item, expr.Site.Text); found && r.runtimeVariantSlice {
			e.typ, e.declaration = "Double", local.Name
		} else if local, found := bodyStringBinding(proc, item, expr.Site.Text); found {
			e.typ, e.declaration = "String", local.Name
		} else {
			r.gapWithReason(diagnostic.Unverified, "compile.name-lookup-unverified", expr.Site.Span, "Operand has no unique supported Long or String binding; lower tiers remain unresolved")
			return nil
		}
	case syntax.QualifiedNameExpression:
		variable, ok := r.qualifiedLongBinding(proc, item, expr.Qualifier, expr.Member)
		if !ok {
			r.gapWithReason(diagnostic.Unverified, "compile.name-lookup-unverified", expr.Site.Span, "Qualified operand has no proven accessible unique module Long variable")
			return nil
		}
		e.typ, e.declaration = "Long", variable.Name
	case syntax.FunctionCallExpression:
		if expr.Call == nil {
			return nil
		}
		if r.runtimeVariantSubtotal && strings.EqualFold(expr.Call.Name.Text, proc.Parameters[0].Name.Text) {
			index := checkArithmetic(r, proc, item, expr.ArrayIndices[0])
			if index == nil || index.typ != "Long" {
				return nil
			}
			e.typ = "Variant"
			e.array = &checkedArrayElement{declaration: proc.Parameters[0].Name, index: index, span: expr.Site.Span, external: true}
			return e
		}
		if _, ok := lookupDeclaredStringIntrinsic(expr.Call.Name.Text, r.declaredString != nil && r.declaredString.runtime); ok {
			return checkStringIntrinsic(r, proc, item, expr, e)
		}
		if local, ok := precedingArrayLocal(proc, item, expr.Call.Name.Text); ok {
			access, complete := checkArrayElement(r, proc, item, expr, local)
			if !complete {
				return nil
			}
			e.typ, e.array = "Long", access
			if local.DynamicArrayDeclaration {
				e.typ = "String"
			}
			return e
		}
		if local, ok := precedingVariantSplitArray(proc, item, expr.Call.Name.Text); ok {
			access, complete := checkVariantArrayElement(r, proc, item, expr, local)
			if !complete {
				return nil
			}
			e.typ, e.array = "String", access
			return e
		}
		if expr.Call.Kind != syntax.SimpleValueCall {
			r.gap("compile.call-lookup-unverified", expr.Site.Span, "Only a simple same-module Function call is in the checked slice")
			return nil
		}
		before := len(r.Calls)
		bindSimpleValueCallInContext(r, r.moduleNames, proc, *expr.Call, allowPrivateBooleanCall)
		var fact *Call
		for i := before; i < len(r.Calls); i++ {
			if r.Calls[i].Span == expr.Call.Span {
				fact = &r.Calls[i]
				break
			}
		}
		if fact == nil {
			return nil
		}
		if fact.ProcedureKind == syntax.Sub {
			r.Violations = append(r.Violations, Violation{"compile.sub-value", fact.Span, fact.Declaration.Span})
			return nil
		}
		if fact.ProcedureKind != syntax.Function {
			return nil
		}
		resultType := executionTypeName(fact.ReturnType.Text)
		switch {
		case resultType == "Boolean" && allowPrivateBooleanCall:
			if !fact.ArgumentsChecked || !checkPrivateBooleanCall(r, expr.Call, fact) {
				return nil
			}
		case resultType == "Long":
			if !fact.ArgumentsChecked {
				return nil
			}
		case resultType == "String" && fact.ArgumentsChecked:
		default:
			r.gap("compile.call-return-unverified", fact.Span, "Function result type is outside Long or a checked Private String or Boolean signature in this context")
			return nil
		}
		copy := *fact
		e.typ, e.call = resultType, &copy
	case syntax.GroupExpression:
		e.left = checkArithmeticIn(r, proc, item, expr.Left, mode)
		if e.left == nil {
			return nil
		}
		e.typ = e.left.typ
	case syntax.UnaryExpression:
		switch {
		case expr.Operator.Text == "-":
			// The pinned grammar exposes signed decimal tokens as a negative
			// number_literal. Preserve the existing magnitude boundary and its
			// full-token diagnostic span when that operand is outside Integer.
			if expr.Left != nil && expr.Left.Kind == syntax.NumberExpression && strings.HasPrefix(expr.Site.Text, "-") {
				if _, ok := smallInteger(expr.Left.Site.Text); !ok {
					r.gapWithReason(diagnostic.Unsupported, "compile.unsupported-literal", expr.Site.Span, "Only unsuffixed decimal Integer literals 0..32767 are checked")
					return nil
				}
			}
			e.operand = checkArithmetic(r, proc, item, expr.Left)
			if e.operand == nil {
				return nil
			}
			if e.operand.typ != "Integer" && e.operand.typ != "Long" {
				r.gapWithReason(diagnostic.Unsupported, "compile.arithmetic-unverified", expr.Operator.Span, "Unary minus is limited to checked Integer or Long operands")
				return nil
			}
			e.typ = e.operand.typ
		case strings.EqualFold(expr.Operator.Text, "Not"):
			e.operand = checkBooleanOperand(r, proc, item, expr.Left, allowPrivateBooleanCall)
			if e.operand == nil || e.operand.typ != "Boolean" {
				r.gapWithReason(diagnostic.Unsupported, "compile.arithmetic-unverified", expr.Operator.Span, "Not is limited to statically Boolean operands")
				return nil
			}
			e.typ = "Boolean"
		default:
			r.gapWithReason(diagnostic.Unsupported, "compile.arithmetic-unverified", expr.Operator.Span, "Unary operator is outside the checked arithmetic subset")
			return nil
		}
	case syntax.BinaryExpression:
		switch expr.Operator.Text {
		case "+", "-", "*", "&":
		default:
			r.gapWithReason(diagnostic.Unsupported, "compile.arithmetic-unverified", expr.Site.Span, "Unsupported arithmetic operator")
			return nil
		}
		leftMode, rightMode := mode.childModes(expr.Operator.Text)
		e.left = checkArithmeticIn(r, proc, item, expr.Left, leftMode)
		e.right = checkArithmeticIn(r, proc, item, expr.Right, rightMode)
		if e.left == nil || e.right == nil {
			return nil
		}
		if mode.isDouble() {
			e.typ = doubleEntryBinaryType(expr.Operator.Text, e.left.typ, e.right.typ)
			if e.typ == "" {
				r.gapWithReason(diagnostic.Unsupported, "compile.arithmetic-unverified", expr.Site.Span, "Double entry arithmetic is limited to Integer and Double addition, subtraction and multiplication")
				return nil
			}
			return e
		}
		if expr.Operator.Text == "&" {
			if e.left.typ != "String" || e.right.typ != "String" {
				r.gapWithReason(diagnostic.Unsupported, "compile.arithmetic-unverified", expr.Site.Span, "String concatenation is limited to two statically String operands")
				return nil
			}
			e.typ = "String"
			return e
		}
		// MS-VBAL 5.6.9.3: the four Integer/Long pairs, with no exceptions
		// for +, binary - or *. This is a declared type, not value evaluation.
		switch {
		case e.left.typ == "Double" && e.right.typ == "Double":
			e.typ = "Double"
		case e.left.typ == "Integer" && e.right.typ == "Integer":
			e.typ = "Integer"
		case (e.left.typ == "Integer" || e.left.typ == "Long") && (e.right.typ == "Integer" || e.right.typ == "Long"):
			e.typ = "Long"
		default:
			r.gapWithReason(diagnostic.Unsupported, "compile.arithmetic-unverified", expr.Site.Span, "Operand types are outside Integer/Long")
			return nil
		}
	default:
		r.gapWithReason(diagnostic.Unsupported, "compile.arithmetic-unverified", expr.Site.Span, "Unsupported arithmetic expression")
		return nil
	}
	return e
}

func checkBooleanExpression(r *Result, proc, item syntax.Item, expr *syntax.Expression) *checkedExpression {
	return checkBooleanOperand(r, proc, item, expr, true)
}

func checkBooleanOperand(r *Result, proc, item syntax.Item, expr *syntax.Expression, allowPrivateBooleanCall bool) *checkedExpression {
	if expr == nil {
		return nil
	}
	if expr.Kind == syntax.ComparisonExpression {
		return checkComparison(r, proc, item, expr)
	}
	if expr.Kind == syntax.GroupExpression {
		child := checkBooleanOperand(r, proc, item, expr.Left, allowPrivateBooleanCall)
		if child == nil {
			return nil
		}
		return &checkedExpression{kind: syntax.GroupExpression, site: expr.Site, typ: child.typ, left: child}
	}
	if expr.Kind == syntax.BinaryExpression && (strings.EqualFold(expr.Operator.Text, "And") || strings.EqualFold(expr.Operator.Text, "Or")) {
		left := checkBooleanOperand(r, proc, item, expr.Left, allowPrivateBooleanCall)
		right := checkBooleanOperand(r, proc, item, expr.Right, allowPrivateBooleanCall)
		if left == nil || right == nil {
			return nil
		}
		if left.typ != "Boolean" || right.typ != "Boolean" {
			r.gapWithReason(diagnostic.Unsupported, "compile.boolean-expression-unverified", expr.Operator.Span, "And/Or is limited to statically Boolean operands")
			return nil
		}
		return &checkedExpression{kind: syntax.BinaryExpression, site: expr.Site, operator: expr.Operator, typ: "Boolean", left: left, right: right}
	}
	if expr.Kind == syntax.NameExpression {
		if local, ok := precedingBasicLocal(proc, item, expr.Site.Text); ok && basicLocalType(local.Type.Text) == "Boolean" {
			return &checkedExpression{kind: syntax.NameExpression, site: expr.Site, declaration: local.Name, typ: "Boolean"}
		}
	}
	return checkValueExpression(r, proc, item, expr, allowPrivateBooleanCall)
}

func precedingDoubleLocal(proc, use syntax.Item, name string) (syntax.Item, bool) {
	local, ok := precedingLocal(proc, use, name)
	return local, ok && strings.EqualFold(local.Type.Text, "Double")
}

func precedingVariantSplitArray(proc, use syntax.Item, name string) (syntax.Item, bool) {
	local, ok := precedingVariantLocal(proc, use, name)
	if !ok {
		return syntax.Item{}, false
	}
	for _, item := range proc.Body {
		if item.Span == use.Span {
			break
		}
		if item.Kind == syntax.Local {
			continue
		}
		if item.Name.Text == "" || !strings.EqualFold(item.Name.Text, name) {
			continue
		}
		if item.Kind != syntax.ValueAssignment || item.Expression == nil || item.Expression.Kind != syntax.SimpleValueCall || !strings.EqualFold(item.Expression.Name.Text, "Split") {
			return syntax.Item{}, false
		}
	}
	return local, true
}

func checkVariantArrayElement(r *Result, proc, item syntax.Item, expr *syntax.Expression, local syntax.Item) (*checkedArrayElement, bool) {
	if len(expr.ArrayIndices) != 1 {
		r.gapWithReason(diagnostic.Unsupported, "compile.array-shape-unverified", expr.Site.Span, "Only rank-one Variant-held String arrays are supported")
		return nil, false
	}
	index := checkArithmetic(r, proc, item, expr.ArrayIndices[0])
	if index == nil || index.typ != "Integer" && index.typ != "Long" {
		return nil, false
	}
	span := expr.Site.Span
	if item.ArrayAccessSpan.HasLocation() {
		span = item.ArrayAccessSpan
	}
	return &checkedArrayElement{declaration: local.Name, index: index, span: span, variant: true}, true
}

func precedingArrayLocal(proc, use syntax.Item, name string) (syntax.Item, bool) {
	var found syntax.Item
	for _, item := range proc.Body {
		if item.Span == use.Span {
			break
		}
		if item.Kind == syntax.Local && (len(item.ArrayDimensions) > 0 || item.DynamicArrayDeclaration) && strings.EqualFold(item.Name.Text, name) {
			found = item
		}
	}
	return found, found.Kind == syntax.Local
}

func arrayBounds(local syntax.Item) (int32, int32, bool) {
	if len(local.ArrayDimensions) != 1 {
		return 0, 0, false
	}
	d := local.ArrayDimensions[0]
	lo := int64(0)
	var err error
	if d.Lower.Text != "" {
		lo, err = strconv.ParseInt(d.Lower.Text, 10, 32)
		if err != nil {
			return 0, 0, false
		}
	}
	hi, err := strconv.ParseInt(d.Upper.Text, 10, 32)
	if err != nil || lo > hi || int64(hi)-lo+1 > 1_000_000 {
		return 0, 0, false
	}
	return int32(lo), int32(hi), true
}

func invalidArrayBounds(local syntax.Item) (source.Span, source.Span, bool) {
	if len(local.ArrayDimensions) != 1 {
		return source.Span{}, source.Span{}, false
	}
	d := local.ArrayDimensions[0]
	lo := int64(0)
	var err error
	if d.Lower.Text != "" {
		lo, err = strconv.ParseInt(d.Lower.Text, 10, 32)
		if err != nil {
			return source.Span{}, source.Span{}, false
		}
	}
	hi, err := strconv.ParseInt(d.Upper.Text, 10, 32)
	if err != nil || lo <= hi {
		return source.Span{}, source.Span{}, false
	}
	return d.Lower.Span, d.Upper.Span, true
}

func checkArrayElement(r *Result, proc, item syntax.Item, expr *syntax.Expression, local syntax.Item) (*checkedArrayElement, bool) {
	if local.DynamicArrayDeclaration {
		if !strings.EqualFold(local.Type.Text, "String") || len(expr.ArrayIndices) != 1 {
			r.gapWithReason(diagnostic.Unsupported, "compile.array-shape-unverified", expr.Site.Span, "Only one-dimensional dynamic String arrays with one index are supported")
			return nil, false
		}
		index := checkDynamicArrayIndex(r, proc, item, expr.ArrayIndices[0])
		if index == nil || index.typ != "Integer" && index.typ != "Long" {
			r.gapWithReason(diagnostic.Unsupported, "compile.array-index-unverified", expr.ArrayIndices[0].Site.Span, "Array index must have a statically checked Integer or Long type")
			return nil, false
		}
		span := expr.Site.Span
		if item.ArrayAccessSpan.HasLocation() {
			span = item.ArrayAccessSpan
		}
		return &checkedArrayElement{declaration: local.Name, index: index, span: span, dynamic: true}, true
	}
	if !strings.EqualFold(local.Type.Text, "Long") || len(expr.ArrayIndices) != 1 {
		r.gapWithReason(diagnostic.Unsupported, "compile.array-shape-unverified", expr.Site.Span, "Only one-dimensional fixed Long arrays with one index are supported")
		return nil, false
	}
	lo, hi, ok := arrayBounds(local)
	if !ok {
		r.gapWithReason(diagnostic.Unsupported, "compile.array-bounds-unverified", local.Span, "Array bounds must be ordered decimal Integer constants and contain at most 1000000 elements")
		return nil, false
	}
	index := checkArithmetic(r, proc, item, expr.ArrayIndices[0])
	if index == nil || index.typ != "Integer" && index.typ != "Long" {
		r.gapWithReason(diagnostic.Unsupported, "compile.array-index-unverified", expr.ArrayIndices[0].Site.Span, "Array index must have a statically checked Integer or Long type")
		return nil, false
	}
	span := expr.Site.Span
	if item.ArrayAccessSpan.HasLocation() {
		span = item.ArrayAccessSpan
	}
	return &checkedArrayElement{declaration: local.Name, index: index, lower: lo, upper: hi, span: span}, true
}

func checkDynamicArrayIndex(r *Result, proc, item syntax.Item, expr *syntax.Expression) *checkedExpression {
	if expr != nil && expr.Kind == syntax.NumberExpression {
		_, err := strconv.ParseInt(expr.Site.Text, 10, 16)
		if err == nil {
			return &checkedExpression{kind: syntax.NumberExpression, site: expr.Site, typ: "Integer"}
		}
	}
	return checkArithmetic(r, proc, item, expr)
}

func checkArrayAssignment(r *Result, proc, item syntax.Item) {
	local, ok := precedingArrayLocal(proc, item, item.Name.Text)
	if !ok {
		r.gapWithReason(diagnostic.Unverified, "compile.array-target-unverified", item.Name.Span, "Array target has no preceding fixed local declaration")
		return
	}
	if local.DynamicArrayDeclaration {
		checkDynamicStringArrayAssignment(r, proc, item, local)
		return
	}
	access, ok := checkArrayElement(r, proc, item, &syntax.Expression{Kind: syntax.FunctionCallExpression, Site: item.Name, Call: &syntax.Item{Name: item.Name}, ArrayIndices: item.Indices}, local)
	if !ok {
		return
	}
	var value *checkedExpression
	if item.Arithmetic != nil {
		value = checkArithmetic(r, proc, item, item.Arithmetic)
	} else if integer, valid := smallInteger(item.Value.Text); valid {
		value = &checkedExpression{kind: syntax.NumberExpression, site: item.Value, typ: "Integer"}
		_ = integer
	} else if syntax.IsPlainIdentifier(item.Value.Text) {
		if source, found := r.bodyLongBinding(proc, item, item.Value.Text); found {
			value = &checkedExpression{kind: syntax.NameExpression, site: item.Value, declaration: source.Name, typ: "Long"}
		} else {
			r.gapWithReason(diagnostic.Unverified, "compile.array-value-unverified", item.Value.Span, "Array assignment source has no unique Long binding")
		}
	} else if item.Expression != nil && item.Expression.Kind == syntax.SimpleValueCall {
		indices, _ := normalizeCallArrayCandidates(item.Expression)
		expr := &syntax.Expression{Kind: syntax.FunctionCallExpression, Site: item.Value, Call: item.Expression, ArrayIndices: indices}
		value = checkArithmetic(r, proc, item, expr)
	} else {
		r.gapWithReason(diagnostic.Unsupported, "compile.array-value-unverified", item.Value.Span, "Array assignment source is outside the checked Long subset")
	}
	if value == nil {
		return
	}
	a := ValueAssignment{Span: item.Span, Target: item.Name, Declaration: local.Name, TargetType: local.Type, Value: item.Value, SourceType: value.typ, expression: value, arrayTarget: access}
	r.ValueAssignments = append(r.ValueAssignments, a)
}

func checkDynamicStringArrayAssignment(r *Result, proc, item, local syntax.Item) {
	access, ok := checkArrayElement(r, proc, item, &syntax.Expression{Kind: syntax.FunctionCallExpression, Site: item.Name, Call: &syntax.Item{Name: item.Name}, ArrayIndices: item.Indices}, local)
	if !ok {
		return
	}
	var value *checkedExpression
	switch item.LiteralKind {
	case syntax.StringExpression:
		if _, valid := decodeStringLiteral(item.Value.Text); valid {
			value = &checkedExpression{kind: syntax.StringExpression, site: item.Value, typ: "String"}
		}
	case 0:
		for _, parameter := range proc.Parameters {
			if strings.EqualFold(parameter.Name.Text, item.Value.Text) && strings.EqualFold(parameter.Type.Text, "String") {
				value = &checkedExpression{kind: syntax.NameExpression, site: item.Value, declaration: parameter.Name, typ: "String"}
				break
			}
		}
		if value == nil {
			if source, found := precedingBasicLocal(proc, item, item.Value.Text); found && strings.EqualFold(source.Type.Text, "String") {
				value = &checkedExpression{kind: syntax.NameExpression, site: item.Value, declaration: source.Name, typ: "String"}
			}
		}
	}
	if value == nil {
		r.gapWithReason(diagnostic.Unsupported, "compile.array-value-unverified", item.Value.Span, "Dynamic String array assignment requires a String literal or preceding String local")
		return
	}
	r.ValueAssignments = append(r.ValueAssignments, ValueAssignment{Span: item.Span, Target: item.Name, Declaration: local.Name, TargetType: local.Type, Value: item.Value, SourceType: "String", expression: value, arrayTarget: access})
}

func normalizeCallArrayCandidates(call *syntax.Item) ([]*syntax.Expression, bool) {
	var result []*syntax.Expression
	for _, a := range call.Arguments {
		if a.Expression != nil {
			result = append(result, a.Expression)
			continue
		}
		if a.Group != nil {
			result = append(result, a.Group)
			continue
		}
		kind := syntax.NameExpression
		if _, ok := smallInteger(a.Value.Text); ok {
			kind = syntax.NumberExpression
		}
		result = append(result, &syntax.Expression{Kind: kind, Site: a.Value})
	}
	return result, len(result) > 0
}

func makeBoundExpression(e *checkedExpression, symbols map[boundID]boundSymbol) (boundValue, bool) {
	return makeBoundOperand(e, symbols, resultContext{})
}

// Match a checked read to the original operand, even when the same name
// appears several times. A lost result ID must never select ordinary storage.
type resultContext struct {
	header      syntax.Atom
	raw         *syntax.Expression
	mode        resultReadMode
	concat      *stringConcatBinding
	position    uint8
	longLocal   *longLocalBinding
	longResult  *resultArithmeticSource
	expected    *checkedExpression
	doubleEntry *doubleBody
}

func makeBoundOperand(e *checkedExpression, symbols map[boundID]boundSymbol, ctx resultContext) (boundValue, bool) {
	if e == nil {
		return boundValue{}, false
	}
	var concatNode stringConcatNode
	if ctx.mode != noResultRead {
		if ctx.raw == nil || ctx.raw.Kind != e.kind || ctx.raw.Site != e.site || ctx.raw.Operator != e.operator {
			return boundValue{}, false
		}
		if ctx.longLocal != nil {
			if !matchesLongLocalOperand(ctx.raw, ctx.expected, e) {
				return boundValue{}, false
			}
			if e.kind == syntax.NameExpression {
				return ctx.longLocal.bindRead(ctx.expected, e, symbols, ctx.mode)
			}
		}
		if ctx.mode == stringChainRoot || ctx.mode == stringResultRoot || ctx.mode == stringResultLeaf {
			if ctx.concat == nil || ctx.position >= ctx.concat.proof.count || !plainChainNode(ctx.raw) {
				return boundValue{}, false
			}
			concatNode = ctx.concat.proof.nodes[ctx.position]
			if !concatNode.matchesChecked(e) || (ctx.raw.Left != nil) != (concatNode.left >= 0) ||
				(ctx.raw.Right != nil) != (concatNode.right >= 0) {
				return boundValue{}, false
			}
			if ctx.mode == stringResultLeaf && e.kind == syntax.NameExpression {
				switch concatNode.role {
				case stringConcatResult:
					return functionResultRead(ctx.raw.Site, ctx.header, concatNode.declaration.typ, "String").bind(symbols, e)
				case stringConcatFormal, stringConcatLocal:
					if ctx.concat.proof.shape == stringLocalFixedWrap {
						return boundValue{}, false
					}
					read := declaredRead{use: concatNode.site, declaration: concatNode.declaration, owner: ctx.concat.owner.id, typ: concatNode.typ}
					return read.bindStorage(symbols, ctx.concat.owner, ctx.concat.proc, 0, e.site, e.declaration, e.typ)
				default:
					return boundValue{}, false
				}
			}
			if ctx.mode == stringResultLeaf && concatNode.role != stringConcatLiteral ||
				ctx.mode != stringResultLeaf && e.kind != syntax.BinaryExpression {
				return boundValue{}, false
			}
		}
		if e.kind == syntax.NameExpression && strings.EqualFold(e.site.Text, ctx.header.Text) {
			if ctx.longResult == nil || ctx.mode != resultOperand || !syntax.IsPlainIdentifier(ctx.raw.Site.Text) {
				return boundValue{}, false
			}
			return functionResultRead(ctx.raw.Site, ctx.longResult.header, ctx.longResult.typ, "Long").bind(symbols, e)
		}
	}
	if e.result != (boundID{}) {
		if entry := ctx.doubleEntry; entry != nil && entry.scope.resultReads && ctx.mode == doubleResultOperand {
			proc := entry.scope.procedure
			return functionResultRead(ctx.raw.Site, proc.Name, proc.Type, "Double").bind(symbols, e)
		}
		return boundValue{}, false
	}
	v := boundValue{site: e.site, typ: e.typ}
	if e.array != nil {
		index, ok := makeBoundExpression(e.array.index, symbols)
		if !ok {
			return boundValue{}, false
		}
		v.array = &boundArrayElement{index: index, lower: e.array.lower, upper: e.array.upper, span: e.array.span, dynamic: e.array.dynamic, variant: e.array.variant, external: e.array.external}
		v.declaration = boundStorage(symbols, e.array.declaration)
		return v, v.declaration != (boundID{})
	}
	switch e.kind {
	case syntax.NumberExpression, syntax.StringExpression, syntax.BooleanExpression, syntax.NullExpression:
	case syntax.NameExpression, syntax.QualifiedNameExpression:
		if entry := ctx.doubleEntry; entry != nil {
			id := boundStorage(symbols, e.declaration)
			symbol := symbols[id]
			want := declaredRead{
				use: e.site, owner: entry.owner, typ: "Double",
				declaration: entry.scope.names[strings.ToLower(e.site.Text)],
			}
			actual := declaredRead{
				use: e.site, owner: symbol.owner, typ: e.typ,
				declaration: longLocalDeclaration{id: id, name: e.declaration, typ: symbol.typ, passing: symbol.passing},
			}
			return want.bind(symbols, actual)
		}
		v.declaration = boundStorage(symbols, e.declaration)
		if v.declaration == (boundID{}) {
			return boundValue{}, false
		}
	case syntax.GroupExpression:
		if ctx.raw != nil {
			ctx.raw = ctx.raw.Left
		}
		if ctx.longLocal != nil {
			ctx.expected = ctx.expected.left
		}
		child, ok := makeBoundOperand(e.left, symbols, ctx)
		if !ok {
			return boundValue{}, false
		}
		v.group = new(child)
	case syntax.UnaryExpression:
		child, ok := makeBoundExpression(e.operand, symbols)
		if !ok {
			return boundValue{}, false
		}
		v.unary = new(child)
		v.unarySpan = e.operator.Span
	case syntax.BinaryExpression, syntax.ComparisonExpression:
		lhs, rhs := resultContext{doubleEntry: ctx.doubleEntry}, resultContext{doubleEntry: ctx.doubleEntry}
		if l, r := ctx.mode.childModes(e.operator.Text); l != noResultRead && e.kind == syntax.BinaryExpression {
			lhs, rhs = ctx, ctx
			lhs.raw, lhs.mode = ctx.raw.Left, l
			rhs.raw, rhs.mode = ctx.raw.Right, r
			lhs.position, rhs.position = uint8(concatNode.left), uint8(concatNode.right)
			if ctx.longLocal != nil {
				lhs.expected, rhs.expected = ctx.expected.left, ctx.expected.right
			}
		} else if ctx.concat != nil || ctx.longLocal != nil {
			return boundValue{}, false
		}
		left, lok := makeBoundOperand(e.left, symbols, lhs)
		right, rok := makeBoundOperand(e.right, symbols, rhs)
		if !lok || !rok {
			return boundValue{}, false
		}
		operandType := e.typ
		if e.kind == syntax.ComparisonExpression {
			operandType = e.operandType
		}
		v.binary = &boundBinary{operator: e.operator, left: left, right: right, leftConversion: letConversion{left.typ, operandType}, rightConversion: letConversion{right.typ, operandType}}
		v.binary.stringComparison = e.stringComparison
	case syntax.FunctionCallExpression:
		if e.call == nil {
			if e.intrinsic == intrinsic.Invalid {
				return boundValue{}, false
			}
			v.intrinsic = e.intrinsic
			if e.arrayBound != nil {
				v.declaration = boundStorage(symbols, e.arrayBound.declaration)
				if v.declaration == (boundID{}) {
					return boundValue{}, false
				}
				v.arrayBound = true
				v.arrayBoundUpper = e.arrayBound.upper
				v.arrayBoundVariant = e.arrayBound.variant
				return v, true
			}
			for _, argument := range e.arguments {
				bound, ok := makeBoundOperand(argument, symbols, resultContext{doubleEntry: ctx.doubleEntry})
				if !ok {
					return boundValue{}, false
				}
				v.arguments = append(v.arguments, bound)
			}
			return v, true
		}
		v.call = makeBoundCall(e.call, symbols, false)
		if v.call == nil || e.typ == "Boolean" && !supportedPrivateBooleanIfCall(v.call, symbols) {
			return boundValue{}, false
		}
	default:
		return boundValue{}, false
	}
	return v, true
}

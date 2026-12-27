package compile

func operationCalls(operation boundOperation) []*boundCall {
	var calls []*boundCall
	walkBoundOperation(operation, func(call *boundCall) { calls = append(calls, call) })
	return calls
}

// Calls and result-read inventory use the same executable expression edges.
// The caller decides whether to descend into structured child operations.
type boundExpressionVisitor struct {
	visitCall  func(*boundCall)
	visitValue func(boundValue)
}

func (visit boundExpressionVisitor) call(c *boundCall) {
	if c == nil {
		return
	}
	if visit.visitCall != nil {
		visit.visitCall(c)
	}
	for _, argument := range c.arguments {
		visit.value(argument.value)
	}
	if c.paramArray != nil {
		for _, argument := range c.paramArray.elements {
			visit.value(argument.value)
		}
	}
}

func (visit boundExpressionVisitor) location(loc boundLocation) {
	if loc.array != nil {
		visit.value(loc.array.index)
	}
}

func (visit boundExpressionVisitor) value(v boundValue) {
	if visit.visitValue != nil {
		visit.visitValue(v)
	}
	visit.call(v.call)
	if v.binary != nil {
		visit.value(v.binary.left)
		visit.value(v.binary.right)
	}
	if v.group != nil {
		visit.value(*v.group)
	}
	if v.unary != nil {
		visit.value(*v.unary)
	}
	if v.array != nil {
		visit.value(v.array.index)
	}
	for _, argument := range v.arguments {
		visit.value(argument)
	}
}

func (visit boundExpressionVisitor) operation(op boundOperation, scanRHS bool, descend func([]boundOperation)) {
	if op.assignment != nil {
		visit.location(op.assignment.target)
		if scanRHS {
			visit.value(op.assignment.value)
		}
	}
	visit.call(op.call)
	if op.branch != nil {
		visit.value(op.branch.condition)
		if descend != nil {
			descend(op.branch.then)
			descend(op.branch.otherwise)
		}
	}
	if op.loop != nil {
		visit.value(op.loop.start.value)
		visit.value(op.loop.limit.value)
		visit.value(op.loop.step.value)
		if descend != nil {
			descend(op.loop.body)
		}
	}
	if op.doWhile != nil {
		visit.value(op.doWhile.condition)
		if descend != nil {
			descend(op.doWhile.body)
		}
	}
}

// The actual call graph retains its source traversal order.
func walkBoundOperation(operation boundOperation, visitCall func(*boundCall)) {
	visit := boundExpressionVisitor{visitCall: visitCall}
	var descend func([]boundOperation)
	descend = func(ops []boundOperation) {
		for _, child := range ops {
			visit.operation(child, true, descend)
		}
	}
	visit.operation(operation, true, descend)
}

package compile

func operationCalls(operation boundOperation) []*boundCall {
	var calls []*boundCall
	walkBoundOperation(operation, func(call *boundCall) { calls = append(calls, call) })
	return calls
}

// walkBoundOperation visits calls in every executable expression child of an
// operation. Keep this traversal aligned with the private Bound IR shape so
// reachability checks cannot omit future nested expression paths.
func walkBoundOperation(operation boundOperation, visitCall func(*boundCall)) {
	var value func(boundValue)
	var call func(*boundCall)
	var location func(boundLocation)
	var operationWalk func(boundOperation)
	call = func(c *boundCall) {
		if c == nil {
			return
		}
		visitCall(c)
		for _, argument := range c.arguments {
			value(argument.value)
		}
		if c.paramArray != nil {
			for _, argument := range c.paramArray.elements {
				value(argument.value)
			}
		}
	}
	location = func(loc boundLocation) {
		if loc.array != nil {
			value(loc.array.index)
		}
	}
	value = func(v boundValue) {
		call(v.call)
		if v.binary != nil {
			value(v.binary.left)
			value(v.binary.right)
		}
		if v.group != nil {
			value(*v.group)
		}
		if v.unary != nil {
			value(*v.unary)
		}
		if v.array != nil {
			value(v.array.index)
		}
		for _, argument := range v.arguments {
			value(argument)
		}
	}
	operationWalk = func(op boundOperation) {
		if op.assignment != nil {
			location(op.assignment.target)
			value(op.assignment.value)
		}
		call(op.call)
		if op.branch != nil {
			value(op.branch.condition)
			for _, child := range op.branch.then {
				operationWalk(child)
			}
			for _, child := range op.branch.otherwise {
				operationWalk(child)
			}
		}
		if op.loop != nil {
			value(op.loop.start.value)
			value(op.loop.limit.value)
			value(op.loop.step.value)
			for _, child := range op.loop.body {
				operationWalk(child)
			}
		}
		if op.doWhile != nil {
			value(op.doWhile.condition)
			for _, child := range op.doWhile.body {
				operationWalk(child)
			}
		}
	}
	operationWalk(operation)
}

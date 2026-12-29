package compile

import (
	"reflect"
	"strings"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

type subtotalScope struct {
	src    source.Snapshot
	array  string
	result string
	names  map[string]string
	mixed  bool
}

func validSubtotalBody(proc syntax.Item) bool {
	scope := subtotalScope{proc.Span.Source(), proc.Parameters[0].Name.Text, proc.Name.Text, map[string]string{}, mixedVariantFormals(proc)}
	reserved := []string{scope.array, scope.result}
	if scope.mixed {
		reserved = append(reserved, proc.Parameters[1].Name.Text)
	}
	for _, name := range reserved {
		key := strings.ToLower(name)
		if !syntax.IsPlainIdentifier(name) || scope.names[key] != "" {
			return false
		}
		scope.names[key] = "reserved"
	}
	_, header := proc.Type.Span.Bounds()
	_, end := proc.Span.Bounds()
	tail := strings.LastIndexByte(scope.src.Text()[:end], '\n') + 1
	if tail <= header || !subtotalWords(scope.src.Text()[tail:end], "End Function") {
		return false
	}
	body := proc.Body
	for len(body) > 0 && body[0].Kind == syntax.Local {
		local := body[0]
		lo, hi := local.Span.Bounds()
		ns, ne := local.Name.Span.Bounds()
		ts, te := local.Type.Span.Bounds()
		key := strings.ToLower(local.Name.Text)
		typ := executionTypeName(local.Type.Text)
		if lo < header || hi > tail || !variantLineGap(scope.src.Text()[header:lo]) ||
			!syntax.IsPlainIdentifier(local.Name.Text) || scope.names[key] != "" || (typ != "Long" && typ != "Double") ||
			!scalarDeclaration(local) || !longLocalToken(scope.src, local.Name, lo, hi) ||
			!longLocalToken(scope.src, local.Type, ne, hi) || !subtotalWords(scope.src.Text()[lo:ns], "Dim") ||
			!subtotalWords(scope.src.Text()[ne:ts], "As") || strings.TrimSpace(scope.src.Text()[te:hi]) != "" {
			return false
		}
		scope.names[key] = typ
		header, body = hi, body[1:]
	}
	resultAssigned := false
	for _, item := range body {
		resultAssigned = resultAssigned || strings.EqualFold(item.Name.Text, proc.Name.Text) &&
			(scope.mixed && doubleResultRHS(proc, item) != nil || !scope.mixed && item.Kind == syntax.Assignment)
	}
	return resultAssigned && scope.statements(body, header, tail, "", false)
}

func subtotalWords(text, words string) bool {
	return strings.EqualFold(strings.Join(strings.Fields(text), " "), words)
}

func (s subtotalScope) statements(items []syntax.Item, from, to int, counter string, conditional bool) bool {
	text := s.src.Text()
	for _, item := range items {
		lo, hi := item.Span.Bounds()
		if item.Span.Source() != s.src || lo < from || hi > to || hi <= lo || !variantLineGap(text[from:lo]) {
			return false
		}
		from = hi
		switch item.Kind {
		case syntax.ForNext:
			if counter != "" || !s.loop(item, lo, hi) {
				return false
			}
		case syntax.BlockIf:
			if counter == "" || conditional || !s.branch(item, lo, hi, counter) {
				return false
			}
		case syntax.Assignment, syntax.ArithmeticAssignment, syntax.ValueAssignment:
			if !s.assignment(item, lo, hi, counter) {
				return false
			}
		default:
			return false
		}
	}
	// The closing token belongs to the caller. All remaining bytes are trivia.
	return variantTrivia(text[from:to])
}

func (s subtotalScope) loop(item syntax.Item, lo, hi int) bool {
	f := item.For
	if f == nil || f.Start == nil || f.Limit == nil || f.Step != nil ||
		s.names[strings.ToLower(item.Name.Text)] != "Long" {
		return false
	}
	text := s.src.Text()
	ns, ne := item.Name.Span.Bounds()
	lowerStart, lowerEnd := f.Start.Site.Span.Bounds()
	upperStart, upperEnd := f.Limit.Site.Span.Bounds()
	nextStart, nextEnd := f.NextSite.Span.Bounds()
	if !longLocalToken(s.src, item.Name, lo, hi) || !longLocalToken(s.src, f.Start.Site, ne, hi) ||
		!longLocalToken(s.src, f.Limit.Site, lowerEnd, hi) ||
		!longLocalToken(s.src, f.NextSite, upperEnd, hi) || !syntax.LineTrivia(text[nextEnd:hi]) ||
		!subtotalWords(text[lo:ns], "For") || strings.TrimSpace(text[ne:lowerStart]) != "=" ||
		!subtotalWords(text[lowerEnd:upperStart], "To") || strings.ContainsAny(text[lo:upperEnd], "\r\n") ||
		!s.bound(f.Start, "LBound") || !s.bound(f.Limit, "UBound") {
		return false
	}
	next := "Next"
	if f.NextName.Span.HasLocation() {
		if !strings.EqualFold(f.NextName.Text, item.Name.Text) {
			return false
		}
		next += " " + f.NextName.Text
	}
	return subtotalWords(f.NextSite.Text, next) && s.statements(item.Body, upperEnd, nextStart, item.Name.Text, false)
}

func (s subtotalScope) branch(item syntax.Item, lo, hi int, counter string) bool {
	if item.ElseIf || item.Condition == nil || !s.elementCall(item.Condition, "IsNumeric", counter) ||
		!longLocalToken(s.src, item.Condition.Site, lo, hi) || !subtotalWords(item.End.Text, "End If") {
		return false
	}
	text := s.src.Text()
	cs, ce := item.Condition.Site.Span.Bounds()
	end, endAfter := item.End.Span.Bounds()
	lineTail := strings.IndexByte(text[ce:hi], '\n')
	if !longLocalToken(s.src, item.End, ce, hi) || endAfter != hi || lineTail < 0 ||
		!subtotalWords(text[lo:cs], "If") || !syntax.KeywordLineTail(text[ce:ce+lineTail], "Then") {
		return false
	}
	if !item.Else.Span.HasLocation() {
		return len(item.Alternative) == 0 && s.statements(item.Body, ce+lineTail, end, counter, true)
	}
	otherwise, after := item.Else.Span.Bounds()
	return longLocalToken(s.src, item.Else, ce+lineTail, end) && subtotalWords(item.Else.Text, "Else") &&
		s.statements(item.Body, ce+lineTail, otherwise, counter, true) &&
		s.statements(item.Alternative, after, end, counter, true)
}

func (s subtotalScope) assignment(item syntax.Item, lo, hi int, counter string) bool {
	if !directScalarAssignment(item) || !longLocalToken(s.src, item.Name, lo, hi) ||
		!longLocalToken(s.src, item.Value, lo, hi) {
		return false
	}
	ns, ne := item.Name.Span.Bounds()
	vs, ve := item.Value.Span.Bounds()
	text := s.src.Text()
	if ne > vs || ve != hi || strings.ContainsAny(text[lo:hi], "\r\n") ||
		!subtotalWords(text[lo:ns], variantLetPrefix(item.Grammar)) || strings.TrimSpace(text[ne:vs]) != "=" {
		return false
	}
	if strings.EqualFold(item.Name.Text, s.result) {
		if counter != "" {
			return false
		}
		if s.mixed {
			// The common Double checker and source verifier own result operands.
			return item.Kind == syntax.Assignment || item.Kind == syntax.ArithmeticAssignment || item.Kind == syntax.ValueAssignment
		}
		return item.Kind == syntax.Assignment && s.names[strings.ToLower(item.Value.Text)] == "Double"
	}
	return item.Kind == syntax.ArithmeticAssignment && s.names[strings.ToLower(item.Name.Text)] == "Double" && item.Arithmetic != nil &&
		item.Arithmetic.Site == item.Value && s.doubleExpression(item.Arithmetic, vs-1, ve+1, counter, true)
}

func (s subtotalScope) doubleExpression(e *syntax.Expression, parentStart, parentEnd int, counter string, requireSum bool) bool {
	if e == nil {
		return false
	}
	lo, hi := e.Site.Span.Bounds()
	if lo < parentStart || hi > parentEnd || (lo == parentStart && hi == parentEnd) ||
		!longLocalToken(s.src, e.Site, lo, hi) {
		return false
	}
	switch e.Kind {
	case syntax.NameExpression:
		return !requireSum && s.names[strings.ToLower(e.Site.Text)] == "Double"
	case syntax.FunctionCallExpression:
		return !requireSum && counter != "" && s.elementCall(e, "CDbl", counter)
	case syntax.GroupExpression:
		if e.Left == nil || !s.doubleExpression(e.Left, lo, hi, counter, requireSum) {
			return false
		}
		start, end := e.Left.Site.Span.Bounds()
		text := s.src.Text()
		return strings.TrimSpace(text[lo:start]) == "(" && strings.TrimSpace(text[end:hi]) == ")"
	case syntax.BinaryExpression:
		if e.Operator.Text != "+" || e.Left == nil || e.Right == nil ||
			!longLocalToken(s.src, e.Operator, lo, hi) {
			return false
		}
		os, oe := e.Operator.Span.Bounds()
		_, leftEnd := e.Left.Site.Span.Bounds()
		rightStart, _ := e.Right.Site.Span.Bounds()
		return leftEnd <= os && oe <= rightStart &&
			s.doubleExpression(e.Left, lo, hi, counter, false) &&
			s.doubleExpression(e.Right, lo, hi, counter, false)
	default:
		return false
	}
}

func (s subtotalScope) call(e *syntax.Expression, name string) *syntax.Item {
	if e == nil || e.Kind != syntax.FunctionCallExpression || e.Call == nil ||
		!strings.EqualFold(e.Call.Name.Text, name) || !variantPositionalArguments(s.src, e.Call, e.Site) {
		return nil
	}
	return e.Call
}

func (s subtotalScope) bound(e *syntax.Expression, name string) bool {
	call := s.call(e, name)
	if call == nil || s.names[strings.ToLower(name)] != "" || len(call.Arguments) > 2 || len(e.ArrayIndices) != 0 &&
		len(e.ArrayIndices) != len(call.Arguments) {
		return false
	}
	for i, arg := range call.Arguments {
		kind, value := syntax.NameExpression, s.array
		if i == 1 {
			kind, value = syntax.NumberExpression, "1"
		}
		if !strings.EqualFold(arg.Value.Text, value) || !subtotalLeaf(arg.Expression, kind, arg.Value, true) ||
			len(e.ArrayIndices) != 0 && !subtotalLeaf(e.ArrayIndices[i], kind, arg.Value, false) {
			return false
		}
	}
	return true
}

func (s subtotalScope) elementCall(e *syntax.Expression, name, counter string) bool {
	call := s.call(e, name)
	if call == nil || s.names[strings.ToLower(name)] != "" || len(call.Arguments) != 1 {
		return false
	}
	arg := call.Arguments[0]
	indexed := arg.Expression
	if indexed == nil || indexed.Site != arg.Value || len(indexed.ArrayIndices) != 1 {
		return false
	}
	read := s.call(indexed, s.array)
	if read == nil || len(read.Arguments) != 1 {
		return false
	}
	index := read.Arguments[0]
	return strings.EqualFold(index.Value.Text, counter) && subtotalLeaf(index.Expression, syntax.NameExpression, index.Value, true) &&
		subtotalLeaf(indexed.ArrayIndices[0], syntax.NameExpression, index.Value, false)
}

func subtotalLeaf(e *syntax.Expression, kind syntax.ExpressionKind, atom syntax.Atom, optional bool) bool {
	if e == nil {
		return optional
	}
	return reflect.DeepEqual(*e, syntax.Expression{Kind: kind, Site: atom}) && e.Site == atom
}

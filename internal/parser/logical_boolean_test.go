package parser

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestLogicalBooleanPrecedenceAndPositionsSurviveDocumentClose(t *testing.T) {
	text := "Option Explicit\nSub Work()\nDim flag As Boolean\nflag = Not (1 < 2) Or 2 < 3 And False\nIf flag And (True Or False) Then\nflag = True\nEnd If\nflag = True Or False Or True\nEnd Sub\n"
	d := parse(t, text)
	m, err := d.Syntax()
	d.Close()
	if err != nil || len(m.Recovery) != 0 || len(m.Items) != 2 {
		t.Fatalf("parse: err=%v recovery=%+v", err, m.Recovery)
	}
	assignment := m.Items[1].Body[1]
	if assignment.Kind != syntax.ComparisonAssignment || assignment.Comparison == nil {
		t.Fatalf("logical assignment not normalized: %+v", assignment)
	}
	e := assignment.Comparison
	if e.Kind != syntax.BinaryExpression || e.Operator.Text != "Or" || e.Left.Kind != syntax.UnaryExpression || e.Right.Kind != syntax.BinaryExpression || e.Right.Operator.Text != "And" {
		t.Fatalf("precedence Not > And > Or lost: %+v", e)
	}
	if e.Left.Left.Kind != syntax.GroupExpression || e.Left.Left.Left.Kind != syntax.ComparisonExpression {
		t.Fatalf("group/comparison structure lost: %+v", e.Left)
	}
	condition := m.Items[1].Body[2].Condition
	if m.Items[1].Body[2].Kind != syntax.BlockIf || condition.Kind != syntax.BinaryExpression || condition.Operator.Text != "And" || condition.Right.Kind != syntax.GroupExpression || condition.Right.Left.Operator.Text != "Or" {
		t.Fatalf("compound If structure lost: %+v", condition)
	}
	leftAssociative := m.Items[1].Body[3].Comparison
	if leftAssociative == nil || leftAssociative.Operator.Text != "Or" || leftAssociative.Left.Kind != syntax.BinaryExpression || leftAssociative.Left.Operator.Text != "Or" || leftAssociative.Right.Kind != syntax.BooleanExpression {
		t.Fatalf("equal-precedence operators should remain left associative: %+v", leftAssociative)
	}
	for _, node := range []*syntax.Expression{e, e.Left, e.Left.Left, e.Left.Left.Left, e.Right, condition, condition.Right, condition.Right.Left} {
		start, end := node.Site.Span.Bounds()
		if node.Site.Span.Source() != m.Source || text[start:end] != node.Site.Text {
			t.Fatalf("lost source snapshot/span for %+v", node)
		}
		if node.Operator.Span.HasLocation() {
			start, end = node.Operator.Span.Bounds()
			if node.Operator.Span.Source() != m.Source || text[start:end] != node.Operator.Text {
				t.Fatalf("lost operator span for %+v", node)
			}
		}
	}
}

func TestMixedComparisonLogicalGroupingComesFromPinnedGrammar(t *testing.T) {
	text := "Option Explicit\nSub Work()\nDim flag As Boolean\nflag = 1 < 2 Or 3 < 4 And 4 < 3\nEnd Sub\n"
	d := parse(t, text)
	m, err := d.Syntax()
	d.Close()
	if err != nil || len(m.Recovery) != 0 || len(m.Items) != 2 {
		t.Fatalf("parse: err=%v recovery=%+v", err, m.Recovery)
	}
	e := m.Items[1].Body[1].Comparison
	if e == nil || e.Kind != syntax.BinaryExpression || !strings.EqualFold(e.Operator.Text, "Or") || e.Left.Kind != syntax.ComparisonExpression || e.Right.Kind != syntax.BinaryExpression || !strings.EqualFold(e.Right.Operator.Text, "And") || e.Right.Left.Kind != syntax.ComparisonExpression || e.Right.Right.Kind != syntax.ComparisonExpression {
		t.Fatalf("grammar grouping A Or (B And C) was not retained: %+v", e)
	}
	for _, node := range []*syntax.Expression{e, e.Left, e.Right, e.Right.Left, e.Right.Right} {
		start, end := node.Site.Span.Bounds()
		if node.Site.Span.Source() != m.Source || text[start:end] != node.Site.Text {
			t.Fatalf("lost source span for %+v: %q", node, text[start:end])
		}
	}
}

package parser

import (
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestFixedArraySyntaxRetainsDeclaratorAndIndexCandidates(t *testing.T) {
	text := "Option Explicit\nFunction F(ByVal i As Long) As Long\nDim a(0 To 4) As Long\na(i) = a(i + 1)\nF = a(i)\nEnd Function\n"
	d := parse(t, text)
	m, err := d.Syntax()
	d.Close()
	if err != nil || len(m.Recovery) != 0 || len(m.Items) != 2 {
		t.Fatalf("syntax: err=%v recovery=%v items=%+v", err, m.Recovery, m.Items)
	}
	body := m.Items[1].Body
	if len(body) != 3 || body[0].Kind != syntax.Local || len(body[0].ArrayDimensions) != 1 || body[0].ArrayDimensions[0].Lower.Text != "0" || body[0].ArrayDimensions[0].Upper.Text != "4" {
		t.Fatalf("array declarator: %+v", body)
	}
	if body[1].Kind != syntax.ValueAssignment || body[1].Name.Text != "a" || len(body[1].Indices) != 1 || body[1].Expression == nil {
		t.Fatalf("indexed Let target: %+v", body[1])
	}
	if body[2].Kind != syntax.ValueAssignment || body[2].Expression == nil || body[2].Expression.Kind != syntax.SimpleValueCall {
		t.Fatalf("indexed read candidate: %+v", body[2])
	}
	if len(body[2].Expression.Arguments) != 1 || body[2].Expression.Arguments[0].Value.Text != "i" {
		t.Fatalf("index argument lost: %+v", body[2].Expression)
	}
}

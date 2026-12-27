package parser

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestUCaseStringCallSyntax(t *testing.T) {
	const text = `Public Function LabelText(ByVal entryValue As String) As String
    Let LabelText = "é:" & uCaSe$(Trim$((" A ") & entryValue))
End Function
`
	doc, err := ParseStandardModule(text)
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	m, err := doc.Syntax()
	if err != nil || len(m.Items) != 1 || len(m.Items[0].Body) != 1 {
		t.Fatalf("syntax=%+v err=%v", m, err)
	}
	rhs := m.Items[0].Body[0].Arithmetic
	if rhs == nil || rhs.Kind != syntax.BinaryExpression || rhs.Right == nil || rhs.Right.Call == nil {
		t.Fatalf("missing right-hand call: %+v", rhs)
	}
	call := rhs.Right.Call
	want := `uCaSe$(Trim$((" A ") & entryValue))`
	start, end := call.Span.Bounds()
	if call.Kind != syntax.SimpleValueCall || call.Name.Text != "uCaSe$" ||
		!call.ArgumentsKnown || len(call.Arguments) != 1 || start != strings.Index(text, want) || text[start:end] != want {
		t.Fatalf("call=%+v", call)
	}
	arg := call.Arguments[0].Expression
	if arg == nil || arg.Call == nil || arg.Call.Name.Text != "Trim$" ||
		len(arg.Call.Arguments) != 1 || arg.Call.Arguments[0].Expression == nil ||
		arg.Call.Arguments[0].Expression.Left.Kind != syntax.GroupExpression {
		t.Fatalf("nested argument=%+v", arg)
	}
}

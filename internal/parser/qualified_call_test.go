package parser

import (
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestQualifiedCallSyntax(t *testing.T) {
	d := parse(t, "Option Explicit\nPrivate Sub Example()\nCall Provider.Work\nEnd Sub\n")
	m, err := d.Syntax()
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	if len(m.Items) != 2 || m.Items[1].Kind != syntax.Sub || len(m.Items[1].Body) != 1 {
		t.Fatalf("unsupported declaration/call: %+v", m.Items)
	}
	call := m.Items[1].Body[0]
	if !m.Items[1].Private || call.Kind != syntax.QualifiedCall || call.Grammar != "call_statement" || call.Name.Text != "Work" || call.Qualifier.Text != "Provider" {
		t.Fatalf("call not detached: %+v", call)
	}
	for _, a := range []syntax.Atom{call.Name, call.Qualifier} {
		start, end := a.Span.Bounds()
		if a.Span.Source() != m.Source || m.Source.Text()[start:end] != a.Text {
			t.Fatalf("detached call atom: %+v", a)
		}
	}
}

func TestSameModuleCallStatementSyntax(t *testing.T) {
	d := parse(t, "Option Explicit\nPrivate Sub Example()\nCall Swap(leftValue, rightValue)\nEnd Sub\n")
	m, err := d.Syntax()
	d.Close()
	if err != nil || len(m.Items) != 2 || len(m.Items[1].Body) != 1 {
		t.Fatalf("same-module call syntax: err=%v items=%+v", err, m.Items)
	}
	call := m.Items[1].Body[0]
	if call.Kind != syntax.QualifiedCall || call.Qualifier.Span.HasLocation() || call.Name.Text != "Swap" || !call.ArgumentsKnown || len(call.Arguments) != 2 {
		t.Fatalf("simple Call statement did not preserve name and actuals: %+v", call)
	}
}

func TestQualifiedCallSyntaxCoverage(t *testing.T) {
	for _, statement := range []string{
		"Provider.Work",
		"Provider.Work 1", "Call Provider.Work 1", "Call Provider.Work.Other",
		"Call Provider!Work", "Call Provider .Work", "Call Provider. Work",
		"Call [Provider].Work", "Call Provider.[Work]", "Call Provider.Work%", "Call Provider%.Work",
		"Call Next.Work", "Call Provider.Next", "Call 日本語.Work",
		"Call Provider.Work : Call Provider.Work", "Call Provider.Work Call Provider.Work",
		"Call Provider. _\nWork", "Call Provider.Work _\n()",
	} {
		t.Run(statement, func(t *testing.T) {
			d := parse(t, "Option Explicit\nSub Example()\n"+statement+"\nEnd Sub\n")
			m, err := d.Syntax()
			if err != nil {
				t.Fatal(err)
			}
			d.Close()
			for _, proc := range m.Items {
				for _, item := range proc.Body {
					if item.Kind == syntax.QualifiedCall {
						t.Fatalf("unsupported form normalized: %+v", item)
					}
				}
			}
		})
	}
}

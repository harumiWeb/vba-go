package parser

import (
	"errors"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

func TestDetachedSyntax(t *testing.T) {
	d := parse(t, "Option Explicit\nPublic Sub Example()\nDim value As Long\nvalue = 1\nEnd Sub\n")
	m, err := d.Syntax()
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	if len(m.Items) != 2 || m.Items[0].Kind != syntax.Explicit || m.Items[1].Kind != syntax.Sub {
		t.Fatalf("%+v", m)
	}
	p := m.Items[1]
	if len(p.Body) != 2 || p.Body[0].Kind != syntax.Local || p.Body[1].Kind != syntax.Assignment {
		t.Fatalf("%+v", p)
	}
	for _, a := range []syntax.Atom{p.Name, p.Body[0].Name, p.Body[0].Type, p.Body[1].Name, p.Body[1].Value} {
		start, end := a.Span.Bounds()
		if !a.Span.HasLocation() || a.Span.Source() != m.Source || m.Source.Text()[start:end] != a.Text {
			t.Fatalf("detached atom %+v", a)
		}
	}
	if _, err := d.Syntax(); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed syntax: %v", err)
	}
}

func TestNullLiteralAssignmentSyntax(t *testing.T) {
	d := parse(t, "Option Explicit\nPublic Function Probe(ByVal unused As Long) As Long\nDim value As Variant\nvalue = Null\nEnd Function\n")
	m, err := d.Syntax()
	if err != nil {
		t.Fatal(err)
	}
	assignment := m.Items[1].Body[1]
	if assignment.Kind != syntax.Assignment || assignment.LiteralKind != syntax.NullExpression || assignment.Value.Text != "Null" || !assignment.Value.Span.HasLocation() {
		t.Fatalf("Null assignment was not preserved as a located literal: %+v", assignment)
	}
}

func TestContinuedCommentBoundarySurvivesClose(t *testing.T) {
	for _, text := range []string{
		"Option Explicit\nSub Example()\n' continued _\nDim x As Long\nEnd Sub\n",
		"Option Explicit\r\nSub Example()\r\nRem continued _\r\nDim x As Long\r\nEnd Sub\r\n",
	} {
		d := parse(t, text)
		m, err := d.Syntax()
		if err != nil {
			t.Fatal(err)
		}
		d.Close()
		if len(m.Items) != 1 || m.Items[0].Kind != syntax.Unknown || m.Items[0].Grammar != "unverified-comment-continuation" {
			t.Fatalf("boundary was dropped: %+v", m)
		}
		span := m.Items[0].Span
		start, end := span.Bounds()
		wantStart := strings.Index(text, "' continued")
		if wantStart < 0 {
			wantStart = strings.Index(text, "Rem continued")
		}
		if span.Source() != m.Source || start != wantStart || !strings.Contains(m.Source.Text()[start:end], "continued _") {
			t.Fatalf("lost boundary position: %+v", span)
		}
	}
}

func TestCleanCSTDoesNotBypassLayoutCoverage(t *testing.T) {
	d := parse(t, "Option Explicit\nSub Example()\nDim value As Long Dim VALUE As Long\nEnd Sub\n")
	if err := d.Read(func(root *sitter.Node, _ string) {
		if root.HasError() {
			t.Fatalf("pinned grammar observation changed: %s", root.ToSexp())
		}
	}); err != nil {
		t.Fatal(err)
	}
	m, err := d.Syntax()
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	if len(m.Recovery) != 0 || len(m.Items) != 2 || len(m.Items[1].Body) != 1 || m.Items[1].Body[0].Kind != syntax.Unknown {
		t.Fatalf("clean CST must preserve unchecked layout: %+v", m)
	}
}

func TestRecoveryIsNotNormalizedAsAName(t *testing.T) {
	d := parse(t, "Option Explicit\nSub Example()\nDim value As Long\nvalue =\nEnd Sub\n")
	m, err := d.Syntax()
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	if len(m.Recovery) == 0 || m.Items[1].Kind != syntax.Unknown {
		t.Fatalf("%+v", m)
	}
	for _, r := range m.Recovery {
		if r.Span.Source() != m.Source {
			t.Fatal("recovery snapshot lost")
		}
	}
}

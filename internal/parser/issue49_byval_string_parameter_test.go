package parser

import (
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestIssue49InternalByValStringFunctionSignature(t *testing.T) {
	for _, tc := range []struct {
		name, header string
		wantKind     syntax.Kind
	}{
		{"private", "Private Function Measure(ByVal value As String) As Long", syntax.Function},
		{"public", "Public Function Measure(ByVal value As String) As Long", syntax.Function},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := parse(t, "Option Explicit\n"+tc.header+"\nMeasure = 1\nEnd Function\n")
			module, err := doc.Syntax()
			doc.Close()
			if err != nil || len(module.Recovery) != 0 || len(module.Items) != 2 || module.Items[1].Kind != tc.wantKind || len(module.Items[1].Parameters) != 1 {
				t.Fatalf("signature normalization = %+v, %v; want one supported String formal", module, err)
			}
			formal := module.Items[1].Parameters[0]
			if formal.PassingMode != syntax.ByVal || formal.Type.Text != "String" || module.Items[1].Type.Text != "Long" {
				t.Fatalf("normalized formal/result = %+v / %+v", formal, module.Items[1].Type)
			}
		})
	}
}

func TestIssue49UnsupportedStringFunctionSignaturesRemainUnknown(t *testing.T) {
	for _, header := range []string{
		"Private Function Measure(value As String) As Long",
		"Private Function Measure(ByRef value As String) As Long",
		"Private Function Measure(Optional ByVal value As String = 1) As Long",
		"Private Function Measure(ByVal count As Long, ByVal value As String) As Long",
	} {
		t.Run(header, func(t *testing.T) {
			doc := parse(t, "Option Explicit\n"+header+"\nEnd Function\n")
			module, err := doc.Syntax()
			doc.Close()
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range module.Items {
				if item.Kind == syntax.Function {
					t.Fatalf("out-of-scope String signature normalized as supported: %+v", item)
				}
			}
		})
	}
}

// Issue 70 supersedes the former rejection of this ordered mixed signature.
func TestIssue70PrivateByValStringLongFunctionSignature(t *testing.T) {
	const input = "Option Explicit\nPrivate Function Measure(ByVal value As String, ByVal count As Long) As Long\nEnd Function\n"
	doc := parse(t, input)
	module, err := doc.Syntax()
	doc.Close()
	if err != nil || len(module.Recovery) != 0 || len(module.Items) != 2 {
		t.Fatalf("normalization = %+v, %v", module, err)
	}
	if module.Source.Text() != input {
		t.Fatalf("module source after Close = %q, want %q", module.Source.Text(), input)
	}
	proc := module.Items[1]
	if proc.Kind != syntax.Function || !proc.Private || proc.Name.Text != "Measure" || proc.Type.Text != "Long" || len(proc.Parameters) != 2 {
		t.Fatalf("mixed signature = %+v", proc)
	}
	for i, want := range []struct{ name, typ string }{
		{"value", "String"},
		{"count", "Long"},
	} {
		formal := proc.Parameters[i]
		if formal.PassingMode != syntax.ByVal || formal.Name.Text != want.name || formal.Type.Text != want.typ {
			t.Errorf("formal %d = %+v, want ByVal %s As %s", i+1, formal, want.name, want.typ)
		}
	}
	for _, tc := range []struct {
		name       string
		span       source.Span
		start, end int
	}{
		{"procedure name", proc.Name.Span, 33, 40},
		{"result type", proc.Type.Span, 88, 92},
		{"first formal", proc.Parameters[0].Span, 41, 62},
		{"first formal name", proc.Parameters[0].Name.Span, 47, 52},
		{"first formal type", proc.Parameters[0].Type.Span, 56, 62},
		{"second formal", proc.Parameters[1].Span, 64, 83},
		{"second formal name", proc.Parameters[1].Name.Span, 70, 75},
		{"second formal type", proc.Parameters[1].Type.Span, 79, 83},
	} {
		want, err := module.Source.Span(tc.start, tc.end)
		if err != nil {
			t.Fatal(err)
		}
		if tc.span != want {
			start, end := tc.span.Bounds()
			t.Errorf("%s span = [%d,%d), same source = %t, want [%d,%d) in module source", tc.name, start, end, tc.span.Source() == module.Source, tc.start, tc.end)
		}
	}
}

// Issue 65 supersedes only the former Private String-result rejection.
func TestIssue65PrivateStringResultSignature(t *testing.T) {
	doc := parse(t, "Option Explicit\nPrivate Function Measure(ByVal value As String) As String\nMeasure = value\nEnd Function\n")
	module, err := doc.Syntax()
	doc.Close()
	if err != nil || len(module.Recovery) != 0 || len(module.Items) != 2 {
		t.Fatalf("normalization: %+v, %v", module, err)
	}
	proc := module.Items[1]
	if proc.Kind != syntax.Function || !proc.Private || proc.Type.Text != "String" || len(proc.Parameters) != 1 || proc.Parameters[0].PassingMode != syntax.ByVal || proc.Parameters[0].Type.Text != "String" {
		t.Fatalf("signature = %+v", proc)
	}
}

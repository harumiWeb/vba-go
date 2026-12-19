package parser

import (
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestIssue61PrivateBooleanStringFormalNormalization(t *testing.T) {
	for _, tc := range []struct {
		name, declaration string
		want              bool
	}{
		{"private-valid", "Private Function F(ByVal token As String) As Boolean", true},
		{"public-remains-outside-slice", "Public Function F(ByVal token As String) As Boolean", false},
		{"byref", "Private Function F(ByRef token As String) As Boolean", false},
		{"optional", "Private Function F(Optional ByVal token As String) As Boolean", false},
		{"array", "Private Function F(ByVal token() As String) As Boolean", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := parse(t, "Option Explicit\n"+tc.declaration+"\nF = True\nEnd Function\n")
			module, err := doc.Syntax()
			doc.Close()
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, item := range module.Items {
				if item.Name.Text == "F" {
					found = item.Kind == syntax.Function && item.Private && len(item.Parameters) == 1 && item.Parameters[0].PassingMode == syntax.ByVal && item.Parameters[0].Type.Text == "String" && item.Type.Text == "Boolean"
				}
			}
			if found != tc.want {
				t.Fatalf("normalized helper = %t, want %t; items=%+v", found, tc.want, module.Items)
			}
		})
	}
}

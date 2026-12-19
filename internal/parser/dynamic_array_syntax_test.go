package parser

import (
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

func TestDynamicArraySyntaxRetainsNarrowCSTAndSpans(t *testing.T) {
	const text = "Option Explicit\nPublic Function Probe(ByVal i As Long) As Long\nDim a() As String\nReDim a(-1 To 2)\na(i) = 1\nProbe = a(i)\nEnd Function\n"
	d := parse(t, text)
	defer d.Close()

	module, err := d.Syntax()
	if err != nil || len(module.Recovery) != 0 || len(module.Items) != 2 {
		t.Fatalf("DA01 parse/syntax: err=%v recovery=%v items=%+v", err, module.Recovery, module.Items)
	}
	body := module.Items[1].Body
	if len(body) != 4 {
		t.Fatalf("DA01 body shape: %+v", body)
	}
	declaration := body[0]
	if declaration.Kind != syntax.Local || !declaration.DynamicArrayDeclaration ||
		declaration.Name.Text != "a" || declaration.Type.Text != "String" || declaration.ArrayBounds.Text != "()" ||
		len(declaration.ArrayDimensions) != 0 || declaration.Grammar != "variable_declaration" {
		t.Fatalf("DA01 dynamic declaration marker or compile-safe kind: %+v", declaration)
	}
	assertSyntaxSpan(t, text, declaration.Span, "Dim a() As String")
	assertSyntaxSpan(t, text, declaration.Name.Span, "a")
	assertSyntaxSpan(t, text, declaration.Type.Span, "String")
	assertSyntaxSpan(t, text, declaration.ArrayBounds.Span, "()")

	redim := body[1]
	if redim.Kind != syntax.ReDim || redim.Preserve || redim.DynamicArrayDeclaration || redim.Name.Text != "a" ||
		len(redim.ArrayDimensions) != 1 || redim.ArrayDimensions[0].Lower.Text != "-1" || redim.ArrayDimensions[0].Upper.Text != "2" || redim.Grammar != "redim_statement" {
		t.Fatalf("DA02 ReDim syntax: %+v", redim)
	}
	assertSyntaxSpan(t, text, redim.Span, "ReDim a(-1 To 2)")

	write := body[2]
	if write.Kind != syntax.Assignment || write.Name.Text != "a" || len(write.Indices) != 1 ||
		write.Indices[0].Kind != syntax.NameExpression || write.Indices[0].Site.Text != "i" {
		t.Fatalf("DA03 indexed write candidate: %+v", write)
	}
	assertSyntaxSpan(t, text, write.ArrayAccessSpan, "a(i)")
	read := body[3]
	if read.Kind != syntax.ValueAssignment || read.Expression == nil || read.Expression.Kind != syntax.SimpleValueCall ||
		read.Expression.Name.Text != "a" || len(read.Expression.Arguments) != 1 || read.Expression.Arguments[0].Value.Text != "i" {
		t.Fatalf("DA04 indexed read candidate: %+v", read)
	}
	assertSyntaxSpan(t, text, read.Value.Span, "a(i)")

	err = d.Read(func(root *sitter.Node, source string) {
		if root.HasError() || root.IsMissing() {
			t.Fatalf("DA05 pinned grammar recovered: %s", root.ToSexp())
		}
		declarator := findNode(root, "variable_declarator")
		if declarator == nil {
			t.Fatal("DA05 missing variable_declarator")
		}
		name, bounds, typ := declarator.ChildByFieldName("name"), declarator.ChildByFieldName("bounds"), declarator.ChildByFieldName("type")
		assertCSTNode(t, source, declarator, "variable_declarator", 67, 80, "a() As String")
		assertCSTNode(t, source, name, "identifier", 67, 68, "a")
		assertCSTNode(t, source, bounds, "array_bounds", 68, 70, "()")
		assertCSTNode(t, source, typ, "as_type_clause", 71, 80, "As String")
		if bounds.ChildCount() != 2 || bounds.NamedChildCount() != 0 || bounds.Child(0).Kind() != "(" || bounds.Child(1).Kind() != ")" {
			t.Fatalf("DA05 empty bounds CST changed: %s", bounds.ToSexp())
		}

		redimNode := findNode(root, "redim_statement")
		if redimNode == nil || redimNode.NamedChildCount() != 1 {
			t.Fatalf("DA06 missing or changed redim_statement: %s", root.ToSexp())
		}
		redimDeclarator := redimNode.NamedChild(0)
		redimName := redimDeclarator.ChildByFieldName("name")
		redimBounds := findDirectChild(redimDeclarator, "array_bounds")
		if redimBounds == nil || redimBounds.NamedChildCount() != 1 {
			t.Fatalf("DA06 missing or changed ReDim bounds: %s", redimDeclarator.ToSexp())
		}
		bound := redimBounds.NamedChild(0)
		lower, upper := bound.ChildByFieldName("lower"), bound.ChildByFieldName("upper")
		assertCSTNode(t, source, redimNode, "redim_statement", 81, 97, "ReDim a(-1 To 2)")
		assertCSTNode(t, source, redimDeclarator, "redim_declarator", 87, 97, "a(-1 To 2)")
		assertCSTNode(t, source, redimName, "identifier", 87, 88, "a")
		assertCSTNode(t, source, redimBounds, "array_bounds", 88, 97, "(-1 To 2)")
		assertCSTNode(t, source, bound, "array_bound", 89, 96, "-1 To 2")
		assertCSTNode(t, source, lower, "number_literal", 89, 91, "-1")
		assertCSTNode(t, source, upper, "number_literal", 95, 96, "2")

		writeNode := findNode(root, "call_statement")
		writeName, writeArguments := writeNode.ChildByFieldName("callee"), writeNode.ChildByFieldName("arguments")
		assertCSTNode(t, source, writeNode, "call_statement", 98, 106, "a(i) = 1")
		assertCSTNode(t, source, writeName, "identifier", 98, 99, "a")
		assertCSTNode(t, source, writeArguments, "unparenthesized_argument_list", 99, 106, "(i) = 1")

		readNode := findNode(root, "call_expression")
		assertCSTNode(t, source, readNode, "call_expression", 115, 119, "a(i)")
		assertCSTNode(t, source, readNode.ChildByFieldName("function"), "identifier", 115, 116, "a")
		assertCSTNode(t, source, readNode.ChildByFieldName("arguments"), "argument_list", 116, 119, "(i)")
	})
	if err != nil {
		t.Fatal(err)
	}
	assertDynamicArrayMarkersStayNarrow(t)
}

func TestDynamicArraySyntaxKeepsFixedArrayDistinct(t *testing.T) {
	const text = "Option Explicit\nSub Fixed()\nDim a(0 To 2) As String\nEnd Sub\n"
	d := parse(t, text)
	defer d.Close()
	module, err := d.Syntax()
	if err != nil || len(module.Items) != 2 || len(module.Items[1].Body) != 1 {
		t.Fatalf("fixed syntax: err=%v items=%+v", err, module.Items)
	}
	fixed := module.Items[1].Body[0]
	if fixed.Kind != syntax.Local || fixed.DynamicArrayDeclaration ||
		len(fixed.ArrayDimensions) != 1 || fixed.ArrayDimensions[0].Lower.Text != "0" || fixed.ArrayDimensions[0].Upper.Text != "2" {
		t.Fatalf("fixed array collapsed into empty-bound dynamic shape: %+v", fixed)
	}
}

func assertDynamicArrayMarkersStayNarrow(t *testing.T) {
	t.Helper()
	for _, tc := range []struct {
		name, declaration, redim string
		declarationMarker        bool
	}{
		{name: "other element type", declaration: "Dim a() As Long", redim: "ReDim a(-1 To 2)"},
		{name: "implicit lower", declaration: "Dim a() As String", redim: "ReDim a(2)", declarationMarker: true},
		{name: "preserve", declaration: "Dim a() As String", redim: "ReDim Preserve a(-1 To 2)", declarationMarker: true},
		{name: "multiple targets", declaration: "Dim a() As String", redim: "ReDim a(-1 To 2), b(0 To 1)", declarationMarker: true},
		{name: "expression bounds", declaration: "Dim a() As String", redim: "ReDim a(-1 To upper)", declarationMarker: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := "Option Explicit\nSub Probe()\n" + tc.declaration + "\n" + tc.redim + "\nEnd Sub\n"
			d := parse(t, text)
			defer d.Close()
			module, err := d.Syntax()
			if err != nil || len(module.Items) != 2 || len(module.Items[1].Body) != 2 {
				t.Fatalf("out-of-scope syntax must remain retained as unknown: err=%v items=%+v", err, module.Items)
			}
			declaration, redim := module.Items[1].Body[0], module.Items[1].Body[1]
			wantDeclarationKind, wantRedimKind := syntax.Unknown, syntax.Unknown
			if tc.declarationMarker {
				wantDeclarationKind = syntax.Local
			}
			if tc.name == "other element type" || tc.name == "preserve" {
				wantRedimKind = syntax.ReDim
			}
			if declaration.DynamicArrayDeclaration != tc.declarationMarker || declaration.Kind != wantDeclarationKind || redim.Kind != wantRedimKind ||
				(wantRedimKind == syntax.Unknown && redim.Name.Text != "") || (tc.name == "preserve" && !redim.Preserve) {
				t.Fatalf("out-of-scope form was promoted: declaration=%+v redim=%+v", declaration, redim)
			}
		})
	}
}

func TestDynamicArrayReDimPreserveCSTSpanBoundary(t *testing.T) {
	redim := parseRedimObservation(t, "ReDim a(-1 To 2)", false, "")
	preserve := parseRedimObservation(t, "ReDim Preserve a(-1 To 2)", true, "Preserve")
	mixedCase := parseRedimObservation(t, "rEdIm pReSeRvE a(-1 To 2)", true, "pReSeRvE")
	for _, observation := range []redimObservation{redim, preserve, mixedCase} {
		wantStatementChildren := []string{"redim_declarator"}
		if observation.preserve.kind != "" {
			wantStatementChildren = []string{"preserve_modifier", "redim_declarator"}
			if !observation.preserve.named {
				t.Fatalf("DA07 Preserve field must be named: %+v", observation.preserve)
			}
		}
		if len(observation.statementChildren) != len(wantStatementChildren) {
			t.Fatalf("DA07 ReDim children changed: %+v", observation.statementChildren)
		}
		for i, child := range observation.statementChildren {
			if child.kind != wantStatementChildren[i] || !child.named {
				t.Fatalf("DA07 ReDim child %d = %+v, want named %s", i, child, wantStatementChildren[i])
			}
		}
		if len(observation.declaratorChildren) != 2 || observation.declaratorChildren[0].kind != "identifier" || !observation.declaratorChildren[0].named ||
			observation.declaratorChildren[1].kind != "array_bounds" || !observation.declaratorChildren[1].named ||
			len(observation.boundsChildren) != 3 || observation.boundsChildren[0].kind != "(" || observation.boundsChildren[0].named ||
			observation.boundsChildren[1].kind != "array_bound" || !observation.boundsChildren[1].named ||
			observation.boundsChildren[2].kind != ")" || observation.boundsChildren[2].named {
			t.Fatalf("DA07 ReDim declarator/bounds CST changed: %+v", observation)
		}
		if observation.name.kind != "identifier" || !observation.name.named || observation.name.text != "a" ||
			observation.lower.kind != "number_literal" || !observation.lower.named || observation.lower.text != "-1" ||
			observation.upper.kind != "number_literal" || !observation.upper.named || observation.upper.text != "2" ||
			observation.declaratorBoundsFieldPresent {
			t.Fatalf("DA07 declarator fields changed: %+v", observation)
		}
		start, end := observation.normalized.Span.Bounds()
		if observation.normalized.Kind != syntax.ReDim || observation.normalized.Preserve != (observation.preserve.kind != "") || observation.normalized.Grammar != "redim_statement" ||
			observation.normalized.Span.Source() != observation.source || start != int(observation.statement.start) ||
			end != int(observation.statement.end) || observation.source.Text()[start:end] != observation.statement.text ||
			observation.declarator.text != "a(-1 To 2)" {
			t.Fatalf("DA07 normalized source-relative span / Preserve boundary changed: %+v", observation)
		}
	}
	if redim.preserve.kind != "" {
		t.Fatalf("DA07 ordinary ReDim unexpectedly has preserve field: %+v", redim.preserve)
	}
	for _, observation := range []redimObservation{preserve, mixedCase} {
		if observation.preserve.kind != "preserve_modifier" {
			t.Fatalf("DA07 missing preserve_modifier field: %+v", observation.preserve)
		}
		assertSpan(t, observation.preserve, 52, 60, observation.preserveText)
	}
	assertSpan(t, redim.statement, 46, 62, "ReDim a(-1 To 2)")
	assertSpan(t, preserve.statement, 46, 71, "ReDim Preserve a(-1 To 2)")
	assertSpan(t, mixedCase.statement, 46, 71, "rEdIm pReSeRvE a(-1 To 2)")
	assertSpan(t, redim.declarator, 52, 62, "a(-1 To 2)")
	assertSpan(t, preserve.declarator, 61, 71, "a(-1 To 2)")
	assertSpan(t, mixedCase.declarator, 61, 71, "a(-1 To 2)")
	assertSpan(t, redim.name, 52, 53, "a")
	assertSpan(t, preserve.name, 61, 62, "a")
	assertSpan(t, mixedCase.name, 61, 62, "a")
	assertSpan(t, redim.lower, 54, 56, "-1")
	assertSpan(t, preserve.lower, 63, 65, "-1")
	assertSpan(t, mixedCase.lower, 63, 65, "-1")
	assertSpan(t, redim.upper, 60, 61, "2")
	assertSpan(t, preserve.upper, 69, 70, "2")
	assertSpan(t, mixedCase.upper, 69, 70, "2")
}

type cstNodeShape struct {
	kind       string
	text       string
	start, end uint
	named      bool
}

type redimObservation struct {
	source                       source.Snapshot
	statement, declarator        cstNodeShape
	statementChildren            []cstNodeShape
	declaratorChildren           []cstNodeShape
	boundsChildren               []cstNodeShape
	name, lower, upper, preserve cstNodeShape
	preserveText                 string
	declaratorBoundsFieldPresent bool
	normalized                   syntax.Item
}

func parseRedimObservation(t *testing.T, statement string, wantPreserve bool, preserveText string) redimObservation {
	t.Helper()
	text := "Option Explicit\nSub Probe()\nDim a() As String\n" + statement + "\nEnd Sub\n"
	d := parse(t, text)
	defer d.Close()
	module, err := d.Syntax()
	if err != nil || len(module.Recovery) != 0 || len(module.Items) != 2 || len(module.Items[1].Body) != 2 {
		t.Fatalf("DA07 ReDim syntax: err=%v recovery=%v items=%+v", err, module.Recovery, module.Items)
	}
	observation := redimObservation{source: module.Source, normalized: module.Items[1].Body[1], preserveText: preserveText}
	if err := d.Read(func(root *sitter.Node, sourceText string) {
		redim := findNode(root, "redim_statement")
		if redim == nil || redim.HasError() || redim.IsMissing() {
			t.Fatalf("unexpected ReDim shape for %q: %s", statement, root.ToSexp())
		}
		observation.preserve = nodeShape(redim.ChildByFieldName("preserve"), sourceText)
		if (observation.preserve.kind != "") != wantPreserve {
			t.Fatalf("unexpected Preserve field for %q: %s", statement, root.ToSexp())
		}
		declarator := findDirectChild(redim, "redim_declarator")
		if declarator == nil {
			t.Fatalf("missing ReDim declarator for %q: %s", statement, redim.ToSexp())
		}
		bounds := findDirectChild(declarator, "array_bounds")
		if bounds == nil || bounds.NamedChildCount() != 1 {
			t.Fatalf("unexpected ReDim bounds for %q: %s", statement, declarator.ToSexp())
		}
		bound := bounds.NamedChild(0)
		observation.statement = nodeShape(redim, sourceText)
		observation.statementChildren = childShapes(redim, sourceText)
		observation.declarator = nodeShape(declarator, sourceText)
		observation.declaratorChildren = childShapes(declarator, sourceText)
		observation.boundsChildren = childShapes(bounds, sourceText)
		observation.name = nodeShape(declarator.ChildByFieldName("name"), sourceText)
		observation.lower = nodeShape(bound.ChildByFieldName("lower"), sourceText)
		observation.upper = nodeShape(bound.ChildByFieldName("upper"), sourceText)
		observation.declaratorBoundsFieldPresent = declarator.ChildByFieldName("bounds") != nil
	}); err != nil {
		t.Fatal(err)
	}
	return observation
}

func nodeShape(node *sitter.Node, text string) cstNodeShape {
	if node == nil {
		return cstNodeShape{}
	}
	return cstNodeShape{kind: node.Kind(), text: text[node.StartByte():node.EndByte()], start: node.StartByte(), end: node.EndByte(), named: node.IsNamed()}
}

func childShapes(node *sitter.Node, text string) []cstNodeShape {
	children := make([]cstNodeShape, 0, node.ChildCount())
	for i := range node.ChildCount() {
		children = append(children, nodeShape(node.Child(i), text))
	}
	return children
}

func assertSpan(t *testing.T, node cstNodeShape, start, end uint, text string) {
	t.Helper()
	if node.start != start || node.end != end || node.text != text {
		t.Fatalf("CST span = [%d,%d) %q, want [%d,%d) %q", node.start, node.end, node.text, start, end, text)
	}
}

func assertSyntaxSpan(t *testing.T, text string, span source.Span, want string) {
	t.Helper()
	start, end := span.Bounds()
	if !span.HasLocation() || span.Source().Text() != text || text[start:end] != want {
		t.Fatalf("syntax span = [%d,%d) %q, want %q", start, end, text[start:end], want)
	}
}

func assertCSTNode(t *testing.T, text string, node *sitter.Node, kind string, start, end uint, want string) {
	t.Helper()
	if node == nil || node.Kind() != kind || node.StartByte() != start || node.EndByte() != end || text[node.StartByte():node.EndByte()] != want {
		t.Fatalf("CST node %s = %+v, want %s [%d,%d) %q", kind, node, kind, start, end, want)
	}
}

func findNode(root *sitter.Node, kind string) *sitter.Node {
	if root.Kind() == kind {
		return root
	}
	for i := range root.ChildCount() {
		if found := findNode(root.Child(i), kind); found != nil {
			return found
		}
	}
	return nil
}

func findDirectChild(root *sitter.Node, kind string) *sitter.Node {
	for i := range root.ChildCount() {
		if child := root.Child(i); child.Kind() == kind {
			return child
		}
	}
	return nil
}

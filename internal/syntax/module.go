// Package syntax holds the small, Go-owned syntax needed by the first internal
// compile experiment. It is not an executable IR or a public syntax contract.
package syntax

import (
	"strings"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/source"
)

// LineTrivia recognizes a blank remainder or a comment after a known token
// boundary. Callers supply a single physical line, never an expression.
func LineTrivia(text string) bool {
	if strings.ContainsAny(strings.TrimSuffix(text, "\r"), "\r\n") {
		return false
	}
	text = strings.TrimSpace(text)
	return text == "" || strings.HasPrefix(text, "'") || strings.EqualFold(text, "Rem") ||
		len(text) > 3 && strings.EqualFold(text[:3], "Rem") && strings.ContainsRune(" \t", rune(text[3]))
}

// KeywordLineTail checks one known keyword followed by line trivia.
func KeywordLineTail(text, keyword string) bool {
	text = strings.TrimLeft(text, " \t")
	return len(text) >= len(keyword) && strings.EqualFold(text[:len(keyword)], keyword) &&
		(len(text) == len(keyword) || strings.ContainsRune(" \t\r'", rune(text[len(keyword)]))) &&
		LineTrivia(text[len(keyword):])
}

type Kind uint8

const (
	Unknown Kind = iota
	Explicit
	Sub
	Local
	Assignment
	QualifiedCall
	Function
	ValueAssignment
	QualifiedValueCall
	Label
	GoTo
	ArithmeticAssignment
	SimpleValueCall
	BlockIf
	ComparisonAssignment
	ForNext
	DoWhile
	ModuleVariable
	ExitSub
	ExitFunction
	ExitFor
	ExitDo
	DoUntil
	ReDim
	SingleCase
)

// Atom preserves exact spelling and snapshot identity, without native nodes.
type Atom struct {
	Text string
	Span source.Span
}

// Argument retains source order and distinct label/value locations. An empty
// Label denotes a positional argument; parameter association belongs to binding.
type Argument struct {
	Label, Value Atom
	Omitted      Atom        // Comma ending an explicitly empty positional slot; no value or label.
	Group        *Expression // Individual parentheses only, never the argument-list delimiters.
	Expression   *Expression // Checked grammar shape when the actual is an arithmetic expression.
}

// ArrayBound is one declarator-time fixed dimension. Expressions are retained
// as source atoms and are classified by binding, never evaluated by parsing.
type ArrayBound struct{ Lower, Upper Atom }

// PassingMode is an effective mechanism, independently of an explicit token.
type PassingMode uint8

const (
	UnknownPassingMode PassingMode = iota
	ByVal
	ByRef
)

// Item is a deliberately limited normalized statement/declaration. Unknown
// retains its location and grammar identity; it must never be silently dropped.
type Item struct {
	Kind                    Kind
	Span                    source.Span
	Name, Type, Value       Atom
	Qualifier               Atom
	Member                  Atom // Exact member token of a qualified assignment target.
	Private                 bool
	Parameters              []Item // Limited Long/explicit trailing ParamArray signature; Optional needs ByVal/default.
	PassingMode             PassingMode
	Passing                 Atom // Empty for implicit ByRef, otherwise the original modifier.
	Optional                Atom // Empty for required; Value retains the declared default token.
	ParamArray              Atom // Explicit modifier; not an implicit ByRef parameter.
	ArrayBounds             Atom // Original empty bounds "()" for ParamArray or an unallocated local array; no array value.
	ArrayDimensions         []ArrayBound
	DynamicArrayDeclaration bool // Empty () local declaration; still non-executable syntax.
	Preserve                bool // ReDim Preserve modifier, retained so unsupported forms cannot execute.
	Arguments               []Argument
	ArgumentsKnown          bool // Complete supported shape, independently of name lookup.
	Body                    []Item
	Alternative             []Item
	Condition               *Expression
	Case                    *StringCase
	Else, End               Atom // Exact structural sites for a block If or Select.
	ElseIf                  bool // Synthetic nested If retaining one source ElseIf clause.
	Grammar                 string
	Expression              *Item          // RHS index/call shape, copied from the CST; classification belongs to binding.
	Arithmetic              *Expression    // Limited arithmetic RHS, never a native node.
	Comparison              *Expression    // Limited numeric comparison RHS.
	SimpleType              bool           // Exact single plain identifier child of a type_expression.
	LiteralKind             ExpressionKind // Boolean/String CST leaves only; no evaluated value.
	For                     *ForClause
	Indices                 []*Expression // Index-expression syntax on an assignment target.
	ArrayAccessSpan         source.Span
}

// StringCase has no operator token. Header is the real Case line through
// the literal, and the enclosing Item owns both bodies and the closing sites.
type StringCase struct {
	Selector, Header, Literal Atom
}

// ForClause retains source expressions in evaluation order. Nil Step means
// omitted syntax, not a fabricated source literal. Binding supplies the default.
type ForClause struct {
	Start, Limit, Step *Expression
	NextName, NextSite Atom
}

type ExpressionKind uint8

const (
	NumberExpression ExpressionKind = iota + 1
	NameExpression
	BinaryExpression
	GroupExpression
	BooleanExpression
	StringExpression
	NullExpression
	ComparisonExpression
	UnaryExpression
	QualifiedNameExpression
	FunctionCallExpression
)

// Expression preserves CST grouping and operand order without inferring types.
type Expression struct {
	Kind              ExpressionKind
	Site, Operator    Atom
	Qualifier, Member Atom          // Syntax only; the receiver is not presumed a module.
	Left, Right       *Expression   // Group uses Left only.
	Call              *Item         // Go-owned simple/qualified value-call shape.
	ArrayIndices      []*Expression // Candidate index expressions; binder resolves the name first.
}

type Module struct {
	Source                 source.Snapshot
	Items                  []Item
	Recovery               []diagnostic.Diagnostic
	StringDateTokens       []Atom // Exact original CST leaves; comments are not tokens.
	TokenInventoryComplete bool   // False when recovery/missing syntax prevents a closed token inventory.
	// MissingLetExpressions are independently proved absent required RHS sites.
	// Recovery and Unknown items remain intact; these are not executable syntax.
	MissingLetExpressions []source.Span
	// NamedStringCandidates are syntax-only copies for otherwise unknown whole
	// RHS calls. They do not change Item.ArgumentsKnown or establish binding.
	NamedStringCandidates []NamedStringCandidate
}

// Fixed value records own no native nodes, expression pointers or borrowed
// slices. Ordinals are source order, independently of formal association.
type NamedStringCandidate struct {
	Procedure, Statement              source.Span
	BodyIndex                         int
	Target, Member, Call, Open, Close Atom
	Count                             int
	Actuals                           [3]StringCandidateActual
}

type StringCandidateActual struct {
	Label, Value, Site, Assign, Separator Atom
	Kind                                  ExpressionKind // NameExpression or StringExpression, from the CST leaf.
}

// SimpleBranchStatement identifies simple statements admitted inside the limited
// If and For bodies, independently of binding, types or successful validation.
func SimpleBranchStatement(item Item) bool {
	switch item.Kind {
	case Assignment, ArithmeticAssignment, ComparisonAssignment, ValueAssignment, QualifiedCall, ExitSub, ExitFunction, ExitFor, ExitDo:
		return true
	default:
		return false
	}
}

// StructuredBodyStatement is the shared structural gate, independent of types
// and expression completeness. Loop bodies may contain checked loops and plain
// Ifs; For bodies also admit one normalized ElseIf chain owned by their direct
// If statement. If bodies admit only the synthetic ElseIf chain. Declarations,
// ordinary nested Ifs and unknown control flow remain out.
func StructuredBodyStatement(item Item, parent Kind) bool {
	if parent == SingleCase {
		return (item.Kind == Assignment || item.Kind == ArithmeticAssignment) &&
			IsPlainIdentifier(item.Name.Text) && item.Qualifier == (Atom{}) && item.Member == (Atom{}) &&
			len(item.Indices) == 0 && !item.ArrayAccessSpan.HasLocation() && item.Expression == nil &&
			item.Comparison == nil && (item.Arithmetic != nil) == (item.Kind == ArithmeticAssignment) &&
			len(item.Body) == 0 && len(item.Alternative) == 0
	}
	if SimpleBranchStatement(item) {
		return true
	}
	loopBody := parent == ForNext || parent == DoWhile || parent == DoUntil
	if item.Kind == BlockIf {
		if loopBody {
			if !containsElseIf(item) {
				return true
			}
			return parent == ForNext && supportedForElseIfChain(item)
		}
		return parent == BlockIf && item.ElseIf
	}
	return loopBody && (item.Kind == ForNext || item.Kind == DoWhile || item.Kind == DoUntil)
}

// supportedForElseIfChain accepts only the parser's normalized, linear
// ElseIf representation: one owning If, zero or more synthetic ElseIf nodes
// through Alternative, and simple statements in each branch.
func supportedForElseIfChain(item Item) bool {
	if item.Kind != BlockIf || item.ElseIf || !simpleBranchBody(item.Body) {
		return false
	}
	if len(item.Alternative) == 0 {
		return true
	}
	if len(item.Alternative) != 1 {
		return simpleBranchBody(item.Alternative)
	}
	clause := item.Alternative[0]
	if clause.Kind != BlockIf || !clause.ElseIf {
		return simpleBranchBody(item.Alternative)
	}
	for {
		if !simpleBranchBody(clause.Body) {
			return false
		}
		if len(clause.Alternative) == 0 {
			return true
		}
		if len(clause.Alternative) != 1 {
			return simpleBranchBody(clause.Alternative)
		}
		next := clause.Alternative[0]
		if next.Kind != BlockIf {
			return simpleBranchBody(clause.Alternative)
		}
		if !next.ElseIf {
			return false
		}
		clause = next
	}
}

func simpleBranchBody(items []Item) bool {
	for _, item := range items {
		if !SimpleBranchStatement(item) {
			return false
		}
	}
	return true
}

func containsElseIf(item Item) bool {
	if item.ElseIf {
		return true
	}
	for _, branch := range [][]Item{item.Body, item.Alternative} {
		for _, child := range branch {
			if containsElseIf(child) {
				return true
			}
		}
	}
	return false
}

// UnverifiedScope prevents an unsupported structured body from hiding declarations
// or labels from existing procedure-local resolvers. A known For/If boundary is
// independent of whether its expressions have checked conversions.
func UnverifiedScope(item Item) bool {
	if item.Kind == Unknown {
		return true
	}
	if item.Kind == SingleCase {
		if item.Case == nil || len(item.Body) == 0 || len(item.Alternative) == 0 {
			return true
		}
	} else if item.Kind != BlockIf && item.Kind != ForNext && item.Kind != DoWhile && item.Kind != DoUntil {
		return false
	}
	for _, branch := range [][]Item{item.Body, item.Alternative} {
		for _, child := range branch {
			if !StructuredBodyStatement(child, item.Kind) || UnverifiedScope(child) {
				return true
			}
		}
	}
	return false
}

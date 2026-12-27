package compile

import (
	"strings"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

type basicCopyGrammar uint8

const (
	basicCopyImplicit basicCopyGrammar = iota + 1
	basicCopyExplicit
)

func basicCopyForm(grammar string) basicCopyGrammar {
	switch grammar {
	case "assignment_statement":
		return basicCopyImplicit
	case "let_statement":
		return basicCopyExplicit
	default:
		return 0
	}
}

func plainBasicCopy(item syntax.Item) bool {
	return item.Kind == syntax.Assignment && basicCopyForm(item.Grammar) != 0 && item.LiteralKind == 0 &&
		item.Expression == nil && item.Arithmetic == nil && item.Comparison == nil &&
		item.Qualifier == (syntax.Atom{}) && item.Member == (syntax.Atom{}) &&
		len(item.Indices) == 0 && item.ArrayAccessSpan == (source.Span{}) &&
		syntax.IsPlainIdentifier(item.Name.Text) && syntax.IsPlainIdentifier(item.Value.Text)
}

func scalarBasicCopyLocal(item syntax.Item) bool {
	return item.Kind == syntax.Local && len(item.ArrayDimensions) == 0 &&
		!item.DynamicArrayDeclaration && item.ArrayBounds == (syntax.Atom{})
}

// Only normalized values outlive the checker's walk. A local ID and its
// canonical type are derived from the retained declaration tokens.
type basicCopyLocalSite struct {
	span      source.Span
	name, typ syntax.Atom
}

func (site basicCopyLocalSite) declaration() longLocalDeclaration {
	return longLocalDeclaration{id: boundID{site.name.Span, boundLocalRole}, name: site.name, typ: site.typ}
}

func (site basicCopyLocalSite) precedes(owner, statement source.Span) bool {
	src := owner.Source()
	bodyStart, _ := owner.Bounds()
	start, end := site.span.Bounds()
	useStart, _ := statement.Bounds()
	return site.span.Source() == src && bodyStart <= start && end <= useStart &&
		longLocalToken(src, site.name, start, end) && longLocalToken(src, site.typ, start, end)
}

type basicCopyStatement struct {
	span         source.Span
	target, read syntax.Atom
	dst, src     basicCopyLocalSite
	position     directStatementPosition
	grammar      basicCopyGrammar
}

type basicCopySource struct {
	span       source.Span
	name, typ  syntax.Atom
	kind       syntax.Kind
	private    bool
	statements []basicCopyStatement
}

func basicCopyOwner(proc syntax.Item) basicCopySource {
	return basicCopySource{span: proc.Span, name: proc.Name, typ: proc.Type, kind: proc.Kind, private: proc.Private}
}

func (r *Result) rememberBasicCopySource(proc syntax.Item, statement basicCopyStatement) {
	owner := boundID{proc.Name.Span, boundProcedureRole}
	if r.basicCopySource == nil {
		r.basicCopySource = make(map[boundID]*basicCopySource)
	}
	saved := r.basicCopySource[owner]
	if saved == nil {
		header := basicCopyOwner(proc)
		saved = &header
		r.basicCopySource[owner] = saved
	}
	saved.statements = append(saved.statements, statement)
}

func (s *basicCopySource) matchesOwner(m *boundModule, proc *boundProcedure) bool {
	if s == nil {
		return false
	}
	id := boundID{s.name.Span, boundProcedureRole}
	symbol, ok := m.symbols[id]
	return ok && proc.id == id && proc.span == s.span && s.span.Source() == m.source &&
		symbol.id == id && symbol.owner == id && symbol.name == s.name && symbol.typ == s.typ &&
		symbol.kind == s.kind && symbol.private == s.private
}

func (s basicCopyStatement) readStorage(owner boundID) declaredRead {
	return declaredRead{use: s.read, declaration: s.src.declaration(), owner: owner, typ: basicLocalType(s.src.typ.Text)}
}

func (s basicCopyStatement) matchesFact(fact *ValueAssignment) bool {
	return fact != nil && *fact == (ValueAssignment{
		Span: s.span, Target: s.target, Declaration: s.dst.name, TargetType: s.dst.typ,
		Value: s.read, SourceDeclaration: s.src.name, SourceType: basicLocalType(s.src.typ.Text),
	})
}

func (s basicCopyStatement) matchesStorage(m *boundModule, proc *boundProcedure) bool {
	start, end := s.span.Bounds()
	procStart, procEnd := proc.span.Bounds()
	typ := basicLocalType(s.src.typ.Text)
	dst, src := s.dst.declaration(), s.src.declaration()
	return s.span.Source() == m.source && procStart <= start && end <= procEnd &&
		(s.grammar == basicCopyImplicit || s.grammar == basicCopyExplicit) &&
		s.position.ordinal >= 0 && s.position.ordinal <= s.position.sourceIndex &&
		typ != "" && basicLocalType(s.dst.typ.Text) == typ && dst.id != src.id &&
		s.dst.precedes(proc.span, s.span) && s.src.precedes(proc.span, s.span) &&
		longLocalToken(m.source, s.target, start, end) && longLocalToken(m.source, s.read, start, end) &&
		strings.EqualFold(s.dst.name.Text, s.target.Text) && strings.EqualFold(s.src.name.Text, s.read.Text) &&
		dst.matchesSymbol(m.symbols, proc.id, false) && src.matchesSymbol(m.symbols, proc.id, false)
}

// Both inventories can independently reserve a span in the existing fact
// index. In particular, a selected source with no fact still owns its branch.
type basicCopySite struct {
	sourceOwner, checkedOwner boundID
	witness, checkedIndex     int
	sources, checked, facts   int
	visited                   bool
}

func indexBasicCopies(r *Result) map[source.Span]*basicCopySite {
	if len(r.basicCopySource) == 0 && len(r.basicCopyChecked) == 0 {
		return nil
	}
	sites := make(map[source.Span]*basicCopySite)
	at := func(span source.Span) *basicCopySite {
		site := sites[span]
		if site == nil {
			site = &basicCopySite{}
			sites[span] = site
		}
		return site
	}
	for owner, saved := range r.basicCopySource {
		for index, record := range saved.statements {
			site := at(record.span)
			site.sourceOwner, site.witness = owner, index
			site.sources++
		}
	}
	for owner, indexes := range r.basicCopyChecked {
		for _, index := range indexes {
			span := owner.declaration
			if index >= 0 && index < len(r.ValueAssignments) {
				span = r.ValueAssignments[index].Span
			}
			site := at(span)
			site.checkedOwner, site.checkedIndex = owner, index
			site.checked++
		}
	}
	return sites
}

func firstUnvisitedBasicCopy(sites map[source.Span]*basicCopySite) (source.Span, bool) {
	var first source.Span
	var found bool
	for span, site := range sites {
		if site.visited {
			continue
		}
		start, end := span.Bounds()
		firstStart, firstEnd := first.Bounds()
		if !found || start < firstStart || start == firstStart && end < firstEnd {
			first, found = span, true
		}
	}
	return first, found
}

type basicCopyReceipt struct {
	witness, operation int
}

func (m *boundModule) retainedBasicCopyFact(index int) *ValueAssignment {
	if m.original == nil || index < 0 || index >= len(m.original.checks.ValueAssignments) {
		return nil
	}
	return &m.original.checks.ValueAssignments[index]
}

func (m *boundModule) bindBasicCopy(owner *boundProcedure, proc *syntax.Item, item syntax.Item,
	parent syntax.Kind, pos directStatementPosition, site *basicCopySite, fact *ValueAssignment,
) *boundAssignment {
	saved := m.basicCopySource[owner.id]
	if site.sources != 1 || site.checked != 1 || site.facts != 1 || site.sourceOwner != owner.id ||
		site.checkedOwner != owner.id || parent != syntax.Unknown || !saved.matchesOwner(m, owner) || !plainBasicCopy(item) {
		return nil
	}
	header := basicCopyOwner(*proc)
	if saved.span != header.span || saved.name != header.name || saved.typ != header.typ ||
		saved.kind != header.kind || saved.private != header.private {
		return nil
	}
	s := saved.statements[site.witness]
	checked := m.retainedBasicCopyFact(site.checkedIndex)
	if s.position != pos || s.span != item.Span || s.target != item.Name || s.read != item.Value ||
		s.grammar != basicCopyForm(item.Grammar) || !s.matchesStorage(m, owner) ||
		!s.matchesFact(fact) || checked == nil || *checked != *fact {
		return nil
	}
	value, ok := s.readStorage(owner.id).bindStorage(m.symbols, owner, proc, -1, fact.Value, fact.SourceDeclaration, fact.SourceType)
	if !ok {
		return nil
	}
	dst := typedResultDestination{owner.id, s.dst.declaration(), s.target}
	return dst.bindLet(m, fact, value)
}

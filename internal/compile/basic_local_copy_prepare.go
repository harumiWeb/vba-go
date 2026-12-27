package compile

import (
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

type basicCopyUse struct {
	witness  int
	checked  *ValueAssignment
	received bool
	consumed bool
}

type basicCopyPreparation struct {
	module     *boundModule
	proc       *boundProcedure
	statements []basicCopyStatement
	bySpan     map[source.Span]*basicCopyUse
	byOp       map[int]*basicCopyUse
	err        error
}

func (p *basicCopyPreparation) fail(site source.Span) {
	if !site.HasLocation() || site.Source() != p.module.source {
		site = p.proc.span
	}
	p.err = unsupported("Scalar local copy lacks matching source, checked and Bound evidence", site)
}

func (p *basicCopyPreparation) index() {
	proc := p.proc
	if saved := p.module.basicCopySource[proc.id]; saved != nil {
		if !saved.matchesOwner(p.module, proc) {
			p.fail(proc.span)
			return
		}
		p.statements = saved.statements
		p.bySpan = make(map[source.Span]*basicCopyUse, len(p.statements))
		uses := make([]basicCopyUse, len(p.statements))
		for index, s := range p.statements {
			if p.bySpan[s.span] != nil || !s.matchesStorage(p.module, proc) ||
				index > 0 && (p.statements[index-1].position.sourceIndex >= s.position.sourceIndex ||
					p.statements[index-1].position.ordinal >= s.position.ordinal) {
				p.fail(s.span)
				return
			}
			uses[index].witness = index
			p.bySpan[s.span] = &uses[index]
		}
	}
	for _, index := range p.module.basicCopyChecked[proc.id] {
		checked := p.module.retainedBasicCopyFact(index)
		if checked == nil {
			p.fail(proc.span)
			return
		}
		use := p.bySpan[checked.Span]
		if use == nil || use.checked != nil || !p.statements[use.witness].matchesFact(checked) {
			p.fail(checked.Span)
			return
		}
		use.checked = checked
	}
	receipts := p.module.basicCopyReceipts[proc.id]
	if len(receipts) != 0 {
		p.byOp = make(map[int]*basicCopyUse, len(receipts))
	}
	lastWitness, lastOp := -1, -1
	for _, receipt := range receipts {
		if receipt.witness <= lastWitness || receipt.witness >= len(p.statements) ||
			receipt.operation <= lastOp || receipt.operation >= len(proc.operations) {
			p.fail(proc.span)
			return
		}
		use := p.bySpan[p.statements[receipt.witness].span]
		use.received = true
		p.byOp[receipt.operation] = use
		lastWitness, lastOp = receipt.witness, receipt.operation
	}
}

func (s basicCopyStatement) matchesOperation(proc *boundProcedure, op boundOperation, checked *ValueAssignment) bool {
	a := op.assignment
	if a == nil || a.association == nil || *a.association != *checked ||
		op != (boundOperation{span: s.span, assignment: a}) {
		return false
	}
	read := s.readStorage(proc.id)
	return a.integer == nil && a.target == (boundLocation{id: s.dst.declaration().id, site: s.target, typ: read.typ}) &&
		read.matchesBoundLeaf(a.value) && a.conversion == (letConversion{read.typ, read.typ})
}

// Inventory the root Bound shape independently of the three saved inventories.
// A grouped read or an assignment to a formal has a different Bound shape.
func (p *basicCopyPreparation) bareLocalCopy(a *boundAssignment) bool {
	if a == nil || a.target.id.role != boundLocalRole || a.value.declaration.role != boundLocalRole ||
		a.target.id == a.value.declaration || a.target.array != nil || a.target.typ != a.value.typ ||
		basicLocalType(a.target.typ) != a.target.typ || a.target.typ == "" ||
		!syntax.IsPlainIdentifier(a.value.site.Text) || !syntax.IsPlainIdentifier(a.target.site.Text) {
		return false
	}
	dst, src := p.module.symbols[a.target.id], p.module.symbols[a.value.declaration]
	read := declaredRead{use: a.value.site, declaration: longLocalDeclaration{id: a.value.declaration}, typ: a.value.typ}
	return !dst.dynamicArray && len(dst.arrayDimensions) == 0 &&
		!src.dynamicArray && len(src.arrayDimensions) == 0 && read.matchesBoundLeaf(a.value)
}

func (p *basicCopyPreparation) visit(index int, op boundOperation, direct bool) {
	if p.err != nil {
		return
	}
	use := p.bySpan[op.span]
	if !direct && use == nil && (op.assignment == nil || op.assignment.association == nil ||
		p.bySpan[op.assignment.association.Span] == nil) {
		return
	}
	if direct && use == nil && p.byOp[index] == nil &&
		(op.assignment == nil || op.assignment.association == nil || p.bySpan[op.assignment.association.Span] == nil) &&
		!p.bareLocalCopy(op.assignment) {
		return
	}
	if !direct || use == nil || p.byOp[index] != use || use.checked == nil || use.consumed ||
		!p.statements[use.witness].matchesOperation(p.proc, op, use.checked) {
		p.fail(op.span)
		return
	}
	use.consumed = true
}

func (p *basicCopyPreparation) finish() error {
	if p.err == nil {
		for _, s := range p.statements {
			use := p.bySpan[s.span]
			if use.checked == nil || !use.received || !use.consumed {
				p.fail(s.span)
				break
			}
		}
	}
	return p.err
}

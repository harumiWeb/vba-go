package vm

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/harumiWeb/vba-go/internal/source"
)

type issue72TickContext struct {
	context.Context
	cancel context.CancelFunc
	ticks  int
}

func (c *issue72TickContext) Err() error {
	c.ticks--
	if c.ticks == 0 {
		c.cancel()
	}
	return c.Context.Err()
}

// Isolate If dispatch and CompareString prefix cost from frame entry,
// argument validation and Trim$. The compiler suite checks the real lowering.
func TestIssue72CasePrefixTicks(t *testing.T) {
	const text = "Select Case mark\nCase \"😀AB\"\nScore = 3\nCase Else\nScore = 7\nEnd Select"
	s, err := source.NewSnapshot(text)
	if err != nil {
		t.Fatal(err)
	}
	site := func(token string) source.Span {
		t.Helper()
		start := strings.Index(text, token)
		span, err := s.Span(start, start+len(token))
		if err != nil {
			t.Fatal(err)
		}
		return span
	}
	load, push, compare := site("mark"), site("\"😀AB\""), site("Case \"😀AB\"")
	assign := func(stmt, rhs string, n int64) []Instruction {
		return []Instruction{{Op: AssignLong, Type: "Long", Location: 1, Span: site(stmt),
			Value: []Instruction{{Op: PushInteger, Type: "Integer", Integer: n, Span: site(rhs)}}}}
	}
	program := []Instruction{{
		Op: If, Span: site(text),
		Condition: []Instruction{
			{Op: LoadString, Location: 0, Type: "String", Span: load},
			{Op: PushString, Type: "String", String: utf16.Encode([]rune("😀AB")), Span: push},
			{Op: CompareString, Operator: "=", Span: compare},
		},
		Then: assign("Score = 3", "3", 3), Else: assign("Score = 7", "7", 7),
	}}
	for _, tc := range []struct {
		input, rhs string
		units      int
		want       int64
	}{{"", "7", 0, 7}, {"X", "7", 1, 7}, {"😀", "7", 2, 7}, {"😀X", "7", 3, 7}, {"😀AB", "3", 4, 3}} {
		run := func(ctx context.Context, budget int) (Result, error) {
			slots := Storage{0: {Kind: ValueKindString, String: utf16.Encode([]rune(tc.input))}, 1: {Kind: ValueKindLong}}
			return Execute(ctx, program, slots, uint64(budget))
		}
		// Budget one admits the outer If. Each remaining tick below
		// is the first denied one for the corresponding positive budget.
		sites := []source.Span{load, push, push, push, push, push, compare}
		for range tc.units {
			sites = append(sites, compare)
		}
		sites = append(sites, site("Score = "+tc.rhs), site(tc.rhs))
		for i, span := range sites {
			budget := i + 1
			for _, cancelled := range []bool{false, true} {
				ctx, cancel := context.WithCancel(t.Context())
				code, class := ErrorBudget, ErrorClassResourceLimit
				if cancelled {
					ctx = &issue72TickContext{ctx, cancel, budget + 1}
					code, class = ErrorCancelled, ErrorClassCancellation
				}
				_, err := run(ctx, budget)
				cancel()
				failure, ok := errors.AsType[*ExecutionError](err)
				if !ok || failure.Span != span || failure.Code != code || failure.Class() != class ||
					failure.Err == nil || errors.Is(err, context.Canceled) != cancelled {
					t.Fatalf("%q budget %d: want %s at %v, got %v", tc.input, budget, code, span, err)
				}
				if n, ok := failure.Number(); n != 0 || ok {
					t.Fatalf("unexpected guest number %d", n)
				}
			}
		}
		total := len(sites) + 1
		got, err := run(t.Context(), total)
		if err != nil || got.Used != uint64(total) || got.Slots[1].Kind != ValueKindLong || got.Slots[1].Number != tc.want {
			t.Fatalf("%q budget %d: %+v, %v", tc.input, total, got, err)
		}
	}
}

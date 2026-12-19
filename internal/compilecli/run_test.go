package compilecli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/compile"
	"github.com/harumiWeb/vba-go/internal/compileinput"
	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/parser"
	"github.com/harumiWeb/vba-go/internal/source"
)

func decode(t *testing.T, data []byte) envelope {
	t.Helper()
	if !bytes.HasSuffix(data, []byte("\n")) {
		t.Fatal("missing final LF")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	var e envelope
	if err := d.Decode(&e); err != nil {
		t.Fatalf("JSON: %v: %s", err, data)
	}
	var extra json.RawMessage
	if err := d.Decode(&extra); err != io.EOF {
		t.Fatalf("expected exactly one object: %v", err)
	}
	if e.SchemaVersion != 1 || e.Producer.Name != "vba-go" {
		t.Fatalf("bad envelope: %+v", e)
	}
	if e.Sources == nil || e.Diagnostics == nil {
		t.Fatal("empty arrays became null")
	}
	return e
}

func inputFile(t *testing.T, text string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "body = with spaces.bas")
	if err := os.WriteFile(p, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	return p
}

func arguments(path string) []string {
	return []string{"compile", "--json", "--project", "Experiment", "--attributes-known-empty", "--module", "Sample=" + path}
}

func TestVerdictsFromIndependentEvidence(t *testing.T) {
	// ADR-0003 truth table, synthetic complete evidence. A real CheckProject
	// retains mandatory gaps and must not be used to manufacture a valid file.
	for _, tc := range []struct {
		kinds   []string
		verdict string
		status  int
		reasons []string
	}{
		{nil, "valid", 0, []string{}},
		{[]string{"violation"}, "invalid", 1, []string{}},
		{[]string{"unsupported"}, "indeterminate", 3, []string{"unsupported"}},
		{[]string{"unverified"}, "indeterminate", 3, []string{"unverified"}},
		{[]string{"unsupported", "unverified", "unsupported"}, "indeterminate", 3, []string{"unsupported", "unverified"}},
		{[]string{"unverified", "violation", "unsupported"}, "invalid", 1, []string{"unsupported", "unverified"}},
		{[]string{"future-kind"}, "indeterminate", 3, []string{"unverified"}},
	} {
		e := newEnvelope()
		for _, kind := range tc.kinds {
			e.Diagnostics = append(e.Diagnostics, finding{Kind: kind})
		}
		if status := e.finish(); status != tc.status || *e.Verdict != tc.verdict || !reflect.DeepEqual(e.Coverage.Reasons, tc.reasons) || e.Coverage.Complete != (len(tc.reasons) == 0) || !e.DiagnosticsComplete || e.Processing != "completed" {
			t.Fatalf("%v: %+v", tc.kinds, e)
		}
	}
}

func TestGapProjectionUsesReasonOnly(t *testing.T) {
	path := inputFile(t, "Option Explicit\n")
	for _, reason := range []diagnostic.Reason{diagnostic.Unclassified, diagnostic.Unverified, diagnostic.Unsupported, "future"} {
		var out, errOut bytes.Buffer
		deps := dependencies{read: compileinput.Read, check: func(p *compile.Project) (compile.ProjectResult, error) {
			r, err := compile.CheckProject(p)
			r.Gaps = []diagnostic.Diagnostic{{Kind: diagnostic.Incomplete, Reason: reason, Code: "looks.unsupported.unverified", Message: "unsupported message is not classification evidence"}}
			for i := range r.Modules {
				r.Modules[i].Result = compile.Result{}
			}
			return r, err
		}}
		status := run(arguments(path), &out, &errOut, deps)
		e := decode(t, out.Bytes())
		want := "unverified"
		if reason == diagnostic.Unsupported {
			want = "unsupported"
		}
		if status != 3 || len(e.Diagnostics) != 1 || e.Diagnostics[0].Kind != want || e.Diagnostics[0].Primary != nil || e.Diagnostics[0].Code != nil || e.Diagnostics[0].Microsoft != nil || errOut.Len() != 0 {
			t.Fatalf("reason=%q: %d %+v %s", reason, status, e, errOut.String())
		}
	}
}

func TestProcessingFailuresAreNotVerdicts(t *testing.T) {
	path := inputFile(t, "Option Explicit\n")
	for _, tc := range []struct {
		err              error
		kind, processing string
	}{
		{errors.New("engine unavailable"), "internal_failure", "failed"},
		{fmt.Errorf("wrapped: %w", context.Canceled), "cancelled", "interrupted"},
		{fmt.Errorf("wrapped: %w", context.DeadlineExceeded), "timeout", "interrupted"},
		{fmt.Errorf("wrapped: %w", parser.ErrSourceTooLarge), "resource_limit", "failed"},
	} {
		var out, errOut bytes.Buffer
		deps := dependencies{read: compileinput.Read, check: func(*compile.Project) (compile.ProjectResult, error) { return compile.ProjectResult{}, tc.err }}
		status := run(arguments(path), &out, &errOut, deps)
		e := decode(t, out.Bytes())
		if status != 4 || e.Processing != tc.processing || e.Verdict != nil || e.Failure.Kind != tc.kind || e.Failure.Position != nil || e.Failure.Stage != "read_input" || e.DiagnosticsComplete || e.Coverage == nil || e.Coverage.Complete || !reflect.DeepEqual(e.Coverage.Reasons, []string{"unverified"}) || len(e.Sources) != 1 || len(e.Diagnostics) != 0 || errOut.Len() != 0 {
			t.Fatalf("%d %+v %s", status, e, errOut.String())
		}
	}
}

func TestPartialProjectionFailureKeepsEvidence(t *testing.T) {
	path := inputFile(t, "Option Explicit\n")
	var out, errOut bytes.Buffer
	deps := dependencies{read: compileinput.Read, check: func(p *compile.Project) (compile.ProjectResult, error) {
		r, err := compile.CheckProject(p)
		span, _ := r.Modules[0].Source.Span(0, 0)
		other, _ := source.NewSnapshot("different snapshot")
		orphan, _ := other.Span(0, 0)
		r.Violations = []compile.Violation{{Code: "test.proved", Span: span}, {Code: "test.orphan", Span: orphan}}
		return r, err
	}}
	status := run(arguments(path), &out, &errOut, deps)
	e := decode(t, out.Bytes())
	if status != 4 || e.Processing != "failed" || e.Verdict != nil || e.DiagnosticsComplete || len(e.Diagnostics) != 1 || e.Diagnostics[0].Kind != "violation" || e.Diagnostics[0].Primary.Start != 0 || e.Coverage == nil || e.Coverage.Complete || e.Failure.Stage != "check_project" {
		t.Fatalf("%d %+v", status, e)
	}
}

type brokenWriter struct{ remaining int }

func (w *brokenWriter) Write(p []byte) (int, error) {
	n := min(w.remaining, len(p))
	w.remaining -= n
	return n, errors.New("stdout closed")
}

type shortWriter struct{}

func (shortWriter) Write(p []byte) (int, error) { return len(p) / 2, nil }

func TestShortOutputIsFour(t *testing.T) {
	var errOut bytes.Buffer
	if status := Run([]string{"compile", "--json"}, shortWriter{}, &errOut); status != 4 || !strings.Contains(errOut.String(), "short write") {
		t.Fatalf("%d %s", status, errOut.String())
	}
}

func TestOutputFailureIsFour(t *testing.T) {
	path := inputFile(t, "Option Explicit\n")
	for _, args := range [][]string{arguments(path), bodyArguments(path), {"compile", "--scope", compile.StandardModuleBodyScope, "--project", "P", "--module", "M=" + path}, {"compile", "--json"}, {"--help"}, {"--version"}, {"compile", "--help"}, {"compile", "--version"}, {"compile", "--project", "P", "--module", "M=" + path}} {
		for _, remaining := range []int{0, 12} {
			var errOut bytes.Buffer
			if status := Run(args, &brokenWriter{remaining: remaining}, &errOut); status != 4 || !strings.Contains(errOut.String(), "output-error:") {
				t.Fatalf("%q: %d %s", args, status, errOut.String())
			}
		}
	}
}

func TestByteCoordinatesIncludingEOF(t *testing.T) {
	text := "\ufeff'日本語😀\r\n"
	for _, tc := range []struct {
		offset int
		want   point
	}{{0, point{1, 1}}, {3, point{1, 4}}, {13, point{1, 14}}, {17, point{1, 18}}, {18, point{1, 19}}, {19, point{2, 1}}} {
		if got := bytePoint(text, tc.offset); got != tc.want {
			t.Fatalf("%d: %+v want %+v", tc.offset, got, tc.want)
		}
	}
}

func TestRequestedJSONDoesNotConsumeValuesAsFlags(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want bool
	}{
		{[]string{"compile", "--bad", "--json"}, true},
		{[]string{"compile", "--project", "--json"}, false},
		{[]string{"compile", "--standard-export=--json"}, false},
		{[]string{"compile", "--", "--json"}, false},
		{[]string{"compile", "--json", "--json=false"}, false},
		{[]string{"compile", "json"}, false},
	} {
		if got := requestedJSON(tc.args); got != tc.want {
			t.Fatalf("%q: %t", tc.args, got)
		}
	}
}

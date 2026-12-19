package compilecli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"testing"

	"github.com/harumiWeb/vba-go/internal/compile"
	"github.com/harumiWeb/vba-go/internal/compileinput"
	"github.com/harumiWeb/vba-go/internal/parser"
)

const bodyExample = "Option Explicit\nPublic Sub Probe()\n    Dim x As Long\n    x = 1\nEnd Sub\n"

func bodyArguments(path string) []string {
	return append(arguments(path), "--scope", compile.StandardModuleBodyScope)
}

func decodeBody(t *testing.T, data []byte) envelope {
	t.Helper()
	d := json.NewDecoder(bytes.NewReader(data))
	var e envelope
	if err := d.Decode(&e); err != nil {
		t.Fatalf("%v: %s", err, data)
	}
	var extra json.RawMessage
	if err := d.Decode(&extra); err != io.EOF {
		t.Fatalf("extra output: %v", err)
	}
	if !bytes.HasSuffix(data, []byte("\n")) || e.SchemaVersion != 2 || e.Producer.Name != "vba-go" || e.Scope == nil || *e.Scope != compile.StandardModuleBodyScope || e.BodyResult == nil || e.ProjectResult == nil || e.BodyResult.Scope != compile.StandardModuleBodyScope || e.ProjectResult.Scope != scope || e.Diagnostics == nil || e.Sources == nil || e.BodyResult.Diagnostics == nil || e.ProjectResult.Diagnostics == nil {
		t.Fatalf("invalid body envelope: %s", data)
	}
	return e
}

func TestBodyIndependentProjectViolation(t *testing.T) {
	path := inputFile(t, bodyExample)
	deps := dependencies{read: compileinput.Read, checkBody: func(p *compile.Project) (compile.BodyInspection, error) {
		r, err := compile.CheckStandardModuleBody(p)
		// Independently supplied positive evidence exercises the aggregation
		// truth table, not an invented CLI reference metadata input.
		r.Project.Violations = append(r.Project.Violations, compile.Violation{Code: "test.independent-project"})
		return r, err
	}}
	var out, errOut bytes.Buffer
	status := run(bodyArguments(path), &out, &errOut, deps)
	e := decodeBody(t, out.Bytes())
	if status != 1 || *e.Verdict != "invalid" || *e.BodyResult.Verdict != "valid" || *e.ProjectResult.Verdict != "invalid" || !e.BodyResult.Coverage.Complete || !e.Coverage.Complete || e.ProjectResult.Coverage.Complete || errOut.Len() != 0 {
		t.Fatalf("propositions overwritten: exit=%d %s %s", status, out.Bytes(), errOut.String())
	}
}

func TestBodyProcessingFailures(t *testing.T) {
	path := inputFile(t, bodyExample)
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
		deps := dependencies{read: compileinput.Read, checkBody: func(*compile.Project) (compile.BodyInspection, error) { return compile.BodyInspection{}, tc.err }}
		status := run(bodyArguments(path), &out, &errOut, deps)
		e := decodeBody(t, out.Bytes())
		if status != 4 || e.Processing != tc.processing || e.Verdict != nil || e.Failure.Kind != tc.kind || e.Failure.Position != nil || e.DiagnosticsComplete || e.Coverage.Complete || e.BodyResult.Verdict != nil || e.ProjectResult.Verdict != nil || len(e.Sources) != 1 || len(e.Diagnostics) != 0 || errOut.Len() != 0 {
			t.Fatalf("exit=%d %s %s", status, out.Bytes(), errOut.String())
		}
	}
}

func TestBodyProjectionRejectsForeignEvidence(t *testing.T) {
	path := inputFile(t, bodyExample)
	for _, mode := range []string{"scope", "pin", "check-set", "location"} {
		var out, errOut bytes.Buffer
		deps := dependencies{read: compileinput.Read, checkBody: func(p *compile.Project) (compile.BodyInspection, error) {
			r, err := compile.CheckStandardModuleBody(p)
			switch mode {
			case "scope":
				r.Body.Scope = "future"
			case "pin":
				r.Body.Specification = "future"
			case "check-set":
				r.Body.Checks = r.Body.Checks[:5]
			case "location":
				other, _ := compile.NewProject("Other", []compile.ModuleInput{{Name: "Elsewhere", Text: bodyExample, AttributesKnownEmpty: true}})
				foreign, _ := compile.CheckStandardModuleBody(other)
				r.Body.Checks[0].Locations = foreign.Body.Checks[0].Locations
			}
			return r, err
		}}
		status := run(bodyArguments(path), &out, &errOut, deps)
		e := decodeBody(t, out.Bytes())
		if status != 4 || e.Verdict != nil || e.DiagnosticsComplete || e.Coverage.Complete || e.Failure.Kind != "internal_failure" || e.Failure.Stage != "check_body" {
			t.Fatalf("%s: %d %s", mode, status, out.Bytes())
		}
	}
}

func TestBodySelectedCoverageDoesNotEraseUnknownProject(t *testing.T) {
	var out, errOut bytes.Buffer
	if status := Run(bodyArguments(inputFile(t, bodyExample)), &out, &errOut); status != 0 {
		t.Fatalf("%d %s %s", status, out.Bytes(), errOut.String())
	}
	e := decodeBody(t, out.Bytes())
	if *e.Verdict != "valid" || *e.ProjectResult.Verdict != "indeterminate" || !reflect.DeepEqual(e.ProjectResult.Coverage.Reasons, []string{"unsupported", "unverified"}) || e.Input.TargetProfile != nil || e.Input.References != nil || e.Input.Constants != nil || len(e.BodyResult.Diagnostics) != 0 || len(e.Diagnostics) != len(e.ProjectResult.Diagnostics) {
		t.Fatalf("unknown project erased: %s", out.Bytes())
	}
}

func TestRequestedScopePreservesFlagBoundaries(t *testing.T) {
	for _, tc := range []struct {
		args  []string
		scope string
		json  bool
	}{
		{[]string{"compile", "./src", "--scope", compile.StandardModuleBodyScope, "--json"}, compile.StandardModuleBodyScope, true},
		{[]string{"compile", "--", "--scope", compile.StandardModuleBodyScope, "--json"}, "", false},
		{[]string{"compile", "--scope", "--json"}, "--json", false},
		{[]string{"compile", "--scope=--json"}, "--json", false},
		{[]string{"compile", "--project", "--scope=" + compile.StandardModuleBodyScope, "--json"}, "", true},
		{[]string{"compile", "--module", "--scope=" + compile.StandardModuleBodyScope, "--json=false"}, "", false},
		{[]string{"compile", "--standard-export", "--scope=" + compile.StandardModuleBodyScope, "--json"}, "", true},
		{[]string{"compile", "--scope", compile.StandardModuleBodyScope, "--scope=unknown", "--json"}, "unknown", true},
		{[]string{"compile", "---scope=" + compile.StandardModuleBodyScope, "--json"}, "", true},
	} {
		if got := requestedScope(tc.args); got != tc.scope {
			t.Fatalf("%q: scope=%q want=%q", tc.args, got, tc.scope)
		}
		if got := requestedJSON(tc.args); got != tc.json {
			t.Fatalf("%q: json=%t want=%t", tc.args, got, tc.json)
		}
	}
}

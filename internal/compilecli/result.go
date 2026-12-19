// Package compilecli implements the scoped local ADR-0003/0004 command contracts.
// Its result types are private to the repository, not a public Go API.
package compilecli

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"

	"github.com/harumiWeb/vba-go/internal/compile"
	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/source"
)

const scope = "limited standard-module static inspection; not whole-project validation"

type producer struct {
	Name      string  `json:"name"`
	Revision  *string `json:"revision"`
	Modified  *bool   `json:"modified"`
	OS        string  `json:"os"`
	Arch      string  `json:"arch"`
	GoVersion string  `json:"go_version"`
}
type specification struct {
	Document string `json:"document"`
	Revision string `json:"revision"`
	Date     string `json:"date"`
	SHA256   string `json:"artifact_sha256"`
}
type moduleInput struct {
	Index                int     `json:"module_index"`
	Name                 *string `json:"name"`
	Kind                 string  `json:"kind"`
	Format               string  `json:"format"`
	NameOrigin           string  `json:"name_origin"`
	AttributesKnownEmpty bool    `json:"attributes_known_empty"`
	AttributesOrigin     string  `json:"attributes_origin"`
	SourceID             *string `json:"source_id"`
}
type input struct {
	ProjectName   string           `json:"project_name"`
	TargetProfile *json.RawMessage `json:"target_profile"`
	References    *json.RawMessage `json:"references"`
	Constants     *json.RawMessage `json:"environment_conditional_constants"`
	Modules       []moduleInput    `json:"modules"`
}
type sourceInfo struct {
	ID         string `json:"source_id"`
	Path       string `json:"path"`
	Encoding   string `json:"encoding"`
	ByteLength int    `json:"byte_length"`
	SHA256     string `json:"sha256"`
}
type coverage struct {
	Complete bool        `json:"complete"`
	Reasons  []string    `json:"reasons"`
	Checks   []bodyCheck `json:"checks,omitempty"`
}

type bodyCheck struct {
	ID        string      `json:"id"`
	Complete  bool        `json:"complete"`
	Locations []*location `json:"locations"`
	Reasons   []string    `json:"reasons"`
}

type scopedResult struct {
	Scope       string    `json:"scope"`
	Verdict     *string   `json:"verdict"`
	Coverage    *coverage `json:"coverage"`
	Diagnostics []finding `json:"diagnostics"`
}
type staticProfileResult struct {
	Scope                string      `json:"scope"`
	Verdict              *string     `json:"verdict"`
	Coverage             *coverage   `json:"coverage"`
	Checks               []bodyCheck `json:"checks"`
	Diagnostics          []finding   `json:"diagnostics"`
	LoweringSupport      string      `json:"lowering_support"`
	RuntimeSupport       string      `json:"runtime_support"`
	MicrosoftObservation string      `json:"microsoft_observation"`
}
type point struct {
	Line   int `json:"line"`
	Column int `json:"byte_column"`
}
type display struct {
	Start point `json:"start"`
	End   point `json:"end"`
}
type location struct {
	SourceID string  `json:"source_id"`
	Start    int     `json:"start_byte"`
	End      int     `json:"end_byte"`
	Display  display `json:"display"`
}
type related struct {
	Role     string    `json:"role"`
	Location *location `json:"location"`
}
type finding struct {
	Kind         string           `json:"kind"`
	Message      string           `json:"message"`
	Code         *string          `json:"code"`
	InternalCode string           `json:"internal_code"` // Informational; not a stable diagnostic ID.
	Primary      *location        `json:"primary"`
	Related      []related        `json:"related"`
	Microsoft    *json.RawMessage `json:"microsoft"`
}
type failure struct {
	Kind     string    `json:"kind"`
	Message  string    `json:"message"`
	Input    *string   `json:"input"`
	Position *location `json:"position"`
	Stage    string    `json:"completed_stage"`
}
type envelope struct {
	SchemaVersion       int                  `json:"schema_version"`
	Producer            producer             `json:"producer"`
	Processing          string               `json:"processing"`
	Verdict             *string              `json:"verdict"`
	Scope               *string              `json:"scope"`
	Specification       *specification       `json:"specification"`
	Input               *input               `json:"input"`
	Sources             []sourceInfo         `json:"sources"`
	Coverage            *coverage            `json:"coverage"`
	DiagnosticsComplete bool                 `json:"diagnostics_complete"`
	Diagnostics         []finding            `json:"diagnostics"`
	Failure             *failure             `json:"failure"`
	BodyResult          *scopedResult        `json:"body_result,omitempty"`
	ProjectResult       *scopedResult        `json:"project_result,omitempty"`
	ProfileResult       *staticProfileResult `json:"profile_result,omitempty"`
}

func (e *envelope) selectStaticProfile(scope string) {
	e.SchemaVersion = 3
	e.Scope = new(scope)
	e.ProfileResult = &staticProfileResult{
		Scope: scope, Diagnostics: []finding{},
		LoweringSupport: "not_assessed", RuntimeSupport: "not_assessed", MicrosoftObservation: "not_observed",
	}
}

func newEnvelope() envelope {
	p := producer{Name: "vba-go", OS: runtime.GOOS, Arch: runtime.GOARCH, GoVersion: runtime.Version()}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			switch setting.Key {
			case "vcs.revision":
				p.Revision = new(setting.Value)
			case "vcs.modified":
				p.Modified = new(setting.Value == "true")
			}
		}
	}
	return envelope{SchemaVersion: 1, Producer: p, Sources: []sourceInfo{}, Diagnostics: []finding{}}
}

// bytePoint uses LF boundaries and counts every original byte, including BOM,
// tabs and both CRLF bytes. It also defines EOF and zero-width display points.
func bytePoint(text string, offset int) point {
	prefix := text[:offset]
	return point{strings.Count(prefix, "\n") + 1, offset - strings.LastIndexByte(prefix, '\n')}
}

func (e *envelope) project(result compile.ProjectResult) error {
	if e.Input == nil || len(result.Modules) != len(e.Sources) {
		return fmt.Errorf("compiler returned an inconsistent module set")
	}
	ids := make(map[source.Snapshot]string, len(result.Modules))
	indices := make(map[string]int, len(result.Modules))
	for i, m := range result.Modules {
		if !m.Source.IsValid() {
			return fmt.Errorf("compiler returned an absent snapshot")
		}
		if _, ok := ids[m.Source]; ok {
			return fmt.Errorf("compiler merged distinct input snapshots")
		}
		hash := sha256.Sum256([]byte(m.Source.Text()))
		if len(m.Source.Text()) != e.Sources[i].ByteLength || hex.EncodeToString(hash[:]) != e.Sources[i].SHA256 {
			return fmt.Errorf("compiler returned a different input snapshot")
		}
		ids[m.Source] = e.Sources[i].ID
		indices[e.Sources[i].ID] = i
		if e.Input.Modules[i].Format == "standard_export" {
			if m.Name != "" {
				e.Input.Modules[i].Name = new(m.Name)
				e.Input.Modules[i].NameOrigin = "limited export read"
			}
		}
	}
	locate := func(span source.Span) (*location, error) {
		if !span.HasLocation() {
			return nil, nil
		}
		id, ok := ids[span.Source()]
		if !ok {
			return nil, fmt.Errorf("compiler returned an unowned source location")
		}
		start, end := span.Bounds()
		text := span.Source().Text()
		return &location{id, start, end, display{bytePoint(text, start), bytePoint(text, end)}}, nil
	}
	appendViolations := func(vs []compile.Violation) error {
		for _, v := range vs {
			primary, err := locate(v.Span)
			if err != nil {
				return err
			}
			previous, err := locate(v.Previous)
			if err != nil {
				return err
			}
			f := finding{Kind: "violation", Message: "A language rule violation was established by the limited checks", InternalCode: string(v.Code), Primary: primary, Related: []related{}}
			if v.Code == "compile.syntax.missing-let-expression" {
				f.Message = "Syntax violation: Let statement requires an expression after '='"
			}
			if previous != nil {
				// Previous can be a declaration, actual argument, or call site.
				// The internal result supplies no finer role evidence.
				f.Related = append(f.Related, related{"related", previous})
			}
			e.Diagnostics = append(e.Diagnostics, f)
		}
		return nil
	}
	appendGaps := func(gs []diagnostic.Diagnostic) error {
		for _, g := range gs {
			primary, err := locate(g.Span)
			if err != nil {
				return err
			}
			kind := "unverified" // Unclassified/unknown: insufficient classification evidence, never success.
			if g.Kind == diagnostic.Incomplete && g.Reason == diagnostic.Unsupported {
				kind = "unsupported"
			}
			e.Diagnostics = append(e.Diagnostics, finding{Kind: kind, Message: g.Message, InternalCode: string(g.Code), Primary: primary, Related: []related{}})
		}
		return nil
	}
	if err := appendViolations(result.Violations); err != nil {
		return err
	}
	if err := appendGaps(result.Gaps); err != nil {
		return err
	}
	for _, m := range result.Modules {
		if err := appendViolations(m.Result.Violations); err != nil {
			return err
		}
		if err := appendGaps(m.Result.Gaps); err != nil {
			return err
		}
	}
	// Stable sorting preserves generation order for otherwise equal keys.
	slices.SortStableFunc(e.Diagnostics, func(a, b finding) int {
		index := func(f finding) int {
			if f.Primary == nil {
				return -1
			}
			return indices[f.Primary.SourceID]
		}
		if c := cmp.Compare(index(a), index(b)); c != 0 {
			return c
		}
		if a.Primary != nil && b.Primary != nil {
			if c := cmp.Compare(a.Primary.Start, b.Primary.Start); c != 0 {
				return c
			}
		}
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.InternalCode, b.InternalCode))
	})
	return nil
}

// finish is used only after the checker and projection completed. A real
// CheckProject always emits project gaps, so its current files cannot reach 0.
func (e *envelope) finish() int {
	e.Processing = "completed"
	e.DiagnosticsComplete = true
	e.Coverage = &coverage{Complete: true, Reasons: []string{}}
	invalid, unsupported, unverified := false, false, false
	for _, f := range e.Diagnostics {
		switch f.Kind {
		case "violation":
			invalid = true
		case "unsupported":
			unsupported = true
		default:
			unverified = true
		}
	}
	if unsupported {
		e.Coverage.Reasons = append(e.Coverage.Reasons, "unsupported")
	}
	if unverified {
		e.Coverage.Reasons = append(e.Coverage.Reasons, "unverified")
	}
	e.Coverage.Complete = !unsupported && !unverified
	if invalid {
		e.Verdict = new("invalid")
		return 1
	}
	if !e.Coverage.Complete {
		e.Verdict = new("indeterminate")
		return 3
	}
	e.Verdict = new("valid")
	return 0
}

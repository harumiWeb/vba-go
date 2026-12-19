// compileobserve is a private structured probe for the offline v1 adapter.
// It runs no VBA code and defines no public compile JSON contract.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"runtime"

	"github.com/harumiWeb/vba-go/internal/compile"
	"github.com/harumiWeb/vba-go/internal/source"
)

type request struct {
	Project string `json:"project"`
	Modules []struct {
		Name       string                     `json:"name"`
		Kind       string                     `json:"kind"`
		Source     *string                    `json:"source"`
		Attributes map[string]json.RawMessage `json:"attributes"`
	} `json:"modules"`
}

type location struct {
	Module int `json:"module_index"`
	Start  int `json:"start_byte"`
	End    int `json:"end_byte"`
}

type finding struct {
	Kind     string    `json:"kind"`
	Code     string    `json:"code"`
	Message  *string   `json:"message"`
	Span     *location `json:"span"`
	Previous *location `json:"previous"`
}

type observation struct {
	Outcome      string    `json:"outcome"`
	Diagnostics  []finding `json:"diagnostics"`
	Input        request   `json:"applied_input"`
	OS           string    `json:"os"`
	Arch         string    `json:"arch"`
	GoVersion    string    `json:"go_version"`
	BinarySHA256 string    `json:"binary_sha256"`
}

func inspect(input request) (observation, error) {
	if input.Project == "" || len(input.Modules) == 0 {
		return observation{}, fmt.Errorf("explicit project and modules required")
	}
	modules := make([]compile.ModuleInput, len(input.Modules))
	for i, m := range input.Modules {
		if m.Kind != "standard" || m.Source == nil || m.Attributes == nil {
			return observation{}, fmt.Errorf("module %d: standard body, source and attribute object required", i)
		}
		modules[i] = compile.ModuleInput{Name: m.Name, Text: *m.Source, AttributesKnownEmpty: len(m.Attributes) == 0}
	}
	project, err := compile.NewProject(input.Project, modules)
	if err != nil {
		return observation{}, err
	}
	result, err := compile.CheckProject(project) // Exactly one ordinary inspection.
	if err != nil {
		return observation{}, err
	}
	o := observation{Outcome: "unverified", Diagnostics: []finding{}, Input: input, OS: runtime.GOOS, Arch: runtime.GOARCH, GoVersion: runtime.Version()}
	locate := func(span source.Span) *location {
		if !span.HasLocation() {
			return nil
		}
		for i, module := range result.Modules {
			if module.Source == span.Source() {
				start, end := span.Bounds()
				return &location{i, start, end}
			}
		}
		panic("compileobserve: compiler returned an unowned source")
	}
	appendViolations := func(violations []compile.Violation) {
		for _, v := range violations {
			o.Outcome = "rejected" // Independent proof survives incomplete checks.
			o.Diagnostics = append(o.Diagnostics, finding{"violation", string(v.Code), nil, locate(v.Span), locate(v.Previous)})
		}
	}
	appendViolations(result.Violations)
	for _, g := range result.Gaps {
		o.Diagnostics = append(o.Diagnostics, finding{string(g.Kind), string(g.Code), new(g.Message), locate(g.Span), nil})
	}
	for _, m := range result.Modules {
		appendViolations(m.Result.Violations)
		for _, g := range m.Result.Gaps {
			o.Diagnostics = append(o.Diagnostics, finding{string(g.Kind), string(g.Code), new(g.Message), locate(g.Span), nil})
		}
	}
	return o, nil
}

func run(in io.Reader, out io.Writer) error {
	decoder := json.NewDecoder(in)
	decoder.DisallowUnknownFields()
	var input request
	if err := decoder.Decode(&input); err != nil {
		return err
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); err != io.EOF {
		return fmt.Errorf("expected one request")
	}
	o, err := inspect(input)
	if err != nil {
		return err
	}
	path, err := os.Executable()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	hash := sha256.Sum256(data)
	o.BinarySHA256 = hex.EncodeToString(hash[:])
	return json.NewEncoder(out).Encode(o)
}

func main() {
	if err := run(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
}

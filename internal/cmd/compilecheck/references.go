package main

import (
	"errors"
	"flag"
	"strconv"
	"strings"

	"github.com/harumiWeb/vba-go/internal/compile"
	"github.com/harumiWeb/vba-go/internal/compileinput"
)

// referenceOptions is a development-only caller assertion, not environment
// acquisition. A list alone never establishes completeness.
type referenceOptions struct {
	complete, specified bool
	names               []string
}

func (r *referenceOptions) bind(f *flag.FlagSet) {
	f.BoolFunc("reference-names-complete", "development body input only: assert ALL target project reference names, including implicit references, are supplied by -reference-name; none means explicit empty (default: unknown); no metadata/environment acquisition", func(value string) error {
		if r.specified {
			return errors.New("reference-names-complete must be specified at most once")
		}
		r.specified = true
		known, err := strconv.ParseBool(value)
		if err != nil {
			return err
		}
		r.complete = known
		return nil
	})
	f.Func("reference-name", "one nonempty reference project name; repeat; requires -reference-names-complete=true; preserves duplicates/conflicts for compiler checks, not reference precedence", func(value string) error {
		if strings.TrimSpace(value) == "" {
			return errors.New("reference-name requires a nonempty name")
		}
		r.names = append(r.names, value)
		return nil
	})
}

func (r referenceOptions) validate(o compileinput.Options) error {
	if len(o.Exports) > 0 && (r.specified || len(r.names) > 0) {
		return errors.New("reference name flags with standard-export are unsupported; use explicit logical-name module bodies")
	}
	if len(r.names) > 0 && !r.complete {
		return errors.New("reference-name requires an explicit reference-names-complete=true assertion covering ALL references, including implicit references")
	}
	return nil
}

func (r referenceOptions) newProject(o compileinput.Options, files []compileinput.File, texts []string) (*compile.Project, error) {
	if !r.complete {
		return o.NewProject(files, texts)
	}
	// Files and byte acquisition have already succeeded. Keep their order and
	// original text; VBA identity/duplicate rules remain owned by CheckProject.
	modules := make([]compile.ModuleInput, len(files))
	for i, file := range files {
		modules[i] = compile.ModuleInput{Name: file.Name, Text: texts[i], AttributesKnownEmpty: o.AttributesKnownEmpty}
	}
	return compile.NewProjectWithReferenceNames(o.Project, modules, r.names)
}

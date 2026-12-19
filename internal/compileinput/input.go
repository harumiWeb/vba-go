// Package compileinput shares explicit file input between CLI adapters. It
// preserves bytes and delegates all VBA interpretation to the compiler.
package compileinput

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/harumiWeb/vba-go/internal/compile"
)

// File identifies a caller-selected standard body or export.
type File struct{ Name, Path string }

// Options contains only explicit input assertions, never machine-derived VBA conditions.
type Options struct {
	Project              string
	AttributesKnownEmpty bool
	Bodies, Exports      []File
	attributesSpecified  bool
}

// Bind registers the common development/local command flags.
func (o *Options) Bind(f *flag.FlagSet) {
	f.StringVar(&o.Project, "project", "", "explicit logical project name (required)")
	f.BoolFunc("attributes-known-empty", "assert ALL supplied bodies have no additional hidden attributes (default: unknown)", func(value string) error {
		o.attributesSpecified = true
		known, err := strconv.ParseBool(value)
		if err != nil {
			return err
		}
		o.AttributesKnownEmpty = known
		return nil
	})
	f.Func("module", "logical-name=path to a UTF-8 standard-module body; repeat", func(value string) error {
		name, path, ok := strings.Cut(value, "=")
		if !ok || strings.TrimSpace(name) == "" || strings.TrimSpace(path) == "" {
			return errors.New("module requires a nonempty logical-name=path")
		}
		o.Bodies = append(o.Bodies, File{name, path})
		return nil
	})
	f.Func("standard-export", "path to an explicit UTF-8 standard-module export; repeat", func(path string) error {
		if strings.TrimSpace(path) == "" {
			return errors.New("standard-export requires a nonempty path")
		}
		o.Exports = append(o.Exports, File{Path: path})
		return nil
	})
}

// Files validates selection only; questionable VBA identities remain compiler gaps.
func (o Options) Files(positional []string) ([]File, error) {
	if strings.TrimSpace(o.Project) == "" || len(o.Bodies)+len(o.Exports) == 0 || len(positional) != 0 || len(o.Exports) > 0 && (len(o.Bodies) > 0 || o.attributesSpecified || o.AttributesKnownEmpty) {
		return nil, errors.New("require -project NAME and either -module NAME=PATH or -standard-export PATH; export attributes remain unknown; no positional arguments")
	}
	if len(o.Exports) > 0 {
		return o.Exports, nil
	}
	return o.Bodies, nil
}

// ReadError distinguishes byte acquisition from encoding failure without text matching.
type ReadError struct {
	Kind, Path string
	Err        error
}

func (e *ReadError) Error() string { return fmt.Sprintf("file %q: %v", e.Path, e.Err) }
func (e *ReadError) Unwrap() error { return e.Err }

// Read loads UTF-8 bytes unchanged. Invalid input does not create a snapshot.
func Read(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", &ReadError{"io_error", path, err}
	}
	if !utf8.Valid(data) {
		return "", &ReadError{"encoding_error", path, errors.New("expected UTF-8 (optional leading BOM); no decoding performed")}
	}
	return string(data), nil
}

// NewProject constructs the same private compiler input for both adapters.
func (o Options) NewProject(files []File, texts []string) (*compile.Project, error) {
	if len(files) != len(texts) {
		return nil, errors.New("compileinput: incomplete file acquisition")
	}
	if len(o.Exports) > 0 {
		return compile.NewProjectFromStandardExports(o.Project, texts)
	}
	modules := make([]compile.ModuleInput, len(files))
	for i, f := range files {
		modules[i] = compile.ModuleInput{Name: f.Name, Text: texts[i], AttributesKnownEmpty: o.AttributesKnownEmpty}
	}
	return compile.NewProject(o.Project, modules)
}

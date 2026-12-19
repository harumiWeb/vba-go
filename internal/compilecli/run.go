package compilecli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/harumiWeb/vba-go/internal/compile"
	"github.com/harumiWeb/vba-go/internal/compileinput"
	"github.com/harumiWeb/vba-go/internal/parser"
)

type completeWriter struct{ io.Writer }

func (w completeWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	return n, err
}

// dependencies permits bounded fault injection without test flags, global
// mutation, environment backdoors or a second production checking path.
type dependencies struct {
	read         func(string) (string, error)
	check        func(*compile.Project) (compile.ProjectResult, error)
	checkBody    func(*compile.Project) (compile.BodyInspection, error)
	checkProfile func(*compile.Project, string) (compile.StaticProfileInspection, error)
}

// Run executes the local command. It provides no asynchronous cancellation,
// timeout or resource-budget controller for the synchronous private checker.
func Run(args []string, out, errOut io.Writer) int {
	checkProfile := func(p *compile.Project, scope string) (compile.StaticProfileInspection, error) {
		if scope == compile.LongFunctionFeaturesStaticScope {
			return compile.CheckLongFunctionFeaturesProfile(p)
		}
		return compile.CheckStaticProfile(p)
	}
	return run(args, out, errOut, dependencies{read: compileinput.Read, check: compile.CheckProject, checkBody: compile.CheckStandardModuleBody, checkProfile: checkProfile})
}

// requestedJSON recognizes mode even after an earlier invalid flag, while not
// mistaking a file/project value or an argument following -- for a mode flag.
func requestedJSON(args []string) bool {
	requested := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		if !strings.HasPrefix(arg, "-") {
			continue
		}
		name, value, equals := strings.Cut(strings.TrimPrefix(arg, "-"), "=")
		name = strings.TrimPrefix(name, "-")
		switch name {
		case "project", "module", "standard-export", "scope":
			if !equals {
				i++
			}
		case "json":
			if !equals {
				requested = true
			} else if b, err := strconv.ParseBool(value); err == nil {
				requested = b
			}
		}
	}
	return requested
}

// requestedScope mirrors string flag consumption solely to select the failure
// envelope, even when parsing stops early. It never supplies compile input.
func requestedScope(args []string) string {
	selected := ""
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			break
		}
		if !strings.HasPrefix(args[i], "-") {
			continue
		}
		name, value, equals := strings.Cut(strings.TrimPrefix(args[i], "-"), "=")
		name = strings.TrimPrefix(name, "-")
		switch name {
		case "project", "module", "standard-export", "scope":
			if !equals {
				i++
				if i == len(args) {
					return selected
				}
				value = args[i]
			}
			if name == "scope" {
				selected = value
			}
		}
	}
	return selected
}

func isStaticProfileScope(scope string) bool {
	return scope == compile.SumToStaticScope || scope == compile.LongFunctionFeaturesStaticScope
}

func run(args []string, out, errOut io.Writer, deps dependencies) int {
	out = completeWriter{out}
	if len(args) > 0 && args[0] == "run" {
		return runLong(args[1:], out, errOut)
	}
	e := newEnvelope()
	if requestedScope(args) == compile.StandardModuleBodyScope {
		e.selectBody()
	} else if isStaticProfileScope(requestedScope(args)) {
		e.selectStaticProfile(requestedScope(args))
	}
	jsonMode := requestedJSON(args)
	emit := func(status int) int {
		var err error
		if jsonMode {
			err = json.NewEncoder(out).Encode(e)
		} else if e.Failure != nil {
			_, err = fmt.Fprintf(errOut, "%s: %s\n", e.Processing, e.Failure.Message)
		} else {
			err = renderText(out, e)
		}
		if err != nil {
			fmt.Fprintf(errOut, "output-error: %v\n", err)
			return 4
		}
		return status
	}
	fail := func(kind, message, stage string, path *string, status int) int {
		e.Processing = "input_error"
		if status == 4 {
			e.Processing = "failed"
			if kind == "cancelled" || kind == "timeout" {
				e.Processing = "interrupted"
			}
		}
		e.Verdict = nil
		if e.Processing != "completed" {
			e.ProfileResult = nil
		}
		e.DiagnosticsComplete = false
		e.Failure = &failure{Kind: kind, Message: message, Input: path, Stage: stage}
		return emit(status)
	}
	if len(args) == 1 && (args[0] == "--version" || args[0] == "-version" || args[0] == "version") {
		if _, err := fmt.Fprintf(out, "vba-go local development (%s)\n", e.Producer.GoVersion); err != nil {
			fmt.Fprintf(errOut, "output-error: %v\n", err)
			return 4
		}
		return 0
	}
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-help" || args[0] == "help") {
		if _, err := fmt.Fprintln(out, "usage: vba compile [--scope standard-module-body-v1|single-module-long-function-v1|single-module-long-function-features-v1] --project NAME (--module NAME=PATH ... | --standard-export PATH ...) [--attributes-known-empty] [--json]"); err != nil {
			fmt.Fprintf(errOut, "output-error: %v\n", err)
			return 4
		}
		return 0
	}
	if len(args) == 0 || args[0] != "compile" {
		return fail("argument_error", "expected compile subcommand", "arguments", nil, 2)
	}
	flags := flag.NewFlagSet("vba compile", flag.ContinueOnError)
	// Buffer usage/errors so JSON stdout stays a single object. Errors are
	// represented by failure, while explicit help remains ordinary help text.
	var flagOutput strings.Builder
	flags.SetOutput(&flagOutput)
	var options compileinput.Options
	options.Bind(flags)
	parsedJSON := false
	version := false
	selectedScope := ""
	scopeSpecified := false
	flags.Func("scope", "explicit static profile or body inspection; default: project inspection (schema 1)", func(value string) error {
		scopeSpecified = true
		selectedScope = value
		if value != compile.StandardModuleBodyScope && !isStaticProfileScope(value) {
			return fmt.Errorf("unknown scope %q; expected %s, %s or %s", value, compile.StandardModuleBodyScope, compile.SumToStaticScope, compile.LongFunctionFeaturesStaticScope)
		}
		return nil
	})
	flags.BoolVar(&parsedJSON, "json", false, "write the selected local result object to stdout (default schema 1; explicit body scope schema 2)")
	flags.BoolVar(&version, "version", false, "show local development version")
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			if _, err := io.WriteString(out, flagOutput.String()); err != nil {
				fmt.Fprintf(errOut, "output-error: %v\n", err)
				return 4
			}
			return 0
		}
		return fail("argument_error", err.Error(), "arguments", nil, 2)
	}
	// FlagSet stops at the first positional argument. That input is rejected
	// below, but its already recognized JSON mode must survive the rejection.
	if flags.NArg() == 0 {
		jsonMode = parsedJSON
	}
	if version {
		if len(args) != 2 {
			return fail("argument_error", "version must be requested alone", "arguments", nil, 2)
		}
		if _, err := fmt.Fprintf(out, "vba-go local development (%s)\n", e.Producer.GoVersion); err != nil {
			fmt.Fprintf(errOut, "output-error: %v\n", err)
			return 4
		}
		return 0
	}
	if scopeSpecified && selectedScope == compile.StandardModuleBodyScope {
		e.selectBody()
	} else if scopeSpecified && isStaticProfileScope(selectedScope) {
		e.selectStaticProfile(selectedScope)
	}
	files, err := options.Files(flags.Args())
	if err != nil {
		return fail("argument_error", err.Error(), "arguments", nil, 2)
	}
	e.Input = &input{ProjectName: options.Project, Modules: []moduleInput{}}
	for i, file := range files {
		m := moduleInput{Index: i, Kind: "standard", Format: "body", Name: new(file.Name), NameOrigin: "explicit logical input", AttributesKnownEmpty: options.AttributesKnownEmpty, AttributesOrigin: "unknown"}
		if options.AttributesKnownEmpty {
			m.AttributesOrigin = "caller assertion"
		}
		if len(options.Exports) > 0 {
			m.Format = "standard_export"
			m.Name = nil
			m.NameOrigin = "unknown"
		}
		e.Input.Modules = append(e.Input.Modules, m)
	}
	texts := make([]string, len(files))
	for i, file := range files {
		texts[i], err = deps.read(file.Path)
		if err != nil {
			kind := "io_error"
			if readErr, ok := errors.AsType[*compileinput.ReadError](err); ok {
				kind = readErr.Kind
			}
			return fail(kind, err.Error(), "read_input", new(file.Path), 2)
		}
		hash := sha256.Sum256([]byte(texts[i]))
		id := fmt.Sprintf("source-%d", i+1)
		e.Sources = append(e.Sources, sourceInfo{id, file.Path, "UTF-8", len(texts[i]), hex.EncodeToString(hash[:])})
		e.Input.Modules[i].SourceID = new(id)
	}
	project, err := options.NewProject(files, texts)
	if err != nil {
		return fail("internal_failure", err.Error(), "read_input", nil, 4)
	}
	if e.BodyResult == nil {
		e.Scope = new(scope)
	}
	e.Specification = &specification{"MS-VBAL", "3.0", "2026-08-18", "5a844dc540fd44903019c0e2c5dc90d1b402eef642ae41386478add3b591c262"}
	e.Coverage = &coverage{Complete: false, Reasons: []string{"unverified"}}
	var result compile.ProjectResult
	var inspection compile.BodyInspection
	var profile compile.StaticProfileInspection
	var checkErr error
	if e.ProfileResult != nil {
		profile, checkErr = deps.checkProfile(project, selectedScope)
		result = profile.Project
	} else if e.BodyResult != nil {
		inspection, checkErr = deps.checkBody(project)
		result = inspection.Project
	} else {
		result, checkErr = deps.check(project)
	}
	if checkErr != nil {
		// CheckProject currently discards partial evidence on error. Preserve
		// acquired sources but never invent completed diagnostics or coverage.
		kind := "internal_failure"
		if errors.Is(checkErr, context.Canceled) {
			kind = "cancelled"
		}
		if errors.Is(checkErr, context.DeadlineExceeded) {
			kind = "timeout"
		}
		if errors.Is(checkErr, parser.ErrSourceTooLarge) {
			kind = "resource_limit"
		}
		return fail(kind, checkErr.Error(), "read_input", nil, 4)
	}
	if err := e.project(result); err != nil {
		e.Coverage = &coverage{Complete: false, Reasons: []string{"unverified"}}
		return fail("internal_failure", err.Error(), "check_project", nil, 4)
	}
	if e.BodyResult != nil {
		if err := e.body(inspection); err != nil {
			e.Coverage = &coverage{Complete: false, Reasons: []string{"unverified"}}
			return fail("internal_failure", err.Error(), "check_body", nil, 4)
		}
		return emit(verdictExit(*e.Verdict))
	}
	if e.ProfileResult != nil {
		if err := e.staticProfile(profile); err != nil {
			e.Coverage = &coverage{Complete: false, Reasons: []string{"unverified"}}
			return fail("internal_failure", err.Error(), "check_profile", nil, 4)
		}
		return emit(verdictExit(*e.Verdict))
	}
	return emit(e.finish())
}

func renderText(out io.Writer, e envelope) error {
	if _, err := fmt.Fprintf(out, "compile: %s / %s; %s\n", e.Processing, *e.Verdict, *e.Scope); err != nil {
		return err
	}
	if e.ProfileResult != nil {
		if _, err := fmt.Fprintf(out, "profile %s: %s; complete=%t; lowering=%s; runtime=%s; Microsoft observation=%s\n", e.ProfileResult.Scope, *e.ProfileResult.Verdict, e.ProfileResult.Coverage.Complete, e.ProfileResult.LoweringSupport, e.ProfileResult.RuntimeSupport, e.ProfileResult.MicrosoftObservation); err != nil {
			return err
		}
		if e.ProjectResult != nil {
			if _, err := fmt.Fprintf(out, "project %s: %s; complete=%t; reasons=%v\n", e.ProjectResult.Scope, *e.ProjectResult.Verdict, e.ProjectResult.Coverage.Complete, e.ProjectResult.Coverage.Reasons); err != nil {
				return err
			}
		}
		for _, check := range e.ProfileResult.Checks {
			if _, err := fmt.Fprintf(out, "  check %s: complete=%t; reasons=%v\n", check.ID, check.Complete, check.Reasons); err != nil {
				return err
			}
		}
	}
	if e.BodyResult != nil {
		for _, r := range []*scopedResult{e.BodyResult, e.ProjectResult} {
			if _, err := fmt.Fprintf(out, "scope %s: %s; complete=%t; reasons=%v\n", r.Scope, *r.Verdict, r.Coverage.Complete, r.Coverage.Reasons); err != nil {
				return err
			}
			for _, c := range r.Coverage.Checks {
				if _, err := fmt.Fprintf(out, "  check %s: complete=%t; reasons=%v\n", c.ID, c.Complete, c.Reasons); err != nil {
					return err
				}
			}
		}
	}
	for i, s := range e.Sources {
		m := e.Input.Modules[i]
		name := "unknown"
		if m.Name != nil {
			name = *m.Name
		}
		if _, err := fmt.Fprintf(out, "%s: path %q; module %d %q; UTF-8 bytes=%d sha256=%s\n", s.ID, s.Path, m.Index, name, s.ByteLength, s.SHA256); err != nil {
			return err
		}
	}
	if e.BodyResult != nil {
		for _, r := range []*scopedResult{e.BodyResult, e.ProjectResult} {
			if _, err := fmt.Fprintf(out, "diagnostics for %s:\n", r.Scope); err != nil {
				return err
			}
			if err := renderFindings(out, r.Diagnostics); err != nil {
				return err
			}
		}
		return nil
	}
	if e.ProfileResult != nil {
		if _, err := fmt.Fprintln(out, "project diagnostics:"); err != nil {
			return err
		}
		if err := renderFindings(out, e.ProjectResult.Diagnostics); err != nil {
			return err
		}
		if _, err := fmt.Fprintln(out, "profile diagnostics:"); err != nil {
			return err
		}
	}
	return renderFindings(out, e.Diagnostics)
}

func renderFindings(out io.Writer, findings []finding) error {
	for _, f := range findings {
		where := "project (no source location)"
		if p := f.Primary; p != nil {
			where = fmt.Sprintf("%s:%d:%d bytes[%d,%d)", p.SourceID, p.Display.Start.Line, p.Display.Start.Column, p.Start, p.End)
		}
		if _, err := fmt.Fprintf(out, "%s: %s: %s [%s]\n", where, f.Kind, f.Message, f.InternalCode); err != nil {
			return err
		}
		for _, r := range f.Related {
			p := r.Location
			if _, err := fmt.Fprintf(out, "  %s: %s:%d:%d bytes[%d,%d)\n", r.Role, p.SourceID, p.Display.Start.Line, p.Display.Start.Column, p.Start, p.End); err != nil {
				return err
			}
		}
	}
	return nil
}

// compilecheck is a development adapter for the limited internal compiler.
// Its flags, text output and process statuses are not public compatibility APIs.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/harumiWeb/vba-go/internal/compile"
	"github.com/harumiWeb/vba-go/internal/compileinput"
	"github.com/harumiWeb/vba-go/internal/source"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("compilecheck", flag.ContinueOnError)
	flags.SetOutput(errOut)
	var options compileinput.Options
	options.Bind(flags)
	var references referenceOptions
	references.bind(flags)
	var assumptionsPath string
	var limitedSpecified, assumptionsSpecified bool
	flags.Func("limited-check", "opt in to the development-only two-module-long-v1 conditional check", func(value string) error {
		if limitedSpecified {
			return errors.New("limited-check may be specified at most once")
		}
		limitedSpecified = true
		if value != "two-module-long-v1" {
			return errors.New("limited-check supports only two-module-long-v1")
		}
		return nil
	})
	flags.Func("limited-assumptions", "supplier assumption JSON for -limited-check two-module-long-v1", func(value string) error {
		if assumptionsSpecified {
			return errors.New("limited-assumptions may be specified at most once")
		}
		assumptionsSpecified, assumptionsPath = true, value
		if strings.TrimSpace(value) == "" {
			return errors.New("limited-assumptions requires a path")
		}
		return nil
	})
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		if limitedSpecified {
			return reportLimitedFailure(errOut, "input-error", errors.New("flags could not be processed"))
		}
		fmt.Fprintln(errOut, "input-error: flags could not be processed")
		return 2
	}
	files, err := options.Files(flags.Args())
	if err != nil {
		if limitedSpecified {
			return reportLimitedFailure(errOut, "input-error", err)
		}
		fmt.Fprintf(errOut, "input-error: %v\n", err)
		return 2
	}
	if err := references.validate(options); err != nil {
		if limitedSpecified {
			return reportLimitedFailure(errOut, "input-error", err)
		}
		fmt.Fprintf(errOut, "input-error: %v\n", err)
		return 2
	}
	if assumptionsSpecified && !limitedSpecified {
		fmt.Fprintln(errOut, "input-error: limited-assumptions requires -limited-check two-module-long-v1")
		return 2
	}
	paths := make([]string, len(files))
	texts := make([]string, len(files))
	for i, file := range files {
		paths[i] = file.Path
		texts[i], err = compileinput.Read(file.Path)
		if err != nil {
			if limitedSpecified {
				return reportLimitedFailure(errOut, "read-error", err)
			}
			fmt.Fprintf(errOut, "input-error: %v\n", err)
			return 2
		}
	}
	project, err := references.newProject(options, files, texts)
	if err != nil {
		if limitedSpecified {
			return reportLimitedFailure(errOut, "input-error", err)
		}
		fmt.Fprintf(errOut, "input-error: %v\n", err)
		return 2
	}
	locations := make(map[source.Snapshot]string, len(files))
	if limitedSpecified {
		assumptions := compile.LimitedAssumptions{}
		missing := "assumptions file was not supplied"
		var assumptionsData []byte
		if assumptionsSpecified {
			data, readErr := os.ReadFile(assumptionsPath)
			if readErr != nil {
				return reportLimitedFailure(errOut, "read-error", readErr)
			}
			assumptionsData = data
			var decodeErr error
			assumptions, missing, decodeErr = decodeAssumptions(data)
			if decodeErr != nil {
				return reportLimitedFailure(errOut, "input-error", decodeErr)
			}
		}
		limited := compile.LimitedCheckResult{Result: "insufficient"}
		if len(files) == 2 && len(options.Exports) == 0 {
			limited, err = compile.CheckTwoModuleLimited(project, assumptions)
		} else {
			limited.Project, err = compile.CheckProject(project)
			limited.Reasons = append(limited.Reasons, compile.LimitedReason{Code: "scope-outside", Basis: "limited check requires exactly two explicit standard-module bodies"})
			for _, group := range []string{"input-structure", "physical-shape", "declarations-signatures", "binding-types-assignment", "call-callee", "dependencies-attribution"} {
				limited.Groups = append(limited.Groups, compile.LimitedGroupSummary{Name: group, State: "pending", Count: 1})
				limited.Obligations = append(limited.Obligations, compile.LimitedObligation{Group: group, ID: "scope-outside", Section: "ADR-0005", State: "pending", Basis: "finite obligations not established outside the supported input shape"})
			}
		}
		if err != nil {
			return reportLimitedFailure(errOut, "processing-error", err)
		}
		if assumptionsSpecified {
			sum := sha256.Sum256(assumptionsData)
			limited.AssumptionsPath = assumptionsPath
			limited.AssumptionsSHA256 = hex.EncodeToString(sum[:])
			limited.AssumptionsOriginal = append([]byte(nil), assumptionsData...)
		}
		if missing != "" {
			limited.Reasons = append(limited.Reasons, compile.LimitedReason{Code: "source-context-unverified", Basis: missing})
		}
		if projectViolationCount(limited.Project) > 0 {
			limited.Result = "violation"
		}
		for i, module := range limited.Project.Modules {
			locations[module.Source] = fmt.Sprintf("%q (module %q)", paths[i], module.Name)
		}
		limitedOut := &errorTrackingWriter{writer: out}
		writeProjectInspection(limitedOut, limited.Project, options, references, paths, locations)
		writeLimitedResult(limitedOut, limited, assumptions, references, missing, locations)
		if limitedOut.err != nil {
			return reportLimitedFailure(errOut, "output-error", limitedOut.err)
		}
		if limited.Result == "violation" || projectViolationCount(limited.Project) != 0 {
			return 1
		}
		if limited.Result == "conditional-pass" {
			return 0
		}
		return 3
	}
	result, err := compile.CheckProject(project)
	if err != nil {
		fmt.Fprintf(errOut, "processing-error: %v\n", err)
		return 2
	}
	for i, module := range result.Modules {
		locations[module.Source] = fmt.Sprintf("%q (module %q)", paths[i], module.Name)
	}
	writeProjectInspection(out, result, options, references, paths, locations)
	if projectViolationCount(result) != 0 {
		return 1
	}
	return 3
}

func reportLimitedFailure(errOut io.Writer, kind string, err error) int {
	fmt.Fprintln(errOut, "limited-check two-module-long-v1: failed")
	fmt.Fprintf(errOut, "%s: %v\n", kind, err)
	return 2
}

type errorTrackingWriter struct {
	writer io.Writer
	err    error
}

func (w *errorTrackingWriter) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	n, err := w.writer.Write(p)
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	w.err = err
	return n, err
}

func projectViolationCount(result compile.ProjectResult) int {
	n := len(result.Violations)
	for _, module := range result.Modules {
		n += len(module.Result.Violations)
	}
	return n
}

func writeProjectInspection(out io.Writer, result compile.ProjectResult, options compileinput.Options, references referenceOptions, paths []string, locations map[source.Snapshot]string) {
	position := func(span source.Span) string { return formatPosition(span, locations) }
	violations, gaps := len(result.Violations), len(result.Gaps)
	if references.complete {
		fmt.Fprintf(out, "internal compile inspection: project %q; reference names caller-asserted complete (including implicit references)=%q; reference metadata unknown; attributes-known-empty=%t\n", options.Project, references.names, options.AttributesKnownEmpty)
	} else {
		fmt.Fprintf(out, "internal compile inspection: project %q; reference names/metadata unknown; attributes-known-empty=%t\n", options.Project, options.AttributesKnownEmpty)
	}
	for _, v := range result.Violations {
		fmt.Fprintf(out, "%s: violation %s\n  related: %s\n", position(v.Span), v.Code, position(v.Previous))
	}
	for _, g := range result.Gaps {
		fmt.Fprintf(out, "%s: incomplete %s: %s\n", position(g.Span), g.Code, g.Message)
	}
	for i, module := range result.Modules {
		r := module.Result
		violations += len(r.Violations)
		gaps += len(r.Gaps)
		fmt.Fprintf(out, "module %q file %q: checked associations: literal-assignments=%d value-assignments=%d calls=%d jumps=%d; violations=%d gaps=%d\n", module.Name, paths[i], len(r.Assignments), len(r.ValueAssignments), len(r.Calls), len(r.Jumps), len(r.Violations), len(r.Gaps))
		for _, v := range r.Violations {
			fmt.Fprintf(out, "%s: violation %s\n  related: %s\n", position(v.Span), v.Code, position(v.Previous))
		}
		for _, g := range r.Gaps {
			fmt.Fprintf(out, "%s: incomplete %s: %s\n", position(g.Span), g.Code, g.Message)
		}
	}
	fmt.Fprintf(out, "inspection: violations=%d gaps=%d; whole-project validity not established; no execution performed\n", violations, gaps)
}

func formatPosition(span source.Span, locations map[source.Snapshot]string) string {
	if !span.HasLocation() {
		return "project (no source location)"
	}
	start, end := span.Bounds()
	prefix := span.Source().Text()[:start]
	line := strings.Count(prefix, "\n") + 1
	column := start - strings.LastIndexByte(prefix, '\n')
	return fmt.Sprintf("%s:%d:%d bytes[%d,%d)", locations[span.Source()], line, column, start, end)
}

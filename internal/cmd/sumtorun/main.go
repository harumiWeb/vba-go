// Command sumtorun is an internal development runner for the first Long VM slice.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strconv"

	"github.com/harumiWeb/vba-go/internal/compile"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr *os.File) int {
	flags := flag.NewFlagSet("sumtorun", flag.ContinueOnError)
	flags.SetOutput(stderr)
	budget := flags.Uint64("budget", 1_000_000, "maximum VM operations")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() != 3 {
		fmt.Fprintln(stderr, "usage: sumtorun [--budget count] <source.bas> <function> <Long argument>")
		return 2
	}
	argument, err := strconv.ParseInt(flags.Arg(2), 10, 32)
	if err != nil {
		fmt.Fprintln(stderr, "invalid_input: argument must be a signed VBA.Long decimal")
		return 2
	}
	source, err := os.ReadFile(flags.Arg(0))
	if err != nil {
		fmt.Fprintf(stderr, "invalid_input: read source: %v\n", err)
		return 2
	}
	result, err := compile.ExecuteLongFunction(context.Background(), compile.Input{
		ProjectName: "ExecutionExperiment", ModuleName: "ExecutionModule",
		Text: string(source), AttributesKnownEmpty: true,
	}, flags.Arg(1), int32(argument), *budget)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "VBA.%s %d\n", result.Value.Type, result.Value.Long)
	return 0
}

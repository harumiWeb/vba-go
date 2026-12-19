// vba provides the scoped, compile-only local command from ADR-0003.
package main

import (
	"os"
	"os/signal"
	"syscall"

	"github.com/harumiWeb/vba-go/internal/compilecli"
)

func main() {
	// Report a broken stdout as an output failure where the OS permits it.
	// This does not install a compile cancellation or forced-kill handler.
	signal.Ignore(syscall.SIGPIPE)
	os.Exit(compilecli.Run(os.Args[1:], os.Stdout, os.Stderr))
}

// Command pci-explorer is a terminal explorer for PCI and USB devices.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/vpoluyaktov/pci-explorer/internal/collect"
	"github.com/vpoluyaktov/pci-explorer/internal/ui"
)

var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr, ui.Run))
}

// run parses args, wires the collector to the UI and returns the exit status.
func run(ctx context.Context, args []string, stdout, stderr io.Writer, show func(context.Context, ui.Options) error) int {
	flags := flag.NewFlagSet("pci-explorer", flag.ContinueOnError)
	flags.SetOutput(stderr)
	sysroot := flags.String("sysroot", "", "read /sys, /proc, /lib and /etc under `DIR` instead of the live system")
	showVersion := flags.Bool("version", false, "print the version and exit")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() > 0 {
		return report(stderr, 2, "unexpected argument %q", flags.Arg(0))
	}
	if *showVersion {
		if _, err := fmt.Fprintln(stdout, "pci-explorer", version); err != nil {
			return report(stderr, 1, "%v", err)
		}
		return 0
	}
	if *sysroot != "" {
		info, err := os.Stat(*sysroot)
		if err != nil {
			return report(stderr, 1, "sysroot: %v", err)
		}
		if !info.IsDir() {
			return report(stderr, 1, "sysroot: %s is not a directory", *sysroot)
		}
	}
	err := show(ctx, ui.Options{Source: collect.New(*sysroot), Sysroot: *sysroot, Version: version})
	if err != nil {
		return report(stderr, 1, "%v", err)
	}
	return 0
}

// report prints an error line and returns status; a failure to print changes nothing.
func report(stderr io.Writer, status int, format string, args ...any) int {
	_, _ = fmt.Fprintf(stderr, "pci-explorer: "+format+"\n", args...)
	return status
}

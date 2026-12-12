// Command aif is the Factory: the control plane of AIF. `aif serve` stores
// integrations, runs each as local DIF runtimes or as a Deployment in
// Kubernetes (--orchestrator), and serves the API of api/openapi.yaml and
// the web UI.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"syscall"
)

// version is the version of the Factory. /api/health reports it. A release
// build sets it with -ldflags "-X main.version=<version>" (see Dockerfile);
// a build from source without that reports "dev".
var version = "dev"

// Exit codes.
const (
	exitOK      = 0
	exitFailure = 1 // a startup or runtime failure
	exitUsage   = 2 // bad arguments
)

const usage = `Usage: aif <command> [options]

Commands:
  serve     Run the Factory
  probe     GET a URL and exit 0 when it answers 2xx (an exec probe)
  version   Print the version

Run "aif serve --help" for the options of serve.
`

func main() {
	// SIGINT is Ctrl+C, and Ctrl+Break on Windows. SIGTERM is what a
	// supervisor sends, and what Windows turns a closing console into.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// run is main without the process: it returns the exit code.
func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return exitUsage
	}
	switch args[0] {
	case "serve":
		opts, err := parseServe(args[1:], getenv, stderr)
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		if err != nil {
			fmt.Fprintf(stderr, "aif serve: %v\n", err)
			return exitUsage
		}
		if err := serve(ctx, opts, stderr); err != nil {
			fmt.Fprintf(stderr, "aif serve: %v\n", err)
			return exitFailure
		}
		return exitOK
	case "probe":
		return probe(ctx, args[1:], stderr)
	case "version", "--version":
		fmt.Fprintln(stdout, versionLine())
		return exitOK
	case "help", "--help", "-h":
		fmt.Fprint(stdout, usage)
		return exitOK
	default:
		fmt.Fprintf(stderr, "aif: unknown command %q\n\n%s", args[0], usage)
		return exitUsage
	}
}

// versionLine is the version with, when the build recorded it, the commit it
// was built from.
func versionLine() string {
	line := "aif " + version
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" && s.Value != "" {
				line += " (" + s.Value[:min(len(s.Value), 12)] + ")"
			}
		}
	}
	return line + " " + runtime.Version() + " " + runtime.GOOS + "/" + runtime.GOARCH
}

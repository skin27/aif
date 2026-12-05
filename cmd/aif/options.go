package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"github.com/skin27/aif/internal/api"
)

// options is what `aif serve` was asked to do.
type options struct {
	addr         string
	dataDir      string
	difBin       string
	webDir       string
	pollInterval time.Duration
	allowRemote  bool
	seeds        []seed
}

// seed is one --seed id=path: an integration to create from a DIL file when
// no integration has that id.
type seed struct {
	id   string
	path string
}

type seedFlag []seed

func (s *seedFlag) String() string { return fmt.Sprint(len(*s), " seeds") }

func (s *seedFlag) Set(value string) error {
	id, path, ok := strings.Cut(value, "=")
	if !ok || path == "" {
		return errors.New("must be id=path")
	}
	if !api.ValidID(id) {
		return fmt.Errorf("%q is not an integration id: lowercase letters, digits and hyphens, starting with a letter, at most 40 characters", id)
	}
	for _, have := range *s {
		if have.id == id {
			return fmt.Errorf("the id %q is seeded twice", id)
		}
	}
	*s = append(*s, seed{id: id, path: path})
	return nil
}

// parseServe reads the options of serve. A flag wins over its environment
// variable, which wins over the default.
func parseServe(args []string, getenv func(string) string, stderr io.Writer) (options, error) {
	env := func(name, fallback string) string {
		if v := getenv(name); v != "" {
			return v
		}
		return fallback
	}
	var opts options
	var seeds seedFlag
	flags := flag.NewFlagSet("aif serve", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&opts.addr, "addr", env("AIF_ADDR", "127.0.0.1:8080"), "address to listen on (AIF_ADDR)")
	flags.StringVar(&opts.dataDir, "data", env("AIF_DATA_DIR", "./data"), "directory for the database and the runtimes (AIF_DATA_DIR)")
	flags.StringVar(&opts.difBin, "dif-bin", env("AIF_DIF_BIN", ""), "the dif executable that runs integrations (AIF_DIF_BIN)")
	flags.StringVar(&opts.webDir, "web-dir", env("AIF_WEB_DIR", ""), "directory of the built web UI; without it a placeholder page is served (AIF_WEB_DIR)")
	flags.DurationVar(&opts.pollInterval, "poll-interval", 2*time.Second, "how often every runtime is asked for its status")
	flags.BoolVar(&opts.allowRemote, "allow-remote", false, "allow an address that is not loopback; the API has no authentication")
	flags.Var(&seeds, "seed", "id=path: create the integration id from the DIL file at path, running, unless it exists (repeatable)")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return options{}, err
		}
		// The flag package has printed the error and the usage.
		return options{}, errors.New("bad arguments")
	}
	opts.seeds = seeds
	if flags.NArg() > 0 {
		return options{}, fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	if opts.pollInterval < 100*time.Millisecond || opts.pollInterval > time.Minute {
		return options{}, fmt.Errorf("--poll-interval %v: must be between 100ms and 1m", opts.pollInterval)
	}
	if opts.dataDir == "" {
		return options{}, errors.New("--data: no directory given")
	}
	host, _, err := net.SplitHostPort(opts.addr)
	if err != nil {
		return options{}, fmt.Errorf("--addr %q: %w", opts.addr, err)
	}
	if !opts.allowRemote && !loopback(host) {
		return options{}, fmt.Errorf("--addr %q is not a loopback address, and the API has no authentication: "+
			"anyone who reaches it can run programs on this machine. Use 127.0.0.1, or give --allow-remote", opts.addr)
	}
	return opts, nil
}

// loopback reports whether listening on host is reachable from this machine
// only. An empty host is every interface.
func loopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

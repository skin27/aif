package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// probeTimeout is how long `aif probe` waits for its answer by default:
// below the timeoutSeconds of the probes that run it.
const probeTimeout = 2 * time.Second

// probe is `aif probe [--timeout d] <url>`: one GET, and exit 0 when it
// answers 2xx. It is the exec probe of a Factory that listens on loopback
// only, which the kubelet's httpGet probes, aimed at the pod's IP, cannot
// reach; the distroless image has no shell or curl.
func probe(ctx context.Context, args []string, stderr io.Writer) int {
	flags := flag.NewFlagSet("aif probe", flag.ContinueOnError)
	flags.SetOutput(stderr)
	timeout := flags.Duration("timeout", probeTimeout, "how long to wait for the answer")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if flags.NArg() != 1 {
		fmt.Fprintln(stderr, "aif probe: give one URL, such as http://127.0.0.1:8080/api/health")
		return exitUsage
	}
	target := flags.Arg(0)
	if u, err := url.Parse(target); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		fmt.Fprintf(stderr, "aif probe: %q is not an http or https URL\n", target)
		return exitUsage
	}
	if *timeout <= 0 {
		fmt.Fprintln(stderr, "aif probe: --timeout must be above zero")
		return exitUsage
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		fmt.Fprintf(stderr, "aif probe: %v\n", err)
		return exitUsage
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		fmt.Fprintf(stderr, "aif probe: %v\n", err)
		return exitFailure
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10)) // the answer is not looked at
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		fmt.Fprintf(stderr, "aif probe: %s answered %d\n", target, resp.StatusCode)
		return exitFailure
	}
	return exitOK
}

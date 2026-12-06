package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/skin27/aif/internal/agent"
	"github.com/skin27/aif/internal/agent/claude"
	"github.com/skin27/aif/internal/api"
	"github.com/skin27/aif/internal/auth"
	"github.com/skin27/aif/internal/fleet"
	"github.com/skin27/aif/internal/sentinel"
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

	// The assistant.
	agentModel  string
	agentEffort string
	agentBudget int64
	// agentScript is a script of the scripted model, which only a binary
	// built with the tag aifscripted takes (see scripted.go).
	agentScript string

	// Where the integrations run: orchestratorProcess or
	// orchestratorKubernetes, and for Kubernetes the namespace, the
	// kubeconfig ("" in the cluster), the runtime image and how monitor
	// ports are reached.
	orchestrator  string
	namespace     string
	kubeconfig    string
	runtimeImage  string
	monitorAccess string
	// rolloutDeadline is how long a deployed version may take to be ready.
	rolloutDeadline time.Duration
	// workbenchURL is a workbench that runs already, with its token; ""
	// starts a local one.
	workbenchURL   string
	workbenchToken string

	// autoscaleInterval is how often the autoscaler looks, and
	// sentinelTick how often the sentinel's schedule is looked at.
	autoscaleInterval time.Duration
	sentinelTick      time.Duration

	// Authentication: with an OpenID Connect issuer the Factory runs in
	// oidc mode, without one in open mode.
	publicURL        string
	oidcIssuer       string
	oidcClientID     string
	oidcClientSecret string
	oidcRolesClaim   string
	oidcRoles        roleFlag
	// oidcPayloadGroup is the group of the roles claim that gives access to
	// payloads; "" gives it to nobody.
	oidcPayloadGroup string
}

// roleFlag is the repeatable --oidc-role role=group: the groups of the
// issuer's roles claim that give a role.
type roleFlag map[auth.Role][]string

func (f *roleFlag) String() string { return fmt.Sprint(len(*f), " role mappings") }

func (f *roleFlag) Set(value string) error {
	role, group, ok := strings.Cut(value, "=")
	if !ok || group == "" {
		return errors.New("must be role=group")
	}
	r := auth.Role(role)
	if !r.Valid() {
		return fmt.Errorf("%q is not a role: viewer, operator, approver or admin", role)
	}
	if *f == nil {
		*f = roleFlag{}
	}
	(*f)[r] = append((*f)[r], group)
	return nil
}

// The orchestrators.
const (
	orchestratorProcess    = "process"
	orchestratorKubernetes = "kubernetes"
)

// serviceAccountDir is where Kubernetes mounts a pod's service account: its
// namespace file says the Factory runs in a pod, and in which namespace.
var serviceAccountDir = "/var/run/secrets/kubernetes.io/serviceaccount"

// podNamespace is the namespace of the pod the Factory runs in, or "" when
// it does not run in one.
func podNamespace() string {
	raw, err := os.ReadFile(filepath.Join(serviceAccountDir, "namespace"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

// needsDif reports whether the Factory runs dif itself: the local
// processes of the process orchestrator, or a local workbench.
func (o options) needsDif() bool {
	return o.orchestrator == orchestratorProcess || o.workbenchURL == ""
}

// extraFlags adds the flags of build-tagged files.
var extraFlags []func(flags *flag.FlagSet, opts *options)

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
	flags.BoolVar(&opts.allowRemote, "allow-remote", false, "allow an address that is not loopback; needs --oidc-issuer, so that remote users sign in")
	flags.StringVar(&opts.publicURL, "public-url", env("AIF_PUBLIC_URL", ""), "the URL browsers reach the Factory at, such as https://aif.example; needed with --oidc-issuer (AIF_PUBLIC_URL)")
	flags.StringVar(&opts.oidcIssuer, "oidc-issuer", env("AIF_OIDC_ISSUER", ""), "the OpenID Connect issuer users sign in with; without it the Factory runs in open mode, on loopback only (AIF_OIDC_ISSUER)")
	flags.StringVar(&opts.oidcClientID, "oidc-client-id", env("AIF_OIDC_CLIENT_ID", ""), "the Factory's client id at the issuer; its secret, if it has one, is AIF_OIDC_CLIENT_SECRET or AIF_OIDC_CLIENT_SECRET_FILE (AIF_OIDC_CLIENT_ID)")
	flags.StringVar(&opts.oidcRolesClaim, "oidc-roles-claim", env("AIF_OIDC_ROLES_CLAIM", "groups"), "the claim of the ID token that holds the user's groups (AIF_OIDC_ROLES_CLAIM)")
	flags.Var(&opts.oidcRoles, "oidc-role", "role=group: members of the group get the role, one of viewer, operator, approver, admin, and the roles before it (repeatable)")
	flags.StringVar(&opts.oidcPayloadGroup, "oidc-payload-group", env("AIF_OIDC_PAYLOAD_GROUP", ""), "the group of the roles claim whose members have access to payloads (the message at a state of a trace), beside their roles; without it nobody signed in has it (AIF_OIDC_PAYLOAD_GROUP)")
	flags.Var(&seeds, "seed", "id=path: create the integration id from the DIL file at path, running, unless it exists (repeatable)")
	flags.StringVar(&opts.agentModel, "agent-model", env("AIF_AGENT_MODEL", claude.DefaultModel), "the model of the assistant (AIF_AGENT_MODEL)")
	flags.StringVar(&opts.agentEffort, "agent-effort", env("AIF_AGENT_EFFORT", claude.DefaultEffort), "the effort of the assistant: "+strings.Join(claude.Efforts, ", ")+" (AIF_AGENT_EFFORT)")
	budget := int64(agent.DefaultBudget)
	if raw := getenv("AIF_AGENT_SESSION_BUDGET"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return options{}, fmt.Errorf("AIF_AGENT_SESSION_BUDGET %q: not a whole number", raw)
		}
		budget = n
	}
	flags.Int64Var(&opts.agentBudget, "agent-session-budget", budget, "the most tokens one conversation with the assistant may use (AIF_AGENT_SESSION_BUDGET)")
	flags.StringVar(&opts.orchestrator, "orchestrator", env("AIF_ORCHESTRATOR", orchestratorProcess), "what runs the integrations: process or kubernetes (AIF_ORCHESTRATOR)")
	inPod := podNamespace()
	flags.StringVar(&opts.namespace, "namespace", env("AIF_NAMESPACE", cmpOr(inPod, "aif")), "the Kubernetes namespace of the integrations; default the pod's own, else aif (AIF_NAMESPACE)")
	flags.StringVar(&opts.kubeconfig, "kubeconfig", env("KUBECONFIG", ""), "a kubeconfig, for a Factory outside the cluster; default the in-cluster configuration (KUBECONFIG)")
	flags.StringVar(&opts.runtimeImage, "runtime-image", env("AIF_RUNTIME_IMAGE", "dif:dev"), "the DIF image of the runtime pods (AIF_RUNTIME_IMAGE)")
	flags.StringVar(&opts.monitorAccess, "monitor-access", env("AIF_MONITOR_ACCESS", ""), "how runtime pods' monitor ports are reached: direct (default in a pod) or proxy (default with a kubeconfig) (AIF_MONITOR_ACCESS)")
	deadline := 2 * time.Minute
	if raw := getenv("AIF_ROLLOUT_DEADLINE"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil {
			return options{}, fmt.Errorf("AIF_ROLLOUT_DEADLINE %q: not a duration", raw)
		}
		deadline = d
	}
	flags.DurationVar(&opts.rolloutDeadline, "rollout-deadline", deadline, "how long a deployed version may take to become ready before it is reverted (AIF_ROLLOUT_DEADLINE)")
	flags.StringVar(&opts.workbenchURL, "workbench-url", env("AIF_WORKBENCH_URL", ""), "the MCP URL of a workbench that runs already; its token is AIF_WORKBENCH_TOKEN or AIF_WORKBENCH_TOKEN_FILE; default a local workbench (AIF_WORKBENCH_URL)")
	flags.DurationVar(&opts.autoscaleInterval, "autoscale-interval", fleet.DefaultAutoscaleInterval, "how often the autoscaler looks at the integrations whose autoscaling is on")
	flags.DurationVar(&opts.sentinelTick, "sentinel-tick", sentinel.DefaultTick, "how often the sentinel's schedule is looked at; its interval is set in the API")
	for _, add := range extraFlags {
		add(flags, &opts)
	}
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
	if !slices.Contains(claude.Efforts, opts.agentEffort) {
		return options{}, fmt.Errorf("--agent-effort %q: must be one of %s", opts.agentEffort, strings.Join(claude.Efforts, ", "))
	}
	if opts.agentModel == "" {
		return options{}, errors.New("--agent-model: no model given")
	}
	if opts.agentBudget < 1000 {
		return options{}, fmt.Errorf("--agent-session-budget %d: must be at least 1000 tokens", opts.agentBudget)
	}
	if opts.dataDir == "" {
		return options{}, errors.New("--data: no directory given")
	}
	if opts.autoscaleInterval < 100*time.Millisecond || opts.autoscaleInterval > 5*time.Minute {
		return options{}, fmt.Errorf("--autoscale-interval %v: must be between 100ms and 5m", opts.autoscaleInterval)
	}
	if opts.sentinelTick < 100*time.Millisecond || opts.sentinelTick > time.Minute {
		return options{}, fmt.Errorf("--sentinel-tick %v: must be between 100ms and 1m", opts.sentinelTick)
	}
	if err := checkOrchestrator(&opts, getenv); err != nil {
		return options{}, err
	}
	if err := checkAuth(&opts, getenv); err != nil {
		return options{}, err
	}
	host, _, err := net.SplitHostPort(opts.addr)
	if err != nil {
		return options{}, fmt.Errorf("--addr %q: %w", opts.addr, err)
	}
	if !opts.allowRemote && !loopback(host) {
		return options{}, fmt.Errorf("--addr %q is not a loopback address: anyone who reaches it could run programs on this machine. "+
			"Use 127.0.0.1, or give --allow-remote with --oidc-issuer, so that users sign in", opts.addr)
	}
	return opts, nil
}

// checkAuth checks the options of authentication and reads the client's
// secret. Remote access needs an issuer: the Factory does not start with
// remote access and no authentication.
func checkAuth(opts *options, getenv func(string) string) error {
	if opts.oidcIssuer == "" {
		switch {
		case opts.allowRemote:
			return errors.New("--allow-remote needs --oidc-issuer: the Factory does not take remote access without authentication")
		case opts.oidcClientID != "":
			return errors.New("--oidc-client-id needs --oidc-issuer")
		case len(opts.oidcRoles) > 0:
			return errors.New("--oidc-role needs --oidc-issuer")
		case opts.oidcPayloadGroup != "":
			return errors.New("--oidc-payload-group needs --oidc-issuer: in open mode local has access to payloads")
		}
		return nil
	}
	if u, err := url.Parse(opts.oidcIssuer); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("--oidc-issuer %q: not an http or https URL", opts.oidcIssuer)
	}
	if opts.oidcClientID == "" {
		return errors.New("--oidc-issuer needs --oidc-client-id")
	}
	if opts.publicURL == "" {
		return errors.New("--oidc-issuer needs --public-url, the URL browsers reach the Factory at (its /auth/callback is the redirect URI)")
	}
	u, err := url.Parse(opts.publicURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || (u.Path != "" && u.Path != "/") ||
		u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return fmt.Errorf("--public-url %q: must be scheme://host[:port], with http or https", opts.publicURL)
	}
	opts.publicURL = strings.TrimSuffix(opts.publicURL, "/")
	if opts.oidcRolesClaim == "" {
		return errors.New("--oidc-roles-claim: no claim given")
	}
	opts.oidcClientSecret = getenv("AIF_OIDC_CLIENT_SECRET")
	if opts.oidcClientSecret == "" {
		if path := getenv("AIF_OIDC_CLIENT_SECRET_FILE"); path != "" {
			// A file that is not there is a public client's: in Kubernetes
			// the Secret it comes from is optional.
			raw, err := os.ReadFile(path)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("AIF_OIDC_CLIENT_SECRET_FILE: %w", err)
			}
			opts.oidcClientSecret = strings.TrimRight(string(raw), "\r\n")
		}
	}
	return nil
}

// checkOrchestrator checks the options of the orchestrator and the
// workbench, fills in what depends on others, and reads the workbench's
// token.
func checkOrchestrator(opts *options, getenv func(string) string) error {
	switch opts.orchestrator {
	case orchestratorProcess, orchestratorKubernetes:
	default:
		return fmt.Errorf("--orchestrator %q: must be process or kubernetes", opts.orchestrator)
	}
	if !namespacePattern.MatchString(opts.namespace) {
		return fmt.Errorf("--namespace %q: not a Kubernetes namespace name", opts.namespace)
	}
	if opts.monitorAccess == "" {
		opts.monitorAccess = "direct"
		if opts.kubeconfig != "" {
			opts.monitorAccess = "proxy"
		}
	}
	if opts.monitorAccess != "direct" && opts.monitorAccess != "proxy" {
		return fmt.Errorf("--monitor-access %q: must be direct or proxy", opts.monitorAccess)
	}
	if opts.runtimeImage == "" {
		return errors.New("--runtime-image: no image given")
	}
	if opts.rolloutDeadline < 5*time.Second || opts.rolloutDeadline > time.Hour {
		return fmt.Errorf("--rollout-deadline %v: must be between 5s and 1h", opts.rolloutDeadline)
	}
	if opts.workbenchURL == "" {
		return nil
	}
	if u, err := url.Parse(opts.workbenchURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("--workbench-url %q: not an http or https URL", opts.workbenchURL)
	}
	opts.workbenchToken = getenv("AIF_WORKBENCH_TOKEN")
	if opts.workbenchToken == "" {
		if path := getenv("AIF_WORKBENCH_TOKEN_FILE"); path != "" {
			raw, err := os.ReadFile(path)
			if err != nil {
				return fmt.Errorf("AIF_WORKBENCH_TOKEN_FILE: %w", err)
			}
			opts.workbenchToken = strings.TrimRight(string(raw), "\r\n")
		}
	}
	if opts.workbenchToken == "" {
		return errors.New("--workbench-url needs the workbench's token in AIF_WORKBENCH_TOKEN or AIF_WORKBENCH_TOKEN_FILE")
	}
	return nil
}

// namespacePattern is a Kubernetes namespace name: a DNS label.
var namespacePattern = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)

// cmpOr returns the first of its arguments that is not empty.
func cmpOr(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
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

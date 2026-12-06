// Package kube is the Orchestrator on Kubernetes: every integration is a
// Deployment of DIF runtime pods in one namespace, each version an immutable
// Secret with its document, the pods' monitor port closed to all but the
// Factory by a NetworkPolicy. The fleet's instances are the pods, learned
// from informers.
//
// The runtimes do not depend on the Factory: Close leaves them running, and
// a Factory that starts again finds them by their labels.
//
// The Factory is the one writer of what it manages. The orchestrator does
// not reconcile edits made by hand (kubectl, another tool): it applies what
// the fleet asks for when the fleet asks, and a later apply of the same spec
// overwrites the fields it owns, nothing more.
package kube

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8slabels "k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes"
	appslisters "k8s.io/client-go/listers/apps/v1"
	corelisters "k8s.io/client-go/listers/core/v1"
	"k8s.io/client-go/tools/cache"

	"github.com/skin27/aif/internal/orchestrator"
)

// The ways the Factory reaches a runtime's monitor port.
const (
	// AccessDirect: the pod's IP, from inside the cluster.
	AccessDirect = "direct"
	// AccessProxy: the API server's pod proxy, which works from outside it.
	AccessProxy = "proxy"
)

// Config configures the Kubernetes orchestrator. Client, Namespace and Image
// are required, and ProxyBase and Transport with AccessProxy.
type Config struct {
	// Client makes the requests; WatchClient, when set, lists and watches
	// for the informers (a client without a request timeout, which would cut
	// a watch).
	Client      kubernetes.Interface
	WatchClient kubernetes.Interface
	Namespace   string
	// Image is the DIF image of the runtime pods.
	Image string
	// MonitorAccess is AccessDirect (the default) or AccessProxy.
	MonitorAccess string
	// ProxyBase is the URL of the API server, for AccessProxy.
	ProxyBase string
	// Transport reaches the API server with the client's credentials; the
	// monitor client uses it with AccessProxy.
	Transport http.RoundTripper
	// SyncTimeout bounds the first listing of the cluster in New. Default
	// 30s.
	SyncTimeout time.Duration
	Logger      *slog.Logger // default slog.Default()
}

// Orchestrator runs integrations as Deployments.
type Orchestrator struct {
	cfg      Config
	log      *slog.Logger
	factory  informers.SharedInformerFactory
	pods     corelisters.PodLister
	deploys  appslisters.DeploymentLister
	notifier *orchestrator.Notifier
	cleaner  *cleaner

	stop    chan struct{} // stops the informers
	cancel  context.CancelFunc
	workers sync.WaitGroup

	mu      sync.Mutex
	closed  bool
	secrets map[string]string // the ConfigKey of the Secrets known to exist, by name
	// tokens are the runtime tokens of the integrations, as their token
	// Secrets hold them, by integration.
	tokens   map[string]orchestrator.Tokens
	policies map[string]string // the version whose NetworkPolicy is applied, by integration
	// egress is what the egress NetworkPolicy of an integration was made
	// of last (see ensureEgress), and learned the policies that were there
	// when the Factory started, by integration.
	egress  map[string]string
	learned map[string]*networkingv1.NetworkPolicy
	// grantPorts are the ports of the net.connect grants of the versions
	// applied, by integration and version.
	grantPorts map[string]map[int][]int32
	// applied is the version last given to Apply, by integration: its
	// Secret is in use before the Deployment says so.
	applied map[string]int
	// lastApplied is what was applied last to the Deployment of an
	// integration, its spec hash and replicas: the informer's cache can lag
	// behind it, and must not make an apply be skipped.
	lastApplied map[string]string
	// appliedTracing is the trace profile last applied to the Deployment of
	// an integration.
	appliedTracing map[string]string
	// turns serialise the work on one integration: an apply, and the
	// clean-up of its Secrets.
	turns map[string]*sync.Mutex
}

// applyTimeout bounds one Apply.
const applyTimeout = 30 * time.Second

// turn takes the turn of an integration.
func (o *Orchestrator) turn(id string) func() {
	o.mu.Lock()
	t, ok := o.turns[id]
	if !ok {
		t = &sync.Mutex{}
		o.turns[id] = t
	}
	o.mu.Unlock()
	t.Lock()
	return t.Unlock
}

var _ orchestrator.Orchestrator = (*Orchestrator)(nil)

// New lists what the Factory manages in the namespace, starts watching it
// and returns when the first listing is in.
func New(ctx context.Context, cfg Config) (*Orchestrator, error) {
	if cfg.Client == nil || cfg.Namespace == "" || cfg.Image == "" {
		return nil, errors.New("kube: client, namespace and image are required")
	}
	switch cfg.MonitorAccess {
	case "":
		cfg.MonitorAccess = AccessDirect
	case AccessDirect:
	case AccessProxy:
		if cfg.ProxyBase == "" || cfg.Transport == nil {
			return nil, errors.New("kube: monitor access through the proxy needs the API server's URL and transport")
		}
	default:
		return nil, fmt.Errorf("kube: monitor access %q: must be %s or %s", cfg.MonitorAccess, AccessDirect, AccessProxy)
	}
	if cfg.SyncTimeout <= 0 {
		cfg.SyncTimeout = 30 * time.Second
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.WatchClient == nil {
		cfg.WatchClient = cfg.Client
	}
	factory := informers.NewSharedInformerFactoryWithOptions(cfg.WatchClient, 0,
		informers.WithNamespace(cfg.Namespace),
		informers.WithTweakListOptions(func(o *metav1.ListOptions) {
			o.LabelSelector = LabelManagedBy + "=" + ManagedBy
		}))
	podInformer := factory.Core().V1().Pods()
	deployInformer := factory.Apps().V1().Deployments()
	workerCtx, cancel := context.WithCancel(context.Background())
	o := &Orchestrator{
		cfg:      cfg,
		log:      cfg.Logger.With("orchestrator", "kubernetes"),
		factory:  factory,
		pods:     podInformer.Lister(),
		deploys:  deployInformer.Lister(),
		stop:     make(chan struct{}),
		cancel:   cancel,
		secrets:  make(map[string]string),
		tokens:   make(map[string]orchestrator.Tokens),
		policies: make(map[string]string),
		applied:  make(map[string]int),

		egress:     make(map[string]string),
		learned:    make(map[string]*networkingv1.NetworkPolicy),
		grantPorts: make(map[string]map[int][]int32),

		lastApplied:    make(map[string]string),
		appliedTracing: make(map[string]string),
		turns:          make(map[string]*sync.Mutex),
	}
	o.notifier = orchestrator.NewNotifier(o.instances)
	o.cleaner = newCleaner(o)
	changed := func(obj any) {
		if id := integrationOf(obj); id != "" {
			o.notifier.Changed(id)
		}
	}
	gone := func(obj any) {
		if id := integrationOf(obj); id != "" {
			o.notifier.Changed(id)
			o.cleaner.mark(id) // a Secret it used may be unused now
		}
	}
	handler := cache.ResourceEventHandlerFuncs{
		AddFunc:    changed,
		UpdateFunc: func(_, obj any) { changed(obj) },
		DeleteFunc: gone,
	}
	if _, err := podInformer.Informer().AddEventHandler(handler); err != nil {
		cancel()
		return nil, fmt.Errorf("kube: watch pods: %w", err)
	}
	if _, err := deployInformer.Informer().AddEventHandler(handler); err != nil {
		cancel()
		return nil, fmt.Errorf("kube: watch deployments: %w", err)
	}
	o.workers.Go(func() { o.notifier.Run(workerCtx) })
	o.workers.Go(func() { o.cleaner.run(workerCtx) })
	factory.Start(o.stop)

	syncCtx, cancelSync := context.WithTimeout(ctx, cfg.SyncTimeout)
	defer cancelSync()
	for typ, ok := range factory.WaitForCacheSync(syncCtx.Done()) {
		if !ok {
			closeErr := o.Close(context.Background())
			return nil, errors.Join(fmt.Errorf("kube: the %v in namespace %s could not be listed: %w", typ, cfg.Namespace, syncCtx.Err()), closeErr)
		}
	}
	// What exists already is read once, so that applying every integration
	// when the Factory starts makes no request per Secret and policy.
	if err := o.learn(syncCtx); err != nil {
		return nil, errors.Join(err, o.Close(context.Background()))
	}
	// Every integration that has pods is news to the fleet.
	pods, err := o.pods.List(k8slabels.Everything())
	if err != nil {
		return nil, errors.Join(fmt.Errorf("kube: list pods: %w", err), o.Close(context.Background()))
	}
	for _, p := range pods {
		changed(p)
	}
	return o, nil
}

// learn reads the Secrets and NetworkPolicies the Factory made.
func (o *Orchestrator) learn(ctx context.Context) error {
	sel := metav1.ListOptions{LabelSelector: LabelManagedBy + "=" + ManagedBy}
	secrets, err := o.cfg.Client.CoreV1().Secrets(o.cfg.Namespace).List(ctx, sel)
	if err != nil {
		return fmt.Errorf("kube: list secrets: %w", err)
	}
	policies, err := o.cfg.Client.NetworkingV1().NetworkPolicies(o.cfg.Namespace).List(ctx, sel)
	if err != nil {
		return fmt.Errorf("kube: list network policies: %w", err)
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, s := range secrets.Items {
		if id := s.Labels[LabelIntegration]; id != "" && s.Name == TokenSecretName(id) {
			// The tokens are read once, so that applying every integration
			// when the Factory starts reads no token Secret one by one.
			if t := (orchestrator.Tokens{Inspect: string(s.Data[tokenKeyInspect]), Replay: string(s.Data[tokenKeyReplay])}); t.Valid() {
				o.tokens[id] = t
			}
			continue
		}
		// A Secret made before the sandbox, or with other grants or another
		// trace profile, is made again when its version is applied: see
		// ensureSecret.
		grants, ok := secretPermissions(&s)
		if !ok {
			continue
		}
		o.secrets[s.Name] = secretKeyOf(&s, grants)
		// The ports of the versions that run are opened by the egress
		// policy also after a restart in the middle of a rollout.
		id := s.Labels[LabelIntegration]
		if v, err := strconv.Atoi(s.Labels[LabelVersion]); err == nil && id != "" && s.Name == SecretName(id, v) {
			if o.grantPorts[id] == nil {
				o.grantPorts[id] = make(map[int][]int32)
			}
			o.grantPorts[id][v] = orchestrator.ConnectPorts(grants)
		}
	}
	for _, p := range policies.Items {
		id := p.Labels[LabelIntegration]
		switch {
		case id == "":
		case p.Name == DeploymentName(id) && equality.Semantic.DeepEqual(p.Spec, RenderNetworkPolicy(o.cfg.Namespace, orchestrator.Spec{IntegrationID: id}).Spec):
			o.policies[id] = p.Labels[LabelVersion]
		case p.Name == EgressPolicyName(id):
			o.learned[id] = p.DeepCopy()
		}
	}
	return nil
}

// secretGrants returns the ConfigKey of the service.json of a version's
// Secret; ok is false when it has no permissions, as a Secret made before
// slice 6.
func secretGrants(s *corev1.Secret) (key string, ok bool) {
	grants, ok := secretPermissions(s)
	if !ok {
		return "", false
	}
	return secretKeyOf(s, grants), true
}

// secretKeyOf is the ConfigKey of a version's Secret of these grants: its
// trace profile is read from its service.json; one made before slice 5,
// without channels, has none, so that it is made again.
func secretKeyOf(s *corev1.Secret, grants []orchestrator.Grant) string {
	var config struct {
		Channels *struct {
			History *struct {
				Record string `json:"record"`
			} `json:"history"`
		} `json:"channels"`
	}
	profile := "none"
	if json.Unmarshal(s.Data["service.json"], &config) == nil && config.Channels != nil {
		profile = orchestrator.TraceOff
		if h := config.Channels.History; h != nil {
			profile = h.Record
		}
	}
	return GrantsHash(grants) + "/" + profile
}

// secretPermissions returns the grants in the service.json of a version's
// Secret; ok is false when it has no permissions.
func secretPermissions(s *corev1.Secret) (grants []orchestrator.Grant, ok bool) {
	var config struct {
		Permissions *map[string][]string `json:"permissions"`
	}
	if json.Unmarshal(s.Data["service.json"], &config) != nil || config.Permissions == nil {
		return nil, false
	}
	for kind, targets := range *config.Permissions {
		for _, t := range targets {
			grants = append(grants, orchestrator.Grant{Kind: kind, Target: t})
		}
	}
	return orchestrator.SortGrants(grants), true
}

// sandboxed reports whether the service.json of a version's Secret has the
// permissions of DIF's sandbox, as every Secret made since slice 6 has.
func sandboxed(s *corev1.Secret) bool {
	_, ok := secretGrants(s)
	return ok
}

// integrationOf is the integration an informer's object belongs to.
func integrationOf(obj any) string {
	if tomb, ok := obj.(cache.DeletedFinalStateUnknown); ok {
		obj = tomb.Obj
	}
	m, ok := obj.(metav1.Object)
	if !ok {
		return ""
	}
	return m.GetLabels()[LabelIntegration]
}

// MonitorTransport is the transport that reaches the monitor URLs of the
// instances: the API server's, with the client's credentials, for
// AccessProxy; nil (the monitor client's own) for AccessDirect.
func (o *Orchestrator) MonitorTransport() http.RoundTripper {
	if o.cfg.MonitorAccess == AccessProxy {
		return o.cfg.Transport
	}
	return nil
}

// Events implements orchestrator.Orchestrator.
func (o *Orchestrator) Events() <-chan orchestrator.Event { return o.notifier.Events() }

// instances are the pods of an integration, by name.
func (o *Orchestrator) instances(id string) []orchestrator.Instance {
	pods, err := o.pods.List(k8slabels.SelectorFromSet(selector(id)))
	if err != nil {
		o.log.Error("pods not listed", "integration", id, "error", err)
		return nil
	}
	sort.Slice(pods, func(i, j int) bool { return pods[i].Name < pods[j].Name })
	out := make([]orchestrator.Instance, 0, len(pods))
	for _, p := range pods {
		if ended(p) {
			continue
		}
		out = append(out, o.instanceOf(p))
	}
	return out
}

// ended reports whether a pod ended for good (evicted, shut down with its
// node): its Deployment replaces it, and it stays listed only until the
// cluster collects it, so it is no instance any more.
func ended(p *corev1.Pod) bool {
	return p.Status.Phase == corev1.PodFailed || p.Status.Phase == corev1.PodSucceeded
}

// Restarts implements orchestrator.Restarting: an integration that runs
// pods of another runtime image than the configured one is rolled when it
// is applied.
func (o *Orchestrator) Restarts(spec orchestrator.Spec) string {
	if spec.Replicas == 0 {
		return ""
	}
	o.mu.Lock()
	_, applied := o.lastApplied[spec.IntegrationID]
	tracing, known := o.appliedTracing[spec.IntegrationID]
	o.mu.Unlock()
	if applied {
		// A change of the trace profile rolls the pods, as a rollout of the
		// version onto itself.
		if known && tracing != orchestrator.ProfileOf(spec.Tracing) {
			return "the runtime's trace profile changed"
		}
		return ""
	}
	live, err := o.deploys.Deployments(o.cfg.Namespace).Get(DeploymentName(spec.IntegrationID))
	if err != nil || live.Spec.Replicas == nil || *live.Spec.Replicas == 0 {
		return ""
	}
	for _, c := range live.Spec.Template.Spec.Containers {
		if c.Name != containerName {
			continue
		}
		if c.Image != o.cfg.Image {
			return "runtime image changed"
		}
		if !slices.Contains(c.Args, sandboxFlag) {
			return "the runtime now runs in DIF's sandbox"
		}
	}
	if live.Spec.Template.Annotations[GrantsAnnotation] != GrantsHash(spec.Grants) {
		return "the runtime's grants changed"
	}
	switch have := live.Spec.Template.Annotations[TracingAnnotation]; {
	case have == "":
		return "the runtime now records its message history as its trace profile says"
	case have != orchestrator.ProfileOf(spec.Tracing):
		return "the runtime's trace profile changed"
	}
	return ""
}

var _ orchestrator.Restarting = (*Orchestrator)(nil)

// Apply implements orchestrator.Orchestrator: the version's Secret is made
// when it is not there, the Deployment is applied with server-side apply
// when it differs from what was applied last, and the NetworkPolicy is made
// or updated. Zero replicas of an integration that has no Deployment is
// nothing to do.
func (o *Orchestrator) Apply(ctx context.Context, spec orchestrator.Spec) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !idPattern.MatchString(spec.IntegrationID) {
		return fmt.Errorf("integration id %q cannot name a Kubernetes resource: %w", spec.IntegrationID, orchestrator.ErrRefused)
	}
	if spec.Version < 1 {
		return fmt.Errorf("version %d: %w", spec.Version, orchestrator.ErrRefused)
	}
	o.mu.Lock()
	closed := o.closed
	o.mu.Unlock()
	if closed {
		return orchestrator.ErrClosed
	}
	ctx, cancel := context.WithTimeout(ctx, applyTimeout)
	defer cancel()
	defer o.turn(spec.IntegrationID)()
	live, err := o.deploys.Deployments(o.cfg.Namespace).Get(DeploymentName(spec.IntegrationID))
	if apierrors.IsNotFound(err) {
		live, err = nil, nil
	}
	if err != nil {
		return fmt.Errorf("read the deployment of %s: %w", spec.IntegrationID, err)
	}
	o.mu.Lock()
	_, applied := o.lastApplied[spec.IntegrationID]
	o.mu.Unlock()
	if spec.Replicas == 0 && live == nil && !applied {
		return nil // never applied, and the cluster has none
	}
	if spec.Source == "" {
		return fmt.Errorf("version %d of %s has no document: %w", spec.Version, spec.IntegrationID, orchestrator.ErrRefused)
	}
	o.mu.Lock()
	o.applied[spec.IntegrationID] = spec.Version
	o.mu.Unlock()
	o.recordGrants(spec)
	if err := o.ensureSecret(ctx, spec); err != nil {
		return err
	}
	// The runtime's tokens are there before a pod that reads them starts.
	if _, err := o.ensureTokens(ctx, spec.IntegrationID); err != nil {
		return err
	}
	// The egress policy opens the ports of the new version before its pods
	// start, and keeps those of the pods it replaces.
	if err := o.ensureEgress(ctx, spec.IntegrationID); err != nil {
		return err
	}
	if err := o.applyDeployment(ctx, spec, live); err != nil {
		return err
	}
	if err := o.ensurePolicy(ctx, spec); err != nil {
		return err
	}
	o.cleaner.mark(spec.IntegrationID)
	return nil
}

// refusal wraps an error of the API server that applying again cannot fix:
// a spec the server refuses, or a verb the Factory's role does not grant. A
// 403 of a ResourceQuota that is full passes, and is tried again.
func refusal(err error) error {
	if apierrors.IsInvalid(err) || apierrors.IsBadRequest(err) || (apierrors.IsForbidden(err) && rbacDenied(err)) {
		return fmt.Errorf("%w: %w", err, orchestrator.ErrRefused)
	}
	return err
}

// rbacDenied reports whether a 403 is the authorizer's: "User ... cannot
// <verb> resource ...", not an admission refusal such as a quota.
func rbacDenied(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, " cannot ") && !strings.Contains(msg, "exceeded quota")
}

var _ orchestrator.TokenSource = (*Orchestrator)(nil)

// RuntimeTokens implements orchestrator.TokenSource: the tokens of the
// integration's token Secret, made when it is not there.
func (o *Orchestrator) RuntimeTokens(ctx context.Context, integrationID string) (orchestrator.Tokens, error) {
	if !idPattern.MatchString(integrationID) {
		return orchestrator.Tokens{}, fmt.Errorf("integration id %q cannot name a Kubernetes resource: %w", integrationID, orchestrator.ErrRefused)
	}
	o.mu.Lock()
	t, ok := o.tokens[integrationID]
	o.mu.Unlock()
	if ok {
		return t, nil
	}
	ctx, cancel := context.WithTimeout(ctx, applyTimeout)
	defer cancel()
	defer o.turn(integrationID)()
	return o.ensureTokens(ctx, integrationID)
}

// ensureTokens returns the tokens of an integration's token Secret, which it
// makes once, with new tokens, when it is not there. A Secret that does not
// hold two tokens is made again. The caller holds the integration's turn.
func (o *Orchestrator) ensureTokens(ctx context.Context, id string) (orchestrator.Tokens, error) {
	o.mu.Lock()
	t, ok := o.tokens[id]
	o.mu.Unlock()
	if ok {
		return t, nil
	}
	secrets := o.cfg.Client.CoreV1().Secrets(o.cfg.Namespace)
	name := TokenSecretName(id)
	read := func() (orchestrator.Tokens, bool, error) {
		s, err := secrets.Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return orchestrator.Tokens{}, false, nil
		}
		if err != nil {
			return orchestrator.Tokens{}, false, fmt.Errorf("read secret %s: %w", name, err)
		}
		t := orchestrator.Tokens{Inspect: string(s.Data[tokenKeyInspect]), Replay: string(s.Data[tokenKeyReplay])}
		if !t.Valid() {
			if err := secrets.Delete(ctx, name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
				return orchestrator.Tokens{}, false, fmt.Errorf("delete secret %s without tokens: %w", name, refusal(err))
			}
			return orchestrator.Tokens{}, false, nil
		}
		return t, true, nil
	}
	t, ok, err := read()
	if err != nil {
		return orchestrator.Tokens{}, err
	}
	if !ok {
		_, err := secrets.Create(ctx, RenderTokenSecret(o.cfg.Namespace, id, orchestrator.NewTokens()), metav1.CreateOptions{FieldManager: FieldManager})
		if err != nil && !apierrors.IsAlreadyExists(err) {
			return orchestrator.Tokens{}, fmt.Errorf("create secret %s: %w", name, refusal(err))
		}
		if err == nil {
			o.log.Info("secret of the runtime tokens created", "integration", id, "secret", name)
		}
		// What is there now is what counts: this one, or one another
		// Factory made at the same time.
		if t, ok, err = read(); err != nil {
			return orchestrator.Tokens{}, err
		}
		if !ok {
			return orchestrator.Tokens{}, fmt.Errorf("secret %s holds no tokens", name)
		}
	}
	o.mu.Lock()
	o.tokens[id] = t
	o.mu.Unlock()
	return t, nil
}

// ensureSecret makes the immutable Secret of a version, unless it exists
// with the version's grants and trace profile.
func (o *Orchestrator) ensureSecret(ctx context.Context, spec orchestrator.Spec) error {
	name := SecretName(spec.IntegrationID, spec.Version)
	want := ConfigKey(spec.Grants, spec.Tracing)
	o.mu.Lock()
	have, known := o.secrets[name]
	o.mu.Unlock()
	if known && have == want {
		return nil
	}
	secret, err := RenderSecret(o.cfg.Namespace, spec)
	if err != nil {
		return err
	}
	secrets := o.cfg.Client.CoreV1().Secrets(o.cfg.Namespace)
	_, err = secrets.Create(ctx, secret, metav1.CreateOptions{FieldManager: FieldManager})
	switch {
	case err == nil:
		o.log.Info("secret created", "integration", spec.IntegrationID, "secret", name)
	case apierrors.IsAlreadyExists(err):
		// A version never changes: the Secret there holds the same, unless
		// it was made before the sandbox, before the version's grants were
		// known, or with another trace profile. Such a Secret is immutable,
		// so it is made again; the pods that mount it are replaced, as the
		// grants and the profile are annotations of the Deployment's pods
		// (see Restarts).
		existing, err := secrets.Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("read secret %s: %w", name, err)
		}
		if hash, ok := secretGrants(existing); !ok || hash != want {
			if err := secrets.Delete(ctx, name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
				return fmt.Errorf("delete secret %s with other grants or profile: %w", name, refusal(err))
			}
			if _, err := secrets.Create(ctx, secret, metav1.CreateOptions{FieldManager: FieldManager}); err != nil {
				return fmt.Errorf("create secret %s: %w", name, refusal(err))
			}
			o.log.Info("secret made again with the version's grants and trace profile", "integration", spec.IntegrationID, "secret", name)
		}
	default:
		return fmt.Errorf("create secret %s: %w", name, refusal(err))
	}
	o.mu.Lock()
	o.secrets[name] = want
	o.mu.Unlock()
	return nil
}

// applyDeployment applies the Deployment with server-side apply, unless what
// runs is what would be applied.
func (o *Orchestrator) applyDeployment(ctx context.Context, spec orchestrator.Spec, live *appsv1.Deployment) error {
	d, err := RenderDeployment(o.cfg.Namespace, o.cfg.Image, spec)
	if err != nil {
		return err
	}
	// Skipped when the same was applied last; before the first apply of
	// this Factory, when the cluster has it (the cache is synced then).
	key := d.Annotations[SpecHashAnnotation] + "/" + strconv.Itoa(spec.Replicas)
	o.mu.Lock()
	last, applied := o.lastApplied[spec.IntegrationID]
	o.mu.Unlock()
	switch {
	case applied && last == key:
		return nil
	case !applied && live != nil && live.Annotations[SpecHashAnnotation] == d.Annotations[SpecHashAnnotation] &&
		live.Spec.Replicas != nil && int(*live.Spec.Replicas) == spec.Replicas:
		o.mu.Lock()
		o.lastApplied[spec.IntegrationID] = key
		o.mu.Unlock()
		return nil
	}
	_, err = o.cfg.Client.AppsV1().Deployments(o.cfg.Namespace).Apply(ctx, d, metav1.ApplyOptions{FieldManager: FieldManager, Force: true})
	if err != nil {
		o.mu.Lock()
		delete(o.lastApplied, spec.IntegrationID) // not known what the cluster has now
		o.mu.Unlock()
		return fmt.Errorf("apply deployment %s: %w", *d.Name, refusal(err))
	}
	o.mu.Lock()
	o.lastApplied[spec.IntegrationID] = key
	o.appliedTracing[spec.IntegrationID] = orchestrator.ProfileOf(spec.Tracing)
	o.mu.Unlock()
	o.log.Info("deployment applied", "integration", spec.IntegrationID, "version", spec.Version, "replicas", spec.Replicas, "singleton", spec.Singleton)
	return nil
}

// ensurePolicy makes or updates the NetworkPolicy of an integration. The
// Factory's role may create and update a NetworkPolicy, not patch one, so it
// is not applied.
func (o *Orchestrator) ensurePolicy(ctx context.Context, spec orchestrator.Spec) error {
	want := RenderNetworkPolicy(o.cfg.Namespace, spec)
	version := strconv.Itoa(spec.Version)
	o.mu.Lock()
	done := o.policies[spec.IntegrationID] == version
	o.mu.Unlock()
	if done {
		return nil
	}
	policies := o.cfg.Client.NetworkingV1().NetworkPolicies(o.cfg.Namespace)
	have, err := policies.Get(ctx, want.Name, metav1.GetOptions{})
	switch {
	case apierrors.IsNotFound(err):
		if _, err := policies.Create(ctx, want, metav1.CreateOptions{FieldManager: FieldManager}); err != nil && !apierrors.IsAlreadyExists(err) {
			return fmt.Errorf("create network policy %s: %w", want.Name, refusal(err))
		}
	case err != nil:
		return fmt.Errorf("read network policy %s: %w", want.Name, err)
	case !equality.Semantic.DeepEqual(have.Spec, want.Spec) || !equality.Semantic.DeepEqual(have.Labels, want.Labels):
		have.Spec, have.Labels = want.Spec, want.Labels
		if _, err := policies.Update(ctx, have, metav1.UpdateOptions{FieldManager: FieldManager}); err != nil {
			return fmt.Errorf("update network policy %s: %w", want.Name, refusal(err))
		}
	}
	o.mu.Lock()
	o.policies[spec.IntegrationID] = version
	o.mu.Unlock()
	return nil
}

// Delete removes everything of an integration from the cluster: its
// Deployment (whose pods go with it), its NetworkPolicy, the Secrets of all
// its versions and the Secret of its runtime tokens. What is gone already is
// no error.
func (o *Orchestrator) Delete(ctx context.Context, id string) error {
	if !idPattern.MatchString(id) {
		return fmt.Errorf("integration id %q cannot name a Kubernetes resource: %w", id, orchestrator.ErrRefused)
	}
	defer o.turn(id)()
	background := metav1.DeletePropagationBackground
	opts := metav1.DeleteOptions{PropagationPolicy: &background}
	var errs []error
	ignore := func(err error) error {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if err := ignore(o.cfg.Client.AppsV1().Deployments(o.cfg.Namespace).Delete(ctx, DeploymentName(id), opts)); err != nil {
		errs = append(errs, fmt.Errorf("delete deployment: %w", err))
	}
	if err := ignore(o.cfg.Client.NetworkingV1().NetworkPolicies(o.cfg.Namespace).Delete(ctx, DeploymentName(id), opts)); err != nil {
		errs = append(errs, fmt.Errorf("delete network policy: %w", err))
	}
	if err := ignore(o.cfg.Client.NetworkingV1().NetworkPolicies(o.cfg.Namespace).Delete(ctx, EgressPolicyName(id), opts)); err != nil {
		errs = append(errs, fmt.Errorf("delete egress network policy: %w", err))
	}
	secrets, err := o.cfg.Client.CoreV1().Secrets(o.cfg.Namespace).List(ctx, metav1.ListOptions{LabelSelector: k8slabels.SelectorFromSet(selector(id)).String()})
	if err != nil {
		errs = append(errs, fmt.Errorf("list secrets: %w", err))
	} else {
		for _, s := range secrets.Items {
			if err := ignore(o.cfg.Client.CoreV1().Secrets(o.cfg.Namespace).Delete(ctx, s.Name, opts)); err != nil {
				errs = append(errs, fmt.Errorf("delete secret %s: %w", s.Name, err))
			}
		}
	}
	o.mu.Lock()
	delete(o.policies, id)
	delete(o.egress, id)
	delete(o.learned, id)
	delete(o.grantPorts, id)
	delete(o.applied, id)
	delete(o.lastApplied, id)
	delete(o.appliedTracing, id)
	delete(o.tokens, id)
	for name := range o.secrets {
		if secretOf(name, id) {
			delete(o.secrets, name)
		}
	}
	o.mu.Unlock()
	if len(errs) > 0 {
		return fmt.Errorf("delete %s: %w", id, errors.Join(errs...))
	}
	o.log.Info("integration deleted from the cluster", "integration", id)
	return nil
}

// secretOf reports whether a Secret name is of a version of an integration.
func secretOf(name, id string) bool {
	prefix := "aif-" + id + "-v"
	if len(name) <= len(prefix) || name[:len(prefix)] != prefix {
		return false
	}
	_, err := strconv.Atoi(name[len(prefix):])
	return err == nil
}

// Close stops watching and waits for the orchestrator's goroutines. The
// runtimes keep running: they do not depend on the Factory.
func (o *Orchestrator) Close(context.Context) error {
	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return nil
	}
	o.closed = true
	o.mu.Unlock()
	close(o.stop)
	o.factory.Shutdown()
	o.cancel()
	o.workers.Wait()
	return nil
}

// usedVersions are the versions the pods of an integration run, the version
// of its Deployment's template, and the version last given to Apply.
func (o *Orchestrator) usedVersions(id string) (map[int]bool, error) {
	used := make(map[int]bool)
	o.mu.Lock()
	if v, ok := o.applied[id]; ok {
		used[v] = true
	}
	o.mu.Unlock()
	pods, err := o.pods.List(k8slabels.SelectorFromSet(selector(id)))
	if err != nil {
		return nil, err
	}
	for _, p := range pods {
		if v, err := strconv.Atoi(p.Labels[LabelVersion]); err == nil {
			used[v] = true
		}
	}
	d, err := o.deploys.Deployments(o.cfg.Namespace).Get(DeploymentName(id))
	switch {
	case apierrors.IsNotFound(err):
	case err != nil:
		return nil, err
	default:
		if v, err := strconv.Atoi(d.Spec.Template.Labels[LabelVersion]); err == nil {
			used[v] = true
		}
	}
	return used, nil
}

// pod returns a pod the orchestrator sees, for tests.
func (o *Orchestrator) pod(name string) (*corev1.Pod, error) {
	return o.pods.Pods(o.cfg.Namespace).Get(name)
}

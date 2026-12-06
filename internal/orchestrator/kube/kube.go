// Package kube is the Orchestrator on Kubernetes: every integration is a
// Deployment of DIF runtime pods in one namespace, each version an immutable
// Secret with its document, the pods' monitor port closed to all but the
// Factory by a NetworkPolicy. The fleet's instances are the pods, learned
// from informers.
//
// The runtimes do not depend on the Factory: Close leaves them running, and
// a Factory that starts again finds them by their labels.
package kube

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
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
	Client    kubernetes.Interface
	Namespace string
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

	mu       sync.Mutex
	closed   bool
	secrets  map[string]bool   // Secrets known to exist, by name
	policies map[string]string // the version whose NetworkPolicy is applied, by integration
	// applied is the version last given to Apply, by integration: its
	// Secret is in use before the Deployment says so.
	applied map[string]int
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
	factory := informers.NewSharedInformerFactoryWithOptions(cfg.Client, 0,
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
		secrets:  make(map[string]bool),
		policies: make(map[string]string),
		applied:  make(map[string]int),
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
		out = append(out, o.instanceOf(p))
	}
	return out
}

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
	live, err := o.deploys.Deployments(o.cfg.Namespace).Get(DeploymentName(spec.IntegrationID))
	if apierrors.IsNotFound(err) {
		live, err = nil, nil
	}
	if err != nil {
		return fmt.Errorf("read the deployment of %s: %w", spec.IntegrationID, err)
	}
	if spec.Replicas == 0 && live == nil {
		return nil
	}
	if spec.Source == "" {
		return fmt.Errorf("version %d of %s has no document: %w", spec.Version, spec.IntegrationID, orchestrator.ErrRefused)
	}
	o.mu.Lock()
	o.applied[spec.IntegrationID] = spec.Version
	o.mu.Unlock()
	if err := o.ensureSecret(ctx, spec); err != nil {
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

// refusal wraps an error of the API server that applying again cannot fix.
func refusal(err error) error {
	if apierrors.IsInvalid(err) || apierrors.IsBadRequest(err) || apierrors.IsForbidden(err) {
		return fmt.Errorf("%w: %w", err, orchestrator.ErrRefused)
	}
	return err
}

// ensureSecret makes the immutable Secret of a version, unless it exists.
func (o *Orchestrator) ensureSecret(ctx context.Context, spec orchestrator.Spec) error {
	name := SecretName(spec.IntegrationID, spec.Version)
	o.mu.Lock()
	known := o.secrets[name]
	o.mu.Unlock()
	if known {
		return nil
	}
	secret, err := RenderSecret(o.cfg.Namespace, spec)
	if err != nil {
		return err
	}
	_, err = o.cfg.Client.CoreV1().Secrets(o.cfg.Namespace).Create(ctx, secret, metav1.CreateOptions{FieldManager: FieldManager})
	switch {
	case err == nil:
		o.log.Info("secret created", "integration", spec.IntegrationID, "secret", name)
	case apierrors.IsAlreadyExists(err):
		// A version never changes: the Secret there holds the same.
	default:
		return fmt.Errorf("create secret %s: %w", name, refusal(err))
	}
	o.mu.Lock()
	o.secrets[name] = true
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
	if live != nil && live.Annotations[SpecHashAnnotation] == d.Annotations[SpecHashAnnotation] &&
		live.Spec.Replicas != nil && int(*live.Spec.Replicas) == spec.Replicas {
		return nil
	}
	_, err = o.cfg.Client.AppsV1().Deployments(o.cfg.Namespace).Apply(ctx, d, metav1.ApplyOptions{FieldManager: FieldManager, Force: true})
	if err != nil {
		return fmt.Errorf("apply deployment %s: %w", *d.Name, refusal(err))
	}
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
// Deployment (whose pods go with it), its NetworkPolicy and the Secrets of
// all its versions. What is gone already is no error.
func (o *Orchestrator) Delete(ctx context.Context, id string) error {
	if !idPattern.MatchString(id) {
		return fmt.Errorf("integration id %q cannot name a Kubernetes resource: %w", id, orchestrator.ErrRefused)
	}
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
	delete(o.applied, id)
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

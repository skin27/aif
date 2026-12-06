package main

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/skin27/aif/internal/orchestrator/kube"
)

// kubeCheckTimeout bounds what the Factory asks the API server at startup.
const kubeCheckTimeout = 20 * time.Second

// The client's limits: client-go's own (5 requests a second, bursts of 10)
// would make applying 300 integrations when the Factory starts take
// minutes, and its requests have no deadline unless one is set.
const (
	kubeQPS     = 50
	kubeBurst   = 100
	kubeTimeout = 30 * time.Second
)

// restConfig is how the Factory reaches the API server: the in-cluster
// configuration, or the kubeconfig (a list of files, as KUBECONFIG may be),
// with the Factory's rate limits and a deadline for every request.
func restConfig(kubeconfig string) (*rest.Config, error) {
	var cfg *rest.Config
	if kubeconfig == "" {
		c, err := rest.InClusterConfig()
		if err != nil {
			return nil, fmt.Errorf("kubernetes: not in a pod, and no --kubeconfig given: %w", err)
		}
		cfg = c
	} else {
		rules := &clientcmd.ClientConfigLoadingRules{Precedence: filepath.SplitList(kubeconfig)}
		c, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, &clientcmd.ConfigOverrides{}).ClientConfig()
		if err != nil {
			return nil, fmt.Errorf("kubernetes: kubeconfig %s: %w", kubeconfig, err)
		}
		cfg = c
	}
	cfg.QPS, cfg.Burst, cfg.Timeout = kubeQPS, kubeBurst, kubeTimeout
	return cfg, nil
}

// startKube connects to the cluster, checks that the Factory's role allows
// all it does in its namespace, and starts the Kubernetes orchestrator.
func startKube(ctx context.Context, opts options, log *slog.Logger) (*kube.Orchestrator, error) {
	cfg, err := restConfig(opts.kubeconfig)
	if err != nil {
		return nil, err
	}
	cfg.UserAgent = "aif/" + version
	client, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("kubernetes: %w", err)
	}
	// The informers' list and watch run long: no request deadline for them.
	watchCfg := rest.CopyConfig(cfg)
	watchCfg.Timeout = 0
	watchClient, err := kubernetes.NewForConfig(watchCfg)
	if err != nil {
		return nil, fmt.Errorf("kubernetes: %w", err)
	}
	proxy := opts.monitorAccess == kube.AccessProxy
	checkCtx, cancel := context.WithTimeout(ctx, kubeCheckTimeout)
	defer cancel()
	if err := kube.CheckAccess(checkCtx, client, opts.namespace, kube.Needed(proxy)); err != nil {
		return nil, fmt.Errorf("kubernetes at %s: %w", cfg.Host, err)
	}
	kc := kube.Config{
		Client: client, WatchClient: watchClient, Namespace: opts.namespace, Image: opts.runtimeImage, MonitorAccess: opts.monitorAccess, Logger: log,
	}
	if proxy {
		base, _, err := rest.DefaultServerUrlFor(cfg)
		if err != nil {
			return nil, fmt.Errorf("kubernetes: the API server's URL: %w", err)
		}
		kc.ProxyBase = strings.TrimRight(base.String(), "/")
		if kc.Transport, err = rest.TransportFor(cfg); err != nil {
			return nil, fmt.Errorf("kubernetes: the API server's transport: %w", err)
		}
	}
	o, err := kube.New(ctx, kc)
	if err != nil {
		return nil, err
	}
	log.Info("kubernetes orchestrator started", "server", cfg.Host, "namespace", opts.namespace, "image", opts.runtimeImage, "monitor_access", opts.monitorAccess)
	return o, nil
}

package main

import (
	"os"
	"path/filepath"
	"testing"

	"k8s.io/client-go/kubernetes"
)

// 300 integrations applied on a restart must not wait minutes for the
// client's own rate limit, and no call to the API server may hang without a
// deadline.
func TestReviewClientRateLimit(t *testing.T) {
	kc := filepath.Join(t.TempDir(), "kubeconfig")
	if err := os.WriteFile(kc, []byte(`apiVersion: v1
kind: Config
clusters: [{name: c, cluster: {server: "https://127.0.0.1:6443"}}]
users: [{name: u, user: {token: x}}]
contexts: [{name: c, context: {cluster: c, user: u}}]
current-context: c
`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := restConfig(kc)
	if err != nil {
		t.Fatal(err)
	}
	client, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	rl := client.CoreV1().RESTClient().GetRateLimiter()
	t.Logf("cfg.QPS=%v cfg.Burst=%v limiter QPS=%v timeout=%v", cfg.QPS, cfg.Burst, rl.QPS(), cfg.Timeout)
	if rl.QPS() < 50 || cfg.Burst < 100 || cfg.Timeout <= 0 {
		t.Errorf("client QPS %v, burst %d, timeout %v: want at least 50, 100 and a deadline", rl.QPS(), cfg.Burst, cfg.Timeout)
	}
}

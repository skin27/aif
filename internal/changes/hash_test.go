package changes

import "testing"

// The payload hash covers what a change executes, the replicas of a scale
// included, and what it assumes.
func TestPayloadHashCoversReplicas(t *testing.T) {
	base := payloadHash("cr-1", KindScale, "api", 0, 3, 1, "running", 1, "")
	for name, other := range map[string]string{
		"replicas":         payloadHash("cr-1", KindScale, "api", 0, 4, 1, "running", 1, ""),
		"assumed replicas": payloadHash("cr-1", KindScale, "api", 0, 3, 1, "running", 2, ""),
		"assumed desired":  payloadHash("cr-1", KindScale, "api", 0, 3, 1, "stopped", 1, ""),
		"id":               payloadHash("cr-2", KindScale, "api", 0, 3, 1, "running", 1, ""),
	} {
		if other == base {
			t.Errorf("the hash does not change with the %s", name)
		}
	}
	if again := payloadHash("cr-1", KindScale, "api", 0, 3, 1, "running", 1, ""); again != base || len(base) != 64 {
		t.Errorf("hash = %q, again %q", base, again)
	}
}

// The payload hash of a replay covers what it replays: the state, the
// headers it sets, and its dry run.
func TestPayloadHashCoversTheReplay(t *testing.T) {
	base := payloadHash("cr-1", KindReplay, "orders", 0, 0, 1, "running", 0, `{"traceId":"t1.x","state":"1.2.3","set":{"a":"1"}}`)
	for name, other := range map[string]string{
		"state":   payloadHash("cr-1", KindReplay, "orders", 0, 0, 1, "running", 0, `{"traceId":"t1.x","state":"1.2.4","set":{"a":"1"}}`),
		"headers": payloadHash("cr-1", KindReplay, "orders", 0, 0, 1, "running", 0, `{"traceId":"t1.x","state":"1.2.3","set":{"a":"2"}}`),
		"nothing": payloadHash("cr-1", KindReplay, "orders", 0, 0, 1, "running", 0, ""),
	} {
		if other == base {
			t.Errorf("the hash does not change with the %s", name)
		}
	}
}

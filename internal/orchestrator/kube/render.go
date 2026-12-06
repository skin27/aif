package kube

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	appsv1ac "k8s.io/client-go/applyconfigurations/apps/v1"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	metav1ac "k8s.io/client-go/applyconfigurations/meta/v1"

	"github.com/skin27/aif/internal/orchestrator"
)

// The labels on everything the Factory makes. It finds what it manages by
// them, never by a list it keeps.
const (
	LabelIntegration = "aif.dev/integration"
	LabelVersion     = "aif.dev/version"
	LabelManagedBy   = "aif.dev/managed-by"
	ManagedBy        = "aif"
	// FactoryLabel and FactoryName select the Factory's pod, the only one
	// that may reach a runtime's monitor port.
	FactoryLabel = "app.kubernetes.io/name"
	FactoryName  = "aif-factory"
	// SpecHashAnnotation on a Deployment is the hash of what the Factory
	// applied last, so that the same spec is not applied again.
	SpecHashAnnotation = "aif.dev/spec-hash"
	// GrantsAnnotation on a pod template is the hash of the permissions
	// its version's Secret grants (see GrantsHash): pods are replaced when
	// they change, as the Secret they mount is immutable.
	GrantsAnnotation = "aif.dev/grants"
	// TracingAnnotation on a pod template is the trace profile its
	// version's Secret records: pods are replaced when it changes.
	TracingAnnotation = "aif.dev/tracing"
)

// GrantsHash is the hash of the permissions grants render to.
func GrantsHash(grants []orchestrator.Grant) string {
	raw, _ := json.Marshal(orchestrator.Permissions(grants)) // a map of strings always marshals
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:8])
}

// What a runtime pod is made of.
const (
	// FieldManager is the field manager of server-side apply.
	FieldManager = "aif"
	// MonitorPort is the runtime's monitor port.
	MonitorPort = 9090
	// containerName is the name of the runtime's container.
	containerName = "dif"
	// configDir is where the version's Secret is mounted.
	configDir = "/etc/dif"
	// dataDir is the runtime's working directory, an emptyDir.
	dataDir = "/data"
	// shutdownTimeout is the runtime's drain budget; the pod's termination
	// grace period leaves room above it.
	shutdownTimeout     = "25s"
	terminationGraceSec = 40
	// The user of DIF's image.
	runtimeUser = 65532
)

// runArgs are the arguments of the runtime: its configuration, in DIF's
// sandbox. --sandbox denies whatever service.json does not grant, also when
// a configuration has no permissions (a Secret made before the sandbox).
var runArgs = []string{"run", "--config", configDir + "/service.json", sandboxFlag}

// sandboxFlag is the flag that runs DIF in its sandbox.
const sandboxFlag = "--sandbox"

// channelsDir is the directory of the runtime's channels: its channel
// journal and its message history, in the emptyDir at /data, so that the
// history dies with the pod.
const channelsDir = dataDir + "/channels"

// journalRoom is the room the emptyDir leaves for the channel journal and
// the rest of the working directory above the message history's maxBytes.
const journalRoom = 512 << 20

// dataLimit bounds the emptyDir at /data: the runtime's working directory,
// where its history and channel journal go. It stays above the history's
// maxBytes plus the journal, or the kubelet evicts the pod.
var dataLimit = *resource.NewQuantity(orchestrator.HistoryMaxBytes+journalRoom, resource.BinarySI)

// idPattern is what an integration id must be to name the resources of it:
// the ids of the API, which are DNS labels short enough for "aif-" and
// "-v<N>" around them.
var idPattern = regexp.MustCompile(`^[a-z]([-a-z0-9]{0,38}[a-z0-9])?$`)

// DeploymentName is the name of the Deployment (and NetworkPolicy) of an
// integration.
func DeploymentName(id string) string { return "aif-" + id }

// SecretName is the name of the Secret of a version.
func SecretName(id string, version int) string { return fmt.Sprintf("aif-%s-v%d", id, version) }

// TokenSecretName is the name of the Secret of an integration's runtime
// tokens.
func TokenSecretName(id string) string { return "aif-" + id + "-tokens" }

// The keys of the token Secret.
const (
	tokenKeyInspect = "inspect"
	tokenKeyReplay  = "replay"
)

// labels are the labels of the resources of a version of an integration.
func labels(id string, version int) map[string]string {
	return map[string]string{LabelIntegration: id, LabelVersion: strconv.Itoa(version), LabelManagedBy: ManagedBy}
}

// selector selects the pods of an integration, whatever their version.
func selector(id string) map[string]string {
	return map[string]string{LabelIntegration: id, LabelManagedBy: ManagedBy}
}

// serviceConfig is the runtime's service.json. Permissions are the grants
// of DIF's sandbox: exactly the capabilities of the version, never absent
// (an empty map grants nothing).
type serviceConfig struct {
	Files           []string                     `json:"files"`
	MonitorAddress  string                       `json:"monitorAddress"`
	ShutdownTimeout string                       `json:"shutdownTimeout"`
	Permissions     map[string][]string          `json:"permissions"`
	Channels        *orchestrator.ChannelsConfig `json:"channels,omitempty"`
}

// ConfigKey is what the version's Secret is made of besides its document:
// the hash of its grants and its trace profile. A Secret made with another
// key is made again.
func ConfigKey(grants []orchestrator.Grant, tracing string) string {
	return GrantsHash(grants) + "/" + orchestrator.ProfileOf(tracing)
}

// documentName is the file name of a version's document: its extension
// tells the runtime its format.
func documentName(source string) string { return "integration" + orchestrator.Extension(source) }

// RenderSecret renders the immutable Secret of a version: its document and
// the runtime's service.json, which grants the runtime the version's
// capabilities in DIF's sandbox and nothing more, and records the message
// history as the integration's trace profile says, in the pod's emptyDir.
func RenderSecret(namespace string, spec orchestrator.Spec) (*corev1.Secret, error) {
	doc := documentName(spec.Source)
	channels := orchestrator.Channels(channelsDir, spec.Tracing)
	config, err := json.MarshalIndent(serviceConfig{
		Files:           []string{configDir + "/" + doc},
		MonitorAddress:  "0.0.0.0:" + strconv.Itoa(MonitorPort),
		ShutdownTimeout: shutdownTimeout,
		Permissions:     orchestrator.Permissions(spec.Grants),
		Channels:        &channels,
	}, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("render service.json: %w", err)
	}
	immutable := true
	return &corev1.Secret{
		TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Secret"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      SecretName(spec.IntegrationID, spec.Version),
			Namespace: namespace,
			Labels:    labels(spec.IntegrationID, spec.Version),
		},
		Immutable: &immutable,
		Type:      corev1.SecretTypeOpaque,
		Data: map[string][]byte{
			doc:            []byte(spec.Source),
			"service.json": append(config, '\n'),
		},
	}, nil
}

// RenderTokenSecret renders the Secret of an integration's runtime tokens:
// made once, read by the Factory, referenced by the Deployment's
// environment, deleted with the integration. The tokens are in no database.
func RenderTokenSecret(namespace, id string, t orchestrator.Tokens) *corev1.Secret {
	immutable := true
	return &corev1.Secret{
		TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Secret"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      TokenSecretName(id),
			Namespace: namespace,
			Labels:    selector(id),
		},
		Immutable: &immutable,
		Type:      corev1.SecretTypeOpaque,
		Data:      map[string][]byte{tokenKeyInspect: []byte(t.Inspect), tokenKeyReplay: []byte(t.Replay)},
	}
}

// tokenEnv is an environment variable of the runtime read from a key of the
// token Secret.
func tokenEnv(name, id, key string) *corev1ac.EnvVarApplyConfiguration {
	return corev1ac.EnvVar().WithName(name).WithValueFrom(corev1ac.EnvVarSource().
		WithSecretKeyRef(corev1ac.SecretKeySelector().WithName(TokenSecretName(id)).WithKey(key)))
}

// RenderDeployment renders the Deployment of an integration as it is
// applied: the version's Secret mounted at /etc/dif, the runtime's probes,
// the restricted security context of DIF's own manifest, and the strategy
// of the scaling class. Its SpecHashAnnotation is the hash of the rest.
func RenderDeployment(namespace, image string, spec orchestrator.Spec) (*appsv1ac.DeploymentApplyConfiguration, error) {
	id, version := spec.IntegrationID, spec.Version
	strategy := appsv1ac.DeploymentStrategy()
	if spec.Singleton {
		strategy.WithType(appsv1.RecreateDeploymentStrategyType)
	} else {
		strategy.WithType(appsv1.RollingUpdateDeploymentStrategyType).WithRollingUpdate(appsv1ac.RollingUpdateDeployment().
			WithMaxUnavailable(intstr.FromInt32(0)).
			WithMaxSurge(intstr.FromInt32(1)))
	}
	probe := func(path string, period, failures int32) *corev1ac.ProbeApplyConfiguration {
		p := corev1ac.Probe().WithHTTPGet(corev1ac.HTTPGetAction().WithPath(path).WithPort(intstr.FromString("monitor"))).WithPeriodSeconds(period)
		if failures > 0 {
			p.WithFailureThreshold(failures)
		}
		return p
	}
	container := corev1ac.Container().
		WithName(containerName).
		WithImage(image).
		WithImagePullPolicy(corev1.PullIfNotPresent).
		WithArgs(runArgs...).
		WithPorts(corev1ac.ContainerPort().WithName("monitor").WithContainerPort(MonitorPort).WithProtocol(corev1.ProtocolTCP)).
		WithStartupProbe(probe("/startupz", 2, 20)).
		WithReadinessProbe(probe("/readyz", 2, 0)).
		WithLivenessProbe(probe("/livez", 10, 0)).
		WithResources(corev1ac.ResourceRequirements().
			WithRequests(corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("100m"), corev1.ResourceMemory: resource.MustParse("64Mi")}).
			WithLimits(corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1"), corev1.ResourceMemory: resource.MustParse("256Mi")})).
		// Leave room outside Go's managed heap within the memory limit. The
		// runtime's tokens come from the integration's token Secret.
		WithEnv(corev1ac.EnvVar().WithName("GOMEMLIMIT").WithValue("192MiB"),
			tokenEnv(orchestrator.InspectTokenEnv, id, tokenKeyInspect),
			tokenEnv(orchestrator.ReplayTokenEnv, id, tokenKeyReplay)).
		WithSecurityContext(corev1ac.SecurityContext().
			WithAllowPrivilegeEscalation(false).
			WithReadOnlyRootFilesystem(true).
			WithCapabilities(corev1ac.Capabilities().WithDrop("ALL"))).
		// A runtime that fails at startup says why in its log; the end of the
		// log becomes the reason the Factory shows.
		WithTerminationMessagePolicy(corev1.TerminationMessageFallbackToLogsOnError).
		WithVolumeMounts(
			corev1ac.VolumeMount().WithName("config").WithMountPath(configDir).WithReadOnly(true),
			corev1ac.VolumeMount().WithName("data").WithMountPath(dataDir))
	pod := corev1ac.PodSpec().
		WithAutomountServiceAccountToken(false).
		WithTerminationGracePeriodSeconds(terminationGraceSec).
		WithSecurityContext(corev1ac.PodSecurityContext().
			WithRunAsNonRoot(true).
			WithRunAsUser(runtimeUser).
			WithRunAsGroup(runtimeUser).
			WithSeccompProfile(corev1ac.SeccompProfile().WithType(corev1.SeccompProfileTypeRuntimeDefault))).
		WithContainers(container).
		WithVolumes(
			corev1ac.Volume().WithName("config").WithSecret(corev1ac.SecretVolumeSource().WithSecretName(SecretName(id, version))),
			corev1ac.Volume().WithName("data").WithEmptyDir(corev1ac.EmptyDirVolumeSource().WithSizeLimit(dataLimit)))
	d := appsv1ac.Deployment(DeploymentName(id), namespace).
		WithLabels(labels(id, version)).
		WithSpec(appsv1ac.DeploymentSpec().
			WithReplicas(int32(spec.Replicas)).
			WithSelector(metav1ac.LabelSelector().WithMatchLabels(selector(id))).
			WithStrategy(strategy).
			WithTemplate(corev1ac.PodTemplateSpec().
				WithLabels(labels(id, version)).
				WithAnnotations(map[string]string{GrantsAnnotation: GrantsHash(spec.Grants), TracingAnnotation: orchestrator.ProfileOf(spec.Tracing)}).
				WithSpec(pod)))
	raw, err := json.Marshal(d)
	if err != nil {
		return nil, fmt.Errorf("render deployment: %w", err)
	}
	sum := sha256.Sum256(raw)
	d.WithAnnotations(map[string]string{SpecHashAnnotation: hex.EncodeToString(sum[:16])})
	return d, nil
}

// RenderNetworkPolicy renders the NetworkPolicy of an integration: its
// monitor port may be reached from the Factory's pod only, and nothing else
// of it from anywhere.
func RenderNetworkPolicy(namespace string, spec orchestrator.Spec) *networkingv1.NetworkPolicy {
	port := intstr.FromInt32(MonitorPort)
	tcp := corev1.ProtocolTCP
	return &networkingv1.NetworkPolicy{
		TypeMeta: metav1.TypeMeta{APIVersion: "networking.k8s.io/v1", Kind: "NetworkPolicy"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      DeploymentName(spec.IntegrationID),
			Namespace: namespace,
			Labels:    labels(spec.IntegrationID, spec.Version),
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: selector(spec.IntegrationID)},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
			Ingress: []networkingv1.NetworkPolicyIngressRule{{
				From:  []networkingv1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{FactoryLabel: FactoryName}}}},
				Ports: []networkingv1.NetworkPolicyPort{{Protocol: &tcp, Port: &port}},
			}},
		},
	}
}

#!/bin/sh
# Makes the local kind cluster "aif" with the Factory in it, and forwards the
# Factory to http://127.0.0.1:18080. The POSIX version of cluster-up.ps1.
#
# Idempotent: run it again to roll the Factory onto what changed. Steps:
# create the kind cluster (unless it exists); with AIF_DEV=1, build dif:dev
# from a DIF checkout and aif:dev from this repository and load both into
# kind; make the Secret aif-workbench-token with a random value (unless it
# exists); apply deploy/kind/open (deploy/k8s with the Factory in open mode on
# its pod's loopback, on the released images, which the nodes pull from
# ghcr.io) or, with AIF_DEV=1, deploy/kind/dev (the same on the images just
# built); wait until the Factory is ready; port-forward its Service in the
# background, restarting the forward when the Factory's pod is replaced.
#
# Needs Docker (running), kind, kubectl and curl on the PATH.
#
# Environment:
#   AIF_DEV=1           run images built from source: build dif:dev and aif:dev,
#                       load them and apply deploy/kind/dev; run it again after
#                       a change to rebuild and roll out
#   AIF_DIF_DIR         the DIF checkout (default: ../dif next to this repository)
#   AIF_DIF_DOCKERFILE  the Dockerfile for dif:dev (default: DIF's own, in the checkout)
#   AIF_PORT            the local port of the forward (default 18080)
#   AIF_SKIP_BUILD=1    use dif:dev and aif:dev already loaded; do not build or
#                       load (implies AIF_DEV=1)
set -eu
. "$(dirname "$0")/common.sh"

need_tool docker "Install Docker: https://docs.docker.com/get-docker/"
need_tool kind "Install kind: https://kind.sigs.k8s.io/docs/user/quick-start/#installation"
need_tool kubectl "Install kubectl: https://kubernetes.io/docs/tasks/tools/"
need_tool curl "Install curl."
need_docker_running

dif_dir=${AIF_DIF_DIR:-$REPO_ROOT/../dif}
dif_dockerfile=${AIF_DIF_DOCKERFILE:-$dif_dir/Dockerfile}
port=${AIF_PORT:-18080}
dev=${AIF_DEV:-}
build=
if [ -n "${AIF_SKIP_BUILD:-}" ]; then
	dev=1
elif [ -n "$dev" ]; then
	build=1
fi
if [ -n "$build" ]; then
	[ -f "$dif_dir/go.mod" ] || die "No DIF checkout at $dif_dir. Set AIF_DIF_DIR."
	[ -f "$dif_dockerfile" ] || die "No Dockerfile at $dif_dockerfile."
fi

# 1. The cluster.
if cluster_exists; then
	echo "The kind cluster '$CLUSTER_NAME' exists."
else
	echo "Creating the kind cluster '$CLUSTER_NAME' (one control plane, two workers)..."
	kind create cluster --name "$CLUSTER_NAME" --config "$REPO_ROOT/deploy/kind/cluster.yaml" --wait 180s
fi

# 2. With AIF_DEV=1, the images, built and loaded into every node. Otherwise
# the nodes pull the released images when the Factory is applied.
if [ -n "$build" ]; then
	echo "Building dif:dev from $dif_dir..."
	docker build -t dif:dev -f "$dif_dockerfile" "$dif_dir"
	echo "Building aif:dev..."
	docker build -t aif:dev "$REPO_ROOT"
	echo "Loading the images into the cluster..."
	kind load docker-image dif:dev aif:dev --name "$CLUSTER_NAME"
fi

# 3. The namespace, then the workbench token, which the Deployment needs.
kubectl --context "$KUBE_CONTEXT" apply -f "$REPO_ROOT/deploy/k8s/namespace.yaml"
if kubectl --context "$KUBE_CONTEXT" -n "$NAMESPACE" get secret aif-workbench-token >/dev/null 2>&1; then
	echo "The Secret aif-workbench-token exists; it is kept."
else
	# 32 random bytes as 64 hex characters, through a private file that is
	# removed at once: never on a command line, never in the repository.
	token_file=$(mktemp)
	trap 'rm -f "$token_file"' EXIT
	chmod 600 "$token_file"
	od -An -N32 -tx1 /dev/urandom | tr -d ' \n' >"$token_file"
	kubectl --context "$KUBE_CONTEXT" -n "$NAMESPACE" create secret generic aif-workbench-token "--from-file=token=$token_file"
	rm -f "$token_file"
fi

# 4. The Factory. With images just built, a Deployment that existed is
# restarted, so that its pod runs them (the tag dev does not change).
overlay=open
[ -z "$dev" ] || overlay=dev
existed=
if kubectl --context "$KUBE_CONTEXT" -n "$NAMESPACE" get deployment aif-factory >/dev/null 2>&1; then
	existed=1
fi
kubectl --context "$KUBE_CONTEXT" apply -k "$REPO_ROOT/deploy/kind/$overlay"
if [ -n "$existed" ] && [ -n "$build" ]; then
	kubectl --context "$KUBE_CONTEXT" -n "$NAMESPACE" rollout restart deployment/aif-factory
fi
echo "Waiting for the Factory to be ready..."
kubectl --context "$KUBE_CONTEXT" -n "$NAMESPACE" rollout status deployment/aif-factory --timeout=300s

# 5. The forward, in the background, detached from this shell.
stop_forward
nohup sh "$REPO_ROOT/scripts/cluster-forward.sh" "$port" >/dev/null 2>&1 &
echo $! >"$FORWARD_PID_FILE"

url="http://127.0.0.1:$port"
tries=0
until healthy "$url"; do
	tries=$((tries + 1))
	[ "$tries" -lt 60 ] ||
		die "The Factory is ready in the cluster but does not answer at $url. Is the port taken? The forward logs to $FORWARD_LOG_FILE."
	sleep 1
done
echo
echo "AIF is at $url"
echo "Seed the demo integrations with scripts/cluster-seed.sh; remove it all with scripts/cluster-down.sh."

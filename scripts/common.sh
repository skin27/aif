# What the cluster scripts share. Source it: . "$(dirname "$0")/common.sh"
# POSIX sh.

CLUSTER_NAME=aif
KUBE_CONTEXT=kind-aif
NAMESPACE=aif
REPO_ROOT=$(cd "$(dirname "$0")/.." && pwd)
FORWARD_PID_FILE="${TMPDIR:-/tmp}/aif-cluster-forward.pid"
FORWARD_LOG_FILE="${TMPDIR:-/tmp}/aif-cluster-forward.log"

# die prints a message and stops.
die() {
	printf '%s: %s\n' "$(basename "$0")" "$*" >&2
	exit 1
}

# need_tool stops with a clear message when a command is not on the PATH.
need_tool() {
	command -v "$1" >/dev/null 2>&1 || die "$1 is not installed or not on the PATH. $2"
}

# need_docker_running stops when Docker is installed but its engine does not
# answer, which is what a Docker Desktop that is not started looks like. With
# Docker Desktop stopped, `docker info` can wait for minutes instead of
# failing, so it gets 20 seconds.
need_docker_running() {
	docker info --format '{{.ServerVersion}}' >/dev/null 2>&1 &
	probe=$!
	waited=0
	while kill -0 "$probe" 2>/dev/null; do
		if [ "$waited" -ge 20 ]; then
			kill "$probe" 2>/dev/null
			die "Docker does not answer within 20 seconds: start Docker Desktop (or the Docker engine) and try again."
		fi
		sleep 1
		waited=$((waited + 1))
	done
	wait "$probe" ||
		die "Docker is installed but not running: start Docker Desktop (or the Docker engine) and try again."
}

# cluster_exists tells whether the kind cluster exists.
cluster_exists() {
	kind get clusters 2>/dev/null | grep -qx "$CLUSTER_NAME"
}

# stop_forward stops the port-forward that cluster-up started, if it runs.
# The forward stops its kubectl when it is told to stop.
stop_forward() {
	if [ -f "$FORWARD_PID_FILE" ]; then
		old=$(cat "$FORWARD_PID_FILE")
		case $old in
		'' | *[!0-9]*) ;;
		*) kill "$old" 2>/dev/null || true ;;
		esac
		rm -f "$FORWARD_PID_FILE"
	fi
}

# healthy tells whether the Factory answers at a base URL.
healthy() {
	curl -fsS -m 3 -o /dev/null "$1/api/health" 2>/dev/null
}

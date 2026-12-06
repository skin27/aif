#!/bin/sh
# Forwards the Factory's Service to 127.0.0.1, and keeps forwarding when the
# Factory's pod is replaced. cluster-up starts it in the background;
# cluster-down stops it. The POSIX version of cluster-forward.ps1.
#
# `kubectl port-forward svc/...` binds to one pod, chosen when it starts. When
# that pod goes (a restart, a new image, the acceptance test deleting it), the
# forward breaks. This loop starts kubectl again whenever it exits, or when
# the Factory stops answering through it for three checks in a row. It ends
# by itself when the kind cluster is gone, and stops its kubectl when it is
# stopped. When it ends it removes its PID file, if the file still names it.
# It logs to aif-cluster-forward.log in the temporary directory, kept under
# 1 MiB: a larger log becomes aif-cluster-forward.log.1.
#
# Usage: cluster-forward.sh [port]   (default 18080)
set -u
. "$(dirname "$0")/common.sh"

port=${1:-18080}
url="http://127.0.0.1:$port"
pf=

# remove_own_pid_file removes the PID file when it still names this process,
# so that no stale file is left to name a process that reuses the id.
remove_own_pid_file() {
	if [ -f "$FORWARD_PID_FILE" ] && [ "$(cat "$FORWARD_PID_FILE" 2>/dev/null)" = "$$" ]; then
		rm -f "$FORWARD_PID_FILE"
	fi
}
trap '[ -n "$pf" ] && kill "$pf" 2>/dev/null; remove_own_pid_file; exit 0' INT TERM HUP
trap 'remove_own_pid_file' EXIT

# rotate moves a log of more than 1 MiB to .1, replacing the one before.
rotate() {
	if [ -f "$FORWARD_LOG_FILE" ] && [ "$(wc -c <"$FORWARD_LOG_FILE")" -gt 1048576 ]; then
		mv -f "$FORWARD_LOG_FILE" "$FORWARD_LOG_FILE.1"
	fi
}

log() {
	rotate
	printf '%s %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$*" >>"$FORWARD_LOG_FILE"
}

while cluster_exists; do
	log "forwarding svc/aif-factory to $url"
	kubectl --context "$KUBE_CONTEXT" -n "$NAMESPACE" port-forward svc/aif-factory "$port:8080" --address 127.0.0.1 >>"$FORWARD_LOG_FILE" 2>&1 &
	pf=$!
	failures=0
	sleep 2
	while kill -0 "$pf" 2>/dev/null; do
		if healthy "$url"; then
			failures=0
		else
			failures=$((failures + 1))
		fi
		if [ "$failures" -ge 3 ]; then
			log "the Factory does not answer through the forward; starting it again"
			kill "$pf" 2>/dev/null
			break
		fi
		sleep 2
	done
	wait "$pf" 2>/dev/null
	pf=
	sleep 1
done
log "the kind cluster '$CLUSTER_NAME' is gone; the forward ends"

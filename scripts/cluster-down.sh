#!/bin/sh
# Stops the forward and deletes the kind cluster "aif", with everything in
# it: the Factory, its database volume and every integration. The POSIX
# version of cluster-down.ps1.
#
# Idempotent: without a cluster it only says so. The images aif:dev and
# dif:dev stay in Docker.
set -eu
. "$(dirname "$0")/common.sh"

stop_forward
need_tool kind "Install kind: https://kind.sigs.k8s.io/docs/user/quick-start/#installation"
need_tool docker "Install Docker: https://docs.docker.com/get-docker/"
need_docker_running
if cluster_exists; then
	kind delete cluster --name "$CLUSTER_NAME"
	echo "The kind cluster '$CLUSTER_NAME' is deleted."
else
	echo "There is no kind cluster '$CLUSTER_NAME'."
fi

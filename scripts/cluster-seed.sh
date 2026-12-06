#!/bin/sh
# Creates the demo integrations of slice 4 through the Factory's API, and
# plays them. The POSIX version of cluster-seed.ps1.
#
# Idempotent: an integration that exists is kept as it is, and played when it
# is stopped. The three:
#
#   ticker    deploy/seed/ticker.dil     a timer: a singleton
#   receiver  deploy/seed/receiver.dil   an HTTP (AS2) listener: scalable; it
#                                        idles, since no Service exposes it yet
#   orders    examples/orders.dil        four flows fed by a timer: a singleton
#
# Needs only curl and the Factory's URL, not Docker or kubectl.
#
# Usage: cluster-seed.sh [url]   (default: $AIF_CLUSTER_URL, else
# http://127.0.0.1:18080, the forward of cluster-up)
set -eu
. "$(dirname "$0")/common.sh"

need_tool curl "Install curl."
url=${1:-${AIF_CLUSTER_URL:-http://127.0.0.1:18080}}
url=${url%/}

healthy "$url" || die "The Factory does not answer at $url. Run scripts/cluster-up.sh first, or give its URL."

body=$(mktemp)
request=$(mktemp)
trap 'rm -f "$body" "$request"' EXIT

# json_string prints a file as one JSON string: backslashes, quotes and tabs
# escaped, carriage returns dropped, line breaks as \n.
json_string() {
	tab=$(printf '\t')
	tr -d '\r' <"$1" |
		sed -e 's/\\/\\\\/g' -e 's/"/\\"/g' -e "s/${tab}/\\\\t/g" |
		awk 'BEGIN { printf "%s", "\"" } NR > 1 { printf "%s", "\\n" } { printf "%s", $0 } END { printf "%s", "\"" }'
}

# api METHOD PATH [FILE]: sends a request (with FILE as its JSON body), leaves
# the answer in $body and prints the status.
api() {
	if [ $# -ge 3 ]; then
		curl -sS -m 120 -o "$body" -w '%{http_code}' -X "$1" -H 'Content-Type: application/json' --data-binary "@$3" "$url$2"
	else
		curl -sS -m 120 -o "$body" -w '%{http_code}' -X "$1" "$url$2"
	fi
}

seed() {
	id=$1 name=$2 file=$3
	status=$(api GET "/api/integrations/$id")
	case $status in
	404)
		printf '{"id":"%s","name":"%s","source":%s}' "$id" "$name" "$(json_string "$REPO_ROOT/$file")" >"$request"
		status=$(api POST /api/integrations "$request")
		[ "$status" = 201 ] || die "Creating $id answered $status: $(cat "$body")"
		echo "Created $id from $file."
		;;
	200) echo "$id exists; it is kept." ;;
	*) die "Reading $id answered $status: $(cat "$body")" ;;
	esac
	# The summary's desiredState, without a JSON parser: the field is a plain
	# word.
	if ! tr -d ' \n' <"$body" | grep -q '"desiredState":"running"'; then
		status=$(api POST "/api/integrations/$id/play")
		[ "$status" = 202 ] || die "Playing $id answered $status: $(cat "$body")"
		echo "Played $id."
	fi
}

seed ticker "Ticker" deploy/seed/ticker.dil
seed receiver "Document receiver" deploy/seed/receiver.dil
seed orders "Orders" examples/orders.dil
echo
echo "Open $url to watch them."

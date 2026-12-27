#!/bin/sh
# SelfPost update launcher.
#
# Lives in the operator's project directory beside docker-compose.yml as
# `update.sh`. It holds no update logic of its own on purpose: every run it
# downloads the update worker (`deploy/selfpost-update.sh`) for the target
# version and runs it, so an operator never runs a stale copy of the updater.
#
# Usage:
#   ./update.sh                    update to the newest release tag
#   ./update.sh 2.16.29            update to a specific release
#   ./update.sh 2.16.29 --dir DIR  extra options are passed to the worker
#
# Worker source rule:
#   - for `X.Y.Z` / `vX.Y.Z` try that release's own tag `vX.Y.Z`, so the worker
#     matches the release being installed; a release that predates the worker
#     (its URL answers 404) falls back to `main`;
#   - for `latest` (or no argument) fetch from `main`, where the worker always
#     knows how to resolve the newest release tag and reach it.

set -eu

RAW_BASE="${SELFPOST_UPDATE_RAW_BASE:-https://raw.githubusercontent.com/mixeme/selfpost}"

version="latest"
if [ $# -gt 0 ]; then
	case "$1" in
		-*)
			# Options only (e.g. ./update.sh --dir /srv/selfpost): target is latest,
			# and all arguments go to the worker.
			;;
		*)
			version="$1"
			shift
			;;
	esac
fi

case "$version" in
	latest | "")
		ref="main"
		;;
	v[0-9]*.[0-9]*.[0-9]*)
		ref="v${version#v}"
		;;
	[0-9]*.[0-9]*.[0-9]*)
		ref="v$version"
		;;
	*)
		echo "update.sh: version must be X.Y.Z or 'latest' (got: $version)" >&2
		exit 2
		;;
esac

if [ "$ref" != "main" ] && ! printf '%s' "${ref#v}" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$'; then
	echo "update.sh: version must be X.Y.Z (got: $version)" >&2
	exit 2
fi

command -v curl >/dev/null 2>&1 || {
	echo "update.sh: curl is required" >&2
	exit 1
}
command -v bash >/dev/null 2>&1 || {
	echo "update.sh: bash is required" >&2
	exit 1
}

tmp="$(mktemp "${TMPDIR:-/tmp}/selfpost-update.XXXXXX.sh")"
trap 'rm -f "$tmp"' EXIT HUP INT TERM
chmod 700 "$tmp"

fetch_worker() {
	# curl -f turns an HTTP 404 into a non-zero exit without saving a body.
	# Checking the marker line also stops an HTML error page from running as
	# shell if a proxy answers 200 with an error page.
	curl -fsSL --retry 3 --connect-timeout 15 "$1/deploy/selfpost-update.sh" -o "$tmp" \
		&& [ -s "$tmp" ] \
		&& grep -q '^# SelfPost update worker\.' "$tmp"
}

if ! fetch_worker "$RAW_BASE/$ref"; then
	if [ "$ref" = "main" ]; then
		echo "update.sh: could not download the update worker from $ref" >&2
		exit 1
	fi
	echo "update.sh: $ref does not carry selfpost-update.sh (it predates the update script);" >&2
	echo "using the worker from main to upgrade to this version." >&2
	fetch_worker "$RAW_BASE/main" || {
		echo "update.sh: could not download the update worker from main either" >&2
		exit 1
	}
fi

# Not exec: the EXIT trap above removes $tmp when the worker finishes, and the
# shell exits with the worker's own status.
bash "$tmp" "$version" "$@"

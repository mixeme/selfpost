#!/usr/bin/env bash
# Self-contained tests for deploy/update.sh and deploy/selfpost-update.sh.
# Runs with real bash/sed/awk/tar/gzip and mocked `docker` and `curl` on PATH,
# so no Docker daemon or network is needed (go test runs it in CI).
#
# Copyright (C) 2026 Mikhail Yenuchenko
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
SANDBOX="$(mktemp -d "${TMPDIR:-/tmp}/selfpost-update-test.XXXXXX")"
trap 'if [ "${KEEP_TEST_SANDBOX:-0}" = 1 ]; then echo "sandbox: $SANDBOX" >&2; else rm -rf "$SANDBOX"; fi' EXIT

PASS=0
ok()   { PASS=$((PASS + 1)); printf 'ok %d - %s\n' "$PASS" "$1"; }
fail() { printf 'FAIL: %s\n' "$1" >&2; exit 1; }

# ---------------------------------------------------------------------------
# Unit tests on sourced pure functions
# ---------------------------------------------------------------------------
export SELFPOST_UPDATE_SOURCE_ONLY=1
# shellcheck source=selfpost-update.sh
source "$ROOT/selfpost-update.sh"
unset SELFPOST_UPDATE_SOURCE_ONLY

(

	version_lt 2.16.9 2.16.21 || fail "version_lt 2.16.9 < 2.16.21"
	! version_lt 2.16.29 2.16.29 || fail "version_lt equal must be false"
	! version_lt 2.16.30 2.16.21 || fail "version_lt 2.16.30 < 2.16.21 false"

	u1="$SANDBOX/u1.yml"
	cp "$ROOT/docker-compose.yml" "$u1"
	patch_compose_pins "$u1" 2.16.30
	grep -q 'image: ghcr.io/mixeme/selfpost:2.16.30' "$u1" || fail "pin image"
	grep -q '#v2.16.30}' "$u1" || fail "pin context tag"
	grep -q 'VERSION: 2.16.30' "$u1" || fail "pin VERSION"
	patch_compose_pins "$u1" 2.16.30 # idempotent

	u2="$SANDBOX/u2.yml"
	cp "$u1" "$u2"
	printf '    VERSION: 2.16.31\n' >> "$u2"
	if (patch_compose_pins "$u2" 2.16.30) >/dev/null 2>&1; then
		fail "duplicate VERSION pin must be refused"
	fi
)
ok "unit: semver compare and pin patching (idempotent, duplicate refused)"

# apply_compose_extra_migrations: inserts missing additive keys from upstream, never twice.
(
	cp "$ROOT/docker-compose.yml" "$SANDBOX/upstream.yml"
	sed -E -e '/stop_grace_period:/d' -e '/TLS_RELOAD_INTERVAL_SECONDS:/d' \
		-e 's/selfpost:2\.16\.29/selfpost:2.16.21/g; s/#v2\.16\.29/#v2.16.21/g; s/VERSION: 2\.16\.29/VERSION: 2.16.21/g' \
		"$ROOT/docker-compose.yml" > "$SANDBOX/old.yml"
	apply_compose_extra_migrations "$SANDBOX/old.yml" "$SANDBOX/upstream.yml" >/dev/null
	apply_compose_extra_migrations "$SANDBOX/old.yml" "$SANDBOX/upstream.yml" >/dev/null
	[ "$(grep -c 'stop_grace_period:' "$SANDBOX/old.yml")" = "1" ] || fail "stop_grace_period count"
	[ "$(grep -c 'TLS_RELOAD_INTERVAL_SECONDS:' "$SANDBOX/old.yml")" = "1" ] || fail "TLS_RELOAD_INTERVAL_SECONDS count"
)
ok "unit: extra compose migrations add only missing keys, idempotently"

# ---------------------------------------------------------------------------
# Mocked docker and curl environment for launcher + worker runs
# ---------------------------------------------------------------------------
MOCK="$SANDBOX/mock"
mkdir -p "$MOCK/bin" "$MOCK/state" "$MOCK/state/raw/main/deploy" "$MOCK/state/raw/v2.16.29/deploy"

cp "$ROOT/selfpost-update.sh" "$MOCK/state/raw/main/deploy/selfpost-update.sh"
cp "$ROOT/selfpost-update.sh" "$MOCK/state/raw/v2.16.29/deploy/selfpost-update.sh"

cat > "$MOCK/state/tags.json" <<'EOF'
[
  {"name": "v2.16.9"},
  {"name": "v2.16.30"},
  {"name": "v2.16.21"},
  {"name": "v9.0.0-rc.1"},
  {"name": "not-a-tag"}
]
EOF

cat > "$MOCK/bin/docker" <<'MOCK_DOCKER'
#!/usr/bin/env bash
set -euo pipefail
ST="${MOCK_STATE:?MOCK_STATE required}"
printf '%s\n' "$*" >> "$ST/docker.log"

get_label() {
	local cid="$1" key="$2"
	[ -f "$ST/labels.$cid" ] || return 0
	sed -n "s|^$key=||p" "$ST/labels.$cid" | head -n 1
}

args=("$@")
cmd="${args[0]:-}"

if [ "$cmd" = "compose" ]; then
	[ "${args[1]:-}" = "version" ] && { echo "Docker Compose version v2.30.0"; exit 0; }
	# Walk global options to find subcommand and -f files.
	shift
	files=()
	sub=""
	while [ $# -gt 0 ]; do
		case "$1" in
			-f) files+=("$2"); shift 2 ;;
			-p|--project-directory|--env-file) shift 2 ;;
			-*) shift ;;
			*) sub="$1"; shift; break ;;
		esac
	done
	case "$sub" in
		config)
			for a in "$@"; do [ "$a" = "--services" ] && { echo selfpost; printf '%s\n' "${files[@]}" | grep -q antispam && echo antispam || true; exit 0; }; done
			# config --quiet: verify every -f file exists
			for f in "${files[@]}"; do [ -f "$f" ] || { echo "missing $f" >&2; exit 1; }; done
			printf '%s\n' "$@" | grep -qx -- '--quiet' && exit 0
			img="$(grep -m1 'image: ghcr.io/mixeme/selfpost:' "${files[0]}" | awk '{print $2}')"
			echo "    image: $img"
			exit 0 ;;
		pull)
			[ -f "$ST/pull_fails" ] && { echo "pull failed" >&2; exit 1; } || exit 0 ;;
		up)
			if [ -f "$ST/up_fails" ]; then
				echo "up failed" >&2
				exit 1
			fi
			touch "$ST/up_done" "$ST/healthy"
			cp "$ST/target_version" "$ST/running_version" 2>/dev/null || cp "$ST/expected_target" "$ST/running_version"
			exit 0 ;;
		down) exit 0 ;;
	esac
	exit 0
fi

case "$cmd" in
	ps)
		all=0; filter_selfpost=0; filter_antispam=0
		for a in "$@"; do
			case "$a" in
				*service=antispam*) filter_antispam=1 ;;
				*service=selfpost*) filter_selfpost=1 ;;
			esac
		done
		for a in "$@"; do [ "$a" = "-aq" ] && all=1; done
		if [ "$filter_antispam" = "1" ]; then
			[ -f "$ST/sidecar_present" ] && echo "antispam123" || true
			exit 0
		fi
		if [ "$filter_selfpost" = "1" ]; then
			if [ "$all" = "1" ]; then
				echo "cid111"
			else
				cat "$ST/container_id_file" 2>/dev/null || echo "cid222"
			fi
		fi
		exit 0 ;;
	inspect)
		fmt=""
		cid=""
		for a in "$@"; do
			case "$a" in
				--format) : ;;
				\{*) fmt="$a" ;;
				-*) ;;
				*) [ -z "$cid" ] && [ "$a" != "inspect" ] && cid="$a" ;;
			esac
		done
		# cid is the last non-flag argument
		for a in "${@: -1}"; do cid="$a"; done
		case "$fmt" in
			*State.Running*)
				[ -f "$ST/stopped" ] && echo false || echo true ;;
			*State.Health*)
				[ -f "$ST/healthy" ] && echo healthy || echo starting ;;
			*com.docker.compose.*)
				key="${fmt#*\"}"; key="${key%%\"*}"
				get_label "$cid" "$key" ;;
		esac
		exit 0 ;;
	exec)
		cid="$2"; shift 2
		bin="$1"
		case "$bin" in
			panel)
				[ "${2:-}" = "-version" ] && { cat "$ST/running_version"; exit 0; }
				exit 0 ;;
			selfpost-backup)
				if [ "${2:-}" = "-version" ]; then
					cat "$ST/running_version"; exit 0
				fi
				if [ -f "$ST/backup_fails" ]; then
					exit 1
				fi
				tar czf - -C "$ST/backup_fixture" data/manifest.json
				exit 0 ;;
			curl) exit 0 ;;
		esac
		exit 0 ;;
	rm)
		[ -f "$ST/sidecar_present" ] && rm -f "$ST/sidecar_present"
		echo "removed"
		exit 0 ;;
esac
exit 0
MOCK_DOCKER
chmod +x "$MOCK/bin/docker"

cat > "$MOCK/bin/curl" <<'MOCK_CURL'
#!/usr/bin/env bash
set -euo pipefail
ST="${MOCK_STATE:?}"
out="" url=""
while [ $# -gt 0 ]; do
	case "$1" in
		-o) out="$2"; shift 2 ;;
		--retry|--connect-timeout) shift 2 ;;
		-f*) shift ;;
		-*) shift ;;
		*) url="$1"; shift ;;
	esac
done
write_out() {
	if [ -n "$out" ]; then cat > "$out"; else cat; fi
}

if [[ "$url" == *"/tags?"* ]] || [[ "$url" == *api.github.com/tags* ]]; then
	cat "$ST/tags.json" | write_out
	exit 0
fi

if [[ "$url" == */deploy/selfpost-update.sh ]]; then
	base="${url%/deploy/selfpost-update.sh}"
	ref="${base##*/}"
	src="$ST/raw/$ref/deploy/selfpost-update.sh"
	if [ -f "$src" ]; then
		cat "$src" | write_out
		exit 0
	fi
	exit 22 # HTTP 404 with -f
fi

if [[ "$url" == */tar.gz/refs/tags/* ]]; then
	tag="${url##*/}"
	tarfile="$ST/tarballs/$tag.tar.gz"
	[ -f "$tarfile" ] || exit 22
	cat "$tarfile" | write_out
	exit 0
fi

exit 22
MOCK_CURL
chmod +x "$MOCK/bin/curl"

# Mock sudo: re-runs the command as-is (no root change), preserving env. The
# worker's SELFPOST_UPDATE_SUDO_DONE guard prevents a re-exec loop.
printf '#!/usr/bin/env bash\nexec "$@"\n' > "$MOCK/bin/sudo"
chmod +x "$MOCK/bin/sudo"

export PATH="$MOCK/bin:$PATH"
export MOCK_STATE="$MOCK/state"
export SELFPOST_UPDATE_RAW_BASE="https://raw.test.local/mixeme/selfpost"

# Build a target source tarball for v2.16.29 whose deploy/ has 2.16.29 pins.
TARGET_TREE="$SANDBOX/target-tree"
mkdir -p "$TARGET_TREE/selfpost-2.16.29/deploy"
cp -R "$ROOT/antispam" "$ROOT/docker-compose.yml" "$ROOT/update.sh" "$ROOT/selfpost-update.sh" \
	"$TARGET_TREE/selfpost-2.16.29/deploy/"
# Fixture pins are 2.16.29 whatever version the checkout's own compose pins
# right now — a release commit bumping docker-compose.yml must not change
# what is inside the staged v2.16.29 tarball.
sed -i -E \
	-e 's|(ghcr\.io/mixeme/selfpost:)[0-9.]+|\12.16.29|g' \
	-e 's|#v[0-9.]+}|#v2.16.29}|g' \
	-e 's|VERSION: [0-9.]+|VERSION: 2.16.29|g' \
	"$TARGET_TREE/selfpost-2.16.29/deploy/docker-compose.yml"

mkdir -p "$MOCK/state/tarballs"
tar czf "$MOCK/state/tarballs/v2.16.29.tar.gz" -C "$TARGET_TREE" selfpost-2.16.29

# Also stage the tarball for the worker under main (identical target tree).
mkdir -p "$MOCK/state/backup_fixture/data"
printf '{"version":"2.16.21"}\n' > "$MOCK/state/backup_fixture/data/manifest.json"

make_project() {
	# make_project DIR TARGET_VERSION_FOR_MOCK [OLD_VERSION]
	local dir="$1" newver="$2" oldver="${3:-2.16.21}"
	mkdir -p "$dir/antispam/rspamd" "$dir/data" "$dir/certs"
	sed -E \
		-e '/stop_grace_period:/d' \
		-e '/TLS_RELOAD_INTERVAL_SECONDS:/d' \
		-e "s|ghcr\.io/mixeme/selfpost:[0-9.]+|ghcr.io/mixeme/selfpost:$oldver|g" \
		-e "s|#v[0-9.]+}|#v$oldver}|g" \
		-e "s|VERSION: [0-9.]+|VERSION: $oldver|g" \
		-e 's|# - /etc/letsencrypt:/etc/letsencrypt:ro|- /etc/letsencrypt:/etc/letsencrypt:ro|' \
		"$ROOT/docker-compose.yml" > "$dir/docker-compose.yml"
	printf 'SELFPOST_HOSTNAME=mail.example.org\nINBOUND_RELAY_ENABLE=true\n' > "$dir/.env"
	cp "$ROOT/antispam/docker-compose.antispam.yml" "$dir/antispam/"
	cp "$ROOT/antispam/rspamd/milter_headers.conf" "$dir/antispam/rspamd/"
	# Deliberately omit rspamd.local.lua — the operator is on a 3-file sidecar.
	printf 'keep me\n' > "$dir/antispam/notes.txt"

	# Fake running container labels, exactly as Compose writes them.
	local st="$MOCK/state"
	cat > "$st/labels.cid111" <<EOF
com.docker.compose.project=$(basename "$dir")
com.docker.compose.project.working_dir=$dir
com.docker.compose.project.config_files=$dir/docker-compose.yml,$dir/antispam/docker-compose.antispam.yml
EOF
	cp "$st/labels.cid111" "$st/labels.cid222"
	printf '%s\n' "$oldver" > "$st/running_version"
	printf '%s\n' "$newver" > "$st/expected_target"
	printf 'cid222\n' > "$st/container_id_file"
	touch "$st/sidecar_present"
}

reset_state_files() {
	rm -f "$MOCK/state/up_fails" "$MOCK/state/backup_fails" "$MOCK/state/healthy" \
		"$MOCK/state/up_done" "$MOCK/state/docker.log"
}

# --- Test 1: launcher + worker full upgrade 2.16.21 -> 2.16.29 -------------
P1="$SANDBOX/op1"
reset_state_files
make_project "$P1" 2.16.29 2.16.21
if ! "$ROOT/update.sh" 2.16.29 --dir "$P1" > "$SANDBOX/t1.out" 2>&1; then
	cat "$SANDBOX/t1.out" >&2
	fail "full mocked upgrade 2.16.21 -> 2.16.29 failed"
fi
grep -q 'image: ghcr.io/mixeme/selfpost:2.16.29' "$P1/docker-compose.yml" || fail "t1: image pin"
grep -q '#v2.16.29}' "$P1/docker-compose.yml" || fail "t1: context pin"
grep -q 'VERSION: 2.16.29' "$P1/docker-compose.yml" || fail "t1: VERSION pin"
grep -q 'stop_grace_period: 45s' "$P1/docker-compose.yml" || fail "t1: stop_grace_period added"
grep -q 'TLS_RELOAD_INTERVAL_SECONDS:' "$P1/docker-compose.yml" || fail "t1: TLS_RELOAD_INTERVAL_SECONDS added"
grep -q '^\s*- /etc/letsencrypt:/etc/letsencrypt:ro' "$P1/docker-compose.yml" || fail "t1: operator's letsencrypt mount preserved"
[ -f "$P1/antispam/rspamd/rspamd.local.lua" ] || fail "t1: new 4th rspamd file synced"
[ -f "$P1/antispam/notes.txt" ] || fail "t1: operator's own antispam file kept"
[ -x "$P1/update.sh" ] || fail "t1: launcher installed and executable"
# Backup written outside project and valid.
b1s=( "$SANDBOX/selfpost-update-backups/"*-to-2.16.29/full-backup.tar.gz ); b1="${b1s[${#b1s[@]}-1]}"
gzip -t "$b1" || fail "t1: backup gzip invalid"
# Compose invocations carried both -f files and the container label's project name.
grep -q -- '-f .*docker-compose.yml.*-f .*antispam/docker-compose.antispam.yml' "$MOCK/state/docker.log" || fail "t1: antispam -f missing in compose calls"
grep -q 'up -d' "$MOCK/state/docker.log" || fail "t1: compose up -d not called"
# Worker temp files cleaned up (trap on EXIT removes $workdir).
if grep -q 'selfpost-update-src' "$P1/docker-compose.yml"; then fail "t1: leaked temp path into compose"; fi
ok "e2e-mock: launcher -> worker 2.16.21 to 2.16.29 keeps edits, adds 4th file, backs up, updates launcher"

# --- Test 2: explicit target from a tag that lacks the worker falls back to main
P2="$SANDBOX/op2"
reset_state_files
make_project "$P2" 2.16.29 2.16.21
# Remove v2.16.29 worker from mock raw so launcher must fall back to main.
mv "$MOCK/state/raw/v2.16.29/deploy/selfpost-update.sh" "$MOCK/state/raw/v2.16.29/deploy/selfpost-update.sh.bak"
if ! "$ROOT/update.sh" v2.16.29 --dir "$P2" > "$SANDBOX/t2.out" 2>&1; then
	cat "$SANDBOX/t2.out" >&2
	fail "fallback to main worker failed"
fi
mv "$MOCK/state/raw/v2.16.29/deploy/selfpost-update.sh.bak" "$MOCK/state/raw/v2.16.29/deploy/selfpost-update.sh"
grep -q 'predates the update script' "$SANDBOX/t2.out" || fail "t2: expected fallback notice"
grep -q 'image: ghcr.io/mixeme/selfpost:2.16.29' "$P2/docker-compose.yml" || fail "t2: target pin applied"
ok "e2e-mock: launcher falls back to main worker for tags without selfpost-update.sh (and v-prefix accepted)"

# --- Test 3: `latest` resolves newest SemVer tag via API (ignores prerelease)
P3="$SANDBOX/op3"
reset_state_files
# Put a 2.16.30 tarball in place for the resolved latest version.
mkdir -p "$SANDBOX/t30/selfpost-2.16.30/deploy"
cp -R "$TARGET_TREE/selfpost-2.16.29/deploy/." "$SANDBOX/t30/selfpost-2.16.30/deploy/"
sed -i -E 's/2\.16\.29/2.16.30/g' "$SANDBOX/t30/selfpost-2.16.30/deploy/docker-compose.yml"
tar czf "$MOCK/state/tarballs/v2.16.30.tar.gz" -C "$SANDBOX/t30" selfpost-2.16.30
make_project "$P3" 2.16.30 2.16.29
if ! "$ROOT/update.sh" --dir "$P3" > "$SANDBOX/t3.out" 2>&1; then
	cat "$SANDBOX/t3.out" >&2
	fail "latest upgrade failed"
fi
grep -q 'latest release tag resolves to 2.16.30' "$SANDBOX/t3.out" || fail "t3: latest resolution did not pick 2.16.30 over rc.1"
grep -q 'image: ghcr.io/mixeme/selfpost:2.16.30' "$P3/docker-compose.yml" || fail "t3: 2.16.30 pin applied"
ok "e2e-mock: 'latest' resolves highest stable tag via tags API (2.16.30 over 9.0.0-rc.1)"

# --- Test 4: failed `up -d` keeps backup, restores nothing silently, prints rollback
P4="$SANDBOX/op4"
reset_state_files
make_project "$P4" 2.16.29 2.16.21
touch "$MOCK/state/up_fails"
if "$ROOT/selfpost-update.sh" --dir "$P4" 2.16.29 > "$SANDBOX/t4.out" 2>&1; then
	fail "t4: upgrade should have failed when compose up fails"
fi
grep -q 'Rollback, if needed' "$SANDBOX/t4.out" || fail "t4: rollback block not printed on failure"
b4s=( "$SANDBOX/selfpost-update-backups/"*-to-2.16.29/full-backup.tar.gz ); b4="${b4s[${#b4s[@]}-1]}"
[ -f "$b4" ] || fail "t4: backup not present after failure"
grep -q -- '-pre-update' "$SANDBOX/t4.out" || fail "t4: full-restore rollback dir missing"
# Rollback commands must reference relative -f files, not the broken dir's absolute paths.
grep -q -- '-f docker-compose.yml -f antispam/docker-compose.antispam.yml up -d' "$SANDBOX/t4.out" \
	|| fail "t4: rollback up command lacks relative -f flags"
ok "e2e-mock: failed up -d prints rollback with relative -f paths and leaves backup intact"

# --- Test 5: downgrade refused before touching anything ----------------------
P5="$SANDBOX/op5"
reset_state_files
make_project "$P5" 2.16.21 2.16.29
cp "$P5/docker-compose.yml" "$SANDBOX/t5.before"
if "$ROOT/selfpost-update.sh" --dir "$P5" 2.16.21 > "$SANDBOX/t5.out" 2>&1; then
	fail "t5: downgrade must be refused"
fi
cmp -s "$P5/docker-compose.yml" "$SANDBOX/t5.before" || fail "t5: compose touched on refused downgrade"
grep -q -- '--allow-downgrade' "$SANDBOX/t5.out" || fail "t5: refusal should mention --allow-downgrade"
ok "e2e-mock: downgrade refused without touching compose and with a clear message"

# --- Test 6: dry-run changes nothing ----------------------------------------
P6="$SANDBOX/op6"
reset_state_files
make_project "$P6" 2.16.29 2.16.21
if ! "$ROOT/selfpost-update.sh" --dir "$P6" --dry-run 2.16.29 > "$SANDBOX/t6.out" 2>&1; then
	cat "$SANDBOX/t6.out" >&2
	fail "t6: dry-run failed"
fi
grep -q 'image: ghcr.io/mixeme/selfpost:2.16.21' "$P6/docker-compose.yml" || fail "t6: dry-run modified compose"
[ ! -d "$P6/update.sh" ] || true
if grep -q 'compose up -d' "$MOCK/state/docker.log"; then fail "t6: dry-run ran up -d"; fi
ok "e2e-mock: --dry-run runs checks without changing files or starting containers"

printf 'All %d tests passed.\n' "$PASS"

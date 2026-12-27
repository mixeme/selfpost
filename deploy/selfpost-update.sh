#!/usr/bin/env bash
# SelfPost update worker.
#
# Does an in-place upgrade of a running SelfPost stack to one published git
# tag `vX.Y.Z`. Normally invoked by `deploy/update.sh` (the `./update.sh`
# launcher in the project directory), which downloads this file from the
# target release's tag (or from `main` for releases that predate it).
#
# What it automates so the operator does not track release-by-release notes:
#   - exact compose file set (`-f ...`) taken from the running container's
#     `com.docker.compose.project.config_files` label, not guessed from which
#     files happen to sit on disk (antispam / nginx / Caddy / Traefik stay);
#   - full backup via `selfpost-backup` (live `VACUUM INTO` snapshot, no
#     downtime) BEFORE touching anything; without a valid archive it stops;
#   - pin-only edits inside the operator's own docker-compose.yml, so their
#     `/etc/letsencrypt` mount, ports and extra settings are kept, plus a
#     small, explicit set of additive migrations when newer tags added keys;
#   - `deploy/antispam` (and active proxy fragment dirs) copied from a tarball
#     of the TARGET tag — never from `main` and never from a fixed file list
#     that misses newly added files like `rspamd.local.lua`;
#   - local `SELFPOST_SOURCE` clone checked out at the target tag, so the
#     `VERSION` stamp and the code built agree (docs/guide.md, Fixed image tag);
#   - `pull` + `up -d`, health check `/healthz` and `panel -version` checks,
#     and an honest rollback block (a schema upgrade cannot be undone by just
#     starting an older image — internal/store/store.go refuses a DB whose
#     `user_version` is newer than the binary knows).
#
# Copyright (C) 2026 Mikhail Yenuchenko
set -euo pipefail

# SelfPost update worker. (Marker checked by the launcher.)

RAW_BASE="${SELFPOST_UPDATE_RAW_BASE:-https://raw.githubusercontent.com/mixeme/selfpost}"
TARBALL_BASE="${SELFPOST_UPDATE_TARBALL_BASE:-https://codeload.github.com/mixeme/selfpost/tar.gz/refs/tags}"
API_TAGS_URL="${SELFPOST_UPDATE_API_TAGS_URL:-https://api.github.com/repos/mixeme/selfpost/tags?per_page=100}"
# Upgrades older than 2.16.2 carry the old `/etc/postfix/tls` cert mount; that
# one-time move to `/etc/selfpost/tls` is a documented manual diff in guide.
MIN_AUTOMATIC_VERSION="2.16.2"

log()  { printf 'selfpost-update: %s\n' "$*"; }
warn() { printf 'selfpost-update: WARNING: %s\n' "$*" >&2; }
die()  { printf 'selfpost-update: ERROR: %s\n' "$*" >&2; exit 1; }

usage() {
	cat >&2 <<'EOF'
Usage: selfpost-update.sh [options] [version|latest]

Arguments:
  version|latest   target release X.Y.Z (or vX.Y.Z); default: latest release tag

Options:
  --dir DIR          operator's project directory (default: current directory)
  --backup-dir DIR   parent directory for pre-update backups
                     (default: <project parent>/selfpost-update-backups)
  --allow-downgrade  allow installing a version older than the running one
                     (only safe when the DB schema did not advance between them)
  --dry-run          run read-only checks and print the plan, change nothing
  -h, --help         show this help
EOF
}

# version_lt A B: true when A < B in semantic version order. `sort -V` is GNU
# coreutils, standard on the Debian/Ubuntu hosts SelfPost's guide targets.
version_lt() {
	[ "$1" != "$2" ] && [ "$(printf '%s\n%s\n' "$1" "$2" | sort -V | head -n 1)" = "$1" ]
}

normalize_version() {
	local v="${1#v}"
	printf '%s' "$v"
}

valid_version() {
	[[ "$1" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]
}

# resolve_latest_version prints X.Y.Z of the newest SemVer tag on GitHub.
# The repository publishes git tags for every release (GitHub Releases are
# optional and not created by release.yml), so the tags API — not
# `releases/latest` — is the source of truth.
resolve_latest_version() {
	local json tags v
	json="$(curl -fsSL --retry 3 --connect-timeout 15 "$API_TAGS_URL")" \
		|| die "could not fetch the tag list from $API_TAGS_URL"
	tags="$(printf '%s' "$json" | sed -nE 's/.*"name"[[:space:]]*:[[:space:]]*"([^"]+)".*/\1/p' | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' || true)"
	[ -n "$tags" ] || die "no SemVer vX.Y.Z tags found in the GitHub tags response"
	v="$(printf '%s\n' "$tags" | sort -V | tail -n 1)"
	v="${v#v}"
	valid_version "$v" || die "could not determine the newest version"
	printf '%s' "$v"
}

# Label lookup on a container id. Never fails under `set -e`.
container_label() {
	docker inspect --format "{{index .Config.Labels \"$2\"}}" "$1" 2>/dev/null || true
}

# find_selfpost_container prints the container id of the `selfpost` compose
# service whose project directory (working_dir or the directory of the first
# config file) is $1. Searches stopped containers too so config labels can
# still be read; `docker ps -q` status is checked separately for live backup.
find_selfpost_container() {
	local dir="$1" cid first_cfg workdir
	for cid in $(docker ps -aq --filter "label=com.docker.compose.service=selfpost" 2>/dev/null || true); do
		first_cfg="$(container_label "$cid" com.docker.compose.project.config_files)"
		first_cfg="${first_cfg%%,*}"
		workdir="$(container_label "$cid" com.docker.compose.project.working_dir)"
		if [ -n "$first_cfg" ] && [[ "$first_cfg" != /* ]]; then
			first_cfg="$workdir/$first_cfg"
		fi
		if [ "$workdir" = "$dir" ] || { [ -n "$first_cfg" ] && [ "$(dirname "$first_cfg")" = "$dir" ]; }; then
			printf '%s' "$cid"
			return 0
		fi
	done
	return 1
}

container_running() {
	[ "$(docker inspect --format '{{.State.Running}}' "$1" 2>/dev/null || echo false)" = "true" ]
}

# compose_env_file_value KEY FILE: last uncommented KEY=value in .env, quotes stripped.
env_file_value() {
	[ -f "$2" ] || return 0
	sed -n "s/^[[:space:]]*$1[[:space:]]*=[[:space:]]*//p" "$2" | tail -n 1 | sed -e 's/^"\(.*\)"$/\1/' -e "s/^'\(.*\)'$/\1/"
}

# patch_compose_pins edits $1 in place so image tag, build context tag and
# build arg VERSION all equal $2. Refuses unless each pattern occurs exactly
# once, so a hand-restructured compose file is never half-patched.
patch_compose_pins() {
	local file="$1" target="$2"
	local n_img n_ctx n_ver
	[ -f "$file" ] || die "compose file $file not found"
	n_img="$(grep -cE '^[[:space:]]+image:[[:space:]]+ghcr\.io/mixeme/selfpost:[0-9]+\.[0-9]+\.[0-9]+' "$file" || true)"
	n_ctx="$(grep -cE 'https://github\.com/mixeme/selfpost\.git#v[0-9]+\.[0-9]+\.[0-9]+' "$file" || true)"
	n_ver="$(grep -cE '^[[:space:]]+VERSION:[[:space:]]+[0-9]+\.[0-9]+\.[0-9]+[[:space:]]*$' "$file" || true)"
	[ "$n_img" = "1" ] || die "expected exactly one selfpost image pin in $file, found $n_img"
	[ "$n_ctx" = "1" ] || die "expected exactly one GitHub build context pin in $file, found $n_ctx"
	[ "$n_ver" = "1" ] || die "expected exactly one VERSION build arg in $file, found $n_ver"

	local tmp="$file.selfpost-update.tmp"
	cp -p "$file" "$tmp"
	sed -i -E \
		-e "s|^([[:space:]]+image:[[:space:]]+ghcr\.io/mixeme/selfpost:)[0-9]+\.[0-9]+\.[0-9]+([[:space:]]*)$|\1$target\2|" \
		-e "s|(https://github\.com/mixeme/selfpost\.git#v)[0-9]+\.[0-9]+\.[0-9]+|\1$target|g" \
		-e "s|^([[:space:]]+VERSION:[[:space:]]+)[0-9]+\.[0-9]+\.[0-9]+([[:space:]]*)$|\1$target\2|" \
		"$tmp"
	mv -f "$tmp" "$file"
}

# apply_compose_extra_migrations adds keys that a release introduced into
# deploy/docker-compose.yml beyond the three version pins.
#
# RELEASE RULE (docs/development.md): when a change to deploy/docker-compose.yml
# between tags is more than the three pins, add an idempotent rule here. Each
# rule compares against the upstream compose file of the TARGET tag ($2), so
# the value inserted is always the one the target release ships — and a rule
# only fires when the operator's compose ($1) lacks the key.
apply_compose_extra_migrations() {
	local file="$1" upstream="$2"
	[ -f "$upstream" ] || die "upstream compose $upstream not found"
	local tmp="$file.selfpost-update.mig.tmp" line

	# 2.16.24: stop_grace_period: 45s (stop budgets nest so a stop never kills
	# the panel mid-mail). Top-level service key, 4-space indent.
	if ! grep -qE '^[[:space:]]+stop_grace_period:' "$file" && grep -qE '^[[:space:]]+stop_grace_period:' "$upstream"; then
		line="$(grep -m1 -E '^[[:space:]]+stop_grace_period:' "$upstream")"
		cp -p "$file" "$tmp"
		awk -v ins="$line" '
			{ print }
			!done && /^    restart:[[:space:]]*unless-stopped/ { print ins; done=1 }
		' "$tmp" > "$tmp.out"
		mv -f "$tmp.out" "$tmp"
		mv -f "$tmp" "$file"
		log "compose: added $(printf '%s' "$line" | sed 's/^[[:space:]]*//')"
	fi

	# Environment pass-throughs added after 2.16.21 (e.g. 2.16.24's
	# TLS_RELOAD_INTERVAL_SECONDS: "${TLS_RELOAD_INTERVAL_SECONDS:-86400}").
	# Copied from upstream only when missing locally, so an operator's own
	# line or value is never overwritten.
	if grep -qE '^    environment:' "$upstream"; then
		while IFS= read -r line; do
			local key
			key="${line%%:*}"
			key="$(printf '%s' "$key" | sed 's/^[[:space:]]*//')"
			if ! grep -qE "^[[:space:]]+$key:" "$file"; then
				cp -p "$file" "$tmp"
				awk -v ins="$line" '
					{ print }
					!done && /^    environment:/ { print ins; done=1 }
				' "$tmp" > "$tmp.out"
				mv -f "$tmp.out" "$tmp"
				mv -f "$tmp" "$file"
				log "compose: added $key environment entry"
			fi
		done < <(grep -E '^[[:space:]]+[A-Z0-9_]+:[[:space:]]+"\$\{[A-Z0-9_]+:-[^}]*\}"' "$upstream" || true)
	fi
}

# sync_deploy_subdir copies tracked deploy files from the target tag's tree
# into the operator's dir, overwriting old tracked files (so updated rules
# and new files such as rspamd.local.lua arrive together) and never deleting
# files of the operator's own. Prints non-upstream local files for visibility.
sync_deploy_subdir() {
	local src_root="$1" sub="$2" dst="$3"
	[ -d "$src_root/deploy/$sub" ] || return 0
	mkdir -p "$dst"
	cp -a "$src_root/deploy/$sub/." "$dst/"
	find "$dst" -name '*.sh' -type f -exec chmod +x {} + 2>/dev/null || true

	local extras
	extras="$(cd "$dst" && find . -type f | sort | while read -r f; do
		[ -f "$src_root/deploy/$sub/$f" ] || printf '  %s\n' "$f"
	done)"
	if [ -n "$extras" ]; then
		log "kept local files in $sub not shipped by upstream:"
		printf '%s\n' "$extras"
	fi
}

# require_running_or_cold_backup backs up the project before any change.
# Live backup uses selfpost-backup (consistent SQLite VACUUM INTO snapshot,
# includes docker-compose.yml, .env, certs/, data/ and data/manifest.json).
# If the panel container is stopped, does a stopped tar of the whole dir
# (guide method 3: safe when stopped; no manifest guard on restore).
take_pre_update_backup() {
	local container="$1" project_dir="$2" backup_dir="$3"
	mkdir -p "$backup_dir/files" || die "cannot create $backup_dir"
	chmod 700 "$backup_dir" 2>/dev/null || true

	# Compose files and antispam/ are kept as plain copies too: full backup does
	# NOT include antispam/, and file-only rollback should not need an unpack.
	local f rel i
	for ((i = 1; i < ${#COMPOSE_FILES_ARGS[@]}; i += 2)); do
		f="${COMPOSE_FILES_ARGS[$i]}"
		rel="${f#"$project_dir"/}"
		mkdir -p "$backup_dir/files/$(dirname "$rel")"
		[ -f "$f" ] && cp -p "$f" "$backup_dir/files/$rel"
	done
	if [ -d "$project_dir/antispam" ]; then
		mkdir -p "$backup_dir/files/antispam"
		cp -a "$project_dir/antispam/." "$backup_dir/files/antispam/"
	fi

	local archive="$backup_dir/full-backup.tar.gz"
	if [ -n "$container" ] && container_running "$container"; then
		log "taking live full backup via selfpost-backup..."
		(
			umask 077
			docker exec "$container" selfpost-backup > "$archive.partial"
		) || die "selfpost-backup failed; refusing to update without a backup"
		gzip -t "$archive.partial" 2>/dev/null || die "selfpost-backup output is not a valid gzip archive; refusing to update"
		tar tzf "$archive.partial" data/manifest.json >/dev/null 2>&1 \
			|| die "backup archive has no data/manifest.json; refusing to update"
		mv -f "$archive.partial" "$archive"
	else
		warn "panel container is not running; making a stopped tar of the project directory"
		(
			umask 077
			tar czf "$archive.partial" --exclude='./data/log' -C "$project_dir" .
		) || die "stopped backup tar failed; refusing to update"
		gzip -t "$archive.partial" || die "backup tar failed gzip check"
		mv -f "$archive.partial" "$archive"
	fi
	log "backup ready: $archive"
}

# compose_rel_files builds `-f <rel1> -f <rel2>` relative to project_dir from
# COMPOSE_FILES_ARGS, so the printed rollback commands work inside a restored
# directory rather than pointing back at the broken one's absolute files.
compose_rel_files() {
	local project_dir="$1" i f rel out=""
	for ((i = 1; i < ${#COMPOSE_FILES_ARGS[@]}; i += 2)); do
		f="${COMPOSE_FILES_ARGS[$i]}"
		rel="${f#"$project_dir"/}"
		out="$out -f $rel"
	done
	printf '%s' "${out# }"
}

print_rollback() {
	local project_dir="$1" backup_dir="$2" old_version="$3" proj="$4"
	local rel_flags
	rel_flags="$(compose_rel_files "$project_dir")"
	cat >&2 <<EOF

Rollback, if needed (backup kept at $backup_dir):
  A. Only deploy files changed (schema did not move):
       cp -a "$backup_dir/files/." "$project_dir/"
       docker compose --project-directory "$project_dir" -p "$proj" $rel_flags up -d
  B. Schema moved (an older image refuses this database on start):
       docker compose --project-directory "$project_dir" -p "$proj" $rel_flags down
       mkdir -p "${project_dir}-pre-update"
       tar xzf "$backup_dir/full-backup.tar.gz" -C "${project_dir}-pre-update"
       # antispam/ is not part of a full backup; restore it from our file copy:
       [ ! -d "$backup_dir/files/antispam" ] || cp -a "$backup_dir/files/antispam" "${project_dir}-pre-update/antispam"
       docker compose --project-directory "${project_dir}-pre-update" -p "$proj" $rel_flags up -d
     (The backup carries image tag ${old_version} in docker-compose.yml.)
EOF
}

# Globals used by the failure trap to print rollback instructions when an
# upgrade step fails AFTER the pre-update backup was taken.
RB_PROJECT_DIR=""
RB_BACKUP_DIR=""
RB_OLD_VERSION=""
RB_PROJECT_NAME=""
RB_DONE=0

WORKDIR_TO_CLEAN=""

on_worker_exit() {
	local rc=$?
	[ -z "$WORKDIR_TO_CLEAN" ] || rm -rf "$WORKDIR_TO_CLEAN"
	if [ "$rc" -ne 0 ] && [ -n "$RB_BACKUP_DIR" ] && [ "$RB_DONE" != "1" ]; then
		printf '\nselfpost-update: update failed (exit %d). Pre-update backup and compose copies are intact.\n' "$rc" >&2
		print_rollback "$RB_PROJECT_DIR" "$RB_BACKUP_DIR" "$RB_OLD_VERSION" "$RB_PROJECT_NAME" || true
	fi
}

# Update the permanent launcher beside docker-compose.yml from the target
# tag's tree, atomically and executable, so next time `./update.sh` suffices.
install_launcher() {
	local src_root="$1" project_dir="$2"
	[ -f "$src_root/deploy/update.sh" ] || return 0
	local tmp="$project_dir/.update.sh.new"
	cp "$src_root/deploy/update.sh" "$tmp"
	chmod 755 "$tmp"
	mv -f "$tmp" "$project_dir/update.sh"
}

main() {
	local orig_args=("$@")
	local project_dir="$PWD" backup_root="" target_arg="latest"
	local allow_downgrade=0 dry_run=0

	while [ $# -gt 0 ]; do
		case "$1" in
			--dir)
				[ $# -ge 2 ] || die "--dir needs a path"
				project_dir="$2"; shift 2 ;;
			--backup-dir)
				[ $# -ge 2 ] || die "--backup-dir needs a path"
				backup_root="$2"; shift 2 ;;
			--allow-downgrade)
				allow_downgrade=1; shift ;;
			--dry-run)
				dry_run=1; shift ;;
			-h | --help)
				usage; return 0 ;;
			-*)
				die "unknown option: $1 (see --help)" ;;
			*)
				target_arg="$1"; shift ;;
		esac
	done

	project_dir="$(cd "$project_dir" 2>/dev/null && pwd)" || die "project directory does not exist"
	[ -f "$project_dir/docker-compose.yml" ] || die "no docker-compose.yml in $project_dir (pass --dir)"
	[ -f "$project_dir/.env" ] || die "no .env in $project_dir (pass --dir to the directory with docker-compose.yml and .env)"
	command -v docker >/dev/null 2>&1 || die "docker is required"
	docker compose version >/dev/null 2>&1 || die "Docker Compose v2 ('docker compose') is required"
	command -v curl >/dev/null 2>&1 || die "curl is required"
	command -v tar >/dev/null 2>&1 || die "tar is required"
	command -v gzip >/dev/null 2>&1 || die "gzip is required"

	if [ "$(id -u)" != "0" ] && [ "$dry_run" = "0" ] && [ "${SELFPOST_UPDATE_SUDO_DONE:-0}" != "1" ]; then
		if command -v sudo >/dev/null 2>&1; then
			log "re-running as root via sudo..."
			exec sudo env SELFPOST_UPDATE_SUDO_DONE=1 SELFPOST_UPDATE_RAW_BASE="$RAW_BASE" \
				SELFPOST_UPDATE_TARBALL_BASE="$TARBALL_BASE" SELFPOST_UPDATE_API_TAGS_URL="$API_TAGS_URL" \
				bash "$0" "${orig_args[@]}" --dir "$project_dir"
		fi
		warn "not running as root and sudo not found; continuing with current privileges"
	fi

	local target
	if [ "$target_arg" = "latest" ]; then
		target="$(resolve_latest_version)"
		log "latest release tag resolves to $target"
	else
		target="$(normalize_version "$target_arg")"
	fi
	valid_version "$target" || die "invalid target version: $target_arg"

	local container=""
	container="$(find_selfpost_container "$project_dir" || true)"

	local project_name config_files_raw
	project_name=""
	config_files_raw=""
	if [ -n "$container" ]; then
		project_name="$(container_label "$container" com.docker.compose.project)"
		config_files_raw="$(container_label "$container" com.docker.compose.project.config_files)"
	fi
	project_name="${project_name:-$(basename "$project_dir")}"

	# Build COMPOSE_FILES_ARGS from the exact config_files label when present.
	ACTIVE_CONFIG_FILES=""
	local COMPOSE_FILES_ARGS=() cfg
	if [ -n "$config_files_raw" ]; then
		IFS=',' read -ra _cfgs <<< "$config_files_raw"
		for cfg in "${_cfgs[@]}"; do
			[ -f "$cfg" ] || die "compose file from container label is missing: $cfg"
			COMPOSE_FILES_ARGS+=(-f "$cfg")
			ACTIVE_CONFIG_FILES="$ACTIVE_CONFIG_FILES $cfg"
		done
	else
		log "no config_files label found; falling back to files on disk"
		COMPOSE_FILES_ARGS=(-f "$project_dir/docker-compose.yml")
		ACTIVE_CONFIG_FILES=" $project_dir/docker-compose.yml"
		if [ -f "$project_dir/antispam/docker-compose.antispam.yml" ]; then
			COMPOSE_FILES_ARGS+=(-f "$project_dir/antispam/docker-compose.antispam.yml")
			ACTIVE_CONFIG_FILES="$ACTIVE_CONFIG_FILES $project_dir/antispam/docker-compose.antispam.yml"
		fi
	fi

	# Base compose path = first config file in the compose invocation.
	local base_compose="${COMPOSE_FILES_ARGS[1]}"

	compose_cmd() {
		docker compose --project-directory "$project_dir" --env-file "$project_dir/.env" -p "$project_name" "${COMPOSE_FILES_ARGS[@]}" "$@"
	}

	local current_version="unknown"
	if [ -n "$container" ]; then
		current_version="$(docker exec "$container" panel -version 2>/dev/null || true)"
		[ -n "$current_version" ] || current_version="unknown"
	fi
	if [ "$current_version" = "unknown" ]; then
		current_version="$(sed -nE 's|^[[:space:]]+image:[[:space:]]+ghcr\.io/mixeme/selfpost:([0-9]+\.[0-9]+\.[0-9]+).*|\1|p' "$base_compose" | head -n 1)"
		current_version="${current_version:-unknown}"
	fi

	if valid_version "$current_version"; then
		if version_lt "$current_version" "$MIN_AUTOMATIC_VERSION"; then
			die "running version $current_version predates $MIN_AUTOMATIC_VERSION: apply the manual compose mount change 'To $MIN_AUTOMATIC_VERSION' in docs/guide.md first"
		fi
		if version_lt "$target" "$current_version" && [ "$allow_downgrade" = "0" ]; then
			die "target $target is older than the running $current_version. After a schema migration an older binary refuses the database (internal/store/store.go); restore the pre-update backup or pass --allow-downgrade if you know the schema is unchanged"
		fi
	fi

	# Local SELFPOST_SOURCE checkout must sit at the target tag before building.
	local selfpost_source
	selfpost_source="${SELFPOST_SOURCE:-$(env_file_value SELFPOST_SOURCE "$project_dir/.env")}"
	local local_source_dir=""
	if [ -n "$selfpost_source" ] && [[ "$selfpost_source" != http://* ]] && [[ "$selfpost_source" != https://* ]] && [[ "$selfpost_source" != git@* ]]; then
		if [[ "$selfpost_source" = /* ]]; then
			local_source_dir="$selfpost_source"
		else
			local_source_dir="$project_dir/$selfpost_source"
		fi
		[ -d "$local_source_dir/.git" ] || die "SELFPOST_SOURCE=$selfpost_source is a local path but $local_source_dir is not a git clone"
		command -v git >/dev/null 2>&1 || die "SELFPOST_SOURCE is a local clone ($local_source_dir) and git is not installed on the host"
	fi

	[ -n "$backup_root" ] || backup_root="$(dirname "$project_dir")/selfpost-update-backups"
	local stamp backup_dir
	stamp="$(date +%Y%m%d-%H%M%S)"
	backup_dir="$backup_root/${stamp}-to-$target"

	log "plan: ${current_version} -> ${target}"
	log "project dir: $project_dir (compose project: $project_name)"
	log "compose files:${ACTIVE_CONFIG_FILES}"
	if [ -n "$local_source_dir" ]; then
		log "local SELFPOST_SOURCE clone: $local_source_dir (will checkout v$target)"
	fi
	if [ "$dry_run" = "1" ]; then
		log "dry-run: checks passed; nothing changed"
		return 0
	fi

	local workdir
	workdir="$(mktemp -d "${TMPDIR:-/tmp}/selfpost-update-src.XXXXXX")"
	WORKDIR_TO_CLEAN="$workdir"
	trap on_worker_exit EXIT
	trap 'exit 1' HUP INT TERM

	# Download and unpack the target tag's deploy tree before changing anything.
	log "downloading deploy files from tag v$target..."
	mkdir -p "$workdir/src"
	curl -fsSL --retry 3 --connect-timeout 20 "$TARBALL_BASE/v$target" -o "$workdir/source.tar.gz" \
		|| die "cannot download source tarball for tag v$target (does the tag exist on GitHub?)"
	tar xzf "$workdir/source.tar.gz" -C "$workdir/src" --strip-components=1 \
		|| die "source tarball for v$target did not unpack"
	local upstream_compose="$workdir/src/deploy/docker-compose.yml"
	[ -f "$upstream_compose" ] || die "tag v$target has no deploy/docker-compose.yml"
	grep -qF "image: ghcr.io/mixeme/selfpost:$target" "$upstream_compose" \
		|| die "tag v$target's compose file does not pin $target — tag and compose version disagree"

	# 1. Backup first, always.
	take_pre_update_backup "$container" "$project_dir" "$backup_dir"
	RB_PROJECT_DIR="$project_dir"
	RB_BACKUP_DIR="$backup_dir"
	RB_OLD_VERSION="$current_version"
	RB_PROJECT_NAME="$project_name"

	# 2. Local build clone at target tag (when SELFPOST_SOURCE is a local path).
	if [ -n "$local_source_dir" ]; then
		log "checking out v$target in $local_source_dir..."
		git -C "$local_source_dir" fetch --tags https://github.com/mixeme/selfpost.git "refs/tags/v$target:refs/tags/v$target" \
			|| die "could not fetch tag v$target into $local_source_dir"
		git -C "$local_source_dir" checkout --detach "v$target" \
			|| die "could not checkout v$target in $local_source_dir (commit or stash local edits there first)"
	fi

	# 3. Patch compose pins in place + additive release migrations.
	patch_compose_pins "$base_compose" "$target"
	apply_compose_extra_migrations "$base_compose" "$upstream_compose"

	# 4. Validate merged compose and confirm the resolved selfpost image tag.
	compose_cmd config --quiet || {
		cp -p "$backup_dir/files/$(basename "$base_compose")" "$base_compose" 2>/dev/null || true
		die "docker compose config failed after patching; restored the previous base compose file"
	}
	local resolved_image
	resolved_image="$(compose_cmd config 2>/dev/null | grep 'image: ghcr.io/mixeme/selfpost:' | head -n 1 | awk '{print $2}' || true)"
	[ "$resolved_image" = "ghcr.io/mixeme/selfpost:$target" ] \
		|| die "merged compose resolves selfpost image to '$resolved_image', expected ghcr.io/mixeme/selfpost:$target"

	# 5. Sync deploy subdirectories from the target tag (never from main).
	if [[ "$ACTIVE_CONFIG_FILES" == *"/antispam/"* ]] || [ -d "$project_dir/antispam" ]; then
		log "updating antispam/ from v$target..."
		sync_deploy_subdir "$workdir/src" "antispam" "$project_dir/antispam"
	fi
	local sub
	for sub in nginx caddy traefik; do
		if [[ "$ACTIVE_CONFIG_FILES" == *"/$sub/"* ]]; then
			log "updating $sub/ from v$target..."
			sync_deploy_subdir "$workdir/src" "$sub" "$project_dir/$sub"
		fi
	done

	# 6. Pull, then cleanly replace sidecar and bring the stack up.
	log "pulling images..."
	compose_cmd pull || {
		warn "docker compose pull failed; retrying once"
		sleep 2
		compose_cmd pull || warn "pull failed twice; up -d will build from the pinned context if the image is absent"
	}

	local services
	services="$(compose_cmd config --services 2>/dev/null || true)"
	if [[ $'\n'"$services"$'\n' == *$'\n'antispam$'\n'* ]]; then
		# On 2026-12-25 (selfpost2) an old antispam container failed to emit an
		# exit event during `up -d` and stalled the rollout until removed with
		# `docker rm -f`. The sidecar is stateless (maps and filter.key live in
		# ./data/antispam on the host), so removing it before `up -d` avoids a
		# stuck recreate.
		local sidecar_ids
		sidecar_ids="$(docker ps -aq --filter "label=com.docker.compose.project=$project_name" --filter "label=com.docker.compose.service=antispam" 2>/dev/null || true)"
		if [ -n "$sidecar_ids" ]; then
			log "removing the old antispam sidecar container(s) so it cannot stall recreation..."
			local sidecar_arr=()
			mapfile -t sidecar_arr <<< "$sidecar_ids"
			docker rm -f "${sidecar_arr[@]}" >/dev/null || true
		fi
	fi

	log "starting version $target..."
	compose_cmd up -d || die "docker compose up -d failed; see rollback instructions below"

	# 7. Wait for health and verify versions.
	log "waiting for the container healthcheck and /healthz..."
	local cid="" health="" i max_wait="${SELFPOST_UPDATE_WAIT_SECONDS:-240}"
	for ((i = 0; i < max_wait; i += 3)); do
		cid="$(docker ps -q --filter "label=com.docker.compose.project=$project_name" --filter "label=com.docker.compose.service=selfpost" 2>/dev/null | head -n 1 || true)"
		if [ -n "$cid" ]; then
			health="$(docker inspect --format '{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}' "$cid" 2>/dev/null || echo unknown)"
			if [ "$health" = "healthy" ] || { [ "$health" = "running" ] && docker exec "$cid" curl -fsS http://127.0.0.1:8080/healthz >/dev/null 2>&1; }; then
				break
			fi
		fi
		sleep 3
	done
	[ -n "$cid" ] || die "selfpost container is not running after up -d"
	if [ "$health" != "healthy" ] && ! docker exec "$cid" curl -fsS http://127.0.0.1:8080/healthz >/dev/null 2>&1; then
		die "container did not become healthy within ${max_wait}s (state: $health). Recent logs: docker logs --tail 50 $cid"
	fi

	local panel_ver backup_ver
	panel_ver="$(docker exec "$cid" panel -version 2>/dev/null || true)"
	backup_ver="$(docker exec "$cid" selfpost-backup -version 2>/dev/null || true)"
	[ "$panel_ver" = "$target" ] || die "running panel reports version '$panel_ver', expected '$target'"
	[ "$backup_ver" = "$target" ] || die "selfpost-backup reports version '$backup_ver', expected '$target'"

	local schema_ver="unknown"
	if command -v sqlite3 >/dev/null 2>&1 && [ -f "$project_dir/data/selfpost.db" ]; then
		schema_ver="$(sqlite3 -readonly "$project_dir/data/selfpost.db" 'PRAGMA user_version;' 2>/dev/null || echo unknown)"
	fi

	# 8. Refresh the permanent launcher so `./update.sh` stays current.
	install_launcher "$workdir/src" "$project_dir"

	RB_DONE=1
	log "done: SelfPost $target is running and healthy (schema user_version: $schema_ver)."
	print_rollback "$project_dir" "$backup_dir" "$current_version" "$project_name"
	return 0
}

if [ "${SELFPOST_UPDATE_SOURCE_ONLY:-0}" != "1" ]; then
	main "$@"
fi

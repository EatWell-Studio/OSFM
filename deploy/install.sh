#!/usr/bin/env bash
#
# Installs, upgrades and checks an OSFM instance run with Docker Compose on one Linux server (Ubuntu or Debian), as
# docs/self-hosting.md describes ("Install with the script"). It runs OSFM only: the reverse proxy (nginx, possibly
# managed by a control panel), its certificate and DNS stay yours. The script never writes nginx configuration; it
# prints the lines to paste into the site's configuration instead.
#
#   install.sh install [--url https://food.example.org] [options]   set up or re-check an instance (idempotent)
#   install.sh upgrade <version> [options]                           back up, pin the new version, restart, check
#   install.sh status [options]                                      container, version, health, size, backups
#   install.sh --help
#
# Everything lives in one directory (default /opt/osfm): compose.yml and osfm.env, written from
# deploy/compose.example.yml, and data/, mounted at /data in the container (pb_data/, secrets/, tiles/) and owned by
# the image's user 65532. Existing files are never overwritten without --force, and data/ is never changed.
#
# Written for bash, which every Debian and Ubuntu system has, with `set -euo pipefail` (as deploy/tiles.sh): pipefail
# and arrays keep the checks and the Docker invocations simple and correctly quoted. It uses nothing newer than bash 3.2.
#
# Exit status: 0 on success, 2 on invalid arguments, 1 on any other failure; for status, 1 also when the instance is
# not running or not healthy.

set -euo pipefail

# The version installed by default: the release this script is attached to (the release workflow sets this line), or,
# in a checkout of the repository, a published release. Never "latest": upgrades happen when you choose.
default_version="0.1.0-rc.2"
default_image="ghcr.io/eatwell-studio/osfm"
default_dir="/opt/osfm"
default_port=8090
default_admin_port=8091
default_timeout=120
container_uid=65532 # the image's non-root user (deploy/Dockerfile)
docker_install_url="https://docs.docker.com/engine/install/"
guide_url="https://github.com/EatWell-Studio/OSFM/blob/main/docs/self-hosting.md"

prog="${0##*/}"
script_dir="$(cd "$(dirname "$0")" && pwd)"

usage() {
	cat <<EOF
usage: $prog install [--url URL] [options]
       $prog upgrade <version> [options]
       $prog status [options]

Runs an OSFM instance with Docker Compose behind a reverse proxy on the same server ($guide_url,
"Install with the script"). Run it as root (sudo). It does not install Docker and never writes nginx configuration.

Commands:
  install            Create the instance directory, write compose.yml and osfm.env, start OSFM, wait until it is
                     healthy, print the setup code, the nginx lines for the site and the next steps. Running it again
                     changes nothing that exists: it keeps edited files (unless --force) and never touches data/.
  upgrade <version>  Back up the instance (osfm backup, into data/pb_data/backups), pin the image to <version>,
                     restart and wait until it is healthy. <version> is X.Y.Z or X.Y.Z-rc.N, never "latest".
  status             Show the configuration, the container's state, the running version, health, the size of data/
                     and the newest backups.

Options for every command:
  --dir DIR          The instance directory (default $default_dir): compose.yml, osfm.env and data/
  --dry-run          Print what would be done, change nothing (also works without root and Docker, for a preview)
  -y, --yes          Do not ask for confirmation
  -h, --help         Show this help

Options for install (each defaults to the value in existing files, then to the default shown):
  --url URL          The URL members open, such as https://food.example.org (asked for when missing). A host name,
                     not an IP address; it cannot change later without breaking members' passkeys.
  --version VERSION  The image version to pin (default $default_version, the release this script comes with)
  --port PORT        Host port for OSFM, published on 127.0.0.1 only (default $default_port)
  --admin-ui         Turn on PocketBase's admin UI on 127.0.0.1:ADMIN_PORT, for an SSH tunnel (off by default; turn it
                     on only while you need it)
  --no-admin-ui      Turn it off again (with --force when the files exist)
  --admin-port PORT  Host port for the admin UI (default $default_admin_port)
  --basemap SLUG=BBOX
                     Extract a city's basemap into data/tiles/SLUG.pmtiles with tiles.sh next to this script (needs
                     curl and the pmtiles CLI), or print the commands to do it elsewhere. SLUG is the city's slug
                     (lowercase letters, digits, '-'), BBOX is minLon,minLat,maxLon,maxLat. Repeat for more cities.
                     Existing files are kept.
  --image REPO       Image repository (default $default_image)
  --no-pull          Use an image already on this server (built yourself), never pull
  --allow-http       Accept an http:// URL for localhost or 127.0.0.1 (local tests only)
  --force            Rewrite compose.yml and osfm.env when they differ from the options; the old files are kept as
                     *.bak-<time>. data/ is never changed.
  --timeout SECONDS  How long to wait for OSFM to answer (default $default_timeout)

Options for upgrade: --no-pull, --timeout SECONDS (as above).

Examples:
  sudo bash $prog install --url https://food.example.org
  sudo bash $prog install --basemap example-city=6.68,0.30,6.76,0.36
  sudo bash $prog upgrade 1.2.3
  sudo bash $prog status
EOF
}

# ---------------------------------------------------------------------------------------------------------------------
# Output and helpers
# ---------------------------------------------------------------------------------------------------------------------

warnings=0
info() { printf 'osfm-install: %s\n' "$*"; }
warn() {
	printf 'osfm-install: warning: %s\n' "$*" >&2
	warnings=$((warnings + 1))
}
die() {
	printf 'osfm-install: %s\n' "$*" >&2
	exit 1
}
usage_error() {
	printf 'osfm-install: %s\n' "$*" >&2
	printf "Run '%s --help' for usage.\n" "$prog" >&2
	exit 2
}
heading() { printf '\n== %s\n' "$*"; }

# A failed precondition: fatal, except in a dry run, which only reports it.
precondition() {
	if [ "$dry_run" -eq 1 ]; then
		warn "$* (dry run: continuing)"
	else
		die "$*"
	fi
}

# show_cmd prints a command as it would be typed, quoted.
show_cmd() {
	local out="" arg
	for arg in "$@"; do
		out="$out $(printf '%q' "$arg")"
	done
	printf '+%s\n' "$out"
}

# run executes a command that changes something, or only prints it in a dry run.
run() {
	if [ "$dry_run" -eq 1 ]; then
		show_cmd "$@"
	else
		"$@"
	fi
}

# dc runs docker compose for the instance's compose.yml; run_dc does so through run.
dc() {
	docker compose --project-directory "$dir" -f "$dir/compose.yml" "$@"
}
run_dc() {
	run docker compose --project-directory "$dir" -f "$dir/compose.yml" "$@"
}

confirm() {
	if [ "$assume_yes" -eq 1 ] || [ "$dry_run" -eq 1 ] || [ ! -t 0 ]; then
		return 0
	fi
	local answer=""
	read -r -p "$1 [y/N] " answer || true
	case "$answer" in
	y | Y | yes | YES) ;;
	*) die "stopped; nothing was changed" ;;
	esac
}

tmp_dir=""
cleanup() {
	if [ -n "$tmp_dir" ]; then
		rm -rf "$tmp_dir"
	fi
}
trap cleanup EXIT

# owner_uid prints the numeric owner of a file (GNU and BSD alike).
owner_uid() {
	# shellcheck disable=SC2012 # ls -n is the portable way to get the numeric owner
	ls -nd "$1" | awk '{ print $3 }'
}

# ---------------------------------------------------------------------------------------------------------------------
# Validation
# ---------------------------------------------------------------------------------------------------------------------

# normalize_version prints VERSION without a leading "v", or fails for anything but X.Y.Z[-rc.N].
normalize_version() {
	local v="${1#v}" re='^[0-9]+\.[0-9]+\.[0-9]+(-rc\.[0-9]+)?$'
	case "$v" in
	latest) usage_error "'latest' is never pinned: give a version such as 1.2.3 (the newest is on the releases page)" ;;
	esac
	[[ $v =~ $re ]] || usage_error "invalid version '$1': expected X.Y.Z or X.Y.Z-rc.N, such as $default_version"
	printf '%s' "$v"
}

valid_port() {
	local re='^[0-9]{1,5}$'
	[[ $1 =~ $re ]] && [ "$1" -ge 1 ] && [ "$1" -le 65535 ]
}

# normalize_url prints the public URL in the form OSFM_PUBLIC_URL takes, or fails.
normalize_url() {
	local url host port scheme
	local re='^(https?)://([a-z0-9.-]+)(:([0-9]{1,5}))?/?$'
	local label='[a-z0-9]([a-z0-9-]*[a-z0-9])?'
	url="$(printf '%s' "$1" | tr '[:upper:]' '[:lower:]')"
	[[ $url =~ $re ]] || usage_error "invalid URL '$1': expected https://host.name or https://host.name:port, without a path"
	scheme="${BASH_REMATCH[1]}" host="${BASH_REMATCH[2]}" port="${BASH_REMATCH[4]}"
	local host_re="^$label(\\.$label)*\$"
	[[ $host =~ $host_re ]] || usage_error "invalid host name '$host' in '$1'"
	if [ -n "$port" ] && ! valid_port "$port"; then
		usage_error "invalid port '$port' in '$1'"
	fi
	local ip_re='^[0-9.]+$'
	if [ "$scheme" = http ]; then
		[ "$allow_http" -eq 1 ] ||
			usage_error "the URL must be https:// (browsers keep the session cookie only over HTTPS); --allow-http accepts http:// for localhost tests"
		case "$host" in
		localhost | *.localhost | 127.*) ;;
		*) usage_error "http:// works only for localhost or 127.0.0.1 (OSFM refuses it for other hosts)" ;;
		esac
	elif [[ $host =~ $ip_re ]]; then
		usage_error "use a host name, not an IP address ('$host'): passkeys are bound to the name"
	fi
	if { [ "$scheme" = https ] && [ "$port" = 443 ]; } || { [ "$scheme" = http ] && [ "$port" = 80 ]; }; then
		port=""
	fi
	printf '%s://%s%s' "$scheme" "$host" "${port:+:$port}"
}

valid_basemap() {
	local n='-?[0-9]{1,3}(\.[0-9]+)?'
	local re="^[a-z0-9-]{1,64}=$n,$n,$n,$n\$"
	[[ $1 =~ $re ]]
}

valid_image_repo() {
	local re='^[a-z0-9]+([._/:-][a-z0-9]+)*$'
	[[ $1 =~ $re ]] || return 1
	# A tag or digest belongs to --version, not here: no ':' after the last '/' (a registry may have a port).
	case "${1##*/}" in *:*) return 1 ;; esac
}

# ---------------------------------------------------------------------------------------------------------------------
# Preconditions
# ---------------------------------------------------------------------------------------------------------------------

check_root() {
	if [ "$(id -u)" -ne 0 ]; then
		precondition "run this as root, for example: sudo bash $0 $subcommand ..."
	fi
}

check_os() {
	if [ "$(uname -s)" != Linux ]; then
		precondition "this script runs on Linux (Ubuntu or Debian), not $(uname -s)"
		return 0
	fi
	if [ -r /etc/os-release ]; then
		local ids name
		# shellcheck source=/dev/null
		ids="$(. /etc/os-release && printf '%s %s' "${ID:-}" "${ID_LIKE:-}")"
		# shellcheck source=/dev/null
		name="$(. /etc/os-release && printf '%s' "${PRETTY_NAME:-unknown}")"
		case " $ids " in
		*" debian "* | *" ubuntu "*) ;;
		*) warn "only Ubuntu and Debian are tested; this is $name" ;;
		esac
	fi
}

docker_missing() {
	precondition "$1. Install Docker Engine with the Compose plugin from Docker's own packages, following $docker_install_url (for example .../engine/install/ubuntu/), then run this again. This script does not install Docker; a control panel's Docker app is not needed."
}

check_docker() {
	if ! command -v docker >/dev/null 2>&1; then
		docker_missing "Docker is not installed"
		return 0
	fi
	if ! docker info >/dev/null 2>&1; then
		precondition "the Docker daemon is not running or not reachable ('docker info' failed); start it with: systemctl start docker"
		return 0
	fi
	if ! docker compose version >/dev/null 2>&1; then
		docker_missing "the Docker Compose plugin ('docker compose') is not installed"
	fi
}

check_curl() {
	command -v curl >/dev/null 2>&1 || precondition "curl is needed for the health check: apt-get install curl"
}

# ---------------------------------------------------------------------------------------------------------------------
# The instance's files
# ---------------------------------------------------------------------------------------------------------------------

# read_existing sets existing_* from compose.yml and osfm.env in $dir, where present (empty otherwise).
read_existing() {
	existing_image="" existing_port="" existing_admin_port="" existing_url="" existing_admin_ui=""
	local compose="$dir/compose.yml" env="$dir/osfm.env"
	if [ -f "$compose" ]; then
		existing_image="$(sed -n 's/^[[:space:]]*image:[[:space:]]*["'\'']\{0,1\}\([^"'\'' ]*\).*$/\1/p' "$compose" | head -n 1)"
		existing_port="$(sed -n 's/^[[:space:]]*- "127\.0\.0\.1:\([0-9]*\):8090"[[:space:]]*$/\1/p' "$compose" | head -n 1)"
		existing_admin_port="$(sed -n 's/^[[:space:]#]*- "127\.0\.0\.1:\([0-9]*\):8091"[[:space:]]*$/\1/p' "$compose" | head -n 1)"
	fi
	if [ -f "$env" ]; then
		existing_url="$(sed -n 's/^OSFM_PUBLIC_URL=//p' "$env" | tail -n 1)"
		if grep -qx 'OSFM_ADMIN_UI=true' "$env"; then
			existing_admin_ui=1
		else
			existing_admin_ui=0
		fi
	fi
}

# split_image sets image_repo and image_tag from an image reference repo:tag.
split_image() {
	local ref="$1"
	case "$ref" in *@*) die "compose.yml pins the image by digest ($ref); change it by hand" ;; esac
	case "${ref##*/}" in
	*:*)
		image_repo="${ref%:*}"
		image_tag="${ref##*:}"
		;;
	*)
		image_repo="$ref"
		image_tag=""
		;;
	esac
}

write_compose() { # <image ref> <port> <admin ui 0|1> <admin port>
	local admin_prefix="# "
	[ "$3" -eq 1 ] && admin_prefix=""
	cat <<EOF
# OSFM, run with Docker Compose behind a reverse proxy on the same host. Written by install.sh from
# deploy/compose.example.yml (docs/self-hosting.md). install.sh keeps your edits: it rewrites this file only with
# --force; "install.sh upgrade <version>" changes the image tag.

name: osfm

services:
  osfm:
    # A pinned version; upgrade deliberately with "install.sh upgrade <version>" (it backs up first).
    image: $1
    container_name: osfm
    restart: unless-stopped
    # OSFM_PUBLIC_URL, OSFM_TRUSTED_PROXY_HEADERS and the admin UI switch.
    env_file: osfm.env
    ports:
      # Published on the host's loopback interface only: the reverse proxy reaches it, nobody else does.
      - "127.0.0.1:$2:8090"
      # The admin listener (OSFM_ADMIN_UI in osfm.env), reached through an SSH tunnel; never forwarded by the proxy.
      ${admin_prefix}- "127.0.0.1:$4:8091"
    volumes:
      # pb_data/ (database), tiles/ (basemaps) and secrets/ (instance keys), owned by the image's user 65532: back up
      # pb_data/ and secrets/ together.
      - ./data:/data
    logging:
      driver: json-file
      options:
        max-size: 10m
        max-file: "3"
EOF
}

write_env() { # <public url> <admin ui 0|1>
	local admin_prefix="# "
	[ "$2" -eq 1 ] && admin_prefix=""
	cat <<EOF
# Environment of the OSFM container (docs/self-hosting.md, "Run OSFM"). Written by install.sh, which keeps your edits:
# it rewrites this file only with --force. After a change: docker compose up -d (in this directory).

# The URL members open, exactly. Passkeys, the __Host- session cookie and HSTS depend on it: changing the host name
# later makes every passkey unusable.
OSFM_PUBLIC_URL=$1
# The proxy puts the client's address in X-Forwarded-For; OSFM takes the rightmost address for the sign-in rate limits.
# Safe only because the port is published on 127.0.0.1 alone.
OSFM_TRUSTED_PROXY_HEADERS=X-Forwarded-For
# PocketBase's admin UI, only while you need it (docs/self-hosting.md, "Admin UI"); its port is in compose.yml.
${admin_prefix}OSFM_ADMIN_UI=true
${admin_prefix}OSFM_ADMIN_LISTEN=0.0.0.0:8091
EOF
}

# put_config <target> <mode> <generated file>: writes a generated file where none exists, keeps an identical one,
# and keeps a different one unless --force (then the old one is saved next to it).
put_config() {
	local target="$1" mode="$2" new="$3"
	if [ ! -e "$target" ]; then
		info "write $target"
		if [ "$dry_run" -eq 1 ]; then
			sed 's/^/    | /' "$new"
		fi
		run install -m "$mode" "$new" "$target"
	elif cmp -s "$new" "$target"; then
		info "$target is up to date"
	elif [ "$force" -eq 1 ]; then
		local saved
		saved="$target.bak-$(date -u +%Y%m%dT%H%M%SZ)"
		info "rewrite $target (the old file is kept as $saved):"
		diff -u "$target" "$new" | sed 's/^/    /' || true
		run cp -p "$target" "$saved"
		run install -m "$mode" "$new" "$target"
	else
		warn "$target differs from what these options would write; keeping it (rewrite it with --force):"
		diff -u "$target" "$new" | sed 's/^/    /' >&2 || true
	fi
}

# prepare_dirs creates the instance directory and data/ (owned by the container's user) where missing. Existing
# directories are left as they are.
prepare_dirs() {
	if [ ! -d "$dir" ]; then
		run mkdir -p "$dir"
		run chmod 0755 "$dir"
	fi
	if [ ! -d "$dir/data" ]; then
		run mkdir "$dir/data"
		run chown "$container_uid:$container_uid" "$dir/data"
		run chmod 0750 "$dir/data"
	else
		local uid
		uid="$(owner_uid "$dir/data")"
		if [ "$uid" != "$container_uid" ]; then
			warn "$dir/data belongs to user $uid, not $container_uid (the container's user): OSFM may be unable to write to it. Left unchanged."
		fi
	fi
	# tiles/ up front, so that basemaps can be put there before the first start.
	if [ ! -d "$dir/data/tiles" ]; then
		run mkdir "$dir/data/tiles"
		run chown "$container_uid:$container_uid" "$dir/data/tiles"
		run chmod 0755 "$dir/data/tiles"
	fi
}

# ---------------------------------------------------------------------------------------------------------------------
# The running instance
# ---------------------------------------------------------------------------------------------------------------------

# container_state prints the state of the instance's container (running, exited, …), or "missing".
container_state() {
	local cid=""
	if [ -f "$dir/compose.yml" ]; then
		cid="$(dc ps -a -q osfm 2>/dev/null | head -n 1)" || cid=""
	fi
	if [ -z "$cid" ]; then
		printf 'missing'
		return 0
	fi
	docker inspect -f '{{.State.Status}}' "$cid" 2>/dev/null || printf 'missing'
}

health_url() { printf 'http://127.0.0.1:%s/api/health' "$1"; }

healthy() { curl -fsS -o /dev/null --max-time 5 "$(health_url "$1")" 2>/dev/null; }

fail_with_logs() {
	printf 'osfm-install: %s; the last lines of its output:\n' "$1" >&2
	dc logs --no-color --tail 40 osfm >&2 || true
	exit 1
}

# wait_healthy <port>: waits until OSFM answers its health check, or fails with its log.
wait_healthy() {
	info "waiting for $(health_url "$1") (up to ${timeout}s)"
	if [ "$dry_run" -eq 1 ]; then
		return 0
	fi
	local start=$SECONDS state
	while ! healthy "$1"; do
		state="$(container_state)"
		case "$state" in
		exited | dead) fail_with_logs "the container stopped ($state)" ;;
		esac
		if [ $((SECONDS - start)) -ge "$timeout" ]; then
			fail_with_logs "OSFM did not answer within ${timeout}s (container: $state)"
		fi
		sleep 2
	done
	info "OSFM answers on $(health_url "$1")"
}

# software_version prints the version the running instance reports in /.well-known/osfm.json, or "unknown".
software_version() {
	local json
	json="$(curl -fsS --max-time 5 "http://127.0.0.1:$1/.well-known/osfm.json" 2>/dev/null)" || json=""
	local v
	v="$(printf '%s' "$json" | sed -n 's/.*"softwareVersion":"\([^"]*\)".*/\1/p')"
	printf '%s' "${v:-unknown}"
}

# pull_image <ref>: pulls an image, or with --no-pull checks that it is present.
pull_image() {
	if [ "$no_pull" -eq 1 ]; then
		if [ "$dry_run" -eq 0 ] && ! docker image inspect "$1" >/dev/null 2>&1; then
			die "the image $1 is not on this server (--no-pull): build or load it first"
		fi
		info "using the local image $1"
	else
		run docker pull "$1"
	fi
}

# ---------------------------------------------------------------------------------------------------------------------
# install
# ---------------------------------------------------------------------------------------------------------------------

nginx_snippet() { # <port> <public url>
	cat <<EOF
# OSFM behind nginx: paste these lines into the HTTPS "server { ... }" block of the site for $2,
# replacing its location blocks (keep the panel's listen, server_name, ssl_* and certificate-validation lines).
# From deploy/nginx.conf.example; see docs/self-hosting.md, "nginx and control panels". Generated by install.sh;
# nginx does not read this file.

# OSFM does not compress its responses; basemap tiles arrive compressed already and are left alone.
gzip on;
gzip_proxied any;
gzip_vary on;
gzip_types text/css text/javascript application/javascript application/json application/manifest+json image/svg+xml;

# Only the small JSON bodies of the API are sent to OSFM.
client_max_body_size 1m;

# Everything goes to OSFM: no other location blocks for *.js, *.css or images, and no caching or added headers.
location / {
    proxy_pass http://127.0.0.1:$1;
    proxy_http_version 1.1;
    proxy_set_header Host \$host;
    proxy_set_header X-Forwarded-For \$remote_addr;
    proxy_set_header X-Forwarded-Proto \$scheme;
}
EOF
}

# extract_basemaps runs tiles.sh for each --basemap where possible, or prints the commands.
extract_basemaps() {
	[ "${#basemaps[@]}" -gt 0 ] || return 0
	heading "Basemaps"
	local tiles_sh="$script_dir/tiles.sh" reason="" spec slug bbox target
	if [ ! -f "$tiles_sh" ]; then
		reason="tiles.sh is not next to this script (download it from the same release)"
	elif ! command -v pmtiles >/dev/null 2>&1; then
		reason="the pmtiles CLI is not installed (https://github.com/protomaps/go-pmtiles/releases)"
	fi
	for spec in "${basemaps[@]}"; do
		slug="${spec%%=*}" bbox="${spec#*=}"
		target="$dir/data/tiles/$slug.pmtiles"
		if [ -e "$target" ]; then
			info "$target exists; kept"
			continue
		fi
		if [ -n "$reason" ]; then
			continue
		fi
		info "extracting $slug ($bbox) with $tiles_sh"
		if run bash "$tiles_sh" "$slug" "$bbox" "$dir/data/tiles"; then
			run chown "$container_uid:$container_uid" "$target"
			run chmod 0644 "$target"
		else
			warn "extracting the basemap of $slug failed; the instance runs without it"
		fi
	done
	if [ -n "$reason" ]; then
		info "not extracting here: $reason. On any machine with curl and pmtiles, from a checkout of the repository:"
		for spec in "${basemaps[@]}"; do
			slug="${spec%%=*}" bbox="${spec#*=}"
			[ -e "$dir/data/tiles/$slug.pmtiles" ] && continue
			printf '    deploy/tiles.sh %s %s ./tiles\n' "$slug" "$bbox"
		done
		info "then copy each file to this server and put it in place (no restart needed):"
		for spec in "${basemaps[@]}"; do
			slug="${spec%%=*}"
			[ -e "$dir/data/tiles/$slug.pmtiles" ] && continue
			printf '    sudo install -o %s -g %s -m 0644 %s.pmtiles %s/data/tiles/\n' "$container_uid" "$container_uid" "$slug" "$dir"
		done
	fi
}

cmd_install() {
	read_existing

	# The effective options: given ones first, then the existing files, then the defaults.
	local url="$opt_url"
	if [ -z "$url" ]; then
		url="$existing_url"
	fi
	if [ -z "$url" ]; then
		if [ -t 0 ] && [ "$assume_yes" -eq 0 ]; then
			read -r -p "The URL members will open (https://food.example.org): " url || true
		fi
		[ -n "$url" ] || usage_error "--url is required for a new instance, such as --url https://food.example.org"
	fi
	url="$(normalize_url "$url")"

	split_image "${existing_image:-$default_image:$default_version}"
	local repo="${opt_image:-$image_repo}" version="${opt_version:-${image_tag:-$default_version}}"
	local image_ref="$repo:$version"
	local port="${opt_port:-${existing_port:-$default_port}}"
	local admin_port="${opt_admin_port:-${existing_admin_port:-$default_admin_port}}"
	local admin_ui="${opt_admin_ui:-${existing_admin_ui:-0}}"
	[ "$port" != "$admin_port" ] || usage_error "--port and --admin-port must differ"

	heading "OSFM install in $dir"
	cat <<EOF
  public URL     $url
  image          $image_ref
  OSFM           127.0.0.1:$port (reverse proxy only)
  admin UI       $([ "$admin_ui" -eq 1 ] && printf 'on, 127.0.0.1:%s (SSH tunnel)' "$admin_port" || printf 'off')
  files          $dir/compose.yml, $dir/osfm.env
  data           $dir/data (owned by user $container_uid)
EOF
	if [ -n "$existing_url" ] && [ "$existing_url" != "$url" ]; then
		warn "the existing osfm.env has OSFM_PUBLIC_URL=$existing_url: changing the host name makes every passkey unusable (docs/self-hosting.md, \"Passkeys fail\")"
	fi
	if [ -n "$existing_image" ] && [ "$existing_image" != "$image_ref" ]; then
		warn "compose.yml pins $existing_image; to change the version, use: $prog upgrade <version>"
	fi

	heading "Checks"
	check_root
	check_os
	check_docker
	check_curl
	local state="missing"
	if [ "$dry_run" -eq 0 ] && [ -f "$dir/compose.yml" ]; then
		state="$(container_state)"
	fi
	if [ "$state" != running ] && command -v ss >/dev/null 2>&1 &&
		[ -n "$(ss -H -l -t -n "sport = :$port" 2>/dev/null)" ]; then
		precondition "port $port is in use on this server; choose another with --port"
	fi
	info "checks done"
	confirm "Set up OSFM in $dir with these settings?"

	heading "Files"
	tmp_dir="$(mktemp -d)"
	write_compose "$image_ref" "$port" "$admin_ui" "$admin_port" >"$tmp_dir/compose.yml"
	write_env "$url" "$admin_ui" >"$tmp_dir/osfm.env"
	prepare_dirs
	put_config "$dir/osfm.env" 0644 "$tmp_dir/osfm.env"
	put_config "$dir/compose.yml" 0644 "$tmp_dir/compose.yml"

	# What is in effect from here on: the files on disk (possibly kept), or in a dry run what would be written.
	if [ -f "$dir/compose.yml" ] && { [ "$dry_run" -eq 0 ] || [ "$force" -eq 0 ]; }; then
		read_existing
		image_ref="${existing_image:-$image_ref}" port="${existing_port:-$port}" url="${existing_url:-$url}"
	fi

	heading "Start"
	if [ "$dry_run" -eq 0 ] && docker image inspect "$image_ref" >/dev/null 2>&1; then
		info "the image $image_ref is on this server already"
	else
		pull_image "$image_ref"
	fi
	run_dc up -d --pull never
	wait_healthy "$port"

	heading "Setup code"
	local code="" maintainer=0 out i
	if [ "$dry_run" -eq 1 ]; then
		show_cmd docker compose -f "$dir/compose.yml" exec -T osfm osfm setup-code
	else
		for i in 1 2 3 4 5 6 7 8 9 10; do
			if out="$(dc exec -T osfm osfm setup-code 2>"$tmp_dir/setup-code.err")"; then
				code="$out"
				break
			fi
			if grep -q 'maintainer already' "$tmp_dir/setup-code.err"; then
				maintainer=1
				break
			fi
			if [ "$i" -lt 10 ]; then
				sleep 1
			fi
		done
		if [ -n "$code" ]; then
			printf '\n    %s\n\n' "$code"
			info "enter it in the setup wizard at $url. It changes at every restart until the first maintainer exists; print it again with: docker compose -f $dir/compose.yml exec osfm osfm setup-code"
		elif [ "$maintainer" -eq 1 ]; then
			info "this instance has a maintainer already: no setup code; members join with invites"
		else
			warn "could not read the setup code: $(cat "$tmp_dir/setup-code.err")"
			warn "it is also in the log: docker compose -f $dir/compose.yml logs osfm | grep setup_code"
		fi
	fi

	extract_basemaps

	heading "nginx"
	local snippet="$dir/nginx-snippet.conf"
	nginx_snippet "$port" "$url" >"$tmp_dir/nginx-snippet.conf"
	run install -m 0644 "$tmp_dir/nginx-snippet.conf" "$snippet"
	info "paste this into the site's configuration (also saved as $snippet):"
	printf '\n'
	sed 's/^/    /' "$tmp_dir/nginx-snippet.conf"

	heading "Next steps"
	local host="${url#*://}"
	host="${host%%:*}"
	cat <<EOF
  1. DNS: point an A (and AAAA) record for $host at this server. With Cloudflare, set it to "DNS only" (grey
     cloud), not proxied (docs/self-hosting.md, "Cloudflare").
  2. Firewall: open only 80, 443 and SSH in the cloud provider's firewall, never $port$([ "$admin_ui" -eq 1 ] && printf ' or %s' "$admin_port").
  3. Site: in your control panel (such as aaPanel), add a site for $host as a plain static site without PHP or a
     database, and request its Let's Encrypt certificate there. Turn on "force HTTPS"; leave the panel's HSTS off
     (OSFM sends its own). Without a panel: start from deploy/nginx.conf.example, or use Caddy.
  4. nginx: paste the lines above into the site's configuration, remove its location blocks for static files
     (such as the ones matching gif|jpg|jpeg|png|js|css), save and let the panel reload nginx.
  5. Check: curl -sS $url/api/health answers 200; sudo bash $0 status --dir $dir
  6. Open $url, enter the setup code, create the first maintainer and add the cities.
  7. Backups: docs/self-hosting.md, "Backups"; copy them off this server.
EOF
	if [ "$warnings" -gt 0 ]; then
		printf '\n'
		info "done, with $warnings warning(s) above"
	else
		printf '\n'
		info "done"
	fi
}

# ---------------------------------------------------------------------------------------------------------------------
# upgrade
# ---------------------------------------------------------------------------------------------------------------------

cmd_upgrade() {
	[ -f "$dir/compose.yml" ] || die "no instance in $dir (no compose.yml); install it first, or give --dir"
	read_existing
	[ -n "$existing_image" ] || die "no image line in $dir/compose.yml"
	split_image "$existing_image"
	local old_ref="$existing_image" new_ref="$image_repo:$opt_version" port="${existing_port:-$default_port}"

	heading "OSFM upgrade in $dir"
	printf '  image          %s -> %s\n' "$old_ref" "$new_ref"
	if [ "$old_ref" = "$new_ref" ]; then
		info "already pinned to $new_ref: it is pulled again (unless --no-pull) and the container recreated"
	fi
	info "read the release notes first: https://github.com/EatWell-Studio/OSFM/releases"

	heading "Checks"
	check_root
	check_docker
	check_curl
	info "checks done"
	confirm "Back up, then upgrade OSFM in $dir to $opt_version?"

	heading "Image"
	pull_image "$new_ref"

	heading "Backup"
	local state="running" err
	if [ "$dry_run" -eq 0 ]; then
		state="$(container_state)"
	fi
	tmp_dir="$(mktemp -d)"
	err="$tmp_dir/backup.err"
	if [ "$state" = running ]; then
		info "backing up the running instance (osfm backup)"
		if [ "$dry_run" -eq 1 ]; then
			show_cmd docker compose -f "$dir/compose.yml" exec -T osfm osfm backup
		elif ! dc exec -T osfm osfm backup 2>"$err"; then
			cat "$err" >&2
			die "the backup failed; nothing was changed"
		fi
	else
		info "backing up the stopped instance (container: $state)"
		if [ "$dry_run" -eq 1 ]; then
			show_cmd docker compose -f "$dir/compose.yml" run --rm -T osfm backup
		elif ! dc run --rm -T osfm backup 2>"$err"; then
			cat "$err" >&2
			die "the backup failed; nothing was changed"
		fi
	fi
	local written=""
	if [ "$dry_run" -eq 0 ]; then
		written="$(sed -n 's/^wrote \/data\/\([^ ]*\) .*/\1/p' "$err" | tail -n 1)"
		if [ -n "$written" ]; then
			info "wrote $dir/data/$written (it contains the master key: keep copies safe)"
		else
			cat "$err"
		fi
	fi

	heading "Upgrade"
	awk -v ref="$new_ref" '
		!done && /^[[:space:]]*image:[[:space:]]*/ { match($0, /^[[:space:]]*/); print substr($0, 1, RLENGTH) "image: " ref; done = 1; next }
		{ print }
	' "$dir/compose.yml" >"$tmp_dir/compose.yml"
	info "pin $new_ref in $dir/compose.yml"
	if [ "$dry_run" -eq 1 ]; then
		diff -u "$dir/compose.yml" "$tmp_dir/compose.yml" | sed 's/^/    /' || true
	fi
	if ! cmp -s "$dir/compose.yml" "$tmp_dir/compose.yml"; then
		run cp "$tmp_dir/compose.yml" "$dir/compose.yml"
	fi
	run_dc up -d --pull never --force-recreate
	if ! (wait_healthy "$port"); then
		cat >&2 <<EOF
osfm-install: the upgrade to $new_ref did not come up. Going back is not automatic (an older version does not undo
the newer one's migrations): put the old tag ($old_ref) back in $dir/compose.yml, restore the backup made above or
the newest pre-migration backup in $dir/data/pb_data/backups (docs/self-hosting.md, "Restore"), then run
"docker compose up -d" in $dir.
EOF
		exit 1
	fi

	heading "Result"
	if [ "$dry_run" -eq 0 ]; then
		local running
		running="$(software_version "$port")"
		info "OSFM $running is running ($new_ref)"
		if [ "$running" != "$opt_version" ]; then
			warn "the instance reports version $running, not $opt_version"
		fi
		# premigrate_<UTC time>.zip: the last in glob order is the newest.
		local f newest=""
		for f in "$dir"/data/pb_data/backups/premigrate_*.zip; do
			[ -e "$f" ] && newest="$f"
		done
		if [ -n "$newest" ]; then
			info "newest pre-migration backup: $newest"
		fi
		info "check the log: docker compose -f $dir/compose.yml logs --tail 30 osfm"
	fi
	info "done"
}

# ---------------------------------------------------------------------------------------------------------------------
# status
# ---------------------------------------------------------------------------------------------------------------------

cmd_status() {
	[ -f "$dir/compose.yml" ] || die "no instance in $dir (no compose.yml); give --dir if it is elsewhere"
	check_root
	check_docker
	check_curl
	read_existing
	local port="${existing_port:-$default_port}" ok=1 state cid="" details="" health size

	state="$(container_state)"
	if [ "$state" != missing ]; then
		cid="$(dc ps -a -q osfm 2>/dev/null | head -n 1)" || cid=""
		details="$(docker inspect -f 'since {{.State.StartedAt}}, restarts {{.RestartCount}}, image {{.Config.Image}}' "$cid" 2>/dev/null)" || details=""
	fi
	[ "$state" = running ] || ok=0
	if healthy "$port"; then
		health="ok ($(health_url "$port"))"
	else
		health="NOT OK ($(health_url "$port") does not answer 200)"
		ok=0
	fi
	size="$(du -sh "$dir/data" 2>/dev/null | cut -f 1)" || size="?"

	heading "OSFM in $dir"
	cat <<EOF
  public URL     ${existing_url:-?}
  pinned image   ${existing_image:-?}
  container      $state${details:+, $details}
  version        $(software_version "$port")
  health         $health
  admin UI       $([ "${existing_admin_ui:-0}" -eq 1 ] && printf 'ON (127.0.0.1:%s): turn it off when done' "${existing_admin_port:-$default_admin_port}" || printf 'off')
  data           ${size:-?} in $dir/data
EOF
	local backups="$dir/data/pb_data/backups" names name count=0
	printf '  backups        newest first, in %s:\n' "$backups"
	# shellcheck disable=SC2012 # names are OSFM's own (osfm_<time>.zip, premigrate_<time>.zip)
	names="$(ls -1t "$backups" 2>/dev/null)" || names=""
	for name in $names; do
		count=$((count + 1))
		[ "$count" -le 5 ] || break
		printf '                 %s  %s\n' "$(du -h "$backups/$name" | cut -f 1)" "$name"
	done
	if [ "$count" -eq 0 ]; then
		printf '                 none: back up with "docker compose -f %s/compose.yml exec osfm osfm backup"\n' "$dir"
	fi
	if [ "$ok" -eq 1 ]; then
		return 0
	fi
	return 1
}

# ---------------------------------------------------------------------------------------------------------------------
# Arguments
# ---------------------------------------------------------------------------------------------------------------------

dry_run=0 assume_yes=0 force=0 no_pull=0 allow_http=0
dir="$default_dir" timeout="$default_timeout"
opt_url="" opt_version="" opt_port="" opt_admin_port="" opt_admin_ui="" opt_image=""
basemaps=()
subcommand=""
positional=()
install_only=""
upgrade_ok=""

need_value() {
	[ "$#" -ge 2 ] || usage_error "$1 needs a value"
	case "$2" in -*) usage_error "$1 needs a value, not '$2'" ;; esac
}

while [ "$#" -gt 0 ]; do
	case "$1" in
	--*=*) set -- "${1%%=*}" "${1#*=}" "${@:2}" ;;
	esac
	case "$1" in
	-h | --help)
		usage
		exit 0
		;;
	--dry-run) dry_run=1 ;;
	-y | --yes) assume_yes=1 ;;
	--dir)
		need_value "$@"
		dir="$2"
		shift
		;;
	--url)
		need_value "$@"
		opt_url="$2" install_only="$install_only $1"
		shift
		;;
	--version)
		need_value "$@"
		opt_version="$(normalize_version "$2")" install_only="$install_only $1"
		shift
		;;
	--port)
		need_value "$@"
		valid_port "$2" || usage_error "invalid port '$2'"
		opt_port="$2" install_only="$install_only $1"
		shift
		;;
	--admin-port)
		need_value "$@"
		valid_port "$2" || usage_error "invalid port '$2'"
		opt_admin_port="$2" install_only="$install_only $1"
		shift
		;;
	--admin-ui) opt_admin_ui=1 install_only="$install_only $1" ;;
	--no-admin-ui) opt_admin_ui=0 install_only="$install_only $1" ;;
	--basemap)
		need_value "$@"
		valid_basemap "$2" || usage_error "invalid --basemap '$2': expected slug=minLon,minLat,maxLon,maxLat, such as example-city=6.68,0.30,6.76,0.36 (slug: 1 to 64 lowercase letters, digits and '-')"
		basemaps+=("$2")
		install_only="$install_only $1"
		shift
		;;
	--image)
		need_value "$@"
		valid_image_repo "$2" || usage_error "invalid --image '$2': a repository such as $default_image, without a tag"
		opt_image="$2" install_only="$install_only $1"
		shift
		;;
	--allow-http) allow_http=1 install_only="$install_only $1" ;;
	--force) force=1 install_only="$install_only $1" ;;
	--no-pull) no_pull=1 upgrade_ok="$upgrade_ok $1" ;;
	--timeout)
		need_value "$@"
		[[ $2 =~ ^[0-9]{1,5}$ ]] && [ "$2" -ge 1 ] || usage_error "invalid --timeout '$2': seconds"
		timeout="$2" upgrade_ok="$upgrade_ok $1"
		shift
		;;
	-*) usage_error "unknown option '$1'" ;;
	*)
		if [ -z "$subcommand" ]; then
			subcommand="$1"
		else
			positional+=("$1")
		fi
		;;
	esac
	shift
done

dir_re='^/[A-Za-z0-9._/-]*$'
[[ $dir =~ $dir_re ]] || usage_error "invalid --dir '$dir': an absolute path of letters, digits, '.', '_', '-' and '/'"
while [ "${dir%/}" != "$dir" ] && [ "$dir" != / ]; do dir="${dir%/}"; done
[ "$dir" != / ] || usage_error "--dir cannot be /"

case "$subcommand" in
install)
	[ "${#positional[@]}" -eq 0 ] || usage_error "unexpected argument '${positional[0]}'"
	cmd_install
	;;
upgrade)
	[ "${#positional[@]}" -eq 1 ] || usage_error "upgrade needs exactly one version, such as: $prog upgrade 1.2.3"
	for o in $install_only; do
		usage_error "$o is an install option; upgrade takes only --no-pull and --timeout"
	done
	opt_version="$(normalize_version "${positional[0]}")"
	cmd_upgrade
	;;
status)
	[ "${#positional[@]}" -eq 0 ] || usage_error "unexpected argument '${positional[0]}'"
	for o in $install_only $upgrade_ok; do
		usage_error "$o is not a status option"
	done
	cmd_status
	;;
"") usage_error "no command: install, upgrade or status" ;;
*) usage_error "unknown command '$subcommand': install, upgrade or status" ;;
esac

#!/usr/bin/env bash
# TinyCloud full installer.
#
# Standalone by design: this file is served on its own (raw GitHub or the
# installer Worker) and piped to bash, so it cannot source sibling files.
# Keep the version/download logic in sync with install/cli.sh.
set -Eeuo pipefail

TC_REPO="${TC_REPO:-FredyRivera-dev/tinycloud}"
# Replaced with the release tag (for example v1.2.3) in the asset published
# by .github/workflows/release.yml. The raw branch copy falls back to main.
TC_DEFAULT_VERSION="${TC_VERSION:-__TINYCLOUD_VERSION__}"
SOURCE_ASSET="tinycloud-source.tar.gz"

INSTALL_DIR="${TC_INSTALL_DIR:-}"
WEB_PORT="${TC_WEB_PORT:-3000}"
API_PORT="${TC_API_PORT:-5950}"
CORS_ORIGIN="${TC_CORS_ORIGIN:-}"
VERSION=""
FLAG_PORT=0
FLAG_API_PORT=0
FLAG_CORS=0
INSTALL_DOCKER=0
DRY_RUN=0
WORK_DIR=""
SUDO=""

usage() {
  cat <<EOF
TinyCloud full installer

Usage:
  curl -fsSL https://installer.tinycloudapp.online/installer/full | bash
  curl -fsSL https://installer.tinycloudapp.online/installer/full | bash -s -- --version 1.2.3

Options:
  --version <main|latest|X.Y.Z>  Release to install (default: $(normalize_version "$TC_DEFAULT_VERSION"))
  --install-dir <path>           Install directory (default: /opt/tinycloud as
                                 root, otherwise ~/.local/share/tinycloud)
  --port <port>                  Loopback web port (default: 3000)
  --api-port <port>              Loopback API port (default: 5950)
  --cors-origin <origins>        Comma-separated CORS origins for the API
  --install-docker               Install Docker with the official convenience
                                 script when Docker is missing (Debian, Ubuntu,
                                 RHEL and Fedora family distributions)
  --dry-run                      Print the plan and exit without changes
  --yes                          Accepted for scripting; this installer never prompts
  -h, --help                     Show this help

Environment equivalents: TC_VERSION, TC_INSTALL_DIR, TC_WEB_PORT,
TC_API_PORT, TC_CORS_ORIGIN, TC_REPO.
EOF
}

info() { printf '[tinycloud] %s\n' "$*"; }
warn() { printf '[tinycloud] warning: %s\n' "$*" >&2; }
die() {
  printf '[tinycloud] error: %s\n' "$*" >&2
  exit 1
}

cleanup() {
  if [ -n "$WORK_DIR" ] && [ -d "$WORK_DIR" ]; then
    rm -rf "$WORK_DIR"
  fi
}
trap cleanup EXIT

normalize_version() {
  local raw="$1"
  case "$raw" in
    __*|"") printf 'main\n'; return ;;
    main|master|latest) printf '%s\n' "$raw"; return ;;
  esac
  case "$raw" in
    v[0-9]*) raw="${raw#v}" ;;
  esac
  if printf '%s' "$raw" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+([-+][0-9A-Za-z.-]+)?$'; then
    printf '%s\n' "$raw"
  else
    die "invalid version '$1' (expected main, latest or X.Y.Z)"
  fi
}

download_url_for() {
  local version="$1"
  case "$version" in
    main|master)
      printf 'https://github.com/%s/archive/refs/heads/%s.tar.gz\n' "$TC_REPO" "$version"
      ;;
    latest)
      printf 'https://github.com/%s/releases/latest/download/%s\n' "$TC_REPO" "$SOURCE_ASSET"
      ;;
    *)
      printf 'https://github.com/%s/releases/download/v%s/%s\n' "$TC_REPO" "$version" "$SOURCE_ASSET"
      ;;
  esac
}

checksums_url_for() {
  local version="$1"
  case "$version" in
    main|master) return 1 ;;
    latest)
      printf 'https://github.com/%s/releases/latest/download/checksums.txt\n' "$TC_REPO"
      ;;
    *)
      printf 'https://github.com/%s/releases/download/v%s/checksums.txt\n' "$TC_REPO" "$version"
      ;;
  esac
}

validate_port() {
  local name="$1" value="$2"
  case "$value" in
    ''|*[!0-9]*) die "$name must be a number between 1 and 65535" ;;
  esac
  if [ "$value" -lt 1 ] || [ "$value" -gt 65535 ]; then
    die "$name must be a number between 1 and 65535"
  fi
}

parse_args() {
  while [ "$#" -gt 0 ]; do
    case "$1" in
      --version)
        [ "$#" -ge 2 ] || die "--version needs a value"
        VERSION="$2"; shift 2 ;;
      --version=*) VERSION="${1#--version=}"; shift ;;
      --install-dir)
        [ "$#" -ge 2 ] || die "--install-dir needs a value"
        INSTALL_DIR="$2"; shift 2 ;;
      --install-dir=*) INSTALL_DIR="${1#--install-dir=}"; shift ;;
      --port)
        [ "$#" -ge 2 ] || die "--port needs a value"
        WEB_PORT="$2"; FLAG_PORT=1; shift 2 ;;
      --port=*) WEB_PORT="${1#--port=}"; FLAG_PORT=1; shift ;;
      --api-port)
        [ "$#" -ge 2 ] || die "--api-port needs a value"
        API_PORT="$2"; FLAG_API_PORT=1; shift 2 ;;
      --api-port=*) API_PORT="${1#--api-port=}"; FLAG_API_PORT=1; shift ;;
      --cors-origin)
        [ "$#" -ge 2 ] || die "--cors-origin needs a value"
        CORS_ORIGIN="$2"; FLAG_CORS=1; shift 2 ;;
      --cors-origin=*) CORS_ORIGIN="${1#--cors-origin=}"; FLAG_CORS=1; shift ;;
      --install-docker) INSTALL_DOCKER=1; shift ;;
      --dry-run) DRY_RUN=1; shift ;;
      --yes|-y) shift ;;
      -h|--help) usage; exit 0 ;;
      *) die "unknown option: $1 (see --help)" ;;
    esac
  done

  if [ -z "$VERSION" ]; then
    VERSION="$TC_DEFAULT_VERSION"
  fi
  VERSION="$(normalize_version "$VERSION")"

  if [ -z "$INSTALL_DIR" ]; then
    if [ "$(id -u)" -eq 0 ]; then
      INSTALL_DIR="/opt/tinycloud"
    else
      INSTALL_DIR="${XDG_DATA_HOME:-$HOME/.local/share}/tinycloud"
    fi
  fi

  validate_port "web port" "$WEB_PORT"
  validate_port "API port" "$API_PORT"
  [ "$WEB_PORT" != "$API_PORT" ] || die "web and API ports must differ"
}

configure_sudo() {
  SUDO=""
  if [ "$(id -u)" -ne 0 ] && command -v sudo >/dev/null 2>&1; then
    SUDO="sudo"
  fi
}

require_command() {
  command -v "$1" >/dev/null 2>&1 || die "'$1' is required but was not found in PATH"
}

maybe_install_docker() {
  if command -v docker >/dev/null 2>&1; then
    return 0
  fi
  if [ "$INSTALL_DOCKER" -ne 1 ]; then
    die "Docker is not installed. Install it from https://docs.docker.com/engine/install/ or rerun with --install-docker"
  fi
  configure_sudo
  if [ "$(id -u)" -ne 0 ] && [ -z "$SUDO" ]; then
    die "--install-docker needs root or sudo"
  fi
  info "Installing Docker with the official convenience script..."
  local script="$WORK_DIR/get-docker.sh"
  curl -fsSL --retry 3 -o "$script" https://get.docker.com
  # shellcheck disable=SC2086
  $SUDO sh "$script"
  hash -r 2>/dev/null || true
  command -v docker >/dev/null 2>&1 || die "Docker installation finished but 'docker' is still not in PATH"
}

check_docker() {
  if ! docker info >/dev/null 2>&1; then
    die "the Docker daemon is not reachable (start it with: sudo systemctl start docker)"
  fi
  if ! docker compose version >/dev/null 2>&1; then
    die "the Docker Compose plugin is not available (docker compose version failed)"
  fi
}

secret_hex() {
  local bytes="$1"
  if command -v openssl >/dev/null 2>&1; then
    openssl rand -hex "$bytes"
  else
    head -c "$bytes" /dev/urandom | od -An -tx1 | tr -d ' \n'
  fi
}

secret_base64_32() {
  if command -v openssl >/dev/null 2>&1; then
    openssl rand -base64 32 | tr -d '\n'
  else
    head -c 32 /dev/urandom | base64 | tr -d '\n'
  fi
}

get_env_value() {
  local file="$1" key="$2"
  [ -f "$file" ] || return 0
  grep -E "^${key}=" "$file" 2>/dev/null | tail -n 1 | cut -d '=' -f 2- || true
}

set_env_value() {
  local file="$1" key="$2" value="$3"
  local tmp
  tmp="$(mktemp "$(dirname "$file")/.env.tmp.XXXXXX")"
  TC_ENV_KEY="$key" TC_ENV_VALUE="$value" awk '
    BEGIN { key = ENVIRON["TC_ENV_KEY"]; value = ENVIRON["TC_ENV_VALUE"]; found = 0 }
    {
      if ($0 ~ "^" key "=") {
        if (!found) { print key "=" value; found = 1 }
        next
      }
      print
    }
    END { if (!found) print key "=" value }
  ' "$file" > "$tmp"
  chmod 600 "$tmp"
  mv "$tmp" "$file"
}

ensure_env_file() {
  local env_file="$1"
  mkdir -p "$(dirname "$env_file")"
  touch "$env_file"
  chmod 600 "$env_file"

  local existing_port existing_api_port
  existing_port="$(get_env_value "$env_file" "WEB_PORT")"
  existing_api_port="$(get_env_value "$env_file" "API_PORT")"
  if [ "$FLAG_PORT" -eq 1 ]; then
    set_env_value "$env_file" "WEB_PORT" "$WEB_PORT"
  elif [ -n "$existing_port" ]; then
    WEB_PORT="$existing_port"
    validate_port "web port" "$WEB_PORT"
  else
    set_env_value "$env_file" "WEB_PORT" "$WEB_PORT"
  fi
  if [ "$FLAG_API_PORT" -eq 1 ]; then
    set_env_value "$env_file" "API_PORT" "$API_PORT"
  elif [ -n "$existing_api_port" ]; then
    API_PORT="$existing_api_port"
    validate_port "API port" "$API_PORT"
  else
    set_env_value "$env_file" "API_PORT" "$API_PORT"
  fi

  [ -n "$(get_env_value "$env_file" "POSTGRES_PASSWORD")" ] || \
    set_env_value "$env_file" "POSTGRES_PASSWORD" "$(secret_hex 32)"
  [ -n "$(get_env_value "$env_file" "JWT_SECRET")" ] || \
    set_env_value "$env_file" "JWT_SECRET" "$(secret_hex 48)"
  [ -n "$(get_env_value "$env_file" "ENCRYPTION_KEY")" ] || \
    set_env_value "$env_file" "ENCRYPTION_KEY" "$(secret_base64_32)"
  [ -n "$(get_env_value "$env_file" "DEPLOYER_TOKEN")" ] || \
    set_env_value "$env_file" "DEPLOYER_TOKEN" "$(secret_hex 32)"

  if [ "$FLAG_CORS" -eq 1 ]; then
    set_env_value "$env_file" "CORS_ORIGIN" "$CORS_ORIGIN"
  elif [ -z "$(get_env_value "$env_file" "CORS_ORIGIN")" ]; then
    set_env_value "$env_file" "CORS_ORIGIN" "http://localhost:${WEB_PORT},http://127.0.0.1:${WEB_PORT}"
  fi
  chmod 600 "$env_file"
}

ensure_install_dir() {
  configure_sudo
  if [ -d "$INSTALL_DIR" ]; then
    if [ ! -w "$INSTALL_DIR" ] && [ -n "$SUDO" ]; then
      $SUDO chown -R "$(id -un):$(id -gn)" "$INSTALL_DIR"
    fi
    return 0
  fi
  if ! mkdir -p "$INSTALL_DIR" 2>/dev/null; then
    [ -n "$SUDO" ] || die "cannot create $INSTALL_DIR and sudo is unavailable"
    $SUDO mkdir -p "$INSTALL_DIR"
    if [ "$(id -u)" -ne 0 ]; then
      $SUDO chown "$(id -un):$(id -gn)" "$INSTALL_DIR"
    fi
  fi
}

download_and_extract() {
  local url checksums_url bundle stage candidate
  url="$(download_url_for "$VERSION")"
  bundle="$WORK_DIR/$SOURCE_ASSET"
  stage="$WORK_DIR/stage"
  mkdir -p "$stage"

  info "Downloading TinyCloud $VERSION"
  info "  $url"
  curl -fsSL --retry 3 --retry-delay 2 -o "$bundle" "$url"

  if checksums_url="$(checksums_url_for "$VERSION")"; then
    if curl -fsSL --retry 2 -o "$WORK_DIR/checksums.txt" "$checksums_url"; then
      local expected actual
      expected="$(awk -v asset="$SOURCE_ASSET" '$2 == asset { print $1; exit }' "$WORK_DIR/checksums.txt")"
      if [ -n "$expected" ] && command -v sha256sum >/dev/null 2>&1; then
        actual="$(sha256sum "$bundle" | awk '{ print $1 }')"
        [ "$actual" = "$expected" ] || die "checksum mismatch for $SOURCE_ASSET"
        info "Checksum verified"
      else
        warn "no checksum entry for $SOURCE_ASSET, continuing without verification"
      fi
    else
      warn "checksums.txt is not available for this release, continuing without verification"
    fi
  else
    warn "branch builds are not checksummed; integrity relies on TLS to GitHub"
  fi

  tar -xzf "$bundle" -C "$stage"
  SRC_DIR=""
  for candidate in "$stage"/*/; do
    if [ -f "${candidate}docker/docker.prod.full.yml" ]; then
      SRC_DIR="${candidate%/}"
      break
    fi
  done
  [ -n "$SRC_DIR" ] || die "the downloaded archive does not contain docker/docker.prod.full.yml"
}

install_source() {
  local env_file="$INSTALL_DIR/.env"
  local backups="$INSTALL_DIR/backups"
  local stamp stage_app="$INSTALL_DIR/.app-next.$$"

  mkdir -p "$backups"
  rm -rf "$stage_app"
  mkdir -p "$stage_app"
  cp -a "$SRC_DIR/." "$stage_app/"

  if [ -d "$INSTALL_DIR/app" ]; then
    stamp="$(date +%Y%m%d%H%M%S)"
    info "Keeping the previous source tree in $backups/app-$stamp"
    mv "$INSTALL_DIR/app" "$backups/app-$stamp"
  fi
  mv "$stage_app" "$INSTALL_DIR/app"
  printf '%s\n' "$VERSION" > "$INSTALL_DIR/VERSION"
  APP_DIR="$INSTALL_DIR/app"
  ENV_FILE="$env_file"
}

compose() {
  # No --project-directory on purpose: the build contexts in
  # docker/docker.prod.full.yml are relative to the compose file location
  # (app/docker), so ../back-end must resolve inside the downloaded tree.
  docker compose \
    --env-file "$ENV_FILE" \
    -f "$APP_DIR/docker/docker.prod.full.yml" \
    "$@"
}

wait_for_web() {
  local url="http://127.0.0.1:${WEB_PORT}/"
  local attempt
  info "Waiting for the web UI at $url"
  for attempt in $(seq 1 30); do
    if curl -fsS --max-time 3 -o /dev/null "$url" 2>/dev/null; then
      return 0
    fi
    sleep 2
  done
  warn "the web UI did not become ready in time; inspect the logs"
  return 1
}

print_dry_run() {
  cat <<EOF
TinyCloud full installer (dry run, no changes will be made)

  Version:      $VERSION
  Download:     $(download_url_for "$VERSION")
  Install dir:  $INSTALL_DIR
  Source:       $INSTALL_DIR/app
  Env file:     $INSTALL_DIR/.env (created with fresh secrets, preserved on updates)
  Web:          http://127.0.0.1:$WEB_PORT (loopback only)
  API:          http://127.0.0.1:$API_PORT (loopback only)
  Compose:      docker compose --env-file $INSTALL_DIR/.env -f $INSTALL_DIR/app/docker/docker.prod.full.yml up -d --build

Docker and the Compose plugin are required$( [ "$INSTALL_DOCKER" -eq 1 ] && printf '; Docker may be installed with --install-docker' ). Linux only.
EOF
}

main() {
  parse_args "$@"

  if [ "$DRY_RUN" -eq 1 ]; then
    print_dry_run
    return 0
  fi

  [ "$(uname -s)" = "Linux" ] || die "the full installer only supports Linux; run it on the server that will host TinyCloud"
  require_command curl
  require_command tar

  WORK_DIR="$(mktemp -d)"
  maybe_install_docker
  check_docker
  download_and_extract
  ensure_install_dir
  install_source
  ensure_env_file "$ENV_FILE"
  # Record the installed release so the web UI can compare it with the latest
  # published one. The VERSION file stays for humans and CLI tooling.
  set_env_value "$ENV_FILE" "TINYCLOUD_VERSION" "$VERSION"

  info "Validating the production compose file"
  compose config --quiet
  info "Building and starting TinyCloud (the first build can take a few minutes)"
  compose up -d --build
  compose ps

  if ! wait_for_web; then
    info "Logs: docker compose --env-file $ENV_FILE -f $APP_DIR/docker/docker.prod.full.yml logs -f --tail=100"
    die "TinyCloud did not become ready; check the logs above"
  fi

  cat <<EOF

TinyCloud is up.

  URL:      http://127.0.0.1:$WEB_PORT
  Install:  $INSTALL_DIR
  Env:      $ENV_FILE
  Version:  $VERSION

If you are connecting over SSH, forward the port first, for example:
  ssh -L $WEB_PORT:127.0.0.1:$WEB_PORT your-server

Next steps:
  1. Open the URL and create the first administrator in /setup.
  2. Link a Cloudflare zone in Domains.
  3. Create the GitHub App in Admin > GitHub and connect it from your profile.
  4. Project configuration with the CLI: tinycloud init, validate, inspect, env.

To update, rerun this installer. Your .env and Docker volumes are preserved.
EOF
}

main "$@"

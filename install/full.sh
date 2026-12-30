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
CLI_BIN_DIR="${TC_CLI_BIN_DIR:-}"
NODE_SERIES="${TC_NODE_SERIES:-24}"
VERSION=""
FLAG_PORT=0
FLAG_API_PORT=0
FLAG_CORS=0
INSTALL_DOCKER=0
INSTALL_CLI=1
DRY_RUN=0
WORK_DIR=""
SUDO=""
NODE_RUNTIME_DIR=""
CLI_WRAPPER=""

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
  --no-cli                       Do not install the tinycloud CLI
  --cli-bin-dir <path>           Where to put the tinycloud command (default:
                                 /usr/local/bin as root, otherwise ~/.local/bin)
  --dry-run                      Print the plan and exit without changes
  --yes                          Accepted for scripting; this installer never prompts
  -h, --help                     Show this help

Environment equivalents: TC_VERSION, TC_INSTALL_DIR, TC_WEB_PORT,
TC_API_PORT, TC_CORS_ORIGIN, TC_CLI_BIN_DIR, TC_NODE_SERIES, TC_REPO.

The full installer also installs the tinycloud CLI with a private Node.js
runtime under the install directory. Node.js does not need to be installed on
the host.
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
      --no-cli) INSTALL_CLI=0; shift ;;
      --cli-bin-dir)
        [ "$#" -ge 2 ] || die "--cli-bin-dir needs a value"
        CLI_BIN_DIR="$2"; shift 2 ;;
      --cli-bin-dir=*) CLI_BIN_DIR="${1#--cli-bin-dir=}"; shift ;;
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

  if [ -z "$CLI_BIN_DIR" ]; then
    if [ "$(id -u)" -eq 0 ]; then
      CLI_BIN_DIR="/usr/local/bin"
    else
      CLI_BIN_DIR="$HOME/.local/bin"
    fi
  fi
  case "$CLI_BIN_DIR" in
    /*) ;;
    *) CLI_BIN_DIR="$PWD/$CLI_BIN_DIR" ;;
  esac
  NODE_SERIES="${NODE_SERIES#v}"
  if [ "$INSTALL_CLI" -eq 1 ]; then
    case "$NODE_SERIES" in
      ''|*[!0-9]*) die "Node.js series must be a major version number (for example 24)" ;;
    esac
    if [ "$NODE_SERIES" -lt 20 ]; then
      die "Node.js series must be 20 or newer for the TinyCloud CLI"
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

backup_before_update() {
  local env_file="$INSTALL_DIR/.env"
  local compose_file="$INSTALL_DIR/app/docker/docker.prod.full.yml"
  [ -f "$env_file" ] && [ -f "$compose_file" ] || return 0
  docker inspect tinycloud-db >/dev/null 2>&1 || return 0

  info "Backing up the TinyCloud database before updating"
  local backups="$INSTALL_DIR/backups"
  local stamp tmp dest attempt
  stamp="$(date -u +%Y%m%dT%H%M%SZ)"
  mkdir -p "$backups"
  chmod 700 "$backups"
  tmp="$(mktemp "$backups/.pre-update-$stamp.XXXXXX")"
  chmod 600 "$tmp"
  dest="$backups/pre-update-$stamp.dump"

  if ! docker compose --env-file "$env_file" -f "$compose_file" up -d db >/dev/null; then
    rm -f "$tmp"
    die "could not start Postgres for the pre-update backup; update aborted"
  fi
  for attempt in $(seq 1 30); do
    if docker compose --env-file "$env_file" -f "$compose_file" exec -T db \
        pg_isready -U tinycloud -d tinycloud >/dev/null 2>&1; then
      break
    fi
    if [ "$attempt" -eq 30 ]; then
      rm -f "$tmp"
      die "Postgres did not become ready for the pre-update backup; update aborted"
    fi
    sleep 1
  done
  if ! docker compose --env-file "$env_file" -f "$compose_file" exec -T db \
      pg_dump -U tinycloud -d tinycloud --format=custom --no-owner --no-privileges > "$tmp"; then
    rm -f "$tmp"
    die "pre-update backup failed; update aborted"
  fi
  if [ ! -s "$tmp" ]; then
    rm -f "$tmp"
    die "pre-update backup is empty; update aborted"
  fi
  mv "$tmp" "$dest"
  chmod 600 "$dest"
  info "Pre-update backup saved to $dest"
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

node_platform() {
  case "$(uname -m)" in
    x86_64|amd64) printf 'x64\n' ;;
    aarch64|arm64) printf 'arm64\n' ;;
    *) return 1 ;;
  esac
}

is_musl() {
  if command -v ldd >/dev/null 2>&1 && ldd --version 2>&1 | grep -qi musl; then
    return 0
  fi
  local loader
  for loader in /lib/ld-musl-*.so.1; do
    if [ -e "$loader" ]; then
      return 0
    fi
  done
  return 1
}

ensure_cli_runtime() {
  local runtime_root="$INSTALL_DIR/runtime"
  local current="$runtime_root/current"
  if [ -x "$current/bin/node" ] && "$current/bin/node" -v >/dev/null 2>&1 && [ -x "$current/bin/npm" ]; then
    NODE_RUNTIME_DIR="$current"
    return 0
  fi

  local platform libc=""
  if ! platform="$(node_platform)"; then
    warn "the TinyCloud CLI needs a Node.js runtime, but this CPU architecture ($(uname -m)) is not supported"
    return 1
  fi
  if is_musl; then
    libc="-musl"
  fi

  local base="https://nodejs.org/dist/latest-v${NODE_SERIES}.x"
  local sums="$WORK_DIR/node-shasums.txt"
  info "Downloading the Node.js $NODE_SERIES runtime for the CLI"
  if ! curl -fsSL --retry 3 --retry-delay 2 -o "$sums" "$base/SHASUMS256.txt"; then
    warn "could not download Node.js checksums from $base"
    return 1
  fi

  local asset
  asset="$(awk -v suffix="-linux-${platform}${libc}.tar.gz" 'substr($2, length($2) - length(suffix) + 1) == suffix { print $2; exit }' "$sums")"
  if [ -z "$asset" ]; then
    warn "no Node.js $NODE_SERIES build is available for linux-${platform}${libc}"
    return 1
  fi

  local expected actual bundle
  expected="$(awk -v asset="$asset" '$2 == asset { print $1; exit }' "$sums")"
  bundle="$WORK_DIR/$asset"
  if ! curl -fsSL --retry 3 --retry-delay 2 -o "$bundle" "$base/$asset"; then
    warn "could not download $asset from $base"
    return 1
  fi
  if [ -n "$expected" ] && command -v sha256sum >/dev/null 2>&1; then
    actual="$(sha256sum "$bundle" | awk '{ print $1 }')"
    if [ "$actual" != "$expected" ]; then
      warn "checksum mismatch for $asset"
      return 1
    fi
    info "Node.js checksum verified"
  else
    warn "sha256sum is unavailable; skipping Node.js runtime checksum verification"
  fi

  local dest="$runtime_root/${asset%.tar.gz}"
  mkdir -p "$runtime_root"
  rm -rf "$dest"
  if ! tar -xzf "$bundle" -C "$runtime_root"; then
    warn "could not extract $asset"
    return 1
  fi
  if [ ! -x "$dest/bin/node" ] || [ ! -x "$dest/bin/npm" ]; then
    warn "the Node.js runtime archive did not contain node and npm"
    return 1
  fi
  rm -rf "$dest/include" "$dest/share" "$dest/CHANGELOG.md" "$dest/README.md" 2>/dev/null || true
  if [ -e "$current" ] && [ ! -L "$current" ]; then
    rm -rf "$current"
  fi
  ln -sfn "$dest" "$current"
  NODE_RUNTIME_DIR="$current"
}

write_cli_wrapper() {
  local wrapper="$CLI_BIN_DIR/tinycloud"
  if ! mkdir -p "$CLI_BIN_DIR" 2>/dev/null; then
    warn "cannot create $CLI_BIN_DIR; writing the CLI wrapper under the install directory"
    wrapper="$INSTALL_DIR/bin/tinycloud"
    mkdir -p "$INSTALL_DIR/bin"
  fi

  if [ -e "$wrapper" ] && ! grep -qF "TinyCloud full installer CLI wrapper" "$wrapper" 2>/dev/null; then
    warn "$wrapper already exists and was not created by the full installer; writing $INSTALL_DIR/bin/tinycloud instead"
    wrapper="$INSTALL_DIR/bin/tinycloud"
    mkdir -p "$INSTALL_DIR/bin"
  fi

  cat > "$wrapper" <<EOF
#!/usr/bin/env bash
# TinyCloud full installer CLI wrapper
set -euo pipefail
export PATH="$INSTALL_DIR/runtime/current/bin:\$PATH"
export TINYCLOUD_INSTALL_DIR="\${TINYCLOUD_INSTALL_DIR:-$INSTALL_DIR}"
exec "$INSTALL_DIR/cli/bin/tinycloud" "\$@"
EOF
  chmod 755 "$wrapper"
  CLI_WRAPPER="$wrapper"
}

install_cli() {
  local cli_src="$SRC_DIR/cli"
  if [ ! -d "$cli_src" ]; then
    warn "the downloaded source archive does not contain cli/"
    return 1
  fi

  if ! ensure_cli_runtime; then
    return 1
  fi

  local pack_dir="$WORK_DIR/cli-pack"
  mkdir -p "$pack_dir"
  info "Building the TinyCloud CLI"
  if ! (
    export PATH="$NODE_RUNTIME_DIR/bin:$PATH"
    export npm_config_cache="$WORK_DIR/npm-cache"
    cd "$cli_src"
    if [ -f package-lock.json ]; then
      npm ci --ignore-scripts --no-audit --no-fund --loglevel=error
    else
      npm install --ignore-scripts --no-audit --no-fund --loglevel=error
    fi
    npm run build
    npm pack --pack-destination "$pack_dir" --loglevel=error >/dev/null
  ); then
    warn "could not build the TinyCloud CLI"
    return 1
  fi

  local tarball
  tarball="$(find "$pack_dir" -maxdepth 1 -name 'tinycloud-cli-*.tgz' | head -n 1)"
  if [ -z "$tarball" ]; then
    warn "npm pack did not produce a tinycloud-cli tarball"
    return 1
  fi

  mkdir -p "$INSTALL_DIR/cli"
  info "Installing the tinycloud command"
  if ! (
    export PATH="$NODE_RUNTIME_DIR/bin:$PATH"
    export npm_config_cache="$WORK_DIR/npm-cache"
    npm install -g --ignore-scripts --no-audit --no-fund --loglevel=error \
      --prefix "$INSTALL_DIR/cli" "$tarball"
  ); then
    warn "could not install the TinyCloud CLI"
    return 1
  fi
  if [ ! -x "$INSTALL_DIR/cli/bin/tinycloud" ]; then
    warn "the CLI installer finished but $INSTALL_DIR/cli/bin/tinycloud is not executable"
    return 1
  fi

  write_cli_wrapper
  case ":$PATH:" in
    *":$CLI_BIN_DIR:"*) ;;
    *)
      if [ "$CLI_WRAPPER" = "$CLI_BIN_DIR/tinycloud" ]; then
        warn "$CLI_BIN_DIR is not in PATH; add it to your shell startup file:"
        warn "  export PATH=\"$CLI_BIN_DIR:\$PATH\""
      fi
      ;;
  esac
  local cli_version
  cli_version="$("$CLI_WRAPPER" --version 2>/dev/null || true)"
  info "Installed tinycloud${cli_version:+ $cli_version} at $CLI_WRAPPER"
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
  local cli_line
  if [ "$INSTALL_CLI" -eq 1 ]; then
    cli_line="$CLI_BIN_DIR/tinycloud (private Node.js $NODE_SERIES runtime in $INSTALL_DIR/runtime)"
  else
    cli_line="skipped (--no-cli)"
  fi
  cat <<EOF
TinyCloud full installer (dry run, no changes will be made)

  Version:      $VERSION
  Download:     $(download_url_for "$VERSION")
  Install dir:  $INSTALL_DIR
  Source:       $INSTALL_DIR/app
  Env file:     $INSTALL_DIR/.env (created with fresh secrets, preserved on updates)
  Updates:      existing instances are backed up to $INSTALL_DIR/backups/pre-update-<timestamp>.dump before updating
  Web:          http://127.0.0.1:$WEB_PORT (loopback only)
  API:          http://127.0.0.1:$API_PORT (loopback only)
  CLI:          $cli_line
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
  backup_before_update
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

  local cli_summary cli_steps
  if [ "$INSTALL_CLI" -eq 1 ]; then
    if ! install_cli; then
      warn "the TinyCloud CLI was not installed; the server is still running"
    fi
  fi
  if [ -n "$CLI_WRAPPER" ]; then
    cli_summary="$CLI_WRAPPER"
    cli_steps="  4. Project configuration with the CLI: tinycloud init, validate, inspect, env.
  5. Server administration with the CLI: tinycloud server status, logs, backup, restore, update."
  elif [ "$INSTALL_CLI" -eq 0 ]; then
    cli_summary="skipped (--no-cli)"
    cli_steps="  4. The CLI was skipped with --no-cli; rerun without it to install tinycloud."
  else
    cli_summary="not installed"
    cli_steps="  4. The CLI was not installed; check the warning above and rerun the installer."
  fi

  cat <<EOF

TinyCloud is up.

  URL:      http://127.0.0.1:$WEB_PORT
  Install:  $INSTALL_DIR
  Env:      $ENV_FILE
  Version:  $VERSION
  CLI:      $cli_summary

If you are connecting over SSH, forward the port first, for example:
  ssh -L $WEB_PORT:127.0.0.1:$WEB_PORT your-server

Next steps:
  1. Open the URL and create the first administrator in /setup.
  2. Link a Cloudflare zone in Domains.
  3. Create the GitHub App in Admin > GitHub and connect it from your profile.
$cli_steps

To update, rerun this installer. Your .env, CLI and Docker volumes are preserved,
and the database is backed up to $INSTALL_DIR/backups before the new version starts.
EOF
}

main "$@"

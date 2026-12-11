#!/usr/bin/env bash
# TinyCloud CLI installer for developers.
#
# Standalone by design: this file is served on its own (raw GitHub or the
# installer Worker) and piped to bash, so it cannot source sibling files.
# Keep the version/download logic in sync with install/full.sh.
set -Eeuo pipefail

TC_REPO="${TC_REPO:-FredyRivera-dev/tinycloud}"
# Replaced with the release tag (for example v1.2.3) in the asset published
# by .github/workflows/release.yml. The raw branch copy falls back to main.
TC_DEFAULT_VERSION="${TC_VERSION:-__TINYCLOUD_VERSION__}"
SOURCE_ASSET="tinycloud-source.tar.gz"

PREFIX="${TC_PREFIX:-}"
VERSION=""
DRY_RUN=0
WORK_DIR=""
SRC_DIR=""

usage() {
  cat <<EOF
TinyCloud CLI installer

Usage:
  curl -fsSL https://installer.tinycloudapp.online/installer/cli | bash
  curl -fsSL https://installer.tinycloudapp.online/installer/cli | bash -s -- --version 1.2.3

Options:
  --version <main|latest|X.Y.Z>  Release to install (default: $(normalize_version "$TC_DEFAULT_VERSION"))
  --prefix <path>                Install prefix (default: /usr/local as root,
                                 otherwise ~/.local)
  --dry-run                      Print the plan and exit without changes
  --yes                          Accepted for scripting; this installer never prompts
  -h, --help                     Show this help

Environment equivalents: TC_VERSION, TC_PREFIX, TC_REPO.

Requires Node.js 20 or newer with npm. Docker is optional: the CLI only
needs it for --resolve and full doctor reports.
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

parse_args() {
  while [ "$#" -gt 0 ]; do
    case "$1" in
      --version)
        [ "$#" -ge 2 ] || die "--version needs a value"
        VERSION="$2"; shift 2 ;;
      --version=*) VERSION="${1#--version=}"; shift ;;
      --prefix)
        [ "$#" -ge 2 ] || die "--prefix needs a value"
        PREFIX="$2"; shift 2 ;;
      --prefix=*) PREFIX="${1#--prefix=}"; shift ;;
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

  if [ -z "$PREFIX" ]; then
    if [ "$(id -u)" -eq 0 ]; then
      PREFIX="/usr/local"
    else
      PREFIX="$HOME/.local"
    fi
  fi
}

require_command() {
  command -v "$1" >/dev/null 2>&1 || die "'$1' is required but was not found in PATH"
}

check_node() {
  require_command node
  require_command npm
  local node_version major
  node_version="$(node -v)"
  major="$(printf '%s' "$node_version" | sed 's/^v//' | cut -d '.' -f 1)"
  case "$major" in
    ''|*[!0-9]*) die "could not parse the Node.js version from '$node_version'" ;;
  esac
  if [ "$major" -lt 20 ]; then
    die "Node.js 20 or newer is required (found $node_version). Install an LTS release from https://nodejs.org and rerun"
  fi
  info "Node.js $node_version and npm $(npm -v) found"
}

check_prefix() {
  local bin_dir="$PREFIX/bin"
  if [ -e "$PREFIX" ] && [ ! -w "$PREFIX" ]; then
    die "$PREFIX is not writable; rerun with sudo or choose --prefix \"\$HOME/.local\""
  fi
  mkdir -p "$PREFIX" "$bin_dir" 2>/dev/null || \
    die "cannot create $PREFIX; rerun with sudo or choose --prefix \"\$HOME/.local\""
  [ -w "$bin_dir" ] || die "$bin_dir is not writable; rerun with sudo or choose --prefix \"\$HOME/.local\""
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
    if [ -f "${candidate}cli/package.json" ]; then
      SRC_DIR="${candidate%/}"
      break
    fi
  done
  [ -n "$SRC_DIR" ] || die "the downloaded archive does not contain cli/package.json"
}

build_and_install() {
  local cli_dir="$SRC_DIR/cli"
  local pack_dir="$WORK_DIR/pack"
  local tarball
  mkdir -p "$pack_dir"

  info "Building the CLI from $cli_dir"
  (
    cd "$cli_dir"
    if [ -f package-lock.json ]; then
      npm ci --ignore-scripts
    else
      npm install --ignore-scripts
    fi
    npm run build
    npm pack --pack-destination "$pack_dir" >/dev/null
  )

  tarball="$(find "$pack_dir" -maxdepth 1 -name 'tinycloud-cli-*.tgz' | head -n 1)"
  [ -n "$tarball" ] || die "npm pack did not produce a tinycloud-cli tarball"

  info "Installing into $PREFIX"
  npm install -g --ignore-scripts --prefix "$PREFIX" "$tarball"

  [ -x "$PREFIX/bin/tinycloud" ] || die "installation finished but $PREFIX/bin/tinycloud is not executable"
  info "Installed tinycloud $("$PREFIX/bin/tinycloud" --version 2>/dev/null || printf 'unknown')"
}

print_path_hint() {
  local bin_dir="$PREFIX/bin"
  case ":$PATH:" in
    *":$bin_dir:"*)
      info "$bin_dir is already in PATH"
      ;;
    *)
      warn "$bin_dir is not in PATH. Add it to your shell startup file, for example:"
      warn "  export PATH=\"$bin_dir:\$PATH\""
      ;;
  esac
}

print_dry_run() {
  cat <<EOF
TinyCloud CLI installer (dry run, no changes will be made)

  Version:  $VERSION
  Download: $(download_url_for "$VERSION")
  Prefix:   $PREFIX
  Binary:   $PREFIX/bin/tinycloud
  Steps:    download the source bundle, build cli/, npm pack it, then
            npm install -g --prefix $PREFIX <tarball>

Node.js 20 or newer with npm is required. Docker is optional.
EOF
}

main() {
  parse_args "$@"

  if [ "$DRY_RUN" -eq 1 ]; then
    print_dry_run
    return 0
  fi

  case "$(uname -s)" in
    Linux|Darwin) ;;
    *) die "the CLI installer supports Linux and macOS only" ;;
  esac
  require_command curl
  require_command tar
  check_node
  check_prefix

  WORK_DIR="$(mktemp -d)"
  download_and_extract
  build_and_install
  print_path_hint

  cat <<EOF

TinyCloud CLI is installed.

  Binary:  $PREFIX/bin/tinycloud
  Version: $VERSION

Try it in a project that has a docker-compose file:
  tinycloud init .
  tinycloud validate .
  tinycloud inspect .
  tinycloud env .
EOF
}

main "$@"

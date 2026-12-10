#!/usr/bin/env bash
set -euo pipefail

REPO="fluxrt/fluxrt"
INSTALL_DIR="${FLUXRT_DIR:-$HOME/.local/fluxrt}"
BIN_DIR="${FLUXRT_BIN_DIR:-$HOME/.local/bin}"
CONFIG_DIR="${HOME}/.fluxrt"
VERSION="${FLUXRT_VERSION:-latest}"
ASSETS_DIR="${FLUXRT_ASSETS_DIR:-}"
BINARIES=(fluxrt fluxrtd fluxrt-gateway)

info() { printf '\033[36m▶\033[0m %s\n' "$*"; }
ok() { printf '\033[32m✓\033[0m %s\n' "$*"; }
warn() { printf '\033[33m!\033[0m %s\n' "$*"; }
fail() { printf '\033[31m✗\033[0m %s\n' "$*" >&2; exit 1; }

need() { command -v "$1" >/dev/null 2>&1 || fail "$1 is required"; }

platform() {
  local os arch
  case "$(uname -s)" in
    Linux) os=linux ;;
    Darwin) os=darwin ;;
    *) fail "unsupported system $(uname -s): FluxRT runs on Linux and macOS (Windows: install.ps1)" ;;
  esac
  case "$(uname -m)" in
    x86_64 | amd64) arch=amd64 ;;
    aarch64 | arm64) arch=arm64 ;;
    *) fail "unsupported architecture $(uname -m): amd64 and arm64 only" ;;
  esac
  echo "${os}-${arch}"
}

latest_tag() {
  local tag
  tag=$(curl -fsSL "https://api.github.com/repos/${REPO}/releases/latest" | sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p' | head -n1)
  [[ -n "$tag" ]] || fail "could not read the latest release of ${REPO}"
  echo "$tag"
}

sha256() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  else
    shasum -a 256 "$1" | awk '{print $1}'
  fi
}

fetch() {
  local name="$1" dest="$2"
  if [[ -n "$ASSETS_DIR" ]]; then
    cp "${ASSETS_DIR}/${name}" "$dest" || fail "${name} is not in ${ASSETS_DIR}"
  else
    curl -fsSL "https://github.com/${REPO}/releases/download/${TAG}/${name}" -o "$dest" || fail "could not download ${name} from release ${TAG}"
  fi
}

main() {
  need tar
  [[ -n "$ASSETS_DIR" ]] || need curl

  local plat dir asset tmp expected actual
  plat=$(platform)
  if [[ "$VERSION" == "latest" ]]; then
    TAG=$(latest_tag)
  else
    TAG="$VERSION"
  fi
  dir="${TAG#v}"
  asset="fluxrt-${dir}-${plat}.tar.gz"
  info "FluxRT ${TAG} for ${plat}"

  if [[ -x "${INSTALL_DIR}/${dir}/fluxrtd" ]]; then
    ok "already installed in ${INSTALL_DIR}/${dir}"
  else
    tmp=$(mktemp -d)
    trap 'rm -rf "$tmp"' EXIT
    fetch "$asset" "${tmp}/${asset}"
    fetch "checksums-${dir}.txt" "${tmp}/checksums.txt"
    expected=$(awk -v f="$asset" '$2 == f || $2 == "*"f {print $1}' "${tmp}/checksums.txt")
    [[ -n "$expected" ]] || fail "${asset} is not listed in checksums-${dir}.txt"
    actual=$(sha256 "${tmp}/${asset}")
    [[ "$expected" == "$actual" ]] || fail "checksum mismatch for ${asset}: expected ${expected}, got ${actual}"
    ok "checksum verified"
    mkdir -p "${INSTALL_DIR}/${dir}"
    tar -xzf "${tmp}/${asset}" -C "${INSTALL_DIR}/${dir}" --strip-components=1
    ok "installed in ${INSTALL_DIR}/${dir}"
  fi

  ln -snf "${INSTALL_DIR}/${dir}" "${INSTALL_DIR}/current"
  mkdir -p "$BIN_DIR"
  for bin in "${BINARIES[@]}"; do
    [[ -x "${INSTALL_DIR}/current/${bin}" ]] || fail "${bin} is missing from ${asset}"
    ln -snf "${INSTALL_DIR}/current/${bin}" "${BIN_DIR}/${bin}"
  done
  ok "commands linked in ${BIN_DIR}: ${BINARIES[*]}"

  local config="${CONFIG_DIR}/config.yaml"
  if [[ -f "$config" ]]; then
    ok "keeping your configuration ${config}"
  else
    mkdir -p "$CONFIG_DIR"
    cp "${INSTALL_DIR}/current/config.example.yaml" "$config"
    ok "configuration written to ${config}"
  fi

  if [[ -z "${FLUXRT_SKIP_SERVICE:-}" ]]; then
    if "${BIN_DIR}/fluxrtd" -config "$config" install >/dev/null 2>&1; then
      ok "fluxrtd registered as a service for this user: fluxrtd -config ${config} start"
    else
      warn "fluxrtd was not registered as a service; run it with: fluxrtd -config ${config} run"
    fi
  fi

  printf '\n'
  ok "FluxRT ${TAG} is ready"
  if [[ ":$PATH:" != *":${BIN_DIR}:"* ]]; then
    warn "${BIN_DIR} is not in your PATH; add it: export PATH=\"${BIN_DIR}:\$PATH\""
  fi
  printf '\n  Start the runtime:   fluxrtd -config %s run\n  Check it answers:    fluxrt status\n  Next steps:          https://github.com/%s#quick-start\n\n' "$config" "$REPO"
}

main "$@"

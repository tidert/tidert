#!/usr/bin/env bash
set -euo pipefail

REPO="tidert/tidert"
INSTALL_DIR="${TIDE_DIR:-$HOME/.local/tide}"
BIN_DIR="${TIDE_BIN_DIR:-$HOME/.local/bin}"
CONFIG_DIR="${HOME}/.tide"
VERSION="${TIDE_VERSION:-latest}"
ASSETS_DIR="${TIDE_ASSETS_DIR:-}"
BINARIES=(tide tided tide-gateway)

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
    *) fail "unsupported system $(uname -s): TideRT runs on Linux and macOS (Windows: install.ps1)" ;;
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

path_files() {
  case "$(basename "${SHELL:-}")" in
    zsh) echo "${ZDOTDIR:-$HOME}/.zshrc" ;;
    bash)
      if [[ "$(uname -s)" == "Darwin" ]]; then
        echo "$HOME/.bash_profile"
      else
        echo "$HOME/.bashrc"
      fi
      ;;
    fish) echo "${XDG_CONFIG_HOME:-$HOME/.config}/fish/conf.d/tide.fish" ;;
    *) echo "$HOME/.profile" ;;
  esac
}

add_to_path() {
  [[ -z "${TIDE_NO_MODIFY_PATH:-}" ]] || return 1
  local file dir line
  file=$(path_files)
  dir="$BIN_DIR"
  [[ "$dir" == "$HOME"/* ]] && dir="\$HOME${dir#"$HOME"}"
  if [[ "$file" == *.fish ]]; then
    line="contains \"${dir}\" \$PATH; or set -gx PATH \"${dir}\" \$PATH"
  else
    line="export PATH=\"${dir}:\$PATH\""
  fi
  PATH_FILE="$file"
  PATH_NOTE="already in your PATH from"
  grep -qsF "$line" "$file" && return 0
  mkdir -p "$(dirname "$file")" || return 1
  { [[ -s "$file" ]] && [[ -n "$(tail -c1 "$file")" ]] && printf '\n'; printf '%s\n' "$line"; } >>"$file" || return 1
  PATH_NOTE="added to your PATH in"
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
  asset="tide-${dir}-${plat}.tar.gz"
  info "TideRT ${TAG} for ${plat}"

  if [[ -x "${INSTALL_DIR}/${dir}/tided" ]]; then
    ok "already installed in ${INSTALL_DIR}/${dir}"
  else
    tmp=$(mktemp -d)
    trap "rm -rf '$tmp'" EXIT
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

  local service=""
  if [[ -z "${TIDE_SKIP_SERVICE:-}" ]] && "${BIN_DIR}/tided" -config "$config" install >/dev/null 2>&1; then
    service="tided -config ${config} start"
  fi

  local tide="tide" later=""
  PATH_FILE="" PATH_NOTE=""
  printf '\n'
  ok "TideRT ${TAG} is ready"
  if [[ ":$PATH:" != *":${BIN_DIR}:"* ]]; then
    tide="${BIN_DIR}/tide"
    if add_to_path; then
      ok "${BIN_DIR} ${PATH_NOTE} ${PATH_FILE}"
      later="or tide dev in a new terminal"
    else
      warn "${BIN_DIR} is not in your PATH: add this line to your shell profile to type tide alone"
      printf '    export PATH="%s:$PATH"\n' "$BIN_DIR"
    fi
  fi
  printf '\n  Start it:   %s dev\n' "$tide"
  [[ -z "$later" ]] || printf '              (%s)\n' "$later"
  printf '\n'
  printf '  It starts the runtime, the gateway and the dashboard on this machine and\n'
  printf '  opens the dashboard on its setup page. Ctrl+C stops everything.\n\n'
  printf '  Guide:      https://tidert.dev/docs/install\n'
  if [[ -n "$service" ]]; then
    printf '  Service:    tided is also registered to run the runtime alone: %s\n' "$service"
  fi
  printf '\n'
}

main "$@"

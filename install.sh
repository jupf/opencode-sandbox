#!/usr/bin/env bash
# Installs the OpenCode sandbox wrapper `oc` into ~/.local/bin.
# Run it inside WSL2 (Docker Desktop with WSL integration enabled) or on Linux.
#
# For your team: CI publishes this script next to the binaries (any static
# file hosting: Nexus/Artifactory raw repo, GitLab generic packages, S3,
# GitHub Releases, ...) and fills in the download URL. Then:
#
#   curl -fsSL https://files.example.internal/opencode-sandbox/install.sh | bash
#   curl -fsSL https://github.com/<owner>/<repo>/releases/latest/download/install.sh | bash
#
# Running it again updates oc to the latest published version.
#
# From a repo checkout (development) it builds oc from source instead:
#   ./install.sh            (needs Go, or Docker for a golang container)
#
# Environment:
#   OC_DOWNLOAD_URL   where oc-linux-<arch> + SHA256SUMS are (set by CI)
#   OC_INSTALL_DIR    install directory (default ~/.local/bin)
#   OC_SKIP_PULL=1    do not pull the sandbox images
set -euo pipefail

# CI replaces this placeholder when it publishes the script.
OC_DOWNLOAD_URL="${OC_DOWNLOAD_URL:-__OC_DOWNLOAD_URL__}"
OC_INSTALL_DIR="${OC_INSTALL_DIR:-$HOME/.local/bin}"

say()  { printf '\033[1m==>\033[0m %s\n' "$*"; }
warn() { printf '\033[33mwarning:\033[0m %s\n' "$*" >&2; }
die()  { printf '\033[31merror:\033[0m %s\n' "$*" >&2; exit 1; }

# The whole script is a function that runs only after it was downloaded
# completely – a cut-off download via `curl | bash` cannot run half a script.
main() {
  [[ "$(uname -s)" == Linux ]] || die "run this inside WSL2 or on Linux (found $(uname -s))"
  if [[ -z "${WSL_DISTRO_NAME:-}" ]] && grep -qi microsoft /proc/version 2>/dev/null; then
    WSL_DISTRO_NAME=wsl
  fi

  local arch
  case "$(uname -m)" in
    x86_64|amd64)  arch=amd64 ;;
    aarch64|arm64) arch=arm64 ;;
    *) die "unsupported CPU architecture $(uname -m)" ;;
  esac

  local docker_ok=1
  if ! command -v docker >/dev/null; then
    docker_ok=0
    if [[ -n "${WSL_DISTRO_NAME:-}" ]]; then
      warn "docker not found – enable Docker Desktop → Settings → Resources → WSL integration for this distro"
    else
      warn "docker not found – install Docker first"
    fi
  elif ! docker info >/dev/null 2>&1; then
    docker_ok=0
    warn "docker daemon not reachable – is Docker Desktop running?"
  fi

  mkdir -p "$OC_INSTALL_DIR"
  local dest="$OC_INSTALL_DIR/oc"

  # repo checkout? (not the case for `curl | bash`)
  local repo=""
  if [[ -n "${BASH_SOURCE[0]:-}" && -f "${BASH_SOURCE[0]}" ]]; then
    repo="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
    [[ -f "$repo/cmd/oc/main.go" ]] || repo=""
  fi

  # (the placeholder is spelled in two parts here, so CI's sed leaves it alone)
  if [[ -n "$OC_DOWNLOAD_URL" && "$OC_DOWNLOAD_URL" != "__OC_""DOWNLOAD_URL__" ]]; then
    install_download "$arch" "$dest"
  elif [[ -n "$repo" ]]; then
    install_build "$repo" "$dest" "$docker_ok"
  else
    die "no download URL configured – use the install.sh published by your CI, set OC_DOWNLOAD_URL, or run it from a repo checkout"
  fi

  "$dest" version >/dev/null || die "installed binary does not run: $dest"
  say "installed $("$dest" version) → $dest"

  "$dest" setup

  if [[ -n "$repo" ]]; then
    # lets `oc build` find this checkout although the binary was copied
    local settings="${XDG_CONFIG_HOME:-$HOME/.config}/opencode-sandbox/settings"
    grep -q '^OC_REPO=' "$settings" 2>/dev/null \
      || printf '\n# repo checkout for oc build\nOC_REPO=%s\n' "$repo" >> "$settings"
  fi

  if [[ "$docker_ok" == 1 && "${OC_SKIP_PULL:-0}" != 1 && -z "$repo" ]]; then
    say "pulling sandbox images (first time: a few GB) …"
    if ! "$dest" pull; then
      warn "pull failed – maybe 'docker login <registry>' is needed; retry with: oc pull"
    fi
  fi

  local path_hint=""
  case ":$PATH:" in
    *":$OC_INSTALL_DIR:"*) ;;
    *) path_hint="  (open a new terminal, or: export PATH=\"$OC_INSTALL_DIR:\$PATH\")" ;;
  esac

  if ! command -v zenity >/dev/null; then
    warn "zenity not found – web research (research_fetch) is then approved with 'oc approvals' in a second terminal. For a dialog: sudo apt install zenity"
  fi
  if command -v zenity >/dev/null && ! command -v xdotool >/dev/null; then
    say "tip: with xdotool the approval dialog reopens where you last put it: sudo apt install xdotool"
  fi

  cat <<EOF

Done. Next steps:
  1. put your API keys into  ${XDG_CONFIG_HOME:-$HOME/.config}/opencode-sandbox/env
  2. check the sandbox:       oc doctor$path_hint
  3. start in a project:      cd ~/projects/my-app && oc

Projects should live in the WSL filesystem (not /mnt/c/...) – much faster.
EOF
}

install_download() {
  local arch=$1 dest=$2
  command -v curl >/dev/null || die "curl not found"
  command -v sha256sum >/dev/null || die "sha256sum not found"
  # global (not local): the EXIT trap runs after this function has returned
  OC_TMP="$(mktemp -d)"
  trap 'rm -r -f -- "$OC_TMP"' EXIT
  local tmp=$OC_TMP
  say "downloading oc ($arch) from ${OC_DOWNLOAD_URL%/}"
  curl -fsSL "${OC_DOWNLOAD_URL%/}/oc-linux-$arch" -o "$tmp/oc-linux-$arch" || die "download failed"
  curl -fsSL "${OC_DOWNLOAD_URL%/}/SHA256SUMS" -o "$tmp/SHA256SUMS" || die "download of SHA256SUMS failed"
  (cd "$tmp" && grep " oc-linux-$arch\$" SHA256SUMS | sha256sum -c --quiet -) || die "checksum mismatch"
  install -m 0755 "$tmp/oc-linux-$arch" "$dest"
}

install_build() {
  local repo=$1 dest=$2 docker_ok=$3
  if command -v go >/dev/null; then
    say "building oc with local Go"
    make -C "$repo" build
  elif [[ "$docker_ok" == 1 ]]; then
    say "building oc in a golang container"
    make -C "$repo" docker-build
  else
    die "building from source needs Go or Docker"
  fi
  install -m 0755 "$repo/bin/oc" "$dest"
}

main "$@"

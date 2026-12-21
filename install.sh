#!/usr/bin/env bash
# Gets the OpenCode sandbox wrapper `ocbox` (download or build) and runs
# `ocbox setup`, which installs it into ~/.local/bin – like install.cmd on Windows.
# Run it inside WSL2 (Docker Desktop with WSL integration enabled) or on Linux.
#
# For your team: CI publishes this script next to the binaries (any static
# file hosting: Nexus/Artifactory raw repo, GitLab generic packages, S3,
# GitHub Releases, ...) and fills in the download URL. Then:
#
#   curl -fsSL https://files.example.internal/opencode-sandbox/install.sh | bash
#   curl -fsSL https://github.com/<owner>/<repo>/releases/latest/download/install.sh | bash
#
# Running it again updates ocbox to the latest published version.
#
# From a repo checkout (development) it builds ocbox from source instead:
#   ./install.sh            (needs Go, or Docker for a golang container)
#
# Environment:
#   OCBOX_DOWNLOAD_URL   where ocbox-linux-<arch> + SHA256SUMS are (set by CI)
#   OCBOX_INSTALL_DIR    install directory (default ~/.local/bin)
#
# Options (like install.cmd):
#   --no-pull         do not pull the sandbox images
#                     (piped: curl … | bash -s -- --no-pull)
set -euo pipefail

# CI replaces this placeholder when it publishes the script.
OCBOX_DOWNLOAD_URL="${OCBOX_DOWNLOAD_URL:-__OCBOX_DOWNLOAD_URL__}"

say()  { printf '\033[1m==>\033[0m %s\n' "$*"; }
die()  { printf '\033[31merror:\033[0m %s\n' "$*" >&2; exit 1; }

# The whole script is a function that runs only after it was downloaded
# completely – a cut-off download via `curl | bash` cannot run half a script.
main() {
  [[ "$(uname -s)" == Linux ]] || die "run this inside WSL2 or on Linux (found $(uname -s))"

  local arch
  case "$(uname -m)" in
    x86_64|amd64)  arch=amd64 ;;
    aarch64|arm64) arch=arm64 ;;
    *) die "unsupported CPU architecture $(uname -m)" ;;
  esac

  # repo checkout? (not the case for `curl | bash`)
  local repo=""
  if [[ -n "${BASH_SOURCE[0]:-}" && -f "${BASH_SOURCE[0]}" ]]; then
    repo="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
    [[ -f "$repo/cmd/ocbox/main.go" ]] || repo=""
  fi

  local bin
  # (the placeholder is spelled in two parts here, so CI's sed leaves it alone)
  if [[ -n "$OCBOX_DOWNLOAD_URL" && "$OCBOX_DOWNLOAD_URL" != "__OCBOX_""DOWNLOAD_URL__" ]]; then
    install_download "$arch"
    bin="$OCBOX_TMP/ocbox-linux-$arch"
  elif [[ -n "$repo" ]]; then
    install_build "$repo"
    bin="$repo/bin/ocbox"
  else
    die "no download URL configured – use the install.sh published by your CI, set OCBOX_DOWNLOAD_URL, or run it from a repo checkout"
  fi

  "$bin" version >/dev/null || die "the binary does not run: $bin (permission denied? The file system may be mounted noexec: set TMPDIR to another directory and run this again)"

  # the rest is the same on every platform: ocbox setup copies ocbox to
  # ~/.local/bin (OCBOX_INSTALL_DIR), creates the config, pulls the images
  local args=() a
  for a in "$@"; do
    case "$a" in
      --no-pull) args+=(--no-pull) ;;
      *) die "unknown option $a (install.sh [--no-pull])" ;;
    esac
  done
  # with `curl ... | bash` stdin is the pipe with this script: give setup the
  # terminal, so that it can ask for the API key
  if [ -t 1 ] && { : </dev/tty; } 2>/dev/null; then
    "$bin" setup "${args[@]}" </dev/tty
  else
    "$bin" setup "${args[@]}"
  fi
}

install_download() {
  local arch=$1
  command -v curl >/dev/null || die "curl not found"
  command -v sha256sum >/dev/null || die "sha256sum not found"
  # global (not local): the EXIT trap runs after this function has returned
  OCBOX_TMP="$(mktemp -d)"
  trap 'rm -r -f -- "$OCBOX_TMP"' EXIT
  local tmp=$OCBOX_TMP
  say "downloading ocbox ($arch) from ${OCBOX_DOWNLOAD_URL%/}"
  curl -fsSL "${OCBOX_DOWNLOAD_URL%/}/ocbox-linux-$arch" -o "$tmp/ocbox-linux-$arch" || die "download failed"
  curl -fsSL "${OCBOX_DOWNLOAD_URL%/}/SHA256SUMS" -o "$tmp/SHA256SUMS" || die "download of SHA256SUMS failed"
  (cd "$tmp" && grep " ocbox-linux-$arch\$" SHA256SUMS | sha256sum -c --quiet -) || die "checksum mismatch"
  chmod 0755 "$tmp/ocbox-linux-$arch"
}

install_build() {
  local repo=$1
  if command -v go >/dev/null; then
    say "building ocbox with local Go"
    make -C "$repo" build
  elif command -v docker >/dev/null && docker info >/dev/null 2>&1; then
    say "building ocbox in a golang container"
    make -C "$repo" docker-build
  else
    die "building from source needs Go or a running Docker"
  fi
}

main "$@"

#!/bin/sh
# Entrypoint of the OpenCode sandbox container.
# HOME is a bind mount from the host (persistent caches + OpenCode state).
set -e
/bin/mkdir -p "$HOME/.config/opencode" "$HOME/.local/share" "$HOME/.local/state" "$HOME/.cache" 2>/dev/null || true
exec "$@"

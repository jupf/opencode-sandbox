#!/bin/sh
# Makes the browsers of the image usable for the Playwright MCP server.
#
#   link-browsers.sh <playwright-core/browsers.json> <PLAYWRIGHT_BROWSERS_PATH>
#
# Playwright looks for <name>-<revision> of its own browsers.json. Chromium
# comes from the Playwright image (playwright-src in image/Dockerfile), the
# MCP server from package-lock.json; Dependabot updates the two separately.
# If a revision is missing, the browser of the image is linked under the
# expected name (Chromium speaks CDP to slightly newer and older Playwright
# versions) and the build prints a warning: then update the other one too.
set -eu
json=$1
dir=$2
for name in chromium chromium-headless-shell ffmpeg; do
  rev=$(jq -r --arg n "$name" '.browsers[] | select(.name == $n) | .revision' "$json")
  [ -n "$rev" ] || { echo "link-browsers: $name not in $json" >&2; exit 1; }
  want=$(printf '%s' "$name" | tr '-' '_')-$rev
  [ -d "$dir/$want" ] && continue
  have=$(find "$dir" -mindepth 1 -maxdepth 1 -type d -name "$(printf '%s' "$name" | tr '-' '_')-*" | sort | tail -n 1)
  [ -n "$have" ] || { echo "link-browsers: no $name in $dir" >&2; exit 1; }
  echo "WARNING: Playwright MCP expects $want, the Playwright image has $(basename "$have")." >&2
  echo "WARNING: Update image/browser/package-lock.json and playwright-src in image/Dockerfile together." >&2
  ln -s "$(basename "$have")" "$dir/$want"
done

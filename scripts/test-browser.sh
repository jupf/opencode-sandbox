#!/bin/sh
# Checks the browser variant: Playwright MCP opens a page with the Chromium of
# the image. Dependabot updates the two separately, and link-browsers.sh links
# a Chromium of another revision under the expected name: only a page that
# opens shows that they still work together.
#
#   scripts/test-browser.sh <image>     e.g. opencode-sandbox:browser
#
# With the limits of a session (BuildRunArgs in internal/oc/sandbox.go) and
# without a network.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
exec docker run --rm --init --network none --cap-drop ALL --security-opt no-new-privileges \
  --user 1000:1000 --read-only --tmpfs /tmp:exec,mode=1777 --tmpfs /home/dev:mode=1777 -e HOME=/home/dev \
  -v "$here/test-browser.mjs:/test-browser.mjs:ro" --entrypoint node "$1" /test-browser.mjs

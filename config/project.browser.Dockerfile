# check=skip=InvalidDefaultArgInFrom
# Project image: builds on the sandbox image of the variant in config.
# `ocbox` builds it on the first start and again only after a change here (or
# a new base image), and asks you before every build of a changed version.
#
# - The build runs as root; the session later runs as your user anyway.
# - Build context is this .sandbox/ folder (without config and allowlist.txt).
# - Downloads during the build do NOT go through the sandbox allowlist.
# - ocbox puts its OpenCode policy, entrypoint and command back on top, so
#   there is no point in changing /etc/opencode, ENTRYPOINT or CMD here.
ARG OCBOX_BASE

# Playwright version of the project's own end-to-end tests
# Every Playwright version needs its own Chromium build. The browser image
# only has the one of its Playwright MCP server. For another version, remove
# the "# " of the three lines below and of the COPY line at the end, and set
# the version of @playwright/test (or playwright) from the project's
# lockfile. Chromium and ffmpeg of the official Playwright image of that
# version are then put next to the image's own.
# Optional: pin the image by digest (…-noble@sha256:…).
# ARG PLAYWRIGHT_VERSION=1.66.0
# FROM mcr.microsoft.com/playwright:v${PLAYWRIGHT_VERSION}-noble AS playwright
# RUN rm -rf /ms-playwright/firefox-* /ms-playwright/webkit-*

FROM ${OCBOX_BASE}

# COPY --from=playwright /ms-playwright/ /ms-playwright/

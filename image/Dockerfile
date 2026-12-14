# syntax=docker/dockerfile:1.7@sha256:a57df69d0ea827fb7266491f2813635de6f17269be881f696fbfdf2d83dda33e
#
# OpenCode sandbox image.
#
# Build targets (variants):
#   base    OpenCode + git, ripgrep, jq, Python 3 (pip, venv, uv), psql, sqlcmd
#   node    base + Node.js LTS (TypeScript/HTML/JS projects)
#   java    base + Temurin JDK + Maven (Java/Kotlin, Gradle via wrapper)
#   dotnet  base + .NET SDK (C#)
#   full    base, node, java, dotnet together
#   browser node + Chromium + Playwright MCP (the agent tests web apps,
#           also dev servers on localhost in the sandbox; records videos)
#
# Example:
#   docker build --target full -t opencode-sandbox:full image/

# Base images are pinned by digest (tag@sha256:...): a tag that is moved or
# overwritten upstream does not change the build. Dependabot proposes new
# digests and versions as pull requests (see .github/dependabot.yml).

# The OpenCode release. Declared before the first FROM so that both the
# download stage and the label of the image (ocbox version) see it; its
# hashes are in the download stage.
ARG OPENCODE_VERSION=2.5.0

# --- toolchain sources (only used to COPY binaries from) --------------------
FROM node:24-trixie-slim@sha256:dba4ec110a0d6a2f5c030319586a231e634325e344b80577e25f9cbf303aa6f7 AS node-src
FROM eclipse-temurin:21-jdk@sha256:a23dfdaf46f0fed2a5332565fe504fc02cfe0149ca68f6a58722ab96020cf68d AS java-src
FROM mcr.microsoft.com/dotnet/sdk:10.0@sha256:aff8e56307cc2389d1b07d60a2d9512402361d445be6e24630e1edf89ae50bcd AS dotnet-src
# Chromium + ffmpeg (video) of the official Playwright image. Its version
# should be the playwright-core version in image/browser/package-lock.json
# (see the browser stage).
FROM mcr.microsoft.com/playwright:v1.66.0-noble@sha256:34fd38488e4367bb217f88795119f8f07eb2822ee8684d7f24d3430945319bbe AS playwright-src
FROM ghcr.io/astral-sh/uv:0.13.15@sha256:9e1afff0fa28872489c48436636abdb8b81f1a7cb4ad2052e73cb28b834f0027 AS uv-src

# --- download + verify the OpenCode binary ----------------------------------
FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0 AS opencode-dl
# Downloads are checked against hashes pinned HERE, not against a checksum
# file from the same server as the download (that only catches broken
# downloads, not a replaced release). Changing a version means changing its
# hashes: sha256sum of the files from the release page.
ARG OPENCODE_VERSION
ARG OPENCODE_SHA256_AMD64=2f98ccdfaeb230b02cefc2088cf550bd35bc4e25118d1e4def4da953acd3e128
ARG OPENCODE_SHA256_ARM64=23ca0076a63c187405eb16a659cb4de319200b16d022915baa84fda5f759836c
ARG SQLCMD_VERSION=1.11.0
ARG SQLCMD_SHA256_AMD64=2e41111d2e00782d50b9f8887bf603890af1e85e308708703e4ce27dc3c410e7
ARG SQLCMD_SHA256_ARM64=9e8540e7d8e6d9941a73846b7cf9bbbe20d20b2abb9b0f0fa43fdc35ea9f157f
ARG TARGETARCH
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl bzip2 \
    && rm -rf /var/lib/apt/lists/*
RUN set -eu; \
    case "${TARGETARCH:-amd64}" in \
      amd64) arch=x64;   sum="${OPENCODE_SHA256_AMD64}" ;; \
      arm64) arch=arm64; sum="${OPENCODE_SHA256_ARM64}" ;; \
      *) echo "unsupported arch ${TARGETARCH}"; exit 1 ;; esac; \
    file="opencode-linux-${arch}.tar.gz"; \
    cd /tmp; \
    curl -fsSLO "https://github.com/anomalyco/opencode/releases/download/v${OPENCODE_VERSION}/${file}"; \
    echo "${sum}  ${file}" | sha256sum -c -; \
    mkdir -p /out && tar -xzf "${file}" -C /out && chmod 0755 /out/opencode
RUN set -eu; \
    case "${TARGETARCH:-amd64}" in \
      amd64) a=amd64; sum="${SQLCMD_SHA256_AMD64}" ;; \
      arm64) a=arm64; sum="${SQLCMD_SHA256_ARM64}" ;; \
      *) echo "unsupported arch ${TARGETARCH}"; exit 1 ;; esac; \
    file="sqlcmd-linux-${a}.tar.bz2"; \
    cd /tmp; \
    curl -fsSLO "https://github.com/microsoft/go-sqlcmd/releases/download/v${SQLCMD_VERSION}/${file}"; \
    echo "${sum}  ${file}" | sha256sum -c -; \
    tar -xjf "${file}" -C /out sqlcmd

# --- base --------------------------------------------------------------------
FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0 AS base
ARG OPENCODE_VERSION
LABEL ocbox-opencode-version="${OPENCODE_VERSION}"

RUN apt-get update && apt-get install -y --no-install-recommends \
        bash ca-certificates curl git git-lfs jq less make patch procps \
        ripgrep fd-find tree unzip zip xz-utils bzip2 file tini \
        python3 python3-venv python3-pip python3-dev python-is-python3 build-essential \
        postgresql-client \
    && ln -s /usr/bin/fdfind /usr/local/bin/fd \
    && rm -rf /var/lib/apt/lists/*

# Corporate root CA(s), e.g. of a TLS-inspecting firewall or proxy: drop
# *.crt files into image/certs/ before building.
# The TLS-inspecting firewall re-signs everything, so every TLS client in the
# container needs to trust it.
COPY certs/ /usr/local/share/ca-certificates/corp/
RUN find /usr/local/share/ca-certificates/corp -type f ! -name '*.crt' -delete; \
    update-ca-certificates

COPY --from=opencode-dl /out/opencode /usr/local/bin/opencode
COPY --from=opencode-dl /out/sqlcmd   /usr/local/bin/sqlcmd
COPY --from=uv-src /uv /uvx /usr/local/bin/

# Managed (system) OpenCode config: highest precedence, cannot be overridden
# by user or project config. Holds the sandbox-relevant rules only.
# The provider (your own LLM server) is fixed here, the URL comes from the build.
ARG LLM_BASE_URL=https://llm.example.internal/v1
# API of that server: openai (chat completions) or anthropic (Messages API,
# with prompt caching)
ARG LLM_API=openai
# display name of the provider in OpenCode (no " \ # &)
ARG LLM_PROVIDER_NAME="Self-hosted LLM"
# models: opencode/models.jsonc (or the example), default key (see set-models.sh)
ARG LLM_DEFAULT_MODEL=
COPY opencode/managed.jsonc /etc/opencode/opencode.jsonc
COPY opencode/skills/ /etc/opencode/skills/
COPY opencode/set-models.sh opencode/models*.jsonc /tmp/models/
RUN case "$LLM_BASE_URL" in http://*|https://*) ;; *) echo "LLM_BASE_URL must be an http(s) URL"; exit 1 ;; esac; \
    case "$LLM_API" in openai|anthropic) ;; *) echo "LLM_API must be openai or anthropic"; exit 1 ;; esac; \
    case "$LLM_BASE_URL" in *[\"\\\#\&[:space:]]*) echo "LLM_BASE_URL: contains \" \\ # & or whitespace"; exit 1 ;; esac; \
    case "$LLM_PROVIDER_NAME" in ""|*[\"\\\#\&]*) echo "LLM_PROVIDER_NAME: empty or contains \" \\ # &"; exit 1 ;; esac; \
    sed -i "s#__LLM_BASE_URL__#${LLM_BASE_URL}#; s#__LLM_PROVIDER_NAME__#${LLM_PROVIDER_NAME}#; s#__LLM_PACKAGE__#@opencode/ai/providers/${LLM_API}-compatible#" /etc/opencode/opencode.jsonc; \
    sh /tmp/models/set-models.sh /etc/opencode/opencode.jsonc /tmp/models || exit 1; rm -r /tmp/models; \
    ! grep -q '__[A-Z_]*__' /etc/opencode/opencode.jsonc
COPY entrypoint.sh /usr/local/bin/ocbox-entrypoint
COPY gitconfig /etc/gitconfig

ENV HOME=/home/dev \
    SANDBOX=opencode \
    # all TLS stacks: use the system bundle (contains the corporate CA)
    SSL_CERT_FILE=/etc/ssl/certs/ca-certificates.crt \
    NODE_EXTRA_CA_CERTS=/etc/ssl/certs/ca-certificates.crt \
    REQUESTS_CA_BUNDLE=/etc/ssl/certs/ca-certificates.crt \
    PIP_CERT=/etc/ssl/certs/ca-certificates.crt \
    # Python: a plain `pip install x` goes to ~/.local (persistent sandbox
    # home) instead of failing with PEP 668; the system site-packages are
    # read-only anyway. Projects should still use a venv / uv.
    PIP_BREAK_SYSTEM_PACKAGES=1 \
    PATH=/home/dev/.local/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin \
    # uv: use the image's Python, never download interpreters (GitHub is not
    # on the allowlist)
    UV_PYTHON_DOWNLOADS=never \
    UV_PYTHON_PREFERENCE=only-system \
    UV_LINK_MODE=copy \
    # OpenCode: no update checks, no models.dev download (blocked anyway)
    OPENCODE_DISABLE_AUTOUPDATE=1 \
    OPENCODE_DISABLE_MODELS_FETCH=1 \
    OPENCODE_DISABLE_FREE_MODELS=1 \
    # telemetry off for common tools
    DOTNET_CLI_TELEMETRY_OPTOUT=1 \
    DOTNET_NOLOGO=1 \
    NEXT_TELEMETRY_DISABLED=1 \
    GRADLE_USER_HOME=/home/dev/.gradle

# The sandbox user: uid/gid 1000 "dev" (Windows / Docker Desktop always runs
# the session as 1000:1000; on Linux ocbox uses the host uid, which has a name
# here only if it is 1000).
# HOME is replaced at runtime, one per project: a directory on Linux, the volume
# ocbox-home-<project> on Windows. A new volume is filled from here, so the
# dirs the sandbox user writes to exist and belong to dev (the opencode.jsonc
# mount below .config/opencode would otherwise create it owned by root).
RUN groupadd --gid 1000 dev \
    && useradd --uid 1000 --gid 1000 --home-dir /home/dev --no-create-home --shell /bin/bash dev \
    && mkdir -p /home/dev/.config/opencode /home/dev/.local/share /home/dev/.cache \
    && chown -R dev:dev /home/dev && chmod 1777 /home/dev

WORKDIR /home/dev
ENTRYPOINT ["/usr/bin/tini", "--", "/usr/local/bin/ocbox-entrypoint"]
CMD ["/usr/local/bin/opencode", "--standalone"]

# Variants: the tool checks run as root with HOME=/home/dev and may leave
# files there; chown keeps a new home volume (Windows) writable for dev.

# --- node --------------------------------------------------------------------
FROM base AS node
COPY --from=node-src /usr/local/bin/node /usr/local/bin/node
COPY --from=node-src /usr/local/lib/node_modules /usr/local/lib/node_modules
RUN ln -s ../lib/node_modules/npm/bin/npm-cli.js /usr/local/bin/npm \
    && ln -s ../lib/node_modules/npm/bin/npx-cli.js /usr/local/bin/npx \
    && ln -s ../lib/node_modules/corepack/dist/corepack.js /usr/local/bin/corepack \
    && corepack enable --install-directory /usr/local/bin pnpm yarn \
    && node --version && npm --version \
    && chown -R dev:dev /home/dev
ENV COREPACK_ENABLE_DOWNLOAD_PROMPT=0

# --- java --------------------------------------------------------------------
FROM base AS java
ENV JAVA_HOME=/opt/java/openjdk PATH=/opt/java/openjdk/bin:$PATH
COPY --from=java-src /opt/java/openjdk /opt/java/openjdk
RUN apt-get update && apt-get install -y --no-install-recommends maven \
    && rm -rf /var/lib/apt/lists/*
COPY java/import-ca.sh /usr/local/bin/import-ca
COPY java/maven-settings.xml /usr/share/maven/conf/settings.xml
RUN import-ca && java -version \
    && chown -R dev:dev /home/dev

# --- dotnet ------------------------------------------------------------------
FROM base AS dotnet
ENV DOTNET_ROOT=/usr/share/dotnet PATH=/usr/share/dotnet:$PATH
RUN apt-get update && apt-get install -y --no-install-recommends libicu76 \
    && rm -rf /var/lib/apt/lists/*
COPY --from=dotnet-src /usr/share/dotnet /usr/share/dotnet
RUN dotnet --info >/dev/null && dotnet --version \
    && chown -R dev:dev /home/dev

# --- full --------------------------------------------------------------------
FROM base AS full
ENV JAVA_HOME=/opt/java/openjdk DOTNET_ROOT=/usr/share/dotnet \
    PATH=/opt/java/openjdk/bin:/usr/share/dotnet:$PATH \
    COREPACK_ENABLE_DOWNLOAD_PROMPT=0
RUN apt-get update && apt-get install -y --no-install-recommends maven libicu76 \
    && rm -rf /var/lib/apt/lists/*
COPY --from=node /usr/local/bin /usr/local/bin
COPY --from=node /usr/local/lib/node_modules /usr/local/lib/node_modules
COPY --from=java-src /opt/java/openjdk /opt/java/openjdk
COPY --from=dotnet-src /usr/share/dotnet /usr/share/dotnet
COPY java/import-ca.sh /usr/local/bin/import-ca
COPY java/maven-settings.xml /usr/share/maven/conf/settings.xml
RUN import-ca && node --version && java -version && dotnet --version \
    && chown -R dev:dev /home/dev

# --- browser -----------------------------------------------------------------
# Only Chromium and ffmpeg of the Playwright image (no Firefox/WebKit).
FROM playwright-src AS playwright-browsers
RUN rm -rf /ms-playwright/firefox-* /ms-playwright/webkit-*

# Chromium runs in the sandbox itself, so it reaches dev servers on localhost
# and, like curl, everything else only through the proxy allowlist.
FROM node AS browser
ENV PLAYWRIGHT_BROWSERS_PATH=/ms-playwright \
    PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1
COPY --from=playwright-browsers /ms-playwright /ms-playwright
COPY browser/package.json browser/package-lock.json /opt/playwright-mcp/
COPY browser/link-browsers.sh /tmp/link-browsers.sh
RUN cd /opt/playwright-mcp \
    && npm ci --omit=dev --ignore-scripts --no-audit --no-fund \
    && ln -s /opt/playwright-mcp/node_modules/.bin/playwright-mcp /usr/local/bin/playwright-mcp \
    && apt-get update \
    && node node_modules/playwright-core/cli.js install-deps chromium \
    && apt-get install -y --no-install-recommends fonts-noto-color-emoji \
    && rm -rf /var/lib/apt/lists/* \
    && sh /tmp/link-browsers.sh /opt/playwright-mcp/node_modules/playwright-core/browsers.json /ms-playwright \
    && rm /tmp/link-browsers.sh \
    && sed -i 's#"disabled": true, // >>> browser#"disabled": false,#' /etc/opencode/opencode.jsonc \
    && grep -q '"disabled": false,' /etc/opencode/opencode.jsonc \
    && playwright-mcp --version \
    && chown -R dev:dev /home/dev

---
name: sandbox-image
description: Draft a project image for this sandbox (.sandbox/Dockerfile on top of a variant), the project's variant or the hosts it needs (.sandbox/allowlist.txt). You cannot write .sandbox/ itself; you write a draft in .sandbox/draft/ and the user takes it over with `ocbox project apply`. Load it when the project needs system packages, tools, another language version or network hosts the sandbox does not have.
---

# Project image, variant and hosts as a draft

The basics about the sandbox are in the skill `sandbox`. This skill is in English, but answer in the language the user writes in.

## First check whether an image is needed

1. **Another variant:** `base`, `node`, `java`, `dotnet`, `full`, `browser` (Node.js with Chromium and Playwright MCP). If one of them is enough, `variant=<name>` in `config` is all you need.
2. **Only a host is missing:** Then an entry in `allowlist.txt` is enough, or `ocbox allow <host>` by the user.
3. **Project dependencies** (npm, pip/uv, Maven, NuGet) are installed by the project itself, in the project folder or in the home. That needs no image.
4. An **image** is needed for system packages (`apt`), tools outside the package managers or another version of a language or an SDK.

## How it works

- `.sandbox/` in the project is **read-only** for you. First read what is already there: `Dockerfile`, `config`, `allowlist.txt` and files that the Dockerfile copies. If you do not see `.sandbox/`, the session was started in a subfolder. Then ask the user to start `ocbox` in the project root.
- Write your changes to **`.sandbox/draft/`**, with the same paths as in `.sandbox/`. Put only the files there that are new or should change, each with its **full content** (no patch). You cannot delete anything through the draft. Symlinks are not allowed. `build.log` and `.gitignore` in `draft/` belong to `ocbox`, do not touch them.
- Then tell the user to run **`ocbox project apply` in the project folder on the host**. `ocbox` shows all changes as a diff, asks once and then applies everything. The hosts from the `allowlist.txt` of the draft are allowed for the project, and the image is built at once. After that, the draft is empty.
- The output of the build is then in **`.sandbox/draft/build.log`**. The last line begins with `RESULT:` and says whether the build worked. Read it when the user gets back to you.
- **The build failed:** The files have been copied to `.sandbox/` all the same. Copy the file in question from `.sandbox/` to `.sandbox/draft/`, correct it there and ask for `ocbox project apply` again.
- **The new image applies only from the next start on.** Your running session still has the old one. The user ends OpenCode and starts `ocbox` again (`ocbox -- -c` continues the session).
- You cannot build or test it yourself, there is no Docker in the sandbox. So write carefully and use package names you know for sure. If in doubt, look them up with `research_fetch` (the user has to approve every URL).

## The files

**`Dockerfile`** always builds on top of the image of the variant:

```dockerfile
# check=skip=InvalidDefaultArgInFrom
ARG OCBOX_BASE
FROM ${OCBOX_BASE}

RUN apt-get update && apt-get install -y --no-install-recommends \
        graphviz \
    && rm -rf /var/lib/apt/lists/*
```

- Keep `ARG OCBOX_BASE` and `FROM ${OCBOX_BASE}`. `ocbox` puts the image of the variant from `config` there. The base image is Debian (trixie).
- The build runs as root. The session later runs as a normal user (UID 1000 or the user's own UID) with the home `/home/dev`. So install system-wide (`/usr/local`, `/opt`) and not to `/root` or `/home/dev`, because the home is replaced at runtime.
- The build context is `.sandbox/` without `config`, `allowlist.txt` and `draft/`. So put files for `COPY` into `.sandbox/draft/<path>` and copy them with `COPY <path> /target`.
- Downloads during the build do **not** go through the allowlist but directly through the user's Docker engine. Download only from official sources, with a fixed version and, where possible, with a checksum (`sha256sum -c`). No secrets in the image.
- After the build, `ocbox` restores `/etc/opencode`, `opencode`, `ENTRYPOINT` and `CMD`. Changes to them have no effect, so do not try.
- Combine `apt-get update` and `install` in one `RUN` and clean up `/var/lib/apt/lists`.
- Set `ENV` for tools that are not in `/usr/local/bin` (e.g. `ENV PATH=/opt/tool/bin:$PATH`).
- `ocbox` ignores a Dockerfile with only `ARG`, `FROM` and comments and uses the image of the variant.

**Playwright version** (only the variant `browser`): The project's own end-to-end tests need the Chromium build of their Playwright version. The template of `ocbox project init browser` has a commented-out block for this. Uncommented, it looks like this:

```dockerfile
# check=skip=InvalidDefaultArgInFrom
ARG OCBOX_BASE
ARG PLAYWRIGHT_VERSION=1.66.0
FROM mcr.microsoft.com/playwright:v${PLAYWRIGHT_VERSION}-noble AS playwright
RUN rm -rf /ms-playwright/firefox-* /ms-playwright/webkit-*

FROM ${OCBOX_BASE}
COPY --from=playwright /ms-playwright/ /ms-playwright/
```

- The version is exactly the one of `@playwright/test` (or `playwright`) in the lockfile of the project (`package-lock.json`, `pnpm-lock.yaml`, `yarn.lock`), not the range from `package.json`.
- The Chromium of the image stays next to it, the browser tools keep working.
- If the project changes its Playwright version, write a new draft with the new version.

**`config`** (not in the build context):

```
variant=java
```

**`allowlist.txt`** is the list of the hosts that the project needs for programs in the sandbox, one line per host. The package registries belong here, too (`registry.npmjs.org`, `pypi.org` and `files.pythonhosted.org`, `repo.maven.apache.org`, `api.nuget.org`, …): none is allowed by default, and the template of `ocbox project init` names them only as comments. Install packages that the project always needs in the `Dockerfile`, because what is installed in a session is gone with it. Enter a registry only if the project really needs it during the session. `#` starts a comment. `.example.com` includes subdomains, `host:4000` allows only this port, without a port 80 and 443 apply. `ocbox` does not take entries from the file that open more than one host: a whole top-level domain (`.com`), a network larger than /16, a name without a dot, `localhost` and `host.docker.internal`. The build itself does not need any of this, only the session does.

## What you tell the user

Sum up briefly what is in the draft and why. Then name the step, in the user's language: "Please run `ocbox project apply` in the project folder and check the diff. Then restart `ocbox`."

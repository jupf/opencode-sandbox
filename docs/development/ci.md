# Publishing with CI

How a team build gets to the users is described under [Installation](../getting-started/installation.md).
This page describes how it is made.

In `ci/` there are three examples that do the same: test and build `ocbox`, build and push the images, publish the binary and the installers.

| Example | Images | Binary + installers | Address of the installer (Windows: `install.cmd` from the same place) |
|---|---|---|---|
| `ci/github-actions.example.yml` | ghcr.io | GitHub Release | `https://github.com/<owner>/<repo>/releases/latest/download/install.sh` |
| `ci/gitlab-ci.example.yml` | any registry (GitLab, Harbor, Nexus, Artifactory, …) | download location with HTTP PUT (for example Nexus Raw, Artifactory Generic) | `<FILES_URL>/opencode-sandbox/install.sh` |
| `ci/Jenkinsfile.example` | like GitLab, with a smoke test | like GitLab | like GitLab |

This is what happens:

- The binaries `ocbox-linux-amd64`, `ocbox-linux-arm64`, `ocbox-windows-amd64.exe` and `ocbox-windows-arm64.exe` plus `SHA256SUMS` are published (`…/ocbox/<version>/` and `…/ocbox/latest/`).
- The download URL is inserted into `install.sh` and `install.cmd` (placeholder `__OCBOX_DOWNLOAD_URL__`, `make installers OCBOX_DOWNLOAD_URL=<url>`).
    The same URL goes into the binary at build time (`make dist OCBOX_DOWNLOAD_URL=<url>`, variable `DownloadURL`), so that `ocbox update` knows where to get the newest release.
    It must be `https://` and point to the folder of the newest release (`…/latest/`).
- The registry address goes into the binary as `OCBOX_DEFAULT_REGISTRY`, so `ocbox pull` needs no settings.
- A release is made from a git tag `vX.Y.Z`.
    Only then are the binary and the installers published, and the images also get the version as a tag and as the label `ocbox-version`.
    At the very end, the proxy image of the release gets the tag `release`.
    By this, an older `ocbox` recognizes that there is a newer one.
    A run without such a tag pushes only the moving tags (`<variant>`, `latest`), see [Image tags and registry](wrapper.md#image-tags-and-registry).
- LLM API, LLM URL and default model (`LLM_API`, `LLM_BASE_URL`, `LLM_DEFAULT_MODEL`, the same names as in `build.conf`, optionally `LLM_SERVER_TOOLS`, `LLM_STRICT` and `NETWORK_POOL`), the models (`MODELS_JSONC`, content of `models.jsonc`), the CA and the team's hosts for the allowlist get into the images from CI variables or secrets.

The download location should be readable without a login, otherwise the `curl` command does not work.
The registry may require a login, then run `docker login <registry>` before `ocbox pull`.

Raw URLs from a private git repo (GitHub, GitLab) deliver a login page instead of the script without a token.
That is why the examples publish the installer as a file.
It also works by hand without CI: `make dist`, put `dist/*` somewhere and start the installer with `OCBOX_DOWNLOAD_URL=<url> bash install.sh`, or `set OCBOX_DOWNLOAD_URL=<url>` and `install.cmd`.

**Careful with public registries:** The images contain the LLM URL (gateway) and the allowlist of the team.
For internal setups, keep the packages private or use your own registry.

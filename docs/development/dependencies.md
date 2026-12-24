# Dependencies and Dependabot

Everything that gets into the image or into CI from outside is entered with a fixed version:

| What | Where | Pin |
|---|---|---|
| Base images (Debian, Node, Temurin, .NET, uv, Playwright, Python, Alpine) | `image/Dockerfile`, `fetch/Dockerfile`, `proxy/Dockerfile`, `llm/Dockerfile` | `tag@sha256:…` |
| Playwright MCP (variant `browser`) | `image/browser/package.json`, `package-lock.json` | exact version, lock file with integrity hashes |
| Tool images: `golang` (build container for `ocbox`), gitleaks, ruff, `docker` (for the GitLab example) | `tools/Dockerfile` | `tag@sha256:…` |
| staticcheck | `Makefile` (`STATICCHECK_VERSION`) | version, whose content Go's checksum database vouches for |
| GitHub Actions | `.github/workflows/` | commit SHA, version as a comment |
| Actions and images of the CI examples | `ci/` | the same pins as above, copied by `scripts/update-pins.sh` |
| OpenCode, `sqlcmd` | `image/Dockerfile` | version + SHA256 per architecture |
| Python packages of the fetcher | `fetch/requirements.txt` (lock file for `fetch/requirements.in`) | exact version with SHA256 hashes, also of the indirect packages |
| Zensical (builds this documentation) | `tools/docs/requirements.txt` (lock file for `requirements.in` next to it) | exact version with SHA256 hashes, also of the indirect packages |
| Go | `go.mod`, `llm/go.mod` | Go version (no modules except the standard library) |
| The settings of LiteLLM that the LLM gateway rejects | `llm/litellm-fields.txt` | version of LiteLLM and SHA256 of its wheel in the head of the file |

`tools/Dockerfile` is never built.
It collects the images that run outside the image builds, so that Dependabot and `scripts/update-pins.sh` find them like the base images.
`Makefile` (`GO_IMAGE`), `install.cmd`, CI and the pre-commit hook read the image from there by name (`FROM <image> AS go` or `AS gitleaks`), and so does the Jenkins example.
A new tool image is added as a further `FROM` line.

## Updates with Dependabot

[Dependabot](https://docs.github.com/en/code-security/dependabot) keeps this current, the configuration is in `.github/dependabot.yml`.
It is built into GitHub, runs daily and proposes updates as pull requests that go through CI:

- **No automerge.** Every pull request is merged by hand, also those that only change a digest.
- **Cooldown of 3 days:** An update appears only when the new version has been published for three days.
    A compromised tag is usually noticed before that and withdrawn.
    Security updates from Dependabot come without a waiting time.
    For an image, Dependabot asks the registry for the date of publication, and only Docker Hub names one.
    The images of other registries are therefore left out here, see [Images of other registries](#images-of-other-registries).
    If Docker Hub gives no date for a tag, the pull request starts with the warning `Cooldown could not be applied`, and the three days are waited out by hand before the merge.
- **Grouped:** One pull request per ecosystem and directory (actions, Docker per Dockerfile, pip, npm), not per package.
- **No major jumps of the toolchains:** Node and Temurin stay on their LTS line; otherwise Dependabot would also propose versions in between (Node 25, Java 24).
    The switch to the next LTS is done by hand (tag and digest in `image/Dockerfile`).
    The same goes for `mcp` 2.x, which needs a migration of the fetcher (`FastMCP` is called `MCPServer` there).
    Python in the image of the fetcher stays on its line as well, see [Python packages of the fetcher](#python-packages-of-the-fetcher).
- The `# syntax=` line in `image/Dockerfile` remains manual work.

## Python packages of the fetcher

`fetch/requirements.in` names the direct packages as ranges, `fetch/requirements.txt` is the lock file for it (from `pip-compile`): every package with its exact version and hashes, also the indirect ones.

- The image installs only from the lock file (`pip install --require-hashes --only-binary :all:`).
    A package with different content, one without a hash and one that is missing in the lock file abort the build.
    Only ready-made wheels are permitted, so no setup script of a package runs during the build.
- Dependabot updates the lock file, also the indirect packages (`allow: dependency-type: all`).
    It changes a range in `requirements.in` only when a version outside of it appears.
- After a change to `requirements.in` by hand: `make fetch-lock`.
    That runs in the Python image of the fetcher (so it needs Docker), takes only versions that have been published for three days, like Dependabot, and leaves versions that still fit.
    CI installs like the image and checks that the lock file matches `requirements.in`.
- The Python version is in three places that must match: base image in `fetch/Dockerfile`, head of the lock file, `python-version` in `.github/workflows/ci.yml`.
    `TestFetcherPythonIsTheSameEverywhere` compares them.
    Dependabot would change only the first, which is why it may update the digest of the image but not move it to a new line of Python (3.14, 3.15).
    The switch is done by hand: change the three places, then run `make fetch-lock`.

## Playwright

Chromium comes from `mcr.microsoft.com/playwright` (`playwright-src` in `image/Dockerfile`), the MCP server from `image/browser/package-lock.json`.
Both should have the same Playwright version (the MCP server depends on an alpha version whose Chromium revision is usually the same).
The image comes in the pull request of the workflow `update-pins`, the MCP server in one of Dependabot, so merge both together.
If the revisions do not match, the build warns (`image/browser/link-browsers.sh`) and takes the Chromium that is there.
Whether that works is shown by `scripts/test-browser.sh` in CI: there the MCP server opens a page with the Chromium of the image.

## Images of other registries

Only Docker Hub tells Dependabot when a tag was pushed.
For the images of `mcr.microsoft.com` (.NET, Playwright) and `ghcr.io` (uv, gitleaks, ruff), its cooldown would not apply.
Dependabot leaves them out (an `ignore` entry without `update-types` in `.github/dependabot.yml`), and the workflow `update-pins` updates them with `scripts/update-pins.sh`, see the next section for how its pull request comes.

- These registries give the script no date either, so it keeps its own.
    The workflow asks every morning which digest each tag shows, and notes the time at which it first saw this digest under this tag.
    The notes are the file `seen` on the branch `pins/seen`, which the workflow overwrites.
- A tag is taken when it has shown the same digest for three days.
    A tag that is pushed again starts to wait again.
    The days count from the run that first saw the digest, so without the branch every image waits three days from the next run.
- Among the tags with a full version (`0.14.0`, `v1.66.1-noble`), the script takes the highest one that is old enough, has the same text around the version and stays within the current major version.
    It only names a new major version.
- A tag without a full version (`10.0` of .NET) names a line that moves.
    There only the digest changes, and the switch to the next line is done by hand (tag and digest in `image/Dockerfile`).
- The script computes the digest from the manifest that the registry delivers.
    If the registry names a different one or none, it aborts.
- `TestImagesWithoutADateBelongToUpdatePins` compares the `ignore` entries with the Dockerfiles.
    It fails for an image of another registry that Dependabot does not leave out, and for a left-out image that the script does not update.
    The other tests in `scripts/update-pins_test.go` run the script against a local registry.

## OpenCode, `sqlcmd`, the Go version and the CI examples

Dependabot cannot do this, because the SHA256 hashes of the downloads belong to the version in the Dockerfile, because Dependabot does not raise the `go` line and because it does not look for workflows in `ci/`.
The workflow `update-pins` (`.github/workflows/update-pins.yml`) does it with `scripts/update-pins.sh`.
It runs every morning.
On Mondays, or when it is started by hand (Actions › update-pins › Run workflow), it proposes what it found.
On the other days it only notes what the registries show (`scripts/update-pins.sh --seen`).

- It takes the newest release that has been published for three days, is not a pre-release and has the archives for amd64 and arm64, both unchanged for just as long (the files of a release can be replaced), only within the current major version and never an older one.
    It only names a new major version (in the pull request or in the summary of the run), the switch is done by hand.
- It computes the hashes from the downloaded archives, not from a checksum file of the same release.
    If GitHub names a different hash for the file or none, it aborts.
- In the CI examples, it updates the version of OpenCode as well and copies the pins that this repo itself uses: the actions from `.github/workflows/ci.yml`, the images from `tools/Dockerfile`.
- The `go` line of both modules becomes the oldest Go version that still gets security updates (Go supports the two newest minor versions).
    CI tests with exactly this version.
- Changes, also those to the images of other registries, come as one pull request from the branch `pins/update`, an open one is updated as long as nobody else has pushed to the branch.
    Because the pull request comes from the token of the workflow, CI waits for an approval: click "Approve workflows to run" in the pull request, again after every update.
    Before the merge, read the changelog of OpenCode for changes to config, policies, permissions and network.
- For this, "Allow GitHub Actions to create and approve pull requests" must be on in the settings of the repo under Actions › General › Workflow permissions.
- Locally: `scripts/update-pins.sh` in the repo root changes the files and names the changes (needs `curl`, `jq`, GNU `date`).
    It takes an image only when `SEEN_FILE` names a copy of the notes of the workflow (`git show origin/pins/seen:seen > seen`), and brings this file up to date.
    Without it, the script names the tags that wait.

## The list of LiteLLM in the LLM gateway

The LLM gateway rejects the fields through which a request sets the target, the account or the prices of a LiteLLM server, see [LLM gateway](../security/llm-gateway.md#no-server-side-tools).
Their names are in `llm/litellm-fields.txt`, which goes into the gateway.
LiteLLM puts its lists together from several modules when it starts.
`scripts/litellm-fields.py` reads the same lists from the source code in a wheel of LiteLLM, without running any of it, and writes the file with the version and the SHA256 of the wheel in its head.
Neither Dependabot nor `scripts/update-pins.sh` updates it: after a release of LiteLLM that adds fields, download the wheel and run the script, the two commands are in the head of the script.
If a new version writes a list in a way that the script does not know, it stops and names the expression.

## What a review can do

What a review of a digest update can check is limited: the pull request shows only the old and the new digest.
It makes sure that the change happens deliberately and goes through CI, not that the new image is clean.

To look up the digest of a tag by hand: `docker buildx imagetools inspect <image>:<tag>` (line `Digest:`).

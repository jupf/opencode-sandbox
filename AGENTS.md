# Working on this repo

For AI agents and humans who change code or documentation here. This file is the entry point: what there is, how to check it, what belongs to a change. The details are in the documentation under `docs/`, for work on the repo mainly in [Development](docs/development/index.md).

Not to be confused with `image/opencode/AGENTS.md`: that file has the notes for the AI in a sandbox session and goes into the image.

## What this is

`ocbox` starts OpenCode in a Docker container. Only the project folder is mounted, the network is reachable only through an allowlist proxy, a human approves web requests on the host, and the key of the LLM server is only in the gateway. What the sandbox guarantees is in [Guarantees and non-guarantees](docs/security/guarantees.md), how it is built and why is on the pages from [Architecture overview](docs/security/index.md) on. Every change is measured against that.

## The parts

| Folder | What | Language |
|---|---|---|
| `cmd/ocbox`, `internal/oc` | Wrapper `ocbox` on the host, calls the `docker` CLI | Go, standard library only |
| `llm/` | LLM gateway (container `ocbox-llm`), a Go module of its own | Go, standard library only |
| `fetch/` | Fetcher (containers `ocbox-fetch`, `ocbox-fetch-egress`): MCP server for fetching and searching, approval on the host | Python |
| `proxy/` | Squid with an allowlist (container `ocbox-proxy`) | Squid config, shell |
| `image/` | Sandbox image with its variants, managed config and skills of OpenCode | Dockerfile, shell |
| `config/` | Templates for the settings and `.sandbox/`, embedded in the binary | |
| `scripts/` | Tests with real containers, maintenance of the pins with its test | Bash, Go |
| `ci/` | Three CI examples for publishing, they do not run in this repo | |
| `docs/` | The documentation, `zensical.toml` builds the website from it | Markdown |
| `tools/Dockerfile` | Collection of pinned tool images, never built | |

What the parts agree on with each other (names, files, environment variables) is in [Interfaces](docs/development/interfaces.md). If one side of a contract changes, the other side belongs in the same pull request.

Why some things are deliberately the way they are is in [Decisions](docs/development/decisions.md). Look there before you "improve" something.

## Checks

```bash
make vet test          # gofmt, go vet (also for Windows), all Go tests of both modules
make lint              # staticcheck (Go, also for Windows) and ruff (Python, rules in ruff.toml)
make docker-test       # the same without a local Go
make test-race         # with the race detector, as in CI
```

Fetcher (Python version as in `fetch/Dockerfile`):

```bash
python -m venv /tmp/fetch-venv && /tmp/fetch-venv/bin/pip install --require-hashes --only-binary :all: -r fetch/requirements.txt
cd fetch && /tmp/fetch-venv/bin/python -m unittest test_server
```

Shell scripts: `shellcheck -S warning` with the list of files from `.github/workflows/ci.yml`.

Documentation: `make docs` builds the website and aborts on a warning, `make docs-serve` shows it on `http://localhost:8000`. Both need Python ≥ 3.11.

What works only with Docker and a network, and otherwise only shows in CI:

- `scripts/test-isolation.sh`: builds the images, starts real sessions and tries from the inside what must not work (CI job `isolation`, with `--ipv6` in the job `isolation-ipv6`). If you change mounts, networks, images or messages that the script expects, adapt it and look at the job after the push.
- `scripts/test-proxy.sh` (real Squid, needs root), `scripts/test-browser.sh` (variant `browser`).
- Windows code (`*_windows.go`): locally only `GOOS=windows go vet ./...`, the tests run in the CI job `test-windows`.

If no file has changed, do not repeat a green run.

## Rules for the code

- **No third-party Go modules**, in both modules. New Python packages only through `fetch/requirements.in` and `make fetch-lock`.
- **Everything from outside is pinned** (images with a digest, actions with a commit SHA, downloads with a SHA256). A new tool image goes into `tools/Dockerfile` as a `FROM` line.
- **Comments** give the reason, not the what.
- **One file per topic** in `internal/oc`: `app.go` contains `App`, the output and the dispatch of the commands, and a command is in the file of its topic (`run.go`, `infra.go`, `allowcmd.go`, `build.go`, `doctor.go`). What has no topic of its own does not go into `app.go` but into a new file.
- **Tests are next to the code**, in the file with the name of the source file (`forward_test.go` for `forward.go`), never in a file named after a review or a pull request. Flows with Docker are tested with the fake `docker` from `internal/oc/fakedocker_test.go` (`newFakeDocker(t).on(prefix, exit, out)`).
- **Rules as tests:** What has to stay the same in two files gets a test that reads both. Examples: `TestSandboxSkillKnowsAllCommands`, `TestMessageFirstLines`, `TestHelpWidth`, `TestSettingsAreDocumented`, `TestBuildArgumentsAreKnownEverywhere`.
- **Never turn off or loosen a test to make it green.** If an expectation no longer fits, the pull request says why.

## Checklists

### New or renamed command

1. `ocCommands`, the dispatch in `App.Main` and, if the number of arguments has a fixed maximum, `maxArgs` (`internal/oc/app.go`)
2. `commandHelp` and the overview (`internal/oc/help.go`), everything in 80 columns
3. Completion (`internal/oc/completion.go`), for all four shells
4. `image/opencode/skills/sandbox/SKILL.md`, otherwise `TestSandboxSkillKnowsAllCommands` fails
5. Documentation: the table in `docs/reference/commands.md`
6. If it works only with a repo checkout: also `checkoutCommands` (`internal/oc/app.go`). Help, completion and skill then leave it out without one
7. The result of a command goes to standard output (`a.say`, `a.report`), everything else to standard error

### New setting (`OCBOX_*`)

1. A field in `Settings` with a comment that names the key, and an entry in the table `settings` with key, default and setter (`internal/oc/settings.go`)
2. If it protects the computer or decides which images run: also `guard` in the entry. The start then shows it if the environment sets it differently from the file
   If it applies to a single start and therefore should not be in the file: `envOnly` with a hint to what the file has instead
   If the environment must not decide it: `fileOnly` with a hint to how the file gets it
3. `config/settings.example`, commented out with its default
4. Documentation: `docs/reference/configuration.md`, for a protection also the page on the topic under `docs/security/` and the table in `docs/security/guarantees.md`
5. If the AI in the sandbox should know it: `image/opencode/skills/sandbox/SKILL.md`
6. What is fixed at the build (LLM URL, models, address range) is not a setting of the user but is in `build.conf` and goes into the image

`TestSettingsAreDocumented` checks 1, 3 and the first file of 4.

### New message

Everything that `ocbox` says about a state is a `Message` (`internal/oc/message.go`): `note("…").at(…).do("…").why("warnings")`.

1. The first line starts with what is going on, never with a number, a path or a name. A count is at the end in parentheses (`counted`)
2. Its first three words tell it apart from every other message, and without values it fits into 80 columns
3. Paths, hosts and names are in `at`, the advice is in `do`, never after a dash in the first line
4. Print it with `a.warn` (security warning before the start), `a.caution`, `a.tell` or `a.info`
5. With `why("warnings")`, the page `ocbox help warnings` has to name the message with its first words
6. If `scripts/test-isolation.sh` expects the old text, change it there, too

`TestMessageFirstLines` and `TestWhyLeadsToThePage` check 1, 2 and 5.

### New check at the end of a session

It is an entry in `endChecks` (`internal/oc/endchecks.go`), at the place where its message should appear.
If it can be caught up on after a session that ended without `ocbox`, the entry gets `late: true`. Otherwise a comment at the entry says why not.
What it has to know about the session goes into `sessionRecord` (`internal/oc/sessions.go`), only that is available when catching up (`TestLateEndChecksNeedOnlyTheRecord`).
`App.Run` (`internal/oc/run.go`) splits a start into four steps: `planSession`, `confirmStart`, `sessionOptions`, `runSession`.

### Change to images or dependencies

- New build argument: `build.conf.example`, `ocbox build` (`internal/oc/build.go`), the Dockerfile, `scripts/test-isolation.sh` and the three files in `ci/`. `TestBuildArgumentsAreKnownEverywhere` checks the template, the Dockerfile and `ci/`
- The Python version of the fetcher is in `fetch/Dockerfile`, in the head of `fetch/requirements.txt` and in `.github/workflows/ci.yml`. `TestFetcherPythonIsTheSameEverywhere` compares the three
- New variant: `Variants` (`internal/oc/settings.go`), a target in `image/Dockerfile`, the skills (`TestSkillsKnowAllVariants`), `internal/oc/registries.go`
- New image of a registry other than Docker Hub: an `ignore` entry without `update-types` in `.github/dependabot.yml`, because Dependabot gets no date of publication there. `scripts/update-pins.sh` then updates it. `TestImagesWithoutADateBelongToUpdatePins` compares the entries with the Dockerfiles

## Rules for documentation and texts

- **Language:** Everything in this repo is English: code, comments, documentation, this file, the notes and skills for the AI in the sandbox, commits and pull requests. `TestDocsAreEnglish` watches over the documentation, this file, `CLAUDE.md`, the notes and skills in the image and the workflows. The AI in the sandbox still answers in the language of its user: the notes and every skill tell it so (`TestAIAnswersInTheUsersLanguage`).
- **The documentation describes the current state.** No history, no "no longer", no advice on switching. There is no backward compatibility to maintain: no aliases, no old names.
- **Every statement has one place.** `docs/security/` explains what the sandbox does and why, one page per topic. `docs/getting-started/` and `docs/guides/` say what the user does and sees. `docs/reference/` lists commands, settings and messages. `docs/development/` is for work on the repo. `README.md`, the start page `docs/index.md`, `docs/security/index.md` and `docs/security/guarantees.md` sum up and point there, they do not explain anything a second time. New details go to that place, not into the summary.
- **A new page** belongs in `nav` in `zensical.toml`. What else the website needs from the Markdown is in [This documentation](docs/development/docs.md).
- **A test checks links and quoted messages:** `TestDocLinksLead` wants the file and the section for every link, `TestDocMessagesExist` wants the text in the code for every message in the table of `docs/reference/messages.md`.
- **A changed guarantee** changes the page on the topic under `docs/security/`, the table in `docs/security/guarantees.md` and, if it concerns the AI, the skill.
- **Nothing internal and nothing personal** in code, documentation, commits and pull requests: no real host names, addresses or keys (examples are called `*.example.internal`), nothing about people, teams or their working environment. Reasons are technical. `make hooks` turns on the secret scan before every commit.
- **Terms:** "web tools" is what the user works with (dialog, `ocbox approvals`), "fetcher" is only the container. Search providers are named in general, a particular one only where it is about that one.
- **The same word for the same thing:** You "allow" a host of the allowlist, you "approve" fetches, searches and images. What the proxy turns away is "denied", what the gateway and the fetcher turn away is "rejected". What the sandbox promises is a "guarantee", the folder that was started is the "start folder", the root of the git repo is the "git root", the user's computer is "your computer" or "the host", the home of a session is the "sandbox home".
- **One sentence per line** in the documentation, so that a diff shows the changed sentence.

## Pull requests

- One topic per pull request, small enough to review in one go. Do not mix pure moves with changed behavior.
- The text says what was checked and what was not (for example "Windows only built").
- Dependency updates are never merged automatically.

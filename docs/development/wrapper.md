# The wrapper (Go)

`ocbox` is a single, statically linked Go binary without dependencies except the standard library.
It calls the `docker` CLI, so Docker Desktop contexts, `DOCKER_HOST` and registry logins work as usual.
The config templates are in the binary, so `ocbox setup` needs no repo checkout.

## Building and checking

To build without a local Go:

```bash
make docker-build
```

Tests and linters:

```bash
make docker-test
```

Release binaries for Linux and Windows (amd64/arm64 each), including `SHA256SUMS`, end up in `dist/`:

```bash
make docker-dist
```

With a local Go, the same targets work without the `docker-` prefix: `make build`, `make test`, `make dist`.
`make build-windows` builds `bin/ocbox.exe`.
`make vet` also checks the Windows build.
`make lint` looks for what `go vet` does not look at: `staticcheck` for both Go modules, also for the Windows files, and `ruff` for the Python files with the rules from `ruff.toml`.
For this, `staticcheck` is built to `bin/tools`, `ruff` runs in the image from `tools/Dockerfile` (`make lint RUFF=ruff` takes an installed one).
A place where a rule deliberately does not apply carries `//lint:ignore <rule> <reason>`.

## Building `ocbox.exe` on Windows

Run `install.cmd` in the repo folder.
Without an inserted download URL, it builds from the checkout, with Go for Windows if that is installed, otherwise in a `golang` container of Docker Desktop.
It sets the version (`git describe`) and the architecture and then calls `bin\ocbox.exe setup` (`--no-setup`: only build).
A team registry gets into the binary with `set OCBOX_DEFAULT_REGISTRY=<registry>` before it.

By hand, with Go for Windows (`winget install GoLang.Go`):

```
go build -trimpath -ldflags "-s -w -X github.com/jupf/opencode-sandbox/internal/oc.Version=dev" -o bin\ocbox.exe ./cmd/ocbox
```

Without Go, only with Docker Desktop (PowerShell):

```
docker run --rm -v "${PWD}:/src" -w /src -e GOOS=windows -e GOARCH=amd64 -e GOFLAGS=-buildvcs=false golang:1.27 go build -trimpath -o bin/ocbox.exe ./cmd/ocbox
```

In cmd, write `%cd%` instead of `${PWD}`.
From WSL, `make build-windows` works, too, the file is then under `\\wsl.localhost\<distro>\…\bin\ocbox.exe`.
For a team registry, `-X github.com/jupf/opencode-sandbox/internal/oc.DefaultRegistry=<registry>` is added to `-ldflags`.
Without a built-in registry, you set `OCBOX_REGISTRY` in the settings.

## Platforms

Linux (including WSL2) and Windows (Docker Desktop).
Everything platform-specific is in `internal/oc/platform_linux.go` or `platform_windows.go`: config paths, the mapping from host path to container path, the check of the working folder, the `--user` arguments and the signals that end a session.
On Windows, `taskdialog_windows.go` and `dialog_windows.go` (approval dialog through `comctl32.dll`, `user32.dll` as the fallback) and `setup_windows.go` (the Windows part of `ocbox setup`/`ocbox uninstall`, registry through `advapi32.dll`) are added.
The common part of `ocbox setup` is in `setup.go`.
All of it only with the standard library (`syscall`).
The pure Windows path functions are in `winpath.go` without a build tag, so their tests also run on Linux.
CI also runs all tests on a Windows runner.
On macOS it compiles, but `ocbox` refuses to start there.

## Skills

`image/opencode/skills/sandbox/SKILL.md` explains the sandbox and all `ocbox` commands to the AI, `sandbox-image/SKILL.md` how to draft the project image.
A new or renamed command belongs there, too.
`TestSandboxSkillKnowsAllCommands` fails if a command from `ocbox help` is missing in the skill.

## Messages

Everything that `ocbox` says about a state is a `Message` (`internal/oc/message.go`) and has the same structure, see [Messages and what to do](../reference/messages.md).
It is built with `note("…").at(…).do("…").why("warnings")`.

- **First line:** It begins with what is going on, never with a number, a path or a name.
    A count is at the end in parentheses (`counted`).
    Its first two or three words distinguish it from every other message.
    Without its values, it fits into 80 columns with the prefix (`ocbox: warning: `).
- **Below it:** `at` takes one path, host or name per line.
    `shown` makes paths relative to the start folder and takes out invisible characters, `most` shortens long lists.
    A hint is never behind a dash in the first line, it is the line `do:`.
    `why` names a page from `helpPages` that lists the message with its first words.
- **Errors:** A `*Message` is also an `error`.
    Commands return it, `main` writes `ocbox: error: ` in front of it.
    `messageOf` turns an error from elsewhere into a message that a line `do:` fits to.
- **Printing:** `a.warn` is a security warning before the start (the start waits for Enter if the folder shows it for the first time), `a.caution` every other warning, `a.tell` a hint with more than one line, `a.info` one with a single line.
- **Tests:** `TestMessageFirstLines` reads the source code and holds every new message to the rules for the first line.
    `TestWhyLeadsToThePage` checks the page behind `why:`.
    The lines of `ocbox doctor` and `ocbox status` are tables (`label: state`) and not messages.

## Standard output and standard error

What a command was asked for goes to standard output: `status`, `doctor` with its verdict, `allowlist`, `blocked`, `forward` without a port, `homes`, `project`, `version`, `help`, `completion` and the logs.
For this there are `a.say` (one line) and `a.report` (a message).
Everything else goes to standard error: hints, warnings, questions, errors and everything around a session, whose standard output belongs to OpenCode.
So `ocbox doctor > file` has the verdict in the file, and `ocbox -- run "…" > file` only the answer of OpenCode.

## Usage and help

A word that a command does not know is an error with the usage line of the command (`usageError`).
For commands that do not look at every argument themselves, the maximum number is in `maxArgs` (`internal/oc/app.go`).
The usage line is the first paragraph of the help of the command in `commandHelp` (`internal/oc/help.go`).
The overview and every help page fit into 80 columns (`TestHelpWidth`).
`helpPages` are pages of `ocbox help <word>` that are not a command, so far `warnings`.
In help and messages, "web tools" is what the user operates (dialog, `ocbox approvals`), and "fetcher" is only the container (`status`, `doctor`, `fetchlog`).

## Slow steps

A step that can be silent for longer runs in `a.slow("…", f)`: if it takes longer than two seconds, a line says what `ocbox` is doing at the moment.
These are the search for git repos in the folder and the question to the registry about newer images.
The search for git repos runs once at the start and once at the end, all checks of that phase use its result (`gitWalk` in `internal/oc/gitscan.go`).

## Settings

The `settings` file has the format `KEY=value` and is parsed, not executed.
Unknown keys result in a warning.
So does a key that is meant for a single start and is read only from the environment (`envOnly`, so far `OCBOX_VARIANT`).
Environment variables (`OCBOX_*`) take precedence.
The exception is a key that only the file sets (`fileOnly`, so far `OCBOX_REPO`): the variable results in a warning and has no effect.
Every setting is once in the table `settings` (`internal/oc/settings.go`): key, default, how its value is read.
If it protects the computer, its entry has a `guard`: if such a variable differs from the file, the start of a session names it, see [What applies to a session](../security/session.md#what-applies-to-a-session).
`TestSettingsAreDocumented` requires every setting of the table in `config/settings.example` with its default and on the page [Configuration](../reference/configuration.md).
What is deliberately missing in the template is in `settingsNotInTemplate`, with the reason.

## Image tags and registry

**Registry:** `OCBOX_DEFAULT_REGISTRY` (Make variable, inserted at build time) determines where `ocbox pull` gets the images from.
The images are what confines a session (the proxy enforces the allowlist, the LLM gateway has the key).
That is why a binary with a built-in registry accepts for `OCBOX_REGISTRY` in settings or environment only this one or an empty value, which switches to the images on this computer, built with `ocbox build` or loaded with `docker load`.
Every other value is an error before `ocbox` does anything (`checkRegistry` in `internal/oc/settings.go`).
Without a built-in registry, every value is accepted.
Whether the image behind a name is the one that was built or pulled is checked at every start, see [Images](../security/images.md).
In the code, whatever starts a container gets the ID from `imageID` and never the name (`internal/oc/images.go`).

**Tags:** Which images a binary starts is fixed at build time (`imageTag` in `internal/oc/settings.go`).
A release build (version exactly `vX.Y.Z`, so `git describe` directly on the tag) takes `opencode-sandbox:<version>-<variant>` and, for proxy, fetcher and LLM gateway, `:<version>`.
Every other build (`dev`, `v1.4.0-3-gabc1234`, `-dirty`) takes the moving tags `<variant>` and `latest`.
The variable `ImageTag` (`-ldflags "-X …/internal/oc.ImageTag=<tag>"`) replaces both, `scripts/test-isolation.sh` uses that with `isolation-test`.
`ocbox build` tags locally in the same way.
There is no version that can be set: an image of another version would have a different managed config, different skills or a different contract with the gateway than the binary.

**New release:** With a release build, the daily check at the start (`offerUpdate` in `internal/oc/update.go`) also reads the label `ocbox-version` of `opencode-sandbox-proxy:release` (`docker buildx imagetools inspect --format '{{json .Image}}'`, without a download).
If the version is higher, `ocbox` names it and `ocbox update` (without `DownloadURL`, the installer).
`ocbox update --check` asks the same question immediately.
CI sets the tag `release` as the last step of a release, after the binary and all images.

**`ocbox update`** (`internal/oc/selfupdate.go`): downloads `ocbox-<os>-<arch>` and `SHA256SUMS` from `DownloadURL` (only https, also after redirects), checks the checksum, asks the new binary for its version and calls `<new> setup` if it is a release and newer than the running one.
So `setup` does the replacing and pulls the images, as with the installer.
The checksum is in the same place as the program and detects only a corrupted download.

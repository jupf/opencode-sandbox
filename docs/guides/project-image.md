# A custom image per project

If no variant is enough, the project brings its own Dockerfile that builds on top of the variant:

```bash
ocbox project init java      # creates .sandbox/Dockerfile, .sandbox/config (variant=java) and .sandbox/allowlist.txt (no entries, the registries as comments)
```

```dockerfile
# check=skip=InvalidDefaultArgInFrom
ARG OCBOX_BASE
FROM ${OCBOX_BASE}
RUN apt-get update && apt-get install -y --no-install-recommends graphviz \
    && rm -rf /var/lib/apt/lists/*
```

- `ocbox` sets `OCBOX_BASE` to the image of the variant and builds at the start.
    The image is called `opencode-sandbox-project:<project>-<hash>`.
    The hash covers all files in `.sandbox/` (without `config` and `allowlist.txt`) and the ID of the base image.
    So it is rebuilt only if the Dockerfile, a file next to it or the base image changes (for example after `ocbox pull`).
    `ocbox` then removes older images of the project.
- The build context is `.sandbox/` (without `config` and `allowlist.txt`), so put files for `COPY` there.
    Symlinks are not allowed.
- The build runs as root.
    The session then runs as your own user, as always.
- `ocbox` ignores a Dockerfile without build steps (only `ARG`, `FROM` and comments, like the template) with a warning and uses the image of the variant.
- **Approval:** Before the first build and after every change, `ocbox` shows in the terminal what has changed since the last approval and asks `Build this image? [y/N]`.
    Without a terminal (for example in a script) nothing starts, then run `ocbox project build` once in a terminal.
    The same command rebuilds the image without the Docker cache, for example for fresh package versions.
    The reasons are explained under [Project images](../security/project-images.md).
- After the build, `ocbox` sets `/etc/opencode` (managed config), `opencode`, the entrypoint and the start command back to the state of the base image.
    So there is no point in changing them in the Dockerfile.
    The step protects against a change by accident, not against a Dockerfile that wants to get around it, see [Project images](../security/project-images.md).
- Downloads during the build do **not** go through the allowlist but directly through the Docker engine.

## Creating it with the AI

In the session, `.sandbox/` is read-only.
The AI can read it but not change it.
For that there is the draft folder `.sandbox/draft/`, which is writable in the session:

1. The AI puts the files there that are new or should change (`Dockerfile`, `allowlist.txt`, `config`, files for `COPY`), with the same paths as in `.sandbox/`.
    It knows how to do this from the skill `sandbox-image` in the image.
2. Run `ocbox project apply` in the project folder.
    `ocbox` shows all changes at once and asks `Apply these changes (and allow …, build the image)? [y/N]`.
    With several files, the list of files is at the top, and below it each file follows in its own section.
    In the terminal the diff is colored: file names as bars, new lines green, removed lines red, Dockerfile instructions and comments highlighted (`NO_COLOR=1` turns the colors off).
    A line such as `# syntax=…` at the top of a Dockerfile is marked like an instruction, see [Project images](../security/project-images.md).
    The `Dockerfile` is always there in full.
    Of other files the diff shows at most 200 lines, and of binary files nothing.
    `ocbox` lists such files at the end under `!!! Not shown in full`.
    Look at these yourself before the "y".
3. Before the question, `ocbox` checks whether the base image is there for the variant that applies afterwards (the draft can change it in `config`).
    If it is missing, `ocbox` applies nothing, the draft stays, and the message says how to get it (with a registry, `ocbox` pulls it before the question).
    After a "y", `ocbox` copies the files to `.sandbox/`, allows the hosts named in the question for the project, remembers the image as approved and builds it at once.
    The next start therefore does not ask again.
    The draft is empty afterwards.
4. The output of the build is in `.sandbox/draft/build.log`, the last line begins with `RESULT:`.
    The AI can read it and write a new draft if there is an error.
5. Restart `ocbox` (for example `ocbox -- -c`), only then does the session run with the new image.

When you start in the project root, `ocbox` creates `.sandbox/draft/` with a `.gitignore` (`*`) if it is missing.
Git sees nothing of it.
If a draft is waiting, `ocbox` points this out at the start.
A draft cannot delete anything: to remove a file from `.sandbox/`, delete it yourself.
`ocbox` rejects symlinks in the draft, and everything that `ocbox` reads, writes or deletes in the draft (including `build.log`) stays in this folder, even if the AI swaps a folder in it for a symlink while the question is open.

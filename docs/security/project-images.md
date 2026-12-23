# Project images

With `.sandbox/Dockerfile`, a project can have its own image, built on top of its variant (how to use it: [A custom image per project](../guides/project-image.md)).
The agent can write to the project folder, and the build runs on the host's Docker engine with full network.
A Dockerfile from the project is therefore never built without the user:

- **Approval per content:** `ocbox` hashes the build context (all files in `.sandbox/` except `config` and `allowlist.txt`).
    For every new hash, it shows the changes against the version approved last (the first time, everything) and asks in the terminal.
    It always shows the `Dockerfile` in full.
    What the diff does not show completely (binary files, new files over 200 lines, changes that are too large) it lists separately at the end, so that a file for `COPY` does not pass unseen.
    The approved version is in `~/.local/share/opencode-sandbox/project-images/<project>-<hash>.json` (Windows: under `%LOCALAPPDATA%\opencode-sandbox`).
    No sandbox mounts this.
    This also applies to changes that come with a `git pull`.
- **What was checked is what is built:** `ocbox` reads the context into memory once, hashes it, shows it and sends exactly these bytes as a tar to `docker build`.
    A change between the question and the build does not get into the image.
    Symlinks are rejected, they could pull in files from outside.
- **What was built is what starts:** `ocbox` records the ID of the built image.
    If the name stands for another image later, `ocbox` builds it again, see [Images](images.md).
- **Read-only in the session:** If `.sandbox/` is in the mounted folder (started in the project root), `ocbox` mounts it read-only on top and `.sandbox/draft/` writable on top of that.
    If the folders are missing, `ocbox` creates them first.
    So the agent cannot change `.sandbox/`, only write drafts.
    These are applied only with `ocbox project apply` on the host: one common diff over all files, one question, then approval of the image and the hosts and an immediate build.
    What is approved is the state shown: if `.sandbox/` changes while the question is open, `ocbox` shows the new state before the build and asks once more.
    So a change always comes as a deliberate step of the user and never as a surprise in the start dialog, where you press "y" out of habit.
    `.sandbox` and `draft` must not be symlinks, otherwise `ocbox` would write to where they point.
    In the draft itself, the agent can create symlinks at any time, even while the question is open.
    `ocbox` therefore reads, writes and deletes there only through an `os.Root` (Go), which follows no symlink out of the folder.
    Without that, a `build.log` that points to `~/.bashrc` would have overwritten this file (reproduced), and a subfolder that becomes a symlink to `~/.ssh` while the question is open would have deleted `~/.ssh/config` when the draft is emptied.
    The same applies when writing to `.sandbox/` for symlinks that get there, for example, with a `git pull`.
    The draft is not part of the build context.
- **The two settings files:** `config` and `allowlist.txt` are not part of the build context, but `ocbox` reads them at a start.
    A session that was started in a folder above the project can write them, and a repo from elsewhere brings its own.
    `ocbox` reads them only as regular files of at most 256 KiB.
    Through a symlink, it would read a file outside the project and show lines of it in the terminal, and a huge file would use up the memory of the start.
    With a symlink or a larger file in one of the two places, `ocbox` does not start and names the file.
- **Policies stay:** After the project build, `ocbox` appends its own stage.
    It deletes `/etc/opencode` and copies the managed config, `opencode`, `tini`, the entrypoint and `/etc/gitconfig` back from the base image, plus `ENTRYPOINT` and `CMD`.
    `ocbox` starts OpenCode with its full path (`/usr/local/bin/opencode`), because an `ENV PATH=…` from the project Dockerfile is kept and could otherwise put another `opencode` in front.
    `ocbox` sets the hardening at the start (`--user`, `--cap-drop ALL`, `--read-only`, own network, proxy) itself anyway, an image can change nothing about it.
    The stage protects against a Dockerfile that overwrites the settings by accident, not against one that wants to get around them: it runs with the shell and the `rm` of the project image, and `ENV` lines of the project are kept.
    So a Dockerfile that replaces `/bin/sh` or sets `LD_PRELOAD` has a say in what the entrypoint (a shell script) and OpenCode do.
    The user has read and approved this Dockerfile, and the policies are only the second line behind network and mounts.
- **The image that reads the Dockerfile:** A Dockerfile can name a build frontend in its first lines (`# syntax=…`).
    Docker then pulls this image for every build and lets it read the file, so the image decides what the instructions mean.
    The line looks like a comment, and so do `# escape=` and `# check=`, which change how the builder reads the file.
    The diff marks all three like instructions.
    Before the question, `ocbox` names the image that the Dockerfile asks for and advises a digest: a tag can stand for another image at the next build, also when `ocbox` builds an approved image again without a question.
- **Network during the build:** The build does not go through the allowlist.
    Docker's built-in builder usually also permits `RUN --network=host` without an extra right, and then a build step also reaches services on `127.0.0.1` of the host.
    This is another reason to read every Dockerfile before you approve it.
- **Limit:** What the Dockerfile installs runs in the sandbox later.
    So an approved image can bring tools that the agent uses.
    The way out still stays limited to the proxy, the fetcher and the LLM gateway.

# Home and data

Where history, caches, keys and logs are, and for how long.

## One home per project

`/home/dev` is separate for each project (project = git root, otherwise the folder): on Linux a folder `~/.local/share/opencode-sandbox/homes/<project>-<hash>` (readable only for your own user), on Windows a Docker volume `ocbox-home-<project>-<hash>`.
A shared home would show every project the OpenCode database with the history of all other projects, plugins/agents/commands in `~/.config/opencode` and shell rc files would be writable for all future sessions, and caches that are not checked again when read (`~/.m2`, Gradle, `~/.nuget/packages`) could be poisoned.
The price: packages are downloaded again for each project and take up space several times.
`ocbox homes` shows the homes, `ocbox homes rm` deletes one.

`ocbox` mounts two files into the home, the user's `opencode.jsonc` and the `.gitconfig`.
If there is a symlink in one of the two places that an earlier session created, no session starts on Linux: Docker would follow it and mount the file elsewhere in the container, for example over the managed config.

Within a project, the home remains what it is: a place where something stays behind.
In every session, OpenCode loads agents, commands, plugins, skills and an `AGENTS.md` from `~/.config/opencode`.
What a prompt injection makes the agent put there keeps working in the next session of the project and can ask for approvals there again.
This does not change the boundary to the outside.

`ocbox` makes it visible: next to the home (not reachable for the sandbox), it remembers the path and hash of every file in this folder and reports at the end of a session which ones are new or changed.
It checks the same at every start, in case a session ended without its final checks or is still running.
It reports once, after that the new state is the reference.
If `ocbox` sees a home for the first time, it only remembers the state.
It does not compare `node_modules` (packages that a plugin loads), files beyond the first 2000 and the user's `opencode.jsonc`, which is mounted read-only on top.
It reads only within the home.
A symlink is compared by its target as text: `ocbox` does not compare what is behind it, and the message names it with its target and this note.
On Windows, the home is in a Docker volume that `ocbox` cannot read without starting a container for it: this message does not exist there.

## What stays behind

The config folder is `~/.config/opencode-sandbox`, the data folder `~/.local/share/opencode-sandbox` (on Windows `%APPDATA%\opencode-sandbox` and `%LOCALAPPDATA%\opencode-sandbox`).
On Linux, the files with keys and tokens in them are readable only for your own user.

| What | Where | How long |
|---|---|---|
| Keys (LLM server, search provider) | `env` in the config folder | until you delete them there or until `ocbox uninstall --all` |
| Copies of the keys for the LLM gateway and the fetcher | `run/` in the data folder and the two containers | until `ocbox uninstall` |
| Token of a session, number of its requests, its git configuration | `run/` in the data folder | until the end of the session, after an abort until the next start |
| History of OpenCode, caches, everything else in the sandbox home | Sandbox home of the project | until `ocbox homes rm` or `ocbox uninstall --all` |
| Folder, network and times of every session | `session-history/` in the data folder | 7 days, then until the next start |
| Approvals: hosts, ports, project images | Config folder, project images in the data folder | until you take them back or until `ocbox uninstall --all` |
| IDs of the images that `ocbox` built, pulled or that you confirmed | `images.json` in the data folder | until `ocbox uninstall --all` |
| Requested hosts, for HTTP with the path (proxy), URLs without query values (fetcher), paths of the LLM requests without content (gateway) | Logs of the containers in Docker | at most 30 MB per container, until it is replaced |
| Prompts and answers | at the LLM server and in the sandbox home, not in the gateway | decided by the LLM server or `ocbox homes rm` |
| Output of the session in the terminal | nowhere | |

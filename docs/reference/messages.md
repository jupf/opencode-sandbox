# Messages and what to do

Every message is built the same way:

```
ocbox: warning: new git repositories during this session (2)
  vendor/lib/.git
  tools/gen/.git
  do: check config and hooks there before using git, or delete them
  why: ocbox help warnings
```

- **The first line says what is going on.**
    Its first words set it apart from every other message, a number is at the end in parentheses.
    `warning:` is a warning, `error:` an error that ends the command.
    Without either it is a notice.
- **Indented below is where:** paths, hosts or names, one per line.
    Paths in the start folder are relative to it.
    Long lists end with `... and N more`.
- **`do:`** names the one thing to do.
- **`why:`** is there for security warnings and names the help page with the reason.
    `ocbox help warnings` explains them all.

A message that needs none of this is one line.
The table lists the first lines.

| Message from `ocbox` | Meaning | What to do |
|---|---|---|
| `only a subfolder is mounted: no .git and no .sandbox/draft here` | Started in a subfolder of a repo: no `.git` in the sandbox | For git in the sandbox, start in the git root |
| `a draft of the agent is waiting` | The AI has suggested a project image or hosts as a draft | `ocbox project apply` shows the changes and asks once |
| `warning: project Dockerfile has no build steps yet: using the base image` | `.sandbox/Dockerfile` is still the empty template | Nothing, the image of the variant runs |
| `warning: new git repositories … (2)` | During a session, a new git repo appeared in the folder. Git on the host runs what its `config` and hooks say | If you did not create it yourself: look at `config` and `hooks` in it or delete the repo before you use git there |
| `warning: rebase, cherry-pick or revert still in progress` | The AI has left a rebase unfinished. `ocbox` shows the `exec` lines that a `--continue` would run on the host | `git rebase --abort`, or check the lines before you continue |
| `warning: OpenCode config in the sandbox home changed … (2)` | In the sandbox home there are new or changed files under `.config/opencode` (agents, commands, plugins, skills, `AGENTS.md`). OpenCode loads them in every further session of this project. If you did not put them there yourself, it was the AI. Only Linux and WSL, see [One home per project](../security/home-and-data.md#one-home-per-project) | Look at the files it names (the folder is in the message). If in doubt `ocbox homes rm <name>`: this resets the home, and the history and caches of the project are lost |
| `error: new git repository or worktree while another session runs here` | A session is already running in this folder, and since its start a git repo or a worktree has been added. The AI could have created it and could still change it during the start | End the other session, look at `config` and `hooks`, start again |
| `error: git include missing: the file does not exist` | A git configuration includes a file in the project folder (`include.path`) that does not exist. The AI could create it, and git on the host would run what is in it | Create the file (it may be empty) or remove the `include` line |
| `error: file too large for ocbox to check` | A `.git` file, a git config, `.sandbox/config` or `.sandbox/allowlist.txt` is larger than `ocbox` reads, or git lists more settings from a config than `ocbox` takes (the line below the file says which). The AI or a repo from elsewhere can have left the file, and read in full it would use up the memory of every start in the folder | Look at the file and shorten or remove it. If the AI created the repo it is in, remove the repo |
| `error: proxy did not load the allowlists` | The proxy has not loaded the lists of the new session, so the session does not start. Below it is what the proxy said about it | `ocbox restart`, then start once more |
| `warning: entries of the project file not taken (2)` | The project's file asks for an entry that opens more than one host, or for a destination the proxy never connects to. `ocbox` does not add it and names the reason for each entry | If the project really needs it: `ocbox allow <entry>` and read the question. Otherwise delete the line from the file |
| `warning: extra docker arguments switch off parts of the sandbox` | The additional Docker arguments contain an option that takes a part of the sandbox away: privileges, a namespace or files of the computer, a way past the proxy, a part of the image. The line `risky:` names the option, below it is `OCBOX_DOCKER_ARGS` in full | Set by yourself and wanted: nothing. Otherwise check `OCBOX_DOCKER_ARGS` in `settings` and in the environment of your shell |
| `warning: settings from the environment win over the settings file` | A setting that protects the computer or decides which images run comes from an environment variable and differs from `settings`, for example `OCBOX_GIT_SCAN=0`. The same goes for a variable that puts the config folder, the data folder or the home folder somewhere else than your user account has it, for example `OCBOX_CONFIG_DIR`, `XDG_CONFIG_HOME` or `HOME`. A variable can come from a file of the project, for example from the terminal settings of an editor | Set by yourself: nothing. Otherwise find out where it comes from (shell profile, `.vscode/settings.json` of the project) and remove it |
| `warning: environment variable ignored: only the settings file sets it` | `OCBOX_REPO` is in the environment. It decides what `ocbox build` builds the images from, and a variable can come from a file of the project | Remove the variable. If you build from a checkout, `install.sh` or `install.cmd` in it enters the checkout into `settings` |
| `error: no checkout of the ocbox repo to build from` | `ocbox build` builds the images of `ocbox` itself and needs a checkout of its repo. The current folder does not count as one | Take the command from the line `do:`. For the image of a project it is `ocbox project build` |
| `error: repo checkout not found at OCBOX_REPO` | The folder in `settings` is gone, is not a checkout or is a relative path | Correct the line in `settings`, or run `install.sh` or `install.cmd` in the checkout |
| `warning: images not built or pulled by ocbox (1)` | The names of these images stand for something that `ocbox` neither built nor pulled. `was` names the ID that `ocbox` knows, `first seen` means that it has none yet. Another program can have moved the name, for example `docker compose build` in a project. Without a terminal, this is an error, and nothing starts | If you loaded or built them yourself: "y". Otherwise "n" and the command from the line `do:`, see [Images](../security/images.md) |
| `error: container runs an image that ocbox does not know: ocbox-llm` | The proxy, the fetcher or the LLM gateway was started from an image that `ocbox` neither built nor pulled, and sessions are running. No new one starts | `ocbox restart` |
| `the Dockerfile names the image that reads it` | The first lines of the project Dockerfile name a build frontend (`# syntax=…`). Docker pulls this image for every build, and the image decides what the rest of the file means | Approve it only if you trust the image, and name it with a digest. Without the line, the builder of your Docker reads the file |
| `project image unknown to ocbox: building it again` | The name of the project image stands for another image than the one `ocbox` built | Nothing, `ocbox` builds it from the approved content |
| `error: base image changed during the build: project image not used` | While the project image was built, another program moved the name of an image it builds on | Start again |
| `error: docker call too long for Windows (40000 characters)` | Windows allows 32,767 characters for the call of a program. The protection of many repos does not count, what follows `--` and `OCBOX_DOCKER_ARGS` does | Put a long prompt into a file in the project and name the file in the prompt |
| `error: image missing` | The image of the variant is not on this computer, and no registry is set | Take the command from the line `do:`, or set `OCBOX_REGISTRY` in `settings` |
| `warning: the sandbox runs as root: ocbox was started as root` | `ocbox` ran with `sudo` or in a WSL distribution whose default user is root. The sandbox then has the user ID 0 | Start `ocbox` as your own user |
| `session ended without its end checks: checking now what it left` | An earlier session in this folder ended before `ocbox` could run its final checks (terminal closed, `ocbox` killed, computer off). The start catches up on them: unfinished rebase, folders that ignore letter case, newly created editor folders | Read the warnings below it. What the proxy denied in that session is shown by `ocbox blocked` |
| `running sessions are without network and model now (2)` | `ocbox down` has stopped the proxy, the fetcher and the LLM gateway while sessions were running. OpenCode shows only connection errors there | `ocbox up` connects them again |
| `warning: this drive ignores letter case: git protection is not reliable` | Project on a Windows drive: the protection of git and `.sandbox` has gaps | Move the project into WSL or use `ocbox casedir` once, see [Windows](../getting-started/windows.md) |
| `warning: folders no longer case-sensitive (2)` | A folder has lost its flag during the session | Look at `config` and `hooks` of the repos in it and at `.sandbox` before you use git or build the project image |
| `warning: project is on the Windows filesystem: slow, permission quirks` | Project under `/mnt/c` in WSL: slow | Move the project to the WSL file system |
| `warning: no key for the LLM server: OpenCode cannot use it` | The key is missing in the `env` file | Enter the key, `ocbox doctor` checks the server |
| `error: unknown command "statsu"` | The first word is not a command of `ocbox`. For a typo, the line `do:` names the command you meant | Correct the command (`ocbox help` shows all), or `ocbox -- statsu` if the word is meant for OpenCode |
| `error: command of OpenCode, not of ocbox: run` | Commands of OpenCode pass only after `--` | `ocbox -- run "…"` |
| `error: unexpected argument "--fix"` | After a command there is a word it does not know. `ocbox` does not run it then. The lines below it show how to call the command | Correct the call, `ocbox help <command>` shows the details |
| `old image or settings still running (2 containers)` | The containers it names (proxy, fetcher, its egress or LLM gateway) keep running the way they were started, with the old image, old settings and old networks, because a restart would disturb running sessions. New rules from a new image do not apply until then | `ocbox restart` after the sessions, or do nothing: the next start without a running session takes care of it |

Security warnings before the start wait for Enter if a folder shows them for the first time or if they have changed.
After that, the same warning still appears but no longer stops the start.
The warning about new git repos always waits.

From the web tools the AI gets `DENIED` (denied, do not try again), `NO_ANSWER` (nobody answered, try again later) or `BLOCKED` (URL not permitted or too many waiting requests).
A URL with characters outside ASCII is not permitted either: the AI writes it percent-encoded (`%C3%B6` for ö), so that the dialog shows exactly what is sent.

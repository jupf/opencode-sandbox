# What the host runs later

Git on the host runs what `config` and the hooks of a repo say, `core.fsmonitor` even with a `git status` (also the one of a shell prompt or an editor).
`ocbox` therefore protects every repo that is below the mounted folder at the start: the project's own `.git`, repos in subfolders, submodules (`.git/modules/`) and the `.git` files in the checkouts of submodules and linked worktrees.

## Hooks and configuration

`hooks` and `config` are mounted read-only.
The git directory itself is a separate (writable) mount: a mount point cannot be renamed, so the agent cannot move `.git` aside and put its own in its place (without that, a `git status` on the host would run the `core.fsmonitor` of the new `.git`, reproduced with Docker 29).
A hard link from the project to `config` or a file in `hooks` would be a second, writable name for the protected file.
But Linux creates no hard links across mount boundaries, not even on the same file system (`scripts/test-isolation.sh` checks this).
Git also works with a `.git` without `config`.
If it is missing, `ocbox` creates it empty, otherwise the agent could write one.

`ocbox` creates `.git/hooks` if it is missing (also in bare repos in the folder), so that it can be mounted read-only.

## What stays writable in `.git`

Everything else in `.git` stays writable, otherwise git could not work in the sandbox: objects, refs, `HEAD`, the index.
So a mistake of the agent (or a malicious prompt) can delete the history, except for what is on a remote.
This does not endanger the host, but it is the damage you have to expect.
If you do not want to lose local commits, push them or back up `.git` outside the sandbox.

## Hooks path

If `core.hooksPath` points to a folder in the mounted folder (Husky, `.githooks`), `ocbox` mounts it read-only and the folders on the way there as mount points.
It asks git for the value for every protected repo, also in subfolders, in submodules, in linked worktrees and for the repo in whose subfolder or worktree you start.
The value can also come from the user's own git configuration.
`ocbox` resolves a relative path like git, from the root of the respective checkout.
If the folder is missing, `ocbox` creates it empty (git does not show empty folders), otherwise the agent could create it with its own hooks.
If it is the start folder itself, `ocbox` does not start.
A branch switch or an `npm install` that writes to the hooks folder fails in the sandbox.

## The file `commondir`

If `.git/commondir` names another folder, git takes `config` and `hooks` from there, past the read-only mounts (reproduced: the agent creates `.git/x` with its own `config` and writes `x` to `commondir`, and the next `git status` on the host runs its `core.fsmonitor`).
A normal repo has no such file.
So at the start, `ocbox` creates `.git/commondir` with the content `.` (points to the git directory itself, git works normally with it) and mounts it read-only.
The file stays in the repo afterwards and is harmless.
If an existing `commondir` points elsewhere, `ocbox` does not start.

## Linked worktrees

The git directories under `.git/worktrees/` are mount points (cannot be renamed), their `commondir` is read-only.
With `extensions.worktreeConfig`, git also reads `config.worktree`.
`ocbox` always creates the file empty and mounts it read-only, also those of the worktrees, and even if the config does not turn the extension on: a file that the sandbox puts there would take effect on the day the host turns the extension on (`git sparse-checkout` does that by itself).
If a `config.worktree` has content although the extension is off, `ocbox` warns at the start.

## Included configuration

A config can include further files (`[include] path = ../.gitconfig`, `[includeIf "…"]`), and git reads them like the config itself.
If such a file is in the mounted folder, it would be a second, writable config next to the protected one (reproduced with Git 2.43: a `core.fsmonitor` in the included file runs at the next `git status` on the host).
`ocbox` therefore follows the `include` lines of every protected config, also over several levels, and mounts every included file in the folder read-only, the folders on the way there as mount points.
The same applies to the user's own git configuration (`~/.gitconfig`, `~/.config/git/config`) if it includes a file in the folder, and for the config of a repo whose `.git` is above the start folder.
`ocbox` does not evaluate the condition of an `includeIf`, the file is protected in any case.
The `include` lines are read by git itself (`git config --file … --list`), not by a parser of our own, which could read them differently.

If an included file is missing, `ocbox` does not start and names it: the agent could create it, and Docker cannot mount a file that does not exist.
An empty file in its place is enough.
If the file or a folder on the way is a symlink, if it has another spelling on disk or if there is no git that can read the lines, `ocbox` does not start either.
In the sandbox, the file can then not be changed, and a branch switch that would change it fails there.

## `.git` files

In the checkout of a submodule or linked worktree, `.git` is a file with a line `gitdir: <path>`.
Whoever writes it decides from which directory git takes `config` and `hooks` there, and `git status` in the outer repo looks into the submodules by itself.
`ocbox` mounts every `.git` file below the project read-only.
If one points to a directory in the mounted folder that `ocbox` does not protect (not a git directory, or it is missing), `ocbox` does not start and names the file: the agent could write to this directory.
`ocbox` reads the path like git (a space at the end is part of it) and follows symlinks outside the folder.
The sandbox does not reach a target outside the mounted folder, git then works in this checkout only on the host.

## Parent folders

A mount moves along when a folder above it is renamed.
So the agent could move `vendor/lib` aside and put a new folder with its own `.git` in its place.
That is why all folders between the project folder and a repo in a subfolder or a `.git` file are mount points.
They cannot be renamed or deleted in the session, their content stays writable.

## Symlinks in protected places

If a git directory, its `hooks`, its `config`, `commondir` or the hooks path is a symlink, `ocbox` does not start: Docker follows symlinks in the source of a mount, and a `.git/hooks` that points to `~/.ssh` would otherwise get into the session.

Between this check and the mount by Docker there is a short moment.
If a session is already running in the same folder (or above or below it), its agent could, in a repo that it created itself and that is therefore not protected there, swap `hooks` for a symlink in this moment.
So as long as such a session is running, `ocbox` does not start if a git directory has not been seen at any start yet, including the one of a linked worktree under `.git/worktrees/` (only with the scan, so not with `OCBOX_GIT_SCAN=0`).

Between the check and the mount there are also the questions of the start, the start of the proxy, the fetcher and the LLM gateway, and the network of the session.
Immediately before `docker run`, `ocbox` therefore checks everything it mounts once more: the project folder itself, the git paths including the folders on the way there, `.sandbox`, `.sandbox/draft` and the editor folders.
If something has changed, it does not start.
What is left is the time between this second check and the mount.

## Files that are too large

At a start, `ocbox` reads files that the agent can have written in an earlier session or that a repo from elsewhere brings: `.git` files, `commondir` and the configs of the repos in the folder.
A file with a hole takes no room on the disk, and one of a gigabyte would cost every later start in the folder that much memory, a larger one the start itself.
`ocbox` therefore reads at most 8 MiB of such a file.
A config or a `.git` file above that keeps `ocbox` from starting, and the message names the file: `ocbox` could not say what the config includes or where the `.git` file points.
A `commondir` above that counts as one that points elsewhere.
A small config can do the same through git, because `git config --list` prints the name of a section again with every setting in it (measured with Git 2.43: a file of 127 KB is listed as 200 MB).
`ocbox` therefore takes at most 32 MiB of what a git command prints, and does not start if a config needs more.
The two settings files in `.sandbox/` have a limit of their own, see [Project images](project-images.md).

## Project root

`ocbox` takes the project root from git only if the start folder is inside it.
So a `core.worktree` in a self-made `.git` cannot assign a session to another project (its home and allowlist).

## An unfinished rebase

The agent can start an interactive rebase, write an `exec` line to the todo list and leave it there.
A `git rebase --continue` on the host runs the line (reproduced).
This cannot be prevented without forbidding the sandbox to rebase.
`ocbox` therefore warns at the end of the session if a rebase, cherry-pick or revert is still in progress in one of the git directories (including the one of a linked worktree) (`rebase-merge`, `rebase-apply`, `sequencer`), and shows the `exec` lines.
`git rebase --abort` is safe.

## New repos during the session

`ocbox` cannot prevent the agent from creating a new repo during the session: in a folder without git, or a nested one that it enters as a gitlink into the index of the outer one (then `git status` in the outer one runs the `fsmonitor` of the inner one, reproduced).
`ocbox` therefore compares the git directories before and after the session and warns about new ones at the end and at the next start.

At the start, `ocbox` waits for Enter after the warning.
The other security warnings before the start (working folder, letter case) wait for Enter, too, because OpenCode is about to take over the screen, but only the first time per folder: after that, the same warning still appears but no longer stops the start (otherwise you soon press Enter blindly).
If it changes or comes back after a break, `ocbox` waits again.
`ocbox shell` does not wait for this, because the output stays visible there.
At the end, it waits for Enter if the window would otherwise close with the session (started through the Explorer context menu).
Then look at `config` and `hooks` in the new repo, or delete it, before you use git there.

`ocbox` refuses more than 100 repos (git directories and `.git` files together) below a folder, `OCBOX_GIT_SCAN=0` limits protection and warning to the project's own `.git`.

## Many repos on Windows

Every protected repo adds about six mounts to the call of `docker run`, and Windows allows 32,767 characters for a command line.
Only if the call would be longer, `ocbox.exe` puts the mounts that protect the project into helper containers (`ocbox-…-mounts-1` and so on), and the session takes them over with `--volumes-from`, the read-only ones as read-only.
Otherwise, and always on Linux, there are no helpers.
From about 40 repos on they are needed, with long folder paths earlier, and there are rarely more than two or three.

The helpers are only created and never started: they show up as `Created` in `docker ps -a` and in Docker Desktop, for the few seconds until the session runs.
Then `ocbox` removes them, because the session has the mounts itself.
What is left when `ocbox` is ended during the start, the next start removes.
Fewer repos in the start folder avoid them: start `ocbox` in one of the projects.
Because Docker can look at a folder already when it creates a helper, `ocbox` checks everything it mounts before that, too, and not only immediately before `docker run`.

## Letter case and short names

A mount is attached to a name.
On a drive that ignores letter case (`C:\` with `ocbox.exe`, the same drive as `/mnt/c` in WSL), the sandbox reaches `.git/config` also as `.GIT/config`: on the host the same file, in the container another path, past the read-only mount (confirmed on real Windows).
The same applies to an NTFS short name such as `GIT~1` and for every folder on the way to a repo in a subfolder (`Sub/.git/config`).
There are two remedies:

- NTFS can treat single folders as case-sensitive (a flag on the folder, made for WSL, the same as `fsutil file setCaseSensitiveInfo <folder> enable`).
    In such a folder, `.GIT` is no longer `.git` for any program.
    The flag is needed on every folder that holds a protected name (project folder, `.git`, `.git/worktrees`, folders of a hooks path, `.sandbox`), and on the folders between the project folder and repos in subfolders.
- Windows sets the flag only on an **empty** folder (checked on the Windows runner in CI: "The directory is not empty"), but all folders created inside inherit it, including those of `git clone` and `git init`.
    So an existing project cannot be converted at the start.
    The way, once per project: `ocbox casedir <new folder>` creates an empty case-sensitive folder, and the project is cloned or copied into it (not moved, a moved folder keeps its old behavior).
    `ocbox.exe` sets the flag itself through the Windows API (no `fsutil`, no helper process), `ocbox` in WSL through the attribute `system.wsl_case_sensitive`.
    It needs NTFS and the Windows feature "Windows Subsystem for Linux" (present with Docker Desktop's WSL 2 backend).
- At the start, `ocbox` checks each of these folders, sets the flag where it is still possible (empty folders), and asks the file system whether a protected name can be reached under another spelling.
    If so, it warns clearly, names `ocbox casedir` and starts anyway.
    The protection of git and the project image is then not reliable.
    With `OCBOX_CASE_SENSITIVE=0`, `ocbox` sets no flags at the start.
- Short names: if a protected name or a folder on the way there has an 8.3 short name, `ocbox` also mounts the same file or folder read-only under the short name.
    `ocbox.exe` asks Windows for the name, `ocbox` in WSL tries the usual ones (`GIT~1` to `GIT~4`).
- In a case-sensitive folder, Windows programs must use the exact spelling, too (`readme.md` does not find `README.md` there).
    This can be undone only on an empty folder.
- Checked on Windows 11 with Docker Desktop, with a project in an `ocbox casedir` folder: `ocbox shell -c 'echo x >> .GIT/config; echo x >> GIT~1/config; echo x >> .SANDBOX/Dockerfile; mv .GIT .git-alt'` fails in all four parts (`GIT~1` is a valid short name for `.git` there and read-only through the additional mount), `git status` then works normally on the host.
    The same applies to a repo in a subfolder: `subfolder/inner/.git/CONFIG` is a new, separate file there, next to the untouched `config`, and git ignores it.
    The sandbox does not reach the flag itself: the attribute `system.wsl_case_sensitive` does not exist over Docker Desktop's file sharing ("Operation not supported").
    `ocbox` still checks the flags once more at the end of the session and warns if one is missing.

## What the protection does not cover

In principle, the protection remains a list of single files that git runs or reads as config (`config`, `hooks`, `commondir`, `config.worktree`, hooks path, included files).
It does not include programs that a config names and that are in the working folder: a filter (`filter.<name>.clean = ./tools/clean.sh`), a `textconv`, a merge driver, an alias with `!./script`.
The config is read-only, the program is not, and git runs it the way the agent left it, a filter even with `git status` (reproduced with Git 2.43).
In a repo with such entries, the same applies to these files as to `Makefile` and `package.json`: look at them before you work with them on the host.
After a session, `.git` is not entirely trustworthy, `ocbox` reduces the risk.
An alternative would be a separate clone for the agent in the sandbox home, from which the host gets the commits with `git fetch`, see [Ideas](../development/ideas.md).

For `package.json` scripts, `Makefile`, `.envrc` and `.husky/`, only a review helps before you run them on the host.
The same applies to `.devcontainer/` (an editor builds and starts containers on the host from it) and for the OpenCode files of the project (`opencode.json`, `.opencode/` with plugins and MCP commands) if someone starts OpenCode in the same folder without the sandbox, too.

## Symlinks in the project

The agent can create symlinks in the project that point out of the project.
On Linux, the project has the same path in the sandbox as on the host, so the agent knows the real paths (`/home/<name>/.ssh/…`, absolute or as `../../`).
In the sandbox, such a link leads nowhere or into the container.
On the host, it points to the real file, and every program there that follows it reads or writes that file: an editor that opens and saves the file, `cp -L` or `tar -h`, a build that writes to a linked folder, an AI tool on the host that reads the file and passes it on.
Git stores only the link itself, not the target.
`ocbox` itself (for `.sandbox`, the draft, the sources of the mounts) follows no such link, see above and [Project images](project-images.md).
You see new links on the host with `find . -type l -newer <file from the start>` or in `git status`, as long as they are not in an ignored folder.

## Editor settings

An editor on the host runs what is in the settings of the project: VS Code the tasks and launch configurations from `.vscode/` and the programs whose paths are in `settings.json` (interpreter, git, formatter), the JetBrains IDEs the run configurations and external tools from `.idea/`.
What the agent writes there runs later on the host, like a git hook.
With `OCBOX_EDITOR_READONLY=1` (in `settings`), `ocbox` mounts `.vscode/` and `.idea/` in the start folder read-only.
As mount points, they cannot be renamed or deleted either.
The editor on the host still writes to them, the agent still reads them.

- The setting is off by default: with it, the agent can no longer create or change a launch configuration or an editor setting, not even if you ask it to.
- If one of the folders is missing at the start, `ocbox` does not create it (an empty `.idea/` in every project would be a nuisance).
    The agent can then create it in the session.
    At the end of the session, `ocbox` warns about a folder that came into being this way, and from the next start on it is read-only.
- If one of the folders is a symlink, `ocbox` does not start with the setting, for the same reason as with `.git/hooks`.
- Only the folders directly in the start folder are protected, not `.vscode/` in subfolders and no `*.code-workspace` files.
    On drives that ignore letter case, the same applies as for `.git`, see above.

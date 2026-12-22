# Terms

| Term | Meaning |
|---|---|
| Project | The git root of the folder `ocbox` is started in, without git the folder itself. The sandbox home, the allowlist and the project image belong to the project. Still, only the folder you start in is mounted, see [Project and start folder](#project-and-start-folder) |
| Sandbox session | One run of `ocbox` or `ocbox shell`: a container with its own network. Not to be confused with the session in OpenCode, which `ocbox -- -c` continues |
| Image variant | Which sandbox image runs: `base`, `node`, `java`, `dotnet`, `full`, `browser` |
| Project image | The project's own image, built from `.sandbox/Dockerfile` on top of an image variant |
| Sandbox home | `/home/dev` in the container, separate for each project: OpenCode history and package caches |
| Allowlist entry | A host that programs in the sandbox may reach through the proxy: `ocbox allow` |
| Host request of the project | Hosts that a repo suggests in `.sandbox/allowlist.txt`. They apply only after a "y" in the terminal |
| Web tools | `research_fetch` and `research_search`, the AI's only way to the open web |
| Web approval | The answer in the dialog (or in `ocbox approvals`) to a request of the web tools |
| Image approval | The "y" in the terminal before `ocbox` builds a new or changed project image |

## Project and start folder

`ocbox` mounts only the folder it is started in.
The sandbox home, the allowlist and the project image, however, belong to the project, that is, to the git root.
If you start in a subfolder of a repo (`repo/src`), the sandbox sees only this subfolder: there is no `.git` in it, git does not work in the sandbox, and the AI cannot write drafts to `.sandbox/draft/`.
`ocbox` says so at the start.
To work with git, start in the git root.

In a folder without git, `ocbox allow <host>` applies only to sessions that start exactly there.
`ocbox` points this out.
For all projects, use `ocbox allow -g`.

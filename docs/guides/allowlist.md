# Allowing hosts

`ocbox allow <host>` in the project folder (or a subfolder) allows the host only for sessions of this project.
The project is the git root, otherwise the folder.
`ocbox allow -g <host>` applies to all projects, for example for a repository manager.
`ocbox allowlist` shows both lists, `ocbox project` the one of the project.

An entry works at once: just repeat the denied command in the sandbox, a restart is not needed.
`ocbox blocked` shows what was missing, along with the matching `ocbox allow` lines.
The names there come from the sandbox.
Allow only hosts that you know and that the project needs.

Often the agent asks you to allow a host ("please run `ocbox allow cdn.example.com`").
That is why `ocbox allow <host>` says below each entry what the proxy has seen of it:

```
ocbox: allowed for project shop: cdn.example.com
  blocked in the last 2h (14)
```

If it says `not blocked in the last 2h: no session asked for it`, no session of the project has asked for the name in that time (with `-g`: no session at all).
That is normal if you allow a host in advance.
If the name came from the agent, it is worth a second look: a typo, or a name it only assumes.
If the proxy is not running, the line is missing.

An allowed host does not expire.
Next to each of your own entries, `ocbox allowlist` shows the day it was added (`# added 2026-12-10`), and `ocbox disallow <host>` removes it again.

**Package registries** (npm, PyPI, Maven Central, Gradle, NuGet) are not allowed by default.
What a session installs into the system is gone with its container.
Tools and packages that a project always needs therefore belong in the [image of the project](project-image.md): your computer builds it, and there the registries are reachable.
If a project still needs a registry during the session, for example for tools that change often, `ocbox project init <variant>` puts them into `.sandbox/allowlist.txt` as comments: remove the `# ` in front of the lines.
Without `.sandbox/`, allow them one by one, for example `ocbox allow registry.npmjs.org`.
If your team has a repository manager (Nexus, Artifactory, …), it is the better way: it is listed once in `proxy/allowlist.d/` of the team build, no project needs public registries then, and it allows only downloads, see [Known limits](../security/limits.md#package-registries).

If a project always needs certain hosts, it can suggest them in `.sandbox/allowlist.txt` (one line per host, same format as for `ocbox allow`).
This is only a request: at the next start, `ocbox` shows the hosts that are still missing and asks `Allow these hosts for this project? [y/N]`.
Only then do they get onto the list on your own computer.
It asks once per version of the file.
Entries that open more than one host (`.com`, a network larger than /16, a name without a dot, `localhost`, `host.docker.internal`) are never added from the file, and `ocbox` names them at the start.
If you need one of the first three, add it yourself with `ocbox allow`.
For a port of your computer there is `ocbox forward`.
If the same start also asks you to approve a project image, both come in one question: `Build this image and allow these hosts for this project? [y/N/i]`, with `i`, `ocbox` builds only the image.
The reasons are explained under [Allowlist per project](../security/proxy.md#allowlist-per-project).

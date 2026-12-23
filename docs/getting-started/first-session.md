# Your first session

`cd <project> && ocbox` starts OpenCode in the sandbox.
This is what can come up, in this order:

1. **Notices and questions in the terminal**, before OpenCode takes over the screen.
    Most starts have none of them.
    - `Pull now? [y/N]`: The registry has newer images, see [Updating images](../guides/updating-images.md).
    - `Build this image? [y/N]`: The project brings a new or changed `.sandbox/Dockerfile`.
        `ocbox` shows the content or the change.
        Read it first, then answer, see [A custom image per project](../guides/project-image.md).
    - `Allow these hosts for this project? [y/N]`: The project suggests hosts in `.sandbox/allowlist.txt`, see [Allowlist per project](../guides/allowlist.md).
    - `looking for git repositories in this folder …` or `asking the registry for newer images …`: A step takes longer than two seconds, and `ocbox` says what it is doing.
        This can be the search for git repos in a large folder or the daily question to the registry.
    - `Press Enter to start the session`: `ocbox` has printed a security warning and waits so that you read it.
        What the warnings mean is described under [Messages and what to do](../reference/messages.md).
    - **The status line** comes last at every start and stays in the terminal after the session.
        It says what the session runs with: `ocbox: shop · image: java · project allowlist (3) · host ports: 3000 · web tools: dialog`.
        These are the project, the image (with `+ project image` if the project brings its own), the number of hosts on the project's list, the ports of your computer and how web requests are approved (`dialog`, `ocbox approvals` or `off`).
        Only where they apply, these follow: `docker arguments: …` (from `OCBOX_DOCKER_ARGS`), `from the environment: …` (the names of the settings that come from the environment instead of `settings`, the warning about it names the values) and `runs as root`.
2. **OpenCode starts.**
    Switch the model with `/models`.
    The AI works in the project folder, and programs such as `npm` or `mvn` reach only the hosts on the allowlist.
3. **The approval dialog** appears as soon as the AI wants to read a web page or search the web, see [The approval dialog](../guides/approval-dialog.md).
4. **At the end** of the session, `ocbox` sums up what was left behind.
    A session without incidents ends without output.
    - Hosts the proxy denied in this session, with the `ocbox allow` lines ready to use.
    - Web requests that were denied or stayed without an answer.
    - A draft of the AI in `.sandbox/draft/`, with a pointer to `ocbox project apply`.
    - Warnings, for example about new git repos, an unfinished rebase or new files in the OpenCode configuration of the sandbox home.

**Closing the terminal** instead of leaving OpenCode ends the session at once.
The next start in the same folder then shows the warnings, and `ocbox blocked` shows the denied hosts.

**What the AI can read:** everything in the mounted folder, including `.env` files, local configuration and the git history.
`ocbox` does not look for secrets and does not warn about them.
Credentials the AI must not see do not belong in the project folder.
It can send them out only through hosts on the allowlist and through web requests that you approve.

## Asking the AI

The image comes with three skills that OpenCode loads when needed: `sandbox` (how the sandbox works, network, web tools, limits and all `ocbox` commands), `sandbox-image` (project image, variant and hosts as a draft) and `sandbox-browser` (testing web apps in the browser, in the `browser` variant).
So you can ask the AI directly, for example "Why does `npm install` fail?" or "How do I allow a host?", and get the matching `ocbox` commands.
You have to run them yourself on the host, the AI cannot call `ocbox`.
Ask in your own language: the skills are English, but they tell the AI to answer in the language you write in.
With `@sandbox` in the prompt you load a skill by hand.

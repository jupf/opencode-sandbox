# ocbox

`ocbox` starts [OpenCode](https://opencode.ai) in a Docker sandbox.
The agent works on your project, but it sees only the project's folder and reaches the network only in ways you know: hosts you allow, web pages you approve one by one, and your team's LLM server, without its key.

![Network layout: The sandbox is attached to an internal network. Only the LLM gateway, the proxy and the fetcher lead outside.](images/network.svg)

## Quick start

On Linux or in WSL, with Docker and `sudo apt install curl zenity xdotool`:

```bash
curl -fsSL https://files.example.internal/opencode-sandbox/install.sh | bash
```

```bash
cd ~/projects/my-project && ocbox
```

The address of the installer depends on where your team publishes it.
On Windows it also works [without a WSL distribution](getting-started/windows.md).

## Where to find what

| I want to … | Page |
|---|---|
| install `ocbox` | [Installation](getting-started/installation.md), [Windows](getting-started/windows.md) |
| know what happens at the first start | [Your first session](getting-started/first-session.md) |
| allow a host because a build hangs | [Allowing hosts](guides/allowlist.md) |
| add a tool that is missing in the sandbox | [A custom image per project](guides/project-image.md) |
| understand an error or a warning | [Troubleshooting](guides/troubleshooting.md), [Messages](reference/messages.md) |
| look up a command or a setting | [Commands](reference/commands.md), [Configuration](reference/configuration.md) |
| know what the sandbox promises and what it does not | [Guarantees and non-guarantees](security/guarantees.md) |
| understand how it is built | [Architecture overview](security/index.md) |
| set it up for a team | [Build configuration](development/build.md), [Publishing with CI](development/ci.md) |
| change something in it | [Development](development/index.md), [Decisions](development/decisions.md) |

Status: prototype.
What has been checked is listed under [What is tested](development/tested.md).

# Threat model

What the sandbox should protect against and what it relies on:

- **The attacker is the agent itself.**
    It runs any shell command and can be controlled by a prompt injection: from a web page, a package, a file in the repo or a tool result.
    A repo that you clone and open in the sandbox is not considered trustworthy either.
- **What is protected:** the user's computer (files outside the project, services on the host, code execution outside the sandbox), other projects (code, history, caches) and the way out: code and secrets should not leave the computer without the user's involvement.
- **What is trusted:** the Docker daemon and the kernel as the boundary of the container, the images (base images by digest, downloads by hash), your own LLM server and the user, who reads approvals before confirming them.
    Whether the images on the computer are still the ones that `ocbox` built or pulled is checked at every start, see [Images](images.md).
    This also includes the registry from which `ocbox pull` gets the images by tag, and the location from which `ocbox` is installed: whoever can write to the registry controls the sandbox, the proxy, the fetcher and the LLM gateway.
    A binary with a built-in registry pulls only from that one (or takes images built locally), and a release starts only the images of its own version.
    Whoever can change the download location replaces the program and the checksum together, because the installers get both from the same place.
    The checksum detects a corrupted download, not a tampered one.
- **What the agent may see and change:** the mounted project folder with everything in it (including `.env` files there), its home per project, the token for the [LLM gateway](llm-gateway.md) (not the key of the LLM server) and the harmless settings from the git configuration (name, email, line endings).
    It can change everything in the project folder.
    What the host later runs from there is only partly protected, see [What the host runs later](git-and-editor.md).
- **Not covered:** leaks through permitted channels (approved URLs, hosts on the allowlist and services that run at the same CDN under the same address, the LLM server) and everything the user starts on the host from the project.

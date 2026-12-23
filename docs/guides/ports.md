# Host ports in the sandbox

If something runs on `localhost` of your computer that the sandbox should reach (the dev version of your app, a tunnel, an MCP server), `ocbox forward <port>` brings the port into the sandbox of the project:

```bash
ocbox forward 3000        # localhost:3000 of your computer is localhost:3000 in the sandbox
ocbox forward             # list of the project's ports
ocbox unforward 3000
```

- In the sandbox, the port has the same number and is also on `localhost`.
    An app therefore behaves in the browser of the sandbox (variant `browser`) as in your own browser: fixed addresses such as `http://localhost:8080/api`, login redirects and cookies work.
- It applies per project and from the next session on.
    At the start, the ports are in the status line (`host ports: 3000`).
    If the list is new for the folder or has changed, the start waits once for Enter.
- It is enough if the service on your computer listens only on `127.0.0.1`, for example a container with `-p 127.0.0.1:3000:3000` or an SSH tunnel.
    If it is not running at the moment, the sandbox still accepts the connection and closes it again at once (with `curl` "Empty reply from server").
- It is the only way to `localhost` of your computer.
    It does not work through the allowlist: `ocbox allow` does not accept `localhost` and `host.docker.internal`, and the proxy does not connect there.
- Only TCP, and only the named ports.
    The port must be free in the sandbox.
    If it is taken there, only this port is missing, and the others are forwarded.
    At the end of the session, `ocbox` says what did not work.
- At the end of the session, `ocbox` says for each port how much went through it: `host ports used: 3000 (41 connections, 2.3 MB sent, 812 B received)`.
    "sent" is what the sandbox sent to the service.
- **What you open with it:** The AI can use everything that the service behind the port offers, and everything that this service reaches.
    An app with internet access that runs code from the project folder is a way to the internet for the AI, past the allowlist and the approval dialog.
    A database port exposes the data, the port of the Docker API exposes the whole computer.
    More on this under [Security: Host ports](../security/ports.md).

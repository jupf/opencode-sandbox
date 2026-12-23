# Host ports

The network of the session has no way to the computer.
`ocbox forward <port>` brings single ports of its `localhost` into the sandbox of a project without changing this network.
It is the only way there: through the allowlist and the proxy, `localhost` of the computer cannot be reached, not even under the name `host.docker.internal`, see [The computer itself](proxy.md#the-computer-itself).
The list is in the config folder (`forward/<project>-<hash>.txt`) and is written only by `ocbox` on the host.
No port can be requested from within the project folder.

- **Two helper containers per session**, both from the image of the LLM gateway with its program in `ports` mode, without its `env` file and without tokens, without capabilities, with a read-only root:
    - `<container>-ports-in` shares the network namespace of the sandbox (`--network container:<container>`) and listens there on `127.0.0.1:<port>`.
        It is a separate container: the agent does not see its process, cannot end it and cannot point it at another destination.
    - `<container>-ports-out` connects to `<port>` on `localhost` of the computer.
        If Docker runs directly on the computer, it is attached to the host's network for that and also reaches services that listen only on `127.0.0.1`.
        With Docker Desktop, it is attached to Docker's default network and uses the name `host.docker.internal`.
- **There is no network in between:** The two meet in Unix sockets (`<port>.sock`) in a volume that only they mount.
    It is a tmpfs and disappears with the session.
    The outer container accepts no connection from a network, and the inner one has no other network than the sandbox.
- **Only the named ports:** The destination is fixed on the command line of the outer container, the sandbox cannot choose it.
    Another port of the computer is as unreachable from the sandbox as without forwarding.
- **Start and end:** The helper containers start as soon as the container of the session is running and are removed with it.
    Remains of an aborted session are cleared away by the next `ocbox`.
    It removes only containers and volumes that carry the name `ocbox` gave them for the session.
    The label alone is not enough, because an image passes it on to its container.
- **Log:** The outer container counts the connections and the bytes in each direction per port.
    `ocbox` stops it at the end of the session, reads the numbers from its log and names them in one line (`host ports used: …`).
    Contents are not recorded.
    The numbers are the only trace of what went over a port: the logs of the proxy, the web tools and the gateway do not see these connections.
- **Which computer:** `ocbox` recognizes Docker Desktop by its name in `docker info`.
    With any other Docker, the outer container is attached to the network of the computer that the Docker daemon runs on.
    If that is a VM (Rancher Desktop, Colima, OrbStack, Docker in a WSL distribution) or a remote computer (`DOCKER_HOST`), the port is the one of its `localhost`, not of your own computer.
- **Limit:** The port is as powerful as the service behind it.
    What this service can do and reach, the agent can do and reach through it, too.
    If the service runs code from the project folder (dev server with hot reload, a container that mounts the project folder), the agent writes this code, triggers it through the port and reads the answer: if the service has internet access, credentials in its environment or further volumes, the agent has them, too, past the allowlist and the approval dialog.
    The only help against this is what you set up in front of the service yourself, for example an internal Docker network for the dev stack.

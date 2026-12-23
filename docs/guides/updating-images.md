# Updating images

The images apply to the whole computer, not to one project: one pull is enough for all projects with the same image variant.

A release of `ocbox` (version `vX.Y.Z`) starts only the images with its version in the tag (`opencode-sandbox:v1.4.0-full`, `opencode-sandbox-proxy:v1.4.0`, …).
This way the program and the images always fit together.
Newer images come with the next release, which you get with `ocbox update`.
Under the same version, the images change only if CI rebuilds them.

- **Automatic check:** At the start of a session, `ocbox` asks the registry at most once a day whether there is something newer for the proxy, the fetcher or the image variant being started.
    It compares only checksums and downloads nothing.
    If there is something, `ocbox` asks once `Pull now? [y/N]`.
    In the same check, `ocbox` looks whether there is a newer release and then names it.
    An "n" holds until the next check on the following day.
    Without a terminal, without a registry (images built locally) or without an answer from the registry, `ocbox` does not ask.
    `OCBOX_UPDATE_CHECK=0` turns the check off.
    It needs the Docker plugin `buildx` (included with Docker Desktop and the Docker packages).
- **By hand:** `ocbox pull` gets the proxy, the fetcher, the LLM gateway and all image variants you already have locally.
    `ocbox pull java` gets a particular one.
    A variant that is still missing is pulled by `ocbox` at the first start of a project that needs it.
- **Proxy, fetcher and LLM gateway** are restarted by `ocbox` itself with the new images after a pull if no session is running.
    Otherwise it says that `ocbox restart` is still to be done.
- **Project images** are rebuilt by `ocbox` at the next start, because their base image has changed.
- **Images from a file** (`docker load`) start only after a question, because `ocbox` did not get them itself, see [Images](../security/images.md#when-a-y-is-right).
- `ocbox doctor` shows in the line `images:` whether the registry has something newer.

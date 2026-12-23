# Images

The images are what confines a session: the proxy enforces the allowlist, the fetcher asks on the host, the LLM gateway has the key of the LLM server.
In Docker, the name of an image (`opencode-sandbox-llm:v1.4.0`) is only a pointer, and other programs move it without a message:

- `docker compose build` in a project whose `compose.yaml` gives a service this name with `image:`
- `docker load` of a file that contains an image with this name
- `docker tag` and `docker build -t`

That is why `ocbox` does not rely on the name.

## What the start checks

- **Recorded IDs:** `ocbox` writes down the ID of every image that it builds or pulls, in `images.json` in the data folder.
    The ID is the hash of the content.
    For a build, it comes from the build itself (`docker build --iidfile`), not from a look at the name afterwards.
    No sandbox mounts this file.
- **Comparison before anything starts:** Every start compares the images of the proxy, the fetcher, the LLM gateway and the session with it, and so do `ocbox up`, `ocbox restart` and `ocbox doctor`.
    If an ID is different or unknown, `ocbox` names the images and asks once for all of them, the default is No.
    Without a terminal, nothing starts.
    After a "y", `ocbox` takes the images as its own and does not ask again.
- **The ID starts, not the name:** A name that is moved after the comparison changes nothing.
- **Running containers:** If the proxy, the fetcher or the LLM gateway was started from another image, `ocbox` replaces the container.
    Under a running session it may only be an earlier image of `ocbox`, otherwise no new session starts until `ocbox restart`.
- **Project images** are in the same record.
    If the image of a project is not the one that `ocbox` built, `ocbox` builds it again without a question, because its content is already approved (see [Project images](project-images.md)).
    A Dockerfile can only name its base, not give its ID.
    So `ocbox` compares the ID of the base before and after the build, and does not use the result if it has changed.
- **`ocbox doctor`** says in the line `IDs of the images:` whether `ocbox` built or pulled all of them, or which ones you confirmed.

## When a "y" is right

Answer the question with "y" only if you know where the images come from:

- You loaded them from a file with `docker load`, or built them with `docker build`.
- You use another Docker engine or another image store of the same engine: the same image can have another ID there.

Otherwise `ocbox pull` (with a registry) or `ocbox build` (with a repo checkout) gets the right images back.

## What this does not cover

- **Programs with access to Docker or to your files:** They can change the record, `ocbox` itself or the content of an image in Docker's storage.
    Access to Docker is as good as root on the computer.
    A signature would not change that: the key for it, or the check, would be on the same computer.
- **What is in an image:** `ocbox` records what comes from the registry or from the build, it does not rate it.
    Whoever can write to the registry controls the images, see [Threat model](threat-model.md).

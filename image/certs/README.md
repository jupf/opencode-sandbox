Put corporate root CA certificate(s) here as `*.crt` (PEM) before building –
needed when a TLS-inspecting firewall/proxy re-signs HTTPS traffic, or when
internal services (LLM server, registry) use certificates of an internal CA.

They are added to the system trust store, the Java truststore and used by
Node (`NODE_EXTRA_CA_CERTS`), Python and .NET. Files in this directory other
than `*.crt` are ignored. `*.crt` files are git-ignored – in CI inject them
from a secret/file variable (see `ci/`).

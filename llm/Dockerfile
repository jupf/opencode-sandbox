# LLM gateway: forwards the LLM requests of the sandbox to your LLM server and
# puts in the API key, which therefore never enters the sandbox (main.go).
# Runs in its own container with a direct way to that server; OpenCode
# reaches it via the session network as http://ocbox-llm:8080/v1.
FROM golang:1.27@sha256:3e9fdd830830e9c6005d172aefd8a14aa1fd193c9975c6cb244b7810173f6d1a AS build
# the server the gateway forwards to (build.conf or a CI variable)
ARG LLM_BASE_URL=https://llm.example.internal/v1
# It ends up in the ENV of this image: no user or password in it (the key
# comes from the env file when the container starts). The gateway refuses
# what is refused here (main.go).
RUN case "$LLM_BASE_URL" in http://*|https://*) ;; *) echo "LLM_BASE_URL must be an http(s) URL"; exit 1 ;; esac; \
    case "$LLM_BASE_URL" in *[\"\\\#\&[:space:]]*) echo "LLM_BASE_URL: contains \" \\ # & or whitespace"; exit 1 ;; esac; \
    case "$LLM_BASE_URL" in *\?*) echo "LLM_BASE_URL: contains a query"; exit 1 ;; esac; \
    authority="${LLM_BASE_URL#*://}"; authority="${authority%%/*}"; \
    case "$authority" in ""|:*) echo "LLM_BASE_URL names no host"; exit 1 ;; *@*) echo "LLM_BASE_URL: contains a user or password"; exit 1 ;; esac
ARG NETWORK_POOL=
RUN [ -z "$NETWORK_POOL" ] || echo "$NETWORK_POOL" | grep -Eqx '[0-9]{1,3}(\.[0-9]{1,3}){3}/[0-9]{1,2}' || { echo "NETWORK_POOL must be an IPv4 range such as 10.213.0.0/16"; exit 1; }
# root certificates for the connection to the server, with your own (certs/)
COPY certs/ /usr/local/share/ca-certificates/corp/
RUN find /usr/local/share/ca-certificates/corp -type f ! -name '*.crt' -delete; update-ca-certificates
WORKDIR /src
COPY go.mod main.go body.go buffer.go sessions.go limits.go ports.go probe.go litellm-fields.txt ./
RUN CGO_ENABLED=0 GOFLAGS=-buildvcs=false go build -trimpath -ldflags "-s -w" -o /ocbox-llm .

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /ocbox-llm /ocbox-llm
ARG LLM_BASE_URL=https://llm.example.internal/v1
# 1: also forward requests that make the server act itself (its own tools,
# MCP servers, files by address), see body.go
ARG LLM_SERVER_TOOLS=0
# 1: forward only requests whose top-level keys and block types are on the
# lists of body.go
ARG LLM_STRICT=0
# Address range of the docker networks ocbox creates, empty = Docker picks.
# Not for the gateway: ocbox reads it from this image (internal/oc/netpool.go).
ARG NETWORK_POOL=
ENV OCBOX_NETWORK_POOL=$NETWORK_POOL
ENV OCBOX_LLM_UPSTREAM=$LLM_BASE_URL OCBOX_LLM_SERVER_TOOLS=$LLM_SERVER_TOOLS OCBOX_LLM_STRICT=$LLM_STRICT
USER 65534:65534
EXPOSE 8080
ENTRYPOINT ["/ocbox-llm"]

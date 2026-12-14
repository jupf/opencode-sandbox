# LLM gateway: forwards the LLM requests of the sandbox to your LLM server and
# puts in the API key, which therefore never enters the sandbox (main.go).
# Runs in its own container with direct egress, like the fetcher; OpenCode
# reaches it via the session network as http://ocbox-llm:8080/v1.
FROM golang:1.27@sha256:69a66737734b5ce5a8fd0d5f4a6f2cfa052d4c5771d9617947b0603680551deb AS build
# the server the gateway forwards to (build.conf or a CI variable)
ARG LLM_BASE_URL=https://llm.example.internal/v1
RUN case "$LLM_BASE_URL" in http://*|https://*) ;; *) echo "LLM_BASE_URL must be an http(s) URL"; exit 1 ;; esac; \
    case "$LLM_BASE_URL" in *[\"\\\#\&[:space:]]*) echo "LLM_BASE_URL: contains \" \\ # & or whitespace"; exit 1 ;; esac
# root certificates for the connection to the server, with your own (certs/)
COPY certs/ /usr/local/share/ca-certificates/corp/
RUN find /usr/local/share/ca-certificates/corp -type f ! -name '*.crt' -delete; update-ca-certificates
WORKDIR /src
COPY go.mod main.go ./
RUN CGO_ENABLED=0 GOFLAGS=-buildvcs=false go build -trimpath -ldflags "-s -w" -o /ocbox-llm .

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /ocbox-llm /ocbox-llm
ARG LLM_BASE_URL=https://llm.example.internal/v1
ENV OCBOX_LLM_UPSTREAM=$LLM_BASE_URL
USER 65534:65534
EXPOSE 8080
ENTRYPOINT ["/ocbox-llm"]

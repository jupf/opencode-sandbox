# Research fetcher: a tiny MCP server (streamable HTTP) that fetches public
# web pages (GET only) and returns them as markdown/text.
# Runs in its own container without a route out (its way out is the egress
# container, egress.py in this image); OpenCode reaches it via the
# internal sandbox network as http://ocbox-fetch:8000/mcp.
# Every URL is approved on the host: `ocbox` connects via
# `docker exec -i ocbox-fetch python -I /app/approve_bridge.py` (see server.py).
FROM python:3.15-slim@sha256:614f36057c9e5cc2d5e0f537d9e6986170e27bc010d05aefe969ab3e11da9f5f
COPY certs/ /usr/local/share/ca-certificates/corp/
RUN find /usr/local/share/ca-certificates/corp -type f ! -name '*.crt' -delete; update-ca-certificates
ENV SSL_CERT_FILE=/etc/ssl/certs/ca-certificates.crt \
    PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1
# requirements.txt is the lock file of requirements.in: exact versions with
# hashes, the indirect packages too. Wheels only, so nothing is built and no
# setup script of a package runs here.
COPY requirements.txt /app/requirements.txt
RUN pip install --no-cache-dir --require-hashes --only-binary :all: -r /app/requirements.txt
COPY server.py base.py approval.py web.py extract.py providers.py approve_bridge.py extract_worker.py egress.py /app/
USER 65534:65534
EXPOSE 8000
CMD ["python", "-I", "/app/server.py"]

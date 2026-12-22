# Schnittstellen zwischen den Teilen

Der Wrapper `ocbox`, der Proxy, der Fetcher, das LLM-Gateway und das Sandbox-Image sind in Go, Python, Shell und Squid-Config getrennt geschrieben.
Was sie miteinander vereinbaren, prüft kein Compiler.
Diese Seite nennt jede Vereinbarung, wer sie schreibt, wer sie liest und wo sie definiert ist.
Wer eine Seite ändert, ändert die andere im selben Pull Request.

Die genauen Formate stehen im Code an der genannten Stelle, nicht hier.
Den Zusammenhang prüft `scripts/test-isolation.sh` mit echten Containern (CI-Job `isolation`), einzelne Verträge auch ein Unit-Test.

## Namen

Die Namen der Container und Netze stehen als Konstanten am Anfang von `internal/oc/sandbox.go`.
Andere Teile schreiben sie aus.

| Name | Bedeutung | Steht außerdem in |
|---|---|---|
| `ocbox-proxy`, Port 3128 | Proxy, als `HTTP_PROXY` jeder Session | `proxy/squid.conf`, `image/` (Maven, Java) |
| `ocbox-llm`, Port 8080 | LLM-Gateway, `baseURL` des Providers | `image/opencode/managed.jsonc`, `llm/` |
| `ocbox-fetch`, Port 8000, Pfad `/mcp` | Fetcher als MCP-Server `research` | `image/opencode/managed.jsonc`, `fetch/server.py` |
| `ocbox-fetch-egress`, Port 8001 | Weg des Fetchers nach außen | `fetch/egress.py`, `fetch/web.py` (`OCBOX_FETCH_EGRESS`) |
| `ocbox-egress`, `ocbox-fetch-net` | Netze der Infrastruktur | nur im Wrapper |
| `selfhosted` | ID des Providers in OpenCode | `image/opencode/managed.jsonc`, `image/opencode/set-models.sh` |

Labels, an denen `ocbox` seine Container, Netze, Volumes und Images erkennt, stehen bei ihrer Verwendung: `ocbox-sandbox-project`, `ocbox-sandbox-session-net`, `ocbox-version`, `ocbox-opencode-version` (`sandbox.go`), `ocbox-config` (`infra.go`), `ocbox-ports` (`forward.go`), `ocbox-sandbox-home` (`home.go`), `ocbox-network-pool` (`netpool.go`), `ocbox-sandbox-project-image` (`project.go`).
`ocbox-opencode-version` setzt `image/Dockerfile`, `ocbox-version` setzen die CI-Beispiele in `ci/` bei einem Release.

## Wrapper und Proxy

| Was | Schreibt | Liest | Definiert in |
|---|---|---|---|
| Allowlist des Benutzers und pro Projekt: `<ConfigDir>/allowlist.d/*.txt`, `projects/<key>.txt` | `ocbox allow`, `ocbox project apply` | `proxy/reload-allowlist.sh` unter `/etc/squid/allowlist.user.d` | `internal/oc/allowlist.go`, `projectallow.go` |
| Session zu Projekt: `<DataDir>/run/sessions/<container>.txt` | `registerSession`, Inhalt von `SessionEntry` | `proxy/reload-allowlist.sh` unter `/etc/squid/sessions` | `internal/oc/projectallow.go` |
| Neu laden: `docker exec ocbox-proxy reload-allowlist` | `reloadProxyErr` | `proxy/reload-allowlist.sh`, Ausgabe und Exit-Code | `internal/oc/infra.go` |
| Welche Einträge gültig sind | `NormalizeHost` | `normalize` im Skript | beide prüfen selbst; `allowentry_test.go` liest `squid.conf`, `projectallow_test.go` führt das Skript aus |
| Log des Proxys (`logformat sandbox`) | `proxy/squid.conf` | `parseBlockedHits` für `ocbox blocked` und die Zusammenfassung am Ende | `internal/oc/sessions.go`, `allowlist.go` |

## Wrapper und Fetcher

| Was | Schreibt | Liest | Definiert in |
|---|---|---|---|
| Freigabe: `docker exec -i ocbox-fetch python -I /app/approve_bridge.py`, eine JSON-Zeile pro Nachricht | Fetcher fragt, `ocbox` antwortet | beide | Protokoll im Kopf von `fetch/approve_bridge.py`, Gegenseite `internal/oc/approvals.go` |
| Wer fragt: Adresse des Aufrufers | Fetcher (`client`) | `ProjectForIP` findet über das Session-Netz das Label `ocbox-sandbox-project` | `internal/oc/approvals.go` |
| Umgebung des Fetchers: `OCBOX_FETCH_EGRESS`, `OCBOX_LLM_HOST`, `APPROVE_SEARCH_RESULTS` | `App.Up` | `fetch/web.py`, `fetch/server.py` | `internal/oc/infra.go` |
| Such-Key und Anbieter: `OCBOX_SEARCH_API_KEY`, `OCBOX_SEARCH_PROVIDER` aus der env-Datei des Benutzers | `splitEnvFiles` nach `<DataDir>/run/fetch.env` (nur an den Fetcher, nie an die Sandbox) | `fetch/providers.py`, `fetch/server.py` | `internal/oc/llmenv.go` |
| Stand der Freigaben: `/tmp/approvals-status.json` im Container | `fetch/approval.py` (`STATUS_FILE`) | `ocbox status` über `docker exec … cat` | `internal/oc/sessions.go` |
| Log des Fetchers | `fetch/approval.py` (die Entscheidungen) und die übrigen Module in `fetch/` | `ocbox fetchlog`, Zusammenfassung am Ende einer Session | `internal/oc/sessions.go` |

Die übrigen Umgebungsvariablen des Fetchers (`APPROVE_*`, `FETCH_MAX_BYTES`, `EGRESS_*` und weitere) setzt niemand von außen, sie haben ihre Standardwerte in der Datei unter `fetch/`, die sie liest.

## Wrapper und LLM-Gateway

| Was | Schreibt | Liest | Definiert in |
|---|---|---|---|
| Build-Einstellungen im Image: `OCBOX_LLM_UPSTREAM`, `OCBOX_LLM_SERVER_TOOLS`, `OCBOX_LLM_STRICT`, `OCBOX_NETWORK_POOL` | `llm/Dockerfile` aus `build.conf` | Gateway beim Start, `ocbox` über `docker image inspect` (`llmImageEnv`) | `llm/Dockerfile`, `internal/oc/llmenv.go`, `netpool.go` |
| Key des LLM-Servers: `<DataDir>/run/llm.env` | `splitEnvFiles` aus der env-Datei des Benutzers | Gateway (`OCBOX_LLM_API_KEY`) | `internal/oc/llmenv.go`, `llm/main.go` |
| Token einer Session: `<DataDir>/run/llm-sessions/<container>.txt` mit Token, Subnetz und Limits | `llmSession`, `LLMLimits.fields` | Gateway unter `/run/ocbox-llm/sessions`, lehnt unbekannte Felder ab | `internal/oc/llmsession.go`, `llm/sessions.go` |
| Zahl der Anfragen: `<DataDir>/run/llm-counts/<container>.txt` | Gateway unter `/run/ocbox-llm/counts` | `ocbox status` über `docker exec ocbox-llm /ocbox-llm usage`, `ocbox` löscht nur | `llm/limits.go`, `internal/oc/sessions.go` |
| Grund einer Ablehnung: Antwort-Header `X-Ocbox-Llm` | Gateway | `ocbox doctor` (Skript in `doctor.go`) | `llm/main.go` |
| Betriebsarten des Binarys `/ocbox-llm`: ohne Argument Gateway, `ports`, `probe`, `usage` | `ocbox forward` (`forward.go`), `ocbox doctor` (`hostProbe`), `ocbox status` | `llm/main.go` | `llm/ports.go`, `probe.go`, `limits.go` |

## Wrapper und Sandbox-Image

| Was | Schreibt | Liest | Definiert in |
|---|---|---|---|
| Argumente von `docker run`: Mounts, Grenzen, Proxy-Variablen, Benutzer | `BuildRunArgs` | `image/entrypoint.sh`, OpenCode | `internal/oc/sandbox.go` |
| Token als `OCBOX_LLM_API_KEY`: `<DataDir>/run/llm-tokens/<container>.env`, nach der env-Datei des Benutzers | `llmSession` | Provider in `image/opencode/managed.jsonc` | `internal/oc/llmsession.go` |
| Config des Benutzers und der Session: `opencode.jsonc`, `OPENCODE_CONFIG_CONTENT` | `ocbox` | OpenCode, die Managed Config unter `/etc/opencode` gewinnt | `internal/oc/sandbox.go` |
| Modelle und Provider | `ocbox build` prüft `models.jsonc` und `build.conf` | `image/opencode/set-models.sh` setzt sie beim Build ein | `internal/oc/settings.go`, Tests in `models_test.go` lesen `image/Dockerfile` |
| Kommandos und Varianten, die die KI kennt | `ocCommands`, `Variants` | `image/opencode/skills/*/SKILL.md` | `internal/oc/skills_test.go` hält beide gleich |
| Projekt: `.sandbox/config`, `Dockerfile`, `allowlist.txt`, `draft/` | Benutzer, in `draft/` der Agent | `ocbox` beim Start und bei `ocbox project apply` | `internal/oc/project.go`, `draft.go`, Vorlagen in `config/` |

## Build und CI

| Was | Steht in |
|---|---|
| Namen der Build-Einstellungen | `build.conf.example`, `BuildConfKeys` und `GatewayConfKeys` (`internal/oc/settings.go`), `ARG` in den Dockerfiles, Variablen in `ci/` |
| Tags der Images | `imageTag`, `sideTag` (`internal/oc/settings.go`), `ocbox build`, `ci/` |
| Tool-Images | `tools/Dockerfile`, gelesen von `Makefile`, `install.cmd`, CI und Pre-Commit-Hook |
| Platzhalter `__OCBOX_DOWNLOAD_URL__` | `install.sh`, `install.cmd`, ersetzt von `make installers` |
| Namen der Release-Dateien `ocbox-<os>-<arch>`, `SHA256SUMS` | `Makefile` (`dist`), `install.sh`, `install.cmd`, `internal/oc/selfupdate.go` |

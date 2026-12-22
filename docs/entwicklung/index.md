# Entwicklung

Für alle, die am Repo arbeiten, eigene Images bauen oder die Verteilung im Team einrichten.

Wer Code oder Doku ändert, beginnt mit [AGENTS.md](https://github.com/jupf/opencode-sandbox/blob/main/AGENTS.md): Prüfbefehle, Checklisten für neue Kommandos, Einstellungen und Meldungen, Regeln für Texte.
Was die Teile miteinander vereinbaren, steht in [Schnittstellen](schnittstellen.md), was mit Absicht so ist, in [Entscheidungen](entscheidungen.md).

## Repo-Checkout

```bash
git clone <repo> ~/opencode-sandbox && ~/opencode-sandbox/install.sh
```

Aus einem Checkout heraus baut `install.sh` das Binary selbst, mit lokalem Go oder in einem `golang`-Container, und ruft `bin/ocbox setup` auf. Das trägt `OCBOX_REPO` in die Settings ein, damit `ocbox build` den Checkout findet. Danach:

- `build.conf.example` nach `build.conf` kopieren (git-ignored) und `LLM_BASE_URL` (z.B. `https://llm.example.internal/v1`) eintragen, bei einem Endpoint mit Anthropic-API auch `LLM_API=anthropic`, außerdem `image/opencode/models.example.jsonc` nach `models.jsonc` kopieren und die Modelle anpassen, siehe [Build-Konfiguration](build.md)
- `env` und `opencode.jsonc` wie unter [Konfiguration](../referenz/konfiguration.md)

```bash
ocbox build full
```

Firmen-CA (nur nötig bei TLS-Inspection durch Firewall/Proxy oder internen Zertifikaten): die Root-CA als `*.crt` nach `image/certs/` legen, **bevor** gebaut wird. `ocbox build` kopiert sie auch nach `fetch/certs/`.

Die `modelID` in `models.jsonc` muss zu dem passen, was der Server unter `/v1/models` liefert.

Danach im Projekt starten:

```bash
cd ~/projekte/mein-projekt && ocbox
```

## Repo-Struktur

```
AGENTS.md                    Einstieg für die Arbeit am Repo (KI-Agenten und Menschen): Prüfbefehle, Checklisten, Regeln; CLAUDE.md verweist darauf
cmd/ocbox/                      Wrapper (main)
internal/oc/                 Wrapper-Logik + Tests (platform_*.go = Plattform-Teil, *_windows.go = Windows)
Makefile                     build / test / lint / dist (build, test und dist auch per docker-*)
install.sh                   Installer (curl | bash von der Datei-Ablage, oder Build aus dem Checkout)
install.cmd                  Installer für Windows (Download von der Datei-Ablage, oder Build aus dem Checkout)
image/                       Sandbox-Image (Varianten als Build-Targets)
  opencode/managed.jsonc     Managed Config → /etc/opencode/opencode.jsonc
  opencode/AGENTS.md         Hinweise für die KI in jeder Session (Netzfehler) → /etc/opencode/AGENTS.md
  opencode/skills/           Skills für die KI (sandbox, sandbox-image, sandbox-browser) → /etc/opencode/skills
  browser/                   Playwright MCP (package.json + Lockfile) und link-browsers.sh für die Variante browser
  java/                      JDK-Truststore + Proxy, Maven settings.xml
  certs/                     Firmen-CA (*.crt, git-ignored)
proxy/                       Squid + Allowlist
fetch/                       Recherche-MCP-Server (Python), eigener Container
  server.py                  die Tools fetch und search, was eine Session schon durfte, der MCP-Server
  approval.py                Freigabe auf dem Host: Warteschlangen je Session, Bridge, Status
  web.py                     welche URLs gelten, Auflösen und Anpinnen der Adresse, Größen- und Zeichensatzgrenzen
  extract.py                 startet je Seite extract_worker.py (HTML-Parser als eigener Prozess)
  providers.py               Suchanbieter: Endpoint, Anfrage, Ergebnisse
  base.py                    Log und Ablehnungen (Blocked, Denied, NoAnswer)
  approve_bridge.py          Bridge für die Host-Freigabe (docker exec)
  egress.py                  Weg des Fetchers nach außen, eigener Container
  test_server.py             Unit-Tests
llm/                         LLM-Gateway (Go, eigenes Modul): setzt den Key des LLM-Servers ein; im Modus `ports` die Weiterleitung von Ports des Rechners (`ports.go`), im Modus `probe` der Lauscher für die Host-Prüfung von `ocbox doctor` (`probe.go`), im Modus `usage` die Zahl der Anfragen pro Session für `ocbox status` (`limits.go`); Grenzen für Speicher und Verbindungen (`buffer.go`); Unit-Tests
config/                      Vorlagen für ~/.config/opencode-sandbox/ und .sandbox/ (ocbox project init), ins Binary eingebettet
ci/github-actions.example.yml  Tests, Images → ghcr.io, ocbox + Installer → GitHub Release
ci/gitlab-ci.example.yml     Tests, Images → Registry, ocbox + Installer → Datei-Ablage (GitLab CI)
ci/Jenkinsfile.example       dasselbe als Jenkins-Pipeline (mit Smoke-Test)
docs/                        diese Doku, zensical.toml baut daraus die Webseite (docs/pitch: Folien, nicht auf der Webseite)
tools/docs/                  Lockfile von Zensical
tools/Dockerfile             gepinnte Tool-Images (golang, gitleaks, ruff, docker), nur für Dependabot, wird nicht gebaut
ruff.toml                    Regeln für ruff (Python-Dateien in fetch/ und scripts/)
.github/dependabot.yml       Updates der gepinnten Images, Actions und Pakete
.github/workflows/docs.yml   baut die Webseite und veröffentlicht sie auf GitHub Pages
.github/workflows/update-pins.yml  wöchentlich OpenCode, sqlcmd (mit Hashes), Go-Version und die Pins in ci/ (scripts/update-pins.sh)
LICENSE                      MIT
SECURITY.md                  Sicherheitslücken privat melden
```

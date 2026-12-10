# Entwicklung

[← zurück zum README](../README.md)

Für alle, die am Repo arbeiten, eigene Images bauen oder die Verteilung im Team einrichten.

## Repo-Checkout

```bash
git clone <repo> ~/opencode-sandbox && ~/opencode-sandbox/install.sh
```

Aus einem Checkout heraus baut `install.sh` das Binary selbst, mit lokalem Go oder in einem `golang`-Container. Außerdem trägt es `OC_REPO` in die Settings ein, damit `oc build` den Checkout findet. Danach:

- `build.conf.example` nach `build.conf` kopieren (git-ignored) und `LLM_BASE_URL` (OpenAI-kompatibler Endpoint, z.B. `https://llm.example.internal/v1`) sowie `LLM_MODELS` eintragen, siehe [Build-Konfiguration](#build-konfiguration)
- `env` und `opencode.jsonc` wie in [Getting Started](getting-started.md#konfiguration)

```bash
oc allow llm.example.internal
```

```bash
oc build full
```

Firmen-CA (nur nötig bei TLS-Inspection durch Firewall/Proxy oder internen Zertifikaten): die Root-CA als `*.crt` nach `image/certs/` legen, **bevor** gebaut wird. `oc build` kopiert sie auch nach `fetch/certs/`.

Modell-IDs stehen in `image/opencode/managed.jsonc` (siehe [Konzept](konzept.md#managed-config-und-policies)). Die Modell-ID muss zu dem passen, was der Server unter `/v1/models` liefert.

Danach im Projekt starten:

```bash
cd ~/projekte/mein-projekt && oc
```

## Build-Konfiguration

Was beim Bauen fest ins Image kommt, liegt im Repo, nicht in den User-Settings: Wer Images aus der Registry zieht, braucht davon nichts.

| Was | Wo |
|---|---|
| LLM-URL, Modelle, Standardmodell | `build.conf` (Vorlage `build.conf.example`, git-ignored) bzw. CI-Variablen gleichen Namens |
| Firmen-CA | `image/certs/*.crt` bzw. CI-Secret |
| Allowlist des Teams | `proxy/allowlist.d/*.txt` |

`build.conf` (Format `KEY=value`, wird geparst, nicht ausgeführt):

```
LLM_BASE_URL=https://llm.example.internal/v1
LLM_MODELS=coder=Qwen/Qwen3-Coder-30B-A3B-Instruct@131072/16384,fast=qwen2.5-coder:7b
LLM_DEFAULT_MODEL=coder
```

- `LLM_MODELS`: `schlüssel=modelID[@kontext/ausgabe]`, mehrere mit Komma. `modelID` ist genau das, was der Server unter `/v1/models` auflistet. Kontext und Ausgabe (Tokens) sind optional, sollten aber zum Server passen (bei vLLM `--max-model-len`). In OpenCode heißen die Modelle `selfhosted/<schlüssel>`, wechseln geht mit `/models` oder `oc -m selfhosted/fast`.
- `LLM_DEFAULT_MODEL`: Standard, sonst der erste Schlüssel.
- `oc build` prüft die Werte und reicht sie als `--build-arg` durch. `image/opencode/set-models.sh` schreibt die Modelle in die Managed Config. Ohne `build.conf` bleiben die Beispielwerte, `oc build` warnt dann.
- Nach einer Änderung `oc build`. Neue Sessions nutzen das neue Image.
- `OC_LLM_BASE_URL` in den User-Settings wird noch gelesen, wenn `build.conf` keine URL hat, mit einer Warnung.

## Veröffentlichen per CI

Die Idee: Eine Person (oder die CI) baut Images und Binary mit den Team-Einstellungen (LLM-URL, Firmen-CA, Allowlist) und veröffentlicht sie. Alle anderen installieren mit einem Befehl, siehe [Getting Started](getting-started.md).

In `ci/` liegen drei Beispiele, die dasselbe tun: `oc` testen und bauen, die Images bauen und pushen, Binary und Installer veröffentlichen.

| Beispiel | Images | Binary + `install.sh` | Installation |
|---|---|---|---|
| `ci/github-actions.example.yml` | ghcr.io | GitHub Release | `curl -fsSL https://github.com/<owner>/<repo>/releases/latest/download/install.sh \| bash` |
| `ci/gitlab-ci.example.yml` | beliebige Registry (GitLab, Harbor, Nexus, Artifactory, …) | Datei-Ablage per HTTP PUT (z.B. Nexus Raw, Artifactory Generic) | `curl -fsSL <FILES_URL>/opencode-sandbox/install.sh \| bash` |
| `ci/Jenkinsfile.example` | wie GitLab, mit Smoke-Test | wie GitLab | wie GitLab |

Dabei passiert:
- Die Binaries `oc-linux-amd64`, `oc-linux-arm64`, `oc-windows-amd64.exe` und `oc-windows-arm64.exe` plus `SHA256SUMS` werden veröffentlicht (`…/oc/<version>/` und `…/oc/latest/`).
- In `install.sh` wird die Download-URL eingesetzt (Platzhalter `__OC_DOWNLOAD_URL__`).
- Die Registry-Adresse kommt als `OC_DEFAULT_REGISTRY` ins Binary, `oc pull` braucht also keine Settings.
- LLM-URL und Modelle (`LLM_BASE_URL`, `LLM_MODELS`, `LLM_DEFAULT_MODEL`, dieselben Namen wie in `build.conf`), CA und Team-Hosts für die Allowlist kommen aus CI-Variablen bzw. Secrets in die Images.

Die Datei-Ablage sollte ohne Login lesbar sein, sonst funktioniert der `curl`-Befehl nicht. Die Registry darf einen Login verlangen, dann `docker login <registry>` vor `oc pull`.

Raw-URLs aus einem privaten Git-Repo (GitHub, GitLab) liefern ohne Token eine Login-Seite statt des Skripts. Deshalb veröffentlichen die Beispiele den Installer als Datei. Ohne CI geht es auch von Hand: `make dist`, `dist/*` irgendwo ablegen und den Installer mit `OC_DOWNLOAD_URL=<url> bash install.sh` starten.

**Achtung bei öffentlichen Registries:** Die Images enthalten die LLM-URL und die Allowlist des Teams. Für interne Setups die Pakete privat halten oder eine eigene Registry nehmen.

## Der Wrapper (Go)

`oc` ist ein einzelnes, statisch gelinktes Go-Binary ohne Abhängigkeiten außer der Standardbibliothek. Es ruft die `docker`-CLI auf, deshalb gelten Docker-Desktop-Kontexte, `DOCKER_HOST` und Registry-Logins wie gewohnt. Die Config-Vorlagen stecken im Binary, `oc init` braucht also keinen Repo-Checkout.

Bauen ohne lokales Go:

```bash
make docker-build
```

Tests und Linter:

```bash
make docker-test
```

Release-Binaries für Linux und Windows (je amd64/arm64) inklusive `SHA256SUMS` landen in `dist/`:

```bash
make docker-dist
```

Mit lokalem Go gehen dieselben Ziele ohne `docker-`-Präfix: `make build`, `make test`, `make dist`. `make build-windows` baut `bin/oc.exe`. `make vet` prüft auch den Windows-Build.

**`oc.exe` unter Windows bauen (ohne `make`):** Im Repo-Ordner, in PowerShell oder cmd.

Mit Go für Windows (`winget install GoLang.Go`):

```
go build -trimpath -ldflags "-s -w -X github.com/jupf/opencode-sandbox/internal/oc.Version=dev" -o bin\oc.exe ./cmd/oc
```

Ohne Go, nur mit Docker Desktop (PowerShell):

```
docker run --rm -v "${PWD}:/src" -w /src -e GOOS=windows -e GOARCH=amd64 -e GOFLAGS=-buildvcs=false golang:1.27 go build -trimpath -o bin/oc.exe ./cmd/oc
```

In cmd statt `${PWD}` `%cd%` schreiben. Aus der WSL geht auch `make build-windows`, die Datei liegt dann unter `\\wsl.localhost\<Distro>\…\bin\oc.exe`. Für eine Team-Registry kommt `-X github.com/jupf/opencode-sandbox/internal/oc.DefaultRegistry=<registry>` mit in `-ldflags`, sonst setzt man `OC_REGISTRY` in den Settings.

**Plattformen:** Linux (inkl. WSL2) und Windows (Docker Desktop). Alles Plattformspezifische steckt in `internal/oc/platform_linux.go` bzw. `platform_windows.go`: Config-Pfade, die Abbildung Host-Pfad → Container-Pfad, die Prüfung des Arbeitsordners, die `--user`-Argumente und der Start von `docker`. Dazu kommen unter Windows `dialog_windows.go` (Freigabe-Dialog über `user32.dll`) und `setup_windows.go` (`oc setup`/`oc uninstall`, Registry über `advapi32.dll`). Alles nur mit der Standardbibliothek (`syscall`). Die reinen Windows-Pfadfunktionen liegen ohne Build-Tag in `winpath.go`, ihre Tests laufen also auch unter Linux. Die CI führt alle Tests zusätzlich auf einem Windows-Runner aus. macOS kompiliert, `oc` verweigert dort aber den Start.

**Settings:** Die `settings`-Datei bleibt im Format `KEY=value` und wird geparst, nicht mehr ausgeführt. Unbekannte Schlüssel ergeben eine Warnung. Umgebungsvariablen (`OC_*`) haben Vorrang.

**Registry:** `OC_DEFAULT_REGISTRY` (Make-Variable, wird beim Bauen eingesetzt) legt fest, woher `oc pull` die Images holt. `OC_REGISTRY` in Settings oder Umgebung überschreibt das. `OC_REGISTRY=` (leer) schaltet auf lokal gebaute Images um.

## Was getestet ist (Docker 29, Linux)

- Direkter Zugriff und externe DNS-Auflösung aus der Sandbox sind blockiert. Über den Proxy kommt man nur auf Allowlist-Hosts.
- OpenCode 2.5.0 spricht über den Proxy mit einem OpenAI-kompatiblen Mock-Server. Der API-Key kommt aus der env-Datei, die TUI startet.
- `curl https://example.com` im Shell-Tool ergibt `CONNECT tunnel failed, response 403`.
- `research_fetch` erscheint als Tool. Ohne Freigabe wird es abgelehnt, auch wenn eine Projekt-`opencode.json` es erlauben will. *(Stand vor der Host-Freigabe, mit OpenCode 2.5.0.)*
- Host-Freigabe (Linux, Docker 29, ohne OpenCode): Ein direkter MCP-Aufruf per `curl` aus dem Netz `oc-internal` kommt nicht ohne Freigabe durch. Ohne laufendes `oc` wartet die Anfrage und wird beantwortet, sobald `oc approvals` startet. „n“ und „y“ werden korrekt umgesetzt, eine vorher getippte Eingabe gibt nichts frei. Ohne Antwort kommt nach `APPROVE_TIMEOUT` (im Test 6 s) `NO_ANSWER`, und der zenity-Dialog (Xvfb) bzw. die Terminal-Frage wird geschlossen. Der Dialog lehnt per Enter ab und gibt mit „Allow“ frei, der Exit-Code der Session kommt durch. Unit-Tests für den Fetcher prüfen u.a., dass vor der Freigabe kein DNS-Lookup passiert und die Verbindung an die geprüfte IP mit korrektem TLS-Hostnamen geht.
- `research_search` (ohne echten Tavily-Zugang): Die Suche erscheint im Dialog mit Suchbegriff und Projekt, nach „y“ geht der Aufruf an die API (im Test gegen einen lokalen Fake-Server mit Key-Header und gekappter Ergebniszahl), nach „n“ gar nicht. Ohne Key kommt `UNAVAILABLE`. Abrufe von Allowlist-Hosts laufen ohne Dialog durch, mit `OC_FETCH_TRUST_ALLOWLIST=0` wird gefragt. Die env-Datei wird so aufgeteilt, dass der Tavily-Key nicht in der Sandbox landet (Unit-Test).
- Der Fetcher blockiert `10.0.0.1`, `169.254.169.254` und `localhost`. Öffentliche Seiten kommen als Markdown zurück.
- Unter `full` laufen Node 24, npm, JDK 21, Maven (Download über den Proxy), .NET 10 (`dotnet new` und `build`), `psql` und `sqlcmd`.
- Schreibzugriffe auf `.git/hooks` und `.git/config` schlagen fehl, `git commit` funktioniert weiterhin.
- Der Go-Wrapper besteht dieselben Ende-zu-Ende-Tests: `init`, `build` (findet das Repo auch von außerhalb), `doctor`, `allow`/`disallow`/`blocked`, `run`, Sperren, Git-Schutz, Ablehnung von `$HOME`, TUI. Dazu kommen Unit-Tests (`make test`) und der Installer. Der One-Liner `curl … | bash` lief gegen eine nachgebaute Datei-Ablage (HTTP-Server) plus lokale Registry mit leerem Home: Download, Checksumme, `init`, `pull`, zweiter Lauf als Update, danach `oc doctor` mit den Registry-Images. Aus einem Checkout baut der Installer das Binary per Docker.

**Noch nicht getestet**: `oc.exe` nativ unter Windows mit Docker Desktop (Dialog, `oc setup`, Kontextmenü, WSL-Projekte über `wsl.exe`; bisher nur Unit-Tests und CI-Build), Docker Desktop unter Windows/WSL2 (zenity über WSLg nur mit 125 % Skalierung ausprobiert), die Host-Freigabe zusammen mit OpenCode in der TUI, die Policies gegen `webfetch`/`websearch` in OpenCode, eine echte Tavily-Suche, eine echte Firmen-CA mit TLS-Inspection, ein echter LLM-Server, die Websuche, die CI-Beispiele in echten Pipelines (nur gelintet), macOS.

## Repo-Struktur

```
cmd/oc/                      Wrapper (main)
internal/oc/                 Wrapper-Logik + Tests (platform_*.go = Plattform-Teil, *_windows.go = Windows)
Makefile                     build / test / dist (auch per docker-*)
install.sh                   Installer (curl | bash von der Datei-Ablage, oder Build aus dem Checkout)
image/                       Sandbox-Image (Varianten als Build-Targets)
  opencode/managed.jsonc     Managed Config → /etc/opencode/opencode.jsonc
  java/                      JDK-Truststore + Proxy, Maven settings.xml
  certs/                     Firmen-CA (*.crt, git-ignored)
proxy/                       Squid + Allowlist
fetch/                       Recherche-MCP-Server (Python) + Bridge für die Host-Freigabe, Unit-Tests
config/                      Vorlagen für ~/.config/opencode-sandbox/ (ins Binary eingebettet)
ci/github-actions.example.yml  Tests, Images → ghcr.io, oc + install.sh → GitHub Release
ci/gitlab-ci.example.yml     Tests, Images → Registry, oc + install.sh → Datei-Ablage (GitLab CI)
ci/Jenkinsfile.example       dasselbe als Jenkins-Pipeline (mit Smoke-Test)
LICENSE                      MIT
```

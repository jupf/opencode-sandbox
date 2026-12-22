# Entwicklung

[← zurück zum README](../README.md)

Für alle, die am Repo arbeiten, eigene Images bauen oder die Verteilung im Team einrichten.

Wer Code oder Doku ändert, beginnt mit [AGENTS.md](../AGENTS.md): Prüfbefehle, Checklisten für neue Kommandos, Einstellungen und Meldungen, Regeln für Texte.
Was die Teile miteinander vereinbaren, steht in [Schnittstellen](schnittstellen.md), was mit Absicht so ist, in [Entscheidungen](entscheidungen.md).

## Repo-Checkout

```bash
git clone <repo> ~/opencode-sandbox && ~/opencode-sandbox/install.sh
```

Aus einem Checkout heraus baut `install.sh` das Binary selbst, mit lokalem Go oder in einem `golang`-Container, und ruft `bin/ocbox setup` auf. Das trägt `OCBOX_REPO` in die Settings ein, damit `ocbox build` den Checkout findet. Danach:

- `build.conf.example` nach `build.conf` kopieren (git-ignored) und `LLM_BASE_URL` (z.B. `https://llm.example.internal/v1`) eintragen, bei einem Endpoint mit Anthropic-API auch `LLM_API=anthropic`, außerdem `image/opencode/models.example.jsonc` nach `models.jsonc` kopieren und die Modelle anpassen, siehe [Build-Konfiguration](#build-konfiguration)
- `env` und `opencode.jsonc` wie in [Getting Started](getting-started.md#konfiguration)

```bash
ocbox build full
```

Firmen-CA (nur nötig bei TLS-Inspection durch Firewall/Proxy oder internen Zertifikaten): die Root-CA als `*.crt` nach `image/certs/` legen, **bevor** gebaut wird. `ocbox build` kopiert sie auch nach `fetch/certs/`.

Die `modelID` in `models.jsonc` muss zu dem passen, was der Server unter `/v1/models` liefert.

Danach im Projekt starten:

```bash
cd ~/projekte/mein-projekt && ocbox
```

## Build-Konfiguration

Was beim Bauen fest ins Image kommt, liegt im Repo, nicht in den User-Settings: Wer Images aus der Registry zieht, braucht davon nichts.

| Was | Wo |
|---|---|
| LLM-API, LLM-URL, Provider-Name, Standardmodell | `build.conf` (Vorlage `build.conf.example`, git-ignored) bzw. CI-Variablen gleichen Namens |
| Modelle (IDs, Limits, Capabilities, Varianten) | `image/opencode/models.jsonc` (Vorlage `models.example.jsonc`, git-ignored) bzw. CI-Variable/Secret |
| Firmen-CA | `image/certs/*.crt` bzw. CI-Secret |
| Allowlist des Teams | `proxy/allowlist.d/*.txt` |

`build.conf` (Format `KEY=value`, wird geparst, nicht ausgeführt):

```
LLM_API=openai
LLM_BASE_URL=https://llm.example.internal/v1
LLM_PROVIDER_NAME=Firma LLM
LLM_DEFAULT_MODEL=coder
```

- `LLM_API`: welche API der Server spricht, `openai` (Standard) oder `anthropic`.
  - `openai`: OpenAI Chat Completions (`<LLM_BASE_URL>/chat/completions`), z.B. vLLM, SGLang, Ollama, LiteLLM. OpenCode nutzt den Provider `openai-compatible`.
  - `anthropic`: Anthropic Messages API (`<LLM_BASE_URL>/messages`), OpenCode nutzt den Provider `anthropic-compatible`. Damit setzt OpenCode selbst `cache_control`-Breakpoints (letzte Tool-Definition, System-Prompt, Ende des Verlaufs), der lange gleiche Anfang jeder Anfrage kommt also aus dem Prompt-Cache. Für die Anthropic-API selbst `LLM_BASE_URL=https://api.anthropic.com/v1`, der Key in `OCBOX_LLM_API_KEY` geht als `x-api-key` mit. LiteLLM bietet dieselbe API unter `/v1/messages` an, also ebenfalls `LLM_BASE_URL=http://<host>:4000/v1`.
  - Die OpenAI-kompatible Schnittstelle von Anthropic (`api.anthropic.com/v1` mit `LLM_API=openai`) funktioniert auch, cacht aber nicht: Prompt-Caching gibt es dort laut Anthropic nicht.
  - Caching lässt sich nicht abschalten, es läuft mit `anthropic` immer. Wer es nicht will, nimmt `openai`. Die Lebensdauer der Cache-Einträge (Standard 5 Minuten) stellt `settings.cache.ttl` pro Modell in `models.jsonc` ein, z.B. `"settings": { "cache": { "ttl": "1h" } }`. Längere Einträge kosten beim Schreiben mehr.
  - `models.jsonc` bleibt bei beiden gleich, `modelID` ist der Name beim Anbieter (bei Anthropic z.B. `claude-sonnet-4-5`). Weil das Image keine Modelldaten von models.dev lädt, gehören Fähigkeiten wie `reasoning` und die Limits in `models.jsonc`.
- `LLM_BASE_URL`: Endpoint des Servers, `http://` oder `https://`, ohne Benutzer, Passwort und Query, ohne `" \ # &` und Leerzeichen (`ocbox build` und der Image-Build prüfen das). Der Host gehört nicht auf die Allowlist des Proxys, `ocbox allow` lehnt ihn ab. Die URL steht nur im Image des LLM-Gateways (`llm/`), die Sandbox-Images nennen das Gateway, siehe [LLM-Gateway](konzept.md#llm-gateway). Ein Server auf dem eigenen Rechner (z.B. Ollama) ist für das Gateway `http://host.docker.internal:<port>/v1`, er muss dafür auf der Adresse der Docker-Bridge lauschen.
- `LLM_SERVER_TOOLS`: `0` (Standard) oder `1`. Mit `0` reicht das Gateway nur Anfragen weiter, deren Tools der Client selbst ausführt, und keine, die den Server etwas abrufen lassen, siehe [Keine Werkzeuge des Servers](konzept.md#server-tools). `1` schaltet diese Prüfung ab. Der Wert steht wie die URL nur im Image des Gateways.
- `LLM_STRICT`: `0` (Standard) oder `1`. Mit `1` reicht das Gateway nur Anfragen weiter, deren Schlüssel der obersten Ebene und deren Blocktypen auf seinen Listen stehen, siehe [Nur Bekanntes](konzept.md#llm-strict). Vorher mit den eigenen Modellen ausprobieren: Auch ein `body`-Eintrag aus `models.jsonc` muss auf der Liste stehen (`strictKeys` in `llm/body.go`). Zusammen mit `LLM_SERVER_TOOLS=1` lehnt `ocbox build` ab, denn dieser Schalter stellt die Prüfung ganz ab.
- <a id="network-pool"></a>`NETWORK_POOL`: Adressbereich der Docker-Netze, die `ocbox` anlegt, z.B. `10.213.0.0/16`. Leer (Standard): Docker wählt, oft `172.18.0.0/16` und folgende. Nötig, wenn diese Adressen im eigenen Netz vergeben sind, siehe [Adressbereich der Netze](konzept.md#adressbereich). Erlaubt ist ein privater Bereich ab `/24`, den sonst niemand nutzt. Der Wert steht im Image des LLM-Gateways, `ocbox` liest ihn dort. Wer die Images bekommt, braucht also keine eigene Einstellung und kann ihn mit `OCBOX_NETWORK_POOL` in den Settings übersteuern.
- `LLM_PROVIDER_NAME`: Anzeigename des Providers in OpenCode (Modellauswahl, Statuszeile), Standard „Self-hosted LLM“. Ohne `" \ # &`. Die Provider-ID bleibt `selfhosted` (Modelle `selfhosted/<schlüssel>`, Policies).
- `LLM_DEFAULT_MODEL`: ein Schlüssel aus `models.jsonc`. Fehlt er, nimmt `ocbox build` den ersten.
- Ohne `build.conf` bleibt die Beispiel-URL, `ocbox build` warnt dann.

### Modelle

`image/opencode/models.example.jsonc` nach `image/opencode/models.jsonc` kopieren (git-ignored, wie die Certs) und anpassen. Der Inhalt ist 1:1 die `models`-Map des OpenCode-Providers `selfhosted` ([Schema](https://opencode.ai/config.json), `providers.*.models`). Damit geht alles, was OpenCode pro Modell kennt:

```jsonc
{
  "coder": {
    "modelID": "Qwen/Qwen3-Coder-30B-A3B-Instruct",   // wie unter /v1/models
    "name": "Qwen3 Coder (self-hosted)",
    "limit": { "context": 131072, "output": 16384 }  // passend zum Server
  },
  "thinker": {
    "modelID": "Qwen/Qwen3-32B",
    "capabilities": {
      "tools": true,
      "input": ["text", "image"],
      "output": ["text"],
      "reasoning": { "supported": true, "toggle": true }
    },
    "variants": [
      { "id": "fast", "body": { "chat_template_kwargs": { "enable_thinking": false } } }
    ]
  }
}
```

- Der Schlüssel ist der Name in OpenCode: `selfhosted/coder`, Varianten mit `#`, z.B. `selfhosted/thinker#fast`. Wechseln geht in der laufenden Session mit `/models`, für einen einzelnen Auftrag mit `ocbox -- run -m selfhosted/thinker "…"`.
- Kommentare sind erlaubt, Kommas nach dem letzten Eintrag nicht.
- `ocbox build` prüft die Datei vor dem Build (gültiges JSON, jeder Eintrag ein Objekt mit `modelID`, Standardmodell vorhanden) und meldet Fehler mit Zeilennummer. `image/opencode/set-models.sh` setzt sie im Image in die Managed Config ein. Ohne `models.jsonc` kommt das Beispiel ins Image.
- Nach einer Änderung `ocbox build`. Neue Sessions nutzen das neue Image.

<a id="grosser-kontext"></a>**Mehr Kontext bei Bedarf:** Dasselbe Modell darf mehrmals in `models.jsonc` stehen, mit gleicher `modelID` und verschiedenen Limits. So bleibt der Standard klein, und wer mehr braucht, wechselt mit `/models`:

```jsonc
{
  "coder": {
    "modelID": "Qwen/Qwen3-Coder-30B-A3B-Instruct",
    "name": "Qwen3 Coder",
    "limit": { "context": 131072, "output": 16384 }
  },
  "coder-lang": {
    "modelID": "Qwen/Qwen3-Coder-30B-A3B-Instruct",
    "name": "Qwen3 Coder (großer Kontext)",
    "limit": { "context": 262144, "output": 16384 }
  }
}
```

- `limit.context` geht nicht an den Server. OpenCode bestimmt damit nur, ab wann es den Verlauf zusammenfasst. Der Server muss den größten eingetragenen Kontext also annehmen (z.B. vLLM `--max-model-len`).
- Der Wechsel geht mitten in der Session, der Verlauf bleibt. Ist er beim Zurückwechseln zu lang für das kleinere Limit, fasst OpenCode ihn zuerst zusammen. Nach einem Neustart beginnt eine neue Session wieder mit `LLM_DEFAULT_MODEL`.
- Lange Anfragen brauchen auf dem Server mehr Speicher und Zeit, der kleine Eintrag ist deshalb der bessere Standard.
- Ohne neues Image geht es auch pro Benutzer: Ein zusätzlicher Eintrag unter `providers.selfhosted.models` in der eigenen `opencode.jsonc` ([Konfiguration](getting-started.md#konfiguration)) erscheint ebenfalls in `/models`. Das Limit eines Modells aus dem Image und das Standardmodell lassen sich dort nicht ändern, die Managed Config gewinnt.

## Veröffentlichen per CI

Die Idee: Eine Person (oder die CI) baut Images und Binary mit den Team-Einstellungen (LLM-URL, Firmen-CA, Allowlist) und veröffentlicht sie. Alle anderen installieren mit einem Befehl, siehe [Getting Started](getting-started.md).

In `ci/` liegen drei Beispiele, die dasselbe tun: `ocbox` testen und bauen, die Images bauen und pushen, Binary und Installer veröffentlichen.

| Beispiel | Images | Binary + Installer | Installation (Windows: `install.cmd` von derselben Stelle) |
|---|---|---|---|
| `ci/github-actions.example.yml` | ghcr.io | GitHub Release | `curl -fsSL https://github.com/<owner>/<repo>/releases/latest/download/install.sh \| bash` |
| `ci/gitlab-ci.example.yml` | beliebige Registry (GitLab, Harbor, Nexus, Artifactory, …) | Datei-Ablage per HTTP PUT (z.B. Nexus Raw, Artifactory Generic) | `curl -fsSL <FILES_URL>/opencode-sandbox/install.sh \| bash` |
| `ci/Jenkinsfile.example` | wie GitLab, mit Smoke-Test | wie GitLab | wie GitLab |

Dabei passiert:
- Die Binaries `ocbox-linux-amd64`, `ocbox-linux-arm64`, `ocbox-windows-amd64.exe` und `ocbox-windows-arm64.exe` plus `SHA256SUMS` werden veröffentlicht (`…/ocbox/<version>/` und `…/ocbox/latest/`).
- In `install.sh` und `install.cmd` wird die Download-URL eingesetzt (Platzhalter `__OCBOX_DOWNLOAD_URL__`, `make installers OCBOX_DOWNLOAD_URL=<url>`). Dieselbe URL kommt beim Bauen ins Binary (`make dist OCBOX_DOWNLOAD_URL=<url>`, Variable `DownloadURL`), damit `ocbox update` weiß, woher es das neueste Release holt. Sie muss `https://` sein und auf den Ordner des neuesten Releases zeigen (`…/latest/`).
- Die Registry-Adresse kommt als `OCBOX_DEFAULT_REGISTRY` ins Binary, `ocbox pull` braucht also keine Settings.
- Ein Release entsteht aus einem Git-Tag `vX.Y.Z`. Nur dann werden Binary und Installer veröffentlicht, und die Images bekommen zusätzlich die Version als Tag und als Label `ocbox-version`. Ganz am Ende bekommt das Proxy-Image des Releases den Tag `release`. Daran erkennt ein älteres `ocbox`, dass es ein neueres gibt. Ein Lauf ohne solchen Tag pusht nur die beweglichen Tags (`<variante>`, `latest`), siehe [Image-Tags und Registry](#image-tags-und-registry).
- LLM-API, LLM-URL und Standardmodell (`LLM_API`, `LLM_BASE_URL`, `LLM_DEFAULT_MODEL`, dieselben Namen wie in `build.conf`, optional `LLM_SERVER_TOOLS`, `LLM_STRICT` und `NETWORK_POOL`), die Modelle (`MODELS_JSONC`, Inhalt von `models.jsonc`), CA und Team-Hosts für die Allowlist kommen aus CI-Variablen bzw. Secrets in die Images.

Die Datei-Ablage sollte ohne Login lesbar sein, sonst funktioniert der `curl`-Befehl nicht. Die Registry darf einen Login verlangen, dann `docker login <registry>` vor `ocbox pull`.

Raw-URLs aus einem privaten Git-Repo (GitHub, GitLab) liefern ohne Token eine Login-Seite statt des Skripts. Deshalb veröffentlichen die Beispiele den Installer als Datei. Ohne CI geht es auch von Hand: `make dist`, `dist/*` irgendwo ablegen und den Installer mit `OCBOX_DOWNLOAD_URL=<url> bash install.sh` bzw. `set OCBOX_DOWNLOAD_URL=<url>` und `install.cmd` starten.

**Achtung bei öffentlichen Registries:** Die Images enthalten die LLM-URL (Gateway) und die Allowlist des Teams. Für interne Setups die Pakete privat halten oder eine eigene Registry nehmen.

## Abhängigkeiten und Dependabot

Alles, was von außen ins Image oder in die CI kommt, ist fest eingetragen:

| Was | Wo | Pin |
|---|---|---|
| Basis-Images (Debian, Node, Temurin, .NET, uv, Playwright, Python, Alpine) | `image/Dockerfile`, `fetch/Dockerfile`, `proxy/Dockerfile`, `llm/Dockerfile` | `tag@sha256:…` |
| Playwright MCP (Variante `browser`) | `image/browser/package.json`, `package-lock.json` | exakte Version, Lockfile mit Integrity-Hashes |
| Tool-Images: `golang` (Build-Container für `ocbox`), gitleaks, ruff, `docker` (für das GitLab-Beispiel) | `tools/Dockerfile` | `tag@sha256:…` |
| staticcheck | `Makefile` (`STATICCHECK_VERSION`) | Version, für deren Inhalt die Checksummen-Datenbank von Go bürgt |
| GitHub Actions | `.github/workflows/ci.yml` | Commit-SHA, Version als Kommentar |
| Actions und Images der CI-Beispiele | `ci/` | dieselben Pins wie oben, von `scripts/update-pins.sh` übernommen |
| OpenCode, `sqlcmd` | `image/Dockerfile` | Version + SHA256 je Architektur |
| Python-Pakete des Fetchers | `fetch/requirements.txt` (Lockfile zu `fetch/requirements.in`) | exakte Version mit SHA256-Hashes, auch der indirekten Pakete |
| Go | `go.mod`, `llm/go.mod` | Go-Version (keine Module außer der Standardbibliothek) |

`tools/Dockerfile` wird nie gebaut. Es sammelt die Images, die außerhalb der Image-Builds laufen, damit Dependabot sie wie die Basis-Images findet. `Makefile` (`GO_IMAGE`), `install.cmd`, die CI und der Pre-Commit-Hook lesen das Image dort per Name aus (`FROM <image> AS go` bzw. `AS gitleaks`), ebenso das Jenkins-Beispiel. Ein neues Tool-Image kommt als weitere `FROM`-Zeile dazu.

[Dependabot](https://docs.github.com/de/code-security/dependabot) hält das aktuell, Konfiguration in `.github/dependabot.yml`. Es ist in GitHub eingebaut, läuft täglich und schlägt Updates als Pull Requests vor, die durch die CI laufen:

- **Kein Automerge.** Jeder Pull Request wird von Hand gemergt, auch reine Digest-Wechsel.
- **Cooldown 3 Tage:** Ein Update erscheint erst, wenn die neue Version seit drei Tagen veröffentlicht ist. Ein kompromittierter Tag fällt in der Regel vorher auf und wird zurückgezogen. Sicherheitsupdates von Dependabot kommen ohne Wartezeit.
- **Gruppiert:** Ein Pull Request je Ökosystem und Verzeichnis (Actions, Docker je Dockerfile, pip, npm), nicht je Paket.
- **Keine Major-Sprünge der Toolchains:** Node, Temurin und .NET bleiben auf ihrer LTS-Linie; Dependabot würde sonst auch Zwischenversionen vorschlagen (Node 25, Java 24, .NET 11). Der Wechsel auf die nächste LTS geht von Hand (Tag und Digest in `image/Dockerfile`). Ebenso `mcp` 2.x, das eine Migration des Fetchers braucht (`FastMCP` heißt dort `MCPServer`).
- **Python-Pakete des Fetchers:** `fetch/requirements.in` nennt die direkten Pakete als Bereiche, `fetch/requirements.txt` ist das Lockfile dazu (von `pip-compile`): jedes Paket mit exakter Version und Hashes, auch die indirekten.
  - Das Image installiert nur aus dem Lockfile (`pip install --require-hashes --only-binary :all:`). Ein Paket mit anderem Inhalt, eines ohne Hash und eines, das im Lockfile fehlt, brechen den Build ab. Erlaubt sind nur fertige Wheels, beim Build läuft also kein Setup-Skript eines Pakets.
  - Dependabot aktualisiert das Lockfile, auch die indirekten Pakete (`allow: dependency-type: all`). Einen Bereich in `requirements.in` ändert es nur, wenn eine Version außerhalb erscheint.
  - Nach einer Änderung an `requirements.in` von Hand: `make fetch-lock`. Das läuft im Python-Image des Fetchers (braucht also Docker), nimmt wie Dependabot nur Versionen, die seit drei Tagen veröffentlicht sind, und lässt Versionen stehen, die noch passen. Die CI installiert wie das Image und prüft, dass das Lockfile zu `requirements.in` passt.
  - Die Python-Version steht an drei Stellen, die zusammenpassen müssen: Basis-Image in `fetch/Dockerfile`, Kopf des Lockfiles, `python-version` in `.github/workflows/ci.yml`. Nach einem Wechsel `make fetch-lock`.
- **Playwright:** Chromium kommt aus `mcr.microsoft.com/playwright` (`playwright-src` in `image/Dockerfile`), der MCP-Server aus `image/browser/package-lock.json`. Beide sollten dieselbe Playwright-Version haben (der MCP-Server hängt an einer Alpha-Version, deren Chromium-Revision meist gleich ist). Dependabot schlägt sie getrennt vor, also beide zusammen mergen. Passen die Revisionen nicht, warnt der Build (`image/browser/link-browsers.sh`) und nimmt den vorhandenen Chromium. Ob das trägt, zeigt `scripts/test-browser.sh` in der CI: Dort öffnet der MCP-Server eine Seite mit dem Chromium des Images.
- **OpenCode, `sqlcmd`, die Go-Version und die CI-Beispiele:** Das kann Dependabot nicht, weil zur Version im Dockerfile die SHA256-Hashes der Downloads gehören, Dependabot die `go`-Zeile nicht anhebt und in `ci/` keine Workflows sucht. Das übernimmt der Workflow `update-pins` (`.github/workflows/update-pins.yml`) mit `scripts/update-pins.sh`, jeden Montag oder von Hand (Actions › update-pins › Run workflow):
  - Er nimmt das neueste Release, das seit drei Tagen veröffentlicht ist, kein Pre-Release ist und die Archive für amd64 und arm64 hat, beide ebenso lange unverändert (die Dateien eines Releases lassen sich austauschen), nur innerhalb der aktuellen Major-Version und nie eine ältere. Eine neue Major-Version nennt er nur (im Pull Request bzw. in der Zusammenfassung des Laufs), der Wechsel geht von Hand.
  - Die Hashes berechnet er aus den heruntergeladenen Archiven, nicht aus einer Prüfsummendatei desselben Releases. Nennt GitHub für die Datei einen anderen Hash oder keinen, bricht er ab.
  - In den CI-Beispielen zieht er die Version von OpenCode mit und übernimmt die Pins, die dieses Repo selbst nutzt: die Actions aus `.github/workflows/ci.yml`, die Images aus `tools/Dockerfile`.
  - Die `go`-Zeile beider Module wird die älteste Go-Version, die noch Sicherheitsupdates bekommt (Go unterstützt die zwei neuesten Minor-Versionen). Die CI testet mit genau dieser Version.
  - Änderungen kommen als ein Pull Request vom Branch `pins/update`, ein offener wird aktualisiert, solange niemand anderes auf den Branch gepusht hat. Weil der Pull Request vom Token des Workflows kommt, wartet die CI auf eine Freigabe: im Pull Request „Approve workflows to run“ klicken, nach jeder Aktualisierung neu. Vor dem Merge den Changelog von OpenCode auf Änderungen an Config, Policies, Permissions und Netz lesen.
  - In den Einstellungen des Repos muss dafür unter Actions › General › Workflow permissions „Allow GitHub Actions to create and approve pull requests“ an sein.
  - Lokal: `scripts/update-pins.sh` im Repo-Root ändert die Dateien und nennt die Änderungen (braucht `curl`, `jq`, GNU `date`).
- Die `# syntax=`-Zeile in `image/Dockerfile` bleibt Handarbeit.

Was ein Review eines Digest-Updates prüfen kann, ist begrenzt: Der Pull Request zeigt nur alten und neuen Digest. Er stellt sicher, dass der Wechsel bewusst passiert und durch die CI läuft, nicht dass das neue Image sauber ist.

Digest eines Tags von Hand nachschlagen: `docker buildx imagetools inspect <image>:<tag>` (Zeile `Digest:`).

## Der Wrapper (Go)

`ocbox` ist ein einzelnes, statisch gelinktes Go-Binary ohne Abhängigkeiten außer der Standardbibliothek. Es ruft die `docker`-CLI auf, deshalb gelten Docker-Desktop-Kontexte, `DOCKER_HOST` und Registry-Logins wie gewohnt. Die Config-Vorlagen stecken im Binary, `ocbox setup` braucht also keinen Repo-Checkout.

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

Mit lokalem Go gehen dieselben Ziele ohne `docker-`-Präfix: `make build`, `make test`, `make dist`.
`make build-windows` baut `bin/ocbox.exe`.
`make vet` prüft auch den Windows-Build.
`make lint` sucht, was `go vet` nicht ansieht: `staticcheck` für beide Go-Module, auch für die Windows-Dateien, und `ruff` für die Python-Dateien mit den Regeln aus `ruff.toml`.
`staticcheck` wird dafür nach `bin/tools` gebaut, `ruff` läuft im Image aus `tools/Dockerfile` (`make lint RUFF=ruff` nimmt ein installiertes).
Eine Stelle, an der eine Regel bewusst nicht gilt, trägt `//lint:ignore <Regel> <Grund>`.

**`ocbox.exe` unter Windows bauen (ohne `make`):** Im Repo-Ordner `install.cmd` ausführen. Ohne eingesetzte Download-URL baut es aus dem Checkout, mit Go für Windows, falls installiert, sonst in einem `golang`-Container von Docker Desktop. Es setzt Version (`git describe`) und Architektur und ruft danach `bin\ocbox.exe setup` auf (`--no-setup`: nur bauen). Eine Team-Registry kommt mit `set OCBOX_DEFAULT_REGISTRY=<registry>` davor ins Binary.

Von Hand, mit Go für Windows (`winget install GoLang.Go`):

```
go build -trimpath -ldflags "-s -w -X github.com/jupf/opencode-sandbox/internal/oc.Version=dev" -o bin\ocbox.exe ./cmd/ocbox
```

Ohne Go, nur mit Docker Desktop (PowerShell):

```
docker run --rm -v "${PWD}:/src" -w /src -e GOOS=windows -e GOARCH=amd64 -e GOFLAGS=-buildvcs=false golang:1.27 go build -trimpath -o bin/ocbox.exe ./cmd/ocbox
```

In cmd statt `${PWD}` `%cd%` schreiben. Aus der WSL geht auch `make build-windows`, die Datei liegt dann unter `\\wsl.localhost\<Distro>\…\bin\ocbox.exe`. Für eine Team-Registry kommt `-X github.com/jupf/opencode-sandbox/internal/oc.DefaultRegistry=<registry>` mit in `-ldflags`. Ohne eingebaute Registry setzt man `OCBOX_REGISTRY` in den Settings.

**Plattformen:** Linux (inkl. WSL2) und Windows (Docker Desktop). Alles Plattformspezifische steckt in `internal/oc/platform_linux.go` bzw. `platform_windows.go`: Config-Pfade, die Abbildung Host-Pfad → Container-Pfad, die Prüfung des Arbeitsordners, die `--user`-Argumente und der Start von `docker`. Dazu kommen unter Windows `taskdialog_windows.go` und `dialog_windows.go` (Freigabe-Dialog über `comctl32.dll`, ersatzweise `user32.dll`) und `setup_windows.go` (der Windows-Teil von `ocbox setup`/`ocbox uninstall`, Registry über `advapi32.dll`). Der gemeinsame Ablauf von `ocbox setup` steht in `setup.go`. Alles nur mit der Standardbibliothek (`syscall`). Die reinen Windows-Pfadfunktionen liegen ohne Build-Tag in `winpath.go`, ihre Tests laufen also auch unter Linux. Die CI führt alle Tests zusätzlich auf einem Windows-Runner aus. macOS kompiliert, `ocbox` verweigert dort aber den Start.

**Skills:** `image/opencode/skills/sandbox/SKILL.md` erklärt der KI die Sandbox und alle `ocbox`-Kommandos, `sandbox-image/SKILL.md` den Entwurf des Projekt-Images. Ein neues oder umbenanntes Kommando gehört auch dorthin. `TestSandboxSkillKnowsAllCommands` schlägt fehl, wenn ein Kommando aus `ocbox help` im Skill fehlt.

**Meldungen:** Alles, was `ocbox` über einen Zustand sagt, ist eine `Message` (`internal/oc/message.go`) und hat denselben Aufbau, siehe [Meldungen und was zu tun ist](getting-started.md#meldungen-und-was-zu-tun-ist). Gebaut wird sie mit `note("…").at(…).do("…").why("warnings")`.

- **Erste Zeile:** Sie beginnt mit dem, was los ist, nie mit einer Zahl, einem Pfad oder einem Namen. Eine Anzahl steht am Ende in Klammern (`counted`). Ihre ersten zwei, drei Wörter unterscheiden sie von jeder anderen Meldung. Ohne ihre Werte passt sie mit dem Vorsatz (`ocbox: warning: `) in 80 Spalten.
- **Darunter:** `at` nimmt je Zeile einen Pfad, Host oder Namen. `shown` macht Pfade relativ zum gestarteten Ordner und nimmt unsichtbare Zeichen heraus, `most` kürzt lange Listen. Ein Hinweis steht nie hinter einem Gedankenstrich in der ersten Zeile, er ist die Zeile `do:`. `why` nennt eine Seite aus `helpPages`, die die Meldung mit ihren ersten Wörtern aufführt.
- **Fehler:** Eine `*Message` ist auch ein `error`. Befehle geben sie zurück, `main` schreibt `ocbox: error: ` davor. `messageOf` macht aus einem fremden Fehler eine Meldung, an die eine Zeile `do:` passt.
- **Ausgeben:** `a.warn` ist eine Sicherheitswarnung vor dem Start (der Start wartet auf Enter, wenn der Ordner sie zum ersten Mal zeigt), `a.caution` jede andere Warnung, `a.tell` ein Hinweis mit mehr als einer Zeile, `a.info` einer mit einer Zeile.
- **Tests:** `TestMessageFirstLines` liest den Quelltext und hält jede neue Meldung an die Regeln der ersten Zeile. `TestWhyLeadsToThePage` prüft die Seite hinter `why:`. Die Zeilen von `ocbox doctor` und `ocbox status` sind Tabellen (`Bezeichnung: Zustand`) und keine Meldungen.

**Zwei Ausgaben:** Auf die Standardausgabe geht, wonach ein Befehl gefragt wurde: `status`, `doctor` mit seinem Urteil, `allowlist`, `blocked`, `forward` ohne Port, `homes`, `project`, `version`, `help`, `completion` und die Logs. Dafür gibt es `a.say` (eine Zeile) und `a.report` (eine Meldung). Alles andere geht auf die Fehlerausgabe: Hinweise, Warnungen, Rückfragen, Fehler und alles rund um eine Session, deren Standardausgabe OpenCode gehört. So hat `ocbox doctor > datei` das Urteil in der Datei, und `ocbox -- run "…" > datei` nur die Antwort von OpenCode.

**Aufrufe und Hilfe:** Ein Wort, das ein Befehl nicht kennt, ist ein Fehler mit der Aufrufzeile des Befehls (`usageError`). Für Befehle, die nicht jedes Argument selbst ansehen, steht die Höchstzahl in `maxArgs` (`internal/oc/app.go`). Die Aufrufzeile ist der erste Absatz der Hilfe des Befehls in `commandHelp` (`internal/oc/help.go`). Die Übersicht und jede Hilfeseite passen in 80 Spalten (`TestHelpWidth`). `helpPages` sind Seiten von `ocbox help <wort>`, die kein Befehl sind, bisher `warnings`. In Hilfe und Meldungen heißt „web tools“, was der Benutzer bedient (Dialog, `ocbox approvals`), und „fetcher“ nur der Container (`status`, `doctor`, `fetchlog`).

**Wartezeiten:** Ein Schritt, der länger still sein kann, läuft in `a.slow("…", f)`: Dauert er länger als zwei Sekunden, sagt eine Zeile, was `ocbox` gerade tut. Das sind die Suche nach Git-Repos im Ordner und die Frage an die Registry nach neueren Images. Die Suche nach Git-Repos läuft beim Start und am Ende je einmal, ihr Ergebnis nutzen alle Prüfungen dieser Phase (`gitWalk` in `internal/oc/gitscan.go`).

**Settings:** Die `settings`-Datei hat das Format `KEY=value` und wird geparst, nicht ausgeführt.
Unbekannte Schlüssel ergeben eine Warnung.
Ebenso ein Schlüssel, der für einen einzelnen Start gedacht ist und nur aus der Umgebung gelesen wird (`envOnly`, bisher `OCBOX_VARIANT`).
Umgebungsvariablen (`OCBOX_*`) haben Vorrang.
Jede Einstellung steht einmal in der Tabelle `settings` (`internal/oc/settings.go`): Schlüssel, Standard, wie ihr Wert gelesen wird.
Schützt sie den Rechner, hat ihr Eintrag ein `guard`: Weicht eine solche Variable von der Datei ab, nennt sie der Start einer Session, siehe [Was für eine Session gilt](konzept.md#was-für-eine-session-gilt).
`TestSettingsAreDocumented` verlangt jede Einstellung der Tabelle in `config/settings.example` mit ihrem Standard und in [Getting Started](getting-started.md).
Was in der Vorlage bewusst fehlt, steht mit Grund in `settingsNotInTemplate`.

### Image-Tags und Registry

**Registry:** `OCBOX_DEFAULT_REGISTRY` (Make-Variable, wird beim Bauen eingesetzt) legt fest, woher `ocbox pull` die Images holt. Die Images sind das, was eine Session abgrenzt (der Proxy setzt die Allowlist durch, das LLM-Gateway hat den Key). Ein Binary mit eingebauter Registry nimmt deshalb für `OCBOX_REGISTRY` in Settings oder Umgebung nur diese oder einen leeren Wert, der auf lokal gebaute Images umschaltet (`ocbox build`). Jeder andere Wert ist ein Fehler, bevor `ocbox` irgendetwas tut (`checkRegistry` in `internal/oc/settings.go`). Ohne eingebaute Registry gilt jeder Wert.

**Tags:** Welche Images ein Binary startet, steht beim Bauen fest (`imageTag` in `internal/oc/settings.go`). Ein Release-Build (Version genau `vX.Y.Z`, also `git describe` direkt auf dem Tag) nimmt `opencode-sandbox:<version>-<variante>` und für Proxy, Fetcher und LLM-Gateway `:<version>`. Jeder andere Build (`dev`, `v1.4.0-3-gabc1234`, `-dirty`) nimmt die beweglichen Tags `<variante>` und `latest`. Die Variable `ImageTag` (`-ldflags "-X …/internal/oc.ImageTag=<tag>"`) ersetzt beides, das nutzt `scripts/test-isolation.sh` mit `isolation-test`. `ocbox build` taggt lokal genauso. Eine einstellbare Version gibt es nicht: Ein Image einer anderen Version hätte eine andere Managed Config, andere Skills oder einen anderen Vertrag mit dem Gateway als das Binary.

**Neues Release:** Die tägliche Prüfung beim Start (`offerUpdate` in `internal/oc/update.go`) liest bei einem Release-Build zusätzlich das Label `ocbox-version` von `opencode-sandbox-proxy:release` (`docker buildx imagetools inspect --format '{{json .Image}}'`, ohne Download). Ist die Version höher, nennt `ocbox` sie und `ocbox update` (ohne `DownloadURL` den Installer). `ocbox update --check` stellt dieselbe Frage sofort.

**`ocbox update`** (`internal/oc/selfupdate.go`): lädt `ocbox-<os>-<arch>` und `SHA256SUMS` von `DownloadURL` (nur https, auch nach Weiterleitungen), prüft die Summe, fragt das neue Binary nach seiner Version und ruft `<neu> setup` auf, wenn es ein Release und neuer als das laufende ist. Ersetzen und Images ziehen erledigt also `setup`, wie beim Installer. Die Checksumme liegt am selben Ort wie das Programm und erkennt nur einen kaputten Download. Die CI setzt diesen Tag als letzten Schritt eines Releases, nach Binary und allen Images.

## Was getestet ist

- Direkter Zugriff und externe DNS-Auflösung aus der Sandbox sind blockiert. Über den Proxy kommt man nur auf Allowlist-Hosts.
- OpenCode 2.5.0 spricht über den Proxy mit einem OpenAI-kompatiblen Mock-Server. Der API-Key kommt aus der env-Datei, die TUI startet.
- Mit `LLM_API=anthropic` schickt OpenCode 2.6.6 an einen Mock der Messages API `POST <LLM_BASE_URL>/messages` mit `x-api-key` aus `OCBOX_LLM_API_KEY` und setzt `cache_control` (`ephemeral`) auf System-Prompt, letzte Tool-Definition und letzte Nachricht.
- `curl https://example.com` im Shell-Tool ergibt `CONNECT tunnel failed, response 403`.
- Host-Freigabe (Linux, Docker 29, ohne OpenCode): Ein direkter MCP-Aufruf per `curl` aus der Sandbox kommt nicht ohne Freigabe durch. Ohne laufendes `ocbox` wartet die Anfrage und wird beantwortet, sobald `ocbox approvals` startet. „n“ und „y“ werden korrekt umgesetzt, eine vorher getippte Eingabe gibt nichts frei. Ohne Antwort kommt nach `APPROVE_TIMEOUT` (im Test 6 s) `NO_ANSWER`, und der zenity-Dialog (Xvfb) bzw. die Terminal-Frage wird geschlossen. Der Dialog lehnt per Enter ab und gibt mit „Allow“ frei, der Exit-Code der Session kommt durch. Unit-Tests für den Fetcher prüfen u.a., dass vor der Freigabe kein DNS-Lookup passiert und die Verbindung an die geprüfte IP mit korrektem TLS-Hostnamen geht.
- Netz pro Session (Docker 29, mit Platzhalter-Containern für Proxy und Fetcher): Eine Session erreicht `ocbox-proxy` und `ocbox-fetch` per Name, eine zweite Session weder per IP noch per Name. Ein Dienst auf dem Host (`0.0.0.0`) ist über die Gateway-Adresse nicht erreichbar (mit `inhibit_ipv4`, ohne war er es). Nach einem Neustart des Fetchers hängt er wieder in den laufenden Session-Netzen, `ProjectForIP` findet das Projekt über die Session-Netze. Unit-Tests: Reihenfolge der Freigaben (bei einer Session bleiben, nach `APPROVE_STREAK` wechseln), Limit wartender Anfragen pro Session, Redirect-Prüfung nach Origin, Log ohne Query-Werte, Home pro Projekt.
- `research_search` (ohne echten Suchanbieter): Die Suche erscheint im Dialog mit Suchbegriff und Projekt, nach „y“ geht der Aufruf an die API (im Test gegen einen lokalen Fake-Server, für alle vier Anbieter mit deren Key-Header, Anfrage- und Antwortformat laut API-Doku sowie gekappter Ergebniszahl), nach „n“ gar nicht. Ohne Key oder mit unbekanntem Anbieter meldet der Fetcher das Tool gar nicht an (Unit-Test über `list_tools`), ein Aufruf käme trotzdem nur bis `UNAVAILABLE`. Die env-Datei wird so aufgeteilt, dass Such-Key und Anbieter nicht in der Sandbox landen (Unit-Test).
- Der Fetcher blockiert `10.0.0.1`, `169.254.169.254` und `localhost`. Öffentliche Seiten kommen als Markdown zurück.
- Unter `full` laufen Node 24, npm, JDK 21, Maven (Download über den Proxy), .NET 10 (`dotnet new` und `build`), `psql` und `sqlcmd`.
- Browser, `scripts/test-browser.sh`, läuft in der CI (Job `images (browser)`): Das Skript startet das Image mit den Grenzen einer Session und ohne Netz, der MCP-Server läuft mit dem Aufruf aus der Managed Config. Eine Seite von einem Webserver im Container lädt, ein Klick führt ihr Skript aus, ein Screenshot liegt danach im Projekt.
- Browser von Hand (Playwright MCP 0.0.87 mit Chromium 160 aus dem Playwright-Image 1.66.0, ohne Netz, `--cap-drop ALL`, UID 1000, mit den Argumenten aus der Managed Config, gesteuert von einem MCP-Client über stdio): Ein Dev-Server auf `127.0.0.1` lädt, Snapshot, Klick und Auswertung funktionieren, ein externer Request scheitert am Proxy (Chromium nimmt den Proxy aus `HTTPS_PROXY`, localhost geht direkt). Ein Video mit Kapitelkarte und eingeblendetem Klick entsteht als WebM in 1280×720, Screenshots landen im Projekt. Ein Projekt-Image nach der Vorlage von `ocbox project init browser` mit `PLAYWRIGHT_VERSION=1.60.0` legt Chromium 148 neben 160, die Projekt-Tests mit `@playwright/test` 1.60.0 laufen damit. `link-browsers.sh` verlinkt bei fehlender Revision und warnt.
- OpenCode 2.6.6 mit der Managed Config und einem Mock-LLM: Die Skills `sandbox` und `sandbox-image` aus `/etc/opencode/skills` stehen mit ihrer Beschreibung in der Skill-Liste, die an das Modell geht. Der Text aus `/etc/opencode/AGENTS.md` steht im System-Prompt (`"instructions"` der Managed Config), das prüft auch `scripts/test-isolation.sh`. Mit der User-Config aus der Vorlage (Rückfrage für Ordner außerhalb des Projekts) und ohne `--auto` schreibt und liest das Modell eine Datei unter `/tmp/opencode` ohne Rückfrage, eine Datei in einem anderen Ordner außerhalb des Projekts wird weiter abgelehnt (ohne die Regel in der Managed Config beide).
- Schreibzugriffe auf `.git/hooks` und `.git/config` schlagen fehl, `git commit` funktioniert weiterhin. `.git` und ein Husky-Ordner lassen sich in der Sandbox nicht umbenennen („Device or resource busy“, Docker 29, UID 1000, `--cap-drop ALL`), Schreiben in `.git` (Index, Objekte) geht weiter. Ein `.git/hooks` als Symlink lässt `ocbox` nicht starten.
- Git-Repos im Projekt (Unit-Tests, die Angriffe selbst mit Docker 29 und git 2.43 nachgestellt): Repos in Unterordnern und Submodule bekommen dieselben Mounts wie das eigene `.git`. Der Hooks-Pfad ist mit echtem Git für Repos in Unterordnern, Submodule, Linked Worktrees und Bare-Repos geprüft. Ein Repo, das während der Session entsteht, meldet `ocbox` am Ende und beim nächsten Start. `ProjectRoot` folgt einem `core.worktree` nicht aus dem gestarteten Ordner heraus.
- Eingebundene Git-Konfiguration (Unit-Tests mit echtem Git, die Ausgangslage mit Git 2.43 von Hand nachgestellt: ein `core.fsmonitor` aus einer per `include.path` eingebundenen Datei im Projektordner lief bei `git status`): Eingebundene Dateien im Ordner bekommen einen Read-only-Mount, auch über mehrere Stufen, mit `includeIf`, aus der Git-Konfiguration des Benutzers und aus dem Repo über einem gestarteten Unterordner. Dateien außerhalb des Ordners bleiben unberührt. Eine fehlende Datei, ein Symlink auf dem Weg und ein fehlendes Git verhindern den Start. `scripts/test-isolation.sh` prüft mit einer echten Session, dass sich die eingebundene Datei weder beschreiben noch umbenennen lässt.
- Freigabe-Diff, Freigabe-Dialog und `ocbox log`/`ocbox fetchlog` (Unit-Tests): Steuerzeichen, Unicode-Richtungszeichen und Zeichen ohne sichtbare Breite aus Dateien, Pfaden, URLs und Log-Zeilen erscheinen als `\x1b`, `\u202e` bzw. `\u200b`, im Dialog wird nichts gelöscht.
- URLs im Fetcher (Unit-Tests): Eine URL mit Zeichen außerhalb des druckbaren ASCII oder mit anderen Zeichen im Hostnamen wird ohne Rückfrage abgewiesen. Suchtreffer und Weiterleitungen kommen in ASCII-Form im Dialog an, und genau diese Form wird abgerufen. Ein Suchbegriff mit unsichtbaren Zeichen wird abgewiesen. Das Log des Fetchers kodiert alles außerhalb des druckbaren ASCII. `scripts/test-isolation.sh` schickt eine URL mit einem Zeichen ohne Breite an den echten Fetcher.
- Terminal nach der Session: Der Unit-Test prüft nur, dass die Folge an ein Terminal geht und den Bildschirm weder löscht noch den Cursor versetzt. Von Hand geprüft, in einem Pseudo-Terminal unter Linux: Eine Eingabe, die während der Session liegen blieb, ist nach dem Zurücksetzen weg. Gegen den Terminal-Emulator xterm.js (ohne Fenster): Nach alternativem Bildschirm, Schrift in Hintergrundfarbe, verborgener Schrift, einem Scrollbereich von einer Zeile, Liniengrafik-Zeichensatz, einer offenen OSC- oder DCS-Folge und einer angefangenen Steuerfolge steht die nächste Zeile von `ocbox` lesbar im normalen Bildschirm, ohne das Zurücksetzen nicht. Auf einem unveränderten Terminal bewegt die Folge den Cursor nicht. Nicht geprüft: andere Terminal-Emulatoren und die Windows-Konsole (dort nur übersetzt).
- `ocbox doctor` (Unit-Test mit Fake-Docker, die Probe selbst mit Docker 29 von Hand): Der Container läuft mit der Härtung einer Session. Ohne `inhibit_ipv4` kommt die Verbindung der Sandbox beim Host an, mit der Option nicht.
- `ocbox doctor`, Name im TLS-Handshake: Unit-Tests mit den Log-Zeilen eines echten Squid (durchgereicht, beendet, kein Mitlesen, Eintrag nicht geladen). Die Anfrage selbst stellt `scripts/test-proxy.sh` gegen einen echten Squid: Der Tunnel zu einem freigegebenen Namen, den es nicht gibt, wird mit einem anderen Namen im Handshake beendet, ohne DNS-Abfrage, und im Log steht die Zeile, die `ocbox doctor` liest. `scripts/test-isolation.sh` prüft die Zeile von `ocbox doctor` mit echten Containern.
- Parser im Fetcher (Unit-Tests, laufen in der CI ohne Container und als Benutzer ohne Rechte): Nach `isolate()` scheitern Sockets (IPv4, IPv6, Unix), der Start eines Programms, ein Signal an den Elternprozess, Löschen, Umbenennen und das Schreiben in eine Datei. Im Fetcher-Container (Docker 29, Benutzer 65534, ohne Capabilities) von Hand geprüft: Ein isolierter Prozess erreicht weder den Freigabe-Socket noch `/proc/1/environ` und `/proc/1/mem` des Fetchers. Der Parser-Prozess sieht keine Umgebungsvariablen, `/proc/<pid>/environ` des Fetchers ist für einen Prozess desselben Benutzers nicht lesbar. Ein Parser, der abstürzt, hängt, endlos schreibt oder seine Eingabe nicht liest, wird beendet, die Seite kommt ungeparst zurück. `scripts/test-isolation.sh` prüft mit dem echten Fetcher-Image, dass eine Seite als Text ankommt.
- Speicher des Fetchers (Unit-Tests am Webserver, wie ihn das Programm startet): Eine Anfrage über 16 KB bekommt 413, die 65. Verbindung einer Adresse wird geschlossen, eine andere Adresse kommt weiter durch, ebenso die Grenze für alle zusammen. Von Hand gemessen in einem Container mit 512 MB (Docker 29.9.3): 512 halb gesendete Anfragen von acht Adressen brauchten 68 MB, 200 offene Sitzungen mit je 16 KB großer erster Anfrage 157 MB.
- Antworten, die den Fetcher aufhalten sollen (Unit-Tests gegen einen lokalen Server): Eine Seite mit 3 MB und dem Zeichensatz `punycode`, für den Python viele Minuten bräuchte, kommt sofort als UTF-8 zurück, ebenso bei anderen Codecs, die kein Zeichensatz des Webs sind. Eine doppelt komprimierte Antwort wird abgelehnt, bevor sie entpackt ist.
- Weg des Fetchers nach außen (Unit-Tests gegen `fetch/egress.py` und einen lokalen Server): Ein Tunnel zu einer privaten Adresse, zum Rechner selbst, zu einer in IPv6 verpackten IPv4-Adresse oder zu einem Namen wird abgelehnt, der Fetcher meldet das als `BLOCKED`. Namen löst der Fetcher über den Container auf, HTTP läuft durch den Tunnel. Mit echten Containern (Docker 29) von Hand und in `scripts/test-isolation.sh` geprüft: Aus dem Fetcher-Container heraus gibt es keine direkte Verbindung zu einer öffentlichen Adresse oder zum Host und kein DNS, über `ocbox-fetch-egress` keinen Tunnel zu Metadata-Endpoint, Host, privater Adresse oder Namen. Die Seite von `example.com` kommt dort über den Tunnel an.
- Editor-Ordner (Unit-Tests mit Fake-Docker): Mit `OCBOX_EDITOR_READONLY=1` bekommt ein vorhandenes `.idea/` einen Read-only-Mount, ohne die Einstellung nicht. Ein fehlender Ordner wird nicht angelegt, ein in der Session entstandener am Ende gemeldet, ein Symlink verhindert den Start. `scripts/test-isolation.sh` prüft mit einer echten Session, dass sich `.vscode/` weder beschreiben noch umbenennen lässt.
- Prüfung der Anfragen im LLM-Gateway (Unit-Tests in `llm/body_test.go`): Tools des Servers, Einstellungen einzelner Anbieter und Adressen werden abgewiesen, auch Adressen an Stellen, an denen die APIs keinen Block erwarten (ein Bild per Adresse in einem Dokument aus Blöcken, `file_id` und `file_data` mit einer URL, ein Block als Objekt statt in einer Liste, unter einem anderen Schlüssel der Nachricht oder der Anfrage). Was das Modell an ein Tool übergeben hat, eine Tool-Beschreibung und ein JSON-Schema mit einer Eigenschaft `url` kommen durch. Die Ausnahme für Tool-Aufrufe gilt nicht auf der obersten Ebene. Ebenso werden abgewiesen: die Schlüssel, über die LiteLLM Ziel und Konto vom Client nimmt, auch in `metadata` und `fallbacks` (Namen aus dem Quelltext von LiteLLM 1.114.2), dieselben Schlüssel in anderer Schreibweise und Modelle, die von sich aus suchen. Ein JSON-Schema mit Eigenschaften namens `base_url`, `host` oder `api_key` und Modelle mit ähnlichen Namen kommen durch. Mit `LLM_STRICT=1` werden unbekannte Schlüssel und Blocktypen abgewiesen, und die Antwort nennt sie. Probelauf mit echtem OpenCode 2.5.0 von Hand, ohne Container (mit 2.6.6 wiederholt ohne Variante, `body`-Eintrag und Bild: dieselben Schlüssel, alles kam durch): `opencode run` über das Gateway mit `LLM_STRICT=1` an einen aufzeichnenden Mock, mit der OpenAI- und der Anthropic-API, mit einer Modell-Variante (`chat_template_kwargs`), einem `body`-Eintrag (`temperature`), einem angehängten Bild und einem Tool-Aufruf. Alle Anfragen kamen durch. OpenCode schickt dabei `model`, `messages`, `tools`, `stream`, `stream_options`, `max_completion_tokens` bzw. `max_tokens`, `system` und `thinking`, das Bild als `data:`-URL bzw. als Base64-Quelle. Nicht geprüft: ob ein bestimmter Server die abgewiesenen Formen wirklich abruft, und andere Clients als OpenCode.
- Limits einer Session im LLM-Gateway (Unit-Tests in `llm/limits_test.go`): Felder der Session-Datei, ein unbekanntes oder unlesbares Feld sperrt die Session, Zahl der Anfragen an das Modell (die Modell-Liste zählt nicht, eine abgelehnte Anfrage auch nicht), Frist (danach auch keine Modell-Liste, eine laufende Antwort endet zur Frist), `server-tools=0` gegen `LLM_SERVER_TOOLS=1`, Zähler verschwinden mit der Datei, ein neues Gateway zählt weiter, eine neue Session gleichen Namens beginnt bei 0, ohne schreibbaren Ordner ist eine Session mit Limit gesperrt, mehrere Antworten pro Anfrage werden abgelehnt, Modus `usage`. `ocbox status` mit Fake-Docker in `internal/oc/nutzung2_test.go`. Von Hand mit echtem OpenCode 2.6.6 ohne Container (`opencode run --auto --format json` über das Gateway an einen Mock): Bei 402 endet der Lauf sofort mit Exit 1 und `provider.quota`, bei 403 mit `provider.auth`, bei 400 mit `provider.invalid-request`. 429, 409, 503 und eine verweigerte Verbindung wiederholt OpenCode rund 90 Sekunden lang. Das Gateway-Programm in einem Image ohne Basis, read-only und ohne Capabilities: `docker exec … /ocbox-llm usage` liefert die Zahlen. `scripts/test-isolation.sh` prüft Limit, 402, das Ende von OpenCode, `ocbox status`, eine Anfrage mit `"n": 100` und das Limit nach `ocbox restart` mit einer echten Session.
- Speicher des LLM-Gateways (Unit-Tests in `llm/buffer_test.go`): Grenzen je Session und insgesamt, der Speicher ist nach dem Senden, einer Ablehnung und einem Abbruch wieder frei, ein verbrauchtes Limit wird vor dem Body beantwortet, Zahl der Verbindungen. Von Hand gemessen mit dem Gateway-Programm in einem Container mit 512 MB (Docker 29.9.3): zwei Sessions mit je 12 bis 24 gleichzeitigen Anfragen von 15 bis 31 MB, auch mit fast 500.000 Werten, dazu 448 offene Verbindungen mit halb gesendeten Headern von 60 KB. Der Container brauchte höchstens 390 MB und lief weiter. 5000 Verbindungen von einer Adresse: 64 bleiben offen, 16 MB. Nach `docker kill` und Start gilt das Limit weiter. Nicht gemessen: Docker Desktop.
- Ports des Rechners (`ocbox forward`): Unit-Tests für das Weiterleitungs-Programm (`llm/ports_test.go`: Daten in beide Richtungen, auch nachdem eine Seite fertig gesendet hat, belegter Port, kein Dienst hinter dem Port) und mit Fake-Docker für die Aufrufe von `ocbox`. Mit echten Containern (Docker 29 direkt auf dem Rechner) von Hand geprüft: Ein Dienst, der nur an `127.0.0.1` lauscht, kommt in einem Container am internen Session-Netz auf `localhost` an, ein anderer Port des Rechners nicht. Ein in der Sandbox belegter Port wird am Ende gemeldet, Reste einer abgebrochenen Session räumt der nächste Start weg. `scripts/test-isolation.sh` prüft dasselbe mit einer echten Session und dazu, dass ein anderes Projekt den Port nicht bekommt. Nicht geprüft: der Weg über `host.docker.internal` mit Docker Desktop. Dort ist nur nachgestellt, dass der äußere Hilfscontainer an Dockers Standardnetz einen Dienst des Rechners unter diesem Namen erreicht.
- Adressbereich der Netze (Unit-Tests mit Fake-Docker, `internal/oc/netpool_test.go`): Bereich aus dem Image und aus den Settings, öffentliche und zu kleine Bereiche werden abgelehnt, das nächste freie Netz auch dann, wenn ein anderes dazwischenkommt, vorhandene Netze werden beim Wechsel neu angelegt, aber nicht unter einer laufenden Session. Mit Docker 29.10.1 von Hand geprüft: Liegt `ocbox-egress` in `172.18.0.0/16`, erreicht ein Container darin einen Server unter `172.18.5.20` nicht (`Host is unreachable`), mit einem Bereich aus dem Gateway-Image schon. Zwei gleichzeitige Starts bekommen verschiedene Netze. `ocbox doctor` nennt dabei das Netz über der Adresse des LLM-Servers, geprüft mit `ocbox-egress` (`no route to host`) und dem Netz eines anderen Projekts (`i/o timeout` nach 30 Sekunden). Nicht getestet: Docker Desktop.
- Was für eine Session gilt (Unit-Tests mit Fake-Docker, `internal/oc/status_test.go`): Riskante Docker-Optionen werden in langer und kurzer Form erkannt, auch zusammengezogen (`-itv`), der Wert einer anderen Option nicht. Mit Docker 29.9.3 von Hand geprüft: `--log-driver none` lässt das Terminal, wie es ist, und hält das Log leer (sonst 52 MB bei 20 MB Ausgabe), und `--memory-swap` in Höhe von `--memory` nimmt den Swap weg. `LoadSettings` nennt nur Einstellungen, die aus der Umgebung kommen und von der Datei abweichen, und verlegte Ordner. Der Start gibt die Statuszeile aus und warnt bei riskanten Argumenten, Einstellungen aus der Umgebung und root, bei harmlosen Argumenten nicht. Ein Eintrag einer Session ohne Ende, deren Container nicht mehr läuft, führt beim nächsten Start einmal zu den Schlussprüfungen, ein laufender, ein sauber beendeter, einer aus einem anderen Ordner und einer ohne Ordner nicht. `ocbox down` nennt laufende Sessions. `ocbox doctor` startet den Hilfscontainer im Netz des Hosts, gibt dem Prüfcontainer dessen Port und die zusätzlichen Argumente, wertet eine angekommene Verbindung als Fehler und ein Image ohne den Modus als `not tested (!)`. Die Zeile `requests to the model:` folgt den Build-Einstellungen im Image des Gateways. Der Modus `probe` selbst hat einen Test in `llm/probe_test.go`. Mit echten Containern von Hand geprüft (Docker 29 direkt auf dem Rechner, das Gateway-Programm in einem Image ohne Basis): Aus einem internen Netz, dessen Bridge eine Adresse auf dem Host hat, kommt die Verbindung beim Hilfscontainer an und wird gezählt, aus einem Netz mit `inhibit_ipv4` nicht. Ein Image ohne den Modus endet sofort, die Meldung kommt nach 0,2 Sekunden, und nichts lauscht weiter. `scripts/test-isolation.sh` prüft Statuszeile, Warnungen und die Zeilen von `ocbox doctor` mit echten Sessions. Nicht geprüft: die Host-Prüfung unter Docker Desktop und die Zeile zum Dialog auf einem Wayland-Desktop (nur die Texte).
- Isolation mit echten Containern, `scripts/test-isolation.sh`, läuft in der CI (Job `isolation`): Das Skript baut Proxy, Fetcher, LLM-Gateway und das Image `base`, führt `ocbox doctor` aus und startet echte Sessions mit `ocbox shell -c`. Aus der Session heraus gibt es keinen direkten Weg nach außen und kein externes DNS. Der Proxy lässt einen Allowlist-Host durch und weist andere Hosts, IP-Adressen und andere Ports ab. Einen Tunnel zum Allowlist-Host mit einem anderen Namen im TLS-Handshake oder ohne TLS beendet er. Die Session läuft ohne Capabilities, mit `no-new-privileges` und Read-only-Root, sieht nur den Projektordner (`.sandbox/` darin read-only bis auf `draft/`) und das Home ihres Projekts, nicht das eines anderen, weder den Such-Key noch den LLM-Key: Als LLM-Key hat sie das Token des Gateways. Das Gateway antwortet nur mit diesem Token, nimmt den echten Key nicht an, reicht andere Pfade des Servers nicht durch, und der LLM-Server selbst ist aus der Session nicht erreichbar. Beim Server kommt der Key aus der `env`-Datei an, nie das Token. `.git`, `.git/hooks`, `.git/commondir` und ein `core.hooksPath`-Ordner lassen sich nicht umbenennen oder beschreiben, `config`, `hooks` und der Hooks-Ordner auch nicht in einem Repo im Unterordner, der Hooks-Ordner auch nicht beim Start in einem Linked Worktree, ein Commit aus der Sandbox kommt trotzdem an, und Git auf dem Host arbeitet mit der `commondir` von `ocbox` normal. Ein liegengelassener Rebase mit `exec`-Zeile wird am Ende der Session gemeldet. Bei einem `.git/hooks` als Symlink startet `ocbox` nicht. Ein Repo, das in der Session entsteht, wird am Ende und beim nächsten Start gemeldet. Eine zweite Session erreicht den Port der ersten nicht. Ein MCP-Aufruf des Fetchers liefert die Seite nur nach „y“ in `ocbox approvals`, nach „n“ nicht, und eine private Adresse wird ohne Rückfrage abgewiesen. Zum Schluss läuft OpenCode selbst in einer Session (`opencode run`, ohne `--auto`), mit `scripts/mock-llm.py` als Modell, das `websearch`, `webfetch` auf einen Allowlist-Host und `research_fetch` aufruft: `websearch` wird dem Modell nicht angeboten und ein Aufruf abgelehnt, `webfetch` scheitert an der Policy der Managed Config (ohne die Policy-Zeile lief der Abruf durch, von Hand geprüft), `research_fetch` fragt auf dem Host und liefert nach „y“ die Seite. Eine `opencode.json` im Repo nennt dabei eine andere Adresse für den LLM-Server, einen Dienst in der Sandbox: OpenCode liest die Datei, fragt aber weiter das Gateway (ohne die Adresse in der Managed Config ging die Anfrage an den Dienst, von Hand geprüft). Der Mock läuft dafür auf dem Rechner selbst, das Gateway-Image des Tests nennt ihn als LLM-Server (`host.docker.internal`).
- Die Varianten `node`, `java`, `dotnet`, `full` und `browser` baut die CI bei jedem Pull Request (Job `images`). Ihre Dockerfile-Stufen rufen die Werkzeuge einmal auf, `browser` öffnet außerdem eine Seite (siehe oben).
- Proxy mit echtem Squid (mit OpenSSL, unter Debian/Ubuntu das Paket `squid-openssl`) und lokalem DNS, `sudo scripts/test-proxy.sh`, läuft auch in der CI, dort mit der Squid-Version des Ubuntu-Runners, nicht mit der aus dem Alpine-Image des Proxys: Namen der globalen und der Projekt-Allowlist kommen durch, andere nicht. Eine URL mit IP-Adresse wird abgewiesen, auch wenn ihr Reverse-DNS-Eintrag einen Allowlist-Host nennt (ohne `dstdomain -n` kam sie durch). IP-, IP:Port- und Projekt-IP-Einträge kommen durch. Ein abgewiesener Name (HTTP, `CONNECT`, auf dem Port eines IP:Port-Eintrags) löst keine DNS-Abfrage aus, das prüft das Query-Log von dnsmasq (vorher stand jeder abgewiesene Name dort). Ein abgewiesener `CONNECT` bekommt ein 403 (auch auf einem anderen Port eines freigegebenen Hosts), kein „200“ mit einem Zertifikat des Proxys. Name im TLS-Handshake, gegen einen Webserver, der wie ein CDN auf jeden Namen antwortet und mitschreibt, nach welchen er gefragt wurde: TLS zu Namen der globalen und der Projekt-Allowlist, zu einem Host:Port-Eintrag und zu einem IP-Eintrag (mit beliebigem Namen und ohne Namen) kommt durch. Ein Handshake ohne Namen zu einem Namen der Liste wird beendet und erreicht den Webserver nicht (ohne `tls_named` in den Regeln kam er durch). Ein `CONNECT` auf einen freigegebenen Host mit einem anderen Namen im Handshake wird beendet, auch wenn der Name nur auf einem anderen Port freigegeben ist. Der Webserver sieht den Namen nie, und er wird nicht aufgelöst. Ein Tunnel ohne TLS wird beendet. Ohne die Regel `ssl_bump terminate` oder ohne das Zertifikat am Port kamen diese Verbindungen durch (von Hand geprüft). Ziele, zu denen der Proxy nie verbindet: Die Webserver des Tests laufen auf Adressen aus `198.51.100.0/24`, die das Skript an das Loopback-Gerät hängt. Ein freigegebener Name (global, mit Port, im Projekt), der auf eine Loopback-Adresse, eine Link-Local-Adresse oder in ein Netz des Rechners zeigt, bekommt 403 bzw. einen beendeten Handshake, ebenso eine solche Adresse, die selbst auf der Liste steht, und ein Name mit einer guten und einer solchen Adresse. Die Dienste dort sehen keine Anfrage (mit den Proxy-Dateien vor der Änderung kamen alle durch). Ein DNS-Server, der beim ersten Mal die Adresse des Webservers und danach eine Loopback-Adresse nennt, jeweils mit Lebensdauer 0, wird pro Name einmal gefragt, und die Anfragen gehen an den Webserver. Von Hand mit einer Cache-Zeit von 2 Sekunden geprüft: Danach fragt Squid erneut und weist die geänderte Antwort ab. Der Rechner selbst: `host.docker.internal` und ein Name unter einer freigegebenen `.containers.internal` bekommen 403 (auch als `CONNECT`), obwohl sie auf der Liste stehen und im Test auf den guten Webserver zeigen, und lösen keine DNS-Abfrage aus. Ein anderer freigegebener Name, der auf die Adresse hinter `host.docker.internal` zeigt, und diese Adresse selbst kommen nicht durch. Ein neuer Eintrag gilt nach dem Laden bei laufendem Squid. Eine Konfiguration, die Squid nicht lesen kann, wird nicht geladen, und der Proxy bedient weiter.
- Allowlist-Einträge (Unit-Tests): Was aus Ziffern und Punkten besteht und keine IPv4-Adresse ist, ist kein Eintrag, und `reload-allowlist` lässt solche Zeilen weg (mit Squid 6.14 nachgestellt: `10.0.0.0/99` in der Liste beendet Squid beim Lesen der Konfiguration). `ocbox allow` nimmt `localhost`, Loopback, Link-Local, die Container von `ocbox` und die Namen des Rechners in Containern (`host.docker.internal`, `.docker.internal`) nicht an und fragt bei einer Top-Level-Domain, einem Netz größer als /16 und einem Namen ohne Punkt, ohne Terminal trägt es sie nicht ein. Aus `.sandbox/allowlist.txt` kommen solche Einträge nie in die Frage. Mit dem Busybox von Alpine 3.25 von Hand geprüft: Das Skript liest in einem Container an zwei Netzen beide Netze aus den Routen. Ebenso von Hand, im selben Image: Zeigen `host.docker.internal` und `gateway.docker.internal` im Container auf Adressen (nachgestellt mit `--add-host`), stehen beide in `blocked-dst.txt`, ein zweiter Lauf fragt nicht erneut, und ohne die Namen kommt nichts dazu. Nicht geprüft: die Abfrage unter Docker Desktop selbst. `scripts/test-isolation.sh` prüft mit echten Containern, dass der Proxy sich weder mit einer anderen Session noch mit dem Rechner (Gateway von `ocbox-egress`) noch mit dem Fetcher verbindet, wenn deren Adressen bzw. Namen auf der Liste des Projekts stehen, und dass er `host.docker.internal` selbst abweist, wenn die Zeile in der Liste steht.
- Windows 11 mit Docker Desktop (von Hand, mit OpenCode in der TUI): `ocbox setup` per Doppelklick und aus dem Repo-Build, Kontextmenü, Projekte unter `C:\` und in einer WSL-Distribution, Home-Volumes mit zwei gleichzeitigen Sessions im selben Ordner (keine kaputte Datenbank), Aufräumen beim Schließen des Terminals, Freigabe-Dialog als Aufgabendialog (Allow, Deny, Schließen, Abbruch durch den Agenten schließt ihn), seine Position und das Zurückholen von einem fehlenden Monitor.
- Unit-Tests mit einem Fake-`docker` (das Test-Binary spielt die Docker-CLI und protokolliert jeden Aufruf, läuft auch auf dem Windows-Runner): `ocbox up` (Netz, Proxy-Mounts, Fetcher mit eigener env-Datei), Session-Netze samt Aufräumen, Anmeldung der Session beim Proxy (lädt der Proxy die Datei nicht, startet die Session nicht, und die Datei ist wieder weg), ein kompletter Session-Start (`docker run`-Argumente, Exit-Code, Aufräumen), Projekt-Images (Build nur nach Freigabe, Build-Kontext, finale Stage, alte Tags weg), `ocbox project apply` (Diff, eine Frage, Hosts und Image freigegeben, `build.log` auch bei Fehlern, Entwurf geleert, kein Lesen, Schreiben oder Löschen durch Symlinks im Entwurf, Hinweis auf nicht vollständig gezeigte Dateien), `allow`/`disallow`, `homes`, `build`/`pull` und die Freigabe-Bridge. Der Schritt im `image/Dockerfile`, der die Managed Config füllt, läuft im Test mit den Werten aus `build.conf`. Der Fetcher läuft in Tests gegen einen lokalen HTTP-Server: Redirects (gleicher Origin ohne, anderer Host mit neuer Freigabe, private Ziele blockiert), Größen- und Redirect-Limit, Content-Types.
- Freigabe-Dialog ohne Tastatur (Linux, zenity 4.0.1 unter Xvfb ohne Fenstermanager, `ocbox approvals test`): Enter, Leertaste und Esc beantworten den Dialog nicht, auch wenn der Mauszeiger über ihm steht, ein Mausklick auf „Allow“ ergibt `allow`, auf „Allow all 2“ `allow all`, auf „Deny“ `deny`. Danach hat die Tastatur wieder den Fokus von vorher. Mit `OCBOX_DIALOG_KEYBOARD=1` lehnt Enter ab. Nicht getestet: WSLg, ein Desktop mit Fenstermanager und der Windows-Dialog (dort verwirft `ocbox.exe` Klicks von der Tastatur selbst).
- Weniger Web-Dialoge (Unit-Tests im Fetcher und in `ocbox`): Die Treffer einer erlaubten Suche brauchen keine Frage, andere URLs, URLs mit Query-String und andere Sessions schon. Ein „Allow all“ beantwortet genau die im Dialog genannten Abrufe, ein „Allow“ nur den ersten. Jede genannte URL sagt, ob ihr Host in dieser Session neu ist. Bekommt eine neue Session die Adresse der vorigen, fängt sie ohne freie Treffer und mit „new in this session“ an (der Hinweis auch mit echten Containern unter Docker 29 geprüft, in der CI mit `scripts/test-isolation.sh`). Nicht getestet: der dritte Button im Windows-Dialog.
- Kommandozeile und Abläufe (Unit-Tests mit Fake-Docker): Ein unbekanntes erstes Wort startet nie eine Session, ob Tippfehler, OpenCode-Befehl oder Pfad. `--help` hinter jedem Befehl zeigt dessen Hilfe und ruft Docker nicht auf. `ocbox blocked` zeigt nur das eigene Projekt, auch wenn Docker ein Subnetz später einem anderen Projekt gegeben hat, `ocbox allow` ohne Host bietet nur dessen Hosts an und gibt bei Enter nichts frei. Die Zusammenfassung am Ende der Session nennt abgewiesene Hosts, abgelehnte Web-Anfragen und einen wartenden Entwurf und schweigt sonst. Proxy und Fetcher werden bei geänderten Einstellungen oder Images ersetzt, aber nicht unter einer laufenden Session. `ocbox setup` trägt den Key ein und fragt ohne Terminal nicht, `ocbox uninstall --all` löscht erst nach einem „y“, nicht unter einer laufenden Session und nur, was `ocbox` in seinen beiden Ordnern selbst anlegt (ein Test vergleicht die Liste mit dem Code), `ocbox uninstall` beendet Proxy, Fetcher und LLM-Gateway und löscht die Kopien der Keys. Nicht an einem echten Desktop getestet: Terminal-Glocke in der TUI, verdeckte Eingabe unter Windows.
- Dialog im Vordergrund (Linux, zenity unter Xvfb mit openbox, `xdotool` 3.20160805): Ein Fenster, das sich über den Dialog legt, liegt nach höchstens einer Sekunde wieder darunter, der Dringlichkeits-Hinweis ist gesetzt, die Buttons reagieren weiter auf die Maus. Nicht getestet: WSLg.
- Bedienung (Unit-Tests mit Fake-Docker): Ein Tippfehler in einem Befehl startet keine Session, `ocbox blocked` nennt die `ocbox allow`-Zeilen, `ocbox pull` holt nur vorhandene Varianten und startet Proxy und Fetcher nur ohne laufende Session neu, die Prüfung auf neuere Images fragt höchstens einmal am Tag und nie ohne Terminal, ein Release-Build nennt ein neueres Release aus dem Label des Proxy-Images (ein Image für eine oder mehrere Plattformen, Versionen als Zahlen verglichen), andere Builds fragen danach nicht, ein Release-Build startet nur die Images seiner Version, eine andere Registry als die eingebaute ist ein Fehler, `ocbox update` (gegen einen lokalen HTTPS-Server) installiert nur ein neueres Release mit passender Checksumme, lehnt eine falsche oder fehlende Summe, eine fehlende Datei, eine Adresse ohne https und eine Weiterleitung auf http ab und nennt `TMPDIR`, wenn das geladene Programm nicht starten darf (`install.sh` von Hand mit einem Temp-Ordner auf `noexec` geprüft), Projekt-Image und Host-Anfrage kommen in einer Frage. Der LLM-Check in `ocbox doctor` und die Abfrage der Registry (`docker buildx imagetools inspect`) sind nicht gegen einen echten Server bzw. eine echte Registry getestet.
- Ende-zu-Ende-Tests des Wrappers: `setup`, `build` (findet das Repo auch von außerhalb), `doctor`, `allow`/`disallow`/`blocked`, `run`, Sperren, Git-Schutz, Ablehnung von `$HOME`, TUI. Dazu kommen Unit-Tests (`make test`) und der Installer. Der One-Liner `curl … | bash` lief gegen eine nachgebaute Datei-Ablage (HTTP-Server) plus lokale Registry mit leerem Home: Download, Checksumme, `setup`, `pull`, zweiter Lauf als Update, danach `ocbox doctor` mit den Registry-Images. Aus einem Checkout baut der Installer das Binary per Docker.

**Noch nicht getestet**: der Schutz gegen andere Schreibweisen für `ocbox` in der WSL unter `/mnt/c` (mit `ocbox.exe` und einem Projekt in einem `ocbox casedir`-Ordner ist er auf Windows 11 geprüft, auch für ein Repo in einem Unterordner), der Browser mit OpenCode und echtem Modell, `install.cmd` (Download-Weg und Build) unter Windows, die Linux-Version in der WSL mit OpenCode in der TUI (Freigabe, Warteschlange, Session-Netze, Home pro Projekt; zenity über WSLg nur mit 125 % Skalierung ausprobiert), eine echte Websuche (bei keinem der vier Anbieter), eine echte Firmen-CA mit TLS-Inspection, ein echter LLM-Server, die CI-Beispiele in echten Pipelines (nur gelintet), macOS.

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
tools/Dockerfile             gepinnte Tool-Images (golang, gitleaks, ruff, docker), nur für Dependabot, wird nicht gebaut
ruff.toml                    Regeln für ruff (Python-Dateien in fetch/ und scripts/)
.github/dependabot.yml       Updates der gepinnten Images, Actions und Pakete
.github/workflows/update-pins.yml  wöchentlich OpenCode, sqlcmd (mit Hashes), Go-Version und die Pins in ci/ (scripts/update-pins.sh)
LICENSE                      MIT
SECURITY.md                  Sicherheitslücken privat melden
```

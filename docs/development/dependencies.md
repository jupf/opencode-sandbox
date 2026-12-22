# Abhängigkeiten und Dependabot

Alles, was von außen ins Image oder in die CI kommt, ist fest eingetragen:

| Was | Wo | Pin |
|---|---|---|
| Basis-Images (Debian, Node, Temurin, .NET, uv, Playwright, Python, Alpine) | `image/Dockerfile`, `fetch/Dockerfile`, `proxy/Dockerfile`, `llm/Dockerfile` | `tag@sha256:…` |
| Playwright MCP (Variante `browser`) | `image/browser/package.json`, `package-lock.json` | exakte Version, Lockfile mit Integrity-Hashes |
| Tool-Images: `golang` (Build-Container für `ocbox`), gitleaks, ruff, `docker` (für das GitLab-Beispiel) | `tools/Dockerfile` | `tag@sha256:…` |
| staticcheck | `Makefile` (`STATICCHECK_VERSION`) | Version, für deren Inhalt die Checksummen-Datenbank von Go bürgt |
| GitHub Actions | `.github/workflows/` | Commit-SHA, Version als Kommentar |
| Actions und Images der CI-Beispiele | `ci/` | dieselben Pins wie oben, von `scripts/update-pins.sh` übernommen |
| OpenCode, `sqlcmd` | `image/Dockerfile` | Version + SHA256 je Architektur |
| Python-Pakete des Fetchers | `fetch/requirements.txt` (Lockfile zu `fetch/requirements.in`) | exakte Version mit SHA256-Hashes, auch der indirekten Pakete |
| Zensical (baut diese Doku) | `tools/docs/requirements.txt` (Lockfile zu `requirements.in` daneben) | exakte Version mit SHA256-Hashes, auch der indirekten Pakete |
| Go | `go.mod`, `llm/go.mod` | Go-Version (keine Module außer der Standardbibliothek) |

`tools/Dockerfile` wird nie gebaut. Es sammelt die Images, die außerhalb der Image-Builds laufen, damit Dependabot sie wie die Basis-Images findet. `Makefile` (`GO_IMAGE`), `install.cmd`, die CI und der Pre-Commit-Hook lesen das Image dort per Name aus (`FROM <image> AS go` bzw. `AS gitleaks`), ebenso das Jenkins-Beispiel. Ein neues Tool-Image kommt als weitere `FROM`-Zeile dazu.

## Updates mit Dependabot

[Dependabot](https://docs.github.com/de/code-security/dependabot) hält das aktuell, Konfiguration in `.github/dependabot.yml`. Es ist in GitHub eingebaut, läuft täglich und schlägt Updates als Pull Requests vor, die durch die CI laufen:

- **Kein Automerge.** Jeder Pull Request wird von Hand gemergt, auch reine Digest-Wechsel.
- **Cooldown 3 Tage:** Ein Update erscheint erst, wenn die neue Version seit drei Tagen veröffentlicht ist. Ein kompromittierter Tag fällt in der Regel vorher auf und wird zurückgezogen. Sicherheitsupdates von Dependabot kommen ohne Wartezeit.
- **Gruppiert:** Ein Pull Request je Ökosystem und Verzeichnis (Actions, Docker je Dockerfile, pip, npm), nicht je Paket.
- **Keine Major-Sprünge der Toolchains:** Node, Temurin und .NET bleiben auf ihrer LTS-Linie; Dependabot würde sonst auch Zwischenversionen vorschlagen (Node 25, Java 24, .NET 11). Der Wechsel auf die nächste LTS geht von Hand (Tag und Digest in `image/Dockerfile`). Ebenso `mcp` 2.x, das eine Migration des Fetchers braucht (`FastMCP` heißt dort `MCPServer`).
- Die `# syntax=`-Zeile in `image/Dockerfile` bleibt Handarbeit.

## Python-Pakete des Fetchers

`fetch/requirements.in` nennt die direkten Pakete als Bereiche, `fetch/requirements.txt` ist das Lockfile dazu (von `pip-compile`): jedes Paket mit exakter Version und Hashes, auch die indirekten.

- Das Image installiert nur aus dem Lockfile (`pip install --require-hashes --only-binary :all:`). Ein Paket mit anderem Inhalt, eines ohne Hash und eines, das im Lockfile fehlt, brechen den Build ab. Erlaubt sind nur fertige Wheels, beim Build läuft also kein Setup-Skript eines Pakets.
- Dependabot aktualisiert das Lockfile, auch die indirekten Pakete (`allow: dependency-type: all`). Einen Bereich in `requirements.in` ändert es nur, wenn eine Version außerhalb erscheint.
- Nach einer Änderung an `requirements.in` von Hand: `make fetch-lock`. Das läuft im Python-Image des Fetchers (braucht also Docker), nimmt wie Dependabot nur Versionen, die seit drei Tagen veröffentlicht sind, und lässt Versionen stehen, die noch passen. Die CI installiert wie das Image und prüft, dass das Lockfile zu `requirements.in` passt.
- Die Python-Version steht an drei Stellen, die zusammenpassen müssen: Basis-Image in `fetch/Dockerfile`, Kopf des Lockfiles, `python-version` in `.github/workflows/ci.yml`. Nach einem Wechsel `make fetch-lock`.

## Playwright

Chromium kommt aus `mcr.microsoft.com/playwright` (`playwright-src` in `image/Dockerfile`), der MCP-Server aus `image/browser/package-lock.json`. Beide sollten dieselbe Playwright-Version haben (der MCP-Server hängt an einer Alpha-Version, deren Chromium-Revision meist gleich ist). Dependabot schlägt sie getrennt vor, also beide zusammen mergen. Passen die Revisionen nicht, warnt der Build (`image/browser/link-browsers.sh`) und nimmt den vorhandenen Chromium. Ob das trägt, zeigt `scripts/test-browser.sh` in der CI: Dort öffnet der MCP-Server eine Seite mit dem Chromium des Images.

## OpenCode, `sqlcmd`, die Go-Version und die CI-Beispiele

Das kann Dependabot nicht, weil zur Version im Dockerfile die SHA256-Hashes der Downloads gehören, Dependabot die `go`-Zeile nicht anhebt und in `ci/` keine Workflows sucht. Das übernimmt der Workflow `update-pins` (`.github/workflows/update-pins.yml`) mit `scripts/update-pins.sh`, jeden Montag oder von Hand (Actions › update-pins › Run workflow):

- Er nimmt das neueste Release, das seit drei Tagen veröffentlicht ist, kein Pre-Release ist und die Archive für amd64 und arm64 hat, beide ebenso lange unverändert (die Dateien eines Releases lassen sich austauschen), nur innerhalb der aktuellen Major-Version und nie eine ältere. Eine neue Major-Version nennt er nur (im Pull Request bzw. in der Zusammenfassung des Laufs), der Wechsel geht von Hand.
- Die Hashes berechnet er aus den heruntergeladenen Archiven, nicht aus einer Prüfsummendatei desselben Releases. Nennt GitHub für die Datei einen anderen Hash oder keinen, bricht er ab.
- In den CI-Beispielen zieht er die Version von OpenCode mit und übernimmt die Pins, die dieses Repo selbst nutzt: die Actions aus `.github/workflows/ci.yml`, die Images aus `tools/Dockerfile`.
- Die `go`-Zeile beider Module wird die älteste Go-Version, die noch Sicherheitsupdates bekommt (Go unterstützt die zwei neuesten Minor-Versionen). Die CI testet mit genau dieser Version.
- Änderungen kommen als ein Pull Request vom Branch `pins/update`, ein offener wird aktualisiert, solange niemand anderes auf den Branch gepusht hat. Weil der Pull Request vom Token des Workflows kommt, wartet die CI auf eine Freigabe: im Pull Request „Approve workflows to run“ klicken, nach jeder Aktualisierung neu. Vor dem Merge den Changelog von OpenCode auf Änderungen an Config, Policies, Permissions und Netz lesen.
- In den Einstellungen des Repos muss dafür unter Actions › General › Workflow permissions „Allow GitHub Actions to create and approve pull requests“ an sein.
- Lokal: `scripts/update-pins.sh` im Repo-Root ändert die Dateien und nennt die Änderungen (braucht `curl`, `jq`, GNU `date`).

## Was ein Review leisten kann

Was ein Review eines Digest-Updates prüfen kann, ist begrenzt: Der Pull Request zeigt nur alten und neuen Digest. Er stellt sicher, dass der Wechsel bewusst passiert und durch die CI läuft, nicht dass das neue Image sauber ist.

Digest eines Tags von Hand nachschlagen: `docker buildx imagetools inspect <image>:<tag>` (Zeile `Digest:`).

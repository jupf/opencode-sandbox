# opencode-sandbox

[OpenCode](https://opencode.ai) 2 in einem Docker-Container. Gemountet wird nur das aktuelle Projektverzeichnis, und ins Netz geht es ausschließlich über einen Allowlist-Proxy. Gedacht für Teams, die OpenCode mit einem **selbst gehosteten LLM** nutzen (vLLM, SGLang, Ollama, llama.cpp, LiteLLM, …) und den Agenten trotzdem nicht frei aufs Dateisystem und ins Netz lassen wollen.

**Benutzen:** Dein Team hat die Sandbox schon eingerichtet? Dann reicht der [Schnellstart](#schnellstart), danach [Die erste Session](docs/einstieg/erste-session.md).
**Fürs Team einrichten:** LLM-Server eintragen, Images bauen und veröffentlichen, siehe [Entwicklung](docs/entwicklung/index.md).

Was die Sandbox zusagt und was nicht, steht kurz in [Garantien und Nicht-Garantien](docs/sicherheit/garantien.md).

Status: Prototyp. Getestet unter Linux mit Docker 29 und unter Windows 11 mit Docker Desktop, siehe [Was getestet ist](docs/entwicklung/getestet.md).

```
WSL2 / Linux / Windows (Docker Desktop)
 └─ ocbox  (Wrapper, Go-Binary)
     └─ docker run opencode-sandbox:<variante>          Netz: eigenes internes Netz pro Session (keine Route raus)
          ├─ <projekt>        ← nur $PWD, read-write (gleicher Pfad wie auf dem Host)
          │   ├─ .git/hooks   ← read-only
          │   ├─ .git/config  ← read-only (dazu .git/commondir)
          │   └─ .sandbox/    ← read-only (nur .sandbox/draft/ schreibbar)
          ├─ /home/dev        ← persistentes Home pro Projekt (OpenCode-State, npm/m2/nuget-Caches)
          └─ /etc/opencode    ← Managed Config und Skills (nicht überschreibbar)

 ocbox-proxy  (Squid)   Session-Netze + ocbox-egress   Allowlist: Hosts des Teams, pro Projekt mehr
 ocbox-llm    (Gateway) Session-Netze + ocbox-egress   reicht LLM-Anfragen an den LLM-Server weiter und setzt den API-Key ein
 ocbox-fetch  (MCP)     Session-Netze + ocbox-fetch-net  Recherche (Abruf + Websuche), jede Anfrage mit Freigabe auf dem Host
 ocbox-fetch-egress     ocbox-fetch-net + ocbox-egress   einziger Weg des Fetchers nach außen, nur zu öffentlichen Adressen
```

## Features

**Isolation**
- Gemountet wird nur das Projekt, `.git/hooks`, `.git/config` und `.git/commondir` read-only, auf Wunsch auch `.vscode/` und `.idea/`. Container mit eigener UID, `--cap-drop ALL`, read-only Root-Dateisystem ([Architektur](docs/sicherheit/index.md))
- Eigenes internes Netz pro Session ohne Route nach außen und ohne IP auf dem Host: Sessions sehen sich nicht gegenseitig ([Netz pro Session](docs/sicherheit/netzwerk.md#netz-pro-session))
- Eigenes Home pro Projekt, damit OpenCode-Verläufe, Configs und Caches nicht zwischen Projekten geteilt werden, verwaltet mit `ocbox homes` ([Home pro Projekt](docs/sicherheit/home-und-daten.md#home-pro-projekt))
- Managed Config mit festem LLM-Provider und Policies, die User- und Projekt-Config nicht aushebeln können ([Managed Config](docs/sicherheit/managed-config.md))

**Netz und Recherche**
- Squid-Proxy mit Allowlist: global, pro Projekt (`ocbox allow`, `-g` für alle) und als Vorschlag aus dem Repo (`.sandbox/allowlist.txt`, wird erst nach Rückfrage übernommen). Ports nur ausdrücklich, `ocbox blocked` zeigt, was für das Projekt abgewiesen wurde, und am Ende jeder Session fasst `ocbox` es samt den passenden `ocbox allow`-Zeilen zusammen ([Allowlist pro Projekt](docs/anleitungen/allowlist.md))
- Einzelne Ports von `localhost` des Rechners in der Sandbox, pro Projekt (`ocbox forward <port>`): Die Dev-Version einer App oder ein Tunnel liegt dort unter derselben Adresse ([Ports des Rechners](docs/sicherheit/ports.md))
- Web-Tools `research_fetch` und `research_search` statt `webfetch`/`websearch`, Suchanbieter wählbar: Tavily, Brave, Exa oder Kagi. Der API-Key liegt nur im Fetcher ([Netzwerk-Konzept](docs/sicherheit/netzwerk.md))
- Abrufe und Suchen werden auf dem Host freigegeben: Dialog mit Art der Anfrage, Projekt und Warteschlange (zenity unter Linux/WSL, TaskDialog unter Windows), merkt sich die Position. Die Treffer einer erlaubten Suche brauchen keine eigene Frage, mehrere wartende Seiten kommen in einen Dialog, neue Hosts sind markiert. Er wird nur mit der Maus beantwortet, damit ein Enter für OpenCode nichts ablehnt. Ohne Dialog geht `ocbox approvals` im Terminal ([Freigabe auf dem Host](docs/sicherheit/web-freigabe.md))
- Warteschlange pro Session, Anfragen warten statt abzulaufen, Logs ohne Query-Strings

**Images**
- Varianten `base`, `node`, `java`, `dotnet`, `full`, alle mit Python, `uv`, `psql` und `sqlcmd` ([Varianten](docs/anleitungen/varianten.md))
- Variante `browser`: Chromium mit Playwright MCP, damit die KI Web-Apps selbst im Browser testet, auch Dev-Server auf localhost in der Sandbox, und Abläufe als Video aufnimmt ([Browser-Variante](docs/anleitungen/varianten.md#browser-variante))
- Eigenes Image pro Projekt über `.sandbox/Dockerfile`, angelegt mit `ocbox project init`. Gebaut wird nur nach Freigabe des Inhalts, die Policies des Basis-Images bleiben ([Eigenes Image pro Projekt](docs/anleitungen/projekt-image.md))
- Die KI kennt die Sandbox: Skills im Image erklären Netz, Grenzen und alle `ocbox`-Kommandos. Ein Projekt-Image schreibt sie als Entwurf nach `.sandbox/draft/`, `ocbox project apply` übernimmt ihn nach einer Rückfrage und baut ([Mit der KI erstellen](docs/anleitungen/projekt-image.md#mit-der-ki-erstellen))
- Der API-Key des LLM-Servers liegt nicht in der Sandbox: Ein Gateway-Container setzt ihn ein und reicht nur die LLM-Endpunkte durch ([LLM-Gateway](docs/sicherheit/llm-gateway.md))
- LLM-Server und Modelle werden beim Build eingesetzt (`build.conf`, `models.jsonc`), Downloads im Image sind gegen fest eingetragene SHA-256-Hashes geprüft ([Build-Konfiguration](docs/entwicklung/build.md))

**Installation und Plattformen**
- Linux, WSL und natives Windows mit Docker Desktop (`ocbox.exe`, ohne WSL-Distribution und ohne PowerShell, Kontextmenü im Explorer) ([Windows](docs/einstieg/windows.md))
- `install.sh` bzw. `install.cmd` laden `ocbox` mit Prüfsumme und rufen `ocbox setup` auf, `ocbox uninstall` macht es rückgängig ([Was `ocbox setup` macht](docs/einstieg/installation.md#was-ocbox-setup-macht))
- `ocbox doctor` prüft Isolation, die TLS-Namensprüfung des Proxys, LLM-Server und Key und endet mit einem klaren Urteil. `ocbox` fragt höchstens einmal am Tag, ob neuere Images gezogen werden sollen, und startet Proxy, Fetcher und LLM-Gateway selbst neu, wenn sich Einstellungen oder Images geändert haben ([Images aktualisieren](docs/anleitungen/images-aktualisieren.md), [Wann Einstellungen wirken](docs/referenz/konfiguration.md#wann-einstellungen-wirken))
- Feste Regel auf der Kommandozeile: Alles vor `--` gehört `ocbox`, nur was hinter `--` steht, geht an OpenCode (`ocbox -- -c`). `ocbox help <befehl>` erklärt jeden Befehl mit Beispielen ([Was an OpenCode geht](docs/referenz/befehle.md#was-an-opencode-geht))
- Vorlagen für die Veröffentlichung per CI (GitHub Actions, GitLab, Jenkins) ([Veröffentlichen per CI](docs/entwicklung/ci.md))

## Schnellstart

Voraussetzungen unter Linux bzw. WSL: Docker und `sudo apt install curl zenity xdotool` (Details unter [Installation](docs/einstieg/installation.md)). Unter **Windows** geht es auch ohne WSL-Distribution mit Docker Desktop: `install.cmd` herunterladen und doppelklicken, siehe [Windows](docs/einstieg/windows.md).

```bash
curl -fsSL https://files.example.internal/opencode-sandbox/install.sh | bash
```

Der Installer fragt nach dem API-Key des LLM-Servers, bietet die Websuche an und prüft am Ende Isolation, LLM-Server und Key. Steht dort `all good`:

```bash
cd ~/projekte/mein-projekt && ocbox
```

Hängt ein Build in der Sandbox am Netz, zeigt `ocbox blocked` den abgewiesenen Host samt dem passenden `ocbox allow`. Mehr unter [Wenn etwas nicht geht](docs/anleitungen/fehlersuche.md).

Die Adresse des Installers hängt davon ab, wo euer Team ihn veröffentlicht, siehe [Veröffentlichen per CI](docs/entwicklung/ci.md).

## Dokumentation

Als Webseite mit Suche: **<https://jupf.github.io/opencode-sandbox/>**. Dieselben Seiten liegen als Markdown unter [`docs/`](docs/index.md):

| Bereich | Inhalt |
|---|---|
| Einstieg | [Installation](docs/einstieg/installation.md), [Windows](docs/einstieg/windows.md), [Die erste Session](docs/einstieg/erste-session.md), [Begriffe](docs/einstieg/begriffe.md) |
| Anleitungen | [Hosts freigeben](docs/anleitungen/allowlist.md), [Freigabe-Dialog](docs/anleitungen/web-freigabe.md), [Image-Varianten](docs/anleitungen/varianten.md), [Eigenes Image](docs/anleitungen/projekt-image.md), [Wenn etwas nicht geht](docs/anleitungen/fehlersuche.md) |
| Nachschlagen | [Befehle](docs/referenz/befehle.md), [Konfiguration](docs/referenz/konfiguration.md), [Meldungen](docs/referenz/meldungen.md) |
| Sicherheit | [Architektur im Überblick](docs/sicherheit/index.md), [Garantien und Nicht-Garantien](docs/sicherheit/garantien.md), [Bekannte Grenzen](docs/sicherheit/grenzen.md) |
| Entwicklung | [Repo-Checkout](docs/entwicklung/index.md), [Build-Konfiguration](docs/entwicklung/build.md), [Veröffentlichen per CI](docs/entwicklung/ci.md), [Entscheidungen](docs/entwicklung/entscheidungen.md), [Schnittstellen](docs/entwicklung/schnittstellen.md), [Was getestet ist](docs/entwicklung/getestet.md), [Ideen](docs/entwicklung/ideen.md) |

## Sicherheit

Sicherheitslücken bitte privat melden, wie in [SECURITY.md](SECURITY.md) beschrieben, nicht als öffentliches Issue.

## Lizenz

[MIT](LICENSE)

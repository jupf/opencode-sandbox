# opencode-sandbox

[OpenCode](https://opencode.ai) 2 in einem Docker-Container. Gemountet wird nur das aktuelle Projektverzeichnis, und ins Netz geht es ausschließlich über einen Allowlist-Proxy. Gedacht für Teams, die OpenCode mit einem **selbst gehosteten LLM** nutzen (vLLM, SGLang, Ollama, llama.cpp, LiteLLM, …) und den Agenten trotzdem nicht frei aufs Dateisystem und ins Netz lassen wollen.

Status: Prototyp. Getestet unter Linux mit Docker 29 und unter Windows 11 mit Docker Desktop, siehe [Was getestet ist](docs/entwicklung.md#was-getestet-ist).

```
WSL2 / Linux / Windows (Docker Desktop)
 └─ oc  (Wrapper, Go-Binary)
     └─ docker run opencode-sandbox:<variante>          Netz: eigenes internes Netz pro Session (keine Route raus)
          ├─ <projekt>        ← nur $PWD, read-write (gleicher Pfad wie auf dem Host)
          │   ├─ .git/hooks   ← read-only
          │   └─ .git/config  ← read-only
          ├─ /home/dev        ← persistentes Home pro Projekt (OpenCode-State, npm/m2/nuget-Caches)
          └─ /etc/opencode    ← Managed Config (nicht überschreibbar)

 oc-proxy  (Squid)   Session-Netze + oc-egress   Allowlist: LLM-Server, Paket-Registries, pro Projekt mehr
 oc-fetch  (MCP)     Session-Netze + oc-egress   Recherche (Abruf + Websuche), jede Anfrage mit Freigabe auf dem Host
```

## Schnellstart

Voraussetzungen unter Linux bzw. WSL: Docker und `sudo apt install curl zenity xdotool` (Details in [Getting Started](docs/getting-started.md#installation)). Unter **Windows** geht es auch ohne WSL-Distribution mit Docker Desktop: `install.cmd` herunterladen und doppelklicken, siehe [Windows](docs/getting-started.md#windows-docker-desktop).

```bash
curl -fsSL https://files.example.internal/opencode-sandbox/install.sh | bash
```

API-Key in `~/.config/opencode-sandbox/env` eintragen, dann:

```bash
oc doctor
```

```bash
cd ~/projekte/mein-projekt && oc
```

Die Adresse des Installers hängt davon ab, wo euer Team ihn veröffentlicht, siehe [Veröffentlichen per CI](docs/entwicklung.md#veröffentlichen-per-ci).

## Dokumentation

| Dokument | Inhalt |
|---|---|
| [Getting Started](docs/getting-started.md) | Voraussetzungen, Installation (Linux/WSL und Windows), Konfiguration, Befehle, Image-Varianten, eigenes Image pro Projekt |
| [Konzept](docs/konzept.md) | Netzwerk und Proxy, Recherche mit Freigabe auf dem Host, Managed Config und Policies, bekannte Grenzen |
| [Entwicklung](docs/entwicklung.md) | Repo-Checkout und eigene Builds, Veröffentlichen per CI, der Go-Wrapper, was getestet ist, Repo-Struktur |
| [Ideen](docs/ideen.md) | `oc update`, Ports zum Host, Signatur für Windows |

## Lizenz

[MIT](LICENSE)

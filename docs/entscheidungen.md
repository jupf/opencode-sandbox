# Entscheidungen

[← zurück zum README](../README.md)

Was hier steht, ist mit Absicht so und kein Versehen.
Jede Zeile nennt die Entscheidung, ihren technischen Grund und die Stelle, an der sie umgesetzt oder beschrieben ist.
Wer eine davon ändern will, ändert zuerst diese Seite im selben Pull Request und begründet es dort.
Eine neue Entscheidung dieser Art bekommt hier eine Zeile.

## Aufbau

| Entscheidung | Grund | Wo |
|---|---|---|
| `ocbox` und das LLM-Gateway nutzen nur die Go-Standardbibliothek | Beide stehen zwischen Agent und Rechner bzw. Key. Jedes fremde Modul wäre Code an dieser Stelle, der geprüft und aktuell gehalten werden müsste | `go.mod`, `llm/go.mod` |
| `ocbox` ruft die `docker`-CLI auf, nicht die API der Engine | Kontexte, `DOCKER_HOST`, Docker Desktop und Registry-Logins gelten so wie beim Benutzer, ohne eigenen Client | `internal/oc/docker.go` |
| Linux (auch WSL2) und Windows mit Docker Desktop, macOS nicht | Die Prüfungen des Arbeitsordners, die Mounts und der Dialog sind je Plattform geschrieben und getestet. Ohne diese Arbeit gäbe es die Zusagen dort nicht | `internal/oc/platform_*.go` |
| Linux und Windows verhalten sich gleich | Dialog, Installation und Befehle sind dieselben, Unterschiede stehen einzeln in der Doku | [Windows](konzept.md#windows) |
| Unter Windows startet `ocbox` keine PowerShell und keine Hilfsprozesse | Skript-Hosts, die ein anderes Programm startet, fallen bei Virenscannern und EDR auf. Dialog, Registry und PATH gehen im Prozess über Systemaufrufe | `internal/oc/dialog_windows.go`, `taskdialog_windows.go`, `setup_windows.go` |
| Unter Windows liegt das Home der Sandbox in einem Docker-Volume, unter Linux in einem Ordner | SQLite-Datenbanken (OpenCode) gehen auf Bind-Mounts über die Dateifreigabe von Docker Desktop kaputt | `internal/oc/platform_windows.go`, `home.go` |
| Keine Rückwärtskompatibilität | Status Prototyp. Alte Namen, Aliase und Umstiegshilfen wären Code und Doku ohne Nutzer | [README](../README.md) |

## Netz

| Entscheidung | Grund | Wo |
|---|---|---|
| Jede Session hat ein eigenes internes Netz | Eine Session erreicht keine andere und über das Netz nicht den Host | [Netz pro Session](konzept.md#netz-pro-session), `internal/oc/network.go` |
| Die eingebaute Allowlist des Proxys ist leer, auch ohne Paket-Registries | Was eine Session ins System installiert, ist mit dem Container weg und müsste bei jedem Start neu geholt werden. Werkzeuge und Pakete gehören deshalb ins Projekt-Image (`.sandbox/Dockerfile`), das der Host baut, ohne dass der Agent daran beteiligt ist. Eine Registry auf der Allowlist ist die Ausnahme für wechselnde Werkzeuge, die jemand pro Projekt freigibt und sieht, denn sie ist auch ein Weg nach außen. `ocbox project init` nennt die Registries deshalb nur als Kommentar | `proxy/allowlist.d/00-base.txt`, [Projekt-Images](konzept.md#projekt-images), `internal/oc/registries.go` |
| Ein Eintrag ohne Port gilt nur für 80 und 443 | Ein Hostname soll nicht jeden Dienst auf diesem Host öffnen. Andere Ports stehen ausdrücklich da | `internal/oc/allowlist.go`, `proxy/squid.conf` |
| Der Proxy verbindet nie zu Loopback, Link-Local und den eigenen Netzen | Ein Name auf der Allowlist darf nicht auf den Host oder die Infrastruktur zeigen können | `blocked_dst` in `proxy/squid.conf` |
| Den Host erreicht die Sandbox nur über `ocbox forward`, Port für Port | Die Liste schreibt nur `ocbox` auf dem Host, nichts im Projektordner kann einen Port hinzufügen | [Ports des Rechners](konzept.md#ports-des-rechners), `internal/oc/forward.go` |
| Der LLM-Server steht nicht auf der Allowlist | Am Gateway vorbei hätte die Sandbox einen Weg zum Server ohne dessen Prüfungen | [LLM-Gateway](konzept.md#llm-gateway), `internal/oc/llmhost.go` |

## Web-Tools

| Entscheidung | Grund | Wo |
|---|---|---|
| Die Freigabe passiert im Fetcher und auf dem Host, nicht in OpenCode | Der MCP-Endpunkt ist aus der Sandbox erreichbar. Eine Rückfrage im Client ließe sich mit `curl` umgehen | [Freigabe auf dem Host](konzept.md#freigabe-auf-dem-host), `fetch/server.py` |
| Die eingebauten Tools `webfetch` und `websearch` von OpenCode sind gesperrt | Der Fetcher ist der einzige Weg ins Web, sonst gäbe es einen zweiten ohne Freigabe | `image/opencode/managed.jsonc` |
| Auch Hosts der Allowlist brauchen im Fetcher eine Freigabe | Der Fetcher holt mit anderen Regeln als der Proxy. Eine Ausnahme wäre ein zweiter Maßstab | `fetch/server.py` |
| Der Key des Suchanbieters liegt nur im Fetcher, der des LLM-Servers nur im Gateway | Mit dem Key in der Sandbox könnte der Agent die API selbst aufrufen, bei Suchanbietern auch beliebige Seiten abrufen | `splitEnvFiles` in `internal/oc/llmenv.go` |
| Bei mehreren Sessions bleibt der Dialog bis zu drei Fragen bei einer Session, kein Reihum | Wer antwortet, bleibt im Zusammenhang einer Recherche und entscheidet nicht blind im Wechsel | `APPROVE_STREAK` in `fetch/server.py` |
| Der Dialog ist ohne weitere Einstellung nur mit der Maus zu bedienen | Eine Taste, die gerade für ein anderes Fenster gedacht war, darf nichts freigeben | `OCBOX_DIALOG_KEYBOARD`, `internal/oc/approvals.go` |
| Eine Anfrage wartet, statt nach kurzer Zeit abgelehnt zu werden | Wie die Rückfragen in OpenCode. Eine Ablehnung nach Zeit würde zum schnellen Klicken erziehen | [Freigabe auf dem Host](konzept.md#freigabe-auf-dem-host) |

## Build und Verteilung

| Entscheidung | Grund | Wo |
|---|---|---|
| Was beim Bauen feststeht, steht in `build.conf` und im Image, nicht in den Settings | Wer Images zieht, braucht keine LLM-URL und keine Modelle. Und die Settings eines Benutzers können den Weg zum Server nicht umlenken | [Build-Konfiguration](entwicklung.md#build-konfiguration) |
| Die Version der Images ist nicht einstellbar, sie hängt am Binary | Ein Image einer anderen Version hätte eine andere Managed Config, andere Skills oder einen anderen Vertrag mit dem Gateway | `imageTag` in `internal/oc/settings.go` |
| Ein Binary mit eingebauter Registry nimmt keine andere | Die Images sind die Grenze der Sandbox. Eine Variable in der Umgebung darf sie nicht austauschen | `checkRegistry` in `internal/oc/settings.go` |
| Settings werden geparst, nie ausgeführt | Eine Datei, die eine Shell einliest, wäre ein Weg, Code auf dem Host zu starten | `ParseSettings` in `internal/oc/settings.go` |
| Alles von außen ist gepinnt, Updates kommen mit drei Tagen Abstand und werden von Hand gemergt | Ein kompromittiertes Release fällt meist in den ersten Tagen auf. Ein automatischer Merge brächte es ungesehen ins Image | [Abhängigkeiten und Dependabot](entwicklung.md#abhängigkeiten-und-dependabot) |
| Der Fetcher installiert nur fertige Wheels aus einem Lockfile mit Hashes | Beim Build läuft kein Setup-Skript eines Pakets, und ein ausgetauschtes Paket bricht den Build ab | `fetch/Dockerfile`, `fetch/requirements.txt` |
| Dieses Repo veröffentlicht selbst nichts, `ci/` enthält nur Beispiele | Registry, Ablage und Team-Einstellungen sind je Einsatz verschieden und gehören nicht in ein allgemeines Repo | `ci/` |

## Projekt

| Entscheidung | Grund | Wo |
|---|---|---|
| Der Agent schreibt Änderungen an `.sandbox/` nur als Entwurf nach `.sandbox/draft/` | Aus `.sandbox/` baut der Host ein Image und liest Freigaben. Übernommen wird erst nach einem Blick auf den Diff | `internal/oc/draft.go`, [Projekt-Images](konzept.md#projekt-images) |
| Keine Unterstützung für Devcontainer | Deren Features laufen beim Build als root mit Netz, und ein Editor, der sich in den Container hängt, reicht Zugangsdaten und Ports durch. Beides hebt Zusagen auf | [Bekannte Grenzen](konzept.md#bekannte-grenzen-und-offene-punkte) |

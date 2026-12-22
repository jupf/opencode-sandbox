# ocbox

`ocbox` startet [OpenCode](https://opencode.ai) in einer Docker-Sandbox.
Der Agent arbeitet am Projekt, sieht aber nur dessen Ordner und kommt nur auf Wegen ins Netz, die du kennst: Hosts, die du freigibst, Webseiten, die du einzeln erlaubst, und der LLM-Server deines Teams, ohne dessen Key.

![Netzaufbau: Die Sandbox hängt in einem internen Netz. Nach draußen führen nur LLM-Gateway, Proxy und Fetcher.](bilder/netzaufbau.svg)

## Schnellstart

Unter Linux oder in der WSL, mit Docker und `sudo apt install curl zenity xdotool`:

```bash
curl -fsSL https://files.example.internal/opencode-sandbox/install.sh | bash
```

```bash
cd ~/projekte/mein-projekt && ocbox
```

Die Adresse des Installers hängt davon ab, wo euer Team ihn veröffentlicht.
Unter Windows geht es auch [ohne WSL-Distribution](einstieg/windows.md).

## Wo steht was?

| Ich will … | Seite |
|---|---|
| `ocbox` installieren | [Installation](einstieg/installation.md), [Windows](einstieg/windows.md) |
| wissen, was beim ersten Start passiert | [Die erste Session](einstieg/erste-session.md) |
| einen Host freigeben, weil ein Build hängt | [Hosts freigeben](anleitungen/allowlist.md) |
| ein Werkzeug in der Sandbox haben, das fehlt | [Eigenes Image pro Projekt](anleitungen/projekt-image.md) |
| einen Fehler oder eine Warnung verstehen | [Wenn etwas nicht geht](anleitungen/fehlersuche.md), [Meldungen](referenz/meldungen.md) |
| einen Befehl oder eine Einstellung nachschlagen | [Befehle](referenz/befehle.md), [Konfiguration](referenz/konfiguration.md) |
| wissen, was die Sandbox zusagt und was nicht | [Garantien und Nicht-Garantien](sicherheit/garantien.md) |
| verstehen, wie sie gebaut ist | [Architektur im Überblick](sicherheit/index.md) |
| sie für ein Team einrichten | [Build-Konfiguration](entwicklung/build.md), [Veröffentlichen per CI](entwicklung/ci.md) |
| etwas daran ändern | [Entwicklung](entwicklung/index.md), [Entscheidungen](entwicklung/entscheidungen.md) |

Die Doku ist deutsch, die Meldungen von `ocbox` und der Freigabe-Dialog sind englisch.

Status: Prototyp.
Was geprüft ist, steht unter [Was getestet ist](entwicklung/getestet.md).

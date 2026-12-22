# Installation

Für Linux und die WSL. Unter Windows ohne eigene WSL-Distribution geht es mit [Docker Desktop](windows.md).

Eine Person (oder die CI) baut Images und Binary mit den Team-Einstellungen (LLM-URL, Firmen-CA, Allowlist) und veröffentlicht sie, siehe [Veröffentlichen per CI](../entwicklung/ci.md). Alle anderen installieren mit einem Befehl.

## Voraussetzungen

| Was | Wofür | Installation (Debian/Ubuntu, auch WSL) |
|---|---|---|
| Docker | Pflicht. Docker Engine unter Linux, oder Docker Desktop mit aktivierter WSL-Integration und dann **in der WSL** | – |
| `curl` | Pflicht für den Installer | `sudo apt install curl` |
| `zenity` | Empfohlen: Freigabe-Dialog für die Web-Tools (Abruf und Websuche). Ohne zenity gibt man mit `ocbox approvals` in einem zweiten Terminal frei | `sudo apt install zenity` |
| `xdotool` | Empfohlen: Der Dialog öffnet sich dort, wo man ihn zuletzt hingeschoben hat, und nimmt keine Tastatureingaben an, siehe [Der Freigabe-Dialog](../anleitungen/web-freigabe.md) | `sudo apt install xdotool` |
| WSLg | Unter WSL für den Dialog. Bei WSL2 unter Windows 11 bzw. mit dem Store-WSL standardmäßig dabei, Test: `echo $WAYLAND_DISPLAY` | `wsl --update` |
| Go ≥ 1.26 | Nur zum Bauen aus dem Repo, sonst geht es auch per Docker (`make docker-build`) | – |

Kurz: `sudo apt install curl zenity xdotool`. Die Pakete heißen unter Arch (`sudo pacman -S curl zenity xdotool`) und Fedora (`sudo dnf install curl zenity xdotool`) genauso.

## Installieren

```bash
curl -fsSL https://files.example.internal/opencode-sandbox/install.sh | bash
```

Das Skript lädt `ocbox` für die CPU-Architektur, prüft die SHA256-Checksumme und ruft dann [`ocbox setup`](#was-ocbox-setup-macht) auf, genau wie unter Windows. Die Checksumme liegt auf derselben Ablage wie das Programm: Sie erkennt einen kaputten Download, keinen ausgetauschten. Aus einem Repo-Checkout baut es `ocbox` stattdessen selbst. `--no-pull` lässt das Ziehen der Images weg (`curl … | bash -s -- --no-pull`), `OCBOX_INSTALL_DIR` ändert den Zielordner.

`ocbox setup` fragt im Terminal nach dem API-Key des LLM-Servers und bietet danach die Websuche an: Anbieter wählen, dann dessen Key eingeben (Keys bleiben unsichtbar, Enter überspringt jede Frage). Hat es die Images aus der Registry geholt, prüft es die Installation am Ende mit `ocbox doctor`. Steht dort `all good`, im Projekt `ocbox` starten. Was dann passiert, steht unter [Die erste Session](erste-session.md). Wer die Frage überspringt, trägt den Key später in `~/.config/opencode-sandbox/env` ein (siehe [Konfiguration](../referenz/konfiguration.md)) und ruft `ocbox doctor` selbst auf.

Wer Skripte nicht ungelesen ausführen will:

```bash
curl -fsSLO https://files.example.internal/opencode-sandbox/install.sh
```

```bash
less install.sh && bash install.sh
```

Das Skript läuft erst los, wenn es komplett heruntergeladen ist. Bricht die Verbindung ab, wird kein halbes Skript ausgeführt.

## Was `ocbox setup` macht

`ocbox setup` ist auf allen Plattformen derselbe Schritt. Installer (`install.sh`, `install.cmd`, Doppelklick auf `ocbox.exe`) besorgen nur das Binary und rufen ihn auf. Alles passiert für den eigenen Benutzer, ohne Admin-Rechte, und ein erneuter Aufruf mit einem neueren `ocbox` aktualisiert:

1. `ocbox` kopiert sich nach `~/.local/bin/ocbox` (Windows: `%LOCALAPPDATA%\Programs\opencode-sandbox\ocbox.exe`). Das klappt auch, während eine Session läuft.
2. Damit man es findet: Unter Linux prüft `ocbox`, ob der Ordner im `PATH` ist, und sagt sonst, was zu tun ist. Unter Windows trägt es den Ordner in den Benutzer-PATH ein und legt den Kontextmenü-Eintrag „Open OpenCode sandbox here“ an.
3. Fehlende Config-Dateien werden aus Vorlagen angelegt, nichts wird überschrieben. Unter Linux kommt die [Tab-Vervollständigung](../referenz/befehle.md#tab-vervollständigung) für bash und fish dazu.
4. Läuft `ocbox` aus einem Repo-Checkout (`<repo>/bin/ocbox`), merkt es sich den Checkout als `OCBOX_REPO` in `settings`, damit `ocbox build` ihn findet. Ein `setup` aus einem anderen Checkout ersetzt den Eintrag.
5. Ist eine Registry eingebaut und kommt `ocbox` nicht aus einem Checkout, zieht es die Images (`--no-pull` lässt das weg). Aus einem Checkout baut man sie mit `ocbox build`.
6. Es prüft Docker und den Freigabe-Dialog (Linux: `zenity`, `xdotool`) und nennt, was fehlt, mit dem Installationsbefehl der Distribution.
7. Steht in `env` noch kein API-Key für den LLM-Server, fragt es im Terminal danach und trägt ihn ein. Ist die Websuche noch nicht eingerichtet (Anbieter oder Key leer), fragt es nach dem Anbieter (`tavily`, `brave`, `exa` oder `kagi`, als Name oder Nummer) und dessen Key und trägt beide ein. Keys bleiben bei der Eingabe unsichtbar, Enter überspringt jede Frage, die Suche bleibt dann aus. Ohne Terminal fragt es nicht.
8. Hat es die Images geholt, läuft `ocbox doctor`. Zum Schluss nennt es die Schritte, die noch fehlen. Mit Images aus der Team-Registry ist das meist nur noch der Start. Steht bei einem eigenen Build noch keine LLM-URL in `build.conf`, nennt es diesen Schritt. Fehlt `image/opencode/models.jsonc`, nennt es auch diesen Schritt. Liegt in `image/certs/` kein Zertifikat, erinnert es daran, dass eigene Root-Zertifikate (Firmen-CA) dorthin gehören. Danach folgen `ocbox build` und `ocbox doctor`. Am Ende verweist es auf `ocbox help`, unter Windows außerdem auf die Zeile für die Tab-Vervollständigung in PowerShell.

## Updates

`ocbox update` holt das neueste Release von derselben Ablage wie der Installer, prüft die SHA256-Checksumme und ruft dessen `ocbox setup` auf. Das ersetzt das installierte `ocbox` (unter Windows auch während einer Session) und zieht die Images der neuen Version (`--no-pull`: nicht jetzt). `ocbox update --check` fragt nur die Registry, ob es ein neueres Release gibt. Das tut `ocbox` auch selbst beim Start, höchstens einmal am Tag (`newer ocbox release`). Denselben Installer-Befehl noch einmal auszuführen geht weiterhin. Ein `ocbox`, das aus dem Checkout gebaut wurde, kennt keine Ablage: Dort aktualisiert man den Checkout und baut neu. Ein Release von `ocbox` startet nur die Images, die mit ihm veröffentlicht wurden: Eine neue OpenCode-Version oder ein neu gebautes Image kommt also mit dem nächsten `ocbox`, siehe [Images aktualisieren](../anleitungen/images-aktualisieren.md).

## Deinstallation

`ocbox uninstall` löscht `~/.local/bin/ocbox` und beendet Proxy, Fetcher und LLM-Gateway samt den Kopien der Keys, die sie bekommen haben. Läuft noch eine Session, bleiben sie, und `ocbox` nennt den Befehl für später. Config (mit den Keys in `env`), Daten und die Homes der Projekte (`ocbox homes`) bleiben liegen. `ocbox uninstall --all` entfernt auch sie, dazu Netze und Images der Sandbox: Es zeigt vorher, was es löschen würde, und fragt einmal. In Ordnern, die `OCBOX_CONFIG_DIR` oder `OCBOX_DATA_DIR` nennt, löscht es nur, was von `ocbox` stammt. Die Projekte selbst fasst es nicht an.

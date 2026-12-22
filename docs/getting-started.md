# Getting Started

[← zurück zum README](../README.md)

Installieren, einrichten und `ocbox` im Projekt starten. Wie die Sandbox funktioniert und warum, steht im [Konzept](konzept.md).

Die Doku ist deutsch, die Meldungen von `ocbox` und der Freigabe-Dialog sind englisch.

## Begriffe

| Begriff | Bedeutung |
|---|---|
| Projekt | Die Git-Wurzel des Ordners, in dem `ocbox` gestartet wird, ohne Git der Ordner selbst. Am Projekt hängen Sandbox-Home, Allowlist und Projekt-Image. Eingehängt wird trotzdem nur der Ordner, in dem man startet, siehe [Projekt und gestarteter Ordner](#projekt-und-gestarteter-ordner) |
| Sandbox-Session | Ein Lauf von `ocbox` bzw. `ocbox shell`: ein Container mit eigenem Netz. Nicht zu verwechseln mit der Sitzung in OpenCode, die `ocbox -- -c` fortsetzt |
| Image-Variante | Welches Sandbox-Image läuft: `base`, `node`, `java`, `dotnet`, `full`, `browser` |
| Projekt-Image | Ein eigenes Image des Projekts aus `.sandbox/Dockerfile`, das auf einer Image-Variante aufsetzt |
| Sandbox-Home | `/home/dev` im Container, pro Projekt getrennt: OpenCode-Verläufe und Paket-Caches |
| Allowlist-Eintrag | Ein Host, den Programme in der Sandbox über den Proxy erreichen dürfen: `ocbox allow` |
| Host-Anfrage des Projekts | Hosts, die ein Repo in `.sandbox/allowlist.txt` vorschlägt. Sie gelten erst nach einem „y“ im Terminal |
| Web-Tools | `research_fetch` und `research_search`, der einzige Weg der KI ins freie Web |
| Web-Freigabe | Die Antwort im Dialog (oder in `ocbox approvals`) auf eine Anfrage der Web-Tools |
| Image-Freigabe | Das „y“ im Terminal, bevor `ocbox` ein neues oder geändertes Projekt-Image baut |

## Installation

Eine Person (oder die CI) baut Images und Binary mit den Team-Einstellungen (LLM-URL, Firmen-CA, Allowlist) und veröffentlicht sie, siehe [Veröffentlichen per CI](entwicklung.md#veröffentlichen-per-ci). Alle anderen installieren mit einem Befehl.

Voraussetzungen:

| Was | Wofür | Installation (Debian/Ubuntu, auch WSL) |
|---|---|---|
| Docker | Pflicht. Docker Engine unter Linux, oder Docker Desktop mit aktivierter WSL-Integration und dann **in der WSL** | – |
| `curl` | Pflicht für den Installer | `sudo apt install curl` |
| `zenity` | Empfohlen: Freigabe-Dialog für die Web-Tools (Abruf und Websuche). Ohne zenity gibt man mit `ocbox approvals` in einem zweiten Terminal frei | `sudo apt install zenity` |
| `xdotool` | Empfohlen: Der Dialog öffnet sich dort, wo man ihn zuletzt hingeschoben hat, und nimmt keine Tastatureingaben an, siehe [Der Freigabe-Dialog](#der-freigabe-dialog) | `sudo apt install xdotool` |
| WSLg | Unter WSL für den Dialog. Bei WSL2 unter Windows 11 bzw. mit dem Store-WSL standardmäßig dabei, Test: `echo $WAYLAND_DISPLAY` | `wsl --update` |
| Go ≥ 1.26 | Nur zum Bauen aus dem Repo, sonst geht es auch per Docker (`make docker-build`) | – |

Kurz: `sudo apt install curl zenity xdotool`. Die Pakete heißen unter Arch (`sudo pacman -S curl zenity xdotool`) und Fedora (`sudo dnf install curl zenity xdotool`) genauso.

```bash
curl -fsSL https://files.example.internal/opencode-sandbox/install.sh | bash
```

Das Skript lädt `ocbox` für die CPU-Architektur, prüft die SHA256-Checksumme und ruft dann [`ocbox setup`](#was-ocbox-setup-macht) auf, genau wie unter Windows. Die Checksumme liegt auf derselben Ablage wie das Programm: Sie erkennt einen kaputten Download, keinen ausgetauschten. Aus einem Repo-Checkout baut es `ocbox` stattdessen selbst. `--no-pull` lässt das Ziehen der Images weg (`curl … | bash -s -- --no-pull`), `OCBOX_INSTALL_DIR` ändert den Zielordner.

`ocbox setup` fragt im Terminal nach dem API-Key des LLM-Servers und bietet danach die Websuche an: Anbieter wählen, dann dessen Key eingeben (Keys bleiben unsichtbar, Enter überspringt jede Frage). Hat es die Images aus der Registry geholt, prüft es die Installation am Ende mit `ocbox doctor`. Steht dort `all good`, im Projekt `ocbox` starten. Was dann passiert, steht unter [Die erste Session](#die-erste-session). Wer die Frage überspringt, trägt den Key später in `~/.config/opencode-sandbox/env` ein (siehe [Konfiguration](#konfiguration)) und ruft `ocbox doctor` selbst auf.

**Updates:** `ocbox update` holt das neueste Release von derselben Ablage wie der Installer, prüft die SHA256-Checksumme und ruft dessen `ocbox setup` auf. Das ersetzt das installierte `ocbox` (unter Windows auch während einer Session) und zieht die Images der neuen Version (`--no-pull`: nicht jetzt). `ocbox update --check` fragt nur die Registry, ob es ein neueres Release gibt. Das tut `ocbox` auch selbst beim Start, höchstens einmal am Tag (`newer ocbox release`). Denselben Installer-Befehl noch einmal auszuführen geht weiterhin. Ein `ocbox`, das aus dem Checkout gebaut wurde, kennt keine Ablage: Dort aktualisiert man den Checkout und baut neu. Ein Release von `ocbox` startet nur die Images, die mit ihm veröffentlicht wurden: Eine neue OpenCode-Version oder ein neu gebautes Image kommt also mit dem nächsten `ocbox`, siehe [Images aktualisieren](#images-aktualisieren).

Wer Skripte nicht ungelesen ausführen will:

```bash
curl -fsSLO https://files.example.internal/opencode-sandbox/install.sh
```

```bash
less install.sh && bash install.sh
```

Das Skript läuft erst los, wenn es komplett heruntergeladen ist. Bricht die Verbindung ab, wird kein halbes Skript ausgeführt.

**Deinstallation:** `ocbox uninstall` löscht `~/.local/bin/ocbox` und beendet Proxy, Fetcher und LLM-Gateway samt den Kopien der Keys, die sie bekommen haben. Läuft noch eine Session, bleiben sie, und `ocbox` nennt den Befehl für später. Config (mit den Keys in `env`), Daten und die Homes der Projekte (`ocbox homes`) bleiben liegen. `ocbox uninstall --all` entfernt auch sie, dazu Netze und Images der Sandbox: Es zeigt vorher, was es löschen würde, und fragt einmal. In Ordnern, die `OCBOX_CONFIG_DIR` oder `OCBOX_DATA_DIR` nennt, löscht es nur, was von `ocbox` stammt. Die Projekte selbst fasst es nicht an.

### Was `ocbox setup` macht

`ocbox setup` ist auf allen Plattformen derselbe Schritt. Installer (`install.sh`, `install.cmd`, Doppelklick auf `ocbox.exe`) besorgen nur das Binary und rufen ihn auf. Alles passiert für den eigenen Benutzer, ohne Admin-Rechte, und ein erneuter Aufruf mit einem neueren `ocbox` aktualisiert:

1. `ocbox` kopiert sich nach `~/.local/bin/ocbox` (Windows: `%LOCALAPPDATA%\Programs\opencode-sandbox\ocbox.exe`). Das klappt auch, während eine Session läuft.
2. Damit man es findet: Unter Linux prüft `ocbox`, ob der Ordner im `PATH` ist, und sagt sonst, was zu tun ist. Unter Windows trägt es den Ordner in den Benutzer-PATH ein und legt den Kontextmenü-Eintrag „Open OpenCode sandbox here“ an.
3. Fehlende Config-Dateien werden aus Vorlagen angelegt, nichts wird überschrieben. Unter Linux kommt die [Tab-Vervollständigung](#tab-vervollständigung) für bash und fish dazu.
4. Läuft `ocbox` aus einem Repo-Checkout (`<repo>/bin/ocbox`), merkt es sich den Checkout als `OCBOX_REPO` in `settings`, damit `ocbox build` ihn findet. Ein `setup` aus einem anderen Checkout ersetzt den Eintrag.
5. Ist eine Registry eingebaut und kommt `ocbox` nicht aus einem Checkout, zieht es die Images (`--no-pull` lässt das weg). Aus einem Checkout baut man sie mit `ocbox build`.
6. Es prüft Docker und den Freigabe-Dialog (Linux: `zenity`, `xdotool`) und nennt, was fehlt, mit dem Installationsbefehl der Distribution.
7. Steht in `env` noch kein API-Key für den LLM-Server, fragt es im Terminal danach und trägt ihn ein. Ist die Websuche noch nicht eingerichtet (Anbieter oder Key leer), fragt es nach dem Anbieter (`tavily`, `brave`, `exa` oder `kagi`, als Name oder Nummer) und dessen Key und trägt beide ein. Keys bleiben bei der Eingabe unsichtbar, Enter überspringt jede Frage, die Suche bleibt dann aus. Ohne Terminal fragt es nicht.
8. Hat es die Images geholt, läuft `ocbox doctor`. Zum Schluss nennt es die Schritte, die noch fehlen. Mit Images aus der Team-Registry ist das meist nur noch der Start. Steht bei einem eigenen Build noch keine LLM-URL in `build.conf`, nennt es diesen Schritt. Fehlt `image/opencode/models.jsonc`, nennt es auch diesen Schritt. Liegt in `image/certs/` kein Zertifikat, erinnert es daran, dass eigene Root-Zertifikate (Firmen-CA) dorthin gehören. Danach folgen `ocbox build` und `ocbox doctor`. Am Ende verweist es auf `ocbox help`, unter Windows außerdem auf die Zeile für die Tab-Vervollständigung in PowerShell.

## Windows (Docker Desktop)

`ocbox` läuft auch nativ unter Windows, ohne eigene WSL-Distribution. Die Container laufen in Docker Desktop, `ocbox.exe` ruft dessen `docker.exe` auf. Was Docker Desktop intern für seine Linux-VM nutzt (WSL2 oder Hyper-V), verwaltet Docker Desktop selbst.

Voraussetzungen:

| Was | Wofür |
|---|---|
| Docker Desktop | Pflicht, im Modus „Linux containers“ (Standard). Lizenzpflichtig ab 250 Mitarbeitenden oder 10 Mio. $ Umsatz |
| Git für Windows | Empfohlen. Ohne Git schützt `ocbox` nur ein `.git` direkt im gestarteten Ordner |

Installation:

1. `install.cmd` von derselben Ablage herunterladen wie `install.sh` und doppelklicken (oder im Terminal ausführen). Es lädt mit dem eingebauten `curl.exe` die passende `ocbox-windows-<arch>.exe`, prüft die SHA256-Checksumme mit `certutil` und ruft [`ocbox setup`](#was-ocbox-setup-macht) auf, genau wie `install.sh` unter Linux. `install.cmd --no-pull` lässt das Ziehen der Images weg. Ohne Ablage selbst bauen, siehe unten.
2. Alternativ geht auch die `ocbox-windows-amd64.exe` (bzw. `-arm64.exe`) direkt: doppelklicken oder `ocbox-windows-amd64.exe setup`. Beim ersten Start einer im Browser heruntergeladenen Datei warnt Windows SmartScreen („Unbekannter Herausgeber“), dann „Weitere Informationen“ → „Trotzdem ausführen“.
3. `ocbox setup` kopiert sich nach `%LOCALAPPDATA%\Programs\opencode-sandbox\ocbox.exe`, trägt diesen Ordner in den **Benutzer-PATH** ein, legt den **Kontextmenü-Eintrag** an, erstellt die Config und zieht die Images. Alles nur für den eigenen Benutzer (HKCU), ohne Admin-Rechte und ohne PowerShell.
4. `ocbox setup` fragt nach dem API-Key des LLM-Servers, bietet die Websuche an und prüft die Installation mit `ocbox doctor`, wenn es die Images aus der Registry geholt hat. Danach ein **neues** Terminal öffnen und im Projektordner `ocbox` starten. Die Keys stehen in `%APPDATA%\opencode-sandbox\env`.

**Eigener Build aus dem Repo** (ohne Ablage und Registry), in dieser Reihenfolge:

1. Repo **unter Windows** klonen (`git clone …`). `.gitattributes` sorgt für die richtigen Zeilenenden (Shell-Skripte LF, `.cmd` CRLF).
2. Firmen-CA als `*.crt` (PEM) nach `image\certs\`, falls nötig. `ocbox build` kopiert sie auch für den Fetcher.
3. Im Repo-Ordner `install.cmd` ausführen (Doppelklick oder im Terminal). Es baut `bin\ocbox.exe`, mit Go für Windows oder sonst in einem `golang`-Container von Docker Desktop, und ruft danach `bin\ocbox.exe setup` auf.
4. Davor muss nichts angepasst werden: Setup legt die Config nur an, wenn sie fehlt, und überschreibt nichts. Aus dem Checkout zieht es keine Images, merkt sich aber den Checkout für `ocbox build`.
5. Im Repo `build.conf.example` nach `build.conf` kopieren und die LLM-URL eintragen (bei der Anthropic-API oder LiteLLMs `/v1/messages` auch `LLM_API=anthropic`, damit Prompt-Caching greift), außerdem `image\opencode\models.example.jsonc` nach `models.jsonc` kopieren und die Modelle anpassen (siehe [Build-Konfiguration](entwicklung.md#build-konfiguration)). Dann ein neues Terminal öffnen und in `%APPDATA%\opencode-sandbox\env` den `OCBOX_LLM_API_KEY` eintragen.
6. Im Repo-Ordner die Images bauen: `ocbox build` (Standard-Variante) bzw. `ocbox build java node`.
7. `ocbox doctor`, dann im Projektordner `ocbox` oder per Rechtsklick „Open OpenCode sandbox here“.

Ändern sich später die CA, `build.conf` oder `models.jsonc`, `ocbox build` erneut ausführen, Proxy, Fetcher und LLM-Gateway startet `ocbox` beim nächsten Start selbst mit den neuen Images neu. Nach einem `git pull` außerdem `install.cmd`, denn `ocbox build` baut nur die Images, nicht `ocbox.exe`. Laufende Sessions und `ocbox approvals` danach neu starten: Den Freigabe-Dialog zeigt das `ocbox.exe`, das die Session gestartet hat.

**Kontextmenü:** Rechtsklick auf einen Ordner oder in einen Ordner hinein → „Open OpenCode sandbox here“. Unter Windows 11 steht der Eintrag unter „Weitere Optionen anzeigen“ (oder Shift+F10). Es öffnet sich ein Terminal mit der Session. Bei einem Fehler bleibt das Fenster offen, bis man Enter drückt.

**Update:** `ocbox update`, wie unter Linux (siehe [Installation](#installation)). `install.cmd` erneut auszuführen oder eine neue `ocbox-windows-*.exe` mit `setup` geht weiterhin. Beides ersetzt `ocbox.exe` auch dann, wenn gerade eine Session läuft, und zieht die Images der neuen Version. Beim eigenen Build aus dem Repo gilt der Absatz oben: `git pull`, `ocbox build`, `install.cmd`.

**Deinstallation:** `ocbox uninstall` entfernt Kontextmenü und PATH-Eintrag und beendet Proxy, Fetcher und LLM-Gateway, wenn keine Session läuft. Den Ordner `%LOCALAPPDATA%\Programs\opencode-sandbox` löscht man danach von Hand, ein laufendes Programm kann sich nicht selbst löschen. Config, Daten und die Home-Volumes der Projekte (`ocbox homes`) bleiben liegen, `ocbox uninstall --all` entfernt nach einer Rückfrage auch sie samt Containern und Images.

**Wo das Projekt liegt**, entscheidet über Tempo und Schutz. Empfohlen ist die WSL-Distribution:

| Ort | Tempo im Container | Schutz von Git und `.sandbox` | Was zu tun ist |
|---|---|---|---|
| WSL-Distribution (`\\wsl.localhost\Ubuntu\home\…`) | schnell | vollständig | In Docker Desktop unter Settings → Resources → **WSL integration** die Distribution einschalten |
| Ordner von `ocbox casedir` auf einem Windows-Laufwerk | langsam | vollständig | Einmal pro Projekt: Ordner anlegen, Projekt hinein klonen. Programme brauchen dort die exakte Schreibweise |
| normaler Ordner auf einem Windows-Laufwerk | langsam | lückenhaft, `ocbox` warnt bei jedem Start | nichts |

Die Einzelheiten und die übrigen Unterschiede zu Linux/WSL:

- **Pfade:** `C:\Users\me\proj` heißt im Container `/c/Users/me/proj`. `ocbox` verweigert Laufwerkswurzeln, das Benutzerprofil selbst, `AppData`, `.ssh` und Co. ([Liste](konzept.md#gesperrte-arbeitsordner)), die Systemordner (`%SystemRoot%`, `%ProgramFiles%`, `%ProgramFiles(x86)%`, `%ProgramData%`, ohne diese Variablen ihre Standardorte unter `C:\`) und Netzwerkpfade.
- <a id="projekte-unter-c"></a>**Projekte unter `C:\`:** Windows ignoriert Groß- und Kleinschreibung. Die Sandbox erreicht `.git/config` dort auch als `.GIT/config` und kommt so am Schutz von Git und Projekt-Image vorbei, `ocbox` warnt dann beim Start. Abhilfe einmal pro Projekt: `ocbox casedir C:\dev\projekt` legt einen leeren case-sensitiven Ordner an (ein NTFS-Flag, das Windows nur auf leeren Ordnern setzt und das alle darin angelegten Ordner erben). Das Projekt dort hinein klonen (`git clone <url> C:\dev\projekt`) oder kopieren, nicht verschieben: Ein verschobener Ordner behält sein altes Verhalten. Ein Klon bringt nur mit, was eingecheckt ist. Dateien, die Git ignoriert (`.env`, lokale Einstellungen), kopiert man danach von Hand, Abhängigkeiten wie `node_modules` installiert man neu. Die Warnung beim Start schlägt als Ordner `<projekt>-cs` vor. Programme müssen Dateien in diesem Ordner danach in der exakten Schreibweise ansprechen. Projekte in einer WSL-Distribution brauchen das nicht. Hintergrund unter [Bekannte Grenzen](konzept.md#bekannte-grenzen-und-offene-punkte).
- **Config** liegt unter `%APPDATA%\opencode-sandbox\`, Daten unter `%LOCALAPPDATA%\opencode-sandbox\`. Das **Sandbox-Home** jedes Projekts (OpenCode-Sitzungen und -Datenbank, Caches) liegt in einem Docker-Volume `ocbox-home-<projekt>-<hash>`, nicht in einem Windows-Ordner: Über die Dateifreigabe von Docker Desktop funktioniert das Locking von SQLite nicht, gleichzeitige Sessions würden die Datenbank zerstören („database disk image is malformed“). Ansehen geht mit `ocbox shell`, auflisten mit `ocbox homes`, zurücksetzen mit `ocbox homes rm <name>` (Sessions des Projekts beendet).
- **Performance:** Ordner unter `C:\` sind im Container langsamer als ein Linux-Dateisystem, spürbar bei `npm install` oder großen Builds.
- **Projekte in einer WSL-Distribution** (`\\wsl.localhost\Ubuntu\home\…`, z.B. per Kontextmenü im Explorer): Docker Desktop kann solche Ordner von Windows aus nicht mounten. `ocbox.exe` startet die Session deshalb über `wsl.exe -d <Distro> --exec docker …` mit dem Linux-Pfad. Voraussetzung: In Docker Desktop ist unter Settings → Resources → **WSL integration** diese Distribution eingeschaltet. In der Distribution braucht es kein eigenes `ocbox`. Solche Projekte sind im Container deutlich schneller als Ordner unter `C:\`, und der Pfad im Container ist derselbe wie mit der Linux-Version.
- **Aus einer WSL-Shell heraus** reicht `alias ocbox=ocbox.exe` in der `~/.bashrc`, eine zweite Installation ist nicht nötig. Das funktioniert unter `/mnt/c/…` und im WSL-Dateisystem. Umgebungsvariablen wie `OCBOX_VARIANT` kommen nur mit `WSLENV` an, z.B. `export WSLENV=OCBOX_VARIANT`.

## Konfiguration

Alles liegt unter `~/.config/opencode-sandbox/` (Windows: `%APPDATA%\opencode-sandbox\`). `ocbox setup` (ruft auch der Installer auf) legt fehlende Dateien aus Vorlagen an und überschreibt nichts. Für eine frische Datei die alte umbenennen und `ocbox setup` erneut ausführen.

- `env`: `OCBOX_LLM_API_KEY`, der API-Key des LLM-Servers. Er landet nur im LLM-Gateway, nicht in der Sandbox, siehe [LLM-Gateway](konzept.md#llm-gateway). Dazu optional die Websuche für `research_search`: `OCBOX_SEARCH_PROVIDER` (`tavily`, `brave`, `exa` oder `kagi`) und `OCBOX_SEARCH_API_KEY`, der API-Key dieses Anbieters. In der Vorlage sind beide leer, `ocbox setup` fragt danach. Beide landen nur im Fetcher-Container, nicht in der Sandbox. Fehlt eins davon (oder ist der Anbieter unbekannt), bietet der Fetcher `research_search` gar nicht an, das Tool steht dann nicht im Kontext des Agenten. `ocbox doctor` zeigt, ob die Suche an ist. Eine Änderung wirkt beim nächsten Start von `ocbox`, siehe [Wann Einstellungen wirken](#wann-einstellungen-wirken).
- `settings` (Format `KEY=value`, Umgebungsvariablen `OCBOX_*` haben Vorrang). Die wichtigsten Schlüssel:
  - `OCBOX_DEFAULT_VARIANT`: Image-Variante, siehe [Varianten](#varianten)
  - `OCBOX_MEMORY`, `OCBOX_CPUS`, `OCBOX_PIDS`: Ressourcen der Sandbox. Swap bekommt sie zu `OCBOX_MEMORY` nicht dazu. `OCBOX_PIDS` ist die Höchstzahl der Prozesse und Threads (Standard `4096`)
  - `OCBOX_TMP_SIZE`: Größe von `/tmp` und von `/var/tmp` in der Sandbox (Standard `4g` je Ordner). Beide liegen im Arbeitsspeicher und zählen zu `OCBOX_MEMORY`
  - `OCBOX_NETWORK_POOL`: Adressbereich der Docker-Netze von `ocbox`, z.B. `10.213.0.0/16`, statt des Bereichs aus den Images. `docker` überlässt die Wahl Docker. Siehe [Adressbereich der Netze](konzept.md#adressbereich)
  - `OCBOX_DOCKER_ARGS`: zusätzliche `docker run`-Argumente, z.B. Umgebungsvariablen (`-e FOO=bar`). Werte mit Leerzeichen in Anführungszeichen: `OCBOX_DOCKER_ARGS='-e "FOO=a b"'`. Die Argumente stehen bei jedem Start in der Statuszeile. Nehmen sie der Sandbox einen Teil weg (`--privileged`, `--cap-add`, `-v`, `--network`, `--security-opt` und ähnliche), warnt `ocbox` beim Start, und `ocbox doctor` prüft mit ihnen
  - `OCBOX_GITCONFIG`: Was die Sandbox von der Git-Konfiguration des Hosts bekommt. `safe` (Standard) Name, E-Mail, Zeilenenden (`core.autocrlf`) und weitere harmlose Einstellungen, `full` die ganze System- und Benutzerkonfiguration, `none` nichts. Warum, steht unter [Bekannte Grenzen](konzept.md#bekannte-grenzen-und-offene-punkte)
  - `OCBOX_GIT_SCAN=0`: nur das eigene `.git` des Projekts schützen und nicht nach weiteren und neuen Repos im Ordner suchen (z.B. bei sehr großen Ordnern auf langsamen Laufwerken)
  - `OCBOX_EDITOR_READONLY=1`: `.vscode/` und `.idea/` im Projektordner sind in der Sandbox read-only, siehe [Einstellungen des Editors](konzept.md#einstellungen-des-editors)
  - `OCBOX_CASE_SENSITIVE=0`: auf Windows-Laufwerken beim Start keine (leeren) Ordner case-sensitiv stellen, siehe [Projekte unter `C:\`](#projekte-unter-c)
  - `OCBOX_DIALOG_POSITION=0`: Dialog nicht an der letzten Position öffnen (Linux: nicht über X11)
  - `OCBOX_DIALOG_BELL=0`: keine Terminal-Glocke, wenn eine Web-Anfrage 30 Sekunden auf eine Antwort wartet
  - `OCBOX_DIALOG_KEYBOARD=1`: Der Dialog lässt sich auch per Tastatur beantworten, „Deny“ ist der Standard-Button. Ohne die Einstellung geht es nur mit der Maus, siehe [Der Freigabe-Dialog](#der-freigabe-dialog)
  - `OCBOX_FETCH_SEARCH_RESULTS=0`: Auch die Treffer einer erlaubten Suche fragen einzeln, siehe [Der Freigabe-Dialog](#der-freigabe-dialog)
  - `OCBOX_UPDATE_CHECK=0`: beim Start nicht nach neueren Images fragen, siehe [Images aktualisieren](#images-aktualisieren)
  - `OCBOX_FETCH=0`: die Web-Tools abschalten (kein Fetcher, kein Dialog)
  - `OCBOX_REGISTRY`: leer für lokal gebaute Images. Ein `ocbox` mit eingebauter Registry nimmt sonst nur diese, eine andere ist ein Fehler. Siehe [Entwicklung](entwicklung.md#image-tags-und-registry)
- `opencode.jsonc`: nur persönliche bzw. Team-Einstellungen (Agents, Commands, Permissions). Provider und Modelle sind im Image festgelegt, siehe [Konzept](konzept.md#managed-config-und-policies).

### Modelle

LLM-URL und Modelle sind Teil des Images (Managed Config), nicht der Settings. Images aus der Team-Registry bringen sie mit. Wer selbst baut, trägt die URL in `build.conf` und die Modelle in `image/opencode/models.jsonc` im Repo ein, siehe [Build-Konfiguration](entwicklung.md#build-konfiguration). Im laufenden OpenCode wechselt man das Modell mit `/models`. Reicht der Kontext eines Modells nicht, hilft ein zweiter Eintrag mit größerem Limit, siehe [Mehr Kontext bei Bedarf](entwicklung.md#grosser-kontext).

`ocbox doctor` zeigt, ob alles passt: Isolation, ob der Proxy den Namen im TLS-Handshake prüft, ob der LLM-Server über das LLM-Gateway erreichbar ist und den Key annimmt, ob `OCBOX_LLM_API_KEY` gesetzt ist, ob die Registry neuere Images hat und wie Web-Anfragen freigegeben werden. Mit einem Fehler endet es nur, wenn die Isolation nicht hält. Probleme mit dem LLM-Server markiert es mit `(!)` und nennt den Handgriff, z.B. den Key in `env` prüfen.

## Die erste Session

`cd <projekt> && ocbox` startet OpenCode in der Sandbox. Der Reihe nach kann Folgendes kommen:

1. **Hinweise und Fragen im Terminal**, bevor OpenCode den Bildschirm übernimmt. Die meisten Starts haben keine davon.
   - `Pull now? [y/N]`: Die Registry hat neuere Images, siehe [Images aktualisieren](#images-aktualisieren).
   - `Build this image? [y/N]`: Das Projekt bringt ein neues oder geändertes `.sandbox/Dockerfile` mit. `ocbox` zeigt den Inhalt bzw. die Änderung. Erst lesen, dann antworten, siehe [Eigenes Image pro Projekt](#eigenes-image-pro-projekt).
   - `Allow these hosts for this project? [y/N]`: Das Projekt schlägt in `.sandbox/allowlist.txt` Hosts vor, siehe [Allowlist pro Projekt](#allowlist-pro-projekt).
   - `looking for git repositories in this folder …` oder `asking the registry for newer images …`: Ein Schritt dauert länger als zwei Sekunden, und `ocbox` sagt, was es gerade tut. Das kann die Suche nach Git-Repos in einem großen Ordner sein oder die tägliche Frage an die Registry.
   - `Press Enter to start the session`: `ocbox` hat eine Sicherheitswarnung ausgegeben und wartet, damit man sie liest. Was sie bedeuten, steht unter [Meldungen und was zu tun ist](#meldungen-und-was-zu-tun-ist).
   - **Die Statuszeile** kommt bei jedem Start als Letztes und bleibt nach der Session im Terminal stehen. Sie sagt, womit die Session läuft: `ocbox: shop · image: java · project allowlist (3) · host ports: 3000 · web tools: dialog`. Das sind Projekt, Image (mit `+ project image`, wenn das Projekt ein eigenes mitbringt), die Zahl der Hosts auf der Liste des Projekts, die Ports des Rechners und wie Web-Anfragen freigegeben werden (`dialog`, `ocbox approvals` oder `off`). Nur wenn es zutrifft, folgen `docker arguments: …` (aus `OCBOX_DOCKER_ARGS`), `from the environment: …` (die Namen der Einstellungen, die aus der Umgebung statt aus `settings` kommen, die Warnung darüber nennt die Werte) und `runs as root`.
2. **OpenCode startet.** Modell wechseln mit `/models`. Die KI arbeitet im Projektordner, Programme wie `npm` oder `mvn` erreichen nur die Hosts der Allowlist.
3. **Der Freigabe-Dialog** erscheint, sobald die KI eine Webseite lesen oder im Web suchen will, siehe unten.
4. **Am Ende** der Session fasst `ocbox` zusammen, was liegen geblieben ist. Eine Session ohne Vorkommnisse endet ohne Ausgabe.
   - Hosts, die der Proxy in dieser Session abgewiesen hat, mit den fertigen `ocbox allow`-Zeilen.
   - Web-Anfragen, die abgelehnt wurden oder ohne Antwort blieben.
   - Ein Entwurf der KI in `.sandbox/draft/`, mit dem Hinweis auf `ocbox project apply`.
   - Warnungen, z.B. zu neuen Git-Repos, einem liegengelassenen Rebase oder neuen Dateien in der OpenCode-Konfiguration des Projekt-Homes.

**Was die KI lesen kann:** alles im eingehängten Ordner, auch `.env`-Dateien, lokale Konfiguration und die Git-Historie. `ocbox` sucht nicht nach Geheimnissen und warnt nicht davor. Zugangsdaten, die die KI nicht sehen soll, gehören nicht in den Projektordner. Nach außen kommt sie damit nur über die Allowlist und über Web-Anfragen, die man freigibt.

### Der Freigabe-Dialog

Die Web-Tools fragen mit einem Dialog auf dem eigenen Bildschirm, außerhalb des Terminals: oben die Art der Anfrage und das Projekt, darunter Host und vollständige URL bzw. der Suchbegriff, unten wie viele Anfragen noch warten.

- **Lesen, dann klicken.** Über die URL selbst (Pfad, Query) könnten Daten aus dem Projekt nach draußen gehen. „Allow“ ruft die Seite ab, „Deny“ sagt der KI, dass sie es nicht noch einmal versuchen soll.
- **Eine Suche, dann ihre Treffer.** Wer eine Websuche erlaubt, erlaubt damit auch das Lesen der Seiten, die diese Suche liefert. Der Suchdialog sagt das („Includes: …“). Alle anderen Seiten fragen einzeln. `OCBOX_FETCH_SEARCH_RESULTS=0` schaltet das ab.
- **Mehrere auf einmal.** Warten mehrere Seiten desselben Projekts, zeigt der Dialog sie zusammen („Also waiting“), mit einem Button „Allow all N“. „Allow“ gilt nur für die oberste URL.
- **Neuer Host?** Über dem Host steht, ob das Projekt in dieser Session schon von dort gelesen hat („new in this session“), bei mehreren Seiten auch bei jeder weiteren. Bei einem neuen Host genauer hinsehen.
- **Nur mit der Maus.** Der Dialog erscheint, während man tippt. Damit ein Enter, das für OpenCode gedacht war, keine Anfrage ablehnt, nimmt er keine Tastatureingaben an. Unter Windows gilt das für Enter, Leertaste, Esc und Alt+F4. Unter Linux gibt `ocbox` den Tastaturfokus an das vorherige Fenster zurück, das braucht `xdotool` und den X11-Modus (`OCBOX_DIALOG_POSITION` nicht auf 0). Ohne `xdotool` und im einfachen Meldungsfenster unter Windows funktioniert die Tastatur weiter. `OCBOX_DIALOG_KEYBOARD=1` schaltet die Tastatur bewusst ein, „Deny“ ist dann der Standard-Button.
- **Er wartet.** Eine Anfrage läuft nicht ab. Wer kurz weg ist, findet den Dialog bei der Rückkehr vor.
- **Im Vordergrund.** Der Dialog bleibt über den anderen Fenstern (Linux: mit `xdotool`). Wartet eine Anfrage 30 Sekunden, läutet `ocbox` einmal die Glocke des Terminals, in dem die Session läuft. Viele Terminals markieren dann den Tab. `OCBOX_DIALOG_BELL=0` schaltet das ab. `ocbox status` zeigt, bei welcher Session Anfragen warten.
- **Kein Dialog?** `ocbox approvals` in einem zweiten Terminal beantwortet die Anfragen dort. `ocbox approvals test` zeigt einen Beispieldialog, `ocbox doctor` nennt die Art des Dialogs.

Die Einzelheiten (Suchtreffer, Warteschlange, Weiterleitungen, Logs) stehen im Konzept unter [Freigabe auf dem Host](konzept.md#freigabe-auf-dem-host).

### Meldungen und was zu tun ist

Jede Meldung ist gleich aufgebaut:

```
ocbox: warning: new git repositories during this session (2)
  vendor/lib/.git
  tools/gen/.git
  do: check config and hooks there before using git, or delete them
  why: ocbox help warnings
```

- **Die erste Zeile sagt, was los ist.** Ihre ersten Wörter unterscheiden sie von jeder anderen Meldung, eine Anzahl steht am Ende in Klammern. `warning:` ist eine Warnung, `error:` ein Fehler, mit dem der Befehl endet. Ohne beides ist es ein Hinweis.
- **Darunter eingerückt steht, wo:** Pfade, Hosts oder Namen, je einer pro Zeile. Pfade im gestarteten Ordner sind relativ zu ihm. Lange Listen enden mit `... and N more`.
- **`do:`** nennt den einen Handgriff.
- **`why:`** steht bei Sicherheitswarnungen und nennt die Hilfeseite mit dem Grund. `ocbox help warnings` erklärt sie alle.

Eine Meldung, die nichts davon braucht, ist eine Zeile. Die Tabelle nennt die ersten Zeilen.

| Meldung von `ocbox` | Bedeutung | Was zu tun ist |
|---|---|---|
| `only a subfolder is mounted: no .git and no .sandbox/draft here` | Start in einem Unterordner eines Repos: kein `.git` in der Sandbox | Für Git in der Sandbox in der Git-Wurzel starten |
| `a draft of the agent is waiting` | Die KI hat ein Projekt-Image oder Hosts als Entwurf vorgeschlagen | `ocbox project apply` zeigt die Änderungen und fragt einmal |
| `warning: project Dockerfile has no build steps yet: using the base image` | `.sandbox/Dockerfile` ist noch die leere Vorlage | Nichts, es läuft das Image der Variante |
| `warning: new git repositories … (2)` | Während einer Session ist ein neues Git-Repo im Ordner entstanden. Git auf dem Host führt aus, was dessen `config` und Hooks sagen | Hat man es nicht selbst angelegt: `config` und `hooks` darin ansehen oder das Repo löschen, bevor man dort Git benutzt |
| `warning: rebase, cherry-pick or revert still in progress` | Die KI hat einen Rebase liegen lassen. `ocbox` zeigt die `exec`-Zeilen, die ein `--continue` auf dem Host ausführen würde | `git rebase --abort`, oder die Zeilen prüfen, bevor man fortsetzt |
| `warning: OpenCode config in the sandbox home changed … (2)` | Im Home des Projekts liegen unter `.config/opencode` neue oder geänderte Dateien (Agents, Commands, Plugins, Skills, `AGENTS.md`). OpenCode lädt sie in jeder weiteren Session dieses Projekts. Hat man sie nicht selbst dort abgelegt, war es die KI. Nur Linux und WSL, siehe [Home pro Projekt](konzept.md#home-pro-projekt) | Die genannten Dateien ansehen (der Ordner steht in der Meldung). Im Zweifel `ocbox homes rm <name>`: Das setzt das Home zurück, Verläufe und Caches des Projekts gehen dabei verloren |
| `error: new git repository or worktree while another session runs here` | In diesem Ordner läuft schon eine Session, und seit deren Start ist ein Git-Repo oder ein Worktree dazugekommen. Die KI könnte es angelegt haben und während des Starts noch ändern | Die andere Session beenden, `config` und `hooks` ansehen, neu starten |
| `error: git include missing: the file does not exist` | Eine Git-Konfiguration bindet eine Datei im Projektordner ein (`include.path`), die es nicht gibt. Die KI könnte sie anlegen, und Git auf dem Host würde ausführen, was darin steht | Die Datei anlegen (sie darf leer sein) oder die `include`-Zeile entfernen |
| `error: proxy did not load the allowlists` | Der Proxy hat die Listen der neuen Session nicht geladen, die Session startet deshalb nicht. Darunter steht, was er dazu gesagt hat | `ocbox restart`, danach noch einmal starten |
| `warning: entries of the project file not taken (2)` | Die Datei des Projekts fragt nach einem Eintrag, der mehr öffnet als einen Host, oder nach einem Ziel, zu dem der Proxy nie verbindet. `ocbox` übernimmt ihn nicht und nennt zu jedem Eintrag den Grund | Braucht das Projekt ihn wirklich: `ocbox allow <eintrag>` und die Rückfrage lesen. Sonst die Zeile aus der Datei löschen |
| `warning: extra docker arguments switch off parts of the sandbox` | Die zusätzlichen Docker-Argumente enthalten eine Option, die der Sandbox einen Teil wegnimmt: Rechte, einen Namensraum oder Dateien des Rechners, einen Weg am Proxy vorbei, einen Teil des Images. Die Zeile `risky:` nennt die Option, darunter steht `OCBOX_DOCKER_ARGS` im Ganzen | Selbst gesetzt und gewollt: nichts. Sonst `OCBOX_DOCKER_ARGS` in `settings` und in der Umgebung der Shell prüfen |
| `warning: settings from the environment win over the settings file` | Eine Einstellung, die den Rechner schützt oder bestimmt, welche Images laufen, kommt aus einer Umgebungsvariable und weicht von `settings` ab, z.B. `OCBOX_GIT_SCAN=0`. Auch `OCBOX_CONFIG_DIR` und `OCBOX_DATA_DIR` zählen dazu. Eine Variable kann aus einer Datei des Projekts stammen, etwa aus den Terminal-Einstellungen eines Editors | Selbst gesetzt: nichts. Sonst nachsehen, woher sie kommt (Shell-Profil, `.vscode/settings.json` des Projekts), und sie entfernen |
| `warning: the sandbox runs as root: ocbox was started as root` | `ocbox` lief mit `sudo` oder in einer WSL-Distribution, deren Standardbenutzer root ist. Die Sandbox hat dann die Benutzer-ID 0 | `ocbox` als eigener Benutzer starten |
| `session ended without its end checks: checking now what it left` | Eine frühere Session in diesem Ordner endete, ohne dass `ocbox` ihre Schlussprüfungen machen konnte (Terminal geschlossen, `ocbox` beendet, Rechner aus). Der Start holt sie nach: offener Rebase, Ordner ohne Groß-/Kleinschreibung, neu angelegte Editor-Ordner | Die Warnungen darunter lesen. Was der Proxy in jener Session abgewiesen hat, zeigt `ocbox blocked` |
| `running sessions are without network and model now (2)` | `ocbox down` hat Proxy, Fetcher und LLM-Gateway gestoppt, während Sessions liefen. OpenCode zeigt dort nur noch Verbindungsfehler | `ocbox up` verbindet sie wieder |
| `warning: this drive ignores letter case: git protection is not reliable` | Projekt auf einem Windows-Laufwerk: Der Schutz von Git und `.sandbox` ist lückenhaft | Projekt in die WSL legen oder einmal `ocbox casedir`, siehe [Windows](#windows-docker-desktop) |
| `warning: folders no longer case-sensitive (2)` | Ein Ordner hat während der Session sein Flag verloren | `config` und `hooks` der Repos darin und `.sandbox` ansehen, bevor man Git benutzt oder das Projekt-Image baut |
| `warning: project is on the Windows filesystem: slow, permission quirks` | Projekt unter `/mnt/c` in der WSL: langsam | Projekt ins WSL-Dateisystem legen |
| `warning: no key for the LLM server: OpenCode cannot use it` | Der Key fehlt in der `env`-Datei | Key eintragen, `ocbox doctor` prüft den Server |
| `error: unknown command "statsu"` | Das erste Wort ist kein Befehl von `ocbox`. Bei einem Tippfehler nennt die Zeile `do:` den gemeinten Befehl | Befehl korrigieren (`ocbox help` zeigt alle), oder `ocbox -- statsu`, wenn das Wort an OpenCode gehen soll |
| `error: command of OpenCode, not of ocbox: run` | Befehle von OpenCode gehen nur nach `--` durch | `ocbox -- run "…"` |
| `error: unexpected argument "--fix"` | Hinter einem Befehl steht ein Wort, das er nicht kennt. `ocbox` führt ihn dann nicht aus. Darunter steht, wie der Befehl aufgerufen wird | Aufruf korrigieren, `ocbox help <befehl>` zeigt die Einzelheiten |
| `old image or settings still running (2 containers)` | Die genannten Container (Proxy, Fetcher, dessen Egress oder LLM-Gateway) laufen so weiter, wie sie gestartet wurden, mit altem Image, alten Einstellungen und alten Netzen, weil ein Neustart laufende Sessions stören würde. Neue Regeln aus einem neuen Image gelten bis dahin nicht | Nach den Sessions `ocbox restart`, oder nichts tun: Der nächste Start ohne laufende Session erledigt es |

Sicherheitswarnungen vor dem Start warten auf Enter, wenn ein Ordner sie zum ersten Mal zeigt oder sie sich geändert haben. Dieselbe Warnung erscheint danach weiter, hält den Start aber nicht mehr an. Die Warnung zu neuen Git-Repos wartet immer.

Die KI bekommt von den Web-Tools `DENIED` (abgelehnt, nicht erneut versuchen), `NO_ANSWER` (niemand hat geantwortet, später noch einmal) oder `BLOCKED` (URL nicht zulässig oder zu viele wartende Anfragen). Nicht zulässig ist auch eine URL mit Zeichen außerhalb von ASCII: Die KI schreibt sie prozentkodiert (`%C3%B6` für ö), damit der Dialog genau das zeigt, was gesendet wird.

### Wenn etwas nicht geht

| Symptom | Ursache finden | Abhilfe |
|---|---|---|
| OpenCode meldet einen Fehler beim ersten Prompt, es kommt keine Antwort | `ocbox doctor`, Zeile `LLM server:` | Key abgelehnt: `OCBOX_LLM_API_KEY` in `env` prüfen. Server vom Gateway aus nicht erreichbar: Die Zeile `LLM server, cause:` nennt den Fehler, URL und Port in `build.conf` bzw. beim Team erfragen. Gateway nicht erreichbar oder Token abgelehnt: `ocbox restart`. Image ohne Gateway: `ocbox build` bzw. `ocbox pull` |
| Der LLM-Server oder ein interner Host antwortet auf dem Rechner, aus `ocbox` heraus nicht (`no route to host`) | `ocbox doctor`, Zeilen unter `LLM server, cause:`: der Fehler, das Docker-Netz über der Adresse und der Handgriff | Ein Docker-Netz liegt über den Adressen des eigenen Netzes. Ist es eins von `ocbox`, in `settings` mit `OCBOX_NETWORK_POOL` einen freien Bereich setzen, siehe [Adressbereich der Netze](konzept.md#adressbereich) |
| Eine Anfrage an das Modell endet mit 403 und `ocbox_llm_gateway` in der Antwort | Der Text der Antwort nennt die Stelle, `docker logs ocbox-llm` die Anfrage | Das Gateway reicht keine Anfragen weiter, die den LLM-Server selbst etwas tun lassen (eigene Tools des Servers, MCP-Server, Bilder per Adresse), siehe [Keine Werkzeuge des Servers](konzept.md#server-tools). Sind sie gewollt: `LLM_SERVER_TOOLS=1` in `build.conf`, dann `ocbox build`. Nennt die Antwort `LLM_STRICT=1`, steht ein Schlüssel oder Blocktyp nicht auf der Liste des Gateways, siehe [Nur Bekanntes](konzept.md#llm-strict) |
| `npm install`, `pip`, `mvn` hängen oder melden 403 | `ocbox blocked` | Paket-Registries sind nicht von Haus aus freigegeben. Die gezeigte Zeile `ocbox allow <host>` ausführen (oder `ocbox allow` ohne Host und auswählen), den Befehl in der Sandbox wiederholen |
| Ein Host steht auf der Allowlist und antwortet trotzdem mit 403, oder TLS bricht beim Verbindungsaufbau ab | `ocbox log`: `TCP_DENIED/403` bzw. `terminate` mit demselben Namen | Der Name zeigt auf eine Adresse, zu der der Proxy nie verbindet (Loopback, Link-Local, ein Netz von Docker oder der Rechner selbst als `host.docker.internal`, siehe [Wohin der Proxy nie verbindet](konzept.md#ziele-des-proxys)). Läuft der Dienst auf dem eigenen Rechner: `ocbox forward <port>` |
| Die KI sagt, eine Seite sei `DENIED` oder es komme keine Antwort | Dialog übersehen oder weggeklickt? `ocbox fetchlog` zeigt jede Entscheidung | Die KI bitten, es erneut zu versuchen. Ohne Dialog: `ocbox approvals` |
| `ocbox doctor` markiert `fetch approval dialog:` mit `(!)` | Die Zeile nennt, was fehlt | Ohne `xdotool` und den X11-Modus hält nichts die Tastatur vom Dialog fern: Enter und Esc lehnen ab, Tab und Enter erlauben. Die Zeile nennt, was fehlt: `xdotool`, ein X11-Server oder `OCBOX_DIALOG_POSITION=1`. Wer die Tastatur bewusst will, setzt `OCBOX_DIALOG_KEYBOARD=1`, dann ist es kein Problem mehr |
| Es erscheint kein Dialog | `ocbox approvals test`, `ocbox doctor` Zeile `fetch approval dialog:` | Linux: `zenity` installieren, unter WSL `wsl --update` für WSLg. Sonst `ocbox approvals` in einem zweiten Terminal |
| Die KI hat kein `research_search` | `ocbox doctor`, Zeile `research_search:` | `OCBOX_SEARCH_PROVIDER` und `OCBOX_SEARCH_API_KEY` in `env` eintragen (oder `ocbox setup`). Der nächste Start von `ocbox` startet den Fetcher damit neu, bei laufenden Sessions `ocbox restart` |
| „Model unavailable“ | Modell-Schlüssel stimmt nicht mit dem Image überein | `/models` in OpenCode zeigt die Modelle des Images |
| `error: docker daemon not reachable` (Windows: `Docker Desktop not reachable`) | Docker läuft nicht | Docker bzw. Docker Desktop starten, unter WSL die WSL-Integration einschalten. Die Zeile `do:` nennt den Handgriff |
| `error: image missing` | Lokal gebaute Images fehlen | `ocbox build <variante>` im Repo-Checkout, mit Registry `ocbox pull` |
| Git funktioniert in der Sandbox nicht | Start in einem Unterordner? | In der Git-Wurzel starten |
| Kaputte Caches, merkwürdiges Verhalten nur in einem Projekt | – | `ocbox homes rm <ordner>` setzt das Sandbox-Home des Projekts zurück (Verläufe und Caches gehen verloren) |

Die KI kennt diese Wege auch selbst, siehe [Fragen an die KI](#fragen-an-die-ki).

## Befehle

| Befehl | Zweck |
|---|---|
| `ocbox` | OpenCode im aktuellen Verzeichnis |
| `ocbox -- <argumente>` | Dasselbe, alles hinter `--` geht an OpenCode: `ocbox -- -c`, `ocbox -- run "…"`, `ocbox -- run -m <modell> "…"`, `ocbox -- --help` (die Hilfe von OpenCode). Siehe [Was an OpenCode geht](#was-an-opencode-geht) |
| `ocbox --variant <variante>` | Eine andere Image-Variante für diesen einen Start, vor allen anderen Argumenten: `ocbox --variant node -- -c` |
| `ocbox help <befehl>` / `ocbox <befehl> --help` | Ein Befehl im Einzelnen, mit Beispielen. `ocbox help` ist die Übersicht, `ocbox help warnings` erklärt die Warnungen. Alle Seiten passen in ein Terminal mit 80 Spalten |
| `ocbox shell` | Bash in derselben Sandbox (Debugging, Builds ausprobieren) |
| `ocbox open <ordner> [-- <argumente>]` | OpenCode in einem anderen Ordner starten (nutzt das Kontextmenü unter Windows). Was hinter `--` steht, geht an OpenCode |
| `ocbox allow` | Ohne Host: zeigt die Hosts, die der Proxy in den letzten 2 Stunden für das Projekt abgewiesen hat, als nummerierte Liste und fragt, welche freigegeben werden sollen. Enter gibt keinen frei |
| `ocbox allow <host>[:port]` | Host für das aktuelle Projekt freigeben (`.example.com` = inkl. Subdomains, IP/CIDR geht auch). Ohne Port gelten nur 80 und 443, mit Port (`host:4000`) nur dieser Port. Eine URL geht auch, ihr Port wird übernommen. Mit `-g` für alle Projekte, siehe [Allowlist pro Projekt](#allowlist-pro-projekt). Unter dem Eintrag steht, wie oft der Proxy ihn in den letzten 2 Stunden abgewiesen hat (`blocked in the last 2h (14)`). Öffnet ein Eintrag mehr als einen Host (`.com`, ein Netz größer als /16, ein Name ohne Punkt), fragt `ocbox` vorher nach. `localhost`, `host.docker.internal`, Loopback- und Link-Local-Adressen nimmt es nicht an: Dorthin verbindet der Proxy nie, für einen Port des Rechners gibt es `ocbox forward` |
| `ocbox disallow [-g] <host>` | Freigabe wieder entfernen (Projekt bzw. global) |
| `ocbox blocked [-a] [2h]` | Welche Hosts (mit Port und letztem Zeitpunkt) hat der Proxy für das aktuelle Projekt abgewiesen? Erste Anlaufstelle, wenn z.B. ein Build hängt. Darunter stehen die passenden `ocbox allow`-Zeilen zum Kopieren. `-a` zeigt alle Projekte, nach Projekt gruppiert |
| `ocbox allowlist` | globale Allowlist und die des aktuellen Projekts anzeigen. Hinter jedem eigenen Eintrag steht der Tag, an dem er dazukam (`# added 2026-12-10`) |
| `ocbox forward <port>...` | Ports von `localhost` dieses Rechners in die Sandbox des aktuellen Projekts holen, siehe [Ports des Rechners in der Sandbox](#ports-des-rechners-in-der-sandbox). Ohne Port: Liste anzeigen |
| `ocbox unforward <port>...` | solche Ports wieder entfernen |
| `ocbox log [10m]` / `ocbox fetchlog [1h]` | Das Log des Proxys bzw. der Web-Tools live mitlesen, ab dem genannten Zeitraum |
| `ocbox approvals` | Anfragen der Web-Tools in diesem Terminal freigeben (statt im Dialog, siehe [Freigabe auf dem Host](konzept.md#freigabe-auf-dem-host)) |
| `ocbox approvals test` | Zeigt einen Beispiel-Freigabedialog und gibt Antwort und Dialogart aus. Es wird nichts abgerufen |
| `ocbox project` | Variante, Allowlist und Image des aktuellen Projekts anzeigen (eigenes Image gebaut? freigegeben? wartet ein Entwurf?) |
| `ocbox project init [variante]` | `.sandbox/` mit vorbereitetem `Dockerfile`, `config` und `allowlist.txt` (die Paket-Registries stehen auskommentiert darin) anlegen, siehe [Eigenes Image pro Projekt](#eigenes-image-pro-projekt) |
| `ocbox project apply` | Den Entwurf der KI aus `.sandbox/draft/` übernehmen: zeigt die Änderungen, fragt einmal, gibt Hosts frei und baut das Image, siehe [Mit der KI erstellen](#mit-der-ki-erstellen) |
| `ocbox build --project` | Image des Projekts neu bauen, ohne Docker-Cache (z.B. für frische Paketversionen) |
| `ocbox pull [variante]` | Proxy, Fetcher, LLM-Gateway und alle lokal vorhandenen Image-Varianten (oder eine bestimmte) aus der Registry holen, siehe [Images aktualisieren](#images-aktualisieren) |
| `ocbox homes` / `ocbox homes rm <name\|ordner>` | Die Sandbox-Homes der Projekte mit ihrer Größe auflisten (mit Hinweis, wenn das Projekt nicht mehr existiert) bzw. eins löschen. `ocbox homes rm --gone` löscht alle, deren Projekt nicht mehr existiert |
| `ocbox casedir <ordner>` | Windows-Laufwerke: einen leeren case-sensitiven Ordner für ein Projekt anlegen, siehe [Projekte unter `C:\`](#projekte-unter-c) |
| `ocbox doctor` | Prüft Isolation (direkter Zugriff, DNS, Host über das Session-Netz, Name im TLS-Handshake), Proxy, Fetcher, LLM-Gateway, LLM-Server und Key, Images und Dialog. Die Prüfungen laufen mit den zusätzlichen Docker-Argumenten aus `OCBOX_DOCKER_ARGS`. Es nennt sie, die Einstellungen aus der Umgebung und welche Anfragen das LLM-Gateway weiterreicht. Die letzte Zeile fasst zusammen: `all good` oder die Zahl der Zeilen mit `(!)`. Mit einem Fehler endet es nur, wenn die Sandbox etwas erreicht, das sie nicht erreichen darf |
| `ocbox version` | Version von `ocbox`, dazu OpenCode-Version und Alter des Images der Standard-Variante. Es startet keine Sandbox |
| `ocbox status` | Laufen Proxy, Fetcher (mit seinem Container `ocbox-fetch-egress` für den Weg nach außen) und LLM-Gateway? Darunter jede laufende Session mit Projektordner, Image, der Zahl ihrer Anfragen an das Modell (bei Limits mit Obergrenze und Frist) und der Zahl der Web-Anfragen, die auf eine Antwort warten |
| `ocbox up` / `ocbox down` / `ocbox restart` | Proxy, Fetcher und LLM-Gateway starten, stoppen, neu starten. Nach `ocbox down` laufen offene Sessions weiter, haben aber kein Netz, kein Modell und keine Web-Tools, bis `ocbox up` (oder der nächste Start von `ocbox`) sie wieder startet. Von Hand braucht man das selten, siehe [Wann Einstellungen wirken](#wann-einstellungen-wirken) |
| `ocbox setup [--no-pull]` | `ocbox` für den Benutzer installieren, Config anlegen, nach den API-Keys fragen, Images ziehen, prüfen, siehe [Was `ocbox setup` macht](#was-ocbox-setup-macht) |
| `ocbox uninstall [--all]` | Installation rückgängig machen: Linux löscht `~/.local/bin/ocbox` und die Vervollständigung, Windows entfernt PATH-Eintrag und Kontextmenü. Proxy, Fetcher und LLM-Gateway enden, wenn keine Session läuft. `--all` entfernt nach einer Rückfrage auch Netze, Images, die Sandbox-Homes aller Projekte, Config und Daten |
| `ocbox completion bash\|zsh\|fish\|powershell` | Skript für die Tab-Vervollständigung ausgeben, siehe [Tab-Vervollständigung](#tab-vervollständigung) |

**Ausgabe umleiten:** Wonach man einen Befehl gefragt hat, geht auf die Standardausgabe, z.B. die Zeilen und das Urteil von `ocbox doctor` oder die Liste von `ocbox blocked`. Hinweise, Warnungen, Rückfragen und Fehler gehen auf die Fehlerausgabe. `ocbox doctor > doctor.txt` schreibt also alles in die Datei, was die Prüfung ergeben hat.

### Was an OpenCode geht

Die Regel ist fest und hängt nicht davon ab, welche Wörter und Optionen `ocbox` gerade kennt:

- **Alles vor `--` gehört `ocbox`.** Kennt `ocbox` ein Wort oder eine Option nicht, ist das ein Fehler, und es startet keine Session. Das gilt für Tippfehler (`ocbox statsu`), für Befehle und Optionen von OpenCode (`ocbox run`, `ocbox -c`) und für Pfade. Die Fehlermeldung nennt den Aufruf mit `--`. Auch ein Wort zu viel hinter einem Befehl ist ein Fehler (`ocbox doctor --fix`, `ocbox up extra`): Der Befehl läuft dann nicht, die Meldung zeigt seinen Aufruf.
- **Alles nach `--` geht an OpenCode:** `ocbox -- -c`, `ocbox -- run "…"`, `ocbox -- run -m selfhosted/<schlüssel> "…"`, `ocbox -- models`, `ocbox -- --help`.

Ein anderer Ordner als der aktuelle geht nur mit `ocbox open <ordner>`.

### Wann Einstellungen wirken

- `settings` und `opencode.jsonc` liest `ocbox` bei jedem Start einer Session.
- Die Keys in `env` (LLM-Server, Websuche), `OCBOX_FETCH_SEARCH_RESULTS` und neue Images betreffen Proxy, Fetcher und LLM-Gateway, die über Sessions hinweg laufen. `ocbox` merkt beim Start, dass sie mit einem älteren Stand laufen, und startet sie selbst neu, wenn gerade keine Session läuft.
- `ocbox forward` und `ocbox unforward` gelten ab der nächsten Session des Projekts.
- Läuft eine Session, bleiben sie, weil ein Neustart deren Downloads und wartende Web-Anfragen abbricht. `ocbox` sagt das in einer Zeile. Dann nach den Sessions `ocbox restart`, oder einfach warten: Der nächste Start ohne laufende Session erledigt es.

### Projekt und gestarteter Ordner

`ocbox` hängt nur den Ordner ein, in dem es gestartet wird. Sandbox-Home, Allowlist und Projekt-Image gehören dagegen zum Projekt, also zur Git-Wurzel. Startet man in einem Unterordner eines Repos (`repo/src`), sieht die Sandbox nur diesen Unterordner: Es gibt dort kein `.git`, Git funktioniert in der Sandbox nicht, und die KI kann keine Entwürfe nach `.sandbox/draft/` schreiben. `ocbox` sagt das beim Start. Für die Arbeit mit Git startet man in der Git-Wurzel.

`ocbox allow <host>` in einem Ordner ohne Git gilt nur für Sessions, die genau dort starten. `ocbox` weist darauf hin. Für alle Projekte nimmt man `ocbox allow -g`.

### Images aktualisieren

Die Images gelten für den ganzen Rechner, nicht pro Projekt: Ein Pull reicht für alle Projekte mit derselben Image-Variante.

Ein Release von `ocbox` (Version `vX.Y.Z`) startet nur die Images mit seiner Version im Tag (`opencode-sandbox:v1.4.0-full`, `opencode-sandbox-proxy:v1.4.0`, …). Programm und Images passen so immer zusammen. Neuere Images bringt das nächste Release, das man mit `ocbox update` holt. Unter derselben Version ändern sich die Images nur, wenn die CI sie neu baut.

- **Automatische Prüfung:** Beim Start einer Session fragt `ocbox` höchstens einmal am Tag die Registry, ob es für Proxy, Fetcher oder die gestartete Image-Variante etwas Neueres gibt. Verglichen werden nur Prüfsummen, geladen wird nichts. Gibt es etwas, fragt `ocbox` einmal `Pull now? [y/N]`. Bei derselben Prüfung sieht `ocbox` nach, ob es ein neueres Release gibt, und nennt es dann. Ein „n“ gilt bis zur nächsten Prüfung am folgenden Tag. Ohne Terminal, ohne Registry (lokal gebaute Images) oder ohne Antwort der Registry fragt `ocbox` nicht. `OCBOX_UPDATE_CHECK=0` schaltet die Prüfung ab. Sie braucht das Docker-Plugin `buildx` (bei Docker Desktop und den Docker-Paketen dabei).
- **Von Hand:** `ocbox pull` holt Proxy, Fetcher, LLM-Gateway und alle Image-Varianten, die lokal schon vorhanden sind. `ocbox pull java` holt eine bestimmte. Eine Variante, die noch fehlt, zieht `ocbox` beim ersten Start eines Projekts, das sie braucht.
- **Proxy, Fetcher und LLM-Gateway** startet `ocbox` nach einem Pull selbst mit den neuen Images neu, wenn gerade keine Session läuft. Sonst sagt es, dass `ocbox restart` noch aussteht.
- **Projekt-Images** baut `ocbox` beim nächsten Start neu, weil sich ihr Basis-Image geändert hat.
- `ocbox doctor` zeigt in der Zeile `images:`, ob die Registry etwas Neueres hat.

### Tab-Vervollständigung

`ocbox` vervollständigt seine eigenen Befehle, Unterbefehle (`ocbox project init`, `ocbox homes rm`), Varianten und Optionen, auch `--variant` und die Variante dahinter (`ocbox --variant node shell`). Hinter `--` bietet die Shell Dateinamen an.

- **fish:** `ocbox setup` legt `~/.config/fish/completions/ocbox.fish` an, die `ocbox completion fish` aufruft. Ohne `ocbox setup`: `ocbox completion fish | source` in `~/.config/fish/config.fish`.
- **bash:** `ocbox setup` schreibt `~/.local/share/bash-completion/completions/ocbox`, das Paket `bash-completion` lädt sie beim ersten Tab. Ohne das Paket: `eval "$(ocbox completion bash)"` in `~/.bashrc`.
- **zsh:** `source <(ocbox completion zsh)` in `~/.zshrc`, nach `compinit`.
- **PowerShell** (Windows PowerShell 5.1 und PowerShell 7): die Zeile `ocbox completion powershell | Out-String | Invoke-Expression` ins Profil schreiben (`notepad $PROFILE`, die Datei bei Bedarf anlegen) und ein neues Terminal öffnen. `ocbox setup` ändert das Profil nicht, es nennt die Zeile am Ende seiner Ausgabe. Sind Skripte auf dem Rechner per Richtlinie gesperrt, lädt PowerShell das Profil nicht. Die Zeile lässt sich dann in einer laufenden PowerShell von Hand eingeben und gilt für dieses eine Fenster. Tab blättert durch die Vorschläge, `Strg+Leertaste` zeigt sie mit Beschreibung. Windows PowerShell 5.1 vervollständigt ein angefangenes `-` nicht, dort Tab vor dem Tippen der Option drücken.

Eine eigene Datei an diesen Stellen, die nicht von `ocbox` stammt, lässt `ocbox setup` stehen und sagt das.

### Varianten

`base`, `node`, `java` (JDK 21, Maven, Gradle per Wrapper), `dotnet` (.NET 10), `full` (Node, Java und .NET) und `browser` (Node mit Chromium und Playwright MCP, siehe [Browser-Variante](#browser-variante)). Jede Variante enthält außerdem Python, `psql` und `sqlcmd`.

**Python** ist in allen Varianten dabei: Python 3.13 aus Debian, `python`/`python3`, `pip`, `venv`, [`uv`](https://docs.astral.sh/uv/), dazu `build-essential` und `python3-dev` für native Pakete. PyPI ist wie alle Paket-Registries von Haus aus nicht freigegeben, siehe [Allowlist pro Projekt](#allowlist-pro-projekt).
- Projekte nutzen am besten ein venv oder `uv` (`uv venv`, `uv pip install`, `uv run`).
- Ein einfaches `pip install x` scheitert nicht an PEP 668, sondern installiert nach `~/.local` im persistenten Home des Projekts (`PIP_BREAK_SYSTEM_PACKAGES=1`). Das System-Python bleibt unverändert, das Root-Dateisystem ist ohnehin read-only.
- `uv` lädt keine eigenen Python-Interpreter herunter (`UV_PYTHON_DOWNLOADS=never`), dafür müsste GitHub auf die Allowlist. Andere Python-Versionen kommen deshalb nur über ein [eigenes Image](#eigenes-image-pro-projekt).

So wählt `ocbox` die Variante:

- **Standard**: `OCBOX_DEFAULT_VARIANT` in `settings`
- **Pro Projekt**: Datei `.sandbox/config` mit der Zeile `variant=java` (`ocbox project init java` legt sie an)
- **Einmalig**: `ocbox --variant node` oder die Umgebungsvariable `OCBOX_VARIANT=node`.
  Beides gilt vor der Variante des Projekts.
  In `settings` gilt `OCBOX_VARIANT` deshalb nicht: `ocbox` übergeht die Zeile mit einem Hinweis auf `OCBOX_DEFAULT_VARIANT`.

Ports zum Host durchreichen (`-p`) geht nicht: Das Netz der Session ist intern, Docker veröffentlicht dort keine Ports. Einen Dev-Server startet man deshalb auf dem Host, siehe [Bekannte Grenzen](konzept.md#bekannte-grenzen-und-offene-punkte).

### Browser-Variante

Mit `browser` testet die KI Web-Apps selbst in einem headless Chromium, auch Dev-Server, die sie in der Sandbox auf localhost startet. Sie bekommt dafür die Tools des [Playwright MCP](https://playwright.dev/mcp/introduction) (`browser_navigate`, `browser_snapshot`, `browser_click`, `browser_type`, Screenshots, Konsole, Netzwerk). Der Skill `sandbox-browser` erklärt ihr den Ablauf.

- **Snapshots statt Bilder:** Die KI liest die Seite als Accessibility-Baum (Text). Das geht mit jedem Modell, Screenshots helfen nur Modellen mit Bildverständnis.
- **Netz:** Chromium läuft in der Sandbox und hat dasselbe Netz wie `curl`: localhost direkt, alles andere nur über die Allowlist. Bindet die App externe Skripte, Fonts oder APIs ein, zeigt `ocbox blocked` die fehlenden Hosts.
- **Videos:** Die KI kann Abläufe als WebM aufnehmen, mit Kapitelkarten und eingeblendeten Klicks, z.B. für Schulungen. Bitte sie einfach darum („nimm den Bestellablauf als Video auf“). Screenshots und Videos landen in `.playwright-mcp/` im Projekt, das gehört in die `.gitignore`.
- **Eigene Playwright-Tests** des Projekts laufen mit dem Chromium des Images, wenn ihre Playwright-Version zu der des Images passt. Für eine andere Version legt `ocbox project init browser` ein Projekt-Dockerfile mit einem auskommentierten Block an: `PLAYWRIGHT_VERSION` setzen (die Version von `@playwright/test` aus dem Lockfile) und die Zeilen einkommentieren. Dann kommt der Chromium dieser Version aus dem offiziellen Playwright-Image dazu, der des Images bleibt für die Browser-Tools erhalten. Die KI kann das auch als Entwurf schreiben.
- Nur Chromium, kein Firefox oder WebKit. Das Image ist rund 500 MB größer als `node`.

### Allowlist pro Projekt

`ocbox allow <host>` im Projektordner (oder einem Unterordner) gibt den Host nur für Sessions dieses Projekts frei. Projekt ist die Git-Wurzel, sonst der Ordner. `ocbox allow -g <host>` gilt für alle Projekte, z.B. für einen Repository-Manager. `ocbox allowlist` zeigt beide Listen, `ocbox project` die des Projekts.

Ein Eintrag wirkt sofort: Den abgewiesenen Befehl in der Sandbox einfach wiederholen, ein Neustart ist nicht nötig. `ocbox blocked` zeigt, was gefehlt hat, samt den passenden `ocbox allow`-Zeilen. Die Namen dort stammen aus der Sandbox. Freigeben sollte man nur Hosts, die man kennt und die das Projekt braucht.

Oft bittet der Agent um eine Freigabe ("bitte `ocbox allow cdn.example.com` ausführen"). `ocbox allow <host>` sagt deshalb unter jedem Eintrag, was der Proxy dazu gesehen hat:

```
ocbox: allowed for project shop: cdn.example.com
  blocked in the last 2h (14)
```

Steht dort `not blocked in the last 2h: no session asked for it`, hat in dieser Zeit keine Session des Projekts nach dem Namen gefragt (mit `-g`: keine Session überhaupt). Das ist normal, wenn man einen Host im Voraus freigibt. Kam der Name vom Agenten, lohnt ein zweiter Blick: ein Tippfehler, oder ein Name, den er nur vermutet. Läuft der Proxy nicht, fehlt die Zeile.

Eine Freigabe läuft nicht ab. `ocbox allowlist` zeigt hinter jedem eigenen Eintrag den Tag, an dem er dazukam (`# added 2026-12-10`), `ocbox disallow <host>` nimmt ihn wieder heraus.

**Paket-Registries** (npm, PyPI, Maven Central, Gradle, NuGet) sind von Haus aus nicht freigegeben.
Was eine Session ins System installiert, ist mit ihrem Container weg.
Werkzeuge und Pakete, die ein Projekt immer braucht, gehören deshalb ins [Image des Projekts](#eigenes-image-pro-projekt):
Das baut der Rechner, und dort sind die Registries erreichbar.
Braucht ein Projekt eine Registry trotzdem während der Session, etwa für wechselnde Werkzeuge, stehen sie nach `ocbox project init <variante>` auskommentiert in `.sandbox/allowlist.txt`: das `# ` vor den Zeilen entfernen.
Ohne `.sandbox/` gibt man sie einzeln frei, z.B. `ocbox allow registry.npmjs.org`.
Gibt es im Team einen Repository-Manager (Nexus, Artifactory, …), ist er der bessere Weg:
Er steht einmal in `proxy/allowlist.d/` des Team-Builds, kein Projekt fragt mehr nach öffentlichen Registries, und er bietet nur Lesen an, siehe [Grenzen](konzept.md#bekannte-grenzen-und-offene-punkte).

Braucht ein Projekt immer bestimmte Hosts, kann es sie in `.sandbox/allowlist.txt` vorschlagen (eine Zeile pro Host, Format wie bei `ocbox allow`). Das ist nur eine Anfrage: Beim nächsten Start zeigt `ocbox` die Hosts, die noch fehlen, und fragt `Allow these hosts for this project? [y/N]`. Erst dann landen sie in der Liste auf dem eigenen Rechner. Gefragt wird einmal pro Fassung der Datei. Einträge, die mehr öffnen als einen Host (`.com`, ein Netz größer als /16, ein Name ohne Punkt, `localhost`, `host.docker.internal`), übernimmt `ocbox` aus der Datei nie und nennt sie beim Start. Die ersten drei trägt, wer sie braucht, mit `ocbox allow` selbst ein. Für einen Port des Rechners gibt es `ocbox forward`. Steht beim selben Start auch die Freigabe eines Projekt-Images an, kommen beide in einer Frage: `Build this image and allow these hosts for this project? [y/N/i]`, mit `i` baut `ocbox` nur das Image. Warum das so ist, steht unter [Allowlist pro Projekt](konzept.md#allowlist-pro-projekt).

### Ports des Rechners in der Sandbox

Läuft auf dem Rechner etwas auf `localhost`, das die Sandbox erreichen soll (die Dev-Version der App, ein Tunnel, ein MCP-Server), holt `ocbox forward <port>` den Port in die Sandbox des Projekts:

```bash
ocbox forward 3000        # localhost:3000 des Rechners ist localhost:3000 in der Sandbox
ocbox forward             # Liste der Ports des Projekts
ocbox unforward 3000
```

- Der Port hat in der Sandbox dieselbe Nummer und liegt dort ebenfalls auf `localhost`. Eine App verhält sich deshalb im Browser der Sandbox (Variante `browser`) wie im eigenen Browser: feste Adressen wie `http://localhost:8080/api`, Login-Rückleitungen und Cookies passen.
- Es gilt pro Projekt und ab der nächsten Session. Beim Start stehen die Ports in der Statuszeile (`host ports: 3000`). Ist die Liste für den Ordner neu oder hat sie sich geändert, wartet der Start einmal auf Enter.
- Es reicht, wenn der Dienst auf dem Rechner nur an `127.0.0.1` lauscht, zum Beispiel ein Container mit `-p 127.0.0.1:3000:3000` oder ein SSH-Tunnel. Läuft er gerade nicht, nimmt die Sandbox die Verbindung noch an und schließt sie sofort wieder (bei `curl` „Empty reply from server“).
- Es ist der einzige Weg zu `localhost` des Rechners. Über die Allowlist geht es nicht: `localhost` und `host.docker.internal` nimmt `ocbox allow` nicht an, und der Proxy verbindet sich nicht dorthin.
- Nur TCP, und nur die genannten Ports. Der Port muss in der Sandbox frei sein. Ist er dort belegt, fehlt nur dieser Port, die anderen werden weitergeleitet. Was nicht geklappt hat, sagt `ocbox` am Ende der Session.
- Am Ende der Session nennt `ocbox` pro Port, wie viel darüber lief: `host ports used: 3000 (41 connections, 2.3 MB sent, 812 B received)`. „sent“ ist, was die Sandbox an den Dienst geschickt hat.
- **Was man damit öffnet:** Die KI kann alles nutzen, was der Dienst hinter dem Port anbietet, und alles, was dieser Dienst erreicht. Eine App mit Internetzugang, die Code aus dem Projektordner ausführt, ist für die KI ein Weg ins Internet an Allowlist und Freigabe-Dialog vorbei. Ein Datenbank-Port gibt die Daten frei, der Port der Docker-API den ganzen Rechner. Mehr dazu im [Konzept](konzept.md#ports-des-rechners).

### Eigenes Image pro Projekt

Reicht keine Variante, bringt das Projekt ein eigenes Dockerfile mit, das auf der Variante aufsetzt:

```bash
ocbox project init java      # legt .sandbox/Dockerfile, .sandbox/config (variant=java) und .sandbox/allowlist.txt (ohne Einträge, die Registries auskommentiert) an
```

```dockerfile
# check=skip=InvalidDefaultArgInFrom
ARG OCBOX_BASE
FROM ${OCBOX_BASE}
RUN apt-get update && apt-get install -y --no-install-recommends graphviz \
    && rm -rf /var/lib/apt/lists/*
```

- `ocbox` setzt `OCBOX_BASE` auf das Image der Variante und baut beim Start. Das Image heißt `opencode-sandbox-project:<projekt>-<hash>`. Der Hash geht über alle Dateien in `.sandbox/` (ohne `config` und `allowlist.txt`) und die ID des Basis-Images. Neu gebaut wird also nur, wenn sich das Dockerfile, eine Datei daneben oder das Basis-Image ändert (z.B. nach `ocbox pull`). Ältere Images des Projekts räumt `ocbox` danach weg.
- Build-Context ist `.sandbox/` (ohne `config` und `allowlist.txt`). Dateien für `COPY` legt man also dorthin. Symlinks sind nicht erlaubt.
- Der Build läuft als root. Die Session läuft danach wie immer als eigener Benutzer.
- Ein Dockerfile ohne Build-Schritte (nur `ARG`, `FROM` und Kommentare, wie die Vorlage) ignoriert `ocbox` mit einer Warnung und nimmt das Image der Variante.
- **Freigabe:** Vor dem ersten Build und nach jeder Änderung zeigt `ocbox` im Terminal, was sich seit der letzten Freigabe geändert hat, und fragt `Build this image? [y/N]`. Ohne Terminal (z.B. in einem Skript) startet nichts, dann einmal `ocbox build --project` im Terminal aufrufen. Warum, steht unter [Projekt-Images](konzept.md#projekt-images).
- `/etc/opencode` (Managed Config), `opencode`, Entrypoint und Startbefehl setzt `ocbox` nach dem Build wieder auf den Stand des Basis-Images. Änderungen daran im Dockerfile wirken nicht.
- Downloads während des Builds laufen **nicht** über die Allowlist, sondern direkt über die Docker-Engine.

#### Mit der KI erstellen

In der Session ist `.sandbox/` read-only. Die KI kann es lesen, aber nicht ändern. Dafür gibt es den Entwurfsordner `.sandbox/draft/`, der in der Session schreibbar ist:

1. Die KI legt dort die Dateien ab, die neu sind oder sich ändern sollen (`Dockerfile`, `allowlist.txt`, `config`, Dateien für `COPY`), mit denselben Pfaden wie in `.sandbox/`. Wie das geht, weiß sie aus dem Skill `sandbox-image` im Image.
2. Im Projektordner `ocbox project apply` ausführen. `ocbox` zeigt alle Änderungen auf einmal und fragt `Apply these changes (and allow …, build the image)? [y/N]`. Bei mehreren Dateien steht oben die Liste der Dateien, darunter folgt jede Datei in ihrem eigenen Abschnitt. Im Terminal ist der Diff farbig: Dateinamen als Balken, neue Zeilen grün, entfernte rot, Dockerfile-Anweisungen und Kommentare hervorgehoben (`NO_COLOR=1` schaltet die Farben ab). Das `Dockerfile` steht immer vollständig da. Von anderen Dateien zeigt der Diff höchstens 200 Zeilen und von Binärdateien nichts, solche Dateien listet `ocbox` am Ende unter `!!! Not shown in full`. Die sollte man vor dem „y“ selbst ansehen.
3. Vor der Frage prüft `ocbox`, ob das Basis-Image der Variante da ist, die nach dem Übernehmen gilt (der Entwurf kann sie in `config` ändern). Fehlt es, übernimmt `ocbox` nichts, der Entwurf bleibt stehen und die Meldung nennt `ocbox build <variante>` (mit Registry holt `ocbox` das Image vorher). Nach einem „y“ kopiert `ocbox` die Dateien nach `.sandbox/`, gibt die Hosts, die die Frage genannt hat, für das Projekt frei, merkt sich das Image als freigegeben und baut es sofort. Der nächste Start fragt deshalb nicht noch einmal. Der Entwurf ist danach leer.
4. Die Ausgabe des Builds steht in `.sandbox/draft/build.log`, die letzte Zeile beginnt mit `RESULT:`. Die KI kann sie lesen und bei einem Fehler einen neuen Entwurf schreiben.
5. `ocbox` neu starten (z.B. `ocbox -- -c`), erst dann läuft die Session mit dem neuen Image.

Beim Start in der Projektwurzel legt `ocbox` `.sandbox/draft/` mit einer `.gitignore` (`*`) an, falls es fehlt. Git sieht davon nichts. Wartet ein Entwurf, weist `ocbox` beim Start darauf hin. Löschen kann ein Entwurf nichts, eine Datei in `.sandbox/` entfernt man selbst. Symlinks im Entwurf lehnt `ocbox` ab, und alles, was `ocbox` im Entwurf liest, schreibt oder löscht (auch `build.log`), bleibt in diesem Ordner, selbst wenn die KI während der Rückfrage einen Ordner darin gegen einen Symlink tauscht.

### Fragen an die KI

Das Image bringt drei Skills mit, die OpenCode bei Bedarf lädt: `sandbox` (wie die Sandbox funktioniert, Netz, Web-Tools, Grenzen und alle `ocbox`-Kommandos), `sandbox-image` (Projekt-Image, Variante und Hosts als Entwurf) und `sandbox-browser` (Web-Apps im Browser testen, in der Variante `browser`). Man kann die KI also direkt fragen, z.B. „Warum scheitert `npm install`?“ oder „Wie gebe ich einen Host frei?“, und bekommt die passenden `ocbox`-Kommandos. Ausführen muss man sie selbst auf dem Host, die KI kann `ocbox` nicht aufrufen. Mit `@sandbox` im Prompt lädt man einen Skill auch von Hand.

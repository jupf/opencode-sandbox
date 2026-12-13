# Getting Started

[← zurück zum README](../README.md)

Installieren, einrichten und `oc` im Projekt starten. Wie die Sandbox funktioniert und warum, steht im [Konzept](konzept.md).

Die Doku ist deutsch, die Meldungen von `oc` und der Freigabe-Dialog sind englisch.

## Begriffe

| Begriff | Bedeutung |
|---|---|
| Projekt | Die Git-Wurzel des Ordners, in dem `oc` gestartet wird, ohne Git der Ordner selbst. Am Projekt hängen Sandbox-Home, Allowlist und Projekt-Image. Eingehängt wird trotzdem nur der Ordner, in dem man startet, siehe [Projekt und gestarteter Ordner](#projekt-und-gestarteter-ordner) |
| Sandbox-Session | Ein Lauf von `oc` bzw. `oc shell`: ein Container mit eigenem Netz. Nicht zu verwechseln mit der Sitzung in OpenCode, die `oc -c` fortsetzt |
| Image-Variante | Welches Sandbox-Image läuft: `base`, `node`, `java`, `dotnet`, `full`, `browser` |
| Projekt-Image | Ein eigenes Image des Projekts aus `.sandbox/Dockerfile`, das auf einer Image-Variante aufsetzt |
| Sandbox-Home | `/home/dev` im Container, pro Projekt getrennt: OpenCode-Verläufe und Paket-Caches |
| Allowlist-Eintrag | Ein Host, den Programme in der Sandbox über den Proxy erreichen dürfen: `oc allow` |
| Host-Anfrage des Projekts | Hosts, die ein Repo in `.sandbox/allowlist.txt` vorschlägt. Sie gelten erst nach einem „y“ im Terminal |
| Web-Tools | `research_fetch` und `research_search`, der einzige Weg der KI ins freie Web |
| Web-Freigabe | Die Antwort im Dialog (oder in `oc approvals`) auf eine Anfrage der Web-Tools |
| Image-Freigabe | Das „y“ im Terminal, bevor `oc` ein neues oder geändertes Projekt-Image baut |

## Installation

Eine Person (oder die CI) baut Images und Binary mit den Team-Einstellungen (LLM-URL, Firmen-CA, Allowlist) und veröffentlicht sie, siehe [Veröffentlichen per CI](entwicklung.md#veröffentlichen-per-ci). Alle anderen installieren mit einem Befehl.

Voraussetzungen:

| Was | Wofür | Installation (Debian/Ubuntu, auch WSL) |
|---|---|---|
| Docker | Pflicht. Docker Engine unter Linux, oder Docker Desktop mit aktivierter WSL-Integration und dann **in der WSL** | – |
| `curl` | Pflicht für den Installer | `sudo apt install curl` |
| `zenity` | Empfohlen: Freigabe-Dialog für die Web-Tools (Abruf und Websuche). Ohne zenity gibt man mit `oc approvals` in einem zweiten Terminal frei | `sudo apt install zenity` |
| `xdotool` | Empfohlen: Der Dialog öffnet sich dort, wo man ihn zuletzt hingeschoben hat, und nimmt keine Tastatureingaben an, siehe [Der Freigabe-Dialog](#der-freigabe-dialog) | `sudo apt install xdotool` |
| WSLg | Unter WSL für den Dialog. Bei WSL2 unter Windows 11 bzw. mit dem Store-WSL standardmäßig dabei, Test: `echo $WAYLAND_DISPLAY` | `wsl --update` |
| Go ≥ 1.25 | Nur zum Bauen aus dem Repo, sonst geht es auch per Docker (`make docker-build`) | – |

Kurz: `sudo apt install curl zenity xdotool`. Die Pakete heißen unter Arch (`sudo pacman -S curl zenity xdotool`) und Fedora (`sudo dnf install curl zenity xdotool`) genauso.

```bash
curl -fsSL https://files.example.internal/opencode-sandbox/install.sh | bash
```

Das Skript lädt `oc` für die CPU-Architektur, prüft die SHA256-Checksumme und ruft dann [`oc setup`](#was-oc-setup-macht) auf, genau wie unter Windows. Aus einem Repo-Checkout baut es `oc` stattdessen selbst. `--no-pull` lässt das Ziehen der Images weg (`curl … | bash -s -- --no-pull`), `OC_INSTALL_DIR` ändert den Zielordner.

Danach den API-Key in `~/.config/opencode-sandbox/env` eintragen (siehe [Konfiguration](#konfiguration)), `oc doctor` ausführen und im Projekt `oc` starten. Was dann passiert, steht unter [Die erste Session](#die-erste-session).

**Updates:** Ein neues `oc` bekommt man, indem man denselben Befehl noch einmal ausführt. Um die Images kümmert sich `oc` selbst, siehe [Images aktualisieren](#images-aktualisieren).

Wer Skripte nicht ungelesen ausführen will:

```bash
curl -fsSLO https://files.example.internal/opencode-sandbox/install.sh
```

```bash
less install.sh && bash install.sh
```

Das Skript läuft erst los, wenn es komplett heruntergeladen ist. Bricht die Verbindung ab, wird kein halbes Skript ausgeführt.

**Deinstallation:** `oc uninstall` löscht `~/.local/bin/oc`. Config, Daten und die Homes der Projekte (`oc homes`) bleiben liegen.

### Was `oc setup` macht

`oc setup` ist auf allen Plattformen derselbe Schritt. Installer (`install.sh`, `install.cmd`, Doppelklick auf `oc.exe`) besorgen nur das Binary und rufen ihn auf. Alles passiert für den eigenen Benutzer, ohne Admin-Rechte, und ein erneuter Aufruf mit einem neueren `oc` aktualisiert:

1. `oc` kopiert sich nach `~/.local/bin/oc` (Windows: `%LOCALAPPDATA%\Programs\opencode-sandbox\oc.exe`). Das klappt auch, während eine Session läuft.
2. Damit man es findet: Unter Linux prüft `oc`, ob der Ordner im `PATH` ist, und sagt sonst, was zu tun ist. Unter Windows trägt es den Ordner in den Benutzer-PATH ein und legt den Kontextmenü-Eintrag „Open OpenCode sandbox here“ an.
3. Fehlende Config-Dateien werden aus Vorlagen angelegt, nichts wird überschrieben. Unter Linux kommt die [Tab-Vervollständigung](#tab-vervollständigung) für bash und fish dazu.
4. Läuft `oc` aus einem Repo-Checkout (`<repo>/bin/oc`), merkt es sich den Checkout als `OC_REPO` in `settings`, damit `oc build` ihn findet. Ein `setup` aus einem anderen Checkout ersetzt den Eintrag.
5. Ist eine Registry eingebaut und kommt `oc` nicht aus einem Checkout, zieht es die Images (`--no-pull` lässt das weg). Aus einem Checkout baut man sie mit `oc build`.
6. Zum Schluss prüft es Docker und den Freigabe-Dialog (Linux: `zenity`, `xdotool`) und nennt, was fehlt, samt den nächsten Schritten. Die Schritte passen zur Installation: Mit Images aus der Team-Registry sind es Key eintragen, `oc doctor` und starten, bei einem eigenen Build kommen `oc allow -g <LLM-Host>` und `oc build` dazu.

## Windows (Docker Desktop)

`oc` läuft auch nativ unter Windows, ohne eigene WSL-Distribution. Die Container laufen in Docker Desktop, `oc.exe` ruft dessen `docker.exe` auf. Was Docker Desktop intern für seine Linux-VM nutzt (WSL2 oder Hyper-V), verwaltet Docker Desktop selbst.

Voraussetzungen:

| Was | Wofür |
|---|---|
| Docker Desktop | Pflicht, im Modus „Linux containers“ (Standard). Lizenzpflichtig ab 250 Mitarbeitenden oder 10 Mio. $ Umsatz |
| Git für Windows | Empfohlen. Ohne Git schützt `oc` nur ein `.git` direkt im gestarteten Ordner |

Installation:

1. `install.cmd` von derselben Ablage herunterladen wie `install.sh` und doppelklicken (oder im Terminal ausführen). Es lädt mit dem eingebauten `curl.exe` die passende `oc-windows-<arch>.exe`, prüft die SHA256-Checksumme mit `certutil` und ruft [`oc setup`](#was-oc-setup-macht) auf, genau wie `install.sh` unter Linux. `install.cmd --no-pull` lässt das Ziehen der Images weg. Ohne Ablage selbst bauen, siehe unten.
2. Alternativ geht auch die `oc-windows-amd64.exe` (bzw. `-arm64.exe`) direkt: doppelklicken oder `oc-windows-amd64.exe setup`. Beim ersten Start einer im Browser heruntergeladenen Datei warnt Windows SmartScreen („Unbekannter Herausgeber“), dann „Weitere Informationen“ → „Trotzdem ausführen“.
3. `oc setup` kopiert sich nach `%LOCALAPPDATA%\Programs\opencode-sandbox\oc.exe`, trägt diesen Ordner in den **Benutzer-PATH** ein, legt den **Kontextmenü-Eintrag** an, erstellt die Config und zieht die Images. Alles nur für den eigenen Benutzer (HKCU), ohne Admin-Rechte und ohne PowerShell.
4. Ein **neues** Terminal öffnen, API-Key in `%APPDATA%\opencode-sandbox\env` eintragen, `oc doctor`, dann im Projektordner `oc`.

**Eigener Build aus dem Repo** (ohne Ablage und Registry), in dieser Reihenfolge:

1. Repo **unter Windows** klonen (`git clone …`). `.gitattributes` sorgt für die richtigen Zeilenenden (Shell-Skripte LF, `.cmd` CRLF).
2. Firmen-CA als `*.crt` (PEM) nach `image\certs\`, falls nötig. `oc build` kopiert sie auch für den Fetcher.
3. Im Repo-Ordner `install.cmd` ausführen (Doppelklick oder im Terminal). Es baut `bin\oc.exe`, mit Go für Windows oder sonst in einem `golang`-Container von Docker Desktop, und ruft danach `bin\oc.exe setup` auf.
4. Davor muss nichts angepasst werden: Setup legt die Config nur an, wenn sie fehlt, und überschreibt nichts. Aus dem Checkout zieht es keine Images, merkt sich aber den Checkout für `oc build`.
5. Im Repo `build.conf.example` nach `build.conf` kopieren und die LLM-URL eintragen (bei der Anthropic-API oder LiteLLMs `/v1/messages` auch `LLM_API=anthropic`, damit Prompt-Caching greift), außerdem `image\opencode\models.example.jsonc` nach `models.jsonc` kopieren und die Modelle anpassen (siehe [Build-Konfiguration](entwicklung.md#build-konfiguration)). Dann ein neues Terminal öffnen und in `%APPDATA%\opencode-sandbox\env` den `OC_LLM_API_KEY` eintragen.
6. LLM-Host für alle Projekte freigeben: `oc allow -g llm.example.internal`, läuft der Server nicht auf 80 oder 443, mit Port, z.B. `oc allow -g llm.example.internal:4000`.
7. Im Repo-Ordner die Images bauen: `oc build` (Standard-Variante) bzw. `oc build java node`.
8. `oc doctor`, dann im Projektordner `oc` oder per Rechtsklick „Open OpenCode sandbox here“.

Ändern sich später die CA, `build.conf` oder `models.jsonc`, `oc build` erneut ausführen, danach `oc down` und `oc up`. Nach einem `git pull` außerdem `install.cmd`, denn `oc build` baut nur die Images, nicht `oc.exe`. Laufende Sessions und `oc approvals` danach neu starten: Den Freigabe-Dialog zeigt das `oc.exe`, das die Session gestartet hat.

**Kontextmenü:** Rechtsklick auf einen Ordner oder in einen Ordner hinein → „Open OpenCode sandbox here“. Unter Windows 11 steht der Eintrag unter „Weitere Optionen anzeigen“ (oder Shift+F10). Es öffnet sich ein Terminal mit der Session. Bei einem Fehler bleibt das Fenster offen, bis man Enter drückt.

**Update:** `install.cmd` erneut ausführen (oder eine neue `oc-windows-*.exe` mit `setup`). Das ersetzt `oc.exe` auch dann, wenn gerade eine Session läuft. Images aktualisiert `oc pull`.

**Deinstallation:** `oc uninstall` entfernt Kontextmenü und PATH-Eintrag. Den Ordner `%LOCALAPPDATA%\Programs\opencode-sandbox` löscht man danach von Hand, ein laufendes Programm kann sich nicht selbst löschen. Config, Daten und die Home-Volumes der Projekte (`oc homes`) bleiben liegen.

**Wo das Projekt liegt**, entscheidet über Tempo und Schutz. Empfohlen ist die WSL-Distribution:

| Ort | Tempo im Container | Schutz von Git und `.sandbox` | Was zu tun ist |
|---|---|---|---|
| WSL-Distribution (`\\wsl.localhost\Ubuntu\home\…`) | schnell | vollständig | In Docker Desktop unter Settings → Resources → **WSL integration** die Distribution einschalten |
| Ordner von `oc casedir` auf einem Windows-Laufwerk | langsam | vollständig | Einmal pro Projekt: Ordner anlegen, Projekt hinein klonen. Programme brauchen dort die exakte Schreibweise |
| normaler Ordner auf einem Windows-Laufwerk | langsam | lückenhaft, `oc` warnt bei jedem Start | nichts |

Die Einzelheiten und die übrigen Unterschiede zu Linux/WSL:

- **Pfade:** `C:\Users\me\proj` heißt im Container `/c/Users/me/proj`. `oc` verweigert Laufwerkswurzeln, das Benutzerprofil selbst, `AppData`, `.ssh` und Co., die Systemordner (`%SystemRoot%`, `%ProgramFiles%`, `%ProgramFiles(x86)%`, `%ProgramData%`, ohne diese Variablen ihre Standardorte unter `C:\`) und Netzwerkpfade.
- <a id="projekte-unter-c"></a>**Projekte unter `C:\`:** Windows ignoriert Groß- und Kleinschreibung. Die Sandbox erreicht `.git/config` dort auch als `.GIT/config` und kommt so am Schutz von Git und Projekt-Image vorbei, `oc` warnt dann beim Start. Abhilfe einmal pro Projekt: `oc casedir C:\dev\projekt` legt einen leeren case-sensitiven Ordner an (ein NTFS-Flag, das Windows nur auf leeren Ordnern setzt und das alle darin angelegten Ordner erben). Das Projekt dort hinein klonen (`git clone <url> C:\dev\projekt`) oder kopieren, nicht verschieben: Ein verschobener Ordner behält sein altes Verhalten. Ein Klon bringt nur mit, was eingecheckt ist. Dateien, die Git ignoriert (`.env`, lokale Einstellungen), kopiert man danach von Hand, Abhängigkeiten wie `node_modules` installiert man neu. Die Warnung beim Start schlägt als Ordner `<projekt>-cs` vor. Programme müssen Dateien in diesem Ordner danach in der exakten Schreibweise ansprechen. Projekte in einer WSL-Distribution brauchen das nicht. Hintergrund unter [Bekannte Grenzen](konzept.md#bekannte-grenzen-und-offene-punkte).
- **Config** liegt unter `%APPDATA%\opencode-sandbox\`, Daten unter `%LOCALAPPDATA%\opencode-sandbox\`. Das **Sandbox-Home** jedes Projekts (OpenCode-Sitzungen und -Datenbank, Caches) liegt in einem Docker-Volume `oc-home-<projekt>-<hash>`, nicht in einem Windows-Ordner: Über die Dateifreigabe von Docker Desktop funktioniert das Locking von SQLite nicht, gleichzeitige Sessions würden die Datenbank zerstören („database disk image is malformed“). Ansehen geht mit `oc shell`, auflisten mit `oc homes`, zurücksetzen mit `oc homes rm <name>` (Sessions des Projekts beendet).
- **Performance:** Ordner unter `C:\` sind im Container langsamer als ein Linux-Dateisystem, spürbar bei `npm install` oder großen Builds.
- **Projekte in einer WSL-Distribution** (`\\wsl.localhost\Ubuntu\home\…`, z.B. per Kontextmenü im Explorer): Docker Desktop kann solche Ordner von Windows aus nicht mounten. `oc.exe` startet die Session deshalb über `wsl.exe -d <Distro> --exec docker …` mit dem Linux-Pfad. Voraussetzung: In Docker Desktop ist unter Settings → Resources → **WSL integration** diese Distribution eingeschaltet. In der Distribution braucht es kein eigenes `oc`. Solche Projekte sind im Container deutlich schneller als Ordner unter `C:\`, und der Pfad im Container ist derselbe wie mit der Linux-Version.
- **Aus einer WSL-Shell heraus** reicht `alias oc=oc.exe` in der `~/.bashrc`, eine zweite Installation ist nicht nötig. Das funktioniert unter `/mnt/c/…` und im WSL-Dateisystem. Umgebungsvariablen wie `OC_VARIANT` kommen nur mit `WSLENV` an, z.B. `export WSLENV=OC_VARIANT`.

## Konfiguration

Alles liegt unter `~/.config/opencode-sandbox/` (Windows: `%APPDATA%\opencode-sandbox\`). `oc setup` (ruft auch der Installer auf) legt fehlende Dateien aus Vorlagen an und überschreibt nichts. Für eine frische Datei die alte umbenennen und `oc setup` erneut ausführen.

- `env`: `OC_LLM_API_KEY` und optional die Websuche für `research_search`: `OC_SEARCH_PROVIDER` (`tavily`, `brave`, `exa` oder `kagi`, Standard `tavily`) und `OC_SEARCH_API_KEY`, der API-Key dieses Anbieters. Beide landen nur im Fetcher-Container, nicht in der Sandbox. Ohne Key (oder mit unbekanntem Anbieter) bietet der Fetcher `research_search` gar nicht an, das Tool steht dann nicht im Kontext des Agenten. `oc doctor` zeigt, ob die Suche an ist. Nach einer Änderung `oc down && oc up`.
- `settings` (Format `KEY=value`, Umgebungsvariablen `OC_*` haben Vorrang). Die wichtigsten Schlüssel:
  - `OC_DEFAULT_VARIANT`: Image-Variante, siehe [Varianten](#varianten)
  - `OC_MEMORY`, `OC_CPUS`: Ressourcen der Sandbox
  - `OC_DOCKER_ARGS`: zusätzliche `docker run`-Argumente, z.B. Umgebungsvariablen (`-e FOO=bar`). Werte mit Leerzeichen in Anführungszeichen: `OC_DOCKER_ARGS='-e "FOO=a b"'`
  - `OC_GITCONFIG`: Was die Sandbox von der Git-Konfiguration des Hosts bekommt. `safe` (Standard) Name, E-Mail, Zeilenenden (`core.autocrlf`) und weitere harmlose Einstellungen, `full` die ganze System- und Benutzerkonfiguration, `none` nichts. Warum, steht unter [Bekannte Grenzen](konzept.md#bekannte-grenzen-und-offene-punkte)
  - `OC_GIT_SCAN=0`: nur das eigene `.git` des Projekts schützen und nicht nach weiteren und neuen Repos im Ordner suchen (z.B. bei sehr großen Ordnern auf langsamen Laufwerken)
  - `OC_CASE_SENSITIVE=0`: auf Windows-Laufwerken beim Start keine (leeren) Ordner case-sensitiv stellen, siehe [Projekte unter `C:\`](#projekte-unter-c)
  - `OC_DIALOG_POSITION=0`: Dialog nicht an der letzten Position öffnen (Linux: nicht über X11)
  - `OC_DIALOG_KEYBOARD=1`: Der Dialog lässt sich auch per Tastatur beantworten, „Deny“ ist der Standard-Button. Ohne die Einstellung geht es nur mit der Maus, siehe [Der Freigabe-Dialog](#der-freigabe-dialog)
  - `OC_FETCH_SEARCH_RESULTS=0`: Auch die Treffer einer erlaubten Suche fragen einzeln, siehe [Der Freigabe-Dialog](#der-freigabe-dialog). Wirkt nach `oc down` und `oc up`
  - `OC_UPDATE_CHECK=0`: beim Start nicht nach neueren Images fragen, siehe [Images aktualisieren](#images-aktualisieren)
  - `OC_FETCH=0`: die Web-Tools abschalten (kein Fetcher, kein Dialog)
  - `OC_VERSION`: eine OpenCode-Version festlegen (Präfix des Image-Tags, z.B. `2.5.0`), leer nimmt den laufenden Stand
  - `OC_REGISTRY`: Registry überschreiben bzw. leer für lokal gebaute Images, siehe [Entwicklung](entwicklung.md)
- `opencode.jsonc`: nur persönliche bzw. Team-Einstellungen (Agents, Commands, Permissions). Provider und Modelle sind im Image festgelegt, siehe [Konzept](konzept.md#managed-config-und-policies).

### Modelle

LLM-URL und Modelle sind Teil des Images (Managed Config), nicht der Settings. Images aus der Team-Registry bringen sie mit. Wer selbst baut, trägt die URL in `build.conf` und die Modelle in `image/opencode/models.jsonc` im Repo ein, siehe [Build-Konfiguration](entwicklung.md#build-konfiguration). Im laufenden OpenCode wechselt man das Modell mit `/models` oder `oc -m selfhosted/<schlüssel>`.

`oc doctor` zeigt, ob alles passt: Isolation, ob der LLM-Server über den Proxy erreichbar ist und den Key annimmt, ob `OC_LLM_API_KEY` gesetzt ist, ob die Registry neuere Images hat und wie Web-Anfragen freigegeben werden. Mit einem Fehler endet es nur, wenn die Isolation nicht hält. Probleme mit dem LLM-Server markiert es mit `(!)` und nennt den Handgriff, z.B. `oc allow -g llm.example.internal:4000`.

## Die erste Session

`cd <projekt> && oc` startet OpenCode in der Sandbox. Der Reihe nach kann Folgendes kommen:

1. **Hinweise und Fragen im Terminal**, bevor OpenCode den Bildschirm übernimmt. Die meisten Starts haben keine davon.
   - `Pull now? [y/N]`: Die Registry hat neuere Images, siehe [Images aktualisieren](#images-aktualisieren).
   - `Build this image? [y/N]`: Das Projekt bringt ein neues oder geändertes `.sandbox/Dockerfile` mit. `oc` zeigt den Inhalt bzw. die Änderung. Erst lesen, dann antworten, siehe [Eigenes Image pro Projekt](#eigenes-image-pro-projekt).
   - `Allow these hosts for this project? [y/N]`: Das Projekt schlägt in `.sandbox/allowlist.txt` Hosts vor, siehe [Allowlist pro Projekt](#allowlist-pro-projekt).
   - `Press Enter to start the session`: `oc` hat eine Sicherheitswarnung ausgegeben und wartet, damit man sie liest. Was sie bedeuten, steht unter [Meldungen und was zu tun ist](#meldungen-und-was-zu-tun-ist).
2. **OpenCode startet.** Modell wechseln mit `/models`. Die KI arbeitet im Projektordner, Programme wie `npm` oder `mvn` erreichen nur die Hosts der Allowlist.
3. **Der Freigabe-Dialog** erscheint, sobald die KI eine Webseite lesen oder im Web suchen will, siehe unten.
4. **Am Ende** der Session gibt `oc` gegebenenfalls Warnungen aus, z.B. zu neuen Git-Repos oder einem liegengelassenen Rebase.

### Der Freigabe-Dialog

Die Web-Tools fragen mit einem Dialog auf dem eigenen Bildschirm, außerhalb des Terminals: oben die Art der Anfrage und das Projekt, darunter Host und vollständige URL bzw. der Suchbegriff, unten wie viele Anfragen noch warten.

- **Lesen, dann klicken.** Über die URL selbst (Pfad, Query) könnten Daten aus dem Projekt nach draußen gehen. „Allow“ ruft die Seite ab, „Deny“ sagt der KI, dass sie es nicht noch einmal versuchen soll.
- **Eine Suche, dann ihre Treffer.** Wer eine Websuche erlaubt, erlaubt damit auch das Lesen der Seiten, die diese Suche liefert. Der Suchdialog sagt das („Includes: …“). Alle anderen Seiten fragen einzeln. `OC_FETCH_SEARCH_RESULTS=0` schaltet das ab.
- **Mehrere auf einmal.** Warten mehrere Seiten desselben Projekts, zeigt der Dialog sie zusammen („Also waiting“), mit einem Button „Allow all N“. „Allow“ gilt nur für die oberste URL.
- **Neuer Host?** Über dem Host steht, ob das Projekt in dieser Session schon von dort gelesen hat („new in this session“). Bei einem neuen Host genauer hinsehen.
- **Nur mit der Maus.** Der Dialog erscheint, während man tippt. Damit ein Enter, das für OpenCode gedacht war, keine Anfrage ablehnt, nimmt er keine Tastatureingaben an. Unter Windows gilt das für Enter, Leertaste, Esc und Alt+F4. Unter Linux gibt `oc` den Tastaturfokus an das vorherige Fenster zurück, das braucht `xdotool` und den X11-Modus (`OC_DIALOG_POSITION` nicht auf 0). Ohne `xdotool` und im einfachen Meldungsfenster unter Windows funktioniert die Tastatur weiter. `OC_DIALOG_KEYBOARD=1` schaltet die Tastatur bewusst ein, „Deny“ ist dann der Standard-Button.
- **Er wartet.** Eine Anfrage läuft nicht ab. Wer kurz weg ist, findet den Dialog bei der Rückkehr vor.
- **Kein Dialog?** `oc approvals` in einem zweiten Terminal beantwortet die Anfragen dort. `oc approvals test` zeigt einen Beispieldialog, `oc doctor` nennt die Art des Dialogs.

Die Einzelheiten (Suchtreffer, Warteschlange, Weiterleitungen, Logs) stehen im Konzept unter [Freigabe auf dem Host](konzept.md#freigabe-auf-dem-host).

### Meldungen und was zu tun ist

| Meldung von `oc` | Bedeutung | Was zu tun ist |
|---|---|---|
| `only … is mounted, the project (git root) is …` | Start in einem Unterordner eines Repos: kein `.git` in der Sandbox | Für Git in der Sandbox in der Git-Wurzel starten |
| `a draft is waiting in …/.sandbox/draft` | Die KI hat ein Projekt-Image oder Hosts als Entwurf vorgeschlagen | `oc project apply` zeigt die Änderungen und fragt einmal |
| `warning: … has no build steps yet` | `.sandbox/Dockerfile` ist noch die leere Vorlage | Nichts, es läuft das Image der Variante |
| `warning: new git repositories appeared …` | Während einer Session ist ein neues Git-Repo im Ordner entstanden. Git auf dem Host führt aus, was dessen `config` und Hooks sagen | Hat man es nicht selbst angelegt: `config` und `hooks` darin ansehen oder das Repo löschen, bevor man dort Git benutzt |
| `warning: a rebase, cherry-pick or revert is still in progress` | Die KI hat einen Rebase liegen lassen. `oc` zeigt die `exec`-Zeilen, die ein `--continue` auf dem Host ausführen würde | `git rebase --abort`, oder die Zeilen prüfen, bevor man fortsetzt |
| `warning: this drive ignores letter case …` | Projekt auf einem Windows-Laufwerk: Der Schutz von Git und `.sandbox` ist lückenhaft | Projekt in die WSL legen oder einmal `oc casedir`, siehe [Windows](#windows-docker-desktop) |
| `warning: these folders are no longer case-sensitive` | Ein Ordner hat während der Session sein Flag verloren | `config` und `hooks` der Repos darin und `.sandbox` ansehen, bevor man Git benutzt oder das Projekt-Image baut |
| `warning: … is on the Windows filesystem` | Projekt unter `/mnt/c` in der WSL: langsam | Projekt ins WSL-Dateisystem legen |
| `warning: no OC_LLM_API_KEY in …` | Der Key fehlt in der `env`-Datei | Key eintragen, `oc doctor` prüft den Server |
| `unknown command "statsu" – did you mean 'oc status'?` | Vermutlich ein Tippfehler | Befehl korrigieren, oder `oc -- statsu`, wenn das Wort an OpenCode gehen soll |

Sicherheitswarnungen vor dem Start warten auf Enter, wenn ein Ordner sie zum ersten Mal zeigt oder sie sich geändert haben. Dieselbe Warnung erscheint danach weiter, hält den Start aber nicht mehr an. Die Warnung zu neuen Git-Repos wartet immer.

Die KI bekommt von den Web-Tools `DENIED` (abgelehnt, nicht erneut versuchen), `NO_ANSWER` (niemand hat geantwortet, später noch einmal) oder `BLOCKED` (URL nicht zulässig oder zu viele wartende Anfragen).

### Wenn etwas nicht geht

| Symptom | Ursache finden | Abhilfe |
|---|---|---|
| OpenCode meldet einen Fehler beim ersten Prompt, es kommt keine Antwort | `oc doctor`, Zeile `LLM server:` | `BLOCKED by the proxy`: `oc allow -g <host>[:port]`. Key abgelehnt: `OC_LLM_API_KEY` in `env` prüfen. Nicht erreichbar: URL und Port in `build.conf` bzw. beim Team erfragen |
| `npm install`, `pip`, `mvn` hängen oder melden 403 | `oc blocked` | Die gezeigte Zeile `oc allow <host>` ausführen, den Befehl in der Sandbox wiederholen |
| Die KI sagt, eine Seite sei `DENIED` oder es komme keine Antwort | Dialog übersehen oder weggeklickt? `oc fetchlog` zeigt jede Entscheidung | Die KI bitten, es erneut zu versuchen. Ohne Dialog: `oc approvals` |
| Es erscheint kein Dialog | `oc approvals test`, `oc doctor` Zeile `fetch approval dialog:` | Linux: `zenity` installieren, unter WSL `wsl --update` für WSLg. Sonst `oc approvals` in einem zweiten Terminal |
| Die KI hat kein `research_search` | `oc doctor`, Zeile `research_search:` | `OC_SEARCH_API_KEY` in `env` eintragen, dann `oc down && oc up` |
| „Model unavailable“ | Modell-Schlüssel stimmt nicht mit dem Image überein | `/models` in OpenCode zeigt die Modelle des Images |
| `docker daemon not reachable` | Docker läuft nicht | Docker bzw. Docker Desktop starten, unter WSL die WSL-Integration einschalten |
| `image … missing` | Lokal gebaute Images fehlen | `oc build <variante>` im Repo-Checkout, mit Registry `oc pull` |
| Git funktioniert in der Sandbox nicht | Start in einem Unterordner? | In der Git-Wurzel starten |
| Kaputte Caches, merkwürdiges Verhalten nur in einem Projekt | – | `oc homes rm <ordner>` setzt das Sandbox-Home des Projekts zurück (Verläufe und Caches gehen verloren) |

Die KI kennt diese Wege auch selbst, siehe [Fragen an die KI](#fragen-an-die-ki).

## Befehle

| Befehl | Zweck |
|---|---|
| `oc` / `oc run "…"` / `oc -c` | OpenCode im aktuellen Verzeichnis (alle OpenCode-Argumente gehen durch) |
| `oc -- <argumente>` | Alles dahinter geht an OpenCode, auch ein Wort, das `oc` selbst kennt: `oc -- --help` ist die Hilfe von OpenCode. Ein unbekanntes Wort, das nur einen Tippfehler von einem `oc`-Befehl entfernt ist (`oc statsu`), startet keine Session, sondern fragt nach |
| `oc shell` | Bash in derselben Sandbox (Debugging, Builds ausprobieren) |
| `oc open <ordner>` | OpenCode in einem anderen Ordner starten (nutzt das Kontextmenü unter Windows) |
| `oc allow <host>[:port]` | Host für das aktuelle Projekt freigeben (`.example.com` = inkl. Subdomains, IP/CIDR geht auch). Ohne Port gelten nur 80 und 443, mit Port (`host:4000`) nur dieser Port. Eine URL geht auch, ihr Port wird übernommen. Mit `-g` für alle Projekte, siehe [Allowlist pro Projekt](#allowlist-pro-projekt) |
| `oc disallow [-g] <host>` | Freigabe wieder entfernen (Projekt bzw. global) |
| `oc blocked [2h]` | Welche Hosts (mit Port und letztem Zeitpunkt) hat der Proxy abgewiesen? Erste Anlaufstelle, wenn z.B. ein Build hängt. Darunter stehen die passenden `oc allow`-Zeilen zum Kopieren |
| `oc allowlist` | globale Allowlist und die des aktuellen Projekts anzeigen |
| `oc log [10m]` / `oc fetchlog [1h]` | Proxy- bzw. Recherche-Log live mitlesen, ab dem genannten Zeitraum |
| `oc approvals` | Anfragen der Web-Tools in diesem Terminal freigeben (statt im Dialog, siehe [Freigabe auf dem Host](konzept.md#freigabe-auf-dem-host)) |
| `oc approvals test` | Zeigt einen Beispiel-Freigabedialog und gibt Antwort und Dialogart aus. Es wird nichts abgerufen |
| `oc project` | Variante, Allowlist und Image des aktuellen Projekts anzeigen (eigenes Image gebaut? freigegeben? wartet ein Entwurf?) |
| `oc project init [variante]` | `.sandbox/` mit vorbereitetem `Dockerfile`, `config` und `allowlist.txt` anlegen, siehe [Eigenes Image pro Projekt](#eigenes-image-pro-projekt) |
| `oc project apply` | Den Entwurf der KI aus `.sandbox/draft/` übernehmen: zeigt die Änderungen, fragt einmal, gibt Hosts frei und baut das Image, siehe [Mit der KI erstellen](#mit-der-ki-erstellen) |
| `oc build --project` | Image des Projekts neu bauen, ohne Docker-Cache (z.B. für frische Paketversionen) |
| `oc pull [variante]` | Proxy, Fetcher und alle lokal vorhandenen Image-Varianten (oder eine bestimmte) aus der Registry holen, siehe [Images aktualisieren](#images-aktualisieren) |
| `oc homes` / `oc homes rm <name\|ordner>` | Die Sandbox-Homes der Projekte mit ihrer Größe auflisten (mit Hinweis, wenn das Projekt nicht mehr existiert) bzw. eins löschen. `oc homes rm --gone` löscht alle, deren Projekt nicht mehr existiert |
| `oc casedir <ordner>` | Windows-Laufwerke: einen leeren case-sensitiven Ordner für ein Projekt anlegen, siehe [Projekte unter `C:\`](#projekte-unter-c) |
| `oc doctor` | Isolation prüfen (direkter Zugriff, DNS, Host über das Session-Netz, Proxy, Fetcher). Endet mit einem Fehler, wenn die Sandbox etwas erreicht, das sie nicht erreichen darf |
| `oc version` | Version des Wrappers |
| `oc up` / `oc down` / `oc status` | Proxy und Fetcher verwalten. Nach `oc down` laufen offene Sessions weiter, haben aber kein Netz und keine Web-Tools, bis `oc up` (oder der nächste Start von `oc`) beide wieder startet |
| `oc setup [--no-pull]` | `oc` für den Benutzer installieren, Config anlegen, Images ziehen, siehe [Was `oc setup` macht](#was-oc-setup-macht) |
| `oc uninstall` | Installation rückgängig machen: Linux löscht `~/.local/bin/oc` und die Vervollständigung, Windows entfernt PATH-Eintrag und Kontextmenü |
| `oc completion bash\|zsh\|fish` | Skript für die Tab-Vervollständigung ausgeben, siehe [Tab-Vervollständigung](#tab-vervollständigung) |

### Projekt und gestarteter Ordner

`oc` hängt nur den Ordner ein, in dem es gestartet wird. Sandbox-Home, Allowlist und Projekt-Image gehören dagegen zum Projekt, also zur Git-Wurzel. Startet man in einem Unterordner eines Repos (`repo/src`), sieht die Sandbox nur diesen Unterordner: Es gibt dort kein `.git`, Git funktioniert in der Sandbox nicht, und die KI kann keine Entwürfe nach `.sandbox/draft/` schreiben. `oc` sagt das beim Start. Für die Arbeit mit Git startet man in der Git-Wurzel.

`oc allow <host>` in einem Ordner ohne Git gilt nur für Sessions, die genau dort starten. `oc` weist darauf hin. Für alle Projekte, z.B. den LLM-Server, nimmt man `oc allow -g`.

### Images aktualisieren

Die Images gelten für den ganzen Rechner, nicht pro Projekt: Ein Pull reicht für alle Projekte mit derselben Image-Variante.

- **Automatische Prüfung:** Beim Start einer Session fragt `oc` höchstens einmal am Tag die Registry, ob es für Proxy, Fetcher oder die gestartete Image-Variante etwas Neueres gibt. Verglichen werden nur Prüfsummen, geladen wird nichts. Gibt es etwas, fragt `oc` einmal `Pull now? [y/N]`. Ein „n“ gilt bis zur nächsten Prüfung am folgenden Tag. Ohne Terminal, ohne Registry (lokal gebaute Images) oder ohne Antwort der Registry fragt `oc` nicht. `OC_UPDATE_CHECK=0` schaltet die Prüfung ab. Sie braucht das Docker-Plugin `buildx` (bei Docker Desktop und den Docker-Paketen dabei).
- **Von Hand:** `oc pull` holt Proxy, Fetcher und alle Image-Varianten, die lokal schon vorhanden sind. `oc pull java` holt eine bestimmte. Eine Variante, die noch fehlt, zieht `oc` beim ersten Start eines Projekts, das sie braucht.
- **Proxy und Fetcher** startet `oc` nach einem Pull selbst mit den neuen Images neu, wenn gerade keine Session läuft. Sonst sagt es, dass `oc down && oc up` noch aussteht.
- **Projekt-Images** baut `oc` beim nächsten Start neu, weil sich ihr Basis-Image geändert hat.
- `oc doctor` zeigt in der Zeile `images:`, ob die Registry etwas Neueres hat.

### Tab-Vervollständigung

`oc` vervollständigt seine eigenen Befehle, Unterbefehle (`oc project init`, `oc homes rm`), Varianten und Optionen. Alles andere geht an OpenCode, dort bietet die Shell Dateinamen an.

- **fish:** geht ohne Zutun. fish bringt eine eigene `oc.fish` mit (eigentlich für das OpenShift-CLI `oc`), die `oc completion fish` aufruft. `oc setup` legt zusätzlich `~/.config/fish/completions/oc.fish` an, die dasselbe tut. Wer vorher eine leere `oc.fish` angelegt hat, um Fehlermeldungen loszuwerden: `oc setup` ersetzt die leere Datei.
- **bash:** `oc setup` schreibt `~/.local/share/bash-completion/completions/oc`, das Paket `bash-completion` lädt sie beim ersten Tab. Ohne das Paket: `eval "$(oc completion bash)"` in `~/.bashrc`.
- **zsh:** `source <(oc completion zsh)` in `~/.zshrc`, nach `compinit`.

Eine eigene Datei an diesen Stellen, die nicht von `oc` stammt, lässt `oc setup` stehen und sagt das.

### Varianten

`base`, `node`, `java` (JDK 21, Maven, Gradle per Wrapper), `dotnet` (.NET 10), `full` (Node, Java und .NET) und `browser` (Node mit Chromium und Playwright MCP, siehe [Browser-Variante](#browser-variante)). Jede Variante enthält außerdem Python, `psql` und `sqlcmd`.

**Python** ist in allen Varianten dabei: Python 3.13 aus Debian, `python`/`python3`, `pip`, `venv`, [`uv`](https://docs.astral.sh/uv/), dazu `build-essential` und `python3-dev` für native Pakete. PyPI steht auf der Allowlist.
- Projekte nutzen am besten ein venv oder `uv` (`uv venv`, `uv pip install`, `uv run`).
- Ein einfaches `pip install x` scheitert nicht an PEP 668, sondern installiert nach `~/.local` im persistenten Home des Projekts (`PIP_BREAK_SYSTEM_PACKAGES=1`). Das System-Python bleibt unverändert, das Root-Dateisystem ist ohnehin read-only.
- `uv` lädt keine eigenen Python-Interpreter herunter (`UV_PYTHON_DOWNLOADS=never`), dafür müsste GitHub auf die Allowlist. Andere Python-Versionen kommen deshalb nur über ein [eigenes Image](#eigenes-image-pro-projekt).

So wählt `oc` die Variante:

- **Standard**: `OC_DEFAULT_VARIANT` in `settings`
- **Pro Projekt**: Datei `.sandbox/config` mit der Zeile `variant=java` (`oc project init java` legt sie an)
- **Einmalig**: `OC_VARIANT=node oc`

Ports zum Host durchreichen (`-p`) geht nicht: Das Netz der Session ist intern, Docker veröffentlicht dort keine Ports. Einen Dev-Server startet man deshalb auf dem Host, siehe [Bekannte Grenzen](konzept.md#bekannte-grenzen-und-offene-punkte).

### Browser-Variante

Mit `browser` testet die KI Web-Apps selbst in einem headless Chromium, auch Dev-Server, die sie in der Sandbox auf localhost startet. Sie bekommt dafür die Tools des [Playwright MCP](https://playwright.dev/mcp/introduction) (`browser_navigate`, `browser_snapshot`, `browser_click`, `browser_type`, Screenshots, Konsole, Netzwerk). Der Skill `sandbox-browser` erklärt ihr den Ablauf.

- **Snapshots statt Bilder:** Die KI liest die Seite als Accessibility-Baum (Text). Das geht mit jedem Modell, Screenshots helfen nur Modellen mit Bildverständnis.
- **Netz:** Chromium läuft in der Sandbox und hat dasselbe Netz wie `curl`: localhost direkt, alles andere nur über die Allowlist. Bindet die App externe Skripte, Fonts oder APIs ein, zeigt `oc blocked` die fehlenden Hosts.
- **Videos:** Die KI kann Abläufe als WebM aufnehmen, mit Kapitelkarten und eingeblendeten Klicks, z.B. für Schulungen. Bitte sie einfach darum („nimm den Bestellablauf als Video auf“). Screenshots und Videos landen in `.playwright-mcp/` im Projekt, das gehört in die `.gitignore`.
- **Eigene Playwright-Tests** des Projekts laufen mit dem Chromium des Images, wenn ihre Playwright-Version zu der des Images passt. Für eine andere Version legt `oc project init browser` ein Projekt-Dockerfile mit einem auskommentierten Block an: `PLAYWRIGHT_VERSION` setzen (die Version von `@playwright/test` aus dem Lockfile) und die Zeilen einkommentieren. Dann kommt der Chromium dieser Version aus dem offiziellen Playwright-Image dazu, der des Images bleibt für die Browser-Tools erhalten. Die KI kann das auch als Entwurf schreiben.
- Nur Chromium, kein Firefox oder WebKit. Das Image ist rund 500 MB größer als `node`.

### Allowlist pro Projekt

`oc allow <host>` im Projektordner (oder einem Unterordner) gibt den Host nur für Sessions dieses Projekts frei. Projekt ist die Git-Wurzel, sonst der Ordner. `oc allow -g <host>` gilt für alle Projekte, z.B. für den LLM-Server. `oc allowlist` zeigt beide Listen, `oc project` die des Projekts.

Ein Eintrag wirkt sofort: Den abgewiesenen Befehl in der Sandbox einfach wiederholen, ein Neustart ist nicht nötig. `oc blocked` zeigt, was gefehlt hat, samt den passenden `oc allow`-Zeilen. Die Namen dort stammen aus der Sandbox. Freigeben sollte man nur Hosts, die man kennt und die das Projekt braucht.

Braucht ein Projekt immer bestimmte Hosts, kann es sie in `.sandbox/allowlist.txt` vorschlagen (eine Zeile pro Host, Format wie bei `oc allow`). Das ist nur eine Anfrage: Beim nächsten Start zeigt `oc` die Hosts, die noch fehlen, und fragt `Allow these hosts for this project? [y/N]`. Erst dann landen sie in der Liste auf dem eigenen Rechner. Gefragt wird einmal pro Fassung der Datei. Steht beim selben Start auch die Freigabe eines Projekt-Images an, kommen beide in einer Frage: `Build this image and allow these hosts for this project? [y/N/i]`, mit `i` baut `oc` nur das Image. Warum das so ist, steht unter [Allowlist pro Projekt](konzept.md#allowlist-pro-projekt).

### Eigenes Image pro Projekt

Reicht keine Variante, bringt das Projekt ein eigenes Dockerfile mit, das auf der Variante aufsetzt:

```bash
oc project init java      # legt .sandbox/Dockerfile, .sandbox/config (variant=java) und .sandbox/allowlist.txt an
```

```dockerfile
# check=skip=InvalidDefaultArgInFrom
ARG OC_BASE
FROM ${OC_BASE}
RUN apt-get update && apt-get install -y --no-install-recommends graphviz \
    && rm -rf /var/lib/apt/lists/*
```

- `oc` setzt `OC_BASE` auf das Image der Variante und baut beim Start. Das Image heißt `opencode-sandbox-project:<projekt>-<hash>`. Der Hash geht über alle Dateien in `.sandbox/` (ohne `config` und `allowlist.txt`) und die ID des Basis-Images. Neu gebaut wird also nur, wenn sich das Dockerfile, eine Datei daneben oder das Basis-Image ändert (z.B. nach `oc pull`). Ältere Images des Projekts räumt `oc` danach weg.
- Build-Context ist `.sandbox/` (ohne `config` und `allowlist.txt`). Dateien für `COPY` legt man also dorthin. Symlinks sind nicht erlaubt.
- Der Build läuft als root. Die Session läuft danach wie immer als eigener Benutzer.
- Ein Dockerfile ohne Build-Schritte (nur `ARG`, `FROM` und Kommentare, wie die Vorlage) ignoriert `oc` mit einer Warnung und nimmt das Image der Variante.
- **Freigabe:** Vor dem ersten Build und nach jeder Änderung zeigt `oc` im Terminal, was sich seit der letzten Freigabe geändert hat, und fragt `Build this image? [y/N]`. Ohne Terminal (z.B. in einem Skript) startet nichts, dann einmal `oc build --project` im Terminal aufrufen. Warum, steht unter [Projekt-Images](konzept.md#projekt-images).
- `/etc/opencode` (Managed Config), `opencode`, Entrypoint und Startbefehl setzt `oc` nach dem Build wieder auf den Stand des Basis-Images. Änderungen daran im Dockerfile wirken nicht.
- Downloads während des Builds laufen **nicht** über die Allowlist, sondern direkt über die Docker-Engine.

#### Mit der KI erstellen

In der Session ist `.sandbox/` read-only. Die KI kann es lesen, aber nicht ändern. Dafür gibt es den Entwurfsordner `.sandbox/draft/`, der in der Session schreibbar ist:

1. Die KI legt dort die Dateien ab, die neu sind oder sich ändern sollen (`Dockerfile`, `allowlist.txt`, `config`, Dateien für `COPY`), mit denselben Pfaden wie in `.sandbox/`. Wie das geht, weiß sie aus dem Skill `sandbox-image` im Image.
2. Im Projektordner `oc project apply` ausführen. `oc` zeigt alle Änderungen auf einmal und fragt `Apply these changes (and allow …, build the image)? [y/N]`. Das `Dockerfile` steht immer vollständig da. Von anderen Dateien zeigt der Diff höchstens 200 Zeilen und von Binärdateien nichts, solche Dateien listet `oc` am Ende unter `!!! Not shown in full`. Die sollte man vor dem „y“ selbst ansehen.
3. Nach einem „y“ kopiert `oc` die Dateien nach `.sandbox/`, gibt die Hosts aus `allowlist.txt` für das Projekt frei, merkt sich das Image als freigegeben und baut es sofort. Der nächste Start fragt deshalb nicht noch einmal. Der Entwurf ist danach leer.
4. Die Ausgabe des Builds steht in `.sandbox/draft/build.log`, die letzte Zeile beginnt mit `RESULT:`. Die KI kann sie lesen und bei einem Fehler einen neuen Entwurf schreiben.
5. `oc` neu starten (z.B. `oc -c`), erst dann läuft die Session mit dem neuen Image.

Beim Start in der Projektwurzel legt `oc` `.sandbox/draft/` mit einer `.gitignore` (`*`) an, falls es fehlt. Git sieht davon nichts. Wartet ein Entwurf, weist `oc` beim Start darauf hin. Löschen kann ein Entwurf nichts, eine Datei in `.sandbox/` entfernt man selbst. Symlinks im Entwurf lehnt `oc` ab, und alles, was `oc` im Entwurf liest, schreibt oder löscht (auch `build.log`), bleibt in diesem Ordner, selbst wenn die KI während der Rückfrage einen Ordner darin gegen einen Symlink tauscht.

### Fragen an die KI

Das Image bringt drei Skills mit, die OpenCode bei Bedarf lädt: `sandbox` (wie die Sandbox funktioniert, Netz, Web-Tools, Grenzen und alle `oc`-Kommandos), `sandbox-image` (Projekt-Image, Variante und Hosts als Entwurf) und `sandbox-browser` (Web-Apps im Browser testen, in der Variante `browser`). Man kann die KI also direkt fragen, z.B. „Warum scheitert `npm install`?“ oder „Wie gebe ich einen Host frei?“, und bekommt die passenden `oc`-Kommandos. Ausführen muss man sie selbst auf dem Host, die KI kann `oc` nicht aufrufen. Mit `@sandbox` im Prompt lädt man einen Skill auch von Hand.

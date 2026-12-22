# Windows (Docker Desktop)

`ocbox` läuft auch nativ unter Windows, ohne eigene WSL-Distribution. Die Container laufen in Docker Desktop, `ocbox.exe` ruft dessen `docker.exe` auf. Was Docker Desktop intern für seine Linux-VM nutzt (WSL2 oder Hyper-V), verwaltet Docker Desktop selbst.

## Voraussetzungen

| Was | Wofür |
|---|---|
| Docker Desktop | Pflicht, im Modus „Linux containers“ (Standard). Lizenzpflichtig ab 250 Mitarbeitenden oder 10 Mio. $ Umsatz |
| Git für Windows | Empfohlen. Ohne Git schützt `ocbox` nur ein `.git` direkt im gestarteten Ordner |

## Installieren

1. `install.cmd` von derselben Ablage herunterladen wie `install.sh` und doppelklicken (oder im Terminal ausführen). Es lädt mit dem eingebauten `curl.exe` die passende `ocbox-windows-<arch>.exe`, prüft die SHA256-Checksumme mit `certutil` und ruft [`ocbox setup`](installation.md#was-ocbox-setup-macht) auf, genau wie `install.sh` unter Linux. `install.cmd --no-pull` lässt das Ziehen der Images weg. Ohne Ablage selbst bauen, siehe unten.
2. Alternativ geht auch die `ocbox-windows-amd64.exe` (bzw. `-arm64.exe`) direkt: doppelklicken oder `ocbox-windows-amd64.exe setup`. Beim ersten Start einer im Browser heruntergeladenen Datei warnt Windows SmartScreen („Unbekannter Herausgeber“), dann „Weitere Informationen“ → „Trotzdem ausführen“.
3. `ocbox setup` kopiert sich nach `%LOCALAPPDATA%\Programs\opencode-sandbox\ocbox.exe`, trägt diesen Ordner in den **Benutzer-PATH** ein, legt den **Kontextmenü-Eintrag** an, erstellt die Config und zieht die Images. Alles nur für den eigenen Benutzer (HKCU), ohne Admin-Rechte und ohne PowerShell.
4. `ocbox setup` fragt nach dem API-Key des LLM-Servers, bietet die Websuche an und prüft die Installation mit `ocbox doctor`, wenn es die Images aus der Registry geholt hat. Danach ein **neues** Terminal öffnen und im Projektordner `ocbox` starten. Die Keys stehen in `%APPDATA%\opencode-sandbox\env`.

## Eigener Build aus dem Repo

Ohne Ablage und Registry, in dieser Reihenfolge:

1. Repo **unter Windows** klonen (`git clone …`). `.gitattributes` sorgt für die richtigen Zeilenenden (Shell-Skripte LF, `.cmd` CRLF).
2. Firmen-CA als `*.crt` (PEM) nach `image\certs\`, falls nötig. `ocbox build` kopiert sie auch für den Fetcher.
3. Im Repo-Ordner `install.cmd` ausführen (Doppelklick oder im Terminal). Es baut `bin\ocbox.exe`, mit Go für Windows oder sonst in einem `golang`-Container von Docker Desktop, und ruft danach `bin\ocbox.exe setup` auf.
4. Davor muss nichts angepasst werden: Setup legt die Config nur an, wenn sie fehlt, und überschreibt nichts. Aus dem Checkout zieht es keine Images, merkt sich aber den Checkout für `ocbox build`.
5. Im Repo `build.conf.example` nach `build.conf` kopieren und die LLM-URL eintragen (bei der Anthropic-API oder LiteLLMs `/v1/messages` auch `LLM_API=anthropic`, damit Prompt-Caching greift), außerdem `image\opencode\models.example.jsonc` nach `models.jsonc` kopieren und die Modelle anpassen (siehe [Build-Konfiguration](../entwicklung/build.md)). Dann ein neues Terminal öffnen und in `%APPDATA%\opencode-sandbox\env` den `OCBOX_LLM_API_KEY` eintragen.
6. Im Repo-Ordner die Images bauen: `ocbox build` (Standard-Variante) bzw. `ocbox build java node`.
7. `ocbox doctor`, dann im Projektordner `ocbox` oder per Rechtsklick „Open OpenCode sandbox here“.

Ändern sich später die CA, `build.conf` oder `models.jsonc`, `ocbox build` erneut ausführen, Proxy, Fetcher und LLM-Gateway startet `ocbox` beim nächsten Start selbst mit den neuen Images neu. Nach einem `git pull` außerdem `install.cmd`, denn `ocbox build` baut nur die Images, nicht `ocbox.exe`. Laufende Sessions und `ocbox approvals` danach neu starten: Den Freigabe-Dialog zeigt das `ocbox.exe`, das die Session gestartet hat.

## Kontextmenü

Rechtsklick auf einen Ordner oder in einen Ordner hinein → „Open OpenCode sandbox here“. Unter Windows 11 steht der Eintrag unter „Weitere Optionen anzeigen“ (oder Shift+F10). Es öffnet sich ein Terminal mit der Session. Bei einem Fehler bleibt das Fenster offen, bis man Enter drückt.

## Update

`ocbox update`, wie unter Linux (siehe [Installation](installation.md)). `install.cmd` erneut auszuführen oder eine neue `ocbox-windows-*.exe` mit `setup` geht weiterhin. Beides ersetzt `ocbox.exe` auch dann, wenn gerade eine Session läuft, und zieht die Images der neuen Version. Beim eigenen Build aus dem Repo gilt [Eigener Build aus dem Repo](#eigener-build-aus-dem-repo): `git pull`, `ocbox build`, `install.cmd`.

## Deinstallation

`ocbox uninstall` entfernt Kontextmenü und PATH-Eintrag und beendet Proxy, Fetcher und LLM-Gateway, wenn keine Session läuft. Den Ordner `%LOCALAPPDATA%\Programs\opencode-sandbox` löscht man danach von Hand, ein laufendes Programm kann sich nicht selbst löschen. Config, Daten und die Home-Volumes der Projekte (`ocbox homes`) bleiben liegen, `ocbox uninstall --all` entfernt nach einer Rückfrage auch sie samt Containern und Images.

## Wo das Projekt liegt

Der Ort entscheidet über Tempo und Schutz. Empfohlen ist die WSL-Distribution:

| Ort | Tempo im Container | Schutz von Git und `.sandbox` | Was zu tun ist |
|---|---|---|---|
| WSL-Distribution (`\\wsl.localhost\Ubuntu\home\…`) | schnell | vollständig | In Docker Desktop unter Settings → Resources → **WSL integration** die Distribution einschalten |
| Ordner von `ocbox casedir` auf einem Windows-Laufwerk | langsam | vollständig | Einmal pro Projekt: Ordner anlegen, Projekt hinein klonen. Programme brauchen dort die exakte Schreibweise |
| normaler Ordner auf einem Windows-Laufwerk | langsam | lückenhaft, `ocbox` warnt bei jedem Start | nichts |

Die Einzelheiten und die übrigen Unterschiede zu Linux/WSL:

- **Pfade:** `C:\Users\me\proj` heißt im Container `/c/Users/me/proj`. `ocbox` verweigert Laufwerkswurzeln, das Benutzerprofil selbst, `AppData`, `.ssh` und Co. ([Liste](../sicherheit/session.md#gesperrte-arbeitsordner)), die Systemordner (`%SystemRoot%`, `%ProgramFiles%`, `%ProgramFiles(x86)%`, `%ProgramData%`, ohne diese Variablen ihre Standardorte unter `C:\`) und Netzwerkpfade.
- <a id="projekte-unter-c"></a>**Projekte unter `C:\`:** Windows ignoriert Groß- und Kleinschreibung. Die Sandbox erreicht `.git/config` dort auch als `.GIT/config` und kommt so am Schutz von Git und Projekt-Image vorbei, `ocbox` warnt dann beim Start. Abhilfe einmal pro Projekt: `ocbox casedir C:\dev\projekt` legt einen leeren case-sensitiven Ordner an (ein NTFS-Flag, das Windows nur auf leeren Ordnern setzt und das alle darin angelegten Ordner erben). Das Projekt dort hinein klonen (`git clone <url> C:\dev\projekt`) oder kopieren, nicht verschieben: Ein verschobener Ordner behält sein altes Verhalten. Ein Klon bringt nur mit, was eingecheckt ist. Dateien, die Git ignoriert (`.env`, lokale Einstellungen), kopiert man danach von Hand, Abhängigkeiten wie `node_modules` installiert man neu. Die Warnung beim Start schlägt als Ordner `<projekt>-cs` vor. Programme müssen Dateien in diesem Ordner danach in der exakten Schreibweise ansprechen. Projekte in einer WSL-Distribution brauchen das nicht. Hintergrund unter [Bekannte Grenzen](../sicherheit/git-und-editor.md#groß-kleinschreibung-und-kurznamen).
- **Config** liegt unter `%APPDATA%\opencode-sandbox\`, Daten unter `%LOCALAPPDATA%\opencode-sandbox\`. Das **Sandbox-Home** jedes Projekts (OpenCode-Sitzungen und -Datenbank, Caches) liegt in einem Docker-Volume `ocbox-home-<projekt>-<hash>`, nicht in einem Windows-Ordner: Über die Dateifreigabe von Docker Desktop funktioniert das Locking von SQLite nicht, gleichzeitige Sessions würden die Datenbank zerstören („database disk image is malformed“). Ansehen geht mit `ocbox shell`, auflisten mit `ocbox homes`, zurücksetzen mit `ocbox homes rm <name>` (Sessions des Projekts beendet).
- **Performance:** Ordner unter `C:\` sind im Container langsamer als ein Linux-Dateisystem, spürbar bei `npm install` oder großen Builds.
- **Projekte in einer WSL-Distribution** (`\\wsl.localhost\Ubuntu\home\…`, z.B. per Kontextmenü im Explorer): Docker Desktop kann solche Ordner von Windows aus nicht mounten. `ocbox.exe` startet die Session deshalb über `wsl.exe -d <Distro> --exec docker …` mit dem Linux-Pfad. Voraussetzung: In Docker Desktop ist unter Settings → Resources → **WSL integration** diese Distribution eingeschaltet. In der Distribution braucht es kein eigenes `ocbox`. Solche Projekte sind im Container deutlich schneller als Ordner unter `C:\`, und der Pfad im Container ist derselbe wie mit der Linux-Version.
- **Aus einer WSL-Shell heraus** reicht `alias ocbox=ocbox.exe` in der `~/.bashrc`, eine zweite Installation ist nicht nötig. Das funktioniert unter `/mnt/c/…` und im WSL-Dateisystem. Umgebungsvariablen wie `OCBOX_VARIANT` kommen nur mit `WSLENV` an, z.B. `export WSLENV=OCBOX_VARIANT`.

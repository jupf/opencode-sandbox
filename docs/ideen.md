# Ideen und nächste Schritte

[← zurück zum README](../README.md)

Noch nicht umgesetzt. Bekannte Grenzen des heutigen Stands stehen im [Konzept](konzept.md#bekannte-grenzen-und-offene-punkte).


## `ocbox update` (Selbst-Update)

Heute aktualisiert man `ocbox`, indem man den Installer erneut ausführt, und die Images mit `ocbox pull`. Ein eingebautes `ocbox update` würde beides zusammenfassen.

- **Download-URL im Binary:** Wie `OCBOX_DEFAULT_REGISTRY` kommt eine Make-Variable `OCBOX_DEFAULT_DOWNLOAD_URL` dazu, die die CI beim Bauen einsetzt und `OCBOX_DOWNLOAD_URL` überschreiben kann. Die Registry-URL allein reicht nicht, denn das Binary liegt in der Datei-Ablage, nicht in der Docker-Registry.
- **Ablauf:**
  1. **Prüfen:** `…/ocbox/latest/SHA256SUMS` holen und mit dem Hash des laufenden Binarys vergleichen. Sind sie gleich, gibt es kein Update. Eine eigene Versionsdatei ist nicht nötig.
  2. **Binary tauschen:** `ocbox-linux-<arch>` laden, Checksumme prüfen, als temporäre Datei ins Installationsverzeichnis schreiben und per `rename` über das alte Binary legen. Das ist atomar und funktioniert unter Linux auch, während `ocbox` läuft.
  3. **Images:** `ocbox pull` für die verwendete Variante, dazu Proxy und Fetcher.
  4. **Infrastruktur:** Proxy und Fetcher nur neu starten, wenn sich ihr Image geändert hat. Laufende Sessions bleiben unberührt.
- **Optionen:** `ocbox update --check` (nur anzeigen) und `ocbox update --binary-only`.
- **Tests:** Gegen eine nachgebaute Datei-Ablage wie beim Installer, mit Fehlerfällen: falsche Checksumme, kein Netz, Installationsverzeichnis nicht beschreibbar.
- **Später möglich:**
  - Signaturen (minisign/cosign, öffentlicher Schlüssel im Binary). Heute kommen Binary und Checksumme vom selben Server.
  - Ein stiller Update-Hinweis höchstens einmal am Tag mit kurzem Timeout, damit eine hängende Datei-Ablage den Start nicht blockiert.
- **Aufwand:** etwa 150 Zeilen plus Tests. Der One-Liner bleibt für Neuinstallation und Reparatur.

## Ganzes Repo aus einem Unterordner

Startet man `ocbox` in `repo/src`, ist nur dieser Ordner eingehängt, ohne `.git`. Wer bewusst im Unterordner arbeitet und trotzdem Git braucht, muss in die Git-Wurzel wechseln.

- **Idee:** `ocbox --root` hängt die Git-Wurzel ein und setzt das Arbeitsverzeichnis in der Sandbox auf den Unterordner.
- Das hängt mehr ein als den aktuellen Ordner und ändert damit einen Grundsatz. Deshalb nur als ausdrückliche Option, nie von selbst.

## Dateien vor der KI verbergen

Die KI liest alles im eingehängten Ordner, auch `.env`-Dateien.

- **Idee:** Eine Zeile `hide=.env,secrets/` in `.sandbox/config`. Die genannten Dateien sind in der Sandbox leer, die Ordner ebenfalls.
- Eine automatische Erkennung von Geheimnissen ist bewusst nicht vorgesehen: Über Dateinamen findet man nur einen Teil (nicht `appsettings.Development.json`, nichts im Code oder in der Git-Historie) und meldet viel Harmloses (`.env` mit `PORT=3000`, `.env.example`). Eine Meldung, die ausbleibt, liest sich dann wie eine Entwarnung.
- Zu klären: Tests und Dev-Server in der Sandbox brauchen die versteckten Dateien oft, und die Git-Historie enthält, was je eingecheckt war.

## Ports zum Host

Ein Dev-Server in der Sandbox ist vom Host aus nicht erreichbar (siehe [Bekannte Grenzen](konzept.md#bekannte-grenzen-und-offene-punkte)).

- **Idee:** `ocbox port <port>` startet für die laufende Session einen kleinen Weiterleitungs-Container (z.B. `socat`), der im Session-Netz und in einem normalen Netz hängt und den Port nur auf `127.0.0.1` des Hosts veröffentlicht. Er stirbt mit der Session.
- Wichtig: nur Richtung Host → Sandbox, und nur ausdrücklich freigegebene Ports, sonst wäre das ein Weg aus dem internen Netz.

## Docker-Stack des Projekts (`ocbox stack`)

Startet die App selbst per Docker (z.B. `compose.yaml` mit Datenbank, Backend, Frontend), kann der Agent sie in der Sandbox nicht starten: Dort gibt es keinen Docker-Socket. Den Socket hineinzugeben, wäre faktisch root auf dem Host und hebelt die Isolation aus.

- **Idee:** `ocbox stack up` startet die Compose-Datei des Projekts **auf dem Host**, mit einer Override-Datei, die `ocbox` erzeugt. Alle Dienste hängen im Netz der Session. Der Agent erreicht sie per Dienstname (`http://web:3000`) mit `curl`, dem Browser (Variante `browser`) und den Tests des Projekts. Der Stack endet mit der Session.
- **Kein freies Internet für die Dienste:** Der Code darin stammt vom Agenten. Die Dienste hängen deshalb nur an internen Netzen und gehen wie die Sandbox über den Proxy mit Allowlist. Images ziehen und bauen passiert vorher auf dem Host, wie beim Projekt-Image.
- **Regeln für die Compose-Datei**, durchgesetzt in der Override-Datei bzw. durch Ablehnen:
  - keine `ports` (die Sandbox erreicht die Dienste ohnehin, der Host braucht sie nicht),
  - keine `privileged`, `cap_add`, `devices`, `network_mode: host`, `pid`/`ipc: host`, kein Docker-Socket,
  - Bind-Mounts nur innerhalb des Projektordners, `.git` und `.sandbox` nur read-only,
  - Speicher- und CPU-Limit wie bei der Session.
- **Freigabe:** Vor dem ersten Start und nach jeder Änderung an Compose-Datei oder Dockerfiles zeigt `ocbox` den Diff und fragt einmal, wie beim Projekt-Image.
- **Steuerung durch den Agenten:** Nach einer Code-Änderung muss der Agent den Stack neu starten können. Dafür gibt es Tools, die wie die Web-Tools über die Bridge auf dem Host laufen: `stack_restart [dienst]` und `stack_logs [dienst]` ohne Rückfrage, `stack_rebuild` nur mit Freigabe auf dem Host, wenn sich Compose-Datei oder Dockerfiles geändert haben.
- **Nicht vorgesehen:** Docker in der Sandbox selbst (z.B. Testcontainers). Das bräuchte Docker-in-Docker mit Privilegien oder Sysbox auf dem Host.
- **Bis dahin:** Was ohne Docker läuft (`npm run dev`, `python -m …`), startet der Agent direkt in der Sandbox und testet es dort.
- **Aufwand:** Compose-Datei lesen und prüfen (`docker compose config`), Override erzeugen, Start und Aufräumen pro Session, Bridge-Tools im Fetcher, Freigabe, Skill, Tests mit dem Fake-`docker`.

## Windows: Signatur und schöneres Kontextmenü

- **Code-Signatur:** `ocbox-windows-*.exe` in der CI mit dem Firmenzertifikat signieren (`signtool` bzw. `osslsigncode`). Das nimmt die SmartScreen-Warnung beim Download und senkt das Risiko, dass AV/EDR oder AppLocker/WDAC das unbekannte Programm blockieren.
- **Icon und Versionsinfo** im Binary (eine `.syso`-Ressource), damit Kontextmenü und Taskleiste ein eigenes Symbol zeigen.
- **Windows 11 Kurzmenü:** Ganz oben im neuen Kontextmenü erscheinen nur Einträge von Apps mit Paket-Identität (signiertes MSIX mit `IExplorerCommand`). Erst sinnvoll, wenn es ohnehin signiert wird.

## Gerenderte Seiten (`research_render`)

`research_fetch` holt nur das HTML. Seiten, die ihren Inhalt erst per JavaScript aufbauen, kommen deshalb leer oder fast leer zurück.

- **Idee:** ein eigenes Tool `research_render`, das eine URL in einem headless Chromium (Playwright) lädt, das Rendern abwartet und den Text der fertigen Seite zurückgibt. Optional kommt ein Screenshot dazu, der hilft aber nur mit Modellen, die Bilder verstehen.
- **Nicht ins Sandbox-Image:** Die Sandbox erreicht nur die Proxy-Allowlist. Ein Browser dort sähe also nur diese Seiten, und freier Netzzugang für die Sandbox würde auch `curl` öffnen.
- **Keine fertigen Browser-Tools** (Playwright MCP, Puppeteer MCP, Browserless) für diesen Weg: Sie können klicken, tippen und Formulare abschicken. Ein abgeschicktes Formular ist ein POST, damit könnte der Agent Daten wegschicken. Die Variante `browser` hat Playwright MCP nur, weil ihr Chromium im Sandbox-Netz bleibt und nicht mehr erreicht als `curl`.
- **Aufbau:** Das Tool sitzt im Fetcher, fragt wie `research_fetch` vor dem Laden auf dem Host und ruft dann einen eigenen Renderer-Container auf. Dessen gesamter Verkehr geht über einen kleinen Filter-Proxy mit derselben IP-Prüfung wie der Fetcher.
- **Sicherheit:**
  - Freigabe vor dem Laden. Navigiert die Seite selbst auf einen anderen Host, wird erneut gefragt oder abgebrochen.
  - Was die Seite nachlädt (Skripte, CDN, APIs), bestimmt die Seite, nicht der Agent. Daten des Agenten stecken nur in der freigegebenen URL, deshalb keine Einzelfreigabe pro Unteranfrage. Erlaubt ist trotzdem nur GET.
  - Keine privaten IPs und keine Metadata-Endpoints, auch nicht aus dem JavaScript der Seite. Die Prüfung sitzt im Filter-Proxy, nicht nur in Playwright-Routen.
  - Chromium ist große Angriffsfläche. Der Renderer läuft deshalb in einem eigenen Wegwerf-Container ohne Secrets (nicht im Fetcher mit dem Such-Key), ohne Docker-Socket, als Nicht-Root, mit Speicher- und Zeitlimit.
  - Pro Aufruf ein frisches Profil: keine Cookies, keine Logins, keine Downloads, keine Extensions, kein `file:`, `chrome:` oder `data:`.
  - Prompt Injection bleibt wie bei jedem Abruf, auch in Screenshots.
- **Image:** Chromium bringt etwa 400 MB mit. Der Renderer bekommt deshalb ein eigenes, optionales Image.
- **Aufwand:** Renderer-Container mit Playwright, Filter-Proxy, Tool und Freigabe im Fetcher, `ocbox`-Anbindung (Start, `ocbox doctor`), Tests.

## TLS-Namen im Proxy prüfen

- **Problem:** Der Proxy prüft bei HTTPS nur den Namen im `CONNECT`. Im Tunnel kann der Client beim TLS-Handshake einen anderen Namen nennen (SNI). Liegt ein Allowlist-Host bei einem CDN, das unter denselben Adressen auch fremde Kunden bedient (npm, PyPI), erreicht die Sandbox darüber auch deren Dienste, siehe [Bekannte Grenzen](konzept.md#bekannte-grenzen-und-offene-punkte).
- **Idee:** Squid liest den Namen aus dem TLS-Handshake ohne Entschlüsselung (`ssl_bump peek` im ersten Schritt, danach `splice`) und gleicht ihn mit derselben Allowlist ab (`ssl::server_name`). Weicht er vom `CONNECT`-Namen ab oder steht nicht auf der Liste, wird die Verbindung beendet.
- **Aufwand:** Squid im Proxy-Image mit OpenSSL bauen bzw. das passende Alpine-Paket nehmen, ein Zertifikat für `ssl_bump` erzeugen (wird nie ausgeliefert, nur für die Konfiguration nötig), Test in `scripts/test-proxy.sh` mit einem TLS-Server, der auf zwei Namen antwortet.
- **Bis dahin:** Ein Repository-Manager im eigenen Netz statt der öffentlichen Registries schließt das ebenfalls.

## Eigener Klon für den Agenten

- **Problem:** Der Schutz von Git auf dem Host ist eine Liste einzelner Dateien (`config`, `hooks`, `commondir`, `config.worktree`, Hooks-Pfad, siehe [Konzept](konzept.md#bekannte-grenzen-und-offene-punkte)). Findet sich ein weiterer Weg, über den Git etwas aus dem Git-Verzeichnis ausführt, ist er offen, bis `ocbox` ihn kennt.
- **Idee:** Der Agent arbeitet auf einem eigenen Klon im Sandbox-Home. Der Host benutzt dieses Git-Verzeichnis nie als Repo, sondern holt die Commits mit `git fetch` ab (z.B. `ocbox fetch`). Aus der Sperrliste wird so eine Positivliste: Vom Agenten kommen nur Objekte und Refs, keine Konfiguration.
- **Preis:** Der Arbeitsordner auf dem Host zeigt die Änderungen des Agenten erst nach dem Abholen, Editor und Sandbox sehen nicht mehr dieselben Dateien.

## Windows: eigene WSL-Distro mit gVisor

- **Ausgangslage:** Unter Windows laufen die Container in der Linux-VM von Docker Desktop (WSL2, Hyper-V). Zwischen Container und Windows-Kernel liegt damit schon eine VM-Grenze. Innerhalb der VM teilen sich aber alle Container und alle WSL-Distros einen Linux-Kernel. Wer dorthin ausbricht, erreicht die anderen Distros und über `/mnt/c` die Dateien des Windows-Benutzers.
- **Idee:** `ocbox setup` legt eine eigene WSL-Distro an (`wsl --import`, ohne Admin-Rechte), in der eine Docker Engine mit gVisor (`runsc`) als Runtime läuft. Der Sandbox-Container startet mit `--runtime runsc` und spricht dann mit dem gVisor-Kernel im Userspace statt direkt mit dem gemeinsamen Linux-Kernel. Proxy, Fetcher und LLM-Gateway laufen mit der normalen Runtime. `ocbox.exe` ruft Docker wie bei Projekten in WSL-Ordnern über `wsl.exe -d <distro> --exec docker` auf.
- **Preis:**
  - eine zweite Docker Engine mit eigenen Images, die samt Distro und gVisor aktuell gehalten werden muss,
  - Projekte unter `C:\` nur über `/mnt/c`, dazu die langsameren Dateizugriffe von gVisor,
  - Projekte in anderen WSL-Distros sind aus der eigenen Distro nicht direkt erreichbar,
  - Firmenrichtlinien können eigene Distros verbieten.
- **Zu klären:** ob OpenCode, Playwright und die Dateizugriffe unter gVisor in WSL2 laufen. Vor jedem Umbau ein Handversuch.
- **Bewertung:** Zurückgestellt. Der Gewinn ist gering, solange die VM-Grenze von Docker Desktop als zweite Schicht genügt.

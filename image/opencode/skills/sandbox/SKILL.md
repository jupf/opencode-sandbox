---
name: sandbox
description: How this OpenCode sandbox works (network, proxy allowlist, web tools with approval on the host, per-project home, limits) and how the user operates it with the `ocbox` command line tool on the host. Load it when the user asks how to use the sandbox or `ocbox`, when a download or command fails because of the network (403, timeouts, a TLS handshake that breaks off), when a web tool says DENIED, NO_ANSWER or BLOCKED, or before suggesting anything that needs Docker, ports or other network access.
---

# Die OpenCode-Sandbox und `ocbox`

Du läufst in einem Docker-Container, den der Nutzer auf seinem Rechner mit `ocbox` startet. `ocbox` läuft **auf dem Host**, nicht bei dir: Du kannst `ocbox`-Kommandos nicht selbst ausführen. Nenne dem Nutzer das passende Kommando und sag, in welchem Ordner er es aufrufen soll (meist im Projektordner).

## Was du in der Sandbox hast

- **Dateien:** Nur der Ordner, in dem `ocbox` gestartet wurde, ist eingehängt. Unter Linux hat er im Container denselben Pfad wie auf dem Host. Bei `ocbox.exe` unter Windows wird aus `C:\x\y` der Pfad `/c/x/y`. Das Projekt ist die Git-Wurzel, sonst der gestartete Ordner.
- **Schreibschutz:** Das Root-Dateisystem ist read-only. Schreibbar sind der Projektordner, `/home/dev` (dein Home) und `/tmp` (geht beim Ende der Session verloren). `.git/hooks`, `.git/config`, `.git/commondir`, der Ordner aus `core.hooksPath` (z.B. `.husky/_`) und `.sandbox/` sind read-only, `.git` lässt sich nicht umbenennen oder ersetzen (auch nicht in Unterordnern und Submodulen). Die `.git`-Datei im Checkout eines Submoduls oder Worktrees ist read-only, und Ordner, die ein Repo oder Submodul enthalten, lassen sich nicht umbenennen oder löschen („Device or resource busy“): Bitte den Nutzer, das auf dem Host zu tun. Bindet die Git-Konfiguration eine Datei im Projektordner ein (`include.path`, z.B. eine `.gitconfig` im Repo), ist auch diese Datei read-only, und ein Branch-Wechsel, der sie ändern würde, scheitert. Lass keinen Rebase, Cherry-Pick oder Revert unfertig liegen, `ocbox` warnt den Nutzer sonst am Ende der Session. Legst du ein neues Git-Repo an, warnt `ocbox` den Nutzer am Ende der Session davor: Sag ihm vorher, dass und warum du es angelegt hast. Nur `.sandbox/draft/` ist schreibbar, siehe Skill `sandbox-image`. Hat der Nutzer `OCBOX_EDITOR_READONLY=1` gesetzt, sind auch `.vscode/` und `.idea/` im Projektordner read-only: Zeig ihm dann die Änderung, die er dort selbst eintragen soll. Legst du einen dieser Ordner neu an, warnt `ocbox` den Nutzer am Ende der Session.
- **Home pro Projekt:** `/home/dev` bleibt zwischen den Sessions erhalten, aber getrennt pro Projekt: Caches, `~/.local`, die OpenCode-Datenbank. Ein Paket, das ein anderes Projekt schon geladen hat, ist hier nicht da.
- **Werkzeuge:** git, ripgrep, fd, jq, make, build-essential, Python 3 mit pip, venv und `uv`, `psql`, `sqlcmd`. Das ist die Variante `base`. Je nach Variante kommen dazu: `node` (Node.js LTS, npm, pnpm, yarn), `java` (JDK 21, Maven, Gradle über den Wrapper), `dotnet` (.NET SDK), `full` (Node, Java und .NET) oder `browser` (Node.js, Chromium und die Browser-Tools `browser_*`, siehe Skill `sandbox-browser`). Prüfe mit `command -v`, was da ist.
- **Python:** Nimm ein venv oder `uv`. Ein einfaches `pip install` landet in `~/.local`. `uv` lädt keine Python-Interpreter herunter. Eine andere Python-Version braucht ein Projekt-Image.
- **Kein Docker, keine Ports:** In der Sandbox gibt es keinen Docker-Socket und keine Privilegien (`--cap-drop ALL`, kein sudo, kein apt-get). Ports der Sandbox lassen sich nicht zum Host durchreichen. Ein Dev-Server in der Sandbox ist vom Browser des Nutzers aus nicht erreichbar. Testen kannst du ihn selbst in der Variante `browser` (Skill `sandbox-browser`).
- Die Umgebungsvariable `SANDBOX=opencode` zeigt, dass du in der Sandbox bist.

## Netz

- **Programme** (curl, pip, npm, mvn, dotnet, git) gehen über einen Proxy mit Allowlist. Auch Paket-Registries wie PyPI, npm, Maven Central, Gradle und NuGet sind nur erreichbar, wenn der Nutzer sie für das Projekt freigegeben hat (`.sandbox/allowlist.txt` oder `ocbox allow <host>`). Was nicht auf der Liste steht, bekommt **403** vom Proxy. Der Proxy prüft bei HTTPS auch den Namen im TLS-Handshake: Passt er nicht zur Liste, fehlt er oder ist der Tunnel kein TLS, bricht die Verbindung beim Handshake ab (TLS-Fehler statt 403). Programme, die den Proxy ignorieren, kommen gar nicht raus, auch DNS nach außen gibt es nicht.
- Ein Eintrag ohne Port gilt nur für 80 und 443. Andere Ports müssen ausdrücklich freigegeben werden (`host:port`).
- **Ports vom Rechner des Nutzers:** Läuft etwas auf dem Rechner des Nutzers auf `localhost:<port>` (seine Dev-Version der App, ein Tunnel, ein MCP-Server), erreichst du es nur, wenn er den Port für das Projekt geholt hat: `ocbox forward <port>` auf dem Host, wirksam ab der nächsten Session. Dann liegt es in der Sandbox unter derselben Adresse `localhost:<port>`, ohne Proxy. Einen anderen Weg gibt es nicht: `host.docker.internal` lehnt der Proxy ab, auch `ocbox allow` nimmt den Namen nicht an. Den Port darfst du in der Sandbox nicht selbst belegen. Wird die Verbindung sofort wieder geschlossen (`curl`: „Empty reply from server“), läuft der Dienst auf seinem Rechner gerade nicht. Kommt „connection refused“, ist der Port nicht geholt: Frag den Nutzer (`ocbox forward` zeigt die Liste). Andere Ports seines Rechners erreichst du nicht.
- **Wenn etwas am Netz scheitert:** Bitte den Nutzer, `ocbox blocked` auszuführen. Das zeigt die abgewiesenen Hosts mit Port. Kennst du den Host schon (er steht in der Fehlermeldung), bitte direkt um `ocbox allow <host>`. Freigeben kann nur der Nutzer, mit `ocbox allow <host>` (nur dieses Projekt) oder `ocbox allow -g <host>` (alle Projekte). Braucht das Projekt dauerhaft bestimmte Hosts, kannst du sie als Entwurf in `.sandbox/draft/allowlist.txt` vorschlagen (Skill `sandbox-image`).
- **Web lesen und suchen** geht nur mit den Web-Tools `research_fetch` (eine öffentliche Seite per GET) und `research_search` (Websuche, nur vorhanden, wenn der Nutzer einen Suchanbieter eingetragen hat). Die eingebauten Tools `webfetch` und `websearch` sind abgeschaltet. Jeder Aufruf wartet, bis der Nutzer ihn **auf dem Host** freigibt, im Dialog oder mit `ocbox approvals` in einem zweiten Terminal. Private IPs, interne Netze und lokale Namen (`localhost`, `*.localhost`, `*.local`, `*.home.arpa`, `*.internal`) sind gesperrt, ohne Rückfrage beim Nutzer. Der Fetcher läuft in einem eigenen Container, sein `localhost` ist nicht das der Sandbox: Dienste auf `localhost` (eigene Dev-Server, mit `ocbox forward` geholte Ports) erreichst du mit `curl` oder dem Browser der Sandbox, nie mit `research_fetch`. Die Antworten:
  - `DENIED`: Der Nutzer hat abgelehnt. Nicht noch einmal versuchen, sondern nachfragen.
  - `NO_ANSWER`: Es kam keine Antwort. Das ist keine Ablehnung, du kannst es später erneut versuchen oder nachfragen.
  - `BLOCKED`: Die URL ist nicht zulässig (z.B. eine private IP) oder es warten zu viele Anfragen.
- Eine URL für `research_fetch` besteht nur aus druckbaren ASCII-Zeichen. Andere Zeichen schreibst du prozentkodiert (`%C3%B6` für ö), einen Hostnamen mit solchen Zeichen in der `xn--`-Form. Der Nutzer liest im Dialog genau das, was gesendet wird. Ein Suchbegriff darf in jeder Schrift stehen, aber keine unsichtbaren Zeichen enthalten.
- Frag sparsam und gezielt: Der Nutzer bestätigt jede Suche und jede URL. Ohne neue Frage liest du nur die Seiten, die eine erlaubte Suche geliefert hat (genau die URLs aus dem Ergebnis, 5 Minuten lang, nicht mit Query-String). Brauchst du mehrere Seiten, ruf sie zusammen ab: Der Nutzer sieht sie dann in einem Dialog.
- **Kein `research_search`?** Dann ist keine Websuche eingerichtet. Lies bekannte Seiten (offizielle Doku, Paket-Registry, Repository) direkt mit `research_fetch` oder bitte den Nutzer, einen Suchanbieter einzutragen (siehe `env` unten).

## `ocbox`-Kommandos (auf dem Host)

| Kommando | Zweck |
|---|---|
| `ocbox` | OpenCode im aktuellen Ordner starten |
| `ocbox -- <argumente>` | Alles dahinter geht an OpenCode: `ocbox -- -c` (weitermachen), `ocbox -- run "…"`, `ocbox -- run -m selfhosted/<modell> "…"`, `ocbox -- --help`. Alles vor `--` gehört `ocbox`: ein unbekanntes Wort oder eine unbekannte Option (`ocbox -c`) ist ein Fehler und startet keine Session |
| `ocbox --variant <variante>` | Eine andere Image-Variante für diesen einen Start, vor allen anderen Argumenten |
| `ocbox help <befehl>` | Einen Befehl im Einzelnen erklären, auch als `ocbox <befehl> --help`. `ocbox help warnings` erklärt die Warnungen von `ocbox` |
| `ocbox shell` | Bash in derselben Sandbox, z.B. zum Ausprobieren |
| `ocbox open <ordner>` | OpenCode in einem anderen Ordner starten (Windows: Kontextmenü „Open OpenCode sandbox here“) |
| `ocbox allow [-g] <host>[:port]` | Host für dieses Projekt (mit `-g` für alle) freigeben. Ohne Host bietet `ocbox allow` die zuletzt abgewiesenen Hosts des Projekts zur Auswahl an. `.example.com` schließt Subdomains ein, IPs und CIDR gehen auch. `localhost`, `host.docker.internal` und Loopback-Adressen nimmt es nicht an (für einen Port des Rechners gibt es nur `ocbox forward`), bei `.com`, einem großen Netz oder einem Namen ohne Punkt fragt es den Nutzer eigens: Bitte nur um einzelne Hosts, die das Projekt braucht |
| `ocbox disallow [-g] <host>` | Freigabe entfernen |
| `ocbox allowlist` | Globale Allowlist und die des Projekts anzeigen, eigene Einträge mit dem Tag, an dem sie dazukamen |
| `ocbox forward <port>` | Einen Port von `localhost` des Rechners in die Sandbox dieses Projekts holen (dort ebenfalls `localhost:<port>`), ab der nächsten Session. Ohne Port: Liste anzeigen |
| `ocbox unforward <port>` | Einen solchen Port wieder entfernen |
| `ocbox blocked [-a] [2h]` | Vom Proxy für dieses Projekt abgewiesene Hosts anzeigen (`-a`: alle Projekte), darunter die passenden `ocbox allow`-Zeilen. Erste Anlaufstelle, wenn ein Download hängt oder 403 kommt. Am Ende der Session zeigt `ocbox` dieselbe Liste von selbst |
| `ocbox log` / `ocbox fetchlog` | Proxy- bzw. Web-Tool-Log live mitlesen |
| `ocbox approvals` | Anfragen der Web-Tools im Terminal freigeben, wenn kein Dialog erscheint |
| `ocbox approvals test` | Einen Beispieldialog zeigen, es wird nichts abgerufen |
| `ocbox project` | Variante, Allowlist, Image und wartenden Entwurf des Projekts anzeigen |
| `ocbox project init [variante]` | `.sandbox/` mit Vorlagen für `Dockerfile`, `config` und `allowlist.txt` anlegen |
| `ocbox project apply` | Deinen Entwurf aus `.sandbox/draft/` übernehmen: zeigt die Änderungen, fragt einmal, baut das Image |
| `ocbox build --project` | Das Projekt-Image ohne Cache neu bauen |
| `ocbox build [variante…]` / `ocbox pull [variante]` | Sandbox-Images aus dem Repo bauen bzw. aus der Registry holen. `ocbox pull` ohne Variante holt Proxy, Fetcher, LLM-Gateway und alle lokal vorhandenen Varianten. `ocbox` fragt beim Start höchstens einmal am Tag selbst, ob es neuere Images holen soll |
| `ocbox update [--check]` | Das neueste Release von `ocbox` mit seinen Images installieren (`--check`: nur sagen, ob es eins gibt). Ein Release startet nur die Images seiner eigenen Version |
| `ocbox homes` / `ocbox homes rm <name>` | Die Homes der Projekte mit Größe anzeigen bzw. eins löschen (z.B. bei kaputten Caches), `ocbox homes rm --gone` löscht die Homes nicht mehr vorhandener Projekte |
| `ocbox casedir <ordner>` | Auf Windows-Laufwerken: leeren case-sensitiven Ordner anlegen, in den das Projekt geklont oder kopiert wird (dann führt `.GIT` nicht am Git-Schutz vorbei) |
| `ocbox doctor` | Prüfen, ob Isolation, Proxy, LLM-Server (erreichbar, Key angenommen) und Web-Tools funktionieren und ob es neuere Images gibt |
| `ocbox status` | Proxy, Fetcher, LLM-Gateway und die laufenden Sessions mit Projekt und wartenden Web-Anfragen anzeigen |
| `ocbox up` / `ocbox down` / `ocbox restart` | Proxy, Fetcher und LLM-Gateway starten, stoppen, neu starten. Nach geänderten Einstellungen oder Images macht `ocbox` das beim nächsten Start selbst, wenn keine Session läuft |
| `ocbox setup` / `ocbox uninstall` | Installieren, fehlende Config anlegen und nach den API-Keys (LLM-Server, Websuche) fragen bzw. die Installation entfernen (`--all`: auch Images, Homes, Config und Daten, nach Rückfrage) |
| `ocbox version` / `ocbox help` | Version von `ocbox` und der Images bzw. Übersicht |
| `ocbox completion bash\|zsh\|fish\|powershell` | Tab-Vervollständigung für die Shell des Benutzers (auf dem Host) |

## Einstellungen des Nutzers

Sie liegen unter `~/.config/opencode-sandbox/` (Windows: `%APPDATA%\opencode-sandbox\`). Du siehst sie nicht.

- `env`: `OCBOX_LLM_API_KEY` (der Key des LLM-Servers, er geht nur an das LLM-Gateway: in der Sandbox steht unter diesem Namen ein Token, das nur das Gateway annimmt und nur für diese Session gilt), für die Websuche `OCBOX_SEARCH_PROVIDER` (`tavily`, `brave`, `exa`, `kagi`) und `OCBOX_SEARCH_API_KEY`. Ohne Anbieter und Key gibt es das Tool `research_search` gar nicht. Eine Änderung wirkt beim nächsten Start von `ocbox`, bei laufenden Sessions nach `ocbox restart`.
- `settings`: `OCBOX_DEFAULT_VARIANT`, `OCBOX_MEMORY`, `OCBOX_CPUS`, `OCBOX_DOCKER_ARGS` (z.B. `-e FOO=bar`), `OCBOX_GITCONFIG` (`safe`, `full`, `none`: du siehst von der Git-Konfiguration des Nutzers normalerweise nur Name, E-Mail, Zeilenenden wie `core.autocrlf` und ähnlich harmlose Einstellungen), `OCBOX_GIT_SCAN`, `OCBOX_DIALOG_POSITION=0`, `OCBOX_DIALOG_KEYBOARD=1`, `OCBOX_DIALOG_BELL=0`, `OCBOX_UPDATE_CHECK=0`, `OCBOX_FETCH_SEARCH_RESULTS=0`, `OCBOX_REGISTRY`.
- `opencode.jsonc`: persönliche Agents, Commands, Permissions. Provider, Modelle und die Sicherheitsregeln stehen fest im Image und lassen sich dort nicht ändern.
- **Variante wählen:** pro Projekt `variant=java` in `.sandbox/config`, einmalig `ocbox --variant node`, sonst `OCBOX_DEFAULT_VARIANT`. Eine neue Variante gilt erst ab dem nächsten Start.

## Typische Antworten

- „npm/pip/mvn hängt oder gibt 403“: `ocbox blocked`, dann `ocbox allow <host>`. Den Befehl danach einfach erneut ausführen, ein Neustart ist nicht nötig.
- „Mir fehlt ein Werkzeug“: Prüfe zuerst, ob eine andere Variante reicht. Sonst ein Projekt-Image (Skill `sandbox-image`).
- „Ich sehe keinen Dialog, aber du wartest“: Der Dialog kann hinter einem Fenster liegen. `ocbox status` zeigt, bei welcher Session Anfragen warten. Nach 30 Sekunden läutet die Terminal-Glocke.
- „Der Dialog kommt nicht“: `ocbox approvals` in einem zweiten Terminal, `ocbox doctor` zeigt, wie freigegeben wird.
- „Der Dialog reagiert nicht auf Enter“: Das ist Absicht, er wird mit der Maus beantwortet, damit ein Enter für OpenCode nichts ablehnt. `OCBOX_DIALOG_KEYBOARD=1` in `settings` schaltet die Tastatur ein.
- „OpenCode erreicht das Modell nicht“: `ocbox doctor`, die Zeile `LLM server:` nennt den Grund und den Handgriff (meist der Key in `env` oder `ocbox restart`).
- „Git geht hier nicht“: Wurde `ocbox` in einem Unterordner des Repos gestartet, ist `.git` nicht eingehängt. In der Git-Wurzel starten.
- „Was bedeutet diese Meldung von `ocbox`?“: Die erste Zeile sagt, was los ist, darunter stehen eingerückt die betroffenen Pfade oder Hosts, die Zeile `do:` nennt den Handgriff. Steht darunter `why: ocbox help warnings`, erklärt diese Hilfeseite den Grund.
- „Modell wechseln“: `/models` in OpenCode, für einen einzelnen Auftrag `ocbox -- run -m selfhosted/<schlüssel> "…"`.

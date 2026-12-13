---
name: sandbox
description: How this OpenCode sandbox works (network, proxy allowlist, web tools with approval on the host, per-project home, limits) and how the user operates it with the `oc` command line tool on the host. Load it when the user asks how to use the sandbox or `oc`, when a download or command fails because of the network (403, timeouts), when a web tool says DENIED, NO_ANSWER or BLOCKED, or before suggesting anything that needs Docker, ports or other network access.
---

# Die OpenCode-Sandbox und `oc`

Du läufst in einem Docker-Container, den der Nutzer auf seinem Rechner mit `oc` startet. `oc` läuft **auf dem Host**, nicht bei dir: Du kannst `oc`-Kommandos nicht selbst ausführen. Nenne dem Nutzer das passende Kommando und sag, in welchem Ordner er es aufrufen soll (meist im Projektordner).

## Was du in der Sandbox hast

- **Dateien:** Nur der Ordner, in dem `oc` gestartet wurde, ist eingehängt. Unter Linux hat er im Container denselben Pfad wie auf dem Host. Bei `oc.exe` unter Windows wird aus `C:\x\y` der Pfad `/c/x/y`. Das Projekt ist die Git-Wurzel, sonst der gestartete Ordner.
- **Schreibschutz:** Das Root-Dateisystem ist read-only. Schreibbar sind der Projektordner, `/home/dev` (dein Home) und `/tmp` (geht beim Ende der Session verloren). `.git/hooks`, `.git/config`, `.git/commondir` und `.sandbox/` sind read-only, `.git` lässt sich nicht umbenennen oder ersetzen (auch nicht in Unterordnern und Submodulen). Lass keinen Rebase, Cherry-Pick oder Revert unfertig liegen, `oc` warnt den Nutzer sonst am Ende der Session. Legst du ein neues Git-Repo an, warnt `oc` den Nutzer am Ende der Session davor: Sag ihm vorher, dass und warum du es angelegt hast. Nur `.sandbox/draft/` ist schreibbar, siehe Skill `sandbox-image`.
- **Home pro Projekt:** `/home/dev` bleibt zwischen den Sessions erhalten, aber getrennt pro Projekt: Caches, `~/.local`, die OpenCode-Datenbank. Ein Paket, das ein anderes Projekt schon geladen hat, ist hier nicht da.
- **Werkzeuge:** git, ripgrep, fd, jq, make, build-essential, Python 3 mit pip, venv und `uv`, `psql`, `sqlcmd`. Das ist die Variante `base`. Je nach Variante kommen dazu: `node` (Node.js LTS, npm, pnpm, yarn), `java` (JDK 21, Maven, Gradle über den Wrapper), `dotnet` (.NET SDK), `full` (Node, Java und .NET) oder `browser` (Node.js, Chromium und die Browser-Tools `browser_*`, siehe Skill `sandbox-browser`). Prüfe mit `command -v`, was da ist.
- **Python:** Nimm ein venv oder `uv`. Ein einfaches `pip install` landet in `~/.local`. `uv` lädt keine Python-Interpreter herunter. Eine andere Python-Version braucht ein Projekt-Image.
- **Kein Docker, keine Ports:** In der Sandbox gibt es keinen Docker-Socket und keine Privilegien (`--cap-drop ALL`, kein sudo, kein apt-get). Ports lassen sich nicht zum Host durchreichen. Ein Dev-Server in der Sandbox ist vom Browser des Nutzers aus nicht erreichbar. Testen kannst du ihn selbst in der Variante `browser` (Skill `sandbox-browser`).
- Die Umgebungsvariable `SANDBOX=opencode` zeigt, dass du in der Sandbox bist.

## Netz

- **Programme** (curl, pip, npm, mvn, dotnet, git) gehen über einen Proxy mit Allowlist. Paket-Registries wie PyPI, npm, Maven Central, Gradle und NuGet stehen meist schon darauf. Was nicht darauf steht, bekommt **403** vom Proxy. Programme, die den Proxy ignorieren, kommen gar nicht raus, auch DNS nach außen gibt es nicht.
- Ein Eintrag ohne Port gilt nur für 80 und 443. Andere Ports müssen ausdrücklich freigegeben werden (`host:port`).
- **Wenn etwas am Netz scheitert:** Bitte den Nutzer, `oc blocked` auszuführen. Das zeigt die abgewiesenen Hosts mit Port. Freigeben kann nur der Nutzer, mit `oc allow <host>` (nur dieses Projekt) oder `oc allow -g <host>` (alle Projekte). Braucht das Projekt dauerhaft bestimmte Hosts, kannst du sie als Entwurf in `.sandbox/draft/allowlist.txt` vorschlagen (Skill `sandbox-image`).
- **Web lesen und suchen** geht nur mit den Web-Tools `research_fetch` (eine öffentliche Seite per GET) und `research_search` (Websuche, nur vorhanden, wenn der Nutzer einen Suchanbieter eingetragen hat). Die eingebauten Tools `webfetch` und `websearch` sind abgeschaltet. Jeder Aufruf wartet, bis der Nutzer ihn **auf dem Host** freigibt, im Dialog oder mit `oc approvals` in einem zweiten Terminal. Private IPs und interne Netze sind gesperrt. Die Antworten:
  - `DENIED`: Der Nutzer hat abgelehnt. Nicht noch einmal versuchen, sondern nachfragen.
  - `NO_ANSWER`: Es kam keine Antwort. Das ist keine Ablehnung, du kannst es später erneut versuchen oder nachfragen.
  - `BLOCKED`: Die URL ist nicht zulässig (z.B. eine private IP) oder es warten zu viele Anfragen.
- Frag sparsam und gezielt: Der Nutzer bestätigt jede Suche und jede URL. Ohne neue Frage liest du nur die Seiten, die eine erlaubte Suche geliefert hat (genau die URLs aus dem Ergebnis, etwa 30 Minuten lang, nicht mit Query-String). Brauchst du mehrere Seiten, ruf sie zusammen ab: Der Nutzer sieht sie dann in einem Dialog.
- **Kein `research_search`?** Dann ist keine Websuche eingerichtet. Lies bekannte Seiten (offizielle Doku, Paket-Registry, Repository) direkt mit `research_fetch` oder bitte den Nutzer, einen Suchanbieter einzutragen (siehe `env` unten).

## `oc`-Kommandos (auf dem Host)

| Kommando | Zweck |
|---|---|
| `oc` | OpenCode im aktuellen Ordner starten. Alle OpenCode-Argumente gehen durch, z.B. `oc -c` (weitermachen), `oc run "…"`, `oc -m selfhosted/<modell>` |
| `oc -- <argumente>` | Alles dahinter geht an OpenCode, auch ein Wort, das `oc` selbst kennt (`oc -- --help`). Ein Tippfehler in einem `oc`-Befehl startet keine Session, sondern fragt nach |
| `oc shell` | Bash in derselben Sandbox, z.B. zum Ausprobieren |
| `oc open <ordner>` | OpenCode in einem anderen Ordner starten (Windows: Kontextmenü „Open OpenCode sandbox here“) |
| `oc allow [-g] <host>[:port]` | Host für dieses Projekt (mit `-g` für alle) freigeben. `.example.com` schließt Subdomains ein, IPs und CIDR gehen auch |
| `oc disallow [-g] <host>` | Freigabe entfernen |
| `oc allowlist` | Globale Allowlist und die des Projekts anzeigen |
| `oc blocked [2h]` | Vom Proxy abgewiesene Hosts anzeigen, darunter die passenden `oc allow`-Zeilen. Erste Anlaufstelle, wenn ein Download hängt oder 403 kommt |
| `oc log` / `oc fetchlog` | Proxy- bzw. Web-Tool-Log live mitlesen |
| `oc approvals` | Anfragen der Web-Tools im Terminal freigeben, wenn kein Dialog erscheint |
| `oc approvals test` | Einen Beispieldialog zeigen, es wird nichts abgerufen |
| `oc project` | Variante, Allowlist, Image und wartenden Entwurf des Projekts anzeigen |
| `oc project init [variante]` | `.sandbox/` mit Vorlagen für `Dockerfile`, `config` und `allowlist.txt` anlegen |
| `oc project apply` | Deinen Entwurf aus `.sandbox/draft/` übernehmen: zeigt die Änderungen, fragt einmal, baut das Image |
| `oc build --project` | Das Projekt-Image ohne Cache neu bauen |
| `oc build [variante…]` / `oc pull [variante]` | Sandbox-Images aus dem Repo bauen bzw. aus der Registry holen. `oc pull` ohne Variante holt Proxy, Fetcher und alle lokal vorhandenen Varianten. `oc` fragt beim Start höchstens einmal am Tag selbst, ob es neuere Images holen soll |
| `oc homes` / `oc homes rm <name>` | Die Homes der Projekte mit Größe anzeigen bzw. eins löschen (z.B. bei kaputten Caches), `oc homes rm --gone` löscht die Homes nicht mehr vorhandener Projekte |
| `oc casedir <ordner>` | Auf Windows-Laufwerken: leeren case-sensitiven Ordner anlegen, in den das Projekt geklont oder kopiert wird (dann führt `.GIT` nicht am Git-Schutz vorbei) |
| `oc doctor` | Prüfen, ob Isolation, Proxy, LLM-Server (erreichbar, Key angenommen) und Web-Tools funktionieren und ob es neuere Images gibt |
| `oc up` / `oc down` / `oc status` | Proxy und Fetcher starten, stoppen, anzeigen |
| `oc setup` / `oc uninstall` | Installieren und fehlende Config anlegen bzw. die Installation entfernen |
| `oc version` / `oc help` | Version bzw. Übersicht |
| `oc completion bash\|zsh\|fish` | Tab-Vervollständigung für die Shell des Benutzers (auf dem Host) |

## Einstellungen des Nutzers

Sie liegen unter `~/.config/opencode-sandbox/` (Windows: `%APPDATA%\opencode-sandbox\`). Du siehst sie nicht.

- `env`: `OC_LLM_API_KEY`, für die Websuche `OC_SEARCH_PROVIDER` (`tavily`, `brave`, `exa`, `kagi`) und `OC_SEARCH_API_KEY`. Ohne Key gibt es das Tool `research_search` gar nicht. Danach `oc down && oc up`.
- `settings`: `OC_DEFAULT_VARIANT`, `OC_MEMORY`, `OC_CPUS`, `OC_DOCKER_ARGS` (z.B. `-e FOO=bar`), `OC_GITCONFIG` (`safe`, `full`, `none`: du siehst von der Git-Konfiguration des Nutzers normalerweise nur Name, E-Mail, Zeilenenden wie `core.autocrlf` und ähnlich harmlose Einstellungen), `OC_GIT_SCAN`, `OC_DIALOG_POSITION=0`, `OC_DIALOG_KEYBOARD=1`, `OC_UPDATE_CHECK=0`, `OC_FETCH_SEARCH_RESULTS=0`, `OC_REGISTRY`.
- `opencode.jsonc`: persönliche Agents, Commands, Permissions. Provider, Modelle und die Sicherheitsregeln stehen fest im Image und lassen sich dort nicht ändern.
- **Variante wählen:** pro Projekt `variant=java` in `.sandbox/config`, einmalig `OC_VARIANT=node oc`, sonst `OC_DEFAULT_VARIANT`. Eine neue Variante gilt erst ab dem nächsten Start.

## Typische Antworten

- „npm/pip/mvn hängt oder gibt 403“: `oc blocked`, dann `oc allow <host>`. Den Befehl danach einfach erneut ausführen, ein Neustart ist nicht nötig.
- „Mir fehlt ein Werkzeug“: Prüfe zuerst, ob eine andere Variante reicht. Sonst ein Projekt-Image (Skill `sandbox-image`).
- „Der Dialog kommt nicht“: `oc approvals` in einem zweiten Terminal, `oc doctor` zeigt, wie freigegeben wird.
- „Der Dialog reagiert nicht auf Enter“: Das ist Absicht, er wird mit der Maus beantwortet, damit ein Enter für OpenCode nichts ablehnt. `OC_DIALOG_KEYBOARD=1` in `settings` schaltet die Tastatur ein.
- „OpenCode erreicht das Modell nicht“: `oc doctor`, die Zeile `LLM server:` nennt den Grund und den Handgriff (meist `oc allow -g <host>[:port]` oder der Key in `env`).
- „Git geht hier nicht“: Wurde `oc` in einem Unterordner des Repos gestartet, ist `.git` nicht eingehängt. In der Git-Wurzel starten.
- „Modell wechseln“: `/models` in OpenCode oder `oc -m selfhosted/<schlüssel>`.

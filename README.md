# opencode-sandbox

[OpenCode](https://opencode.ai) 2 in einem Docker-Container. Gemountet wird nur das aktuelle Projektverzeichnis, und ins Netz geht es ausschließlich über einen Allowlist-Proxy. Gedacht für Teams, die OpenCode mit einem **selbst gehosteten LLM** nutzen (vLLM, SGLang, Ollama, llama.cpp, LiteLLM, …) und den Agenten trotzdem nicht frei aufs Dateisystem und ins Netz lassen wollen.

Status: Prototyp. Getestet unter Linux mit Docker 29, siehe [Was getestet ist](#was-getestet-ist-docker-29-linux).

```
WSL2 / Linux
 └─ oc  (Wrapper, Go-Binary)
     └─ docker run opencode-sandbox:<variante>          Netz: oc-internal (internal, keine Route raus)
          ├─ <projekt>        ← nur $PWD, read-write (gleicher Pfad wie auf dem Host)
          │   ├─ .git/hooks   ← read-only
          │   └─ .git/config  ← read-only
          ├─ /home/dev        ← persistentes Sandbox-Home (OpenCode-State, npm/m2/nuget-Caches)
          └─ /etc/opencode    ← Managed Config (nicht überschreibbar)

 oc-proxy  (Squid)   oc-internal + oc-egress   Allowlist: LLM-Server, Paket-Registries, Doku-Seiten
 oc-fetch  (MCP)     oc-internal + oc-egress   Recherche (Abruf + Websuche), jede Anfrage mit Freigabe auf dem Host
```

## Installation im Team

Die Idee: Eine Person (oder die CI) baut Images und Binary mit den Team-Einstellungen (LLM-URL, Firmen-CA, Allowlist) und veröffentlicht sie. Alle anderen installieren mit einem Befehl.

Voraussetzungen:

| Was | Wofür | Installation (Debian/Ubuntu, auch WSL) |
|---|---|---|
| Docker | Pflicht. Docker Engine unter Linux, oder Docker Desktop mit aktivierter WSL-Integration und dann **in der WSL** | – |
| `curl` | Pflicht für den Installer | `sudo apt install curl` |
| `zenity` | Empfohlen: Freigabe-Dialog für `research_fetch`/`research_search`. Ohne zenity gibt man mit `oc approvals` in einem zweiten Terminal frei | `sudo apt install zenity` |
| `xdotool` | Optional: Der Dialog öffnet sich dort, wo man ihn zuletzt hingeschoben hat | `sudo apt install xdotool` |
| WSLg | Unter WSL für den Dialog. Bei WSL2 unter Windows 11 bzw. mit dem Store-WSL standardmäßig dabei, Test: `echo $WAYLAND_DISPLAY` | `wsl --update` |
| Go ≥ 1.25 | Nur zum Bauen aus dem Repo, sonst geht es auch per Docker (`make docker-build`) | – |

Kurz: `sudo apt install curl zenity xdotool`.

```bash
curl -fsSL https://files.example.internal/opencode-sandbox/install.sh | bash
```

Das Skript:
- prüft Linux/WSL, CPU-Architektur und ob Docker erreichbar ist
- lädt `oc`, prüft die SHA256-Checksumme und legt es nach `~/.local/bin`
- legt die Config unter `~/.config/opencode-sandbox/` an (überschreibt nichts)
- zieht die Sandbox-Images aus der Registry, deren Adresse beim CI-Build ins Binary eingebaut wurde

Danach den API-Key in `~/.config/opencode-sandbox/env` eintragen, `oc doctor` ausführen und im Projekt `oc` starten. **Updates** bekommt man, indem man denselben Befehl noch einmal ausführt. Images aktualisiert `oc pull`.

Wer Skripte nicht ungelesen ausführen will:

```bash
curl -fsSLO https://files.example.internal/opencode-sandbox/install.sh
```

```bash
less install.sh && bash install.sh
```

Das Skript läuft erst los, wenn es komplett heruntergeladen ist. Bricht die Verbindung ab, wird kein halbes Skript ausgeführt.

### Veröffentlichen per CI

In `ci/` liegen drei Beispiele, die dasselbe tun: `oc` testen und bauen, die Images bauen und pushen, Binary und Installer veröffentlichen.

| Beispiel | Images | Binary + `install.sh` | Installation |
|---|---|---|---|
| `ci/github-actions.example.yml` | ghcr.io | GitHub Release | `curl -fsSL https://github.com/<owner>/<repo>/releases/latest/download/install.sh \| bash` |
| `ci/gitlab-ci.example.yml` | beliebige Registry (GitLab, Harbor, Nexus, Artifactory, …) | Datei-Ablage per HTTP PUT (z.B. Nexus Raw, Artifactory Generic) | `curl -fsSL <FILES_URL>/opencode-sandbox/install.sh \| bash` |
| `ci/Jenkinsfile.example` | wie GitLab, mit Smoke-Test | wie GitLab | wie GitLab |

Dabei passiert:
- Die Binaries `oc-linux-amd64` und `oc-linux-arm64` plus `SHA256SUMS` werden veröffentlicht (`…/oc/<version>/` und `…/oc/latest/`).
- In `install.sh` wird die Download-URL eingesetzt (Platzhalter `__OC_DOWNLOAD_URL__`).
- Die Registry-Adresse kommt als `OC_DEFAULT_REGISTRY` ins Binary, `oc pull` braucht also keine Settings.
- LLM-URL, CA und Team-Hosts für die Allowlist kommen aus CI-Variablen bzw. Secrets in die Images.

Die Datei-Ablage sollte ohne Login lesbar sein, sonst funktioniert der `curl`-Befehl nicht. Die Registry darf einen Login verlangen, dann `docker login <registry>` vor `oc pull`.

Raw-URLs aus einem privaten Git-Repo (GitHub, GitLab) liefern ohne Token eine Login-Seite statt des Skripts. Deshalb veröffentlichen die Beispiele den Installer als Datei. Ohne CI geht es auch von Hand: `make dist`, `dist/*` irgendwo ablegen und den Installer mit `OC_DOWNLOAD_URL=<url> bash install.sh` starten.

**Achtung bei öffentlichen Registries:** Die Images enthalten die LLM-URL und die Allowlist des Teams. Für interne Setups die Pakete privat halten oder eine eigene Registry nehmen.

## Entwicklung (Repo-Checkout)

```bash
git clone <repo> ~/opencode-sandbox && ~/opencode-sandbox/install.sh
```

Aus einem Checkout heraus baut `install.sh` das Binary selbst, mit lokalem Go oder in einem `golang`-Container. Außerdem trägt es `OC_REPO` in die Settings ein, damit `oc build` den Checkout findet. Danach:

- `~/.config/opencode-sandbox/settings` → `OC_LLM_BASE_URL` (OpenAI-kompatibler Endpoint, z.B. `https://llm.example.internal/v1`) für lokale Builds
- `~/.config/opencode-sandbox/env` → `OC_LLM_API_KEY` und optional `TAVILY_API_KEY` für die Websuche. Der Tavily-Key landet nur im Fetcher-Container, nicht in der Sandbox.
- `~/.config/opencode-sandbox/opencode.jsonc` → nur persönliche bzw. Team-Einstellungen (Agents, Commands, Permissions). Provider und Modelle sind im Image festgelegt.

```bash
oc allow llm.example.internal
```

```bash
oc build full
```

Firmen-CA (nur nötig bei TLS-Inspection durch Firewall/Proxy oder internen Zertifikaten): die Root-CA als `*.crt` nach `image/certs/` legen, **bevor** gebaut wird. `oc build` kopiert sie auch nach `fetch/certs/`.

Modell-IDs stehen in `image/opencode/managed.jsonc`. Die Modell-ID muss zu dem passen, was der Server unter `/v1/models` liefert.

Danach im Projekt starten:

```bash
cd ~/projekte/mein-projekt && oc
```

## Befehle

| Befehl | Zweck |
|---|---|
| `oc` / `oc run "…"` / `oc -c` | OpenCode im aktuellen Verzeichnis (alle OpenCode-Argumente gehen durch) |
| `oc shell` | Bash in derselben Sandbox (Debugging, Builds ausprobieren) |
| `oc allow <host>` | Host freigeben (`.example.com` = inkl. Subdomains, IP/CIDR geht auch) |
| `oc disallow <host>` | Freigabe wieder entfernen |
| `oc blocked [2h]` | Welche Hosts hat der Proxy abgewiesen? Erste Anlaufstelle, wenn z.B. ein Build hängt |
| `oc allowlist` | effektive Allowlist anzeigen |
| `oc log` / `oc fetchlog` | Proxy- bzw. Recherche-Log live mitlesen |
| `oc approvals` | `research_fetch`/`research_search` in diesem Terminal freigeben (statt im Dialog, siehe [Freigabe auf dem Host](#freigabe-auf-dem-host)) |
| `oc doctor` | Isolation prüfen (direkter Zugriff, DNS, Proxy, Fetcher) |
| `oc version` | Version des Wrappers |
| `oc up` / `oc down` / `oc status` | Proxy und Fetcher verwalten |

**Varianten**: `base`, `node`, `java` (JDK 21, Maven, Gradle per Wrapper), `dotnet` (.NET 10) und `full` (alles). Jede Variante enthält außerdem Python, `psql` und `sqlcmd`.

**Python** ist in allen Varianten dabei: Python 3.13 aus Debian, `python`/`python3`, `pip`, `venv`, [`uv`](https://docs.astral.sh/uv/), dazu `build-essential` und `python3-dev` für native Pakete. PyPI steht auf der Allowlist.
- Projekte nutzen am besten ein venv oder `uv` (`uv venv`, `uv pip install`, `uv run`).
- Ein einfaches `pip install x` scheitert nicht an PEP 668, sondern installiert nach `~/.local` im persistenten Sandbox-Home (`PIP_BREAK_SYSTEM_PACKAGES=1`). Das System-Python bleibt unverändert, das Root-Dateisystem ist ohnehin read-only. Was dort landet, sehen aber alle Projekte.
- `uv` lädt keine eigenen Python-Interpreter herunter (`UV_PYTHON_DOWNLOADS=never`), dafür müsste GitHub auf die Allowlist. Andere Python-Versionen kommen deshalb nur über ein eigenes Image.

So wählt `oc` die Variante:

- **Standard**: `OC_DEFAULT_VARIANT` in `settings`
- **Pro Projekt**: Datei `.opencode/sandbox` mit der Zeile `variant=java`
- **Einmalig**: `OC_VARIANT=node oc`

Dev-Server-Port zum Host durchreichen, z.B. so:

```bash
OC_DOCKER_ARGS="-p 127.0.0.1:3000:3000" oc
```

## Provider-, Modell- und `--auto`-Vorgaben

Provider, Modelle, Web-Tools und die netzwerkrelevanten Regeln stehen in der **Managed Config** des Images (`image/opencode/managed.jsonc` → `/etc/opencode/opencode.jsonc`). Die URL des LLM-Servers wird beim Build eingesetzt (`--build-arg LLM_BASE_URL=…`). `{env:…}`-Platzhalter sind in Managed Config nicht vorgesehen.

Policies sind harte allow/deny-Regeln, die letzte passende gewinnt. Policies aus der Managed Config werden zuletzt ausgewertet, ein `allow` in User- oder Projekt-Config hebt ein `deny` von dort also nicht auf. Getestet mit 2.5.0:

| Was | Wie | Ergebnis |
|---|---|---|
| Nur der eigene Provider | `provider.use`: `deny *`, dann `allow selfhosted` | ✅ Provider aus User-Config (`evil`) sind nicht sichtbar, `-m evil/m` gibt „Model unavailable“. Free-/Zen-Modelle sind weg. |
| LLM-URL umbiegen | User-Config setzt `providers.selfhosted.settings.baseURL` | ✅ Die Managed Config gewinnt, es kommt kein Request beim fremden Server an. |
| Policy per User/Projekt aushebeln | `allow` in `~/.config/…` und `opencode.json` im Projekt | ✅ Wirkt nicht. |
| **Nur bestimmte Modelle** | `provider.use` mit `selfhosted/modell` | ❌ Keine Wirkung, die Resource ist nur die Provider-ID. User- **und Projekt**-Config können dem Provider `selfhosted` weitere `models` hinzufügen. |
| Eingebaute Web-Tools aus | `tool.use` deny `webfetch:*`, `websearch.use` deny `*` | Ersetzt durch `research_fetch`/`research_search`, die auf dem Host freigegeben werden, unabhängig von `--auto`. *(Noch nicht mit OpenCode getestet.)* |
| `--auto` ganz abschalten | `experimental.tool.auto` deny `*` | ⚠️ Das schaltet nicht das Flag ab, sondern lässt *jedes* Shell-Kommando fragen, auch ohne `--auto`. Damit ist die Autonomie in der Sandbox weg, deshalb ist es nicht aktiv. |

**Modelle begrenzen**: Weil die `baseURL` fest ist, können zusätzliche Modell-Einträge nur gegen den eigenen Server laufen. Die tatsächliche Modell-Allowlist ist also das, was der Server ausliefert. Sollen auf einem Server mehr Modelle laufen, als OpenCode nutzen darf, gehört die Begrenzung auf die Serverseite, z.B. ein Gateway wie LiteLLM mit API-Keys, die auf bestimmte Modelle beschränkt sind. Mit `OPENCODE_DISABLE_PROJECT_CONFIG=1` lassen sich Projekt-Configs ganz abschalten, dann kann auch kein Repo Modelle eintragen. Das kostet aber projektspezifische Agents und Commands und ist deshalb nicht aktiv.

Außerdem gesetzt: `experimental.permission.save` deny, d.h. kein „Allow always“, jede URL wird einzeln bestätigt. Dazu `integration.use opencode` deny. Das „Allow always“-Verhalten habe ich nicht interaktiv in der TUI getestet.

## Netzwerk-Konzept

Die Sperre und die Recherche lösen wir in drei Stufen:

1. **Feste Allowlist** im Proxy-Image (`proxy/allowlist.d/`), zentral im Repo gepflegt. Sie ist für **Programme** im Container da: Paket-Registries und einige Doku-Seiten, im Team-Build zusätzlich LLM-Server und Repository-Manager.
2. **Freigaben zur Laufzeit** über `oc allow <host>`. Das macht der Mensch auf dem Host. Der Agent kann die Allowlist nicht ändern, sie liegt read-only im Proxy.
3. **Recherche als Werkzeug statt Netzzugang**: Der MCP-Server `oc-fetch` ist der einzige Weg des Agenten ins Web. Die eingebauten Tools `webfetch` und `websearch` sind per Policy abgeschaltet.
   - `research_fetch` liest beliebige *öffentliche* Seiten, `research_search` sucht über die Tavily-API. Der Tavily-Key steht nur im Fetcher-Container (`oc` teilt die env-Datei auf), `api.tavily.com` steht nicht auf der Proxy-Allowlist. So kann der Agent die Such-API, die mit ihrem Extract-Endpoint auch beliebige URLs abruft, nicht am Fetcher vorbei nutzen.
   - Nur GET, keine eigenen Header oder Bodies, keine privaten IPs (keine internen Netze, keine Metadata-Endpoints), mit Größen- und Zeitlimit. Verbunden wird mit genau der geprüften IP (kein DNS-Rebinding).
   - Jeder Abruf und jede Suche muss **auf dem Host** freigegeben werden, siehe unten. Die Prüfung sitzt im Fetcher selbst, nicht in OpenCode. Ausnahme: Abrufe von Hosts auf der Proxy-Allowlist laufen ohne Dialog durch, weil die Sandbox sie per `curl` ohnehin erreicht. Abschalten mit `OC_FETCH_TRUST_ALLOWLIST=0` in `settings`. Suchen fragen immer.
   - So kann der Agent eine API-Doku lesen, aber per `curl` weder Code wegschicken noch beliebige Binaries holen.

### Freigabe auf dem Host

Der Fetcher ist aus der Sandbox über `http://oc-fetch:8000/mcp` erreichbar, sonst könnte OpenCode ihn nicht nutzen. Eine Rückfrage nur in OpenCode wäre deshalb keine Sperre: Das Shell-Tool (oder ein `postinstall`-Skript) könnte den Endpoint direkt per `curl` aufrufen. Deshalb fragt der Fetcher selbst, und zwar den Menschen auf dem Host:

- Vor jedem Abruf, noch **vor der DNS-Auflösung**, schickt der Fetcher die URL an `oc` auf dem Host (bei einer Suche den Suchbegriff). Die DNS-Auflösung kommt bewusst danach, sonst könnte schon ein Lookup von `<daten>.angreifer.example` Daten verraten.
- Der Weg dorthin: `oc` startet `docker exec -i oc-fetch python /app/approve_bridge.py`. Das Skript verbindet stdin/stdout mit einem Unix-Socket im `/tmp` des Fetcher-Containers. Das kann nur, wer Docker auf dem Host bedienen darf. Die Sandbox hat weder den Docker-Socket noch Zugriff auf dieses `/tmp`.
- `oc` zeigt einen **zenity-Dialog** (unter WSL über WSLg, `sudo apt install zenity`) mit Projekt, Host und vollständiger URL bzw. dem Suchbegriff. Die Art der Anfrage („Read a web page“ / „Search the web“) steht als Fenstertitel groß und fett oben im Dialog (und in der Taskleiste). Werte aus der Sandbox werden für die Pango-Formatierung escaped, können also selbst nichts formatieren. Das Projekt ermittelt `oc` aus der IP der anfragenden Sandbox (Label `oc-sandbox-project` am Session-Container). Standard-Button ist „Deny“. Mit `xdotool` (`sudo apt install xdotool`) öffnet sich der Dialog dort, wo man ihn zuletzt hingeschoben hat. `oc` startet ihn dann über X11 (XWayland, bei WSLg dabei) und merkt sich die Position in `~/.local/share/opencode-sandbox/run/dialog-position`. Unter reinem Wayland darf eine App ihre Fensterposition weder lesen noch setzen, ohne `xdotool` platziert deshalb WSLg den Dialog. Mit 125 % Windows-Skalierung unter WSLg getestet: scharf. Ab 200 % können X11-Fenster unscharf wirken (XWayland wird hochskaliert, nicht getestet). Dann hilft `GDK_SCALE=2` in der Shell-Umgebung, oder man schaltet den Modus mit `OC_DIALOG_POSITION=0` in `settings` ab. Leitet eine Seite auf einen anderen Host weiter, wird erneut gefragt.
- Ohne Dialog (kein zenity, kein WSLg) gibt man in einem zweiten Terminal mit `oc approvals` frei. Laufen mehrere `oc`-Prozesse, fragt der Fetcher den zuletzt verbundenen, `oc approvals` übernimmt also, solange es läuft.
- **Warten statt ablehnen**, wie bei den Rückfragen in OpenCode selbst: Eine Anfrage wartet, bis jemand antwortet. Das gilt auch, wenn gerade kein `oc` läuft (sie wartet dann, bis eins startet), und hinter einer schon offenen Frage (es kommt immer nur ein Dialog). Wer kurz weg ist, findet den Dialog bei der Rückkehr vor, und der Agent hat nicht in der Zwischenzeit aufgegeben.
- Erst nach 11 Stunden (knapp unter dem 12-Stunden-Tool-Timeout von OpenCode, `APPROVE_TIMEOUT` im Fetcher) gibt der Fetcher auf und schließt den Dialog. Der Agent bekommt dann eine eigene Meldung: `NO_ANSWER` („Nutzer war nicht da, keine Ablehnung, später erneut versuchen oder nachfragen“). Ein Klick auf „Deny“ ergibt dagegen `DENIED` („nicht erneut versuchen“), unzulässige URLs ergeben `BLOCKED`.
- Bricht OpenCode den Aufruf ab, verschwindet der Dialog ebenfalls. Jede Entscheidung steht im Log (`oc fetchlog`), `oc doctor` zeigt, wie freigegeben wird.
- In OpenCode selbst fragen `research_fetch` und `research_search` nicht noch einmal (`allow` in der Managed Config), damit man nicht doppelt bestätigt.
- Es werden keine Windows-Prozesse (PowerShell o.ä.) gestartet.

`curl`, `pip` und Co. landen im Shell-Tool am Proxy. Was nicht auf der Liste steht, wird mit 403 abgewiesen, und `oc blocked` zeigt, was gefehlt hat. Programme, die den Proxy ignorieren, kommen gar nicht raus, denn das Netz `oc-internal` hat keine Route nach außen und keine externe DNS-Auflösung.

Java ignoriert `HTTPS_PROXY`. Deshalb sind Proxy und CA direkt in `net.properties`, die Maven-`settings.xml` und den JDK-Truststore eingebaut.

## Was getestet ist (Docker 29, Linux)

- Direkter Zugriff und externe DNS-Auflösung aus der Sandbox sind blockiert. Über den Proxy kommt man nur auf Allowlist-Hosts.
- OpenCode 2.5.0 spricht über den Proxy mit einem OpenAI-kompatiblen Mock-Server. Der API-Key kommt aus der env-Datei, die TUI startet.
- `curl https://example.com` im Shell-Tool ergibt `CONNECT tunnel failed, response 403`.
- `research_fetch` erscheint als Tool. Ohne Freigabe wird es abgelehnt, auch wenn eine Projekt-`opencode.json` es erlauben will. *(Stand vor der Host-Freigabe, mit OpenCode 2.5.0.)*
- Host-Freigabe (Linux, Docker 29, ohne OpenCode): Ein direkter MCP-Aufruf per `curl` aus dem Netz `oc-internal` kommt nicht ohne Freigabe durch. Ohne laufendes `oc` wartet die Anfrage und wird beantwortet, sobald `oc approvals` startet. „n“ und „y“ werden korrekt umgesetzt, eine vorher getippte Eingabe gibt nichts frei. Ohne Antwort kommt nach `APPROVE_TIMEOUT` (im Test 6 s) `NO_ANSWER`, und der zenity-Dialog (Xvfb) bzw. die Terminal-Frage wird geschlossen. Der Dialog lehnt per Enter ab und gibt mit „Allow“ frei, der Exit-Code der Session kommt durch. Unit-Tests für den Fetcher prüfen u.a., dass vor der Freigabe kein DNS-Lookup passiert und die Verbindung an die geprüfte IP mit korrektem TLS-Hostnamen geht.
- `research_search` (ohne echten Tavily-Zugang): Die Suche erscheint im Dialog mit Suchbegriff und Projekt, nach „y“ geht der Aufruf an die API (im Test gegen einen lokalen Fake-Server mit Key-Header und gekappter Ergebniszahl), nach „n“ gar nicht. Ohne Key kommt `UNAVAILABLE`. Abrufe von Allowlist-Hosts laufen ohne Dialog durch, mit `OC_FETCH_TRUST_ALLOWLIST=0` wird gefragt. Die env-Datei wird so aufgeteilt, dass der Tavily-Key nicht in der Sandbox landet (Unit-Test).
- Der Fetcher blockiert `10.0.0.1`, `169.254.169.254` und `localhost`. Öffentliche Seiten kommen als Markdown zurück.
- Unter `full` laufen Node 24, npm, JDK 21, Maven (Download über den Proxy), .NET 10 (`dotnet new` und `build`), `psql` und `sqlcmd`.
- Schreibzugriffe auf `.git/hooks` und `.git/config` schlagen fehl, `git commit` funktioniert weiterhin.
- Der Go-Wrapper besteht dieselben Ende-zu-Ende-Tests: `init`, `build` (findet das Repo auch von außerhalb), `doctor`, `allow`/`disallow`/`blocked`, `run`, Sperren, Git-Schutz, Ablehnung von `$HOME`, TUI. Dazu kommen Unit-Tests (`make test`) und der Installer. Der One-Liner `curl … | bash` lief gegen eine nachgebaute Datei-Ablage (HTTP-Server) plus lokale Registry mit leerem Home: Download, Checksumme, `init`, `pull`, zweiter Lauf als Update, danach `oc doctor` mit den Registry-Images. Aus einem Checkout baut der Installer das Binary per Docker.

**Noch nicht getestet**: Docker Desktop unter Windows/WSL2 (zenity über WSLg nur mit 125 % Skalierung ausprobiert), die Host-Freigabe zusammen mit OpenCode in der TUI, die Policies gegen `webfetch`/`websearch` in OpenCode, eine echte Tavily-Suche, eine echte Firmen-CA mit TLS-Inspection, ein echter LLM-Server, die Websuche, die CI-Beispiele in echten Pipelines (nur gelintet), macOS.

## Bekannte Grenzen und offene Punkte

- **`--auto`** lässt sich als Flag nicht abschalten. Für den Weg ins Web spielt das keine Rolle: `research_fetch`/`research_search` werden auf dem Host freigegeben, `webfetch`/`websearch` sind aus.
- **Websuche** gibt es nur über Tavily. Andere Anbieter (Exa, Firecrawl, …) bräuchten je einen kleinen Adapter im Fetcher.
- **Modelle** lassen sich in OpenCode nicht per Policy begrenzen, nur Provider. Die Begrenzung muss am LLM-Server bzw. an einem Gateway passieren (siehe oben).
- **Was der Host später ausführt**: Hooks und `.git/config` sind geschützt. Bei `package.json`-Scripts, `Makefile`, `.vscode/tasks.json`, `.envrc` und `.husky/` hilft nur Review, bevor man sie auf dem Host ausführt. Wenn `core.hooksPath` auf ein Verzeichnis im Repo zeigt (Husky), mountet `oc` es read-only.
- **Paket-Registries** (npm, NuGet, PyPI, Maven Central) stehen direkt auf der Allowlist. Besser wäre es, sie über Proxy-Repos eines Repository-Managers (Nexus, Artifactory, …) laufen zu lassen. Dann steht nur dieser Host auf der Liste, und Supply-Chain-Regeln lassen sich zentral durchsetzen.
- **Gradle-Wrapper** lädt die Distribution über eine Weiterleitung von GitHub. Entweder per `oc allow` freigeben oder `distributionUrl` auf einen internen Mirror umbiegen.
- **LSP-Server**: OpenCode 2 nimmt den Config-Schlüssel `lsp` zwar an, startet aber keine Language-Server, bietet keine LSP-Tools und liefert keine LSP-Diagnosen. So steht es im v1→v2-Migrationsguide. Im Container nachgeprüft: Mit `"lsp": true` bzw. einem expliziten Server-Eintrag gibt es weder ein `lsp`-Tool noch Diagnosen nach einem Edit. Ein Einbau ins Image bringt deshalb nichts. Stattdessen nutzt der Agent die Compiler, Linter und Typechecker des Projekts (`tsc`, `eslint`, `mvn compile`, `gradle build`, `dotnet build`), die in den Image-Varianten vorhanden sind.
- **Das Sandbox-Home** wird von allen Projekten geteilt (Caches, Sessions). Ein Agent in Projekt A könnte also den npm- oder m2-Cache für Projekt B manipulieren, allerdings nur innerhalb der Sandbox.
- **Fetcher**: Über die URL selbst (Pfad, Query-String) lässt sich immer noch etwas exfiltrieren. Dagegen hilft nur, die URL im Dialog wirklich zu lesen, deshalb wird sie vollständig angezeigt (max. 2048 Zeichen, Hostnamen als Punycode).
- **Windows-Pfade** (`/mnt/c/...`) funktionieren, sind aber langsam. Projekte sollten im WSL-Dateisystem liegen.
- Docker Desktop ist ab 250 Mitarbeitern oder 10 Mio. Umsatz lizenzpflichtig. Alternative: Docker Engine direkt in der WSL.
- Der lokale Build nutzt den Legacy-Builder. Mit BuildKit (`docker buildx`, bei Docker Desktop Standard) werden nur die Stages der gewählten Variante gebaut.

## Der Wrapper (Go)

`oc` ist ein einzelnes, statisch gelinktes Go-Binary ohne Abhängigkeiten außer der Standardbibliothek. Es ruft die `docker`-CLI auf, deshalb gelten Docker-Desktop-Kontexte, `DOCKER_HOST` und Registry-Logins wie gewohnt. Die Config-Vorlagen stecken im Binary, `oc init` braucht also keinen Repo-Checkout.

Bauen ohne lokales Go:

```bash
make docker-build
```

Tests und Linter:

```bash
make docker-test
```

Release-Binaries für Linux amd64/arm64 inklusive `SHA256SUMS` landen in `dist/`:

```bash
make docker-dist
```

Mit lokalem Go gehen dieselben Ziele ohne `docker-`-Präfix: `make build`, `make test`, `make dist`.

**Plattformen:** Bisher wird nur Linux (inkl. WSL2) unterstützt. Alles Plattformspezifische steckt in `internal/oc/platform_linux.go`: Config-Pfade, die Abbildung Host-Pfad → Container-Pfad, die `--user`-Argumente und der Start von `docker`. Für Windows kommt später eine `platform_windows.go` dazu. Andere Plattformen kompilieren schon, `oc` verweigert dort aber den Start.

**Settings:** Die `settings`-Datei bleibt im Format `KEY=value` und wird geparst, nicht mehr ausgeführt. Unbekannte Schlüssel ergeben eine Warnung. Umgebungsvariablen (`OC_*`) haben Vorrang.

**Registry:** `OC_DEFAULT_REGISTRY` (Make-Variable, wird beim Bauen eingesetzt) legt fest, woher `oc pull` die Images holt. `OC_REGISTRY` in Settings oder Umgebung überschreibt das. `OC_REGISTRY=` (leer) schaltet auf lokal gebaute Images um.

## Ideen / nächste Schritte

### `oc update` (Selbst-Update)

Heute aktualisiert man `oc`, indem man den Installer erneut ausführt, und die Images mit `oc pull`. Ein eingebautes `oc update` würde beides zusammenfassen.

- **Download-URL im Binary:** Wie `OC_DEFAULT_REGISTRY` kommt eine Make-Variable `OC_DEFAULT_DOWNLOAD_URL` dazu, die die CI beim Bauen einsetzt und `OC_DOWNLOAD_URL` überschreiben kann. Die Registry-URL allein reicht nicht, denn das Binary liegt in der Datei-Ablage, nicht in der Docker-Registry.
- **Ablauf:**
  1. **Prüfen:** `…/oc/latest/SHA256SUMS` holen und mit dem Hash des laufenden Binarys vergleichen. Sind sie gleich, gibt es kein Update. Eine eigene Versionsdatei ist nicht nötig.
  2. **Binary tauschen:** `oc-linux-<arch>` laden, Checksumme prüfen, als temporäre Datei ins Installationsverzeichnis schreiben und per `rename` über das alte Binary legen. Das ist atomar und funktioniert unter Linux auch, während `oc` läuft.
  3. **Images:** `oc pull` für die verwendete Variante, dazu Proxy und Fetcher.
  4. **Infrastruktur:** Proxy und Fetcher nur neu starten, wenn sich ihr Image geändert hat. Laufende Sessions bleiben unberührt.
- **Optionen:** `oc update --check` (nur anzeigen) und `oc update --binary-only`.
- **Tests:** Gegen eine nachgebaute Datei-Ablage wie beim Installer, mit Fehlerfällen: falsche Checksumme, kein Netz, Installationsverzeichnis nicht beschreibbar.
- **Später möglich:**
  - Signaturen (minisign/cosign, öffentlicher Schlüssel im Binary). Heute kommen Binary und Checksumme vom selben Server.
  - Ein stiller Update-Hinweis höchstens einmal am Tag mit kurzem Timeout, damit eine hängende Datei-Ablage den Start nicht blockiert.
- **Aufwand:** etwa 150 Zeilen plus Tests. Der One-Liner bleibt für Neuinstallation und Reparatur.

### Eine Freigabe-Warteschlange pro Session

Heute gibt es im Fetcher **eine** Warteschlange für alle Sessions: Es ist immer nur ein Dialog offen, gefragt wird über das zuletzt gestartete `oc`. Weil Anfragen auf eine Antwort warten (bis zu 11 Stunden), blockiert ein liegengelassener Dialog aus Projekt A auch die Anfragen aus Projekt B.

- **Idee:** eine Warteschlange pro anfragender Sandbox (Schlüssel: Client-IP bzw. Session-Container). Jede Session bekommt ihren eigenen Dialog, mehrere Fenster gleichzeitig sind möglich, keine Session wartet auf eine andere.
- **Optional:** die Frage an das `oc` der eigenen Session schicken statt an das neueste. Dazu meldet sich jede Bridge mit ihrem Containernamen an. `oc approvals` bliebe der Fallback für alle.
- **Aufwand:** überschaubar, im Fetcher ein Lock pro Client statt eines globalen, im Host-Teil parallele Dialoge statt einer seriellen Abarbeitung.

## Repo-Struktur

```
cmd/oc/                      Wrapper (main)
internal/oc/                 Wrapper-Logik + Tests (platform_linux.go = Plattform-Teil)
Makefile                     build / test / dist (auch per docker-*)
install.sh                   Installer (curl | bash von der Datei-Ablage, oder Build aus dem Checkout)
image/                       Sandbox-Image (Varianten als Build-Targets)
  opencode/managed.jsonc     Managed Config → /etc/opencode/opencode.jsonc
  java/                      JDK-Truststore + Proxy, Maven settings.xml
  certs/                     Firmen-CA (*.crt, git-ignored)
proxy/                       Squid + Allowlist
fetch/                       Recherche-MCP-Server (Python) + Bridge für die Host-Freigabe, Unit-Tests
config/                      Vorlagen für ~/.config/opencode-sandbox/ (ins Binary eingebettet)
ci/github-actions.example.yml  Tests, Images → ghcr.io, oc + install.sh → GitHub Release
ci/gitlab-ci.example.yml     Tests, Images → Registry, oc + install.sh → Datei-Ablage (GitLab CI)
ci/Jenkinsfile.example       dasselbe als Jenkins-Pipeline (mit Smoke-Test)
LICENSE                      MIT
```

## Lizenz

[MIT](LICENSE)

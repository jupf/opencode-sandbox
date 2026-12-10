# Konzept

[← zurück zum README](../README.md)

Wie die Sandbox den Agenten einschränkt: Netz, Recherche mit Freigabe auf dem Host, die Vorgaben in der Managed Config und was (noch) nicht abgedeckt ist.

## Netzwerk-Konzept

Die Sperre und die Recherche lösen wir in drei Stufen:

1. **Feste Allowlist** im Proxy-Image (`proxy/allowlist.d/`), zentral im Repo gepflegt. Sie ist für **Programme** im Container da: Paket-Registries und einige Doku-Seiten, im Team-Build zusätzlich LLM-Server und Repository-Manager.
2. **Freigaben zur Laufzeit** über `oc allow <host>`. Das macht der Mensch auf dem Host. Der Agent kann die Allowlist nicht ändern, sie liegt read-only im Proxy.
3. **Recherche als Werkzeug statt Netzzugang**: Der MCP-Server `oc-fetch` ist der einzige Weg des Agenten ins Web. Die eingebauten Tools `webfetch` und `websearch` sind per Policy abgeschaltet.
   - `research_fetch` liest beliebige *öffentliche* Seiten, `research_search` sucht über die Tavily-API. Der Tavily-Key steht nur im Fetcher-Container (`oc` teilt die env-Datei auf), `api.tavily.com` steht nicht auf der Proxy-Allowlist. So kann der Agent die Such-API, die mit ihrem Extract-Endpoint auch beliebige URLs abruft, nicht am Fetcher vorbei nutzen.
   - Nur GET, keine eigenen Header oder Bodies, keine privaten IPs (keine internen Netze, keine Metadata-Endpoints), mit Größen- und Zeitlimit. Verbunden wird mit genau der geprüften IP (kein DNS-Rebinding).
   - Jeder Abruf und jede Suche muss **auf dem Host** freigegeben werden, siehe [Freigabe auf dem Host](#freigabe-auf-dem-host). Die Prüfung sitzt im Fetcher selbst, nicht in OpenCode. Das gilt auch für Hosts auf der Proxy-Allowlist: Der Fetcher geht nicht über den Proxy und würde dessen Port-Regeln nicht kennen, und „jeder Abruf wird bestätigt“ soll ohne Ausnahme stimmen.
   - So kann der Agent eine API-Doku lesen, aber per `curl` weder Code wegschicken noch beliebige Binaries holen.

### Freigabe auf dem Host

Der Fetcher ist aus der Sandbox über `http://oc-fetch:8000/mcp` erreichbar, sonst könnte OpenCode ihn nicht nutzen. Eine Rückfrage nur in OpenCode wäre deshalb keine Sperre: Das Shell-Tool (oder ein `postinstall`-Skript) könnte den Endpoint direkt per `curl` aufrufen. Deshalb fragt der Fetcher selbst, und zwar den Menschen auf dem Host:

- Vor jedem Abruf, noch **vor der DNS-Auflösung**, schickt der Fetcher die URL an `oc` auf dem Host (bei einer Suche den Suchbegriff). Die DNS-Auflösung kommt bewusst danach, sonst könnte schon ein Lookup von `<daten>.angreifer.example` Daten verraten.
- Der Weg dorthin: `oc` startet `docker exec -i oc-fetch python /app/approve_bridge.py`. Das Skript verbindet stdin/stdout mit einem Unix-Socket im `/tmp` des Fetcher-Containers. Das kann nur, wer Docker auf dem Host bedienen darf. Die Sandbox hat weder den Docker-Socket noch Zugriff auf dieses `/tmp`.
- `oc` zeigt einen **zenity-Dialog** (unter WSL über WSLg, `sudo apt install zenity`). Oben steht farbig die Art der Anfrage („READ A WEB PAGE“ blau, „SEARCH THE WEB“ lila), darunter groß der Projektname, dann Host bzw. Suchbegriff (groß), die vollständige URL und der Projektpfad. Warten weitere Anfragen, steht das darunter („2 more from this project, 1 from other projects waiting“). Der Fenstertitel (auch in der Taskleiste) nennt Art und Projekt. Werte aus der Sandbox werden für die Pango-Formatierung escaped, können also selbst nichts formatieren. Das Projekt ermittelt `oc` aus der IP der anfragenden Sandbox (Label `oc-sandbox-project` am Session-Container). Standard-Button ist „Deny“. Mit `xdotool` (`sudo apt install xdotool`) öffnet sich der Dialog dort, wo man ihn zuletzt hingeschoben hat. `oc` startet ihn dann über X11 (XWayland, bei WSLg dabei) und merkt sich die Position in `~/.local/share/opencode-sandbox/run/dialog-position`. Unter reinem Wayland darf eine App ihre Fensterposition weder lesen noch setzen, ohne `xdotool` platziert deshalb WSLg den Dialog. Mit 125 % Windows-Skalierung unter WSLg getestet: scharf. Ab 200 % können X11-Fenster unscharf wirken (XWayland wird hochskaliert, nicht getestet). Dann hilft `GDK_SCALE=2` in der Shell-Umgebung, oder man schaltet den Modus mit `OC_DIALOG_POSITION=0` in `settings` ab. Leitet eine Seite auf einen anderen Origin weiter (anderer Host, Port oder Schema, also auch https → http), wird erneut gefragt. Nur http → https auf demselben Host geht ohne neue Frage durch.
- Ohne Dialog (kein zenity, kein WSLg) gibt man in einem zweiten Terminal mit `oc approvals` frei. Laufen mehrere `oc`-Prozesse, fragt der Fetcher den zuletzt verbundenen, `oc approvals` übernimmt also, solange es läuft.
- **Warten statt ablehnen**, wie bei den Rückfragen in OpenCode selbst: Eine Anfrage wartet, bis jemand antwortet. Das gilt auch, wenn gerade kein `oc` läuft (sie wartet dann, bis eins startet), und hinter einer schon offenen Frage (es kommt immer nur ein Dialog). Wer kurz weg ist, findet den Dialog bei der Rückkehr vor, und der Agent hat nicht in der Zwischenzeit aufgegeben.
- **Reihenfolge:** Jede Session hat ihre eigene Warteschlange. Der Fetcher bleibt bei einer Session, solange sie weitere Anfragen hat, aber höchstens 3 hintereinander (`APPROVE_STREAK`), dann kommt die nächste Session mit wartenden Anfragen dran. So bleibt man im selben Kontext, und keine Session kann die anderen dauerhaft verdrängen. Pro Session warten höchstens 10 Anfragen (`APPROVE_MAX_WAITING`), weitere bekommen sofort `BLOCKED`.
- Erst nach 11 Stunden (knapp unter dem 12-Stunden-Tool-Timeout von OpenCode, `APPROVE_TIMEOUT` im Fetcher) gibt der Fetcher auf und schließt den Dialog. Der Agent bekommt dann eine eigene Meldung: `NO_ANSWER` („Nutzer war nicht da, keine Ablehnung, später erneut versuchen oder nachfragen“). Ein Klick auf „Deny“ ergibt dagegen `DENIED` („nicht erneut versuchen“), unzulässige URLs ergeben `BLOCKED`.
- Bricht OpenCode den Aufruf ab, verschwindet der Dialog ebenfalls. Jede Entscheidung steht im Log (`oc fetchlog`), `oc doctor` zeigt, wie freigegeben wird. URLs stehen dort ohne Query-Werte und Fragment (`?token=…`), dazu ein kurzer Hash der vollen URL, Suchbegriffe nur als Länge und Hash: Query-Strings tragen oft Tokens. Der Proxy loggt ebenfalls ohne Query (`strip_query_terms`), bei HTTPS ohnehin nur Host und Port. Die Logs von Proxy und Fetcher sind auf 3 × 10 MB begrenzt.
- In OpenCode selbst fragen `research_fetch` und `research_search` nicht noch einmal (`allow` in der Managed Config), damit man nicht doppelt bestätigt.
- Unter Linux/WSL werden keine Windows-Prozesse (PowerShell o.ä.) gestartet. Unter nativem Windows zeigt `oc.exe` den Dialog selbst, siehe [Windows](#windows).

`curl`, `pip` und Co. landen im Shell-Tool am Proxy. Was nicht auf der Liste steht, wird mit 403 abgewiesen, und `oc blocked` zeigt, was gefehlt hat. Ports: Ein Eintrag ohne Port (`llm.example.internal`) gilt nur für 80 und 443 (`Safe_ports` in `proxy/squid.conf`). Jeder andere Port muss ausdrücklich in der Allowlist stehen: Ein Eintrag mit Port (`llm.example.internal:4000`, per `oc allow` oder in `proxy/allowlist.d/`) gibt den Host nur auf genau diesem Port frei, z.B. für LiteLLM (4000), Ollama (11434) oder SGLang (30000). `oc blocked` zeigt deshalb Host und Port. Programme, die den Proxy ignorieren, kommen gar nicht raus, denn das Netz der Session hat keine Route nach außen und keine externe DNS-Auflösung.

Java ignoriert `HTTPS_PROXY`. Deshalb sind Proxy und CA direkt in `net.properties`, die Maven-`settings.xml` und den JDK-Truststore eingebaut.

### Netz pro Session

Jede Session bekommt ein eigenes internes Netz (`<container>-net`, `--internal`), Proxy und Fetcher werden beim Start der Session in dieses Netz gehängt und am Ende wieder abgekoppelt. Sessions sehen sich deshalb gegenseitig nicht: Ein Dev-Server, Debugger (`--inspect`, JDWP) oder eine Datenbank in Projekt A ist aus Projekt B nicht erreichbar. Das Netz wird mit `com.docker.network.bridge.inhibit_ipv4=true` angelegt, die Bridge hat damit keine IP auf dem Host. Ohne das wäre die Gateway-Adresse (z.B. `172.18.0.1`) der Host selbst, und jeder Dienst, der dort auf `0.0.0.0` lauscht, wäre aus der Sandbox erreichbar (mit Docker 29 nachgestellt). Netze von Sessions, die ohne Aufräumen beendet wurden, entfernt das nächste `oc`. Docker hat standardmäßig Adressbereiche für rund 30 Bridge-Netze, das begrenzt die Zahl gleichzeitiger Sessions.

### Home pro Projekt

`/home/dev` ist pro Projekt getrennt (Projekt = Git-Wurzel, sonst der Ordner): unter Linux ein Ordner `~/.local/share/opencode-sandbox/homes/<projekt>-<hash>`, unter Windows ein Docker-Volume `oc-home-<projekt>-<hash>`. Ein gemeinsames Home würde jedem Projekt die OpenCode-Datenbank mit den Verläufen aller anderen Projekte zeigen, Plugins/Agents/Commands in `~/.config/opencode` und Shell-rc-Dateien wären für alle künftigen Sessions schreibbar, und Caches, die beim Lesen nicht neu geprüft werden (`~/.m2`, Gradle, `~/.nuget/packages`), ließen sich vergiften. Der Preis: Pakete werden pro Projekt neu geladen und belegen mehrfach Platz. `oc homes` zeigt die Homes, `oc homes rm` löscht eins.

## Windows

Unter Windows läuft `oc.exe` nativ und steuert Docker Desktop. Proxy, Fetcher, Netzwerke und die Sandbox selbst sind dieselben Linux-Container wie unter Linux. Anders sind nur die Teile auf dem Host:

- **Freigabe-Dialog:** `oc.exe` zeigt selbst ein Windows-Meldungsfenster (`MessageBoxW` aus `user32.dll`). Ein CBT-Hook auf dem eigenen Thread schiebt es an die zuletzt benutzte Position und merkt sie sich beim Schließen (`OC_DIALOG_POSITION=0`: mittig). Liegt die Position auf keinem Monitor mehr, bleibt es mittig. Es startet dafür **kein weiteres Programm**, auch keine PowerShell. Die Brücke zum Fetcher ist dieselbe wie unter Linux (`docker exec`). Werte aus der Sandbox werden von Steuerzeichen und Unicode-Richtungszeichen befreit, damit eine URL Teile von sich weder verstecken noch umdrehen kann. „Nein“ ist der Standard-Button. Zieht der Fetcher eine Anfrage zurück, schließt `oc` das Fenster. Das Fenster ist DPI-bewusst und bleibt bei Skalierung scharf.
- **Projekte in einer WSL-Distribution:** Ein `\\wsl.localhost\…`-Ordner, den `docker.exe` mountet, ist im Container leer (bekanntes Docker-Desktop-Problem). Deshalb startet `oc.exe` nur den Session-Container über `wsl.exe -d <Distro> --exec docker`, also mit der Docker-CLI der WSL-Integration. Alle Host-Pfade werden dafür übersetzt (Projekt → Linux-Pfad, `C:\…` → `/mnt/c/…`). Vorher prüft `oc`, dass diese CLI dieselbe Engine wie Docker Desktop anspricht, sonst fehlen Proxy und Netzwerke.
- **Prozesse:** `oc.exe` startet nur `docker.exe`, bei WSL-Projekten zusätzlich `wsl.exe`. Schließt man das Terminal-Fenster, entfernt `oc` noch den Session-Container (`docker rm -f`), sonst liefe er ohne Terminal weiter.
- **Benutzer im Container:** Unter Windows gibt es keine UID zum Durchreichen. Docker Desktop zeigt Windows-Ordner im Container als für alle beschreibbar an, deshalb läuft die Sandbox als UID 1000 statt als root. Im Image heißt dieser Benutzer `dev` (Home `/home/dev`). Unter Linux läuft die Sandbox mit der eigenen UID des Hosts, die nur bei 1000 einen Namen hat. Notfalls überschreibt `OC_DOCKER_ARGS="--user 0:0"` das.
- **Registry:** Nur `oc setup` und `oc uninstall` schreiben, und zwar nur unter `HKCU`: den Benutzer-PATH (`HKCU\Environment`) und die Kontextmenü-Einträge (`HKCU\Software\Classes\Directory\shell\opencode-sandbox` und `…\Directory\Background\shell\opencode-sandbox`). Kein Autostart, keine Dienste, keine Admin-Rechte. Geschrieben wird über die Windows-API, nicht über `reg.exe`.

**AV/EDR-Einschätzung:** Das einzige nennenswerte Risiko ist `oc.exe` selbst, ein **unsigniertes Go-Programm** im Benutzerordner. Heuristische Scanner markieren Go-Programme gelegentlich fälschlich, und Firmen mit AppLocker oder WDAC können unbekannte Programme in `%LOCALAPPDATA%` ganz blockieren. Abhilfe ist eine Code-Signatur der Firma in der CI (siehe [Ideen](ideen.md)). Das Kontextmenü startet `oc.exe` nur, wenn man es anklickt.

## Managed Config und Policies

Provider, Modelle, Web-Tools und die netzwerkrelevanten Regeln stehen in der **Managed Config** des Images (`image/opencode/managed.jsonc` → `/etc/opencode/opencode.jsonc`). Die URL des LLM-Servers und die Modelle werden beim Build eingesetzt (`--build-arg LLM_BASE_URL=…` und `LLM_DEFAULT_MODEL=…` aus `build.conf` bzw. CI-Variablen, die Modelle aus `image/opencode/models.jsonc`). Beides steht danach in der Managed Config, keine User- oder Projekt-Config kann es ändern. `{env:…}`-Platzhalter sind in Managed Config nicht vorgesehen.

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

Außerdem gesetzt: `experimental.permission.save` deny, d.h. kein „Allow always“ bei Rückfragen in OpenCode, und `integration.use opencode` deny. Das „Allow always“-Verhalten ist nicht interaktiv in der TUI getestet.

## Bekannte Grenzen und offene Punkte

- **`--auto`** lässt sich als Flag nicht abschalten. Für den Weg ins Web spielt das keine Rolle: `research_fetch`/`research_search` werden auf dem Host freigegeben, `webfetch`/`websearch` sind aus.
- **Websuche** gibt es nur über Tavily. Andere Anbieter (Exa, Firecrawl, …) bräuchten je einen kleinen Adapter im Fetcher.
- **Modelle** lassen sich in OpenCode nicht per Policy begrenzen, nur Provider. Die Begrenzung muss am LLM-Server bzw. an einem Gateway passieren (siehe [Managed Config und Policies](#managed-config-und-policies)).
- **Was der Host später ausführt**: Hooks und `.git/config` sind geschützt. Bei `package.json`-Scripts, `Makefile`, `.vscode/tasks.json`, `.envrc` und `.husky/` hilft nur Review, bevor man sie auf dem Host ausführt. Wenn `core.hooksPath` auf ein Verzeichnis im Repo zeigt (Husky), mountet `oc` es read-only.
- **Paket-Registries** (npm, NuGet, PyPI, Maven Central) stehen direkt auf der Allowlist. Besser wäre es, sie über Proxy-Repos eines Repository-Managers (Nexus, Artifactory, …) laufen zu lassen. Dann steht nur dieser Host auf der Liste, und Supply-Chain-Regeln lassen sich zentral durchsetzen.
- **Gradle-Wrapper** lädt die Distribution über eine Weiterleitung von GitHub. Entweder per `oc allow` freigeben oder `distributionUrl` auf einen internen Mirror umbiegen.
- **LSP-Server**: OpenCode 2 nimmt den Config-Schlüssel `lsp` zwar an, startet aber keine Language-Server, bietet keine LSP-Tools und liefert keine LSP-Diagnosen. So steht es im v1→v2-Migrationsguide. Im Container nachgeprüft: Mit `"lsp": true` bzw. einem expliziten Server-Eintrag gibt es weder ein `lsp`-Tool noch Diagnosen nach einem Edit. Ein Einbau ins Image bringt deshalb nichts. Stattdessen nutzt der Agent die Compiler, Linter und Typechecker des Projekts (`tsc`, `eslint`, `mvn compile`, `gradle build`, `dotnet build`), die in den Image-Varianten vorhanden sind.
- **Downloads im Image**: OpenCode und `sqlcmd` werden gegen fest im Dockerfile eingetragene SHA256-Hashes geprüft. Die Basis-Images (Debian, Node, Temurin, .NET, uv) sind per Tag eingebunden, nicht per Digest. Ein Digest-Pin bräuchte ein Werkzeug wie Renovate, sonst bleiben Sicherheitsupdates liegen.
- **Fetcher**: Über die URL selbst (Pfad, Query-String) lässt sich immer noch etwas exfiltrieren. Dagegen hilft nur, die URL im Dialog wirklich zu lesen, deshalb wird sie vollständig angezeigt (max. 2048 Zeichen, Hostnamen als Punycode).
- **Windows-Pfade** (`/mnt/c/...` in der WSL, `C:\...` mit `oc.exe`) funktionieren, sind im Container aber langsam. In der WSL sollten Projekte im WSL-Dateisystem liegen.
- **Windows nativ** ist nur per Unit-Tests und CI (Windows-Runner) geprüft, noch nicht mit Docker Desktop auf einem echten Rechner. Für Projekte im WSL-Dateisystem nimmt `oc.exe` an, dass die Distribution Windows-Laufwerke unter `/mnt` einbindet (Standard).
- Docker Desktop ist ab 250 Mitarbeitern oder 10 Mio. Umsatz lizenzpflichtig. Alternative: Docker Engine direkt in der WSL.
- **Ports zum Host** (`-p` in `OC_DOCKER_ARGS`) gehen nicht: Docker veröffentlicht auf internen Netzen keine Ports, und die Bridge hat absichtlich keine Host-IP. Ein Dev-Server, den man im Browser sehen will, läuft deshalb auf dem Host, siehe [Ideen](ideen.md).

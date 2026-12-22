# Bekannte Grenzen und offene Punkte

Was die Sandbox nicht abdeckt oder nicht kann. Der Schutz von Git und Editor hat eine eigene Seite: [Was der Host später ausführt](git-und-editor.md).

## `--auto`

`--auto` lässt sich als Flag nicht abschalten. Für den Weg ins Web spielt das keine Rolle: die Web-Tools des Fetchers werden auf dem Host freigegeben, `webfetch`/`websearch` sind aus.

## Suchanbieter

`research_search` kennt Tavily, Brave, Exa und Kagi. Jeder weitere Anbieter braucht einen kleinen Adapter im Fetcher (`SEARCH_URLS`, `SEARCH_REQUEST`, `SEARCH_RESULTS` in `fetch/providers.py`). Die Endpoints sind fest, eine selbst gehostete Suche (z.B. SearXNG im internen Netz) geht nicht, weil der Fetcher private IPs blockt.

## Modelle begrenzen

Modelle lassen sich in OpenCode nicht per Policy begrenzen, nur Provider. Die Begrenzung muss am LLM-Server bzw. an einem Gateway passieren (siehe [Managed Config und Policies](managed-config.md)).

## Paket-Registries

Paket-Registries (npm, NuGet, PyPI, Maven Central) sind in keiner Session von selbst erreichbar. Gibt man sie für ein Projekt frei, sind sie dort ein Weg in beide Richtungen, ohne Freigabe im Einzelfall: Auf npm und PyPI kann jeder veröffentlichen, der Agent kann also beliebige Programme als Paket nachladen. Und `npm publish` geht an denselben Host wie `npm install`: Bringt eine Prompt-Injection ein Token des Angreifers mit, kann der Agent Code als Paket hochladen. Der Proxy sieht bei HTTPS nur Host und Port, er kann Lesen und Schreiben nicht unterscheiden. Besser ist es, die Registries über Proxy-Repos eines Repository-Managers (Nexus, Artifactory, …) laufen zu lassen. Dann steht nur dieser Host auf der Liste, er bietet nur Lesen an, und Supply-Chain-Regeln lassen sich zentral durchsetzen.

Dazu kommt: npm und PyPI liegen bei CDNs, die unter denselben Adressen auch andere Kunden bedienen. Der Proxy prüft zwar den Namen im TLS-Handshake (siehe [Name im TLS-Handshake](proxy.md#tls-name)), aber nicht, was danach verschlüsselt im Tunnel steht. Ein CDN, das eine Anfrage nach ihrem `Host`-Header zustellt, obwohl im Handshake ein anderer Name steht, oder ein Handshake mit verschlüsseltem Namen (ECH), bei dem der Proxy nur den äußeren Namen sieht, könnte also weiterhin zu einem fremden Dienst beim selben CDN führen (nicht nachgestellt). Das ließe sich nur mit Aufbrechen von TLS prüfen. Ein Repository-Manager im eigenen Netz schließt auch das.

## Geheimnisse in der Sandbox

Den Key des LLM-Servers hat die Sandbox nicht, nur das Token für das [LLM-Gateway](llm-gateway.md). Nutzen kann der Agent den Server darüber trotzdem. Ein Key, der nur für die nötigen Modelle gilt und ein Ausgabenlimit hat, bleibt deshalb sinnvoll.

Aus der Git-Konfiguration des Hosts (System und Benutzer, so wie `git config --list` sie zeigt) bekommt die Sandbox nur eine feste Liste harmloser Einstellungen: `user.name` und `user.email` für Commits, Zeilenenden und Dateisystem (`core.autocrlf`, `core.eol`, `core.safecrlf`, `core.filemode`, `core.ignorecase`, ...) und Gewohnheiten wie `init.defaultBranch`, `pull.rebase` oder `push.default`. So verhält sich Git in der Sandbox wie auf dem Host, und ein `git status` zeigt dort nicht jede Datei als geändert. Die ganze Datei bekommt sie nicht: Dort stehen oft Tokens (`url.*.insteadOf`, `http.extraHeader`), Credential-Helper, Aliase und interne Hostnamen. Werte mit ungewöhnlichen Zeichen lässt `ocbox` weg. `OCBOX_GITCONFIG=full` gibt alles weiter, was `git config --list` auf dem Host für System und Benutzer zeigt (auch Eingebundenes aus `include`), `none` gar nichts. Die Konfiguration des Repos selbst liegt im Projektordner und gilt in beiden Fällen.

## Dauerhaftes Home

Was der Agent in `/home/dev` ablegt (Shell-rc-Dateien, OpenCode-Plugins und -Config in `~/.config/opencode`, Caches), wirkt in allen späteren Sessions desselben Projekts. Das ist der Preis des Homes pro Projekt. Andere Projekte erreicht es nicht. Wer dem nicht traut, setzt es mit `ocbox homes rm` zurück.

## Fetcher für alle Sessions

Alle Sandboxen sprechen mit demselben Fetcher. Offene MCP-Sitzungen sind auf 200 begrenzt (`MCP_MAX_SESSIONS`), unbenutzte schließt er nach 30 Minuten (`MCP_SESSION_IDLE`). Eine Anfrage darf höchstens 16 KB groß sein, eine Session höchstens 64 Verbindungen offen halten, alle zusammen 512 (`MAX_REQUEST`, `MAX_CONNS_CLIENT` und `MAX_CONNS` in `fetch/server.py`). Eine Sandbox, die viele Sitzungen öffnet, kann die Recherche anderer Projekte so eine Weile blockieren (Antwort 503), aber den Speicher des Containers nicht füllen.

## Proxy für alle Sessions

Auch den Proxy teilen sich alle Sandboxen. Eine Session darf dort höchstens 256 Verbindungen gleichzeitig offen halten (`client_ip_max_connections` in `proxy/squid.conf`, gezählt pro Adresse, und jede Session hat ihr eigenes Netz). Darüber scheitern ihre neuen Verbindungen, bis sie welche schließt. Die anderen Sessions behalten ihre. Bandbreite und Anfragen über die Zeit begrenzt der Proxy nicht.

## URLs im Fetcher

Über die URL selbst (Pfad, Query-String) lässt sich immer noch etwas exfiltrieren. Dagegen hilft nur, die URL im Dialog wirklich zu lesen, deshalb wird sie vollständig angezeigt (max. 2048 Zeichen).

Damit das, was man liest, auch das ist, was gesendet wird, nimmt der Fetcher in einer URL nur druckbare ASCII-Zeichen an und im Hostnamen nur Buchstaben, Ziffern, Bindestrich und Punkt. Alles andere ginge prozentkodiert auf die Leitung, und manche Zeichen stellt keine Schrift dar (Zeichen ohne Breite, Tag-Zeichen): Eine kurz aussehende URL könnte sonst eine lange Nachricht tragen (nachgestellt, bevor es die Regel gab). Der Agent schreibt Umlaute also als `%C3%B6` und einen Hostnamen mit solchen Zeichen in der `xn--`-Form. URLs, die ein Server nennt (Suchtreffer, Weiterleitungen), wandelt der Fetcher in diese Form um und zeigt sie so. Ein Suchbegriff darf in jeder Schrift stehen, aber keine unsichtbaren Zeichen enthalten. Der Dialog auf dem Host löscht nichts: Was man nicht sähe (auch im Projektnamen), zeigt er als `\u200b` oder `\x1b`.

## Terminal

Während einer Session hängt das Terminal am Container, jedes Zeichen des Agenten kommt dort an, auch Steuersequenzen. Was `ocbox` nach der Session meldet (neue Git-Repos, ein offener Rebase, abgelehnte Hosts), darf davon nicht abhängen. Nach dem Ende des Containers und vor seiner ersten eigenen Zeile setzt `ocbox` das Terminal deshalb zurück: Farben und Attribute, den zweiten Bildschirm, den Scrollbereich, den Zeichensatz, Maus- und Einfügemodus, die Farbpalette und eine Zeichenkette, die die Session offen gelassen hat. Der Bildschirm wird dabei nicht gelöscht. Wartende Eingabe verwirft es: Ein Terminal beantwortet manche Sequenzen, indem es die Antwort „tippt“, und die soll nicht als das Enter des Benutzers gelesen werden.

Nicht verhindern kann `ocbox`, was während der Session geschieht. Dazu gehört OSC 52, mit dem ein Programm im Terminal die Zwischenablage setzt: Der Agent könnte dort einen Befehl ablegen, den man später irgendwo einfügt. Wer das ausschließen will, schaltet OSC 52 im Terminal ab (viele Terminals fragen nach oder haben es von Haus aus aus). `ocbox log` und `ocbox fetchlog` geben Logzeilen nicht roh aus, Steuerzeichen und unsichtbare Zeichen erscheinen dort als `\x1b` oder `\u202e`.

## Platz auf der Platte

Projektordner und Home des Projekts liegen auf der Platte des Hosts (Bind-Mounts), und für sie gibt es in Docker kein Limit. Der Agent kann die Platte also vollschreiben, absichtlich oder durch einen Fehler (ein Log ohne Ende, ein großer Download aus einer freigegebenen Registry). Daten verlassen den Rechner dadurch nicht, aber andere Programme auf dem Host scheitern, bis die Datei gelöscht ist. Begrenzt sind nur `/tmp` und `/var/tmp` (`OCBOX_TMP_SIZE`, im Arbeitsspeicher), das Root-Dateisystem ist read-only. Wer das ausschließen will, legt das Projekt auf ein eigenes Dateisystem oder setzt eine Quota für seinen Benutzer. `ocbox homes` zeigt, wie groß die Homes sind. Was die Session auf dem Terminal ausgibt, schreibt Docker nicht mit (`--log-driver none`), es belegt also keinen Platz und bleibt nirgends liegen.

## Ports zum Host

Ports zum Host (`-p` in `OCBOX_DOCKER_ARGS`) gehen nicht: Docker veröffentlicht auf internen Netzen keine Ports, und die Bridge hat absichtlich keine Host-IP. Ein Dev-Server, den man selbst im Browser sehen will, läuft deshalb auf dem Host, siehe [Ideen](../entwicklung/ideen.md). Die KI kann ihn in der Variante `browser` in der Sandbox testen.

## Browser-Variante

Chromium läuft im Sandbox-Container ohne eigene Chromium-Sandbox (`--no-sandbox`), denn mit `--cap-drop ALL` gibt es keine Namespaces dafür. Die Grenze ist der Container. Netz hat der Browser nicht mehr als `curl`, auch nicht über das JavaScript einer Seite. Die Playwright-MCP-Tools können klicken und Formulare abschicken, aber nur an localhost und Hosts der Allowlist, die das Shell-Tool ohnehin erreicht. Chromium (aus dem Playwright-Image) und der MCP-Server (npm) werden getrennt aktualisiert. Passen ihre Versionen nicht zusammen, warnt der Build und verlinkt den vorhandenen Chromium unter dem erwarteten Namen. Ob beide zusammen eine Seite öffnen, prüft die CI.

## Vorgelagerter Proxy

Proxy, LLM-Gateway und der Container `ocbox-fetch-egress` des Fetchers gehen direkt ins Netz. Einen Firmenproxy, über den aller Verkehr laufen muss, kennen sie nicht (kein `cache_peer` in Squid, Fetcher und Gateway ignorieren `HTTPS_PROXY`). In solchen Netzen funktionieren sie nur mit einer Ausnahme für den Rechner.

## Docker-Version

Getestet ist Docker 29. Ob die Isolation auf dem eigenen Rechner hält (kein direkter Weg nach außen, kein externes DNS, Host nicht über das Session-Netz erreichbar, Name im TLS-Handshake geprüft), prüft `ocbox doctor` und endet sonst mit einem Fehler.

## Pfade mit Doppelpunkt

Pfade mit `:` kann Docker nicht mounten (`-v quelle:ziel` trennt am Doppelpunkt). `ocbox` lehnt solche Ordner mit einer Meldung ab.

## Gradle-Wrapper

Gradle-Wrapper lädt die Distribution über eine Weiterleitung von GitHub. Entweder per `ocbox allow` freigeben oder `distributionUrl` auf einen internen Mirror umbiegen.

## LSP-Server

OpenCode 2 nimmt den Config-Schlüssel `lsp` zwar an, startet aber keine Language-Server, bietet keine LSP-Tools und liefert keine LSP-Diagnosen. So steht es im v1→v2-Migrationsguide. Im Container nachgeprüft: Mit `"lsp": true` bzw. einem expliziten Server-Eintrag gibt es weder ein `lsp`-Tool noch Diagnosen nach einem Edit. Ein Einbau ins Image bringt deshalb nichts. Stattdessen nutzt der Agent die Compiler, Linter und Typechecker des Projekts (`tsc`, `eslint`, `mvn compile`, `gradle build`, `dotnet build`), die in den Image-Varianten vorhanden sind.

## Downloads im Image

OpenCode und `sqlcmd` werden gegen fest im Dockerfile eingetragene SHA256-Hashes geprüft. Die Basis-Images sind per Digest gepinnt (`tag@sha256:…`), ein upstream verschobener oder überschriebener Tag ändert den Build also nicht. Die Python-Pakete des Fetchers kommen aus einem Lockfile mit Hashes, die indirekten eingeschlossen: Ein Paket mit anderem Inhalt bricht den Build ab. Neue Digests und Versionen schlägt Dependabot als Pull Request vor, siehe [Abhängigkeiten](../entwicklung/abhaengigkeiten.md). Ein kompromittiertes Upstream-Image oder Paket verhindert das nicht, es macht den Wechsel nur sichtbar und verzögert ihn.

## Windows

**Windows-Pfade** (`/mnt/c/...` in der WSL, `C:\...` mit `ocbox.exe`) funktionieren, sind im Container aber langsam. In der WSL sollten Projekte im WSL-Dateisystem liegen.

**Windows nativ** ist von Hand auf Windows 11 mit Docker Desktop getestet (siehe [Was getestet ist](../entwicklung/getestet.md)), in der CI laufen dafür nur Unit-Tests auf einem Windows-Runner. Für Projekte im WSL-Dateisystem nimmt `ocbox.exe` an, dass die Distribution Windows-Laufwerke unter `/mnt` einbindet (Standard).

Docker Desktop ist ab 250 Mitarbeitern oder 10 Mio. Umsatz lizenzpflichtig. Alternative: Docker Engine direkt in der WSL.

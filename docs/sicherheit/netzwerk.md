# Netzwerk-Konzept

Die Sperre und die Recherche lösen wir in drei Stufen:

1. **Feste Allowlist** im Proxy-Image (`proxy/allowlist.d/`), zentral im Repo gepflegt. Sie ist für **Programme** im Container da und im Repo leer: Ein Team-Build trägt dort z.B. den Repository-Manager ein. Der LLM-Server steht nicht darauf, mit ihm spricht nur das [LLM-Gateway](llm-gateway.md). Paket-Registries stehen nicht darauf, jedes Projekt fragt in seiner `.sandbox/allowlist.txt` nach denen, die es braucht (siehe [Allowlist pro Projekt](../anleitungen/allowlist.md)). Doku-Seiten stehen auch nicht darauf, die liest der Agent über den Fetcher.
2. **Freigaben zur Laufzeit** über `ocbox allow <host>`: standardmäßig nur für das aktuelle Projekt, mit `-g` für alle. Das macht der Mensch auf dem Host. Der Agent kann die Allowlist nicht ändern, sie liegt read-only im Proxy, siehe [Allowlist pro Projekt](../anleitungen/allowlist.md).
3. **Recherche als Werkzeug statt Netzzugang**: Der MCP-Server `ocbox-fetch` ist der einzige Weg des Agenten ins Web. Die eingebauten Tools `webfetch` und `websearch` sind per Policy abgeschaltet.
    - Der Fetcher bietet die Web-Tools `research_fetch` (liest beliebige *öffentliche* Seiten) und `research_search` (Websuche über die API eines Suchanbieters: Tavily, Brave, Exa oder Kagi, gewählt mit `OCBOX_SEARCH_PROVIDER`). Ist kein API-Key eingetragen, meldet der Fetcher nur `research_fetch` an, die Suche taucht dann weder als Tool noch in den Server-Hinweisen auf. Anbieter und API-Key stehen nur im Fetcher-Container (`ocbox` teilt die env-Datei auf), die API-Hosts stehen nicht auf der Proxy-Allowlist. So kann der Agent die Such-API nicht am Fetcher vorbei nutzen. Das ist wichtig, weil solche APIs meist auch beliebige URLs abrufen (z.B. der Extract-Endpoint von Tavily oder die Contents-API von Exa).
    - Nur GET, keine eigenen Header oder Bodies, keine privaten IPs (keine internen Netze, keine Metadata-Endpoints), mit Größen- und Zeitlimit. Verbunden wird mit genau der geprüften IP (kein DNS-Rebinding).
    - Die Sperre privater Adressen steht nicht nur im Fetcher: Er hat selbst keinen Weg ins Netz und verbindet sich über einen eigenen Container, der nur öffentliche Adressen zulässt, siehe [Weg des Fetchers nach außen](fetcher.md#weg-des-fetchers-nach-aussen).
    - Das HTML einer Seite liest nicht der Fetcher selbst, sondern für jede Seite ein eigener Prozess, siehe [Parser im Fetcher](fetcher.md#parser-im-fetcher).
    - Jeder Abruf und jede Suche muss **auf dem Host** freigegeben werden, siehe [Freigabe auf dem Host](web-freigabe.md). Die Prüfung sitzt im Fetcher selbst, nicht in OpenCode. Das gilt auch für Hosts auf der Proxy-Allowlist: Der Fetcher geht nicht über den Proxy und würde dessen Port-Regeln nicht kennen. Ohne eigene Frage liest eine Session nur die Seiten, die eine von ihr freigegebene Suche geliefert hat, siehe [Weniger Fragen](web-freigabe.md#weniger-fragen).
    - So kann der Agent eine API-Doku lesen, aber per `curl` weder Code an beliebige Hosts schicken noch von dort Binaries holen. Für die Hosts der Allowlist gilt das nicht: Was dort erlaubt ist, kann er nutzen, siehe Paket-Registries unter [Bekannte Grenzen](grenzen.md#paket-registries).

## Netz pro Session

Jede Session bekommt ein eigenes internes Netz (`<container>-net`, `--internal`), Proxy, Fetcher und LLM-Gateway werden beim Start der Session in dieses Netz gehängt und am Ende wieder abgekoppelt. Sessions sehen sich deshalb gegenseitig nicht: Ein Dev-Server, Debugger (`--inspect`, JDWP) oder eine Datenbank in Projekt A ist aus Projekt B nicht erreichbar. Das gilt auch über den Proxy, der in beiden Netzen hängt: Er verbindet sich mit keiner Adresse aus diesen Netzen, siehe [Wohin der Proxy nie verbindet](proxy.md#ziele-des-proxys).

Das Netz wird mit `com.docker.network.bridge.inhibit_ipv4=true` angelegt, die Bridge hat damit keine IP auf dem Host. Ohne das wäre die Gateway-Adresse (z.B. `172.18.0.1`) der Host selbst, und jeder Dienst, der dort auf `0.0.0.0` lauscht, wäre aus der Sandbox erreichbar (mit Docker 29 nachgestellt). Die Option gilt nur für IPv4. Damit ein Daemon, der neuen Netzen standardmäßig IPv6 gibt (`default-network-opts`), dem Netz keine IPv6-Adresse auf dem Host gibt, legt `ocbox` es mit `--ipv6=false` an. `ocbox doctor` prüft weiterhin nur IPv4.

Ältere Docker-Versionen kennen die Option nicht. `ocbox doctor` prüft es deshalb selbst: Ein Hilfscontainer im Netz des Hosts (`--network host`, aus dem Image des LLM-Gateways im Modus `probe`) lauscht kurz auf allen Adressen, die Sandbox versucht die Bridge-Adressen ihres Netzes, und kommt eine Verbindung an, endet `ocbox doctor` mit einem Fehler. Der Hilfscontainer sitzt dort, wo die Bridges liegen, auch wenn Docker in einer VM läuft (Docker Desktop) oder auf einem anderen Rechner. Ein Lauscher im Prozess `ocbox` säße dort woanders, und die Prüfung meldete „nicht erreichbar“, was immer gilt. Kennt das Gateway-Image den Modus noch nicht, steht dort `not tested (!)`. Dasselbe gilt, wenn die Sandbox externe Namen auflösen kann.

Welche Adressen Proxy, Fetcher und LLM-Gateway im Netz einer Session haben, steht in der Datei der Session, die der Proxy lädt. `ocbox` schreibt diese Adressen bei jedem Start für alle laufenden Sessions neu: Docker startet einen dieser Container nach einem Absturz selbst wieder, und er kann dabei eine andere Adresse bekommen. Netze von Sessions, die ohne Aufräumen beendet wurden, entfernt das nächste `ocbox`.

Ohne eigenen [Adressbereich](#adressbereich) begrenzt Docker die Zahl gleichzeitiger Sessions: Seine Bereiche reichen standardmäßig für rund 30 Bridge-Netze.

<a id="adressbereich"></a>

## Adressbereich der Netze

Docker nimmt für neue Netze eigene Bereiche, oft `172.18.0.0/16` und folgende. Liegt ein Server des eigenen Netzes in einem davon, erreichen ihn Proxy und LLM-Gateway nicht: Sie suchen ihn im Docker-Netz (`no route to host`). `NETWORK_POOL` beim Build ([Build-Konfiguration](../entwicklung/build.md#network-pool)) oder `OCBOX_NETWORK_POOL` in den Settings legt deshalb einen anderen Bereich fest.

- `ocbox` legt alle seine Netze darin an: `ocbox-egress`, `ocbox-fetch-net` und das Netz jeder Session. Jedes ist ein `/28`. In ein `/24` passen damit 14 Sessions gleichzeitig, in ein `/16` rund 4000. Netze, die Docker schon kennt, lässt `ocbox` aus.
- Ändert sich der Bereich, legt der nächste Start `ocbox-egress` und `ocbox-fetch-net` neu an. Läuft noch eine Session, bleibt es bis zu `ocbox restart` bei den alten Netzen, und `ocbox` sagt das. Das Netz einer laufenden Session bleibt, bis sie endet.
- Erlaubt sind nur private Bereiche: Der Fetcher verbindet sich zu jeder öffentlichen Adresse, ein Session-Netz darf nicht darunter sein.
- **Was bleibt:** Dockers eigenes Netz `bridge` (oft `172.17.0.0/16`) und die Netze anderer Projekte legt `ocbox` nicht an und ändert sie nicht. Auch sie können Adressen des eigenen Netzes verdecken. Für sie gelten `bip` und `default-address-pools` in der Konfiguration von Docker (Docker Desktop: Settings → Docker Engine).

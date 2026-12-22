# Der Fetcher

Der Container hinter den Web-Tools `research_fetch` und `research_search`. Wer einen Abruf erlaubt, steht unter [Freigabe auf dem Host](web-freigabe.md).

## Bedrohungsmodell des Fetchers

Der Fetcher ist der einzige Container, der zugleich Anfragen aus der Sandbox annimmt, Inhalte aus dem ganzen Web verarbeitet und einen Weg ins öffentliche Netz hat. Er ist damit nicht nur ein Weg nach außen, sondern selbst ein Ziel.

### Was er hält

Den Key des Suchanbieters, den Socket, über den der Host Anfragen freigibt, den Weg ins öffentliche Netz und je eine Verbindung in das Netz jeder laufenden Session. Er sieht die URLs, Suchbegriffe und Seiteninhalte aller Projekte. Den Key des LLM-Servers, den Docker-Socket und Dateien des Hosts oder eines Projekts hat er nicht, gemountet ist nichts.

### Wer ihn angreift

- Der Agent. Der MCP-Endpoint ist ohne Anmeldung aus jeder Sandbox erreichbar, für jeden Prozess dort. Was von dort kommt (URLs, Suchbegriffe, MCP-Nachrichten), ist Eingabe eines Angreifers.
- Jede Seite, die er holt, und jeder Server auf dem Weg dorthin (Weiterleitungen, Header, komprimierte Antworten, TLS).
- Die Antwort des Suchanbieters: Titel, Auszüge und URLs stammen aus dem Web.

### Gegen den Agenten

Die Freigabe sitzt im Fetcher und wird auf dem Host beantwortet, siehe [Freigabe auf dem Host](web-freigabe.md). Der Agent bestimmt nur URL oder Suchbegriff, nie Methode, Header oder Body. Welche Session fragt, liest der Fetcher aus der Absenderadresse, nicht aus der Anfrage. Länge von URL und Suchbegriff, Größe einer Anfrage, Verbindungen und wartende Anfragen pro Session und offene MCP-Sitzungen sind begrenzt.

### Gegen Seiten und Server

Private Adressen sind gesperrt, geprüft wird für die erste URL und jede Weiterleitung, verbunden wird mit genau der geprüften Adresse. Lokale Namen (`localhost`, `*.localhost`, `*.local`, `*.home.arpa`, `*.internal`, also auch `host.docker.internal`) lehnt er schon vor dem Dialog ab: Sie zeigen nie auf eine öffentliche Seite, und `localhost` im Fetcher ist nicht `localhost` der Sandbox, wo `ocbox forward` Ports hinlegt. Größe, Zeit und Zahl der Weiterleitungen sind begrenzt. Den Zeichensatz einer Seite nimmt er nur aus einer festen Liste (`CHARSETS`), sonst liest er sie als UTF-8, und eine mehrfach komprimierte Antwort lehnt er ab: Mit einem langsamen Decoder oder ein paar hundert Bytes, die sich zu Gigabytes entpacken, hielte sonst eine Seite die Recherche aller Projekte an. Das HTML liest ein eigener Prozess ohne Netz, ohne Key und ohne Zugriff auf den Freigabe-Socket, siehe [Parser im Fetcher](#parser-im-fetcher).

### Härtung des Containers

Er läuft als `nobody`, ohne Capabilities, mit `no-new-privileges`, Read-only-Root, einem `/tmp` im Speicher sowie Speicher- und Prozesslimit.

<a id="weg-des-fetchers-nach-aussen"></a>

### Weg des Fetchers nach außen

Die Sperre privater Adressen im Fetcher ist Code in dem Prozess, der Seiten aus dem ganzen Web verarbeitet. Wer den Fetcher übernimmt, ist an ihr vorbei. Deshalb hat der Fetcher selbst keinen Weg ins Netz: Seine Netze sind alle intern (die Session-Netze und `ocbox-fetch-net`), ohne Route nach außen, ohne Adresse auf dem Host und ohne DNS. Nach außen kommt er nur über den Container `ocbox-fetch-egress`.

- Der Container läuft aus dem Fetcher-Image, aber mit einem anderen, kleinen Programm (`fetch/egress.py`, nur Standardbibliothek). Er bekommt die `env`-Datei nicht, hält also keinen Such-Key, hat keinen Freigabe-Socket und hängt in keinem Session-Netz. Eine Sandbox erreicht ihn nicht.
- Er kann zwei Dinge: einen Namen auflösen und einen TCP-Tunnel zu einer Adresse öffnen. Einen Tunnel gibt es nur zu einer IP-Adresse, nie zu einem Namen, und nur, wenn die Adresse öffentlich ist. Private Bereiche, der Rechner selbst, Link-Local mit den Metadata-Endpoints, Carrier-NAT, Multicast und in IPv6 verpackte IPv4-Adressen dieser Art lehnt er ab. IPv6 nimmt er nur aus dem öffentlichen Bereich `2000::/3` an.
- Der Fetcher ruft Seiten auf dem Port ab, den die URL nennt, der Tunnel ist deshalb nicht auf 80 und 443 beschränkt. Ports von Diensten, die nicht das Web sind, lehnt der Container aber ab: Mail (25, 465, 587, IMAP, POP3), SSH und Telnet, DNS, FTP, Dateifreigaben, LDAP, Remote-Desktop und die üblichen Ports von Datenbanken (`NOT_WEB_PORTS` in `fetch/egress.py`). Ein übernommener Fetcher kann so weder Mail verschicken noch fremde SSH-Server ansprechen. Jeden anderen Port im öffentlichen Netz erreicht er weiter.
- Hat ein Name eine Adresse, die nicht öffentlich ist, nennt er keine seiner Adressen, nur den Grund. Wohin die Namen des lokalen Netzes zeigen, erfährt der Fetcher so nicht.
- „Öffentlich“ ist eine Eigenschaft der Adresse, nicht des Weges. Hat der Rechner selbst eine öffentliche Adresse (ein Server im Rechenzentrum) oder nutzt das lokale Netz öffentliche Adressbereiche, erreicht der Tunnel auch diese Ziele.
- Geprüft wird im Moment des Verbindens und an der Adresse, mit der verbunden wird. Zwischen Prüfung und Verbindung liegt keine zweite Namensauflösung, die etwas anderes liefern könnte.
- Der Fetcher prüft weiter selbst (alle Adressen eines Namens müssen öffentlich sein) und verbindet sich über den Tunnel mit genau der geprüften Adresse. TLS läuft durch den Tunnel bis zum Server, der Container sieht bei HTTPS keinen Inhalt.
- `ocbox doctor` endet mit einem Fehler, wenn der Fetcher in einem Netz mit Route nach außen hängt, und markiert es mit `(!)`, wenn der Container nicht läuft. Ein Netz mit dem Namen `ocbox-fetch-net`, das nicht intern ist, benutzt `ocbox` nicht: Der Start bricht ab.

### Wenn er doch übernommen wird

Der Angreifer hat dann, was der Fetcher hält. Er erreicht das öffentliche Netz ohne Freigabe. Private Adressen, das lokale Netz und Dienste auf dem Host erreicht er auf direktem Weg nicht. Er kann den Such-Key benutzen, die Anfragen aller Projekte mitlesen und in den Session-Netzen die Ports der Sandboxen ansprechen (Dev-Server, Debugger). Den Proxy der Sandboxen und das LLM-Gateway sieht er dort ebenfalls, beide bedienen ihn nicht: Der Proxy kennt die Adressen, die Proxy, Fetcher und Gateway in jedem Session-Netz haben, und weist Anfragen von dort ab, bevor eine Allowlist greift. Das Gateway verlangt das Token der jeweiligen Session, das nur in deren Sandbox steht. Er kann Seiteninhalte fälschen und so den Agenten steuern. Dateien eines Projekts bekommt er nur, wenn ein Agent sie ihm schickt. Auf den Host kommt er nur über eine Lücke in Docker oder im Kernel.

### Was der Fetcher nicht prüft

Den Inhalt einer Seite. Text von dort kann Anweisungen an den Agenten enthalten (Prompt-Injection). Die Grenze dafür ist die Sandbox um den Agenten, nicht der Fetcher.

### Ohne Fetcher

`OCBOX_FETCH=0` in `settings` startet ihn nicht. Die Sandbox hat dann keine Web-Tools, und alles hier Genannte entfällt.

<a id="parser-im-fetcher"></a>

## Parser im Fetcher

Der Fetcher hält, was eine Webseite nicht bekommen darf: den Key des Suchanbieters, den Socket, über den der Host Anfragen freigibt, und über `ocbox-fetch-egress` einen Weg ins öffentliche Netz. Das HTML einer Seite ist beliebiger Inhalt von außen, und der Parser, der es liest (trafilatura auf lxml und libxml2, C-Code), ist das größte Stück Software, das damit in Berührung kommt. Er läuft deshalb nicht im Fetcher: Für jede Seite startet der Fetcher einen eigenen Prozess (`fetch/extract_worker.py`), gibt ihm die Seite auf stdin und liest den Text von stdout.

- Bevor der Prozess das erste Byte der Seite liest, setzt er sich einen seccomp-Filter, der sich nicht mehr ablegen lässt. Er verweigert die Systemaufrufe für Sockets (also Netz und den Freigabe-Socket), für den Start von Programmen, für Signale an und Einblick in andere Prozesse und für das Löschen und Umbenennen von Dateien. In Dateien kann er nichts schreiben (`RLIMIT_FSIZE` 0), Speicher und CPU-Zeit sind begrenzt.
- Der Prozess bekommt eine leere Umgebung. Der Fetcher macht sich für andere Prozesse seines Benutzers unlesbar (`PR_SET_DUMPABLE`), `/proc/<pid>/environ` mit dem Key und sein Speicher bleiben dem Parser verschlossen.
- Der Fetcher liest höchstens 30 Sekunden und eine begrenzte Menge Text von einem Parser und beendet ihn danach. Stürzt der Parser ab, läuft er zu lange oder lässt sich der Filter nicht setzen, bekommt der Agent die Seite ungeparst, und im Log (`ocbox fetchlog`) steht der Grund. Ohne Filter wird nie geparst.
- Der Filter ist eine Verbotsliste, keine Liste des Erlaubten: Lesen kann der Parser weiter alle Dateien, die der Benutzer des Fetchers lesen darf (im Fetcher-Image liegt dort nichts Geheimes). Was er zurückgibt, ist Text von einer fremden Seite und war das auch vorher. HTTP, TLS und das Entpacken der Antwort bleiben im Fetcher.

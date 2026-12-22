# Ports des Rechners in der Sandbox

Läuft auf dem Rechner etwas auf `localhost`, das die Sandbox erreichen soll (die Dev-Version der App, ein Tunnel, ein MCP-Server), holt `ocbox forward <port>` den Port in die Sandbox des Projekts:

```bash
ocbox forward 3000        # localhost:3000 des Rechners ist localhost:3000 in der Sandbox
ocbox forward             # Liste der Ports des Projekts
ocbox unforward 3000
```

- Der Port hat in der Sandbox dieselbe Nummer und liegt dort ebenfalls auf `localhost`. Eine App verhält sich deshalb im Browser der Sandbox (Variante `browser`) wie im eigenen Browser: feste Adressen wie `http://localhost:8080/api`, Login-Rückleitungen und Cookies passen.
- Es gilt pro Projekt und ab der nächsten Session. Beim Start stehen die Ports in der Statuszeile (`host ports: 3000`). Ist die Liste für den Ordner neu oder hat sie sich geändert, wartet der Start einmal auf Enter.
- Es reicht, wenn der Dienst auf dem Rechner nur an `127.0.0.1` lauscht, zum Beispiel ein Container mit `-p 127.0.0.1:3000:3000` oder ein SSH-Tunnel. Läuft er gerade nicht, nimmt die Sandbox die Verbindung noch an und schließt sie sofort wieder (bei `curl` „Empty reply from server“).
- Es ist der einzige Weg zu `localhost` des Rechners. Über die Allowlist geht es nicht: `localhost` und `host.docker.internal` nimmt `ocbox allow` nicht an, und der Proxy verbindet sich nicht dorthin.
- Nur TCP, und nur die genannten Ports. Der Port muss in der Sandbox frei sein. Ist er dort belegt, fehlt nur dieser Port, die anderen werden weitergeleitet. Was nicht geklappt hat, sagt `ocbox` am Ende der Session.
- Am Ende der Session nennt `ocbox` pro Port, wie viel darüber lief: `host ports used: 3000 (41 connections, 2.3 MB sent, 812 B received)`. „sent“ ist, was die Sandbox an den Dienst geschickt hat.
- **Was man damit öffnet:** Die KI kann alles nutzen, was der Dienst hinter dem Port anbietet, und alles, was dieser Dienst erreicht. Eine App mit Internetzugang, die Code aus dem Projektordner ausführt, ist für die KI ein Weg ins Internet an Allowlist und Freigabe-Dialog vorbei. Ein Datenbank-Port gibt die Daten frei, der Port der Docker-API den ganzen Rechner. Mehr dazu unter [Sicherheit: Ports des Rechners](../sicherheit/ports.md).

# Die erste Session

`cd <projekt> && ocbox` startet OpenCode in der Sandbox. Der Reihe nach kann Folgendes kommen:

1. **Hinweise und Fragen im Terminal**, bevor OpenCode den Bildschirm übernimmt. Die meisten Starts haben keine davon.
    - `Pull now? [y/N]`: Die Registry hat neuere Images, siehe [Images aktualisieren](../anleitungen/images-aktualisieren.md).
    - `Build this image? [y/N]`: Das Projekt bringt ein neues oder geändertes `.sandbox/Dockerfile` mit. `ocbox` zeigt den Inhalt bzw. die Änderung. Erst lesen, dann antworten, siehe [Eigenes Image pro Projekt](../anleitungen/projekt-image.md).
    - `Allow these hosts for this project? [y/N]`: Das Projekt schlägt in `.sandbox/allowlist.txt` Hosts vor, siehe [Allowlist pro Projekt](../anleitungen/allowlist.md).
    - `looking for git repositories in this folder …` oder `asking the registry for newer images …`: Ein Schritt dauert länger als zwei Sekunden, und `ocbox` sagt, was es gerade tut. Das kann die Suche nach Git-Repos in einem großen Ordner sein oder die tägliche Frage an die Registry.
    - `Press Enter to start the session`: `ocbox` hat eine Sicherheitswarnung ausgegeben und wartet, damit man sie liest. Was sie bedeuten, steht unter [Meldungen und was zu tun ist](../referenz/meldungen.md).
    - **Die Statuszeile** kommt bei jedem Start als Letztes und bleibt nach der Session im Terminal stehen. Sie sagt, womit die Session läuft: `ocbox: shop · image: java · project allowlist (3) · host ports: 3000 · web tools: dialog`. Das sind Projekt, Image (mit `+ project image`, wenn das Projekt ein eigenes mitbringt), die Zahl der Hosts auf der Liste des Projekts, die Ports des Rechners und wie Web-Anfragen freigegeben werden (`dialog`, `ocbox approvals` oder `off`). Nur wenn es zutrifft, folgen `docker arguments: …` (aus `OCBOX_DOCKER_ARGS`), `from the environment: …` (die Namen der Einstellungen, die aus der Umgebung statt aus `settings` kommen, die Warnung darüber nennt die Werte) und `runs as root`.
2. **OpenCode startet.** Modell wechseln mit `/models`. Die KI arbeitet im Projektordner, Programme wie `npm` oder `mvn` erreichen nur die Hosts der Allowlist.
3. **Der Freigabe-Dialog** erscheint, sobald die KI eine Webseite lesen oder im Web suchen will, siehe [Der Freigabe-Dialog](../anleitungen/web-freigabe.md).
4. **Am Ende** der Session fasst `ocbox` zusammen, was liegen geblieben ist. Eine Session ohne Vorkommnisse endet ohne Ausgabe.
    - Hosts, die der Proxy in dieser Session abgewiesen hat, mit den fertigen `ocbox allow`-Zeilen.
    - Web-Anfragen, die abgelehnt wurden oder ohne Antwort blieben.
    - Ein Entwurf der KI in `.sandbox/draft/`, mit dem Hinweis auf `ocbox project apply`.
    - Warnungen, z.B. zu neuen Git-Repos, einem liegengelassenen Rebase oder neuen Dateien in der OpenCode-Konfiguration des Projekt-Homes.

**Was die KI lesen kann:** alles im eingehängten Ordner, auch `.env`-Dateien, lokale Konfiguration und die Git-Historie. `ocbox` sucht nicht nach Geheimnissen und warnt nicht davor. Zugangsdaten, die die KI nicht sehen soll, gehören nicht in den Projektordner. Nach außen kommt sie damit nur über die Allowlist und über Web-Anfragen, die man freigibt.

## Fragen an die KI

Das Image bringt drei Skills mit, die OpenCode bei Bedarf lädt: `sandbox` (wie die Sandbox funktioniert, Netz, Web-Tools, Grenzen und alle `ocbox`-Kommandos), `sandbox-image` (Projekt-Image, Variante und Hosts als Entwurf) und `sandbox-browser` (Web-Apps im Browser testen, in der Variante `browser`). Man kann die KI also direkt fragen, z.B. „Warum scheitert `npm install`?“ oder „Wie gebe ich einen Host frei?“, und bekommt die passenden `ocbox`-Kommandos. Ausführen muss man sie selbst auf dem Host, die KI kann `ocbox` nicht aufrufen. Mit `@sandbox` im Prompt lädt man einen Skill auch von Hand.

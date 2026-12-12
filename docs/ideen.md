# Ideen und nächste Schritte

[← zurück zum README](../README.md)

Noch nicht umgesetzt. Bekannte Grenzen des heutigen Stands stehen im [Konzept](konzept.md#bekannte-grenzen-und-offene-punkte).


## `oc update` (Selbst-Update)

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

## Ports zum Host

Ein Dev-Server in der Sandbox ist vom Host aus nicht erreichbar (siehe [Bekannte Grenzen](konzept.md#bekannte-grenzen-und-offene-punkte)).

- **Idee:** `oc port <port>` startet für die laufende Session einen kleinen Weiterleitungs-Container (z.B. `socat`), der im Session-Netz und in einem normalen Netz hängt und den Port nur auf `127.0.0.1` des Hosts veröffentlicht. Er stirbt mit der Session.
- Wichtig: nur Richtung Host → Sandbox, und nur ausdrücklich freigegebene Ports, sonst wäre das ein Weg aus dem internen Netz.

## Windows: Signatur und schöneres Kontextmenü

- **Code-Signatur:** `oc-windows-*.exe` in der CI mit dem Firmenzertifikat signieren (`signtool` bzw. `osslsigncode`). Das nimmt die SmartScreen-Warnung beim Download und senkt das Risiko, dass AV/EDR oder AppLocker/WDAC das unbekannte Programm blockieren.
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
- **Aufwand:** Renderer-Container mit Playwright, Filter-Proxy, Tool und Freigabe im Fetcher, `oc`-Anbindung (Start, `oc doctor`), Tests.

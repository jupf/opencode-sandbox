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

## Eine Freigabe-Warteschlange pro Session

Heute gibt es im Fetcher **eine** Warteschlange (siehe [Freigabe auf dem Host](konzept.md#freigabe-auf-dem-host)) für alle Sessions: Es ist immer nur ein Dialog offen, gefragt wird über das zuletzt gestartete `oc`. Weil Anfragen auf eine Antwort warten (bis zu 11 Stunden), blockiert ein liegengelassener Dialog aus Projekt A auch die Anfragen aus Projekt B.

- **Idee:** eine Warteschlange pro anfragender Sandbox (Schlüssel: Client-IP bzw. Session-Container). Jede Session bekommt ihren eigenen Dialog, mehrere Fenster gleichzeitig sind möglich, keine Session wartet auf eine andere.
- **Optional:** die Frage an das `oc` der eigenen Session schicken statt an das neueste. Dazu meldet sich jede Bridge mit ihrem Containernamen an. `oc approvals` bliebe der Fallback für alle.
- **Aufwand:** überschaubar, im Fetcher ein Lock pro Client statt eines globalen, im Host-Teil parallele Dialoge statt einer seriellen Abarbeitung.

## Windows: Signatur und schöneres Kontextmenü

- **Code-Signatur:** `oc-windows-*.exe` in der CI mit dem Firmenzertifikat signieren (`signtool` bzw. `osslsigncode`). Das nimmt die SmartScreen-Warnung beim Download und senkt das Risiko, dass AV/EDR oder AppLocker/WDAC das unbekannte Programm blockieren.
- **Icon und Versionsinfo** im Binary (eine `.syso`-Ressource), damit Kontextmenü und Taskleiste ein eigenes Symbol zeigen.
- **Windows 11 Kurzmenü:** Ganz oben im neuen Kontextmenü erscheinen nur Einträge von Apps mit Paket-Identität (signiertes MSIX mit `IExplorerCommand`). Erst sinnvoll, wenn es ohnehin signiert wird.
- **Dialog-Position merken** wie unter WSL mit xdotool: ginge mit einem eigenen Fenster statt `MessageBoxW`, ist aber deutlich mehr Code.

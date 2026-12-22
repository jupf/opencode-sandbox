# Unterschiede unter Windows

Unter Windows läuft `ocbox.exe` nativ und steuert Docker Desktop. Proxy, Fetcher, Netzwerke und die Sandbox selbst sind dieselben Linux-Container wie unter Linux. Anders sind nur die Teile auf dem Host:

## Freigabe-Dialog

`ocbox.exe` zeigt selbst einen Windows-Aufgabendialog (`TaskDialogIndirect` aus `comctl32.dll` Version 6, per Activation Context geladen). Oben steht groß die Art der Anfrage und das Projekt, darunter URL bzw. Suchbegriff, unten die Warteschlange. Buttons: „Allow“ und „Deny“, bei weiteren wartenden Abrufen der Session zusätzlich „Allow all N“ (siehe [Weniger Fragen](web-approval.md#weniger-fragen)). Fehlt der Aufgabendialog oder lässt er sich nicht öffnen, nimmt `ocbox.exe` ein einfaches Meldungsfenster (`MessageBoxW`, „Ja“/„Nein“, ohne dritten Button: „Ja“ gilt für die erste URL). Den Fehler zeigt `ocbox doctor` bzw. `ocbox approvals test`. Die Umgebungsvariable `OCBOX_DIALOG=messagebox` erzwingt das Meldungsfenster.

Der Dialog öffnet sich an der zuletzt benutzten Position und merkt sie sich beim Schließen (`OCBOX_DIALOG_POSITION=0`: mittig). Liegt kein Teil davon mehr auf einem angeschlossenen Monitor, bleibt es mittig. Ragt es fast ganz aus dem Bildschirm, schiebt `ocbox` es so weit zurück, dass die Titelleiste, ein Drittel der Breite und ein Drittel der Höhe sichtbar sind (Taskleiste ausgenommen). Halb herausgeschoben bleibt es, wo es ist. Es startet dafür **kein weiteres Programm**, auch keine PowerShell. Die Brücke zum Fetcher ist dieselbe wie unter Linux (`docker exec`). Werte aus der Sandbox werden von Steuerzeichen und Unicode-Richtungszeichen befreit, damit eine URL Teile von sich weder verstecken noch umdrehen kann.

Per Tastatur lässt sich der Aufgabendialog nicht beantworten: `ocbox.exe` nimmt den Buttons den Fokus und verwirft einen Klick, bei dem Enter, Esc, Leertaste oder F4 gedrückt ist oder der Mauszeiger nicht über dem Dialog steht. Der Dialog bleibt dann offen. `OCBOX_DIALOG_KEYBOARD=1` lässt die Tastatur zu, Ablehnen ist dann der Standard-Button. Das einfache Meldungsfenster nimmt die Tastatur immer an. Zieht der Fetcher eine Anfrage zurück, schließt `ocbox` das Fenster. Das Fenster ist DPI-bewusst und bleibt bei Skalierung scharf.

Zur Fehlersuche schreibt `ocbox.exe` mit, was mit Brücke und Dialog passiert (Verbindung, Anfragen, Fensterereignisse, Antwort), in `%LOCALAPPDATA%\opencode-sandbox\dialog.log`. Über 256 KB fängt die Datei neu an.

## Projekte in einer WSL-Distribution

Ein `\\wsl.localhost\…`-Ordner, den `docker.exe` mountet, ist im Container leer (bekanntes Docker-Desktop-Problem). Deshalb startet `ocbox.exe` nur den Session-Container über `wsl.exe -d <Distro> --exec docker`, also mit der Docker-CLI der WSL-Integration. Alle Host-Pfade werden dafür übersetzt (Projekt → Linux-Pfad, `C:\…` → `/mnt/c/…`). Vorher prüft `ocbox`, dass diese CLI dieselbe Engine wie Docker Desktop anspricht, sonst fehlen Proxy und Netzwerke.

## Prozesse

`ocbox.exe` startet nur `docker.exe`, bei WSL-Projekten zusätzlich `wsl.exe`. Schließt man das Terminal-Fenster, entfernt `ocbox` noch den Session-Container (`docker rm -f`), sonst liefe er ohne Terminal weiter.

## Benutzer im Container

Unter Windows gibt es keine UID zum Durchreichen. Docker Desktop zeigt Windows-Ordner im Container als für alle beschreibbar an, deshalb läuft die Sandbox als UID 1000 statt als root. Im Image heißt dieser Benutzer `dev` (Home `/home/dev`). Unter Linux läuft die Sandbox mit der eigenen UID des Hosts, die nur bei 1000 einen Namen hat. Notfalls überschreibt `OCBOX_DOCKER_ARGS="--user 0:0"` das. Die Sandbox läuft dann als root: ohne Capabilities, aber Dateien, die sie im Projekt anlegt, gehören unter Linux root, und ein Ausbruch aus dem Container hätte root-Rechte auf dem Host. Das ist kein Dauerzustand.

## Registry

Nur `ocbox setup` und `ocbox uninstall` schreiben, und zwar nur unter `HKCU`: den Benutzer-PATH (`HKCU\Environment`) und die Kontextmenü-Einträge (`HKCU\Software\Classes\Directory\shell\opencode-sandbox` und `…\Directory\Background\shell\opencode-sandbox`). Kein Autostart, keine Dienste, keine Admin-Rechte. Geschrieben wird über die Windows-API, nicht über `reg.exe`.

## AV/EDR-Einschätzung

Das einzige nennenswerte Risiko ist `ocbox.exe` selbst, ein **unsigniertes Go-Programm** im Benutzerordner. Heuristische Scanner markieren Go-Programme gelegentlich fälschlich, und Firmen mit AppLocker oder WDAC können unbekannte Programme in `%LOCALAPPDATA%` ganz blockieren. Abhilfe ist eine Code-Signatur der Firma in der CI (siehe [Ideen](../development/ideas.md)). Das Kontextmenü startet `ocbox.exe` nur, wenn man es anklickt.

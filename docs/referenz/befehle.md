# Befehle

| Befehl | Zweck |
|---|---|
| `ocbox` | OpenCode im aktuellen Verzeichnis |
| `ocbox -- <argumente>` | Dasselbe, alles hinter `--` geht an OpenCode: `ocbox -- -c`, `ocbox -- run "…"`, `ocbox -- run -m <modell> "…"`, `ocbox -- --help` (die Hilfe von OpenCode). Siehe [Was an OpenCode geht](#was-an-opencode-geht) |
| `ocbox --variant <variante>` | Eine andere Image-Variante für diesen einen Start, vor allen anderen Argumenten: `ocbox --variant node -- -c` |
| `ocbox help <befehl>` / `ocbox <befehl> --help` | Ein Befehl im Einzelnen, mit Beispielen. `ocbox help` ist die Übersicht, `ocbox help warnings` erklärt die Warnungen. Alle Seiten passen in ein Terminal mit 80 Spalten |
| `ocbox shell` | Bash in derselben Sandbox (Debugging, Builds ausprobieren) |
| `ocbox open <ordner> [-- <argumente>]` | OpenCode in einem anderen Ordner starten (nutzt das Kontextmenü unter Windows). Was hinter `--` steht, geht an OpenCode |
| `ocbox allow` | Ohne Host: zeigt die Hosts, die der Proxy in den letzten 2 Stunden für das Projekt abgewiesen hat, als nummerierte Liste und fragt, welche freigegeben werden sollen. Enter gibt keinen frei |
| `ocbox allow <host>[:port]` | Host für das aktuelle Projekt freigeben (`.example.com` = inkl. Subdomains, IP/CIDR geht auch). Ohne Port gelten nur 80 und 443, mit Port (`host:4000`) nur dieser Port. Eine URL geht auch, ihr Port wird übernommen. Mit `-g` für alle Projekte, siehe [Allowlist pro Projekt](../anleitungen/allowlist.md). Unter dem Eintrag steht, wie oft der Proxy ihn in den letzten 2 Stunden abgewiesen hat (`blocked in the last 2h (14)`). Öffnet ein Eintrag mehr als einen Host (`.com`, ein Netz größer als /16, ein Name ohne Punkt), fragt `ocbox` vorher nach. `localhost`, `host.docker.internal`, Loopback- und Link-Local-Adressen nimmt es nicht an: Dorthin verbindet der Proxy nie, für einen Port des Rechners gibt es `ocbox forward` |
| `ocbox disallow [-g] <host>` | Freigabe wieder entfernen (Projekt bzw. global) |
| `ocbox blocked [-a] [2h]` | Welche Hosts (mit Port und letztem Zeitpunkt) hat der Proxy für das aktuelle Projekt abgewiesen? Erste Anlaufstelle, wenn z.B. ein Build hängt. Darunter stehen die passenden `ocbox allow`-Zeilen zum Kopieren. `-a` zeigt alle Projekte, nach Projekt gruppiert |
| `ocbox allowlist` | globale Allowlist und die des aktuellen Projekts anzeigen. Hinter jedem eigenen Eintrag steht der Tag, an dem er dazukam (`# added 2026-12-10`) |
| `ocbox forward <port>...` | Ports von `localhost` dieses Rechners in die Sandbox des aktuellen Projekts holen, siehe [Ports des Rechners in der Sandbox](../anleitungen/ports.md). Ohne Port: Liste anzeigen |
| `ocbox unforward <port>...` | solche Ports wieder entfernen |
| `ocbox log [10m]` / `ocbox fetchlog [1h]` | Das Log des Proxys bzw. der Web-Tools live mitlesen, ab dem genannten Zeitraum |
| `ocbox approvals` | Anfragen der Web-Tools in diesem Terminal freigeben (statt im Dialog, siehe [Freigabe auf dem Host](../sicherheit/web-freigabe.md)) |
| `ocbox approvals test` | Zeigt einen Beispiel-Freigabedialog und gibt Antwort und Dialogart aus. Es wird nichts abgerufen |
| `ocbox project` | Variante, Allowlist und Image des aktuellen Projekts anzeigen (eigenes Image gebaut? freigegeben? wartet ein Entwurf?) |
| `ocbox project init [variante]` | `.sandbox/` mit vorbereitetem `Dockerfile`, `config` und `allowlist.txt` (die Paket-Registries stehen auskommentiert darin) anlegen, siehe [Eigenes Image pro Projekt](../anleitungen/projekt-image.md) |
| `ocbox project apply` | Den Entwurf der KI aus `.sandbox/draft/` übernehmen: zeigt die Änderungen, fragt einmal, gibt Hosts frei und baut das Image, siehe [Mit der KI erstellen](../anleitungen/projekt-image.md#mit-der-ki-erstellen) |
| `ocbox build --project` | Image des Projekts neu bauen, ohne Docker-Cache (z.B. für frische Paketversionen) |
| `ocbox pull [variante]` | Proxy, Fetcher, LLM-Gateway und alle lokal vorhandenen Image-Varianten (oder eine bestimmte) aus der Registry holen, siehe [Images aktualisieren](../anleitungen/images-aktualisieren.md) |
| `ocbox homes` / `ocbox homes rm <name>` / `ocbox homes rm <ordner>` | Die Sandbox-Homes der Projekte mit ihrer Größe auflisten (mit Hinweis, wenn das Projekt nicht mehr existiert) bzw. eins löschen. `ocbox homes rm --gone` löscht alle, deren Projekt nicht mehr existiert |
| `ocbox casedir <ordner>` | Windows-Laufwerke: einen leeren case-sensitiven Ordner für ein Projekt anlegen, siehe [Projekte unter `C:\`](../einstieg/windows.md#projekte-unter-c) |
| `ocbox doctor` | Prüft Isolation (direkter Zugriff, DNS, Host über das Session-Netz, Name im TLS-Handshake), Proxy, Fetcher, LLM-Gateway, LLM-Server und Key, Images und Dialog. Die Prüfungen laufen mit den zusätzlichen Docker-Argumenten aus `OCBOX_DOCKER_ARGS`. Es nennt sie, die Einstellungen aus der Umgebung und welche Anfragen das LLM-Gateway weiterreicht. Die letzte Zeile fasst zusammen: `all good` oder die Zahl der Zeilen mit `(!)`. Mit einem Fehler endet es nur, wenn die Sandbox etwas erreicht, das sie nicht erreichen darf |
| `ocbox version` | Version von `ocbox`, dazu OpenCode-Version und Alter des Images der Standard-Variante. Es startet keine Sandbox |
| `ocbox status` | Laufen Proxy, Fetcher (mit seinem Container `ocbox-fetch-egress` für den Weg nach außen) und LLM-Gateway? Darunter jede laufende Session mit Projektordner, Image, der Zahl ihrer Anfragen an das Modell (bei Limits mit Obergrenze und Frist) und der Zahl der Web-Anfragen, die auf eine Antwort warten |
| `ocbox up` / `ocbox down` / `ocbox restart` | Proxy, Fetcher und LLM-Gateway starten, stoppen, neu starten. Nach `ocbox down` laufen offene Sessions weiter, haben aber kein Netz, kein Modell und keine Web-Tools, bis `ocbox up` (oder der nächste Start von `ocbox`) sie wieder startet. Von Hand braucht man das selten, siehe [Wann Einstellungen wirken](konfiguration.md#wann-einstellungen-wirken) |
| `ocbox setup [--no-pull]` | `ocbox` für den Benutzer installieren, Config anlegen, nach den API-Keys fragen, Images ziehen, prüfen, siehe [Was `ocbox setup` macht](../einstieg/installation.md#was-ocbox-setup-macht) |
| `ocbox uninstall [--all]` | Installation rückgängig machen: Linux löscht `~/.local/bin/ocbox` und die Vervollständigung, Windows entfernt PATH-Eintrag und Kontextmenü. Proxy, Fetcher und LLM-Gateway enden, wenn keine Session läuft. `--all` entfernt nach einer Rückfrage auch Netze, Images, die Sandbox-Homes aller Projekte, Config und Daten |
| `ocbox completion <shell>` | Skript für die Tab-Vervollständigung ausgeben (`bash`, `zsh`, `fish` oder `powershell`), siehe [Tab-Vervollständigung](#tab-vervollständigung) |

**Ausgabe umleiten:** Wonach man einen Befehl gefragt hat, geht auf die Standardausgabe, z.B. die Zeilen und das Urteil von `ocbox doctor` oder die Liste von `ocbox blocked`. Hinweise, Warnungen, Rückfragen und Fehler gehen auf die Fehlerausgabe. `ocbox doctor > doctor.txt` schreibt also alles in die Datei, was die Prüfung ergeben hat.

## Was an OpenCode geht

Die Regel ist fest und hängt nicht davon ab, welche Wörter und Optionen `ocbox` gerade kennt:

- **Alles vor `--` gehört `ocbox`.** Kennt `ocbox` ein Wort oder eine Option nicht, ist das ein Fehler, und es startet keine Session. Das gilt für Tippfehler (`ocbox statsu`), für Befehle und Optionen von OpenCode (`ocbox run`, `ocbox -c`) und für Pfade. Die Fehlermeldung nennt den Aufruf mit `--`. Auch ein Wort zu viel hinter einem Befehl ist ein Fehler (`ocbox doctor --fix`, `ocbox up extra`): Der Befehl läuft dann nicht, die Meldung zeigt seinen Aufruf.
- **Alles nach `--` geht an OpenCode:** `ocbox -- -c`, `ocbox -- run "…"`, `ocbox -- run -m selfhosted/<schlüssel> "…"`, `ocbox -- models`, `ocbox -- --help`.

Ein anderer Ordner als der aktuelle geht nur mit `ocbox open <ordner>`.

## Tab-Vervollständigung

`ocbox` vervollständigt seine eigenen Befehle, Unterbefehle (`ocbox project init`, `ocbox homes rm`), Varianten und Optionen, auch `--variant` und die Variante dahinter (`ocbox --variant node shell`). Hinter `--` bietet die Shell Dateinamen an.

- **fish:** `ocbox setup` legt `~/.config/fish/completions/ocbox.fish` an, die `ocbox completion fish` aufruft. Ohne `ocbox setup`: `ocbox completion fish | source` in `~/.config/fish/config.fish`.
- **bash:** `ocbox setup` schreibt `~/.local/share/bash-completion/completions/ocbox`, das Paket `bash-completion` lädt sie beim ersten Tab. Ohne das Paket: `eval "$(ocbox completion bash)"` in `~/.bashrc`.
- **zsh:** `source <(ocbox completion zsh)` in `~/.zshrc`, nach `compinit`.
- **PowerShell** (Windows PowerShell 5.1 und PowerShell 7): die Zeile `ocbox completion powershell | Out-String | Invoke-Expression` ins Profil schreiben (`notepad $PROFILE`, die Datei bei Bedarf anlegen) und ein neues Terminal öffnen. `ocbox setup` ändert das Profil nicht, es nennt die Zeile am Ende seiner Ausgabe. Sind Skripte auf dem Rechner per Richtlinie gesperrt, lädt PowerShell das Profil nicht. Die Zeile lässt sich dann in einer laufenden PowerShell von Hand eingeben und gilt für dieses eine Fenster. Tab blättert durch die Vorschläge, `Strg+Leertaste` zeigt sie mit Beschreibung. Windows PowerShell 5.1 vervollständigt ein angefangenes `-` nicht, dort Tab vor dem Tippen der Option drücken.

Eine eigene Datei an diesen Stellen, die nicht von `ocbox` stammt, lässt `ocbox setup` stehen und sagt das.

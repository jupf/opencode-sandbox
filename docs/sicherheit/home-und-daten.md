# Home und Daten

Wo Verläufe, Caches, Keys und Logs liegen und wie lange.

## Home pro Projekt

`/home/dev` ist pro Projekt getrennt (Projekt = Git-Wurzel, sonst der Ordner): unter Linux ein Ordner `~/.local/share/opencode-sandbox/homes/<projekt>-<hash>` (nur für den eigenen Benutzer lesbar), unter Windows ein Docker-Volume `ocbox-home-<projekt>-<hash>`. Ein gemeinsames Home würde jedem Projekt die OpenCode-Datenbank mit den Verläufen aller anderen Projekte zeigen, Plugins/Agents/Commands in `~/.config/opencode` und Shell-rc-Dateien wären für alle künftigen Sessions schreibbar, und Caches, die beim Lesen nicht neu geprüft werden (`~/.m2`, Gradle, `~/.nuget/packages`), ließen sich vergiften. Der Preis: Pakete werden pro Projekt neu geladen und belegen mehrfach Platz. `ocbox homes` zeigt die Homes, `ocbox homes rm` löscht eins.

In das Home mountet `ocbox` zwei Dateien, die `opencode.jsonc` des Benutzers und die `.gitconfig`. Liegt an einer der beiden Stellen ein Symlink, den eine frühere Session angelegt hat, startet unter Linux keine Session: Docker würde ihm folgen und die Datei im Container woanders einhängen, z.B. über der Managed Config.

Innerhalb eines Projekts bleibt das Home, was es ist: ein Ort, an dem etwas liegen bleibt. Aus `~/.config/opencode` lädt OpenCode in jeder Session Agents, Commands, Plugins, Skills und eine `AGENTS.md`. Was eine Prompt-Injection den Agenten dort ablegen lässt, wirkt in der nächsten Session des Projekts weiter und kann dort wieder um Freigaben bitten. Die Grenze nach außen ändert das nicht.

`ocbox` macht es sichtbar: Es merkt sich neben dem Home (für die Sandbox nicht erreichbar) Pfad und Hash jeder Datei dieses Ordners und meldet am Ende einer Session, welche neu oder geändert sind. Dasselbe prüft es bei jedem Start, für den Fall, dass eine Session ohne ihre Schlussprüfungen endete oder noch läuft. Gemeldet wird einmal, danach gilt der neue Stand. Sieht `ocbox` ein Home zum ersten Mal, merkt es sich nur den Stand. Nicht verglichen werden `node_modules` (Pakete, die ein Plugin nachlädt), Dateien jenseits der ersten 2000 und die `opencode.jsonc` des Benutzers, die read-only darüber gemountet ist. Gelesen wird nur innerhalb des Homes. Ein Symlink zählt mit seinem Ziel als Text: Was dahinter liegt, vergleicht `ocbox` nicht, und die Meldung nennt ihn mit Ziel und diesem Hinweis. Unter Windows liegt das Home in einem Docker-Volume, das `ocbox` ohne einen eigenen Container nicht lesen kann: Dort gibt es diese Meldung nicht.

## Was liegen bleibt

Config-Ordner ist `~/.config/opencode-sandbox`, Datenordner `~/.local/share/opencode-sandbox` (unter Windows `%APPDATA%\opencode-sandbox` und `%LOCALAPPDATA%\opencode-sandbox`). Die Dateien mit Keys und Tokens darin sind unter Linux nur für den eigenen Benutzer lesbar.

| Was | Wo | Wie lange |
|---|---|---|
| Keys (LLM-Server, Suchanbieter) | `env` im Config-Ordner | bis man sie dort löscht oder bis `ocbox uninstall --all` |
| Kopien der Keys für LLM-Gateway und Fetcher | `run/` im Datenordner und die beiden Container | bis `ocbox uninstall` |
| Token einer Session, Zahl ihrer Anfragen | `run/` im Datenordner | bis zum Ende der Session, nach einem Abbruch bis zum nächsten Start |
| Verläufe von OpenCode, Caches, alles andere aus dem Home der Sandbox | Home des Projekts | bis `ocbox homes rm` oder `ocbox uninstall --all` |
| Ordner, Netz und Zeiten jeder Session | `session-history/` im Datenordner | 7 Tage, dann bis zum nächsten Start |
| Freigaben: Hosts, Ports, Projekt-Images | Config-Ordner, Projekt-Images im Datenordner | bis man sie zurücknimmt oder bis `ocbox uninstall --all` |
| Angefragte Hosts, bei HTTP mit Pfad (Proxy), URLs ohne Query-Werte (Fetcher), Pfade der LLM-Anfragen ohne Inhalt (Gateway) | Logs der Container in Docker | höchstens 30 MB je Container, bis er ersetzt wird |
| Prompts und Antworten | beim LLM-Server und im Home des Projekts, nicht im Gateway | bestimmt der LLM-Server bzw. `ocbox homes rm` |
| Ausgabe der Session im Terminal | nirgends | |

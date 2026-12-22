# Konfiguration

Alles liegt unter `~/.config/opencode-sandbox/` (Windows: `%APPDATA%\opencode-sandbox\`). `ocbox setup` (ruft auch der Installer auf) legt fehlende Dateien aus Vorlagen an und überschreibt nichts. Für eine frische Datei die alte umbenennen und `ocbox setup` erneut ausführen.

- `env`: `OCBOX_LLM_API_KEY`, der API-Key des LLM-Servers. Er landet nur im LLM-Gateway, nicht in der Sandbox, siehe [LLM-Gateway](../sicherheit/llm-gateway.md). Dazu optional die Websuche für `research_search`: `OCBOX_SEARCH_PROVIDER` (`tavily`, `brave`, `exa` oder `kagi`) und `OCBOX_SEARCH_API_KEY`, der API-Key dieses Anbieters. In der Vorlage sind beide leer, `ocbox setup` fragt danach. Beide landen nur im Fetcher-Container, nicht in der Sandbox. Fehlt eins davon (oder ist der Anbieter unbekannt), bietet der Fetcher `research_search` gar nicht an, das Tool steht dann nicht im Kontext des Agenten. `ocbox doctor` zeigt, ob die Suche an ist. Eine Änderung wirkt beim nächsten Start von `ocbox`, siehe [Wann Einstellungen wirken](#wann-einstellungen-wirken).
- `settings` (Format `KEY=value`, Umgebungsvariablen `OCBOX_*` haben Vorrang). Die Schlüssel:
    - `OCBOX_DEFAULT_VARIANT`: Image-Variante, siehe [Varianten](../anleitungen/varianten.md)
    - `OCBOX_MEMORY`, `OCBOX_CPUS`, `OCBOX_PIDS`: Ressourcen der Sandbox. Swap bekommt sie zu `OCBOX_MEMORY` nicht dazu. `OCBOX_PIDS` ist die Höchstzahl der Prozesse und Threads (Standard `4096`)
    - `OCBOX_TMP_SIZE`: Größe von `/tmp` und von `/var/tmp` in der Sandbox (Standard `4g` je Ordner). Beide liegen im Arbeitsspeicher und zählen zu `OCBOX_MEMORY`
    - `OCBOX_NETWORK_POOL`: Adressbereich der Docker-Netze von `ocbox`, z.B. `10.213.0.0/16`, statt des Bereichs aus den Images. `docker` überlässt die Wahl Docker. Siehe [Adressbereich der Netze](../sicherheit/netzwerk.md#adressbereich)
    - `OCBOX_DOCKER_ARGS`: zusätzliche `docker run`-Argumente, z.B. Umgebungsvariablen (`-e FOO=bar`). Werte mit Leerzeichen in Anführungszeichen: `OCBOX_DOCKER_ARGS='-e "FOO=a b"'`. Die Argumente stehen bei jedem Start in der Statuszeile. Nehmen sie der Sandbox einen Teil weg (`--privileged`, `--cap-add`, `-v`, `--network`, `--security-opt` und ähnliche), warnt `ocbox` beim Start, und `ocbox doctor` prüft mit ihnen
    - `OCBOX_GITCONFIG`: Was die Sandbox von der Git-Konfiguration des Hosts bekommt. `safe` (Standard) Name, E-Mail, Zeilenenden (`core.autocrlf`) und weitere harmlose Einstellungen, `full` die ganze System- und Benutzerkonfiguration, `none` nichts. Warum, steht unter [Bekannte Grenzen](../sicherheit/grenzen.md#geheimnisse-in-der-sandbox)
    - `OCBOX_GIT_SCAN=0`: nur das eigene `.git` des Projekts schützen und nicht nach weiteren und neuen Repos im Ordner suchen (z.B. bei sehr großen Ordnern auf langsamen Laufwerken)
    - `OCBOX_EDITOR_READONLY=1`: `.vscode/` und `.idea/` im Projektordner sind in der Sandbox read-only, siehe [Einstellungen des Editors](../sicherheit/git-und-editor.md#einstellungen-des-editors)
    - `OCBOX_CASE_SENSITIVE=0`: auf Windows-Laufwerken beim Start keine (leeren) Ordner case-sensitiv stellen, siehe [Projekte unter `C:\`](../einstieg/windows.md#projekte-unter-c)
    - `OCBOX_DIALOG_POSITION=0`: Dialog nicht an der letzten Position öffnen (Linux: nicht über X11)
    - `OCBOX_DIALOG_BELL=0`: keine Terminal-Glocke, wenn eine Web-Anfrage 30 Sekunden auf eine Antwort wartet
    - `OCBOX_DIALOG_KEYBOARD=1`: Der Dialog lässt sich auch per Tastatur beantworten, „Deny“ ist der Standard-Button. Ohne die Einstellung geht es nur mit der Maus, siehe [Der Freigabe-Dialog](../anleitungen/web-freigabe.md)
    - `OCBOX_FETCH_SEARCH_RESULTS=0`: Auch die Treffer einer erlaubten Suche fragen einzeln, siehe [Der Freigabe-Dialog](../anleitungen/web-freigabe.md)
    - `OCBOX_UPDATE_CHECK=0`: beim Start nicht nach neueren Images fragen, siehe [Images aktualisieren](../anleitungen/images-aktualisieren.md)
    - `OCBOX_FETCH=0`: die Web-Tools abschalten (kein Fetcher, kein Dialog)
    - `OCBOX_REGISTRY`: leer für lokal gebaute Images. Ein `ocbox` mit eingebauter Registry nimmt sonst nur diese, eine andere ist ein Fehler. Siehe [Image-Tags und Registry](../entwicklung/wrapper.md#image-tags-und-registry)
    - `OCBOX_REPO`: der Repo-Checkout, aus dem `ocbox build` die Images baut. `ocbox setup` trägt ihn ein, wenn es aus einem Checkout läuft
- `opencode.jsonc`: nur persönliche bzw. Team-Einstellungen (Agents, Commands, Permissions). Provider und Modelle sind im Image festgelegt, siehe [Managed Config](../sicherheit/managed-config.md).

## Nur in der Umgebung

Diese Variablen gelten nicht in `settings`:

- `OCBOX_VARIANT`: Image-Variante für einen einzelnen Start, siehe [Image-Varianten](../anleitungen/varianten.md)
- `OCBOX_CONFIG_DIR` und `OCBOX_DATA_DIR`: ein anderer Config- bzw. Datenordner. Der Start nennt sie, siehe [Was für eine Session gilt](../sicherheit/session.md#was-für-eine-session-gilt)

## Modelle

LLM-URL und Modelle sind Teil des Images (Managed Config), nicht der Settings. Images aus der Team-Registry bringen sie mit. Wer selbst baut, trägt die URL in `build.conf` und die Modelle in `image/opencode/models.jsonc` im Repo ein, siehe [Build-Konfiguration](../entwicklung/build.md). Im laufenden OpenCode wechselt man das Modell mit `/models`. Reicht der Kontext eines Modells nicht, hilft ein zweiter Eintrag mit größerem Limit, siehe [Mehr Kontext bei Bedarf](../entwicklung/build.md#grosser-kontext).

## Prüfen mit `ocbox doctor`

`ocbox doctor` zeigt, ob alles passt: Isolation, ob der Proxy den Namen im TLS-Handshake prüft, ob der LLM-Server über das LLM-Gateway erreichbar ist und den Key annimmt, ob `OCBOX_LLM_API_KEY` gesetzt ist, ob die Registry neuere Images hat und wie Web-Anfragen freigegeben werden. Mit einem Fehler endet es nur, wenn die Isolation nicht hält. Probleme mit dem LLM-Server markiert es mit `(!)` und nennt den Handgriff, z.B. den Key in `env` prüfen.

## Wann Einstellungen wirken

- `settings` und `opencode.jsonc` liest `ocbox` bei jedem Start einer Session.
- Die Keys in `env` (LLM-Server, Websuche), `OCBOX_FETCH_SEARCH_RESULTS` und neue Images betreffen Proxy, Fetcher und LLM-Gateway, die über Sessions hinweg laufen. `ocbox` merkt beim Start, dass sie mit einem älteren Stand laufen, und startet sie selbst neu, wenn gerade keine Session läuft.
- `ocbox forward` und `ocbox unforward` gelten ab der nächsten Session des Projekts.
- Läuft eine Session, bleiben sie, weil ein Neustart deren Downloads und wartende Web-Anfragen abbricht. `ocbox` sagt das in einer Zeile. Dann nach den Sessions `ocbox restart`, oder einfach warten: Der nächste Start ohne laufende Session erledigt es.

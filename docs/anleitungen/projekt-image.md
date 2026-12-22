# Eigenes Image pro Projekt

Reicht keine Variante, bringt das Projekt ein eigenes Dockerfile mit, das auf der Variante aufsetzt:

```bash
ocbox project init java      # legt .sandbox/Dockerfile, .sandbox/config (variant=java) und .sandbox/allowlist.txt (ohne Einträge, die Registries auskommentiert) an
```

```dockerfile
# check=skip=InvalidDefaultArgInFrom
ARG OCBOX_BASE
FROM ${OCBOX_BASE}
RUN apt-get update && apt-get install -y --no-install-recommends graphviz \
    && rm -rf /var/lib/apt/lists/*
```

- `ocbox` setzt `OCBOX_BASE` auf das Image der Variante und baut beim Start. Das Image heißt `opencode-sandbox-project:<projekt>-<hash>`. Der Hash geht über alle Dateien in `.sandbox/` (ohne `config` und `allowlist.txt`) und die ID des Basis-Images. Neu gebaut wird also nur, wenn sich das Dockerfile, eine Datei daneben oder das Basis-Image ändert (z.B. nach `ocbox pull`). Ältere Images des Projekts räumt `ocbox` danach weg.
- Build-Context ist `.sandbox/` (ohne `config` und `allowlist.txt`). Dateien für `COPY` legt man also dorthin. Symlinks sind nicht erlaubt.
- Der Build läuft als root. Die Session läuft danach wie immer als eigener Benutzer.
- Ein Dockerfile ohne Build-Schritte (nur `ARG`, `FROM` und Kommentare, wie die Vorlage) ignoriert `ocbox` mit einer Warnung und nimmt das Image der Variante.
- **Freigabe:** Vor dem ersten Build und nach jeder Änderung zeigt `ocbox` im Terminal, was sich seit der letzten Freigabe geändert hat, und fragt `Build this image? [y/N]`. Ohne Terminal (z.B. in einem Skript) startet nichts, dann einmal `ocbox build --project` im Terminal aufrufen. Warum, steht unter [Projekt-Images](../sicherheit/projekt-images.md).
- `/etc/opencode` (Managed Config), `opencode`, Entrypoint und Startbefehl setzt `ocbox` nach dem Build wieder auf den Stand des Basis-Images. Änderungen daran im Dockerfile wirken nicht.
- Downloads während des Builds laufen **nicht** über die Allowlist, sondern direkt über die Docker-Engine.

## Mit der KI erstellen

In der Session ist `.sandbox/` read-only. Die KI kann es lesen, aber nicht ändern. Dafür gibt es den Entwurfsordner `.sandbox/draft/`, der in der Session schreibbar ist:

1. Die KI legt dort die Dateien ab, die neu sind oder sich ändern sollen (`Dockerfile`, `allowlist.txt`, `config`, Dateien für `COPY`), mit denselben Pfaden wie in `.sandbox/`. Wie das geht, weiß sie aus dem Skill `sandbox-image` im Image.
2. Im Projektordner `ocbox project apply` ausführen. `ocbox` zeigt alle Änderungen auf einmal und fragt `Apply these changes (and allow …, build the image)? [y/N]`. Bei mehreren Dateien steht oben die Liste der Dateien, darunter folgt jede Datei in ihrem eigenen Abschnitt. Im Terminal ist der Diff farbig: Dateinamen als Balken, neue Zeilen grün, entfernte rot, Dockerfile-Anweisungen und Kommentare hervorgehoben (`NO_COLOR=1` schaltet die Farben ab). Das `Dockerfile` steht immer vollständig da. Von anderen Dateien zeigt der Diff höchstens 200 Zeilen und von Binärdateien nichts, solche Dateien listet `ocbox` am Ende unter `!!! Not shown in full`. Die sollte man vor dem „y“ selbst ansehen.
3. Vor der Frage prüft `ocbox`, ob das Basis-Image der Variante da ist, die nach dem Übernehmen gilt (der Entwurf kann sie in `config` ändern). Fehlt es, übernimmt `ocbox` nichts, der Entwurf bleibt stehen und die Meldung nennt `ocbox build <variante>` (mit Registry holt `ocbox` das Image vorher). Nach einem „y“ kopiert `ocbox` die Dateien nach `.sandbox/`, gibt die Hosts, die die Frage genannt hat, für das Projekt frei, merkt sich das Image als freigegeben und baut es sofort. Der nächste Start fragt deshalb nicht noch einmal. Der Entwurf ist danach leer.
4. Die Ausgabe des Builds steht in `.sandbox/draft/build.log`, die letzte Zeile beginnt mit `RESULT:`. Die KI kann sie lesen und bei einem Fehler einen neuen Entwurf schreiben.
5. `ocbox` neu starten (z.B. `ocbox -- -c`), erst dann läuft die Session mit dem neuen Image.

Beim Start in der Projektwurzel legt `ocbox` `.sandbox/draft/` mit einer `.gitignore` (`*`) an, falls es fehlt. Git sieht davon nichts. Wartet ein Entwurf, weist `ocbox` beim Start darauf hin. Löschen kann ein Entwurf nichts, eine Datei in `.sandbox/` entfernt man selbst. Symlinks im Entwurf lehnt `ocbox` ab, und alles, was `ocbox` im Entwurf liest, schreibt oder löscht (auch `build.log`), bleibt in diesem Ordner, selbst wenn die KI während der Rückfrage einen Ordner darin gegen einen Symlink tauscht.

---
name: sandbox-image
description: Draft a project image for this sandbox (.sandbox/Dockerfile on top of a variant), the project's variant or the hosts it needs (.sandbox/allowlist.txt). You cannot write .sandbox/ itself; you write a draft in .sandbox/draft/ and the user takes it over with `ocbox project apply`. Load it when the project needs system packages, tools, another language version or network hosts the sandbox does not have.
---

# Projekt-Image, Variante und Hosts als Entwurf

Grundlagen zur Sandbox stehen im Skill `sandbox`.

## Erst prüfen, ob es ein Image braucht

1. **Andere Variante:** `base`, `node`, `java`, `dotnet`, `full`, `browser` (Node.js mit Chromium und Playwright MCP). Reicht eine davon, genügt `variant=<name>` in `config`.
2. **Nur ein Host fehlt:** Dann genügt ein Eintrag in `allowlist.txt` oder `ocbox allow <host>` durch den Nutzer.
3. **Projektabhängigkeiten** (npm, pip/uv, Maven, NuGet) installiert das Projekt selbst im Projektordner oder im Home. Dafür braucht es kein Image.
4. Ein **Image** braucht es für Systempakete (`apt`), Werkzeuge außerhalb der Paketmanager oder eine andere Version einer Sprache bzw. eines SDK.

## Wie es abläuft

- `.sandbox/` im Projekt ist für dich **read-only**. Lies zuerst, was dort schon liegt: `Dockerfile`, `config`, `allowlist.txt` und Dateien, die das Dockerfile kopiert. Siehst du `.sandbox/` nicht, wurde die Session in einem Unterordner gestartet. Dann bitte den Nutzer, `ocbox` in der Projektwurzel zu starten.
- Schreib deine Änderungen nach **`.sandbox/draft/`**, mit denselben Pfaden wie in `.sandbox/`. Leg dort nur die Dateien ab, die neu sind oder sich ändern sollen, jeweils mit **vollständigem Inhalt** (kein Patch). Löschen kannst du über den Entwurf nichts. Symlinks sind nicht erlaubt. `build.log` und `.gitignore` in `draft/` gehören `ocbox`, die fasst du nicht an.
- Dann sagst du dem Nutzer, er soll **im Projektordner auf dem Host `ocbox project apply`** ausführen. `ocbox` zeigt alle Änderungen als Diff, fragt einmal und übernimmt dann alles. Die Hosts aus der `allowlist.txt` des Entwurfs werden für das Projekt freigegeben, und das Image wird sofort gebaut. Danach ist der Entwurf leer.
- Die Ausgabe des Builds steht anschließend in **`.sandbox/draft/build.log`**. Die letzte Zeile beginnt mit `RESULT:` und sagt, ob der Build geklappt hat. Lies sie, wenn der Nutzer sich meldet.
- **Build fehlgeschlagen:** Die Dateien sind trotzdem schon in `.sandbox/` übernommen. Kopiere die betroffene Datei aus `.sandbox/` nach `.sandbox/draft/`, korrigiere sie dort und bitte wieder um `ocbox project apply`.
- **Das neue Image gilt erst ab dem nächsten Start.** Deine laufende Session hat noch das alte. Der Nutzer beendet OpenCode und startet `ocbox` neu (`ocbox -- -c` setzt die Sitzung fort).
- Selbst bauen oder testen kannst du nicht, in der Sandbox gibt es kein Docker. Schreib deshalb vorsichtig und nimm Paketnamen, die du sicher kennst. Im Zweifel schlägst du sie mit `research_fetch` nach (der Nutzer muss jede URL freigeben).

## Die Dateien

**`Dockerfile`** setzt immer auf dem Image der Variante auf:

```dockerfile
# check=skip=InvalidDefaultArgInFrom
ARG OCBOX_BASE
FROM ${OCBOX_BASE}

RUN apt-get update && apt-get install -y --no-install-recommends \
        graphviz \
    && rm -rf /var/lib/apt/lists/*
```

- Behalte `ARG OCBOX_BASE` und `FROM ${OCBOX_BASE}` bei. `ocbox` setzt dafür das Image der Variante aus `config` ein. Das Basis-Image ist Debian (trixie).
- Der Build läuft als root. Die Session läuft später als normaler Benutzer (UID 1000 bzw. die UID des Nutzers), Home `/home/dev`. Installiere deshalb systemweit (`/usr/local`, `/opt`) und nicht nach `/root` oder `/home/dev`, denn das Home wird zur Laufzeit ersetzt.
- Build-Kontext ist `.sandbox/` ohne `config`, `allowlist.txt` und `draft/`. Dateien für `COPY` legst du also nach `.sandbox/draft/<pfad>` und kopierst sie mit `COPY <pfad> /ziel`.
- Downloads beim Build laufen **nicht** über die Allowlist, sondern direkt über die Docker-Engine des Nutzers. Lade nur von offiziellen Quellen, mit fester Version und, wo möglich, mit Prüfsumme (`sha256sum -c`). Keine Secrets ins Image.
- `/etc/opencode`, `opencode`, `ENTRYPOINT` und `CMD` stellt `ocbox` nach dem Build wieder her. Änderungen daran wirken nicht, versuch es also gar nicht erst.
- Fasse `apt-get update` und `install` in einem `RUN` zusammen und räum `/var/lib/apt/lists` auf.
- Setze `ENV` für Werkzeuge, die nicht in `/usr/local/bin` liegen (z.B. `ENV PATH=/opt/tool/bin:$PATH`).
- Ein Dockerfile nur mit `ARG`, `FROM` und Kommentaren ignoriert `ocbox` und nimmt das Image der Variante.

**Playwright-Version** (nur Variante `browser`): Die eigenen End-to-End-Tests des Projekts brauchen den Chromium-Build ihrer Playwright-Version. Die Vorlage von `ocbox project init browser` hat dafür einen auskommentierten Block. Aktiv sieht er so aus:

```dockerfile
# check=skip=InvalidDefaultArgInFrom
ARG OCBOX_BASE
ARG PLAYWRIGHT_VERSION=1.66.0
FROM mcr.microsoft.com/playwright:v${PLAYWRIGHT_VERSION}-noble AS playwright
RUN rm -rf /ms-playwright/firefox-* /ms-playwright/webkit-*

FROM ${OCBOX_BASE}
COPY --from=playwright /ms-playwright/ /ms-playwright/
```

- Die Version ist genau die von `@playwright/test` (bzw. `playwright`) im Lockfile des Projekts (`package-lock.json`, `pnpm-lock.yaml`, `yarn.lock`), nicht der Bereich aus `package.json`.
- Der Chromium des Images bleibt daneben erhalten, die Browser-Tools funktionieren weiter.
- Ändert das Projekt seine Playwright-Version, schreibst du einen neuen Entwurf mit der neuen Version.

**`config`** (nicht im Build-Kontext):

```
variant=java
```

**`allowlist.txt`** ist die Liste der Hosts, die das Projekt für Programme in der Sandbox braucht, eine Zeile pro Host. Dazu gehören auch die Paket-Registries (`registry.npmjs.org`, `pypi.org` und `files.pythonhosted.org`, `repo.maven.apache.org`, `api.nuget.org`, …): Von Haus aus ist keine freigegeben, und die Vorlage von `ocbox project init` nennt sie nur als Kommentar. Pakete, die das Projekt immer braucht, installierst du im `Dockerfile`, denn was in einer Session installiert wird, ist mit ihr weg. Trag eine Registry nur ein, wenn das Projekt sie während der Session wirklich braucht. `#` leitet einen Kommentar ein. `.example.com` schließt Subdomains ein, `host:4000` gibt nur diesen Port frei, ohne Port gelten 80 und 443. Einträge, die mehr öffnen als einen Host, übernimmt `ocbox` aus der Datei nicht: eine ganze Top-Level-Domain (`.com`), ein Netz größer als /16, einen Namen ohne Punkt, `localhost` und `host.docker.internal`. Für den Build selbst ist das nicht nötig, nur für die Session.

## Was du dem Nutzer sagst

Fass kurz zusammen, was im Entwurf steht und warum. Dann nennst du den Schritt: „Bitte führe im Projektordner `ocbox project apply` aus und prüfe den Diff. Danach `ocbox` neu starten.“

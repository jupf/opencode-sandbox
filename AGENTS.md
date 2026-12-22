# Arbeiten an diesem Repo

Für KI-Agenten und Menschen, die hier Code oder Doku ändern. Diese Datei ist der Einstieg: was es gibt, wie man prüft, was zu einer Änderung dazugehört. Die Tiefe steht in der Doku unter `docs/`, für die Arbeit am Repo vor allem in [Development](docs/development/index.md).

Nicht zu verwechseln mit `image/opencode/AGENTS.md`: Jene Datei enthält die Hinweise für die KI in einer Sandbox-Session und kommt ins Image.

## Was das ist

`ocbox` startet OpenCode in einem Docker-Container. Gemountet ist nur der Projektordner, ins Netz geht es nur über einen Allowlist-Proxy, Web-Abrufe gibt ein Mensch auf dem Host frei, der Key des LLM-Servers liegt nur im Gateway. Was die Sandbox zusagt, steht in [Guarantees and non-guarantees](docs/security/guarantees.md), wie sie gebaut ist und warum, auf den Seiten ab [Architecture overview](docs/security/index.md). Jede Änderung wird daran gemessen.

## Die Teile

| Ordner | Was | Sprache |
|---|---|---|
| `cmd/ocbox`, `internal/oc` | Wrapper `ocbox` auf dem Host, ruft die `docker`-CLI auf | Go, nur Standardbibliothek |
| `llm/` | LLM-Gateway (Container `ocbox-llm`), eigenes Go-Modul | Go, nur Standardbibliothek |
| `fetch/` | Fetcher (Container `ocbox-fetch`, `ocbox-fetch-egress`): MCP-Server für Abruf und Suche, Freigabe auf dem Host | Python |
| `proxy/` | Squid mit Allowlist (Container `ocbox-proxy`) | Squid-Config, Shell |
| `image/` | Sandbox-Image mit Varianten, Managed Config und Skills von OpenCode | Dockerfile, Shell |
| `config/` | Vorlagen für Settings und `.sandbox/`, ins Binary eingebettet | |
| `scripts/` | Tests mit echten Containern, Pflege der Pins | Bash |
| `ci/` | drei CI-Beispiele zum Veröffentlichen, laufen in diesem Repo nicht | |
| `docs/` | die Doku, `zensical.toml` baut daraus die Webseite | Markdown, englisch |
| `tools/Dockerfile` | Sammelstelle gepinnter Tool-Images, wird nie gebaut | |

Was die Teile miteinander vereinbaren (Namen, Dateien, Umgebungsvariablen), steht in [Interfaces](docs/development/interfaces.md). Ändert sich eine Seite eines Vertrags, gehört die andere in denselben Pull Request.

Warum manches bewusst so ist, steht in [Decisions](docs/development/decisions.md). Vor einer „Verbesserung“ dort nachsehen.

## Prüfen

```bash
make vet test          # gofmt, go vet (auch für Windows), alle Go-Tests beider Module
make lint              # staticcheck (Go, auch für Windows) und ruff (Python, Regeln in ruff.toml)
make docker-test       # dasselbe ohne lokales Go
make test-race         # mit Race Detector, so läuft es in der CI
```

Fetcher (Python-Version wie in `fetch/Dockerfile`):

```bash
python -m venv /tmp/fetch-venv && /tmp/fetch-venv/bin/pip install --require-hashes --only-binary :all: -r fetch/requirements.txt
cd fetch && /tmp/fetch-venv/bin/python -m unittest test_server
```

Shell-Skripte: `shellcheck -S warning` mit der Dateiliste aus `.github/workflows/ci.yml`.

Doku: `make docs` baut die Webseite und bricht bei einer Warnung ab, `make docs-serve` zeigt sie auf `http://localhost:8000`. Beides braucht Python ≥ 3.11.

Was nur mit Docker und Netz geht, und sonst erst die CI zeigt:

- `scripts/test-isolation.sh`: baut die Images, startet echte Sessions und versucht von innen, was nicht gehen darf (CI-Job `isolation`). Wer Mounts, Netze, Images oder Meldungen ändert, die das Skript erwartet, passt es an und sieht nach dem Push in den Job.
- `scripts/test-proxy.sh` (echter Squid, braucht root), `scripts/test-browser.sh` (Variante `browser`).
- Windows-Code (`*_windows.go`): lokal nur `GOOS=windows go vet ./...`, die Tests laufen im CI-Job `test-windows`.

Ohne dass sich eine Datei geändert hat, einen grünen Lauf nicht wiederholen.

## Regeln im Code

- **Keine fremden Go-Module**, in beiden Modulen. Neue Python-Pakete nur über `fetch/requirements.in` und `make fetch-lock`.
- **Alles von außen ist gepinnt** (Images mit Digest, Actions mit Commit-SHA, Downloads mit SHA256). Ein neues Tool-Image kommt als `FROM`-Zeile nach `tools/Dockerfile`.
- **Kommentare** sind englisch und nennen den Grund, nicht das Was.
- **Eine Datei pro Thema** in `internal/oc`: `app.go` enthält `App`, die Ausgabe und die Verteilung der Befehle, ein Befehl steht in der Datei seines Themas (`run.go`, `infra.go`, `allowcmd.go`, `build.go`, `doctor.go`). Was kein eigenes Thema hat, kommt nicht nach `app.go`, sondern in eine neue Datei.
- **Tests liegen neben dem Code**, in der Datei mit dem Namen der Quelldatei (`forward_test.go` zu `forward.go`), nie in einer Datei, die nach einem Review oder einem Pull Request heißt. Abläufe mit Docker testet das falsche `docker` aus `internal/oc/fakedocker_test.go` (`newFakeDocker(t).on(prefix, exit, out)`).
- **Regeln als Tests:** Was zwischen zwei Dateien gleich bleiben muss, bekommt einen Test, der beide liest. Vorbilder: `TestSandboxSkillKnowsAllCommands`, `TestMessageFirstLines`, `TestHelpWidth`, `TestSettingsAreDocumented`, `TestBuildArgumentsAreKnownEverywhere`.
- **Nie einen Test abschalten oder lockern, damit er grün wird.** Passt eine Erwartung nicht mehr, steht im Pull Request, warum.

## Checklisten

### Neues oder umbenanntes Kommando

1. `ocCommands`, die Verteilung in `App.Main` und bei fester Höchstzahl an Argumenten `maxArgs` (`internal/oc/app.go`)
2. `commandHelp` und die Übersicht (`internal/oc/help.go`), alles in 80 Spalten
3. Vervollständigung (`internal/oc/completion.go`), für alle vier Shells
4. `image/opencode/skills/sandbox/SKILL.md`, sonst schlägt `TestSandboxSkillKnowsAllCommands` fehl
5. Doku: die Tabelle in `docs/reference/commands.md`
6. Ergebnis eines Befehls auf die Standardausgabe (`a.say`, `a.report`), alles andere auf die Fehlerausgabe

### Neue Einstellung (`OCBOX_*`)

1. Feld in `Settings` mit Kommentar, der den Schlüssel nennt, und ein Eintrag in der Tabelle `settings` mit Schlüssel, Standard und Setter (`internal/oc/settings.go`)
2. Schützt sie den Rechner oder bestimmt sie, welche Images laufen: im Eintrag auch `guard`. Dann zeigt der Start, wenn die Umgebung sie anders setzt als die Datei
   Gilt sie für einen einzelnen Start und soll deshalb nicht in der Datei stehen: `envOnly` mit dem Hinweis, was die Datei stattdessen hat
3. `config/settings.example`, auskommentiert mit ihrem Standard
4. Doku: `docs/reference/configuration.md`, bei einer Schutzfunktion auch die Seite zum Thema unter `docs/security/` und die Tabelle in `docs/security/guarantees.md`
5. Wenn die KI in der Sandbox sie kennen sollte: `image/opencode/skills/sandbox/SKILL.md`
6. Was beim Bauen feststeht (LLM-URL, Modelle, Adressbereich), ist keine Einstellung des Benutzers, sondern steht in `build.conf` und kommt ins Image

`TestSettingsAreDocumented` prüft 1, 3 und die erste Datei aus 4.

### Neue Meldung

Alles, was `ocbox` über einen Zustand sagt, ist eine `Message` (`internal/oc/message.go`): `note("…").at(…).do("…").why("warnings")`.

1. Die erste Zeile sagt zuerst, was los ist, nie zuerst eine Zahl, einen Pfad oder einen Namen. Eine Anzahl steht am Ende in Klammern (`counted`)
2. Ihre ersten drei Wörter unterscheiden sie von jeder anderen Meldung, ohne Werte passt sie in 80 Spalten
3. Pfade, Hosts und Namen stehen in `at`, der Hinweis in `do`, nie hinter einem Gedankenstrich in der ersten Zeile
4. Ausgeben mit `a.warn` (Sicherheitswarnung vor dem Start), `a.caution`, `a.tell` oder `a.info`
5. Mit `why("warnings")` muss die Seite `ocbox help warnings` die Meldung mit ihren ersten Wörtern nennen
6. Erwartet `scripts/test-isolation.sh` den alten Text, dort mitziehen

`TestMessageFirstLines` und `TestWhyLeadsToThePage` prüfen 1, 2 und 5.

### Neue Prüfung am Ende einer Session

Sie ist ein Eintrag in `endChecks` (`internal/oc/endchecks.go`), an der Stelle, an der ihre Meldung erscheinen soll.
Lässt sie sich nachholen, wenn eine Session ohne `ocbox` endete, bekommt der Eintrag `late: true`. Sonst sagt ein Kommentar am Eintrag, warum nicht.
Was sie über die Session wissen muss, kommt in `sessionRecord` (`internal/oc/sessions.go`), nur das steht beim Nachholen zur Verfügung (`TestLateEndChecksNeedOnlyTheRecord`).
Den Ablauf eines Starts teilt `App.Run` (`internal/oc/run.go`) in vier Schritte: `planSession`, `confirmStart`, `sessionOptions`, `runSession`.

### Änderung an Images oder Abhängigkeiten

- Neues Build-Argument: `build.conf.example`, `ocbox build` (`internal/oc/build.go`), das Dockerfile, `scripts/test-isolation.sh` und die drei Dateien in `ci/`. `TestBuildArgumentsAreKnownEverywhere` prüft die Vorlage, das Dockerfile und `ci/`
- Die Python-Version des Fetchers steht in `fetch/Dockerfile`, im Kopf von `fetch/requirements.txt` und in `.github/workflows/ci.yml`
- Neue Variante: `Variants` (`internal/oc/settings.go`), Target in `image/Dockerfile`, die Skills (`TestSkillsKnowAllVariants`), `internal/oc/registries.go`

## Regeln für Doku und Texte

- **Sprache:** Die Doku ist englisch (`docs/`, `README.md`, `SECURITY.md`), `TestDocsAreEnglish` achtet darauf. Deutsch sind diese Datei, die Skills, Commits und Pull Requests, dazu die Folien unter `docs/pitch/`.
- **Die Doku beschreibt den Ist-Zustand.** Keine Geschichte, kein „no longer“, keine Hinweise zum Umstieg. Es gibt keine Rückwärtskompatibilität zu pflegen: keine Aliase, keine alten Namen.
- **Jede Aussage hat einen Ort.** `docs/security/` erklärt, was die Sandbox tut und warum, eine Seite pro Thema. `docs/getting-started/` und `docs/guides/` sagen, was der Benutzer tut und sieht. `docs/reference/` zählt Befehle, Einstellungen und Meldungen auf. `docs/development/` ist für die Arbeit am Repo. `README.md`, die Startseite `docs/index.md`, `docs/security/index.md` und `docs/security/guarantees.md` fassen zusammen und verweisen dorthin, sie erklären nichts ein zweites Mal. Neue Einzelheiten kommen an den Ort, nicht in die Zusammenfassung.
- **Eine neue Seite** gehört in `nav` in `zensical.toml`. Was die Webseite sonst vom Markdown verlangt, steht in [This documentation](docs/development/docs.md).
- **Verweise und zitierte Meldungen prüft ein Test:** `TestDocLinksLead` verlangt zu jedem Verweis die Datei und den Abschnitt, `TestDocMessagesExist` zu jeder Meldung der Tabelle in `docs/reference/messages.md` den Text im Code.
- **Eine geänderte Zusage** ändert die Seite zum Thema unter `docs/security/`, die Tabelle in `docs/security/guarantees.md` und, wenn sie die KI betrifft, den Skill.
- **Nichts Internes und nichts Persönliches** in Code, Doku, Commits und Pull Requests: keine echten Hostnamen, Adressen oder Schlüssel (Beispiele heißen `*.example.internal`), nichts über Personen, Teams oder deren Arbeitsumgebung. Gründe sind technisch formuliert. `make hooks` schaltet den Secret-Scan vor jedem Commit ein.
- **Begriffe:** „web tools“ heißt, was der Benutzer bedient (Dialog, `ocbox approvals`), „fetcher“ nur der Container. Suchanbieter werden allgemein genannt, ein bestimmter nur, wo es um ihn geht.
- **Dasselbe Wort für dieselbe Sache:** Einen Host der Allowlist erlaubt man („allow“), Abrufe, Suchen und Images gibt man frei („approve“). Der Proxy weist ab („denied“), Gateway und Fetcher lehnen ab („rejected“). Eine Zusage ist eine „guarantee“, der gestartete Ordner der „start folder“, die Git-Wurzel die „git root“, der Rechner des Benutzers „your computer“ oder „the host“, das Home einer Session das „sandbox home“.
- **Ein Satz pro Zeile** in der Doku, damit ein Diff den geänderten Satz zeigt.

## Pull Requests

- Ein Thema pro Pull Request, klein genug für ein Review am Stück. Reines Verschieben und geändertes Verhalten nicht mischen.
- Im Text steht, was geprüft wurde und was nicht (zum Beispiel „Windows nur gebaut“).
- Updates von Abhängigkeiten werden nie automatisch gemergt.

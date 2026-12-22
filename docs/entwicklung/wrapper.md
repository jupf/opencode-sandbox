# Der Wrapper (Go)

`ocbox` ist ein einzelnes, statisch gelinktes Go-Binary ohne Abhängigkeiten außer der Standardbibliothek. Es ruft die `docker`-CLI auf, deshalb gelten Docker-Desktop-Kontexte, `DOCKER_HOST` und Registry-Logins wie gewohnt. Die Config-Vorlagen stecken im Binary, `ocbox setup` braucht also keinen Repo-Checkout.

## Bauen und prüfen

Bauen ohne lokales Go:

```bash
make docker-build
```

Tests und Linter:

```bash
make docker-test
```

Release-Binaries für Linux und Windows (je amd64/arm64) inklusive `SHA256SUMS` landen in `dist/`:

```bash
make docker-dist
```

Mit lokalem Go gehen dieselben Ziele ohne `docker-`-Präfix: `make build`, `make test`, `make dist`.
`make build-windows` baut `bin/ocbox.exe`.
`make vet` prüft auch den Windows-Build.
`make lint` sucht, was `go vet` nicht ansieht: `staticcheck` für beide Go-Module, auch für die Windows-Dateien, und `ruff` für die Python-Dateien mit den Regeln aus `ruff.toml`.
`staticcheck` wird dafür nach `bin/tools` gebaut, `ruff` läuft im Image aus `tools/Dockerfile` (`make lint RUFF=ruff` nimmt ein installiertes).
Eine Stelle, an der eine Regel bewusst nicht gilt, trägt `//lint:ignore <Regel> <Grund>`.

## `ocbox.exe` unter Windows bauen

Im Repo-Ordner `install.cmd` ausführen. Ohne eingesetzte Download-URL baut es aus dem Checkout, mit Go für Windows, falls installiert, sonst in einem `golang`-Container von Docker Desktop. Es setzt Version (`git describe`) und Architektur und ruft danach `bin\ocbox.exe setup` auf (`--no-setup`: nur bauen). Eine Team-Registry kommt mit `set OCBOX_DEFAULT_REGISTRY=<registry>` davor ins Binary.

Von Hand, mit Go für Windows (`winget install GoLang.Go`):

```
go build -trimpath -ldflags "-s -w -X github.com/jupf/opencode-sandbox/internal/oc.Version=dev" -o bin\ocbox.exe ./cmd/ocbox
```

Ohne Go, nur mit Docker Desktop (PowerShell):

```
docker run --rm -v "${PWD}:/src" -w /src -e GOOS=windows -e GOARCH=amd64 -e GOFLAGS=-buildvcs=false golang:1.27 go build -trimpath -o bin/ocbox.exe ./cmd/ocbox
```

In cmd statt `${PWD}` `%cd%` schreiben. Aus der WSL geht auch `make build-windows`, die Datei liegt dann unter `\\wsl.localhost\<Distro>\…\bin\ocbox.exe`. Für eine Team-Registry kommt `-X github.com/jupf/opencode-sandbox/internal/oc.DefaultRegistry=<registry>` mit in `-ldflags`. Ohne eingebaute Registry setzt man `OCBOX_REGISTRY` in den Settings.

## Plattformen

Linux (inkl. WSL2) und Windows (Docker Desktop). Alles Plattformspezifische steckt in `internal/oc/platform_linux.go` bzw. `platform_windows.go`: Config-Pfade, die Abbildung Host-Pfad → Container-Pfad, die Prüfung des Arbeitsordners, die `--user`-Argumente und der Start von `docker`. Dazu kommen unter Windows `taskdialog_windows.go` und `dialog_windows.go` (Freigabe-Dialog über `comctl32.dll`, ersatzweise `user32.dll`) und `setup_windows.go` (der Windows-Teil von `ocbox setup`/`ocbox uninstall`, Registry über `advapi32.dll`). Der gemeinsame Ablauf von `ocbox setup` steht in `setup.go`. Alles nur mit der Standardbibliothek (`syscall`). Die reinen Windows-Pfadfunktionen liegen ohne Build-Tag in `winpath.go`, ihre Tests laufen also auch unter Linux. Die CI führt alle Tests zusätzlich auf einem Windows-Runner aus. macOS kompiliert, `ocbox` verweigert dort aber den Start.

## Skills

`image/opencode/skills/sandbox/SKILL.md` erklärt der KI die Sandbox und alle `ocbox`-Kommandos, `sandbox-image/SKILL.md` den Entwurf des Projekt-Images. Ein neues oder umbenanntes Kommando gehört auch dorthin. `TestSandboxSkillKnowsAllCommands` schlägt fehl, wenn ein Kommando aus `ocbox help` im Skill fehlt.

## Meldungen

Alles, was `ocbox` über einen Zustand sagt, ist eine `Message` (`internal/oc/message.go`) und hat denselben Aufbau, siehe [Meldungen und was zu tun ist](../referenz/meldungen.md). Gebaut wird sie mit `note("…").at(…).do("…").why("warnings")`.

- **Erste Zeile:** Sie beginnt mit dem, was los ist, nie mit einer Zahl, einem Pfad oder einem Namen. Eine Anzahl steht am Ende in Klammern (`counted`). Ihre ersten zwei, drei Wörter unterscheiden sie von jeder anderen Meldung. Ohne ihre Werte passt sie mit dem Vorsatz (`ocbox: warning: `) in 80 Spalten.
- **Darunter:** `at` nimmt je Zeile einen Pfad, Host oder Namen. `shown` macht Pfade relativ zum gestarteten Ordner und nimmt unsichtbare Zeichen heraus, `most` kürzt lange Listen. Ein Hinweis steht nie hinter einem Gedankenstrich in der ersten Zeile, er ist die Zeile `do:`. `why` nennt eine Seite aus `helpPages`, die die Meldung mit ihren ersten Wörtern aufführt.
- **Fehler:** Eine `*Message` ist auch ein `error`. Befehle geben sie zurück, `main` schreibt `ocbox: error: ` davor. `messageOf` macht aus einem fremden Fehler eine Meldung, an die eine Zeile `do:` passt.
- **Ausgeben:** `a.warn` ist eine Sicherheitswarnung vor dem Start (der Start wartet auf Enter, wenn der Ordner sie zum ersten Mal zeigt), `a.caution` jede andere Warnung, `a.tell` ein Hinweis mit mehr als einer Zeile, `a.info` einer mit einer Zeile.
- **Tests:** `TestMessageFirstLines` liest den Quelltext und hält jede neue Meldung an die Regeln der ersten Zeile. `TestWhyLeadsToThePage` prüft die Seite hinter `why:`. Die Zeilen von `ocbox doctor` und `ocbox status` sind Tabellen (`Bezeichnung: Zustand`) und keine Meldungen.

## Zwei Ausgaben

Auf die Standardausgabe geht, wonach ein Befehl gefragt wurde: `status`, `doctor` mit seinem Urteil, `allowlist`, `blocked`, `forward` ohne Port, `homes`, `project`, `version`, `help`, `completion` und die Logs. Dafür gibt es `a.say` (eine Zeile) und `a.report` (eine Meldung). Alles andere geht auf die Fehlerausgabe: Hinweise, Warnungen, Rückfragen, Fehler und alles rund um eine Session, deren Standardausgabe OpenCode gehört. So hat `ocbox doctor > datei` das Urteil in der Datei, und `ocbox -- run "…" > datei` nur die Antwort von OpenCode.

## Aufrufe und Hilfe

Ein Wort, das ein Befehl nicht kennt, ist ein Fehler mit der Aufrufzeile des Befehls (`usageError`). Für Befehle, die nicht jedes Argument selbst ansehen, steht die Höchstzahl in `maxArgs` (`internal/oc/app.go`). Die Aufrufzeile ist der erste Absatz der Hilfe des Befehls in `commandHelp` (`internal/oc/help.go`). Die Übersicht und jede Hilfeseite passen in 80 Spalten (`TestHelpWidth`). `helpPages` sind Seiten von `ocbox help <wort>`, die kein Befehl sind, bisher `warnings`. In Hilfe und Meldungen heißt „web tools“, was der Benutzer bedient (Dialog, `ocbox approvals`), und „fetcher“ nur der Container (`status`, `doctor`, `fetchlog`).

## Wartezeiten

Ein Schritt, der länger still sein kann, läuft in `a.slow("…", f)`: Dauert er länger als zwei Sekunden, sagt eine Zeile, was `ocbox` gerade tut. Das sind die Suche nach Git-Repos im Ordner und die Frage an die Registry nach neueren Images. Die Suche nach Git-Repos läuft beim Start und am Ende je einmal, ihr Ergebnis nutzen alle Prüfungen dieser Phase (`gitWalk` in `internal/oc/gitscan.go`).

## Settings

Die `settings`-Datei hat das Format `KEY=value` und wird geparst, nicht ausgeführt.
Unbekannte Schlüssel ergeben eine Warnung.
Ebenso ein Schlüssel, der für einen einzelnen Start gedacht ist und nur aus der Umgebung gelesen wird (`envOnly`, bisher `OCBOX_VARIANT`).
Umgebungsvariablen (`OCBOX_*`) haben Vorrang.
Jede Einstellung steht einmal in der Tabelle `settings` (`internal/oc/settings.go`): Schlüssel, Standard, wie ihr Wert gelesen wird.
Schützt sie den Rechner, hat ihr Eintrag ein `guard`: Weicht eine solche Variable von der Datei ab, nennt sie der Start einer Session, siehe [Was für eine Session gilt](../sicherheit/session.md#was-für-eine-session-gilt).
`TestSettingsAreDocumented` verlangt jede Einstellung der Tabelle in `config/settings.example` mit ihrem Standard und auf der Seite [Konfiguration](../referenz/konfiguration.md).
Was in der Vorlage bewusst fehlt, steht mit Grund in `settingsNotInTemplate`.

## Image-Tags und Registry

**Registry:** `OCBOX_DEFAULT_REGISTRY` (Make-Variable, wird beim Bauen eingesetzt) legt fest, woher `ocbox pull` die Images holt. Die Images sind das, was eine Session abgrenzt (der Proxy setzt die Allowlist durch, das LLM-Gateway hat den Key). Ein Binary mit eingebauter Registry nimmt deshalb für `OCBOX_REGISTRY` in Settings oder Umgebung nur diese oder einen leeren Wert, der auf lokal gebaute Images umschaltet (`ocbox build`). Jeder andere Wert ist ein Fehler, bevor `ocbox` irgendetwas tut (`checkRegistry` in `internal/oc/settings.go`). Ohne eingebaute Registry gilt jeder Wert.

**Tags:** Welche Images ein Binary startet, steht beim Bauen fest (`imageTag` in `internal/oc/settings.go`). Ein Release-Build (Version genau `vX.Y.Z`, also `git describe` direkt auf dem Tag) nimmt `opencode-sandbox:<version>-<variante>` und für Proxy, Fetcher und LLM-Gateway `:<version>`. Jeder andere Build (`dev`, `v1.4.0-3-gabc1234`, `-dirty`) nimmt die beweglichen Tags `<variante>` und `latest`. Die Variable `ImageTag` (`-ldflags "-X …/internal/oc.ImageTag=<tag>"`) ersetzt beides, das nutzt `scripts/test-isolation.sh` mit `isolation-test`. `ocbox build` taggt lokal genauso. Eine einstellbare Version gibt es nicht: Ein Image einer anderen Version hätte eine andere Managed Config, andere Skills oder einen anderen Vertrag mit dem Gateway als das Binary.

**Neues Release:** Die tägliche Prüfung beim Start (`offerUpdate` in `internal/oc/update.go`) liest bei einem Release-Build zusätzlich das Label `ocbox-version` von `opencode-sandbox-proxy:release` (`docker buildx imagetools inspect --format '{{json .Image}}'`, ohne Download). Ist die Version höher, nennt `ocbox` sie und `ocbox update` (ohne `DownloadURL` den Installer). `ocbox update --check` stellt dieselbe Frage sofort.

**`ocbox update`** (`internal/oc/selfupdate.go`): lädt `ocbox-<os>-<arch>` und `SHA256SUMS` von `DownloadURL` (nur https, auch nach Weiterleitungen), prüft die Summe, fragt das neue Binary nach seiner Version und ruft `<neu> setup` auf, wenn es ein Release und neuer als das laufende ist. Ersetzen und Images ziehen erledigt also `setup`, wie beim Installer. Die Checksumme liegt am selben Ort wie das Programm und erkennt nur einen kaputten Download. Die CI setzt diesen Tag als letzten Schritt eines Releases, nach Binary und allen Images.

# Was der Host später ausführt

Git auf dem Host führt aus, was `config` und Hooks eines Repos sagen, `core.fsmonitor` schon bei `git status` (auch dem eines Shell-Prompts oder Editors). `ocbox` schützt deshalb jedes Repo, das beim Start unter dem gemounteten Ordner liegt: das eigene `.git`, Repos in Unterordnern, Submodule (`.git/modules/`) und die `.git`-Dateien in den Checkouts von Submodulen und Linked Worktrees.

## Hooks und Konfiguration

`hooks` und `config` sind read-only gemountet. Das Git-Verzeichnis selbst ist ein eigener (schreibbarer) Mount: Ein Mountpunkt lässt sich nicht umbenennen, der Agent kann `.git` also nicht beiseiteschieben und durch ein eigenes ersetzen (ohne das führte ein `git status` auf dem Host den `core.fsmonitor` des neuen `.git` aus, mit Docker 29 nachgestellt). Ein Hardlink aus dem Projekt auf `config` oder eine Datei in `hooks` wäre ein zweiter, schreibbarer Name für die geschützte Datei. Linux legt aber keine Hardlinks über Mount-Grenzen an, auch nicht auf demselben Dateisystem (`scripts/test-isolation.sh` prüft das). Git arbeitet auch mit einem `.git` ohne `config`. Fehlt sie, legt `ocbox` sie leer an, sonst könnte der Agent eine schreiben.

`.git/hooks` legt `ocbox` an, wenn es fehlt (auch in Bare-Repos im Ordner), damit es read-only gemountet werden kann.

## Was in `.git` schreibbar bleibt

Alles andere in `.git` bleibt schreibbar, sonst könnte Git in der Sandbox nicht arbeiten: Objekte, Refs, `HEAD`, Index. Ein Fehler des Agenten (oder ein böser Prompt) kann den Verlauf also löschen, bis auf das, was auf einem Remote liegt. Den Host gefährdet das nicht, es ist aber der Schaden, mit dem man rechnen muss. Wer lokale Commits nicht verlieren will, pusht sie oder sichert `.git` außerhalb der Sandbox.

## Hooks-Pfad

Zeigt `core.hooksPath` auf einen Ordner im gemounteten Ordner (Husky, `.githooks`), mountet `ocbox` ihn read-only und die Ordner auf dem Weg dorthin als Mountpunkte. Es fragt Git nach dem Wert für jedes geschützte Repo, auch in Unterordnern, in Submodulen, in Linked Worktrees und für das Repo, in dessen Unterordner oder Worktree man startet. Der Wert kann auch aus der eigenen Git-Konfiguration des Benutzers kommen. Einen relativen Pfad rechnet `ocbox` wie Git ab der Wurzel des jeweiligen Checkouts. Fehlt der Ordner, legt `ocbox` ihn leer an (Git zeigt leere Ordner nicht an), sonst könnte der Agent ihn mit eigenen Hooks anlegen. Ist es der gestartete Ordner selbst, startet `ocbox` nicht. Ein Branch-Wechsel oder ein `npm install`, das in den Hooks-Ordner schreibt, scheitert in der Sandbox.

## Die Datei `commondir`

Steht in `.git/commondir` ein anderer Ordner, nimmt Git `config` und `hooks` von dort, an den read-only Mounts vorbei (nachgestellt: der Agent legt `.git/x` mit eigener `config` an und schreibt `x` in `commondir`, das nächste `git status` auf dem Host führt deren `core.fsmonitor` aus). Ein normales Repo hat keine solche Datei. `ocbox` legt deshalb beim Start `.git/commondir` mit dem Inhalt `.` an (zeigt auf das Git-Verzeichnis selbst, Git arbeitet damit normal) und mountet sie read-only. Die Datei bleibt danach im Repo liegen und ist harmlos. Zeigt eine vorhandene `commondir` woandershin, startet `ocbox` nicht.

## Linked Worktrees

Die Git-Verzeichnisse unter `.git/worktrees/` sind Mountpunkte (nicht umbenennbar), ihre `commondir` read-only. Mit `extensions.worktreeConfig` liest Git zusätzlich `config.worktree`. `ocbox` legt die Datei immer leer an und mountet sie read-only, auch die der Worktrees, und zwar auch dann, wenn die Config die Erweiterung nicht einschaltet: Eine Datei, die die Sandbox dort ablegt, würde an dem Tag gelten, an dem der Host die Erweiterung einschaltet (`git sparse-checkout` tut das von selbst). Hat eine `config.worktree` Inhalt, obwohl die Erweiterung aus ist, warnt `ocbox` beim Start.

## Eingebundene Konfiguration

Eine Config kann weitere Dateien einbinden (`[include] path = ../.gitconfig`, `[includeIf "…"]`), und Git liest sie wie die Config selbst. Liegt so eine Datei im gemounteten Ordner, wäre sie eine zweite, schreibbare Config neben der geschützten (nachgestellt mit Git 2.43: ein `core.fsmonitor` in der eingebundenen Datei läuft beim nächsten `git status` auf dem Host). `ocbox` folgt deshalb den `include`-Zeilen jeder geschützten Config, auch über mehrere Stufen, und mountet jede eingebundene Datei im Ordner read-only, die Ordner auf dem Weg dorthin als Mountpunkte. Dasselbe gilt für die eigene Git-Konfiguration des Benutzers (`~/.gitconfig`, `~/.config/git/config`), wenn sie eine Datei im Ordner einbindet, und für die Config eines Repos, dessen `.git` über dem gestarteten Ordner liegt. Die Bedingung eines `includeIf` wertet `ocbox` nicht aus, die Datei ist in jedem Fall geschützt. Die `include`-Zeilen liest Git selbst (`git config --file … --list`), kein eigener Parser, der sie anders verstehen könnte.

Fehlt eine eingebundene Datei, startet `ocbox` nicht und nennt sie: Der Agent könnte sie anlegen, und Docker kann eine Datei, die es nicht gibt, nicht mounten. Eine leere Datei an der Stelle genügt. Ist die Datei oder ein Ordner auf dem Weg ein Symlink, steht sie unter einer anderen Schreibweise auf der Platte oder gibt es kein Git, das die Zeilen lesen kann, startet `ocbox` ebenfalls nicht. In der Sandbox ist die Datei damit nicht änderbar, ein Branch-Wechsel, der sie ändern würde, scheitert dort.

## `.git`-Dateien

Im Checkout eines Submoduls oder Linked Worktrees ist `.git` eine Datei mit einer Zeile `gitdir: <Pfad>`. Wer sie schreibt, bestimmt, aus welchem Verzeichnis Git dort `config` und `hooks` nimmt, und `git status` im äußeren Repo schaut von selbst in die Submodule. `ocbox` mountet jede `.git`-Datei unter dem Projekt read-only. Zeigt eine auf ein Verzeichnis im gemounteten Ordner, das `ocbox` nicht schützt (kein Git-Verzeichnis, oder es fehlt), startet `ocbox` nicht und nennt die Datei: Dieses Verzeichnis könnte der Agent beschreiben. `ocbox` liest den Pfad wie Git (auch ein Leerzeichen am Ende zählt) und folgt Symlinks außerhalb des Ordners. Ein Ziel außerhalb des gemounteten Ordners erreicht die Sandbox nicht, Git funktioniert in diesem Checkout dann nur auf dem Host.

## Ordner auf dem Weg

Ein Mount wandert mit, wenn ein Ordner darüber umbenannt wird. Der Agent könnte also `vendor/lib` beiseiteschieben und einen neuen Ordner mit eigenem `.git` an die Stelle legen. Deshalb sind alle Ordner zwischen dem Projektordner und einem Repo im Unterordner oder einer `.git`-Datei Mountpunkte. Sie lassen sich in der Session nicht umbenennen oder löschen, ihr Inhalt bleibt schreibbar.

## Symlinks an geschützten Stellen

Ist ein Git-Verzeichnis, sein `hooks`, seine `config`, `commondir` oder der Hooks-Pfad ein Symlink, startet `ocbox` nicht: Docker folgt Symlinks in der Quelle eines Mounts, ein `.git/hooks`, das auf `~/.ssh` zeigt, käme sonst in die Session.

Zwischen dieser Prüfung und dem Mount durch Docker liegt ein kurzer Moment. Läuft schon eine Session im selben Ordner (oder darüber oder darunter), könnte deren Agent in einem Repo, das er selbst angelegt hat und das dort deshalb nicht geschützt ist, `hooks` in diesem Moment gegen einen Symlink tauschen. Solange eine solche Session läuft, startet `ocbox` deshalb nicht, wenn ein Git-Verzeichnis noch bei keinem Start gesehen wurde, auch das eines Linked Worktrees unter `.git/worktrees/` (nur mit dem Scan, also nicht bei `OCBOX_GIT_SCAN=0`).

Zwischen der Prüfung und dem Mount liegen außerdem die Rückfragen des Starts, der Start von Proxy, Fetcher und LLM-Gateway und das Netz der Session. `ocbox` prüft deshalb unmittelbar vor `docker run` alles noch einmal, was es mountet: den Projektordner selbst, die Git-Pfade samt den Ordnern auf dem Weg dorthin, `.sandbox`, `.sandbox/draft` und die Editor-Ordner. Hat sich etwas geändert, startet es nicht. Übrig bleibt die Zeit zwischen dieser zweiten Prüfung und dem Mount.

## Projektwurzel

Die Projektwurzel nimmt `ocbox` nur dann von Git, wenn der gestartete Ordner darin liegt. Ein `core.worktree` in einem selbst angelegten `.git` kann eine Session so nicht einem anderen Projekt (dessen Home und Allowlist) zuordnen.

## Liegengelassener Rebase

Der Agent kann einen interaktiven Rebase starten, eine `exec`-Zeile in die Todo-Liste schreiben und ihn stehen lassen. Ein `git rebase --continue` auf dem Host führt die Zeile aus (nachgestellt). Das lässt sich nicht verhindern, ohne der Sandbox Rebase zu verbieten. `ocbox` warnt deshalb am Ende der Session, wenn in einem der Git-Verzeichnisse (auch dem eines Linked Worktrees) noch ein Rebase, Cherry-Pick oder Revert läuft (`rebase-merge`, `rebase-apply`, `sequencer`), und zeigt die `exec`-Zeilen. `git rebase --abort` ist ungefährlich.

## Neue Repos während der Session

Nicht verhindern kann `ocbox`, dass der Agent während der Session ein neues Repo anlegt: in einem Ordner ohne Git, oder ein verschachteltes, das er als Gitlink in den Index des äußeren einträgt (dann führt `git status` im äußeren den `fsmonitor` des inneren aus, nachgestellt). `ocbox` vergleicht deshalb die Git-Verzeichnisse vor und nach der Session und warnt am Ende und beim nächsten Start vor neuen.

Beim Start wartet `ocbox` nach der Warnung auf Enter. Die anderen Sicherheitswarnungen vor dem Start (Arbeitsordner, Groß-/Kleinschreibung) warten ebenfalls auf Enter, weil OpenCode gleich den Bildschirm übernimmt, aber pro Ordner nur beim ersten Mal: Dieselbe Warnung erscheint danach weiter, hält den Start aber nicht mehr an (sonst drückt man bald blind Enter). Ändert sie sich oder kommt sie nach einer Pause wieder, wartet `ocbox` erneut. `ocbox shell` wartet dafür nicht, dort bleibt die Ausgabe sichtbar. Am Ende wartet es auf Enter, wenn das Fenster sonst mit der Session zuginge (Start über das Explorer-Kontextmenü). Dann `config` und `hooks` darin ansehen oder löschen, bevor man dort Git benutzt.

Mehr als 100 Repos (Git-Verzeichnisse und `.git`-Dateien zusammen) unter einem Ordner lehnt `ocbox` ab, `OCBOX_GIT_SCAN=0` beschränkt Schutz und Warnung auf das eigene `.git`.

## Groß-/Kleinschreibung und Kurznamen

Ein Mount hängt an einem Namen. Auf einem Laufwerk, das Groß- und Kleinschreibung ignoriert (`C:\` mit `ocbox.exe`, dasselbe Laufwerk als `/mnt/c` in der WSL), erreicht die Sandbox `.git/config` auch als `.GIT/config`: auf dem Host dieselbe Datei, im Container ein anderer Pfad, am read-only Mount vorbei (auf echtem Windows bestätigt). Dasselbe gilt für einen NTFS-Kurznamen wie `GIT~1` und für jeden Ordner auf dem Weg zu einem Repo im Unterordner (`Sub/.git/config`). Dagegen gibt es zwei Mittel:

- NTFS kann einzelne Ordner case-sensitiv führen (ein Flag am Ordner, für die WSL gebaut, dasselbe wie `fsutil file setCaseSensitiveInfo <Ordner> enable`). In einem solchen Ordner ist `.GIT` für kein Programm mehr `.git`. Nötig ist das Flag auf jedem Ordner, in dem ein geschützter Name liegt (Projektordner, `.git`, `.git/worktrees`, Ordner eines Hooks-Pfads, `.sandbox`), und auf den Ordnern zwischen Projektordner und Repos in Unterordnern.
- Windows setzt das Flag nur auf einem **leeren** Ordner (auf dem Windows-Runner der CI geprüft: „The directory is not empty“), dafür erben es alle Ordner, die darin angelegt werden, auch die von `git clone` und `git init`. Ein bestehendes Projekt lässt sich deshalb nicht beim Start umstellen. Der Weg ist einmal pro Projekt: `ocbox casedir <neuer Ordner>` legt einen leeren case-sensitiven Ordner an, das Projekt wird hinein geklont oder kopiert (nicht verschoben, ein verschobener Ordner behält sein altes Verhalten). `ocbox.exe` setzt das Flag selbst über die Windows-API (kein `fsutil`, kein Hilfsprozess), `ocbox` in der WSL über das Attribut `system.wsl_case_sensitive`. Es braucht NTFS und das Windows-Feature „Windows-Subsystem für Linux“ (mit Docker Desktops WSL-2-Backend vorhanden).
- Beim Start prüft `ocbox` jeden der genannten Ordner, setzt das Flag, wo es noch geht (leere Ordner), und fragt das Dateisystem, ob ein geschützter Name in anderer Schreibweise erreichbar ist. Wenn ja, warnt es deutlich, nennt `ocbox casedir` und startet trotzdem. Dann ist der Schutz von Git und Projekt-Image nicht verlässlich. Mit `OCBOX_CASE_SENSITIVE=0` setzt `ocbox` beim Start keine Flags.
- Kurznamen: Hat ein geschützter Name oder ein Ordner auf dem Weg dorthin einen 8.3-Kurznamen, mountet `ocbox` dieselbe Datei bzw. denselben Ordner zusätzlich read-only unter dem Kurznamen. `ocbox.exe` fragt Windows nach dem Namen, `ocbox` in der WSL probiert die üblichen (`GIT~1` bis `GIT~4`).
- In einem case-sensitiven Ordner müssen auch Windows-Programme die exakte Schreibweise verwenden (`readme.md` findet `README.md` dort nicht). Rückgängig machen lässt sich das nur auf einem leeren Ordner.
- Auf Windows 11 mit Docker Desktop geprüft, mit einem Projekt in einem `ocbox casedir`-Ordner: `ocbox shell -c 'echo x >> .GIT/config; echo x >> GIT~1/config; echo x >> .SANDBOX/Dockerfile; mv .GIT .git-alt'` scheitert in allen vier Teilen (`GIT~1` ist dort ein gültiger Kurzname für `.git` und über den zusätzlichen Mount read-only), `git status` läuft auf dem Host danach normal. Dasselbe gilt für ein Repo in einem Unterordner: `unterordner/inneres/.git/CONFIG` ist dort eine neue, eigene Datei neben der unberührten `config`, Git beachtet sie nicht. Das Flag selbst erreicht die Sandbox nicht: Das Attribut `system.wsl_case_sensitive` gibt es über Docker Desktops Dateifreigabe nicht („Operation not supported“). `ocbox` prüft die Flags am Ende der Session trotzdem noch einmal und warnt, wenn eines fehlt.

## Was der Schutz nicht umfasst

Grundsätzlich bleibt der Schutz eine Liste einzelner Dateien, die Git ausführt oder als Config liest (`config`, `hooks`, `commondir`, `config.worktree`, Hooks-Pfad, eingebundene Dateien). Nicht dazu gehören Programme, die eine Config beim Namen nennt und die im Arbeitsordner liegen: ein Filter (`filter.<name>.clean = ./tools/clean.sh`), ein `textconv`, ein Merge-Treiber, ein Alias mit `!./script`. Die Config ist read-only, das Programm nicht, und Git führt es so aus, wie der Agent es hinterlassen hat, einen Filter schon bei `git status` (nachgestellt mit Git 2.43). In einem Repo mit solchen Einträgen gilt für diese Dateien dasselbe wie für `Makefile` und `package.json`: ansehen, bevor man auf dem Host damit arbeitet. Nach einer Session ist `.git` nicht ganz vertrauenswürdig, `ocbox` verringert das Risiko. Eine Alternative wäre ein eigener Klon für den Agenten im Sandbox-Home, aus dem der Host die Commits mit `git fetch` holt, siehe [Ideen](../entwicklung/ideen.md).

Bei `package.json`-Scripts, `Makefile`, `.envrc` und `.husky/` hilft nur Review, bevor man sie auf dem Host ausführt. Dasselbe gilt für `.devcontainer/` (ein Editor baut und startet daraus Container auf dem Host) und für die OpenCode-Dateien des Projekts (`opencode.json`, `.opencode/` mit Plugins und MCP-Kommandos), wenn jemand OpenCode im selben Ordner auch ohne Sandbox startet.

<a id="symlinks-im-projekt"></a>

## Symlinks im Projekt

Der Agent kann im Projekt Symlinks anlegen, die aus dem Projekt hinaus zeigen. Unter Linux liegt das Projekt in der Sandbox unter demselben Pfad wie auf dem Host, er kennt also die echten Pfade (`/home/<name>/.ssh/…`, absolut oder als `../../`). In der Sandbox führt so ein Link ins Leere oder in den Container. Auf dem Host zeigt er auf die echte Datei, und jedes Programm dort, das ihm folgt, liest oder schreibt sie: ein Editor, der die Datei öffnet und speichert, `cp -L` oder `tar -h`, ein Build, der in einen verlinkten Ordner schreibt, ein KI-Werkzeug auf dem Host, das die Datei liest und weitergibt. Git speichert nur den Link selbst, nicht das Ziel. Die eigenen Wege von `ocbox` (`.sandbox`, der Entwurf, die Quellen der Mounts) folgen keinem solchen Link, siehe oben und [Projekt-Images](projekt-images.md). Neue Links sieht man auf dem Host mit `find . -type l -newer <Datei vom Start>` oder in `git status`, solange sie nicht in einem ignorierten Ordner liegen.

<a id="einstellungen-des-editors"></a>

## Einstellungen des Editors

Ein Editor auf dem Host führt aus, was in den Einstellungen des Projekts steht: VS Code die Tasks und Launch-Konfigurationen aus `.vscode/` und die Programme, deren Pfade in `settings.json` stehen (Interpreter, Git, Formatter), die JetBrains-IDEs die Run-Konfigurationen und externen Tools aus `.idea/`. Was der Agent dort schreibt, läuft später auf dem Host, wie ein Git-Hook. Mit `OCBOX_EDITOR_READONLY=1` (in `settings`) mountet `ocbox` `.vscode/` und `.idea/` im gestarteten Ordner read-only. Als Mountpunkte lassen sie sich auch nicht umbenennen oder löschen. Der Editor auf dem Host schreibt weiter hinein, der Agent liest weiter.

- Die Einstellung ist ab Werk aus: Mit ihr kann der Agent keine Launch-Konfiguration und keine Editor-Einstellung mehr anlegen oder ändern, auch nicht auf Wunsch.
- Fehlt einer der Ordner beim Start, legt `ocbox` ihn nicht an (ein leeres `.idea/` in jedem Projekt wäre störend). Der Agent kann ihn dann in der Session anlegen. `ocbox` warnt am Ende der Session vor einem so entstandenen Ordner, ab dem nächsten Start ist er read-only.
- Ist einer der Ordner ein Symlink, startet `ocbox` mit der Einstellung nicht, aus demselben Grund wie bei `.git/hooks`.
- Geschützt sind nur die Ordner direkt im gestarteten Ordner, nicht `.vscode/` in Unterordnern und keine `*.code-workspace`-Dateien. Auf Laufwerken, die Groß- und Kleinschreibung ignorieren, gilt dasselbe wie für `.git`, siehe oben.

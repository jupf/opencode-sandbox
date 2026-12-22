# Meldungen und was zu tun ist

Jede Meldung ist gleich aufgebaut:

```
ocbox: warning: new git repositories during this session (2)
  vendor/lib/.git
  tools/gen/.git
  do: check config and hooks there before using git, or delete them
  why: ocbox help warnings
```

- **Die erste Zeile sagt, was los ist.** Ihre ersten Wörter unterscheiden sie von jeder anderen Meldung, eine Anzahl steht am Ende in Klammern. `warning:` ist eine Warnung, `error:` ein Fehler, mit dem der Befehl endet. Ohne beides ist es ein Hinweis.
- **Darunter eingerückt steht, wo:** Pfade, Hosts oder Namen, je einer pro Zeile. Pfade im gestarteten Ordner sind relativ zu ihm. Lange Listen enden mit `... and N more`.
- **`do:`** nennt den einen Handgriff.
- **`why:`** steht bei Sicherheitswarnungen und nennt die Hilfeseite mit dem Grund. `ocbox help warnings` erklärt sie alle.

Eine Meldung, die nichts davon braucht, ist eine Zeile. Die Tabelle nennt die ersten Zeilen.

| Meldung von `ocbox` | Bedeutung | Was zu tun ist |
|---|---|---|
| `only a subfolder is mounted: no .git and no .sandbox/draft here` | Start in einem Unterordner eines Repos: kein `.git` in der Sandbox | Für Git in der Sandbox in der Git-Wurzel starten |
| `a draft of the agent is waiting` | Die KI hat ein Projekt-Image oder Hosts als Entwurf vorgeschlagen | `ocbox project apply` zeigt die Änderungen und fragt einmal |
| `warning: project Dockerfile has no build steps yet: using the base image` | `.sandbox/Dockerfile` ist noch die leere Vorlage | Nichts, es läuft das Image der Variante |
| `warning: new git repositories … (2)` | Während einer Session ist ein neues Git-Repo im Ordner entstanden. Git auf dem Host führt aus, was dessen `config` und Hooks sagen | Hat man es nicht selbst angelegt: `config` und `hooks` darin ansehen oder das Repo löschen, bevor man dort Git benutzt |
| `warning: rebase, cherry-pick or revert still in progress` | Die KI hat einen Rebase liegen lassen. `ocbox` zeigt die `exec`-Zeilen, die ein `--continue` auf dem Host ausführen würde | `git rebase --abort`, oder die Zeilen prüfen, bevor man fortsetzt |
| `warning: OpenCode config in the sandbox home changed … (2)` | Im Home des Projekts liegen unter `.config/opencode` neue oder geänderte Dateien (Agents, Commands, Plugins, Skills, `AGENTS.md`). OpenCode lädt sie in jeder weiteren Session dieses Projekts. Hat man sie nicht selbst dort abgelegt, war es die KI. Nur Linux und WSL, siehe [Home pro Projekt](../security/home-and-data.md#home-pro-projekt) | Die genannten Dateien ansehen (der Ordner steht in der Meldung). Im Zweifel `ocbox homes rm <name>`: Das setzt das Home zurück, Verläufe und Caches des Projekts gehen dabei verloren |
| `error: new git repository or worktree while another session runs here` | In diesem Ordner läuft schon eine Session, und seit deren Start ist ein Git-Repo oder ein Worktree dazugekommen. Die KI könnte es angelegt haben und während des Starts noch ändern | Die andere Session beenden, `config` und `hooks` ansehen, neu starten |
| `error: git include missing: the file does not exist` | Eine Git-Konfiguration bindet eine Datei im Projektordner ein (`include.path`), die es nicht gibt. Die KI könnte sie anlegen, und Git auf dem Host würde ausführen, was darin steht | Die Datei anlegen (sie darf leer sein) oder die `include`-Zeile entfernen |
| `error: proxy did not load the allowlists` | Der Proxy hat die Listen der neuen Session nicht geladen, die Session startet deshalb nicht. Darunter steht, was er dazu gesagt hat | `ocbox restart`, danach noch einmal starten |
| `warning: entries of the project file not taken (2)` | Die Datei des Projekts fragt nach einem Eintrag, der mehr öffnet als einen Host, oder nach einem Ziel, zu dem der Proxy nie verbindet. `ocbox` übernimmt ihn nicht und nennt zu jedem Eintrag den Grund | Braucht das Projekt ihn wirklich: `ocbox allow <eintrag>` und die Rückfrage lesen. Sonst die Zeile aus der Datei löschen |
| `warning: extra docker arguments switch off parts of the sandbox` | Die zusätzlichen Docker-Argumente enthalten eine Option, die der Sandbox einen Teil wegnimmt: Rechte, einen Namensraum oder Dateien des Rechners, einen Weg am Proxy vorbei, einen Teil des Images. Die Zeile `risky:` nennt die Option, darunter steht `OCBOX_DOCKER_ARGS` im Ganzen | Selbst gesetzt und gewollt: nichts. Sonst `OCBOX_DOCKER_ARGS` in `settings` und in der Umgebung der Shell prüfen |
| `warning: settings from the environment win over the settings file` | Eine Einstellung, die den Rechner schützt oder bestimmt, welche Images laufen, kommt aus einer Umgebungsvariable und weicht von `settings` ab, z.B. `OCBOX_GIT_SCAN=0`. Auch `OCBOX_CONFIG_DIR` und `OCBOX_DATA_DIR` zählen dazu. Eine Variable kann aus einer Datei des Projekts stammen, etwa aus den Terminal-Einstellungen eines Editors | Selbst gesetzt: nichts. Sonst nachsehen, woher sie kommt (Shell-Profil, `.vscode/settings.json` des Projekts), und sie entfernen |
| `warning: the sandbox runs as root: ocbox was started as root` | `ocbox` lief mit `sudo` oder in einer WSL-Distribution, deren Standardbenutzer root ist. Die Sandbox hat dann die Benutzer-ID 0 | `ocbox` als eigener Benutzer starten |
| `session ended without its end checks: checking now what it left` | Eine frühere Session in diesem Ordner endete, ohne dass `ocbox` ihre Schlussprüfungen machen konnte (Terminal geschlossen, `ocbox` beendet, Rechner aus). Der Start holt sie nach: offener Rebase, Ordner ohne Groß-/Kleinschreibung, neu angelegte Editor-Ordner | Die Warnungen darunter lesen. Was der Proxy in jener Session abgewiesen hat, zeigt `ocbox blocked` |
| `running sessions are without network and model now (2)` | `ocbox down` hat Proxy, Fetcher und LLM-Gateway gestoppt, während Sessions liefen. OpenCode zeigt dort nur noch Verbindungsfehler | `ocbox up` verbindet sie wieder |
| `warning: this drive ignores letter case: git protection is not reliable` | Projekt auf einem Windows-Laufwerk: Der Schutz von Git und `.sandbox` ist lückenhaft | Projekt in die WSL legen oder einmal `ocbox casedir`, siehe [Windows](../getting-started/windows.md) |
| `warning: folders no longer case-sensitive (2)` | Ein Ordner hat während der Session sein Flag verloren | `config` und `hooks` der Repos darin und `.sandbox` ansehen, bevor man Git benutzt oder das Projekt-Image baut |
| `warning: project is on the Windows filesystem: slow, permission quirks` | Projekt unter `/mnt/c` in der WSL: langsam | Projekt ins WSL-Dateisystem legen |
| `warning: no key for the LLM server: OpenCode cannot use it` | Der Key fehlt in der `env`-Datei | Key eintragen, `ocbox doctor` prüft den Server |
| `error: unknown command "statsu"` | Das erste Wort ist kein Befehl von `ocbox`. Bei einem Tippfehler nennt die Zeile `do:` den gemeinten Befehl | Befehl korrigieren (`ocbox help` zeigt alle), oder `ocbox -- statsu`, wenn das Wort an OpenCode gehen soll |
| `error: command of OpenCode, not of ocbox: run` | Befehle von OpenCode gehen nur nach `--` durch | `ocbox -- run "…"` |
| `error: unexpected argument "--fix"` | Hinter einem Befehl steht ein Wort, das er nicht kennt. `ocbox` führt ihn dann nicht aus. Darunter steht, wie der Befehl aufgerufen wird | Aufruf korrigieren, `ocbox help <befehl>` zeigt die Einzelheiten |
| `old image or settings still running (2 containers)` | Die genannten Container (Proxy, Fetcher, dessen Egress oder LLM-Gateway) laufen so weiter, wie sie gestartet wurden, mit altem Image, alten Einstellungen und alten Netzen, weil ein Neustart laufende Sessions stören würde. Neue Regeln aus einem neuen Image gelten bis dahin nicht | Nach den Sessions `ocbox restart`, oder nichts tun: Der nächste Start ohne laufende Session erledigt es |

Sicherheitswarnungen vor dem Start warten auf Enter, wenn ein Ordner sie zum ersten Mal zeigt oder sie sich geändert haben. Dieselbe Warnung erscheint danach weiter, hält den Start aber nicht mehr an. Die Warnung zu neuen Git-Repos wartet immer.

Die KI bekommt von den Web-Tools `DENIED` (abgelehnt, nicht erneut versuchen), `NO_ANSWER` (niemand hat geantwortet, später noch einmal) oder `BLOCKED` (URL nicht zulässig oder zu viele wartende Anfragen). Nicht zulässig ist auch eine URL mit Zeichen außerhalb von ASCII: Die KI schreibt sie prozentkodiert (`%C3%B6` für ö), damit der Dialog genau das zeigt, was gesendet wird.

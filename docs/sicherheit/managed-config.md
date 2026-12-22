# Managed Config und Policies

Provider, Modelle, Web-Tools und die netzwerkrelevanten Regeln stehen in der **Managed Config** des Images (`image/opencode/managed.jsonc` → `/etc/opencode/opencode.jsonc`). Die API des LLM-Servers und die Modelle werden beim Build eingesetzt (`--build-arg LLM_API=…` und `LLM_DEFAULT_MODEL=…` aus `build.conf` bzw. CI-Variablen, die Modelle aus `image/opencode/models.jsonc`). Als URL steht dort fest das [LLM-Gateway](llm-gateway.md), die URL des Servers selbst (`LLM_BASE_URL`) kommt ins Gateway-Image. Beides steht danach in der Managed Config, keine User- oder Projekt-Config kann es ändern. `{env:…}`-Platzhalter sind in Managed Config nicht vorgesehen.

## Was Policies leisten

Sie binden den OpenCode-Prozess, den `ocbox` startet, und regeln, welche Tools das Modell dort nutzen darf. Eine Grenze gegen die Shell sind sie nicht: Der Agent kann in der Sandbox ein eigenes `opencode` mit eigener Konfiguration starten oder im Home eine eigene `~/.config/opencode` ablegen. Was er damit erreicht, begrenzen Netz (Proxy, Fetcher mit Freigabe) und Mounts, nicht die Policies. Eine Regel wie „kein `git push`“ in der Config hält also ein Modell davon ab, es versehentlich zu tun, aber keinen Agenten, der es darauf anlegt.

Policies sind harte allow/deny-Regeln, die letzte passende gewinnt. Policies aus der Managed Config werden zuletzt ausgewertet, ein `allow` in User- oder Projekt-Config hebt ein `deny` von dort also nicht auf. Die Tabelle zeigt, was OpenCode dem Modell verwehrt, nicht was die Sandbox verhindert: Jeder Prozess in der Sandbox kann dasselbe ohne OpenCode versuchen (eine URL über den Proxy abrufen, das LLM-Gateway direkt ansprechen, einen anderen Client starten) und scheitert dann an Netz, Mounts und Gateway oder gar nicht. Policies schützen vor Versehen und führen den Agenten. Getestet mit 2.5.0 und 2.6.6:

| Was | Wie | Ergebnis |
|---|---|---|
| Nur der eigene Provider | `provider.use`: `deny *`, dann `allow selfhosted` | ✅ Provider aus User-Config (`evil`) sind nicht sichtbar, `-m evil/m` gibt „Model unavailable“. Free-/Zen-Modelle sind weg. |
| LLM-URL umbiegen | User-Config setzt `providers.selfhosted.settings.baseURL` | ✅ Die Managed Config gewinnt, es kommt kein Request beim fremden Server an. |
| Policy per User/Projekt aushebeln | `allow` in `~/.config/…` und `opencode.json` im Projekt | ✅ Wirkt nicht. |
| **Nur bestimmte Modelle** | `provider.use` mit `selfhosted/modell` | ❌ Keine Wirkung, die Resource ist nur die Provider-ID. User- **und Projekt**-Config können dem Provider `selfhosted` weitere `models` hinzufügen. |
| Eingebaute Web-Tools aus | `tool.use` deny `webfetch:*`, `websearch.use` deny `*` | Ersetzt durch die Web-Tools des Fetchers (`research_fetch`, `research_search`), die auf dem Host freigegeben werden, unabhängig von `--auto`. `websearch` bekommt das Modell gar nicht angeboten. `webfetch` steht weiter in der Tool-Liste, jeder Aufruf endet aber mit „Blocked by configuration policy“ (OpenCode 2.6.6, Test in der CI) |
| `--auto` ganz abschalten | `experimental.tool.auto` deny `*` | ⚠️ Das schaltet nicht das Flag ab, sondern lässt *jedes* Shell-Kommando fragen, auch ohne `--auto`. Damit ist die Autonomie in der Sandbox weg, deshalb ist es nicht aktiv. |

## Modelle begrenzen

Weil die `baseURL` fest ist, können zusätzliche Modell-Einträge nur gegen den eigenen Server laufen. Die tatsächliche Modell-Allowlist ist also das, was der Server ausliefert. Sollen auf einem Server mehr Modelle laufen, als OpenCode nutzen darf, gehört die Begrenzung auf die Serverseite, z.B. ein Gateway wie LiteLLM mit API-Keys, die auf bestimmte Modelle beschränkt sind. Mit `OPENCODE_DISABLE_PROJECT_CONFIG=1` lassen sich Projekt-Configs ganz abschalten, dann kann auch kein Repo Modelle eintragen. Das kostet aber projektspezifische Agents und Commands und ist deshalb nicht aktiv.

## Hinweise in jeder Session

Die Managed Config lädt `/etc/opencode/AGENTS.md` (`"instructions"`, Quelle `image/opencode/AGENTS.md`). OpenCode schickt den Text in jeder Session an das Modell. Er ist deshalb bewusst sehr kurz und sagt nur, was Netzfehler in der Sandbox bedeuten: Bei einem 403 des Proxys bittet der Agent um `ocbox allow <host>`. Bricht bei einem freigegebenen Host der TLS-Handshake ab, ist der Host nicht erreichbar oder der Proxy hat die Verbindung beendet (siehe [Name im TLS-Handshake](proxy.md#tls-name)), der Agent soll dann nicht nach einem Zertifikatsproblem suchen und die TLS-Prüfung nicht abschalten. Alles Weitere steht in den Skills.

## Dateien in `/tmp`

Die Managed Config erlaubt Lesen und Schreiben unter `/tmp` ohne Rückfrage (`external_directory`, `/tmp/*`). OpenCode legt dort lange Tool-Ausgaben ab (`/tmp/opencode`), der Agent seine Zwischendateien. `/tmp` ist ein tmpfs der Session (wie `/var/tmp`, beide mit der Größe `OCBOX_TMP_SIZE`), in das die Shell ohnehin schreibt. Für andere Ordner außerhalb des Projekts gilt weiter, was die User-Config sagt, in der Vorlage eine Rückfrage.

## Der gemountete Ordner

OpenCode zählt alles außerhalb des Ordners, in dem es läuft, als „external“, auch nach einem Wechsel mit `/cd`. Ist ein Workspace mit mehreren Repos gemountet und OpenCode in eines davon gewechselt, wären die benachbarten Repos sonst bei jedem Zugriff eine Rückfrage. `ocbox` gibt der Session deshalb in `OPENCODE_CONFIG_CONTENT` eine Regel mit, die `external_directory` für den gemounteten Ordner und alles darunter erlaubt (`<Ordner>/*`). OpenCode wendet diese Config nach User- und Projekt-Config an, ein „ask“ dort ändert daran nichts. Enthält der Pfad `*` oder `?`, entfällt die Regel, weil OpenCode die Zeichen als Platzhalter liest und damit auch andere Ordner frei wären.

## Skills

Die Managed Config nimmt `/etc/opencode/skills` in die Skill-Quellen auf (`"skills"`). Dort liegen `sandbox`, `sandbox-image` und `sandbox-browser` aus `image/opencode/skills/`. OpenCode zeigt dem Modell bei jedem Schritt nur ID und Beschreibung und lädt den Inhalt erst bei Bedarf über das `skill`-Tool (mit 2.6.6 für `sandbox` und `sandbox-image` geprüft: beide stehen in der Skill-Liste der Anfrage). Weil `ocbox` nach dem Projekt-Build `/etc/opencode` aus dem Basis-Image wiederherstellt, kann ein Projekt-Image die Skills nicht ändern.

## Weitere Regeln

Außerdem gesetzt: `experimental.permission.save` deny, d.h. kein „Allow always“ bei Rückfragen in OpenCode, und `integration.use opencode` deny. Das „Allow always“-Verhalten ist nicht interaktiv in der TUI getestet.

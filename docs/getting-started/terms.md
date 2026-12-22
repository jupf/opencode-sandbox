# Begriffe

| Begriff | Bedeutung |
|---|---|
| Projekt | Die Git-Wurzel des Ordners, in dem `ocbox` gestartet wird, ohne Git der Ordner selbst. Am Projekt hängen Sandbox-Home, Allowlist und Projekt-Image. Eingehängt wird trotzdem nur der Ordner, in dem man startet, siehe [Projekt und gestarteter Ordner](#projekt-und-gestarteter-ordner) |
| Sandbox-Session | Ein Lauf von `ocbox` bzw. `ocbox shell`: ein Container mit eigenem Netz. Nicht zu verwechseln mit der Sitzung in OpenCode, die `ocbox -- -c` fortsetzt |
| Image-Variante | Welches Sandbox-Image läuft: `base`, `node`, `java`, `dotnet`, `full`, `browser` |
| Projekt-Image | Ein eigenes Image des Projekts aus `.sandbox/Dockerfile`, das auf einer Image-Variante aufsetzt |
| Sandbox-Home | `/home/dev` im Container, pro Projekt getrennt: OpenCode-Verläufe und Paket-Caches |
| Allowlist-Eintrag | Ein Host, den Programme in der Sandbox über den Proxy erreichen dürfen: `ocbox allow` |
| Host-Anfrage des Projekts | Hosts, die ein Repo in `.sandbox/allowlist.txt` vorschlägt. Sie gelten erst nach einem „y“ im Terminal |
| Web-Tools | `research_fetch` und `research_search`, der einzige Weg der KI ins freie Web |
| Web-Freigabe | Die Antwort im Dialog (oder in `ocbox approvals`) auf eine Anfrage der Web-Tools |
| Image-Freigabe | Das „y“ im Terminal, bevor `ocbox` ein neues oder geändertes Projekt-Image baut |

## Projekt und gestarteter Ordner

`ocbox` hängt nur den Ordner ein, in dem es gestartet wird. Sandbox-Home, Allowlist und Projekt-Image gehören dagegen zum Projekt, also zur Git-Wurzel. Startet man in einem Unterordner eines Repos (`repo/src`), sieht die Sandbox nur diesen Unterordner: Es gibt dort kein `.git`, Git funktioniert in der Sandbox nicht, und die KI kann keine Entwürfe nach `.sandbox/draft/` schreiben. `ocbox` sagt das beim Start. Für die Arbeit mit Git startet man in der Git-Wurzel.

`ocbox allow <host>` in einem Ordner ohne Git gilt nur für Sessions, die genau dort starten. `ocbox` weist darauf hin. Für alle Projekte nimmt man `ocbox allow -g`.

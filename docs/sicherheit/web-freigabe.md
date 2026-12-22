# Freigabe auf dem Host

Der Fetcher ist aus der Sandbox über `http://ocbox-fetch:8000/mcp` erreichbar, sonst könnte OpenCode ihn nicht nutzen. Eine Rückfrage nur in OpenCode wäre deshalb keine Sperre: Das Shell-Tool (oder ein `postinstall`-Skript) könnte den Endpoint direkt per `curl` aufrufen. Deshalb fragt der Fetcher selbst, und zwar den Menschen auf dem Host:

![Ablauf einer Web-Freigabe: Der Fetcher fragt erst auf dem Host, dann löst er den Namen auf und holt die Seite.](../bilder/web-freigabe.svg)

Das Bild zeigt eine einzelne Seite. Bei einer Suche steht der Suchbegriff im Dialog, und ihre Treffer liest dieselbe Session danach eine Weile ohne neue Frage, siehe [Weniger Fragen](#weniger-fragen).

## Ablauf einer Freigabe

Vor jedem Abruf, noch **vor der DNS-Auflösung**, schickt der Fetcher die URL an `ocbox` auf dem Host (bei einer Suche den Suchbegriff). Die DNS-Auflösung kommt bewusst danach, sonst könnte schon ein Lookup von `<daten>.angreifer.example` Daten verraten.

Der Weg dorthin: `ocbox` startet `docker exec -i ocbox-fetch python -I /app/approve_bridge.py` (`-I`: keine Module aus dem aktuellen Ordner oder aus `PYTHON*`-Variablen). Das Skript verbindet stdin/stdout mit einem Unix-Socket im `/tmp` des Fetcher-Containers. Das kann nur, wer Docker auf dem Host bedienen darf. Die Sandbox hat weder den Docker-Socket noch Zugriff auf dieses `/tmp`.

## Weiterleitungen

Leitet eine Seite auf einen anderen Origin weiter (anderer Host, Port oder Schema, also auch https → http), wird erneut gefragt. Nur http → https auf demselben Host geht ohne neue Frage durch.

## Warten statt ablehnen

Das ist wie bei den Rückfragen in OpenCode selbst: Eine Anfrage wartet, bis jemand antwortet. Das gilt auch, wenn gerade kein `ocbox` läuft (sie wartet dann, bis eins startet), und hinter einer schon offenen Frage (es kommt immer nur ein Dialog). Wer kurz weg ist, findet den Dialog bei der Rückkehr vor, und der Agent hat nicht in der Zwischenzeit aufgegeben.

Erst nach 11 Stunden (knapp unter dem 12-Stunden-Tool-Timeout von OpenCode, `APPROVE_TIMEOUT` im Fetcher) gibt der Fetcher auf und schließt den Dialog. Der Agent bekommt dann eine eigene Meldung: `NO_ANSWER` („Nutzer war nicht da, keine Ablehnung, später erneut versuchen oder nachfragen“). Ein Klick auf „Deny“ ergibt dagegen `DENIED` („nicht erneut versuchen“), unzulässige URLs ergeben `BLOCKED`.

<a id="weniger-fragen"></a>

## Weniger Fragen

Eine Recherche ist eine Suche und eine Handvoll Seiten. Ein Dialog pro Seite gewöhnt einem an, „Allow“ zu klicken, ohne zu lesen. Deshalb:

- **Treffer einer freigegebenen Suche** liest dieselbe Session 5 Minuten lang ohne neue Frage (`RESULT_TTL`). Der Suchdialog kündigt das an („Includes: reading the pages this search returns“). Der Grund: Diese URLs stammen vom Suchanbieter, nicht von der KI, sie können also keine Daten aus dem Projekt tragen. Es gilt nur für genau die gelieferten URLs. Ausgenommen sind URLs mit Query-String und URLs, deren Host schon im Suchbegriff stand, auch als Über- oder Unterdomain (dann hätte die KI das Ziel gewählt). Eine Weiterleitung auf einen anderen Origin fragt weiterhin. Was bleibt: Die KI wählt, welchen der Treffer sie liest, und der Betreiber der Seite sieht den Abruf. `OCBOX_FETCH_SEARCH_RESULTS=0` in `settings` schaltet das ab (wirkt nach `ocbox down` und `ocbox up`), dann fragt jeder Abruf.
- **Sammeldialog:** Warten mehrere Abrufe derselben Session, nennt der Dialog des ersten bis zu 5 weitere mit voller URL („Also waiting“, `APPROVE_BATCH`) und bekommt einen dritten Button „Allow all N“. Auch bei jeder weiteren steht, ob ihr Host neu ist. „Allow“ gilt nur für die erste URL, „Deny“ ebenfalls, die übrigen fragen dann einzeln. Suchen kommen nie in einen Sammeldialog. In `ocbox approvals` ist es die Antwort `a`.
- **Neuer Host:** Über dem Host steht, ob die Session von dort schon etwas lesen durfte („new in this session“, „allowed 3 times before in this session“). Ein neuer Host verdient den genaueren Blick.
- **Mit der Session vorbei:** Beides, die freien Treffer und die Zählung, gilt nur für die Session, die gefragt hat. An der Adresse allein erkennt der Fetcher sie nicht, denn Docker gibt die Adresse einer beendeten Session der nächsten. Er merkt sich deshalb dazu die Nummer der Netzwerkschnittstelle, über die eine Anfrage kam: Jede Session hat ihr eigenes Netz, und der Kernel vergibt eine Nummer nicht zweimal. Ist die Schnittstelle weg, vergisst er alles, was zu ihr gehört.

## Reihenfolge

Jede Session hat ihre eigene Warteschlange. Der Fetcher bleibt bei einer Session, solange sie weitere Anfragen hat, aber höchstens 3 hintereinander (`APPROVE_STREAK`), dann kommt die nächste Session mit wartenden Anfragen dran. So bleibt man im selben Kontext, und keine Session kann die anderen dauerhaft verdrängen. Pro Session warten höchstens 10 Anfragen (`APPROVE_MAX_WAITING`), weitere bekommen sofort `BLOCKED`.

## Der Dialog unter Linux

`ocbox` zeigt einen **zenity-Dialog** (unter WSL über WSLg, `sudo apt install zenity`). Das Layout entspricht dem Windows-Dialog: Oben steht groß die Art der Anfrage mit dem Projekt („Read a web page?  –  shop“ blau, „Search the web?  –  shop“ lila), darunter eingerückt Host, URL und Projektpfad bzw. Suchbegriff. Unten steht klein und grau, wie viele Anfragen noch warten („2 more from this project, 1 from other projects waiting“). Der Fenstertitel (auch in der Taskleiste) nennt Art und Projekt. Werte aus der Sandbox werden für die Pango-Formatierung escaped, können also selbst nichts formatieren. Das Projekt ermittelt `ocbox` aus der IP der anfragenden Sandbox (Label `ocbox-sandbox-project` am Session-Container).

Der Dialog nimmt keine Tastatureingaben an: Er erscheint, während der Nutzer in der TUI tippt, und ein Enter für den Prompt würde sonst die Anfrage ablehnen. zenity hat dafür keinen Schalter. `ocbox` merkt sich deshalb, welches Fenster vor dem Dialog den Tastaturfokus hatte, und gibt ihn dorthin zurück, sobald der Dialog ihn bekommt. Hatte ihn kein Fenster (unter WSLg liegt die Tastatur bei einem Windows-Programm, auf einem X-Server ohne Fenstermanager folgt sie dem Mauszeiger), setzt `ocbox` den Fokus auf „keines“, solange der Dialog offen ist: X verwirft die Tasten dann. Das Root-Fenster taugt dafür nicht, denn X reicht dessen Tasten an das Fenster unter dem Mauszeiger weiter. Es schaut alle 100 ms nach, dazwischen kann ein Tastendruck durchkommen. Ein Klick auf die Buttons funktioniert ohne Fokus.

Das braucht `xdotool` und den X11-Modus. Fehlt eines davon (kein `xdotool`, kein X11-Server, `OCBOX_DIALOG_POSITION=0`), ist der Dialog ein gewöhnliches Fenster: Enter und Esc lehnen ab, Tab und Enter erlauben. `ocbox doctor` markiert diesen Fall mit `(!)` und nennt, was fehlt. Mit `OCBOX_DIALOG_KEYBOARD=1` bleibt der Fokus beim Dialog, Standard-Button ist „Deny“.

Weil der Dialog den Fokus nicht bekommt, holt ihn auch nichts nach vorn: `ocbox` holt ihn deshalb jede Sekunde über die anderen Fenster (mit neuerem `xdotool` zusätzlich als „immer im Vordergrund“) und setzt den Dringlichkeits-Hinweis für die Taskleiste. Wartet eine Anfrage 30 Sekunden, läutet die Session einmal die Terminal-Glocke (`OCBOX_DIALOG_BELL=0` schaltet das ab).

Mit `xdotool` (`sudo apt install xdotool`) öffnet sich der Dialog dort, wo man ihn zuletzt hingeschoben hat. `ocbox` startet ihn dann über X11 (XWayland, bei WSLg dabei) und merkt sich die Position in `~/.local/share/opencode-sandbox/run/dialog-position`. Liegt kein Teil davon mehr auf dem Bildschirm (Monitor abgesteckt), platziert ihn der Fenstermanager. Ragt er fast ganz heraus, schiebt `ocbox` ihn so weit zurück, dass Titelleiste, ein Drittel der Breite und ein Drittel der Höhe sichtbar sind. Halb herausgeschoben bleibt er, wo er ist. Die Windows-Taskleiste kennt X11 unter WSLg nicht, der Dialog kann also unten teilweise dahinter liegen. Unter reinem Wayland darf eine App ihre Fensterposition weder lesen noch setzen, ohne `xdotool` platziert deshalb WSLg den Dialog.

Mit 125 % Windows-Skalierung unter WSLg getestet: scharf. Ab 200 % können X11-Fenster unscharf wirken (XWayland wird hochskaliert, nicht getestet). Dann hilft `GDK_SCALE=2` in der Shell-Umgebung, oder man schaltet den Modus mit `OCBOX_DIALOG_POSITION=0` in `settings` ab. 

Unter Linux/WSL werden keine Windows-Prozesse (PowerShell o.ä.) gestartet. Unter nativem Windows zeigt `ocbox.exe` den Dialog selbst, siehe [Windows](windows.md).

## Ohne Dialog

Ohne Dialog (kein zenity, kein WSLg) gibt man in einem zweiten Terminal mit `ocbox approvals` frei. Laufen mehrere `ocbox`-Prozesse, fragt der Fetcher den zuletzt verbundenen, `ocbox approvals` übernimmt also, solange es läuft.

## Abbruch und Log

Bricht OpenCode den Aufruf ab, verschwindet der Dialog ebenfalls. Jede Entscheidung steht im Log (`ocbox fetchlog`), `ocbox doctor` zeigt, wie freigegeben wird. URLs stehen dort ohne Query-Werte und Fragment (`?token=…`), dazu ein kurzer Hash der vollen URL, Suchbegriffe nur als Länge und Hash: Query-Strings tragen oft Tokens. Der Proxy loggt ebenfalls ohne Query (`strip_query_terms`), bei HTTPS ohnehin nur Host und Port. Die Logs von Proxy und Fetcher sind auf 3 × 10 MB begrenzt.

In OpenCode selbst fragen die Web-Tools nicht noch einmal (`allow` in der Managed Config), damit man nicht doppelt bestätigt.

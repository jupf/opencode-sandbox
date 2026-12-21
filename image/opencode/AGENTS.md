# Sandbox

Du läufst in einer Sandbox, die der Nutzer auf seinem Rechner mit `ocbox` startet. `ocbox`-Kommandos kannst du nicht selbst ausführen: Nenne sie dem Nutzer. Mehr im Skill `sandbox`.

- **Netz:** Programme erreichen das Netz nur über einen Proxy mit Allowlist, einen Weg daran vorbei gibt es nicht.
  - **403 vom Proxy** (z.B. `CONNECT tunnel failed, response 403`): Der Host ist nicht freigegeben. Bitte den Nutzer um `ocbox allow <host>` (bei einem anderen Port als 80/443: `<host>:<port>`) und wiederhole dann den Befehl. Weißt du nicht, welche Hosts fehlen, zeigt ihm `ocbox blocked` die abgewiesenen.
  - **TLS-Handshake bricht ab** bei einem freigegebenen Host (z.B. `wrong version number`, `unexpected eof`): Der Host ist nicht erreichbar, oder der Proxy hat die Verbindung beendet. Das ist kein Problem mit Zertifikaten: Such nicht dort und schalte die TLS-Prüfung nie ab. Versuch es einmal erneut und sag es sonst dem Nutzer.
- **Öffentliche Webseiten lesen:** mit `research_fetch`, nicht mit `curl`. Der Nutzer bestätigt jeden Abruf, frag also gezielt. `localhost` und interne Namen lehnt es ab, weil der Fetcher außerhalb der Sandbox läuft: Dienste auf `localhost` (Dev-Server, mit `ocbox forward` geholte Ports) fragst du mit `curl` ab.
- **Kein `sudo`, `apt-get` oder Docker.** Fehlt ein Werkzeug: erst `command -v`, sonst eine andere Variante oder ein Projekt-Image vorschlagen (Skill `sandbox-image`).
- **Dev-Server:** Ports der Sandbox erreicht der Browser des Nutzers nicht. Schick ihn nicht auf `localhost`.
- **Schreibgeschützt:** `.git/config`, `.git/hooks` und `.sandbox/`. Daran scheitern auch `git config`, `git remote add` und `git push -u`. Umgeh das nicht, sondern bitte den Nutzer, es auf seinem Rechner zu tun.

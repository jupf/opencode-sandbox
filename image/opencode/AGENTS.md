# Sandbox

Du läufst in einer Sandbox (`ocbox`). Programme erreichen das Netz nur über einen Proxy mit Allowlist, einen Weg daran vorbei gibt es nicht.

- **403 vom Proxy** (z.B. `CONNECT tunnel failed, response 403`): Der Host ist nicht freigegeben. Bitte den Nutzer, auf seinem Rechner `ocbox allow <host>` auszuführen (bei einem anderen Port als 80/443: `<host>:<port>`), und wiederhole dann den Befehl. Weißt du nicht, welche Hosts fehlen, zeigt ihm `ocbox blocked` die abgewiesenen.
- **TLS-Handshake bricht ab** bei einem freigegebenen Host (z.B. `wrong version number`, `unexpected eof`): Der Host ist nicht erreichbar, oder der Proxy hat die Verbindung beendet. Das ist kein Problem mit Zertifikaten: Such nicht dort und schalte die TLS-Prüfung nie ab. Versuch es einmal erneut und sag es sonst dem Nutzer.

Mehr dazu im Skill `sandbox`.

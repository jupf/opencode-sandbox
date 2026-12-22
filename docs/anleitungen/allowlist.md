# Hosts freigeben

`ocbox allow <host>` im Projektordner (oder einem Unterordner) gibt den Host nur für Sessions dieses Projekts frei. Projekt ist die Git-Wurzel, sonst der Ordner. `ocbox allow -g <host>` gilt für alle Projekte, z.B. für einen Repository-Manager. `ocbox allowlist` zeigt beide Listen, `ocbox project` die des Projekts.

Ein Eintrag wirkt sofort: Den abgewiesenen Befehl in der Sandbox einfach wiederholen, ein Neustart ist nicht nötig. `ocbox blocked` zeigt, was gefehlt hat, samt den passenden `ocbox allow`-Zeilen. Die Namen dort stammen aus der Sandbox. Freigeben sollte man nur Hosts, die man kennt und die das Projekt braucht.

Oft bittet der Agent um eine Freigabe ("bitte `ocbox allow cdn.example.com` ausführen"). `ocbox allow <host>` sagt deshalb unter jedem Eintrag, was der Proxy dazu gesehen hat:

```
ocbox: allowed for project shop: cdn.example.com
  blocked in the last 2h (14)
```

Steht dort `not blocked in the last 2h: no session asked for it`, hat in dieser Zeit keine Session des Projekts nach dem Namen gefragt (mit `-g`: keine Session überhaupt). Das ist normal, wenn man einen Host im Voraus freigibt. Kam der Name vom Agenten, lohnt ein zweiter Blick: ein Tippfehler, oder ein Name, den er nur vermutet. Läuft der Proxy nicht, fehlt die Zeile.

Eine Freigabe läuft nicht ab. `ocbox allowlist` zeigt hinter jedem eigenen Eintrag den Tag, an dem er dazukam (`# added 2026-12-10`), `ocbox disallow <host>` nimmt ihn wieder heraus.

**Paket-Registries** (npm, PyPI, Maven Central, Gradle, NuGet) sind von Haus aus nicht freigegeben.
Was eine Session ins System installiert, ist mit ihrem Container weg.
Werkzeuge und Pakete, die ein Projekt immer braucht, gehören deshalb ins [Image des Projekts](projekt-image.md):
Das baut der Rechner, und dort sind die Registries erreichbar.
Braucht ein Projekt eine Registry trotzdem während der Session, etwa für wechselnde Werkzeuge, stehen sie nach `ocbox project init <variante>` auskommentiert in `.sandbox/allowlist.txt`: das `# ` vor den Zeilen entfernen.
Ohne `.sandbox/` gibt man sie einzeln frei, z.B. `ocbox allow registry.npmjs.org`.
Gibt es im Team einen Repository-Manager (Nexus, Artifactory, …), ist er der bessere Weg:
Er steht einmal in `proxy/allowlist.d/` des Team-Builds, kein Projekt fragt mehr nach öffentlichen Registries, und er bietet nur Lesen an, siehe [Grenzen](../sicherheit/grenzen.md#paket-registries).

Braucht ein Projekt immer bestimmte Hosts, kann es sie in `.sandbox/allowlist.txt` vorschlagen (eine Zeile pro Host, Format wie bei `ocbox allow`). Das ist nur eine Anfrage: Beim nächsten Start zeigt `ocbox` die Hosts, die noch fehlen, und fragt `Allow these hosts for this project? [y/N]`. Erst dann landen sie in der Liste auf dem eigenen Rechner. Gefragt wird einmal pro Fassung der Datei. Einträge, die mehr öffnen als einen Host (`.com`, ein Netz größer als /16, ein Name ohne Punkt, `localhost`, `host.docker.internal`), übernimmt `ocbox` aus der Datei nie und nennt sie beim Start. Die ersten drei trägt, wer sie braucht, mit `ocbox allow` selbst ein. Für einen Port des Rechners gibt es `ocbox forward`. Steht beim selben Start auch die Freigabe eines Projekt-Images an, kommen beide in einer Frage: `Build this image and allow these hosts for this project? [y/N/i]`, mit `i` baut `ocbox` nur das Image. Warum das so ist, steht unter [Allowlist pro Projekt](../sicherheit/proxy.md#allowlist-pro-projekt).

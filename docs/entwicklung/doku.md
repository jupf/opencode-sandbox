# Diese Doku

Die Seiten sind Markdown unter `docs/`, [Zensical](https://zensical.org) baut daraus die Webseite.
Was für die Texte gilt und in welchen Ordner eine Aussage gehört, steht in [AGENTS.md](https://github.com/jupf/opencode-sandbox/blob/main/AGENTS.md#regeln-für-doku-und-texte).
Hier steht nur, was die Webseite dazu braucht.

```bash
make docs          # nach site/ bauen, eine Warnung bricht ab
make docs-serve    # Vorschau auf http://localhost:8000, baut bei Änderungen neu
```

Beides braucht Python ≥ 3.11 und legt Zensical in `.venv-docs/` ab.
Die Versionen stehen mit Hashes in `tools/docs/requirements.txt`, dem Lockfile zu `requirements.in` daneben.
`make docs-lock` erneuert es.

Der Workflow `.github/workflows/docs.yml` baut die Seiten in jedem Pull Request.
Nach einem Merge auf `main` veröffentlicht er sie auf GitHub Pages.
In den Einstellungen des Repos muss dafür unter Pages als Quelle „GitHub Actions“ gewählt sein.

## Seiten schreiben

- **Navigation:** Eine neue Seite gehört in `nav` in `zensical.toml`, sonst findet sie nur die Suche.
- **Links** zeigen auf die Markdown-Datei (`../sicherheit/proxy.md#tls-name`), dann gehen sie auch auf GitHub.
  Eine Datei außerhalb von `docs/` ist keine Seite, dorthin führt die volle Adresse auf GitHub.
- **Verschachtelte Listen** mit vier Leerzeichen einrücken und vor jeder Liste eine Zeile frei lassen.
  Sonst zeigt die Webseite sie anders als GitHub.
- **Senkrechter Strich in Tabellen:** Im Code einer Tabelle braucht GitHub `\|`, die Webseite zeigt den Backslash mit an.
  Solche Beispiele auf zwei aufteilen oder umschreiben.
- **Nichts von fremden Servern:** Die Seiten laden keine Schriften und Skripte aus dem Netz.

## Grafiken

Die Grafiken sind SVG-Dateien in `docs/bilder/`, von Hand lesbar und mit Farben für helle und dunkle Darstellung (`prefers-color-scheme`).
Eine Farbe hat überall dieselbe Bedeutung: Gelb ist die Sandbox, Grün, was sie einschränkt, Violett, was der Benutzer entscheidet.

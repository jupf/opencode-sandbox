# Diese Doku

Die Seiten sind Markdown unter `docs/`, [Zensical](https://zensical.org) baut daraus die Webseite. Navigation und Einstellungen stehen in `zensical.toml`. Eine neue Seite gehört dort in `nav`.

```bash
make docs          # nach site/ bauen, eine Warnung bricht ab
make docs-serve    # Vorschau auf http://localhost:8000, baut bei Änderungen neu
```

Beides braucht Python ≥ 3.11 und legt Zensical in `.venv-docs/` ab. Die Versionen stehen mit Hashes in `tools/docs/requirements.txt`, dem Lockfile zu `requirements.in` daneben. `make docs-lock` erneuert es.

Der Workflow `.github/workflows/docs.yml` baut die Seiten in jedem Pull Request. Nach einem Merge auf `main` veröffentlicht er sie auf GitHub Pages. In den Einstellungen des Repos muss dafür unter Pages als Quelle „GitHub Actions“ gewählt sein.

## Regeln

- **Eine Seite, ein Zweck:** „Einstieg“ und „Anleitungen“ sagen, was zu tun ist. „Nachschlagen“ zählt auf. „Sicherheit“ begründet. Die Begründung wird verlinkt, nicht wiederholt.
- **Links** zeigen auf die Markdown-Datei (`../sicherheit/proxy.md#tls-name`), dann gehen sie auch auf GitHub. `make docs` findet Links und Anker ins Leere.
- **Verschachtelte Listen** mit vier Leerzeichen einrücken und vor jeder Liste eine Zeile frei lassen. Sonst zeigt die Webseite sie anders als GitHub.
- **Garantien:** Ändert sich eine Zusage oder eine Grenze, ändert sich auch die Tabelle in [Garantien und Nicht-Garantien](../sicherheit/garantien.md).
- **Nichts von fremden Servern:** Die Seiten laden keine Schriften und Skripte aus dem Netz.

## Grafiken

Die Grafiken sind SVG-Dateien in `docs/bilder/`, von Hand lesbar und mit Farben für helle und dunkle Darstellung (`prefers-color-scheme`). Eine Farbe hat überall dieselbe Bedeutung: Gelb ist die Sandbox, Grün, was sie einschränkt, Violett, was der Benutzer entscheidet.

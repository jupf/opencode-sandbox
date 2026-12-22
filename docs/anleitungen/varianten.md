# Image-Varianten

`base`, `node`, `java` (JDK 21, Maven, Gradle per Wrapper), `dotnet` (.NET 10), `full` (Node, Java und .NET) und `browser` (Node mit Chromium und Playwright MCP, siehe [Browser-Variante](#browser-variante)). Jede Variante enthält außerdem Python, `psql` und `sqlcmd`.

**Python** ist in allen Varianten dabei: Python 3.13 aus Debian, `python`/`python3`, `pip`, `venv`, [`uv`](https://docs.astral.sh/uv/), dazu `build-essential` und `python3-dev` für native Pakete. PyPI ist wie alle Paket-Registries von Haus aus nicht freigegeben, siehe [Allowlist pro Projekt](allowlist.md).

- Projekte nutzen am besten ein venv oder `uv` (`uv venv`, `uv pip install`, `uv run`).
- Ein einfaches `pip install x` scheitert nicht an PEP 668, sondern installiert nach `~/.local` im persistenten Home des Projekts (`PIP_BREAK_SYSTEM_PACKAGES=1`). Das System-Python bleibt unverändert, das Root-Dateisystem ist ohnehin read-only.
- `uv` lädt keine eigenen Python-Interpreter herunter (`UV_PYTHON_DOWNLOADS=never`), dafür müsste GitHub auf die Allowlist. Andere Python-Versionen kommen deshalb nur über ein [eigenes Image](projekt-image.md).

So wählt `ocbox` die Variante:

- **Standard**: `OCBOX_DEFAULT_VARIANT` in `settings`
- **Pro Projekt**: Datei `.sandbox/config` mit der Zeile `variant=java` (`ocbox project init java` legt sie an)
- **Einmalig**: `ocbox --variant node` oder die Umgebungsvariable `OCBOX_VARIANT=node`.
    Beides gilt vor der Variante des Projekts.
    In `settings` gilt `OCBOX_VARIANT` deshalb nicht: `ocbox` übergeht die Zeile mit einem Hinweis auf `OCBOX_DEFAULT_VARIANT`.

Ports zum Host durchreichen (`-p`) geht nicht: Das Netz der Session ist intern, Docker veröffentlicht dort keine Ports. Einen Dev-Server startet man deshalb auf dem Host, siehe [Bekannte Grenzen](../sicherheit/grenzen.md#ports-zum-host).

## Browser-Variante

Mit `browser` testet die KI Web-Apps selbst in einem headless Chromium, auch Dev-Server, die sie in der Sandbox auf localhost startet. Sie bekommt dafür die Tools des [Playwright MCP](https://playwright.dev/mcp/introduction) (`browser_navigate`, `browser_snapshot`, `browser_click`, `browser_type`, Screenshots, Konsole, Netzwerk). Der Skill `sandbox-browser` erklärt ihr den Ablauf.

- **Snapshots statt Bilder:** Die KI liest die Seite als Accessibility-Baum (Text). Das geht mit jedem Modell, Screenshots helfen nur Modellen mit Bildverständnis.
- **Netz:** Chromium läuft in der Sandbox und hat dasselbe Netz wie `curl`: localhost direkt, alles andere nur über die Allowlist. Bindet die App externe Skripte, Fonts oder APIs ein, zeigt `ocbox blocked` die fehlenden Hosts.
- **Videos:** Die KI kann Abläufe als WebM aufnehmen, mit Kapitelkarten und eingeblendeten Klicks, z.B. für Schulungen. Bitte sie einfach darum („nimm den Bestellablauf als Video auf“). Screenshots und Videos landen in `.playwright-mcp/` im Projekt, das gehört in die `.gitignore`.
- **Eigene Playwright-Tests** des Projekts laufen mit dem Chromium des Images, wenn ihre Playwright-Version zu der des Images passt. Für eine andere Version legt `ocbox project init browser` ein Projekt-Dockerfile mit einem auskommentierten Block an: `PLAYWRIGHT_VERSION` setzen (die Version von `@playwright/test` aus dem Lockfile) und die Zeilen einkommentieren. Dann kommt der Chromium dieser Version aus dem offiziellen Playwright-Image dazu, der des Images bleibt für die Browser-Tools erhalten. Die KI kann das auch als Entwurf schreiben.
- Nur Chromium, kein Firefox oder WebKit. Das Image ist rund 500 MB größer als `node`.

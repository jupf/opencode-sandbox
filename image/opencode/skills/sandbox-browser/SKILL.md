---
name: sandbox-browser
description: Test web apps in a headless Chromium inside this sandbox with the Playwright MCP tools (browser_navigate, browser_snapshot, browser_click, ...), including dev servers you start on localhost, run the project's own Playwright end-to-end tests, and record videos of a workflow (e.g. for training). Load it before testing a bug fix or feature in the browser, when the user asks for a screenshot or a video, or when Playwright tests fail because a browser is missing.
---

# Im Browser testen und Videos aufnehmen

Grundlagen zur Sandbox stehen im Skill `sandbox`.

## Gibt es den Browser?

Den Browser gibt es nur in der Variante **`browser`** (Node.js, Chromium, Playwright MCP). Dann hast du die Tools `browser_*` vom MCP-Server `playwright`. Fehlen sie, läuft eine andere Variante. Dann sag dem Nutzer, er soll `variant=browser` in `.sandbox/config` eintragen (als Entwurf über den Skill `sandbox-image`) oder einmalig `OCBOX_VARIANT=browser ocbox` starten. Das gilt ab dem nächsten Start.

## Was der Browser erreicht

- Chromium läuft **in der Sandbox**, headless, mit einem frischen Profil pro Session (keine Cookies, keine Logins von früher).
- **localhost** erreicht er direkt: Dev-Server, die du in der Sandbox startest (`npm run dev`, `vite`, `python -m http.server`, …).
- Hat der Nutzer einen Port seines Rechners geholt (`ocbox forward <port>`, siehe Skill `sandbox`), ist `http://localhost:<port>` die App, die bei ihm läuft, zum Beispiel seine Dev-Version. Sie verhält sich wie in seinem Browser, weil die Adresse dieselbe ist.
- Alles andere geht wie bei `curl` über den Proxy mit Allowlist. Seiten außerhalb der Allowlist laden nicht (`ERR_TUNNEL_CONNECTION_FAILED` oder 403). Bindet die App externe Skripte, Fonts oder APIs ein, fehlen sie im Test, bis der Nutzer die Hosts freigibt (`ocbox blocked`, `ocbox allow <host>`). Der Browser ist kein Weg, um im Web zu recherchieren, dafür gibt es `research_fetch`.
- Der Nutzer sieht den Browser nicht und erreicht deinen Dev-Server nicht von seinem Rechner aus. Zeig ihm Ergebnisse als Screenshot oder Video.

## Eine Änderung im Browser prüfen

1. Dev-Server **im Hintergrund** starten, mit Log in eine Datei, sonst blockiert das Shell-Tool: `nohup npm run dev > /tmp/dev.log 2>&1 &`. Den Port liest du aus dem Log. Server, die nur auf `127.0.0.1` oder `localhost` lauschen, reichen.
2. `browser_navigate` auf `http://localhost:<port>/…`.
3. `browser_snapshot` liefert die Seite als Accessibility-Baum mit Referenzen (`ref=e12`). Damit klickst (`browser_click`), tippst (`browser_type`, `browser_fill_form`) und wählst aus. Der Snapshot ist Text und funktioniert mit jedem Modell, Screenshots helfen nur Modellen, die Bilder verstehen.
4. Prüfen: Text im nächsten Snapshot, `browser_console_messages` für JavaScript-Fehler, `browser_network_requests` für fehlgeschlagene Requests.
5. Am Ende `browser_close` und den Dev-Server beenden (`kill %1` oder per PID).

## Screenshots und Videos

- Ausgaben ohne eigenen Namen landen in **`.playwright-mcp/`** im Projekt. Relative Dateinamen gelten ab der Projektwurzel. Schlag dem Nutzer vor, `.playwright-mcp/` in die `.gitignore` aufzunehmen.
- **Video eines Ablaufs** (z.B. für Schulungen):
  1. `browser_start_video` mit `filename: ".playwright-mcp/videos/<ablauf>.webm"` und `size: {"width": 1280, "height": 720}`.
  2. Zur Startseite navigieren, **danach** `browser_video_show_actions` (braucht eine offene Seite). Dann blendet das Video zu jedem Klick ein, was passiert, mit Mauszeiger.
  3. Vor jedem Abschnitt `browser_video_chapter` mit kurzem `title` und `description`. Das zeigt eine Kapitelkarte.
  4. Den Ablauf durchklicken. Zwischen deinen Schritten vergeht Zeit zum Nachdenken, die sieht man im Video als Standbild. Plane die Schritte deshalb vorher und klick sie zügig hintereinander.
  5. `browser_stop_video`. Nenne dem Nutzer den Pfad der WebM-Datei.

## Eigene Playwright-Tests des Projekts

- Chromium liegt unter `PLAYWRIGHT_BROWSERS_PATH=/ms-playwright`. Downloads von Browsern sind abgeschaltet (`PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1`). `npx playwright install` brauchst du nicht und es würde ohnehin am Proxy scheitern.
- Jede Playwright-Version braucht ihren eigenen Chromium-Build. Das Image hat den Build seines MCP-Servers (`ls /ms-playwright`). Nutzt das Projekt eine andere Version von `@playwright/test` und meldet Playwright einen fehlenden Browser, braucht es ein Projekt-Image mit dieser Version: Lies die Version aus dem Lockfile und schreib einen Entwurf nach dem Skill `sandbox-image` (Abschnitt „Playwright-Version“).
- Nur Chromium ist da. Projekte, die auch Firefox oder WebKit testen, laufen in der Sandbox mit `--project=chromium`.

# Images aktualisieren

Die Images gelten für den ganzen Rechner, nicht pro Projekt: Ein Pull reicht für alle Projekte mit derselben Image-Variante.

Ein Release von `ocbox` (Version `vX.Y.Z`) startet nur die Images mit seiner Version im Tag (`opencode-sandbox:v1.4.0-full`, `opencode-sandbox-proxy:v1.4.0`, …). Programm und Images passen so immer zusammen. Neuere Images bringt das nächste Release, das man mit `ocbox update` holt. Unter derselben Version ändern sich die Images nur, wenn die CI sie neu baut.

- **Automatische Prüfung:** Beim Start einer Session fragt `ocbox` höchstens einmal am Tag die Registry, ob es für Proxy, Fetcher oder die gestartete Image-Variante etwas Neueres gibt. Verglichen werden nur Prüfsummen, geladen wird nichts. Gibt es etwas, fragt `ocbox` einmal `Pull now? [y/N]`. Bei derselben Prüfung sieht `ocbox` nach, ob es ein neueres Release gibt, und nennt es dann. Ein „n“ gilt bis zur nächsten Prüfung am folgenden Tag. Ohne Terminal, ohne Registry (lokal gebaute Images) oder ohne Antwort der Registry fragt `ocbox` nicht. `OCBOX_UPDATE_CHECK=0` schaltet die Prüfung ab. Sie braucht das Docker-Plugin `buildx` (bei Docker Desktop und den Docker-Paketen dabei).
- **Von Hand:** `ocbox pull` holt Proxy, Fetcher, LLM-Gateway und alle Image-Varianten, die lokal schon vorhanden sind. `ocbox pull java` holt eine bestimmte. Eine Variante, die noch fehlt, zieht `ocbox` beim ersten Start eines Projekts, das sie braucht.
- **Proxy, Fetcher und LLM-Gateway** startet `ocbox` nach einem Pull selbst mit den neuen Images neu, wenn gerade keine Session läuft. Sonst sagt es, dass `ocbox restart` noch aussteht.
- **Projekt-Images** baut `ocbox` beim nächsten Start neu, weil sich ihr Basis-Image geändert hat.
- `ocbox doctor` zeigt in der Zeile `images:`, ob die Registry etwas Neueres hat.

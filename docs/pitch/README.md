# Pitch-Folien

`pitch.pdf` sind sieben Folien (16:9), die ocbox in etwa fünf Minuten vorstellen. Die Quelle ist `pitch.html`.

PDF nach einer Änderung neu erzeugen (Node mit Playwright und Chromium):

```bash
node -e "
const { chromium } = require('playwright');
(async () => {
  const b = await chromium.launch();
  const p = await b.newPage();
  await p.goto('file://' + require('path').resolve('docs/pitch/pitch.html'));
  await p.pdf({ path: 'docs/pitch/pitch.pdf', printBackground: true, preferCSSPageSize: true });
  await b.close();
})();
"
```

Im Browser lässt sich `pitch.html` auch direkt öffnen und über „Drucken“ als PDF speichern (Hintergrundgrafiken einschalten, keine Ränder).

# Overview slides

`overview.pdf` introduces ocbox to someone who does not know it yet, on 16 slides (16:9) that can be read without a speaker.
The source is `overview.html`, the network diagram comes from `docs/images/`.

The slides summarize the documentation.
If a guarantee, a limit, a variant or a command named there changes, change the slide and build the PDF again.

Building the PDF after a change (Node with Playwright and Chromium, in the root of the repo):

```bash
node -e "
const { chromium } = require('playwright');
(async () => {
  const b = await chromium.launch();
  const p = await b.newPage();
  await p.goto('file://' + require('path').resolve('docs/slides/overview.html'));
  await p.pdf({ path: 'docs/slides/overview.pdf', printBackground: true, preferCSSPageSize: true });
  await b.close();
})();
"
```

You can also open `overview.html` in a browser and save it as a PDF through "Print" (turn background graphics on, no margins).

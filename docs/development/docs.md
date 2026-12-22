# This documentation

The pages are Markdown under `docs/`, and [Zensical](https://zensical.org) builds the website from them.
What applies to the texts and which folder a statement belongs in is described in [AGENTS.md](https://github.com/jupf/opencode-sandbox/blob/main/AGENTS.md#regeln-für-doku-und-texte) (in German).
Here is only what the website needs.

```bash
make docs          # build to site/, a warning aborts
make docs-serve    # preview on http://localhost:8000, rebuilds on changes
```

Both need Python ≥ 3.11 and put Zensical into `.venv-docs/`.
The versions are in `tools/docs/requirements.txt` with hashes, the lock file for `requirements.in` next to it.
`make docs-lock` renews it.

The workflow `.github/workflows/docs.yml` builds the pages in every pull request.
After a merge to `main`, it publishes them on GitHub Pages.
For that, "GitHub Actions" must be selected as the source under Pages in the settings of the repo.

## Writing pages

- **Navigation:** A new page belongs in `nav` in `zensical.toml`, otherwise only the search finds it.
- **Links** point to the Markdown file (`../security/proxy.md#name-in-the-tls-handshake`), then they also work on GitHub.
    A file outside `docs/` is not a page, the full address on GitHub leads there.
- **Nested lists** are indented with four spaces, and there is an empty line before every list.
    Otherwise the website shows them differently from GitHub.
- **Vertical bar in tables:** In the code of a table, GitHub needs `\|`, and the website also shows the backslash.
    Split such examples into two or rewrite them.
- **Nothing from other servers:** The pages load no fonts and scripts from the network.

## Diagrams

The diagrams are SVG files in `docs/images/`, readable by hand and with colors for light and dark display (`prefers-color-scheme`).
A color means the same everywhere: yellow is the sandbox, green what restricts it, purple what the user decides.

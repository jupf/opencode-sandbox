# Veröffentlichen per CI

Die Idee: Eine Person (oder die CI) baut Images und Binary mit den Team-Einstellungen (LLM-URL, Firmen-CA, Allowlist) und veröffentlicht sie. Alle anderen installieren mit einem Befehl, siehe [Installation](../einstieg/installation.md).

In `ci/` liegen drei Beispiele, die dasselbe tun: `ocbox` testen und bauen, die Images bauen und pushen, Binary und Installer veröffentlichen.

| Beispiel | Images | Binary + Installer | Adresse des Installers (Windows: `install.cmd` von derselben Stelle) |
|---|---|---|---|
| `ci/github-actions.example.yml` | ghcr.io | GitHub Release | `https://github.com/<owner>/<repo>/releases/latest/download/install.sh` |
| `ci/gitlab-ci.example.yml` | beliebige Registry (GitLab, Harbor, Nexus, Artifactory, …) | Datei-Ablage per HTTP PUT (z.B. Nexus Raw, Artifactory Generic) | `<FILES_URL>/opencode-sandbox/install.sh` |
| `ci/Jenkinsfile.example` | wie GitLab, mit Smoke-Test | wie GitLab | wie GitLab |

Dabei passiert:

- Die Binaries `ocbox-linux-amd64`, `ocbox-linux-arm64`, `ocbox-windows-amd64.exe` und `ocbox-windows-arm64.exe` plus `SHA256SUMS` werden veröffentlicht (`…/ocbox/<version>/` und `…/ocbox/latest/`).
- In `install.sh` und `install.cmd` wird die Download-URL eingesetzt (Platzhalter `__OCBOX_DOWNLOAD_URL__`, `make installers OCBOX_DOWNLOAD_URL=<url>`). Dieselbe URL kommt beim Bauen ins Binary (`make dist OCBOX_DOWNLOAD_URL=<url>`, Variable `DownloadURL`), damit `ocbox update` weiß, woher es das neueste Release holt. Sie muss `https://` sein und auf den Ordner des neuesten Releases zeigen (`…/latest/`).
- Die Registry-Adresse kommt als `OCBOX_DEFAULT_REGISTRY` ins Binary, `ocbox pull` braucht also keine Settings.
- Ein Release entsteht aus einem Git-Tag `vX.Y.Z`. Nur dann werden Binary und Installer veröffentlicht, und die Images bekommen zusätzlich die Version als Tag und als Label `ocbox-version`. Ganz am Ende bekommt das Proxy-Image des Releases den Tag `release`. Daran erkennt ein älteres `ocbox`, dass es ein neueres gibt. Ein Lauf ohne solchen Tag pusht nur die beweglichen Tags (`<variante>`, `latest`), siehe [Image-Tags und Registry](wrapper.md#image-tags-und-registry).
- LLM-API, LLM-URL und Standardmodell (`LLM_API`, `LLM_BASE_URL`, `LLM_DEFAULT_MODEL`, dieselben Namen wie in `build.conf`, optional `LLM_SERVER_TOOLS`, `LLM_STRICT` und `NETWORK_POOL`), die Modelle (`MODELS_JSONC`, Inhalt von `models.jsonc`), CA und Team-Hosts für die Allowlist kommen aus CI-Variablen bzw. Secrets in die Images.

Die Datei-Ablage sollte ohne Login lesbar sein, sonst funktioniert der `curl`-Befehl nicht. Die Registry darf einen Login verlangen, dann `docker login <registry>` vor `ocbox pull`.

Raw-URLs aus einem privaten Git-Repo (GitHub, GitLab) liefern ohne Token eine Login-Seite statt des Skripts. Deshalb veröffentlichen die Beispiele den Installer als Datei. Ohne CI geht es auch von Hand: `make dist`, `dist/*` irgendwo ablegen und den Installer mit `OCBOX_DOWNLOAD_URL=<url> bash install.sh` bzw. `set OCBOX_DOWNLOAD_URL=<url>` und `install.cmd` starten.

**Achtung bei öffentlichen Registries:** Die Images enthalten die LLM-URL (Gateway) und die Allowlist des Teams. Für interne Setups die Pakete privat halten oder eine eigene Registry nehmen.

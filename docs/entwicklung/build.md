# Build-Konfiguration

Was beim Bauen fest ins Image kommt, liegt im Repo, nicht in den User-Settings: Wer Images aus der Registry zieht, braucht davon nichts.

| Was | Wo |
|---|---|
| LLM-API, LLM-URL, Provider-Name, Standardmodell | `build.conf` (Vorlage `build.conf.example`, git-ignored) bzw. CI-Variablen gleichen Namens |
| Modelle (IDs, Limits, Capabilities, Varianten) | `image/opencode/models.jsonc` (Vorlage `models.example.jsonc`, git-ignored) bzw. CI-Variable/Secret |
| Firmen-CA | `image/certs/*.crt` bzw. CI-Secret |
| Allowlist des Teams | `proxy/allowlist.d/*.txt` |

`build.conf` (Format `KEY=value`, wird geparst, nicht ausgeführt):

```
LLM_API=openai
LLM_BASE_URL=https://llm.example.internal/v1
LLM_PROVIDER_NAME=Firma LLM
LLM_DEFAULT_MODEL=coder
```

- `LLM_API`: welche API der Server spricht, `openai` (Standard) oder `anthropic`.
    - `openai`: OpenAI Chat Completions (`<LLM_BASE_URL>/chat/completions`), z.B. vLLM, SGLang, Ollama, LiteLLM. OpenCode nutzt den Provider `openai-compatible`.
    - `anthropic`: Anthropic Messages API (`<LLM_BASE_URL>/messages`), OpenCode nutzt den Provider `anthropic-compatible`. Damit setzt OpenCode selbst `cache_control`-Breakpoints (letzte Tool-Definition, System-Prompt, Ende des Verlaufs), der lange gleiche Anfang jeder Anfrage kommt also aus dem Prompt-Cache. Für die Anthropic-API selbst `LLM_BASE_URL=https://api.anthropic.com/v1`, der Key in `OCBOX_LLM_API_KEY` geht als `x-api-key` mit. LiteLLM bietet dieselbe API unter `/v1/messages` an, also ebenfalls `LLM_BASE_URL=http://<host>:4000/v1`.
    - Die OpenAI-kompatible Schnittstelle von Anthropic (`api.anthropic.com/v1` mit `LLM_API=openai`) funktioniert auch, cacht aber nicht: Prompt-Caching gibt es dort laut Anthropic nicht.
    - Caching lässt sich nicht abschalten, es läuft mit `anthropic` immer. Wer es nicht will, nimmt `openai`. Die Lebensdauer der Cache-Einträge (Standard 5 Minuten) stellt `settings.cache.ttl` pro Modell in `models.jsonc` ein, z.B. `"settings": { "cache": { "ttl": "1h" } }`. Längere Einträge kosten beim Schreiben mehr.
    - `models.jsonc` bleibt bei beiden gleich, `modelID` ist der Name beim Anbieter (bei Anthropic z.B. `claude-sonnet-4-5`). Weil das Image keine Modelldaten von models.dev lädt, gehören Fähigkeiten wie `reasoning` und die Limits in `models.jsonc`.
- `LLM_BASE_URL`: Endpoint des Servers, `http://` oder `https://`, ohne Benutzer, Passwort und Query, ohne `" \ # &` und Leerzeichen (`ocbox build` und der Image-Build prüfen das). Der Host gehört nicht auf die Allowlist des Proxys, `ocbox allow` lehnt ihn ab. Die URL steht nur im Image des LLM-Gateways (`llm/`), die Sandbox-Images nennen das Gateway, siehe [LLM-Gateway](../sicherheit/llm-gateway.md). Ein Server auf dem eigenen Rechner (z.B. Ollama) ist für das Gateway `http://host.docker.internal:<port>/v1`, er muss dafür auf der Adresse der Docker-Bridge lauschen.
- `LLM_SERVER_TOOLS`: `0` (Standard) oder `1`. Mit `0` reicht das Gateway nur Anfragen weiter, deren Tools der Client selbst ausführt, und keine, die den Server etwas abrufen lassen, siehe [Keine Werkzeuge des Servers](../sicherheit/llm-gateway.md#server-tools). `1` schaltet diese Prüfung ab. Der Wert steht wie die URL nur im Image des Gateways.
- `LLM_STRICT`: `0` (Standard) oder `1`. Mit `1` reicht das Gateway nur Anfragen weiter, deren Schlüssel der obersten Ebene und deren Blocktypen auf seinen Listen stehen, siehe [Nur Bekanntes](../sicherheit/llm-gateway.md#llm-strict). Vorher mit den eigenen Modellen ausprobieren: Auch ein `body`-Eintrag aus `models.jsonc` muss auf der Liste stehen (`strictKeys` in `llm/body.go`). Zusammen mit `LLM_SERVER_TOOLS=1` lehnt `ocbox build` ab, denn dieser Schalter stellt die Prüfung ganz ab.
- <a id="network-pool"></a>`NETWORK_POOL`: Adressbereich der Docker-Netze, die `ocbox` anlegt, z.B. `10.213.0.0/16`. Leer (Standard): Docker wählt, oft `172.18.0.0/16` und folgende. Nötig, wenn diese Adressen im eigenen Netz vergeben sind, siehe [Adressbereich der Netze](../sicherheit/netzwerk.md#adressbereich). Erlaubt ist ein privater Bereich ab `/24`, den sonst niemand nutzt. Der Wert steht im Image des LLM-Gateways, `ocbox` liest ihn dort. Wer die Images bekommt, braucht also keine eigene Einstellung und kann ihn mit `OCBOX_NETWORK_POOL` in den Settings übersteuern.
- `LLM_PROVIDER_NAME`: Anzeigename des Providers in OpenCode (Modellauswahl, Statuszeile), Standard „Self-hosted LLM“. Ohne `" \ # &`. Die Provider-ID bleibt `selfhosted` (Modelle `selfhosted/<schlüssel>`, Policies).
- `LLM_DEFAULT_MODEL`: ein Schlüssel aus `models.jsonc`. Fehlt er, nimmt `ocbox build` den ersten.
- Ohne `build.conf` bleibt die Beispiel-URL, `ocbox build` warnt dann.

## Modelle

`image/opencode/models.example.jsonc` nach `image/opencode/models.jsonc` kopieren (git-ignored, wie die Certs) und anpassen. Der Inhalt ist 1:1 die `models`-Map des OpenCode-Providers `selfhosted` ([Schema](https://opencode.ai/config.json), `providers.*.models`). Damit geht alles, was OpenCode pro Modell kennt:

```jsonc
{
  "coder": {
    "modelID": "Qwen/Qwen3-Coder-30B-A3B-Instruct",   // wie unter /v1/models
    "name": "Qwen3 Coder (self-hosted)",
    "limit": { "context": 131072, "output": 16384 }  // passend zum Server
  },
  "thinker": {
    "modelID": "Qwen/Qwen3-32B",
    "capabilities": {
      "tools": true,
      "input": ["text", "image"],
      "output": ["text"],
      "reasoning": { "supported": true, "toggle": true }
    },
    "variants": [
      { "id": "fast", "body": { "chat_template_kwargs": { "enable_thinking": false } } }
    ]
  }
}
```

- Der Schlüssel ist der Name in OpenCode: `selfhosted/coder`, Varianten mit `#`, z.B. `selfhosted/thinker#fast`. Wechseln geht in der laufenden Session mit `/models`, für einen einzelnen Auftrag mit `ocbox -- run -m selfhosted/thinker "…"`.
- Kommentare sind erlaubt, Kommas nach dem letzten Eintrag nicht.
- `ocbox build` prüft die Datei vor dem Build (gültiges JSON, jeder Eintrag ein Objekt mit `modelID`, Standardmodell vorhanden) und meldet Fehler mit Zeilennummer. `image/opencode/set-models.sh` setzt sie im Image in die Managed Config ein. Ohne `models.jsonc` kommt das Beispiel ins Image.
- Nach einer Änderung `ocbox build`. Neue Sessions nutzen das neue Image.

<a id="grosser-kontext"></a>

### Mehr Kontext bei Bedarf

Dasselbe Modell darf mehrmals in `models.jsonc` stehen, mit gleicher `modelID` und verschiedenen Limits. So bleibt der Standard klein, und wer mehr braucht, wechselt mit `/models`:

```jsonc
{
  "coder": {
    "modelID": "Qwen/Qwen3-Coder-30B-A3B-Instruct",
    "name": "Qwen3 Coder",
    "limit": { "context": 131072, "output": 16384 }
  },
  "coder-lang": {
    "modelID": "Qwen/Qwen3-Coder-30B-A3B-Instruct",
    "name": "Qwen3 Coder (großer Kontext)",
    "limit": { "context": 262144, "output": 16384 }
  }
}
```

- `limit.context` geht nicht an den Server. OpenCode bestimmt damit nur, ab wann es den Verlauf zusammenfasst. Der Server muss den größten eingetragenen Kontext also annehmen (z.B. vLLM `--max-model-len`).
- Der Wechsel geht mitten in der Session, der Verlauf bleibt. Ist er beim Zurückwechseln zu lang für das kleinere Limit, fasst OpenCode ihn zuerst zusammen. Nach einem Neustart beginnt eine neue Session wieder mit `LLM_DEFAULT_MODEL`.
- Lange Anfragen brauchen auf dem Server mehr Speicher und Zeit, der kleine Eintrag ist deshalb der bessere Standard.
- Ohne neues Image geht es auch pro Benutzer: Ein zusätzlicher Eintrag unter `providers.selfhosted.models` in der eigenen `opencode.jsonc` ([Konfiguration](../referenz/konfiguration.md)) erscheint ebenfalls in `/models`. Das Limit eines Modells aus dem Image und das Standardmodell lassen sich dort nicht ändern, die Managed Config gewinnt.

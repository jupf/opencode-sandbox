# LLM-Gateway

OpenCode muss den LLM-Server nutzen können, der Agent soll dessen API-Key aber nicht in die Hand bekommen: Einen Key, den er lesen kann, kann er über eine freigegebene URL oder einen Allowlist-Host mitgeben, und der Key gilt dann überall. Deshalb spricht die Sandbox nicht mit dem LLM-Server, sondern mit dem Container `ocbox-llm`:

![Weg einer LLM-Anfrage: Das Gateway prüft Pfad, Token, Limits und Inhalt, dann ersetzt es das Token durch den Key.](../bilder/llm-anfrage.svg)

Zusätzlich gelten [Grenzen für Größe und Menge](#llm-bounds). Mit `LLM_SERVER_TOOLS=1` entfällt die Prüfung des Inhalts, siehe [Keine Werkzeuge des Servers](#server-tools).

## Weg einer Anfrage

Die Managed Config nennt als `baseURL` fest `http://ocbox-llm:8080/v1`. Das Gateway reicht die Anfrage an den LLM-Server weiter und setzt dabei den Key ein. Die URL des Servers steht nur im Gateway-Image (`LLM_BASE_URL` aus `build.conf` bzw. der CI), der Key nur in dessen Umgebung (`ocbox` teilt die `env`-Datei auf: LLM-Key ans Gateway, Such-Key an den Fetcher, der Rest an die Sandbox).

## Token statt Key

In der Sandbox steht unter `OCBOX_LLM_API_KEY` ein Token. Jede Session bekommt ein eigenes: `ocbox` würfelt es beim Start, gibt es dem Container mit und schreibt es zusammen mit dem Netz der Session in eine Datei, die nur das Gateway liest (`~/.local/share/opencode-sandbox/run/llm-sessions/`, nur für den eigenen Benutzer lesbar, das Gateway läuft deshalb unter dessen Kennung). Das Gateway nimmt ein Token nur aus dem Netz seiner Session an und ersetzt es durch den Key, als `Authorization: Bearer` oder `x-api-key`, je nachdem, wie der Client es schickt. Am Ende der Session löscht `ocbox` die Datei, das Token gilt dann nicht mehr. Ein Token, das der Agent in eine Datei des Projekts schreibt, einer Webseite mitgibt oder einer anderen Session zuspielt, ist dort wertlos, ebenso auf dem Host und in den anderen Containern. Die Dateien liegen auf dem Host, ein neu gestartetes Gateway kennt die laufenden Sessions also weiter.

## Nur LLM-Endpunkte

Durchgereicht werden `POST` auf `chat/completions`, `completions`, `responses`, `embeddings`, `messages` und `messages/count_tokens` sowie `GET` auf `models` und `models/<id>` (eine ID darf Schrägstriche enthalten, `org/name`). Alles andere beantwortet das Gateway selbst mit 403, auch jede Anfrage, die das Protokoll wechseln will (`Upgrade`, also WebSocket oder h2c): Nach einem solchen Wechsel wäre die Verbindung ein Tunnel zum Server, an der Pfadliste vorbei. Schlüsselverwaltung, Dateien oder Admin-Seiten desselben Servers (z.B. bei LiteLLM) erreicht der Agent mit dem Key des Nutzers also nicht. Der Pfad muss wörtlich passen, `..` oder kodierte Schrägstriche kommen nicht durch.

<a id="llm-bounds"></a>

## Grenzen für Größe und Menge

Alle Sessions teilen sich ein Gateway mit 512 MB Speicher. Damit eine Sandbox es nicht für die anderen blockiert oder beendet, gilt:

- Eine Anfrage hat höchstens 32 MB (sonst 413) und höchstens 500.000 JSON-Werte (sonst 403). Ihr Body muss nach zwei Minuten vollständig da sein, sonst endet sie mit 408 und die Verbindung wird geschlossen.
- Gleichzeitig offen sind höchstens 32 Anfragen je Adresse und 256 insgesamt, jede weitere bekommt sofort 429.
- Die Bodys, die das Gateway gerade prüft oder an den Server schickt, belegen zusammen höchstens 96 MB, die einer Session höchstens 48 MB. Was nicht mehr hineinpasst, bekommt 429, und OpenCode versucht es von sich aus erneut. Was der Server hat, zählt nicht mehr mit, eine lange Antwort belegt also nichts.
- Eine Adresse hält höchstens 64 Verbindungen, alle zusammen 512. Jede weitere schließt das Gateway sofort.

## Nur was ein LLM-Client braucht

Von den Headern einer Anfrage gehen nur die weiter, die Inhalt und API-Version beschreiben (`Content-Type`, `Accept`, `Accept-Encoding`, `User-Agent`, `anthropic-version`, `anthropic-beta`, `OpenAI-Beta`, `Idempotency-Key`), dazu der Key. Alle anderen bleiben im Gateway, auch solche, mit denen ein Server vor dem Modell (z.B. LiteLLM) Ziel oder Konto einer Anfrage wählt. Die Query wird nicht weitergereicht.

<a id="server-tools"></a>

## Keine Werkzeuge des Servers

Manche LLM-Server tun auf Wunsch der Anfrage selbst etwas: Sie suchen im Web, rufen eine URL ab, sprechen einen MCP-Server an oder laden ein Bild von einer Adresse. Jeder Prozess in der Sandbox kann eine solche Anfrage bauen, und die Antwort käme ohne Freigabe auf dem Host zurück. Das Gateway liest deshalb den Body jeder Anfrage und reicht sie nur weiter, wenn

- sie genau ein JSON-Objekt ist, in dem kein Schlüssel doppelt vorkommt (ein Server könnte den anderen lesen),
- ihre Tools solche sind, die der Client selbst ausführt: Funktions-Tools der OpenAI-API (`"type": "function"`) und Tools der Anthropic-API mit `input_schema`. Alles andere unter `tools` (`web_search`, `web_fetch`, `code_execution`, `mcp` und so weiter) führt der Server aus,
- sie keine MCP-Server nennt (`mcp_servers`) und keine Einstellung setzt, die den Server suchen lässt oder woandershin schickt: `web_search_options`, `api_base`, `base_url`, `api_key`, `user_config` und `extra_body` (LiteLLM nimmt darüber Ziel und Zugangsdaten vom Client an), `plugins` (OpenRouter), `search_parameters` (xAI), `data_sources` (Azure) und `enable_search` (Alibaba). Diese Schlüssel lehnt das Gateway schon ab, wenn sie nur dastehen, auch leer oder mit `false`: Ein Server kann auf den Schlüssel allein reagieren (`"web_search_options": {}` heißt bei OpenAI „suche mit den Standardwerten“). Groß- und Kleinschreibung ist dabei egal,
- auch weiter innen nichts den Server woandershin schickt, z.B. in `metadata`: `user_config`, `extra_body`, `model_list`, `litellm_params` und `litellm_embedding_config` lehnt das Gateway an jeder Stelle ab. Unter einem Schlüssel, der auf `api_base`, `host`, `endpoint`, `api_key`, `secret`, `secret_key`, `public_key`, `credentials`, `ad_token` oder `identity_token` endet (`aws_bedrock_runtime_endpoint`, `langfuse_host`), darf kein Text stehen. `metadata` ist ein Objekt, kein Text, den der Server als JSON lesen würde. `fallbacks` ist eine Liste von Modellnamen: LiteLLM nimmt dort auch ganze Anfragen mit eigenem Ziel und eigenen Tools,
- sie kein Modell nennt, das von sich aus im Web sucht, auch nicht unter `models` oder `fallbacks`. Erkannt werden bekannte Namen: die Endungen `:online`, `-online` und `-search`, dazu `search-preview`, `search-api`, `deep-research`, `sonar` und `compound` als Teil des Namens. Eine Adresse als Modellname lehnt das Gateway auch ab,
- Bilder, Audio, Video und Dateien als Daten in der Anfrage stehen (`data:`-URL, Base64), nicht als Adresse, die der Server abrufen würde. Das Gateway sucht dafür die ganze Anfrage ab, nicht nur die Stellen, an denen die OpenAI- und die Anthropic-API einen Block erwarten: Ein Server vor dem Modell liest womöglich mehr als sie. An jeder Stelle gilt: Unter einem Schlüssel, der auf `url`, `urls`, `uri` oder `uris` endet (`image_url`, `fileUri`, `baseURL`), steht nur eine `data:`-URL. Unter `file_id`, `file_ids` und `file_data` steht eine Kennung oder Daten, nichts mit einem Schema wie `https:` oder `gs:`. `image`, `audio`, `video`, `document` und `file` sind als Text keine Adresse. Ausgenommen ist, womit das Modell ein Tool aufgerufen hat (`input` eines `tool_use`-Blocks, `arguments` eines Funktionsaufrufs): `research_fetch` wird mit einer URL aufgerufen, und kein Server liest dort einen Block. Für die Beschreibungen der Tools (`tools`) gilt die Regel darüber.

Alles andere beantwortet es mit 403 und nennt die Stelle. Was OpenCode schickt, erfüllt das: Seine Tools sind Funktions-Tools, und ein angehängtes Bild schickt es als Daten. Wer die Werkzeuge des Servers nutzen will, setzt beim Build `LLM_SERVER_TOOLS=1` (`build.conf` bzw. CI). Der Schalter steht im Image des Gateways, aus der Sandbox lässt er sich nicht ändern. Dann ist der LLM-Server ein Weg ins Web ohne Freigabe.

<a id="llm-strict"></a>

### Nur Bekanntes (`LLM_STRICT=1`)

Die Listen oben nennen, was bekannt ist. Ein Server kann mehr, und jede neue Funktion wäre eine neue Lücke. `LLM_STRICT=1` beim Build dreht die Prüfung deshalb um: Das Gateway reicht dann nur Anfragen weiter, deren Schlüssel der obersten Ebene auf der Liste für den Endpunkt stehen und deren Blöcke einen Typ von der Liste haben (`strictKeys` und `strictTypes` in `llm/body.go`). Auf den Listen steht, was die OpenAI- und die Anthropic-API für einen Prompt dokumentieren, dazu übliche Einstellungen für Sampling und Reasoning. Nicht darauf stehen unter anderem gespeicherte Prompts und Konversationen des Servers, Anfragen im Hintergrund und Blöcke von Server-Werkzeugen. Der Preis: Eine Option, die eine neue Version von OpenCode oder ein `body`-Eintrag in `models.jsonc` schickt, wird abgelehnt, bis sie auf der Liste steht. Die Antwort nennt den Schlüssel bzw. den Typ. Der Modus ist deshalb nicht der Standard. Gedacht ist er für einen Server vor dem Modell, der selbst viel kann (LiteLLM, OpenRouter). OpenCode 2.6.6 kommt mit beiden APIs hindurch, siehe [Was getestet ist](../entwicklung/getestet.md).

<a id="llm-limits"></a>

## Limits einer Session

Die Datei einer Session kann hinter Token und Netz Limits nennen: `requests=<n>` (höchstens n Anfragen an das Modell, also `POST`), `until=<Zeitpunkt>` (RFC 3339, danach reicht das Gateway gar nichts mehr durch, auch keine Modell-Liste) und `server-tools=0` (Werkzeuge des Servers sind für diese Session aus, auch in einem Image mit `LLM_SERVER_TOOLS=1`). Interaktive Sessions haben keine Limits, ihre Datei nennt nur Token und Netz. Ist ein Limit erreicht, antwortet das Gateway mit 402 und nennt die Grenze. OpenCode hält eine 402 für ein verbrauchtes Kontingent und beendet den Lauf sofort, ohne es erneut zu versuchen (bei 429 und 5xx wiederholt es minutenlang, eine 403 meldet es als Problem mit dem Key). Gezählt wird nur, was an den Server geht, eine abgelehnte Anfrage kostet nichts. In einer Session mit `requests` steht jede Anfrage für eine Antwort: Mehr als 1 unter `n`, `best_of`, `num_generations`, `num_return_sequences` oder `candidate_count`, eine Liste mehrerer Prompts (`completions`) und mehrere Modelle mit Komma (LiteLLM) lehnt das Gateway mit 403 ab. Eine Antwort, die zur Frist noch läuft, bricht es dort ab.

Den Zähler jeder Session schreibt das Gateway vor jeder Anfrage in eine Datei (`~/.local/share/opencode-sandbox/run/llm-counts/`, mit einem Hash des Tokens, nicht dem Token selbst). Nach einem Neustart zählt es dort weiter. Lässt sich der Zähler nicht schreiben, reicht es für eine Session mit `requests` nichts mehr durch. Ein Feld, das das Gateway nicht kennt, ignoriert es nicht, es lehnt dann jede Anfrage der Session ab (ein Gateway-Image, das älter ist als `ocbox`, verliert so kein Limit). Wie viele Anfragen jede laufende Session an das Modell geschickt hat, zeigt `ocbox status`, bei Limits mit Obergrenze und Frist. Das Gateway sagt es nur auf seinem eigenen Loopback (`docker exec ocbox-llm /ocbox-llm usage`), die Sessions erreichen das nicht.

## Kein Weg am Gateway vorbei

Der LLM-Server gehört nicht auf die Proxy-Allowlist, weder global noch für ein Projekt. Dann erreicht ihn die Sandbox per `curl` nicht. Stünde er dort, erreichte sie über den Proxy jeden Pfad des Servers, ohne Key. Deshalb nimmt `ocbox allow` den Host des LLM-Servers nicht an, auch nicht als Domain oder Netz, in dem er liegt, und ein Projekt kann ihn in `.sandbox/allowlist.txt` nicht anfragen. Einen Eintrag, der schon in der eigenen Allowlist steht, nennt `ocbox` vor jeder Session als Warnung und `ocbox doctor` mit `(!)`, jeweils mit dem Befehl, der ihn entfernt. `ocbox build` warnt, wenn die Allowlist des Teams (`proxy/allowlist.d/`) ihn enthält. Den Host kennt `ocbox` aus dem Image des Gateways. Eine Allowlist in einem fertig gezogenen Proxy-Image prüft es nicht.

Auch `research_fetch` liest nicht vom LLM-Server: `ocbox` gibt dem Fetcher den Host beim Start mit (`OCBOX_LLM_HOST`, ohne Port), und der Fetcher lehnt ihn ohne Dialog mit `BLOCKED` ab, auf jedem Port und auch als Ziel einer Weiterleitung. Ohne Key und nur mit GET käme der Agent dort zwar höchstens an Seiten, die der Server ohne Key ausliefert, aber er bräuchte den Weg nicht, und der Dialog fragte nach etwas, das man nie freigeben will. Erkannt wird nur der Name (oder die Adresse) aus der URL des Gateways, kein anderer Name desselben Servers. Ein LLM-Server im lokalen Netz ist für den Fetcher ohnehin gesperrt, weil er keine privaten Adressen abruft.

## Netz des Gateways

Es hängt wie der Proxy an `ocbox-egress` und geht direkt zum Server, ohne den Proxy. Es verbindet sich nur mit dem einen Server aus seinem Image und folgt keinen Weiterleitungen. Der Name `host.docker.internal` zeigt im Gateway auf den Rechner selbst, für einen LLM-Server, der dort läuft. Eigene Root-Zertifikate bekommt es wie der Fetcher beim Build (`llm/certs/`, `ocbox build` kopiert sie aus `image/certs/`).

## Härtung

Ein statisches Go-Programm in einem leeren Image (`scratch`), ohne Capabilities, mit `no-new-privileges` und Read-only-Root. Es läuft unter der Kennung des Benutzers, der `ocbox` aufruft (wie die Sandbox), weil es dessen Token-Dateien liest. Gemountet sind nur zwei Ordner: der mit den Token-Dateien read-only und der mit den Zählern zum Schreiben. Antworten werden gestreamt durchgereicht. Das Log (`docker logs ocbox-llm`) nennt pro Anfrage Absender, Methode, Pfad, Status und Dauer, nie Header oder Inhalte. Methode und Pfad stehen dort in Anführungszeichen, Steuerzeichen sind kodiert.

## Was bleibt

Der Agent kann das Modell über das Gateway so viel nutzen, wie der Key erlaubt, und er kann über Prompts Daten an den LLM-Server schicken. Jeder Prozess in der Sandbox kann eine Anfrage an das Gateway selbst bauen. Die Prüfung des Bodys kennt die Werkzeuge und Adressfelder der OpenAI- und der Anthropic-API und die Einstellungen einiger Anbieter. Ein Server, der auf anderem Weg etwas abruft (ein Feld, das auf keiner Liste steht, ein Modell mit eingebauter Suche, dessen Name es nicht verrät, eine Regel in einem Server vor dem Modell), ist weiter ein Weg ins Web ohne Freigabe. `LLM_STRICT=1` schließt davon unbekannte Schlüssel der obersten Ebene und unbekannte Blocktypen aus, nicht aber ein solches Modell: Welche Modelle der Key nutzen darf, legt der Server fest. Mit `LLM_SERVER_TOOLS=1` gilt das für jeden Server mit eigenen Werkzeugen. Eine interaktive Session begrenzt das Gateway nicht, und Tokens oder Kosten zählt es bei keiner Session. Ein Budget kann nur der LLM-Server setzen (am Key). Wer auf dem Host die Dateien unter `run/` lesen kann (der eigene Benutzer und root), kennt den Key ohnehin, er steht in der `env`-Datei.

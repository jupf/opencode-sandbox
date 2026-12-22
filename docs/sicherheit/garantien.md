# Garantien und Nicht-Garantien

Was die Sandbox zusagt und was ausdrücklich nicht, auf einer Seite. Begründung und Einzelheiten stehen jeweils im verlinkten Abschnitt. Wie die Teile zusammenhängen, zeigt die [Architektur im Überblick](index.md).

Alle Zusagen gelten unter den Annahmen des [Bedrohungsmodells](bedrohungsmodell.md): Docker-Daemon und Kernel halten als Grenze des Containers, die Images kommen aus einer vertrauenswürdigen Registry, und `OCBOX_DOCKER_ARGS` nimmt der Sandbox nichts weg (der Start warnt sonst, siehe [Was für eine Session gilt](session.md#was-für-eine-session-gilt)). Ob die Isolation auf dem eigenen Rechner hält, prüft `ocbox doctor`.

## Garantien

| Zusage | Einschränkung | Details |
|---|---|---|
| Programme in der Sandbox kommen nur über den Proxy ins Netz, und nur zu Hosts der Allowlist (global oder für das Projekt). Das Netz der Session hat keine Route nach außen und kein externes DNS. | Ein Eintrag ohne Port gilt für 80 und 443, jeder andere Port muss ausdrücklich eingetragen sein. | [Netzwerk-Konzept](netzwerk.md) |
| Ein abgewiesener Name wird nicht aufgelöst, eine DNS-Abfrage verrät also nichts. | | [Netzwerk-Konzept](netzwerk.md) |
| Über `CONNECT` läuft nur TLS, und der Name im TLS-Handshake muss ebenfalls freigegeben sein. | Was danach verschlüsselt im Tunnel steht, sieht der Proxy nicht. | [Name im TLS-Handshake](proxy.md#tls-name) |
| Der Proxy verbindet sich nie mit Loopback, Link-Local, den Netzen der Sessions oder dem Rechner unter seinen Container-Namen (`host.docker.internal` usw.), auch wenn so ein Ziel auf der Liste steht. | Andere private Adressen (LAN, Repository-Manager) erreicht ein freigegebener Name weiter. | [Wohin der Proxy nie verbindet](proxy.md#ziele-des-proxys) |
| `localhost` des Rechners ist nur über `ocbox forward` erreichbar, pro Projekt und pro Port, und nur vom Host aus einzurichten. | | [Ports des Rechners](ports.md) |
| Sessions sehen sich nicht gegenseitig, und die Bridge des Session-Netzes hat keine Adresse auf dem Host. | | [Netz pro Session](netzwerk.md#netz-pro-session) |
| Der Agent kann die Allowlist nicht ändern. Hosts aus `.sandbox/allowlist.txt` gelten erst nach einem „y“ im Terminal. | Eine Freigabe läuft nicht ab. | [Allowlist pro Projekt](proxy.md#allowlist-pro-projekt) |
| Ins Web kommt der Agent nur über den Fetcher, und jeder Abruf und jede Suche wird auf dem Host freigegeben, noch vor der DNS-Auflösung. Die eingebauten Web-Tools von OpenCode sind aus. | Treffer einer freigegebenen Suche liest dieselbe Session 5 Minuten ohne neue Frage (`OCBOX_FETCH_SEARCH_RESULTS=0` schaltet das ab). | [Freigabe auf dem Host](web-freigabe.md), [Weniger Fragen](web-freigabe.md#weniger-fragen) |
| Der Fetcher ruft keine privaten Adressen ab. Er hat selbst keinen Weg ins Netz, sein einziger Weg nach außen lässt nur öffentliche Adressen zu. | | [Weg des Fetchers nach außen](fetcher.md#weg-des-fetchers-nach-aussen) |
| Der Key des LLM-Servers liegt nicht in der Sandbox. Dort steht nur ein Token, das nur für diese Session und nur aus ihrem Netz gilt. | | [LLM-Gateway](llm-gateway.md) |
| Das Gateway reicht nur die LLM-Endpunkte durch, keine Admin- oder Schlüsselverwaltung des Servers. Anfragen, die den Server selbst etwas abrufen lassen (Server-Tools, URLs statt Daten, Modelle mit eingebauter Suche), lehnt es ab. | Gilt nicht mit `LLM_SERVER_TOOLS=1`. Die Prüfung kennt die Felder der OpenAI- und Anthropic-API und einiger Anbieter, nicht jede Funktion jedes Servers. Ein Modell mit eingebauter Suche erkennt sie nur an bekannten Namen. | [LLM-Gateway](llm-gateway.md), [Keine Werkzeuge des Servers](llm-gateway.md#server-tools) |
| Nennt die Datei einer Session Limits, reicht das Gateway nach der Frist nichts mehr und nach der Zahl der Anfragen keine Anfrage an das Modell mehr durch. Werkzeuge des Servers sind mit `server-tools=0` aus, auch bei `LLM_SERVER_TOOLS=1`. | Gezählt werden Anfragen, keine Tokens. Die Zahl übersteht einen Neustart des Gateways. | [Limits einer Session](llm-gateway.md#llm-limits) |
| Eine Session kann das Gateway nicht mit großen oder vielen Anfragen für die anderen beenden: Größe, gleichzeitige Anfragen, Speicher und Verbindungen sind je Session bzw. Adresse und insgesamt begrenzt. | Mehrere Sessions zusammen können die Grenzen für alle ausschöpfen, dann bekommen auch andere 429. | [Grenzen für Größe und Menge](llm-gateway.md#llm-bounds) |
| Am Gateway vorbei erreicht die Sandbox den LLM-Server nicht: `ocbox allow` und `.sandbox/allowlist.txt` nehmen seinen Host nicht an, `research_fetch` lehnt ihn ohne Dialog ab, auf jedem Port. | Erkannt wird der Name (oder die Adresse) aus der URL des Gateways, kein anderer Name desselben Servers. Eine Allowlist in einem fertig gezogenen Proxy-Image prüft `ocbox` nicht. | [LLM-Gateway](llm-gateway.md) |
| Der Key des Suchanbieters liegt nur im Fetcher, die API-Hosts stehen nicht auf der Allowlist. | | [Netzwerk-Konzept](netzwerk.md) |
| Gemountet wird nur der aktuelle Ordner. Ordner wie `/`, das eigene Home, `.ssh` oder der Docker-Socket werden abgelehnt, ebenso Config- und Datenordner von `ocbox` und in der WSL das Windows-Profil. | Erkannt wird eine feste Liste von Ordnern, in der WSL nur auf Laufwerken unter `/mnt/<buchstabe>`. | [Gesperrte Arbeitsordner](session.md#gesperrte-arbeitsordner) |
| Die Sandbox läuft mit eigener UID, ohne Capabilities, mit `no-new-privileges` und read-only Root-Dateisystem. | Mit `sudo ocbox` oder als root in der WSL ist die UID 0, der Start warnt. | [Was für eine Session gilt](session.md#was-für-eine-session-gilt) |
| Die Dateien, die Git auf dem Host als Config liest oder als Hook ausführt, sind in der Sandbox read-only: `config`, `hooks`, `commondir`, `config.worktree`, der Ordner aus `core.hooksPath`, wenn er im Projekt liegt, eingebundene Config-Dateien und `.git`-Dateien von Submodulen und Worktrees. `.git` lässt sich nicht beiseiteschieben und ersetzen. | Gilt für Repos, die beim Start unter dem Ordner liegen. Auf Laufwerken ohne Groß-/Kleinschreibung nur in einem `ocbox casedir`-Ordner. | [Was der Host später ausführt](git-und-editor.md) |
| `.sandbox/` ist in der Session read-only, nur `.sandbox/draft/` ist schreibbar. Ein Projekt-Image wird nur nach Freigabe seines Inhalts gebaut, und zwar genau aus den gezeigten Bytes. | | [Projekt-Images](projekt-images.md) |
| Jedes Projekt hat sein eigenes Home. Verläufe, OpenCode-Config und Caches eines Projekts sind aus einem anderen nicht erreichbar. | | [Home pro Projekt](home-und-daten.md#home-pro-projekt) |
| Aus der Git-Konfiguration des Hosts bekommt die Sandbox nur eine feste Liste harmloser Einstellungen, keine Tokens, Credential-Helper oder Aliase. | Nicht mit `OCBOX_GITCONFIG=full`. | [Geheimnisse in der Sandbox](grenzen.md#geheimnisse-in-der-sandbox) |
| LLM-Provider und URL stehen fest in der Managed Config, keine User- oder Projekt-Config kann sie ändern. | Bindet nur den OpenCode-Prozess, den `ocbox` startet, siehe unten. | [Managed Config und Policies](managed-config.md) |

## Nicht verhindert, aber gemeldet

| Was | Wann `ocbox` es meldet | Details |
|---|---|---|
| Zusätzliche Docker-Argumente, schützende Einstellungen aus der Umgebung, Start als root | bei jedem Start | [Was für eine Session gilt](session.md#was-für-eine-session-gilt) |
| Neue Git-Repos, die der Agent in der Session angelegt hat | am Ende der Session und beim nächsten Start | [Was der Host später ausführt](git-und-editor.md#neue-repos-während-der-session) |
| Ein liegengelassener Rebase, Cherry-Pick oder Revert (samt `exec`-Zeilen) | am Ende der Session | [Was der Host später ausführt](git-und-editor.md#liegengelassener-rebase) |
| Neue oder geänderte Dateien in `~/.config/opencode` des Projekt-Homes | am Ende der Session und beim nächsten Start | [Home pro Projekt](home-und-daten.md#home-pro-projekt) |
| Ein in der Session angelegtes `.vscode/` oder `.idea/` (mit `OCBOX_EDITOR_READONLY=1`) | am Ende der Session | [Einstellungen des Editors](git-und-editor.md#einstellungen-des-editors) |
| Ein geschützter Git-Name, der auf dem Laufwerk auch in anderer Schreibweise erreichbar ist | bei jedem Start | [Was der Host später ausführt](git-und-editor.md#groß-kleinschreibung-und-kurznamen) |

## Nicht-Garantien

| Was nicht abgedeckt ist | Warum bzw. was hilft | Details |
|---|---|---|
| Abfluss über erlaubte Kanäle: Pfad und Query einer freigegebenen URL, Hosts der Allowlist, Prompts an den LLM-Server. | Der Inhalt einer erlaubten Verbindung wird nicht geprüft. URLs im Dialog lesen, nur bekannte Hosts freigeben. | [Bedrohungsmodell](bedrohungsmodell.md), [Fetcher](grenzen.md#urls-im-fetcher) |
| Paket-Registries sind, einmal freigegeben, ein Weg in beide Richtungen: beliebige Pakete laden, mit fremdem Token veröffentlichen (`npm publish`). | Der Proxy sieht bei HTTPS nur Host und Port. Besser ein Repository-Manager, der nur Lesen anbietet. | [Paket-Registries](grenzen.md#paket-registries) |
| Andere Dienste beim selben CDN unter derselben Adresse (Zustellung nach `Host`-Header, verschlüsselter Name per ECH). | Ließe sich nur mit Aufbrechen von TLS prüfen. | [Paket-Registries](grenzen.md#paket-registries) |
| Dateien im Projekt, die der Host später ausführt: `Makefile`, `package.json`-Scripts, `.envrc`, `.husky/`, `.devcontainer/`, `opencode.json` und `.opencode/`, Programme, die eine Git-Config beim Namen nennt (Filter, `textconv`, Merge-Treiber, `!`-Aliase). | Nur Review hilft, bevor man sie auf dem Host ausführt. | [Was der Host später ausführt](git-und-editor.md) |
| Einstellungen des Editors in `.vscode/` und `.idea/` (Tasks, Launch-Konfigurationen, Programmpfade). | Ab Werk schreibbar. `OCBOX_EDITOR_READONLY=1` mountet sie read-only, nur im gestarteten Ordner. | [Einstellungen des Editors](git-und-editor.md#einstellungen-des-editors) |
| Der Inhalt des Projektordners, auch `.env`-Dateien darin: Der Agent liest und ändert alles. | So gewollt, er soll am Projekt arbeiten. | [Bedrohungsmodell](bedrohungsmodell.md) |
| Der Git-Verlauf: Objekte, Refs, `HEAD` und Index sind schreibbar, lokale Commits können verloren gehen. | Git muss in der Sandbox arbeiten. Pushen oder `.git` außerhalb sichern. | [Was der Host später ausführt](git-und-editor.md) |
| Repos, die der Agent während der Session neu anlegt, und ein Rebase mit `exec`-Zeile, den er stehen lässt. | Wird gemeldet (siehe oben), nicht verhindert. Vor Git auf dem Host `config` und `hooks` ansehen bzw. `git rebase --abort`. | [Was der Host später ausführt](git-und-editor.md) |
| Was im Home eines Projekts liegen bleibt (Shell-rc, Plugins, Skills, `AGENTS.md`), wirkt in späteren Sessions desselben Projekts weiter. | Wird für `~/.config/opencode` gemeldet. `ocbox homes rm` setzt das Home zurück. | [Home pro Projekt](home-und-daten.md#home-pro-projekt), [Dauerhaftes Home](grenzen.md#dauerhaftes-home) |
| Policies in OpenCode sind keine Grenze gegen die Shell. Der Agent kann einen eigenen Client starten. Modelle lassen sich per Policy nicht begrenzen. | Die Grenze sind Netz, Mounts und Gateway. Modelle begrenzt der LLM-Server bzw. ein Key nur für die nötigen Modelle. | [Managed Config und Policies](managed-config.md) |
| Menge und Kosten der LLM-Nutzung: Interaktive Sessions haben kein Limit, Tokens und Kosten zählt das Gateway bei keiner Session. | Ein Budget am Key des LLM-Servers. | [LLM-Gateway](llm-gateway.md), [Limits einer Session](llm-gateway.md#llm-limits) |
| Ein LLM-Server, der auf anderem Weg etwas abruft (ein unbekanntes Feld, ein Modell mit eingebauter Suche, dessen Name es nicht verrät), ist ein Weg ins Web ohne Freigabe. | `LLM_STRICT=1` schließt unbekannte Schlüssel und Blocktypen aus, nicht ein Modell, das von sich aus sucht. | [LLM-Gateway](llm-gateway.md), [Nur Bekanntes](llm-gateway.md#llm-strict) |
| Der Inhalt abgerufener Seiten: Text kann Anweisungen an den Agenten enthalten (Prompt-Injection). | Die Grenze dafür ist die Sandbox um den Agenten. | [Bedrohungsmodell des Fetchers](fetcher.md#bedrohungsmodell-des-fetchers) |
| Ein übernommener Fetcher erreicht das öffentliche Netz ohne Freigabe, liest die Anfragen aller Projekte mit und erreicht die Ports der Sandboxen. | Er ist der einzige Container mit Eingaben aus der Sandbox und Inhalten aus dem Web. Parser und Egress sind deshalb getrennt. | [Bedrohungsmodell des Fetchers](fetcher.md#bedrohungsmodell-des-fetchers) |
| Ein Port über `ocbox forward` ist so mächtig wie der Dienst dahinter, auch an Allowlist und Freigabe vorbei. | Den Dienst selbst einschränken, etwa mit einem internen Docker-Netz für den Dev-Stack. | [Ports des Rechners](ports.md) |
| Der Build eines Projekt-Images läuft mit vollem Netz auf dem Host, und ein Dockerfile kann die Policies des Basis-Images umgehen. | Jedes Dockerfile vor der Freigabe lesen. | [Projekt-Images](projekt-images.md) |
| Ein Ausbruch über eine Lücke in Docker oder im Kernel. | Docker und Kernel sind die vertraute Grenze. | [Bedrohungsmodell](bedrohungsmodell.md) |
| Wer in die Registry oder die Ablage des Installers schreiben kann, bestimmt Sandbox, Proxy, Fetcher und Gateway. Die Checksumme erkennt einen kaputten Download, keinen ausgetauschten. | Registry und Ablage sind vertraut. | [Bedrohungsmodell](bedrohungsmodell.md) |
| Symlinks im Projekt, die nach außen zeigen: Ein Programm auf dem Host, das ihnen folgt (Editor, `cp -L`, ein Build, ein KI-Werkzeug), liest oder schreibt die echte Datei. | Die Sandbox selbst kommt darüber nicht hinaus. Neue Links vor solchen Schritten ansehen (`find . -type l`). | [Bekannte Grenzen: Symlinks](git-und-editor.md#symlinks-im-projekt) |
| Platz auf der Platte: Projektordner und Home haben kein Limit, der Agent kann die Platte des Hosts vollschreiben. Den gemeinsamen Proxy kann eine Session bis an ihr Limit von 256 Verbindungen auslasten. | Nur die Verfügbarkeit ist betroffen, keine Daten. Eigenes Dateisystem oder Quota für das Projekt. | [Platz auf der Platte](grenzen.md#platz-auf-der-platte) |
| Was während der Session im Terminal geschieht, etwa die Zwischenablage per OSC 52. | OSC 52 im Terminal abschalten. | [Terminal](grenzen.md#terminal) |
| Alles, was der Nutzer auf dem Host aus dem Projekt startet. | Außerhalb der Sandbox. | [Bedrohungsmodell](bedrohungsmodell.md) |

Welche Daten nach einer Session wo und wie lange liegen, steht unter [Was liegen bleibt](home-und-daten.md#was-liegen-bleibt).

# Sicherheitslücken melden

Bitte nicht als öffentliches Issue oder Pull Request, sondern privat über GitHub: [Lücke melden](https://github.com/jupf/opencode-sandbox/security/advisories/new) (Reiter „Security“ → „Report a vulnerability“).

## Was eine Lücke ist

- Ein Weg an einer Zusage aus [Garantien](docs/sicherheit/garantien.md#garantien) vorbei, zum Beispiel: Zugriff auf Dateien außerhalb des Projektordners, Netz an Allowlist, Freigabe-Dialog oder LLM-Gateway vorbei, der Key des LLM-Servers in der Sandbox, Code des Agenten auf dem Host ohne Zutun des Benutzers.
- Keine Lücke ist, was dort unter [Nicht-Garantien](docs/sicherheit/garantien.md#nicht-garantien) steht. Verbesserungen dazu sind als normales Issue willkommen.
- Lücken in OpenCode, Docker, Squid und anderen Programmen im Image bitte dem jeweiligen Projekt melden. Hierher gehören sie, wenn `ocbox` sie erst ausnutzbar macht.

## Was in die Meldung gehört

- Ausgabe von `ocbox version`, Betriebssystem, Docker-Version
- die Schritte zum Nachstellen und was dabei passiert
- keine Keys, Tokens oder internen Adressen, auch nicht in Logs und Screenshots

## Unterstützte Versionen

Korrekturen gibt es für das neueste [Release](https://github.com/jupf/opencode-sandbox/releases) und für `main`, nicht für ältere Versionen. Feste Antwortzeiten gibt es nicht.

## English

Please report vulnerabilities privately via [GitHub](https://github.com/jupf/opencode-sandbox/security/advisories/new), not in a public issue. A vulnerability is a way around one of the [guarantees](docs/sicherheit/garantien.md#garantien) (in German); what is listed there as a non-guarantee is not. Include the output of `ocbox version`, your OS and Docker version and the steps to reproduce, but no keys or internal addresses. Fixes go into the latest release and `main`. Reports in English are fine.

# Architektur im Überblick

Jede Session läuft in einem eigenen Container an einem eigenen internen Netz.
Dieses Netz hat keine Route nach außen.
Alles, was die Sandbox draußen erreicht, geht durch einen von drei Containern, und jeder prüft etwas anderes.

![Netzaufbau: Die Sandbox hängt in einem internen Netz. Nach draußen führen nur LLM-Gateway, Proxy und Fetcher.](../bilder/netzaufbau.svg)

| Weg | Wofür | Was er prüft | Einzelheiten |
|---|---|---|---|
| LLM-Gateway | Anfragen an das Modell | Endpunkt, Token der Session und Inhalt. Den Key setzt erst das Gateway ein. | [LLM-Gateway](llm-gateway.md) |
| Proxy | Programme wie `npm`, `pip` oder `curl` | Host und Port gegen die Allowlist, auch den Namen im TLS-Handshake | [Proxy und Allowlist](proxy.md) |
| Fetcher | Webseiten lesen und im Web suchen | Freigabe auf dem Host, danach nur öffentliche Adressen | [Freigabe auf dem Host](web-freigabe.md), [Der Fetcher](fetcher.md) |

Proxy, Fetcher und Gateway laufen einmal pro Rechner und hängen in den Netzen aller laufenden Sessions.
Die Sessions selbst sehen sich nicht.

Nicht im Bild ist der einzige Weg zu `localhost` des Rechners: Mit `ocbox forward <port>` holt man einzelne Ports in die Sandbox, siehe [Ports des Rechners](ports.md).

## Was in der Sandbox liegt

- **Der gestartete Ordner**, schreibbar.
  Read-only sind darin die Stellen, die Git auf dem Host ausführt, und `.sandbox/` bis auf den Entwurfsordner, siehe [Was der Host später ausführt](git-und-editor.md) und [Projekt-Images](projekt-images.md).
- **Das Home des Projekts** mit Verläufen und Caches, von anderen Projekten getrennt, siehe [Home und Daten](home-und-daten.md).
- **Ein Token für das LLM-Gateway**, das nur in dieser Session gilt.
  Der Key des LLM-Servers und der des Suchanbieters liegen nicht dort.

## Weiterlesen

- [Garantien und Nicht-Garantien](garantien.md): die Zusagen und ihre Grenzen als Tabelle
- [Bedrohungsmodell](bedrohungsmodell.md): wogegen die Sandbox schützt und worauf sie sich verlässt
- [Netzwerk-Konzept](netzwerk.md): warum es drei Wege gibt
- [Bekannte Grenzen und offene Punkte](grenzen.md): was sie nicht abdeckt oder nicht kann
- [Entscheidungen](../entwicklung/entscheidungen.md): was mit Absicht so ist und warum
- [Schnittstellen zwischen den Teilen](../entwicklung/schnittstellen.md): was Wrapper, Proxy, Fetcher, Gateway und Image miteinander vereinbaren

# Der Freigabe-Dialog

Die Web-Tools fragen mit einem Dialog auf dem eigenen Bildschirm, außerhalb des Terminals: oben die Art der Anfrage und das Projekt, darunter Host und vollständige URL bzw. der Suchbegriff, unten wie viele Anfragen noch warten.

- **Lesen, dann klicken.** Über die URL selbst (Pfad, Query) könnten Daten aus dem Projekt nach draußen gehen. „Allow“ ruft die Seite ab, „Deny“ sagt der KI, dass sie es nicht noch einmal versuchen soll.
- **Eine Suche, dann ihre Treffer.** Wer eine Websuche erlaubt, erlaubt damit auch das Lesen der Seiten, die diese Suche liefert. Der Suchdialog sagt das („Includes: …“). Alle anderen Seiten fragen einzeln. `OCBOX_FETCH_SEARCH_RESULTS=0` schaltet das ab.
- **Mehrere auf einmal.** Warten mehrere Seiten desselben Projekts, zeigt der Dialog sie zusammen („Also waiting“), mit einem Button „Allow all N“. „Allow“ gilt nur für die oberste URL.
- **Neuer Host?** Über dem Host steht, ob das Projekt in dieser Session schon von dort gelesen hat („new in this session“), bei mehreren Seiten auch bei jeder weiteren. Bei einem neuen Host genauer hinsehen.
- **Nur mit der Maus.** Der Dialog erscheint, während man tippt. Damit ein Enter, das für OpenCode gedacht war, keine Anfrage ablehnt, nimmt er keine Tastatureingaben an. Unter Windows gilt das für Enter, Leertaste, Esc und Alt+F4. Unter Linux gibt `ocbox` den Tastaturfokus an das vorherige Fenster zurück, das braucht `xdotool` und den X11-Modus (`OCBOX_DIALOG_POSITION` nicht auf 0). Ohne `xdotool` und im einfachen Meldungsfenster unter Windows funktioniert die Tastatur weiter. `OCBOX_DIALOG_KEYBOARD=1` schaltet die Tastatur bewusst ein, „Deny“ ist dann der Standard-Button.
- **Er wartet.** Eine Anfrage läuft nicht ab. Wer kurz weg ist, findet den Dialog bei der Rückkehr vor.
- **Im Vordergrund.** Der Dialog bleibt über den anderen Fenstern (Linux: mit `xdotool`). Wartet eine Anfrage 30 Sekunden, läutet `ocbox` einmal die Glocke des Terminals, in dem die Session läuft. Viele Terminals markieren dann den Tab. `OCBOX_DIALOG_BELL=0` schaltet das ab. `ocbox status` zeigt, bei welcher Session Anfragen warten.
- **Kein Dialog?** `ocbox approvals` in einem zweiten Terminal beantwortet die Anfragen dort. `ocbox approvals test` zeigt einen Beispieldialog, `ocbox doctor` nennt die Art des Dialogs.

Die Einzelheiten (Suchtreffer, Warteschlange, Weiterleitungen, Logs) stehen unter [Freigabe auf dem Host](../sicherheit/web-freigabe.md).

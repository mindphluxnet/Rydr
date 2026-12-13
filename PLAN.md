# Rydr – Plan

Selbst gehostetes Trainingstagebuch für **eine Person**. Aktivitäten hochladen (mit Fotos), auswerten und die
eigene Entwicklung sichtbar machen. Teil drei nach Hausrunde (Rolle) und Freewheel (Radcomputer).

**Ja:** Upload und Import, Fotos, Auswertung jeder Aktivität, Fortschritt über Wochen und Jahre, Bestleistungen,
eigene Strecken und Segmente, Streaks, Anbindung an Hausrunde und Freewheel.
**Nein:** andere Menschen (Follower, Kudos, Bestenlisten, Clubs), eigene native Handy-App (stattdessen installierbare
Web-App, siehe 8.), Profi-Kennzahlen um ihrer
selbst willen. Wo Fachbegriffe nötig sind (FTP, Form), erklärt die Seite sie in einem Satz.

## 1. Betrieb

- **Docker** auf dem Heimserver, `docker-compose.yml` mit zwei Diensten: `rydr` und `cloudflared` (Cloudflare
  Tunnel, Token aus `.env`). Kein offener Port am Router.
- Alles Veränderliche liegt in einem Datenordner (`/data`): `rydr.db` (SQLite), `originals/` (hochgeladene
  Dateien unverändert), `photos/` (Original + verkleinerte Fassungen), `import/` (Ordner für große Importe).
  Backup = diesen Ordner sichern; `rydr backup` legt eine konsistente Kopie der Datenbank daneben.
- **Konfiguration** nur über Umgebungsvariablen (Tabelle in der README): öffentliche Adresse, Datenordner,
  Zeitzone, Kachel-Server der Karte. Nichts Persönliches im Code oder Repo (Open-Source-tauglich). Echte Fahrten
  kommen nicht als Testdaten ins Repo, sie zeigen den Wohnort. Parser-Tests nutzen erzeugte Dateien, eigene
  Dateien lassen sich über `RYDR_SAMPLES` prüfen.
- **Anmeldung:** ein Konto, beim ersten Start im Browser angelegt (Einrichtungsseite, solange es keins gibt).
  Passwort mit Argon2id, Sitzungscookie (HttpOnly, Secure, SameSite=Lax), Sperre nach Fehlversuchen.
  Die Apps verbinden sich per OAuth wie bei Strava (siehe 6.). Für Skripte gibt es persönliche API-Tokens.
- **Cloudflare-Grenze:** 100 MB je Anfrage. Große Dateien (Strava-Export, viele Fotos) lädt der Browser deshalb in
  Stücken von 32 MB hoch. Alternativ legt man die Datei in `import/` und startet den Import auf der Seite.

## 2. Technik

- **Go** (aktuelle Version), Standardbibliothek: `net/http` (Routing mit Mustern), `html/template`, `embed`
  (Vorlagen, CSS, JS im Programm), `image/jpeg`.
- Fremdbibliotheken nur, wo es ohne sie unvernünftig wird:
  - `modernc.org/sqlite`: SQLite in reinem Go, kein cgo, damit ein statisches Programm entsteht
  - `golang.org/x/crypto`: Argon2id
  - `golang.org/x/image`: ordentliches Verkleinern der Fotos
  - `github.com/gen2brain/h265`: HEIC-Fotos lesen (reines Go, MIT, ohne weitere Abhängigkeiten)
- **Dateiformate selbst geparst:** FIT (auch `.fit.gz`), GPX, TCX (Hausrunde schreibt TCX). Der FIT-Parser
  folgt dem aus Hausrunde, liest aber mehr Nachrichten: `file_id`, `record`, `lap`, `session`, `sport`,
  `device_info`, `event` für Pausen.
- **Oberfläche:** vom Server erzeugtes HTML, dazu wenig eigenes JavaScript. Karte mit **Leaflet** (liegt im
  Repo, BSD). Die Diagramme sind eigenes SVG, ohne Diagramm-Bibliothek. Taugt fürs Handy (Fotos gleich nach der
  Fahrt) und hat einen dunklen Modus.
- Sprachen Englisch und Deutsch, die Browser-Sprache entscheidet. Code und Kommentare auf Englisch.
- Lizenz: AGPL-3.0 wie Freewheel (entschieden am 12.12.2026).
- Das Docker-Image ist ein einziges statisches Programm auf `distroless`, etwa 20 MB groß und mit wenig RAM.

## 3. Daten

| Tabelle | Inhalt |
|---|---|
| `activities` | Start (UTC + Zeitzone), Sportart (Rad, Rolle/virtuell, Lauf, Wandern, Sonstiges), Titel, Beschreibung, Quelle (Upload, Strava-Import, Hausrunde, Freewheel), `external_id`, Gerät, Kennzahlen (Strecke, Bewegungs- und Gesamtzeit, Höhenmeter, Ø/max Tempo, Puls, Leistung, Trittfrequenz, NP, kJ, TSS), vereinfachte Linie, Umriss, Hash der Originaldatei |
| `streams` | Zeitreihen je Aktivität (Zeit, Lage, Höhe, Strecke, Tempo, Puls, Trittfrequenz, Leistung, Temperatur), spaltenweise, komprimiert |
| `photos` | Datei, Aufnahmezeit, Lage (aus EXIF, sonst über die Zeit aus der Spur), Bildunterschrift, Reihenfolge |
| `efforts` | Bestwerte je Aktivität: Leistung über 5 s … 60 min, Zeit über 1/5/10/20/40/100 km (Lauf: 1/5/10 km, Halbmarathon) |
| `profile_history` | FTP, Gewicht, Max-Puls mit Gültigkeitsdatum; Auswertungen nehmen den Wert, der am Tag der Aktivität galt (vor dem ersten Eintrag den ersten) |
| `segments`, `segment_efforts` | eigene Segmente und alle Durchfahrten |
| `routes` | automatisch erkannte „gleiche Strecken“ und ihre Fahrten |
| `tokens`, `sessions`, `oauth_codes` | Anmeldung |

Die Originaldatei bleibt immer erhalten. So lässt sich alles neu berechnen (`rydr reprocess`), wenn der Parser
oder die Auswertung besser wird.

**Duplikate:** gleicher Datei-Hash oder Start ±60 s bei derselben Sportart. Die Antwort an die Apps ist wie bei
Strava „duplicate of activity N“. Damit kann während der Parallelphase nichts doppelt ankommen, auch nicht, wenn
dieselbe Fahrt über Freewheel und den Strava-Export kommt.

## 4. Import

- **Einzeldateien:** per Ziehen oder Auswählen (auch mehrere) auf der Upload-Seite.
- **Strava-Export** (Strava → Einstellungen → Mein Konto → „Account herunterladen“, ZIP):
  - `activities.csv` liefert ID, Datum, Titel, Beschreibung, Sportart, Dateiname und Fotos
  - `activities/` enthält `.fit.gz`, `.gpx`, `.tcx.gz`
  - `media/` enthält die Fotos
  - Aktivitäten ohne Datei (manuell eingetragen) werden aus der CSV angelegt, ohne Spur
  - Strava-Titel und -Beschreibung haben Vorrang vor dem Dateiinhalt
  - Fortschritt auf der Seite, der Import lässt sich nach einem Abbruch fortsetzen und einfach wiederholen

## 5. Auswertung – die eigene Entwicklung sichtbar machen

**Aktivität**
- Karte mit Fotos an ihrer Stelle, Höhenprofil darunter mit Puls, Leistung, Tempo und Trittfrequenz als
  zuschaltbare Linien. Beim Überfahren mit der Maus zeigt die Karte den Punkt.
- Kennzahlen, Runden, Zeit in Puls- und Leistungszonen.
- Leistungskurve der Fahrt im Vergleich zur besten der letzten 90 Tage.
- **Abzeichen**, z. B. „Neue Bestleistung 5 min: 287 W“, „Zweitschnellste Hausrunde“, „Längste Fahrt 2026“.
- Bearbeiten (Titel, Beschreibung, Sportart), Fotos hinzufügen, Original herunterladen, als GPX exportieren,
  löschen.

**Übersicht (Startseite)**
- Diese Woche gegen das Wochenmittel, Streak, letzte Aktivitäten, frische Bestleistungen, kleine Formkurve.

**Fortschritt**
- **Bestleistungen:** Leistungskurve (1 s … 60 min) für alle Zeit, dieses Jahr und die letzten 90 Tage
  übereinander, dazu jedes Jahr als eigene Linie. Bestzeiten über Strecken. Jeder Wert verlinkt auf seine
  Aktivität.
- **FTP-Verlauf:** aus Rampentests (Hausrunde) und geschätzt aus den besten 20 min, wahlweise in W/kg.
- **Fitness & Form:** Fitness (42-Tage-Schnitt der Belastung), Ermüdung (7 Tage) und Form (Differenz der
  beiden). Die Belastung kommt aus der Leistung, ohne Leistungsmesser aus dem Puls, sonst geschätzt aus Dauer und
  Sportart.
- **Umfang:** Wochen-, Monats- und Jahresbalken (Strecke, Zeit, Höhenmeter). **Jahresvergleich** als summierte
  Kilometer, jedes Jahr eine Linie. Optional ein Jahresziel mit Soll-Linie.
- **Streaks:** Hauptzahl sind die Wochen in Folge mit mindestens einer Aktivität (alltagstauglich), dazu Tage in
  Folge. Kalender-Kacheln wie bei GitHub fürs ganze Jahr.

**Strecken & Segmente** (der Vergleich mit sich selbst)
- **Gleiche Strecken:** Rydr erkennt Fahrten auf derselben Runde von selbst (Start und Ziel nah, Linie zu ≥ 90 %
  deckungsgleich auf einem 50-m-Raster). Zu jeder Runde gibt es alle Fahrten mit Zeit, Ø-Leistung und Puls und
  einen Trend. Die Runde lässt sich benennen.
- **Segmente:** auf einer Aktivität einen Abschnitt im Höhenprofil markieren, das wird ein Segment (der
  Lieblingsanstieg). Alle bisherigen und künftigen Aktivitäten werden darauf abgeglichen. Es gibt nur eine
  persönliche Rangliste mit Zeitverlauf und keine KOMs.

**Heatmap:** alle Outdoor-Aktivitäten übereinander auf der Karte, wahlweise nach Jahr.

Rolle und virtuelle Fahrten zählen bei Umfang, Form, Leistungskurve und Streaks mit. Bei Tempo- und
Strecken-Bestzeiten zählen sie nicht, getrennt filterbar.

## 6. Anbindung an Hausrunde und Freewheel

Rydr bietet **einen Ausschnitt der Strava-API** unter `/api/v3`. Jede App wird in den Einstellungen angemeldet
und bekommt dort Client-ID und Secret (das Secret wird nur einmal angezeigt, gespeichert ist nur der Hash).
Die Rücksprungadresse muss auf der Callback-Domain der App liegen (wie bei Strava, meist `localhost`).
Access-Tokens gelten 6 Stunden, der Refresh-Token bleibt gleich. Cookies öffnen die API nicht. In beiden Apps wird dann aus „Strava“ ein Ziel
mit einstellbarer Adresse, und der vorhandene Code bleibt fast unverändert:

| Endpunkt | Wer nutzt ihn |
|---|---|
| `GET /oauth/mobile/authorize`, `POST /oauth/token` (Code und Refresh) | beide Apps, Anmeldung im Browser wie bei Strava |
| `POST /api/v3/uploads` (multipart: `file`, `data_type` fit/gpx/tcx(.gz), `name`, `description`, `external_id`, `trainer`) | beide |
| `GET /api/v3/uploads/{id}` | beide (Rydr verarbeitet sofort, die erste Antwort enthält schon `activity_id`) |
| `PUT /api/v3/activities/{id}` (`name`, `description`, `sport_type`, `trainer`) | Hausrunde (markiert Rollenfahrten als virtuell) |
| `GET /api/v3/athlete`, `GET /api/v3/athlete/activities` | Hausrunde (eigene Fahrten als Strecke übernehmen) |
| `GET /api/v3/activities/{id}/streams?keys=latlng,altitude` | Hausrunde |

- **Freewheel:** neuer `RydrClient : UploadTarget` (die Schnittstelle gibt es schon), der Upload-Status ist schon
  je Ziel getrennt. Später ist Rydr auch eine `RouteSource`.
- **Hausrunde:** Upload an mehrere Ziele, beim Import „Von Strava“ oder „Von Rydr“.
- **Umsetzung (12.12.2026):** In beiden Apps ist der Strava-Client zu einem Client für „Dienste mit Strava-API“
  geworden; Strava und Rydr sind zwei Instanzen mit eigener Adresse, eigenen Zugangsdaten und eigenem
  Upload-Status je Fahrt. Strava behält die bisherigen Schlüssel, eine bestehende Verbindung bleibt.
  Rücksprung `freewheel://localhost/rydr` bzw. `hausrunde://localhost/rydr`. Die Trainingsgrafik von Hausrunde
  öffnet weiter nur Strava (Rydr hat noch keinen Foto-Upload über die API).
- **Parallelphase:** Beide Apps laden zu Strava und zu Rydr hoch. Den Bestand bis dahin bringt der Strava-Export.
  Später schaltet man Strava in den Apps ab.
- **Zusatzwerte:** Hausrunde kann eigene Felder mitschicken, etwa Strecke, Rampentest-Ergebnis und FTP. Rydr
  übernimmt ein Rampentest-Ergebnis direkt in den FTP-Verlauf.

## 7. Seiten

Anmeldung · Übersicht · Aktivitäten (Liste mit Filter und Suche, Kalender) · Aktivität · Fortschritt · Strecken &
Segmente · Heatmap · Hochladen · Einstellungen (Profil mit FTP, Gewicht, Max-Puls und Zonen; verbundene Apps und
Tokens; Import; Sprache; Passwort)

## 8. Meilensteine

1. ✅ **Gerüst** (12.12.2026): Go-Server, Konfiguration, SQLite mit Migrationen, Einrichtung und Anmeldung,
   FIT/GPX/TCX-Parser mit Tests, Upload im Browser und `rydr import`, Aktivitätsliste mit Suche, Aktivitätsseite mit
   Karte, Diagramm, Runden, Bearbeiten und Löschen, Übersicht mit Wochen-, Monats- und Jahressummen und Serie,
   Dockerfile und Compose mit cloudflared. Vorgezogen: Bearbeiten/Löschen, Wochen-Serie.
2. ✅ **Bestand und Fotos** (12.12.2026):
   - Strava-Export-Import im Browser (Upload in 32-MB-Stücken, fortsetzbar, Fortschritt) und mit `rydr import-strava`
   - die CSV darf in jeder Sprache vorliegen: Spalten werden am Inhalt erkannt, die Sportart an der sprachneutralen
     Spalte „Tag“
   - schon vorhandene Fahrten werden verknüpft und bekommen Stravas Titel, außer du hast sie selbst bearbeitet
   - mehrfach ausführbar
   - Fotos: EXIF (Drehung, Zeit, GPS), Verkleinern auf 1600 und 480 px ohne Metadaten, Ort ohne GPS über die
     Aufnahmezeit, Galerie, Vollbildansicht, Fotos auf der Karte, Bildunterschrift, Löschen
   - mit dem echten Export geprüft: 149 Aktivitäten, 46 Fotos, keine Fehler, 15 s
3. **Apps:** ✅ (12.12.2026): Server, Freewheel und Hausrunde; Hausrunde auf dem Handy getestet, der erste Freewheel-Upload zu Rydr kommt mit der Saison im Frühjahr. OAuth und `/api/v3`, `RydrClient` in Freewheel, Rydr als zweites Ziel in Hausrunde. Ab hier beginnt
   die Parallelphase.
4. ✅ **Auswertung I** (12.12.2026):
   - Bestleistungen je Aktivität werden beim Import berechnet und gespeichert (33 Dauern von 1 s bis 5 h,
     Strecken 5–160 km bzw. 400 m bis Marathon); der Bestand wird beim Serverstart im Hintergrund nachgerechnet
   - Profil in den Einstellungen: FTP, Gewicht, max. Puls, Jahresziel; ohne Eintrag werden FTP (95 % der besten
     20 min im letzten Jahr) und max. Puls (Median der fünf höchsten Werte der letzten zwei Jahre) geschätzt
   - Aktivität: Abzeichen (Platz 1–3 aller Zeiten oder des Jahres, ab fünf Vergleichswerten; längste Fahrt und
     meiste Höhenmeter des Jahres), Leistungskurve gegen die besten 90 Tage davor, Leistungs- und Pulszonen
   - Seite „Fortschritt“ mit Sportfilter: Leistungskurve je Jahr und der letzten 90 Tage mit Bestwerttabelle
     (W/kg), Bestzeiten über Strecken (nur draußen), Umfang nach Woche/Monat/Jahr und Strecke/Zeit/Höhe/Anzahl,
     Jahresvergleich mit Zielgerade, Kalender und Serien
   - Übersicht: Schnitt der letzten 12 Wochen, Stand zum Jahresziel, neue Bestleistungen der letzten 30 Tage
   - Diagramme ohne Bibliothek (`charts.js`), Farben farbenblind-geprüft, mit Tooltip und Tabellenansicht
   - nebenbei: Zwift schreibt Speichermüll als Gerätenamen in FIT-Dateien; der wird jetzt verworfen
     (`rydr reprocess` bereinigt den Bestand)
   - später nachgezogen: Rolle/virtuell getrennt filterbar (M6), „zweitschnellste Hausrunde“ (M5)
5. ✅ **Auswertung II** (12.12.2026):
   - Belastung je Aktivität (100 = eine Stunde an der Schwelle): aus NP und der FTP des Tages, ohne Leistung
     aus dem Puls (gegen 90 % des Maximalpulses, Ruhepuls 60), sonst geschätzt aus Dauer und Sportart
   - Fitness (42 Tage), Ermüdung (7 Tage) und Form mit Bereichen auf „Fortschritt“, Formkarte auf der Übersicht
   - Profilwerte (FTP, Gewicht, max. Puls) mit Gültigkeitsdatum (`profile_history`); FTP-Tests (Rampe: 75 % der
     besten Minute, 20 min: 95 %) markierbar beim Bearbeiten, „Rampentest“ im Namen wird erkannt; dazwischen
     und davor geschätzt; FTP-Verlauf mit W/kg
   - gleiche Strecken von selbst erkannt (Start/Ziel ≤ 300 m, Länge ±10 %, gleiche Richtung, ≥ 90 % gemeinsame
     50-m-Zellen); Seite je Strecke mit Zeitverlauf und Rangliste, umbenennbar
   - Segmente: Abschnitt im Diagramm der Aktivität mit der Maus markieren (zeigt auch Summen der Auswahl),
     Abgleich mit allen bisherigen und künftigen Aktivitäten derselben Art (draußen bzw. Rolle/virtuell)
   - Abzeichen für Platz 1–3 auf Strecken und Segmenten
   - Heatmap aller Outdoor-Aktivitäten, nach Sportart und Jahr filterbar
   - mit dem echten Bestand: 11 Strecken, Analyse aller 149 Aktivitäten in 0,45 s
6. ✅ **Veröffentlichungsreif** (12.12.2026):
   - README auf Englisch und Deutsch (`README.de.md`): was Rydr kann, Einrichtung mit Cloudflare Tunnel Schritt für
     Schritt, erste Schritte, Aktualisieren, Betrieb ohne Cloudflare; Konfiguration, Kommandozeile und API nur
     englisch
   - Sicherung und Wiederherstellung beschrieben und durchgespielt; `rydr backup` ersetzt jetzt eine ältere Kopie
     (vorher scheiterte die nächtliche Sicherung ab der zweiten Nacht)
   - Fehlermeldungen der Parser in der Sprache der Oberfläche (Upload und Strava-Import)
   - „Fortschritt“ filtert zusätzlich nach draußen bzw. Rolle/virtuell
   - Lizenz: AGPL-3.0, Leaflet unter BSD-2-Clause
   - Docker-Image auf dem Heimserver (Debian) gebaut und in Betrieb
   - danach: HEIC-Fotos (Drehung aus dem Container, Zeit und Ort aus EXIF); Zonen, Belastung aus dem Puls und
     W/kg nehmen max. Puls und Gewicht vom Tag der Aktivität
7. ✅ **Installierbare Web-App** (13.12.2026), statt einer eigenen Android-App: Hausrunde und Freewheel sind über die
   API schon angebunden, Intents brächten keinen Rückkanal (Status, Duplikat) und eine dritte App zum Pflegen.
   - Manifest (`/manifest.webmanifest`) mit Icons und `share_target`, Service Worker `/sw.js`
   - Teilen → Rydr: Der Service Worker legt die Dateien im Browser ab und öffnet `/share`; die Seite lädt
     Aktivitätsdateien sofort hoch (eine allein öffnet danach die Aktivität), Fotos nach Bestätigung
   - Fotos ohne Auswahl gehen an die Aktivität, die zur Aufnahmezeit lief (±30 min um Start und Ende; ohne Zone in
     EXIF gilt die Ortszeit der Aktivität); passt keine, wählt man oben eine aus und lädt erneut
   - Dateien, die scheitern, bleiben liegen, bis sie hochgeladen oder verworfen sind
   - später denkbar, nur nativ möglich: Gewicht und Ruhepuls aus Health Connect

## Bekannte Grenzen

Keine Fehler, sondern Eigenheiten, die man kennen sollte.

- Strava liefert im Export nicht alle Fotos mit, die es in der CSV auflistet. Im echten Export fehlen 90,
  vor allem Zwift-Screenshots. Strava entfernt außerdem die EXIF-Daten. Strava-Fotos haben deshalb keinen
  Ort und erscheinen nur in der Galerie.
- Die normalisierte Leistung (nach Coggan) liegt im Median 3,4 % über Stravas „gewichteter
  Durchschnittsleistung“. Das ist eine andere Formel, kein Fehler. Andere Werte (Strecke, Zeiten, Puls,
  Leistung, Trittfrequenz) stimmen im Median auf 0 %.
- Höhenmeter aus GPX und TCX: Die Schwelle ist an Strava abgeglichen (Median −0,2 %). Bei FIT übernimmt Rydr
  die Werte des Geräts.
- Kartenkacheln kommen anfangs von openstreetmap.org (bei einer Person im Rahmen der Nutzungsregeln). Die Adresse
  ist einstellbar, ein eigener Kachel-Server ginge später wie beim Overpass-Server.

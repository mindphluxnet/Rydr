# Rydr

Ein selbst gehostetes Trainingstagebuch für **eine Person**. Du lädst deine Fahrten, Läufe und Wanderungen hoch,
siehst sie auf der Karte und siehst, wie *du* über die Zeit besser wirst. Keine Follower, keine Kudos, keine
Bestenlisten.

Rydr ist ein einzelnes Go-Programm mit einer SQLite-Datenbank und läuft bequem neben anderen Diensten auf einem
kleinen Heimserver. Die Oberfläche ist deutsch oder englisch, je nach Sprache des Browsers.

Konfiguration, Kommandozeile und die Strava-kompatible API für Apps beschreibt die [englische README](README.md).

## Was Rydr kann

- **Hochladen** von FIT, GPX und TCX (auch gzip-komprimiert) im Browser, auf der Kommandozeile oder aus Apps über
  eine Strava-kompatible API. Die Originaldatei bleibt immer erhalten, `rydr reprocess` rechnet alles neu.
- **Strava-Export übernehmen:** Aktivitäten, Titel, Beschreibungen, Fotos und Räder. Die CSV darf in jeder
  Sprache sein, der Import lässt sich wiederholen, und der Browser lädt die ZIP-Datei in Stücken hoch, damit sie
  an Cloudflares Grenze von 100 MB vorbeikommt.
- **Duplikate** werden erkannt (dieselbe Datei oder dieselbe Sportart mit Start innerhalb einer Minute). In der
  Übergangszeit können die Apps also zu Strava und zu Rydr hochladen.
- **Jede Aktivität:** Karte mit Fotos, Diagramm für Höhe, Puls, Leistung, Tempo und Trittfrequenz, Runden, Zeit
  in Zonen, Leistungskurve gegen die besten 90 Tage davor, Abzeichen für Bestleistungen.
- **Fortschritt, nur mit dir selbst verglichen:** Leistungskurve je Jahr, Bestzeiten über Strecken, Umfang nach
  Woche, Monat und Jahr, Jahresvergleich mit Ziel, Serien und Kalender, Belastung, Fitness und Form,
  FTP-Verlauf. Filter nach Sportart und nach draußen oder Rolle/virtuell.
- **Strecken**, die du öfter fährst, erkennt Rydr von selbst; **Segmente** markierst du im Diagramm einer
  Aktivität. Dazu eine **Heatmap** von allem, was du draußen gemacht hast.
- **Räder** mit Standardrad für neue Fahrten draußen und Kilometern je Rad.
- **Fotos** vom Handy (JPEG, HEIC, PNG, WebP): Drehung, Zeit und Ort aus EXIF (sonst der Ort auf der Spur zur Aufnahmezeit),
  verkleinerte Fassungen ohne Metadaten.
- **Als App installierbar**: Rydr lässt sich auf den Startbildschirm legen (Android: Chrome-Menü → *App
  installieren*). Danach steht Rydr im Teilen-Menü: FIT-, GPX- oder TCX-Dateien aus jeder App teilen, oder Fotos aus
  der Galerie. Fotos landen bei der Aktivität, die zur Aufnahmezeit lief, oder bei einer, die du auswählst. Teilen
  braucht HTTPS (oder `localhost`).

## Einrichtung mit Docker und Cloudflare Tunnel

Über einen Cloudflare Tunnel ist Rydr unter deiner eigenen Domain erreichbar, ohne dass am Router ein Port offen
ist. Du brauchst eine Domain bei Cloudflare (der kostenlose Tarif reicht) und einen Server mit Docker.

1. **Tunnel anlegen:** Im Cloudflare-Dashboard unter *Zero Trust → Networks → Tunnels* einen Tunnel vom Typ
   *Cloudflared* anlegen und als Umgebung *Docker* wählen. Aus dem angezeigten Befehl den Token kopieren (die
   lange Zeichenkette nach `--token`). Den Befehl selbst brauchst du nicht.
2. **Öffentlichen Hostnamen** zum Tunnel hinzufügen, z. B. `rydr.example.org`, Diensttyp `HTTP`, URL `rydr:8080`
   (der Name des Containers in `docker-compose.yml`).
3. **Rydr starten** auf dem Server:

   ```sh
   git clone <dieses Repository> rydr && cd rydr
   cp .env.example .env    # RYDR_BASE_URL, RYDR_TIMEZONE, uid/gid (id -u, id -g) und den Token eintragen
   mkdir -p data
   docker compose up -d --build
   ```

4. **Konto anlegen:** deinen Hostnamen öffnen. Solange es kein Konto gibt, zeigt Rydr die Einrichtungsseite.
   Mach das gleich, bevor jemand anders die Adresse findet.

Rydr hat eine eigene Anmeldung. Setz deshalb keine Cloudflare-Access-Regel davor: Die Uploads der Apps und ihre
Anmeldung per OAuth kämen nicht hindurch.

**Erste Schritte:** Unter *Einstellungen* FTP, Gewicht und maximalen Puls eintragen, wenn du sie kennst (sonst
schätzt Rydr FTP und maximalen Puls aus deinen Aktivitäten). Den Strava-Export unter *Hochladen →
Strava-Import* übernehmen und die Apps unter *Einstellungen → Apps* anmelden.

**Aktualisieren:** `git pull && docker compose up -d --build`. Die Datenbank wird beim Start angepasst. Wenn
eine neue Fassung die Dateien besser liest, rechnet `docker compose exec rydr /rydr reprocess` alle Aktivitäten
neu.

**Ohne Cloudflare:** den Dienst `cloudflared` entfernen, Port 8080 freigeben und Rydr hinter einen Reverse Proxy
mit HTTPS stellen. In `docker-compose.yml` bei `RYDR_CLIENT_IP_HEADER` den Header eintragen, in dem der Proxy die
Adresse des Clients weitergibt (z. B. `X-Real-IP`), oder die Zeile entfernen.

## Sicherung

Alles, was Rydr speichert, liegt im Datenordner (`./data` neben `docker-compose.yml`):

| | |
|---|---|
| `rydr.db` (+ `-wal`, `-shm`) | die Datenbank: Aktivitäten, Auswertungen, Einstellungen, Konto |
| `originals/` | jede hochgeladene Datei, unverändert |
| `photos/` | die Fotos und ihre verkleinerten Fassungen |
| `import/` | Strava-Exporte, die auf den Import warten; gehört nicht in die Sicherung |

Kopiert man die Datenbankdatei, während Rydr läuft, erwischt man sie womöglich mitten im Schreiben. `rydr backup`
schreibt stattdessen eine stimmige Kopie und ersetzt die vorige erst, wenn die neue fertig ist. Gesichert wird
deshalb in zwei Schritten, z. B. nachts per cron auf dem Server:

```sh
cd /pfad/zu/rydr
docker compose exec -T rydr /rydr backup /data/backup.db
rsync -a --delete --exclude import/ --exclude 'rydr.db*' data/ /mnt/backup/rydr/
```

`backup.db` ist in dieser Kopie enthalten, die laufenden Datenbankdateien bleiben mit Absicht draußen.

**Wiederherstellen:**

```sh
docker compose down
cp -a /mnt/backup/rydr/. data/          # originals/, photos/ und backup.db
mv data/backup.db data/rydr.db
rm -f data/rydr.db-wal data/rydr.db-shm
docker compose up -d
```

Auch ohne Datenbanksicherung geht keine Aufzeichnung verloren: Lädt man die Dateien aus `originals/` wieder
hoch, sind die Aktivitäten zurück. Titel, Beschreibungen, Fotos und Räder stehen allerdings nur in der Datenbank.

## Lizenz

Rydr ist freie Software unter der [GNU Affero General Public License v3.0](LICENSE). Wer eine veränderte Fassung
als Netzdienst betreibt, muss deren Nutzern den Quellcode anbieten.

Leaflet liegt unter seiner BSD-2-Clause-Lizenz bei (`internal/web/static/vendor/leaflet/LICENSE`).

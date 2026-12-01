# 🦒 Jiraf — Jira-mock voor flow-dashboards

[![CI](https://github.com/gen-x-coder/jiraf/actions/workflows/ci.yml/badge.svg)](https://github.com/gen-x-coder/jiraf/actions/workflows/ci.yml)

Jiraf is een lokale nep-Jira (REST API v2 en Agile 1.0) met synthetische, reproduceerbare data. Hij is bedoeld om flow-dashboards op je eigen laptop te testen, zonder echte Jira en zonder echte data:
- **Radix ART**
- **Radix Scrum**
- het **ART-Flow-Dashboard**

Het geheel is één Go-programma zonder externe packages, met een webGUI om alles in te stellen.

![Jiraf-beheer](docs/gui-overzicht.png)

## Installeren

**Kant-en-klaar:** download onder [Releases](../../releases) de zip voor jouw systeem (Windows, macOS of Linux), pak hem uit en start `jiraf` (of `jiraf.exe`).

**Met Go (1.22 of nieuwer):**
```
go install github.com/gen-x-coder/jiraf@latest
jiraf
```

**Vanuit de broncode:**
```
git clone https://github.com/gen-x-coder/jiraf.git
cd jiraf
go run .                     # of: go build -o jiraf.exe .
```

Open daarna **http://127.0.0.1:8080/jiraf/**.

Bij de eerste start maakt Jiraf in de huidige map het bestand `jiraf.json` (jouw configuratie) en de map `www/` met testpagina's aan. Beide staan in `.gitignore`. Je kunt ook opties meegeven: `-config ander.json` of `-port 9090`.

Standaard luistert Jiraf alleen op `127.0.0.1`. Andere apparaten kunnen er dus niet bij. Wil je dat wel, zet dan `server.host` op `0.0.0.0`.

## Dashboards koppelen

Zolang er naast een dashboard geen eigen `config.js` staat, levert Jiraf er automatisch één die bij de mockdata past. Die werkt in elke submap van `www/` en bevat zowel `window.RADIX_ART_CONFIG` als `window.RADIX_CONFIG`. Bekijken kan via `/jiraf/radix-config.js` of `/www/config.js`.

**Radix ART**
1. Kopieer `dist/radix-art.js` naar `www/`.
2. Open `http://127.0.0.1:8080/www/radix.html`.

**Radix Scrum**
1. Kopieer de inhoud van de map `radix/` (dus `dashboard.js` en de modules) naar `www/scrum/`.
2. Open `http://127.0.0.1:8080/www/scrum.html`.
3. Zoek op een projectsleutel, bijvoorbeeld `NRD1`, en kies een teambord. Elk team heeft een eigen scrumbord met sprints.

**ART-Flow-Dashboard**
1. Open `art-integratie.html`.
2. Vul als Jira-URL `http://127.0.0.1:8080` in en genereer de code.
3. Plak de code als volledige inhoud in `www/artflow.html`.
4. Open `http://127.0.0.1:8080/www/artflow.html` en kies daar een categorie (= ART) en een startdatum.

**CORS testen:** open dezelfde pagina's via poort **8081** (`http://127.0.0.1:8081/www/…`). Jira blijft dan op 8080, en je test CORS met credentials, zoals bij Confluence op een ander domein dan Jira.

| Radix ART | Radix Scrum | ART-Flow-Dashboard |
|---|---|---|
| ![Radix ART](docs/radix-art.png) | ![Radix Scrum](docs/radix-scrum.png) | ![ART-Flow](docs/art-flow-dashboard.png) |

## Wat je in de GUI instelt

| Tab | Inhoud |
|---|---|
| Overzicht | aantallen per project/type, PI-versies, koppellinks |
| Algemeen | seed, vaste "nu"-datum, aantal PI's terug/vooruit, sprints per PI, sprint- en teamnamen, bugs, sub-tasks, Features, gebruikers |
| Projecten & teams | projecten, categorie (ART), aantal teams, Epics per PI, stories per Epic, teamnamen, gedeelde componenten, labels, teamcomponent-prefix, PI-datumverschuiving (conflicttest), PI's zonder start- of releasedatum |
| Custom fields | ID, naam, type, rol, formaat, issuetypes, projecten, vulgraad, opties |
| Workflow & statussen | statussen met categorie, workflows per issuetype, afwijs- en gereed-resolution |
| Datakwaliteit | kansen op doorschuiven, afwijzen, heropenen, late toevoeging, lege of wijzigende commitment, out of scope, blijven hangen in Implementatie, gereed zonder resolution, links, ontbrekende Dev Start, milliseconden |
| Server & fouten | contextpad (`/jira`), auth (open / cookie via `/login.jsp` / basic), CORS-origins, sprintformaat (DC-string of Cloud-object), max. zoekresultaten, changelog-limiet. **Live**: vertraging, 429 elke N calls met Retry-After, 500-kans, altijd 401, SSO-redirect, HTML-loginpagina, hangende paden (timeout) |
| JSON | de volledige configuratie |
| Verkeer | live log van alle verzoeken: zie precies wat een dashboard opvraagt |

**Toepassen** genereert nieuwe data zonder het bestand op te slaan. **Toepassen en opslaan** schrijft ook `jiraf.json`. Met dezelfde seed krijg je dezelfde data. Zet `generator.now` vast als je resultaten wilt vergelijken.

## Custom fields in de standaardconfiguratie

De standaard staat in `assets/jiraf.default.json`. Jiraf kopieert die bij de eerste start naar `jiraf.json`.

| ID | Naam | Rol | Gebruikt door |
|---|---|---|---|
| customfield_12500 | PI objective status | commitment (historie, optie-ID's 10300–10303) | Radix |
| customfield_11300 | Parent Link | parentLink → Feature | Radix |
| customfield_11304 | Team (Zuid) | team, alleen project ZUID | Radix (projectOverride) |
| customfield_10012 | Team | team | ART-Flow, Radix Scrum |
| customfield_10004 | Sprint | sprint | ART-Flow |
| customfield_10020 | Sprint (oud) | sprint, 20% gevuld | ART-Flow |
| customfield_13303 | Sprint (legacy) | sprintLegacy | ART-Flow |
| customfield_10002 | Story Points | storyPoints | ART-Flow, Radix Scrum |
| customfield_13300 | Dev Start | devStart (uit statushistorie) | ART-Flow |
| customfield_13302 | Dev End (eerste) | devEndFirst | ART-Flow |
| customfield_13301 | Dev End (laatste) | devEndLast | ART-Flow |
| customfield_10005 | Epic Link | epicLink | beide (`cf[10005]`) |

Rollen bepalen hoe een veld wordt gevuld:
- `commitment`, `team`, `sprint`, `sprintLegacy`, `storyPoints`, `epicLink`, `parentLink`, `devStart`, `devEndFirst`, `devEndLast`
- `random`: een vrij veld van het type option, string, number, date, datetime of labels

Projectnamen, componenten en veldnamen zijn bewust neutraal gehouden. Er staan geen interne namen in. De veld-ID's komen uit de configuraties van beide dashboards.

**Controleer bij de echte Jira:**
- het formaat van Parent Link. Standaard staat `advancedRoadmaps` ingesteld (`{data:{key…}}`). Radix leest alleen een string of `.key`. Het verschil is in Jiraf te testen met het formaat `string` of `object`.
- het sprintformaat (greenhopper-string of object).

## Ondersteunde endpoints

`/rest/api/2/`:
- `myself`, `serverInfo`, `field`, `status`, `statuscategory`, `resolution`, `priority`, `issuetype`, `projectCategory`, `version/{id}`
- `project`, `project/{key}`, `project/{key}/versions`, `project/{key}/components`, `project/{key}/statuses`
- `search` (GET en POST; `fields`, `expand=changelog,names`, paginering)
- `issue/{key}`, `issue/{key}/changelog`

`/rest/agile/1.0/`:
- `board`, `board/{id}`, `board/{id}/sprint`, `board/{id}/issue`, `board/{id}/configuration`
- `sprint/{id}`, `sprint/{id}/issue`

`/rest/api/latest/` werkt als alias van `2`.

**JQL**: AND, OR en NOT, haakjes, `= != > >= < <= ~ !~`, `IN`, `NOT IN`, `IS [NOT] EMPTY`, `cf[123]`, veldnamen tussen aanhalingstekens, relatieve datums (`-30d`), functies (`subTaskIssueTypes()`, `openSprints()`, `currentUser()`, `startOfDay(-1)` …) en `ORDER BY`.

Onbekende velden of functies geven, net als Jira, een 400 met `errorMessages`. `WAS` en `CHANGED` worden niet ondersteund.

## Grenzen

- Jiraf is alleen-lezen: aanmaken of wijzigen van issues kan niet.
- Rechten, schermen en rank-volgorde zijn er niet.
- PI's volgen kalenderkwartalen.
- De data is plausibel, maar het blijft gesimuleerd. Gebruik Jiraf om gedrag, randgevallen en foutafhandeling te testen, niet om de juistheid van cijfers tegenover jullie echte Jira aan te tonen.

## Projectindeling

| Bestand | Inhoud |
|---|---|
| `main.go` | server, routes, auth, CORS, foutsimulatie, GUI-API |
| `config.go` | configuratie en validatie |
| `generate.go` | datagenerator (tijdlijn per issue → changelog) |
| `jql.go` | JQL-parser en -evaluator |
| `jira.go` | Jira-JSON, endpoints, automatische dashboardconfiguratie |
| `www.go` | voorbeeldpagina's |
| `assets/` | ingebouwde GUI, standaardconfiguratie en voorbeeldpagina's |

**Een release maken:** push een versietag, bijvoorbeeld `git tag v1.1.0 && git push origin v1.1.0`. GitHub Actions bouwt dan de zips voor Windows, macOS en Linux en zet ze bij de release.

## Testen

`go test ./...` controleert:
- dat de changelog sluitend is met de eindtoestand
- dat dezelfde seed dezelfde data geeft
- de JQL, inclusief de queries van alle drie de dashboards
- CORS, paginering (ook van Agile-borden), 429 en cookie-auth

## Licentie

MIT — zie [LICENSE](LICENSE).

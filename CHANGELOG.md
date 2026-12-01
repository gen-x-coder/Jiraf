# Changelog

## 1.2.0
- **PI-versies zonder datums.** Per project in te stellen welke PI's geen startdatum, geen releasedatum of geen van beide hebben (`piWithoutStart`, `piWithoutRelease`; relatief: 0 = lopende PI, -1 = vorige, 1 = volgende). De velden ontbreken dan in het API-antwoord, zoals in Jira. Zo test je dat een dashboard geen kwartalen verzint.
- In de standaardconfiguratie heeft NRD2 een toekomstige PI (+2) zonder datums.
- Validatie: een relatieve PI buiten het bereik van `pisBack`/`pisForward` wordt geweigerd.

## 1.1.0
- Ondersteuning voor **Radix Scrum** (teamdashboard per bord): `www/scrum.html`, automatische `config.js` met `window.RADIX_CONFIG`.
- Automatische `config.js` werkt nu in elke submap van `www/` en bevat zowel de Radix ART- als de Radix Scrum-configuratie.
- Standaard 0,4 sub-tasks per story, zodat de subtaakverrijking van Radix Scrum data heeft.
- Repository-indeling: `assets/` voor ingebouwde bestanden, lokale `jiraf.json` en `www/` worden niet meer in git gezet.
- GitHub Actions: tests bij elke push, kant-en-klare downloads (Windows, macOS, Linux) bij een versietag.
- Favicon.

## 1.0.0
- Eerste versie: Jira REST API v2 en Agile 1.0, JQL, synthetische data met changelog, webGUI, foutsimulatie, CORS en auth.

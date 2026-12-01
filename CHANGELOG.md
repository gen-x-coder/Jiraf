# Changelog

## 1.1.0
- Ondersteuning voor **Radix Scrum** (teamdashboard per bord): `www/scrum.html`, automatische `config.js` met `window.RADIX_CONFIG`.
- Automatische `config.js` werkt nu in elke submap van `www/` en bevat zowel de Radix ART- als de Radix Scrum-configuratie.
- Standaard 0,4 sub-tasks per story, zodat de subtaakverrijking van Radix Scrum data heeft.
- Repository-indeling: `assets/` voor ingebouwde bestanden, lokale `jiraf.json` en `www/` worden niet meer in git gezet.
- GitHub Actions: tests bij elke push, kant-en-klare downloads (Windows, macOS, Linux) bij een versietag.
- Favicon.

## 1.0.0
- Eerste versie: Jira REST API v2 en Agile 1.0, JQL, synthetische data met changelog, webGUI, foutsimulatie, CORS en auth.

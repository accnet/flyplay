# Changelog

## 1.0.0 — 2026-12-25

First release.

### Added
- Launcher: My Library (continue playing, recent, grid/list, search, sort, favourites, collections), game details, Play History, Invitations, Settings (General, Appearance, Player Profiles, Controllers, Game Storage, Network & Security, Developer & SDK, Backup & Restore, About).
- Import of single HTML files and ZIP packages with validation report, entry detection, duplicate/update detection, atomic install, version history, rollback and export.
- Game package format v1 (`game.json`) with JSON Schema and validator; Compatibility Mode for games without a manifest.
- Isolated game runtime: dedicated game origin, sandboxed frame with opaque origin, per-session capability URLs, strict CSP, offline by default with a per-game network switch, emulated `localStorage` persisted per player.
- FlyArcade SDK 1.0.0 (protocol 1): init/handshake, session, score, save slots with schema versions and autosave, achievements, semantic input with keyboard fallback, pause/resume, audio, standalone mode. Starter template and demo game *Gridline Bastion*.
- Play sessions with heartbeat-based play time; save backups and restore; per-profile progress.
- Controller support: launcher navigation, test screen, dead zone, per-game mapping.
- Invitations: one game, expiry, use limit, HMAC-stored codes, atomic redemption, rate limiting, immediate revocation; isolated guest profiles.
- Storage report with orphan cleanup; consistent backup archives; restore with rollback.
- Developer tools: in-app docs, SDK/template/schema downloads, package validator, AI prompt generator.
- Deployment: single static binary (Linux, Windows, macOS), Docker image (non-root, read-only root filesystem, health check), Compose file, env-file configuration, `-reset-password`.
- Tests: 13 backend, 10 HTTP, 17 SDK, 18 browser end-to-end scenarios.

### Security
- First-run setup requires a console code unless made from the machine itself.
- Database and backup files are created owner-only.
- See `docs/SECURITY.md` for the threat model, controls and known limits.

### Known limitations
- Not verified with physical controllers, on Firefox/Safari, or at run time on Windows/macOS.
- No IndexedDB, service workers or file-URL workers inside the sandbox.
- Restarting the server ends running play sessions.
- Backups are manual.

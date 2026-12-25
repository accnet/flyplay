# Tasks

Status of every V1 work item. `[x]` done and covered by an automated check
unless noted; `[ ]` not done. Nothing is marked done on the strength of a
plan alone.

## Foundation
- [x] Configuration from environment / env file; validation (ports must differ)
- [x] SQLite (WAL), migrations with pre-migration snapshot, newer-schema refusal
- [x] Owner setup without a default password; console setup code for non-local setup
- [x] Sessions (hashed tokens), CSRF, same-origin checks, security headers
- [x] Health endpoint, graceful shutdown, background sweeper
- [x] `-reset-password`, `-healthcheck`, `-version` flags

## Library and game pages
- [x] Continue playing, recently played, grid/list, search, sort, favourites, collections
- [x] Generated placeholder covers, cover upload/reset, empty states
- [x] Game details: stats, saves, achievements, versions, manage menu
- [x] Play History

## Import
- [x] HTML and ZIP upload with drag-and-drop and progress
- [x] Safe extraction (traversal, symlinks, bombs, duplicates, limits)
- [x] Single-folder unwrap, entry detection, manual entry choice
- [x] Manifest validation + JSON Schema; Compatibility Mode without manifest
- [x] Validation report, external-host report, SDK detection, integration level
- [x] Duplicate / update detection; editable metadata
- [x] Staging + atomic rename + transactional commit + rollback; staging cleanup
- [x] Versions kept on update, rollback, export

## Runtime
- [x] Separate game origin with per-session capability URLs
- [x] Sandbox + CSP; offline by default; per-game network switch
- [x] Compatibility shim (localStorage/sessionStorage/cookie) with per-profile persistence
- [x] Loading, error and "session ended" states in the player; overlay menu

## SDK
- [x] Handshake, protocol version, request ids, timeouts, validation, error codes
- [x] Score, save (slots, kinds, schema version, autosave), achievements, session
- [x] Input: semantic actions, keyboard fallback, remapping, gamepad (launcher-fed and standalone)
- [x] Pause/resume, audio; standalone mode
- [x] Starter template, demo game

## Progress
- [x] Play sessions with heartbeat-based play time; crash handling
- [x] Save backups, restore, size and slot limits, incompatible-save handling
- [x] Per-profile isolation

## Controllers
- [x] Launcher navigation by gamepad and keyboard (spatial)
- [x] Test screen, dead zone, per-game + per-controller mapping
- [ ] Verification with physical controllers (no hardware available — manual task)

## Invitations
- [x] Random code, HMAC storage, expiry, use limit, atomic redemption, rate limits
- [x] Guest profile bound to one game; immediate revoke including running sessions
- [x] NAT and asset-copy limits explained in UI and docs

## Storage, backup
- [x] Usage report, limits, orphan and missing-file detection, cleanup
- [x] Consistent backup archive; upload; restore with rollback and pre-restore copy

## Developer & SDK
- [x] In-app SDK and format docs, SDK download, template, schema
- [x] Package validator, AI prompt generator, compatibility report
- [ ] MCP server (designed only, by specification — see docs/ROADMAP.md)

## Deployment
- [x] Dockerfile (non-root, distroless, healthcheck), compose.yaml, .env.example
- [x] Cross-platform build script; README install guide; reverse proxy + HTTPS guide
- [ ] Run-time smoke test on Windows and macOS (binaries build; manual task)
- [ ] Firefox / Safari pass (manual task)

## Tests
- [x] Backend (13), HTTP (10), SDK (17), browser E2E (18)
- [x] Hostile-package and guest-permission security tests

## 1.1.0 — FlyPlay, accounts, new layout
- [x] Rename FlyArcade → FlyPlay (module, binary, env, cookies, DB file, SDK)
- [x] Top navigation, horizontal Settings tabs, dark game-store layout, no thick accent borders
- [x] Accounts: migration 002, email + password sign-up/sign-in, member role, Account page, sessions, owner management
- [x] Optional Google sign-in (PKCE, state, explicit linking)
- [x] Tests: core, HTTP (member/guest/anonymous, fake Google), browser scenario 18
- [x] ADR 0012, README, SECURITY, API, TEST-PLAN, CHANGELOG
- [ ] Try Google sign-in against real Google with the owner's Client ID
- [ ] Decide whether to add email sending (verification, self-service reset)

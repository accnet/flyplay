# Roadmap

V1.0 is the scope in [PRODUCT.md](PRODUCT.md). Nothing below is implemented;
order reflects value for a single-owner console, not a commitment.

## V1.1 — hardening and comfort

| Item | Why |
|---|---|
| Manual test pass on Windows, macOS, Firefox, Safari and with real controllers (Xbox, DualSense, Switch Pro, 8BitDo) | The gaps listed in [TEST-PLAN.md](TEST-PLAN.md). |
| Windows service / systemd unit / Synology & Unraid notes | Start on boot without a terminal. |
| Scheduled automatic backups with retention | Today backups are manual. |
| Persist play tokens across restarts | A server restart currently ends running sessions. |
| Per-host network allow-list per game | Finer than the all-or-nothing HTTPS switch. |
| Worker files from the package (`new Worker('x.js')`) via an injected blob bridge | Common in engine exports. |
| IndexedDB emulation for Compatibility Mode | Some engines (Godot, Unity web) store saves there. |
| Controller: remap UI by "press the button", rumble pass-through, per-controller profiles export | Comfort. |
| UI translations (Vietnamese first) | The UI is English-only in V1. |
| Screenshot capture from the overlay | Fills game pages without manual uploads. |
| Activity log for the owner (sign-ins, redemptions, imports) | Visibility. |

## V1.2 — AI tooling (MCP)

A **read-only** Model Context Protocol server first, off by default, bound to
localhost, with its own revocable token:

| Tool | Returns |
|---|---|
| `get_sdk_reference` | `docs/SDK.md` |
| `get_game_format` | `docs/GAME-FORMAT.md` and the JSON Schema |
| `get_template` | The starter template files |
| `validate_package` | The import analysis for a local file, without installing |
| `list_games` | Titles, versions and integration level only |

Design constraints: no tool can read saves, profiles, invitations or
settings; no write tool until the read-only surface has been used in practice.
A later write step would be a single `stage_import` tool whose result still
needs the owner's confirmation in the browser — an AI client never installs a
game on its own.

## Later, if wanted

- Several owner-level accounts (families) with per-account libraries.
- Optional end-to-end encrypted off-site backup target.
- Local same-screen multiplayer helpers in the SDK (several gamepads → player slots).
- Guest access to a collection instead of a single game.

## Not planned

Marketplace, public profiles, social features, payments, ads, mandatory cloud
services, in-app AI generation, game streaming. These contradict the product's
purpose.

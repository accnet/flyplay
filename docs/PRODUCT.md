# FlyPlay — product definition

**FlyPlay is a personal game console you host yourself.** You put browser
games you made (or generated with an AI tool) on your own computer, mini PC or
NAS, and play them from any browser with a keyboard or a controller.
*Your games, your server, your progress.*

## Who it is for

| Person | Need |
|---|---|
| The **owner** | One place for the HTML games they created; progress that survives browser clears; a couch-friendly UI. |
| A **guest** the owner invites | Play one specific game for a limited time, without an account and without seeing anything else. |
| The owner **as a game author** | A small, stable contract (package format + SDK) that an AI tool can target reliably. |

## Principles

1. **Local first.** Everything works with the network cable unplugged. No account, no telemetry, no cloud dependency.
2. **Imported games are untrusted code.** A game can never read the library, other games' data, or the owner's session.
3. **Nothing is lost silently.** Updates keep old versions and saves; deletes are explicit; restore keeps a copy of what it replaced.
4. **A game never depends on FlyPlay.** The SDK works standalone, and games without the SDK still run.
5. **Only real features.** Every control in the UI does something that is implemented and tested.

## V1 scope

| Area | Included |
|---|---|
| Library | Continue playing, recently played, grid/list, search, sort, favourites, collections, generated placeholder covers, cover upload, empty state |
| Game page | Play / Continue, statistics (play time, sessions, best score, achievements), saves, versions, manage menu (edit, cover, update, export, remove) |
| Import | Single HTML or ZIP, drag and drop, progress, entry detection, manifest validation, duplicate/update detection, editable metadata, atomic install with rollback |
| Runtime | Sandboxed frame on a separate origin, offline by default, per-game network switch, compatibility layer for `localStorage` |
| Progress | Play sessions with real play time, scores, save slots with backups and schema versions, achievements — per player profile |
| Controllers | Gamepad navigation of the launcher, test screen, dead zone, per-game mapping to semantic actions, keyboard fallback |
| Invitations | One game, time-limited, use-limited, revocable; isolated guest profile |
| Operations | Storage report, orphan cleanup, consistent backup, tested restore, health endpoint, single binary and Docker image |
| Developer tools | SDK download, starter template, JSON Schema, package validator, AI prompt generator, in-app docs |

## Explicitly not in V1

Marketplace, community, public library or profiles, social feed, follows,
buying/selling, subscriptions, ads, mandatory cloud, AI game generation inside
the app, a shared multiplayer engine, game streaming, an MCP server (designed
only — see [ROADMAP.md](ROADMAP.md)).

## Roles

| Role | Can |
|---|---|
| Owner | Everything. One owner account (email + password, optionally Google); several local player profiles can share the owner's session, each with separate progress. |
| Member | An account created through sign-up (closed unless the owner opens it). Sees the library, plays every game with their own progress, manages their own account. Cannot change the library, invite or open Settings. |
| Guest | Open the one invited game, with their own progress, until the invitation expires or is revoked. Nothing else. |

## Success criteria for V1

- A non-developer can install it, add a game and play within five minutes using the README alone.
- A game generated from the built-in AI prompt imports as *Full* integration without edits.
- A hostile game package cannot escape its sandbox (demonstrated by the automated hostile fixture).
- Backup → wipe → restore returns the library, saves and scores exactly.

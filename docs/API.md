# HTTP API

FlyPlay is a server-rendered application: most routes return HTML pages or
accept form posts and redirect. A small JSON API serves the scripts that
cannot be plain forms (uploads, the game player, controllers). This document
lists every route. It describes V1 as built; it is an internal contract
between the launcher's pages and its server, not a stable public API.

## Conventions

- **Auth:** cookie `fp_session`. Roles: *owner*, *guest*. Unauthenticated HTML requests are redirected to `/login` (or `/setup`); JSON and non-GET requests get `401`.
- **CSRF:** every non-GET request from a signed-in browser must carry the session's token in the `X-CSRF-Token` header or a `_csrf` form field, and must be same-origin. The three upload routes accept the header only (their body is streamed).
- **Errors (JSON):** `{"error": "message"}` with status `400` invalid, `401` not signed in, `403` forbidden, `404` not found, `409` conflict, `410` play session ended, `413` too large, `429` rate limited, `500` unexpected (details only in the server log).
- **Guests** receive `403` on every owner route and `404` for games other than the invited one.

## Public

| Method | Path | Purpose |
|---|---|---|
| GET | `/healthz` | `{"status":"ok","version":"…"}`. Also on the game port. |
| GET/POST | `/setup` | First-run owner creation (`name`, `email`, `password`, `password2`, `setup_code` when not local). Only before setup. |
| GET/POST | `/login` | Sign-in (`email`, `password`). |
| GET/POST | `/signup` | Create a member account (`name`, `email`, `password`, `password2`). Refused while registration is closed. |
| GET | `/auth/google[?link=1]` | Start Google sign-in (404 unless configured). `link=1` connects Google to the signed-in account. |
| GET | `/auth/google/callback` | OAuth redirect target (`state`, `code`). |
| POST | `/logout` | End the session. |
| GET/POST | `/join` | Redeem an invitation (`code`, `name`). |
| GET | `/static/…` | Launcher assets. |

## Player (owner or guest)

| Method | Path | Body → Response |
|---|---|---|
| GET | `/guest` | Guest home page (the invited game). |
| GET | `/play/{gameId}?mode=new\|continue` | Player page. |
| POST | `/api/play/start` | `{gameId, mode}` → `{sessionId, url, heartbeatSeconds, platform}`. `url` is the tokenised game URL; `platform` is what the SDK receives. |
| POST | `/api/play/{sid}/heartbeat` | `{active}` → `{ok}`. Adds play time when `active`. |
| POST | `/api/play/{sid}/end` | `{active, observed[]}` → `{ok}`. Closes the session and revokes the game URL. |
| POST | `/api/play/{sid}/rpc` | `{method, params}` → `{result}` or `{error, code}`. See below. |
| GET | `/api/controllers` | → `{mappings}` for the current profile. |
| PUT | `/api/controllers` | `{gameId, controllerId, mapping}` → `{ok}`. `gameId` empty = default mapping. |
| GET | `/media/cover/{gameId}` | Cover image (uploaded or from the package). `404` when the game has none; the page then draws a placeholder itself. |
| GET | `/media/shot/{gameId}/{n}` | Screenshot `n` declared by the manifest. |

### RPC methods (`/api/play/{sid}/rpc`)

Game and profile always come from the play session.

| Method | Params | Result |
|---|---|---|
| `score.submit` | `{value: integer}` | `{value, best, isBest}` |
| `save.set` | `{slot, kind?, data}` | `{slot, updatedAt}` |
| `save.get` | `{slot, anyVersion?}` | `{slot, data, kind, schemaVersion, gameVersion, compatible, updatedAt}` or `null` |
| `save.list` | — | array of save summaries |
| `save.delete` | `{slot}` | `{deleted}` |
| `achievement.unlock` | `{id}` | `{id, title, new}` |
| `achievement.list` | — | array of `{id, unlockedAt}` |
| `storage.sync` | `{data: {key: string}}` | `{ok}` — Compatibility Mode `localStorage` snapshot (sent by the launcher's shim bridge, not by the SDK) |

Error `code`: `invalid`, `forbidden`, `session_ended`, `too_large`, `error`.

## Account (owner or member)

`/`, `/library/grid`, `GET /games/{id}`, `POST /games/{id}/saves/…` and `/history` are also open to members (read-only library, own progress).

| Method | Path | Purpose |
|---|---|---|
| GET | `/account` | Account page: profile, sign-in methods, signed-in devices. |
| POST | `/account/profile` | `name`, `email`, `current` (needed to change the email). |
| POST | `/account/password` | `current`, `new`, `new2`. Signs out other devices. |
| POST | `/account/google/unlink` | Disconnect Google (`current`; needs a password on the account). |
| POST | `/account/sessions/{id}/revoke`, `/account/sessions/revoke-others` | Sign out one or all other devices. |
| POST | `/account/delete` | Members only; `confirm` = the account email. |

## Owner

### Library and games
| Method | Path | Purpose |
|---|---|---|
| GET | `/` | My Library. |
| GET | `/library/grid?q=&sort=&view=&fav=&collection=&genre=` | Library fragment (HTMX). |
| GET | `/games/{id}` | Game details. |
| POST | `/games/{id}/meta` | Edit title, description, author, genres, tags. |
| POST | `/games/{id}/cover` | Upload (multipart `cover`) or reset the cover. |
| POST | `/games/{id}/favorite` | Toggle favourite. |
| POST | `/games/{id}/network` | Allow or block external network for this game. |
| POST | `/games/{id}/collections` | Set the collections the game belongs to. |
| POST | `/games/{id}/versions/{vid}/{activate\|delete}` | Switch to or remove an installed version. |
| POST | `/games/{id}/saves/{delete\|restore}` | Manage a save slot of the current profile (`slot`). |
| GET | `/games/{id}/export` | Download the game as a ZIP with a manifest. |
| POST | `/games/{id}/delete` | Remove the game (`confirm=REMOVE`). |
| POST | `/collections`, `/collections/{id}/delete` | Create / delete a collection. |
| GET | `/history` | Play History. |

### Import
| Method | Path | Purpose |
|---|---|---|
| GET | `/add` | Upload page. |
| POST | `/api/import/stage[?update=<gameId>]` | Multipart upload, field `file` (streamed, never buffered in memory) → `{stage, next}`: the analysis and the review page URL. |
| GET | `/import/{stage}` | Review page: report, metadata, entry choice, duplicate/update choice. |
| POST | `/import/{stage}` | Commit. |
| POST | `/import/{stage}/discard` | Cancel and delete the staged files. |

### Invitations
| Method | Path | Purpose |
|---|---|---|
| GET | `/invitations` | List. |
| POST | `/invitations` | Create (`game`, `label`, `uses`, `hours`). The code is displayed once on the next page. |
| POST | `/invitations/{id}/{revoke\|delete}` | Revoke (ends guest sessions at once) or delete a finished invitation. |

### Settings
| Method | Path | Purpose |
|---|---|---|
| GET | `/settings/{general\|appearance\|profiles\|accounts\|controllers\|storage\|network\|developer\|backup\|about}` | Section page. |
| POST | `/settings/general`, `/settings/appearance` | Save. |
| POST | `/settings/accounts/registration` | Open or close sign-up (`registration=open\|closed`). |
| POST | `/settings/accounts/{id}/{password\|delete}` | Set a member's password (`new`) or remove the member and their progress. |
| POST | `/settings/profiles`, `/settings/profiles/{id}/{rename\|switch\|delete}` | Player profiles. |
| POST | `/settings/storage/{clean-staging\|remove-orphans}` | Delete abandoned uploads / files that no game refers to (`confirm=1`). |
| POST | `/settings/backup/create` | Create a backup archive. |
| POST | `/api/backup/upload` | Multipart upload, field `file` → stored backup archive. |
| GET | `/settings/backup/{name}/download` | Download. |
| POST | `/settings/backup/{name}/{restore\|delete}` | Restore (`confirm=RESTORE`) or delete. |

### Developer tools
| Method | Path | Purpose |
|---|---|---|
| GET | `/dev/sdk/flyplay.js` | The SDK file. |
| GET | `/dev/template.zip` | Starter game. |
| GET | `/dev/game.schema.json` | Manifest schema. |
| GET | `/dev/docs/{sdk\|format}`, `…/raw` | Documentation (page / Markdown). |
| POST | `/api/dev/validate` | Multipart upload, field `file` → `{stage}` (the same analysis as import) or `{rejected}`; nothing is installed. |

## Game origin (second port)

| Method | Path | Purpose |
|---|---|---|
| GET, HEAD | `/g/{playToken}/{path…}` | A file of the game the token was issued for. No cookies. `403` once the token is invalid. |
| GET | `/healthz` | Health. |

Every response carries the game Content-Security-Policy (including `sandbox`),
`Access-Control-Allow-Origin: *` (required because sandboxed documents have an
opaque origin) and `X-Content-Type-Options: nosniff`.

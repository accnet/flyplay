# Architecture

FlyArcade is one Go program with everything embedded (templates, CSS, JS,
SDK, migrations). At run time it needs only a writable data directory.

```
                 browser
   ┌────────────────────────────────────────┐
   │ launcher page  (origin A, :8484)       │
   │  HTMX + vanilla JS, session cookie     │
   │  ┌──────────────────────────────────┐  │
   │  │ <iframe sandbox>  game           │  │
   │  │ opaque origin, files from        │  │
   │  │ origin B (:8485)                 │  │
   │  └──────────────▲───────────────────┘  │
   │   MessagePort   │  (SDK protocol v1)   │
   └───────┬─────────┴──────────────┬───────┘
           │ REST + HTML            │ GET /g/<play-token>/<file>
   ┌───────▼────────────┐   ┌───────▼────────────┐
   │ app listener       │   │ game listener      │
   │ auth, CSRF, pages, │   │ static files only, │
   │ JSON API           │   │ no cookies, CSP    │
   └───────┬────────────┘   └───────┬────────────┘
           └───────────┬────────────┘
                ┌──────▼──────┐
                │ internal/app│  services: auth, games, importer,
                │             │  play, invites, backup
                └──┬───────┬──┘
        SQLite (WAL)       filesystem
        flyarcade.db       games/<id>/<version>/…, covers/, staging/, backups/
```

## Source layout

| Path | Contents |
|---|---|
| `cmd/flyarcade` | Entry point: configuration, two HTTP servers, background sweeper, graceful shutdown. |
| `internal/app` | All business rules and data access. No HTTP types. Tested directly. |
| `internal/httpd` | Routing, middleware (security headers, CSRF, auth), handlers, template rendering, game file server. |
| `migrations/` | Numbered SQL files, applied in order; `PRAGMA user_version` records the level. |
| `web/templates`, `web/static` | Server-rendered pages, the design system CSS, launcher scripts, vendored HTMX. |
| `sdk/` | `flyarcade.js`, `game.schema.json`, the starter template, SDK tests. |
| `examples/` | The demo game and import fixtures (including a hostile one). |
| `e2e/` | Playwright browser suite. |

## Data directory

```
data/
├── flyarcade.db (+ -wal, -shm)   all metadata and progress (0600)
├── games/<gameId>/<versionId>/   installed files, immutable after install
├── covers/                       owner-uploaded and manifest covers
├── staging/                      uploads being analysed (cleaned automatically)
└── backups/                      backup archives, pre-migration and pre-restore copies
```

## Key flows

### Import
1. The upload is streamed to `staging/<id>/` with a hard byte limit.
2. A ZIP is unpacked with path, type, size and count checks; a single top-level folder is unwrapped.
3. Analysis produces a report: entry candidates, manifest validation, SDK detection, external hosts, duplicates. Nothing is visible in the library yet.
4. On confirm, the content hash is re-checked, the staged tree is moved with one `rename` into `games/<id>/<version>/`, and the database rows are written in one transaction. If the transaction fails the directory is removed; if the process dies in between, the directory is an orphan that *Settings → Game Storage* reports.

### Play
1. `POST /api/play/start` checks permission, creates a `play_sessions` row and an in-memory **play token** bound to (game, version, profile, session).
2. The launcher points the sandboxed frame at `http://<host>:<game port>/g/<token>/<entry>`.
3. The SDK in the game says `hello`; the launcher verifies the message comes from its own frame and transfers a `MessagePort`.
4. SDK requests are whitelisted, validated and rate-limited in the launcher page, then sent to `POST /api/play/{sid}/rpc` with the launcher's own cookie and CSRF token. The server validates again and scopes every operation to the session's game and profile — the game never chooses those.
5. A heartbeat every 10 s adds real play time (capped per beat, not counted while paused or hidden). Ending the session, revoking an invitation or updating the game revokes the token.

### Why the game cannot reach the launcher
- Different origin **and** `sandbox` without `allow-same-origin` → opaque origin: no cookies, no storage, no DOM access to the parent.
- The game listener never reads cookies and serves only files under a valid token.
- The launcher rejects state-changing requests whose `Origin` is not its own (a sandboxed frame sends `Origin: null`) and requires a CSRF token the game never sees.
- The game's CSP blocks requests to any other host, including the launcher.

## Persistence

SQLite through `modernc.org/sqlite` (pure Go, so the binary is static and
cross-compiles). WAL mode, `busy_timeout`, foreign keys on, write transactions
start `IMMEDIATE`. Flexible data (manifest, features, save payloads) is stored
as JSON text. Before a migration runs on an existing database, a snapshot is
written to `backups/`. A database from a newer FlyArcade is refused rather than
opened.

## Concurrency and shutdown

- A process-wide read/write lock (`Maint`) lets restore swap the data directory while no request is in flight.
- Imports are serialised by a mutex; everything else relies on SQLite transactions.
- `SIGINT`/`SIGTERM` stop accepting connections, wait up to 10 s for requests, close open play sessions at their last heartbeat, checkpoint the WAL and close the database.

## Deliberate simplifications

See [decisions/](decisions/). In short: no repository layer (SQL lives in the
service that owns the table), no client-side framework, no build step for the
front end, play tokens kept in memory.

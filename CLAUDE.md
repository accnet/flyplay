# FlyPlay — guide for Claude Code

Self-hosted personal game console: one Go binary serving a launcher and
sandboxed HTML games (formerly FlyArcade). V1.1.0 is implemented and tested. Read `PLAN.md`
(Vietnamese: analysis, critique, phase status) and `TASKS.md` before starting
new work; open items are the unchecked boxes there and `docs/ROADMAP.md`.

The owner writes in Vietnamese: reply in Vietnamese. UI, code, SDK and
technical docs are English (ADR 0010).

## Commands

```sh
go run ./cmd/flyplay                 # run (http://localhost:8484, data in ./data)
go vet ./... && go test ./...          # backend + HTTP tests
node --test --test-timeout=20000 sdk/test/sdk.test.cjs   # SDK tests (pass the file, not the directory)
sh scripts/build-examples.sh           # dist/examples/*.zip (needed by the E2E suite)
go build -o flyplay ./cmd/flyplay && node e2e/run.cjs [--shots]   # browser E2E (Playwright, CommonJS only)
sh scripts/test.sh                     # everything above
sh scripts/build.sh                    # release binaries into dist/
docker compose up -d                   # container; setup code is in `docker compose logs`
sh scripts/docker-smoke.sh             # build + check the container (CI runs this; NO_BUILD=1 to skip the build)
```

Go 1.26+ (required by the SQLite driver). Node.js is for tests only — never
add it to the product.

## Layout

| Path | What |
|---|---|
| `cmd/flyplay` | main: config, two HTTP servers, sweeper, shutdown, CLI flags |
| `internal/app` | all business rules + SQL (auth, games, importer, play, invites, backup). No HTTP types. |
| `internal/httpd` | routes, middleware (CSRF, headers, auth guards), handlers, templates, game file server |
| `migrations/` | numbered SQL; add a new file, never edit an applied one |
| `web/templates`, `web/static` | pages, `css/app.css` design system, launcher JS, vendored HTMX |
| `sdk/` | `flyplay.js`, `game.schema.json`, starter template, tests |
| `examples/` | demo game + import fixtures (incl. `fixtures/hostile`) |
| `e2e/run.cjs` | 19 browser scenarios; starts its own server on 18484/18485 |
| `docs/`, `docs/decisions/` | product, architecture, security, API, test plan, ADRs |

## Rules that must not be broken

- **Imported games are untrusted code.** Never execute anything from a package on the server. Never pass a cookie, session, CSRF or other credential into a game. Game files are served only from the game listener under a play token; the iframe sandbox never gets `allow-same-origin`.
- Games reach the server only via SDK → launcher `MessagePort` → `POST /api/play/{sid}/rpc`. The server derives game and profile from the play session, never from the message.
- Every non-GET route goes through `wrap` (CSRF + same-origin). Owner routes use `s.owner(...)`, routes for any account (owner or member) `s.account(...)`, player routes `s.player(...)` plus `app.CanPlay`. A new route needs a line in the guest/anonymous tests in `internal/httpd/httpd_test.go` and, if owner-only, in the member test in `internal/httpd/accounts_test.go`.
- Accounts (ADR 0012): registration closed by default; Google sign-in only when both `FLYPLAY_GOOGLE_*` variables are set, and never auto-merged by email; the product sends no email. Owner-only controls in templates sit behind `.Owner`.
- Never log passwords, OAuth codes or the Google client secret.
- No inline `<script>` in templates (launcher CSP is `script-src 'self'`).
- Never log passwords, tokens or invitation codes.
- Do not delete games or saves silently: confirmations, backups and version history are deliberate.
- No features outside V1 scope (`docs/PRODUCT.md`): no marketplace, social, cloud, in-app AI generation, MCP code.
- No fake buttons, mocks or TODO stubs: a control ships only when it works and is tested.

## Conventions

- `embed.go` embeds `web/`, `migrations/`, `sdk/` and the two docs shown in-app (`docs/SDK.md`, `docs/GAME-FORMAT.md`). Templates need the `all:` prefix because of `_base.html`.
- `sdk/flyplay.js` has a copy in `examples/gridline-bastion/sdk/`; keep them identical (`scripts/test.sh` checks). `docs/SDK.md` must keep its "SDK version: `x.y.z`" line: the AI prompt generator parses it.
- Errors: return `app.ErrNotFound/ErrForbidden/ErrInvalid/…` (or `app.Invalid("…")`); `httpd` maps them to status codes.
- Keep `PLAN.md`, `TASKS.md`, `DECISIONS.md`, `CHANGELOG.md` and `docs/TEST-PLAN.md` in step with changes; record deviations as an ADR.
- Run `gofmt` and the full test script before committing. Do not claim something works without running it.

## Known gaps (state them honestly, do not paper over)

Physical controllers, Firefox/Safari and run-time on Windows/macOS are
untested; Google sign-in is tested only against a fake provider; no IndexedDB / service workers / file-URL workers in the sandbox;
play tokens are in memory; backups are manual. Details: `docs/TEST-PLAN.md`.

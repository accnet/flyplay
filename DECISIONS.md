# Decisions

Index of architecture decision records. Full text in `docs/decisions/`.

| # | Decision | Deviation from the brief? |
|---|---|---|
| [0001](docs/decisions/0001-stack.md) | Go + pure-Go SQLite + server-rendered HTML with HTMX and vanilla JS | No |
| [0002](docs/decisions/0002-own-design-system.md) | Own CSS design system | **Yes** — FlyUI is not in the repository |
| [0003](docs/decisions/0003-sqlite-not-bbolt.md) | SQLite (WAL), not bbolt | No (critique requested) |
| [0004](docs/decisions/0004-game-isolation.md) | Second origin + opaque-origin sandbox + capability URLs + CORS | Refinement of "separate origin" |
| [0005](docs/decisions/0005-services-without-repository-layer.md) | Services own their SQL | **Yes** — no repository layer |
| [0006](docs/decisions/0006-sdk-bridge-through-launcher.md) | SDK → launcher → server; games hold no credential | Refinement of "REST" |
| [0007](docs/decisions/0007-compatibility-mode.md) | Compatibility Mode by response-time shim injection | No |
| [0008](docs/decisions/0008-auth-model.md) | One owner password, local profiles, invitation-bound guests, PBKDF2 | Partly — guest sessions end with the invitation |
| [0009](docs/decisions/0009-play-tokens-in-memory.md) | Play tokens in memory | No |
| [0010](docs/decisions/0010-demo-game-and-language.md) | Original demo game; English UI | **Yes** — IRON SECTOR '84 source not available |
| [0011](docs/decisions/0011-mcp-deferred.md) | MCP designed, not built | No (as specified) |
| [0012](docs/decisions/0012-accounts-and-google-sign-in.md) | Accounts with email + optional Google sign-in, registration closed by default, no email sending, top navigation, rename to FlyPlay | Yes — adds member accounts and an optional outbound connection, at the owner's request |

## Smaller choices worth knowing

| Choice | Reason |
|---|---|
| HTMX vendored into the binary | Works offline; no CDN. |
| Covers: raster only, SVG refused | SVG can carry script. |
| Removing a game requires typing `REMOVE`; restore requires `RESTORE` | The brief forbids silent loss of games or saves. |
| Deleting a save keeps its last state as a restorable backup | Same. |
| Restore moves current data to `backups/pre-restore-<time>/` instead of deleting it | Same. |
| Game files are immutable after install; updates create a new version directory | Makes rollback and atomic install trivial. |
| Achievements must be declared in the manifest | Prevents a game from inventing unbounded rows. |
| Rate limits are in memory | Single process; state loss on restart only resets counters. |
| Minimum Go version 1.26 | Required by the SQLite driver; `os.Root` and `crypto/pbkdf2` need 1.24+. |

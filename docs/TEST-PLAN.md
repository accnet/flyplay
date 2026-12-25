# Test plan and results

Run everything: `sh scripts/test.sh` (needs Go and Node.js; the browser suite
also needs Playwright with Chromium). Node.js is a **development** dependency
only: the product itself has none.

| Layer | Command | Count | Last result |
|---|---|---|---|
| Static analysis | `go vet ./...`, `gofmt -l` | — | clean |
| Backend services | `go test ./internal/app` | 13 tests | pass |
| HTTP layer | `go test ./internal/httpd` | 10 tests | pass |
| SDK | `node --test sdk/test/sdk.test.cjs` | 17 tests | pass |
| Browser end-to-end | `node e2e/run.cjs` | 19 scenarios (incl. sign-up, member view, account page, owner account management) | pass |
| Release build | `sh scripts/build.sh` | linux/amd64, linux/arm64, windows/amd64, darwin/arm64 | builds |
| Container | `docker build`, `docker compose up` | — | image builds (≈ 28 MB), runs as uid 65532 with a read-only root filesystem, reports healthy, keeps data across restart, stops in under a second. Re-checked for 1.1.0 with a browser against the container: setup needs the console code from the host, import + play, Google button and redirect when both variables are set, sign-up closed by default, member refused on Settings, accounts and sessions survive a restart, `-reset-password` works, no passwords or client secret in the logs |

## Backend (`internal/app/app_test.go`)

| Test | Proves |
|---|---|
| `TestMigrationAndReopen` | Schema is created, survives reopen, database files are owner-only, a newer schema is refused. |
| `TestSetupOnlyOnceAndLogin` | Remote setup needs the code; weak passwords refused; setup cannot be repeated; login rate limit; password stored hashed. |
| `TestImportVariants` | Single HTML, wrapped ZIP, junk files skipped, manifest + SDK detection, edited metadata, duplicate detection, manual entry choice, external hosts reported, staging left clean. |
| `TestRejectUnsafePackages` | Zip slip (both slash styles), absolute and drive paths, symlinks, archive bomb, too many files, case-duplicate names, empty/garbage uploads, oversize upload; nothing left on disk. |
| `TestManifestValidation` | Valid manifest accepted; six kinds of invalid manifest reported. |
| `TestPlaySessionLifecycle` | Real play time: active beats counted, paused not, sleep gap capped, crash swept as abandoned, revival, end revokes the token, calls after end fail. |
| `TestScoreSaveAchievements` | Best score; input validation; save round trip; slot-name and size limits; bounded backups; delete + restore; slot limit; achievements idempotent and manifest-bound; unknown RPC refused. |
| `TestUpdateKeepsSavesAndFlagsSchemaChange` | Compatible update continues; breaking update keeps the save but does not offer it; rollback restores Continue; current version cannot be deleted. |
| `TestInvitationsAndIsolation` | Code stored only as HMAC; 12 concurrent redemptions of a 2-use code → exactly 2; guest limited to one game; saves isolated three ways; foreign session ids useless; brute-force limit; revoke and expiry end access at once and keep progress. |
| `TestGameFileAccess` | Traversal and symlink escape attempts fail at the file layer. |
| `TestBackupRestoreRoundTrip` | Backup → delete game + add another → restore: library, files, saves, scores and login are exactly as at backup time; replaced data kept aside; a damaged archive is refused without touching live data. |
| `TestStorageOrphans` | Orphan directories and missing files are reported; cleanup removes only orphans. |
| `TestExportReimports` | An exported game is a valid package. |

## HTTP (`internal/httpd/httpd_test.go`)

| Test | Proves |
|---|---|
| `TestFirstRunSetupGate` | LAN client, proxied client, rebinding host and wrong code cannot create the owner; the console code works; cookie flags; no secrets in logs. |
| `TestSecureCookieBehindHTTPS` | `Secure` cookie behind an HTTPS proxy. |
| `TestSecurityHeaders` | Launcher CSP without inline/eval scripts; frame protection; session token not rendered. |
| `TestCSRFAndCrossOrigin` | Missing/wrong token, `Origin: null`, other site, the game origin, cross-site and same-site fetch metadata are all refused even with a valid token. |
| `TestAnonymousSeesNothing` | 15 GET and 6 POST routes leak nothing without a session; forged cookie ignored. |
| `TestGuestCannotReachOwnerSurface` | A guest gets 403 on 21 owner pages and 22 owner actions, 404 on other games, cannot use the owner's play session, cannot read the owner's save; the play response contains no credentials; revocation stops file access, pages and RPC immediately. |
| `TestGameOrigin` | Game CSP and sandbox; shim injected before game scripts; no cookies; MIME table; 14 traversal/escape URLs; POST refused; network toggle scope; token death. |
| `TestMetadataIsEscaped` | Script-bearing titles/descriptions are escaped on 7 pages. |
| `TestPlayAPIOverHTTP` | RPC status and error codes over HTTP. |
| `TestHealthAndStatic` | Health on both ports; static traversal refused. |

## SDK (`sdk/test/sdk.test.cjs`)

Handshake (success, forged welcomes ignored, timeout/reject → standalone),
standalone mode (full API, continue offer, schema versions, blocked storage),
calls before init, score/save/load through the port, request timeout and late
replies, host errors, malformed host messages, client-side validation,
pause/resume/audio, visibility pause, keyboard mapping and remapping, launcher
gamepad actions merged with keyboard, standard gamepad with dead zone, autosave
rules.

## Browser end-to-end (`e2e/run.cjs`, Chromium)

1. First-run setup creates the owner (and cannot be repeated)
2. Import games: SDK package (ZIP), single HTML file, multi-asset ZIP; duplicate detection
3. Play in an isolated frame (opaque origin), submit a score, save a checkpoint, unlock achievements
4. Continue after closing the browser (fresh context): state restored
5. Compatibility Mode keeps a plain game's `localStorage` per player
6. Sandbox compatibility: ES modules, `fetch`, dynamic `import()`, WebAssembly, images, blob worker
7. Hostile package: 18 escape probes against launcher, other games and network — all blocked
8. Update keeps saves and reports save compatibility; rollback restores Continue
9. Invitation: a guest redeems a code in a separate context and sees only that game; the code is absent from the server log
10. Guest cannot reach the library, admin pages or other games (403 / 404)
11. Guest progress is separate from the owner's
12. Revoking the invitation ends guest access immediately (game file URL → 403)
13. Backup, destructive change, restore
14. Controller input (simulated gamepad) reaches the game as semantic actions and drives launcher navigation
15. Keyboard navigation and search
16. Developer tools: AI prompt, validator, downloads (the template imports as valid)
17. Responsive layouts (mobile, tablet) do not overflow
18. No uncaught script errors in the launcher

## What is not covered — stated plainly

- **Real controller hardware.** No physical gamepad was available. The suite replaces `navigator.getGamepads()` with a simulated standard-layout pad, which exercises FlyPlay's code but not browser/driver quirks, non-standard layouts, rumble or Bluetooth reconnects. Use *Settings → Controllers → Test* with your own controller.
- **Browsers other than Chromium.** Firefox and Safari were not run. The features used (sandboxed iframes, CSP, MessageChannel, Gamepad API) are standard, but Safari's Gamepad API and sandbox behaviour in particular should be checked by hand.
- **Windows and macOS at run time.** Binaries cross-compile; only Linux was executed. Path handling uses `os.Root` and `filepath`, and atomic rename is used within one volume, but a manual smoke test on Windows is still due.
- **External network blocking** was observed in an environment without Internet access, so the E2E "external fetch blocked" probe alone does not distinguish CSP from no connectivity. The CSP header itself is asserted in `TestGameOrigin`.
- **Load and soak.** No performance test beyond normal use; libraries with thousands of games and multi-gigabyte backups are untested.
- **Reverse-proxy deployment** was verified by header-level tests (`X-Forwarded-*`), not behind a real proxy with TLS.
- **Accessibility** was checked by keyboard and by structure (labels, roles, focus), not with a screen reader.

## Accounts (1.1.0)

Automated: registration closed/open and limits, email + password sign-in,
upgrade of a 1.0 database (owner keeps password and sessions, email attached
at first sign-in), profile/email/password changes, session listing and
revocation, account deletion with its data, owner management of members,
member refused on every owner route and unable to touch other accounts,
guest refused on account routes, CSRF on account actions, and the Google
flow against a stand-in provider (state and PKCE, bad audience / issuer /
expiry / unverified email, rejected code, linking, no merge by email,
secrets absent from logs).

**Not tested:** sign-in against Google's real endpoints (needs the owner's
Client ID and a registered redirect URI). Check manually after configuring:
sign in, link from Account, disconnect, and sign in while registration is closed.

# Security model

## Threat model

| Actor | Assumed capability | Must not be able to |
|---|---|---|
| **A game package** (primary threat) | Arbitrary HTML/JS/WASM written by anyone, possibly by an AI told to be malicious; a crafted ZIP | Read or change the library, other games' data, other players' data, the owner's session, server files; write outside its install directory; run code on the server |
| **A guest** | A valid invitation; can craft any HTTP request with their cookie | Reach any owner page or API, any other game, anyone else's progress; keep access after expiry or revocation |
| **A LAN/Internet client without credentials** | Can reach the ports if the owner exposed them | See anything but the sign-in, join and health pages; set up the owner account without the console code; brute-force passwords or codes at speed |
| **Another web site open in the owner's browser** | Cross-site requests with the owner's cookies | Perform any action (CSRF), frame the launcher (clickjacking) |

Out of scope: an attacker with shell or disk access on the server; a
malicious owner; browser zero-days; denial of service by an authenticated owner.

## Controls

### Game isolation
- Games are served from a **second listener/origin** and framed with `sandbox="allow-scripts allow-pointer-lock"`. Without `allow-same-origin` the document has an opaque origin: no cookies, no storage shared with anything, no access to the parent DOM. The same sandbox is repeated in the response's CSP header, so opening a game URL directly is sandboxed too.
- Game CSP: `default-src <game origin> data: blob:`; `connect-src` likewise; `object-src 'none'`; `form-action 'none'`; `frame-ancestors <launcher origin>`. External hosts are unreachable unless the owner enables *Allow external network* for that game, which adds `https:` for that game only.
- File access is by **play token** (128-bit random, in the URL path, valid for one play session, 10-minute sliding expiry, revoked on end / invitation revoke / game update). The game listener reads no cookies and sets none.
- Files are opened through `os.Root`, which refuses any path leaving the version directory, including through symbolic links.
- The launcher accepts SDK messages only from its own frame's `contentWindow`, talks over a dedicated `MessagePort`, whitelists methods, validates parameters, and rate-limits. The server re-validates and derives game and profile from the play session, never from the message.
- Nothing sensitive is passed into a game: the `welcome` message contains display names, limits and the launch mode only.

### Import safety
- Uploads are size-limited while streaming. ZIP entries are rejected for `..`, absolute paths, drive letters, backslash traversal, symbolic links and case-insensitive duplicates; total size and file count are enforced during extraction (archive bombs).
- Work happens in `staging/` and becomes visible only through one atomic rename plus one transaction. Failures remove the staging directory.
- **Nothing from a package is ever executed on the server.** There is no code path that runs `npm`, scripts or binaries.
- Covers must be raster images identified by content sniffing; SVG is refused.
- Game files are served with a fixed extension→MIME table and `X-Content-Type-Options: nosniff`; unknown types become `application/octet-stream`.

### Authentication and sessions
- No default password. The owner account is created on first run; from anywhere but the machine itself this requires the one-time **setup code** printed on the server console. "The machine itself" means a direct loopback connection with a loopback `Host` and no proxy headers (this also defeats DNS rebinding).
- Password: PBKDF2-HMAC-SHA256, 600 000 iterations, random salt, constant-time comparison. Minimum 10 characters.
- Session tokens are 256-bit random values; only their SHA-256 is stored. Cookie: `HttpOnly`, `SameSite=Lax`, `Secure` when served over HTTPS. Changing the password signs out all other sessions.
- Sign-in failures are rate-limited: 5 per client address per 5 minutes. Unknown emails cost the same hashing time as known ones.
- **Accounts** ([ADR 0012](decisions/0012-accounts-and-google-sign-in.md)): registration is closed by default; when open, 5 sign-ups per address per hour and 200 accounts at most. Members are pinned to their own profile and are refused (403) on every library-management, invitation and settings route; the templates also omit those controls. Email addresses are not verified (no mail is sent) and are treated as sign-in names only.
- Each account can list and revoke its sessions; a password change or an owner-set password ends that account's other sessions and play tokens. Changing the email or disconnecting Google needs the current password. The owner account cannot be deleted from the browser.
- **Google sign-in** (only when configured): authorization-code flow with PKCE and a random state bound to an HttpOnly, path-scoped cookie that is cleared on use. The ID token comes straight from the token endpoint over TLS and its issuer, audience, expiry and `email_verified` are checked. A Google identity is never attached to an existing account by matching email; linking requires being signed in to that account. The client secret and authorization codes are never logged.

### Request forgery and framing
- Every state-changing request needs a per-session CSRF token (header or form field) **and** must not come from another origin (`Origin` / `Sec-Fetch-Site` checks; `Origin: null` is rejected).
- Launcher CSP: `default-src 'self'; script-src 'self'` (no inline scripts, no eval), `frame-ancestors 'none'`, `X-Frame-Options: DENY`, `Referrer-Policy: same-origin`.
- All output goes through `html/template` contextual escaping. Game metadata is treated as untrusted text everywhere.

### Invitations
- Codes are 12 characters from a 31-symbol alphabet (≈ 60 bits). Only `HMAC-SHA256(server secret, code)` is stored; the code is shown once.
- Redemption is a single atomic `UPDATE … WHERE uses < max_uses AND not expired AND not revoked`. Failed attempts are limited to 8 per client address and 200 in total per 10 minutes.
- A guest session is bound to one invitation and one game. Authorisation is checked on every request against the invitation's current state, so expiry and revocation take effect immediately, including for running games (their file tokens are revoked).
- Guests get `403` for every owner route and `404` for any game other than theirs — the same answer as for a game that does not exist.

### Secrets and logs
- Passwords, session tokens, CSRF tokens, play tokens and invitation codes are never logged. The setup code is printed once to the console on first run only.
- The database (which holds the password hash, session-token hashes and the HMAC key for invitation codes) and backup archives are created with owner-only permissions (`0600`); a data directory FlyPlay creates is `0700`. Backups contain the same hashes and key: store them as carefully as the data directory.

### Network exposure
- Default bind is `127.0.0.1`. LAN access is an explicit setting. Internet access is documented only behind a reverse proxy with HTTPS and two hostnames.

## Honest limits
- Google sign-in has been exercised only against a stand-in provider in tests, not against Google's production endpoints.
- With registration open on an Internet-facing console, anyone can create a member account and play the library.

- **Anything sent to a browser can be copied.** A guest (or anyone they share their screen with) can save the game's files while they have access. Invitations control access to the server, not what happens to assets already delivered.
- With *Allow external network* on, a game can send anything it knows (its own saves, the player's display name) to any HTTPS host. It still cannot read launcher data.
- The launcher and game origins differ only by port unless two hostnames are configured. Cookies are not isolated by port, which is why the design does not rely on cookie isolation at all: the game document has an opaque origin and is sent no cookies. Two hostnames are still recommended for Internet exposure as defence in depth.
- A game can waste CPU, memory or battery in the player's browser tab. The browser's own limits apply; the owner can always leave through the overlay or close the tab.
- Play tokens live in memory: restarting the server ends running play sessions (progress already saved is kept).
- There is no per-guest bandwidth limit and no audit log UI in V1.
- TLS is not terminated by FlyPlay; use a reverse proxy.

## Verification

| Claim | Evidence |
|---|---|
| A hostile game cannot reach launcher DOM, storage, cookies, API (read or write), other games, parent navigation, pop-ups, external hosts | `examples/fixtures/hostile` + `e2e/run.cjs` step "hostile package" (18 probes, all blocked) |
| Guests cannot reach owner routes by URL/ID/direct calls | `internal/httpd/httpd_test.go` `TestGuestCannotReachOwnerSurface` (21 GET + 22 POST routes), E2E guest steps |
| Anonymous clients see nothing | `TestAnonymousSeesNothing` |
| CSRF / cross-origin rejection | `TestCSRFAndCrossOrigin` |
| Setup gate, cookie flags, no secrets in logs | `TestFirstRunSetupGate`, `TestSecureCookieBehindHTTPS` |
| Zip slip, symlinks, bombs, bad manifests | `internal/app/app_test.go` `TestRejectUnsafePackages`, `TestManifestValidation` |
| Path traversal on the game origin | `TestGameOrigin`, `TestGameFileAccess` |
| Atomic, limited, rate-limited redemption; immediate revocation | `TestInvitationsAndIsolation` |
| Stored XSS through metadata | `TestMetadataIsEscaped` |

## Reporting

This is a self-hosted personal project. If you find a problem, fix or report it
in the repository you obtained FlyPlay from; do not expose an instance to the
Internet until it is resolved.

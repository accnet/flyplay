# 0004 — Game isolation: second origin + opaque-origin sandbox + capability URLs

Status: accepted

## Options considered
| Option | Verdict |
|---|---|
| Same origin, sandboxed iframe only | Rejected. One forgotten header or a game opened in a new tab runs with the launcher's origin and cookies. |
| One subdomain per game (`<id>.games.host`) | Strongest storage separation, but needs wildcard DNS and certificates — unrealistic on `localhost`, a LAN IP or a NAS. |
| **Second port/host + `sandbox` without `allow-same-origin` + per-session token in the path** | Chosen. Works on `localhost`, a LAN IP and behind a proxy. |

## Decision
- Game files come only from the game listener, at `/g/<play-token>/…`.
- The frame is sandboxed with `allow-scripts allow-pointer-lock`; the response CSP repeats the sandbox.
- Because the document's origin is opaque, its own sub-resource requests are cross-origin: the game listener answers with `Access-Control-Allow-Origin: *`. The token in the URL — not a cookie — is the access control, so this exposes nothing: without a token there is nothing to fetch.

## Consequences (measured in the browser suite)
- ES modules, `fetch`, dynamic `import()`, WebAssembly, images, audio, blob workers: work.
- `localStorage`/`sessionStorage`/`document.cookie` throw on an opaque origin → a small shim injected into served HTML emulates them and syncs a snapshot through the launcher, stored per profile ([0007](0007-compatibility-mode.md)).
- IndexedDB, Cache API, service workers and file-URL workers do not work. Documented; emulation is on the roadmap.
- Two games can never read each other's files or storage: each session has its own token, and storage is emulated per (profile, game).

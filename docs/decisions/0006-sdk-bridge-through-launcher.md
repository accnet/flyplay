# 0006 — SDK calls go through the launcher page, not straight to the server

Status: accepted

## Decision
The game talks only to its parent page over a `MessagePort`. The launcher
validates and rate-limits, then calls `POST /api/play/{sid}/rpc` with its own
cookie and CSRF token.

## Why
- The game needs no credential at all, so there is nothing for it to leak or misuse.
- The launcher can pause, mute and feed controller input over the same channel.
- The game's CSP can forbid every network destination except its own files.

## Rejected
Giving the game a scoped API token and letting it `fetch` the server: simpler
plumbing, but a token inside untrusted code is exactly what the brief forbids,
and it would require opening `connect-src` to the launcher origin.

## Consequences
One extra hop per call (sub-millisecond locally). Saves are limited in size and
rate, so this is not a throughput concern.

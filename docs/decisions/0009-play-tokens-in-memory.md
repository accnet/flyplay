# 0009 — Play tokens live in memory

Status: accepted for V1

## Decision
The mapping play-token → (game, version, profile, session) is an in-memory
map with a 10-minute sliding expiry.

## Why
Tokens are short-lived capabilities hit on every asset request; memory lookup
is trivial and revocation is immediate. Nothing has to be cleaned from disk
after a crash.

## Consequence
Restarting the server invalidates running games: the frame's next file request
gets 403 and the player must start the game again. Saved progress is not
affected. Persisting tokens is listed for V1.1.

# 0007 — Compatibility Mode by response-time injection

Status: accepted

## Context
Most existing single-file games use `localStorage`. In an opaque-origin
sandbox that API throws, so such games would crash or lose progress.

## Decision
When the game listener serves an HTML file it inserts one script before any
game script. The script defines in-memory `localStorage`, `sessionStorage` and
`document.cookie` replacements, seeds `localStorage` from the profile's stored
snapshot, and reports changes (debounced) to the launcher, which stores them
as a hidden save slot. The file on disk is never modified; exports contain the
original bytes.

## Limits
- The snapshot is limited to the save size limit and 500 keys; beyond that the snapshot is not stored and the player sees a warning once per session.
- Changes are batched (about 0.8 s in the game, up to 2 s in the launcher), so the last moments before a tab is killed can be lost; the launcher flushes when the session ends or the page is hidden.
- Nothing is done for IndexedDB.

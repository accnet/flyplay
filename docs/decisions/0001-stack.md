# 0001 — Stack: Go, SQLite, server-rendered HTML with HTMX

Status: accepted (as specified)

## Decision
One Go binary; `modernc.org/sqlite` (pure Go); `html/template` pages enhanced
with a vendored HTMX 2 and small vanilla JS modules; no Node.js at build or
run time of the product.

## Why
- A single static file is the easiest thing to install on a mini PC, NAS or Windows desktop, and cross-compiles without a C toolchain.
- The launcher is mostly pages and forms; server rendering keeps the client small and keyboard/gamepad focus handling predictable.
- The only external Go dependency is the SQLite driver.

## Consequences
- Pure-Go SQLite is slower than the C build; irrelevant at this scale (one user, a few writes per second at most).
- Interactive parts (player, import, controllers) are hand-written JS modules; there is no component framework to lean on.
- Node.js is used **only** for development tests (SDK unit tests, Playwright).

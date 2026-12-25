# 0002 — Own CSS design system instead of FlyUI

Status: accepted (deviation from the brief)

## Context
The brief prefers FlyUI but says to use it only if it is verifiably present
and not to assume its components. The workspace contained no FlyUI package,
source or documentation, and the build must work offline.

## Decision
A hand-written design system in one CSS file with documented tokens and
components ([DESIGN-SYSTEM.md](../DESIGN-SYSTEM.md)). No FlyUI class or
component name is used anywhere.

## Consequences
- Nothing to download; no risk of guessing an API that does not exist.
- If FlyUI is supplied later, the token layer (`--bg`, `--accent`, …) is the seam: map tokens first, then replace components page by page.

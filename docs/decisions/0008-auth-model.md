# 0008 — One owner password, local profiles, invitation-bound guests

Status: accepted; the single-credential part is superseded by [0012](0012-accounts-and-google-sign-in.md)

## Decision
- One owner credential. Player profiles are local identities for separate progress, not accounts; switching needs no password.
- Guests are profiles created by redeeming an invitation; their session is tied to that invitation and its single game.
- **A guest's access ends when the invitation expires or is revoked**, even if their browser session cookie is newer.
- Password hashing uses PBKDF2-HMAC-SHA256 (600k iterations) from the Go standard library rather than adding a dependency for Argon2/bcrypt.
- First-run setup from another device requires a console-printed code.

## Why
The brief limits roles to Owner and Guest. Tying guest lifetime to the
invitation gives the owner one switch that really ends access. PBKDF2 at
current recommended cost is adequate for a single low-value credential and
keeps the dependency list at one.

## Trade-offs
- No per-profile PIN: anyone with the owner password can play as any local profile.
- No e-mail or in-browser recovery (there is no mail server to rely on). A lost password is replaced from the command line with `flyplay -reset-password`, which requires access to the data directory — the same access that could read the database anyway.

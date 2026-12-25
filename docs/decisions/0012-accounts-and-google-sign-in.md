# 0012 — Accounts (email + password, optional Google), top navigation, rename to FlyPlay

Status: accepted. Supersedes the "one owner credential" part of [0008](0008-auth-model.md).

## Context
The owner asked for user account management with sign-up and sign-in by
email and by Google, for the dark game-store layout from the design canvas
(top navigation, horizontal Settings tabs), and for the product to be renamed
from FlyArcade to FlyPlay. Three questions were raised with the request and
not answered, so the conservative option was taken for each and is recorded
here; all three can be changed later without a data migration.

## Decision
- **Accounts.** A `users` table holds the owner and any number of *members*.
  Each account has exactly one player profile (saves, scores, history).
  Roles: owner (everything), member (see the library, play every game, own
  progress, own account page), guest (one invited game, unchanged).
  Members cannot add, edit or remove games, create invitations or open Settings.
- **Who may register: nobody, until the owner opens it.** Registration is
  closed by default (Settings → Accounts). When open, sign-ups are limited to
  5 per address per hour and 200 accounts in total. Invitation codes keep
  working without an account.
- **Google sign-in is optional and off by default.** It appears only when
  `FLYPLAY_GOOGLE_CLIENT_ID` and `FLYPLAY_GOOGLE_CLIENT_SECRET` are set.
  Authorization-code flow with PKCE (S256) and a state value bound to an
  HttpOnly cookie. The ID token is read from the token endpoint's TLS
  response; issuer, audience, expiry and `email_verified` are checked.
  A Google sign-in **never merges into an existing email account by itself**:
  the account owner links Google from the Account page while signed in.
  New accounts through Google follow the same registration switch.
- **No email is ever sent.** There is no SMTP dependency, so there is no
  address verification and no self-service password reset. The owner sets a
  member's password in Settings → Accounts; the owner's own password is
  reset with `flyplay -reset-password`. Email is therefore a sign-in name,
  not a proven address (except when it came from Google).
- **Passwords:** minimum raised from 8 to 10 characters; hashing unchanged.
  Changing or resetting a password signs out that account's other sessions.
  Each account sees and can revoke its signed-in devices.
- **Upgrade path.** Migration 002 turns the existing owner password into the
  owner account without an email; the first successful sign-in with the
  owner password attaches the email typed at that moment. Existing sessions
  survive.
- **Layout.** Sidebar replaced by a top navigation bar (bottom bar on
  phones); Settings sections are horizontal tabs; dark theme only.
- **Rename.** Module, binary, env prefix (`FLYPLAY_*`), cookies
  (`fp_session`, `fp_flash`), database file (`flyplay.db`) and SDK global
  (`FlyPlay`, file `sdk/flyplay.js`) are renamed. No compatibility aliases:
  nothing had been released under the old name.

## Trade-offs and honest limits
- With Google enabled, FlyPlay makes its **only outbound connection**
  (to Google's token endpoint) and sign-in needs Internet. Without it the
  product stays fully offline.
- Google sign-in was tested against a stand-in provider, not against Google
  itself: that needs the owner's own Client ID and a registered redirect URI
  (`<public URL>/auth/google/callback`).
- An unverified email means a member can register with an address they do
  not own. This is acceptable only because the owner decides whether
  registration is open and can remove accounts; it is the reason Google
  identities are not merged by email.
- Opening registration on a console reachable from the Internet lets
  strangers play the library. The setting says so.
- Data created under the old name (`flyarcade.db`, `FLYARCADE_*` variables,
  games built against the `FlyArcade` SDK global) is not picked up
  automatically.
